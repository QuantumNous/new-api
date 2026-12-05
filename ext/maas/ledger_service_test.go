package maas

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func createLedgerTestOrg(t *testing.T, db *gorm.DB, name string, ownerUserID int) Organization {
	t.Helper()
	pubID, err := NewPublicID(PrefixOrganization)
	require.NoError(t, err)
	org := Organization{
		PublicID:    pubID,
		Name:        name,
		OwnerUserID: ownerUserID,
		CreatedAt:   1_750_000_000,
		UpdatedAt:   1_750_000_000,
	}
	require.NoError(t, db.Create(&org).Error)
	return org
}

func newLedgerTestService(t *testing.T) (*gorm.DB, *LedgerService, *time.Time) {
	t.Helper()
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))
	clock := time.Unix(1_750_000_000, 0).UTC()
	svc := NewLedgerService(db, func() time.Time { return clock })
	return db, svc, &clock
}

func TestLedgerEnsureAccountAndLowBalanceThreshold(t *testing.T) {
	db, svc, _ := newLedgerTestService(t)
	ctx := context.Background()

	// Missing organization fails with ErrNotFound.
	_, err := svc.EnsureAccount(ctx, 99999)
	require.ErrorIs(t, err, ErrNotFound)

	org := createLedgerTestOrg(t, db, "Ledger Org", 101)

	acct1, err := svc.EnsureAccount(ctx, org.ID)
	require.NoError(t, err)
	assert.Contains(t, acct1.PublicID, "acct_")
	assert.Equal(t, org.ID, acct1.OrganizationID)
	assert.Equal(t, BillingAccountStatusActive, acct1.Status)
	assert.Equal(t, int64(1), acct1.NextEntrySeq)
	assert.Equal(t, int64(1), acct1.Version)

	// Verify Organization.BillingAccountID was linked.
	var reloadedOrg Organization
	require.NoError(t, db.First(&reloadedOrg, org.ID).Error)
	assert.Equal(t, acct1.ID, reloadedOrg.BillingAccountID)

	// Idempotent EnsureAccount returns the same account.
	acct2, err := svc.EnsureAccount(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, acct1.ID, acct2.ID)
	assert.Equal(t, acct1.PublicID, acct2.PublicID)

	// Summary with threshold=0 has no low-balance warning.
	summary, err := svc.GetAccountSummary(ctx, org.ID)
	require.NoError(t, err)
	assert.False(t, summary.LowBalanceWarning)

	// Update low-balance threshold with optimistic lock.
	updated, err := svc.UpdateLowBalanceThreshold(ctx, org.ID, 500, acct1.Version)
	require.NoError(t, err)
	assert.Equal(t, int64(500), updated.LowBalanceThresholdQuota)
	assert.Equal(t, acct1.Version+1, updated.Version)

	// Stale version fails with ErrVersionConflict.
	_, err = svc.UpdateLowBalanceThreshold(ctx, org.ID, 600, acct1.Version)
	require.ErrorIs(t, err, ErrVersionConflict)

	// Negative threshold fails with ErrInvalidInput.
	_, err = svc.UpdateLowBalanceThreshold(ctx, org.ID, -1, updated.Version)
	require.ErrorIs(t, err, ErrInvalidInput)

	// Available (0) <= Threshold (500) triggers LowBalanceWarning.
	summary, err = svc.GetAccountSummary(ctx, org.ID)
	require.NoError(t, err)
	assert.True(t, summary.LowBalanceWarning)

	// Deposit 501 clears LowBalanceWarning.
	_, err = svc.Deposit(ctx, DepositInput{
		BusinessKey:    "dep:threshold-clear",
		OrganizationID: org.ID,
		AmountQuota:    501,
	})
	require.NoError(t, err)

	summary, err = svc.GetAccountSummary(ctx, org.ID)
	require.NoError(t, err)
	assert.False(t, summary.LowBalanceWarning)
	assert.Equal(t, int64(501), summary.Account.AvailableQuota)
}

