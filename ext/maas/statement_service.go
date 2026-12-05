package maas

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	maxStatementTimezoneLen = 64
	maxStatementCurrencyLen = 12
)

// StatementService seals, lists, retrieves, and downloads immutable monthly customer statements
// built strictly from primary MaaS ledger and sale charge facts.
type StatementService struct {
	db    *gorm.DB
	clock func() time.Time
}

// NewStatementService constructs a StatementService backed by db and an optional clock.
func NewStatementService(db *gorm.DB, clock func() time.Time) *StatementService {
	if clock == nil {
		clock = time.Now
	}
	return &StatementService{
		db:    db,
		clock: clock,
	}
}

func (s *StatementService) nowUnix() int64 {
	if s != nil && s.clock != nil {
		return s.clock().Unix()
	}
	return time.Now().Unix()
}

func (s *StatementService) requireDB(ctx context.Context) (*gorm.DB, error) {
	if s == nil || s.db == nil {
		return nil, ErrMaaSUnavailable
	}
	return s.db.WithContext(ctx), nil
}

// SealMonthlyStatementInput defines the parameters for sealing an organization's monthly statement.
type SealMonthlyStatementInput struct {
	OrganizationID    int64  `json:"organization_id"`
	PeriodKey         string `json:"period_key"`
	Currency          string `json:"currency,omitempty"`
	BusinessTimezone  string `json:"business_timezone,omitempty"`
	CutoffWatermarkAt int64  `json:"cutoff_watermark_at,omitempty"`
	ActorUserID       int64  `json:"actor_user_id"`
}

// ListMonthlyStatementsInput filters and paginates an organization's monthly statements.
type ListMonthlyStatementsInput struct {
	OrganizationID int64       `json:"organization_id"`
	PeriodKey      string      `json:"period_key,omitempty"`
	Currency       string      `json:"currency,omitempty"`
	Status         string      `json:"status,omitempty"`
	Page           PageRequest `json:"page"`
}

// MonthlyStatementView is the API representation of a sealed or superseded MonthlyStatement.
type MonthlyStatementView struct {
	ID                         int64  `json:"id"`
	PublicID                   string `json:"public_id"`
	OrganizationID             int64  `json:"organization_id"`
	PeriodKey                  string `json:"period_key"`
	Currency                   string `json:"currency"`
	StatementVersion           int    `json:"statement_version"`
	BusinessTimezone           string `json:"business_timezone"`
	PeriodStartAt              int64  `json:"period_start_at"`
	PeriodEndAt                int64  `json:"period_end_at"`
	CutoffWatermarkAt          int64  `json:"cutoff_watermark_at"`
	Status                     string `json:"status"`
	TotalOperations            int64  `json:"total_operations"`
	GrossSalesQuota            int64  `json:"gross_sales_quota"`
	RefundsAndAdjustmentsQuota int64  `json:"refunds_and_adjustments_quota"`
	NetSalesQuota              int64  `json:"net_sales_quota"`
	DepositsQuota              int64  `json:"deposits_quota"`
	OpeningBalanceQuota        int64  `json:"opening_balance_quota"`
	ClosingBalanceQuota        int64  `json:"closing_balance_quota"`
	CanonicalPayload           string `json:"canonical_payload"`
	ContentSHA256              string `json:"content_sha256"`
	SealedByUserID             int64  `json:"sealed_by_user_id"`
	SealedAt                   int64  `json:"sealed_at"`
	CreatedAt                  int64  `json:"created_at"`
	Replayed                   bool   `json:"replayed"`
}

