package maas

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunOutboxTick(t *testing.T) {
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	ctx := context.Background()
	now := time.Now().Unix()

	settledEvt := OutboxEvent{
		EventKey:      "maas.billing.settled:op-1",
		AggregateType: "billing_operation",
		AggregateID:   101,
		EventType:     "maas.billing.settled",
		Destination:   "internal",
		Payload:       `{"organization_id":1,"captured_quota":100}`,
		State:         OutboxStatePending,
		MaxAttempts:   5,
		NextRunAt:     now - 10,
		LeaseVersion:  1,
		CreatedAt:     now - 10,
		UpdatedAt:     now - 10,
	}
	unknownEvt := OutboxEvent{
		EventKey:      "maas.unknown:op-2",
		AggregateType: "billing_operation",
		AggregateID:   102,
		EventType:     "maas.unknown.event",
		Destination:   "internal",
		Payload:       `{}`,
		State:         OutboxStatePending,
		MaxAttempts:   5,
		NextRunAt:     now - 5,
		LeaseVersion:  1,
		CreatedAt:     now - 5,
		UpdatedAt:     now - 5,
	}
	futureEvt := OutboxEvent{
		EventKey:      "maas.billing.settled:op-future",
		AggregateType: "billing_operation",
		AggregateID:   103,
		EventType:     "maas.billing.settled",
		Destination:   "internal",
		Payload:       `{}`,
		State:         OutboxStatePending,
		MaxAttempts:   5,
		NextRunAt:     now + 3600,
		LeaseVersion:  1,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	require.NoError(t, db.Create(&settledEvt).Error)
	require.NoError(t, db.Create(&unknownEvt).Error)
	require.NoError(t, db.Create(&futureEvt).Error)

	processed, err := RunOutboxTick(ctx, db, 50)
	require.NoError(t, err)
	assert.Equal(t, 1, processed)

	var reloadedSettled OutboxEvent
	require.NoError(t, db.First(&reloadedSettled, settledEvt.ID).Error)
	assert.Equal(t, OutboxStateCompleted, reloadedSettled.State)
	assert.Empty(t, reloadedSettled.LastError)

	var reloadedUnknown OutboxEvent
	require.NoError(t, db.First(&reloadedUnknown, unknownEvt.ID).Error)
	assert.Equal(t, OutboxStatePending, reloadedUnknown.State)
	assert.Equal(t, 1, reloadedUnknown.Attempts)
	assert.Contains(t, reloadedUnknown.LastError, "unsupported outbox event")
	assert.Greater(t, reloadedUnknown.NextRunAt, now)

	var reloadedFuture OutboxEvent
	require.NoError(t, db.First(&reloadedFuture, futureEvt.ID).Error)
	assert.Equal(t, OutboxStatePending, reloadedFuture.State)
	assert.Equal(t, 0, reloadedFuture.Attempts)
}

func TestRunWatchdogTick(t *testing.T) {
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	ctx := context.Background()
	now := time.Now().Unix()
	ledgerSvc := NewLedgerService(db, nil)

	// Org A: deposit + expired reservation.
	orgA := createLedgerTestOrg(t, db, "Watchdog Org A", 201)
	_, err := ledgerSvc.Deposit(ctx, DepositInput{
		BusinessKey:    "wd:dep:a",
		OrganizationID: orgA.ID,
		AmountQuota:    1000,
	})
	require.NoError(t, err)

	res, _, err := ledgerSvc.ReserveFunds(ctx, ReserveFundsInput{
		BusinessKey:    "wd:res:a",
		OrganizationID: orgA.ID,
		OperationID:    9001,
		AmountQuota:    400,
		ExpiresAt:      now - 60,
	})
	require.NoError(t, err)
	require.Equal(t, ReservationStateReserved, res.State)

	// Org B: deposit + artificial balance drift.
	orgB := createLedgerTestOrg(t, db, "Watchdog Org B", 202)
	_, err = ledgerSvc.Deposit(ctx, DepositInput{
		BusinessKey:    "wd:dep:b",
		OrganizationID: orgB.ID,
		AmountQuota:    500,
	})
	require.NoError(t, err)
	require.NoError(t, db.Model(&BillingAccount{}).
		Where("organization_id = ?", orgB.ID).
		Update("available_quota", 999).Error)

	// Stuck payment event (> 5m old) and a fresh payment event (< 5m old).
	stuckPay := PaymentEvent{
		Provider:        "stripe",
		ProviderEventID: "evt_stuck_001",
		ProviderOrderID: "ref_stuck_001",
		OrganizationID:  orgA.ID,
		EventType:       "checkout.session.completed",
		AmountQuota:     500000,
		Currency:        "USD",
		SourceAmount:    "1.00",
		State:           PaymentEventStateReceived,
		CreatedAt:       now - 600,
		UpdatedAt:       now - 600,
	}
	freshPay := PaymentEvent{
		Provider:        "stripe",
		ProviderEventID: "evt_fresh_001",
		ProviderOrderID: "ref_fresh_001",
		OrganizationID:  orgA.ID,
		EventType:       "checkout.session.completed",
		AmountQuota:     500000,
		Currency:        "USD",
		SourceAmount:    "1.00",
		State:           PaymentEventStateReceived,
		CreatedAt:       now - 30,
		UpdatedAt:       now - 30,
	}
	require.NoError(t, db.Create(&stuckPay).Error)
	require.NoError(t, db.Create(&freshPay).Error)

	report, err := RunWatchdogTick(ctx, db, 5*time.Minute, 50)
	require.NoError(t, err)
	require.NotNil(t, report)

	// 1. Expired reservation released and funds restored.
	assert.Equal(t, 1, report.ExpiredReservations)
	var reloadedRes FundReservation
	require.NoError(t, db.First(&reloadedRes, res.ID).Error)
	assert.Equal(t, ReservationStateExpired, reloadedRes.State)

	acctA, err := ledgerSvc.GetAccountSummary(ctx, orgA.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(1000), acctA.Account.AvailableQuota)
	assert.Equal(t, int64(0), acctA.Account.ReservedQuota)
	assert.Equal(t, BillingAccountStatusActive, acctA.Account.Status)

	// 2. Drifted account detected and frozen.
	assert.Equal(t, 2, report.ReconciledAccounts)
	require.Len(t, report.DriftedAccounts, 1)
	assert.Equal(t, orgB.ID, report.DriftedAccounts[0].OrganizationID)
	assert.True(t, report.DriftedAccounts[0].Drifted)
	assert.True(t, report.DriftedAccounts[0].AccountFrozen)

	acctB, err := ledgerSvc.GetAccountSummary(ctx, orgB.ID)
	require.NoError(t, err)
	assert.Equal(t, BillingAccountStatusFrozen, acctB.Account.Status)
	assert.Equal(t, ledgerFreezeReasonDrift, acctB.Account.FreezeReason)

	// 3. Only > 5m stuck payment event reported.
	require.Len(t, report.StuckPaymentEvents, 1)
	assert.Equal(t, stuckPay.ProviderEventID, report.StuckPaymentEvents[0].ProviderEventID)
}

func TestStartBackgroundWorkersProcessesAndExitsOnCancel(t *testing.T) {
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	now := time.Now().Unix()
	evt := OutboxEvent{
		EventKey:      "maas.billing.settled:bg-worker-1",
		AggregateType: "billing_operation",
		AggregateID:   201,
		EventType:     "maas.billing.settled",
		Destination:   "internal",
		Payload:       `{"organization_id":1}`,
		State:         OutboxStatePending,
		MaxAttempts:   5,
		NextRunAt:     now - 1,
		LeaseVersion:  1,
		CreatedAt:     now - 1,
		UpdatedAt:     now - 1,
	}
	require.NoError(t, db.Create(&evt).Error)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	StartBackgroundWorkers(ctx, db, BackgroundWorkerConfig{
		OutboxInterval:            15 * time.Millisecond,
		ReservationExpiryInterval: time.Hour,
		WatchdogInterval:          time.Hour,
		StuckPaymentThreshold:     5 * time.Minute,
		BatchLimit:                10,
	})

	require.Eventually(t, func() bool {
		var reloaded OutboxEvent
		if err := db.First(&reloaded, evt.ID).Error; err != nil {
			return false
		}
		return reloaded.State == OutboxStateCompleted
	}, 2*time.Second, 15*time.Millisecond)

	cancel()
}
