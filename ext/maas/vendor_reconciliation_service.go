package maas

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	maxVendorAccountLen   = 128
	maxImportBatchKeyLen  = 128
	maxVendorLineKeyLen   = 128
	maxVendorProvIDLen    = 128
	maxVendorModelNameLen = 191
	maxVendorCurrencyLen  = 12
	maxVendorAmountStrLen = 48
	maxVendorBatchItems   = 500
	vendorInBatchLimit    = 500
)

// VendorReconciliationService manages vendor procurement bill imports, attempt/summary matching,
// procurement-only adjustment approvals, and idempotent legacy balance migrations.
type VendorReconciliationService struct {
	db    *gorm.DB
	clock func() time.Time
}

// NewVendorReconciliationService constructs a VendorReconciliationService backed by db and an optional clock.
func NewVendorReconciliationService(db *gorm.DB, clock func() time.Time) *VendorReconciliationService {
	if clock == nil {
		clock = time.Now
	}
	return &VendorReconciliationService{
		db:    db,
		clock: clock,
	}
}

func (s *VendorReconciliationService) nowUnix() int64 {
	if s != nil && s.clock != nil {
		return s.clock().Unix()
	}
	return time.Now().Unix()
}

func (s *VendorReconciliationService) requireDB(ctx context.Context) (*gorm.DB, error) {
	if s == nil || s.db == nil {
		return nil, ErrMaaSUnavailable
	}
	return s.db.WithContext(ctx), nil
}

// VendorBillLineInput defines a single line in a vendor procurement bill import.
type VendorBillLineInput struct {
	LineKey           string `json:"line_key"`
	MatchMode         string `json:"match_mode,omitempty"`
	ProviderRequestID string `json:"provider_request_id,omitempty"`
	ProviderTaskID    string `json:"provider_task_id,omitempty"`
	ModelName         string `json:"model_name,omitempty"`
	VendorCurrency    string `json:"vendor_currency,omitempty"`
	VendorAmountStr   string `json:"vendor_amount_str"`
	VendorCostQuota   int64  `json:"vendor_cost_quota"`
	EvidenceNote      string `json:"evidence_note,omitempty"`
}

// ImportVendorBillInput defines a vendor bill batch import request.
type ImportVendorBillInput struct {
	VendorAccount    string                `json:"vendor_account"`
	PeriodKey        string                `json:"period_key"`
	ImportBatchKey   string                `json:"import_batch_key"`
	Currency         string                `json:"currency,omitempty"`
	SourceCurrency   string                `json:"source_currency,omitempty"`
	EvidenceRef      string                `json:"evidence_ref,omitempty"`
	ImportedByUserID int64                 `json:"imported_by_user_id"`
	Items            []VendorBillLineInput `json:"items"`
}

// VendorReconciliationBatchView is the API representation of a VendorReconciliationBatch.
type VendorReconciliationBatchView struct {
	ID                     int64  `json:"id"`
	PublicID               string `json:"public_id"`
	VendorAccount          string `json:"vendor_account"`
	PeriodKey              string `json:"period_key"`
	ImportBatchKey         string `json:"import_batch_key"`
	Currency               string `json:"currency"`
	SourceCurrency         string `json:"source_currency"`
	Status                 string `json:"status"`
	TotalItems             int    `json:"total_items"`
	MatchedItems           int    `json:"matched_items"`
	UnmatchedItems         int    `json:"unmatched_items"`
	DiscrepancyItems       int    `json:"discrepancy_items"`
	TotalVendorAmount      int64  `json:"total_vendor_amount"`
	TotalInternalCostQuota int64  `json:"total_internal_cost_quota"`
	TotalVarianceQuota     int64  `json:"total_variance_quota"`
	EvidenceRef            string `json:"evidence_ref"`
	ImportedByUserID       int64  `json:"imported_by_user_id"`
	Version                int    `json:"version"`
	CreatedAt              int64  `json:"created_at"`
	UpdatedAt              int64  `json:"updated_at"`
	Replayed               bool   `json:"replayed"`
}

func toVendorBatchView(b *VendorReconciliationBatch, replayed bool) VendorReconciliationBatchView {
	return VendorReconciliationBatchView{
		ID:                     b.ID,
		PublicID:               b.PublicID,
		VendorAccount:          b.VendorAccount,
		PeriodKey:              b.PeriodKey,
		ImportBatchKey:         b.ImportBatchKey,
		Currency:               b.Currency,
		SourceCurrency:         b.SourceCurrency,
		Status:                 b.Status,
		TotalItems:             b.TotalItems,
		MatchedItems:           b.MatchedItems,
		UnmatchedItems:         b.UnmatchedItems,
		DiscrepancyItems:       b.DiscrepancyItems,
		TotalVendorAmount:      b.TotalVendorAmount,
		TotalInternalCostQuota: b.TotalInternalCostQuota,
		TotalVarianceQuota:     b.TotalVarianceQuota,
		EvidenceRef:            b.EvidenceRef,
		ImportedByUserID:       b.ImportedByUserID,
		Version:                b.Version,
		CreatedAt:              b.CreatedAt,
		UpdatedAt:              b.UpdatedAt,
		Replayed:               replayed,
	}
}

