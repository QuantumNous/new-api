package maas

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const defaultLanguageReservationTTL = 15 * time.Minute

// AdmissionService coordinates P2 language inference admission, fund reservation,
// pre-dispatch attempt persistence, usage/cost/sale settlement, and failure release.
type AdmissionService struct {
	db         *gorm.DB
	now        func() time.Time
	ledgerSvc  *LedgerService
	pricingSvc *PricingService
	opSvc      *OperationService
}

// NewAdmissionService constructs an AdmissionService composing LedgerService,
// PricingService, and OperationService backed by db and an optional clock.
func NewAdmissionService(db *gorm.DB, now func() time.Time) *AdmissionService {
	if now == nil {
		now = time.Now
	}
	opSvc := NewOperationService(db)
	opSvc.now = func() int64 { return now().UTC().Unix() }
	return &AdmissionService{
		db:         db,
		now:        now,
		ledgerSvc:  NewLedgerService(db, now),
		pricingSvc: NewPricingService(db, now),
		opSvc:      opSvc,
	}
}

func (s *AdmissionService) currentTime() time.Time {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *AdmissionService) requireDB(ctx context.Context) (*gorm.DB, error) {
	if s == nil || s.db == nil {
		return nil, ErrMaaSUnavailable
	}
	return s.db.WithContext(ctx), nil
}

// AdmitLanguageInput defines parameters for admitting a P2 language inference operation
// (chat or responses), reserving worst-case funds, and persisting attempt #1 before dispatch.
type AdmitLanguageInput struct {
	Principal                MaaSPrincipal
	ModelID                  string
	Operation                string
	Scenario                 string
	RequestID                string
	RootRequestID            string
	ParentRequestID          string
	ParentOperationID        int64
	PayloadHash              string
	IdempotencyKey           string
	IdempotencyTTL           time.Duration
	EstimatedPromptTokens    int64
	ExpectedCompletionTokens int64
	MaxTokens                *int64
	CacheReadTokens          int64
	Headers                  map[string]string
	Body                     []byte
	BudgetScopes             []BudgetScopeInput
	ReservationTTL           time.Duration
	CredentialRef            string
}

// AdmittedLanguageOperation returns the admitted Operation, pre-dispatch Attempt,
// selected EndpointBinding, FundReservation, Estimate, and idempotency replay flag.
type AdmittedLanguageOperation struct {
	Operation   Operation         `json:"operation"`
	Attempt     OperationAttempt  `json:"attempt"`
	Binding     EndpointBinding   `json:"binding"`
	Reservation FundReservation   `json:"reservation"`
	Estimate    OperationEstimate `json:"estimate"`
	Replayed    bool              `json:"replayed"`
}

// SettleLanguageInput defines parameters for settling a completed language operation.
type SettleLanguageInput struct {
	OrganizationID      int64
	OperationID         int64
	AttemptID           int64
	ExpectedVersion     int64
	ProviderRequestID   string
	ProviderTaskID      string
	HTTPStatus          int
	LatencyMs           int64
	TTFTMs              int64
	PromptTokens        int64
	CompletionTokens    int64
	ContextLength       int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	CacheCreation1h     int64
	CacheCreation12h    int64
	ImageInputTokens    int64
	ImageCacheTokens    int64
	ImageOutputTokens   int64
	AudioInputTokens    int64
	AudioOutputTokens   int64
	UsageSource         string
	UsageEventKey       string
	UsageEvidenceRef    string
	UsageCompleteness   string
	Confidence          string
	Headers             map[string]string
	Body                []byte
}

// SettledLanguageOperation returns the finalized operation, attempt, usage event,
// fund reservation, sale/cost charge records, billing operation, and outbox event.
type SettledLanguageOperation struct {
	Operation       Operation        `json:"operation"`
	Attempt         OperationAttempt `json:"attempt"`
	UsageEvent      UsageEvent       `json:"usage_event"`
	Reservation     FundReservation  `json:"reservation"`
	SaleCharge      ChargeRecord     `json:"sale_charge"`
	CostCharge      *ChargeRecord    `json:"cost_charge,omitempty"`
	BillingOp       BillingOperation `json:"billing_operation"`
	OutboxEvent     OutboxEvent      `json:"outbox_event"`
	CapturedQuota   int64            `json:"captured_quota"`
	ReleasedQuota   int64            `json:"released_quota"`
	ActualCostQuota int64            `json:"actual_cost_quota"`
}

// FailLanguageInput defines parameters for recording a failed language operation
// and releasing its customer fund reservation.
type FailLanguageInput struct {
	OrganizationID    int64
	OperationID       int64
	AttemptID         int64
	ExpectedVersion   int64
	SubmitState       string
	ProviderRequestID string
	ProviderTaskID    string
	HTTPStatus        int
	LatencyMs         int64
	TTFTMs            int64
	ErrorCode         string
	ErrorMessage      string
	ActualCostQuota   int64
	BillableFailure   bool
	UsageSnapshot     string
	ReleaseReason     string
}

