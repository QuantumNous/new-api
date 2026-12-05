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

const (
	opPublicIDPrefix       = "op_"
	opRequestIDPrefix      = "req_"
	chargePublicIDPrefix   = "chg_"
	maxOperationTextBytes  = 64*1024 - 1
	opDefaultPageSize      = 20
	opMaxPageSize          = 100
	defaultIdempotencyTTL  = 24 * time.Hour
	defaultOutboxMaxTries  = 10
)

var (
	errIdempotencyRace = errors.New("maas idempotency concurrent insert race")
	errUsageEventRace  = errors.New("maas usage event concurrent insert race")

	validAttemptCompleteStates = []string{
		AttemptSubmitSubmitted,
		AttemptSubmitSucceeded,
		AttemptSubmitFailed,
		AttemptSubmitUnknown,
	}
	validUsageCompletenessValues = []string{
		UsageCompletenessComplete,
		UsageCompletenessPartial,
		UsageCompletenessMissing,
	}
	validTerminalExecStates = []string{
		ExecStateSucceeded,
		ExecStateFailed,
		ExecStateCancelled,
		ExecStateOutcomeUnknown,
	}
	validDeliveryStates = []string{
		DeliveryStatePending,
		DeliveryStateTransferring,
		DeliveryStateReady,
		DeliveryStateTransferFailed,
		DeliveryStateExpired,
	}
	validFinalizeFundingStates = []string{
		FundingStateSettlementPending,
		FundingStateReleasePending,
		FundingStateReconciliationRequired,
	}
)

// OperationService manages P2 operation lifecycle, attempt lineage, scoped idempotency,
// immutable usage events, cost charge records, and transactional outbox enqueueing.
type OperationService struct {
	db  *gorm.DB
	now func() int64
}

// NewOperationService constructs an OperationService backed by db.
func NewOperationService(db *gorm.DB) *OperationService {
	return &OperationService{
		db:  db,
		now: func() int64 { return time.Now().Unix() },
	}
}

func (s *OperationService) currentTime() int64 {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now().Unix()
}

func (s *OperationService) requireDB(ctx context.Context) (*gorm.DB, error) {
	if s == nil || s.db == nil {
		return nil, ErrMaaSUnavailable
	}
	return s.db.WithContext(ctx), nil
}

// AdmitOperationInput defines inputs for persisting a newly admitted MaaS operation.
type AdmitOperationInput struct {
	OrganizationID     int64
	ProjectID          int64
	ProjectKeyID       int64
	ActorUserID        int
	ActorScopeHash     string
	RootRequestID      string
	RequestID          string
	ParentRequestID    string
	ParentOperationID  int64
	OperationType      string
	Scenario           string
	RequestedModel     string
	CatalogModelID     int64
	ResolvedRevisionID int64
	SalePriceRevID     int64
	PayloadHash        string
	MaxChargeQuota     int64
	AdmissionSnapshot  string
	IdempotencyKey     string
	IdempotencyTTL     time.Duration
}

// CreateAttemptInput defines inputs for persisting an OperationAttempt before upstream dispatch.
type CreateAttemptInput struct {
	OperationID        int64
	RetryNo            int
	FallbackNo         int
	BindingID          int64
	ChannelID          int
	CostPriceRevID     int64
	CredentialRef      string
	EstimatedCostQuota int64
	CostSnapshot       string
	NextRunAt          int64
}

// CompleteAttemptInput defines inputs for recording the outcome of an OperationAttempt
// and optionally appending an immutable cost ChargeRecord.
type CompleteAttemptInput struct {
	AttemptID         int64
	SubmitState       string
	ProviderRequestID string
	ProviderTaskID    string
	ActualCostQuota   int64
	HTTPStatus        int
	ErrorMessage      string
	Billable          bool
	UsageSnapshot     string
	PriceSnapshot     string
	Currency          string
	Confidence        string
}

// RecordUsageEventInput defines inputs for idempotently appending a normalized UsageEvent.
type RecordUsageEventInput struct {
	OperationID          int64
	AttemptID            int64
	Source               string
	EventKey             string
	EvidenceRef          string
	NormalizedUsage      string
	NormalizationVersion string
	Completeness         string
}

