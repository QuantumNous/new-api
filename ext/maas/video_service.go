package maas

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	// MaxVideoDurationSeconds matches relaycommon.MaxTaskDurationSeconds and strictly bounds
	// billable video duration quantities (in seconds).
	MaxVideoDurationSeconds = 300

	// OutboxEventTypeVideoJobSubmit identifies transactional outbox events that submit
	// admitted async P4 video jobs to upstream providers.
	OutboxEventTypeVideoJobSubmit = "maas.job.video.submit"
	// OutboxEventTypeVideoJobCancel identifies transactional outbox events that request
	// upstream cancellation of an active video job.
	OutboxEventTypeVideoJobCancel = "maas.job.video.cancel"

	// Admin outcome_unknown reconciliation decisions.
	ReconcileDecisionConfirmFailedRelease   = "confirm_failed_release"
	ReconcileDecisionConfirmSucceededSettle = "confirm_succeeded_settle"

	defaultVideoReservationTTL = 30 * time.Minute
	defaultVideoJobMaxTries    = 5
	maxAsyncVideoJobBodyBytes  = 56 * 1024
)

type videoJobSubmitOutboxPayload struct {
	OperationID     int64    `json:"operation_id"`
	AttemptID       int64    `json:"attempt_id"`
	OrganizationID  int64    `json:"organization_id"`
	ProjectID       int64    `json:"project_id"`
	BindingID       int64    `json:"binding_id"`
	ChannelID       int      `json:"channel_id"`
	UpstreamModel   string   `json:"upstream_model"`
	Operation       string   `json:"operation"`
	Scenario        string   `json:"scenario"`
	DurationSeconds int      `json:"duration_seconds"`
	InputAssetIDs   []string `json:"input_asset_ids,omitempty"`
	IdempotencyKey  string   `json:"idempotency_key,omitempty"`
	RequestBody     string   `json:"request_body,omitempty"`
}