// AdmitLanguageOperation validates project-key authorization, resolves the published revision,
// sale/cost pricing, and verified binding, checks worst-case cost exposure, admits the operation
// idempotently, reserves MaxChargeQuota, and persists attempt #1 prior to upstream dispatch.
func (s *AdmissionService) AdmitLanguageOperation(ctx context.Context, input AdmitLanguageInput) (*AdmittedLanguageOperation, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}

	if !input.Principal.IsProjectKey() {
		return nil, fmt.Errorf("%w: language inference requires a project_key principal", ErrForbidden)
	}
	if err := verifyProjectReadPrincipal(ctx, db, input.Principal); err != nil {
		return nil, err
	}

	opName := strings.TrimSpace(input.Operation)
	if !isLanguageOperation(opName) {
		return nil, fmt.Errorf("%w: operation %q is not ready for P2 admission", ErrInvocationNotReady, opName)
	}
	scenario := strings.TrimSpace(input.Scenario)
	if scenario == "" {
		scenario = DefaultScenario
	}
	if !IsValidScenario(scenario) {
		return nil, fmt.Errorf("%w: invalid scenario %q", ErrInvalidInput, scenario)
	}
	modelKey := strings.TrimSpace(input.ModelID)
	if modelKey == "" {
		return nil, fmt.Errorf("%w: model_id is required", ErrInvalidInput)
	}
	payloadHash := strings.TrimSpace(input.PayloadHash)
	if payloadHash == "" {
		return nil, fmt.Errorf("%w: payload_hash is required", ErrInvalidInput)
	}

	var model CatalogModel
	if err := db.Where("(public_id = ? OR model_key_hash = ?) AND status = ?", modelKey, SHA256Hex(modelKey), CatalogStatusActive).
		First(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: load catalog model: %v", ErrMaaSUnavailable, err)
	}
	var prod ModelProduct
	if err := db.Where("id = ? AND status = ?", model.ProductID, CatalogStatusActive).First(&prod).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: load model product: %v", ErrMaaSUnavailable, err)
	}

	policy, err := findProjectModelPolicy(ctx, db, input.Principal.OrganizationID, input.Principal.ProjectID, model.ID)
	if err != nil {
		return nil, err
	}
	if policy == nil || policy.Status != PolicyStatusActive {
		return nil, fmt.Errorf("%w: model %q is not enabled for project", ErrForbidden, model.PublicModelID)
	}
	allowedSet, allowed := intersectPolicyWithKeyScope(policy, input.Principal, model.PublicID)
	target := OperationScenario{Operation: opName, Scenario: scenario}
	if !allowed {
		return nil, fmt.Errorf("%w: project key scope does not authorize model %q", ErrForbidden, model.PublicModelID)
	}
	if _, ok := allowedSet[target]; !ok {
		return nil, fmt.Errorf("%w: operation scenario (%s, %s) is not permitted by policy and key scope", ErrForbidden, opName, scenario)
	}

	if model.ActiveRevisionID <= 0 {
		return nil, fmt.Errorf("%w: model %q has no active published revision", ErrInvocationNotReady, model.PublicModelID)
	}
	var rev ModelRevision
	if err := db.Where("id = ? AND catalog_model_id = ?", model.ActiveRevisionID, model.ID).First(&rev).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: active revision not found", ErrInvocationNotReady)
		}
		return nil, fmt.Errorf("%w: load active revision: %v", ErrMaaSUnavailable, err)
	}
	if rev.Lifecycle != RevisionLifecyclePublished {
		return nil, fmt.Errorf("%w: active revision %s is in lifecycle %q", ErrInvocationNotReady, rev.PublicID, rev.Lifecycle)
	}
	validatedSchema, err := ValidateCapabilitySchema(rev.SchemaVersion, rev.CapabilitySchema)
	if err != nil || rev.SchemaHash != validatedSchema.SchemaHash {
		return nil, fmt.Errorf("%w: active revision %s capability schema is invalid", ErrInvocationNotReady, rev.PublicID)
	}
	if !slices.Contains(validatedSchema.OperationScenarios, target) {
		return nil, fmt.Errorf("%w: revision %s does not declare (%s, %s)", ErrInvocationNotReady, rev.PublicID, opName, scenario)
	}

	if rev.SalePriceRevisionID <= 0 {
		return nil, fmt.Errorf("%w: revision %s has no sale price revision", ErrPricingNotReady, rev.PublicID)
	}
	var saleRev PriceRevision
	if err := db.Where("id = ?", rev.SalePriceRevisionID).First(&saleRev).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: sale price revision %d not found", ErrPricingNotReady, rev.SalePriceRevisionID)
		}
		return nil, fmt.Errorf("%w: load sale price revision: %v", ErrMaaSUnavailable, err)
	}
	if saleRev.Kind != PriceKindSale || saleRev.Status != PriceStatusPublished {
		return nil, fmt.Errorf("%w: sale price revision %s is not published", ErrPricingNotReady, saleRev.PublicID)
	}

	nowUnix := s.currentTime().UTC().Unix()
	bindings, verifByBinding, err := loadRevisionBindingsAndVerifications(ctx, db, rev.ID)
	if err != nil {
		return nil, err
	}

	var (
		selectedBinding  *EndpointBinding
		selectedCostRev  *PriceRevision
		hadVerifiedRoute bool
	)
	for i := range bindings {
		b := bindings[i]
		if b.Status != BindingStatusActive {
			continue
		}
		declared, parseErr := UnmarshalOperationScenarios(b.OperationScenarios)
		if parseErr != nil || !slices.Contains(declared, target) {
			continue
		}
		if !hasValidTrustedEvidence(b, rev.SchemaHash, target, verifByBinding[b.ID], nowUnix) {
			continue
		}
		hadVerifiedRoute = true
		if b.CostPriceRevisionID <= 0 {
			continue
		}
		var costRev PriceRevision
		if err := db.Where("id = ?", b.CostPriceRevisionID).First(&costRev).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				continue
			}
			return nil, fmt.Errorf("%w: load cost price revision: %v", ErrMaaSUnavailable, err)
		}
		if costRev.Kind != PriceKindCost || costRev.Status != PriceStatusPublished {
			continue
		}
		selectedBinding = &b
		selectedCostRev = &costRev
		break
	}
	if selectedBinding == nil || selectedCostRev == nil {
		if hadVerifiedRoute {
			return nil, fmt.Errorf("%w: no active verified binding has a published cost price revision", ErrPricingNotReady)
		}
		return nil, fmt.Errorf("%w: no active binding with valid contract_test evidence for (%s, %s)", ErrInvocationNotReady, opName, scenario)
	}

	estimate, err := s.pricingSvc.EstimateOperation(ctx, EstimateInput{
		RevisionPublicID:         rev.PublicID,
		AllowUnpublished:         true,
		Operation:                opName,
		Scenario:                 scenario,
		EstimatedPromptTokens:    input.EstimatedPromptTokens,
		ExpectedCompletionTokens: input.ExpectedCompletionTokens,
		MaxTokens:                input.MaxTokens,
		CacheReadTokens:          input.CacheReadTokens,
		Headers:                  input.Headers,
		Body:                     input.Body,
	})
	if err != nil {
		return nil, err
	}
	if estimate.MaxChargeQuota <= 0 {
		return nil, fmt.Errorf("%w: computed max_charge_quota must be positive", ErrInvalidInput)
	}

	worstCostRes, err := s.pricingSvc.EvaluateExpressionQuota(selectedCostRev.Expression, UsageEstimateInput{
		PromptTokens:     estimate.BoundedPromptTokens,
		CompletionTokens: estimate.BoundedMaxOutTokens,
		CacheReadTokens:  input.CacheReadTokens,
		ContextLength:    estimate.BoundedPromptTokens,
		Headers:          input.Headers,
		Body:             input.Body,
		QuotaPerUnit:     effectiveQuotaPerUnit(selectedCostRev.QuotaPerUnit),
		RoundingMode:     selectedCostRev.RoundingMode,
		MinChargeQuota:   selectedCostRev.MinChargeQuota,
	})
	if err != nil {
		return nil, err
	}
	if worstCostRes.Clamped {
		return nil, fmt.Errorf("%w: worst-case cost estimate saturated safety boundary", ErrCostExposureExceeded)
	}

	maxCostPerOp := selectedBinding.MaxCostPerOperation
	if maxCostPerOp == 0 && selectedCostRev.MaxCostPerOperation > 0 {
		maxCostPerOp = selectedCostRev.MaxCostPerOperation
	}
	if maxCostPerOp > 0 {
		if err := s.pricingSvc.CheckCostExposure(0, 0, worstCostRes.Quota, maxCostPerOp); err != nil {
			return nil, err
		}
	}

	admissionSnapshotBytes, err := common.Marshal(map[string]any{
		"model_public_id":           model.PublicModelID,
		"revision_public_id":        rev.PublicID,
		"sale_price_revision_id":    saleRev.ID,
		"max_charge_quota":          estimate.MaxChargeQuota,
		"estimated_quota":           estimate.EstimatedQuota,
		"bounded_prompt_tokens":     estimate.BoundedPromptTokens,
		"bounded_max_output_tokens": estimate.BoundedMaxOutTokens,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: marshal admission snapshot: %v", ErrMaaSUnavailable, err)
	}

	op, replayed, err := s.opSvc.AdmitOperation(ctx, AdmitOperationInput{
		OrganizationID:     input.Principal.OrganizationID,
		ProjectID:          input.Principal.ProjectID,
		ProjectKeyID:       input.Principal.ProjectKeyID,
		ActorUserID:        input.Principal.ActorUserID,
		RootRequestID:      input.RootRequestID,
		RequestID:          input.RequestID,
		ParentRequestID:    input.ParentRequestID,
		ParentOperationID:  input.ParentOperationID,
		OperationType:      opName,
		Scenario:           scenario,
		RequestedModel:     model.PublicModelID,
		CatalogModelID:     model.ID,
		ResolvedRevisionID: rev.ID,
		SalePriceRevID:     saleRev.ID,
		PayloadHash:        payloadHash,
		MaxChargeQuota:     estimate.MaxChargeQuota,
		AdmissionSnapshot:  string(admissionSnapshotBytes),
		IdempotencyKey:     input.IdempotencyKey,
		IdempotencyTTL:     input.IdempotencyTTL,
	})
	if err != nil {
		return nil, err
	}

	if replayed {
		return s.loadReplayedAdmission(ctx, db, op, *estimate, *selectedBinding)
	}

	resTTL := input.ReservationTTL
	if resTTL <= 0 {
		resTTL = defaultLanguageReservationTTL
	}
	reserveBizKey := fmt.Sprintf("reserve:op:%d", op.ID)
	reservation, _, err := s.ledgerSvc.ReserveFunds(ctx, ReserveFundsInput{
		BusinessKey:    reserveBizKey,
		OrganizationID: op.OrganizationID,
		OperationID:    op.ID,
		AmountQuota:    estimate.MaxChargeQuota,
		ExpiresAt:      nowUnix + int64(resTTL.Seconds()),
		BudgetScopes:   input.BudgetScopes,
	})
	if err != nil {
		_ = s.compensateFailedAdmission(ctx, db, op, ErrorCode(err), "", "")
		return nil, err
	}

	costSnapshotBytes, err := common.Marshal(map[string]any{
		"cost_price_revision_id":        selectedCostRev.ID,
		"cost_price_revision_public_id": selectedCostRev.PublicID,
		"expression":                    selectedCostRev.Expression,
		"currency":                      selectedCostRev.Currency,
		"quota_per_unit":                effectiveQuotaPerUnit(selectedCostRev.QuotaPerUnit),
		"estimated_cost_quota":          worstCostRes.Quota,
	})
	if err != nil {
		if compErr := s.compensateFailedAdmission(
			ctx,
			db,
			op,
			ErrorCode(ErrMaaSUnavailable),
			fmt.Sprintf("release:op:%d:admit_abort", op.ID),
			"cost_snapshot_marshal_failed",
		); compErr != nil {
			return nil, compErr
		}
		return nil, fmt.Errorf("%w: marshal cost snapshot: %v", ErrMaaSUnavailable, err)
	}

	attempt, err := s.opSvc.CreateAttemptBeforeDispatch(ctx, CreateAttemptInput{
		OperationID:        op.ID,
		RetryNo:            0,
		FallbackNo:         0,
		BindingID:          selectedBinding.ID,
		ChannelID:          selectedBinding.ChannelID,
		CostPriceRevID:     selectedCostRev.ID,
		CredentialRef:      input.CredentialRef,
		EstimatedCostQuota: worstCostRes.Quota,
		CostSnapshot:       string(costSnapshotBytes),
		NextRunAt:          nowUnix,
	})
	if err != nil {
		if compErr := s.compensateFailedAdmission(
			ctx,
			db,
			op,
			ErrorCode(err),
			fmt.Sprintf("release:op:%d:attempt_failed", op.ID),
			"create_attempt_failed",
		); compErr != nil {
			return nil, compErr
		}
		return nil, err
	}

	var refreshedOp Operation
	if err := db.Where("id = ?", op.ID).First(&refreshedOp).Error; err == nil {
		op = &refreshedOp
	}

	return &AdmittedLanguageOperation{
		Operation:   *op,
		Attempt:     *attempt,
		Binding:     *selectedBinding,
		Reservation: *reservation,
		Estimate:    *estimate,
		Replayed:    false,
	}, nil
}

