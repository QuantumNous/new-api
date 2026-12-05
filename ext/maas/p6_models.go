package maas

import (
	"slices"
	"strings"

	"gorm.io/gorm"
)

// Public ID prefixes for P6 monthly statements and vendor procurement reconciliation.
const (
	PrefixStatement   = "stmt_"
	PrefixVendorBatch = "vrb_"
	PrefixVendorItem  = "vri_"
)

// ChargeRecordTypeAdjustment aliases ChargeTypeAdjustment for P6 procurement adjustment records.
const ChargeRecordTypeAdjustment = ChargeTypeAdjustment

// MaxP6TextBytes enforces the MySQL TEXT column upper bound (65,535 bytes) across all P6 JSON/text payloads.
const MaxP6TextBytes = 65535

// Monthly statement lifecycle statuses.
const (
	StatementStatusSealed     = "sealed"
	StatementStatusSuperseded = "superseded"
)

// Vendor reconciliation batch statuses, item match modes, match statuses, and approval statuses.
const (
	VendorBatchStatusImported = "imported"
	VendorBatchStatusMatched  = "matched"
	VendorBatchStatusClosed   = "closed"

	VendorMatchModeAttempt = "attempt"
	VendorMatchModeSummary = "summary"

	VendorMatchStatusMatched   = "matched"
	VendorMatchStatusUnmatched = "unmatched"
	VendorMatchStatusVariance  = "variance"

	VendorApprovalStatusPending  = "pending"
	VendorApprovalStatusApproved = "approved"
	VendorApprovalStatusRejected = "rejected"

	VendorApprovalDecisionApprove = "approve"
	VendorApprovalDecisionReject  = "reject"

	LegacyFundingSourcePaid  = "legacy_paid"
	LegacyFundingSourceGrant = "legacy_grant"
)

var (
	validStatementStatuses      = []string{StatementStatusSealed, StatementStatusSuperseded}
	validVendorBatchStatuses    = []string{VendorBatchStatusImported, VendorBatchStatusMatched, VendorBatchStatusClosed}
	validVendorMatchModes       = []string{VendorMatchModeAttempt, VendorMatchModeSummary}
	validVendorMatchStatuses    = []string{VendorMatchStatusMatched, VendorMatchStatusUnmatched, VendorMatchStatusVariance}
	validVendorApprovalStatuses = []string{VendorApprovalStatusPending, VendorApprovalStatusApproved, VendorApprovalStatusRejected}
	validLegacyFundingSources   = []string{LegacyFundingSourcePaid, LegacyFundingSourceGrant}
)

// IsValidStatementStatus reports whether v is an allowed MonthlyStatement.Status value.
func IsValidStatementStatus(v string) bool { return slices.Contains(validStatementStatuses, v) }

// IsValidVendorBatchStatus reports whether v is an allowed VendorReconciliationBatch.Status value.
func IsValidVendorBatchStatus(v string) bool { return slices.Contains(validVendorBatchStatuses, v) }

// IsValidVendorMatchMode reports whether v is an allowed VendorReconciliationItem.MatchMode value.
func IsValidVendorMatchMode(v string) bool { return slices.Contains(validVendorMatchModes, v) }

// IsValidVendorMatchStatus reports whether v is an allowed VendorReconciliationItem.MatchStatus value.
func IsValidVendorMatchStatus(v string) bool { return slices.Contains(validVendorMatchStatuses, v) }

// IsValidVendorApprovalStatus reports whether v is an allowed VendorReconciliationItem.ApprovalStatus value.
func IsValidVendorApprovalStatus(v string) bool {
	return slices.Contains(validVendorApprovalStatuses, v)
}

// IsValidLegacyFundingSource reports whether v is an allowed legacy balance migration funding source.
func IsValidLegacyFundingSource(v string) bool { return slices.Contains(validLegacyFundingSources, v) }

