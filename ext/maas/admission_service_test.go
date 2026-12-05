package maas

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type admissionTestFixture struct {
	db           *gorm.DB
	clock        *time.Time
	admissionSvc *AdmissionService
	ledgerSvc    *LedgerService
	org          Organization
	acct         *BillingAccount
	model        *CatalogModel
	principal    MaaSPrincipal
}

func setupAdmissionTestFixture(t *testing.T, saleExpr, costExpr string, initialQuota int64) admissionTestFixture {
	t.Helper()
	ctx := context.Background()
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	now := time.Unix(1_760_000_000, 0).UTC()
	clock := func() time.Time { return now }

	catalogSvc := NewCatalogService(db)
	catalogSvc.now = func() int64 { return now.Unix() }
	pricingSvc := NewPricingService(db, clock)
	ledgerSvc := NewLedgerService(db, clock)
	admissionSvc := NewAdmissionService(db, clock)

	org := createLedgerTestOrg(t, db, "Admission Regression Org", 301)
	projPubID, err := NewPublicID(PrefixProject)
	require.NoError(t, err)
	proj := Project{
		PublicID:       projPubID,
		OrganizationID: org.ID,
		Name:           "Regression Project",
		Status:         StatusActive,
		Version:        1,
		CreatedAt:      now.Unix(),
		UpdatedAt:      now.Unix(),
	}
	require.NoError(t, db.Create(&proj).Error)

	acct, err := ledgerSvc.EnsureAccount(ctx, org.ID)
	require.NoError(t, err)
	if initialQuota > 0 {
		_, err = ledgerSvc.Deposit(ctx, DepositInput{
			BusinessKey:    "dep:adm-reg:init",
			OrganizationID: org.ID,
			AmountQuota:    initialQuota,
			Currency:       "USD",
		})
		require.NoError(t, err)
	}

	prod, err := catalogSvc.CreateProduct(ctx, CreateProductInput{
		ProductKey:   "reg-chat",
		Name:         "Regression Chat",
		DeveloperKey: "acme",
	})
	require.NoError(t, err)
	mdl, err := catalogSvc.CreateCatalogModel(ctx, CreateCatalogModelInput{
		PublicModelID: "acme/reg-chat",
		ProductID:     prod.ID,
		Visibility:    VisibilityPublic,
	})
	require.NoError(t, err)
	rev, err := catalogSvc.CreateRevision(ctx, mdl.PublicID, CreateRevisionInput{
		Revision:         "2026-07",
		CapabilitySchema: languageChatResponsesSchema,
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
			{Operation: OperationChat, Scenario: DefaultScenario},
			{Operation: OperationResponses, Scenario: DefaultScenario},
		},
		ChannelID:     55,
		UpstreamModel: "upstream-reg-chat",
		Protocol:      "openai-chat",
	})
	require.NoError(t, err)
	insertTrustedContractVerification(t, db, *binding, *rev, OperationChat, DefaultScenario, now.Unix())
	insertTrustedContractVerification(t, db, *binding, *rev, OperationResponses, DefaultScenario, now.Unix())

	saleRev, err := pricingSvc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:       PriceKindSale,
		TargetType: PriceTargetModelRevision,
		TargetID:   rev.ID,
		Revision:   "sale-v1",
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

	_, err = catalogSvc.PublishRevisionWithCAS(ctx, rev.PublicID, rev.Version)
	require.NoError(t, err)

	encodedScenarios, err := MarshalOperationScenarios([]OperationScenario{
		{Operation: OperationChat, Scenario: DefaultScenario},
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
		ProjectKeyID:   88,
		OrganizationID: org.ID,
		ProjectID:      proj.ID,
		Scopes: []KeyModelScope{
			{
				ModelID: mdl.PublicID,
				OperationScenarios: []OperationScenario{
					{Operation: OperationChat, Scenario: DefaultScenario},
				},
			},
		},
	}

	return admissionTestFixture{
		db:           db,
		clock:        &now,
		admissionSvc: admissionSvc,
		ledgerSvc:    ledgerSvc,
		org:          org,
		acct:         acct,
		model:        mdl,
		principal:    principal,
	}
}

