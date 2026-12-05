package maas

import (
	"context"
	"fmt"
	"strconv"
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

func TestRunOutboxTick_AssetTransferDisabledTransitionsDeterministically(t *testing.T) {
	t.Setenv("MAAS_ALLOW_EXTERNAL_ASSET_FETCH", "")

	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	ctx := context.Background()
	now := time.Now().UTC().Unix()

	opPubID, err := NewPublicID(opPublicIDPrefix)
	require.NoError(t, err)
	op := Operation{
		PublicID:       opPubID,
		RootRequestID:  "req_asset_transfer_1",
		RequestID:      "req_asset_transfer_1",
		OrganizationID: 1,
		ProjectID:      2,
		OperationType:  OperationImageGenerate,
		Scenario:       DefaultScenario,
		RequestedModel: "acme/image-gen",
		CatalogModelID: 10,
		PayloadHash:    SHA256Hex("payload-1"),
		ExecutionState: ExecStateSucceeded,
		DeliveryState:  DeliveryStateTransferring,
		FundingState:   FundingStateSettled,
		Version:        1,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	require.NoError(t, db.Create(&op).Error)

	astPubID, err := NewPublicID(PrefixAsset)
	require.NoError(t, err)
	asset := Asset{
		PublicID:        astPubID,
		OrganizationID:  1,
		ProjectID:       2,
		Kind:            AssetKindOutput,
		Source:          AssetSourceUpstreamTransfer,
		StorageBackend:  AssetStorageBackendLocal,
		StorageKey:      "org_1/prj_2/" + astPubID,
		OriginalURL:     "https://cdn.example.com/generated.png",
		MimeType:        "image/png",
		ValidationState: AssetValidationPending,
		DeliveryState:   DeliveryStateTransferring,
		ExpiresAt:       now + 3600,
		Version:         1,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	require.NoError(t, db.Create(&asset).Error)
	require.NoError(t, db.Create(&OperationAsset{
		OperationID: op.ID,
		AssetID:     asset.ID,
		Role:        OperationAssetRoleOutput,
		Position:    0,
		AttemptID:   1,
		CreatedAt:   now,
	}).Error)

	evt := OutboxEvent{
		EventKey:      "maas.asset.transfer:op:test-disabled",
		AggregateType: "asset",
		AggregateID:   asset.ID,
		EventType:     OutboxEventTypeAssetTransfer,
		Destination:   outboxDestinationInternal,
		Payload:       `{"organization_id":1,"project_id":2,"operation_id":` + formatInt64ForTest(op.ID) + `,"asset_id":` + formatInt64ForTest(asset.ID) + `,"asset_public_id":"` + asset.PublicID + `","original_url":"https://cdn.example.com/generated.png"}`,
		State:         OutboxStatePending,
		MaxAttempts:   5,
		NextRunAt:     now - 5,
		LeaseVersion:  1,
		CreatedAt:     now - 5,
		UpdatedAt:     now - 5,
	}
	require.NoError(t, db.Create(&evt).Error)

	// Tick 1: external fetch disabled -> transitions deterministically to transfer_failed and completes outbox event.
	processed, err := RunOutboxTick(ctx, db, 50)
	require.NoError(t, err)
	assert.Equal(t, 1, processed)

	var reloadedEvt OutboxEvent
	require.NoError(t, db.First(&reloadedEvt, evt.ID).Error)
	assert.Equal(t, OutboxStateCompleted, reloadedEvt.State)

	var reloadedAsset Asset
	require.NoError(t, db.First(&reloadedAsset, asset.ID).Error)
	assert.Equal(t, DeliveryStateTransferFailed, reloadedAsset.DeliveryState)

	var reloadedOp Operation
	require.NoError(t, db.First(&reloadedOp, op.ID).Error)
	assert.Equal(t, DeliveryStateTransferFailed, reloadedOp.DeliveryState)

	// Tick 2: no infinite retry loop.
	processed2, err := RunOutboxTick(ctx, db, 50)
	require.NoError(t, err)
	assert.Equal(t, 0, processed2)
}

func TestRunOutboxTick_AssetTransferAlreadyReadyCompletesOperation(t *testing.T) {
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	ctx := context.Background()
	now := time.Now().UTC().Unix()

	opPubID, err := NewPublicID(opPublicIDPrefix)
	require.NoError(t, err)
	op := Operation{
		PublicID:       opPubID,
		RootRequestID:  "req_asset_transfer_ready",
		RequestID:      "req_asset_transfer_ready",
		OrganizationID: 1,
		ProjectID:      2,
		OperationType:  OperationImageGenerate,
		Scenario:       DefaultScenario,
		RequestedModel: "acme/image-gen",
		CatalogModelID: 10,
		PayloadHash:    SHA256Hex("payload-ready"),
		ExecutionState: ExecStateSucceeded,
		DeliveryState:  DeliveryStateTransferring,
		FundingState:   FundingStateSettled,
		Version:        1,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	require.NoError(t, db.Create(&op).Error)

	astPubID, err := NewPublicID(PrefixAsset)
	require.NoError(t, err)
	asset := Asset{
		PublicID:        astPubID,
		OrganizationID:  1,
		ProjectID:       2,
		Kind:            AssetKindOutput,
		Source:          AssetSourceUpstreamTransfer,
		StorageBackend:  AssetStorageBackendLocal,
		StorageKey:      "org_1/prj_2/" + astPubID,
		OriginalURL:     "https://cdn.example.com/already-ready.png",
		MimeType:        "image/png",
		ValidationState: AssetValidationValidated,
		DeliveryState:   DeliveryStateReady,
		ExpiresAt:       now + 3600,
		Version:         1,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	require.NoError(t, db.Create(&asset).Error)
	require.NoError(t, db.Create(&OperationAsset{
		OperationID: op.ID,
		AssetID:     asset.ID,
		Role:        OperationAssetRoleOutput,
		Position:    0,
		AttemptID:   1,
		CreatedAt:   now,
	}).Error)

	evt := OutboxEvent{
		EventKey:      "maas.asset.transfer:op:test-ready",
		AggregateType: "asset",
		AggregateID:   asset.ID,
		EventType:     OutboxEventTypeAssetTransfer,
		Destination:   outboxDestinationInternal,
		Payload:       `{"organization_id":1,"project_id":2,"operation_id":` + formatInt64ForTest(op.ID) + `,"asset_id":` + formatInt64ForTest(asset.ID) + `,"asset_public_id":"` + asset.PublicID + `"}`,
		State:         OutboxStatePending,
		MaxAttempts:   5,
		NextRunAt:     now - 5,
		LeaseVersion:  1,
		CreatedAt:     now - 5,
		UpdatedAt:     now - 5,
	}
	require.NoError(t, db.Create(&evt).Error)

	processed, err := RunOutboxTick(ctx, db, 50)
	require.NoError(t, err)
	assert.Equal(t, 1, processed)

	var reloadedEvt OutboxEvent
	require.NoError(t, db.First(&reloadedEvt, evt.ID).Error)
	assert.Equal(t, OutboxStateCompleted, reloadedEvt.State)

	var reloadedOp Operation
	require.NoError(t, db.First(&reloadedOp, op.ID).Error)
	assert.Equal(t, DeliveryStateReady, reloadedOp.DeliveryState)
}

func formatInt64ForTest(v int64) string {
	return strconv.FormatInt(v, 10)
}

func TestRunOutboxTick_AsyncImageJobExecutionLifecycle(t *testing.T) {
	t.Cleanup(func() { SetDefaultImageJobExecutor(nil) })

	t.Run("success_settles_and_completes_outbox", func(t *testing.T) {
		fx := setupImageJobTestFixture(t, `tier("image", fixed(0.04)) * image_count`, `tier("image", fixed(0.02)) * image_count`, 1_000_000)
		ctx := context.Background()

		var capturedReq ImageJobExecutionRequest
		SetDefaultImageJobExecutor(func(_ context.Context, req ImageJobExecutionRequest) (*ImageJobExecutionResult, error) {
			capturedReq = req
			return &ImageJobExecutionResult{
				ProviderRequestID: "req_upstream_ok",
				HTTPStatus:        200,
				LatencyMs:         320,
				ActualImageCount:  1, // upstream returned 1 of 2 requested -> partial refund
				OutputBase64Count: 1,
			}, nil
		})

		job, err := fx.jobSvc.CreateJob(ctx, CreateJobInput{
			Principal:      fx.principal,
			ModelID:        fx.model.PublicModelID,
			Operation:      OperationImageGenerate,
			IdempotencyKey: "async-exec-ok",
			ImageCount:     2,
			Body:           []byte(`{"prompt":"mountain lake"}`),
		})
		require.NoError(t, err)

		// Initially reserved 40_000 (2 * $0.04 * 500_000).
		acctBefore, err := fx.ledgerSvc.EnsureAccount(ctx, fx.org.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(40_000), acctBefore.ReservedQuota)

		processed, err := RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 1, processed)
		assert.Equal(t, job.OperationID, capturedReq.OperationID)
		assert.Equal(t, "gpt-image-1", capturedReq.UpstreamModel)
		assert.Equal(t, 2, capturedReq.ImageCount)

		var op Operation
		require.NoError(t, fx.db.First(&op, job.OperationID).Error)
		assert.Equal(t, ExecStateSucceeded, op.ExecutionState)
		assert.Equal(t, FundingStateSettled, op.FundingState)
		assert.Equal(t, DeliveryStateReady, op.DeliveryState)

		var evt OutboxEvent
		require.NoError(t, fx.db.Where("event_type = ? AND aggregate_id = ?", OutboxEventTypeImageJobExecute, job.OperationID).First(&evt).Error)
		assert.Equal(t, OutboxStateCompleted, evt.State)

		// Settled for 1 image = 20_000; 20_000 released back to available.
		acctAfter, err := fx.ledgerSvc.EnsureAccount(ctx, fx.org.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(0), acctAfter.ReservedQuota)
		assert.Equal(t, int64(980_000), acctAfter.AvailableQuota)
	})

	t.Run("nil_executor_fails_and_releases_without_stranding_funds", func(t *testing.T) {
		fx := setupImageJobTestFixture(t, `tier("image", fixed(0.04)) * image_count`, `tier("image", fixed(0.02)) * image_count`, 1_000_000)
		ctx := context.Background()
		SetDefaultImageJobExecutor(nil)

		job, err := fx.jobSvc.CreateJob(ctx, CreateJobInput{
			Principal:      fx.principal,
			ModelID:        fx.model.PublicModelID,
			Operation:      OperationImageGenerate,
			IdempotencyKey: "async-exec-nil",
			ImageCount:     1,
		})
		require.NoError(t, err)

		processed, err := RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 1, processed)

		var op Operation
		require.NoError(t, fx.db.First(&op, job.OperationID).Error)
		assert.Equal(t, ExecStateFailed, op.ExecutionState)
		assert.Equal(t, FundingStateReleased, op.FundingState)

		var evt OutboxEvent
		require.NoError(t, fx.db.Where("event_type = ? AND aggregate_id = ?", OutboxEventTypeImageJobExecute, job.OperationID).First(&evt).Error)
		assert.Equal(t, OutboxStateCompleted, evt.State)

		acct, err := fx.ledgerSvc.EnsureAccount(ctx, fx.org.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(0), acct.ReservedQuota)
		assert.Equal(t, int64(1_000_000), acct.AvailableQuota)
	})

	t.Run("retryable_error_backs_off_then_dead_letters_and_releases_funds", func(t *testing.T) {
		fx := setupImageJobTestFixture(t, `tier("image", fixed(0.04)) * image_count`, `tier("image", fixed(0.02)) * image_count`, 1_000_000)
		ctx := context.Background()

		SetDefaultImageJobExecutor(func(_ context.Context, _ ImageJobExecutionRequest) (*ImageJobExecutionResult, error) {
			return nil, fmt.Errorf("%w: upstream 503", ErrMaaSUnavailable)
		})

		job, err := fx.jobSvc.CreateJob(ctx, CreateJobInput{
			Principal:      fx.principal,
			ModelID:        fx.model.PublicModelID,
			Operation:      OperationImageGenerate,
			IdempotencyKey: "async-exec-retry",
			ImageCount:     1,
		})
		require.NoError(t, err)

		// Set MaxAttempts = 2 so attempt 1 retries and attempt 2 dead-letters.
		require.NoError(t, fx.db.Model(&OutboxEvent{}).
			Where("event_type = ? AND aggregate_id = ?", OutboxEventTypeImageJobExecute, job.OperationID).
			Update("max_attempts", 2).Error)

		// Attempt 1: retryable error -> stays pending with backoff, funds still reserved.
		processed, err := RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 0, processed)

		var evt OutboxEvent
		require.NoError(t, fx.db.Where("event_type = ? AND aggregate_id = ?", OutboxEventTypeImageJobExecute, job.OperationID).First(&evt).Error)
		assert.Equal(t, OutboxStatePending, evt.State)
		assert.Equal(t, 1, evt.Attempts)

		var op Operation
		require.NoError(t, fx.db.First(&op, job.OperationID).Error)
		assert.Equal(t, ExecStateDispatching, op.ExecutionState)

		// Make event immediately due for attempt 2 (exhausted -> dead-letter + release funds).
		require.NoError(t, fx.db.Model(&OutboxEvent{}).Where("id = ?", evt.ID).Update("next_run_at", time.Now().Unix()-1).Error)

		processed, err = RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 0, processed)

		require.NoError(t, fx.db.First(&evt, evt.ID).Error)
		assert.Equal(t, OutboxStateDeadLetter, evt.State)
		assert.Equal(t, 2, evt.Attempts)

		require.NoError(t, fx.db.First(&op, job.OperationID).Error)
		assert.Equal(t, ExecStateFailed, op.ExecutionState)
		assert.Equal(t, FundingStateReleased, op.FundingState)

		acct, err := fx.ledgerSvc.EnsureAccount(ctx, fx.org.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(0), acct.ReservedQuota)
		assert.Equal(t, int64(1_000_000), acct.AvailableQuota)
	})

	t.Run("permanent_error_fails_and_releases_immediately", func(t *testing.T) {
		fx := setupImageJobTestFixture(t, `tier("image", fixed(0.04)) * image_count`, `tier("image", fixed(0.02)) * image_count`, 1_000_000)
		ctx := context.Background()

		SetDefaultImageJobExecutor(func(_ context.Context, _ ImageJobExecutionRequest) (*ImageJobExecutionResult, error) {
			return nil, fmt.Errorf("%w: prompt rejected by policy", ErrInvalidInput)
		})

		job, err := fx.jobSvc.CreateJob(ctx, CreateJobInput{
			Principal:      fx.principal,
			ModelID:        fx.model.PublicModelID,
			Operation:      OperationImageGenerate,
			IdempotencyKey: "async-exec-perm-err",
			ImageCount:     1,
		})
		require.NoError(t, err)

		processed, err := RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 1, processed)

		var op Operation
		require.NoError(t, fx.db.First(&op, job.OperationID).Error)
		assert.Equal(t, ExecStateFailed, op.ExecutionState)
		assert.Equal(t, FundingStateReleased, op.FundingState)

		var evt OutboxEvent
		require.NoError(t, fx.db.Where("event_type = ? AND aggregate_id = ?", OutboxEventTypeImageJobExecute, job.OperationID).First(&evt).Error)
		assert.Equal(t, OutboxStateCompleted, evt.State)

		acct, err := fx.ledgerSvc.EnsureAccount(ctx, fx.org.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(0), acct.ReservedQuota)
		assert.Equal(t, int64(1_000_000), acct.AvailableQuota)
	})
}