func toMonthlyStatementView(stmt *MonthlyStatement, replayed bool) MonthlyStatementView {
	return MonthlyStatementView{
		ID:                         stmt.ID,
		PublicID:                   stmt.PublicID,
		OrganizationID:             stmt.OrganizationID,
		PeriodKey:                  stmt.PeriodKey,
		Currency:                   stmt.Currency,
		StatementVersion:           stmt.StatementVersion,
		BusinessTimezone:           stmt.BusinessTimezone,
		PeriodStartAt:              stmt.PeriodStartAt,
		PeriodEndAt:                stmt.PeriodEndAt,
		CutoffWatermarkAt:          stmt.CutoffWatermarkAt,
		Status:                     stmt.Status,
		TotalOperations:            stmt.TotalOperations,
		GrossSalesQuota:            stmt.GrossSalesQuota,
		RefundsAndAdjustmentsQuota: stmt.RefundsAndAdjustmentsQuota,
		NetSalesQuota:              stmt.NetSalesQuota,
		DepositsQuota:              stmt.DepositsQuota,
		OpeningBalanceQuota:        stmt.OpeningBalanceQuota,
		ClosingBalanceQuota:        stmt.ClosingBalanceQuota,
		CanonicalPayload:           stmt.CanonicalPayload,
		ContentSHA256:              stmt.ContentSHA256,
		SealedByUserID:             stmt.SealedByUserID,
		SealedAt:                   stmt.SealedAt,
		CreatedAt:                  stmt.CreatedAt,
		Replayed:                   replayed,
	}
}

type canonicalStatementSummary struct {
	TotalOperations            int64 `json:"total_operations"`
	GrossSalesQuota            int64 `json:"gross_sales_quota"`
	RefundsAndAdjustmentsQuota int64 `json:"refunds_and_adjustments_quota"`
	NetSalesQuota              int64 `json:"net_sales_quota"`
	DepositsQuota              int64 `json:"deposits_quota"`
	OpeningBalanceQuota        int64 `json:"opening_balance_quota"`
	ClosingBalanceQuota        int64 `json:"closing_balance_quota"`
}

type canonicalStatementProjectBreakdown struct {
	ProjectID       int64 `json:"project_id"`
	OperationCount  int64 `json:"operation_count"`
	GrossSalesQuota int64 `json:"gross_sales_quota"`
}

type canonicalStatementLineItem struct {
	Kind        string `json:"kind"`
	RecordID    string `json:"record_id"`
	OperationID int64  `json:"operation_id,omitempty"`
	ProjectID   int64  `json:"project_id,omitempty"`
	AmountQuota int64  `json:"amount_quota"`
	CreatedAt   int64  `json:"created_at"`
}

type canonicalStatementDocument struct {
	SchemaVersion      string                               `json:"schema_version"`
	OrganizationID     int64                                `json:"organization_id"`
	OrganizationName   string                               `json:"organization_name"`
	PeriodKey          string                               `json:"period_key"`
	Currency           string                               `json:"currency"`
	StatementVersion   int                                  `json:"statement_version"`
	BusinessTimezone   string                               `json:"business_timezone"`
	PeriodStartAt      int64                                `json:"period_start_at"`
	PeriodEndAt        int64                                `json:"period_end_at"`
	CutoffWatermarkAt  int64                                `json:"cutoff_watermark_at"`
	Summary            canonicalStatementSummary            `json:"summary"`
	ProjectBreakdown   []canonicalStatementProjectBreakdown `json:"project_breakdown"`
	LineItems          []canonicalStatementLineItem         `json:"line_items"`
	TotalLineItems     int                                  `json:"total_line_items"`
	LineItemsTruncated bool                                 `json:"line_items_truncated"`
}