func TestLedgerDepositIdempotencyAndPaymentEventDedup(t *testing.T) {
	db, svc, _ := newLedgerTestService(t)
	ctx := context.Background()

	org := createLedgerTestOrg(t, db, "Deposit Org", 102)
	_, err := svc.EnsureAccount(ctx, org.ID)
	require.NoError(t, err)

	// Basic deposit with PaymentEvent inbox fields.
	depInput := DepositInput{
		BusinessKey:     "dep:stripe:evt_001",
		OrganizationID:  org.ID,
		AmountQuota:     1000,
		Currency:        "USD",
		SourceAmount:    "10.00",
		Provider:        "stripe",
		ProviderEventID: "evt_001",
		ProviderOrderID: "pi_001",
		EventType:       "payment_intent.succeeded",
		Payload:         `{"id":"evt_001"}`,
	}
	op1, err := svc.Deposit(ctx, depInput)
	require.NoError(t, err)
	assert.Equal(t, BillingOpTypeDeposit, op1.Type)
	assert.Equal(t, BillingOpStateApplied, op1.State)
	assert.Equal(t, int64(1000), op1.AppliedQuota)

	// Exact retry by BusinessKey returns existing op with 0 duplicate ledger entries.
	opRetry, err := svc.Deposit(ctx, depInput)
	require.NoError(t, err)
	assert.Equal(t, op1.ID, opRetry.ID)

	// Same BusinessKey with different amount returns ErrBillingIntentMismatch (409).
	mismatchInput := depInput
	mismatchInput.AmountQuota = 2000
	_, err = svc.Deposit(ctx, mismatchInput)
	require.ErrorIs(t, err, ErrBillingIntentMismatch)
	assert.Equal(t, 409, HTTPStatus(err))

	// Duplicate webhook with different BusinessKey but same (Provider, ProviderEventID) deduplicates via PaymentEvent.
	webhookDup := depInput
	webhookDup.BusinessKey = "dep:stripe:evt_001:retry_key"
	opWebhookDup, err := svc.Deposit(ctx, webhookDup)
	require.NoError(t, err)
	assert.Equal(t, op1.ID, opWebhookDup.ID)

	// Duplicate webhook with mismatched amount fails with ErrBillingIntentMismatch.
	webhookTamper := depInput
	webhookTamper.BusinessKey = "dep:stripe:evt_001:tamper"
	webhookTamper.AmountQuota = 9999
	_, err = svc.Deposit(ctx, webhookTamper)
	require.ErrorIs(t, err, ErrBillingIntentMismatch)

	// Verify only 1 ledger entry and balance is still 1000.
	entries, total, err := svc.ListLedgerEntries(ctx, org.ID, PageRequest{Page: 1, Size: 10})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, entries, 1)
	assert.Equal(t, int64(1), entries[0].EntrySeq)
	assert.Equal(t, int64(1000), entries[0].AvailableDelta)
	assert.Equal(t, int64(1000), entries[0].AvailableAfter)

	// Overflow guard: deposit that would exceed MaxWalletQuota is rejected.
	_, err = svc.Deposit(ctx, DepositInput{
		BusinessKey:    "dep:overflow",
		OrganizationID: org.ID,
		AmountQuota:    int64(common.MaxWalletQuota),
	})
	require.ErrorIs(t, err, ErrInvalidInput)

	summary, err := svc.GetAccountSummary(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(1000), summary.Account.AvailableQuota)
}

