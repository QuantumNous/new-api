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
	ledgerMaxEventTypeLen   = 48
	ledgerMaxCurrencyLen    = 12
	ledgerMaxSourceAmount   = 48
	ledgerMaxChargeRefLen   = 128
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

// RecordRejectedPaymentEventInput defines an idempotent audit record for a payment
// gateway webhook that could not be applied to a billing account.
type RecordRejectedPaymentEventInput struct {
	Provider        string `json:"provider"`
	ProviderEventID string `json:"provider_event_id"`
	ProviderOrderID string `json:"provider_order_id,omitempty"`
	OrganizationID  int64  `json:"organization_id,omitempty"`
	EventType       string `json:"event_type,omitempty"`
	AmountQuota     int64  `json:"amount_quota,omitempty"`
	Currency        string `json:"currency,omitempty"`
	SourceAmount    string `json:"source_amount,omitempty"`
	Payload         string `json:"payload,omitempty"`
	State           string `json:"state,omitempty"`
	ErrorMessage    string `json:"error_message"`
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

// ReconciliationResult reports the comparison between a BillingAccount's stored balances,
// the aggregate sum of its append-only LedgerEntry rows, and active FundReservation rows.
type ReconciliationResult struct {
	AccountID           int64  `json:"account_id"`
	OrganizationID      int64  `json:"organization_id"`
	ExpectedAvailable   int64  `json:"expected_available"`
	ActualAvailable     int64  `json:"actual_available"`
	ExpectedReserved    int64  `json:"expected_reserved"`
	ActualReserved      int64  `json:"actual_reserved"`
	ActiveReserved      int64  `json:"active_reserved,omitempty"`
	AvailableDrift      int64  `json:"available_drift"`
	ReservedDrift       int64  `json:"reserved_drift"`
	ActiveReservedDrift int64  `json:"active_reserved_drift,omitempty"`
	Drifted             bool   `json:"drifted"`
	AccountFrozen       bool   `json:"account_frozen"`
	FreezeReason        string `json:"freeze_reason,omitempty"`
	LedgerEntryCount    int64  `json:"ledger_entry_count"`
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
	for attempt := range 2 {
		err = db.Transaction(func(tx *gorm.DB) error {
			acct, txErr := s.ensureAccountTx(tx, orgID, now)
			if txErr != nil {
				return txErr
			}
			result = *acct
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
			// Return immediately so PostgreSQL never executes further statements in an aborted (25P02) transaction.
			// Callers handle unique-constraint races outside the rolled-back transaction.
			return nil, fmt.Errorf("%w: create billing account: %w", ErrMaaSUnavailable, createErr)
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

	rawCurrency := strings.TrimSpace(input.Currency)
	currency := strings.ToUpper(rawCurrency)
	if currency == "" {
		currency = "USD"
	}
	if len(currency) > ledgerMaxCurrencyLen {
		return nil, fmt.Errorf("%w: currency exceeds %d characters", ErrInvalidInput, ledgerMaxCurrencyLen)
	}
	sourceAmount := strings.TrimSpace(input.SourceAmount)
	if len(sourceAmount) > ledgerMaxSourceAmount {
		return nil, fmt.Errorf("%w: source_amount exceeds %d characters", ErrInvalidInput, ledgerMaxSourceAmount)
	}
	chargeRef := strings.TrimSpace(input.ChargeRef)
	if len(chargeRef) > ledgerMaxChargeRefLen {
		return nil, fmt.Errorf("%w: charge_ref exceeds %d characters", ErrInvalidInput, ledgerMaxChargeRefLen)
	}
	eventType := strings.TrimSpace(input.EventType)
	if eventType == "" && provider != "" {
		eventType = BillingOpTypeDeposit
	}
	if len(eventType) > ledgerMaxEventTypeLen {
		return nil, fmt.Errorf("%w: event_type exceeds %d characters", ErrInvalidInput, ledgerMaxEventTypeLen)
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
	for attempt := range 2 {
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
					if pe.OrganizationID != input.OrganizationID || pe.AmountQuota != input.AmountQuota || pe.EventType != eventType {
						return ErrBillingIntentMismatch
					}
					if pe.BillingOperationID > 0 {
						var linkedOp BillingOperation
						if err := tx.Where("id = ?", pe.BillingOperationID).First(&linkedOp).Error; err != nil {
							return fmt.Errorf("%w: load linked billing operation: %v", ErrMaaSUnavailable, err)
						}
						if linkedOp.Type != BillingOpTypeDeposit {
							return ErrBillingIntentMismatch
						}
						if pe.State == PaymentEventStateApplied {
							result = linkedOp
							return nil
						}
					}
					existingPayEvent = &pe
				}
			}

			acct, err := s.loadOrEnsureAccountTx(tx, input.OrganizationID, now)
			if err != nil {
				return err
			}
			acctCurrency := strings.ToUpper(strings.TrimSpace(acct.Currency))
			if acctCurrency == "" {
				acctCurrency = "USD"
			}
			if rawCurrency != "" && currency != acctCurrency {
				return fmt.Errorf("%w: deposit currency %s does not match billing account currency %s", ErrInvalidInput, currency, acctCurrency)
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
				return fmt.Errorf("%w: create billing operation: %w", ErrMaaSUnavailable, err)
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
						return fmt.Errorf("%w: create payment event: %w", ErrMaaSUnavailable, err)
					}
				}
			}

			result = op
			return nil
		})
		if err == nil {
			return &result, nil
		}
		if !isUniqueConstraintError(err) {
			return nil, err
		}

		// Transaction rolled back cleanly; recover concurrent duplicate race outside tx (PG 25P02-safe).
		var existing BillingOperation
		if reloadErr := db.Where("business_key = ?", businessKey).First(&existing).Error; reloadErr == nil {
			if existing.IntentHash != intentHash {
				return nil, ErrBillingIntentMismatch
			}
			return &existing, nil
		} else if !errors.Is(reloadErr, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: reload billing operation: %v", ErrMaaSUnavailable, reloadErr)
		}

		if provider != "" {
			var pe PaymentEvent
			if peErr := db.Where("provider = ? AND provider_event_id = ?", provider, providerEventID).First(&pe).Error; peErr == nil {
				if pe.OrganizationID != input.OrganizationID || pe.AmountQuota != input.AmountQuota || pe.EventType != eventType {
					return nil, ErrBillingIntentMismatch
				}
				if pe.State == PaymentEventStateApplied && pe.BillingOperationID > 0 {
					var linkedOp BillingOperation
					if opErr := db.Where("id = ?", pe.BillingOperationID).First(&linkedOp).Error; opErr != nil {
						return nil, fmt.Errorf("%w: load linked billing operation: %v", ErrMaaSUnavailable, opErr)
					}
					if linkedOp.Type != BillingOpTypeDeposit {
						return nil, ErrBillingIntentMismatch
					}
					return &linkedOp, nil
				}
			} else if !errors.Is(peErr, gorm.ErrRecordNotFound) {
				return nil, fmt.Errorf("%w: reload payment event: %v", ErrMaaSUnavailable, peErr)
			}
		}

		// Neither business_key nor payment_event existed (e.g. concurrent ensureAccountTx race); retry once.
		if attempt == 0 {
			continue
		}
		return nil, err
	}
	return &result, nil
}