// FinalizeOperationInput defines inputs for atomically finalizing an Operation,
// optionally recording a UsageEvent, and enqueueing a transactional OutboxEvent.
type FinalizeOperationInput struct {
	OperationID       int64
	ExpectedVersion   int64
	ExecutionState    string
	DeliveryState     string
	FundingState      string
	LatencyMs         int64
	TTFTMs            int64
	ErrorCode         string
	UsageEvent        *RecordUsageEventInput
	OutboxEventKey    string
	OutboxEventType   string
	OutboxDestination string
	OutboxPayload     string
	OutboxMaxAttempts int
}

// ListOperationsInput defines filters and pagination for listing tenant operations.
type ListOperationsInput struct {
	OrganizationID int64
	ProjectID      int64
	CatalogModelID int64
	ExecutionState string
	FundingState   string
	Page           int
	PageSize       int
}

// CustomerAttemptView is the customer-safe projection of an OperationAttempt.
// It strips internal provider, channel, binding, credential, and procurement cost details.
type CustomerAttemptView struct {
	ID          int64  `json:"id"`
	OperationID int64  `json:"operation_id"`
	AttemptNo   int    `json:"attempt_no"`
	RetryNo     int    `json:"retry_no"`
	FallbackNo  int    `json:"fallback_no"`
	SubmitState string `json:"submit_state"`
	HTTPStatus  int    `json:"http_status"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

// OperationDetail aggregates an operation with its customer-safe attempts, usage events,
// and customer-facing sale charge records.
type OperationDetail struct {
	Operation   Operation             `json:"operation"`
	Attempts    []CustomerAttemptView `json:"attempts"`
	UsageEvents []UsageEvent          `json:"usage_events"`
	SaleCharges []ChargeRecord        `json:"sale_charges"`
}

func validateOptionalJSONText(fieldName, raw string) error {
	if len(raw) > maxOperationTextBytes {
		return fmt.Errorf("%w: %s exceeds %d bytes", ErrInvalidInput, fieldName, maxOperationTextBytes)
	}
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var parsed any
	if err := common.UnmarshalJsonStr(raw, &parsed); err != nil {
		return fmt.Errorf("%w: %s must be valid JSON: %v", ErrInvalidInput, fieldName, err)
	}
	return nil
}

// AdmitOperation persists a new Operation with lineage and optional tenant/actor/operation-scoped
// idempotency deduplication. Returns (operation, replayed, error).
func (s *OperationService) AdmitOperation(ctx context.Context, input AdmitOperationInput) (*Operation, bool, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, false, err
	}

	opType := strings.TrimSpace(input.OperationType)
	scenario := strings.TrimSpace(input.Scenario)
	requestedModel := strings.TrimSpace(input.RequestedModel)
	payloadHash := strings.TrimSpace(input.PayloadHash)
	idemKey := strings.TrimSpace(input.IdempotencyKey)

	if input.OrganizationID <= 0 || input.ProjectID <= 0 || input.CatalogModelID <= 0 {
		return nil, false, fmt.Errorf("%w: organization_id, project_id, and catalog_model_id are required", ErrInvalidInput)
	}
	if input.ProjectKeyID < 0 || input.ActorUserID < 0 || input.ParentOperationID < 0 || input.MaxChargeQuota < 0 {
		return nil, false, fmt.Errorf("%w: negative identifier or max_charge_quota is not allowed", ErrInvalidInput)
	}
	if opType == "" || scenario == "" || requestedModel == "" || payloadHash == "" {
		return nil, false, fmt.Errorf("%w: operation_type, scenario, requested_model, and payload_hash are required", ErrInvalidInput)
	}
	if err := validateOptionalJSONText("admission_snapshot", input.AdmissionSnapshot); err != nil {
		return nil, false, err
	}

	var keyHash, actorScopeHash string
	if idemKey != "" {
		keyHash = SHA256Hex(idemKey)
		actorScopeHash = strings.TrimSpace(input.ActorScopeHash)
		if actorScopeHash == "" {
			actorScopeHash = SHA256Hex(fmt.Sprintf("pk:%d|usr:%d", input.ProjectKeyID, input.ActorUserID))
		}
	}

	ttl := input.IdempotencyTTL
	if ttl <= 0 {
		ttl = defaultIdempotencyTTL
	}

	now := s.currentTime()
	var resultOp Operation
	var replayed bool

	txErr := db.Transaction(func(tx *gorm.DB) error {
		if idemKey != "" {
			var existingKey IdempotencyKey
			err := lockForUpdate(tx).
				Where("organization_id = ? AND project_id = ? AND actor_scope_hash = ? AND operation_name = ? AND key_hash = ?",
					input.OrganizationID, input.ProjectID, actorScopeHash, opType, keyHash).
				First(&existingKey).Error
			if err == nil {
				if existingKey.ExpiresAt > now {
					if existingKey.PayloadHash != payloadHash {
						return ErrIdempotencyConflict
					}
					if err := tx.Where("id = ? AND organization_id = ? AND project_id = ?",
						existingKey.OperationID, input.OrganizationID, input.ProjectID).
						First(&resultOp).Error; err != nil {
						if errors.Is(err, gorm.ErrRecordNotFound) {
							return ErrNotFound
						}
						return fmt.Errorf("%w: load replayed operation: %v", ErrMaaSUnavailable, err)
					}
					replayed = true
					return nil
				}
				// Expired idempotency key: remove before inserting a fresh record.
				if err := tx.Delete(&existingKey).Error; err != nil {
					return fmt.Errorf("%w: delete expired idempotency key: %v", ErrMaaSUnavailable, err)
				}
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("%w: lookup idempotency key: %v", ErrMaaSUnavailable, err)
			}
		}

		pubID, err := NewPublicID(opPublicIDPrefix)
		if err != nil {
			return fmt.Errorf("%w: generate operation public id: %v", ErrMaaSUnavailable, err)
		}
		reqID := strings.TrimSpace(input.RequestID)
		if reqID == "" {
			reqID, err = NewPublicID(opRequestIDPrefix)
			if err != nil {
				return fmt.Errorf("%w: generate request id: %v", ErrMaaSUnavailable, err)
			}
		}
		rootReqID := strings.TrimSpace(input.RootRequestID)
		if rootReqID == "" {
			rootReqID = reqID
		}

		op := Operation{
			PublicID:           pubID,
			RootRequestID:      rootReqID,
			RequestID:          reqID,
			ParentRequestID:    strings.TrimSpace(input.ParentRequestID),
			ParentOperationID:  input.ParentOperationID,
			OrganizationID:     input.OrganizationID,
			ProjectID:          input.ProjectID,
			ProjectKeyID:       input.ProjectKeyID,
			ActorUserID:        input.ActorUserID,
			OperationType:      opType,
			Scenario:           scenario,
			RequestedModel:     requestedModel,
			CatalogModelID:     input.CatalogModelID,
			ResolvedRevisionID: input.ResolvedRevisionID,
			SalePriceRevID:     input.SalePriceRevID,
			PayloadHash:        payloadHash,
			MaxChargeQuota:     input.MaxChargeQuota,
			AdmissionSnapshot:  input.AdmissionSnapshot,
			ExecutionState:     ExecStateAdmitted,
			DeliveryState:      DeliveryStatePending,
			FundingState:       FundingStateReserved,
			Version:            1,
			CreatedAt:          now,
			UpdatedAt:          now,
		}
		if err := tx.Create(&op).Error; err != nil {
			return fmt.Errorf("%w: create operation: %v", ErrMaaSUnavailable, err)
		}

		if idemKey != "" {
			idemRecord := IdempotencyKey{
				OrganizationID: input.OrganizationID,
				ProjectID:      input.ProjectID,
				ActorScopeHash: actorScopeHash,
				OperationName:  opType,
				KeyHash:        keyHash,
				PayloadHash:    payloadHash,
				OperationID:    op.ID,
				ExpiresAt:      now + int64(ttl.Seconds()),
				CreatedAt:      now,
			}
			if err := tx.Create(&idemRecord).Error; err != nil {
				if isUniqueConstraintError(err) {
					return errIdempotencyRace
				}
				return fmt.Errorf("%w: create idempotency key: %v", ErrMaaSUnavailable, err)
			}
		}

		resultOp = op
		return nil
	})

	if errors.Is(txErr, errIdempotencyRace) {
		var winner IdempotencyKey
		if err := db.Where("organization_id = ? AND project_id = ? AND actor_scope_hash = ? AND operation_name = ? AND key_hash = ?",
			input.OrganizationID, input.ProjectID, actorScopeHash, opType, keyHash).
			First(&winner).Error; err != nil {
			return nil, false, fmt.Errorf("%w: resolve idempotency race: %v", ErrMaaSUnavailable, err)
		}
		if winner.PayloadHash != payloadHash {
			return nil, false, ErrIdempotencyConflict
		}
		var op Operation
		if err := db.Where("id = ? AND organization_id = ? AND project_id = ?",
			winner.OperationID, input.OrganizationID, input.ProjectID).
			First(&op).Error; err != nil {
			return nil, false, fmt.Errorf("%w: load winning idempotent operation: %v", ErrMaaSUnavailable, err)
		}
		return &op, true, nil
	}
	if txErr != nil {
		return nil, false, txErr
	}

	return &resultOp, replayed, nil
}

// CreateAttemptBeforeDispatch persists an OperationAttempt BEFORE calling the upstream provider
// and transitions the parent Operation.ExecutionState to dispatching via version CAS.
func (s *OperationService) CreateAttemptBeforeDispatch(ctx context.Context, input CreateAttemptInput) (*OperationAttempt, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}

	if input.OperationID <= 0 || input.BindingID <= 0 || input.ChannelID <= 0 {
		return nil, fmt.Errorf("%w: operation_id, binding_id, and channel_id are required", ErrInvalidInput)
	}
	if input.RetryNo < 0 || input.FallbackNo < 0 || input.CostPriceRevID < 0 || input.EstimatedCostQuota < 0 {
		return nil, fmt.Errorf("%w: retry_no, fallback_no, cost_price_rev_id, and estimated_cost_quota must be non-negative", ErrInvalidInput)
	}
	if err := validateOptionalJSONText("cost_snapshot", input.CostSnapshot); err != nil {
		return nil, err
	}

	now := s.currentTime()
	nextRunAt := input.NextRunAt
	if nextRunAt <= 0 {
		nextRunAt = now
	}

	var attempt OperationAttempt
	err = db.Transaction(func(tx *gorm.DB) error {
		var op Operation
		if err := lockForUpdate(tx).Where("id = ?", input.OperationID).First(&op).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load operation for attempt: %v", ErrMaaSUnavailable, err)
		}
		if slices.Contains(validTerminalExecStates, op.ExecutionState) {
			return fmt.Errorf("%w: operation %d is already in terminal state %s", ErrConflict, op.ID, op.ExecutionState)
		}

		var lastAttempt OperationAttempt
		nextAttemptNo := 1
		if err := tx.Where("operation_id = ?", op.ID).Order("attempt_no DESC").First(&lastAttempt).Error; err == nil {
			nextAttemptNo = lastAttempt.AttemptNo + 1
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("%w: query last attempt number: %v", ErrMaaSUnavailable, err)
		}

		res := tx.Model(&Operation{}).
			Where("id = ? AND version = ?", op.ID, op.Version).
			Updates(map[string]any{
				"execution_state": ExecStateDispatching,
				"version":         op.Version + 1,
				"updated_at":      now,
			})
		if res.Error != nil {
			return fmt.Errorf("%w: update operation dispatching state: %v", ErrMaaSUnavailable, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrVersionConflict
		}

		attempt = OperationAttempt{
			OperationID:        op.ID,
			AttemptNo:          nextAttemptNo,
			RetryNo:            input.RetryNo,
			FallbackNo:         input.FallbackNo,
			BindingID:          input.BindingID,
			ChannelID:          input.ChannelID,
			CostPriceRevID:     input.CostPriceRevID,
			CredentialRef:      strings.TrimSpace(input.CredentialRef),
			SubmitState:        AttemptSubmitPending,
			EstimatedCostQuota: input.EstimatedCostQuota,
			ActualCostQuota:    0,
			CostSnapshot:       input.CostSnapshot,
			LeaseVersion:       1,
			NextRunAt:          nextRunAt,
			HTTPStatus:         0,
			CreatedAt:          now,
			UpdatedAt:          now,
		}
		if err := tx.Create(&attempt).Error; err != nil {
			if isUniqueConstraintError(err) {
				return ErrConflict
			}
			return fmt.Errorf("%w: create operation attempt: %v", ErrMaaSUnavailable, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return &attempt, nil
}

// CompleteAttempt updates an OperationAttempt with its provider outcome and idempotently appends
// an immutable cost ChargeRecord for every billable attempt (including billable failures).
func (s *OperationService) CompleteAttempt(ctx context.Context, input CompleteAttemptInput) (*OperationAttempt, *ChargeRecord, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, nil, err
	}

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

	now := s.currentTime()
	var attempt OperationAttempt
	var charge *ChargeRecord

	err = db.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where("id = ?", input.AttemptID).First(&attempt).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load operation attempt: %v", ErrMaaSUnavailable, err)
		}

		if attempt.SubmitState == AttemptSubmitSucceeded || attempt.SubmitState == AttemptSubmitFailed {
			if attempt.SubmitState != submitState || attempt.ActualCostQuota != input.ActualCostQuota {
				return fmt.Errorf("%w: attempt %d is already in terminal state %s", ErrConflict, attempt.ID, attempt.SubmitState)
			}
			if input.Billable || attempt.ActualCostQuota > 0 {
				bizKey := fmt.Sprintf("cost:op:%d:attempt:%d", attempt.OperationID, attempt.AttemptNo)
				var existingCharge ChargeRecord
				if err := tx.Where("business_key = ?", bizKey).First(&existingCharge).Error; err == nil {
					charge = &existingCharge
				} else if !errors.Is(err, gorm.ErrRecordNotFound) {
					return fmt.Errorf("%w: lookup cost charge record: %v", ErrMaaSUnavailable, err)
				}
			}
			return nil
		}

		var op Operation
		if err := tx.Where("id = ?", attempt.OperationID).First(&op).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load parent operation: %v", ErrMaaSUnavailable, err)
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
			return fmt.Errorf("%w: update operation attempt: %v", ErrMaaSUnavailable, err)
		}
		attempt.SubmitState = submitState
		attempt.ProviderRequestID = providerReqID
		attempt.ProviderTaskID = providerTaskID
		attempt.ActualCostQuota = input.ActualCostQuota
		attempt.HTTPStatus = input.HTTPStatus
		attempt.ErrorMessage = input.ErrorMessage
		attempt.UpdatedAt = now

		if !input.Billable && input.ActualCostQuota == 0 {
			return nil
		}

		bizKey := fmt.Sprintf("cost:op:%d:attempt:%d", attempt.OperationID, attempt.AttemptNo)
		var existingCharge ChargeRecord
		if err := tx.Where("business_key = ?", bizKey).First(&existingCharge).Error; err == nil {
			charge = &existingCharge
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("%w: lookup cost charge record: %v", ErrMaaSUnavailable, err)
		}

		chargePubID, err := NewPublicID(chargePublicIDPrefix)
		if err != nil {
			return fmt.Errorf("%w: generate charge public id: %v", ErrMaaSUnavailable, err)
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
			return fmt.Errorf("%w: create cost charge record: %v", ErrMaaSUnavailable, err)
		}
		charge = &record
		return nil
	})
	if err != nil {
		return nil, nil, err
	}

	return &attempt, charge, nil
}

func validateUsageEventInput(input RecordUsageEventInput) (UsageEvent, error) {
	source := strings.TrimSpace(input.Source)
	eventKey := strings.TrimSpace(input.EventKey)
	normVersion := strings.TrimSpace(input.NormalizationVersion)
	completeness := strings.TrimSpace(input.Completeness)

	if input.OperationID <= 0 || input.AttemptID < 0 {
		return UsageEvent{}, fmt.Errorf("%w: valid operation_id and non-negative attempt_id are required", ErrInvalidInput)
	}
	if !IsValidUsageSource(source) {
		return UsageEvent{}, fmt.Errorf("%w: invalid usage source %q", ErrInvalidInput, source)
	}
	if eventKey == "" || len(eventKey) > 128 {
		return UsageEvent{}, fmt.Errorf("%w: event_key is required and must be <= 128 bytes", ErrInvalidInput)
	}
	if len(input.EvidenceRef) > maxOperationTextBytes {
		return UsageEvent{}, fmt.Errorf("%w: evidence_ref exceeds %d bytes", ErrInvalidInput, maxOperationTextBytes)
	}
	if strings.TrimSpace(input.NormalizedUsage) == "" {
		return UsageEvent{}, fmt.Errorf("%w: normalized_usage is required", ErrInvalidInput)
	}
	if err := validateOptionalJSONText("normalized_usage", input.NormalizedUsage); err != nil {
		return UsageEvent{}, err
	}
	if normVersion == "" {
		normVersion = "v1"
	}
	if completeness == "" {
		completeness = UsageCompletenessComplete
	} else if !slices.Contains(validUsageCompletenessValues, completeness) {
		return UsageEvent{}, fmt.Errorf("%w: invalid usage completeness %q", ErrInvalidInput, completeness)
	}

	return UsageEvent{
		OperationID:          input.OperationID,
		AttemptID:            input.AttemptID,
		Source:               source,
		EventKey:             eventKey,
		EvidenceRef:          input.EvidenceRef,
		NormalizedUsage:      input.NormalizedUsage,
		NormalizationVersion: normVersion,
		Completeness:         completeness,
	}, nil
}

// RecordUsageEvent idempotently appends a normalized UsageEvent keyed by its unique EventKey.
func (s *OperationService) RecordUsageEvent(ctx context.Context, input RecordUsageEventInput) (*UsageEvent, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}

	evt, err := validateUsageEventInput(input)
	if err != nil {
		return nil, err
	}

	now := s.currentTime()
	evt.CreatedAt = now

	var result UsageEvent
	txErr := db.Transaction(func(tx *gorm.DB) error {
		var existing UsageEvent
		if err := tx.Where("event_key = ?", evt.EventKey).First(&existing).Error; err == nil {
			result = existing
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("%w: lookup usage event: %v", ErrMaaSUnavailable, err)
		}

		if err := tx.Create(&evt).Error; err != nil {
			if isUniqueConstraintError(err) {
				return errUsageEventRace
			}
			return fmt.Errorf("%w: create usage event: %v", ErrMaaSUnavailable, err)
		}
		result = evt
		return nil
	})
	if errors.Is(txErr, errUsageEventRace) {
		var existing UsageEvent
		if err := db.Where("event_key = ?", evt.EventKey).First(&existing).Error; err != nil {
			return nil, fmt.Errorf("%w: resolve usage event race: %v", ErrMaaSUnavailable, err)
		}
		return &existing, nil
	}
	if txErr != nil {
		return nil, txErr
	}

	return &result, nil
}

// FinalizeOperationAndEnqueueOutbox atomically updates Operation terminal states via CAS Version,
// optionally appends a UsageEvent, and inserts a transactional OutboxEvent in the same transaction.
func (s *OperationService) FinalizeOperationAndEnqueueOutbox(ctx context.Context, input FinalizeOperationInput) (*Operation, *OutboxEvent, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, nil, err
	}

	execState := strings.TrimSpace(input.ExecutionState)
	deliveryState := strings.TrimSpace(input.DeliveryState)
	fundingState := strings.TrimSpace(input.FundingState)

	if input.OperationID <= 0 || input.LatencyMs < 0 || input.TTFTMs < 0 {
		return nil, nil, fmt.Errorf("%w: valid operation_id and non-negative latencies are required", ErrInvalidInput)
	}
	if !slices.Contains(validTerminalExecStates, execState) {
		return nil, nil, fmt.Errorf("%w: invalid terminal execution_state %q", ErrInvalidInput, execState)
	}
	if !slices.Contains(validDeliveryStates, deliveryState) {
		return nil, nil, fmt.Errorf("%w: invalid delivery_state %q", ErrInvalidInput, deliveryState)
	}
	if !slices.Contains(validFinalizeFundingStates, fundingState) {
		return nil, nil, fmt.Errorf("%w: invalid finalize funding_state %q", ErrInvalidInput, fundingState)
	}
	if err := validateOptionalJSONText("outbox_payload", input.OutboxPayload); err != nil {
		return nil, nil, err
	}

	var usageToCreate *UsageEvent
	if input.UsageEvent != nil {
		uInput := *input.UsageEvent
		if uInput.OperationID == 0 {
			uInput.OperationID = input.OperationID
		}
		if uInput.OperationID != input.OperationID {
			return nil, nil, fmt.Errorf("%w: usage event operation_id mismatch", ErrInvalidInput)
		}
		validated, err := validateUsageEventInput(uInput)
		if err != nil {
			return nil, nil, err
		}
		usageToCreate = &validated
	}

	eventKey := strings.TrimSpace(input.OutboxEventKey)
	if eventKey == "" {
		eventKey = fmt.Sprintf("op:%d:finalize:%s", input.OperationID, fundingState)
	}
	if len(eventKey) > 128 {
		return nil, nil, fmt.Errorf("%w: outbox_event_key exceeds 128 bytes", ErrInvalidInput)
	}

	eventType := strings.TrimSpace(input.OutboxEventType)
	if eventType == "" {
		switch fundingState {
		case FundingStateSettlementPending:
			eventType = "operation.settlement_pending"
		case FundingStateReleasePending:
			eventType = "operation.release_pending"
		default:
			eventType = "operation.reconciliation_required"
		}
	}

	destination := strings.TrimSpace(input.OutboxDestination)
	if destination == "" {
		destination = "internal"
	}

	maxAttempts := input.OutboxMaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = defaultOutboxMaxTries
	}

	now := s.currentTime()
	var resultOp Operation
	var resultOutbox OutboxEvent

	err = db.Transaction(func(tx *gorm.DB) error {
		var op Operation
		if err := lockForUpdate(tx).Where("id = ?", input.OperationID).First(&op).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load operation for finalize: %v", ErrMaaSUnavailable, err)
		}
		if input.ExpectedVersion > 0 && op.Version != input.ExpectedVersion {
			return ErrVersionConflict
		}

		errCode := strings.TrimSpace(input.ErrorCode)
		res := tx.Model(&Operation{}).
			Where("id = ? AND version = ?", op.ID, op.Version).
			Updates(map[string]any{
				"execution_state": execState,
				"delivery_state":  deliveryState,
				"funding_state":   fundingState,
				"latency_ms":      input.LatencyMs,
				"ttft_ms":         input.TTFTMs,
				"error_code":      errCode,
				"version":         op.Version + 1,
				"updated_at":      now,
			})
		if res.Error != nil {
			return fmt.Errorf("%w: finalize operation: %v", ErrMaaSUnavailable, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrVersionConflict
		}

		op.ExecutionState = execState
		op.DeliveryState = deliveryState
		op.FundingState = fundingState
		op.LatencyMs = input.LatencyMs
		op.TTFTMs = input.TTFTMs
		op.ErrorCode = errCode
		op.Version++
		op.UpdatedAt = now

		if usageToCreate != nil {
			var existingUsage UsageEvent
			if err := tx.Where("event_key = ?", usageToCreate.EventKey).First(&existingUsage).Error; errors.Is(err, gorm.ErrRecordNotFound) {
				usageToCreate.CreatedAt = now
				if err := tx.Create(usageToCreate).Error; err != nil {
					return fmt.Errorf("%w: create usage event during finalize: %v", ErrMaaSUnavailable, err)
				}
			} else if err != nil {
				return fmt.Errorf("%w: check usage event during finalize: %v", ErrMaaSUnavailable, err)
			}
		}

		payload := input.OutboxPayload
		if strings.TrimSpace(payload) == "" {
			rawPayload, err := common.Marshal(map[string]any{
				"operation_id":    op.ID,
				"public_id":       op.PublicID,
				"organization_id": op.OrganizationID,
				"project_id":      op.ProjectID,
				"execution_state": op.ExecutionState,
				"delivery_state":  op.DeliveryState,
				"funding_state":   op.FundingState,
				"error_code":      op.ErrorCode,
			})
			if err != nil {
				return fmt.Errorf("%w: marshal outbox payload: %v", ErrMaaSUnavailable, err)
			}
			payload = string(rawPayload)
		}

		var existingOutbox OutboxEvent
		if err := tx.Where("event_key = ?", eventKey).First(&existingOutbox).Error; err == nil {
			if existingOutbox.AggregateID != op.ID {
				return ErrConflict
			}
			resultOp = op
			resultOutbox = existingOutbox
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("%w: check outbox event: %v", ErrMaaSUnavailable, err)
		}

		outboxEvt := OutboxEvent{
			EventKey:      eventKey,
			AggregateType: "operation",
			AggregateID:   op.ID,
			EventType:     eventType,
			Destination:   destination,
			Payload:       payload,
			State:         OutboxStatePending,
			Attempts:      0,
			MaxAttempts:   maxAttempts,
			NextRunAt:     now,
			LeaseVersion:  1,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		if err := tx.Create(&outboxEvt).Error; err != nil {
			if isUniqueConstraintError(err) {
				return ErrConflict
			}
			return fmt.Errorf("%w: create outbox event: %v", ErrMaaSUnavailable, err)
		}

		resultOp = op
		resultOutbox = outboxEvt
		return nil
	})
	if err != nil {
		return nil, nil, err
	}

	return &resultOp, &resultOutbox, nil
}

// GetOperationByPublicID returns a tenant-scoped operation along with customer-safe attempt views
// (internal provider/channel/binding/cost details stripped), usage events, and sale charge records.
func (s *OperationService) GetOperationByPublicID(ctx context.Context, orgID, projectID int64, publicID string) (*OperationDetail, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}

	publicID = strings.TrimSpace(publicID)
	if orgID <= 0 || projectID <= 0 || publicID == "" {
		return nil, fmt.Errorf("%w: organization_id, project_id, and public_id are required", ErrInvalidInput)
	}

	var op Operation
	if err := db.Where("organization_id = ? AND project_id = ? AND public_id = ?", orgID, projectID, publicID).
		First(&op).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: load operation by public id: %v", ErrMaaSUnavailable, err)
	}

	var rawAttempts []OperationAttempt
	if err := db.Where("operation_id = ?", op.ID).Order("attempt_no ASC").Find(&rawAttempts).Error; err != nil {
		return nil, fmt.Errorf("%w: load operation attempts: %v", ErrMaaSUnavailable, err)
	}
	attempts := make([]CustomerAttemptView, len(rawAttempts))
	for i, a := range rawAttempts {
		attempts[i] = CustomerAttemptView{
			ID:          a.ID,
			OperationID: a.OperationID,
			AttemptNo:   a.AttemptNo,
			RetryNo:     a.RetryNo,
			FallbackNo:  a.FallbackNo,
			SubmitState: a.SubmitState,
			HTTPStatus:  a.HTTPStatus,
			CreatedAt:   a.CreatedAt,
			UpdatedAt:   a.UpdatedAt,
		}
	}

	var usageEvents []UsageEvent
	if err := db.Where("operation_id = ?", op.ID).Order("id ASC").Find(&usageEvents).Error; err != nil {
		return nil, fmt.Errorf("%w: load operation usage events: %v", ErrMaaSUnavailable, err)
	}
	if usageEvents == nil {
		usageEvents = []UsageEvent{}
	}

	var saleCharges []ChargeRecord
	if err := db.Where("operation_id = ? AND record_type = ?", op.ID, ChargeTypeSale).
		Order("id ASC").
		Find(&saleCharges).Error; err != nil {
		return nil, fmt.Errorf("%w: load operation sale charges: %v", ErrMaaSUnavailable, err)
	}
	if saleCharges == nil {
		saleCharges = []ChargeRecord{}
	}

	return &OperationDetail{
		Operation:   op,
		Attempts:    attempts,
		UsageEvents: usageEvents,
		SaleCharges: saleCharges,
	}, nil
}

// ListOperations returns a paginated list of operations scoped to an organization (and optional filters).
func (s *OperationService) ListOperations(ctx context.Context, input ListOperationsInput) ([]Operation, int64, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, 0, err
	}
	if input.OrganizationID <= 0 {
		return nil, 0, fmt.Errorf("%w: organization_id is required", ErrInvalidInput)
	}

	page := max(input.Page, 1)
	pageSize := input.PageSize
	if pageSize <= 0 {
		pageSize = opDefaultPageSize
	}
	pageSize = min(pageSize, opMaxPageSize)

	query := db.Model(&Operation{}).Where("organization_id = ?", input.OrganizationID)
	if input.ProjectID > 0 {
		query = query.Where("project_id = ?", input.ProjectID)
	}
	if input.CatalogModelID > 0 {
		query = query.Where("catalog_model_id = ?", input.CatalogModelID)
	}
	if execState := strings.TrimSpace(input.ExecutionState); execState != "" {
		query = query.Where("execution_state = ?", execState)
	}
	if fundingState := strings.TrimSpace(input.FundingState); fundingState != "" {
		query = query.Where("funding_state = ?", fundingState)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: count operations: %v", ErrMaaSUnavailable, err)
	}
	if total == 0 {
		return []Operation{}, 0, nil
	}

	var ops []Operation
	offset := (page - 1) * pageSize
	if err := query.Order("created_at DESC, id DESC").Offset(offset).Limit(pageSize).Find(&ops).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: list operations: %v", ErrMaaSUnavailable, err)
	}
	return ops, total, nil
}