// MonthlyStatement stores an immutable sealed monthly customer statement snapshot
// (table: maas_monthly_statements).
type MonthlyStatement struct {
	ID                         int64  `json:"id" gorm:"primaryKey"`
	PublicID                   string `json:"public_id" gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_stmt_public_id"`
	OrganizationID             int64  `json:"organization_id" gorm:"not null;uniqueIndex:idx_maas_stmt_org_period_curr_ver,priority:1;index:idx_maas_stmt_org_created,priority:1"`
	PeriodKey                  string `json:"period_key" gorm:"type:varchar(16);not null;uniqueIndex:idx_maas_stmt_org_period_curr_ver,priority:2"`
	Currency                   string `json:"currency" gorm:"type:varchar(12);not null;uniqueIndex:idx_maas_stmt_org_period_curr_ver,priority:3"`
	StatementVersion           int    `json:"statement_version" gorm:"not null;uniqueIndex:idx_maas_stmt_org_period_curr_ver,priority:4"`
	BusinessTimezone           string `json:"business_timezone" gorm:"type:varchar(64);not null"`
	PeriodStartAt              int64  `json:"period_start_at" gorm:"type:bigint;not null"`
	PeriodEndAt                int64  `json:"period_end_at" gorm:"type:bigint;not null"`
	CutoffWatermarkAt          int64  `json:"cutoff_watermark_at" gorm:"type:bigint;not null"`
	Status                     string `json:"status" gorm:"type:varchar(24);not null;index:idx_maas_stmt_status"`
	TotalOperations            int64  `json:"total_operations" gorm:"type:bigint;not null"`
	GrossSalesQuota            int64  `json:"gross_sales_quota" gorm:"type:bigint;not null"`
	RefundsAndAdjustmentsQuota int64  `json:"refunds_and_adjustments_quota" gorm:"type:bigint;not null"`
	NetSalesQuota              int64  `json:"net_sales_quota" gorm:"type:bigint;not null"`
	DepositsQuota              int64  `json:"deposits_quota" gorm:"type:bigint;not null"`
	OpeningBalanceQuota        int64  `json:"opening_balance_quota" gorm:"type:bigint;not null"`
	ClosingBalanceQuota        int64  `json:"closing_balance_quota" gorm:"type:bigint;not null"`
	CanonicalPayload           string `json:"canonical_payload" gorm:"type:text;not null"`
	ContentSHA256              string `json:"content_sha256" gorm:"type:varchar(64);not null"`
	SealedByUserID             int64  `json:"sealed_by_user_id" gorm:"type:bigint;not null"`
	SealedAt                   int64  `json:"sealed_at" gorm:"type:bigint;not null"`
	CreatedAt                  int64  `json:"created_at" gorm:"type:bigint;not null;index:idx_maas_stmt_org_created,priority:2"`
}

func (MonthlyStatement) TableName() string { return "maas_monthly_statements" }

func (s *MonthlyStatement) BeforeCreate(_ *gorm.DB) error {
	s.Currency = strings.ToUpper(strings.TrimSpace(s.Currency))
	if s.Currency == "" {
		s.Currency = "USD"
	}
	if s.StatementVersion <= 0 {
		s.StatementVersion = 1
	}
	if strings.TrimSpace(s.BusinessTimezone) == "" {
		s.BusinessTimezone = "UTC"
	}
	if s.Status == "" {
		s.Status = StatementStatusSealed
	}
	return nil
}