type videoJobCancelOutboxPayload struct {
	OperationID    int64  `json:"operation_id"`
	AttemptID      int64  `json:"attempt_id"`
	OrganizationID int64  `json:"organization_id"`
	ProjectID      int64  `json:"project_id"`
	BindingID      int64  `json:"binding_id"`
	ChannelID      int    `json:"channel_id"`
	UpstreamModel  string `json:"upstream_model,omitempty"`
	ProviderTaskID string `json:"provider_task_id,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

// AdmitVideoInput defines parameters for admitting a P4 video generation operation.
type AdmitVideoInput struct {
	Principal         MaaSPrincipal
	ModelID           string
	Operation         string
	Scenario          string
	RequestID         string
	RootRequestID     string
	ParentRequestID   string
	PayloadHash       string
	IdempotencyKey    string
	DurationSeconds   int
	InputAssetIDs     []string
	Headers           map[string]string
	Body              []byte
	Async             bool
	ParentOperationID int64
	RetryNo           int
}

// SettleVideoInput defines parameters for settling a completed P4 video operation.
type SettleVideoInput struct {
	OrganizationID        int64
	OperationID           int64
	AttemptID             int64
	ExpectedVersion       int
	ProviderRequestID     string
	HTTPStatus            int
	LatencyMs             int64
	ActualDurationSeconds int
	OutputURLs            []string
	Headers               map[string]string
	Body                  []byte
}

// CancelJobInput defines parameters for requesting cancellation of an active job.
type CancelJobInput struct {
	OrganizationID int64
	ProjectID      int64
	ProjectKeyID   int64
	JobPublicID    string
	Reason         string
}

// RetryJobInput defines parameters for retrying a confirmed failed or cancelled job
// as a newly linked operation.
type RetryJobInput struct {
	Principal      MaaSPrincipal
	JobPublicID    string
	IdempotencyKey string
	RequestID      string
}

// ReconcileOutcomeUnknownInput defines parameters for admin reconciliation of an
// outcome_unknown operation after verifying upstream evidence.
type ReconcileOutcomeUnknownInput struct {
	OperationPublicID     string
	Decision              string
	EvidenceNote          string
	ActualDurationSeconds int
	OutputURLs            []string
	ActorUserID           int64
}

// AdmitVideoOperation validates principal/policy/key-scope authorization, bounds DurationSeconds
// (1..MaxVideoDurationSeconds, or -1 vendor-chosen which reserves MaxVideoDurationSeconds),
// verifies and locks input assets, evaluates task-usage pricing, reserves funds (30m TTL),
// persists Operation + Attempt #1 + input OperationAsset links, and enqueues
// OutboxEventTypeVideoJobSubmit in the same finalization transaction.
func (s *JobService) AdmitVideoOperation(ctx context.Context, input AdmitVideoInput) (*AdmittedLanguageOperation, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}

	if err := verifyImageInvokePrincipal(ctx, db, input.Principal); err != nil {
		return nil, err
	}

	opName := strings.TrimSpace(input.Operation)
	if !isVideoOperation(opName) {
		return nil, fmt.Errorf("%w: operation %q is not ready for P4 video admission", ErrInvocationNotReady, opName)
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
	if input.ParentOperationID < 0 || input.RetryNo < 0 {
		return nil, fmt.Errorf("%w: parent_operation_id and retry_no must be non-negative", ErrInvalidInput)
	}
	idemKey := strings.TrimSpace(input.IdempotencyKey)
	if input.Async && idemKey == "" {
		return nil, fmt.Errorf("%w: idempotency_key is required for async video jobs", ErrInvalidInput)
	}
	if input.Async && len(input.Body) > maxAsyncVideoJobBodyBytes {
		return nil, fmt.Errorf("%w: async video job request body exceeds %d bytes", ErrInvalidInput, maxAsyncVideoJobBodyBytes)
	}

	var reservedSec int
	switch {
	case input.DurationSeconds == -1:
		// Vendor-chosen duration must reserve the model's maximum allowed duration per billing rules.
		reservedSec = MaxVideoDurationSeconds
	case input.DurationSeconds >= 1 && input.DurationSeconds <= MaxVideoDurationSeconds:
		reservedSec = input.DurationSeconds
	default:
		return nil, fmt.Errorf("%w: duration_seconds %d must be between 1 and %d (or -1 for vendor-chosen)", ErrInvalidInput, input.DurationSeconds, MaxVideoDurationSeconds)
	}

	nowUnix := s.currentTime().UTC().Unix()
	orderedInputAssetIDs, err := normalizeInputAssetIDs(input.InputAssetIDs)
	if err != nil {
		return nil, err
	}
	if len(orderedInputAssetIDs) > 0 {
		if _, err := loadAndValidateInputAssets(db, input.Principal.OrganizationID, input.Principal.ProjectID, orderedInputAssetIDs, nowUnix, false); err != nil {
			return nil, err
		}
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
	target := OperationScenario{Operation: opName, Scenario: scenario}
	if input.Principal.IsProjectKey() {
		allowedSet, allowed := intersectPolicyWithKeyScope(policy, input.Principal, model.PublicID)
		if !allowed {
			return nil, fmt.Errorf("%w: project key scope does not authorize model %q", ErrForbidden, model.PublicModelID)
		}
		if _, ok := allowedSet[target]; !ok {
			return nil, fmt.Errorf("%w: operation scenario (%s, %s) is not permitted by policy and key scope", ErrForbidden, opName, scenario)
		}
	} else {
		policyScenarios, parseErr := policy.ParseOperationScenarios()
		if parseErr != nil || !slices.Contains(policyScenarios, target) {
			return nil, fmt.Errorf("%w: operation scenario (%s, %s) is not permitted by project policy", ErrForbidden, opName, scenario)
		}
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

	taskUsage := map[string]any{
		"seconds":       float64(reservedSec),
		"video_seconds": float64(reservedSec),
	}
	saleEval, err := s.pricingSvc.EvaluateExpressionQuota(saleRev.Expression, UsageEstimateInput{
		Headers:          input.Headers,
		Body:             input.Body,
		TaskUsage:        taskUsage,
		TaskUsageBilling: true,
		QuotaPerUnit:     effectiveQuotaPerUnit(saleRev.QuotaPerUnit),
		RoundingMode:     saleRev.RoundingMode,
		MinChargeQuota:   saleRev.MinChargeQuota,
	})
	if err != nil {
		return nil, err
	}
	if saleEval.Clamped {
		return nil, fmt.Errorf("%w: estimated video quota saturated int32 safety boundary", ErrInvalidInput)
	}
	if saleEval.Quota <= 0 {
		return nil, fmt.Errorf("%w: computed max_charge_quota must be positive", ErrInvalidInput)
	}
	estimate := &OperationEstimate{
		ModelPublicID:          model.PublicModelID,
		RevisionPublicID:       rev.PublicID,
		SalePriceRevisionID:    saleRev.ID,
		SalePriceRevisionPubID: saleRev.PublicID,
		ExpressionVersion:      saleRev.ExpressionVersion,
		Currency:               saleRev.Currency,
		QuotaPerUnit:           effectiveQuotaPerUnit(saleRev.QuotaPerUnit),
		EstimatedQuota:         saleEval.Quota,
		MaxChargeQuota:         saleEval.Quota,
		EstimatedTier:          saleEval.TierName,
		MaxChargeTier:          saleEval.TierName,
		Assumptions:            []string{fmt.Sprintf("reserved_duration_seconds=%d", reservedSec)},
	}

	worstCostRes, err := s.pricingSvc.EvaluateExpressionQuota(selectedCostRev.Expression, UsageEstimateInput{
		Headers:          input.Headers,
		Body:             input.Body,
		TaskUsage:        taskUsage,
		TaskUsageBilling: true,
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
		"model_public_id":            model.PublicModelID,
		"revision_public_id":         rev.PublicID,
		"sale_price_revision_id":     saleRev.ID,
		"max_charge_quota":           estimate.MaxChargeQuota,
		"estimated_quota":            estimate.EstimatedQuota,
		"requested_duration_seconds": input.DurationSeconds,
		"reserved_duration_seconds":  reservedSec,
		"retry_no":                   input.RetryNo,
		"input_asset_ids":            orderedInputAssetIDs,
		"async":                      input.Async,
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
		IdempotencyKey:     idemKey,
	})
	if err != nil {
		return nil, err
	}

	if replayed {
		return s.loadReplayedAdmission(ctx, db, op, *estimate, *selectedBinding)
	}

	reserveBizKey := fmt.Sprintf("reserve:op:%d", op.ID)
	reservation, _, err := s.ledgerSvc.ReserveFunds(ctx, ReserveFundsInput{
		BusinessKey:    reserveBizKey,
		OrganizationID: op.OrganizationID,
		OperationID:    op.ID,
		AmountQuota:    estimate.MaxChargeQuota,
		ExpiresAt:      nowUnix + int64(defaultVideoReservationTTL.Seconds()),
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
		"reserved_duration_seconds":     reservedSec,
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
		RetryNo:            input.RetryNo,
		FallbackNo:         0,
		BindingID:          selectedBinding.ID,
		ChannelID:          selectedBinding.ChannelID,
		CostPriceRevID:     selectedCostRev.ID,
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

	if len(orderedInputAssetIDs) > 0 || input.Async {
		if finalizeErr := db.Transaction(func(tx *gorm.DB) error {
			if len(orderedInputAssetIDs) > 0 {
				lockedAssets, err := loadAndValidateInputAssets(tx, input.Principal.OrganizationID, input.Principal.ProjectID, orderedInputAssetIDs, nowUnix, true)
				if err != nil {
					return err
				}
				for pos, asset := range lockedAssets {
					if err := s.assetSvc.AttachOperationAssetTx(tx, op.ID, asset.ID, OperationAssetRoleInput, pos, attempt.ID); err != nil {
						return err
					}
				}
			}
			if input.Async {
				submitPayloadBytes, err := common.Marshal(videoJobSubmitOutboxPayload{
					OperationID:     op.ID,
					AttemptID:       attempt.ID,
					OrganizationID:  op.OrganizationID,
					ProjectID:       op.ProjectID,
					BindingID:       selectedBinding.ID,
					ChannelID:       selectedBinding.ChannelID,
					UpstreamModel:   selectedBinding.UpstreamModel,
					Operation:       opName,
					Scenario:        scenario,
					DurationSeconds: input.DurationSeconds,
					InputAssetIDs:   orderedInputAssetIDs,
					IdempotencyKey:  idemKey,
					RequestBody:     string(input.Body),
				})
				if err != nil {
					return fmt.Errorf("%w: marshal video job submit outbox payload: %v", ErrMaaSUnavailable, err)
				}
				if len(submitPayloadBytes) > maxOperationTextBytes {
					return fmt.Errorf("%w: async video job outbox payload exceeds %d bytes", ErrInvalidInput, maxOperationTextBytes)
				}
				outboxEvt := OutboxEvent{
					EventKey:      fmt.Sprintf("maas.job.video.submit:op:%d:attempt:%d", op.ID, attempt.ID),
					AggregateType: "operation",
					AggregateID:   op.ID,
					EventType:     OutboxEventTypeVideoJobSubmit,
					Destination:   outboxDestinationInternal,
					Payload:       string(submitPayloadBytes),
					State:         OutboxStatePending,
					MaxAttempts:   defaultVideoJobMaxTries,
					NextRunAt:     nowUnix,
					LeaseVersion:  1,
					CreatedAt:     nowUnix,
					UpdatedAt:     nowUnix,
				}
				if err := tx.Create(&outboxEvt).Error; err != nil {
					return fmt.Errorf("%w: enqueue video job submit outbox event: %w", ErrMaaSUnavailable, err)
				}
			}
			return nil
		}); finalizeErr != nil {
			if compErr := s.compensateFailedAdmission(
				ctx,
				db,
				op,
				ErrorCode(finalizeErr),
				fmt.Sprintf("release:op:%d:finalize_admit_failed", op.ID),
				"finalize_video_admission_failed",
			); compErr != nil {
				return nil, compErr
			}
			return nil, finalizeErr
		}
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

// SettleVideoOperation atomically settles a completed video operation in a single DB transaction
// (following global lock order: BillingAccount -> FundReservation -> BudgetPeriod -> Operation -> OperationAttempt),
// bounding ActualDurationSeconds (falling back to reserved duration if <= 0 or > MaxVideoDurationSeconds),
// recording video output Assets (MimeType "video/mp4") + OperationAsset links + maas.asset.transfer outbox events,
// and invalidating the job status cache.
func (s *JobService) SettleVideoOperation(ctx context.Context, input SettleVideoInput) (*SettledLanguageOperation, error) {
	return s.settleVideoOperation(ctx, input, false, UsageSourceUpstream, "")
}

func (s *JobService) settleVideoOperation(
	ctx context.Context,
	input SettleVideoInput,
	allowOutcomeUnknown bool,
	usageSource string,
	evidenceRef string,
) (*SettledLanguageOperation, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if input.OrganizationID <= 0 || input.OperationID <= 0 || input.AttemptID <= 0 {
		return nil, fmt.Errorf("%w: organization_id, operation_id, and attempt_id are required", ErrInvalidInput)
	}
	if input.LatencyMs < 0 {
		return nil, fmt.Errorf("%w: latency_ms must be non-negative", ErrInvalidInput)
	}

	var op Operation
	if err := db.Where("id = ? AND organization_id = ?", input.OperationID, input.OrganizationID).First(&op).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: load operation: %v", ErrMaaSUnavailable, err)
	}
	if !isVideoOperation(op.OperationType) {
		return nil, fmt.Errorf("%w: operation %d (%s) is not a video operation", ErrConflict, op.ID, op.OperationType)
	}
	alreadySettled := op.ExecutionState == ExecStateSucceeded &&
		(op.FundingState == FundingStateSettled || op.FundingState == FundingStateReconciliationRequired)
	if !alreadySettled {
		isBlockedTerminal := slices.Contains(validTerminalExecStates, op.ExecutionState) &&
			!(allowOutcomeUnknown && op.ExecutionState == ExecStateOutcomeUnknown)
		if isBlockedTerminal {
			return nil, fmt.Errorf("%w: operation %d is already in terminal state %s", ErrConflict, op.ID, op.ExecutionState)
		}
		if input.ExpectedVersion > 0 && op.Version != int64(input.ExpectedVersion) {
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

	reservedDuration := extractReservedVideoDuration(op.AdmissionSnapshot)
	billableDuration := input.ActualDurationSeconds
	if billableDuration <= 0 || billableDuration > MaxVideoDurationSeconds {
		billableDuration = reservedDuration
	}

	cleanOutputURLs := make([]string, 0, len(input.OutputURLs))
	for _, raw := range input.OutputURLs {
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			if len(trimmed) > maxOperationTextBytes {
				return nil, fmt.Errorf("%w: output url exceeds %d bytes", ErrInvalidInput, maxOperationTextBytes)
			}
			cleanOutputURLs = append(cleanOutputURLs, trimmed)
		}
	}

	usagePayloadBytes, err := common.Marshal(map[string]any{
		"seconds":                   billableDuration,
		"video_seconds":             billableDuration,
		"reserved_duration_seconds": reservedDuration,
		"output_url_count":          len(cleanOutputURLs),
	})
	if err != nil {
		return nil, fmt.Errorf("%w: marshal usage snapshot: %v", ErrMaaSUnavailable, err)
	}
	usageSnapshot := string(usagePayloadBytes)

	taskUsage := map[string]any{
		"seconds":       float64(billableDuration),
		"video_seconds": float64(billableDuration),
	}
	costEval, err := s.pricingSvc.EvaluateExpressionQuota(costRev.Expression, UsageEstimateInput{
		Headers:          input.Headers,
		Body:             input.Body,
		TaskUsage:        taskUsage,
		TaskUsageBilling: true,
		QuotaPerUnit:     effectiveQuotaPerUnit(costRev.QuotaPerUnit),
		RoundingMode:     costRev.RoundingMode,
		MinChargeQuota:   costRev.MinChargeQuota,
	})
	if err != nil {
		return nil, err
	}

	saleEval, err := s.pricingSvc.EvaluateExpressionQuota(saleRev.Expression, UsageEstimateInput{
		Headers:          input.Headers,
		Body:             input.Body,
		TaskUsage:        taskUsage,
		TaskUsageBilling: true,
		QuotaPerUnit:     effectiveQuotaPerUnit(saleRev.QuotaPerUnit),
		RoundingMode:     saleRev.RoundingMode,
		MinChargeQuota:   saleRev.MinChargeQuota,
	})
	if err != nil {
		return nil, err
	}

	captureQuota := max(min(saleEval.Quota, op.MaxChargeQuota), int64(0))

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
		ProviderTaskID:    attempt.ProviderTaskID,
		ActualCostQuota:   costEval.Quota,
		HTTPStatus:        httpStatus,
		Billable:          true,
		UsageSnapshot:     usageSnapshot,
		PriceSnapshot:     string(costPriceSnapshotBytes),
		Currency:          costRev.Currency,
		Confidence:        ChargeConfidenceConfirmed,
	}

	if usageSource == "" {
		usageSource = UsageSourceUpstream
	}
	usageEvt, err := validateUsageEventInput(RecordUsageEventInput{
		OperationID:     op.ID,
		AttemptID:       attempt.ID,
		Source:          usageSource,
		EventKey:        fmt.Sprintf("usage:op:%d:attempt:%d", op.ID, attempt.ID),
		EvidenceRef:     truncateText(evidenceRef, maxOperationTextBytes),
		NormalizedUsage: usageSnapshot,
		Completeness:    UsageCompletenessComplete,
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
		Confidence:      ChargeConfidenceConfirmed,
		EmitOutboxEvent: true,
		OutboxEventKey:  outboxEventKey,
	}
	preparedSettle, err := prepareSettleReservationInput(settleIn)
	if err != nil {
		return nil, err
	}

	targetDeliveryState := DeliveryStateReady
	if len(cleanOutputURLs) > 0 {
		targetDeliveryState = DeliveryStateTransferring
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
			if !isVideoOperation(lockedOp.OperationType) {
				return fmt.Errorf("%w: operation %d (%s) is not a video operation", ErrConflict, lockedOp.ID, lockedOp.OperationType)
			}
			opAlreadySettled := lockedOp.ExecutionState == ExecStateSucceeded &&
				(lockedOp.FundingState == FundingStateSettled || lockedOp.FundingState == FundingStateReconciliationRequired)
			if !opAlreadySettled {
				isBlockedTerminal := slices.Contains(validTerminalExecStates, lockedOp.ExecutionState) &&
					!(allowOutcomeUnknown && lockedOp.ExecutionState == ExecStateOutcomeUnknown)
				if isBlockedTerminal {
					return fmt.Errorf("%w: operation %d is already in terminal state %s", ErrConflict, lockedOp.ID, lockedOp.ExecutionState)
				}
				if input.ExpectedVersion > 0 && lockedOp.Version != int64(input.ExpectedVersion) {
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
						"delivery_state":  targetDeliveryState,
						"funding_state":   fundingState,
						"latency_ms":      input.LatencyMs,
						"error_code":      "",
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
				lockedOp.DeliveryState = targetDeliveryState
				lockedOp.FundingState = fundingState
				lockedOp.LatencyMs = input.LatencyMs
				lockedOp.ErrorCode = ""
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

			// 5. Persist video output Assets, OperationAsset links, and maas.asset.transfer outbox events idempotently.
			if txErr := s.recordVideoOutputsTx(tx, &lockedOp, completedAttempt.ID, cleanOutputURLs, int64(billableDuration)*1000, nowUnix); txErr != nil {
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
			InvalidateJobStatusCache(ctx, settledResult.Operation.OrganizationID, settledResult.Operation.ProjectID, settledResult.Operation.PublicID)
			return &settledResult, nil
		}
		if txAttempt == 0 && isUniqueConstraintError(err) {
			continue
		}
		return nil, err
	}
	InvalidateJobStatusCache(ctx, settledResult.Operation.OrganizationID, settledResult.Operation.ProjectID, settledResult.Operation.PublicID)
	return &settledResult, nil
}

func (s *JobService) recordVideoOutputsTx(tx *gorm.DB, op *Operation, attemptID int64, outputURLs []string, durationMs int64, now int64) error {
	if len(outputURLs) == 0 {
		return nil
	}
	var existingCount int64
	if err := tx.Model(&OperationAsset{}).
		Where("operation_id = ? AND attempt_id = ? AND role = ?", op.ID, attemptID, OperationAssetRoleOutput).
		Count(&existingCount).Error; err != nil {
		return fmt.Errorf("%w: check existing output assets: %v", ErrMaaSUnavailable, err)
	}
	if existingCount > 0 {
		return nil
	}

	expiresAt := now + int64(defaultAssetRetentionTTL.Seconds())
	for pos, rawURL := range outputURLs {
		if len(rawURL) > maxOperationTextBytes {
			return fmt.Errorf("%w: output url exceeds %d bytes", ErrInvalidInput, maxOperationTextBytes)
		}
		astPubID, err := NewPublicID(PrefixAsset)
		if err != nil {
			return fmt.Errorf("%w: generate output asset public id: %v", ErrMaaSUnavailable, err)
		}
		storageKey := fmt.Sprintf("org_%d/prj_%d/%s", op.OrganizationID, op.ProjectID, astPubID)
		asset := Asset{
			PublicID:        astPubID,
			OrganizationID:  op.OrganizationID,
			ProjectID:       op.ProjectID,
			OwnerUserID:     op.ActorUserID,
			ProjectKeyID:    op.ProjectKeyID,
			Kind:            AssetKindOutput,
			Source:          AssetSourceUpstreamTransfer,
			StorageBackend:  AssetStorageBackendLocal,
			StorageKey:      storageKey,
			OriginalURL:     rawURL,
			MimeType:        "video/mp4",
			DurationMs:      durationMs,
			ValidationState: AssetValidationPending,
			DeliveryState:   DeliveryStateTransferring,
			ExpiresAt:       expiresAt,
			Version:         1,
			CreatedAt:       now,
			UpdatedAt:       now,
		}
		if err := tx.Create(&asset).Error; err != nil {
			return fmt.Errorf("%w: create video output transfer asset: %v", ErrMaaSUnavailable, err)
		}
		if err := s.assetSvc.AttachOperationAssetTx(tx, op.ID, asset.ID, OperationAssetRoleOutput, pos, attemptID); err != nil {
			return err
		}

		transferPayload := assetTransferOutboxPayload{
			OrganizationID: op.OrganizationID,
			ProjectID:      op.ProjectID,
			OperationID:    op.ID,
			AssetID:        asset.ID,
			AssetPublicID:  asset.PublicID,
			OriginalURL:    rawURL,
		}
		payloadBytes, err := common.Marshal(transferPayload)
		if err != nil {
			return fmt.Errorf("%w: marshal asset transfer outbox payload: %v", ErrMaaSUnavailable, err)
		}
		if len(payloadBytes) > maxOperationTextBytes {
			transferPayload.OriginalURL = ""
			payloadBytes, err = common.Marshal(transferPayload)
			if err != nil {
				return fmt.Errorf("%w: marshal compact asset transfer outbox payload: %v", ErrMaaSUnavailable, err)
			}
		}
		outboxEvt := OutboxEvent{
			EventKey:      fmt.Sprintf("maas.asset.transfer:op:%d:asset:%d", op.ID, asset.ID),
			AggregateType: "asset",
			AggregateID:   asset.ID,
			EventType:     OutboxEventTypeAssetTransfer,
			Destination:   outboxDestinationInternal,
			Payload:       string(payloadBytes),
			State:         OutboxStatePending,
			MaxAttempts:   defaultAssetTransferMaxTries,
			NextRunAt:     now,
			LeaseVersion:  1,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		if err := tx.Create(&outboxEvt).Error; err != nil {
			return fmt.Errorf("%w: enqueue asset transfer outbox event: %w", ErrMaaSUnavailable, err)
		}
	}
	return nil
}

// CancelJob transitions an active non-terminal job to ExecStateCancelRequested via version CAS
// without releasing its fund reservation, and enqueues OutboxEventTypeVideoJobCancel in the same
// transaction so background workers confirm upstream cancellation before releasing funds.
func (s *JobService) CancelJob(ctx context.Context, input CancelJobInput) (*JobView, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	jobPublicID := strings.TrimSpace(input.JobPublicID)
	if input.OrganizationID <= 0 || input.ProjectID <= 0 || jobPublicID == "" {
		return nil, fmt.Errorf("%w: organization_id, project_id, and job_public_id are required", ErrInvalidInput)
	}
	reason := truncateText(strings.TrimSpace(input.Reason), 256)
	nowUnix := s.currentTime().UTC().Unix()

	var updatedOp Operation
	var mutated bool
	if err := db.Transaction(func(tx *gorm.DB) error {
		var op Operation
		if err := lockForUpdate(tx).
			Where("organization_id = ? AND project_id = ? AND public_id = ?", input.OrganizationID, input.ProjectID, jobPublicID).
			First(&op).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load job for cancel: %v", ErrMaaSUnavailable, err)
		}
		if input.ProjectKeyID > 0 && op.ProjectKeyID != input.ProjectKeyID {
			return ErrNotFound
		}
		if !isVideoOperation(op.OperationType) {
			return fmt.Errorf("%w: cancel is not supported for operation %q", ErrConflict, op.OperationType)
		}

		switch op.ExecutionState {
		case ExecStateCancelRequested, ExecStateCancelled:
			updatedOp = op
			return nil
		case ExecStateSucceeded, ExecStateFailed, ExecStateOutcomeUnknown:
			return fmt.Errorf("%w: cannot cancel job %s in execution_state %s", ErrConflict, op.PublicID, op.ExecutionState)
		case ExecStateAdmitted, ExecStateDispatching, ExecStateQueued, ExecStateRunning:
			// Allowed active non-terminal states.
		default:
			return fmt.Errorf("%w: cannot cancel job %s in execution_state %s", ErrConflict, op.PublicID, op.ExecutionState)
		}

		updateRes := tx.Model(&Operation{}).
			Where("id = ? AND version = ?", op.ID, op.Version).
			Updates(map[string]any{
				"execution_state": ExecStateCancelRequested,
				"version":         op.Version + 1,
				"updated_at":      nowUnix,
			})
		if updateRes.Error != nil {
			return fmt.Errorf("%w: transition job to cancel_requested: %v", ErrMaaSUnavailable, updateRes.Error)
		}
		if updateRes.RowsAffected == 0 {
			return ErrVersionConflict
		}
		op.ExecutionState = ExecStateCancelRequested
		op.Version++
		op.UpdatedAt = nowUnix
		updatedOp = op
		mutated = true

		var attempt OperationAttempt
		var upstreamModel string
		if err := tx.Where("operation_id = ?", op.ID).Order("attempt_no DESC").First(&attempt).Error; err == nil {
			if attempt.BindingID > 0 {
				var binding EndpointBinding
				if bErr := tx.Where("id = ?", attempt.BindingID).First(&binding).Error; bErr == nil {
					upstreamModel = binding.UpstreamModel
				}
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("%w: load latest attempt for cancel: %v", ErrMaaSUnavailable, err)
		}

		cancelPayloadBytes, err := common.Marshal(videoJobCancelOutboxPayload{
			OperationID:    op.ID,
			AttemptID:      attempt.ID,
			OrganizationID: op.OrganizationID,
			ProjectID:      op.ProjectID,
			BindingID:      attempt.BindingID,
			ChannelID:      attempt.ChannelID,
			UpstreamModel:  upstreamModel,
			ProviderTaskID: attempt.ProviderTaskID,
			Reason:         reason,
		})
		if err != nil {
			return fmt.Errorf("%w: marshal video job cancel outbox payload: %v", ErrMaaSUnavailable, err)
		}

		outboxEvt := OutboxEvent{
			EventKey:      fmt.Sprintf("maas.job.video.cancel:op:%d", op.ID),
			AggregateType: "operation",
			AggregateID:   op.ID,
			EventType:     OutboxEventTypeVideoJobCancel,
			Destination:   outboxDestinationInternal,
			Payload:       string(cancelPayloadBytes),
			State:         OutboxStatePending,
			MaxAttempts:   defaultVideoJobMaxTries,
			NextRunAt:     nowUnix,
			LeaseVersion:  1,
			CreatedAt:     nowUnix,
			UpdatedAt:     nowUnix,
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&outboxEvt).Error; err != nil {
			return fmt.Errorf("%w: enqueue video job cancel outbox event: %w", ErrMaaSUnavailable, err)
		}
		return nil
	}); err != nil {
		return nil, err
	}

	if mutated {
		InvalidateJobStatusCache(ctx, updatedOp.OrganizationID, updatedOp.ProjectID, updatedOp.PublicID)
	}
	assets, err := s.assetSvc.ListOperationAssets(ctx, updatedOp.ID)
	if err != nil {
		return nil, err
	}
	return toJobView(&updatedOp, assets, false), nil
}

// RetryJob creates a newly linked retry operation for a confirmed terminal failure
// (ExecStateFailed or ExecStateCancelled). It strictly blocks retries for outcome_unknown,
// in-flight, cancel_requested, and succeeded operations to prevent duplicate upstream spend.
func (s *JobService) RetryJob(ctx context.Context, input RetryJobInput) (*JobView, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	idemKey := strings.TrimSpace(input.IdempotencyKey)
	if idemKey == "" {
		return nil, fmt.Errorf("%w: idempotency_key is required to retry a job", ErrInvalidInput)
	}
	jobPublicID := strings.TrimSpace(input.JobPublicID)
	if jobPublicID == "" {
		return nil, fmt.Errorf("%w: job_public_id is required", ErrInvalidInput)
	}
	if err := verifyImageInvokePrincipal(ctx, db, input.Principal); err != nil {
		return nil, err
	}

	var orig Operation
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).
			Where("organization_id = ? AND project_id = ? AND public_id = ?",
				input.Principal.OrganizationID, input.Principal.ProjectID, jobPublicID).
			First(&orig).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load original job: %v", ErrMaaSUnavailable, err)
		}
		if input.Principal.IsProjectKey() && orig.ProjectKeyID != input.Principal.ProjectKeyID {
			return ErrNotFound
		}
		if orig.ExecutionState != ExecStateFailed && orig.ExecutionState != ExecStateCancelled {
			return fmt.Errorf("%w: cannot retry job %s in execution_state %s (only confirmed failed or cancelled jobs may be retried)", ErrConflict, orig.PublicID, orig.ExecutionState)
		}

		var existingChild Operation
		childErr := tx.Where("organization_id = ? AND project_id = ? AND parent_operation_id = ? AND execution_state NOT IN ?",
			orig.OrganizationID, orig.ProjectID, orig.ID, []string{ExecStateFailed, ExecStateCancelled}).
			First(&existingChild).Error
		if childErr == nil {
			actorScopeHash := SHA256Hex(fmt.Sprintf("pk:%d|usr:%d", input.Principal.ProjectKeyID, input.Principal.ActorUserID))
			keyHash := SHA256Hex(idemKey)
			var idemRec IdempotencyKey
			if idemErr := tx.Where("organization_id = ? AND project_id = ? AND actor_scope_hash = ? AND operation_name = ? AND key_hash = ? AND operation_id = ?",
				orig.OrganizationID, orig.ProjectID, actorScopeHash, orig.OperationType, keyHash, existingChild.ID).
				First(&idemRec).Error; idemErr != nil {
				return fmt.Errorf("%w: job %s already has an active or succeeded retry %s (execution_state=%s)", ErrConflict, orig.PublicID, existingChild.PublicID, existingChild.ExecutionState)
			}
		} else if !errors.Is(childErr, gorm.ErrRecordNotFound) {
			return fmt.Errorf("%w: check existing retry for job %s: %v", ErrMaaSUnavailable, orig.PublicID, childErr)
		}
		return nil
	}); err != nil {
		return nil, err
	}

	inputAssetIDs, err := s.loadOperationInputAssetPublicIDs(ctx, db, orig.ID, orig.AdmissionSnapshot)
	if err != nil {
		return nil, err
	}
	reqBody := s.loadOriginalJobRequestBody(ctx, db, orig.ID)
	nextRetryNo := extractRetryNo(orig.AdmissionSnapshot) + 1

	if isVideoOperation(orig.OperationType) {
		requestedDuration := extractRequestedVideoDuration(orig.AdmissionSnapshot)
		payloadHash := computeJobPayloadHash(
			orig.RequestedModel,
			orig.OperationType,
			orig.Scenario,
			requestedDuration,
			inputAssetIDs,
			reqBody,
		)
		admitted, err := s.AdmitVideoOperation(ctx, AdmitVideoInput{
			Principal:         input.Principal,
			ModelID:           orig.RequestedModel,
			Operation:         orig.OperationType,
			Scenario:          orig.Scenario,
			RequestID:         input.RequestID,
			RootRequestID:     orig.RootRequestID,
			ParentRequestID:   orig.RequestID,
			PayloadHash:       payloadHash,
			IdempotencyKey:    idemKey,
			DurationSeconds:   requestedDuration,
			InputAssetIDs:     inputAssetIDs,
			Body:              reqBody,
			Async:             true,
			ParentOperationID: orig.ID,
			RetryNo:           nextRetryNo,
		})
		if err != nil {
			return nil, err
		}
		assets, err := s.assetSvc.ListOperationAssets(ctx, admitted.Operation.ID)
		if err != nil {
			return nil, err
		}
		return toJobView(&admitted.Operation, assets, admitted.Replayed), nil
	}

	return nil, fmt.Errorf("%w: retry is not supported for operation %q", ErrInvocationNotReady, orig.OperationType)
}

// MarkJobOutcomeUnknown transitions a dispatching operation to ExecStateOutcomeUnknown
// while preserving its fund reservation so neither blind retries nor premature releases occur.
func (s *JobService) MarkJobOutcomeUnknown(ctx context.Context, orgID, opID, attemptID int64, reason string) error {
	db, err := s.requireDB(ctx)
	if err != nil {
		return err
	}
	if orgID <= 0 || opID <= 0 {
		return fmt.Errorf("%w: organization_id and operation_id are required", ErrInvalidInput)
	}
	nowUnix := s.currentTime().UTC().Unix()
	errMsg := truncateText(strings.TrimSpace(reason), maxOperationTextBytes)

	var updatedOp Operation
	var mutated bool
	if err := db.Transaction(func(tx *gorm.DB) error {
		var op Operation
		if err := lockForUpdate(tx).Where("id = ? AND organization_id = ?", opID, orgID).First(&op).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load operation for outcome_unknown: %v", ErrMaaSUnavailable, err)
		}
		if op.ExecutionState == ExecStateOutcomeUnknown {
			updatedOp = op
			return nil
		}
		switch op.ExecutionState {
		case ExecStateDispatching, ExecStateQueued, ExecStateRunning, ExecStateCancelRequested:
			// Allowed in-flight states that may escalate to outcome_unknown while preserving funds.
		default:
			return fmt.Errorf("%w: cannot mark operation %d outcome_unknown from state %s", ErrConflict, op.ID, op.ExecutionState)
		}

		updateRes := tx.Model(&Operation{}).
			Where("id = ? AND version = ?", op.ID, op.Version).
			Updates(map[string]any{
				"execution_state": ExecStateOutcomeUnknown,
				"error_code":      "outcome_unknown",
				"version":         op.Version + 1,
				"updated_at":      nowUnix,
			})
		if updateRes.Error != nil {
			return fmt.Errorf("%w: transition operation to outcome_unknown: %v", ErrMaaSUnavailable, updateRes.Error)
		}
		if updateRes.RowsAffected == 0 {
			return ErrVersionConflict
		}
		op.ExecutionState = ExecStateOutcomeUnknown
		op.ErrorCode = "outcome_unknown"
		op.Version++
		op.UpdatedAt = nowUnix
		updatedOp = op
		mutated = true

		if attemptID > 0 {
			if err := tx.Model(&OperationAttempt{}).
				Where("id = ? AND operation_id = ?", attemptID, op.ID).
				Updates(map[string]any{
					"submit_state":  AttemptSubmitUnknown,
					"error_message": errMsg,
					"updated_at":    nowUnix,
				}).Error; err != nil {
				return fmt.Errorf("%w: mark attempt outcome_unknown: %v", ErrMaaSUnavailable, err)
			}
		}
		return nil
	}); err != nil {
		return err
	}

	if mutated {
		InvalidateJobStatusCache(ctx, updatedOp.OrganizationID, updatedOp.ProjectID, updatedOp.PublicID)
	}
	return nil
}

// ReconcileOutcomeUnknownJob resolves an outcome_unknown operation based on verified admin
// evidence: either releasing funds and marking failed ("confirm_failed_release") or settling
// usage and recording output assets ("confirm_succeeded_settle").
func (s *JobService) ReconcileOutcomeUnknownJob(ctx context.Context, input ReconcileOutcomeUnknownInput) (*JobView, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	opPubID := strings.TrimSpace(input.OperationPublicID)
	decision := strings.TrimSpace(input.Decision)
	if opPubID == "" {
		return nil, fmt.Errorf("%w: operation_public_id is required", ErrInvalidInput)
	}
	if decision != ReconcileDecisionConfirmFailedRelease && decision != ReconcileDecisionConfirmSucceededSettle {
		return nil, fmt.Errorf("%w: decision must be %q or %q", ErrInvalidInput, ReconcileDecisionConfirmFailedRelease, ReconcileDecisionConfirmSucceededSettle)
	}
	if input.ActorUserID < 0 {
		return nil, fmt.Errorf("%w: actor_user_id must be non-negative", ErrInvalidInput)
	}

	var op Operation
	if err := db.Where("public_id = ?", opPubID).First(&op).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: load operation for reconciliation: %v", ErrMaaSUnavailable, err)
	}
	if op.ExecutionState != ExecStateOutcomeUnknown {
		return nil, fmt.Errorf("%w: operation %s is in execution_state %s, expected %s", ErrConflict, op.PublicID, op.ExecutionState, ExecStateOutcomeUnknown)
	}

	var attempt OperationAttempt
	if err := db.Where("operation_id = ?", op.ID).Order("attempt_no DESC").First(&attempt).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: load attempt for reconciliation: %v", ErrMaaSUnavailable, err)
	}

	evidenceNote := strings.TrimSpace(input.EvidenceNote)
	evidenceRef := fmt.Sprintf("admin_reconcile:actor=%d:decision=%s", input.ActorUserID, decision)
	if evidenceNote != "" {
		evidenceRef += ":" + evidenceNote
	}

	switch decision {
	case ReconcileDecisionConfirmFailedRelease:
		releaseReason := truncateText(evidenceRef, 256)
		nowUnix := s.currentTime().UTC().Unix()
		var updatedOp Operation
		if err := db.Transaction(func(tx *gorm.DB) error {
			// Global lock order: BillingAccount -> FundReservation -> BudgetPeriod -> Operation -> OperationAttempt.
			if _, relErr := s.ledgerSvc.releaseReservationOrExpiredTx(tx, ReleaseReservationInput{
				BusinessKey:    fmt.Sprintf("release:op:%d:reconcile", op.ID),
				OrganizationID: op.OrganizationID,
				OperationID:    op.ID,
				Reason:         releaseReason,
			}); relErr != nil {
				return relErr
			}

			var lockedOp Operation
			if err := lockForUpdate(tx).Where("id = ?", op.ID).First(&lockedOp).Error; err != nil {
				return fmt.Errorf("%w: lock operation for failed reconciliation: %v", ErrMaaSUnavailable, err)
			}
			if lockedOp.ExecutionState != ExecStateOutcomeUnknown {
				return fmt.Errorf("%w: operation %s changed state to %s", ErrConflict, lockedOp.PublicID, lockedOp.ExecutionState)
			}
			res := tx.Model(&Operation{}).
				Where("id = ? AND version = ?", lockedOp.ID, lockedOp.Version).
				Updates(map[string]any{
					"execution_state": ExecStateFailed,
					"funding_state":   FundingStateReleased,
					"error_code":      "reconciled_failed",
					"version":         lockedOp.Version + 1,
					"updated_at":      nowUnix,
				})
			if res.Error != nil {
				return fmt.Errorf("%w: update reconciled failed operation: %v", ErrMaaSUnavailable, res.Error)
			}
			if res.RowsAffected == 0 {
				return ErrVersionConflict
			}
			lockedOp.ExecutionState = ExecStateFailed
			lockedOp.FundingState = FundingStateReleased
			lockedOp.ErrorCode = "reconciled_failed"
			lockedOp.Version++
			lockedOp.UpdatedAt = nowUnix
			updatedOp = lockedOp

			if err := tx.Model(&OperationAttempt{}).
				Where("id = ? AND operation_id = ?", attempt.ID, lockedOp.ID).
				Updates(map[string]any{
					"submit_state":  AttemptSubmitFailed,
					"error_message": truncateText(evidenceRef, maxOperationTextBytes),
					"updated_at":    nowUnix,
				}).Error; err != nil {
				return fmt.Errorf("%w: update reconciled failed attempt: %v", ErrMaaSUnavailable, err)
			}
			return nil
		}); err != nil {
			return nil, err
		}

		InvalidateJobStatusCache(ctx, updatedOp.OrganizationID, updatedOp.ProjectID, updatedOp.PublicID)
		assets, err := s.assetSvc.ListOperationAssets(ctx, updatedOp.ID)
		if err != nil {
			return nil, err
		}
		return toJobView(&updatedOp, assets, false), nil

	case ReconcileDecisionConfirmSucceededSettle:
		if !isVideoOperation(op.OperationType) {
			return nil, fmt.Errorf("%w: confirm_succeeded_settle is only supported for video operations, got %q", ErrConflict, op.OperationType)
		}
		origBody := s.loadOriginalJobRequestBody(ctx, db, op.ID)
		settled, err := s.settleVideoOperation(ctx, SettleVideoInput{
			OrganizationID:        op.OrganizationID,
			OperationID:           op.ID,
			AttemptID:             attempt.ID,
			ExpectedVersion:       int(op.Version),
			HTTPStatus:            200,
			ActualDurationSeconds: input.ActualDurationSeconds,
			OutputURLs:            input.OutputURLs,
			Body:                  origBody,
		}, true, UsageSourceReconciled, evidenceRef)
		if err != nil {
			return nil, err
		}
		assets, err := s.assetSvc.ListOperationAssets(ctx, settled.Operation.ID)
		if err != nil {
			return nil, err
		}
		return toJobView(&settled.Operation, assets, false), nil

	default:
		return nil, fmt.Errorf("%w: unsupported reconciliation decision %q", ErrInvalidInput, decision)
	}
}

func (s *JobService) loadOperationInputAssetPublicIDs(ctx context.Context, db *gorm.DB, opID int64, admissionSnapshot string) ([]string, error) {
	var links []OperationAsset
	if err := db.WithContext(ctx).
		Where("operation_id = ? AND role = ?", opID, OperationAssetRoleInput).
		Order("position ASC, id ASC").
		Find(&links).Error; err != nil {
		return nil, fmt.Errorf("%w: load operation input asset links: %v", ErrMaaSUnavailable, err)
	}
	if len(links) > 0 {
		uniqueAssetIDs := make([]int64, 0, len(links))
		seen := make(map[int64]struct{}, len(links))
		for _, link := range links {
			if _, ok := seen[link.AssetID]; !ok {
				seen[link.AssetID] = struct{}{}
				uniqueAssetIDs = append(uniqueAssetIDs, link.AssetID)
			}
		}
		slices.Sort(uniqueAssetIDs)
		pubIDByAssetID := make(map[int64]string, len(uniqueAssetIDs))
		for start := 0; start < len(uniqueAssetIDs); start += maxSQLInChunkSize {
			end := min(start+maxSQLInChunkSize, len(uniqueAssetIDs))
			var batch []Asset
			if err := db.WithContext(ctx).Where("id IN ?", uniqueAssetIDs[start:end]).Find(&batch).Error; err != nil {
				return nil, fmt.Errorf("%w: load input asset records: %v", ErrMaaSUnavailable, err)
			}
			for _, a := range batch {
				pubIDByAssetID[a.ID] = a.PublicID
			}
		}
		result := make([]string, 0, len(links))
		for _, link := range links {
			if pubID, ok := pubIDByAssetID[link.AssetID]; ok && pubID != "" {
				result = append(result, pubID)
			}
		}
		if len(result) > 0 {
			return result, nil
		}
	}

	if strings.TrimSpace(admissionSnapshot) == "" {
		return nil, nil
	}
	var snap struct {
		InputAssetIDs []string `json:"input_asset_ids"`
	}
	if err := common.UnmarshalJsonStr(admissionSnapshot, &snap); err != nil {
		return nil, nil
	}
	return snap.InputAssetIDs, nil
}

func (s *JobService) loadOriginalJobRequestBody(ctx context.Context, db *gorm.DB, opID int64) []byte {
	var evt OutboxEvent
	if err := db.WithContext(ctx).
		Where("aggregate_type = ? AND aggregate_id = ? AND event_type = ?", "operation", opID, OutboxEventTypeVideoJobSubmit).
		Order("id ASC").
		First(&evt).Error; err != nil {
		return nil
	}
	var payload videoJobSubmitOutboxPayload
	if err := common.UnmarshalJsonStr(evt.Payload, &payload); err != nil || payload.RequestBody == "" {
		return nil
	}
	return []byte(payload.RequestBody)
}

func extractReservedVideoDuration(admissionSnapshot string) int {
	if strings.TrimSpace(admissionSnapshot) == "" {
		return 1
	}
	var snap struct {
		ReservedDurationSeconds int `json:"reserved_duration_seconds"`
	}
	if err := common.UnmarshalJsonStr(admissionSnapshot, &snap); err != nil {
		return 1
	}
	if snap.ReservedDurationSeconds < 1 || snap.ReservedDurationSeconds > MaxVideoDurationSeconds {
		return 1
	}
	return snap.ReservedDurationSeconds
}

func extractRequestedVideoDuration(admissionSnapshot string) int {
	if strings.TrimSpace(admissionSnapshot) == "" {
		return 1
	}
	var snap struct {
		RequestedDurationSeconds int `json:"requested_duration_seconds"`
		ReservedDurationSeconds  int `json:"reserved_duration_seconds"`
	}
	if err := common.UnmarshalJsonStr(admissionSnapshot, &snap); err != nil {
		return 1
	}
	if snap.RequestedDurationSeconds == -1 {
		return -1
	}
	if snap.RequestedDurationSeconds >= 1 && snap.RequestedDurationSeconds <= MaxVideoDurationSeconds {
		return snap.RequestedDurationSeconds
	}
	if snap.ReservedDurationSeconds >= 1 && snap.ReservedDurationSeconds <= MaxVideoDurationSeconds {
		return snap.ReservedDurationSeconds
	}
	return 1
}

func truncateText(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