// RecordRejectedPaymentEvent idempotently persists a maas_payment_events audit row for a
// rejected or unapplied payment gateway event keyed by (provider, provider_event_id).
// An already applied PaymentEvent is never overwritten.
func (s *LedgerService) RecordRejectedPaymentEvent(ctx context.Context, input RecordRejectedPaymentEventInput) (*PaymentEvent, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}

	provider, providerEventID, providerOrderID, err := ledgerValidatePaymentInbox(input.Provider, input.ProviderEventID, input.ProviderOrderID)
	if err != nil {
		return nil, err
	}
	if provider == "" || providerEventID == "" {
		return nil, fmt.Errorf("%w: provider and provider_event_id are required", ErrInvalidInput)
	}
	if input.OrganizationID < 0 {
		return nil, fmt.Errorf("%w: organization_id must be non-negative", ErrInvalidInput)
	}
	if input.AmountQuota < 0 {
		return nil, fmt.Errorf("%w: amount_quota must be non-negative", ErrInvalidInput)
	}

	state := strings.TrimSpace(input.State)
	if state == "" {
		state = PaymentEventStateFailed
	}
	switch state {
	case PaymentEventStateFailed, PaymentEventStateReconcile:
	default:
		return nil, fmt.Errorf("%w: invalid rejected payment event state %q", ErrInvalidInput, state)
	}

	currency := ledgerTruncateBytes(strings.ToUpper(strings.TrimSpace(input.Currency)), ledgerMaxCurrencyLen)
	if currency == "" {
		currency = "USD"
	}
	sourceAmount := ledgerTruncateBytes(strings.TrimSpace(input.SourceAmount), ledgerMaxSourceAmount)
	eventType := ledgerTruncateBytes(strings.TrimSpace(input.EventType), ledgerMaxEventTypeLen)
	if eventType == "" {
		eventType = BillingOpTypeDeposit
	}
	payload := ledgerTruncateBytes(input.Payload, ledgerMaxTextBytes)
	errMsg := ledgerTruncateBytes(strings.TrimSpace(input.ErrorMessage), ledgerMaxTextBytes)

	now := s.currentUnix()
	var result PaymentEvent
	err = db.Transaction(func(tx *gorm.DB) error {
		var existing PaymentEvent
		peErr := lockForUpdate(tx).
			Where("provider = ? AND provider_event_id = ?", provider, providerEventID).
			First(&existing).Error
		if peErr == nil {
			if existing.State == PaymentEventStateApplied ||
				existing.State == PaymentEventStateFailed ||
				existing.State == PaymentEventStateReconcile {
				result = existing
				return nil
			}
			if updErr := tx.Model(&PaymentEvent{}).
				Where("id = ?", existing.ID).
				Updates(map[string]any{
					"state":         state,
					"error_message": errMsg,
					"updated_at":    now,
				}).Error; updErr != nil {
				return fmt.Errorf("%w: update rejected payment event: %v", ErrMaaSUnavailable, updErr)
			}
			existing.State = state
			existing.ErrorMessage = errMsg
			existing.UpdatedAt = now
			result = existing
			return nil
		}
		if !errors.Is(peErr, gorm.ErrRecordNotFound) {
			return fmt.Errorf("%w: load payment event: %v", ErrMaaSUnavailable, peErr)
		}

		pe := PaymentEvent{
			Provider:           provider,
			ProviderEventID:    providerEventID,
			ProviderOrderID:    providerOrderID,
			OrganizationID:     input.OrganizationID,
			EventType:          eventType,
			AmountQuota:        input.AmountQuota,
			Currency:           currency,
			SourceAmount:       sourceAmount,
			Payload:            payload,
			State:              state,
			BillingOperationID: 0,
			ErrorMessage:       errMsg,
			CreatedAt:          now,
			UpdatedAt:          now,
		}
		if createErr := tx.Create(&pe).Error; createErr != nil {
			return fmt.Errorf("%w: create rejected payment event: %w", ErrMaaSUnavailable, createErr)
		}
		result = pe
		return nil
	})
	if err != nil {
		if isUniqueConstraintError(err) {
			var existing PaymentEvent
			if reloadErr := db.Where("provider = ? AND provider_event_id = ?", provider, providerEventID).First(&existing).Error; reloadErr == nil {
				return &existing, nil
			} else if !errors.Is(reloadErr, gorm.ErrRecordNotFound) {
				return nil, fmt.Errorf("%w: reload payment event: %v", ErrMaaSUnavailable, reloadErr)
			}
		}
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

		// Lock and validate budget periods in canonical (scope_type, scope_id, period_key) order to avoid deadlocks.
		for _, scope := range canonicalScopes {
			switch scope.ScopeType {
			case BudgetScopeOrganization:
				if scope.ScopeID != input.OrganizationID {
					return ErrForbidden
				}
			case BudgetScopeProject:
				var proj Project
				if pErr := tx.Select("id", "organization_id").Where("id = ?", scope.ScopeID).First(&proj).Error; pErr != nil {
					if errors.Is(pErr, gorm.ErrRecordNotFound) {
						return ErrNotFound
					}
					return fmt.Errorf("%w: load project for budget scope: %v", ErrMaaSUnavailable, pErr)
				}
				if proj.OrganizationID != input.OrganizationID {
					return ErrForbidden
				}
			case BudgetScopeProjectKey:
				var key ProjectKey
				if kErr := tx.Select("id", "organization_id").Where("id = ?", scope.ScopeID).First(&key).Error; kErr != nil {
					if errors.Is(kErr, gorm.ErrRecordNotFound) {
						return ErrNotFound
					}
					return fmt.Errorf("%w: load project key for budget scope: %v", ErrMaaSUnavailable, kErr)
				}
				if key.OrganizationID != input.OrganizationID {
					return ErrForbidden
				}
			default:
				return fmt.Errorf("%w: invalid budget scope_type %q", ErrInvalidInput, scope.ScopeType)
			}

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
					return fmt.Errorf("%w: create budget period: %w", ErrMaaSUnavailable, err)
				}
			} else if period.OrganizationID != input.OrganizationID {
				return ErrForbidden
			}

			effectiveLimit := period.LimitQuota
			if scope.LimitQuota > 0 {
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
			periodUpdates := map[string]any{
				"limit_quota":    effectiveLimit,
				"reserved_quota": nextPeriodReserved,
				"version":        period.Version + 1,
				"updated_at":     now,
			}
			if scope.ConfigSnapshot != "" {
				periodUpdates["config_snapshot"] = scope.ConfigSnapshot
			}
			if err := tx.Model(&BudgetPeriod{}).
				Where("id = ?", period.ID).
				Updates(periodUpdates).Error; err != nil {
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
				return fmt.Errorf("%w: create budget hold: %w", ErrMaaSUnavailable, err)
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
			return fmt.Errorf("%w: create fund reservation: %w", ErrMaaSUnavailable, err)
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
			return fmt.Errorf("%w: create billing operation: %w", ErrMaaSUnavailable, err)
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
		if isUniqueConstraintError(err) {
			var existing BillingOperation
			if reloadErr := db.Where("business_key = ?", businessKey).First(&existing).Error; reloadErr == nil {
				if existing.IntentHash != intentHash {
					return nil, nil, ErrBillingIntentMismatch
				}
				var existingRes FundReservation
				if resErr := db.Where("operation_id = ?", existing.OperationID).First(&existingRes).Error; resErr != nil {
					return nil, nil, fmt.Errorf("%w: load existing reservation: %v", ErrMaaSUnavailable, resErr)
				}
				return &existingRes, &existing, nil
			} else if !errors.Is(reloadErr, gorm.ErrRecordNotFound) {
				return nil, nil, fmt.Errorf("%w: reload billing operation: %v", ErrMaaSUnavailable, reloadErr)
			}

			var dupRes FundReservation
			if dupErr := db.Where("operation_id = ?", input.OperationID).First(&dupRes).Error; dupErr == nil {
				return nil, nil, fmt.Errorf("%w: reservation already exists for operation %d", ErrConflict, input.OperationID)
			}
		}
		return nil, nil, err
	}
	return &resResult, &opResult, nil
}