// VendorReconciliationItemView is the API representation of a VendorReconciliationItem.
type VendorReconciliationItemView struct {
	ID                       int64  `json:"id"`
	PublicID                 string `json:"public_id"`
	BatchID                  int64  `json:"batch_id"`
	LineKey                  string `json:"line_key"`
	MatchMode                string `json:"match_mode"`
	ProviderRequestID        string `json:"provider_request_id"`
	ProviderTaskID           string `json:"provider_task_id"`
	OperationID              int64  `json:"operation_id"`
	AttemptID                int64  `json:"attempt_id"`
	ModelName                string `json:"model_name"`
	VendorCurrency           string `json:"vendor_currency"`
	VendorAmountStr          string `json:"vendor_amount_str"`
	VendorCostQuota          int64  `json:"vendor_cost_quota"`
	InternalCostQuota        int64  `json:"internal_cost_quota"`
	VarianceQuota            int64  `json:"variance_quota"`
	MatchStatus              string `json:"match_status"`
	ApprovalStatus           string `json:"approval_status"`
	AdjustmentChargeRecordID int64  `json:"adjustment_charge_record_id"`
	EvidenceNote             string `json:"evidence_note"`
	Version                  int    `json:"version"`
	CreatedAt                int64  `json:"created_at"`
	UpdatedAt                int64  `json:"updated_at"`
	Replayed                 bool   `json:"replayed"`
}

func toVendorItemView(it *VendorReconciliationItem, replayed bool) VendorReconciliationItemView {
	return VendorReconciliationItemView{
		ID:                       it.ID,
		PublicID:                 it.PublicID,
		BatchID:                  it.BatchID,
		LineKey:                  it.LineKey,
		MatchMode:                it.MatchMode,
		ProviderRequestID:        it.ProviderRequestID,
		ProviderTaskID:           it.ProviderTaskID,
		OperationID:              it.OperationID,
		AttemptID:                it.AttemptID,
		ModelName:                it.ModelName,
		VendorCurrency:           it.VendorCurrency,
		VendorAmountStr:          it.VendorAmountStr,
		VendorCostQuota:          it.VendorCostQuota,
		InternalCostQuota:        it.InternalCostQuota,
		VarianceQuota:            it.VarianceQuota,
		MatchStatus:              it.MatchStatus,
		ApprovalStatus:           it.ApprovalStatus,
		AdjustmentChargeRecordID: it.AdjustmentChargeRecordID,
		EvidenceNote:             it.EvidenceNote,
		Version:                  it.Version,
		CreatedAt:                it.CreatedAt,
		UpdatedAt:                it.UpdatedAt,
		Replayed:                 replayed,
	}
}

// ApproveVendorItemInput defines an approval or rejection decision on a VendorReconciliationItem.
type ApproveVendorItemInput struct {
	ItemPublicID    string `json:"item_public_id"`
	Decision        string `json:"decision"`
	EvidenceNote    string `json:"evidence_note,omitempty"`
	ExpectedVersion int    `json:"expected_version"`
	ActorUserID     int64  `json:"actor_user_id"`
}

// ListVendorBatchesInput filters and paginates vendor reconciliation batches.
type ListVendorBatchesInput struct {
	VendorAccount string      `json:"vendor_account,omitempty"`
	PeriodKey     string      `json:"period_key,omitempty"`
	Status        string      `json:"status,omitempty"`
	Page          PageRequest `json:"page"`
}

// ListVendorBatchItemsInput filters and paginates items within a vendor reconciliation batch.
type ListVendorBatchItemsInput struct {
	BatchPublicID  string      `json:"batch_public_id"`
	MatchStatus    string      `json:"match_status,omitempty"`
	ApprovalStatus string      `json:"approval_status,omitempty"`
	Page           PageRequest `json:"page"`
}

// MigrateLegacyBalanceInput defines an idempotent legacy user balance migration into a MaaS organization account.
type MigrateLegacyBalanceInput struct {
	OrganizationID   int64  `json:"organization_id"`
	LegacyUserID     int64  `json:"legacy_user_id"`
	AmountQuota      int64  `json:"amount_quota"`
	Currency         string `json:"currency,omitempty"`
	FundingSource    string `json:"funding_source"`
	ResponsibleParty string `json:"responsible_party"`
	ReferenceNote    string `json:"reference_note,omitempty"`
	ActorUserID      int64  `json:"actor_user_id"`
}

// LegacyBalanceMigrationResult reports the applied or replayed opening-balance migration entry.
type LegacyBalanceMigrationResult struct {
	OrganizationID     int64  `json:"organization_id"`
	LegacyUserID       int64  `json:"legacy_user_id"`
	FundingSource      string `json:"funding_source"`
	ResponsibleParty   string `json:"responsible_party"`
	BusinessKey        string `json:"business_key"`
	BillingOperationID int64  `json:"billing_operation_id"`
	BillingOpPublicID  string `json:"billing_op_public_id"`
	AmountQuota        int64  `json:"amount_quota"`
	Currency           string `json:"currency"`
	AvailableAfter     int64  `json:"available_after"`
	Replayed           bool   `json:"replayed"`
}

