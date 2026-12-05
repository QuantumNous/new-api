package maas

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const videoGenerateSchema = `{
  "modalities": ["text", "image", "video"],
  "operations": [
    {
      "operation": "video.generate",
      "scenario": "default",
      "input_modalities": ["text", "image"],
      "output_modalities": ["video"]
    }
  ]
}`

const audioSynthSchema = `{
  "modalities": ["text", "audio"],
  "operations": [
    {
      "operation": "audio.synthesize",
      "scenario": "default",
      "input_modalities": ["text"],
      "output_modalities": ["audio"]
    }
  ]
}`

type videoJobTestFixture struct {
	db         *gorm.DB
	now        time.Time
	jobSvc     *JobService
	ledgerSvc  *LedgerService
	pricingSvc *PricingService
	catalogSvc *CatalogService
	org        Organization
	project    Project
	model      *CatalogModel
	revision   *ModelRevision
	binding    *EndpointBinding
	principal  MaaSPrincipal
}

func setupVideoJobTestFixture(t *testing.T, saleExpr, costExpr string, initialQuota int64) videoJobTestFixture {
	t.Helper()
	ctx := context.Background()
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	now := time.Unix(1_765_000_000, 0).UTC()
	clock := func() time.Time { return now }

	catalogSvc := NewCatalogService(db)
	catalogSvc.now = func() int64 { return now.Unix() }
	pricingSvc := NewPricingService(db, clock)
	ledgerSvc := NewLedgerService(db, clock)
	jobSvc := NewJobService(db, clock)

	org := createLedgerTestOrg(t, db, "Video Jobs Test Org", 501)
	projPubID, err := NewPublicID(PrefixProject)
	require.NoError(t, err)
	proj := Project{
		PublicID:       projPubID,
		OrganizationID: org.ID,
		Name:           "Video Jobs Project",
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
			BusinessKey:    "dep:vid-job:init",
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
		Revision:         "2026-10",
		CapabilitySchema: videoGenerateSchema,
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
		Kind:       PriceKindSale,
		TargetType: PriceTargetModelRevision,
		TargetID:   rev.ID,
		Revision:   "sale-v1",
		Unit:       PriceUnitTask,
		Expression: saleExpr,
	})
	require.NoError(t, err)
	saleRev, err = pricingSvc.PublishPriceRevision(ctx, saleRev.PublicID, saleRev.Version)
	require.NoError(t, err)

	costRev, err := pricingSvc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:       PriceKindCost,
		TargetType: PriceTargetEndpointBinding,
		TargetID:   binding.ID,
		Revision:   "cost-v1",
		Unit:       PriceUnitTask,
		Expression: costExpr,
	})
	require.NoError(t, err)
	costRev, err = pricingSvc.PublishPriceRevision(ctx, costRev.PublicID, costRev.Version)
	require.NoError(t, err)

	rev, err = catalogSvc.UpdateOrValidateRevision(ctx, rev.PublicID, UpdateRevisionInput{
		SalePriceRevisionID: &saleRev.ID,
		ExpectedVersion:     rev.Version,
	})
	require.NoError(t, err)
	binding, err = catalogSvc.UpdateBinding(ctx, binding.PublicID, UpdateBindingInput{
		CostPriceRevisionID: &costRev.ID,
		ExpectedVersion:     binding.Version,
	})
	require.NoError(t, err)

	// P4 delivery gate must recognize video.generate as delivery-ready and publishable.
	readiness, err := catalogSvc.GetRevisionReadiness(ctx, rev.PublicID, now.Unix())
	require.NoError(t, err)
	require.Equal(t, ReadinessStatusReady, readiness.Checks["delivery"].Status)
	require.Empty(t, readiness.NotReadyReasons)

	rev, err = catalogSvc.PublishRevisionWithCAS(ctx, rev.PublicID, rev.Version)
	require.NoError(t, err)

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
		ProjectKeyID:   188,
		OrganizationID: org.ID,
		ProjectID:      proj.ID,
		Scopes: []KeyModelScope{
			{
				ModelID: mdl.PublicID,
				OperationScenarios: []OperationScenario{
					{Operation: OperationVideoGenerate, Scenario: DefaultScenario},
				},
			},
		},
	}

	return videoJobTestFixture{
		db:         db,
		now:        now,
		jobSvc:     jobSvc,
		ledgerSvc:  ledgerSvc,
		pricingSvc: pricingSvc,
		catalogSvc: catalogSvc,
		org:        org,
		project:    proj,
		model:      mdl,
		revision:   rev,
		binding:    binding,
		principal:  principal,
	}
}