type preparedSettleReservation struct {
	businessKey    string
	confidence     string
	outboxEventKey string
	intentHash     string
}

func ledgerResolveSettlementOutboxKey(businessKey, outboxEventKey string) string {
	if outboxEventKey != "" {
		return outboxEventKey
	}
	candidate := "maas.billing.settled:" + businessKey
	if len(candidate) <= ledgerMaxBusinessKeyLen {
		return candidate
	}
	return "maas.billing.settled:" + SHA256Hex(businessKey)
}

func prepareSettleReservationInput(input SettleReservationInput) (preparedSettleReservation, error) {
	businessKey, err := ledgerValidateBusinessKey(input.BusinessKey)
	if err != nil {
		return preparedSettleReservation{}, err
	}
	if input.OrganizationID <= 0 || input.ProjectID <= 0 || input.OperationID <= 0 {
		return preparedSettleReservation{}, fmt.Errorf("%w: organization_id, project_id, and operation_id must be positive", ErrInvalidInput)
	}
	if input.CaptureQuota < 0 || input.CaptureQuota > int64(common.MaxWalletQuota) {
		return preparedSettleReservation{}, fmt.Errorf("%w: capture_quota out of range", ErrInvalidInput)
	}
	if len(input.UsageSnapshot) > ledgerMaxTextBytes ||
		len(input.PriceSnapshot) > ledgerMaxTextBytes ||
		len(input.Metadata) > ledgerMaxTextBytes ||
		len(input.OutboxPayload) > ledgerMaxTextBytes {
		return preparedSettleReservation{}, fmt.Errorf("%w: snapshot, metadata, or outbox payload exceeds %d bytes", ErrInvalidInput, ledgerMaxTextBytes)
	}

	confidence := strings.TrimSpace(input.Confidence)
	if confidence == "" {
		confidence = ChargeConfidenceConfirmed
	}
	if !IsValidChargeConfidence(confidence) {
		return preparedSettleReservation{}, fmt.Errorf("%w: invalid charge confidence %q", ErrInvalidInput, confidence)
	}

	outboxEventKey := strings.TrimSpace(input.OutboxEventKey)
	if len(outboxEventKey) > ledgerMaxBusinessKeyLen {
		return preparedSettleReservation{}, fmt.Errorf("%w: outbox_event_key exceeds %d characters", ErrInvalidInput, ledgerMaxBusinessKeyLen)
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
		return preparedSettleReservation{}, err
	}

	return preparedSettleReservation{
		businessKey:    businessKey,
		confidence:     confidence,
		outboxEventKey: outboxEventKey,
		intentHash:     intentHash,
	}, nil
}