// ImportVendorBillBatch idempotently imports a vendor procurement bill keyed by
// (vendor_account, period_key, import_batch_key), matching each line against internal
// maas_operation_attempts and procurement cost maas_charge_records.
func (s *VendorReconciliationService) ImportVendorBillBatch(ctx context.Context, input ImportVendorBillInput) (*VendorReconciliationBatchView, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}

	vendorAccount := strings.TrimSpace(input.VendorAccount)
	if vendorAccount == "" || len(vendorAccount) > maxVendorAccountLen {
		return nil, fmt.Errorf("%w: vendor_account must be 1..%d characters", ErrInvalidInput, maxVendorAccountLen)
	}
	periodKey := strings.TrimSpace(input.PeriodKey)
	periodStartAt, periodEndAt, _, err := parsePeriodKeyBounds(periodKey, "UTC")
	if err != nil {
		return nil, err
	}
	importBatchKey := strings.TrimSpace(input.ImportBatchKey)
	if importBatchKey == "" || len(importBatchKey) > maxImportBatchKeyLen {
		return nil, fmt.Errorf("%w: import_batch_key must be 1..%d characters", ErrInvalidInput, maxImportBatchKeyLen)
	}
	currency := strings.ToUpper(strings.TrimSpace(input.Currency))
	if currency == "" {
		currency = "USD"
	}
	if len(currency) > maxVendorCurrencyLen {
		return nil, fmt.Errorf("%w: currency exceeds %d characters", ErrInvalidInput, maxVendorCurrencyLen)
	}
	sourceCurrency := strings.ToUpper(strings.TrimSpace(input.SourceCurrency))
	if sourceCurrency == "" {
		sourceCurrency = currency
	}
	if len(sourceCurrency) > maxVendorCurrencyLen {
		return nil, fmt.Errorf("%w: source_currency exceeds %d characters", ErrInvalidInput, maxVendorCurrencyLen)
	}
	if len(input.EvidenceRef) > MaxP6TextBytes {
		return nil, fmt.Errorf("%w: evidence_ref exceeds %d bytes", ErrInvalidInput, MaxP6TextBytes)
	}
	if len(input.Items) == 0 {
		return nil, fmt.Errorf("%w: items must not be empty", ErrInvalidInput)
	}
	if len(input.Items) > maxVendorBatchItems {
		return nil, fmt.Errorf("%w: items exceeds maximum of %d", ErrInvalidInput, maxVendorBatchItems)
	}

	seenLineKeys := make(map[string]struct{}, len(input.Items))
	normalizedLines := make([]VendorBillLineInput, 0, len(input.Items))
	var precheckVendorTotal int64
	for idx, raw := range input.Items {
		lineKey := strings.TrimSpace(raw.LineKey)
		if lineKey == "" || len(lineKey) > maxVendorLineKeyLen {
			return nil, fmt.Errorf("%w: items[%d].line_key must be 1..%d characters", ErrInvalidInput, idx, maxVendorLineKeyLen)
		}
		if _, dup := seenLineKeys[lineKey]; dup {
			return nil, fmt.Errorf("%w: duplicate line_key %q in import batch", ErrInvalidInput, lineKey)
		}
		seenLineKeys[lineKey] = struct{}{}

		mode := strings.TrimSpace(raw.MatchMode)
		if mode == "" {
			mode = VendorMatchModeAttempt
		}
		if !IsValidVendorMatchMode(mode) {
			return nil, fmt.Errorf("%w: items[%d].match_mode %q is invalid", ErrInvalidInput, idx, mode)
		}
		provReqID := strings.TrimSpace(raw.ProviderRequestID)
		if len(provReqID) > maxVendorProvIDLen {
			return nil, fmt.Errorf("%w: items[%d].provider_request_id exceeds %d characters", ErrInvalidInput, idx, maxVendorProvIDLen)
		}
		provTaskID := strings.TrimSpace(raw.ProviderTaskID)
		if len(provTaskID) > maxVendorProvIDLen {
			return nil, fmt.Errorf("%w: items[%d].provider_task_id exceeds %d characters", ErrInvalidInput, idx, maxVendorProvIDLen)
		}
		modelName := strings.TrimSpace(raw.ModelName)
		if len(modelName) > maxVendorModelNameLen {
			return nil, fmt.Errorf("%w: items[%d].model_name exceeds %d characters", ErrInvalidInput, idx, maxVendorModelNameLen)
		}
		vCurr := strings.ToUpper(strings.TrimSpace(raw.VendorCurrency))
		if vCurr == "" {
			vCurr = sourceCurrency
		}
		if len(vCurr) > maxVendorCurrencyLen {
			return nil, fmt.Errorf("%w: items[%d].vendor_currency exceeds %d characters", ErrInvalidInput, idx, maxVendorCurrencyLen)
		}
		vAmtStr := strings.TrimSpace(raw.VendorAmountStr)
		if len(vAmtStr) > maxVendorAmountStrLen {
			return nil, fmt.Errorf("%w: items[%d].vendor_amount_str exceeds %d characters", ErrInvalidInput, idx, maxVendorAmountStrLen)
		}
		if raw.VendorCostQuota < 0 || raw.VendorCostQuota > int64(common.MaxWalletQuota) {
			return nil, fmt.Errorf("%w: items[%d].vendor_cost_quota must be between 0 and %d", ErrInvalidInput, idx, int64(common.MaxWalletQuota))
		}
		precheckVendorTotal, err = ledgerSafeAddQuota(precheckVendorTotal, raw.VendorCostQuota)
		if err != nil {
			return nil, fmt.Errorf("%w: items[%d].vendor_cost_quota total overflow: %v", ErrInvalidInput, idx, err)
		}
		if len(raw.EvidenceNote) > MaxP6TextBytes {
			return nil, fmt.Errorf("%w: items[%d].evidence_note exceeds %d bytes", ErrInvalidInput, idx, MaxP6TextBytes)
		}

		normalizedLines = append(normalizedLines, VendorBillLineInput{
			LineKey:           lineKey,
			MatchMode:         mode,
			ProviderRequestID: provReqID,
			ProviderTaskID:    provTaskID,
			ModelName:         modelName,
			VendorCurrency:    vCurr,
			VendorAmountStr:   vAmtStr,
			VendorCostQuota:   raw.VendorCostQuota,
			EvidenceNote:      strings.TrimSpace(raw.EvidenceNote),
		})
	}

	now := s.nowUnix()
	var result VendorReconciliationBatchView

	for attempt := range 2 {
		err = db.Transaction(func(tx *gorm.DB) error {
			var existing VendorReconciliationBatch
			findErr := lockForUpdate(tx).
				Where("vendor_account = ? AND period_key = ? AND import_batch_key = ?", vendorAccount, periodKey, importBatchKey).
				First(&existing).Error
			if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
				return fmt.Errorf("%w: load vendor reconciliation batch: %v", ErrMaaSUnavailable, findErr)
			}
			if findErr == nil {
				result = toVendorBatchView(&existing, true)
				return nil
			}

			batchPubID, idErr := NewPublicID(PrefixVendorBatch)
			if idErr != nil {
				return fmt.Errorf("%w: generate vendor batch id: %v", ErrMaaSUnavailable, idErr)
			}

			batch := VendorReconciliationBatch{
				PublicID:         batchPubID,
				VendorAccount:    vendorAccount,
				PeriodKey:        periodKey,
				ImportBatchKey:   importBatchKey,
				Currency:         currency,
				SourceCurrency:   sourceCurrency,
				Status:           VendorBatchStatusImported,
				TotalItems:       len(normalizedLines),
				EvidenceRef:      strings.TrimSpace(input.EvidenceRef),
				ImportedByUserID: input.ImportedByUserID,
				Version:          1,
				CreatedAt:        now,
				UpdatedAt:        now,
			}
			if createErr := tx.Create(&batch).Error; createErr != nil {
				return fmt.Errorf("%w: create vendor reconciliation batch: %w", ErrMaaSUnavailable, createErr)
			}

			var (
				matchedCount     int
				unmatchedCount   int
				discrepancyCount int
				totalVendor      int64
				totalInternal    int64
			)

			itemsToCreate := make([]VendorReconciliationItem, 0, len(normalizedLines))
			for _, line := range normalizedLines {
				opID, attemptID, internalCost, matched, matchErr := matchVendorLineTx(tx, line, batch.Currency, periodStartAt, periodEndAt)
				if matchErr != nil {
					return matchErr
				}

				variance := line.VendorCostQuota - internalCost
				matchStatus := VendorMatchStatusUnmatched
				switch {
				case !matched:
					matchStatus = VendorMatchStatusUnmatched
					unmatchedCount++
				case variance == 0:
					matchStatus = VendorMatchStatusMatched
					matchedCount++
				default:
					matchStatus = VendorMatchStatusVariance
					discrepancyCount++
				}

				var addErr error
				totalVendor, addErr = ledgerSafeAddQuota(totalVendor, line.VendorCostQuota)
				if addErr != nil {
					return addErr
				}
				totalInternal, addErr = ledgerSafeAddInt64(totalInternal, internalCost)
				if addErr != nil {
					return addErr
				}

				itemPubID, itemIDErr := NewPublicID(PrefixVendorItem)
				if itemIDErr != nil {
					return fmt.Errorf("%w: generate vendor item id: %v", ErrMaaSUnavailable, itemIDErr)
				}
				itemsToCreate = append(itemsToCreate, VendorReconciliationItem{
					PublicID:          itemPubID,
					BatchID:           batch.ID,
					LineKey:           line.LineKey,
					MatchMode:         line.MatchMode,
					ProviderRequestID: line.ProviderRequestID,
					ProviderTaskID:    line.ProviderTaskID,
					OperationID:       opID,
					AttemptID:         attemptID,
					ModelName:         line.ModelName,
					VendorCurrency:    line.VendorCurrency,
					VendorAmountStr:   line.VendorAmountStr,
					VendorCostQuota:   line.VendorCostQuota,
					InternalCostQuota: internalCost,
					VarianceQuota:     variance,
					MatchStatus:       matchStatus,
					ApprovalStatus:    VendorApprovalStatusPending,
					EvidenceNote:      line.EvidenceNote,
					Version:           1,
					CreatedAt:         now,
					UpdatedAt:         now,
				})
			}

			if len(itemsToCreate) > 0 {
				if createErr := tx.CreateInBatches(&itemsToCreate, vendorInBatchLimit).Error; createErr != nil {
					return fmt.Errorf("%w: create vendor reconciliation items: %w", ErrMaaSUnavailable, createErr)
				}
			}

			batchStatus := VendorBatchStatusImported
			if matchedCount == len(normalizedLines) && len(normalizedLines) > 0 {
				batchStatus = VendorBatchStatusMatched
			}
			totalVariance := totalVendor - totalInternal

			if updateErr := tx.Model(&VendorReconciliationBatch{}).
				Where("id = ?", batch.ID).
				Updates(map[string]any{
					"status":                    batchStatus,
					"matched_items":             matchedCount,
					"unmatched_items":           unmatchedCount,
					"discrepancy_items":         discrepancyCount,
					"total_vendor_amount":       totalVendor,
					"total_internal_cost_quota": totalInternal,
					"total_variance_quota":      totalVariance,
					"updated_at":                now,
				}).Error; updateErr != nil {
				return fmt.Errorf("%w: update vendor reconciliation batch totals: %v", ErrMaaSUnavailable, updateErr)
			}

			batch.Status = batchStatus
			batch.MatchedItems = matchedCount
			batch.UnmatchedItems = unmatchedCount
			batch.DiscrepancyItems = discrepancyCount
			batch.TotalVendorAmount = totalVendor
			batch.TotalInternalCostQuota = totalInternal
			batch.TotalVarianceQuota = totalVariance
			result = toVendorBatchView(&batch, false)
			return nil
		})
		if err == nil {
			return &result, nil
		}
		if attempt == 0 && isUniqueConstraintError(err) {
			continue
		}
		return nil, err
	}
	return &result, nil
}