func TestAdmissionSettleMultimodalAndRequestRules(t *testing.T) {
	saleExpr := `len <= 1000 ? tier("std", (p * 4 + c * 16 + img * 8 + img_cr * 2 + img_o * 20 + ai * 10 + ao * 30) * (header("x-fast") == "1" ? 2 : 1)) : tier("long", p * 8 + c * 32 + img * 8 + img_cr * 2 + img_o * 20 + ai * 10 + ao * 30)`
	costExpr := `tier("base", p * 2 + c * 8 + img * 4 + img_cr * 1 + img_o * 10 + ai * 5 + ao * 15)`
	fx := setupAdmissionTestFixture(t, saleExpr, costExpr, 1_000_000)
	ctx := context.Background()

	maxTok := int64(2000)
	admitted, err := fx.admissionSvc.AdmitLanguageOperation(ctx, AdmitLanguageInput{
		Principal:             fx.principal,
		ModelID:               fx.model.PublicModelID,
		Operation:             OperationChat,
		Scenario:              DefaultScenario,
		PayloadHash:           SHA256Hex("mm-req-1"),
		IdempotencyKey:        "idem-mm-1",
		EstimatedPromptTokens: 1000,
		MaxTokens:             &maxTok,
		Headers:               map[string]string{"x-fast": "1"},
	})
	require.NoError(t, err)

	// Inclusive mode: PromptTokens=900 already includes CacheReadTokens=200, so len=900 <= 1000 ("std" tier).
	// p = 900 - 100(img) - 50(img_cr) - 100(ai) = 650; c = 200 - 20(img_o) - 40(ao) = 140
	// sale = (650*4 + 140*16 + 100*8 + 50*2 + 20*20 + 100*10 + 40*30) * 2 / 1e6 * 500000 = 8340
	// cost = (650*2 + 140*8 + 100*4 + 50*1 + 20*10 + 100*5 + 40*15) / 1e6 * 500000 = 2085
	settled, err := fx.admissionSvc.SettleLanguageOperation(ctx, SettleLanguageInput{
		OrganizationID:    fx.org.ID,
		OperationID:       admitted.Operation.ID,
		AttemptID:         admitted.Attempt.ID,
		ExpectedVersion:   admitted.Operation.Version,
		ProviderRequestID: "prov-mm-1",
		HTTPStatus:        200,
		PromptTokens:      900,
		CompletionTokens:  200,
		CacheReadTokens:   200,
		ImageInputTokens:  100,
		ImageCacheTokens:  50,
		ImageOutputTokens: 20,
		AudioInputTokens:  100,
		AudioOutputTokens: 40,
		Headers:           map[string]string{"x-fast": "1"},
		Body:              []byte(`{"tier":"fast"}`),
	})
	require.NoError(t, err)
	assert.Equal(t, int64(8340), settled.CapturedQuota)
	assert.Equal(t, int64(2085), settled.ActualCostQuota)
	assert.Equal(t, FundingStateSettled, settled.Operation.FundingState)
	assert.Equal(t, ExecStateSucceeded, settled.Operation.ExecutionState)
}

func TestAdmissionSettleAtomicRollbackOnVersionConflict(t *testing.T) {
	fx := setupAdmissionTestFixture(t, `tier("base", p * 4 + c * 16)`, `tier("base", p * 2 + c * 8)`, 1_000_000)
	ctx := context.Background()

	maxTok := int64(1000)
	admitted, err := fx.admissionSvc.AdmitLanguageOperation(ctx, AdmitLanguageInput{
		Principal:             fx.principal,
		ModelID:               fx.model.PublicModelID,
		Operation:             OperationChat,
		Scenario:              DefaultScenario,
		PayloadHash:           SHA256Hex("atomic-req-1"),
		IdempotencyKey:        "idem-atomic-1",
		EstimatedPromptTokens: 500,
		MaxTokens:             &maxTok,
	})
	require.NoError(t, err)

	// Stale ExpectedVersion must fail and roll back every table in the single settlement tx.
	_, err = fx.admissionSvc.SettleLanguageOperation(ctx, SettleLanguageInput{
		OrganizationID:  fx.org.ID,
		OperationID:     admitted.Operation.ID,
		AttemptID:       admitted.Attempt.ID,
		ExpectedVersion: admitted.Operation.Version + 99,
		PromptTokens:    500,
		CompletionTokens: 200,
	})
	require.ErrorIs(t, err, ErrVersionConflict)

	var op Operation
	require.NoError(t, fx.db.First(&op, admitted.Operation.ID).Error)
	assert.Equal(t, ExecStateDispatching, op.ExecutionState)

	var res FundReservation
	require.NoError(t, fx.db.Where("operation_id = ?", admitted.Operation.ID).First(&res).Error)
	assert.Equal(t, ReservationStateReserved, res.State)

	var att OperationAttempt
	require.NoError(t, fx.db.First(&att, admitted.Attempt.ID).Error)
	assert.Equal(t, AttemptSubmitPending, att.SubmitState)

	var chargeCount, usageCount, outboxCount int64
	require.NoError(t, fx.db.Model(&ChargeRecord{}).Where("operation_id = ?", admitted.Operation.ID).Count(&chargeCount).Error)
	require.NoError(t, fx.db.Model(&UsageEvent{}).Where("operation_id = ?", admitted.Operation.ID).Count(&usageCount).Error)
	require.NoError(t, fx.db.Model(&OutboxEvent{}).Count(&outboxCount).Error)
	assert.Equal(t, int64(0), chargeCount)
	assert.Equal(t, int64(0), usageCount)
	assert.Equal(t, int64(0), outboxCount)
}

