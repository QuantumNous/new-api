package maas

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	ledgerPrefixAccount   = "acct_"
	ledgerPrefixBillingOp = "bop_"
	ledgerPrefixCharge    = "chg_"

	ledgerMaxBusinessKeyLen = 128
	ledgerMaxPeriodKeyLen   = 32
	ledgerMaxProviderLen    = 32
	ledgerMaxFreezeReason   = 255
	ledgerMaxTextBytes      = 65535

	ledgerFreezeReasonDrift     = "ledger_drift_detected"
	ledgerFreezeReasonUncovered = "payment_reversal_uncovered"
	ledgerFreezeReasonReversal  = "payment_reversal"
)

// LedgerService manages authoritative MaaS billing accounts, double-entry ledger entries,
// fund reservations, budget holds, payment reversals, and balance-vs-ledger reconciliation.
type LedgerService struct {
	db  *gorm.DB
	now func() time.Time
}

// NewLedgerService creates a LedgerService backed by db and an optional clock function.
func NewLedgerService(db *gorm.DB, now func() time.Time) *LedgerService {
	if now == nil {
		now = time.Now
	}
	return &LedgerService{
		db:  db,
		now: now,
	}
}

func (s *LedgerService) currentTime() time.Time {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *LedgerService) currentUnix() int64 {
	return s.currentTime().Unix()
}

func (s *LedgerService) requireDB(ctx context.Context) (*gorm.DB, error) {
	if s == nil || s.db == nil {
		return nil, ErrMaaSUnavailable
	}
	return s.db.WithContext(ctx), nil
}

// BillingAccountSummary returns a billing account alongside its computed low-balance warning flag.
type BillingAccountSummary struct {
	Account           BillingAccount `json:"account"`
	LowBalanceWarning bool           `json:"low_balance_warning"`
}

// DepositInput defines an idempotent credit to an organization's billing account.
type DepositInput struct {
	BusinessKey     string `json:"business_key"`
	OrganizationID  int64  `json:"organization_id"`
	AmountQuota     int64  `json:"amount_quota"`
	Currency        string `json:"currency,omitempty"`
	SourceAmount    string `json:"source_amount,omitempty"`
	ChargeRef       string `json:"charge_ref,omitempty"`
	Metadata        string `json:"metadata,omitempty"`
	Provider        string `json:"provider,omitempty"`
	ProviderEventID string `json:"provider_event_id,omitempty"`
	ProviderOrderID string `json:"provider_order_id,omitempty"`
	EventType       string `json:"event_type,omitempty"`
	Payload         string `json:"payload,omitempty"`
}

// BudgetScopeInput specifies a budget period to check and hold during fund reservation.
type BudgetScopeInput struct {
	ScopeType      string `json:"scope_type"`
	ScopeID        int64  `json:"scope_id"`
	PeriodKey      string `json:"period_key"`
	LimitQuota     int64  `json:"limit_quota"`
	ConfigSnapshot string `json:"config_snapshot,omitempty"`
}

// ReserveFundsInput defines an idempotent reservation of funds and optional budget holds.
type ReserveFundsInput struct {
	BusinessKey    string             `json:"business_key"`
	OrganizationID int64              `json:"organization_id"`
	OperationID    int64              `json:"operation_id"`
	AmountQuota    int64              `json:"amount_quota"`
	ExpiresAt      int64              `json:"expires_at,omitempty"`
	Metadata       string             `json:"metadata,omitempty"`
	BudgetScopes   []BudgetScopeInput `json:"budget_scopes,omitempty"`
}

// SettleReservationInput defines an idempotent capture/release settlement for a fund reservation.
type SettleReservationInput struct {
	BusinessKey     string `json:"business_key"`
	OrganizationID  int64  `json:"organization_id"`
	ProjectID       int64  `json:"project_id"`
	OperationID     int64  `json:"operation_id"`
	AttemptID       int64  `json:"attempt_id,omitempty"`
	PriceRevisionID int64  `json:"price_revision_id,omitempty"`
	CaptureQuota    int64  `json:"capture_quota"`
	UsageSnapshot   string `json:"usage_snapshot,omitempty"`
	PriceSnapshot   string `json:"price_snapshot,omitempty"`
	Confidence      string `json:"confidence,omitempty"`
	Metadata        string `json:"metadata,omitempty"`
	EmitOutboxEvent bool   `json:"emit_outbox_event,omitempty"`
	OutboxEventKey  string `json:"outbox_event_key,omitempty"`
	OutboxPayload   string `json:"outbox_payload,omitempty"`
}

// ReleaseReservationInput defines an idempotent full release of a fund reservation and its budget holds.
type ReleaseReservationInput struct {
	BusinessKey    string `json:"business_key"`
	OrganizationID int64  `json:"organization_id"`
	OperationID    int64  `json:"operation_id"`
	Reason         string `json:"reason,omitempty"`
	Metadata       string `json:"metadata,omitempty"`
}

// RefundChargeInput defines an idempotent credit refund back to an organization's available balance.
type RefundChargeInput struct {
	BusinessKey    string `json:"business_key"`
	OrganizationID int64  `json:"organization_id"`
	OperationID    int64  `json:"operation_id,omitempty"`
	ChargeRef      string `json:"charge_ref,omitempty"`
	AmountQuota    int64  `json:"amount_quota"`
	Metadata       string `json:"metadata,omitempty"`
}

// PaymentReversalInput defines an idempotent refund/chargeback/dispute debit against available balance.
type PaymentReversalInput struct {
	BusinessKey     string `json:"business_key"`
	OrganizationID  int64  `json:"organization_id"`
	Type            string `json:"type,omitempty"`
	RequestedQuota  int64  `json:"requested_quota"`
	ChargeRef       string `json:"charge_ref,omitempty"`
	FreezeAccount   bool   `json:"freeze_account,omitempty"`
	FreezeReason    string `json:"freeze_reason,omitempty"`
	Currency        string `json:"currency,omitempty"`
	SourceAmount    string `json:"source_amount,omitempty"`
	Metadata        string `json:"metadata,omitempty"`
	Provider        string `json:"provider,omitempty"`
	ProviderEventID string `json:"provider_event_id,omitempty"`
	ProviderOrderID string `json:"provider_order_id,omitempty"`
	EventType       string `json:"event_type,omitempty"`
	Payload         string `json:"payload,omitempty"`
}

// ReconciliationResult reports the comparison between a BillingAccount's stored balances
// and the aggregate sum of its append-only LedgerEntry rows.
type ReconciliationResult struct {
	AccountID         int64  `json:"account_id"`
	OrganizationID    int64  `json:"organization_id"`
	ExpectedAvailable int64  `json:"expected_available"`
	ActualAvailable   int64  `json:"actual_available"`
	ExpectedReserved  int64  `json:"expected_reserved"`
	ActualReserved    int64  `json:"actual_reserved"`
	AvailableDrift    int64  `json:"available_drift"`
	ReservedDrift     int64  `json:"reserved_drift"`
	Drifted           bool   `json:"drifted"`
	AccountFrozen     bool   `json:"account_frozen"`
	FreezeReason      string `json:"freeze_reason,omitempty"`
	LedgerEntryCount  int64  `json:"ledger_entry_count"`
}

// EnsureAccount idempotently creates or loads the organization's BillingAccount (prefixed acct_)
// and links Organization.BillingAccountID in the same transaction.
func (s *LedgerService) EnsureAccount(ctx context.Context, orgID int64) (*BillingAccount, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if orgID <= 0 {
		return nil, fmt.Errorf("%w: organization_id must be positive", ErrInvalidInput)
	}

	now := s.currentUnix()
	var result BillingAccount
	err = db.Transaction(func(tx *gorm.DB) error {
		acct, txErr := s.ensureAccountTx(tx, orgID, now)
		if txErr != nil {
			return txErr
		}
		result = *acct
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

func (s *LedgerService) ensureAccountTx(tx *gorm.DB, orgID int64, now int64) (*BillingAccount, error) {
	var org Organization
	if err := lockForUpdate(tx).Where("id = ?", orgID).First(&org).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: load organization: %v", ErrMaaSUnavailable, err)
	}

	var acct BillingAccount
	err := lockForUpdate(tx).Where("organization_id = ?", orgID).First(&acct).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("%w: load billing account: %v", ErrMaaSUnavailable, err)
	}

	if errors.Is(err, gorm.ErrRecordNotFound) {
		pubID, idErr := NewPublicID(ledgerPrefixAccount)
		if idErr != nil {
			return nil, fmt.Errorf("%w: generate billing account id: %v", ErrMaaSUnavailable, idErr)
		}
		acct = BillingAccount{
			PublicID:                 pubID,
			OrganizationID:           orgID,
			Currency:                 "USD",
			AvailableQuota:           0,
			ReservedQuota:            0,
			LowBalanceThresholdQuota: 0,
			NextEntrySeq:             1,
			Status:                   BillingAccountStatusActive,
			Version:                  1,
			CreatedAt:                now,
			UpdatedAt:                now,
		}
		if createErr := tx.Create(&acct).Error; createErr != nil {
			if !isUniqueConstraintError(createErr) {
				return nil, fmt.Errorf("%w: create billing account: %v", ErrMaaSUnavailable, createErr)
			}
			if reloadErr := lockForUpdate(tx).Where("organization_id = ?", orgID).First(&acct).Error; reloadErr != nil {
				return nil, fmt.Errorf("%w: reload billing account: %v", ErrMaaSUnavailable, reloadErr)
			}
		}
	}

	if org.BillingAccountID != acct.ID {
		if err := tx.Model(&Organization{}).
			Where("id = ?", org.ID).
			Updates(map[string]any{
				"billing_account_id": acct.ID,
				"version":            org.Version + 1,
				"updated_at":         now,
			}).Error; err != nil {
			return nil, fmt.Errorf("%w: link organization billing account: %v", ErrMaaSUnavailable, err)
		}
	}

	return &acct, nil
}

// GetAccountSummary loads the organization's billing account and evaluates LowBalanceWarning.
func (s *LedgerService) GetAccountSummary(ctx context.Context, orgID int64) (*BillingAccountSummary, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if orgID <= 0 {
		return nil, fmt.Errorf("%w: organization_id must be positive", ErrInvalidInput)
	}

	var acct BillingAccount
	if err := db.Where("organization_id = ?", orgID).First(&acct).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: load billing account: %v", ErrMaaSUnavailable, err)
	}

	return &BillingAccountSummary{
		Account:           acct,
		LowBalanceWarning: acct.LowBalanceThresholdQuota > 0 && acct.AvailableQuota <= acct.LowBalanceThresholdQuota,
	}, nil
}