func (s *AdmissionService) loadReplayedAdmission(
	ctx context.Context,
	db *gorm.DB,
	op *Operation,
	estimate OperationEstimate,
	fallbackBinding EndpointBinding,
) (*AdmittedLanguageOperation, error) {
	var res FundReservation
	if err := db.WithContext(ctx).Where("operation_id = ?", op.ID).First(&res).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: replayed operation %s reservation is still in progress; retry shortly", ErrConflict, op.PublicID)
		}
		return nil, fmt.Errorf("%w: load replayed reservation: %v", ErrMaaSUnavailable, err)
	}
	var attempt OperationAttempt
	if err := db.WithContext(ctx).Where("operation_id = ?", op.ID).Order("attempt_no ASC").First(&attempt).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: replayed operation %s attempt is still in progress; retry shortly", ErrConflict, op.PublicID)
		}
		return nil, fmt.Errorf("%w: load replayed attempt: %v", ErrMaaSUnavailable, err)
	}
	binding := fallbackBinding
	if attempt.BindingID > 0 {
		var loadedBinding EndpointBinding
		if err := db.WithContext(ctx).Where("id = ?", attempt.BindingID).First(&loadedBinding).Error; err == nil {
			binding = loadedBinding
		}
	}
	return &AdmittedLanguageOperation{
		Operation:   *op,
		Attempt:     attempt,
		Binding:     binding,
		Reservation: res,
		Estimate:    estimate,
		Replayed:    true,
	}, nil
}

