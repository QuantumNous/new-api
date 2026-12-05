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

func TestRunOutboxTick_AsyncAudioJobExecution(t *testing.T) {
	t.Cleanup(func() { SetDefaultAudioJobExecutor(nil) })

	t.Run("success_executes_tts_and_settles_actual_usage", func(t *testing.T) {
		// Sale: $0.00002/char (10 quota/char); Cost: $0.00001/char (5 quota/char).
		fx := setupAudioJobTestFixture(t, OperationAudioSynthesize, `u("characters") * 0.00002`, `u("characters") * 0.00001`, 1_000_000)
		ctx := context.Background()

		var capturedReq AudioJobExecutionRequest
		SetDefaultAudioJobExecutor(func(_ context.Context, req AudioJobExecutionRequest) (*AudioJobExecutionResult, error) {
			capturedReq = req
			return &AudioJobExecutionResult{
				ProviderRequestID: "prov-audio-async-1",
				HTTPStatus:        200,
				LatencyMs:         210,
				ActualCharacters:  600,
				OutputAudioBytes:  48_000,
			}, nil
		})

		admitted, err := fx.jobSvc.AdmitAudioOperation(ctx, AdmitAudioInput{
			Principal:       fx.principal,
			ModelID:         fx.model.PublicModelID,
			Operation:       OperationAudioSynthesize,
			PayloadHash:     SHA256Hex("async-audio-ok"),
			IdempotencyKey:  "async-audio-exec-ok",
			InputCharacters: 1_000,
			Voice:           "alloy",
			Format:          "mp3",
			Body:            []byte(`{"input":"hello world"}`),
			Async:           true,
		})
		require.NoError(t, err)

		// Initially reserved 10,000 quota (1,000 chars * 10 quota/char).
		acctBefore, err := fx.ledgerSvc.EnsureAccount(ctx, fx.org.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(10_000), acctBefore.ReservedQuota)

		processed, err := RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 1, processed)
		assert.Equal(t, admitted.Operation.ID, capturedReq.OperationID)
		assert.Equal(t, admitted.Attempt.ID, capturedReq.AttemptID)
		assert.Equal(t, "gpt-audio-v1", capturedReq.UpstreamModel)
		assert.Equal(t, int64(1_000), capturedReq.InputCharacters)
		assert.Equal(t, "alloy", capturedReq.Voice)
		assert.Equal(t, "mp3", capturedReq.Format)

		var op Operation
		require.NoError(t, fx.db.First(&op, admitted.Operation.ID).Error)
		assert.Equal(t, ExecStateSucceeded, op.ExecutionState)
		assert.Equal(t, FundingStateSettled, op.FundingState)
		assert.Equal(t, DeliveryStateReady, op.DeliveryState)

		var evt OutboxEvent
		require.NoError(t, fx.db.Where("event_type = ? AND aggregate_id = ?", OutboxEventTypeAudioJobExecute, admitted.Operation.ID).First(&evt).Error)
		assert.Equal(t, OutboxStateCompleted, evt.State)

		// Settled for 600 chars = 6,000 quota; 4,000 released back to available.
		acctAfter, err := fx.ledgerSvc.EnsureAccount(ctx, fx.org.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(0), acctAfter.ReservedQuota)
		assert.Equal(t, int64(994_000), acctAfter.AvailableQuota)
	})

	t.Run("nil_executor_fails_and_releases_without_stranding_funds", func(t *testing.T) {
		fx := setupAudioJobTestFixture(t, OperationAudioSynthesize, `u("characters") * 0.00002`, `u("characters") * 0.00001`, 1_000_000)
		ctx := context.Background()
		SetDefaultAudioJobExecutor(nil)

		admitted, err := fx.jobSvc.AdmitAudioOperation(ctx, AdmitAudioInput{
			Principal:       fx.principal,
			ModelID:         fx.model.PublicModelID,
			Operation:       OperationAudioSynthesize,
			PayloadHash:     SHA256Hex("async-audio-nil"),
			IdempotencyKey:  "async-audio-exec-nil",
			InputCharacters: 500,
			Async:           true,
		})
		require.NoError(t, err)

		processed, err := RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 1, processed)

		var op Operation
		require.NoError(t, fx.db.First(&op, admitted.Operation.ID).Error)
		assert.Equal(t, ExecStateFailed, op.ExecutionState)
		assert.Equal(t, FundingStateReleased, op.FundingState)

		var evt OutboxEvent
		require.NoError(t, fx.db.Where("event_type = ? AND aggregate_id = ?", OutboxEventTypeAudioJobExecute, admitted.Operation.ID).First(&evt).Error)
		assert.Equal(t, OutboxStateCompleted, evt.State)

		acct, err := fx.ledgerSvc.EnsureAccount(ctx, fx.org.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(0), acct.ReservedQuota)
		assert.Equal(t, int64(1_000_000), acct.AvailableQuota)
	})

	t.Run("retryable_error_backs_off_then_dead_letters_and_releases_funds", func(t *testing.T) {
		fx := setupAudioJobTestFixture(t, OperationAudioTranscribe, `u("audio_seconds") * 0.0002`, `u("audio_seconds") * 0.0001`, 1_000_000)
		ctx := context.Background()

		SetDefaultAudioJobExecutor(func(_ context.Context, _ AudioJobExecutionRequest) (*AudioJobExecutionResult, error) {
			return nil, fmt.Errorf("%w: upstream 503", ErrMaaSUnavailable)
		})

		admitted, err := fx.jobSvc.AdmitAudioOperation(ctx, AdmitAudioInput{
			Principal:            fx.principal,
			ModelID:              fx.model.PublicModelID,
			Operation:            OperationAudioTranscribe,
			PayloadHash:          SHA256Hex("async-audio-retry"),
			IdempotencyKey:       "async-audio-exec-retry",
			AudioDurationSeconds: 30,
			Async:                true,
		})
		require.NoError(t, err)

		require.NoError(t, fx.db.Model(&OutboxEvent{}).
			Where("event_type = ? AND aggregate_id = ?", OutboxEventTypeAudioJobExecute, admitted.Operation.ID).
			Update("max_attempts", 2).Error)

		// Attempt 1: retryable error -> stays pending with backoff, funds still reserved.
		processed, err := RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 0, processed)

		var evt OutboxEvent
		require.NoError(t, fx.db.Where("event_type = ? AND aggregate_id = ?", OutboxEventTypeAudioJobExecute, admitted.Operation.ID).First(&evt).Error)
		assert.Equal(t, OutboxStatePending, evt.State)
		assert.Equal(t, 1, evt.Attempts)

		var op Operation
		require.NoError(t, fx.db.First(&op, admitted.Operation.ID).Error)
		assert.Equal(t, ExecStateDispatching, op.ExecutionState)

		// Attempt 2: exhausted -> dead-letter + release funds.
		require.NoError(t, fx.db.Model(&OutboxEvent{}).Where("id = ?", evt.ID).Update("next_run_at", time.Now().Unix()-1).Error)

		processed, err = RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 0, processed)

		require.NoError(t, fx.db.First(&evt, evt.ID).Error)
		assert.Equal(t, OutboxStateDeadLetter, evt.State)
		assert.Equal(t, 2, evt.Attempts)

		require.NoError(t, fx.db.First(&op, admitted.Operation.ID).Error)
		assert.Equal(t, ExecStateFailed, op.ExecutionState)
		assert.Equal(t, FundingStateReleased, op.FundingState)

		acct, err := fx.ledgerSvc.EnsureAccount(ctx, fx.org.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(0), acct.ReservedQuota)
		assert.Equal(t, int64(1_000_000), acct.AvailableQuota)
	})

	t.Run("permanent_error_fails_and_releases_immediately", func(t *testing.T) {
		fx := setupAudioJobTestFixture(t, OperationAudioSynthesize, `u("characters") * 0.00002`, `u("characters") * 0.00001`, 1_000_000)
		ctx := context.Background()

		SetDefaultAudioJobExecutor(func(_ context.Context, _ AudioJobExecutionRequest) (*AudioJobExecutionResult, error) {
			return nil, fmt.Errorf("%w: invalid voice parameter", ErrInvalidInput)
		})

		admitted, err := fx.jobSvc.AdmitAudioOperation(ctx, AdmitAudioInput{
			Principal:       fx.principal,
			ModelID:         fx.model.PublicModelID,
			Operation:       OperationAudioSynthesize,
			PayloadHash:     SHA256Hex("async-audio-perm-err"),
			IdempotencyKey:  "async-audio-exec-perm-err",
			InputCharacters: 500,
			Async:           true,
		})
		require.NoError(t, err)

		processed, err := RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 1, processed)

		var op Operation
		require.NoError(t, fx.db.First(&op, admitted.Operation.ID).Error)
		assert.Equal(t, ExecStateFailed, op.ExecutionState)
		assert.Equal(t, FundingStateReleased, op.FundingState)

		var evt OutboxEvent
		require.NoError(t, fx.db.Where("event_type = ? AND aggregate_id = ?", OutboxEventTypeAudioJobExecute, admitted.Operation.ID).First(&evt).Error)
		assert.Equal(t, OutboxStateCompleted, evt.State)

		acct, err := fx.ledgerSvc.EnsureAccount(ctx, fx.org.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(0), acct.ReservedQuota)
		assert.Equal(t, int64(1_000_000), acct.AvailableQuota)
	})
}