func parsePeriodKeyBounds(periodKey, timezone string) (periodStartAt, periodEndAt int64, normalizedTZ string, err error) {
	periodKey = strings.TrimSpace(periodKey)
	if len(periodKey) != 7 || periodKey[4] != '-' {
		return 0, 0, "", fmt.Errorf("%w: period_key must be YYYY-MM", ErrInvalidInput)
	}
	year, err := strconv.Atoi(periodKey[0:4])
	if err != nil || year < 1970 || year > 9999 {
		return 0, 0, "", fmt.Errorf("%w: invalid year in period_key", ErrInvalidInput)
	}
	month, err := strconv.Atoi(periodKey[5:7])
	if err != nil || month < 1 || month > 12 {
		return 0, 0, "", fmt.Errorf("%w: invalid month in period_key", ErrInvalidInput)
	}

	normalizedTZ = strings.TrimSpace(timezone)
	if normalizedTZ == "" {
		normalizedTZ = "UTC"
	}
	if len(normalizedTZ) > maxStatementTimezoneLen {
		return 0, 0, "", fmt.Errorf("%w: business_timezone exceeds %d characters", ErrInvalidInput, maxStatementTimezoneLen)
	}
	loc, err := time.LoadLocation(normalizedTZ)
	if err != nil {
		return 0, 0, "", fmt.Errorf("%w: invalid business_timezone %q", ErrInvalidInput, normalizedTZ)
	}

	start := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, loc)
	end := start.AddDate(0, 1, 0)
	return start.Unix(), end.Unix(), normalizedTZ, nil
}