func matchVendorLineTx(
	tx *gorm.DB,
	line VendorBillLineInput,
	batchCurrency string,
	periodStartAt, periodEndAt int64,
) (operationID int64, attemptID int64, internalCostQuota int64, matched bool, err error) {
	if line.MatchMode == VendorMatchModeSummary {
		var ops []Operation
		opQuery := tx.Model(&Operation{}).
			Select("id").
			Where("created_at >= ? AND created_at < ?", periodStartAt, periodEndAt)
		if line.ModelName != "" {
			opQuery = opQuery.Where("requested_model = ?", line.ModelName)
		}
		if qErr := opQuery.Order("id ASC").Limit(maxMarginSummaryRows).Find(&ops).Error; qErr != nil {
			return 0, 0, 0, false, fmt.Errorf("%w: query operations for summary match: %v", ErrMaaSUnavailable, qErr)
		}
		if len(ops) == 0 {
			return 0, 0, 0, false, nil
		}

		opIDs := make([]int64, 0, len(ops))
		for _, op := range ops {
			opIDs = append(opIDs, op.ID)
		}

		var (
			sumCost    int64
			foundCount int
		)
		for start := 0; start < len(opIDs); start += vendorInBatchLimit {
			end := min(start+vendorInBatchLimit, len(opIDs))
			var costCharges []ChargeRecord
			if qErr := tx.Where("operation_id IN ? AND record_type = ? AND currency = ?", opIDs[start:end], ChargeTypeCost, batchCurrency).
				Find(&costCharges).Error; qErr != nil {
				return 0, 0, 0, false, fmt.Errorf("%w: query cost charge records for summary match: %v", ErrMaaSUnavailable, qErr)
			}
			for _, ch := range costCharges {
				var addErr error
				sumCost, addErr = ledgerSafeAddInt64(sumCost, ch.AmountQuota)
				if addErr != nil {
					return 0, 0, 0, false, addErr
				}
				foundCount++
			}
		}
		if foundCount == 0 {
			return 0, 0, 0, false, nil
		}
		return 0, 0, sumCost, true, nil
	}

	// Attempt-level matching by provider_request_id or provider_task_id.
	var attempt OperationAttempt
	found := false
	if line.ProviderRequestID != "" {
		qErr := tx.Where("provider_request_id = ?", line.ProviderRequestID).Order("id ASC").First(&attempt).Error
		if qErr != nil && !errors.Is(qErr, gorm.ErrRecordNotFound) {
			return 0, 0, 0, false, fmt.Errorf("%w: lookup attempt by provider_request_id: %v", ErrMaaSUnavailable, qErr)
		}
		if qErr == nil {
			found = true
		}
	}
	if !found && line.ProviderTaskID != "" {
		qErr := tx.Where("provider_task_id = ?", line.ProviderTaskID).Order("id ASC").First(&attempt).Error
		if qErr != nil && !errors.Is(qErr, gorm.ErrRecordNotFound) {
			return 0, 0, 0, false, fmt.Errorf("%w: lookup attempt by provider_task_id: %v", ErrMaaSUnavailable, qErr)
		}
		if qErr == nil {
			found = true
		}
	}
	if !found {
		return 0, 0, 0, false, nil
	}

	var costCharges []ChargeRecord
	if qErr := tx.Where("operation_id = ? AND attempt_id = ? AND record_type = ?", attempt.OperationID, attempt.ID, ChargeTypeCost).
		Order("id ASC").
		Find(&costCharges).Error; qErr != nil {
		return 0, 0, 0, false, fmt.Errorf("%w: load attempt cost charge records: %v", ErrMaaSUnavailable, qErr)
	}
	if len(costCharges) > 0 {
		var sumCost int64
		for _, ch := range costCharges {
			var addErr error
			sumCost, addErr = ledgerSafeAddInt64(sumCost, ch.AmountQuota)
			if addErr != nil {
				return 0, 0, 0, false, addErr
			}
		}
		return attempt.OperationID, attempt.ID, sumCost, true, nil
	}
	return attempt.OperationID, attempt.ID, attempt.ActualCostQuota, true, nil
}