// settleReservationTx executes reservation settlement inside an existing transaction following
// global lock order: BillingAccount -> FundReservation -> BudgetPeriod (canonical scope order).
// When the reservation already expired (e.g. long-running stream > reservation TTL), it debits
// available_quota up to CaptureQuota and records any shortfall in BillingOperation.UncoveredQuota
// so settlement completes without free inference and with zero ledger drift.
func (s *LedgerService) settleReservationTx(
	tx *gorm.DB,
	input SettleReservationInput,
	prepared preparedSettleReservation,
	now int64,
) (*FundReservation, *BillingOperation, *ChargeRecord, *OutboxEvent, error) {
	existing, found, err := ledgerFindBillingOpByKeyTx(tx, prepared.businessKey)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if found {
		if existing.IntentHash != prepared.intentHash {
			return nil, nil, nil, nil, ErrBillingIntentMismatch
		}
		var existingRes FundReservation
		if err := tx.Where("operation_id = ?", existing.OperationID).First(&existingRes).Error; err != nil {
			return nil, nil, nil, nil, fmt.Errorf("%w: load existing reservation: %v", ErrMaaSUnavailable, err)
		}
		var existingCharge ChargeRecord
		if err := tx.Where("business_key = ?", prepared.businessKey).First(&existingCharge).Error; err != nil {
			return nil, nil, nil, nil, fmt.Errorf("%w: load existing charge record: %v", ErrMaaSUnavailable, err)
		}
		var existingOutbox *OutboxEvent
		if input.EmitOutboxEvent {
			evKey := ledgerResolveSettlementOutboxKey(prepared.businessKey, prepared.outboxEventKey)
			var oe OutboxEvent
			if err := tx.Where("event_key = ?", evKey).First(&oe).Error; err != nil {
				return nil, nil, nil, nil, fmt.Errorf("%w: load existing outbox event: %v", ErrMaaSUnavailable, err)
			}
			existingOutbox = &oe
		}
		return &existingRes, existing, &existingCharge, existingOutbox, nil
	}

	// Global lock order: BillingAccount -> FundReservation -> BudgetPeriod (canonical scope order).
	var acct BillingAccount
	if err := lockForUpdate(tx).Where("organization_id = ?", input.OrganizationID).First(&acct).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, nil, nil, ErrNotFound
		}
		return nil, nil, nil, nil, fmt.Errorf("%w: load billing account: %v", ErrMaaSUnavailable, err)
	}

	var res FundReservation
	if err := lockForUpdate(tx).Where("operation_id = ?", input.OperationID).First(&res).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, nil, nil, ErrNotFound
		}
		return nil, nil, nil, nil, fmt.Errorf("%w: load fund reservation: %v", ErrMaaSUnavailable, err)
	}
	if res.AccountID != acct.ID {
		return nil, nil, nil, nil, ErrForbidden
	}

	var (
		appliedQuota   int64
		uncoveredQuota int64
		releasedQuota  int64
		newAvail       int64
		newReserved    int64
		availDelta     int64
		reservedDelta  int64
		writeLedger    bool
		entrySeq       int64
		billingOpState = BillingOpStateApplied
	)

	switch res.State {
	case ReservationStateReserved:
		if input.CaptureQuota < 0 || input.CaptureQuota > res.ReservedQuota {
			return nil, nil, nil, nil, fmt.Errorf("%w: capture_quota %d exceeds reserved_quota %d", ErrInvalidInput, input.CaptureQuota, res.ReservedQuota)
		}
		if acct.ReservedQuota < res.ReservedQuota {
			return nil, nil, nil, nil, fmt.Errorf("%w: account reserved_quota %d is less than reservation %d", ErrReconciliationRequired, acct.ReservedQuota, res.ReservedQuota)
		}

		appliedQuota = input.CaptureQuota
		releasedQuota = res.ReservedQuota - input.CaptureQuota
		newAvail, err = ledgerSafeAddQuota(acct.AvailableQuota, releasedQuota)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		newReserved = acct.ReservedQuota - res.ReservedQuota
		availDelta = releasedQuota
		reservedDelta = -res.ReservedQuota
		writeLedger = true

		// Settle all held budget holds for this operation in canonical (scope_type, scope_id, period_key) order.
		heldPeriods, err := ledgerLockHeldBudgetPeriodsTx(tx, input.OperationID)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		for _, hp := range heldPeriods {
			hold := hp.hold
			period := hp.period
			if period.ReservedQuota < hold.HeldQuota {
				return nil, nil, nil, nil, fmt.Errorf("%w: budget period %d reserved_quota %d is less than hold %d", ErrReconciliationRequired, period.ID, period.ReservedQuota, hold.HeldQuota)
			}
			nextSpent, err := ledgerSafeAddQuota(period.SpentQuota, appliedQuota)
			if err != nil {
				return nil, nil, nil, nil, err
			}
			if err := tx.Model(&BudgetPeriod{}).
				Where("id = ?", period.ID).
				Updates(map[string]any{
					"reserved_quota": period.ReservedQuota - hold.HeldQuota,
					"spent_quota":    nextSpent,
					"version":        period.Version + 1,
					"updated_at":     now,
				}).Error; err != nil {
				return nil, nil, nil, nil, fmt.Errorf("%w: settle budget period: %v", ErrMaaSUnavailable, err)
			}
			if err := tx.Model(&BudgetHold{}).
				Where("id = ?", hold.ID).
				Updates(map[string]any{
					"settled_quota": appliedQuota,
					"state":         BudgetHoldStateSettled,
					"updated_at":    now,
				}).Error; err != nil {
				return nil, nil, nil, nil, fmt.Errorf("%w: settle budget hold: %v", ErrMaaSUnavailable, err)
			}
		}

		entrySeq = acct.NextEntrySeq
		if err := tx.Model(&BillingAccount{}).
			Where("id = ?", acct.ID).
			Updates(map[string]any{
				"available_quota": newAvail,
				"reserved_quota":  newReserved,
				"next_entry_seq":  entrySeq + 1,
				"version":         acct.Version + 1,
				"updated_at":      now,
			}).Error; err != nil {
			return nil, nil, nil, nil, fmt.Errorf("%w: update billing account: %v", ErrMaaSUnavailable, err)
		}

	case ReservationStateExpired:
		// Reservation expired while the operation was still running; debit available_quota
		// up to CaptureQuota and record any shortfall as uncovered_quota.
		appliedQuota = min(acct.AvailableQuota, input.CaptureQuota)
		if appliedQuota < 0 {
			appliedQuota = 0
		}
		uncoveredQuota = input.CaptureQuota - appliedQuota
		if uncoveredQuota > 0 {
			billingOpState = BillingOpStateReconcile
		}
		releasedQuota = max(res.ReservedQuota-appliedQuota, 0)
		newAvail = acct.AvailableQuota - appliedQuota
		newReserved = acct.ReservedQuota
		availDelta = -appliedQuota
		reservedDelta = 0
		writeLedger = appliedQuota > 0

		if appliedQuota > 0 {
			releasedPeriods, err := ledgerLockBudgetPeriodsByStateTx(tx, input.OperationID, BudgetHoldStateReleased)
			if err != nil {
				return nil, nil, nil, nil, err
			}
			for _, hp := range releasedPeriods {
				hold := hp.hold
				period := hp.period
				nextSpent, err := ledgerSafeAddQuota(period.SpentQuota, appliedQuota)
				if err != nil {
					return nil, nil, nil, nil, err
				}
				if err := tx.Model(&BudgetPeriod{}).
					Where("id = ?", period.ID).
					Updates(map[string]any{
						"spent_quota": nextSpent,
						"version":     period.Version + 1,
						"updated_at":  now,
					}).Error; err != nil {
					return nil, nil, nil, nil, fmt.Errorf("%w: settle expired budget period: %v", ErrMaaSUnavailable, err)
				}
				if err := tx.Model(&BudgetHold{}).
					Where("id = ?", hold.ID).
					Updates(map[string]any{
						"settled_quota": appliedQuota,
						"state":         BudgetHoldStateSettled,
						"updated_at":    now,
					}).Error; err != nil {
					return nil, nil, nil, nil, fmt.Errorf("%w: settle expired budget hold: %v", ErrMaaSUnavailable, err)
				}
			}

			entrySeq = acct.NextEntrySeq
			if err := tx.Model(&BillingAccount{}).
				Where("id = ?", acct.ID).
				Updates(map[string]any{
					"available_quota": newAvail,
					"next_entry_seq":  entrySeq + 1,
					"version":         acct.Version + 1,
					"updated_at":      now,
				}).Error; err != nil {
				return nil, nil, nil, nil, fmt.Errorf("%w: update billing account: %v", ErrMaaSUnavailable, err)
			}
		}

	default:
		return nil, nil, nil, nil, fmt.Errorf("%w: reservation is in state %s", ErrConflict, res.State)
	}

	if err := tx.Model(&FundReservation{}).
		Where("id = ?", res.ID).
		Updates(map[string]any{
			"captured_quota": appliedQuota,
			"released_quota": releasedQuota,
			"state":          ReservationStateSettled,
			"version":        res.Version + 1,
			"updated_at":     now,
		}).Error; err != nil {
		return nil, nil, nil, nil, fmt.Errorf("%w: update fund reservation: %v", ErrMaaSUnavailable, err)
	}
	res.CapturedQuota = appliedQuota
	res.ReleasedQuota = releasedQuota
	res.State = ReservationStateSettled
	res.Version++
	res.UpdatedAt = now

	chargePubID, err := NewPublicID(ledgerPrefixCharge)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("%w: generate charge record id: %v", ErrMaaSUnavailable, err)
	}
	charge := ChargeRecord{
		PublicID:        chargePubID,
		BusinessKey:     prepared.businessKey,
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
		Confidence:      prepared.confidence,
		CorrectionOfID:  0,
		CreatedAt:       now,
	}
	if err := tx.Create(&charge).Error; err != nil {
		return nil, nil, nil, nil, fmt.Errorf("%w: create charge record: %w", ErrMaaSUnavailable, err)
	}

	opPubID, err := NewPublicID(ledgerPrefixBillingOp)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("%w: generate billing operation id: %v", ErrMaaSUnavailable, err)
	}
	op := BillingOperation{
		PublicID:       opPubID,
		BusinessKey:    prepared.businessKey,
		OrganizationID: acct.OrganizationID,
		AccountID:      acct.ID,
		OperationID:    input.OperationID,
		Type:           BillingOpTypeCapture,
		IntentHash:     prepared.intentHash,
		ChargeRef:      charge.PublicID,
		RequestedQuota: input.CaptureQuota,
		AppliedQuota:   appliedQuota,
		UncoveredQuota: uncoveredQuota,
		Currency:       acct.Currency,
		Metadata:       input.Metadata,
		State:          billingOpState,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := tx.Create(&op).Error; err != nil {
		return nil, nil, nil, nil, fmt.Errorf("%w: create billing operation: %w", ErrMaaSUnavailable, err)
	}

	if writeLedger {
		entry := LedgerEntry{
			BillingOperationID: op.ID,
			OrganizationID:     acct.OrganizationID,
			AccountID:          acct.ID,
			EntrySeq:           entrySeq,
			AvailableDelta:     availDelta,
			ReservedDelta:      reservedDelta,
			AvailableAfter:     newAvail,
			ReservedAfter:      newReserved,
			BusinessRef:        prepared.businessKey,
			CreatedAt:          now,
		}
		if err := tx.Create(&entry).Error; err != nil {
			return nil, nil, nil, nil, fmt.Errorf("%w: create ledger entry: %v", ErrMaaSUnavailable, err)
		}
	}

	var outboxResult *OutboxEvent
	if input.EmitOutboxEvent {
		evKey := ledgerResolveSettlementOutboxKey(prepared.businessKey, prepared.outboxEventKey)
		payload := input.OutboxPayload
		if strings.TrimSpace(payload) == "" {
			raw, marshalErr := common.Marshal(struct {
				OrganizationID     int64  `json:"organization_id"`
				OperationID        int64  `json:"operation_id"`
				BillingOperationID int64  `json:"billing_operation_id"`
				ChargeRecordID     int64  `json:"charge_record_id"`
				CapturedQuota      int64  `json:"captured_quota"`
				ReleasedQuota      int64  `json:"released_quota"`
				UncoveredQuota     int64  `json:"uncovered_quota,omitempty"`
				Currency           string `json:"currency"`
			}{
				OrganizationID:     acct.OrganizationID,
				OperationID:        input.OperationID,
				BillingOperationID: op.ID,
				ChargeRecordID:     charge.ID,
				CapturedQuota:      appliedQuota,
				ReleasedQuota:      releasedQuota,
				UncoveredQuota:     uncoveredQuota,
				Currency:           acct.Currency,
			})
			if marshalErr != nil {
				return nil, nil, nil, nil, fmt.Errorf("%w: marshal outbox payload: %v", ErrMaaSUnavailable, marshalErr)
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
			return nil, nil, nil, nil, fmt.Errorf("%w: create outbox event: %w", ErrMaaSUnavailable, err)
		}
		outboxResult = &outbox
	}

	return &res, &op, &charge, outboxResult, nil
}

// SettleReservation atomically captures CaptureQuota (bounded by ReservedQuota), releases any
// remainder back to AvailableQuota, settles associated BudgetHold rows, records an immutable
// ChargeRecord, BillingOperation, LedgerEntry, and optional OutboxEvent in one transaction.
func (s *LedgerService) SettleReservation(ctx context.Context, input SettleReservationInput) (*FundReservation, *BillingOperation, *ChargeRecord, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, nil, nil, err
	}

	prepared, err := prepareSettleReservationInput(input)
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
		res, op, charge, _, txErr := s.settleReservationTx(tx, input, prepared, now)
		if txErr != nil {
			return txErr
		}
		resResult = *res
		opResult = *op
		chargeResult = *charge
		return nil
	})
	if err != nil {
		if isUniqueConstraintError(err) {
			var existing BillingOperation
			if reloadErr := db.Where("business_key = ?", prepared.businessKey).First(&existing).Error; reloadErr == nil {
				if existing.IntentHash != prepared.intentHash {
					return nil, nil, nil, ErrBillingIntentMismatch
				}
				var existingRes FundReservation
				if resErr := db.Where("operation_id = ?", existing.OperationID).First(&existingRes).Error; resErr != nil {
					return nil, nil, nil, fmt.Errorf("%w: load existing reservation: %v", ErrMaaSUnavailable, resErr)
				}
				var existingCharge ChargeRecord
				if chgErr := db.Where("business_key = ?", prepared.businessKey).First(&existingCharge).Error; chgErr != nil {
					return nil, nil, nil, fmt.Errorf("%w: load existing charge record: %v", ErrMaaSUnavailable, chgErr)
				}
				return &existingRes, &existing, &existingCharge, nil
			} else if !errors.Is(reloadErr, gorm.ErrRecordNotFound) {
				return nil, nil, nil, fmt.Errorf("%w: reload billing operation: %v", ErrMaaSUnavailable, reloadErr)
			}
		}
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

	businessKey, intentHash, err := prepareReleaseReservationInput(input)
	if err != nil {
		return nil, nil, err
	}

	now := s.currentUnix()
	var (
		resResult FundReservation
		opResult  BillingOperation
	)
	err = db.Transaction(func(tx *gorm.DB) error {
		res, op, txErr := s.releaseReservationTx(tx, input, businessKey, intentHash, now, false)
		if txErr != nil {
			return txErr
		}
		resResult = *res
		if op != nil {
			opResult = *op
		}
		return nil
	})
	if err != nil {
		if isUniqueConstraintError(err) {
			var existing BillingOperation
			if reloadErr := db.Where("business_key = ?", businessKey).First(&existing).Error; reloadErr == nil {
				if existing.IntentHash != intentHash {
					return nil, nil, ErrBillingIntentMismatch
				}
				var existingRes FundReservation
				if resErr := db.Where("operation_id = ?", existing.OperationID).First(&existingRes).Error; resErr != nil {
					return nil, nil, fmt.Errorf("%w: load existing reservation: %v", ErrMaaSUnavailable, resErr)
				}
				return &existingRes, &existing, nil
			} else if !errors.Is(reloadErr, gorm.ErrRecordNotFound) {
				return nil, nil, fmt.Errorf("%w: reload billing operation: %v", ErrMaaSUnavailable, reloadErr)
			}
		}
		return nil, nil, err
	}
	return &resResult, &opResult, nil
}