func TestLedgerReserveSettleReleaseAndBudgetHolds(t *testing.T) {
	db, svc, _ := newLedgerTestService(t)
	ctx := context.Background()

	org := createLedgerTestOrg(t, db, "Reserve Org", 103)
	projPubID, err := NewPublicID(PrefixProject)
	require.NoError(t, err)
	proj := Project{
		PublicID:       projPubID,
		OrganizationID: org.ID,
		Name:           "Reserve Project",
		CreatedAt:      1_750_000_000,
		UpdatedAt:      1_750_000_000,
	}
	require.NoError(t, db.Create(&proj).Error)

	acct, err := svc.EnsureAccount(ctx, org.ID)
	require.NoError(t, err)

	_, err = svc.Deposit(ctx, DepositInput{
		BusinessKey:    "dep:init",
		OrganizationID: org.ID,
		AmountQuota:    500,
	})
	require.NoError(t, err)

	// Reserve 100 for op 1001 with two budget scopes (org cap 500, project cap 120).
	// Intentionally pass scopes unsorted to verify canonical ordering in IntentHash.
	reserveInput := ReserveFundsInput{
		BusinessKey:    "res:op:1001",
		OrganizationID: org.ID,
		OperationID:    1001,
		AmountQuota:    100,
		ExpiresAt:      1_750_003_600,
		BudgetScopes: []BudgetScopeInput{
			{ScopeType: BudgetScopeProject, ScopeID: proj.ID, PeriodKey: "2026-12", LimitQuota: 120},
			{ScopeType: BudgetScopeOrganization, ScopeID: org.ID, PeriodKey: "2026-12", LimitQuota: 500},
		},
	}
	res1, resOp1, err := svc.ReserveFunds(ctx, reserveInput)
	require.NoError(t, err)
	assert.Equal(t, ReservationStateReserved, res1.State)
	assert.Equal(t, int64(100), res1.ReservedQuota)
	assert.Equal(t, BillingOpTypeReserve, resOp1.Type)

	// Retry ReserveFunds with reversed BudgetScopes order is idempotent.
	reserveRetry := reserveInput
	reserveRetry.BudgetScopes = []BudgetScopeInput{
		reserveInput.BudgetScopes[1],
		reserveInput.BudgetScopes[0],
	}
	res1Retry, resOp1Retry, err := svc.ReserveFunds(ctx, reserveRetry)
	require.NoError(t, err)
	assert.Equal(t, res1.ID, res1Retry.ID)
	assert.Equal(t, resOp1.ID, resOp1Retry.ID)

	// Second reservation exceeding project budget (100 + 30 > 120) returns ErrBudgetExceeded (402).
	_, _, err = svc.ReserveFunds(ctx, ReserveFundsInput{
		BusinessKey:    "res:op:1002:overbudget",
		OrganizationID: org.ID,
		OperationID:    1002,
		AmountQuota:    30,
		BudgetScopes: []BudgetScopeInput{
			{ScopeType: BudgetScopeProject, ScopeID: proj.ID, PeriodKey: "2026-12", LimitQuota: 120},
		},
	})
	require.ErrorIs(t, err, ErrBudgetExceeded)
	assert.Equal(t, 402, HTTPStatus(err))

	// Reservation exceeding available balance returns ErrInsufficientFunds (402).
	_, _, err = svc.ReserveFunds(ctx, ReserveFundsInput{
		BusinessKey:    "res:op:1003:nofunds",
		OrganizationID: org.ID,
		OperationID:    1003,
		AmountQuota:    401,
	})
	require.ErrorIs(t, err, ErrInsufficientFunds)
	assert.Equal(t, 402, HTTPStatus(err))

	// SettleReservation rejects CaptureQuota > ReservedQuota (customer cap enforcement).
	_, _, _, err = svc.SettleReservation(ctx, SettleReservationInput{
		BusinessKey:    "settle:op:1001:overcap",
		OrganizationID: org.ID,
		ProjectID:      proj.ID,
		OperationID:    1001,
		CaptureQuota:   101,
	})
	require.ErrorIs(t, err, ErrInvalidInput)

	// Partial settle: capture 60, release 40, emit outbox event.
	settleInput := SettleReservationInput{
		BusinessKey:     "settle:op:1001",
		OrganizationID:  org.ID,
		ProjectID:       proj.ID,
		OperationID:     1001,
		AttemptID:       1,
		PriceRevisionID: 7,
		CaptureQuota:    60,
		UsageSnapshot:   `{"tokens":1200}`,
		PriceSnapshot:   `{"rate":"0.05"}`,
		EmitOutboxEvent: true,
	}
	settledRes, settleOp, charge, err := svc.SettleReservation(ctx, settleInput)
	require.NoError(t, err)
	assert.Equal(t, ReservationStateSettled, settledRes.State)
	assert.Equal(t, int64(60), settledRes.CapturedQuota)
	assert.Equal(t, int64(40), settledRes.ReleasedQuota)
	assert.Equal(t, BillingOpTypeCapture, settleOp.Type)
	assert.Equal(t, ChargeTypeSale, charge.RecordType)
	assert.Equal(t, int64(60), charge.AmountQuota)
	assert.Equal(t, charge.PublicID, settleOp.ChargeRef)

	// Verify account balance: 500 - 60 = 440 available, 0 reserved.
	summary, err := svc.GetAccountSummary(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(440), summary.Account.AvailableQuota)
	assert.Equal(t, int64(0), summary.Account.ReservedQuota)

	// Verify project budget period moved from reserved=100 to reserved=0, spent=60.
	var projPeriod BudgetPeriod
	require.NoError(t, db.Where("scope_type = ? AND scope_id = ? AND period_key = ?", BudgetScopeProject, proj.ID, "2026-12").First(&projPeriod).Error)
	assert.Equal(t, int64(0), projPeriod.ReservedQuota)
	assert.Equal(t, int64(60), projPeriod.SpentQuota)

	// Verify outbox event was persisted atomically.
	var outbox OutboxEvent
	require.NoError(t, db.Where("event_type = ? AND aggregate_id = ?", "maas.billing.settled", settleOp.ID).First(&outbox).Error)
	assert.Equal(t, OutboxStatePending, outbox.State)

	// Idempotent retry of SettleReservation returns identical records.
	settledRes2, settleOp2, charge2, err := svc.SettleReservation(ctx, settleInput)
	require.NoError(t, err)
	assert.Equal(t, settledRes.ID, settledRes2.ID)
	assert.Equal(t, settleOp.ID, settleOp2.ID)
	assert.Equal(t, charge.ID, charge2.ID)

	// Intent mismatch on SettleReservation returns ErrBillingIntentMismatch.
	badSettle := settleInput
	badSettle.CaptureQuota = 50
	_, _, _, err = svc.SettleReservation(ctx, badSettle)
	require.ErrorIs(t, err, ErrBillingIntentMismatch)

	// Reserve 50 for op 1004, then fully ReleaseReservation.
	_, _, err = svc.ReserveFunds(ctx, ReserveFundsInput{
		BusinessKey:    "res:op:1004",
		OrganizationID: org.ID,
		OperationID:    1004,
		AmountQuota:    50,
		BudgetScopes: []BudgetScopeInput{
			{ScopeType: BudgetScopeProject, ScopeID: proj.ID, PeriodKey: "2026-12", LimitQuota: 120},
		},
	})
	require.NoError(t, err)

	relInput := ReleaseReservationInput{
		BusinessKey:    "rel:op:1004",
		OrganizationID: org.ID,
		OperationID:    1004,
		Reason:         "upstream_timeout",
	}
	relRes, relOp, err := svc.ReleaseReservation(ctx, relInput)
	require.NoError(t, err)
	assert.Equal(t, ReservationStateReleased, relRes.State)
	assert.Equal(t, int64(50), relRes.ReleasedQuota)
	assert.Equal(t, BillingOpTypeRelease, relOp.Type)

	// Idempotent release retry & intent mismatch check.
	relRes2, relOp2, err := svc.ReleaseReservation(ctx, relInput)
	require.NoError(t, err)
	assert.Equal(t, relRes.ID, relRes2.ID)
	assert.Equal(t, relOp.ID, relOp2.ID)

	badRel := relInput
	badRel.Reason = "different_reason"
	_, _, err = svc.ReleaseReservation(ctx, badRel)
	require.ErrorIs(t, err, ErrBillingIntentMismatch)

	// Project budget reserved returns to 0 while spent stays 60.
	require.NoError(t, db.Where("scope_type = ? AND scope_id = ? AND period_key = ?", BudgetScopeProject, proj.ID, "2026-12").First(&projPeriod).Error)
	assert.Equal(t, int64(0), projPeriod.ReservedQuota)
	assert.Equal(t, int64(60), projPeriod.SpentQuota)

	// RefundCharge credits 20 back to available balance.
	refundOp, err := svc.RefundCharge(ctx, RefundChargeInput{
		BusinessKey:    "refund:op:1001",
		OrganizationID: org.ID,
		OperationID:    1001,
		ChargeRef:      charge.PublicID,
		AmountQuota:    20,
	})
	require.NoError(t, err)
	assert.Equal(t, BillingOpTypeRefund, refundOp.Type)
	assert.Equal(t, int64(20), refundOp.AppliedQuota)

	summary, err = svc.GetAccountSummary(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(460), summary.Account.AvailableQuota)
	assert.Equal(t, int64(0), summary.Account.ReservedQuota)

	// Double-entry reconciliation proves SUM(deltas) == account balances.
	rec, err := svc.ReconcileAccount(ctx, acct.ID)
	require.NoError(t, err)
	assert.False(t, rec.Drifted)
	assert.Equal(t, int64(460), rec.ExpectedAvailable)
	assert.Equal(t, int64(0), rec.ExpectedReserved)
}