// SealMonthlyStatement aggregates primary ledger and sale charge facts up to CutoffWatermarkAt
// and atomically seals an immutable monthly statement. Re-sealing with the same
// (organization_id, period_key, currency, business_timezone, cutoff_watermark_at) returns the existing sealed statement idempotently.
func (s *StatementService) SealMonthlyStatement(ctx context.Context, input SealMonthlyStatementInput) (*MonthlyStatementView, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if input.OrganizationID <= 0 {
		return nil, fmt.Errorf("%w: organization_id must be positive", ErrInvalidInput)
	}

	periodKey := strings.TrimSpace(input.PeriodKey)
	periodStartAt, periodEndAt, tzName, err := parsePeriodKeyBounds(periodKey, input.BusinessTimezone)
	if err != nil {
		return nil, err
	}

	currency := strings.ToUpper(strings.TrimSpace(input.Currency))
	if currency == "" {
		currency = "USD"
	}
	if len(currency) > maxStatementCurrencyLen {
		return nil, fmt.Errorf("%w: currency exceeds %d characters", ErrInvalidInput, maxStatementCurrencyLen)
	}

	now := s.nowUnix()
	cutoffWatermark := input.CutoffWatermarkAt
	if cutoffWatermark <= 0 {
		cutoffWatermark = now
	}
	if cutoffWatermark < periodStartAt {
		return nil, fmt.Errorf("%w: cutoff_watermark_at must be >= period_start_at", ErrInvalidInput)
	}

	var result MonthlyStatementView
	for attempt := range 2 {
		err = db.Transaction(func(tx *gorm.DB) error {
			var org Organization
			if err := lockForUpdate(tx).Where("id = ?", input.OrganizationID).First(&org).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrNotFound
				}
				return fmt.Errorf("%w: load organization: %v", ErrMaaSUnavailable, err)
			}

			var existingStatements []MonthlyStatement
			if err := lockForUpdate(tx).
				Where("organization_id = ? AND period_key = ? AND currency = ?", org.ID, periodKey, currency).
				Order("statement_version DESC").
				Find(&existingStatements).Error; err != nil {
				return fmt.Errorf("%w: load existing monthly statements: %v", ErrMaaSUnavailable, err)
			}

			nextVersion := 1
			for i := range existingStatements {
				st := &existingStatements[i]
				if st.StatementVersion >= nextVersion {
					nextVersion = st.StatementVersion + 1
				}
				if st.Status == StatementStatusSealed && st.CutoffWatermarkAt == cutoffWatermark && st.BusinessTimezone == tzName {
					result = toMonthlyStatementView(st, true)
					return nil
				}
			}

			// Supersede any prior sealed version for this (org, period, currency) when sealing at a new watermark.
			if len(existingStatements) > 0 {
				if err := tx.Model(&MonthlyStatement{}).
					Where("organization_id = ? AND period_key = ? AND currency = ? AND status = ?", org.ID, periodKey, currency, StatementStatusSealed).
					Update("status", StatementStatusSuperseded).Error; err != nil {
					return fmt.Errorf("%w: supersede prior monthly statement: %v", ErrMaaSUnavailable, err)
				}
			}

			// Aggregate primary customer sale ChargeRecords within [periodStartAt, periodEndAt) and <= cutoffWatermark.
			// Procurement cost/adjustment ChargeRecords are strictly excluded from customer statements.
			var saleCharges []ChargeRecord
			if err := tx.Where(
				"organization_id = ? AND currency = ? AND record_type = ? AND created_at >= ? AND created_at < ? AND created_at <= ?",
				org.ID, currency, ChargeTypeSale, periodStartAt, periodEndAt, cutoffWatermark,
			).Order("created_at ASC, id ASC").Find(&saleCharges).Error; err != nil {
				return fmt.Errorf("%w: load sale charge records: %v", ErrMaaSUnavailable, err)
			}

			var (
				grossSalesQuota int64
				totalOperations int64
			)
			seenOps := make(map[int64]struct{}, len(saleCharges))
			projectOps := make(map[int64]map[int64]struct{})
			projectGross := make(map[int64]int64)
			lineItems := make([]canonicalStatementLineItem, 0, len(saleCharges))

			for _, ch := range saleCharges {
				grossSalesQuota += ch.AmountQuota
				if ch.OperationID > 0 {
					if _, exists := seenOps[ch.OperationID]; !exists {
						seenOps[ch.OperationID] = struct{}{}
						totalOperations++
					}
					if projectOps[ch.ProjectID] == nil {
						projectOps[ch.ProjectID] = make(map[int64]struct{})
					}
					projectOps[ch.ProjectID][ch.OperationID] = struct{}{}
				} else {
					totalOperations++
				}
				projectGross[ch.ProjectID] += ch.AmountQuota
				lineItems = append(lineItems, canonicalStatementLineItem{
					Kind:        "sale",
					RecordID:    ch.PublicID,
					OperationID: ch.OperationID,
					ProjectID:   ch.ProjectID,
					AmountQuota: ch.AmountQuota,
					CreatedAt:   ch.CreatedAt,
				})
			}

			// Aggregate applied and partially applied (reconciliation_required) customer BillingOperations
			// (deposits, service refunds, and payment reversals) in the period up to watermark.
			var billingOps []BillingOperation
			if err := tx.Where(
				"organization_id = ? AND state IN ? AND type IN ? AND created_at >= ? AND created_at < ? AND created_at <= ?",
				org.ID,
				[]string{BillingOpStateApplied, BillingOpStateReconcile},
				[]string{BillingOpTypeDeposit, BillingOpTypeRefund, BillingOpTypeAdjustment, BillingOpTypeChargeback},
				periodStartAt,
				periodEndAt,
				cutoffWatermark,
			).Order("created_at ASC, id ASC").Find(&billingOps).Error; err != nil {
				return fmt.Errorf("%w: load billing operations: %v", ErrMaaSUnavailable, err)
			}

			var (
				depositsQuota              int64
				refundsAndAdjustmentsQuota int64
			)
			for _, bop := range billingOps {
				opCurr := strings.ToUpper(strings.TrimSpace(bop.Currency))
				if opCurr == "" {
					opCurr = "USD"
				}
				if opCurr != currency {
					continue
				}
				switch bop.Type {
				case BillingOpTypeDeposit:
					depositsQuota += bop.AppliedQuota
					lineItems = append(lineItems, canonicalStatementLineItem{
						Kind:        "deposit",
						RecordID:    bop.PublicID,
						AmountQuota: bop.AppliedQuota,
						CreatedAt:   bop.CreatedAt,
					})
				case BillingOpTypeAdjustment, BillingOpTypeChargeback:
					// Payment reversals debit the wallet (AvailableDelta = -AppliedQuota),
					// reducing net deposits rather than net sales.
					depositsQuota -= bop.AppliedQuota
					lineItems = append(lineItems, canonicalStatementLineItem{
						Kind:        bop.Type,
						RecordID:    bop.PublicID,
						OperationID: bop.OperationID,
						AmountQuota: -bop.AppliedQuota,
						CreatedAt:   bop.CreatedAt,
					})
				case BillingOpTypeRefund:
					refundsAndAdjustmentsQuota += bop.AppliedQuota
					lineItems = append(lineItems, canonicalStatementLineItem{
						Kind:        bop.Type,
						RecordID:    bop.PublicID,
						OperationID: bop.OperationID,
						AmountQuota: -bop.AppliedQuota,
						CreatedAt:   bop.CreatedAt,
					})
				}
			}

			netSalesQuota := grossSalesQuota - refundsAndAdjustmentsQuota

			// Derive OpeningBalanceQuota and ClosingBalanceQuota from append-only LedgerEntry snapshots.
			var (
				openingBalanceQuota int64
				closingBalanceQuota int64
			)
			var acct BillingAccount
			acctErr := tx.Where("organization_id = ?", org.ID).First(&acct).Error
			if acctErr != nil && !errors.Is(acctErr, gorm.ErrRecordNotFound) {
				return fmt.Errorf("%w: load billing account: %v", ErrMaaSUnavailable, acctErr)
			}
			if acctErr == nil {
				acctCurr := strings.ToUpper(strings.TrimSpace(acct.Currency))
				if acctCurr == "" {
					acctCurr = "USD"
				}
				if acctCurr == currency {
					var openingEntry LedgerEntry
					openErr := tx.Where("account_id = ? AND created_at < ?", acct.ID, periodStartAt).
						Order("entry_seq DESC").
						First(&openingEntry).Error
					if openErr != nil && !errors.Is(openErr, gorm.ErrRecordNotFound) {
						return fmt.Errorf("%w: load opening ledger entry: %v", ErrMaaSUnavailable, openErr)
					}
					if openErr == nil {
						openingBalanceQuota = openingEntry.AvailableAfter + openingEntry.ReservedAfter
					}

					var closingEntry LedgerEntry
					closeErr := tx.Where("account_id = ? AND created_at < ? AND created_at <= ?", acct.ID, periodEndAt, cutoffWatermark).
						Order("entry_seq DESC").
						First(&closingEntry).Error
					if closeErr != nil && !errors.Is(closeErr, gorm.ErrRecordNotFound) {
						return fmt.Errorf("%w: load closing ledger entry: %v", ErrMaaSUnavailable, closeErr)
					}
					if closeErr == nil {
						closingBalanceQuota = closingEntry.AvailableAfter + closingEntry.ReservedAfter
					} else {
						closingBalanceQuota = openingBalanceQuota
					}
				}
			}

			// Build deterministic project breakdown sorted by ProjectID ASC.
			projectBreakdown := make([]canonicalStatementProjectBreakdown, 0, len(projectGross))
			for pid, gross := range projectGross {
				projectBreakdown = append(projectBreakdown, canonicalStatementProjectBreakdown{
					ProjectID:       pid,
					OperationCount:  int64(len(projectOps[pid])),
					GrossSalesQuota: gross,
				})
			}
			slices.SortFunc(projectBreakdown, func(a, b canonicalStatementProjectBreakdown) int {
				return cmp.Compare(a.ProjectID, b.ProjectID)
			})

			// Sort line items deterministically by CreatedAt ASC, Kind ASC, RecordID ASC.
			slices.SortFunc(lineItems, func(a, b canonicalStatementLineItem) int {
				if c := cmp.Compare(a.CreatedAt, b.CreatedAt); c != 0 {
					return c
				}
				if c := cmp.Compare(a.Kind, b.Kind); c != 0 {
					return c
				}
				return cmp.Compare(a.RecordID, b.RecordID)
			})

			doc := canonicalStatementDocument{
				SchemaVersion:     "v1",
				OrganizationID:    org.ID,
				OrganizationName:  org.Name,
				PeriodKey:         periodKey,
				Currency:          currency,
				StatementVersion:  nextVersion,
				BusinessTimezone:  tzName,
				PeriodStartAt:     periodStartAt,
				PeriodEndAt:       periodEndAt,
				CutoffWatermarkAt: cutoffWatermark,
				Summary: canonicalStatementSummary{
					TotalOperations:            totalOperations,
					GrossSalesQuota:            grossSalesQuota,
					RefundsAndAdjustmentsQuota: refundsAndAdjustmentsQuota,
					NetSalesQuota:              netSalesQuota,
					DepositsQuota:              depositsQuota,
					OpeningBalanceQuota:        openingBalanceQuota,
					ClosingBalanceQuota:        closingBalanceQuota,
				},
				ProjectBreakdown: projectBreakdown,
				LineItems:        lineItems,
				TotalLineItems:   len(lineItems),
			}

			canonicalPayload, err := marshalBoundedStatementPayload(&doc)
			if err != nil {
				return err
			}
			contentSHA256 := SHA256Hex(canonicalPayload)

			pubID, err := NewPublicID(PrefixStatement)
			if err != nil {
				return fmt.Errorf("%w: generate statement id: %v", ErrMaaSUnavailable, err)
			}

			stmt := MonthlyStatement{
				PublicID:                   pubID,
				OrganizationID:             org.ID,
				PeriodKey:                  periodKey,
				Currency:                   currency,
				StatementVersion:           nextVersion,
				BusinessTimezone:           tzName,
				PeriodStartAt:              periodStartAt,
				PeriodEndAt:                periodEndAt,
				CutoffWatermarkAt:          cutoffWatermark,
				Status:                     StatementStatusSealed,
				TotalOperations:            totalOperations,
				GrossSalesQuota:            grossSalesQuota,
				RefundsAndAdjustmentsQuota: refundsAndAdjustmentsQuota,
				NetSalesQuota:              netSalesQuota,
				DepositsQuota:              depositsQuota,
				OpeningBalanceQuota:        openingBalanceQuota,
				ClosingBalanceQuota:        closingBalanceQuota,
				CanonicalPayload:           canonicalPayload,
				ContentSHA256:              contentSHA256,
				SealedByUserID:             input.ActorUserID,
				SealedAt:                   now,
				CreatedAt:                  now,
			}
			if err := tx.Create(&stmt).Error; err != nil {
				return fmt.Errorf("%w: create monthly statement: %w", ErrMaaSUnavailable, err)
			}

			result = toMonthlyStatementView(&stmt, false)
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

// marshalBoundedStatementPayload encodes doc into deterministic JSON strictly <= MaxP6TextBytes (65,535 bytes).
func marshalBoundedStatementPayload(doc *canonicalStatementDocument) (string, error) {
	raw, err := common.Marshal(doc)
	if err != nil {
		return "", fmt.Errorf("%w: marshal canonical statement payload: %v", ErrMaaSUnavailable, err)
	}
	if len(raw) <= MaxP6TextBytes {
		return string(raw), nil
	}

	// Binary search the maximum number of line items that fit within MaxP6TextBytes.
	fullItems := doc.LineItems
	doc.LineItemsTruncated = true
	lo, hi := 0, len(fullItems)
	var best []byte
	for lo <= hi {
		mid := lo + (hi-lo)/2
		doc.LineItems = fullItems[:mid]
		candidate, mErr := common.Marshal(doc)
		if mErr != nil {
			return "", fmt.Errorf("%w: marshal truncated statement payload: %v", ErrMaaSUnavailable, mErr)
		}
		if len(candidate) <= MaxP6TextBytes {
			best = candidate
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if len(best) > 0 {
		return string(best), nil
	}

	// Fallback if project breakdown itself is unusually large: clear line items and trim project breakdown.
	doc.LineItems = []canonicalStatementLineItem{}
	fullBreakdown := doc.ProjectBreakdown
	lo, hi = 0, len(fullBreakdown)
	for lo <= hi {
		mid := lo + (hi-lo)/2
		doc.ProjectBreakdown = fullBreakdown[:mid]
		candidate, mErr := common.Marshal(doc)
		if mErr != nil {
			return "", fmt.Errorf("%w: marshal compact statement payload: %v", ErrMaaSUnavailable, mErr)
		}
		if len(candidate) <= MaxP6TextBytes {
			best = candidate
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if len(best) == 0 {
		return "", fmt.Errorf("%w: canonical statement payload exceeds %d bytes", ErrInvalidInput, MaxP6TextBytes)
	}
	return string(best), nil
}

// ListMonthlyStatements returns paginated monthly statements scoped to an organization.
func (s *StatementService) ListMonthlyStatements(ctx context.Context, input ListMonthlyStatementsInput) (*PageResponse[MonthlyStatementView], error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if input.OrganizationID <= 0 {
		return nil, fmt.Errorf("%w: organization_id must be positive", ErrInvalidInput)
	}

	query := db.Model(&MonthlyStatement{}).Where("organization_id = ?", input.OrganizationID)
	if pk := strings.TrimSpace(input.PeriodKey); pk != "" {
		query = query.Where("period_key = ?", pk)
	}
	if curr := strings.ToUpper(strings.TrimSpace(input.Currency)); curr != "" {
		query = query.Where("currency = ?", curr)
	}
	if st := strings.TrimSpace(input.Status); st != "" {
		if !IsValidStatementStatus(st) {
			return nil, fmt.Errorf("%w: invalid statement status %q", ErrInvalidInput, st)
		}
		query = query.Where("status = ?", st)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, fmt.Errorf("%w: count monthly statements: %v", ErrMaaSUnavailable, err)
	}

	page, size, offset := NormalizePage(input.Page)
	var rows []MonthlyStatement
	if err := query.Order("period_key DESC, statement_version DESC, id DESC").
		Limit(size).Offset(offset).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("%w: list monthly statements: %v", ErrMaaSUnavailable, err)
	}

	items := make([]MonthlyStatementView, 0, len(rows))
	for i := range rows {
		items = append(items, toMonthlyStatementView(&rows[i], false))
	}
	return &PageResponse[MonthlyStatementView]{
		Items: items,
		Total: total,
		Page:  page,
		Size:  size,
	}, nil
}

// GetMonthlyStatement retrieves a single monthly statement scoped to orgID.
func (s *StatementService) GetMonthlyStatement(ctx context.Context, orgID int64, publicID string) (*MonthlyStatementView, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if orgID <= 0 {
		return nil, fmt.Errorf("%w: organization_id must be positive", ErrInvalidInput)
	}
	publicID = strings.TrimSpace(publicID)
	if publicID == "" {
		return nil, fmt.Errorf("%w: statement public_id is required", ErrInvalidInput)
	}

	var stmt MonthlyStatement
	if err := db.Where("organization_id = ? AND public_id = ?", orgID, publicID).First(&stmt).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: load monthly statement: %v", ErrMaaSUnavailable, err)
	}
	view := toMonthlyStatementView(&stmt, false)
	return &view, nil
}

// DownloadMonthlyStatement returns the immutable sealed CanonicalPayload bytes and ContentSHA256
// directly from storage without recomputing from live ledger tables.
func (s *StatementService) DownloadMonthlyStatement(ctx context.Context, orgID int64, publicID string) ([]byte, string, error) {
	stmt, err := s.GetMonthlyStatement(ctx, orgID, publicID)
	if err != nil {
		return nil, "", err
	}
	return []byte(stmt.CanonicalPayload), stmt.ContentSHA256, nil
}