// ApproveVendorReconciliationItem approves or rejects a vendor reconciliation item.
//
// CRITICAL SECTION 3.7 INVARIANT:
//   - On "approve", appends AT MOST ONE idempotent procurement adjustment ChargeRecord
//     (BusinessKey: "vrec:adj:" + item.PublicID, RecordType: ChargeRecordTypeAdjustment)
//     and records its ID on item.AdjustmentChargeRecordID.
//   - NEVER mutates customer maas_billing_accounts, maas_ledger_entries, maas_billing_operations,
//     or customer sale ChargeRecords.
//   - Re-approving an already approved item (or re-rejecting a rejected item) is idempotent.
func (s *VendorReconciliationService) ApproveVendorReconciliationItem(ctx context.Context, input ApproveVendorItemInput) (*VendorReconciliationItemView, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}

	itemPublicID := strings.TrimSpace(input.ItemPublicID)
	if itemPublicID == "" {
		return nil, fmt.Errorf("%w: item_public_id is required", ErrInvalidInput)
	}
	decision := strings.ToLower(strings.TrimSpace(input.Decision))
	if decision != VendorApprovalDecisionApprove && decision != VendorApprovalDecisionReject {
		return nil, fmt.Errorf("%w: decision must be %q or %q", ErrInvalidInput, VendorApprovalDecisionApprove, VendorApprovalDecisionReject)
	}
	if input.ExpectedVersion < 0 {
		return nil, fmt.Errorf("%w: expected_version must be non-negative", ErrInvalidInput)
	}
	if len(input.EvidenceNote) > MaxP6TextBytes {
		return nil, fmt.Errorf("%w: evidence_note exceeds %d bytes", ErrInvalidInput, MaxP6TextBytes)
	}

	now := s.nowUnix()
	var result VendorReconciliationItemView

	for attempt := range 2 {
		err = db.Transaction(func(tx *gorm.DB) error {
			var item VendorReconciliationItem
			if findErr := lockForUpdate(tx).Where("public_id = ?", itemPublicID).First(&item).Error; findErr != nil {
				if errors.Is(findErr, gorm.ErrRecordNotFound) {
					return ErrNotFound
				}
				return fmt.Errorf("%w: load vendor reconciliation item: %v", ErrMaaSUnavailable, findErr)
			}

			// Idempotent replay when already settled with the same decision.
			if decision == VendorApprovalDecisionApprove && item.ApprovalStatus == VendorApprovalStatusApproved {
				result = toVendorItemView(&item, true)
				return nil
			}
			if decision == VendorApprovalDecisionReject && item.ApprovalStatus == VendorApprovalStatusRejected {
				result = toVendorItemView(&item, true)
				return nil
			}
			if item.ApprovalStatus != VendorApprovalStatusPending {
				return fmt.Errorf("%w: item already %s", ErrConflict, item.ApprovalStatus)
			}
			if input.ExpectedVersion > 0 && item.Version != input.ExpectedVersion {
				return ErrVersionConflict
			}

			var batch VendorReconciliationBatch
			if findErr := lockForUpdate(tx).Where("id = ?", item.BatchID).First(&batch).Error; findErr != nil {
				return fmt.Errorf("%w: load vendor reconciliation batch: %v", ErrMaaSUnavailable, findErr)
			}

			note := strings.TrimSpace(input.EvidenceNote)
			if note == "" {
				note = item.EvidenceNote
			}

			if decision == VendorApprovalDecisionReject {
				res := tx.Model(&VendorReconciliationItem{}).
					Where("id = ? AND version = ?", item.ID, item.Version).
					Updates(map[string]any{
						"approval_status": VendorApprovalStatusRejected,
						"evidence_note":   note,
						"version":         item.Version + 1,
						"updated_at":      now,
					})
				if res.Error != nil {
					return fmt.Errorf("%w: reject vendor item: %v", ErrMaaSUnavailable, res.Error)
				}
				if res.RowsAffected == 0 {
					return ErrVersionConflict
				}
				item.ApprovalStatus = VendorApprovalStatusRejected
				item.EvidenceNote = note
				item.Version++
				item.UpdatedAt = now
			} else {
				// Approve path: append exactly ONE idempotent procurement adjustment ChargeRecord.
				bizKey := "vrec:adj:" + item.PublicID
				var adjCharge ChargeRecord
				adjErr := tx.Where("business_key = ?", bizKey).First(&adjCharge).Error
				if adjErr != nil && !errors.Is(adjErr, gorm.ErrRecordNotFound) {
					return fmt.Errorf("%w: load existing procurement adjustment: %v", ErrMaaSUnavailable, adjErr)
				}
				if errors.Is(adjErr, gorm.ErrRecordNotFound) {
					var (
						orgID          int64
						projID         int64
						correctionOfID int64
					)
					if item.OperationID > 0 {
						var op Operation
						if opErr := tx.Select("id, organization_id, project_id").Where("id = ?", item.OperationID).First(&op).Error; opErr == nil {
							orgID = op.OrganizationID
							projID = op.ProjectID
						}
						if item.AttemptID > 0 {
							var origCost ChargeRecord
							if cErr := tx.Select("id").
								Where("operation_id = ? AND attempt_id = ? AND record_type = ?", item.OperationID, item.AttemptID, ChargeTypeCost).
								Order("id ASC").First(&origCost).Error; cErr == nil {
								correctionOfID = origCost.ID
							}
						}
					}

					usageMetaBytes, mErr := common.Marshal(struct {
						Direction     string `json:"direction"`
						Scope         string `json:"scope"`
						BatchPublicID string `json:"batch_public_id"`
						ItemPublicID  string `json:"item_public_id"`
						LineKey       string `json:"line_key"`
						ActorUserID   int64  `json:"actor_user_id"`
						EvidenceNote  string `json:"evidence_note,omitempty"`
					}{
						Direction:     "procurement_adjustment",
						Scope:         "vendor_reconciliation",
						BatchPublicID: batch.PublicID,
						ItemPublicID:  item.PublicID,
						LineKey:       item.LineKey,
						ActorUserID:   input.ActorUserID,
						EvidenceNote:  note,
					})
					if mErr != nil {
						return fmt.Errorf("%w: marshal procurement adjustment metadata: %v", ErrMaaSUnavailable, mErr)
					}
					if len(usageMetaBytes) > MaxP6TextBytes {
						return fmt.Errorf("%w: procurement adjustment metadata exceeds %d bytes", ErrInvalidInput, MaxP6TextBytes)
					}

					priceMetaBytes, mErr := common.Marshal(struct {
						Direction         string `json:"direction"`
						VendorAccount     string `json:"vendor_account"`
						PeriodKey         string `json:"period_key"`
						VendorCurrency    string `json:"vendor_currency"`
						VendorAmountStr   string `json:"vendor_amount_str"`
						VendorCostQuota   int64  `json:"vendor_cost_quota"`
						InternalCostQuota int64  `json:"internal_cost_quota"`
						VarianceQuota     int64  `json:"variance_quota"`
					}{
						Direction:         "procurement_adjustment",
						VendorAccount:     batch.VendorAccount,
						PeriodKey:         batch.PeriodKey,
						VendorCurrency:    item.VendorCurrency,
						VendorAmountStr:   item.VendorAmountStr,
						VendorCostQuota:   item.VendorCostQuota,
						InternalCostQuota: item.InternalCostQuota,
						VarianceQuota:     item.VarianceQuota,
					})
					if mErr != nil {
						return fmt.Errorf("%w: marshal procurement price snapshot: %v", ErrMaaSUnavailable, mErr)
					}

					chargePubID, idErr := NewPublicID(ledgerPrefixCharge)
					if idErr != nil {
						return fmt.Errorf("%w: generate adjustment charge id: %v", ErrMaaSUnavailable, idErr)
					}
					adjCharge = ChargeRecord{
						PublicID:        chargePubID,
						BusinessKey:     bizKey,
						RecordType:      ChargeRecordTypeAdjustment,
						OrganizationID:  orgID,
						ProjectID:       projID,
						OperationID:     item.OperationID,
						AttemptID:       item.AttemptID,
						PriceRevisionID: 0,
						UsageSnapshot:   string(usageMetaBytes),
						PriceSnapshot:   string(priceMetaBytes),
						AmountQuota:     item.VarianceQuota,
						Currency:        batch.Currency,
						Confidence:      ChargeConfidenceConfirmed,
						CorrectionOfID:  correctionOfID,
						CreatedAt:       now,
					}
					if createErr := tx.Create(&adjCharge).Error; createErr != nil {
						return fmt.Errorf("%w: create procurement adjustment charge record: %w", ErrMaaSUnavailable, createErr)
					}
				}

				res := tx.Model(&VendorReconciliationItem{}).
					Where("id = ? AND version = ?", item.ID, item.Version).
					Updates(map[string]any{
						"approval_status":             VendorApprovalStatusApproved,
						"adjustment_charge_record_id": adjCharge.ID,
						"evidence_note":               note,
						"version":                     item.Version + 1,
						"updated_at":                  now,
					})
				if res.Error != nil {
					return fmt.Errorf("%w: approve vendor item: %v", ErrMaaSUnavailable, res.Error)
				}
				if res.RowsAffected == 0 {
					return ErrVersionConflict
				}

				item.ApprovalStatus = VendorApprovalStatusApproved
				item.AdjustmentChargeRecordID = adjCharge.ID
				item.EvidenceNote = note
				item.Version++
				item.UpdatedAt = now
			}

			// Transition batch to closed once no pending items remain.
			var pendingCount int64
			if countErr := tx.Model(&VendorReconciliationItem{}).
				Where("batch_id = ? AND approval_status = ?", item.BatchID, VendorApprovalStatusPending).
				Count(&pendingCount).Error; countErr != nil {
				return fmt.Errorf("%w: count pending vendor items: %v", ErrMaaSUnavailable, countErr)
			}
			if pendingCount == 0 && batch.Status != VendorBatchStatusClosed {
				if closeErr := tx.Model(&VendorReconciliationBatch{}).
					Where("id = ?", batch.ID).
					Updates(map[string]any{
						"status":     VendorBatchStatusClosed,
						"version":    batch.Version + 1,
						"updated_at": now,
					}).Error; closeErr != nil {
					return fmt.Errorf("%w: close vendor reconciliation batch: %v", ErrMaaSUnavailable, closeErr)
				}
			}

			result = toVendorItemView(&item, false)
			return nil
		})
		if err == nil {
			return &result, nil
		}
		if attempt == 0 && isUniqueConstraintError(err) {
			continue
		}
		return nil, err
	}
	return &result, nil
}