func TestVideoService_AdmitSettleBoundsAssetsAndIdempotency(t *testing.T) {
	// Sale: $0.10/sec (50,000 quota/sec); Cost: $0.05/sec (25,000 quota/sec).
	fx := setupVideoJobTestFixture(t, `u("seconds") * 0.10`, `u("seconds") * 0.05`, 50_000_000)
	ctx := context.Background()

	// 1. Out-of-bounds DurationSeconds rejected (0, -2, > 300).
	for _, badDur := range []int{-2, 0, MaxVideoDurationSeconds + 1} {
		_, err := fx.jobSvc.AdmitVideoOperation(ctx, AdmitVideoInput{
			Principal:       fx.principal,
			ModelID:         fx.model.PublicModelID,
			Operation:       OperationVideoGenerate,
			PayloadHash:     SHA256Hex("vid-bounds"),
			IdempotencyKey:  "idem-bounds",
			DurationSeconds: badDur,
			Async:           true,
		})
		require.ErrorIs(t, err, ErrInvalidInput, "duration %d must be rejected", badDur)
	}

	// 2. Async requires IdempotencyKey and bounded body (<= 56 KiB).
	_, err := fx.jobSvc.AdmitVideoOperation(ctx, AdmitVideoInput{
		Principal:       fx.principal,
		ModelID:         fx.model.PublicModelID,
		Operation:       OperationVideoGenerate,
		PayloadHash:     SHA256Hex("no-idem"),
		DurationSeconds: 5,
		Async:           true,
	})
	require.ErrorIs(t, err, ErrInvalidInput)

	_, err = fx.jobSvc.AdmitVideoOperation(ctx, AdmitVideoInput{
		Principal:       fx.principal,
		ModelID:         fx.model.PublicModelID,
		Operation:       OperationVideoGenerate,
		PayloadHash:     SHA256Hex("oversized-body"),
		IdempotencyKey:  "idem-oversized",
		DurationSeconds: 5,
		Body:            []byte(strings.Repeat("x", maxAsyncVideoJobBodyBytes+1)),
		Async:           true,
	})
	require.ErrorIs(t, err, ErrInvalidInput)

	// 3. Input asset state & expiry validation.
	pendingAsset := createTestAsset(t, fx.db, fx.org.ID, fx.project.ID, DeliveryStatePending, fx.now.Unix())
	_, err = fx.jobSvc.AdmitVideoOperation(ctx, AdmitVideoInput{
		Principal:       fx.principal,
		ModelID:         fx.model.PublicModelID,
		Operation:       OperationVideoGenerate,
		PayloadHash:     SHA256Hex("pending-asset"),
		IdempotencyKey:  "idem-pending-asset",
		DurationSeconds: 5,
		InputAssetIDs:   []string{pendingAsset.PublicID},
		Async:           true,
	})
	require.ErrorIs(t, err, ErrInvalidInput)

	expiredAsset := createTestAsset(t, fx.db, fx.org.ID, fx.project.ID, DeliveryStateReady, fx.now.Unix())
	require.NoError(t, fx.db.Model(&Asset{}).Where("id = ?", expiredAsset.ID).Update("expires_at", fx.now.Unix()-1).Error)
	_, err = fx.jobSvc.AdmitVideoOperation(ctx, AdmitVideoInput{
		Principal:       fx.principal,
		ModelID:         fx.model.PublicModelID,
		Operation:       OperationVideoGenerate,
		PayloadHash:     SHA256Hex("expired-asset"),
		IdempotencyKey:  "idem-expired-asset",
		DurationSeconds: 5,
		InputAssetIDs:   []string{expiredAsset.PublicID},
		Async:           true,
	})
	require.ErrorIs(t, err, ErrInvalidInput)

	// 4. Vendor-chosen duration (-1) reserves MaxVideoDurationSeconds (300s = 15,000,000 quota),
	// attaches ready input asset, enqueues maas.job.video.submit, and replays idempotently.
	readyAsset := createTestAsset(t, fx.db, fx.org.ID, fx.project.ID, DeliveryStateReady, fx.now.Unix())
	bodyBytes := []byte(`{"prompt":"sunrise over mountains","seconds":-1}`)
	job, err := fx.jobSvc.CreateJob(ctx, CreateJobInput{
		Principal:       fx.principal,
		ModelID:         fx.model.PublicModelID,
		Operation:       OperationVideoGenerate,
		IdempotencyKey:  "idem-vid-auto",
		DurationSeconds: -1,
		InputAssetIDs:   []string{readyAsset.PublicID},
		Body:            bodyBytes,
	})
	require.NoError(t, err)
	assert.Equal(t, ExecStateDispatching, job.ExecutionState)
	assert.Equal(t, FundingStateReserved, job.FundingState)
	assert.Equal(t, int64(15_000_000), job.MaxChargeQuota) // 300s * $0.10 * 500,000
	assert.Equal(t, 3, job.PollAfterSeconds)
	assert.Equal(t, 0, job.RetryNo)
	assert.False(t, job.Replayed)
	require.Len(t, job.Assets, 1)
	assert.Equal(t, readyAsset.PublicID, job.Assets[0].AssetPublicID)

	// Verify submit outbox event was enqueued in the same tx.
	var submitEvt OutboxEvent
	require.NoError(t, fx.db.Where("aggregate_id = ? AND event_type = ?", job.OperationID, OutboxEventTypeVideoJobSubmit).First(&submitEvt).Error)
	var submitPayload videoJobSubmitOutboxPayload
	require.NoError(t, common.UnmarshalJsonStr(submitEvt.Payload, &submitPayload))
	assert.Equal(t, job.OperationID, submitPayload.OperationID)
	assert.Equal(t, -1, submitPayload.DurationSeconds)
	assert.Equal(t, "idem-vid-auto", submitPayload.IdempotencyKey)
	assert.Equal(t, string(bodyBytes), submitPayload.RequestBody)

	// Replay with same key & payload returns same job with Replayed=true.
	replayedJob, err := fx.jobSvc.CreateJob(ctx, CreateJobInput{
		Principal:       fx.principal,
		ModelID:         fx.model.PublicModelID,
		Operation:       OperationVideoGenerate,
		IdempotencyKey:  "idem-vid-auto",
		DurationSeconds: -1,
		InputAssetIDs:   []string{readyAsset.PublicID},
		Body:            bodyBytes,
	})
	require.NoError(t, err)
	assert.True(t, replayedJob.Replayed)
	assert.Equal(t, job.ID, replayedJob.ID)

	// Same key with different payload returns ErrIdempotencyConflict.
	_, err = fx.jobSvc.CreateJob(ctx, CreateJobInput{
		Principal:       fx.principal,
		ModelID:         fx.model.PublicModelID,
		Operation:       OperationVideoGenerate,
		IdempotencyKey:  "idem-vid-auto",
		DurationSeconds: 10,
		InputAssetIDs:   []string{readyAsset.PublicID},
		Body:            []byte(`{"prompt":"different"}`),
	})
	require.ErrorIs(t, err, ErrIdempotencyConflict)

	// 5. Settle for actual reported 8 seconds -> captures 400,000 quota, releases 14,600,000 quota,
	// creates video/mp4 output asset + maas.asset.transfer outbox event.
	var attempt OperationAttempt
	require.NoError(t, fx.db.Where("operation_id = ?", job.OperationID).First(&attempt).Error)

	settled, err := fx.jobSvc.SettleVideoOperation(ctx, SettleVideoInput{
		OrganizationID:        fx.org.ID,
		OperationID:           job.OperationID,
		AttemptID:             attempt.ID,
		ExpectedVersion:       int(job.Version),
		ProviderRequestID:     "prov-vid-req-1",
		HTTPStatus:            200,
		LatencyMs:             4200,
		ActualDurationSeconds: 8,
		OutputURLs:            []string{"https://upstream.example/videos/out-1.mp4"},
	})
	require.NoError(t, err)
	assert.Equal(t, ExecStateSucceeded, settled.Operation.ExecutionState)
	assert.Equal(t, DeliveryStateTransferring, settled.Operation.DeliveryState)
	assert.Equal(t, FundingStateSettled, settled.Operation.FundingState)
	assert.Equal(t, int64(400_000), settled.CapturedQuota)
	assert.Equal(t, int64(14_600_000), settled.ReleasedQuota)
	assert.Equal(t, int64(200_000), settled.ActualCostQuota)

	// Verify output Asset is video/mp4 and transfer outbox event exists.
	var outAsset Asset
	require.NoError(t, fx.db.Where("organization_id = ? AND kind = ?", fx.org.ID, AssetKindOutput).First(&outAsset).Error)
	assert.Equal(t, "video/mp4", outAsset.MimeType)
	assert.Equal(t, int64(8000), outAsset.DurationMs)
	assert.Equal(t, DeliveryStateTransferring, outAsset.DeliveryState)

	var transferEvt OutboxEvent
	require.NoError(t, fx.db.Where("aggregate_id = ? AND event_type = ?", outAsset.ID, OutboxEventTypeAssetTransfer).First(&transferEvt).Error)

	// Terminal job has PollAfterSeconds == 0.
	loadedJob, err := fx.jobSvc.GetJob(ctx, fx.org.ID, fx.project.ID, fx.principal.ProjectKeyID, job.ID)
	require.NoError(t, err)
	assert.Equal(t, 0, loadedJob.PollAfterSeconds)
}