// releaseReservationOrExpiredTx releases an active reservation inside an existing transaction
// (following global lock order: BillingAccount -> FundReservation -> BudgetPeriod) and treats
// already-expired or already-released reservations as idempotently released without error.
func (s *LedgerService) releaseReservationOrExpiredTx(tx *gorm.DB, input ReleaseReservationInput) (*FundReservation, error) {
	businessKey, intentHash, err := prepareReleaseReservationInput(input)
	if err != nil {
		return nil, err
	}
	res, _, err := s.releaseReservationTx(tx, input, businessKey, intentHash, s.currentUnix(), true)
	return res, err
}

func prepareReleaseReservationInput(input ReleaseReservationInput) (string, string, error) {
	businessKey, err := ledgerValidateBusinessKey(input.BusinessKey)
	if err != nil {
		return "", "", err
	}
	if input.OrganizationID <= 0 || input.OperationID <= 0 {
		return "", "", fmt.Errorf("%w: organization_id and operation_id must be positive", ErrInvalidInput)
	}
	if len(input.Metadata) > ledgerMaxTextBytes {
		return "", "", fmt.Errorf("%w: metadata exceeds %d bytes", ErrInvalidInput, ledgerMaxTextBytes)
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
		return "", "", err
	}
	return businessKey, intentHash, nil
}