// ListVendorBatches returns paginated vendor reconciliation batches with optional filters.
func (s *VendorReconciliationService) ListVendorBatches(ctx context.Context, input ListVendorBatchesInput) (*PageResponse[VendorReconciliationBatchView], error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}

	query := db.Model(&VendorReconciliationBatch{})
	if va := strings.TrimSpace(input.VendorAccount); va != "" {
		query = query.Where("vendor_account = ?", va)
	}
	if pk := strings.TrimSpace(input.PeriodKey); pk != "" {
		query = query.Where("period_key = ?", pk)
	}
	if st := strings.TrimSpace(input.Status); st != "" {
		if !IsValidVendorBatchStatus(st) {
			return nil, fmt.Errorf("%w: invalid vendor batch status %q", ErrInvalidInput, st)
		}
		query = query.Where("status = ?", st)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, fmt.Errorf("%w: count vendor batches: %v", ErrMaaSUnavailable, err)
	}

	page, size, offset := NormalizePage(input.Page)
	var rows []VendorReconciliationBatch
	if err := query.Order("created_at DESC, id DESC").Limit(size).Offset(offset).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("%w: list vendor batches: %v", ErrMaaSUnavailable, err)
	}

	items := make([]VendorReconciliationBatchView, 0, len(rows))
	for i := range rows {
		items = append(items, toVendorBatchView(&rows[i], false))
	}
	return &PageResponse[VendorReconciliationBatchView]{
		Items: items,
		Total: total,
		Page:  page,
		Size:  size,
	}, nil
}

