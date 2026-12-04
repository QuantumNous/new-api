package maas

import (
	"slices"

	"gorm.io/gorm"
)

// Price revision kinds, targets, and lifecycle statuses.
const (
	PriceKindSale = "sale"
	PriceKindCost = "cost"

	PriceTargetModelRevision   = "model_revision"
	PriceTargetEndpointBinding = "endpoint_binding"

	PriceStatusDraft      = "draft"
	PriceStatusPublished  = "published"
	PriceStatusDeprecated = "deprecated"

	RoundingModeHalfUp = "half_up"
	RoundingModeCeil   = "ceil"
)

// Billing account, reservation, budget, and operation statuses.
const (
	BillingAccountStatusActive = "active"
	BillingAccountStatusFrozen = "frozen"

	ReservationStateReserved = "reserved"
	ReservationStateSettled  = "settled"
	ReservationStateReleased = "released"
	ReservationStateExpired  = "expired"

	BudgetScopeOrganization = "organization"
	BudgetScopeProject      = "project"
	BudgetScopeProjectKey   = "project_key"

	BudgetHoldStateHeld     = "held"
	BudgetHoldStateSettled  = "settled"
	BudgetHoldStateReleased = "released"

	BillingOpTypeDeposit    = "deposit"
	BillingOpTypeReserve    = "reserve"
	BillingOpTypeCapture    = "capture"
	BillingOpTypeRelease    = "release"
	BillingOpTypeRefund     = "refund"
	BillingOpTypeChargeback = "chargeback"
	BillingOpTypeAdjustment = "adjustment"

	BillingOpStatePending   = "pending"
	BillingOpStateApplied   = "applied"
	BillingOpStateFailed    = "failed"
	BillingOpStateReconcile = "reconciliation_required"
)

// Operation three-axis states (execution, delivery, funding).
const (
	ExecStateAdmitted        = "admitted"
	ExecStateDispatching     = "dispatching"
	ExecStateQueued          = "queued"
	ExecStateRunning         = "running"
	ExecStateSucceeded       = "succeeded"
	ExecStateFailed          = "failed"
	ExecStateCancelRequested = "cancel_requested"
	ExecStateCancelled       = "cancelled"
	ExecStateOutcomeUnknown  = "outcome_unknown"

	DeliveryStatePending        = "pending"
	DeliveryStateTransferring   = "transferring"
	DeliveryStateReady          = "ready"
	DeliveryStateTransferFailed = "transfer_failed"
	DeliveryStateExpired        = "expired"

	FundingStateReserved               = "reserved"
	FundingStateSettlementPending      = "settlement_pending"
	FundingStateSettled                = "settled"
	FundingStateReleasePending         = "release_pending"
	FundingStateReleased               = "released"
	FundingStateReconciliationRequired = "reconciliation_required"

	AttemptSubmitPending   = "pending"
	AttemptSubmitSubmitted = "submitted"
	AttemptSubmitSucceeded = "succeeded"
	AttemptSubmitFailed    = "failed"
	AttemptSubmitUnknown   = "outcome_unknown"
)

// Usage event, charge record, outbox, and payment event constants.
const (
	UsageSourceUpstream   = "upstream"
	UsageSourceStream     = "stream"
	UsageSourceEstimated  = "estimated"
	UsageSourceReconciled = "reconciled"

	UsageCompletenessComplete = "complete"
	UsageCompletenessPartial  = "partial"
	UsageCompletenessMissing  = "missing"

	ChargeTypeSale       = "sale"
	ChargeTypeCost       = "cost"
	ChargeTypeAdjustment = "adjustment"

	ChargeConfidenceConfirmed = "confirmed"
	ChargeConfidenceEstimated = "estimated"
	ChargeConfidenceProvisory = "provisional"

	OutboxStatePending    = "pending"
	OutboxStateProcessing = "processing"
	OutboxStateCompleted  = "completed"
	OutboxStateDeadLetter = "dead_letter"

	PaymentEventStateReceived  = "received"
	PaymentEventStateApplied   = "applied"
	PaymentEventStateFailed    = "failed"
	PaymentEventStateReconcile = "reconciliation_required"
)

