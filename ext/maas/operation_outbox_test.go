package maas

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdmitOperationIdempotencyAndLineage(t *testing.T) {
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	now := int64(1_800_100_000)
	svc := NewOperationService(db)
	svc.now = func() int64 { return now }

	ctx := context.Background()

	// 1. Oversized admission_snapshot (> 65535 bytes) must be rejected.
	_, _, err := svc.AdmitOperation(ctx, AdmitOperationInput{
		OrganizationID:    10,
		ProjectID:         20,
		CatalogModelID:    30,
		OperationType:     "chat.completions",
		Scenario:          "text",
		RequestedModel:    "gpt-4o",
		PayloadHash:       SHA256Hex("payload-oversized"),
		AdmissionSnapshot: `{"pad":"` + strings.Repeat("a", maxOperationTextBytes) + `"}`,
	})
	require.ErrorIs(t, err, ErrInvalidInput)

	// 2. First admission with idempotency key and full lineage.
	payloadHashA := SHA256Hex(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`)
	op1, replayed, err := svc.AdmitOperation(ctx, AdmitOperationInput{
		OrganizationID:     10,
		ProjectID:          20,
		ProjectKeyID:       101,
		ActorUserID:        501,
		RootRequestID:      "root_req_001",
		RequestID:          "req_002",
		ParentRequestID:    "req_001",
		ParentOperationID:  999,
		OperationType:      "chat.completions",
		Scenario:           "text",
		RequestedModel:     "gpt-4o",
		CatalogModelID:     30,
		ResolvedRevisionID: 31,
		SalePriceRevID:     41,
		PayloadHash:        payloadHashA,
		MaxChargeQuota:     5000,
		AdmissionSnapshot:  `{"route":"default"}`,
		IdempotencyKey:     "idem-key-1",
		IdempotencyTTL:     time.Hour,
	})
	require.NoError(t, err)
	assert.False(t, replayed)
	assert.True(t, strings.HasPrefix(op1.PublicID, opPublicIDPrefix))
	assert.Equal(t, "root_req_001", op1.RootRequestID)
	assert.Equal(t, "req_002", op1.RequestID)
	assert.Equal(t, "req_001", op1.ParentRequestID)
	assert.Equal(t, int64(999), op1.ParentOperationID)
	assert.Equal(t, int64(5000), op1.MaxChargeQuota)
	assert.Equal(t, ExecStateAdmitted, op1.ExecutionState)
	assert.Equal(t, DeliveryStatePending, op1.DeliveryState)
	assert.Equal(t, FundingStateReserved, op1.FundingState)

	// 3. Replay with same scope + same key + same PayloadHash -> returns existing op with replayed=true.
	opReplay, replayed, err := svc.AdmitOperation(ctx, AdmitOperationInput{
		OrganizationID: 10,
		ProjectID:      20,
		ProjectKeyID:   101,
		ActorUserID:    501,
		OperationType:  "chat.completions",
		Scenario:       "text",
		RequestedModel: "gpt-4o",
		CatalogModelID: 30,
		PayloadHash:    payloadHashA,
		MaxChargeQuota: 5000,
		IdempotencyKey: "idem-key-1",
	})
	require.NoError(t, err)
	assert.True(t, replayed)
	assert.Equal(t, op1.ID, opReplay.ID)
	assert.Equal(t, op1.PublicID, opReplay.PublicID)

	// 4. Same scope + same key + different PayloadHash -> 409 ErrIdempotencyConflict.
	payloadHashB := SHA256Hex(`{"model":"gpt-4o","messages":[{"role":"user","content":"different"}]}`)
	_, _, err = svc.AdmitOperation(ctx, AdmitOperationInput{
		OrganizationID: 10,
		ProjectID:      20,
		ProjectKeyID:   101,
		ActorUserID:    501,
		OperationType:  "chat.completions",
		Scenario:       "text",
		RequestedModel: "gpt-4o",
		CatalogModelID: 30,
		PayloadHash:    payloadHashB,
		MaxChargeQuota: 5000,
		IdempotencyKey: "idem-key-1",
	})
	require.ErrorIs(t, err, ErrIdempotencyConflict)
	assert.Equal(t, http.StatusConflict, HTTPStatus(err))

	// 5. Same key in different actor scope -> creates independent operation.
	opOtherActor, replayed, err := svc.AdmitOperation(ctx, AdmitOperationInput{
		OrganizationID: 10,
		ProjectID:      20,
		ProjectKeyID:   102, // different project key
		ActorUserID:    501,
		OperationType:  "chat.completions",
		Scenario:       "text",
		RequestedModel: "gpt-4o",
		CatalogModelID: 30,
		PayloadHash:    payloadHashB,
		MaxChargeQuota: 5000,
		IdempotencyKey: "idem-key-1",
	})
	require.NoError(t, err)
	assert.False(t, replayed)
	assert.NotEqual(t, op1.ID, opOtherActor.ID)

	// 6. Advance clock past TTL -> expired key allows fresh operation with new payload.
	now += int64(2 * time.Hour / time.Second)
	opAfterExpiry, replayed, err := svc.AdmitOperation(ctx, AdmitOperationInput{
		OrganizationID: 10,
		ProjectID:      20,
		ProjectKeyID:   101,
		ActorUserID:    501,
		OperationType:  "chat.completions",
		Scenario:       "text",
		RequestedModel: "gpt-4o",
		CatalogModelID: 30,
		PayloadHash:    payloadHashB,
		MaxChargeQuota: 6000,
		IdempotencyKey: "idem-key-1",
	})
	require.NoError(t, err)
	assert.False(t, replayed)
	assert.NotEqual(t, op1.ID, opAfterExpiry.ID)
}

func TestThreeAttemptLineageCostRecordsAndCustomerViewIsolation(t *testing.T) {
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	now := int64(1_800_200_000)
	svc := NewOperationService(db)
	svc.now = func() int64 { return now }
	ctx := context.Background()

	op, _, err := svc.AdmitOperation(ctx, AdmitOperationInput{
		OrganizationID: 1,
		ProjectID:      2,
		CatalogModelID: 100,
		OperationType:  "video.generate",
		Scenario:       "text_to_video",
		RequestedModel: "veo-2",
		PayloadHash:    SHA256Hex("video-req"),
		MaxChargeQuota: 2000,
	})
	require.NoError(t, err)

	// Attempt 1: initial try fails after billable upstream compute.
	a1, err := svc.CreateAttemptBeforeDispatch(ctx, CreateAttemptInput{
		OperationID:        op.ID,
		RetryNo:            0,
		FallbackNo:         0,
		BindingID:          10,
		ChannelID:          1001,
		CostPriceRevID:     501,
		CredentialRef:      "cred-secret-primary",
		EstimatedCostQuota: 200,
		CostSnapshot:       `{"rate":0.02}`,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, a1.AttemptNo)
	assert.Equal(t, 0, a1.RetryNo)
	assert.Equal(t, 0, a1.FallbackNo)
	assert.Equal(t, AttemptSubmitPending, a1.SubmitState)

	a1Done, c1, err := svc.CompleteAttempt(ctx, CompleteAttemptInput{
		AttemptID:         a1.ID,
		SubmitState:       AttemptSubmitFailed,
		ProviderRequestID: "upstream-req-1",
		ActualCostQuota:   120,
		HTTPStatus:        502,
		ErrorMessage:      "upstream vendor A timeout after prefill",
		Billable:          true,
		UsageSnapshot:     `{"input_tokens":500}`,
	})
	require.NoError(t, err)
	assert.Equal(t, AttemptSubmitFailed, a1Done.SubmitState)
	require.NotNil(t, c1)
	assert.Equal(t, ChargeTypeCost, c1.RecordType)
	assert.Equal(t, int64(120), c1.AmountQuota)

	// Attempt 2: retry on same binding also fails with billable cost.
	a2, err := svc.CreateAttemptBeforeDispatch(ctx, CreateAttemptInput{
		OperationID:        op.ID,
		RetryNo:            1,
		FallbackNo:         0,
		BindingID:          10,
		ChannelID:          1001,
		CostPriceRevID:     501,
		CredentialRef:      "cred-secret-primary",
		EstimatedCostQuota: 200,
		CostSnapshot:       `{"rate":0.02}`,
	})
	require.NoError(t, err)
	assert.Equal(t, 2, a2.AttemptNo)
	assert.Equal(t, 1, a2.RetryNo)
	assert.Equal(t, 0, a2.FallbackNo)

	_, c2, err := svc.CompleteAttempt(ctx, CompleteAttemptInput{
		AttemptID:         a2.ID,
		SubmitState:       AttemptSubmitFailed,
		ProviderRequestID: "upstream-req-2",
		ActualCostQuota:   80,
		HTTPStatus:        503,
		ErrorMessage:      "upstream vendor A overloaded",
		Billable:          true,
	})
	require.NoError(t, err)
	require.NotNil(t, c2)
	assert.Equal(t, int64(80), c2.AmountQuota)

	// Attempt 3: fallback to binding 11 / channel 1002 succeeds.
	a3, err := svc.CreateAttemptBeforeDispatch(ctx, CreateAttemptInput{
		OperationID:        op.ID,
		RetryNo:            0,
		FallbackNo:         1,
		BindingID:          11,
		ChannelID:          1002,
		CostPriceRevID:     502,
		CredentialRef:      "cred-secret-fallback",
		EstimatedCostQuota: 350,
		CostSnapshot:       `{"rate":0.035}`,
	})
	require.NoError(t, err)
	assert.Equal(t, 3, a3.AttemptNo)
	assert.Equal(t, 0, a3.RetryNo)
	assert.Equal(t, 1, a3.FallbackNo)

	_, c3, err := svc.CompleteAttempt(ctx, CompleteAttemptInput{
		AttemptID:         a3.ID,
		SubmitState:       AttemptSubmitSucceeded,
		ProviderRequestID: "upstream-req-3",
		ActualCostQuota:   350,
		HTTPStatus:        200,
		Billable:          true,
	})
	require.NoError(t, err)
	require.NotNil(t, c3)
	assert.Equal(t, int64(350), c3.AmountQuota)

	// Re-calling CompleteAttempt is idempotent and does not duplicate cost ChargeRecord.
	_, c3Dup, err := svc.CompleteAttempt(ctx, CompleteAttemptInput{
		AttemptID:         a3.ID,
		SubmitState:       AttemptSubmitSucceeded,
		ProviderRequestID: "upstream-req-3",
		ActualCostQuota:   350,
		HTTPStatus:        200,
		Billable:          true,
	})
	require.NoError(t, err)
	require.NotNil(t, c3Dup)
	assert.Equal(t, c3.ID, c3Dup.ID)

	// Terminal-state guard: cannot overwrite ActualCostQuota or flip SubmitState once terminal.
	_, _, err = svc.CompleteAttempt(ctx, CompleteAttemptInput{
		AttemptID:       a3.ID,
		SubmitState:     AttemptSubmitSucceeded,
		ActualCostQuota: 999,
		HTTPStatus:      200,
		Billable:        true,
	})
	require.ErrorIs(t, err, ErrConflict)
	_, _, err = svc.CompleteAttempt(ctx, CompleteAttemptInput{
		AttemptID:       a3.ID,
		SubmitState:     AttemptSubmitFailed,
		ActualCostQuota: 350,
		HTTPStatus:      500,
	})
	require.ErrorIs(t, err, ErrConflict)

	// Verify 3 distinct cost ChargeRecords exist in DB for this 1 operation.
	var costRecords []ChargeRecord
	require.NoError(t, db.Where("operation_id = ? AND record_type = ?", op.ID, ChargeTypeCost).Order("id ASC").Find(&costRecords).Error)
	require.Len(t, costRecords, 3)
	assert.Equal(t, int64(120+80+350), costRecords[0].AmountQuota+costRecords[1].AmountQuota+costRecords[2].AmountQuota)

	// Seed 1 customer-facing sale ChargeRecord to verify GetOperationByPublicID filtering.
	salePubID, err := NewPublicID(chargePublicIDPrefix)
	require.NoError(t, err)
	require.NoError(t, db.Create(&ChargeRecord{
		PublicID:        salePubID,
		BusinessKey:     "sale:op:1",
		RecordType:      ChargeTypeSale,
		OrganizationID:  1,
		ProjectID:       2,
		OperationID:     op.ID,
		AttemptID:       0,
		PriceRevisionID: 41,
		AmountQuota:     900,
		Currency:        "USD",
		Confidence:      ChargeConfidenceConfirmed,
		CreatedAt:       now,
	}).Error)

	// Fetch customer view via GetOperationByPublicID and verify strict isolation.
	detail, err := svc.GetOperationByPublicID(ctx, 1, 2, op.PublicID)
	require.NoError(t, err)
	assert.Equal(t, ExecStateDispatching, detail.Operation.ExecutionState)
	require.Len(t, detail.Attempts, 3)
	assert.Equal(t, 1, detail.Attempts[0].AttemptNo)
	assert.Equal(t, 1, detail.Attempts[1].RetryNo)
	assert.Equal(t, 1, detail.Attempts[2].FallbackNo)
	require.Len(t, detail.SaleCharges, 1)
	assert.Equal(t, ChargeTypeSale, detail.SaleCharges[0].RecordType)
	assert.Equal(t, int64(900), detail.SaleCharges[0].AmountQuota)

	// Marshal attempts to JSON and assert zero upstream/cost/provider field leakage.
	attemptsJSON, err := common.Marshal(detail.Attempts)
	require.NoError(t, err)
	jsonStr := string(attemptsJSON)
	for _, forbidden := range []string{
		"binding_id",
		"channel_id",
		"cost_price_rev_id",
		"credential_ref",
		"provider_request_id",
		"provider_task_id",
		"estimated_cost_quota",
		"actual_cost_quota",
		"cost_snapshot",
		"cred-secret",
		"upstream vendor",
	} {
		assert.NotContains(t, jsonStr, forbidden, "customer attempt view must not leak %q", forbidden)
	}

	// ListOperations pagination check.
	listed, total, err := svc.ListOperations(ctx, ListOperationsInput{
		OrganizationID: 1,
		ProjectID:      2,
		Page:           1,
		PageSize:       10,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, listed, 1)
	assert.Equal(t, op.PublicID, listed[0].PublicID)
}

func TestFinalizeOperationAndEnqueueOutboxAtomic(t *testing.T) {
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	now := int64(1_800_300_000)
	svc := NewOperationService(db)
	svc.now = func() int64 { return now }
	ctx := context.Background()

	op, _, err := svc.AdmitOperation(ctx, AdmitOperationInput{
		OrganizationID: 1,
		ProjectID:      2,
		CatalogModelID: 50,
		OperationType:  "chat.completions",
		Scenario:       "text",
		RequestedModel: "claude-sonnet",
		PayloadHash:    SHA256Hex("finalize-req"),
		MaxChargeQuota: 1000,
	})
	require.NoError(t, err)

	// Stale ExpectedVersion must fail with ErrVersionConflict and insert neither usage nor outbox.
	_, _, err = svc.FinalizeOperationAndEnqueueOutbox(ctx, FinalizeOperationInput{
		OperationID:     op.ID,
		ExpectedVersion: op.Version + 99,
		ExecutionState:  ExecStateSucceeded,
		DeliveryState:   DeliveryStateReady,
		FundingState:    FundingStateSettlementPending,
		LatencyMs:       420,
		TTFTMs:          85,
		UsageEvent: &RecordUsageEventInput{
			Source:          UsageSourceUpstream,
			EventKey:        "usage:op:stale",
			NormalizedUsage: `{"input_tokens":100,"output_tokens":50}`,
		},
	})
	require.ErrorIs(t, err, ErrVersionConflict)

	var outboxCount int64
	require.NoError(t, db.Model(&OutboxEvent{}).Count(&outboxCount).Error)
	assert.Equal(t, int64(0), outboxCount)

	// Valid finalize atomically updates operation, records usage event, and enqueues outbox event.
	finalOp, outboxEvt, err := svc.FinalizeOperationAndEnqueueOutbox(ctx, FinalizeOperationInput{
		OperationID:     op.ID,
		ExpectedVersion: op.Version,
		ExecutionState:  ExecStateSucceeded,
		DeliveryState:   DeliveryStateReady,
		FundingState:    FundingStateSettlementPending,
		LatencyMs:       420,
		TTFTMs:          85,
		UsageEvent: &RecordUsageEventInput{
			Source:          UsageSourceUpstream,
			EventKey:        "usage:op:final:1",
			NormalizedUsage: `{"input_tokens":100,"output_tokens":50}`,
			Completeness:    UsageCompletenessComplete,
		},
	})
	require.NoError(t, err)
	assert.Equal(t, ExecStateSucceeded, finalOp.ExecutionState)
	assert.Equal(t, DeliveryStateReady, finalOp.DeliveryState)
	assert.Equal(t, FundingStateSettlementPending, finalOp.FundingState)
	assert.Equal(t, int64(420), finalOp.LatencyMs)
	assert.Equal(t, int64(85), finalOp.TTFTMs)
	assert.Equal(t, op.Version+1, finalOp.Version)

	require.NotNil(t, outboxEvt)
	assert.Equal(t, OutboxStatePending, outboxEvt.State)
	assert.Equal(t, "operation", outboxEvt.AggregateType)
	assert.Equal(t, op.ID, outboxEvt.AggregateID)
	assert.Equal(t, "operation.settlement_pending", outboxEvt.EventType)

	// RecordUsageEvent with same EventKey is idempotent.
	uDup, err := svc.RecordUsageEvent(ctx, RecordUsageEventInput{
		OperationID:     op.ID,
		Source:          UsageSourceUpstream,
		EventKey:        "usage:op:final:1",
		NormalizedUsage: `{"input_tokens":100,"output_tokens":50}`,
	})
	require.NoError(t, err)
	assert.Equal(t, "usage:op:final:1", uDup.EventKey)

	var usageCount int64
	require.NoError(t, db.Model(&UsageEvent{}).Where("operation_id = ?", op.ID).Count(&usageCount).Error)
	assert.Equal(t, int64(1), usageCount)
}

func TestOutboxLeaseClaimStaleRejectionDeadLetterAndReplay(t *testing.T) {
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	now := int64(1_800_400_000)
	opSvc := NewOperationService(db)
	opSvc.now = func() int64 { return now }
	outboxSvc := NewOutboxService(db)
	outboxSvc.now = func() int64 { return now }
	ctx := context.Background()

	op, _, err := opSvc.AdmitOperation(ctx, AdmitOperationInput{
		OrganizationID: 1,
		ProjectID:      2,
		CatalogModelID: 60,
		OperationType:  "chat.completions",
		Scenario:       "text",
		RequestedModel: "gemini-2.5-pro",
		PayloadHash:    SHA256Hex("outbox-test"),
		MaxChargeQuota: 500,
	})
	require.NoError(t, err)

	_, evt, err := opSvc.FinalizeOperationAndEnqueueOutbox(ctx, FinalizeOperationInput{
		OperationID:       op.ID,
		ExecutionState:    ExecStateSucceeded,
		DeliveryState:     DeliveryStateReady,
		FundingState:      FundingStateSettlementPending,
		OutboxMaxAttempts: 3,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), evt.LeaseVersion)

	// 1. Worker A claims pending event (Attempts: 1, LeaseVersion: 2, lease 30s).
	claimedA, err := outboxSvc.ClaimPendingOutboxEvents(ctx, 10, 30*time.Second)
	require.NoError(t, err)
	require.Len(t, claimedA, 1)
	assert.Equal(t, evt.ID, claimedA[0].ID)
	assert.Equal(t, OutboxStateProcessing, claimedA[0].State)
	assert.Equal(t, 1, claimedA[0].Attempts)
	assert.Equal(t, int64(2), claimedA[0].LeaseVersion)
	staleLeaseVersion := claimedA[0].LeaseVersion

	// 2. While lease is active, no other worker can claim it.
	claimedNone, err := outboxSvc.ClaimPendingOutboxEvents(ctx, 10, 30*time.Second)
	require.NoError(t, err)
	assert.Empty(t, claimedNone)

	// 3. Advance clock past lease expiry (35s): Worker B steals expired lease (Attempts: 2, LeaseVersion: 3).
	now += 35
	claimedB, err := outboxSvc.ClaimPendingOutboxEvents(ctx, 10, 30*time.Second)
	require.NoError(t, err)
	require.Len(t, claimedB, 1)
	assert.Equal(t, 2, claimedB[0].Attempts)
	assert.Equal(t, int64(3), claimedB[0].LeaseVersion)

	// 4. Stale Worker A tries to complete or fail with old LeaseVersion=2 -> rejected with ErrVersionConflict!
	err = outboxSvc.MarkOutboxCompleted(ctx, evt.ID, staleLeaseVersion)
	require.ErrorIs(t, err, ErrVersionConflict)
	err = outboxSvc.MarkOutboxFailed(ctx, evt.ID, staleLeaseVersion, "stale failure", 10*time.Second)
	require.ErrorIs(t, err, ErrVersionConflict)

	// 5. Worker B fails attempt 2 (2 < MaxAttempts=3) -> transitions to pending with 10s retry delay.
	err = outboxSvc.MarkOutboxFailed(ctx, evt.ID, claimedB[0].LeaseVersion, "transient ledger lock timeout", 10*time.Second)
	require.NoError(t, err)

	// Before retryDelay elapses, event is not claimable.
	now += 5
	claimedEarly, err := outboxSvc.ClaimPendingOutboxEvents(ctx, 10, 30*time.Second)
	require.NoError(t, err)
	assert.Empty(t, claimedEarly)

	// 6. After retryDelay elapses, claim attempt 3 and fail -> transitions to dead_letter!
	now += 10
	claimedC, err := outboxSvc.ClaimPendingOutboxEvents(ctx, 10, 30*time.Second)
	require.NoError(t, err)
	require.Len(t, claimedC, 1)
	assert.Equal(t, 3, claimedC[0].Attempts)

	err = outboxSvc.MarkOutboxFailed(ctx, evt.ID, claimedC[0].LeaseVersion, "permanent error", 10*time.Second)
	require.NoError(t, err)

	var dlq OutboxEvent
	require.NoError(t, db.Where("id = ?", evt.ID).First(&dlq).Error)
	assert.Equal(t, OutboxStateDeadLetter, dlq.State)
	assert.Equal(t, "permanent error", dlq.LastError)

	// 7. Manual replay resets dead_letter -> pending, Attempts=0, NextRunAt=now.
	replayed, err := outboxSvc.ReplayDeadLetterEvent(ctx, evt.ID)
	require.NoError(t, err)
	assert.Equal(t, OutboxStatePending, replayed.State)
	assert.Equal(t, 0, replayed.Attempts)
	assert.Equal(t, now, replayed.NextRunAt)

	// 8. Re-claim and mark completed successfully.
	claimedFinal, err := outboxSvc.ClaimPendingOutboxEvents(ctx, 10, 30*time.Second)
	require.NoError(t, err)
	require.Len(t, claimedFinal, 1)
	assert.Equal(t, 1, claimedFinal[0].Attempts)

	require.NoError(t, outboxSvc.MarkOutboxCompleted(ctx, evt.ID, claimedFinal[0].LeaseVersion))

	var completed OutboxEvent
	require.NoError(t, db.Where("id = ?", evt.ID).First(&completed).Error)
	assert.Equal(t, OutboxStateCompleted, completed.State)

	// 9. Poison-pill expired-lease processing event with Attempts >= MaxAttempts transitions directly to dead_letter.
	op2, _, err := opSvc.AdmitOperation(ctx, AdmitOperationInput{
		OrganizationID: 1,
		ProjectID:      2,
		CatalogModelID: 61,
		OperationType:  "chat.completions",
		Scenario:       "text",
		RequestedModel: "gemini-2.5-pro",
		PayloadHash:    SHA256Hex("outbox-poison-pill"),
		MaxChargeQuota: 500,
	})
	require.NoError(t, err)
	_, poisonEvt, err := opSvc.FinalizeOperationAndEnqueueOutbox(ctx, FinalizeOperationInput{
		OperationID:       op2.ID,
		ExecutionState:    ExecStateSucceeded,
		DeliveryState:     DeliveryStateReady,
		FundingState:      FundingStateSettlementPending,
		OutboxMaxAttempts: 2,
	})
	require.NoError(t, err)

	// Claim attempt 1, expire lease; claim attempt 2, expire lease -> 3rd claim transitions directly to dead_letter!
	c1, err := outboxSvc.ClaimPendingOutboxEvents(ctx, 10, 30*time.Second)
	require.NoError(t, err)
	require.Len(t, c1, 1)
	now += 35
	c2, err := outboxSvc.ClaimPendingOutboxEvents(ctx, 10, 30*time.Second)
	require.NoError(t, err)
	require.Len(t, c2, 1)
	assert.Equal(t, 2, c2[0].Attempts)
	now += 35
	c3, err := outboxSvc.ClaimPendingOutboxEvents(ctx, 10, 30*time.Second)
	require.NoError(t, err)
	assert.Empty(t, c3)

	var deadPoison OutboxEvent
	require.NoError(t, db.Where("id = ?", poisonEvt.ID).First(&deadPoison).Error)
	assert.Equal(t, OutboxStateDeadLetter, deadPoison.State)

	// 10. Multi-byte UTF-8 LastError truncation preserves valid UTF-8 rune boundary.
	_, err = outboxSvc.ReplayDeadLetterEvent(ctx, poisonEvt.ID)
	require.NoError(t, err)
	cUTF8, err := outboxSvc.ClaimPendingOutboxEvents(ctx, 10, 30*time.Second)
	require.NoError(t, err)
	require.Len(t, cUTF8, 1)
	longUTF8Err := strings.Repeat("错", maxOutboxErrorBytes/3+10) // 3 bytes per rune, exceeds 65535 bytes
	require.NoError(t, outboxSvc.MarkOutboxFailed(ctx, poisonEvt.ID, cUTF8[0].LeaseVersion, longUTF8Err, 10*time.Second))
	var utf8Evt OutboxEvent
	require.NoError(t, db.Where("id = ?", poisonEvt.ID).First(&utf8Evt).Error)
	assert.LessOrEqual(t, len(utf8Evt.LastError), maxOutboxErrorBytes)
	assert.True(t, utf8.ValidString(utf8Evt.LastError))
}

func TestFindStuckPaymentEventsWatchdog(t *testing.T) {
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	now := int64(1_800_500_000)
	outboxSvc := NewOutboxService(db)
	outboxSvc.now = func() int64 { return now }
	ctx := context.Background()

	seed := []PaymentEvent{
		{
			Provider:        "stripe",
			ProviderEventID: "evt_stuck_6m",
			ProviderOrderID: "ord_1",
			OrganizationID:  1,
			EventType:       "checkout.session.completed",
			AmountQuota:     10000,
			Currency:        "USD",
			SourceAmount:    "20.00",
			State:           PaymentEventStateReceived,
			CreatedAt:       now - 360, // 6m ago -> stuck
			UpdatedAt:       now - 360,
		},
		{
			Provider:        "alipay",
			ProviderEventID: "evt_stuck_5m",
			ProviderOrderID: "ord_2",
			OrganizationID:  1,
			EventType:       "trade.paid",
			AmountQuota:     5000,
			Currency:        "CNY",
			SourceAmount:    "50.00",
			State:           PaymentEventStateReceived,
			CreatedAt:       now - 300, // exactly 5m ago -> stuck
			UpdatedAt:       now - 300,
		},
		{
			Provider:        "stripe",
			ProviderEventID: "evt_fresh_2m",
			ProviderOrderID: "ord_3",
			OrganizationID:  1,
			EventType:       "checkout.session.completed",
			AmountQuota:     5000,
			Currency:        "USD",
			SourceAmount:    "10.00",
			State:           PaymentEventStateReceived,
			CreatedAt:       now - 120, // 2m ago -> not stuck
			UpdatedAt:       now - 120,
		},
		{
			Provider:        "wechat",
			ProviderEventID: "evt_applied_10m",
			ProviderOrderID: "ord_4",
			OrganizationID:  1,
			EventType:       "transaction.success",
			AmountQuota:     5000,
			Currency:        "CNY",
			SourceAmount:    "50.00",
			State:           PaymentEventStateApplied,
			CreatedAt:       now - 600, // already applied -> not stuck
			UpdatedAt:       now - 590,
		},
	}
	for i := range seed {
		require.NoError(t, db.Create(&seed[i]).Error)
	}

	// Default olderThan (0 -> 5m) must return exactly the two stuck received events ordered oldest first.
	stuck, err := outboxSvc.FindStuckPaymentEvents(ctx, 0, 10)
	require.NoError(t, err)
	require.Len(t, stuck, 2)
	assert.Equal(t, "evt_stuck_6m", stuck[0].ProviderEventID)
	assert.Equal(t, "evt_stuck_5m", stuck[1].ProviderEventID)
}

func TestGetModelQoSTelemetryAndStrictIsolation(t *testing.T) {
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	now := int64(1_800_600_000)
	qosSvc := NewQoSService(db)
	qosSvc.now = func() int64 { return now }
	ctx := context.Background()

	const targetModelID int64 = 777

	// Seed 20 operations in [now-3600, now]: 18 succeeded, 2 failed.
	// Latencies: 100, 200, ..., 2000 (P50=1000, P95=1900).
	// TTFTs:      10,  20, ...,  200 (P50=100,  P95=190).
	for i := range 20 {
		pubID, err := NewPublicID(opPublicIDPrefix)
		require.NoError(t, err)
		execState := ExecStateSucceeded
		if i >= 18 {
			execState = ExecStateFailed
		}
		op := Operation{
			PublicID:       pubID,
			RootRequestID:  pubID,
			RequestID:      pubID,
			OrganizationID: 1,
			ProjectID:      2,
			OperationType:  "chat.completions",
			Scenario:       "text",
			RequestedModel: "model-qos-test",
			CatalogModelID: targetModelID,
			PayloadHash:    SHA256Hex(pubID),
			ExecutionState: execState,
			DeliveryState:  DeliveryStateReady,
			FundingState:   FundingStateSettled,
			LatencyMs:      int64((i + 1) * 100),
			TTFTMs:         int64((i + 1) * 10),
			Version:        1,
			CreatedAt:      now - int64(20-i)*60,
			UpdatedAt:      now - int64(20-i)*60,
		}
		require.NoError(t, db.Create(&op).Error)
	}

	// Seed 1 out-of-window operation (2h ago) and 1 other-model operation — must be excluded.
	for _, extra := range []struct {
		modelID   int64
		createdAt int64
	}{
		{modelID: targetModelID, createdAt: now - 7200},
		{modelID: targetModelID + 1, createdAt: now - 60},
	} {
		pubID, err := NewPublicID(opPublicIDPrefix)
		require.NoError(t, err)
		require.NoError(t, db.Create(&Operation{
			PublicID:       pubID,
			RootRequestID:  pubID,
			RequestID:      pubID,
			OrganizationID: 1,
			ProjectID:      2,
			OperationType:  "chat.completions",
			Scenario:       "text",
			RequestedModel: "excluded",
			CatalogModelID: extra.modelID,
			PayloadHash:    SHA256Hex(pubID),
			ExecutionState: ExecStateFailed,
			DeliveryState:  DeliveryStatePending,
			FundingState:   FundingStateReleased,
			LatencyMs:      99999,
			TTFTMs:         99999,
			Version:        1,
			CreatedAt:      extra.createdAt,
			UpdatedAt:      extra.createdAt,
		}).Error)
	}

	// Seed 2 in-flight operations in window — must NOT dilute AvailabilityRate / ErrorRate (terminal-only denominator).
	for _, inflightState := range []string{ExecStateDispatching, ExecStateRunning} {
		pubID, err := NewPublicID(opPublicIDPrefix)
		require.NoError(t, err)
		require.NoError(t, db.Create(&Operation{
			PublicID:       pubID,
			RootRequestID:  pubID,
			RequestID:      pubID,
			OrganizationID: 1,
			ProjectID:      2,
			OperationType:  "chat.completions",
			Scenario:       "text",
			RequestedModel: "model-qos-test",
			CatalogModelID: targetModelID,
			PayloadHash:    SHA256Hex(pubID),
			ExecutionState: inflightState,
			DeliveryState:  DeliveryStatePending,
			FundingState:   FundingStateReserved,
			Version:        1,
			CreatedAt:      now - 10,
			UpdatedAt:      now - 10,
		}).Error)
	}

	telemetry, err := qosSvc.GetModelQoS(ctx, targetModelID, time.Hour)
	require.NoError(t, err)
	assert.Equal(t, targetModelID, telemetry.CatalogModelID)
	assert.Equal(t, int64(3600), telemetry.WindowSeconds)
	assert.Equal(t, int64(22), telemetry.TotalRequests)
	assert.Equal(t, int64(18), telemetry.SucceededCount)
	assert.Equal(t, int64(2), telemetry.FailedCount)
	assert.InDelta(t, 0.90, telemetry.AvailabilityRate, 1e-9)
	assert.InDelta(t, 0.10, telemetry.ErrorRate, 1e-9)
	assert.Equal(t, int64(1000), telemetry.LatencyP50Ms)
	assert.Equal(t, int64(1900), telemetry.LatencyP95Ms)
	assert.Equal(t, int64(100), telemetry.TTFTP50Ms)
	assert.Equal(t, int64(190), telemetry.TTFTP95Ms)

	// Window > 24h is capped at 24h (86400s).
	cappedTelemetry, err := qosSvc.GetModelQoS(ctx, targetModelID, 72*time.Hour)
	require.NoError(t, err)
	assert.Equal(t, int64(24*3600), cappedTelemetry.WindowSeconds)

	// Verify STRICT ISOLATION: serialized telemetry JSON MUST NEVER contain upstream/provider/channel/binding/cost fields.
	raw, err := common.Marshal(telemetry)
	require.NoError(t, err)
	jsonText := strings.ToLower(string(raw))
	for _, forbidden := range []string{
		"provider",
		"channel",
		"binding",
		"cost",
		"upstream",
		"credential",
	} {
		assert.NotContains(t, jsonText, forbidden, "ModelQoSTelemetry must never leak %q", forbidden)
	}
}