// GetVendorBatch retrieves a single vendor reconciliation batch by public_id.
func (s *VendorReconciliationService) GetVendorBatch(ctx context.Context, batchPublicID string) (*VendorReconciliationBatchView, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	batchPublicID = strings.TrimSpace(batchPublicID)
	if batchPublicID == "" {
		return nil, fmt.Errorf("%w: batch_public_id is required", ErrInvalidInput)
	}

	var batch VendorReconciliationBatch
	if err := db.Where("public_id = ?", batchPublicID).First(&batch).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: load vendor batch: %v", ErrMaaSUnavailable, err)
	}
	view := toVendorBatchView(&batch, false)
	return &view, nil
}

// ListVendorBatchItems returns paginated items belonging to a vendor reconciliation batch.
func (s *VendorReconciliationService) ListVendorBatchItems(ctx context.Context, input ListVendorBatchItemsInput) (*PageResponse[VendorReconciliationItemView], error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	batchPublicID := strings.TrimSpace(input.BatchPublicID)
	if batchPublicID == "" {
		return nil, fmt.Errorf("%w: batch_public_id is required", ErrInvalidInput)
	}

	var batch VendorReconciliationBatch
	if err := db.Where("public_id = ?", batchPublicID).First(&batch).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: load vendor batch: %v", ErrMaaSUnavailable, err)
	}

	query := db.Model(&VendorReconciliationItem{}).Where("batch_id = ?", batch.ID)
	if ms := strings.TrimSpace(input.MatchStatus); ms != "" {
		if !IsValidVendorMatchStatus(ms) {
			return nil, fmt.Errorf("%w: invalid match_status %q", ErrInvalidInput, ms)
		}
		query = query.Where("match_status = ?", ms)
	}
	if as := strings.TrimSpace(input.ApprovalStatus); as != "" {
		if !IsValidVendorApprovalStatus(as) {
			return nil, fmt.Errorf("%w: invalid approval_status %q", ErrInvalidInput, as)
		}
		query = query.Where("approval_status = ?", as)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, fmt.Errorf("%w: count vendor batch items: %v", ErrMaaSUnavailable, err)
	}

	page, size, offset := NormalizePage(input.Page)
	var rows []VendorReconciliationItem
	if err := query.Order("id ASC").Limit(size).Offset(offset).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("%w: list vendor batch items: %v", ErrMaaSUnavailable, err)
	}

	items := make([]VendorReconciliationItemView, 0, len(rows))
	for i := range rows {
		items = append(items, toVendorItemView(&rows[i], false))
	}
	return &PageResponse[VendorReconciliationItemView]{
		Items: items,
		Total: total,
		Page:  page,
		Size:  size,
	}, nil
}