var (
	validPriceKinds        = []string{PriceKindSale, PriceKindCost}
	validPriceTargets      = []string{PriceTargetModelRevision, PriceTargetEndpointBinding}
	validPriceStatuses     = []string{PriceStatusDraft, PriceStatusPublished, PriceStatusDeprecated}
	validBudgetScopes      = []string{BudgetScopeOrganization, BudgetScopeProject, BudgetScopeProjectKey}
	validBillingOpTypes    = []string{BillingOpTypeDeposit, BillingOpTypeReserve, BillingOpTypeCapture, BillingOpTypeRelease, BillingOpTypeRefund, BillingOpTypeChargeback, BillingOpTypeAdjustment}
	validUsageSources      = []string{UsageSourceUpstream, UsageSourceStream, UsageSourceEstimated, UsageSourceReconciled}
	validChargeTypes       = []string{ChargeTypeSale, ChargeTypeCost, ChargeTypeAdjustment}
	validChargeConfidences = []string{ChargeConfidenceConfirmed, ChargeConfidenceEstimated, ChargeConfidenceProvisory}
)

func IsValidPriceKind(v string) bool        { return slices.Contains(validPriceKinds, v) }
func IsValidPriceTarget(v string) bool      { return slices.Contains(validPriceTargets, v) }
func IsValidPriceStatus(v string) bool      { return slices.Contains(validPriceStatuses, v) }
func IsValidBudgetScope(v string) bool      { return slices.Contains(validBudgetScopes, v) }
func IsValidBillingOpType(v string) bool    { return slices.Contains(validBillingOpTypes, v) }
func IsValidUsageSource(v string) bool      { return slices.Contains(validUsageSources, v) }
func IsValidChargeType(v string) bool       { return slices.Contains(validChargeTypes, v) }
func IsValidChargeConfidence(v string) bool { return slices.Contains(validChargeConfidences, v) }