func (s *LedgerService) releaseReservationTx(
	tx *gorm.DB,
	input ReleaseReservationInput,
	businessKey string,
	intentHash string,
	now int64,
	allowAlreadyExpiredOrReleased bool,
) (*FundReservation, *BillingOperation, error) {
	existing, found, err := ledgerFindBillingOpByKeyTx(tx, businessKey)
	if err != nil {
		return nil, nil, err
	}
	if found {
		if existing.IntentHash != intentHash {
			return nil, nil, ErrBillingIntentMismatch
		}
		var existingRes FundReservation
		if err := tx.Where("operation_id = ?", existing.OperationID).First(&existingRes).Error; err != nil {
			return nil, nil, fmt.Errorf("%w: load existing reservation: %v", ErrMaaSUnavailable, err)
		}
		return &existingRes, existing, nil
	}

	// Global lock order: BillingAccount -> FundReservation -> BudgetPeriod (canonical scope order).
	var acct BillingAccount
	if err := lockForUpdate(tx).Where("organization_id = ?", input.OrganizationID).First(&acct).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, fmt.Errorf("%w: load billing account: %v", ErrMaaSUnavailable, err)
	}

	var res FundReservation
	if err := lockForUpdate(tx).Where("operation_id = ?", input.OperationID).First(&res).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, fmt.Errorf("%w: load fund reservation: %v", ErrMaaSUnavailable, err)
	}
	if res.AccountID != acct.ID {
		return nil, nil, ErrForbidden
	}
	switch res.State {
	case ReservationStateReserved:
		// Active reservation; proceed with release below.
	case ReservationStateExpired, ReservationStateReleased:
		if allowAlreadyExpiredOrReleased {
			return &res, nil, nil
		}
		return nil, nil, fmt.Errorf("%w: reservation is in state %s", ErrConflict, res.State)
	default:
		return nil, nil, fmt.Errorf("%w: reservation is in state %s", ErrConflict, res.State)
	}
	if acct.ReservedQuota < res.ReservedQuota {
		return nil, nil, fmt.Errorf("%w: account reserved_quota %d is less than reservation %d", ErrReconciliationRequired, acct.ReservedQuota, res.ReservedQuota)
	}

	newAvail, err := ledgerSafeAddQuota(acct.AvailableQuota, res.ReservedQuota)
	if err != nil {
		return nil, nil, err
	}
	newReserved := acct.ReservedQuota - res.ReservedQuota

	// Release all held budget holds for this operation in canonical (scope_type, scope_id, period_key) order.
	heldPeriods, err := ledgerLockHeldBudgetPeriodsTx(tx, input.OperationID)
	if err != nil {
		return nil, nil, err
	}
	for _, hp := range heldPeriods {
		hold := hp.hold
		period := hp.period
		if period.ReservedQuota < hold.HeldQuota {
			return nil, nil, fmt.Errorf("%w: budget period %d reserved_quota %d is less than hold %d", ErrReconciliationRequired, period.ID, period.ReservedQuota, hold.HeldQuota)
		}
		if err := tx.Model(&BudgetPeriod{}).
			Where("id = ?", period.ID).
			Updates(map[string]any{
				"reserved_quota": period.ReservedQuota - hold.HeldQuota,
				"version":        period.Version + 1,
				"updated_at":     now,
			}).Error; err != nil {
			return nil, nil, fmt.Errorf("%w: release budget period: %v", ErrMaaSUnavailable, err)
		}
		if err := tx.Model(&BudgetHold{}).
			Where("id = ?", hold.ID).
			Updates(map[string]any{
				"settled_quota": 0,
				"state":         BudgetHoldStateReleased,
				"updated_at":    now,
			}).Error; err != nil {
			return nil, nil, fmt.Errorf("%w: release budget hold: %v", ErrMaaSUnavailable, err)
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
		return nil, nil, fmt.Errorf("%w: update billing account: %v", ErrMaaSUnavailable, err)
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
		return nil, nil, fmt.Errorf("%w: update fund reservation: %v", ErrMaaSUnavailable, err)
	}
	res.CapturedQuota = 0
	res.ReleasedQuota = res.ReservedQuota
	res.State = ReservationStateReleased
	res.Version++
	res.UpdatedAt = now

	opPubID, err := NewPublicID(ledgerPrefixBillingOp)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: generate billing operation id: %v", ErrMaaSUnavailable, err)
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
		return nil, nil, fmt.Errorf("%w: create billing operation: %w", ErrMaaSUnavailable, err)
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
		return nil, nil, fmt.Errorf("%w: create ledger entry: %v", ErrMaaSUnavailable, err)
	}

	return &res, &op, nil
}