func (s *AdmissionService) compensateFailedAdmission(
	ctx context.Context,
	db *gorm.DB,
	op *Operation,
	errCode string,
	releaseBizKey string,
	releaseReason string,
) error {
	nowUnix := s.currentTime().UTC().Unix()
	if releaseBizKey != "" {
		if _, _, relErr := s.ledgerSvc.ReleaseReservation(ctx, ReleaseReservationInput{
			BusinessKey:    releaseBizKey,
			OrganizationID: op.OrganizationID,
			OperationID:    op.ID,
			Reason:         releaseReason,
		}); relErr != nil {
			_ = db.WithContext(ctx).Model(&Operation{}).
				Where("id = ?", op.ID).
				Updates(map[string]any{
					"execution_state": ExecStateFailed,
					"funding_state":   FundingStateReconciliationRequired,
					"error_code":      errCode,
					"version":         gorm.Expr("version + 1"),
					"updated_at":      nowUnix,
				}).Error
			return fmt.Errorf("%w: failed to release reservation for operation %d: %v", ErrReconciliationRequired, op.ID, relErr)
		}
	}
	if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&Operation{}).
			Where("id = ?", op.ID).
			Updates(map[string]any{
				"execution_state": ExecStateFailed,
				"funding_state":   FundingStateReleased,
				"error_code":      errCode,
				"version":         gorm.Expr("version + 1"),
				"updated_at":      nowUnix,
			}).Error; err != nil {
			return err
		}
		return tx.Where("operation_id = ?", op.ID).Delete(&IdempotencyKey{}).Error
	}); err != nil {
		return fmt.Errorf("%w: compensate failed admission for operation %d: %v", ErrMaaSUnavailable, op.ID, err)
	}
	return nil
}