// VendorReconciliationBatch tracks an idempotent vendor procurement bill import batch
// (table: maas_vendor_reconciliation_batches).
type VendorReconciliationBatch struct {
	ID                     int64  `json:"id" gorm:"primaryKey"`
	PublicID               string `json:"public_id" gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_vrb_public_id"`
	VendorAccount          string `json:"vendor_account" gorm:"type:varchar(128);not null;uniqueIndex:idx_maas_vrb_unique_batch,priority:1"`
	PeriodKey              string `json:"period_key" gorm:"type:varchar(16);not null;uniqueIndex:idx_maas_vrb_unique_batch,priority:2"`
	ImportBatchKey         string `json:"import_batch_key" gorm:"type:varchar(128);not null;uniqueIndex:idx_maas_vrb_unique_batch,priority:3"`
	Currency               string `json:"currency" gorm:"type:varchar(12);not null"`
	SourceCurrency         string `json:"source_currency" gorm:"type:varchar(12);not null"`
	Status                 string `json:"status" gorm:"type:varchar(24);not null;index:idx_maas_vrb_status"`
	TotalItems             int    `json:"total_items" gorm:"not null"`
	MatchedItems           int    `json:"matched_items" gorm:"not null"`
	UnmatchedItems         int    `json:"unmatched_items" gorm:"not null"`
	DiscrepancyItems       int    `json:"discrepancy_items" gorm:"not null"`
	TotalVendorAmount      int64  `json:"total_vendor_amount" gorm:"type:bigint;not null"`
	TotalInternalCostQuota int64  `json:"total_internal_cost_quota" gorm:"type:bigint;not null"`
	TotalVarianceQuota     int64  `json:"total_variance_quota" gorm:"type:bigint;not null"`
	EvidenceRef            string `json:"evidence_ref" gorm:"type:text"`
	ImportedByUserID       int64  `json:"imported_by_user_id" gorm:"type:bigint;not null"`
	Version                int    `json:"version" gorm:"not null"`
	CreatedAt              int64  `json:"created_at" gorm:"type:bigint;not null;index:idx_maas_vrb_created"`
	UpdatedAt              int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (VendorReconciliationBatch) TableName() string { return "maas_vendor_reconciliation_batches" }

func (b *VendorReconciliationBatch) BeforeCreate(_ *gorm.DB) error {
	b.Currency = strings.ToUpper(strings.TrimSpace(b.Currency))
	if b.Currency == "" {
		b.Currency = "USD"
	}
	b.SourceCurrency = strings.ToUpper(strings.TrimSpace(b.SourceCurrency))
	if b.SourceCurrency == "" {
		b.SourceCurrency = b.Currency
	}
	if b.Status == "" {
		b.Status = VendorBatchStatusImported
	}
	if b.Version <= 0 {
		b.Version = 1
	}
	return nil
}

// VendorReconciliationItem records an individual vendor bill line matched against internal
// operation attempts and procurement cost records (table: maas_vendor_reconciliation_items).
type VendorReconciliationItem struct {
	ID                       int64  `json:"id" gorm:"primaryKey"`
	PublicID                 string `json:"public_id" gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_vri_public_id"`
	BatchID                  int64  `json:"batch_id" gorm:"not null;uniqueIndex:idx_maas_vri_batch_line,priority:1;index:idx_maas_vri_batch_status,priority:1"`
	LineKey                  string `json:"line_key" gorm:"type:varchar(128);not null;uniqueIndex:idx_maas_vri_batch_line,priority:2"`
	MatchMode                string `json:"match_mode" gorm:"type:varchar(24);not null"`
	ProviderRequestID        string `json:"provider_request_id" gorm:"type:varchar(128);index:idx_maas_vri_prov_req"`
	ProviderTaskID           string `json:"provider_task_id" gorm:"type:varchar(128);index:idx_maas_vri_prov_task"`
	OperationID              int64  `json:"operation_id" gorm:"not null;index:idx_maas_vri_op"`
	AttemptID                int64  `json:"attempt_id" gorm:"not null;index:idx_maas_vri_attempt"`
	ModelName                string `json:"model_name" gorm:"type:varchar(191)"`
	VendorCurrency           string `json:"vendor_currency" gorm:"type:varchar(12);not null"`
	VendorAmountStr          string `json:"vendor_amount_str" gorm:"type:varchar(48);not null"`
	VendorCostQuota          int64  `json:"vendor_cost_quota" gorm:"type:bigint;not null"`
	InternalCostQuota        int64  `json:"internal_cost_quota" gorm:"type:bigint;not null"`
	VarianceQuota            int64  `json:"variance_quota" gorm:"type:bigint;not null"`
	MatchStatus              string `json:"match_status" gorm:"type:varchar(24);not null;index:idx_maas_vri_batch_status,priority:2"`
	ApprovalStatus           string `json:"approval_status" gorm:"type:varchar(24);not null;index:idx_maas_vri_approval"`
	AdjustmentChargeRecordID int64  `json:"adjustment_charge_record_id" gorm:"not null"`
	EvidenceNote             string `json:"evidence_note" gorm:"type:text"`
	Version                  int    `json:"version" gorm:"not null"`
	CreatedAt                int64  `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt                int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (VendorReconciliationItem) TableName() string { return "maas_vendor_reconciliation_items" }

func (i *VendorReconciliationItem) BeforeCreate(_ *gorm.DB) error {
	if i.MatchMode == "" {
		i.MatchMode = VendorMatchModeAttempt
	}
	i.VendorCurrency = strings.ToUpper(strings.TrimSpace(i.VendorCurrency))
	if i.VendorCurrency == "" {
		i.VendorCurrency = "USD"
	}
	if i.MatchStatus == "" {
		i.MatchStatus = VendorMatchStatusUnmatched
	}
	if i.ApprovalStatus == "" {
		i.ApprovalStatus = VendorApprovalStatusPending
	}
	if i.Version <= 0 {
		i.Version = 1
	}
	return nil
}