// PriceRevision stores an immutable sale or cost pricing specification backed by billingexpr
// (table: maas_price_revisions).
type PriceRevision struct {
	ID                  int64  `json:"id" gorm:"primaryKey"`
	PublicID            string `json:"public_id" gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_price_rev_public_id"`
	Kind                string `json:"kind" gorm:"type:varchar(16);not null;uniqueIndex:idx_maas_price_rev_unique,priority:1"`
	TargetType          string `json:"target_type" gorm:"type:varchar(32);not null;uniqueIndex:idx_maas_price_rev_unique,priority:2"`
	TargetID            int64  `json:"target_id" gorm:"not null;uniqueIndex:idx_maas_price_rev_unique,priority:3;index:idx_maas_price_rev_target"`
	Revision            string `json:"revision" gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_price_rev_unique,priority:4"`
	Expression          string `json:"expression" gorm:"type:text;not null"`
	ExpressionVersion   string `json:"expression_version" gorm:"type:varchar(16);not null"`
	Unit                string `json:"unit" gorm:"type:varchar(24);not null"`
	Currency            string `json:"currency" gorm:"type:varchar(12);not null"`
	QuotaPerUnit        int64  `json:"quota_per_unit" gorm:"type:bigint;not null"`
	RoundingMode        string `json:"rounding_mode" gorm:"type:varchar(24);not null"`
	MinChargeQuota      int64  `json:"min_charge_quota" gorm:"type:bigint;not null"`
	MaxCostPerOperation int64  `json:"max_cost_per_operation" gorm:"type:bigint;not null"`
	Source              string `json:"source" gorm:"type:varchar(64);not null"`
	EvidenceRef         string `json:"evidence_ref" gorm:"type:text"`
	EffectiveFrom       int64  `json:"effective_from" gorm:"type:bigint;not null"`
	Status              string `json:"status" gorm:"type:varchar(24);not null;index:idx_maas_price_rev_status"`
	Version             int64  `json:"version" gorm:"not null"`
	CreatedAt           int64  `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt           int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (PriceRevision) TableName() string { return "maas_price_revisions" }

func (p *PriceRevision) BeforeCreate(_ *gorm.DB) error {
	p.Revision = NormalizeASCIIKey(p.Revision)
	if p.Version == 0 {
		p.Version = 1
	}
	if p.Status == "" {
		p.Status = PriceStatusDraft
	}
	if p.ExpressionVersion == "" {
		p.ExpressionVersion = "v1"
	}
	if p.Currency == "" {
		p.Currency = "USD"
	}
	if p.RoundingMode == "" {
		p.RoundingMode = RoundingModeHalfUp
	}
	return nil
}

// BillingAccount is the authoritative prepaid funding account for an organization
// (table: maas_billing_accounts).
type BillingAccount struct {
	ID                       int64  `json:"id" gorm:"primaryKey"`
	PublicID                 string `json:"public_id" gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_billing_acct_public_id"`
	OrganizationID           int64  `json:"organization_id" gorm:"not null;uniqueIndex:idx_maas_billing_acct_org"`
	Currency                 string `json:"currency" gorm:"type:varchar(12);not null"`
	AvailableQuota           int64  `json:"available_quota" gorm:"type:bigint;not null"`
	ReservedQuota            int64  `json:"reserved_quota" gorm:"type:bigint;not null"`
	LowBalanceThresholdQuota int64  `json:"low_balance_threshold_quota" gorm:"type:bigint;not null"`
	NextEntrySeq             int64  `json:"next_entry_seq" gorm:"type:bigint;not null"`
	Status                   string `json:"status" gorm:"type:varchar(24);not null;index:idx_maas_billing_acct_status"`
	FreezeReason             string `json:"freeze_reason" gorm:"type:varchar(255)"`
	Version                  int64  `json:"version" gorm:"not null"`
	CreatedAt                int64  `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt                int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (BillingAccount) TableName() string { return "maas_billing_accounts" }

func (a *BillingAccount) BeforeCreate(_ *gorm.DB) error {
	if a.Version == 0 {
		a.Version = 1
	}
	if a.Status == "" {
		a.Status = BillingAccountStatusActive
	}
	if a.Currency == "" {
		a.Currency = "USD"
	}
	if a.NextEntrySeq == 0 {
		a.NextEntrySeq = 1
	}
	return nil
}

// FundReservation tracks reserved, captured, and released quota per operation
// (table: maas_fund_reservations).
type FundReservation struct {
	ID            int64  `json:"id" gorm:"primaryKey"`
	OperationID   int64  `json:"operation_id" gorm:"not null;uniqueIndex:idx_maas_fund_res_op"`
	AccountID     int64  `json:"account_id" gorm:"not null;index:idx_maas_fund_res_acct_state,priority:1"`
	ReservedQuota int64  `json:"reserved_quota" gorm:"type:bigint;not null"`
	CapturedQuota int64  `json:"captured_quota" gorm:"type:bigint;not null"`
	ReleasedQuota int64  `json:"released_quota" gorm:"type:bigint;not null"`
	State         string `json:"state" gorm:"type:varchar(24);not null;index:idx_maas_fund_res_acct_state,priority:2"`
	ExpiresAt     int64  `json:"expires_at" gorm:"type:bigint;not null;index:idx_maas_fund_res_expires"`
	Version       int64  `json:"version" gorm:"not null"`
	CreatedAt     int64  `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt     int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (FundReservation) TableName() string { return "maas_fund_reservations" }

func (r *FundReservation) BeforeCreate(_ *gorm.DB) error {
	if r.Version == 0 {
		r.Version = 1
	}
	if r.State == "" {
		r.State = ReservationStateReserved
	}
	return nil
}

// BudgetPeriod tracks spent and in-flight reserved quota for an org, project, or key over a period
// (table: maas_budget_periods).
type BudgetPeriod struct {
	ID             int64  `json:"id" gorm:"primaryKey"`
	OrganizationID int64  `json:"organization_id" gorm:"not null;index:idx_maas_budget_org"`
	ScopeType      string `json:"scope_type" gorm:"type:varchar(24);not null;uniqueIndex:idx_maas_budget_scope_period,priority:1"`
	ScopeID        int64  `json:"scope_id" gorm:"not null;uniqueIndex:idx_maas_budget_scope_period,priority:2"`
	PeriodKey      string `json:"period_key" gorm:"type:varchar(32);not null;uniqueIndex:idx_maas_budget_scope_period,priority:3"`
	LimitQuota     int64  `json:"limit_quota" gorm:"type:bigint;not null"`
	ReservedQuota  int64  `json:"reserved_quota" gorm:"type:bigint;not null"`
	SpentQuota     int64  `json:"spent_quota" gorm:"type:bigint;not null"`
	ConfigSnapshot string `json:"config_snapshot" gorm:"type:text"`
	Version        int64  `json:"version" gorm:"not null"`
	CreatedAt      int64  `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt      int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (BudgetPeriod) TableName() string { return "maas_budget_periods" }

func (b *BudgetPeriod) BeforeCreate(_ *gorm.DB) error {
	if b.Version == 0 {
		b.Version = 1
	}
	return nil
}

// BudgetHold tracks an operation's in-flight budget reservation against a BudgetPeriod
// (table: maas_budget_holds).
type BudgetHold struct {
	ID             int64  `json:"id" gorm:"primaryKey"`
	OperationID    int64  `json:"operation_id" gorm:"not null;uniqueIndex:idx_maas_budget_hold_op_period,priority:1"`
	BudgetPeriodID int64  `json:"budget_period_id" gorm:"not null;uniqueIndex:idx_maas_budget_hold_op_period,priority:2"`
	HeldQuota      int64  `json:"held_quota" gorm:"type:bigint;not null"`
	SettledQuota   int64  `json:"settled_quota" gorm:"type:bigint;not null"`
	State          string `json:"state" gorm:"type:varchar(24);not null;index:idx_maas_budget_hold_state"`
	CreatedAt      int64  `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt      int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (BudgetHold) TableName() string { return "maas_budget_holds" }

func (h *BudgetHold) BeforeCreate(_ *gorm.DB) error {
	if h.State == "" {
		h.State = BudgetHoldStateHeld
	}
	return nil
}

// BillingOperation is an idempotent financial command keyed by business_key + intent_hash
// (table: maas_billing_operations).
type BillingOperation struct {
	ID             int64  `json:"id" gorm:"primaryKey"`
	PublicID       string `json:"public_id" gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_billing_op_public_id"`
	BusinessKey    string `json:"business_key" gorm:"type:varchar(128);not null;uniqueIndex:idx_maas_billing_op_biz_key"`
	OrganizationID int64  `json:"organization_id" gorm:"not null;index:idx_maas_billing_op_org_created,priority:1"`
	AccountID      int64  `json:"account_id" gorm:"not null;index:idx_maas_billing_op_acct"`
	OperationID    int64  `json:"operation_id" gorm:"not null;index:idx_maas_billing_op_op"`
	Type           string `json:"type" gorm:"type:varchar(24);not null;index:idx_maas_billing_op_type"`
	IntentHash     string `json:"intent_hash" gorm:"type:varchar(64);not null"`
	ChargeRef      string `json:"charge_ref" gorm:"type:varchar(128)"`
	RequestedQuota int64  `json:"requested_quota" gorm:"type:bigint;not null"`
	AppliedQuota   int64  `json:"applied_quota" gorm:"type:bigint;not null"`
	UncoveredQuota int64  `json:"uncovered_quota" gorm:"type:bigint;not null"`
	Currency       string `json:"currency" gorm:"type:varchar(12)"`
	SourceAmount   string `json:"source_amount" gorm:"type:varchar(48)"`
	Metadata       string `json:"metadata" gorm:"type:text"`
	State          string `json:"state" gorm:"type:varchar(32);not null;index:idx_maas_billing_op_state"`
	ErrorMessage   string `json:"error_message" gorm:"type:text"`
	CreatedAt      int64  `json:"created_at" gorm:"type:bigint;not null;index:idx_maas_billing_op_org_created,priority:2"`
	UpdatedAt      int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (BillingOperation) TableName() string { return "maas_billing_operations" }

func (o *BillingOperation) BeforeCreate(_ *gorm.DB) error {
	if o.State == "" {
		o.State = BillingOpStatePending
	}
	return nil
}

// LedgerEntry is an append-only double-entry balance mutation record
// (table: maas_ledger_entries).
type LedgerEntry struct {
	ID                 int64  `json:"id" gorm:"primaryKey"`
	BillingOperationID int64  `json:"billing_operation_id" gorm:"not null;index:idx_maas_ledger_billing_op"`
	OrganizationID     int64  `json:"organization_id" gorm:"not null;index:idx_maas_ledger_org_created,priority:1"`
	AccountID          int64  `json:"account_id" gorm:"not null;uniqueIndex:idx_maas_ledger_acct_seq,priority:1"`
	EntrySeq           int64  `json:"entry_seq" gorm:"type:bigint;not null;uniqueIndex:idx_maas_ledger_acct_seq,priority:2"`
	AvailableDelta     int64  `json:"available_delta" gorm:"type:bigint;not null"`
	ReservedDelta      int64  `json:"reserved_delta" gorm:"type:bigint;not null"`
	AvailableAfter     int64  `json:"available_after" gorm:"type:bigint;not null"`
	ReservedAfter      int64  `json:"reserved_after" gorm:"type:bigint;not null"`
	BusinessRef        string `json:"business_ref" gorm:"type:varchar(128);not null"`
	CreatedAt          int64  `json:"created_at" gorm:"type:bigint;not null;index:idx_maas_ledger_org_created,priority:2"`
}

func (LedgerEntry) TableName() string { return "maas_ledger_entries" }

// Operation represents a single logical customer request with three orthogonal state axes
// (table: maas_operations).
type Operation struct {
	ID                 int64  `json:"id" gorm:"primaryKey"`
	PublicID           string `json:"public_id" gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_op_public_id"`
	RootRequestID      string `json:"root_request_id" gorm:"type:varchar(64);not null;index:idx_maas_op_root_req"`
	RequestID          string `json:"request_id" gorm:"type:varchar(64);not null;index:idx_maas_op_req"`
	ParentRequestID    string `json:"parent_request_id" gorm:"type:varchar(64)"`
	ParentOperationID  int64  `json:"parent_operation_id" gorm:"not null"`
	OrganizationID     int64  `json:"organization_id" gorm:"not null;index:idx_maas_op_org_proj_time,priority:1"`
	ProjectID          int64  `json:"project_id" gorm:"not null;index:idx_maas_op_org_proj_time,priority:2"`
	ProjectKeyID       int64  `json:"project_key_id" gorm:"not null;index:idx_maas_op_key"`
	ActorUserID        int    `json:"actor_user_id" gorm:"not null"`
	OperationType      string `json:"operation_type" gorm:"type:varchar(48);not null"`
	Scenario           string `json:"scenario" gorm:"type:varchar(48);not null"`
	RequestedModel     string `json:"requested_model" gorm:"type:varchar(191);not null"`
	CatalogModelID     int64  `json:"catalog_model_id" gorm:"not null;index:idx_maas_op_model_time,priority:1"`
	ResolvedRevisionID int64  `json:"resolved_revision_id" gorm:"not null"`
	SalePriceRevID     int64  `json:"sale_price_rev_id" gorm:"not null"`
	PayloadHash        string `json:"payload_hash" gorm:"type:varchar(64);not null"`
	MaxChargeQuota     int64  `json:"max_charge_quota" gorm:"type:bigint;not null"`
	AdmissionSnapshot  string `json:"admission_snapshot" gorm:"type:text"`
	ExecutionState     string `json:"execution_state" gorm:"type:varchar(24);not null;index:idx_maas_op_recovery,priority:1"`
	DeliveryState      string `json:"delivery_state" gorm:"type:varchar(24);not null"`
	FundingState       string `json:"funding_state" gorm:"type:varchar(32);not null;index:idx_maas_op_recovery,priority:2"`
	LatencyMs          int64  `json:"latency_ms" gorm:"type:bigint;not null"`
	TTFTMs             int64  `json:"ttft_ms" gorm:"type:bigint;not null"`
	ErrorCode          string `json:"error_code" gorm:"type:varchar(64)"`
	Version            int64  `json:"version" gorm:"not null"`
	CreatedAt          int64  `json:"created_at" gorm:"type:bigint;not null;index:idx_maas_op_org_proj_time,priority:3;index:idx_maas_op_model_time,priority:2"`
	UpdatedAt          int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (Operation) TableName() string { return "maas_operations" }

func (o *Operation) BeforeCreate(_ *gorm.DB) error {
	if o.Version == 0 {
		o.Version = 1
	}
	if o.ExecutionState == "" {
		o.ExecutionState = ExecStateAdmitted
	}
	if o.DeliveryState == "" {
		o.DeliveryState = DeliveryStatePending
	}
	if o.FundingState == "" {
		o.FundingState = FundingStateReserved
	}
	return nil
}

// OperationAttempt records each outbound provider attempt for an Operation
// (table: maas_operation_attempts).
type OperationAttempt struct {
	ID                 int64  `json:"id" gorm:"primaryKey"`
	OperationID        int64  `json:"operation_id" gorm:"not null;uniqueIndex:idx_maas_attempt_op_no,priority:1"`
	AttemptNo          int    `json:"attempt_no" gorm:"not null;uniqueIndex:idx_maas_attempt_op_no,priority:2"`
	RetryNo            int    `json:"retry_no" gorm:"not null"`
	FallbackNo         int    `json:"fallback_no" gorm:"not null"`
	BindingID          int64  `json:"binding_id" gorm:"not null;index:idx_maas_attempt_binding"`
	ChannelID          int    `json:"channel_id" gorm:"not null"`
	CostPriceRevID     int64  `json:"cost_price_rev_id" gorm:"not null"`
	CredentialRef      string `json:"credential_ref" gorm:"type:varchar(128)"`
	ProviderRequestID  string `json:"provider_request_id" gorm:"type:varchar(128)"`
	ProviderTaskID     string `json:"provider_task_id" gorm:"type:varchar(128)"`
	SubmitState        string `json:"submit_state" gorm:"type:varchar(24);not null;index:idx_maas_attempt_lease,priority:1"`
	EstimatedCostQuota int64  `json:"estimated_cost_quota" gorm:"type:bigint;not null"`
	ActualCostQuota    int64  `json:"actual_cost_quota" gorm:"type:bigint;not null"`
	CostSnapshot       string `json:"cost_snapshot" gorm:"type:text"`
	LeaseVersion       int64  `json:"lease_version" gorm:"not null"`
	NextRunAt          int64  `json:"next_run_at" gorm:"type:bigint;not null;index:idx_maas_attempt_lease,priority:2"`
	HTTPStatus         int    `json:"http_status" gorm:"not null"`
	ErrorMessage       string `json:"error_message" gorm:"type:text"`
	CreatedAt          int64  `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt          int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (OperationAttempt) TableName() string { return "maas_operation_attempts" }

func (a *OperationAttempt) BeforeCreate(_ *gorm.DB) error {
	if a.SubmitState == "" {
		a.SubmitState = AttemptSubmitPending
	}
	if a.LeaseVersion == 0 {
		a.LeaseVersion = 1
	}
	return nil
}

// IdempotencyKey enforces tenant+actor+operation scoped request deduplication
// (table: maas_idempotency_keys).
type IdempotencyKey struct {
	ID             int64  `json:"id" gorm:"primaryKey"`
	OrganizationID int64  `json:"organization_id" gorm:"not null;uniqueIndex:idx_maas_idem_scope,priority:1"`
	ProjectID      int64  `json:"project_id" gorm:"not null;uniqueIndex:idx_maas_idem_scope,priority:2"`
	ActorScopeHash string `json:"actor_scope_hash" gorm:"type:varchar(64);not null;uniqueIndex:idx_maas_idem_scope,priority:3"`
	OperationName  string `json:"operation_name" gorm:"type:varchar(48);not null;uniqueIndex:idx_maas_idem_scope,priority:4"`
	KeyHash        string `json:"key_hash" gorm:"type:varchar(64);not null;uniqueIndex:idx_maas_idem_scope,priority:5"`
	PayloadHash    string `json:"payload_hash" gorm:"type:varchar(64);not null"`
	OperationID    int64  `json:"operation_id" gorm:"not null;index:idx_maas_idem_op"`
	ExpiresAt      int64  `json:"expires_at" gorm:"type:bigint;not null;index:idx_maas_idem_expires"`
	CreatedAt      int64  `json:"created_at" gorm:"type:bigint;not null"`
}

func (IdempotencyKey) TableName() string { return "maas_idempotency_keys" }

// UsageEvent appends immutable normalized usage evidence for an Operation / Attempt
// (table: maas_usage_events).
type UsageEvent struct {
	ID                   int64  `json:"id" gorm:"primaryKey"`
	OperationID          int64  `json:"operation_id" gorm:"not null;index:idx_maas_usage_op"`
	AttemptID            int64  `json:"attempt_id" gorm:"not null;index:idx_maas_usage_attempt"`
	Source               string `json:"source" gorm:"type:varchar(24);not null"`
	EventKey             string `json:"event_key" gorm:"type:varchar(128);not null;uniqueIndex:idx_maas_usage_event_key"`
	EvidenceRef          string `json:"evidence_ref" gorm:"type:text"`
	NormalizedUsage      string `json:"normalized_usage" gorm:"type:text;not null"`
	NormalizationVersion string `json:"normalization_version" gorm:"type:varchar(24);not null"`
	Completeness         string `json:"completeness" gorm:"type:varchar(24);not null"`
	CreatedAt            int64  `json:"created_at" gorm:"type:bigint;not null"`
}

func (UsageEvent) TableName() string { return "maas_usage_events" }

func (u *UsageEvent) BeforeCreate(_ *gorm.DB) error {
	if u.NormalizationVersion == "" {
		u.NormalizationVersion = "v1"
	}
	if u.Completeness == "" {
		u.Completeness = UsageCompletenessComplete
	}
	return nil
}

// ChargeRecord stores immutable sale, cost, or adjustment accounting facts
// (table: maas_charge_records).
type ChargeRecord struct {
	ID              int64  `json:"id" gorm:"primaryKey"`
	PublicID        string `json:"public_id" gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_charge_public_id"`
	BusinessKey     string `json:"business_key" gorm:"type:varchar(128);not null;uniqueIndex:idx_maas_charge_biz_key"`
	RecordType      string `json:"record_type" gorm:"type:varchar(24);not null;index:idx_maas_charge_org_type_time,priority:2"`
	OrganizationID  int64  `json:"organization_id" gorm:"not null;index:idx_maas_charge_org_type_time,priority:1"`
	ProjectID       int64  `json:"project_id" gorm:"not null;index:idx_maas_charge_proj"`
	OperationID     int64  `json:"operation_id" gorm:"not null;index:idx_maas_charge_op"`
	AttemptID       int64  `json:"attempt_id" gorm:"not null"`
	PriceRevisionID int64  `json:"price_revision_id" gorm:"not null"`
	UsageSnapshot   string `json:"usage_snapshot" gorm:"type:text"`
	PriceSnapshot   string `json:"price_snapshot" gorm:"type:text"`
	AmountQuota     int64  `json:"amount_quota" gorm:"type:bigint;not null"`
	Currency        string `json:"currency" gorm:"type:varchar(12);not null"`
	Confidence      string `json:"confidence" gorm:"type:varchar(24);not null"`
	CorrectionOfID  int64  `json:"correction_of_id" gorm:"not null"`
	CreatedAt       int64  `json:"created_at" gorm:"type:bigint;not null;index:idx_maas_charge_org_type_time,priority:3"`
}

func (ChargeRecord) TableName() string { return "maas_charge_records" }

func (c *ChargeRecord) BeforeCreate(_ *gorm.DB) error {
	if c.Currency == "" {
		c.Currency = "USD"
	}
	if c.Confidence == "" {
		c.Confidence = ChargeConfidenceConfirmed
	}
	return nil
}

// OutboxEvent persists transactional outbox records for reliable asynchronous settlement & delivery
// (table: maas_outbox_events).
type OutboxEvent struct {
	ID            int64  `json:"id" gorm:"primaryKey"`
	EventKey      string `json:"event_key" gorm:"type:varchar(128);not null;uniqueIndex:idx_maas_outbox_event_key"`
	AggregateType string `json:"aggregate_type" gorm:"type:varchar(32);not null"`
	AggregateID   int64  `json:"aggregate_id" gorm:"not null"`
	EventType     string `json:"event_type" gorm:"type:varchar(64);not null"`
	Destination   string `json:"destination" gorm:"type:varchar(32);not null"`
	Payload       string `json:"payload" gorm:"type:text;not null"`
	State         string `json:"state" gorm:"type:varchar(24);not null;index:idx_maas_outbox_state_next,priority:1"`
	Attempts      int    `json:"attempts" gorm:"not null"`
	MaxAttempts   int    `json:"max_attempts" gorm:"not null"`
	NextRunAt     int64  `json:"next_run_at" gorm:"type:bigint;not null;index:idx_maas_outbox_state_next,priority:2"`
	LeaseVersion  int64  `json:"lease_version" gorm:"not null"`
	LastError     string `json:"last_error" gorm:"type:text"`
	CreatedAt     int64  `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt     int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (OutboxEvent) TableName() string { return "maas_outbox_events" }

func (e *OutboxEvent) BeforeCreate(_ *gorm.DB) error {
	if e.State == "" {
		e.State = OutboxStatePending
	}
	if e.MaxAttempts == 0 {
		e.MaxAttempts = 10
	}
	if e.LeaseVersion == 0 {
		e.LeaseVersion = 1
	}
	if e.Destination == "" {
		e.Destination = "internal"
	}
	return nil
}

// PaymentEvent is the idempotent inbox for verified payment gateway webhooks (Stripe/Alipay/WeChat)
// (table: maas_payment_events).
type PaymentEvent struct {
	ID                 int64  `json:"id" gorm:"primaryKey"`
	Provider           string `json:"provider" gorm:"type:varchar(32);not null;uniqueIndex:idx_maas_pay_event_unique,priority:1"`
	ProviderEventID    string `json:"provider_event_id" gorm:"type:varchar(128);not null;uniqueIndex:idx_maas_pay_event_unique,priority:2"`
	ProviderOrderID    string `json:"provider_order_id" gorm:"type:varchar(128);not null;index:idx_maas_pay_event_order"`
	OrganizationID     int64  `json:"organization_id" gorm:"not null;index:idx_maas_pay_event_org"`
	EventType          string `json:"event_type" gorm:"type:varchar(48);not null"`
	AmountQuota        int64  `json:"amount_quota" gorm:"type:bigint;not null"`
	Currency           string `json:"currency" gorm:"type:varchar(12);not null"`
	SourceAmount       string `json:"source_amount" gorm:"type:varchar(48);not null"`
	Payload            string `json:"payload" gorm:"type:text"`
	State              string `json:"state" gorm:"type:varchar(32);not null;index:idx_maas_pay_event_state_time,priority:1"`
	BillingOperationID int64  `json:"billing_operation_id" gorm:"not null"`
	ErrorMessage       string `json:"error_message" gorm:"type:text"`
	CreatedAt          int64  `json:"created_at" gorm:"type:bigint;not null;index:idx_maas_pay_event_state_time,priority:2"`
	UpdatedAt          int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (PaymentEvent) TableName() string { return "maas_payment_events" }

func (p *PaymentEvent) BeforeCreate(_ *gorm.DB) error {
	if p.State == "" {
		p.State = PaymentEventStateReceived
	}
	if p.Currency == "" {
		p.Currency = "USD"
	}
	return nil
}