// SettleLanguageOperation atomically settles the reservation (or debits available_quota when
// the reservation expired during a long-running operation), updates the Operation to terminal
// state, completes the attempt with its cost charge, and appends the normalized UsageEvent
// inside a single database transaction following global lock order:
// BillingAccount -> FundReservation -> BudgetPeriod -> Operation -> OperationAttempt.
func (s *AdmissionService) SettleLanguageOperation(ctx context.Context, input SettleLanguageInput) (*SettledLanguageOperation, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if input.OrganizationID <= 0 || input.OperationID <= 0 || input.AttemptID <= 0 {
		return nil, fmt.Errorf("%w: organization_id, operation_id, and attempt_id are required", ErrInvalidInput)
	}
	if input.PromptTokens < 0 || input.CompletionTokens < 0 || input.ContextLength < 0 ||
		input.CacheReadTokens < 0 || input.CacheCreationTokens < 0 || input.CacheCreation1h < 0 || input.CacheCreation12h < 0 ||
		input.ImageInputTokens < 0 || input.ImageCacheTokens < 0 || input.ImageOutputTokens < 0 ||
		input.AudioInputTokens < 0 || input.AudioOutputTokens < 0 ||
		input.LatencyMs < 0 || input.TTFTMs < 0 {
		return nil, fmt.Errorf("%w: token counts and latencies must be non-negative", ErrInvalidInput)
	}

	var op Operation
	if err := db.Where("id = ? AND organization_id = ?", input.OperationID, input.OrganizationID).First(&op).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: load operation: %v", ErrMaaSUnavailable, err)
	}
	alreadySettled := op.ExecutionState == ExecStateSucceeded &&
		(op.FundingState == FundingStateSettled || op.FundingState == FundingStateReconciliationRequired)
	if !alreadySettled {
		if slices.Contains(validTerminalExecStates, op.ExecutionState) {
			return nil, fmt.Errorf("%w: operation %d is already in terminal state %s", ErrConflict, op.ID, op.ExecutionState)
		}
		if input.ExpectedVersion > 0 && op.Version != input.ExpectedVersion {
			return nil, ErrVersionConflict
		}
	}
	var attempt OperationAttempt
	if err := db.Where("id = ? AND operation_id = ?", input.AttemptID, op.ID).First(&attempt).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: load attempt: %v", ErrMaaSUnavailable, err)
	}

	var saleRev PriceRevision
	if err := db.Where("id = ?", op.SalePriceRevID).First(&saleRev).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrPricingNotReady
		}
		return nil, fmt.Errorf("%w: load sale price revision: %v", ErrMaaSUnavailable, err)
	}
	var costRev PriceRevision
	if err := db.Where("id = ?", attempt.CostPriceRevID).First(&costRev).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrPricingNotReady
		}
		return nil, fmt.Errorf("%w: load cost price revision: %v", ErrMaaSUnavailable, err)
	}

	contextLen := input.ContextLength
	if contextLen <= 0 {
		contextLen = input.PromptTokens
	}

	usagePayloadBytes, err := common.Marshal(map[string]any{
		"prompt_tokens":         input.PromptTokens,
		"completion_tokens":     input.CompletionTokens,
		"context_length":        contextLen,
		"cache_read_tokens":     input.CacheReadTokens,
		"cache_creation_tokens": input.CacheCreationTokens,
		"cache_creation_1h":     input.CacheCreation1h,
		"cache_creation_12h":    input.CacheCreation12h,
		"image_input_tokens":    input.ImageInputTokens,
		"image_cache_tokens":    input.ImageCacheTokens,
		"image_output_tokens":   input.ImageOutputTokens,
		"audio_input_tokens":    input.AudioInputTokens,
		"audio_output_tokens":   input.AudioOutputTokens,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: marshal usage snapshot: %v", ErrMaaSUnavailable, err)
	}
	usageSnapshot := string(usagePayloadBytes)

	baseUsage := UsageEstimateInput{
		PromptTokens:        input.PromptTokens,
		CompletionTokens:    input.CompletionTokens,
		ContextLength:       contextLen,
		CacheReadTokens:     input.CacheReadTokens,
		CacheCreationTokens: input.CacheCreationTokens,
		CacheCreation1h:     input.CacheCreation1h,
		CacheCreation12h:    input.CacheCreation12h,
		ImageInputTokens:    input.ImageInputTokens,
		ImageCacheTokens:    input.ImageCacheTokens,
		ImageOutputTokens:   input.ImageOutputTokens,
		AudioInputTokens:    input.AudioInputTokens,
		AudioOutputTokens:   input.AudioOutputTokens,
		Headers:             input.Headers,
		Body:                input.Body,
	}

	costUsage := baseUsage
	costUsage.QuotaPerUnit = effectiveQuotaPerUnit(costRev.QuotaPerUnit)
	costUsage.RoundingMode = costRev.RoundingMode
	costUsage.MinChargeQuota = costRev.MinChargeQuota
	costEval, err := s.pricingSvc.EvaluateExpressionQuota(costRev.Expression, costUsage)
	if err != nil {
		return nil, err
	}

	saleUsage := baseUsage
	saleUsage.QuotaPerUnit = effectiveQuotaPerUnit(saleRev.QuotaPerUnit)
	saleUsage.RoundingMode = saleRev.RoundingMode
	saleUsage.MinChargeQuota = saleRev.MinChargeQuota
	saleEval, err := s.pricingSvc.EvaluateExpressionQuota(saleRev.Expression, saleUsage)
	if err != nil {
		return nil, err
	}

	// Cap actual sale charge at op.MaxChargeQuota so customer capture never exceeds the reservation.
	captureQuota := min(saleEval.Quota, op.MaxChargeQuota)
	if captureQuota < 0 {
		captureQuota = 0
	}

	confidence := strings.TrimSpace(input.Confidence)
	if confidence == "" {
		confidence = ChargeConfidenceConfirmed
	}

	costPriceSnapshotBytes, err := common.Marshal(map[string]any{
		"price_revision_id":        costRev.ID,
		"price_revision_public_id": costRev.PublicID,
		"expression":               costRev.Expression,
		"currency":                 costRev.Currency,
		"quota_per_unit":           effectiveQuotaPerUnit(costRev.QuotaPerUnit),
		"tier_name":                costEval.TierName,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: marshal cost price snapshot: %v", ErrMaaSUnavailable, err)
	}
	salePriceSnapshotBytes, err := common.Marshal(map[string]any{
		"price_revision_id":        saleRev.ID,
		"price_revision_public_id": saleRev.PublicID,
		"expression":               saleRev.Expression,
		"currency":                 saleRev.Currency,
		"quota_per_unit":           effectiveQuotaPerUnit(saleRev.QuotaPerUnit),
		"tier_name":                saleEval.TierName,
		"raw_sale_quota":           saleEval.Quota,
		"capped_to_max_charge":     saleEval.Quota > op.MaxChargeQuota,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: marshal sale price snapshot: %v", ErrMaaSUnavailable, err)
	}

	httpStatus := input.HTTPStatus
	if httpStatus == 0 {
		httpStatus = 200
	}
	completeAttemptIn := CompleteAttemptInput{
		AttemptID:         attempt.ID,
		SubmitState:       AttemptSubmitSucceeded,
		ProviderRequestID: input.ProviderRequestID,
		ProviderTaskID:    input.ProviderTaskID,
		ActualCostQuota:   costEval.Quota,
		HTTPStatus:        httpStatus,
		Billable:          true,
		UsageSnapshot:     usageSnapshot,
		PriceSnapshot:     string(costPriceSnapshotBytes),
		Currency:          costRev.Currency,
		Confidence:        confidence,
	}

	usageSource := strings.TrimSpace(input.UsageSource)
	if usageSource == "" {
		usageSource = UsageSourceUpstream
	}
	usageEventKey := strings.TrimSpace(input.UsageEventKey)
	if usageEventKey == "" {
		usageEventKey = fmt.Sprintf("usage:op:%d:attempt:%d", op.ID, attempt.ID)
	}
	usageCompleteness := strings.TrimSpace(input.UsageCompleteness)
	if usageCompleteness == "" {
		usageCompleteness = UsageCompletenessComplete
	}
	usageEvt, err := validateUsageEventInput(RecordUsageEventInput{
		OperationID:     op.ID,
		AttemptID:       attempt.ID,
		Source:          usageSource,
		EventKey:        usageEventKey,
		EvidenceRef:     input.UsageEvidenceRef,
		NormalizedUsage: usageSnapshot,
		Completeness:    usageCompleteness,
	})
	if err != nil {
		return nil, err
	}

	settleBizKey := fmt.Sprintf("settle:op:%d", op.ID)
	outboxEventKey := "maas.billing.settled:" + settleBizKey
	settleIn := SettleReservationInput{
		BusinessKey:     settleBizKey,
		OrganizationID:  op.OrganizationID,
		ProjectID:       op.ProjectID,
		OperationID:     op.ID,
		AttemptID:       attempt.ID,
		PriceRevisionID: saleRev.ID,
		CaptureQuota:    captureQuota,
		UsageSnapshot:   usageSnapshot,
		PriceSnapshot:   string(salePriceSnapshotBytes),
		Confidence:      confidence,
		EmitOutboxEvent: true,
		OutboxEventKey:  outboxEventKey,
	}
	preparedSettle, err := prepareSettleReservationInput(settleIn)
	if err != nil {
		return nil, err
	}

	nowUnix := s.currentTime().UTC().Unix()
	var settledResult SettledLanguageOperation
	for txAttempt := range 2 {
		err = db.Transaction(func(tx *gorm.DB) error {
			// 1. Settle reservation (locks BillingAccount -> FundReservation -> BudgetPeriod).
			res, billingOp, saleCharge, outboxEvt, txErr := s.ledgerSvc.settleReservationTx(tx, settleIn, preparedSettle, nowUnix)
			if txErr != nil {
				return txErr
			}

			// 2. Lock Operation and transition to terminal state (strictly after BudgetPeriod).
			var lockedOp Operation
			if err := lockForUpdate(tx).Where("id = ? AND organization_id = ?", op.ID, input.OrganizationID).First(&lockedOp).Error; err != nil {
				return fmt.Errorf("%w: load operation for settled transition: %v", ErrMaaSUnavailable, err)
			}
			opAlreadySettled := lockedOp.ExecutionState == ExecStateSucceeded &&
				(lockedOp.FundingState == FundingStateSettled || lockedOp.FundingState == FundingStateReconciliationRequired)
			if !opAlreadySettled {
				if slices.Contains(validTerminalExecStates, lockedOp.ExecutionState) {
					return fmt.Errorf("%w: operation %d is already in terminal state %s", ErrConflict, lockedOp.ID, lockedOp.ExecutionState)
				}
				if input.ExpectedVersion > 0 && lockedOp.Version != input.ExpectedVersion {
					return ErrVersionConflict
				}
				fundingState := FundingStateSettled
				if billingOp.UncoveredQuota > 0 {
					fundingState = FundingStateReconciliationRequired
				}
				updateRes := tx.Model(&Operation{}).
					Where("id = ? AND version = ?", lockedOp.ID, lockedOp.Version).
					Updates(map[string]any{
						"execution_state": ExecStateSucceeded,
						"delivery_state":  DeliveryStateReady,
						"funding_state":   fundingState,
						"latency_ms":      input.LatencyMs,
						"ttft_ms":         input.TTFTMs,
						"version":         lockedOp.Version + 1,
						"updated_at":      nowUnix,
					})
				if updateRes.Error != nil {
					return fmt.Errorf("%w: mark operation settled: %v", ErrMaaSUnavailable, updateRes.Error)
				}
				if updateRes.RowsAffected == 0 {
					return ErrVersionConflict
				}
				lockedOp.ExecutionState = ExecStateSucceeded
				lockedOp.DeliveryState = DeliveryStateReady
				lockedOp.FundingState = fundingState
				lockedOp.LatencyMs = input.LatencyMs
				lockedOp.TTFTMs = input.TTFTMs
				lockedOp.Version++
				lockedOp.UpdatedAt = nowUnix
			}

			// 3. Complete OperationAttempt and append cost ChargeRecord on the same tx.
			completedAttempt, costCharge, txErr := completeAttemptTx(tx, &lockedOp, completeAttemptIn, nowUnix)
			if txErr != nil {
				return txErr
			}

			// 4. Append UsageEvent idempotently on the same tx.
			usageEvent, txErr := recordUsageEventTx(tx, usageEvt, nowUnix)
			if txErr != nil {
				return txErr
			}

			var outboxVal OutboxEvent
			if outboxEvt != nil {
				outboxVal = *outboxEvt
			}

			settledResult = SettledLanguageOperation{
				Operation:       lockedOp,
				Attempt:         *completedAttempt,
				UsageEvent:      *usageEvent,
				Reservation:     *res,
				SaleCharge:      *saleCharge,
				CostCharge:      costCharge,
				BillingOp:       *billingOp,
				OutboxEvent:     outboxVal,
				CapturedQuota:   billingOp.AppliedQuota,
				ReleasedQuota:   res.ReleasedQuota,
				ActualCostQuota: costEval.Quota,
			}
			return nil
		})
		if err == nil {
			return &settledResult, nil
		}
		if txAttempt == 0 && isUniqueConstraintError(err) {
			continue
		}
		return nil, err
	}
	return &settledResult, nil
}

func completeAttemptTx(tx *gorm.DB, op *Operation, input CompleteAttemptInput, now int64) (*OperationAttempt, *ChargeRecord, error) {
	submitState := strings.TrimSpace(input.SubmitState)
	if input.AttemptID <= 0 || !slices.Contains(validAttemptCompleteStates, submitState) {
		return nil, nil, fmt.Errorf("%w: valid attempt_id and submit_state are required", ErrInvalidInput)
	}
	if input.ActualCostQuota < 0 || input.HTTPStatus < 0 {
		return nil, nil, fmt.Errorf("%w: actual_cost_quota and http_status must be non-negative", ErrInvalidInput)
	}
	if len(input.ErrorMessage) > maxOperationTextBytes {
		return nil, nil, fmt.Errorf("%w: error_message exceeds %d bytes", ErrInvalidInput, maxOperationTextBytes)
	}
	if err := validateOptionalJSONText("usage_snapshot", input.UsageSnapshot); err != nil {
		return nil, nil, err
	}
	if err := validateOptionalJSONText("price_snapshot", input.PriceSnapshot); err != nil {
		return nil, nil, err
	}

	confidence := strings.TrimSpace(input.Confidence)
	if confidence == "" {
		confidence = ChargeConfidenceConfirmed
	} else if !IsValidChargeConfidence(confidence) {
		return nil, nil, fmt.Errorf("%w: invalid charge confidence %q", ErrInvalidInput, confidence)
	}

	currency := strings.TrimSpace(input.Currency)
	if currency == "" {
		currency = "USD"
	}

	var attempt OperationAttempt
	if err := lockForUpdate(tx).Where("id = ?", input.AttemptID).First(&attempt).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, fmt.Errorf("%w: load operation attempt: %v", ErrMaaSUnavailable, err)
	}

	if attempt.SubmitState == AttemptSubmitSucceeded || attempt.SubmitState == AttemptSubmitFailed {
		if attempt.SubmitState != submitState || attempt.ActualCostQuota != input.ActualCostQuota {
			return nil, nil, fmt.Errorf("%w: attempt %d is already in terminal state %s", ErrConflict, attempt.ID, attempt.SubmitState)
		}
		var charge *ChargeRecord
		if input.Billable || attempt.ActualCostQuota > 0 {
			bizKey := fmt.Sprintf("cost:op:%d:attempt:%d", attempt.OperationID, attempt.AttemptNo)
			var existingCharge ChargeRecord
			if err := tx.Where("business_key = ?", bizKey).First(&existingCharge).Error; err == nil {
				charge = &existingCharge
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, nil, fmt.Errorf("%w: lookup cost charge record: %v", ErrMaaSUnavailable, err)
			}
		}
		return &attempt, charge, nil
	}

	providerReqID := strings.TrimSpace(input.ProviderRequestID)
	providerTaskID := strings.TrimSpace(input.ProviderTaskID)
	if err := tx.Model(&OperationAttempt{}).
		Where("id = ?", attempt.ID).
		Updates(map[string]any{
			"submit_state":        submitState,
			"provider_request_id": providerReqID,
			"provider_task_id":    providerTaskID,
			"actual_cost_quota":   input.ActualCostQuota,
			"http_status":         input.HTTPStatus,
			"error_message":       input.ErrorMessage,
			"updated_at":          now,
		}).Error; err != nil {
		return nil, nil, fmt.Errorf("%w: update operation attempt: %v", ErrMaaSUnavailable, err)
	}
	attempt.SubmitState = submitState
	attempt.ProviderRequestID = providerReqID
	attempt.ProviderTaskID = providerTaskID
	attempt.ActualCostQuota = input.ActualCostQuota
	attempt.HTTPStatus = input.HTTPStatus
	attempt.ErrorMessage = input.ErrorMessage
	attempt.UpdatedAt = now

	if !input.Billable && input.ActualCostQuota == 0 {
		return &attempt, nil, nil
	}

	bizKey := fmt.Sprintf("cost:op:%d:attempt:%d", attempt.OperationID, attempt.AttemptNo)
	var existingCharge ChargeRecord
	if err := tx.Where("business_key = ?", bizKey).First(&existingCharge).Error; err == nil {
		return &attempt, &existingCharge, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, fmt.Errorf("%w: lookup cost charge record: %v", ErrMaaSUnavailable, err)
	}

	chargePubID, err := NewPublicID(chargePublicIDPrefix)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: generate charge public id: %v", ErrMaaSUnavailable, err)
	}
	priceSnapshot := input.PriceSnapshot
	if priceSnapshot == "" {
		priceSnapshot = attempt.CostSnapshot
	}

	record := ChargeRecord{
		PublicID:        chargePubID,
		BusinessKey:     bizKey,
		RecordType:      ChargeTypeCost,
		OrganizationID:  op.OrganizationID,
		ProjectID:       op.ProjectID,
		OperationID:     attempt.OperationID,
		AttemptID:       attempt.ID,
		PriceRevisionID: attempt.CostPriceRevID,
		UsageSnapshot:   input.UsageSnapshot,
		PriceSnapshot:   priceSnapshot,
		AmountQuota:     input.ActualCostQuota,
		Currency:        currency,
		Confidence:      confidence,
		CorrectionOfID:  0,
		CreatedAt:       now,
	}
	if err := tx.Create(&record).Error; err != nil {
		return nil, nil, fmt.Errorf("%w: create cost charge record: %w", ErrMaaSUnavailable, err)
	}
	return &attempt, &record, nil
}