const videoGenWorkerSchema = `{
  "modalities": ["text", "video"],
  "operations": [
    {
      "operation": "video.generate",
      "scenario": "default",
      "input_modalities": ["text"],
      "output_modalities": ["video"]
    }
  ]
}`

func setupVideoWorkerTestFixture(t *testing.T, saleExpr, costExpr string, initialQuota int64) imageJobTestFixture {
	t.Helper()
	ctx := context.Background()
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	now := time.Now().UTC()
	clock := func() time.Time { return now }

	catalogSvc := NewCatalogService(db)
	catalogSvc.now = func() int64 { return now.Unix() }
	pricingSvc := NewPricingService(db, clock)
	ledgerSvc := NewLedgerService(db, clock)
	jobSvc := NewJobService(db, clock)

	org := createLedgerTestOrg(t, db, "Video Worker Test Org", 501)
	projPubID, err := NewPublicID(PrefixProject)
	require.NoError(t, err)
	proj := Project{
		PublicID:       projPubID,
		OrganizationID: org.ID,
		Name:           "Video Worker Project",
		Status:         StatusActive,
		Version:        1,
		CreatedAt:      now.Unix(),
		UpdatedAt:      now.Unix(),
	}
	require.NoError(t, db.Create(&proj).Error)

	_, err = ledgerSvc.EnsureAccount(ctx, org.ID)
	require.NoError(t, err)
	if initialQuota > 0 {
		_, err = ledgerSvc.Deposit(ctx, DepositInput{
			BusinessKey:    "dep:vid-worker:init",
			OrganizationID: org.ID,
			AmountQuota:    initialQuota,
			Currency:       "USD",
		})
		require.NoError(t, err)
	}

	prod, err := catalogSvc.CreateProduct(ctx, CreateProductInput{
		ProductKey:   "acme-video",
		Name:         "Acme Video",
		DeveloperKey: "acme",
	})
	require.NoError(t, err)
	mdl, err := catalogSvc.CreateCatalogModel(ctx, CreateCatalogModelInput{
		PublicModelID: "acme/video-v1",
		ProductID:     prod.ID,
		Visibility:    VisibilityPublic,
	})
	require.NoError(t, err)
	rev, err := catalogSvc.CreateRevision(ctx, mdl.PublicID, CreateRevisionInput{
		Revision:         "2026-12",
		CapabilitySchema: videoGenWorkerSchema,
		SchemaVersion:    1,
	})
	require.NoError(t, err)
	rev, err = catalogSvc.UpdateOrValidateRevision(ctx, rev.PublicID, UpdateRevisionInput{
		Validate:        true,
		ExpectedVersion: rev.Version,
	})
	require.NoError(t, err)

	binding, err := catalogSvc.CreateBinding(ctx, rev.PublicID, CreateBindingInput{
		OperationScenarios: []OperationScenario{
			{Operation: OperationVideoGenerate, Scenario: DefaultScenario},
		},
		ChannelID:     88,
		UpstreamModel: "sora-2",
		Protocol:      "openai-video",
	})
	require.NoError(t, err)
	insertTrustedContractVerification(t, db, *binding, *rev, OperationVideoGenerate, DefaultScenario, now.Unix())

	saleRev, err := pricingSvc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:         PriceKindSale,
		TargetType:   PriceTargetModelRevision,
		TargetID:     rev.ID,
		Revision:     "sale-v1",
		Expression:   saleExpr,
		Unit:         PriceUnitTask,
		Currency:     "USD",
		QuotaPerUnit: 500_000,
	})
	require.NoError(t, err)
	costRev, err := pricingSvc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:         PriceKindCost,
		TargetType:   PriceTargetEndpointBinding,
		TargetID:     binding.ID,
		Revision:     "cost-v1",
		Expression:   costExpr,
		Unit:         PriceUnitTask,
		Currency:     "USD",
		QuotaPerUnit: 500_000,
	})
	require.NoError(t, err)

	require.NoError(t, db.Model(&ModelRevision{}).Where("id = ?", rev.ID).Updates(map[string]any{
		"lifecycle":              RevisionLifecyclePublished,
		"sale_price_revision_id": saleRev.ID,
	}).Error)
	require.NoError(t, db.Model(&CatalogModel{}).Where("id = ?", mdl.ID).Update("active_revision_id", rev.ID).Error)
	require.NoError(t, db.Model(&EndpointBinding{}).Where("id = ?", binding.ID).Update("cost_price_revision_id", costRev.ID).Error)
	require.NoError(t, db.Model(&PriceRevision{}).Where("id IN ?", []int64{saleRev.ID, costRev.ID}).Update("status", PriceStatusPublished).Error)

	encodedScenarios, err := MarshalOperationScenarios([]OperationScenario{
		{Operation: OperationVideoGenerate, Scenario: DefaultScenario},
	})
	require.NoError(t, err)
	require.NoError(t, db.Create(&ProjectModelPolicy{
		OrganizationID:     org.ID,
		ProjectID:          proj.ID,
		CatalogModelID:     mdl.ID,
		OperationScenarios: encodedScenarios,
		Status:             PolicyStatusActive,
		Version:            1,
		CreatedAt:          now.Unix(),
		UpdatedAt:          now.Unix(),
	}).Error)

	principal := MaaSPrincipal{
		Kind:           PrincipalKindProjectKey,
		OrganizationID: org.ID,
		ProjectID:      proj.ID,
		ProjectKeyID:   901,
		Scopes: []KeyModelScope{
			{
				ModelID: mdl.PublicID,
				OperationScenarios: []OperationScenario{
					{Operation: OperationVideoGenerate, Scenario: DefaultScenario},
				},
			},
		},
	}

	return imageJobTestFixture{
		db:         db,
		now:        now,
		jobSvc:     jobSvc,
		ledgerSvc:  ledgerSvc,
		catalogSvc: catalogSvc,
		org:        org,
		project:    proj,
		model:      mdl,
		revision:   rev,
		principal:  principal,
	}
}