// ExpireStaleReservations releases expired reserved FundReservation rows (ExpiresAt > 0 && ExpiresAt <= now),
// restoring AvailableQuota and releasing associated BudgetHold rows in strict global lock order.
func (s *LedgerService) ExpireStaleReservations(ctx context.Context, limit int) (int, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return 0, err
	}
	if limit <= 0 {
		limit = 100
	}

	now := s.currentUnix()
	var stale []FundReservation
	if err := db.Where("state = ? AND expires_at > 0 AND expires_at <= ?", ReservationStateReserved, now).
		Order("expires_at ASC, id ASC").
		Limit(limit).
		Find(&stale).Error; err != nil {
		return 0, fmt.Errorf("%w: list expired reservations: %v", ErrMaaSUnavailable, err)
	}

	expiredCount := 0
	var errs []error
	for _, candidate := range stale {
		var acctRef struct {
			OrganizationID int64 `gorm:"column:organization_id"`
		}
		if err := db.Table(BillingAccount{}.TableName()).
			Select("organization_id").
			Where("id = ?", candidate.AccountID).
			Scan(&acctRef).Error; err != nil {
			errs = append(errs, fmt.Errorf("load account %d for expired reservation %d: %w", candidate.AccountID, candidate.OperationID, err))
			continue
		}
		if acctRef.OrganizationID <= 0 {
			errs = append(errs, fmt.Errorf("missing account %d for expired reservation %d: %w", candidate.AccountID, candidate.OperationID, ErrReconciliationRequired))
			continue
		}

		businessKey := fmt.Sprintf("expire:res:%d", candidate.OperationID)
		intentHash, hashErr := ledgerComputeIntentHash(struct {
			OpType         string `json:"op_type"`
			OrganizationID int64  `json:"organization_id"`
			OperationID    int64  `json:"operation_id"`
			Reason         string `json:"reason"`
		}{
			OpType:         BillingOpTypeRelease,
			OrganizationID: acctRef.OrganizationID,
			OperationID:    candidate.OperationID,
			Reason:         "reservation_expired",
		})
		if hashErr != nil {
			errs = append(errs, hashErr)
			continue
		}

		expired := false
		txErr := db.Transaction(func(tx *gorm.DB) error {
			// Global lock order: BillingAccount -> FundReservation -> BudgetPeriod (canonical scope order).
			var acct BillingAccount
			if err := lockForUpdate(tx).Where("organization_id = ?", acctRef.OrganizationID).First(&acct).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrNotFound
				}
				return fmt.Errorf("%w: load billing account: %v", ErrMaaSUnavailable, err)
			}

			var res FundReservation
			if err := lockForUpdate(tx).Where("operation_id = ?", candidate.OperationID).First(&res).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return nil
				}
				return fmt.Errorf("%w: load fund reservation: %v", ErrMaaSUnavailable, err)
			}
			if res.AccountID != acct.ID {
				return ErrForbidden
			}
			if res.State != ReservationStateReserved || res.ExpiresAt <= 0 || res.ExpiresAt > now {
				return nil
			}
			if acct.ReservedQuota < res.ReservedQuota {
				return fmt.Errorf("%w: account reserved_quota %d is less than reservation %d", ErrReconciliationRequired, acct.ReservedQuota, res.ReservedQuota)
			}

			newAvail, err := ledgerSafeAddQuota(acct.AvailableQuota, res.ReservedQuota)
			if err != nil {
				return err
			}
			newReserved := acct.ReservedQuota - res.ReservedQuota

			heldPeriods, err := ledgerLockHeldBudgetPeriodsTx(tx, res.OperationID)
			if err != nil {
				return err
			}
			for _, hp := range heldPeriods {
				hold := hp.hold
				period := hp.period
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
					"state":          ReservationStateExpired,
					"version":        res.Version + 1,
					"updated_at":     now,
				}).Error; err != nil {
				return fmt.Errorf("%w: expire fund reservation: %v", ErrMaaSUnavailable, err)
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
				OperationID:    res.OperationID,
				Type:           BillingOpTypeRelease,
				IntentHash:     intentHash,
				RequestedQuota: res.ReservedQuota,
				AppliedQuota:   res.ReservedQuota,
				UncoveredQuota: 0,
				Currency:       acct.Currency,
				State:          BillingOpStateApplied,
				CreatedAt:      now,
				UpdatedAt:      now,
			}
			if err := tx.Create(&op).Error; err != nil {
				return fmt.Errorf("%w: create billing operation: %w", ErrMaaSUnavailable, err)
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

			expired = true
			return nil
		})
		if txErr != nil {
			errs = append(errs, fmt.Errorf("expire reservation op %d: %w", candidate.OperationID, txErr))
			continue
		}
		if expired {
			expiredCount++
		}
	}

	return expiredCount, errors.Join(errs...)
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
	if len(chargeRef) > ledgerMaxChargeRefLen {
		return nil, fmt.Errorf("%w: charge_ref exceeds %d characters", ErrInvalidInput, ledgerMaxChargeRefLen)
	}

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
			return fmt.Errorf("%w: create billing operation: %w", ErrMaaSUnavailable, err)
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
		if isUniqueConstraintError(err) {
			var existing BillingOperation
			if reloadErr := db.Where("business_key = ?", businessKey).First(&existing).Error; reloadErr == nil {
				if existing.IntentHash != intentHash {
					return nil, ErrBillingIntentMismatch
				}
				return &existing, nil
			} else if !errors.Is(reloadErr, gorm.ErrRecordNotFound) {
				return nil, fmt.Errorf("%w: reload billing operation: %v", ErrMaaSUnavailable, reloadErr)
			}
		}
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
	case BillingOpTypeChargeback, BillingOpTypeAdjustment:
	default:
		return nil, fmt.Errorf("%w: invalid payment reversal type %q", ErrInvalidInput, opType)
	}

	freezeReason := strings.TrimSpace(input.FreezeReason)
	if len(freezeReason) > ledgerMaxFreezeReason {
		return nil, fmt.Errorf("%w: freeze_reason exceeds %d characters", ErrInvalidInput, ledgerMaxFreezeReason)
	}
	currencyInput := strings.TrimSpace(input.Currency)
	if len(currencyInput) > ledgerMaxCurrencyLen {
		return nil, fmt.Errorf("%w: currency exceeds %d characters", ErrInvalidInput, ledgerMaxCurrencyLen)
	}
	chargeRef := strings.TrimSpace(input.ChargeRef)
	if len(chargeRef) > ledgerMaxChargeRefLen {
		return nil, fmt.Errorf("%w: charge_ref exceeds %d characters", ErrInvalidInput, ledgerMaxChargeRefLen)
	}
	sourceAmount := strings.TrimSpace(input.SourceAmount)
	if len(sourceAmount) > ledgerMaxSourceAmount {
		return nil, fmt.Errorf("%w: source_amount exceeds %d characters", ErrInvalidInput, ledgerMaxSourceAmount)
	}
	eventType := strings.TrimSpace(input.EventType)
	if eventType == "" && provider != "" {
		eventType = opType
	}
	if len(eventType) > ledgerMaxEventTypeLen {
		return nil, fmt.Errorf("%w: event_type exceeds %d characters", ErrInvalidInput, ledgerMaxEventTypeLen)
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
				if pe.OrganizationID != input.OrganizationID || pe.AmountQuota != input.RequestedQuota || pe.EventType != eventType {
					return ErrBillingIntentMismatch
				}
				if pe.BillingOperationID > 0 {
					var linkedOp BillingOperation
					if err := tx.Where("id = ?", pe.BillingOperationID).First(&linkedOp).Error; err != nil {
						return fmt.Errorf("%w: load linked billing operation: %v", ErrMaaSUnavailable, err)
					}
					if linkedOp.Type != opType {
						return ErrBillingIntentMismatch
					}
					if pe.State == PaymentEventStateApplied || pe.State == PaymentEventStateReconcile {
						result = linkedOp
						return nil
					}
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
		needsFreezeUpdate := shouldFreeze && (acct.Status != BillingAccountStatusFrozen || acct.FreezeReason != ledgerFreezeReasonDrift)
		if applied > 0 || needsFreezeUpdate {
			updates := map[string]any{
				"version":    acct.Version + 1,
				"updated_at": now,
			}
			if applied > 0 {
				entrySeq = acct.NextEntrySeq
				updates["available_quota"] = newAvail
				updates["next_entry_seq"] = entrySeq + 1
			}
			if needsFreezeUpdate {
				updates["status"] = BillingAccountStatusFrozen
				if acct.FreezeReason != ledgerFreezeReasonDrift {
					reason := freezeReason
					if reason == "" {
						if uncovered > 0 {
							reason = ledgerFreezeReasonUncovered
						} else {
							reason = ledgerFreezeReasonReversal
						}
					}
					updates["freeze_reason"] = reason
				}
			}
			if err := tx.Model(&BillingAccount{}).
				Where("id = ?", acct.ID).
				Updates(updates).Error; err != nil {
				return fmt.Errorf("%w: update billing account: %v", ErrMaaSUnavailable, err)
			}
		}

		currency := currencyInput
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
			return fmt.Errorf("%w: create billing operation: %w", ErrMaaSUnavailable, err)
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
					return fmt.Errorf("%w: create payment event: %w", ErrMaaSUnavailable, err)
				}
			}
		}

		result = op
		return nil
	})
	if err != nil {
		if isUniqueConstraintError(err) {
			var existing BillingOperation
			if reloadErr := db.Where("business_key = ?", businessKey).First(&existing).Error; reloadErr == nil {
				if existing.IntentHash != intentHash {
					return nil, ErrBillingIntentMismatch
				}
				return &existing, nil
			} else if !errors.Is(reloadErr, gorm.ErrRecordNotFound) {
				return nil, fmt.Errorf("%w: reload billing operation: %v", ErrMaaSUnavailable, reloadErr)
			}

			if provider != "" {
				var pe PaymentEvent
				if peErr := db.Where("provider = ? AND provider_event_id = ?", provider, providerEventID).First(&pe).Error; peErr == nil {
					if pe.OrganizationID != input.OrganizationID || pe.AmountQuota != input.RequestedQuota || pe.EventType != eventType {
						return nil, ErrBillingIntentMismatch
					}
					if (pe.State == PaymentEventStateApplied || pe.State == PaymentEventStateReconcile) && pe.BillingOperationID > 0 {
						var linkedOp BillingOperation
						if opErr := db.Where("id = ?", pe.BillingOperationID).First(&linkedOp).Error; opErr != nil {
							return nil, fmt.Errorf("%w: load linked billing operation: %v", ErrMaaSUnavailable, opErr)
						}
						if linkedOp.Type != opType {
							return nil, ErrBillingIntentMismatch
						}
						return &linkedOp, nil
					}
				} else if !errors.Is(peErr, gorm.ErrRecordNotFound) {
					return nil, fmt.Errorf("%w: reload payment event: %v", ErrMaaSUnavailable, peErr)
				}
			}
		}
		return nil, err
	}
	return &result, nil
}