func TestLedgerPaymentReversalV5SpecScenario(t *testing.T) {
	db, svc, _ := newLedgerTestService(t)
	ctx := context.Background()

	org := createLedgerTestOrg(t, db, "Chargeback Spec Org", 104)
	acct, err := svc.EnsureAccount(ctx, org.ID)
	require.NoError(t, err)

	// Step 1: Deposit 100 -> available=100, reserved=0.
	_, err = svc.Deposit(ctx, DepositInput{
		BusinessKey:    "spec:dep:100",
		OrganizationID: org.ID,
		AmountQuota:    100,
	})
	require.NoError(t, err)

	// Step 2: Reserve 60 & capture 60 -> available=40, reserved=0.
	_, _, err = svc.ReserveFunds(ctx, ReserveFundsInput{
		BusinessKey:    "spec:res:op1",
		OrganizationID: org.ID,
		OperationID:    2001,
		AmountQuota:    60,
	})
	require.NoError(t, err)
	_, _, _, err = svc.SettleReservation(ctx, SettleReservationInput{
		BusinessKey:    "spec:settle:op1",
		OrganizationID: org.ID,
		ProjectID:      1,
		OperationID:    2001,
		CaptureQuota:   60,
	})
	require.NoError(t, err)

	// Step 3: Reserve 30 (in-flight) -> available=10, reserved=30.
	_, _, err = svc.ReserveFunds(ctx, ReserveFundsInput{
		BusinessKey:    "spec:res:op2",
		OrganizationID: org.ID,
		OperationID:    2002,
		AmountQuota:    30,
	})
	require.NoError(t, err)

	summary, err := svc.GetAccountSummary(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(10), summary.Account.AvailableQuota)
	assert.Equal(t, int64(30), summary.Account.ReservedQuota)

	// Step 4: Chargeback 100 -> applied=10, uncovered=90, available=0 (never negative!), account frozen.
	revInput := PaymentReversalInput{
		BusinessKey:     "spec:cb:100",
		OrganizationID:  org.ID,
		Type:            BillingOpTypeChargeback,
		RequestedQuota:  100,
		Provider:        "stripe",
		ProviderEventID: "evt_cb_100",
		ProviderOrderID: "ch_100",
	}
	cbOp, err := svc.ApplyPaymentReversal(ctx, revInput)
	require.NoError(t, err)
	assert.Equal(t, BillingOpTypeChargeback, cbOp.Type)
	assert.Equal(t, int64(100), cbOp.RequestedQuota)
	assert.Equal(t, int64(10), cbOp.AppliedQuota)
	assert.Equal(t, int64(90), cbOp.UncoveredQuota)
	assert.Equal(t, BillingOpStateReconcile, cbOp.State)

	summary, err = svc.GetAccountSummary(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(0), summary.Account.AvailableQuota)
	assert.Equal(t, int64(30), summary.Account.ReservedQuota)
	assert.Equal(t, BillingAccountStatusFrozen, summary.Account.Status)
	assert.Equal(t, ledgerFreezeReasonUncovered, summary.Account.FreezeReason)

	// Frozen account must reject new reservations with ErrAccountFrozen (403).
	_, _, err = svc.ReserveFunds(ctx, ReserveFundsInput{
		BusinessKey:    "spec:res:op3:frozen",
		OrganizationID: org.ID,
		OperationID:    2003,
		AmountQuota:    1,
	})
	require.ErrorIs(t, err, ErrAccountFrozen)
	assert.Equal(t, 403, HTTPStatus(err))

	// Idempotent replay of chargeback produces 0 extra ledger entries.
	cbRetry, err := svc.ApplyPaymentReversal(ctx, revInput)
	require.NoError(t, err)
	assert.Equal(t, cbOp.ID, cbRetry.ID)

	// Second chargeback when available==0 records applied=0, uncovered=50, appends no ledger entry.
	entriesBefore, totalBefore, err := svc.ListLedgerEntries(ctx, org.ID, PageRequest{Page: 1, Size: 20})
	require.NoError(t, err)
	assert.Equal(t, int64(len(entriesBefore)), totalBefore)

	cbZero, err := svc.ApplyPaymentReversal(ctx, PaymentReversalInput{
		BusinessKey:    "spec:cb:50:zero_avail",
		OrganizationID: org.ID,
		Type:           BillingOpTypeChargeback,
		RequestedQuota: 50,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(0), cbZero.AppliedQuota)
	assert.Equal(t, int64(50), cbZero.UncoveredQuota)
	assert.Equal(t, BillingOpStateReconcile, cbZero.State)

	_, totalAfter, err := svc.ListLedgerEntries(ctx, org.ID, PageRequest{Page: 1, Size: 20})
	require.NoError(t, err)
	assert.Equal(t, totalBefore, totalAfter, "applied=0 reversal must not append a ledger entry")

	// Reconciliation confirms zero drift after chargeback.
	rec, err := svc.ReconcileAccount(ctx, acct.ID)
	require.NoError(t, err)
	assert.False(t, rec.Drifted)
	assert.Equal(t, int64(0), rec.ExpectedAvailable)
	assert.Equal(t, int64(30), rec.ExpectedReserved)
}

func TestLedgerReconciliationWatchdogDriftDetection(t *testing.T) {
	db, svc, _ := newLedgerTestService(t)
	ctx := context.Background()

	orgClean := createLedgerTestOrg(t, db, "Clean Org", 105)
	orgDrifted := createLedgerTestOrg(t, db, "Drifted Org", 106)

	acctClean, err := svc.EnsureAccount(ctx, orgClean.ID)
	require.NoError(t, err)
	acctDrifted, err := svc.EnsureAccount(ctx, orgDrifted.ID)
	require.NoError(t, err)

	_, err = svc.Deposit(ctx, DepositInput{
		BusinessKey:    "wd:dep:clean",
		OrganizationID: orgClean.ID,
		AmountQuota:    200,
	})
	require.NoError(t, err)

	_, err = svc.Deposit(ctx, DepositInput{
		BusinessKey:    "wd:dep:drifted",
		OrganizationID: orgDrifted.ID,
		AmountQuota:    300,
	})
	require.NoError(t, err)

	// Simulate out-of-band balance tampering without a corresponding ledger entry.
	require.NoError(t, db.Model(&BillingAccount{}).
		Where("id = ?", acctDrifted.ID).
		Update("available_quota", 1077).Error)

	results, err := svc.RunReconciliationWatchdog(ctx)
	require.NoError(t, err)
	require.Len(t, results, 2)

	assert.Equal(t, acctClean.ID, results[0].AccountID)
	assert.False(t, results[0].Drifted)
	assert.False(t, results[0].AccountFrozen)
	assert.Equal(t, int64(0), results[0].AvailableDrift)
	assert.Equal(t, int64(0), results[0].ReservedDrift)

	assert.Equal(t, acctDrifted.ID, results[1].AccountID)
	assert.True(t, results[1].Drifted)
	assert.True(t, results[1].AccountFrozen)
	assert.Equal(t, int64(300), results[1].ExpectedAvailable)
	assert.Equal(t, int64(1077), results[1].ActualAvailable)
	assert.Equal(t, int64(777), results[1].AvailableDrift)
	assert.Equal(t, int64(0), results[1].ReservedDrift)
	assert.Equal(t, ledgerFreezeReasonDrift, results[1].FreezeReason)

	// Confirm the drifted account was immediately frozen in the database.
	summary, err := svc.GetAccountSummary(ctx, orgDrifted.ID)
	require.NoError(t, err)
	assert.Equal(t, BillingAccountStatusFrozen, summary.Account.Status)
	assert.Equal(t, ledgerFreezeReasonDrift, summary.Account.FreezeReason)

	_, _, err = svc.ReserveFunds(ctx, ReserveFundsInput{
		BusinessKey:    "wd:res:blocked",
		OrganizationID: orgDrifted.ID,
		OperationID:    3001,
		AmountQuota:    10,
	})
	require.ErrorIs(t, err, ErrAccountFrozen)
}

func TestLedgerPaginationListEntriesAndOperations(t *testing.T) {
	db, svc, _ := newLedgerTestService(t)
	ctx := context.Background()

	org1 := createLedgerTestOrg(t, db, "Page Org 1", 107)
	org2 := createLedgerTestOrg(t, db, "Page Org 2", 108)

	for i := range 3 {
		_, err := svc.Deposit(ctx, DepositInput{
			BusinessKey:    "pg:org1:" + string(rune('a'+i)),
			OrganizationID: org1.ID,
			AmountQuota:    int64((i + 1) * 100),
		})
		require.NoError(t, err)
	}
	_, err := svc.Deposit(ctx, DepositInput{
		BusinessKey:    "pg:org2:a",
		OrganizationID: org2.ID,
		AmountQuota:    999,
	})
	require.NoError(t, err)

	entriesPage1, totalEntries, err := svc.ListLedgerEntries(ctx, org1.ID, PageRequest{Page: 1, Size: 2})
	require.NoError(t, err)
	assert.Equal(t, int64(3), totalEntries)
	require.Len(t, entriesPage1, 2)
	assert.Equal(t, int64(3), entriesPage1[0].EntrySeq)
	assert.Equal(t, int64(2), entriesPage1[1].EntrySeq)

	opsPage2, totalOps, err := svc.ListBillingOperations(ctx, org1.ID, PageRequest{Page: 2, Size: 2})
	require.NoError(t, err)
	assert.Equal(t, int64(3), totalOps)
	require.Len(t, opsPage2, 1)
	assert.Equal(t, org1.ID, opsPage2[0].OrganizationID)
}

func TestLedgerDepositCurrencyConsistencyAndRejectedPaymentEvent(t *testing.T) {
	db, svc, _ := newLedgerTestService(t)
	ctx := context.Background()

	org := createLedgerTestOrg(t, db, "Currency Org", 109)
	acct, err := svc.EnsureAccount(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, "USD", acct.Currency)

	// Non-USD deposit against USD account is rejected with ErrInvalidInput.
	_, err = svc.Deposit(ctx, DepositInput{
		BusinessKey:     "dep:eur:1",
		OrganizationID:  org.ID,
		AmountQuota:     500,
		Currency:        "EUR",
		SourceAmount:    "1.00",
		Provider:        "stripe",
		ProviderEventID: "evt_eur_1",
	})
	require.ErrorIs(t, err, ErrInvalidInput)

	summary, err := svc.GetAccountSummary(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(0), summary.Account.AvailableQuota)

	// RecordRejectedPaymentEvent persists an idempotent audit row.
	pe1, err := svc.RecordRejectedPaymentEvent(ctx, RecordRejectedPaymentEventInput{
		Provider:        "stripe",
		ProviderEventID: "evt_eur_1",
		ProviderOrderID: "cs_eur_1",
		OrganizationID:  org.ID,
		EventType:       "checkout.session.completed",
		Currency:        "EUR",
		SourceAmount:    "1000",
		State:           PaymentEventStateFailed,
		ErrorMessage:    "unsupported currency EUR",
	})
	require.NoError(t, err)
	assert.Equal(t, PaymentEventStateFailed, pe1.State)
	assert.Equal(t, "EUR", pe1.Currency)

	// Re-recording the same (provider, provider_event_id) is idempotent.
	pe2, err := svc.RecordRejectedPaymentEvent(ctx, RecordRejectedPaymentEventInput{
		Provider:        "stripe",
		ProviderEventID: "evt_eur_1",
		ProviderOrderID: "cs_eur_1",
		OrganizationID:  org.ID,
		EventType:       "checkout.session.completed",
		Currency:        "EUR",
		SourceAmount:    "1000",
		ErrorMessage:    "duplicate call",
	})
	require.NoError(t, err)
	assert.Equal(t, pe1.ID, pe2.ID)
	assert.Equal(t, PaymentEventStateFailed, pe2.State)

	// Valid lowercase "usd" deposit succeeds and cannot be overwritten by RecordRejectedPaymentEvent.
	_, err = svc.Deposit(ctx, DepositInput{
		BusinessKey:     "dep:usd:ok",
		OrganizationID:  org.ID,
		AmountQuota:     500,
		Currency:        "usd",
		SourceAmount:    "1.00",
		Provider:        "stripe",
		ProviderEventID: "evt_usd_ok",
		ProviderOrderID: "cs_usd_ok",
	})
	require.NoError(t, err)

	peApplied, err := svc.RecordRejectedPaymentEvent(ctx, RecordRejectedPaymentEventInput{
		Provider:        "stripe",
		ProviderEventID: "evt_usd_ok",
		OrganizationID:  org.ID,
		ErrorMessage:    "should not overwrite applied",
	})
	require.NoError(t, err)
	assert.Equal(t, PaymentEventStateApplied, peApplied.State)
}

func TestLedgerSettleExpiredReservationCoversAndRecordsShortfall(t *testing.T) {
	db, svc, clock := newLedgerTestService(t)
	ctx := context.Background()

	org := createLedgerTestOrg(t, db, "Expired Res Org", 110)
	acct, err := svc.EnsureAccount(ctx, org.ID)
	require.NoError(t, err)
	_, err = svc.Deposit(ctx, DepositInput{
		BusinessKey:    "dep:exp:init",
		OrganizationID: org.ID,
		AmountQuota:    1000,
	})
	require.NoError(t, err)

	// Reserve 400 with 60s TTL, then expire it.
	_, _, err = svc.ReserveFunds(ctx, ReserveFundsInput{
		BusinessKey:    "res:exp:op1",
		OrganizationID: org.ID,
		OperationID:    7001,
		AmountQuota:    400,
		ExpiresAt:      clock.Unix() + 60,
	})
	require.NoError(t, err)

	*clock = clock.Add(120 * time.Second)
	expiredCount, err := svc.ExpireStaleReservations(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, 1, expiredCount)

	// 1. Full cover from available_quota when balance is sufficient.
	res1, op1, chg1, err := svc.SettleReservation(ctx, SettleReservationInput{
		BusinessKey:    "settle:exp:op1",
		OrganizationID: org.ID,
		ProjectID:      1,
		OperationID:    7001,
		CaptureQuota:   250,
	})
	require.NoError(t, err)
	assert.Equal(t, ReservationStateSettled, res1.State)
	assert.Equal(t, int64(250), res1.CapturedQuota)
	assert.Equal(t, int64(250), op1.AppliedQuota)
	assert.Equal(t, int64(0), op1.UncoveredQuota)
	assert.Equal(t, BillingOpStateApplied, op1.State)
	assert.Equal(t, int64(250), chg1.AmountQuota)

	// 2. Partial cover when available_quota < CaptureQuota records UncoveredQuota without negative balance.
	_, _, err = svc.ReserveFunds(ctx, ReserveFundsInput{
		BusinessKey:    "res:exp:op2",
		OrganizationID: org.ID,
		OperationID:    7002,
		AmountQuota:    750,
		ExpiresAt:      clock.Unix() + 60,
	})
	require.NoError(t, err)
	*clock = clock.Add(120 * time.Second)
	expiredCount, err = svc.ExpireStaleReservations(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, 1, expiredCount)

	// Drain 700 via another operation so only 50 remains available.
	_, _, err = svc.ReserveFunds(ctx, ReserveFundsInput{
		BusinessKey:    "res:exp:drain",
		OrganizationID: org.ID,
		OperationID:    7003,
		AmountQuota:    700,
		ExpiresAt:      clock.Unix() + 600,
	})
	require.NoError(t, err)
	_, _, _, err = svc.SettleReservation(ctx, SettleReservationInput{
		BusinessKey:    "settle:exp:drain",
		OrganizationID: org.ID,
		ProjectID:      1,
		OperationID:    7003,
		CaptureQuota:   700,
	})
	require.NoError(t, err)

	res2, op2, _, err := svc.SettleReservation(ctx, SettleReservationInput{
		BusinessKey:    "settle:exp:op2",
		OrganizationID: org.ID,
		ProjectID:      1,
		OperationID:    7002,
		CaptureQuota:   300,
	})
	require.NoError(t, err)
	assert.Equal(t, ReservationStateSettled, res2.State)
	assert.Equal(t, int64(50), res2.CapturedQuota)
	assert.Equal(t, int64(300), op2.RequestedQuota)
	assert.Equal(t, int64(50), op2.AppliedQuota)
	assert.Equal(t, int64(250), op2.UncoveredQuota)
	assert.Equal(t, BillingOpStateReconcile, op2.State)

	summary, err := svc.GetAccountSummary(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(0), summary.Account.AvailableQuota)
	assert.Equal(t, int64(0), summary.Account.ReservedQuota)

	recon, err := svc.ReconcileAccount(ctx, acct.ID)
	require.NoError(t, err)
	assert.False(t, recon.Drifted)
}