// UpdateLowBalanceThreshold updates the account's low-balance warning threshold with optimistic locking.
func (s *LedgerService) UpdateLowBalanceThreshold(ctx context.Context, orgID, thresholdQuota, expectedVersion int64) (*BillingAccount, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if orgID <= 0 {
		return nil, fmt.Errorf("%w: organization_id must be positive", ErrInvalidInput)
	}
	if thresholdQuota < 0 || thresholdQuota > int64(common.MaxWalletQuota) {
		return nil, fmt.Errorf("%w: threshold_quota out of range", ErrInvalidInput)
	}
	if expectedVersion <= 0 {
		return nil, fmt.Errorf("%w: expected_version must be positive", ErrInvalidInput)
	}

	now := s.currentUnix()
	var updated BillingAccount
	err = db.Transaction(func(tx *gorm.DB) error {
		var acct BillingAccount
		if err := lockForUpdate(tx).Where("organization_id = ?", orgID).First(&acct).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load billing account: %v", ErrMaaSUnavailable, err)
		}
		if acct.Version != expectedVersion {
			return ErrVersionConflict
		}

		res := tx.Model(&BillingAccount{}).
			Where("id = ? AND version = ?", acct.ID, expectedVersion).
			Updates(map[string]any{
				"low_balance_threshold_quota": thresholdQuota,
				"version":                     expectedVersion + 1,
				"updated_at":                  now,
			})
		if res.Error != nil {
			return fmt.Errorf("%w: update low balance threshold: %v", ErrMaaSUnavailable, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrVersionConflict
		}

		acct.LowBalanceThresholdQuota = thresholdQuota
		acct.Version = expectedVersion + 1
		acct.UpdatedAt = now
		updated = acct
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

// Deposit credits AvailableQuota idempotently by BusinessKey (and optional PaymentEvent inbox dedup),
// appending a BillingOperation and LedgerEntry in the same transaction.
func (s *LedgerService) Deposit(ctx context.Context, input DepositInput) (*BillingOperation, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}

	businessKey, err := ledgerValidateBusinessKey(input.BusinessKey)
	if err != nil {
		return nil, err
	}
	if input.OrganizationID <= 0 {
		return nil, fmt.Errorf("%w: organization_id must be positive", ErrInvalidInput)
	}
	if input.AmountQuota <= 0 || input.AmountQuota > int64(common.MaxWalletQuota) {
		return nil, fmt.Errorf("%w: amount_quota must be between 1 and %d", ErrInvalidInput, int64(common.MaxWalletQuota))
	}
	if len(input.Metadata) > ledgerMaxTextBytes || len(input.Payload) > ledgerMaxTextBytes {
		return nil, fmt.Errorf("%w: metadata or payload exceeds %d bytes", ErrInvalidInput, ledgerMaxTextBytes)
	}
	provider, providerEventID, providerOrderID, err := ledgerValidatePaymentInbox(input.Provider, input.ProviderEventID, input.ProviderOrderID)
	if err != nil {
		return nil, err
	}

	currency := strings.TrimSpace(input.Currency)
	if currency == "" {
		currency = "USD"
	}
	sourceAmount := strings.TrimSpace(input.SourceAmount)
	chargeRef := strings.TrimSpace(input.ChargeRef)
	eventType := strings.TrimSpace(input.EventType)
	if eventType == "" && provider != "" {
		eventType = BillingOpTypeDeposit
	}

	intentHash, err := ledgerComputeIntentHash(struct {
		OpType          string `json:"op_type"`
		OrganizationID  int64  `json:"organization_id"`
		AmountQuota     int64  `json:"amount_quota"`
		Currency        string `json:"currency"`
		SourceAmount    string `json:"source_amount"`
		ChargeRef       string `json:"charge_ref"`
		Provider        string `json:"provider"`
		ProviderEventID string `json:"provider_event_id"`
		ProviderOrderID string `json:"provider_order_id"`
	}{
		OpType:          BillingOpTypeDeposit,
		OrganizationID:  input.OrganizationID,
		AmountQuota:     input.AmountQuota,
		Currency:        currency,
		SourceAmount:    sourceAmount,
		ChargeRef:       chargeRef,
		Provider:        provider,
		ProviderEventID: providerEventID,
		ProviderOrderID: providerOrderID,
	})
	if err != nil {
		return nil, err
	}

	now := s.currentUnix()
	var result BillingOperation
	err = db.Transaction(func(tx *gorm.DB) error {
		existing, found, err := ledgerFindBillingOpByKeyTx(tx, businessKey)
		if err != nil {
			return err
		}
		if found {
			if existing.IntentHash != intentHash {
				return ErrBillingIntentMismatch
			}
			result = *existing
			return nil
		}

		var existingPayEvent *PaymentEvent
		if provider != "" {
			var pe PaymentEvent
			peErr := lockForUpdate(tx).
				Where("provider = ? AND provider_event_id = ?", provider, providerEventID).
				First(&pe).Error
			if peErr != nil && !errors.Is(peErr, gorm.ErrRecordNotFound) {
				return fmt.Errorf("%w: load payment event: %v", ErrMaaSUnavailable, peErr)
			}
			if peErr == nil {
				if pe.OrganizationID != input.OrganizationID || pe.AmountQuota != input.AmountQuota {
					return ErrBillingIntentMismatch
				}
				if pe.State == PaymentEventStateApplied && pe.BillingOperationID > 0 {
					var linkedOp BillingOperation
					if err := tx.Where("id = ?", pe.BillingOperationID).First(&linkedOp).Error; err != nil {
						return fmt.Errorf("%w: load linked billing operation: %v", ErrMaaSUnavailable, err)
					}
					result = linkedOp
					return nil
				}
				existingPayEvent = &pe
			}
		}

		acct, err := s.loadOrEnsureAccountTx(tx, input.OrganizationID, now)
		if err != nil {
			return err
		}

		newAvail, err := ledgerSafeAddQuota(acct.AvailableQuota, input.AmountQuota)
		if err != nil {
			return err
		}
		if _, err := ledgerSafeAddQuota(newAvail, acct.ReservedQuota); err != nil {
			return err
		}

		entrySeq := acct.NextEntrySeq
		if err := tx.Model(&BillingAccount{}).
			Where("id = ?", acct.ID).
			Updates(map[string]any{
				"available_quota": newAvail,
				"next_entry_seq":  entrySeq + 1,
				"version":         acct.Version + 1,
				"updated_at":      now,
			}).Error; err != nil {
			return fmt.Errorf("%w: update billing account: %v", ErrMaaSUnavailable, err)
		}

		opPubID, err := NewPublicID(ledgerPrefixBillingOp)
		if err != nil {
			return fmt.Errorf("%w: generate billing operation id: %v", ErrMaaSUnavailable, err)
		}
		op := BillingOperation{
			PublicID:       opPubID,
			BusinessKey:    businessKey,
			OrganizationID: acct.OrganizationID,
			AccountID:      acct.ID,
			OperationID:    0,
			Type:           BillingOpTypeDeposit,
			IntentHash:     intentHash,
			ChargeRef:      chargeRef,
			RequestedQuota: input.AmountQuota,
			AppliedQuota:   input.AmountQuota,
			UncoveredQuota: 0,
			Currency:       currency,
			SourceAmount:   sourceAmount,
			Metadata:       input.Metadata,
			State:          BillingOpStateApplied,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if err := tx.Create(&op).Error; err != nil {
			return fmt.Errorf("%w: create billing operation: %v", ErrMaaSUnavailable, err)
		}

		entry := LedgerEntry{
			BillingOperationID: op.ID,
			OrganizationID:     acct.OrganizationID,
			AccountID:          acct.ID,
			EntrySeq:           entrySeq,
			AvailableDelta:     input.AmountQuota,
			ReservedDelta:      0,
			AvailableAfter:     newAvail,
			ReservedAfter:      acct.ReservedQuota,
			BusinessRef:        businessKey,
			CreatedAt:          now,
		}
		if err := tx.Create(&entry).Error; err != nil {
			return fmt.Errorf("%w: create ledger entry: %v", ErrMaaSUnavailable, err)
		}

		if provider != "" {
			if existingPayEvent != nil {
				if err := tx.Model(&PaymentEvent{}).
					Where("id = ?", existingPayEvent.ID).
					Updates(map[string]any{
						"state":                PaymentEventStateApplied,
						"billing_operation_id": op.ID,
						"updated_at":           now,
					}).Error; err != nil {
					return fmt.Errorf("%w: update payment event: %v", ErrMaaSUnavailable, err)
				}
			} else {
				pe := PaymentEvent{
					Provider:           provider,
					ProviderEventID:    providerEventID,
					ProviderOrderID:    providerOrderID,
					OrganizationID:     acct.OrganizationID,
					EventType:          eventType,
					AmountQuota:        input.AmountQuota,
					Currency:           currency,
					SourceAmount:       sourceAmount,
					Payload:            input.Payload,
					State:              PaymentEventStateApplied,
					BillingOperationID: op.ID,
					CreatedAt:          now,
					UpdatedAt:          now,
				}
				if err := tx.Create(&pe).Error; err != nil {
					return fmt.Errorf("%w: create payment event: %v", ErrMaaSUnavailable, err)
				}
			}
		}

		result = op
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// ReserveFunds atomically moves AmountQuota from AvailableQuota to ReservedQuota,
// enforces active account status and optional budget period caps, and records
// FundReservation, BudgetHold, BillingOperation, and LedgerEntry rows in one transaction.
func (s *LedgerService) ReserveFunds(ctx context.Context, input ReserveFundsInput) (*FundReservation, *BillingOperation, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, nil, err
	}

	businessKey, err := ledgerValidateBusinessKey(input.BusinessKey)
	if err != nil {
		return nil, nil, err
	}
	if input.OrganizationID <= 0 || input.OperationID <= 0 {
		return nil, nil, fmt.Errorf("%w: organization_id and operation_id must be positive", ErrInvalidInput)
	}
	if input.AmountQuota <= 0 || input.AmountQuota > int64(common.MaxWalletQuota) {
		return nil, nil, fmt.Errorf("%w: amount_quota must be between 1 and %d", ErrInvalidInput, int64(common.MaxWalletQuota))
	}
	if len(input.Metadata) > ledgerMaxTextBytes {
		return nil, nil, fmt.Errorf("%w: metadata exceeds %d bytes", ErrInvalidInput, ledgerMaxTextBytes)
	}

	canonicalScopes, err := ledgerNormalizeBudgetScopes(input.BudgetScopes)
	if err != nil {
		return nil, nil, err
	}

	intentHash, err := ledgerComputeIntentHash(struct {
		OpType         string             `json:"op_type"`
		OrganizationID int64              `json:"organization_id"`
		OperationID    int64              `json:"operation_id"`
		AmountQuota    int64              `json:"amount_quota"`
		ExpiresAt      int64              `json:"expires_at"`
		BudgetScopes   []BudgetScopeInput `json:"budget_scopes,omitempty"`
	}{
		OpType:         BillingOpTypeReserve,
		OrganizationID: input.OrganizationID,
		OperationID:    input.OperationID,
		AmountQuota:    input.AmountQuota,
		ExpiresAt:      input.ExpiresAt,
		BudgetScopes:   canonicalScopes,
	})
	if err != nil {
		return nil, nil, err
	}

	now := s.currentUnix()
	var (
		resResult FundReservation
		opResult  BillingOperation
	)
	err = db.Transaction(func(tx *gorm.DB) error {
		existing, found, err := ledgerFindBillingOpByKeyTx(tx, businessKey)
		if err != nil {
			return err
		}
		if found {
			if existing.IntentHash != intentHash {
				return ErrBillingIntentMismatch
			}
			var existingRes FundReservation
			if err := tx.Where("operation_id = ?", existing.OperationID).First(&existingRes).Error; err != nil {
				return fmt.Errorf("%w: load existing reservation: %v", ErrMaaSUnavailable, err)
			}
			resResult = existingRes
			opResult = *existing
			return nil
		}

		var acct BillingAccount
		if err := lockForUpdate(tx).Where("organization_id = ?", input.OrganizationID).First(&acct).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load billing account: %v", ErrMaaSUnavailable, err)
		}
		if acct.Status != BillingAccountStatusActive {
			return ErrAccountFrozen
		}
		if acct.AvailableQuota < input.AmountQuota {
			return ErrInsufficientFunds
		}

		newAvail := acct.AvailableQuota - input.AmountQuota
		newReserved, err := ledgerSafeAddQuota(acct.ReservedQuota, input.AmountQuota)
		if err != nil {
			return err
		}

		var dupRes FundReservation
		dupErr := lockForUpdate(tx).Where("operation_id = ?", input.OperationID).First(&dupRes).Error
		if dupErr == nil {
			return fmt.Errorf("%w: reservation already exists for operation %d", ErrConflict, input.OperationID)
		}
		if !errors.Is(dupErr, gorm.ErrRecordNotFound) {
			return fmt.Errorf("%w: check existing reservation: %v", ErrMaaSUnavailable, dupErr)
		}

		// Lock and validate budget periods in deterministic order to avoid deadlocks.
		for _, scope := range canonicalScopes {
			var period BudgetPeriod
			pErr := lockForUpdate(tx).
				Where("scope_type = ? AND scope_id = ? AND period_key = ?", scope.ScopeType, scope.ScopeID, scope.PeriodKey).
				First(&period).Error
			if pErr != nil && !errors.Is(pErr, gorm.ErrRecordNotFound) {
				return fmt.Errorf("%w: load budget period: %v", ErrMaaSUnavailable, pErr)
			}
			if errors.Is(pErr, gorm.ErrRecordNotFound) {
				period = BudgetPeriod{
					OrganizationID: input.OrganizationID,
					ScopeType:      scope.ScopeType,
					ScopeID:        scope.ScopeID,
					PeriodKey:      scope.PeriodKey,
					LimitQuota:     scope.LimitQuota,
					ReservedQuota:  0,
					SpentQuota:     0,
					ConfigSnapshot: scope.ConfigSnapshot,
					Version:        1,
					CreatedAt:      now,
					UpdatedAt:      now,
				}
				if err := tx.Create(&period).Error; err != nil {
					return fmt.Errorf("%w: create budget period: %v", ErrMaaSUnavailable, err)
				}
			} else if period.OrganizationID != input.OrganizationID {
				return ErrForbidden
			}

			effectiveLimit := period.LimitQuota
			if effectiveLimit == 0 && scope.LimitQuota > 0 {
				effectiveLimit = scope.LimitQuota
			}

			used, usedErr := ledgerSafeAddInt64(period.SpentQuota, period.ReservedQuota)
			projected, projErr := ledgerSafeAddInt64(used, input.AmountQuota)
			if effectiveLimit > 0 && (usedErr != nil || projErr != nil || projected > effectiveLimit) {
				return ErrBudgetExceeded
			}
			if usedErr != nil || projErr != nil {
				return fmt.Errorf("%w: budget period quota overflow", ErrInvalidInput)
			}

			nextPeriodReserved, err := ledgerSafeAddQuota(period.ReservedQuota, input.AmountQuota)
			if err != nil {
				return err
			}
			if err := tx.Model(&BudgetPeriod{}).
				Where("id = ?", period.ID).
				Updates(map[string]any{
					"limit_quota":    effectiveLimit,
					"reserved_quota": nextPeriodReserved,
					"version":        period.Version + 1,
					"updated_at":     now,
				}).Error; err != nil {
				return fmt.Errorf("%w: update budget period: %v", ErrMaaSUnavailable, err)
			}

			hold := BudgetHold{
				OperationID:    input.OperationID,
				BudgetPeriodID: period.ID,
				HeldQuota:      input.AmountQuota,
				SettledQuota:   0,
				State:          BudgetHoldStateHeld,
				CreatedAt:      now,
				UpdatedAt:      now,
			}
			if err := tx.Create(&hold).Error; err != nil {
				return fmt.Errorf("%w: create budget hold: %v", ErrMaaSUnavailable, err)
			}
		}

		entrySeq := acct.NextEntrySeq
		if err := tx.Model(&BillingAccount{}).
			Where("id = ?", acct.ID).
			Updates(map[string]any{
				"available_quota": newAvail,
				"reserved_quota":  newReserved,
				"next_entry_seq":  entrySeq + 1,
				"version":         acct.Version + 1,
				"updated_at":      now,
			}).Error; err != nil {
			return fmt.Errorf("%w: update billing account: %v", ErrMaaSUnavailable, err)
		}

		res := FundReservation{
			OperationID:   input.OperationID,
			AccountID:     acct.ID,
			ReservedQuota: input.AmountQuota,
			CapturedQuota: 0,
			ReleasedQuota: 0,
			State:         ReservationStateReserved,
			ExpiresAt:     input.ExpiresAt,
			Version:       1,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		if err := tx.Create(&res).Error; err != nil {
			return fmt.Errorf("%w: create fund reservation: %v", ErrMaaSUnavailable, err)
		}

		opPubID, err := NewPublicID(ledgerPrefixBillingOp)
		if err != nil {
			return fmt.Errorf("%w: generate billing operation id: %v", ErrMaaSUnavailable, err)
		}
		op := BillingOperation{
			PublicID:       opPubID,
			BusinessKey:    businessKey,
			OrganizationID: acct.OrganizationID,
			AccountID:      acct.ID,
			OperationID:    input.OperationID,
			Type:           BillingOpTypeReserve,
			IntentHash:     intentHash,
			RequestedQuota: input.AmountQuota,
			AppliedQuota:   input.AmountQuota,
			UncoveredQuota: 0,
			Currency:       acct.Currency,
			Metadata:       input.Metadata,
			State:          BillingOpStateApplied,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if err := tx.Create(&op).Error; err != nil {
			return fmt.Errorf("%w: create billing operation: %v", ErrMaaSUnavailable, err)
		}

		entry := LedgerEntry{
			BillingOperationID: op.ID,
			OrganizationID:     acct.OrganizationID,
			AccountID:          acct.ID,
			EntrySeq:           entrySeq,
			AvailableDelta:     -input.AmountQuota,
			ReservedDelta:      input.AmountQuota,
			AvailableAfter:     newAvail,
			ReservedAfter:      newReserved,
			BusinessRef:        businessKey,
			CreatedAt:          now,
		}
		if err := tx.Create(&entry).Error; err != nil {
			return fmt.Errorf("%w: create ledger entry: %v", ErrMaaSUnavailable, err)
		}

		resResult = res
		opResult = op
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return &resResult, &opResult, nil
}

// SettleReservation atomically captures CaptureQuota (bounded by ReservedQuota), releases any
// remainder back to AvailableQuota, settles associated BudgetHold rows, records an immutable
// ChargeRecord, BillingOperation, LedgerEntry, and optional OutboxEvent in one transaction.
func (s *LedgerService) SettleReservation(ctx context.Context, input SettleReservationInput) (*FundReservation, *BillingOperation, *ChargeRecord, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, nil, nil, err
	}

	businessKey, err := ledgerValidateBusinessKey(input.BusinessKey)
	if err != nil {
		return nil, nil, nil, err
	}
	if input.OrganizationID <= 0 || input.OperationID <= 0 {
		return nil, nil, nil, fmt.Errorf("%w: organization_id and operation_id must be positive", ErrInvalidInput)
	}
	if input.CaptureQuota < 0 || input.CaptureQuota > int64(common.MaxWalletQuota) {
		return nil, nil, nil, fmt.Errorf("%w: capture_quota out of range", ErrInvalidInput)
	}
	if len(input.UsageSnapshot) > ledgerMaxTextBytes ||
		len(input.PriceSnapshot) > ledgerMaxTextBytes ||
		len(input.Metadata) > ledgerMaxTextBytes ||
		len(input.OutboxPayload) > ledgerMaxTextBytes {
		return nil, nil, nil, fmt.Errorf("%w: snapshot, metadata, or outbox payload exceeds %d bytes", ErrInvalidInput, ledgerMaxTextBytes)
	}

	confidence := strings.TrimSpace(input.Confidence)
	if confidence == "" {
		confidence = ChargeConfidenceConfirmed
	}
	if !IsValidChargeConfidence(confidence) {
		return nil, nil, nil, fmt.Errorf("%w: invalid charge confidence %q", ErrInvalidInput, confidence)
	}

	outboxEventKey := strings.TrimSpace(input.OutboxEventKey)
	if len(outboxEventKey) > ledgerMaxBusinessKeyLen {
		return nil, nil, nil, fmt.Errorf("%w: outbox_event_key exceeds %d characters", ErrInvalidInput, ledgerMaxBusinessKeyLen)
	}

	intentHash, err := ledgerComputeIntentHash(struct {
		OpType          string `json:"op_type"`
		OrganizationID  int64  `json:"organization_id"`
		ProjectID       int64  `json:"project_id"`
		OperationID     int64  `json:"operation_id"`
		AttemptID       int64  `json:"attempt_id"`
		PriceRevisionID int64  `json:"price_revision_id"`
		CaptureQuota    int64  `json:"capture_quota"`
		Confidence      string `json:"confidence"`
		EmitOutboxEvent bool   `json:"emit_outbox_event"`
		OutboxEventKey  string `json:"outbox_event_key"`
	}{
		OpType:          BillingOpTypeCapture,
		OrganizationID:  input.OrganizationID,
		ProjectID:       input.ProjectID,
		OperationID:     input.OperationID,
		AttemptID:       input.AttemptID,
		PriceRevisionID: input.PriceRevisionID,
		CaptureQuota:    input.CaptureQuota,
		Confidence:      confidence,
		EmitOutboxEvent: input.EmitOutboxEvent,
		OutboxEventKey:  outboxEventKey,
	})
	if err != nil {
		return nil, nil, nil, err
	}

	now := s.currentUnix()
	var (
		resResult    FundReservation
		opResult     BillingOperation
		chargeResult ChargeRecord
	)
	err = db.Transaction(func(tx *gorm.DB) error {
		existing, found, err := ledgerFindBillingOpByKeyTx(tx, businessKey)
		if err != nil {
			return err
		}
		if found {
			if existing.IntentHash != intentHash {
				return ErrBillingIntentMismatch
			}
			var existingRes FundReservation
			if err := tx.Where("operation_id = ?", existing.OperationID).First(&existingRes).Error; err != nil {
				return fmt.Errorf("%w: load existing reservation: %v", ErrMaaSUnavailable, err)
			}
			var existingCharge ChargeRecord
			if err := tx.Where("business_key = ?", businessKey).First(&existingCharge).Error; err != nil {
				return fmt.Errorf("%w: load existing charge record: %v", ErrMaaSUnavailable, err)
			}
			resResult = existingRes
			opResult = *existing
			chargeResult = existingCharge
			return nil
		}

		var res FundReservation
		if err := lockForUpdate(tx).Where("operation_id = ?", input.OperationID).First(&res).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load fund reservation: %v", ErrMaaSUnavailable, err)
		}

		var acct BillingAccount
		if err := lockForUpdate(tx).Where("id = ?", res.AccountID).First(&acct).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load billing account: %v", ErrMaaSUnavailable, err)
		}
		if acct.OrganizationID != input.OrganizationID {
			return ErrForbidden
		}
		if res.State != ReservationStateReserved {
			return fmt.Errorf("%w: reservation is in state %s", ErrConflict, res.State)
		}
		if input.CaptureQuota < 0 || input.CaptureQuota > res.ReservedQuota {
			return fmt.Errorf("%w: capture_quota %d exceeds reserved_quota %d", ErrInvalidInput, input.CaptureQuota, res.ReservedQuota)
		}
		if acct.ReservedQuota < res.ReservedQuota {
			return fmt.Errorf("%w: account reserved_quota %d is less than reservation %d", ErrReconciliationRequired, acct.ReservedQuota, res.ReservedQuota)
		}

		releaseDelta := res.ReservedQuota - input.CaptureQuota
		newAvail, err := ledgerSafeAddQuota(acct.AvailableQuota, releaseDelta)
		if err != nil {
			return err
		}
		newReserved := acct.ReservedQuota - res.ReservedQuota

		// Settle all held budget holds for this operation in deterministic period order.
		var holds []BudgetHold
		if err := lockForUpdate(tx).
			Where("operation_id = ? AND state = ?", input.OperationID, BudgetHoldStateHeld).
			Order("budget_period_id ASC").
			Find(&holds).Error; err != nil {
			return fmt.Errorf("%w: load budget holds: %v", ErrMaaSUnavailable, err)
		}
		for _, hold := range holds {
			var period BudgetPeriod
			if err := lockForUpdate(tx).Where("id = ?", hold.BudgetPeriodID).First(&period).Error; err != nil {
				return fmt.Errorf("%w: load budget period: %v", ErrMaaSUnavailable, err)
			}
			if period.ReservedQuota < hold.HeldQuota {
				return fmt.Errorf("%w: budget period %d reserved_quota %d is less than hold %d", ErrReconciliationRequired, period.ID, period.ReservedQuota, hold.HeldQuota)
			}
			nextSpent, err := ledgerSafeAddQuota(period.SpentQuota, input.CaptureQuota)
			if err != nil {
				return err
			}
			if err := tx.Model(&BudgetPeriod{}).
				Where("id = ?", period.ID).
				Updates(map[string]any{
					"reserved_quota": period.ReservedQuota - hold.HeldQuota,
					"spent_quota":    nextSpent,
					"version":        period.Version + 1,
					"updated_at":     now,
				}).Error; err != nil {
				return fmt.Errorf("%w: settle budget period: %v", ErrMaaSUnavailable, err)
			}
			if err := tx.Model(&BudgetHold{}).
				Where("id = ?", hold.ID).
				Updates(map[string]any{
					"settled_quota": input.CaptureQuota,
					"state":         BudgetHoldStateSettled,
					"updated_at":    now,
				}).Error; err != nil {
				return fmt.Errorf("%w: settle budget hold: %v", ErrMaaSUnavailable, err)
			}
		}

		entrySeq := acct.NextEntrySeq
		if err := tx.Model(&BillingAccount{}).
			Where("id = ?", acct.ID).
			Updates(map[string]any{
				"available_quota": newAvail,
				"reserved_quota":  newReserved,
				"next_entry_seq":  entrySeq + 1,
				"version":         acct.Version + 1,
				"updated_at":      now,
			}).Error; err != nil {
			return fmt.Errorf("%w: update billing account: %v", ErrMaaSUnavailable, err)
		}

		if err := tx.Model(&FundReservation{}).
			Where("id = ?", res.ID).
			Updates(map[string]any{
				"captured_quota": input.CaptureQuota,
				"released_quota": releaseDelta,
				"state":          ReservationStateSettled,
				"version":        res.Version + 1,
				"updated_at":     now,
			}).Error; err != nil {
			return fmt.Errorf("%w: update fund reservation: %v", ErrMaaSUnavailable, err)
		}
		res.CapturedQuota = input.CaptureQuota
		res.ReleasedQuota = releaseDelta
		res.State = ReservationStateSettled
		res.Version++
		res.UpdatedAt = now

		chargePubID, err := NewPublicID(ledgerPrefixCharge)
		if err != nil {
			return fmt.Errorf("%w: generate charge record id: %v", ErrMaaSUnavailable, err)
		}
		charge := ChargeRecord{
			PublicID:        chargePubID,
			BusinessKey:     businessKey,
			RecordType:      ChargeTypeSale,
			OrganizationID:  acct.OrganizationID,
			ProjectID:       input.ProjectID,
			OperationID:     input.OperationID,
			AttemptID:       input.AttemptID,
			PriceRevisionID: input.PriceRevisionID,
			UsageSnapshot:   input.UsageSnapshot,
			PriceSnapshot:   input.PriceSnapshot,
			AmountQuota:     input.CaptureQuota,
			Currency:        acct.Currency,
			Confidence:      confidence,
			CorrectionOfID:  0,
			CreatedAt:       now,
		}
		if err := tx.Create(&charge).Error; err != nil {
			return fmt.Errorf("%w: create charge record: %v", ErrMaaSUnavailable, err)
		}

		opPubID, err := NewPublicID(ledgerPrefixBillingOp)
		if err != nil {
			return fmt.Errorf("%w: generate billing operation id: %v", ErrMaaSUnavailable, err)
		}
		op := BillingOperation{
			PublicID:       opPubID,
			BusinessKey:    businessKey,
			OrganizationID: acct.OrganizationID,
			AccountID:      acct.ID,
			OperationID:    input.OperationID,
			Type:           BillingOpTypeCapture,
			IntentHash:     intentHash,
			ChargeRef:      charge.PublicID,
			RequestedQuota: input.CaptureQuota,
			AppliedQuota:   input.CaptureQuota,
			UncoveredQuota: 0,
			Currency:       acct.Currency,
			Metadata:       input.Metadata,
			State:          BillingOpStateApplied,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if err := tx.Create(&op).Error; err != nil {
			return fmt.Errorf("%w: create billing operation: %v", ErrMaaSUnavailable, err)
		}

		entry := LedgerEntry{
			BillingOperationID: op.ID,
			OrganizationID:     acct.OrganizationID,
			AccountID:          acct.ID,
			EntrySeq:           entrySeq,
			AvailableDelta:     releaseDelta,
			ReservedDelta:      -res.ReservedQuota,
			AvailableAfter:     newAvail,
			ReservedAfter:      newReserved,
			BusinessRef:        businessKey,
			CreatedAt:          now,
		}
		if err := tx.Create(&entry).Error; err != nil {
			return fmt.Errorf("%w: create ledger entry: %v", ErrMaaSUnavailable, err)
		}

		if input.EmitOutboxEvent {
			evKey := outboxEventKey
			if evKey == "" {
				candidate := "maas.billing.settled:" + businessKey
				if len(candidate) <= ledgerMaxBusinessKeyLen {
					evKey = candidate
				} else {
					evKey = "maas.billing.settled:" + SHA256Hex(businessKey)
				}
			}
			payload := input.OutboxPayload
			if strings.TrimSpace(payload) == "" {
				raw, marshalErr := common.Marshal(struct {
					OrganizationID     int64  `json:"organization_id"`
					OperationID        int64  `json:"operation_id"`
					BillingOperationID int64  `json:"billing_operation_id"`
					ChargeRecordID     int64  `json:"charge_record_id"`
					CapturedQuota      int64  `json:"captured_quota"`
					ReleasedQuota      int64  `json:"released_quota"`
					Currency           string `json:"currency"`
				}{
					OrganizationID:     acct.OrganizationID,
					OperationID:        input.OperationID,
					BillingOperationID: op.ID,
					ChargeRecordID:     charge.ID,
					CapturedQuota:      input.CaptureQuota,
					ReleasedQuota:      releaseDelta,
					Currency:           acct.Currency,
				})
				if marshalErr != nil {
					return fmt.Errorf("%w: marshal outbox payload: %v", ErrMaaSUnavailable, marshalErr)
				}
				payload = string(raw)
			}
			outbox := OutboxEvent{
				EventKey:      evKey,
				AggregateType: "billing_operation",
				AggregateID:   op.ID,
				EventType:     "maas.billing.settled",
				Destination:   "internal",
				Payload:       payload,
				State:         OutboxStatePending,
				Attempts:      0,
				MaxAttempts:   10,
				NextRunAt:     now,
				LeaseVersion:  1,
				CreatedAt:     now,
				UpdatedAt:     now,
			}
			if err := tx.Create(&outbox).Error; err != nil {
				return fmt.Errorf("%w: create outbox event: %v", ErrMaaSUnavailable, err)
			}
		}

		resResult = res
		opResult = op
		chargeResult = charge
		return nil
	})
	if err != nil {
		return nil, nil, nil, err
	}
	return &resResult, &opResult, &chargeResult, nil
}

// ReleaseReservation atomically releases all reserved funds and budget holds for an operation.
func (s *LedgerService) ReleaseReservation(ctx context.Context, input ReleaseReservationInput) (*FundReservation, *BillingOperation, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, nil, err
	}

	businessKey, err := ledgerValidateBusinessKey(input.BusinessKey)
	if err != nil {
		return nil, nil, err
	}
	if input.OrganizationID <= 0 || input.OperationID <= 0 {
		return nil, nil, fmt.Errorf("%w: organization_id and operation_id must be positive", ErrInvalidInput)
	}
	if len(input.Metadata) > ledgerMaxTextBytes {
		return nil, nil, fmt.Errorf("%w: metadata exceeds %d bytes", ErrInvalidInput, ledgerMaxTextBytes)
	}
	reason := strings.TrimSpace(input.Reason)

	intentHash, err := ledgerComputeIntentHash(struct {
		OpType         string `json:"op_type"`
		OrganizationID int64  `json:"organization_id"`
		OperationID    int64  `json:"operation_id"`
		Reason         string `json:"reason"`
	}{
		OpType:         BillingOpTypeRelease,
		OrganizationID: input.OrganizationID,
		OperationID:    input.OperationID,
		Reason:         reason,
	})
	if err != nil {
		return nil, nil, err
	}

	now := s.currentUnix()
	var (
		resResult FundReservation
		opResult  BillingOperation
	)
	err = db.Transaction(func(tx *gorm.DB) error {
		existing, found, err := ledgerFindBillingOpByKeyTx(tx, businessKey)
		if err != nil {
			return err
		}
		if found {
			if existing.IntentHash != intentHash {
				return ErrBillingIntentMismatch
			}
			var existingRes FundReservation
			if err := tx.Where("operation_id = ?", existing.OperationID).First(&existingRes).Error; err != nil {
				return fmt.Errorf("%w: load existing reservation: %v", ErrMaaSUnavailable, err)
			}
			resResult = existingRes
			opResult = *existing
			return nil
		}

		var res FundReservation
		if err := lockForUpdate(tx).Where("operation_id = ?", input.OperationID).First(&res).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load fund reservation: %v", ErrMaaSUnavailable, err)
		}

		var acct BillingAccount
		if err := lockForUpdate(tx).Where("id = ?", res.AccountID).First(&acct).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load billing account: %v", ErrMaaSUnavailable, err)
		}
		if acct.OrganizationID != input.OrganizationID {
			return ErrForbidden
		}
		if res.State != ReservationStateReserved {
			return fmt.Errorf("%w: reservation is in state %s", ErrConflict, res.State)
		}
		if acct.ReservedQuota < res.ReservedQuota {
			return fmt.Errorf("%w: account reserved_quota %d is less than reservation %d", ErrReconciliationRequired, acct.ReservedQuota, res.ReservedQuota)
		}

		newAvail, err := ledgerSafeAddQuota(acct.AvailableQuota, res.ReservedQuota)
		if err != nil {
			return err
		}
		newReserved := acct.ReservedQuota - res.ReservedQuota

		// Release all held budget holds for this operation in deterministic period order.
		var holds []BudgetHold
		if err := lockForUpdate(tx).
			Where("operation_id = ? AND state = ?", input.OperationID, BudgetHoldStateHeld).
			Order("budget_period_id ASC").
			Find(&holds).Error; err != nil {
			return fmt.Errorf("%w: load budget holds: %v", ErrMaaSUnavailable, err)
		}
		for _, hold := range holds {
			var period BudgetPeriod
			if err := lockForUpdate(tx).Where("id = ?", hold.BudgetPeriodID).First(&period).Error; err != nil {
				return fmt.Errorf("%w: load budget period: %v", ErrMaaSUnavailable, err)
			}
			if period.ReservedQuota < hold.HeldQuota {
				return fmt.Errorf("%w: budget period %d reserved_quota %d is less than hold %d", ErrReconciliationRequired, period.ID, period.ReservedQuota, hold.HeldQuota)
			}
			if err := tx.Model(&BudgetPeriod{}).
				Where("id = ?", period.ID).
				Updates(map[string]any{
					"reserved_quota": period.ReservedQuota - hold.HeldQuota,
					"version":        period.Version + 1,
					"updated_at":     now,
				}).Error; err != nil {
				return fmt.Errorf("%w: release budget period: %v", ErrMaaSUnavailable, err)
			}
			if err := tx.Model(&BudgetHold{}).
				Where("id = ?", hold.ID).
				Updates(map[string]any{
					"settled_quota": 0,
					"state":         BudgetHoldStateReleased,
					"updated_at":    now,
				}).Error; err != nil {
				return fmt.Errorf("%w: release budget hold: %v", ErrMaaSUnavailable, err)
			}
		}

		entrySeq := acct.NextEntrySeq
		if err := tx.Model(&BillingAccount{}).
			Where("id = ?", acct.ID).
			Updates(map[string]any{
				"available_quota": newAvail,
				"reserved_quota":  newReserved,
				"next_entry_seq":  entrySeq + 1,
				"version":         acct.Version + 1,
				"updated_at":      now,
			}).Error; err != nil {
			return fmt.Errorf("%w: update billing account: %v", ErrMaaSUnavailable, err)
		}

		if err := tx.Model(&FundReservation{}).
			Where("id = ?", res.ID).
			Updates(map[string]any{
				"captured_quota": 0,
				"released_quota": res.ReservedQuota,
				"state":          ReservationStateReleased,
				"version":        res.Version + 1,
				"updated_at":     now,
			}).Error; err != nil {
			return fmt.Errorf("%w: update fund reservation: %v", ErrMaaSUnavailable, err)
		}
		res.CapturedQuota = 0
		res.ReleasedQuota = res.ReservedQuota
		res.State = ReservationStateReleased
		res.Version++
		res.UpdatedAt = now

		opPubID, err := NewPublicID(ledgerPrefixBillingOp)
		if err != nil {
			return fmt.Errorf("%w: generate billing operation id: %v", ErrMaaSUnavailable, err)
		}
		op := BillingOperation{
			PublicID:       opPubID,
			BusinessKey:    businessKey,
			OrganizationID: acct.OrganizationID,
			AccountID:      acct.ID,
			OperationID:    input.OperationID,
			Type:           BillingOpTypeRelease,
			IntentHash:     intentHash,
			RequestedQuota: res.ReservedQuota,
			AppliedQuota:   res.ReservedQuota,
			UncoveredQuota: 0,
			Currency:       acct.Currency,
			Metadata:       input.Metadata,
			State:          BillingOpStateApplied,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if err := tx.Create(&op).Error; err != nil {
			return fmt.Errorf("%w: create billing operation: %v", ErrMaaSUnavailable, err)
		}

		entry := LedgerEntry{
			BillingOperationID: op.ID,
			OrganizationID:     acct.OrganizationID,
			AccountID:          acct.ID,
			EntrySeq:           entrySeq,
			AvailableDelta:     res.ReservedQuota,
			ReservedDelta:      -res.ReservedQuota,
			AvailableAfter:     newAvail,
			ReservedAfter:      newReserved,
			BusinessRef:        businessKey,
			CreatedAt:          now,
		}
		if err := tx.Create(&entry).Error; err != nil {
			return fmt.Errorf("%w: create ledger entry: %v", ErrMaaSUnavailable, err)
		}

		resResult = res
		opResult = op
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return &resResult, &opResult, nil
}

// RefundCharge idempotently credits a settled charge refund back to AvailableQuota.
func (s *LedgerService) RefundCharge(ctx context.Context, input RefundChargeInput) (*BillingOperation, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}

	businessKey, err := ledgerValidateBusinessKey(input.BusinessKey)
	if err != nil {
		return nil, err
	}
	if input.OrganizationID <= 0 {
		return nil, fmt.Errorf("%w: organization_id must be positive", ErrInvalidInput)
	}
	if input.AmountQuota <= 0 || input.AmountQuota > int64(common.MaxWalletQuota) {
		return nil, fmt.Errorf("%w: amount_quota must be between 1 and %d", ErrInvalidInput, int64(common.MaxWalletQuota))
	}
	if len(input.Metadata) > ledgerMaxTextBytes {
		return nil, fmt.Errorf("%w: metadata exceeds %d bytes", ErrInvalidInput, ledgerMaxTextBytes)
	}
	chargeRef := strings.TrimSpace(input.ChargeRef)

	intentHash, err := ledgerComputeIntentHash(struct {
		OpType         string `json:"op_type"`
		OrganizationID int64  `json:"organization_id"`
		OperationID    int64  `json:"operation_id"`
		ChargeRef      string `json:"charge_ref"`
		AmountQuota    int64  `json:"amount_quota"`
	}{
		OpType:         BillingOpTypeRefund,
		OrganizationID: input.OrganizationID,
		OperationID:    input.OperationID,
		ChargeRef:      chargeRef,
		AmountQuota:    input.AmountQuota,
	})
	if err != nil {
		return nil, err
	}

	now := s.currentUnix()
	var result BillingOperation
	err = db.Transaction(func(tx *gorm.DB) error {
		existing, found, err := ledgerFindBillingOpByKeyTx(tx, businessKey)
		if err != nil {
			return err
		}
		if found {
			if existing.IntentHash != intentHash {
				return ErrBillingIntentMismatch
			}
			result = *existing
			return nil
		}

		var acct BillingAccount
		if err := lockForUpdate(tx).Where("organization_id = ?", input.OrganizationID).First(&acct).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load billing account: %v", ErrMaaSUnavailable, err)
		}

		newAvail, err := ledgerSafeAddQuota(acct.AvailableQuota, input.AmountQuota)
		if err != nil {
			return err
		}
		if _, err := ledgerSafeAddQuota(newAvail, acct.ReservedQuota); err != nil {
			return err
		}

		entrySeq := acct.NextEntrySeq
		if err := tx.Model(&BillingAccount{}).
			Where("id = ?", acct.ID).
			Updates(map[string]any{
				"available_quota": newAvail,
				"next_entry_seq":  entrySeq + 1,
				"version":         acct.Version + 1,
				"updated_at":      now,
			}).Error; err != nil {
			return fmt.Errorf("%w: update billing account: %v", ErrMaaSUnavailable, err)
		}

		opPubID, err := NewPublicID(ledgerPrefixBillingOp)
		if err != nil {
			return fmt.Errorf("%w: generate billing operation id: %v", ErrMaaSUnavailable, err)
		}
		op := BillingOperation{
			PublicID:       opPubID,
			BusinessKey:    businessKey,
			OrganizationID: acct.OrganizationID,
			AccountID:      acct.ID,
			OperationID:    input.OperationID,
			Type:           BillingOpTypeRefund,
			IntentHash:     intentHash,
			ChargeRef:      chargeRef,
			RequestedQuota: input.AmountQuota,
			AppliedQuota:   input.AmountQuota,
			UncoveredQuota: 0,
			Currency:       acct.Currency,
			Metadata:       input.Metadata,
			State:          BillingOpStateApplied,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if err := tx.Create(&op).Error; err != nil {
			return fmt.Errorf("%w: create billing operation: %v", ErrMaaSUnavailable, err)
		}

		entry := LedgerEntry{
			BillingOperationID: op.ID,
			OrganizationID:     acct.OrganizationID,
			AccountID:          acct.ID,
			EntrySeq:           entrySeq,
			AvailableDelta:     input.AmountQuota,
			ReservedDelta:      0,
			AvailableAfter:     newAvail,
			ReservedAfter:      acct.ReservedQuota,
			BusinessRef:        businessKey,
			CreatedAt:          now,
		}
		if err := tx.Create(&entry).Error; err != nil {
			return fmt.Errorf("%w: create ledger entry: %v", ErrMaaSUnavailable, err)
		}

		result = op
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// ApplyPaymentReversal handles a payment refund, chargeback, or dispute by debiting at most
// AvailableQuota (never producing a negative balance), recording any UncoveredQuota, freezing
// the account when UncoveredQuota > 0 or FreezeAccount is set, and appending a LedgerEntry
// when AppliedQuota > 0.
func (s *LedgerService) ApplyPaymentReversal(ctx context.Context, input PaymentReversalInput) (*BillingOperation, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}

	businessKey, err := ledgerValidateBusinessKey(input.BusinessKey)
	if err != nil {
		return nil, err
	}
	if input.OrganizationID <= 0 {
		return nil, fmt.Errorf("%w: organization_id must be positive", ErrInvalidInput)
	}
	if input.RequestedQuota <= 0 || input.RequestedQuota > int64(common.MaxWalletQuota) {
		return nil, fmt.Errorf("%w: requested_quota must be between 1 and %d", ErrInvalidInput, int64(common.MaxWalletQuota))
	}
	if len(input.Metadata) > ledgerMaxTextBytes || len(input.Payload) > ledgerMaxTextBytes {
		return nil, fmt.Errorf("%w: metadata or payload exceeds %d bytes", ErrInvalidInput, ledgerMaxTextBytes)
	}
	provider, providerEventID, providerOrderID, err := ledgerValidatePaymentInbox(input.Provider, input.ProviderEventID, input.ProviderOrderID)
	if err != nil {
		return nil, err
	}

	opType := strings.TrimSpace(input.Type)
	if opType == "" {
		opType = BillingOpTypeChargeback
	}
	switch opType {
	case BillingOpTypeChargeback, BillingOpTypeRefund, BillingOpTypeAdjustment:
	default:
		return nil, fmt.Errorf("%w: invalid payment reversal type %q", ErrInvalidInput, opType)
	}

	freezeReason := strings.TrimSpace(input.FreezeReason)
	if len(freezeReason) > ledgerMaxFreezeReason {
		return nil, fmt.Errorf("%w: freeze_reason exceeds %d characters", ErrInvalidInput, ledgerMaxFreezeReason)
	}
	chargeRef := strings.TrimSpace(input.ChargeRef)
	sourceAmount := strings.TrimSpace(input.SourceAmount)
	eventType := strings.TrimSpace(input.EventType)
	if eventType == "" && provider != "" {
		eventType = opType
	}

	intentHash, err := ledgerComputeIntentHash(struct {
		OpType          string `json:"op_type"`
		OrganizationID  int64  `json:"organization_id"`
		RequestedQuota  int64  `json:"requested_quota"`
		ChargeRef       string `json:"charge_ref"`
		FreezeAccount   bool   `json:"freeze_account"`
		FreezeReason    string `json:"freeze_reason"`
		Provider        string `json:"provider"`
		ProviderEventID string `json:"provider_event_id"`
		ProviderOrderID string `json:"provider_order_id"`
	}{
		OpType:          opType,
		OrganizationID:  input.OrganizationID,
		RequestedQuota:  input.RequestedQuota,
		ChargeRef:       chargeRef,
		FreezeAccount:   input.FreezeAccount,
		FreezeReason:    freezeReason,
		Provider:        provider,
		ProviderEventID: providerEventID,
		ProviderOrderID: providerOrderID,
	})
	if err != nil {
		return nil, err
	}

	now := s.currentUnix()
	var result BillingOperation
	err = db.Transaction(func(tx *gorm.DB) error {
		existing, found, err := ledgerFindBillingOpByKeyTx(tx, businessKey)
		if err != nil {
			return err
		}
		if found {
			if existing.IntentHash != intentHash {
				return ErrBillingIntentMismatch
			}
			result = *existing
			return nil
		}

		var existingPayEvent *PaymentEvent
		if provider != "" {
			var pe PaymentEvent
			peErr := lockForUpdate(tx).
				Where("provider = ? AND provider_event_id = ?", provider, providerEventID).
				First(&pe).Error
			if peErr != nil && !errors.Is(peErr, gorm.ErrRecordNotFound) {
				return fmt.Errorf("%w: load payment event: %v", ErrMaaSUnavailable, peErr)
			}
			if peErr == nil {
				if pe.OrganizationID != input.OrganizationID || pe.AmountQuota != input.RequestedQuota {
					return ErrBillingIntentMismatch
				}
				if (pe.State == PaymentEventStateApplied || pe.State == PaymentEventStateReconcile) && pe.BillingOperationID > 0 {
					var linkedOp BillingOperation
					if err := tx.Where("id = ?", pe.BillingOperationID).First(&linkedOp).Error; err != nil {
						return fmt.Errorf("%w: load linked billing operation: %v", ErrMaaSUnavailable, err)
					}
					result = linkedOp
					return nil
				}
				existingPayEvent = &pe
			}
		}

		var acct BillingAccount
		if err := lockForUpdate(tx).Where("organization_id = ?", input.OrganizationID).First(&acct).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load billing account: %v", ErrMaaSUnavailable, err)
		}

		applied := min(acct.AvailableQuota, input.RequestedQuota)
		if applied < 0 {
			applied = 0
		}
		uncovered := input.RequestedQuota - applied
		shouldFreeze := uncovered > 0 || input.FreezeAccount

		opState := BillingOpStateApplied
		payEventState := PaymentEventStateApplied
		if uncovered > 0 {
			opState = BillingOpStateReconcile
			payEventState = PaymentEventStateReconcile
		}

		newAvail := acct.AvailableQuota - applied
		var entrySeq int64
		if applied > 0 || shouldFreeze {
			updates := map[string]any{
				"version":    acct.Version + 1,
				"updated_at": now,
			}
			if applied > 0 {
				entrySeq = acct.NextEntrySeq
				updates["available_quota"] = newAvail
				updates["next_entry_seq"] = entrySeq + 1
			}
			if shouldFreeze {
				reason := freezeReason
				if reason == "" {
					if uncovered > 0 {
						reason = ledgerFreezeReasonUncovered
					} else {
						reason = ledgerFreezeReasonReversal
					}
				}
				updates["status"] = BillingAccountStatusFrozen
				updates["freeze_reason"] = reason
			}
			if err := tx.Model(&BillingAccount{}).
				Where("id = ?", acct.ID).
				Updates(updates).Error; err != nil {
				return fmt.Errorf("%w: update billing account: %v", ErrMaaSUnavailable, err)
			}
		}

		currency := strings.TrimSpace(input.Currency)
		if currency == "" {
			currency = acct.Currency
		}

		opPubID, err := NewPublicID(ledgerPrefixBillingOp)
		if err != nil {
			return fmt.Errorf("%w: generate billing operation id: %v", ErrMaaSUnavailable, err)
		}
		op := BillingOperation{
			PublicID:       opPubID,
			BusinessKey:    businessKey,
			OrganizationID: acct.OrganizationID,
			AccountID:      acct.ID,
			OperationID:    0,
			Type:           opType,
			IntentHash:     intentHash,
			ChargeRef:      chargeRef,
			RequestedQuota: input.RequestedQuota,
			AppliedQuota:   applied,
			UncoveredQuota: uncovered,
			Currency:       currency,
			SourceAmount:   sourceAmount,
			Metadata:       input.Metadata,
			State:          opState,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if err := tx.Create(&op).Error; err != nil {
			return fmt.Errorf("%w: create billing operation: %v", ErrMaaSUnavailable, err)
		}

		if applied > 0 {
			entry := LedgerEntry{
				BillingOperationID: op.ID,
				OrganizationID:     acct.OrganizationID,
				AccountID:          acct.ID,
				EntrySeq:           entrySeq,
				AvailableDelta:     -applied,
				ReservedDelta:      0,
				AvailableAfter:     newAvail,
				ReservedAfter:      acct.ReservedQuota,
				BusinessRef:        businessKey,
				CreatedAt:          now,
			}
			if err := tx.Create(&entry).Error; err != nil {
				return fmt.Errorf("%w: create ledger entry: %v", ErrMaaSUnavailable, err)
			}
		}

		if provider != "" {
			if existingPayEvent != nil {
				if err := tx.Model(&PaymentEvent{}).
					Where("id = ?", existingPayEvent.ID).
					Updates(map[string]any{
						"state":                payEventState,
						"billing_operation_id": op.ID,
						"updated_at":           now,
					}).Error; err != nil {
					return fmt.Errorf("%w: update payment event: %v", ErrMaaSUnavailable, err)
				}
			} else {
				pe := PaymentEvent{
					Provider:           provider,
					ProviderEventID:    providerEventID,
					ProviderOrderID:    providerOrderID,
					OrganizationID:     acct.OrganizationID,
					EventType:          eventType,
					AmountQuota:        input.RequestedQuota,
					Currency:           currency,
					SourceAmount:       sourceAmount,
					Payload:            input.Payload,
					State:              payEventState,
					BillingOperationID: op.ID,
					CreatedAt:          now,
					UpdatedAt:          now,
				}
				if err := tx.Create(&pe).Error; err != nil {
					return fmt.Errorf("%w: create payment event: %v", ErrMaaSUnavailable, err)
				}
			}
		}

		result = op
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// ReconcileAccount compares SUM(available_delta) and SUM(reserved_delta) in maas_ledger_entries
// against BillingAccount.{AvailableQuota,ReservedQuota}. On any drift, it immediately freezes
// the account with FreezeReason = "ledger_drift_detected".
func (s *LedgerService) ReconcileAccount(ctx context.Context, accountID int64) (*ReconciliationResult, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if accountID <= 0 {
		return nil, fmt.Errorf("%w: account_id must be positive", ErrInvalidInput)
	}

	now := s.currentUnix()
	var result ReconciliationResult
	err = db.Transaction(func(tx *gorm.DB) error {
		var acct BillingAccount
		if err := lockForUpdate(tx).Where("id = ?", accountID).First(&acct).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load billing account: %v", ErrMaaSUnavailable, err)
		}

		var agg struct {
			ExpectedAvailable int64 `gorm:"column:expected_available"`
			ExpectedReserved  int64 `gorm:"column:expected_reserved"`
			EntryCount        int64 `gorm:"column:entry_count"`
		}
		if err := tx.Table(LedgerEntry{}.TableName()).
			Select("COALESCE(SUM(available_delta), 0) AS expected_available, COALESCE(SUM(reserved_delta), 0) AS expected_reserved, COUNT(*) AS entry_count").
			Where("account_id = ?", acct.ID).
			Scan(&agg).Error; err != nil {
			return fmt.Errorf("%w: aggregate ledger entries: %v", ErrMaaSUnavailable, err)
		}

		availDrift := acct.AvailableQuota - agg.ExpectedAvailable
		resDrift := acct.ReservedQuota - agg.ExpectedReserved
		drifted := availDrift != 0 || resDrift != 0

		frozen := acct.Status == BillingAccountStatusFrozen
		freezeReason := acct.FreezeReason
		if drifted {
			frozen = true
			freezeReason = ledgerFreezeReasonDrift
			if err := tx.Model(&BillingAccount{}).
				Where("id = ?", acct.ID).
				Updates(map[string]any{
					"status":        BillingAccountStatusFrozen,
					"freeze_reason": ledgerFreezeReasonDrift,
					"version":       acct.Version + 1,
					"updated_at":    now,
				}).Error; err != nil {
				return fmt.Errorf("%w: freeze drifted billing account: %v", ErrMaaSUnavailable, err)
			}
		}

		result = ReconciliationResult{
			AccountID:         acct.ID,
			OrganizationID:    acct.OrganizationID,
			ExpectedAvailable: agg.ExpectedAvailable,
			ActualAvailable:   acct.AvailableQuota,
			ExpectedReserved:  agg.ExpectedReserved,
			ActualReserved:    acct.ReservedQuota,
			AvailableDrift:    availDrift,
			ReservedDrift:     resDrift,
			Drifted:           drifted,
			AccountFrozen:     frozen,
			FreezeReason:      freezeReason,
			LedgerEntryCount:  agg.EntryCount,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// RunReconciliationWatchdog reconciles all billing accounts in ascending ID order.
func (s *LedgerService) RunReconciliationWatchdog(ctx context.Context) ([]ReconciliationResult, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}

	var accountIDs []int64
	if err := db.Model(&BillingAccount{}).Order("id ASC").Pluck("id", &accountIDs).Error; err != nil {
		return nil, fmt.Errorf("%w: list billing account ids: %v", ErrMaaSUnavailable, err)
	}

	results := make([]ReconciliationResult, 0, len(accountIDs))
	for _, id := range accountIDs {
		res, err := s.ReconcileAccount(ctx, id)
		if err != nil {
			return nil, err
		}
		results = append(results, *res)
	}
	return results, nil
}

// ListLedgerEntries returns paginated ledger entries for an organization, newest first.
func (s *LedgerService) ListLedgerEntries(ctx context.Context, orgID int64, page PageRequest) ([]LedgerEntry, int64, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, 0, err
	}
	if orgID <= 0 {
		return nil, 0, fmt.Errorf("%w: organization_id must be positive", ErrInvalidInput)
	}

	_, size, offset := NormalizePage(page)
	query := db.Model(&LedgerEntry{}).Where("organization_id = ?", orgID)

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: count ledger entries: %v", ErrMaaSUnavailable, err)
	}

	var entries []LedgerEntry
	if err := db.Where("organization_id = ?", orgID).
		Order("entry_seq DESC, id DESC").
		Limit(size).
		Offset(offset).
		Find(&entries).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: list ledger entries: %v", ErrMaaSUnavailable, err)
	}
	if entries == nil {
		entries = []LedgerEntry{}
	}
	return entries, total, nil
}

// ListBillingOperations returns paginated billing operations for an organization, newest first.
func (s *LedgerService) ListBillingOperations(ctx context.Context, orgID int64, page PageRequest) ([]BillingOperation, int64, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, 0, err
	}
	if orgID <= 0 {
		return nil, 0, fmt.Errorf("%w: organization_id must be positive", ErrInvalidInput)
	}

	_, size, offset := NormalizePage(page)
	query := db.Model(&BillingOperation{}).Where("organization_id = ?", orgID)

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: count billing operations: %v", ErrMaaSUnavailable, err)
	}

	var ops []BillingOperation
	if err := db.Where("organization_id = ?", orgID).
		Order("id DESC").
		Limit(size).
		Offset(offset).
		Find(&ops).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: list billing operations: %v", ErrMaaSUnavailable, err)
	}
	if ops == nil {
		ops = []BillingOperation{}
	}
	return ops, total, nil
}

func (s *LedgerService) loadOrEnsureAccountTx(tx *gorm.DB, orgID int64, now int64) (*BillingAccount, error) {
	var acct BillingAccount
	err := lockForUpdate(tx).Where("organization_id = ?", orgID).First(&acct).Error
	if err == nil {
		return &acct, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("%w: load billing account: %v", ErrMaaSUnavailable, err)
	}
	return s.ensureAccountTx(tx, orgID, now)
}

func ledgerFindBillingOpByKeyTx(tx *gorm.DB, businessKey string) (*BillingOperation, bool, error) {
	var op BillingOperation
	err := lockForUpdate(tx).Where("business_key = ?", businessKey).First(&op).Error
	if err == nil {
		return &op, true, nil
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	return nil, false, fmt.Errorf("%w: load billing operation: %v", ErrMaaSUnavailable, err)
}

func ledgerValidateBusinessKey(key string) (string, error) {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" || len(trimmed) > ledgerMaxBusinessKeyLen {
		return "", fmt.Errorf("%w: business_key must be 1..%d characters", ErrInvalidInput, ledgerMaxBusinessKeyLen)
	}
	return trimmed, nil
}

func ledgerValidatePaymentInbox(provider, eventID, orderID string) (string, string, string, error) {
	p := strings.TrimSpace(provider)
	eid := strings.TrimSpace(eventID)
	oid := strings.TrimSpace(orderID)
	if p == "" && eid == "" && oid == "" {
		return "", "", "", nil
	}
	if p == "" || eid == "" {
		return "", "", "", fmt.Errorf("%w: provider and provider_event_id are both required for payment inbox deduplication", ErrInvalidInput)
	}
	if len(p) > ledgerMaxProviderLen || len(eid) > ledgerMaxBusinessKeyLen || len(oid) > ledgerMaxBusinessKeyLen {
		return "", "", "", fmt.Errorf("%w: payment inbox identifiers exceed max length", ErrInvalidInput)
	}
	return p, eid, oid, nil
}

func ledgerNormalizeBudgetScopes(scopes []BudgetScopeInput) ([]BudgetScopeInput, error) {
	if len(scopes) == 0 {
		return nil, nil
	}
	type scopeKey struct {
		scopeType string
		scopeID   int64
		periodKey string
	}
	seen := make(map[scopeKey]struct{}, len(scopes))
	normalized := make([]BudgetScopeInput, 0, len(scopes))
	for _, sc := range scopes {
		if !IsValidBudgetScope(sc.ScopeType) {
			return nil, fmt.Errorf("%w: invalid budget scope_type %q", ErrInvalidInput, sc.ScopeType)
		}
		if sc.ScopeID <= 0 {
			return nil, fmt.Errorf("%w: budget scope_id must be positive", ErrInvalidInput)
		}
		periodKey := strings.TrimSpace(sc.PeriodKey)
		if periodKey == "" || len(periodKey) > ledgerMaxPeriodKeyLen {
			return nil, fmt.Errorf("%w: budget period_key must be 1..%d characters", ErrInvalidInput, ledgerMaxPeriodKeyLen)
		}
		if sc.LimitQuota < 0 || sc.LimitQuota > int64(common.MaxWalletQuota) {
			return nil, fmt.Errorf("%w: budget limit_quota out of range", ErrInvalidInput)
		}
		if len(sc.ConfigSnapshot) > ledgerMaxTextBytes {
			return nil, fmt.Errorf("%w: budget config_snapshot exceeds %d bytes", ErrInvalidInput, ledgerMaxTextBytes)
		}
		k := scopeKey{scopeType: sc.ScopeType, scopeID: sc.ScopeID, periodKey: periodKey}
		if _, dup := seen[k]; dup {
			return nil, fmt.Errorf("%w: duplicate budget scope (%s, %d, %s)", ErrInvalidInput, sc.ScopeType, sc.ScopeID, periodKey)
		}
		seen[k] = struct{}{}
		normalized = append(normalized, BudgetScopeInput{
			ScopeType:      sc.ScopeType,
			ScopeID:        sc.ScopeID,
			PeriodKey:      periodKey,
			LimitQuota:     sc.LimitQuota,
			ConfigSnapshot: sc.ConfigSnapshot,
		})
	}
	slices.SortFunc(normalized, func(a, b BudgetScopeInput) int {
		if c := cmp.Compare(a.ScopeType, b.ScopeType); c != 0 {
			return c
		}
		if c := cmp.Compare(a.ScopeID, b.ScopeID); c != 0 {
			return c
		}
		return cmp.Compare(a.PeriodKey, b.PeriodKey)
	})
	return normalized, nil
}

func ledgerComputeIntentHash(canonical any) (string, error) {
	raw, err := common.Marshal(canonical)
	if err != nil {
		return "", fmt.Errorf("%w: marshal billing intent: %v", ErrMaaSUnavailable, err)
	}
	return SHA256Hex(string(raw)), nil
}

func ledgerSafeAddInt64(a, b int64) (int64, error) {
	if a < 0 || b < 0 {
		return 0, fmt.Errorf("%w: negative quota operand", ErrInvalidInput)
	}
	if b > math.MaxInt64-a {
		return 0, fmt.Errorf("%w: quota int64 overflow", ErrInvalidInput)
	}
	return a + b, nil
}

func ledgerSafeAddQuota(a, b int64) (int64, error) {
	sum, err := ledgerSafeAddInt64(a, b)
	if err != nil {
		return 0, err
	}
	if sum > int64(common.MaxWalletQuota) {
		return 0, fmt.Errorf("%w: quota exceeds max wallet quota %d", ErrInvalidInput, int64(common.MaxWalletQuota))
	}
	return sum, nil
}