func recordUsageEventTx(tx *gorm.DB, evt UsageEvent, now int64) (*UsageEvent, error) {
	var existing UsageEvent
	if err := tx.Where("event_key = ?", evt.EventKey).First(&existing).Error; err == nil {
		return &existing, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("%w: lookup usage event: %v", ErrMaaSUnavailable, err)
	}
	evt.CreatedAt = now
	if err := tx.Create(&evt).Error; err != nil {
		return nil, fmt.Errorf("%w: create usage event: %w", ErrMaaSUnavailable, err)
	}
	return &evt, nil
}

// FailAndReleaseLanguageOperation records the failed attempt (including any billable
// provider failure cost), releases the customer's fund reservation, and transitions
// the operation to ExecStateFailed / FundingStateReleased.
func (s *AdmissionService) FailAndReleaseLanguageOperation(ctx context.Context, input FailLanguageInput) error {
	db, err := s.requireDB(ctx)
	if err != nil {
		return err
	}
	if input.OrganizationID <= 0 || input.OperationID <= 0 || input.AttemptID <= 0 {
		return fmt.Errorf("%w: organization_id, operation_id, and attempt_id are required", ErrInvalidInput)
	}
	if input.ActualCostQuota < 0 || input.LatencyMs < 0 || input.TTFTMs < 0 {
		return fmt.Errorf("%w: actual_cost_quota and latencies must be non-negative", ErrInvalidInput)
	}

	var op Operation
	if err := db.Where("id = ? AND organization_id = ?", input.OperationID, input.OrganizationID).First(&op).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotFound
		}
		return fmt.Errorf("%w: load operation: %v", ErrMaaSUnavailable, err)
	}
	if slices.Contains(validTerminalExecStates, op.ExecutionState) {
		return fmt.Errorf("%w: operation %d is already in terminal state %s", ErrConflict, op.ID, op.ExecutionState)
	}
	if input.ExpectedVersion > 0 && op.Version != input.ExpectedVersion {
		return ErrVersionConflict
	}

	var attempt OperationAttempt
	if err := db.Where("id = ? AND operation_id = ?", input.AttemptID, op.ID).First(&attempt).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotFound
		}
		return fmt.Errorf("%w: load attempt: %v", ErrMaaSUnavailable, err)
	}

	submitState := strings.TrimSpace(input.SubmitState)
	if submitState == "" {
		submitState = AttemptSubmitFailed
	}
	_, _, err = s.opSvc.CompleteAttempt(ctx, CompleteAttemptInput{
		AttemptID:         attempt.ID,
		SubmitState:       submitState,
		ProviderRequestID: input.ProviderRequestID,
		ProviderTaskID:    input.ProviderTaskID,
		ActualCostQuota:   input.ActualCostQuota,
		HTTPStatus:        input.HTTPStatus,
		ErrorMessage:      input.ErrorMessage,
		Billable:          input.BillableFailure || input.ActualCostQuota > 0,
		UsageSnapshot:     input.UsageSnapshot,
	})
	if err != nil {
		return err
	}

	releaseReason := strings.TrimSpace(input.ReleaseReason)
	if releaseReason == "" {
		releaseReason = "operation_failed"
	}
	if _, _, err := s.ledgerSvc.ReleaseReservation(ctx, ReleaseReservationInput{
		BusinessKey:    fmt.Sprintf("release:op:%d", op.ID),
		OrganizationID: op.OrganizationID,
		OperationID:    op.ID,
		Reason:         releaseReason,
	}); err != nil {
		return err
	}

	nowUnix := s.currentTime().UTC().Unix()
	errCode := strings.TrimSpace(input.ErrorCode)
	return db.Transaction(func(tx *gorm.DB) error {
		var lockedOp Operation
		if err := lockForUpdate(tx).Where("id = ?", op.ID).First(&lockedOp).Error; err != nil {
			return fmt.Errorf("%w: load operation for failure transition: %v", ErrMaaSUnavailable, err)
		}
		if slices.Contains(validTerminalExecStates, lockedOp.ExecutionState) {
			return fmt.Errorf("%w: operation %d is already in terminal state %s", ErrConflict, lockedOp.ID, lockedOp.ExecutionState)
		}
		if input.ExpectedVersion > 0 && lockedOp.Version != input.ExpectedVersion {
			return ErrVersionConflict
		}
		res := tx.Model(&Operation{}).
			Where("id = ? AND version = ?", lockedOp.ID, lockedOp.Version).
			Updates(map[string]any{
				"execution_state": ExecStateFailed,
				"funding_state":   FundingStateReleased,
				"latency_ms":      input.LatencyMs,
				"ttft_ms":         input.TTFTMs,
				"error_code":      errCode,
				"version":         lockedOp.Version + 1,
				"updated_at":      nowUnix,
			})
		if res.Error != nil {
			return fmt.Errorf("%w: update failed operation: %v", ErrMaaSUnavailable, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrVersionConflict
		}
		return nil
	})
}