func TestVideoJobWorkers_SubmitPollSettleUnknownAndCancel(t *testing.T) {
	t.Cleanup(func() {
		SetDefaultVideoJobExecutors(nil, nil, nil)
		SetDefaultJobStatusCacheStore(nil)
	})

	const (
		saleExpr = `u("seconds") * 0.10`
		costExpr = `u("seconds") * 0.05`
	)

	t.Run("submit_poll_settle_and_invalidates_status_cache", func(t *testing.T) {
		SetDefaultJobStatusCacheStore(NewMemoryStatusCacheStore(128))
		fx := setupVideoWorkerTestFixture(t, saleExpr, costExpr, 1_000_000)
		ctx := context.Background()

		pollStep := 0
		SetDefaultVideoJobExecutors(
			func(_ context.Context, req VideoJobSubmitRequest) (*VideoJobSubmitResult, error) {
				assert.Equal(t, "sora-2", req.UpstreamModel)
				assert.Equal(t, 10, req.DurationSeconds)
				return &VideoJobSubmitResult{
					ProviderRequestID: "req_vid_1",
					ProviderTaskID:    "vid_task_001",
					Status:            "queued",
					HTTPStatus:        202,
					LatencyMs:         120,
				}, nil
			},
			func(_ context.Context, req VideoJobPollRequest) (*VideoJobPollResult, error) {
				assert.Equal(t, "vid_task_001", req.ProviderTaskID)
				pollStep++
				if pollStep == 1 {
					return &VideoJobPollResult{Status: "running", HTTPStatus: 200, LatencyMs: 40}, nil
				}
				return &VideoJobPollResult{
					Status:                "succeeded",
					HTTPStatus:            200,
					LatencyMs:             55,
					ActualDurationSeconds: 6, // 6s of 10s reserved -> partial refund
				}, nil
			},
			nil,
		)

		job, err := fx.jobSvc.CreateJob(ctx, CreateJobInput{
			Principal:       fx.principal,
			ModelID:         fx.model.PublicModelID,
			Operation:       OperationVideoGenerate,
			IdempotencyKey:  "vid-submit-poll-ok",
			DurationSeconds: 10,
			Body:            []byte(`{"prompt":"sunrise over ocean"}`),
		})
		require.NoError(t, err)

		// Prime status cache with dispatching view.
		cachedBefore, err := DefaultJobStatusCache().GetOrLoad(ctx, fx.org.ID, fx.project.ID, job.ID, func(_ context.Context) (*JobView, error) {
			return job, nil
		})
		require.NoError(t, err)
		assert.Equal(t, ExecStateDispatching, cachedBefore.ExecutionState)

		// 1. Outbox submit tick transitions to queued and stores ProviderTaskID + NextRunAt.
		processed, err := RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 1, processed)

		var op Operation
		require.NoError(t, fx.db.First(&op, job.OperationID).Error)
		assert.Equal(t, ExecStateQueued, op.ExecutionState)

		var attempt OperationAttempt
		require.NoError(t, fx.db.Where("operation_id = ?", job.OperationID).First(&attempt).Error)
		assert.Equal(t, "vid_task_001", attempt.ProviderTaskID)
		assert.Equal(t, AttemptSubmitSubmitted, attempt.SubmitState)
		assert.Greater(t, attempt.NextRunAt, int64(0))

		// Cache must have been invalidated so GetOrLoad reloads queued state.
		reloadedQueued, err := DefaultJobStatusCache().GetOrLoad(ctx, fx.org.ID, fx.project.ID, job.ID, func(_ context.Context) (*JobView, error) {
			return &JobView{ID: job.ID, ExecutionState: op.ExecutionState, Version: op.Version}, nil
		})
		require.NoError(t, err)
		assert.Equal(t, ExecStateQueued, reloadedQueued.ExecutionState)

		// 2. Poll tick 1: make due -> transitions queued -> running.
		require.NoError(t, fx.db.Model(&OperationAttempt{}).Where("id = ?", attempt.ID).Update("next_run_at", time.Now().Unix()-1).Error)
		polled, err := RunVideoPollTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 1, polled)

		require.NoError(t, fx.db.First(&op, job.OperationID).Error)
		assert.Equal(t, ExecStateRunning, op.ExecutionState)

		// 3. Poll tick 2: make due -> transitions running -> succeeded and settles 6s (300_000 quota).
		require.NoError(t, fx.db.Model(&OperationAttempt{}).Where("id = ?", attempt.ID).Update("next_run_at", time.Now().Unix()-1).Error)
		polled, err = RunVideoPollTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 1, polled)

		require.NoError(t, fx.db.First(&op, job.OperationID).Error)
		assert.Equal(t, ExecStateSucceeded, op.ExecutionState)
		assert.Equal(t, FundingStateSettled, op.FundingState)

		acct, err := fx.ledgerSvc.EnsureAccount(ctx, fx.org.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(0), acct.ReservedQuota)
		assert.Equal(t, int64(700_000), acct.AvailableQuota)
	})

	t.Run("submit_uncertain_error_marks_outcome_unknown_without_blind_retry", func(t *testing.T) {
		fx := setupVideoWorkerTestFixture(t, saleExpr, costExpr, 1_000_000)
		ctx := context.Background()

		submitCalls := 0
		SetDefaultVideoJobExecutors(
			func(_ context.Context, _ VideoJobSubmitRequest) (*VideoJobSubmitResult, error) {
				submitCalls++
				return nil, fmt.Errorf("%w: upstream read timeout", ErrMaaSUnavailable)
			},
			nil,
			nil,
		)

		job, err := fx.jobSvc.CreateJob(ctx, CreateJobInput{
			Principal:       fx.principal,
			ModelID:         fx.model.PublicModelID,
			Operation:       OperationVideoGenerate,
			IdempotencyKey:  "vid-submit-timeout",
			DurationSeconds: 10,
		})
		require.NoError(t, err)

		processed, err := RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 1, processed)
		assert.Equal(t, 1, submitCalls)

		// Second tick must NOT blind-retry the submit!
		processed2, err := RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 0, processed2)
		assert.Equal(t, 1, submitCalls)

		var op Operation
		require.NoError(t, fx.db.First(&op, job.OperationID).Error)
		assert.Equal(t, ExecStateOutcomeUnknown, op.ExecutionState)

		// Fund reservation MUST be preserved (500_000 reserved).
		acct, err := fx.ledgerSvc.EnsureAccount(ctx, fx.org.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(500_000), acct.ReservedQuota)
		assert.Equal(t, int64(500_000), acct.AvailableQuota)
	})

	t.Run("cancel_confirmed_releases_reservation_and_late_completion_settles", func(t *testing.T) {
		fx := setupVideoWorkerTestFixture(t, saleExpr, costExpr, 2_000_000)
		ctx := context.Background()

		cancelMode := "confirmed"
		SetDefaultVideoJobExecutors(
			func(_ context.Context, req VideoJobSubmitRequest) (*VideoJobSubmitResult, error) {
				return &VideoJobSubmitResult{
					ProviderTaskID: fmt.Sprintf("vid_task_%d", req.OperationID),
					Status:         "running",
					HTTPStatus:     202,
				}, nil
			},
			nil,
			func(_ context.Context, _ VideoJobCancelRequest) (*VideoJobCancelResult, error) {
				if cancelMode == "confirmed" {
					return &VideoJobCancelResult{ConfirmedCancelled: true, HTTPStatus: 200}, nil
				}
				return &VideoJobCancelResult{
					AlreadySucceeded:      true,
					HTTPStatus:            409,
					ActualDurationSeconds: 8,
				}, nil
			},
		)

		// Case A: Confirmed cancellation releases reservation cleanly.
		jobCancel, err := fx.jobSvc.CreateJob(ctx, CreateJobInput{
			Principal:       fx.principal,
			ModelID:         fx.model.PublicModelID,
			Operation:       OperationVideoGenerate,
			IdempotencyKey:  "vid-cancel-confirmed",
			DurationSeconds: 10,
		})
		require.NoError(t, err)
		_, err = RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)

		_, err = fx.jobSvc.CancelJob(ctx, CancelJobInput{
			OrganizationID: fx.org.ID,
			ProjectID:      fx.project.ID,
			ProjectKeyID:   fx.principal.ProjectKeyID,
			JobPublicID:    jobCancel.ID,
			Reason:         "user_requested",
		})
		require.NoError(t, err)

		processed, err := RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 1, processed)

		var opCancel Operation
		require.NoError(t, fx.db.First(&opCancel, jobCancel.OperationID).Error)
		assert.Equal(t, ExecStateCancelled, opCancel.ExecutionState)
		assert.Equal(t, FundingStateReleased, opCancel.FundingState)

		acctAfterCancel, err := fx.ledgerSvc.EnsureAccount(ctx, fx.org.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(0), acctAfterCancel.ReservedQuota)
		assert.Equal(t, int64(2_000_000), acctAfterCancel.AvailableQuota)

		// Case B: Late-completion race settles actual 8s (400_000 quota) instead of releasing.
		cancelMode = "already_succeeded"
		jobLate, err := fx.jobSvc.CreateJob(ctx, CreateJobInput{
			Principal:       fx.principal,
			ModelID:         fx.model.PublicModelID,
			Operation:       OperationVideoGenerate,
			IdempotencyKey:  "vid-cancel-late-complete",
			DurationSeconds: 10,
		})
		require.NoError(t, err)
		_, err = RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)

		_, err = fx.jobSvc.CancelJob(ctx, CancelJobInput{
			OrganizationID: fx.org.ID,
			ProjectID:      fx.project.ID,
			ProjectKeyID:   fx.principal.ProjectKeyID,
			JobPublicID:    jobLate.ID,
			Reason:         "too_late",
		})
		require.NoError(t, err)

		processed, err = RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 1, processed)

		var opLate Operation
		require.NoError(t, fx.db.First(&opLate, jobLate.OperationID).Error)
		assert.Equal(t, ExecStateSucceeded, opLate.ExecutionState)
		assert.Equal(t, FundingStateSettled, opLate.FundingState)

		acctAfterLate, err := fx.ledgerSvc.EnsureAccount(ctx, fx.org.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(0), acctAfterLate.ReservedQuota)
		assert.Equal(t, int64(1_600_000), acctAfterLate.AvailableQuota)
	})

	t.Run("duplicate_submit_prevented_on_crash_retry_and_cancel_defers_while_submitting", func(t *testing.T) {
		fx := setupVideoWorkerTestFixture(t, saleExpr, costExpr, 1_000_000)
		ctx := context.Background()

		submitCalls := 0
		SetDefaultVideoJobExecutors(
			func(_ context.Context, _ VideoJobSubmitRequest) (*VideoJobSubmitResult, error) {
				submitCalls++
				return &VideoJobSubmitResult{
					ProviderTaskID: "vid_should_not_run",
					Status:         "queued",
					HTTPStatus:     202,
				}, nil
			},
			nil,
			nil,
		)

		job, err := fx.jobSvc.CreateJob(ctx, CreateJobInput{
			Principal:       fx.principal,
			ModelID:         fx.model.PublicModelID,
			Operation:       OperationVideoGenerate,
			IdempotencyKey:  "vid-crash-retry-guard",
			DurationSeconds: 10,
		})
		require.NoError(t, err)

		// Simulate a prior worker having claimed pending -> submitting right before crashing/losing lease.
		require.NoError(t, fx.db.Model(&OperationAttempt{}).
			Where("operation_id = ?", job.OperationID).
			Update("submit_state", AttemptSubmitSubmitting).Error)

		// While submitting is in flight, a cancel request must NOT prematurely refund; it must defer with backoff.
		_, err = fx.jobSvc.CancelJob(ctx, CancelJobInput{
			OrganizationID: fx.org.ID,
			ProjectID:      fx.project.ID,
			ProjectKeyID:   fx.principal.ProjectKeyID,
			JobPublicID:    job.ID,
			Reason:         "user_cancel_during_submit",
		})
		require.NoError(t, err)

		// Reset submit outbox event so only cancel event runs first, verifying cancel defers while submitting.
		var submitEvt OutboxEvent
		require.NoError(t, fx.db.Where("event_type = ? AND aggregate_id = ?", OutboxEventTypeVideoJobSubmit, job.OperationID).First(&submitEvt).Error)
		require.NoError(t, fx.db.Model(&OutboxEvent{}).Where("id = ?", submitEvt.ID).Update("next_run_at", time.Now().Unix()+3600).Error)

		processedCancel, err := RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 0, processedCancel)

		// Funds must still be reserved (500_000), NOT refunded.
		acctDuring, err := fx.ledgerSvc.EnsureAccount(ctx, fx.org.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(500_000), acctDuring.ReservedQuota)

		// Now restore op to dispatching and make submit outbox due again (simulating lease expiry retry).
		require.NoError(t, fx.db.Model(&Operation{}).Where("id = ?", job.OperationID).Update("execution_state", ExecStateDispatching).Error)
		require.NoError(t, fx.db.Model(&OutboxEvent{}).Where("id = ?", submitEvt.ID).Update("next_run_at", time.Now().Unix()-1).Error)

		processedSubmit, err := RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 1, processedSubmit)
		assert.Equal(t, 0, submitCalls, "submitter must NEVER be called again when attempt is already submitting")

		var op Operation
		require.NoError(t, fx.db.First(&op, job.OperationID).Error)
		assert.Equal(t, ExecStateOutcomeUnknown, op.ExecutionState)

		acctAfter, err := fx.ledgerSvc.EnsureAccount(ctx, fx.org.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(500_000), acctAfter.ReservedQuota)
	})

	t.Run("empty_provider_task_id_escalates_to_outcome_unknown", func(t *testing.T) {
		fx := setupVideoWorkerTestFixture(t, saleExpr, costExpr, 1_000_000)
		ctx := context.Background()

		SetDefaultVideoJobExecutors(
			func(_ context.Context, _ VideoJobSubmitRequest) (*VideoJobSubmitResult, error) {
				return &VideoJobSubmitResult{
					ProviderRequestID: "req_empty_task",
					ProviderTaskID:    "",
					Status:            "queued",
					HTTPStatus:        202,
				}, nil
			},
			nil,
			nil,
		)

		job, err := fx.jobSvc.CreateJob(ctx, CreateJobInput{
			Principal:       fx.principal,
			ModelID:         fx.model.PublicModelID,
			Operation:       OperationVideoGenerate,
			IdempotencyKey:  "vid-empty-task-id",
			DurationSeconds: 10,
		})
		require.NoError(t, err)

		processed, err := RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 1, processed)

		var op Operation
		require.NoError(t, fx.db.First(&op, job.OperationID).Error)
		assert.Equal(t, ExecStateOutcomeUnknown, op.ExecutionState)

		acct, err := fx.ledgerSvc.EnsureAccount(ctx, fx.org.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(500_000), acct.ReservedQuota)
	})

	t.Run("max_poll_age_and_permanent_poll_error_escalate_to_outcome_unknown", func(t *testing.T) {
		fx := setupVideoWorkerTestFixture(t, saleExpr, costExpr, 2_000_000)
		ctx := context.Background()

		pollCalls := 0
		SetDefaultVideoJobExecutors(
			func(_ context.Context, req VideoJobSubmitRequest) (*VideoJobSubmitResult, error) {
				return &VideoJobSubmitResult{
					ProviderTaskID: fmt.Sprintf("vid_poll_%d", req.OperationID),
					Status:         "running",
					HTTPStatus:     202,
				}, nil
			},
			func(_ context.Context, _ VideoJobPollRequest) (*VideoJobPollResult, error) {
				pollCalls++
				return nil, fmt.Errorf("%w: task not found at upstream", ErrNotFound)
			},
			nil,
		)

		// Case 1: Operation older than maxVideoPollAge (2h) escalates without calling poller.
		agedJob, err := fx.jobSvc.CreateJob(ctx, CreateJobInput{
			Principal:       fx.principal,
			ModelID:         fx.model.PublicModelID,
			Operation:       OperationVideoGenerate,
			IdempotencyKey:  "vid-aged-poll",
			DurationSeconds: 10,
		})
		require.NoError(t, err)
		_, err = RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)

		require.NoError(t, fx.db.Model(&Operation{}).
			Where("id = ?", agedJob.OperationID).
			Update("created_at", time.Now().UTC().Add(-3*time.Hour).Unix()).Error)
		require.NoError(t, fx.db.Model(&OperationAttempt{}).
			Where("operation_id = ?", agedJob.OperationID).
			Update("next_run_at", time.Now().UTC().Unix()-1).Error)

		polled, err := RunVideoPollTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 1, polled)
		assert.Equal(t, 0, pollCalls, "aged job must escalate before invoking upstream poller")

		var agedOp Operation
		require.NoError(t, fx.db.First(&agedOp, agedJob.OperationID).Error)
		assert.Equal(t, ExecStateOutcomeUnknown, agedOp.ExecutionState)

		var agedAttempt OperationAttempt
		require.NoError(t, fx.db.Where("operation_id = ?", agedJob.OperationID).First(&agedAttempt).Error)
		assert.Equal(t, int64(0), agedAttempt.NextRunAt)

		// Case 2: Permanent ErrNotFound from poller escalates immediately to outcome_unknown.
		permJob, err := fx.jobSvc.CreateJob(ctx, CreateJobInput{
			Principal:       fx.principal,
			ModelID:         fx.model.PublicModelID,
			Operation:       OperationVideoGenerate,
			IdempotencyKey:  "vid-perm-poll-err",
			DurationSeconds: 10,
		})
		require.NoError(t, err)
		_, err = RunOutboxTick(ctx, fx.db, 20)
		require.NoError(t, err)
		require.NoError(t, fx.db.Model(&OperationAttempt{}).
			Where("operation_id = ?", permJob.OperationID).
			Update("next_run_at", time.Now().UTC().Unix()-1).Error)

		polled2, err := RunVideoPollTick(ctx, fx.db, 20)
		require.NoError(t, err)
		assert.Equal(t, 1, polled2)
		assert.Equal(t, 1, pollCalls)

		var permOp Operation
		require.NoError(t, fx.db.First(&permOp, permJob.OperationID).Error)
		assert.Equal(t, ExecStateOutcomeUnknown, permOp.ExecutionState)
	})
}