func TestVideoService_CancelJob_PreservesReservationAndEnqueuesOutbox(t *testing.T) {
	fx := setupVideoJobTestFixture(t, `u("seconds") * 0.10`, `u("seconds") * 0.05`, 5_000_000)
	ctx := context.Background()

	job, err := fx.jobSvc.CreateJob(ctx, CreateJobInput{
		Principal:       fx.principal,
		ModelID:         fx.model.PublicModelID,
		Operation:       OperationVideoGenerate,
		IdempotencyKey:  "idem-cancel-1",
		DurationSeconds: 10,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(500_000), job.MaxChargeQuota)

	// Wrong project key cannot cancel.
	_, err = fx.jobSvc.CancelJob(ctx, CancelJobInput{
		OrganizationID: fx.org.ID,
		ProjectID:      fx.project.ID,
		ProjectKeyID:   fx.principal.ProjectKeyID + 999,
		JobPublicID:    job.ID,
		Reason:         "unauthorized",
	})
	require.ErrorIs(t, err, ErrNotFound)

	// Cancel active dispatching job -> transitions to cancel_requested WITHOUT releasing reservation.
	cancelledView, err := fx.jobSvc.CancelJob(ctx, CancelJobInput{
		OrganizationID: fx.org.ID,
		ProjectID:      fx.project.ID,
		ProjectKeyID:   fx.principal.ProjectKeyID,
		JobPublicID:    job.ID,
		Reason:         "user requested",
	})
	require.NoError(t, err)
	assert.Equal(t, ExecStateCancelRequested, cancelledView.ExecutionState)
	assert.Equal(t, FundingStateReserved, cancelledView.FundingState)
	assert.Equal(t, 3, cancelledView.PollAfterSeconds)

	// Verify reservation is still held.
	acct, err := fx.ledgerSvc.GetAccountSummary(ctx, fx.org.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(500_000), acct.Account.ReservedQuota)
	assert.Equal(t, int64(4_500_000), acct.Account.AvailableQuota)

	// Verify OutboxEventTypeVideoJobCancel was enqueued in the same tx.
	var cancelEvt OutboxEvent
	require.NoError(t, fx.db.Where("aggregate_id = ? AND event_type = ?", job.OperationID, OutboxEventTypeVideoJobCancel).First(&cancelEvt).Error)
	var cancelPayload videoJobCancelOutboxPayload
	require.NoError(t, common.UnmarshalJsonStr(cancelEvt.Payload, &cancelPayload))
	assert.Equal(t, job.OperationID, cancelPayload.OperationID)
	assert.Equal(t, "sora-2", cancelPayload.UpstreamModel)
	assert.Equal(t, "user requested", cancelPayload.Reason)

	// Second cancel is idempotent and does not error.
	again, err := fx.jobSvc.CancelJob(ctx, CancelJobInput{
		OrganizationID: fx.org.ID,
		ProjectID:      fx.project.ID,
		ProjectKeyID:   fx.principal.ProjectKeyID,
		JobPublicID:    job.ID,
		Reason:         "repeat cancel",
	})
	require.NoError(t, err)
	assert.Equal(t, ExecStateCancelRequested, again.ExecutionState)
	assert.Equal(t, cancelledView.Version, again.Version)

	// Cancel on already succeeded job returns ErrConflict.
	var attempt OperationAttempt
	require.NoError(t, fx.db.Where("operation_id = ?", job.OperationID).First(&attempt).Error)
	_, err = fx.jobSvc.SettleVideoOperation(ctx, SettleVideoInput{
		OrganizationID:        fx.org.ID,
		OperationID:           job.OperationID,
		AttemptID:             attempt.ID,
		ActualDurationSeconds: 10,
	})
	require.NoError(t, err)

	_, err = fx.jobSvc.CancelJob(ctx, CancelJobInput{
		OrganizationID: fx.org.ID,
		ProjectID:      fx.project.ID,
		ProjectKeyID:   fx.principal.ProjectKeyID,
		JobPublicID:    job.ID,
	})
	require.ErrorIs(t, err, ErrConflict)
}

func TestVideoService_RetryJob_SafetyGatesAndLineage(t *testing.T) {
	fx := setupVideoJobTestFixture(t, `u("seconds") * 0.10`, `u("seconds") * 0.05`, 5_000_000)
	ctx := context.Background()

	readyAsset := createTestAsset(t, fx.db, fx.org.ID, fx.project.ID, DeliveryStateReady, fx.now.Unix())
	origBody := []byte(`{"prompt":"ocean waves","seconds":6}`)
	origJob, err := fx.jobSvc.CreateJob(ctx, CreateJobInput{
		Principal:       fx.principal,
		ModelID:         fx.model.PublicModelID,
		Operation:       OperationVideoGenerate,
		IdempotencyKey:  "idem-retry-orig",
		DurationSeconds: 6,
		InputAssetIDs:   []string{readyAsset.PublicID},
		Body:            origBody,
	})
	require.NoError(t, err)

	// Missing IdempotencyKey rejected.
	_, err = fx.jobSvc.RetryJob(ctx, RetryJobInput{
		Principal:   fx.principal,
		JobPublicID: origJob.ID,
	})
	require.ErrorIs(t, err, ErrInvalidInput)

	// In-flight (dispatching) cannot be retried.
	_, err = fx.jobSvc.RetryJob(ctx, RetryJobInput{
		Principal:      fx.principal,
		JobPublicID:    origJob.ID,
		IdempotencyKey: "idem-retry-blocked-1",
	})
	require.ErrorIs(t, err, ErrConflict)

	// Mark outcome_unknown -> MUST STILL BLOCK retry with ErrConflict!
	var attempt OperationAttempt
	require.NoError(t, fx.db.Where("operation_id = ?", origJob.OperationID).First(&attempt).Error)
	require.NoError(t, fx.jobSvc.MarkJobOutcomeUnknown(ctx, fx.org.ID, origJob.OperationID, attempt.ID, "upstream timeout"))

	_, err = fx.jobSvc.RetryJob(ctx, RetryJobInput{
		Principal:      fx.principal,
		JobPublicID:    origJob.ID,
		IdempotencyKey: "idem-retry-blocked-unknown",
	})
	require.ErrorIs(t, err, ErrConflict)

	// Admin confirms failed & releases reservation -> now origJob is ExecStateFailed.
	reconciled, err := fx.jobSvc.ReconcileOutcomeUnknownJob(ctx, ReconcileOutcomeUnknownInput{
		OperationPublicID: origJob.ID,
		Decision:          ReconcileDecisionConfirmFailedRelease,
		EvidenceNote:      "vendor dashboard confirmed task not accepted",
		ActorUserID:       1,
	})
	require.NoError(t, err)
	assert.Equal(t, ExecStateFailed, reconciled.ExecutionState)
	assert.Equal(t, FundingStateReleased, reconciled.FundingState)
	assert.Equal(t, 0, reconciled.PollAfterSeconds)

	// Now RetryJob succeeds, creating a linked operation with ParentOperationID and RetryNo=1!
	retryJob, err := fx.jobSvc.RetryJob(ctx, RetryJobInput{
		Principal:      fx.principal,
		JobPublicID:    origJob.ID,
		IdempotencyKey: "idem-retry-ok-1",
	})
	require.NoError(t, err)
	assert.NotEqual(t, origJob.ID, retryJob.ID)
	assert.Equal(t, origJob.OperationID, retryJob.ParentOperationID)
	assert.Equal(t, 1, retryJob.RetryNo)
	assert.Equal(t, ExecStateDispatching, retryJob.ExecutionState)
	assert.Equal(t, origJob.MaxChargeQuota, retryJob.MaxChargeQuota)
	require.Len(t, retryJob.Assets, 1)
	assert.Equal(t, readyAsset.PublicID, retryJob.Assets[0].AssetPublicID)

	// Verify RootRequestID lineage & request body preservation.
	var origOp, retryOp Operation
	require.NoError(t, fx.db.Where("id = ?", origJob.OperationID).First(&origOp).Error)
	require.NoError(t, fx.db.Where("id = ?", retryJob.OperationID).First(&retryOp).Error)
	assert.Equal(t, origOp.RootRequestID, retryOp.RootRequestID)
	assert.Equal(t, origOp.RequestID, retryOp.ParentRequestID)

	var retryEvt OutboxEvent
	require.NoError(t, fx.db.Where("aggregate_id = ? AND event_type = ?", retryJob.OperationID, OutboxEventTypeVideoJobSubmit).First(&retryEvt).Error)
	var retryPayload videoJobSubmitOutboxPayload
	require.NoError(t, common.UnmarshalJsonStr(retryEvt.Payload, &retryPayload))
	assert.Equal(t, string(origBody), retryPayload.RequestBody)
	assert.Equal(t, 6, retryPayload.DurationSeconds)
}

func TestVideoService_MarkOutcomeUnknownAndReconcileSettle(t *testing.T) {
	fx := setupVideoJobTestFixture(t, `u("video_seconds") * 0.20`, `u("video_seconds") * 0.10`, 5_000_000)
	ctx := context.Background()

	job, err := fx.jobSvc.CreateJob(ctx, CreateJobInput{
		Principal:       fx.principal,
		ModelID:         fx.model.PublicModelID,
		Operation:       OperationVideoGenerate,
		IdempotencyKey:  "idem-unknown-settle",
		DurationSeconds: 10,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1_000_000), job.MaxChargeQuota) // 10s * $0.20 * 500,000

	var attempt OperationAttempt
	require.NoError(t, fx.db.Where("operation_id = ?", job.OperationID).First(&attempt).Error)

	// Mark outcome_unknown preserves fund reservation.
	require.NoError(t, fx.jobSvc.MarkJobOutcomeUnknown(ctx, fx.org.ID, job.OperationID, attempt.ID, "connection reset after send"))

	acct, err := fx.ledgerSvc.GetAccountSummary(ctx, fx.org.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(1_000_000), acct.Account.ReservedQuota)
	assert.Equal(t, int64(4_000_000), acct.Account.AvailableQuota)

	// Invalid decision rejected.
	_, err = fx.jobSvc.ReconcileOutcomeUnknownJob(ctx, ReconcileOutcomeUnknownInput{
		OperationPublicID: job.ID,
		Decision:          "invalid_action",
		ActorUserID:       1,
	})
	require.ErrorIs(t, err, ErrInvalidInput)

	// Admin reconciles as succeeded with 6s actual duration and output URL.
	reconciled, err := fx.jobSvc.ReconcileOutcomeUnknownJob(ctx, ReconcileOutcomeUnknownInput{
		OperationPublicID:     job.ID,
		Decision:              ReconcileDecisionConfirmSucceededSettle,
		EvidenceNote:          "provider invoice confirmed 6s completion",
		ActualDurationSeconds: 6,
		OutputURLs:            []string{"https://upstream.example/videos/reconciled.mp4"},
		ActorUserID:           42,
	})
	require.NoError(t, err)
	assert.Equal(t, ExecStateSucceeded, reconciled.ExecutionState)
	assert.Equal(t, DeliveryStateTransferring, reconciled.DeliveryState)
	assert.Equal(t, FundingStateSettled, reconciled.FundingState)
	assert.Equal(t, 0, reconciled.PollAfterSeconds)

	// Captured 6s ($1.20 = 600,000 quota), released 4s (400,000 quota).
	acct, err = fx.ledgerSvc.GetAccountSummary(ctx, fx.org.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(0), acct.Account.ReservedQuota)
	assert.Equal(t, int64(4_400_000), acct.Account.AvailableQuota)

	// UsageEvent recorded with Source=reconciled.
	var usageEvt UsageEvent
	require.NoError(t, fx.db.Where("operation_id = ?", job.OperationID).First(&usageEvt).Error)
	assert.Equal(t, UsageSourceReconciled, usageEvt.Source)
	assert.Contains(t, usageEvt.EvidenceRef, "actor=42")

	// Second reconcile attempt rejected with ErrConflict (no longer outcome_unknown).
	_, err = fx.jobSvc.ReconcileOutcomeUnknownJob(ctx, ReconcileOutcomeUnknownInput{
		OperationPublicID: job.ID,
		Decision:          ReconcileDecisionConfirmFailedRelease,
		ActorUserID:       42,
	})
	require.ErrorIs(t, err, ErrConflict)
}

func TestVideoService_CatalogDeliveryGateAndAntiInversionVideoProbes(t *testing.T) {
	fx := setupVideoJobTestFixture(t, `u("seconds") * 0.10`, `u("seconds") * 0.05`, 1_000_000)
	ctx := context.Background()

	// 1. Audio remains P5-gated (not delivery ready).
	audioProd, err := fx.catalogSvc.CreateProduct(ctx, CreateProductInput{
		ProductKey:   "acme-audio",
		Name:         "Acme Audio",
		DeveloperKey: "acme",
	})
	require.NoError(t, err)
	audioModel, err := fx.catalogSvc.CreateCatalogModel(ctx, CreateCatalogModelInput{
		PublicModelID: "acme/audio-p5",
		ProductID:     audioProd.ID,
		Visibility:    VisibilityPublic,
	})
	require.NoError(t, err)
	audioRev, err := fx.catalogSvc.CreateRevision(ctx, audioModel.PublicID, CreateRevisionInput{
		Revision:         "2026-10",
		CapabilitySchema: audioSynthSchema,
		SchemaVersion:    1,
	})
	require.NoError(t, err)
	audioRev, err = fx.catalogSvc.UpdateOrValidateRevision(ctx, audioRev.PublicID, UpdateRevisionInput{
		Validate:        true,
		ExpectedVersion: audioRev.Version,
	})
	require.NoError(t, err)
	audioReadiness, err := fx.catalogSvc.GetRevisionReadiness(ctx, audioRev.PublicID, fx.now.Unix())
	require.NoError(t, err)
	assert.Equal(t, ReadinessStatusNotReady, audioReadiness.Checks["delivery"].Status)
	assert.Contains(t, audioReadiness.NotReadyReasons, ReasonDeliveryNotReady)

	// 2. ValidateAntiInversion probes video seconds {5, 10, 30}.
	saleRev := &PriceRevision{
		PublicID:     "prc_vid_sale",
		Kind:         PriceKindSale,
		Unit:         PriceUnitTask,
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		RoundingMode: RoundingModeHalfUp,
		Expression:   `u("seconds") * 0.10`,
	}
	costRevOK := &PriceRevision{
		PublicID:     "prc_vid_cost_ok",
		Kind:         PriceKindCost,
		Unit:         PriceUnitTask,
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		RoundingMode: RoundingModeHalfUp,
		Expression:   `u("seconds") * 0.05`,
	}
	report, err := fx.pricingSvc.ValidateAntiInversion(ctx, saleRev, costRevOK, nil)
	require.NoError(t, err)
	assert.True(t, report.Passed)

	scenarioNames := make([]string, 0, len(report.Scenarios))
	for _, sc := range report.Scenarios {
		scenarioNames = append(scenarioNames, sc.Name)
	}
	assert.Contains(t, scenarioNames, "video_seconds_1")
	assert.Contains(t, scenarioNames, "video_seconds_5")
	assert.Contains(t, scenarioNames, "video_seconds_10")
	assert.Contains(t, scenarioNames, "video_seconds_30")
	assert.Contains(t, scenarioNames, "video_seconds_300")

	// Inverted video pricing (cost $0.15/s > sale $0.10/s) must fail closed with ErrPriceInversion.
	costRevInverted := &PriceRevision{
		PublicID:     "prc_vid_cost_inv",
		Kind:         PriceKindCost,
		Unit:         PriceUnitTask,
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		RoundingMode: RoundingModeHalfUp,
		Expression:   `u("seconds") * 0.15`,
	}
	invReport, err := fx.pricingSvc.ValidateAntiInversion(ctx, saleRev, costRevInverted, nil)
	require.ErrorIs(t, err, ErrPriceInversion)
	require.NotNil(t, invReport)
	assert.False(t, invReport.Passed)
	assert.NotEmpty(t, invReport.Inversions)
}

func TestVideoService_Hardening_ExpiredReleaseNonVideoGuardsRetryAndUTF8(t *testing.T) {
	// Expression depends on param("resolution") to verify confirm_succeeded_settle loads original request body.
	saleExpr := `param("resolution") == "1080p" ? u("seconds") * 0.20 : u("seconds") * 0.10`
	costExpr := `param("resolution") == "1080p" ? u("seconds") * 0.10 : u("seconds") * 0.05`
	fx := setupVideoJobTestFixture(t, saleExpr, costExpr, 10_000_000)
	ctx := context.Background()

	// 1. Non-video CancelJob and confirm_succeeded_settle are rejected with ErrConflict.
	imgOp := Operation{
		PublicID:           "op_img_non_video",
		RootRequestID:      "req_img_1",
		RequestID:          "req_img_1",
		OrganizationID:     fx.org.ID,
		ProjectID:          fx.project.ID,
		ProjectKeyID:       fx.principal.ProjectKeyID,
		OperationType:      OperationImageGenerate,
		Scenario:           DefaultScenario,
		RequestedModel:     "acme/image-v1",
		CatalogModelID:     fx.model.ID,
		ResolvedRevisionID: fx.revision.ID,
		SalePriceRevID:     fx.revision.SalePriceRevisionID,
		PayloadHash:        SHA256Hex("img-op"),
		MaxChargeQuota:     100_000,
		ExecutionState:     ExecStateDispatching,
		DeliveryState:      DeliveryStatePending,
		FundingState:       FundingStateReserved,
		Version:            1,
		CreatedAt:          fx.now.Unix(),
		UpdatedAt:          fx.now.Unix(),
	}
	require.NoError(t, fx.db.Create(&imgOp).Error)
	imgAttempt := OperationAttempt{
		OperationID:    imgOp.ID,
		AttemptNo:      1,
		BindingID:      fx.binding.ID,
		ChannelID:      fx.binding.ChannelID,
		CostPriceRevID: fx.binding.CostPriceRevisionID,
		SubmitState:    AttemptSubmitPending,
		CreatedAt:      fx.now.Unix(),
		UpdatedAt:      fx.now.Unix(),
	}
	require.NoError(t, fx.db.Create(&imgAttempt).Error)

	_, err := fx.jobSvc.CancelJob(ctx, CancelJobInput{
		OrganizationID: fx.org.ID,
		ProjectID:      fx.project.ID,
		ProjectKeyID:   fx.principal.ProjectKeyID,
		JobPublicID:    imgOp.PublicID,
		Reason:         "should not cancel image op",
	})
	require.ErrorIs(t, err, ErrConflict)
	var cancelOutboxCount int64
	require.NoError(t, fx.db.Model(&OutboxEvent{}).Where("aggregate_id = ? AND event_type = ?", imgOp.ID, OutboxEventTypeVideoJobCancel).Count(&cancelOutboxCount).Error)
	assert.Equal(t, int64(0), cancelOutboxCount)

	require.NoError(t, fx.db.Model(&Operation{}).Where("id = ?", imgOp.ID).Update("execution_state", ExecStateOutcomeUnknown).Error)
	_, err = fx.jobSvc.ReconcileOutcomeUnknownJob(ctx, ReconcileOutcomeUnknownInput{
		OperationPublicID:     imgOp.PublicID,
		Decision:              ReconcileDecisionConfirmSucceededSettle,
		ActualDurationSeconds: 5,
		ActorUserID:           1,
	})
	require.ErrorIs(t, err, ErrConflict)

	// 2. Expired reservation + confirm_failed_release succeeds in a single tx and safely truncates Chinese UTF-8 EvidenceNote.
	expJob, err := fx.jobSvc.CreateJob(ctx, CreateJobInput{
		Principal:       fx.principal,
		ModelID:         fx.model.PublicModelID,
		Operation:       OperationVideoGenerate,
		IdempotencyKey:  "idem-expired-reconcile",
		DurationSeconds: 5,
		Body:            []byte(`{"prompt":"sunset","resolution":"720p","seconds":5}`),
	})
	require.NoError(t, err)

	// Cancel -> cancel_requested, then escalate to outcome_unknown (verifies cancel_requested -> outcome_unknown).
	_, err = fx.jobSvc.CancelJob(ctx, CancelJobInput{
		OrganizationID: fx.org.ID,
		ProjectID:      fx.project.ID,
		ProjectKeyID:   fx.principal.ProjectKeyID,
		JobPublicID:    expJob.ID,
		Reason:         "cancel racing submit",
	})
	require.NoError(t, err)

	var expAttempt OperationAttempt
	require.NoError(t, fx.db.Where("operation_id = ?", expJob.OperationID).First(&expAttempt).Error)
	require.NoError(t, fx.jobSvc.MarkJobOutcomeUnknown(ctx, fx.org.ID, expJob.OperationID, expAttempt.ID, "submit timeout during cancel"))

	// Force reservation expiry via ExpireStaleReservations (advancing clock past 30m TTL).
	laterLedger := NewLedgerService(fx.db, func() time.Time { return fx.now.Add(defaultVideoReservationTTL + time.Minute) })
	expiredCnt, err := laterLedger.ExpireStaleReservations(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, 1, expiredCnt)

	var resAfterExpire FundReservation
	require.NoError(t, fx.db.Where("operation_id = ?", expJob.OperationID).First(&resAfterExpire).Error)
	assert.Equal(t, ReservationStateExpired, resAfterExpire.State)

	// Long Chinese EvidenceNote exceeding 256 bytes must truncate on valid UTF-8 rune boundaries.
	chineseNote := strings.Repeat("上游供应商控制台确认任务失败未扣费，", 20)
	reconciledFailed, err := fx.jobSvc.ReconcileOutcomeUnknownJob(ctx, ReconcileOutcomeUnknownInput{
		OperationPublicID: expJob.ID,
		Decision:          ReconcileDecisionConfirmFailedRelease,
		EvidenceNote:      chineseNote,
		ActorUserID:       7,
	})
	require.NoError(t, err)
	assert.Equal(t, ExecStateFailed, reconciledFailed.ExecutionState)
	assert.Equal(t, FundingStateReleased, reconciledFailed.FundingState)
	assert.Equal(t, "reconciled_failed", reconciledFailed.ErrorCode)

	require.NoError(t, fx.db.Where("id = ?", expAttempt.ID).First(&expAttempt).Error)
	assert.Equal(t, AttemptSubmitFailed, expAttempt.SubmitState)
	assert.True(t, utf8.ValidString(expAttempt.ErrorMessage))
	assert.Contains(t, expAttempt.ErrorMessage, "上游供应商控制台确认任务失败未扣费")

	// Direct truncateText check across multi-byte UTF-8 boundaries.
	for _, limit := range []int{1, 2, 3, 4, 5, 10, 256} {
		out := truncateText(chineseNote, limit)
		assert.LessOrEqual(t, len(out), limit)
		assert.True(t, utf8.ValidString(out), "truncated string at limit %d must remain valid UTF-8", limit)
	}

	// 3. RetryJob concurrency guard: first retry succeeds; second distinct key returns ErrConflict; same key replays.
	retry1, err := fx.jobSvc.RetryJob(ctx, RetryJobInput{
		Principal:      fx.principal,
		JobPublicID:    expJob.ID,
		IdempotencyKey: "idem-retry-guard-1",
	})
	require.NoError(t, err)
	assert.Equal(t, expJob.OperationID, retry1.ParentOperationID)

	_, err = fx.jobSvc.RetryJob(ctx, RetryJobInput{
		Principal:      fx.principal,
		JobPublicID:    expJob.ID,
		IdempotencyKey: "idem-retry-guard-2-different",
	})
	require.ErrorIs(t, err, ErrConflict)

	retry1Replay, err := fx.jobSvc.RetryJob(ctx, RetryJobInput{
		Principal:      fx.principal,
		JobPublicID:    expJob.ID,
		IdempotencyKey: "idem-retry-guard-1",
	})
	require.NoError(t, err)
	assert.True(t, retry1Replay.Replayed)
	assert.Equal(t, retry1.ID, retry1Replay.ID)

	// 4. confirm_succeeded_settle loads original request body so 1080p tier ($0.20/s) is applied.
	hdJob, err := fx.jobSvc.CreateJob(ctx, CreateJobInput{
		Principal:       fx.principal,
		ModelID:         fx.model.PublicModelID,
		Operation:       OperationVideoGenerate,
		IdempotencyKey:  "idem-1080p-reconcile",
		DurationSeconds: 5,
		Body:            []byte(`{"prompt":"city lights","resolution":"1080p","seconds":5}`),
	})
	require.NoError(t, err)
	assert.Equal(t, int64(500_000), hdJob.MaxChargeQuota) // 5s * $0.20 * 500,000

	var hdAttempt OperationAttempt
	require.NoError(t, fx.db.Where("operation_id = ?", hdJob.OperationID).First(&hdAttempt).Error)
	require.NoError(t, fx.jobSvc.MarkJobOutcomeUnknown(ctx, fx.org.ID, hdJob.OperationID, hdAttempt.ID, "timeout"))

	_, err = fx.jobSvc.ReconcileOutcomeUnknownJob(ctx, ReconcileOutcomeUnknownInput{
		OperationPublicID:     hdJob.ID,
		Decision:              ReconcileDecisionConfirmSucceededSettle,
		EvidenceNote:          "1080p confirmed",
		ActualDurationSeconds: 4,
		ActorUserID:           9,
	})
	require.NoError(t, err)

	var hdCharge ChargeRecord
	require.NoError(t, fx.db.Where("operation_id = ? AND record_type = ?", hdJob.OperationID, ChargeTypeSale).First(&hdCharge).Error)
	assert.Equal(t, int64(400_000), hdCharge.AmountQuota) // 4s * $0.20 * 500,000 (not 720p $0.10/s = 200,000)
}