// MigrateLegacyBalance establishes an organization's opening balance from a legacy user account
// using a unique idempotent BusinessKey via LedgerService.Deposit.
func (s *VendorReconciliationService) MigrateLegacyBalance(ctx context.Context, input MigrateLegacyBalanceInput) (*LegacyBalanceMigrationResult, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if input.OrganizationID <= 0 {
		return nil, fmt.Errorf("%w: organization_id must be positive", ErrInvalidInput)
	}
	if input.LegacyUserID <= 0 {
		return nil, fmt.Errorf("%w: legacy_user_id must be positive", ErrInvalidInput)
	}
	if input.AmountQuota <= 0 || input.AmountQuota > int64(common.MaxWalletQuota) {
		return nil, fmt.Errorf("%w: amount_quota must be between 1 and %d", ErrInvalidInput, int64(common.MaxWalletQuota))
	}
	fundingSource := strings.TrimSpace(input.FundingSource)
	if !IsValidLegacyFundingSource(fundingSource) {
		return nil, fmt.Errorf("%w: funding_source must be %q or %q", ErrInvalidInput, LegacyFundingSourcePaid, LegacyFundingSourceGrant)
	}
	responsibleParty := strings.TrimSpace(input.ResponsibleParty)
	if responsibleParty == "" {
		return nil, fmt.Errorf("%w: responsible_party is required", ErrInvalidInput)
	}
	currency := strings.ToUpper(strings.TrimSpace(input.Currency))
	if currency == "" {
		currency = "USD"
	}
	if len(currency) > maxVendorCurrencyLen {
		return nil, fmt.Errorf("%w: currency exceeds %d characters", ErrInvalidInput, maxVendorCurrencyLen)
	}
	referenceNote := strings.TrimSpace(input.ReferenceNote)
	if len(referenceNote) > MaxP6TextBytes {
		return nil, fmt.Errorf("%w: reference_note exceeds %d bytes", ErrInvalidInput, MaxP6TextBytes)
	}

	bizKey := fmt.Sprintf("migrate:legacy:org:%d:user:%d:%s", input.OrganizationID, input.LegacyUserID, fundingSource)

	metaBytes, err := common.Marshal(struct {
		MigrationType    string `json:"migration_type"`
		LegacyUserID     int64  `json:"legacy_user_id"`
		FundingSource    string `json:"funding_source"`
		ResponsibleParty string `json:"responsible_party"`
		ReferenceNote    string `json:"reference_note,omitempty"`
		ActorUserID      int64  `json:"actor_user_id"`
	}{
		MigrationType:    "legacy_balance",
		LegacyUserID:     input.LegacyUserID,
		FundingSource:    fundingSource,
		ResponsibleParty: responsibleParty,
		ReferenceNote:    referenceNote,
		ActorUserID:      input.ActorUserID,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: marshal legacy migration metadata: %v", ErrMaaSUnavailable, err)
	}
	if len(metaBytes) > MaxP6TextBytes {
		return nil, fmt.Errorf("%w: legacy migration metadata exceeds %d bytes", ErrInvalidInput, MaxP6TextBytes)
	}

	// Check prior existence to report Replayed accurately while letting LedgerService.Deposit
	// remain the sole authoritative idempotency & double-entry ledger enforcer.
	var priorOp BillingOperation
	priorErr := db.Select("id").Where("business_key = ?", bizKey).First(&priorOp).Error
	if priorErr != nil && !errors.Is(priorErr, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("%w: check legacy migration operation: %v", ErrMaaSUnavailable, priorErr)
	}
	replayed := priorErr == nil

	ledgerSvc := NewLedgerService(s.db, s.clock)
	bop, err := ledgerSvc.Deposit(ctx, DepositInput{
		BusinessKey:    bizKey,
		OrganizationID: input.OrganizationID,
		AmountQuota:    input.AmountQuota,
		Currency:       currency,
		ChargeRef:      fmt.Sprintf("legacy_user:%d:%s", input.LegacyUserID, fundingSource),
		Metadata:       string(metaBytes),
	})
	if err != nil {
		return nil, err
	}

	var availAfter int64
	var entry LedgerEntry
	if err := db.Where("billing_operation_id = ?", bop.ID).Order("id DESC").First(&entry).Error; err == nil {
		availAfter = entry.AvailableAfter
	}

	return &LegacyBalanceMigrationResult{
		OrganizationID:     input.OrganizationID,
		LegacyUserID:       input.LegacyUserID,
		FundingSource:      fundingSource,
		ResponsibleParty:   responsibleParty,
		BusinessKey:        bizKey,
		BillingOperationID: bop.ID,
		BillingOpPublicID:  bop.PublicID,
		AmountQuota:        bop.AppliedQuota,
		Currency:           bop.Currency,
		AvailableAfter:     availAfter,
		Replayed:           replayed,
	}, nil
}