// ReconcileAccount compares SUM(available_delta) and SUM(reserved_delta) in maas_ledger_entries
// and active SUM(reserved_quota) in maas_fund_reservations against BillingAccount.{AvailableQuota,ReservedQuota},
// and checks non-negative balances. On any drift, it immediately freezes the account with
// FreezeReason = "ledger_drift_detected" without redundant rewrites when already frozen for drift.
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

		var resAgg struct {
			ActiveReserved int64 `gorm:"column:active_reserved"`
		}
		if err := tx.Table(FundReservation{}.TableName()).
			Select("COALESCE(SUM(reserved_quota), 0) AS active_reserved").
			Where("account_id = ? AND state = ?", acct.ID, ReservationStateReserved).
			Scan(&resAgg).Error; err != nil {
			return fmt.Errorf("%w: aggregate active fund reservations: %v", ErrMaaSUnavailable, err)
		}

		availDrift := acct.AvailableQuota - agg.ExpectedAvailable
		resDrift := acct.ReservedQuota - agg.ExpectedReserved
		activeResDrift := acct.ReservedQuota - resAgg.ActiveReserved
		negativeBalance := acct.AvailableQuota < 0 || acct.ReservedQuota < 0
		drifted := availDrift != 0 || resDrift != 0 || activeResDrift != 0 || negativeBalance

		frozen := acct.Status == BillingAccountStatusFrozen
		freezeReason := acct.FreezeReason
		if drifted {
			frozen = true
			freezeReason = ledgerFreezeReasonDrift
			if acct.Status != BillingAccountStatusFrozen || acct.FreezeReason != ledgerFreezeReasonDrift {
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
		}

		result = ReconciliationResult{
			AccountID:           acct.ID,
			OrganizationID:      acct.OrganizationID,
			ExpectedAvailable:   agg.ExpectedAvailable,
			ActualAvailable:     acct.AvailableQuota,
			ExpectedReserved:    agg.ExpectedReserved,
			ActualReserved:      acct.ReservedQuota,
			ActiveReserved:      resAgg.ActiveReserved,
			AvailableDrift:      availDrift,
			ReservedDrift:       resDrift,
			ActiveReservedDrift: activeResDrift,
			Drifted:             drifted,
			AccountFrozen:       frozen,
			FreezeReason:        freezeReason,
			LedgerEntryCount:    agg.EntryCount,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// RunReconciliationWatchdog reconciles all billing accounts in ascending ID order.
// If reconciling one account fails, it continues checking remaining accounts and returns
// all collected results alongside the joined error.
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
	var errs []error
	for _, id := range accountIDs {
		res, recErr := s.ReconcileAccount(ctx, id)
		if recErr != nil {
			errs = append(errs, fmt.Errorf("reconcile account %d: %w", id, recErr))
			continue
		}
		results = append(results, *res)
	}
	return results, errors.Join(errs...)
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

type ledgerLockedHoldPeriod struct {
	hold   BudgetHold
	period BudgetPeriod
}

// ledgerLockHeldBudgetPeriodsTx locks all held BudgetHold rows for operationID and acquires
// FOR UPDATE locks on their BudgetPeriod rows in canonical (scope_type, scope_id, period_key)
// order — matching ReserveFunds so concurrent reserve/settle/release/expire never deadlock.
func ledgerLockHeldBudgetPeriodsTx(tx *gorm.DB, operationID int64) ([]ledgerLockedHoldPeriod, error) {
	return ledgerLockBudgetPeriodsByStateTx(tx, operationID, BudgetHoldStateHeld)
}

func ledgerLockBudgetPeriodsByStateTx(tx *gorm.DB, operationID int64, holdState string) ([]ledgerLockedHoldPeriod, error) {
	var holds []BudgetHold
	if err := lockForUpdate(tx).
		Where("operation_id = ? AND state = ?", operationID, holdState).
		Order("budget_period_id ASC").
		Find(&holds).Error; err != nil {
		return nil, fmt.Errorf("%w: load budget holds: %v", ErrMaaSUnavailable, err)
	}
	if len(holds) == 0 {
		return nil, nil
	}

	periodIDs := make([]int64, 0, len(holds))
	holdByPeriodID := make(map[int64]BudgetHold, len(holds))
	for _, h := range holds {
		periodIDs = append(periodIDs, h.BudgetPeriodID)
		holdByPeriodID[h.BudgetPeriodID] = h
	}

	type periodKeyRow struct {
		ID        int64  `gorm:"column:id"`
		ScopeType string `gorm:"column:scope_type"`
		ScopeID   int64  `gorm:"column:scope_id"`
		PeriodKey string `gorm:"column:period_key"`
	}
	var keyRows []periodKeyRow
	if err := tx.Table(BudgetPeriod{}.TableName()).
		Select("id, scope_type, scope_id, period_key").
		Where("id IN ?", periodIDs).
		Scan(&keyRows).Error; err != nil {
		return nil, fmt.Errorf("%w: load budget period keys: %v", ErrMaaSUnavailable, err)
	}
	if len(keyRows) != len(holds) {
		return nil, fmt.Errorf("%w: missing budget period for held operation %d", ErrReconciliationRequired, operationID)
	}
	slices.SortFunc(keyRows, func(a, b periodKeyRow) int {
		if c := cmp.Compare(a.ScopeType, b.ScopeType); c != 0 {
			return c
		}
		if c := cmp.Compare(a.ScopeID, b.ScopeID); c != 0 {
			return c
		}
		return cmp.Compare(a.PeriodKey, b.PeriodKey)
	})

	locked := make([]ledgerLockedHoldPeriod, 0, len(keyRows))
	for _, kr := range keyRows {
		var period BudgetPeriod
		if err := lockForUpdate(tx).Where("id = ?", kr.ID).First(&period).Error; err != nil {
			return nil, fmt.Errorf("%w: load budget period: %v", ErrMaaSUnavailable, err)
		}
		locked = append(locked, ledgerLockedHoldPeriod{
			hold:   holdByPeriodID[kr.ID],
			period: period,
		})
	}
	return locked, nil
}

func ledgerTruncateBytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes]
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