func TestAdmissionSettleExpiredReservationFullAndShortfall(t *testing.T) {
	// Initial balance: 50,000 quota.
	fx := setupAdmissionTestFixture(t, `tier("base", p * 4 + c * 16)`, `tier("base", p * 2 + c * 8)`, 50_000)
	ctx := context.Background()

	maxTok := int64(1000)
	// Case 1: Reservation expires, but account has enough available_quota to cover full charge.
	admitted1, err := fx.admissionSvc.AdmitLanguageOperation(ctx, AdmitLanguageInput{
		Principal:             fx.principal,
		ModelID:               fx.model.PublicModelID,
		Operation:             OperationChat,
		Scenario:              DefaultScenario,
		PayloadHash:           SHA256Hex("exp-full-1"),
		IdempotencyKey:        "idem-exp-full-1",
		EstimatedPromptTokens: 1000,
		MaxTokens:             &maxTok,
		ReservationTTL:        time.Minute,
	})
	require.NoError(t, err)

	*fx.clock = fx.clock.Add(2 * time.Minute)
	expiredCount, err := fx.ledgerSvc.ExpireStaleReservations(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, 1, expiredCount)

	// Actual sale = (1000*4 + 500*16) / 1e6 * 500000 = 6000
	settled1, err := fx.admissionSvc.SettleLanguageOperation(ctx, SettleLanguageInput{
		OrganizationID:   fx.org.ID,
		OperationID:      admitted1.Operation.ID,
		AttemptID:        admitted1.Attempt.ID,
		ExpectedVersion:  admitted1.Operation.Version,
		PromptTokens:     1000,
		CompletionTokens: 500,
	})
	require.NoError(t, err)
	assert.Equal(t, ExecStateSucceeded, settled1.Operation.ExecutionState)
	assert.Equal(t, FundingStateSettled, settled1.Operation.FundingState)
	assert.Equal(t, int64(6000), settled1.CapturedQuota)
	assert.Equal(t, int64(0), settled1.BillingOp.UncoveredQuota)
	assert.Equal(t, ReservationStateSettled, settled1.Reservation.State)

	// Case 2: Reservation expires and available_quota is drained below sale charge -> partial debit + reconciliation_required.
	admitted2, err := fx.admissionSvc.AdmitLanguageOperation(ctx, AdmitLanguageInput{
		Principal:             fx.principal,
		ModelID:               fx.model.PublicModelID,
		Operation:             OperationChat,
		Scenario:              DefaultScenario,
		PayloadHash:           SHA256Hex("exp-short-2"),
		IdempotencyKey:        "idem-exp-short-2",
		EstimatedPromptTokens: 1000,
		MaxTokens:             &maxTok,
		ReservationTTL:        time.Minute,
	})
	require.NoError(t, err)

	*fx.clock = fx.clock.Add(2 * time.Minute)
	expiredCount, err = fx.ledgerSvc.ExpireStaleReservations(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, 1, expiredCount)

	// Remaining available_quota is 44,000. Drain 42,000 via reversal so only 2,000 remains.
	_, err = fx.ledgerSvc.ApplyPaymentReversal(ctx, PaymentReversalInput{
		BusinessKey:    "rev:drain:shortfall",
		OrganizationID: fx.org.ID,
		Type:           BillingOpTypeAdjustment,
		RequestedQuota: 42_000,
	})
	require.NoError(t, err)

	// Actual sale = 6000, available = 2000 -> applied = 2000, uncovered = 4000.
	settled2, err := fx.admissionSvc.SettleLanguageOperation(ctx, SettleLanguageInput{
		OrganizationID:   fx.org.ID,
		OperationID:      admitted2.Operation.ID,
		AttemptID:        admitted2.Attempt.ID,
		ExpectedVersion:  admitted2.Operation.Version,
		PromptTokens:     1000,
		CompletionTokens: 500,
	})
	require.NoError(t, err)
	assert.Equal(t, ExecStateSucceeded, settled2.Operation.ExecutionState)
	assert.Equal(t, FundingStateReconciliationRequired, settled2.Operation.FundingState)
	assert.Equal(t, int64(2000), settled2.CapturedQuota)
	assert.Equal(t, int64(2000), settled2.BillingOp.AppliedQuota)
	assert.Equal(t, int64(4000), settled2.BillingOp.UncoveredQuota)
	assert.Equal(t, int64(6000), settled2.SaleCharge.AmountQuota)
	assert.Equal(t, BillingOpStateReconcile, settled2.BillingOp.State)

	recon, err := fx.ledgerSvc.ReconcileAccount(ctx, fx.acct.ID)
	require.NoError(t, err)
	assert.False(t, recon.Drifted)
}
