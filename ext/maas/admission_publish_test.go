package maas

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const languageChatResponsesSchema = `{
  "modalities": ["text"],
  "operations": [
    {
      "operation": "chat",
      "scenario": "default",
      "input_modalities": ["text"],
      "output_modalities": ["text"],
      "parameters": {
        "max_tokens": {"type": "integer", "min": 1, "max": 8192}
      }
    },
    {
      "operation": "responses",
      "scenario": "default",
      "input_modalities": ["text"],
      "output_modalities": ["text"],
      "parameters": {
        "max_output_tokens": {"type": "integer", "min": 1, "max": 8192}
      }
    }
  ]
}`

func insertTrustedContractVerification(
	t *testing.T,
	db *gorm.DB,
	binding EndpointBinding,
	rev ModelRevision,
	op, scenario string,
	nowUnix int64,
) {
	t.Helper()
	verif := CapabilityVerification{
		BindingID:         binding.ID,
		Operation:         op,
		Scenario:          scenario,
		ContractHash:      rev.SchemaHash,
		ConfigFingerprint: binding.ConfigFingerprint,
		EvidenceKind:      EvidenceKindContractTest,
		EvidenceRef:       "ci://contract-test/pass",
		Result:            VerificationResultPassed,
		VerifiedAt:        nowUnix - 60,
		ExpiresAt:         nowUnix + 3600,
		ActorUserID:       101,
		CreatedAt:         nowUnix - 60,
	}
	require.NoError(t, db.Create(&verif).Error)
}

func TestPublishRevision_ReadinessAndAntiInversionGate(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	fixedTime := time.Unix(testClockNow, 0).UTC()
	clock := func() time.Time { return fixedTime }

	catalogSvc := NewCatalogService(db)
	catalogSvc.now = func() int64 { return fixedTime.Unix() }
	pricingSvc := NewPricingService(db, clock)

	prod, err := catalogSvc.CreateProduct(ctx, CreateProductInput{
		ProductKey:   "acme-llm",
		Name:         "Acme LLM",
		DeveloperKey: "acme",
	})
	require.NoError(t, err)

	model, err := catalogSvc.CreateCatalogModel(ctx, CreateCatalogModelInput{
		PublicModelID: "acme/gpt-p2",
		ProductID:     prod.ID,
		Visibility:    VisibilityPublic,
	})
	require.NoError(t, err)

	rev, err := catalogSvc.CreateRevision(ctx, model.PublicID, CreateRevisionInput{
		Revision:         "2026-06",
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
		ChannelID:     10,
		UpstreamModel: "upstream-gpt-p2",
		Protocol:      "openai-chat",
	})
	require.NoError(t, err)

	insertTrustedContractVerification(t, db, *binding, *rev, OperationChat, DefaultScenario, fixedTime.Unix())
	insertTrustedContractVerification(t, db, *binding, *rev, OperationResponses, DefaultScenario, fixedTime.Unix())

	// 1. Without pricing -> readiness shows pricing_not_ready, funding=ready, delivery=ready; Publish fails with ErrPricingNotReady.
	readiness, err := catalogSvc.GetRevisionReadiness(ctx, rev.PublicID, fixedTime.Unix())
	require.NoError(t, err)
	assert.False(t, readiness.Callable)
	assert.Equal(t, ReadinessStatusReady, readiness.Checks["schema"].Status)
	assert.Equal(t, ReadinessStatusReady, readiness.Checks["route"].Status)
	assert.Equal(t, ReadinessStatusReady, readiness.Checks["evidence"].Status)
	assert.Equal(t, ReadinessStatusNotReady, readiness.Checks["pricing"].Status)
	assert.Equal(t, []string{ReasonPricingNotReady}, readiness.Checks["pricing"].Reasons)
	assert.Equal(t, ReadinessStatusReady, readiness.Checks["funding"].Status)
	assert.Equal(t, ReadinessStatusReady, readiness.Checks["delivery"].Status)

	err = catalogSvc.PublishRevision(ctx, rev.PublicID)
	require.ErrorIs(t, err, ErrPricingNotReady)

	// 2. Attach published sale price (p*2 + c*10) and inverted published cost price (p*5 + c*20).
	saleRev, err := pricingSvc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:       PriceKindSale,
		TargetType: PriceTargetModelRevision,
		TargetID:   rev.ID,
		Revision:   "sale-v1",
		Expression: `tier("base", p * 2 + c * 10)`,
	})
	require.NoError(t, err)
	saleRev, err = pricingSvc.PublishPriceRevision(ctx, saleRev.PublicID, saleRev.Version)
	require.NoError(t, err)

	costRev, err := pricingSvc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:       PriceKindCost,
		TargetType: PriceTargetEndpointBinding,
		TargetID:   binding.ID,
		Revision:   "cost-v1",
		Expression: `tier("base", p * 5 + c * 20)`,
	})
	require.NoError(t, err)
	costRev, err = pricingSvc.PublishPriceRevision(ctx, costRev.PublicID, costRev.Version)
	require.NoError(t, err)

	// Reject attaching a cost revision as SalePriceRevisionID.
	_, err = catalogSvc.UpdateOrValidateRevision(ctx, rev.PublicID, UpdateRevisionInput{
		SalePriceRevisionID: &costRev.ID,
		ExpectedVersion:     rev.Version,
	})
	require.ErrorIs(t, err, ErrCatalogInvalidInput)

	rev, err = catalogSvc.UpdateOrValidateRevision(ctx, rev.PublicID, UpdateRevisionInput{
		SalePriceRevisionID: &saleRev.ID,
		ExpectedVersion:     rev.Version,
	})
	require.NoError(t, err)
	assert.Equal(t, saleRev.ID, rev.SalePriceRevisionID)

	binding, err = catalogSvc.UpdateBinding(ctx, binding.PublicID, UpdateBindingInput{
		CostPriceRevisionID: &costRev.ID,
		ExpectedVersion:     binding.Version,
	})
	require.NoError(t, err)
	assert.Equal(t, costRev.ID, binding.CostPriceRevisionID)

	readiness, err = catalogSvc.GetRevisionReadiness(ctx, rev.PublicID, fixedTime.Unix())
	require.NoError(t, err)
	assert.Equal(t, ReadinessStatusNotReady, readiness.Checks["pricing"].Status)
	assert.Equal(t, []string{ReasonPriceInversion}, readiness.Checks["pricing"].Reasons)

	_, err = catalogSvc.PublishRevisionWithCAS(ctx, rev.PublicID, rev.Version)
	require.ErrorIs(t, err, ErrPriceInversion)

	// 3. Approve subsidy whitelist on binding -> passes readiness, CAS mismatch fails, valid CAS publishes.
	subsidyOn := 1
	binding, err = catalogSvc.UpdateBinding(ctx, binding.PublicID, UpdateBindingInput{
		SubsidyApproved: &subsidyOn,
		ExpectedVersion: binding.Version,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, binding.SubsidyApproved)

	readiness, err = catalogSvc.GetRevisionReadiness(ctx, rev.PublicID, fixedTime.Unix())
	require.NoError(t, err)
	assert.Equal(t, ReadinessStatusReady, readiness.Checks["pricing"].Status)
	assert.Empty(t, readiness.NotReadyReasons)
	assert.False(t, readiness.Callable) // Not yet published.

	_, err = catalogSvc.PublishRevisionWithCAS(ctx, rev.PublicID, rev.Version+99)
	require.ErrorIs(t, err, ErrVersionConflict)

	publishedRev, err := catalogSvc.PublishRevisionWithCAS(ctx, rev.PublicID, rev.Version)
	require.NoError(t, err)
	assert.Equal(t, RevisionLifecyclePublished, publishedRev.Lifecycle)
	assert.Equal(t, rev.Version+1, publishedRev.Version)

	var reloadedModel CatalogModel
	require.NoError(t, db.Where("id = ?", model.ID).First(&reloadedModel).Error)
	assert.Equal(t, publishedRev.ID, reloadedModel.ActiveRevisionID)
	assert.Equal(t, model.Version+1, reloadedModel.Version)

	readiness, err = catalogSvc.GetRevisionReadiness(ctx, publishedRev.PublicID, fixedTime.Unix())
	require.NoError(t, err)
	assert.True(t, readiness.Callable)
	assert.Empty(t, readiness.NotReadyReasons)

	// 3b. TargetID ownership & post-publish anti-inversion bypass protection.
	foreignSale, err := pricingSvc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:       PriceKindSale,
		TargetType: PriceTargetModelRevision,
		TargetID:   rev.ID + 9999,
		Revision:   "foreign-sale",
		Expression: `tier("base", p * 4 + c * 16)`,
	})
	require.NoError(t, err)
	foreignCost, err := pricingSvc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:       PriceKindCost,
		TargetType: PriceTargetEndpointBinding,
		TargetID:   binding.ID + 9999,
		Revision:   "foreign-cost",
		Expression: `tier("base", p * 1 + c * 5)`,
	})
	require.NoError(t, err)
	_, err = catalogSvc.UpdateBinding(ctx, binding.PublicID, UpdateBindingInput{
		CostPriceRevisionID: &foreignCost.ID,
		ExpectedVersion:     binding.Version,
	})
	require.ErrorIs(t, err, ErrCatalogInvalidInput)

	// Post-publish CreateBinding without published cost price fails with ErrPricingNotReady.
	_, err = catalogSvc.CreateBinding(ctx, publishedRev.PublicID, CreateBindingInput{
		OperationScenarios: []OperationScenario{{Operation: OperationChat, Scenario: DefaultScenario}},
		ChannelID:          19,
		UpstreamModel:      "upstream-bypass",
		Protocol:           "openai-chat",
	})
	require.ErrorIs(t, err, ErrPricingNotReady)

	// Post-publish CreateBinding with inverted published cost price fails with ErrPriceInversion.
	revLevelInvertedCost, err := pricingSvc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:       PriceKindCost,
		TargetType: PriceTargetModelRevision,
		TargetID:   publishedRev.ID,
		Revision:   "cost-rev-inverted",
		Expression: `tier("base", p * 6 + c * 25)`,
	})
	require.NoError(t, err)
	revLevelInvertedCost, err = pricingSvc.PublishPriceRevision(ctx, revLevelInvertedCost.PublicID, revLevelInvertedCost.Version)
	require.NoError(t, err)
	_, err = catalogSvc.CreateBinding(ctx, publishedRev.PublicID, CreateBindingInput{
		OperationScenarios:  []OperationScenario{{Operation: OperationChat, Scenario: DefaultScenario}},
		ChannelID:           19,
		UpstreamModel:       "upstream-bypass",
		Protocol:            "openai-chat",
		CostPriceRevisionID: revLevelInvertedCost.ID,
	})
	require.ErrorIs(t, err, ErrPriceInversion)

	// Post-publish UpdateBinding disabling subsidy on inverted binding fails with ErrPriceInversion.
	subsidyOff := 0
	_, err = catalogSvc.UpdateBinding(ctx, binding.PublicID, UpdateBindingInput{
		SubsidyApproved: &subsidyOff,
		ExpectedVersion: binding.Version,
	})
	require.ErrorIs(t, err, ErrPriceInversion)

	// Post-publish UpdateBinding with draft cost price fails with ErrPricingNotReady.
	draftCost, err := pricingSvc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:       PriceKindCost,
		TargetType: PriceTargetEndpointBinding,
		TargetID:   binding.ID,
		Revision:   "cost-draft-v2",
		Expression: `tier("base", p * 1 + c * 5)`,
	})
	require.NoError(t, err)
	_, err = catalogSvc.UpdateBinding(ctx, binding.PublicID, UpdateBindingInput{
		CostPriceRevisionID: &draftCost.ID,
		ExpectedVersion:     binding.Version,
	})
	require.ErrorIs(t, err, ErrPricingNotReady)

	// Verify foreign sale price TargetID rejected on validated revision and inactive model blocked from publish.
	inactiveModel, err := catalogSvc.CreateCatalogModel(ctx, CreateCatalogModelInput{
		PublicModelID: "acme/disabled-model",
		ProductID:     prod.ID,
		Visibility:    VisibilityPublic,
		Status:        CatalogStatusDisabled,
	})
	require.NoError(t, err)
	inactiveRev, err := catalogSvc.CreateRevision(ctx, inactiveModel.PublicID, CreateRevisionInput{
		Revision:         "2026-06",
		CapabilitySchema: languageChatResponsesSchema,
		SchemaVersion:    1,
	})
	require.NoError(t, err)
	inactiveRev, err = catalogSvc.UpdateOrValidateRevision(ctx, inactiveRev.PublicID, UpdateRevisionInput{
		Validate:        true,
		ExpectedVersion: inactiveRev.Version,
	})
	require.NoError(t, err)
	_, err = catalogSvc.UpdateOrValidateRevision(ctx, inactiveRev.PublicID, UpdateRevisionInput{
		SalePriceRevisionID: &foreignSale.ID,
		ExpectedVersion:     inactiveRev.Version,
	})
	require.ErrorIs(t, err, ErrCatalogInvalidInput)
	_, err = catalogSvc.PublishRevisionWithCAS(ctx, inactiveRev.PublicID, inactiveRev.Version)
	require.ErrorIs(t, err, ErrCatalogConflict)

	// 4. P5 unlocked audio revision reports delivery=ready and can publish.
	audioSchema := `{"modalities":["text","audio"],"operations":[{"operation":"audio.synthesize","scenario":"default","input_modalities":["text"],"output_modalities":["audio"]}]}`
	mediaModel, err := catalogSvc.CreateCatalogModel(ctx, CreateCatalogModelInput{
		PublicModelID: "acme/audio-p5",
		ProductID:     prod.ID,
		Visibility:    VisibilityPublic,
	})
	require.NoError(t, err)
	mediaRev, err := catalogSvc.CreateRevision(ctx, mediaModel.PublicID, CreateRevisionInput{
		Revision:         "2026-06",
		CapabilitySchema: audioSchema,
		SchemaVersion:    1,
	})
	require.NoError(t, err)
	mediaRev, err = catalogSvc.UpdateOrValidateRevision(ctx, mediaRev.PublicID, UpdateRevisionInput{
		Validate:        true,
		ExpectedVersion: mediaRev.Version,
	})
	require.NoError(t, err)
	mediaBinding, err := catalogSvc.CreateBinding(ctx, mediaRev.PublicID, CreateBindingInput{
		OperationScenarios: []OperationScenario{
			{Operation: OperationAudioSynthesize, Scenario: DefaultScenario},
		},
		ChannelID:     11,
		UpstreamModel: "upstream-audio-p5",
		Protocol:      "openai-audio",
	})
	require.NoError(t, err)
	insertTrustedContractVerification(t, db, *mediaBinding, *mediaRev, OperationAudioSynthesize, DefaultScenario, fixedTime.Unix())

	mediaSaleRev, err := pricingSvc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:       PriceKindSale,
		TargetType: PriceTargetModelRevision,
		TargetID:   mediaRev.ID,
		Revision:   "sale-v1",
		Unit:       PriceUnitAudio,
		Expression: `u("characters") * 0.000015`,
	})
	require.NoError(t, err)
	mediaSaleRev, err = pricingSvc.PublishPriceRevision(ctx, mediaSaleRev.PublicID, mediaSaleRev.Version)
	require.NoError(t, err)
	mediaCostRev, err := pricingSvc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:       PriceKindCost,
		TargetType: PriceTargetEndpointBinding,
		TargetID:   mediaBinding.ID,
		Revision:   "cost-v1",
		Unit:       PriceUnitAudio,
		Expression: `u("characters") * 0.000010`,
	})
	require.NoError(t, err)
	mediaCostRev, err = pricingSvc.PublishPriceRevision(ctx, mediaCostRev.PublicID, mediaCostRev.Version)
	require.NoError(t, err)

	mediaRev, err = catalogSvc.UpdateOrValidateRevision(ctx, mediaRev.PublicID, UpdateRevisionInput{
		SalePriceRevisionID: &mediaSaleRev.ID,
		ExpectedVersion:     mediaRev.Version,
	})
	require.NoError(t, err)
	_, err = catalogSvc.UpdateBinding(ctx, mediaBinding.PublicID, UpdateBindingInput{
		CostPriceRevisionID: &mediaCostRev.ID,
		ExpectedVersion:     mediaBinding.Version,
	})
	require.NoError(t, err)

	mediaReadiness, err := catalogSvc.GetRevisionReadiness(ctx, mediaRev.PublicID, fixedTime.Unix())
	require.NoError(t, err)
	assert.Equal(t, ReadinessStatusReady, mediaReadiness.Checks["delivery"].Status)
	assert.Empty(t, mediaReadiness.NotReadyReasons)
	assert.False(t, mediaReadiness.Callable) // Not yet published.

	publishedMediaRev, err := catalogSvc.PublishRevisionWithCAS(ctx, mediaRev.PublicID, mediaRev.Version)
	require.NoError(t, err)
	assert.Equal(t, RevisionLifecyclePublished, publishedMediaRev.Lifecycle)

	publishedMediaReadiness, err := catalogSvc.GetRevisionReadiness(ctx, publishedMediaRev.PublicID, fixedTime.Unix())
	require.NoError(t, err)
	assert.Equal(t, ReadinessStatusReady, publishedMediaReadiness.Checks["delivery"].Status)
	assert.True(t, publishedMediaReadiness.Callable)
}

func TestAdmissionService_EndToEndLanguageLifecycle(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	fixedTime := time.Unix(testClockNow, 0).UTC()
	clock := func() time.Time { return fixedTime }

	catalogSvc := NewCatalogService(db)
	catalogSvc.now = func() int64 { return fixedTime.Unix() }
	pricingSvc := NewPricingService(db, clock)
	ledgerSvc := NewLedgerService(db, clock)
	admissionSvc := NewAdmissionService(db, clock)

	// Setup org & project.
	org := createLedgerTestOrg(t, db, "Admission Test Org", 201)
	projPubID, err := NewPublicID(PrefixProject)
	require.NoError(t, err)
	proj := Project{
		PublicID:       projPubID,
		OrganizationID: org.ID,
		Name:           "Prod Inference",
		Status:         StatusActive,
		Version:        1,
		CreatedAt:      fixedTime.Unix(),
		UpdatedAt:      fixedTime.Unix(),
	}
	require.NoError(t, db.Create(&proj).Error)

	// Deposit initial funds (1,000,000 quota = $2.00).
	acct, err := ledgerSvc.EnsureAccount(ctx, org.ID)
	require.NoError(t, err)
	_, err = ledgerSvc.Deposit(ctx, DepositInput{
		BusinessKey:    "dep:adm:init:1",
		OrganizationID: org.ID,
		AmountQuota:    1_000_000,
		Currency:       "USD",
		SourceAmount:   "2.00",
	})
	require.NoError(t, err)

	// Setup published language model with sale ($4/$16 per 1M) and cost ($2/$8 per 1M).
	prod, err := catalogSvc.CreateProduct(ctx, CreateProductInput{
		ProductKey:   "acme-chat",
		Name:         "Acme Chat",
		DeveloperKey: "acme",
	})
	require.NoError(t, err)
	model, err := catalogSvc.CreateCatalogModel(ctx, CreateCatalogModelInput{
		PublicModelID: "acme/chat-pro",
		ProductID:     prod.ID,
		Visibility:    VisibilityPublic,
	})
	require.NoError(t, err)
	rev, err := catalogSvc.CreateRevision(ctx, model.PublicID, CreateRevisionInput{
		Revision:         "2026-06",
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
		ChannelID:     42,
		UpstreamModel: "upstream-chat-pro",
		Protocol:      "openai-chat",
	})
	require.NoError(t, err)
	insertTrustedContractVerification(t, db, *binding, *rev, OperationChat, DefaultScenario, fixedTime.Unix())
	insertTrustedContractVerification(t, db, *binding, *rev, OperationResponses, DefaultScenario, fixedTime.Unix())

	saleRev, err := pricingSvc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:       PriceKindSale,
		TargetType: PriceTargetModelRevision,
		TargetID:   rev.ID,
		Revision:   "sale-v1",
		Expression: `tier("base", p * 4 + c * 16)`,
	})
	require.NoError(t, err)
	saleRev, err = pricingSvc.PublishPriceRevision(ctx, saleRev.PublicID, saleRev.Version)
	require.NoError(t, err)

	costRev, err := pricingSvc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:       PriceKindCost,
		TargetType: PriceTargetEndpointBinding,
		TargetID:   binding.ID,
		Revision:   "cost-v1",
		Expression: `tier("base", p * 2 + c * 8)`,
	})
	require.NoError(t, err)
	costRev, err = pricingSvc.PublishPriceRevision(ctx, costRev.PublicID, costRev.Version)
	require.NoError(t, err)

	rev, err = catalogSvc.UpdateOrValidateRevision(ctx, rev.PublicID, UpdateRevisionInput{
		SalePriceRevisionID: &saleRev.ID,
		ExpectedVersion:     rev.Version,
	})
	require.NoError(t, err)
	maxCostCap := int64(500_000)
	binding, err = catalogSvc.UpdateBinding(ctx, binding.PublicID, UpdateBindingInput{
		CostPriceRevisionID: &costRev.ID,
		MaxCostPerOperation: &maxCostCap,
		ExpectedVersion:     binding.Version,
	})
	require.NoError(t, err)

	rev, err = catalogSvc.PublishRevisionWithCAS(ctx, rev.PublicID, rev.Version)
	require.NoError(t, err)

	// Enable project model policy for chat/default.
	encodedScenarios, err := MarshalOperationScenarios([]OperationScenario{
		{Operation: OperationChat, Scenario: DefaultScenario},
	})
	require.NoError(t, err)
	require.NoError(t, db.Create(&ProjectModelPolicy{
		OrganizationID:     org.ID,
		ProjectID:          proj.ID,
		CatalogModelID:     model.ID,
		OperationScenarios: encodedScenarios,
		Status:             PolicyStatusActive,
		Version:            1,
		CreatedAt:          fixedTime.Unix(),
		UpdatedAt:          fixedTime.Unix(),
	}).Error)

	keyPrincipal := MaaSPrincipal{
		Kind:           PrincipalKindProjectKey,
		ProjectKeyID:   77,
		OrganizationID: org.ID,
		ProjectID:      proj.ID,
		Scopes: []KeyModelScope{
			{
				ModelID: model.PublicID,
				OperationScenarios: []OperationScenario{
					{Operation: OperationChat, Scenario: DefaultScenario},
				},
			},
		},
	}

	// Authorization & operation guards.
	maxTok := int64(2000)
	_, err = admissionSvc.AdmitLanguageOperation(ctx, AdmitLanguageInput{
		Principal: MaaSPrincipal{
			Kind:           PrincipalKindSession,
			ActorUserID:    201,
			OrganizationID: org.ID,
			ProjectID:      proj.ID,
		},
		ModelID:               model.PublicModelID,
		Operation:             OperationChat,
		Scenario:              DefaultScenario,
		PayloadHash:           SHA256Hex("req-1"),
		EstimatedPromptTokens: 1000,
		MaxTokens:             &maxTok,
	})
	require.ErrorIs(t, err, ErrForbidden)

	_, err = admissionSvc.AdmitLanguageOperation(ctx, AdmitLanguageInput{
		Principal:             keyPrincipal,
		ModelID:               model.PublicModelID,
		Operation:             OperationVideoGenerate,
		Scenario:              DefaultScenario,
		PayloadHash:           SHA256Hex("req-vid"),
		EstimatedPromptTokens: 1000,
		MaxTokens:             &maxTok,
	})
	require.ErrorIs(t, err, ErrInvocationNotReady)

	// Pre-flight estimate check.
	est, err := pricingSvc.EstimateOperation(ctx, EstimateInput{
		ModelPublicID:            model.PublicModelID,
		Operation:                OperationChat,
		Scenario:                 DefaultScenario,
		EstimatedPromptTokens:    1000,
		ExpectedCompletionTokens: 500,
		MaxTokens:                &maxTok,
	})
	require.NoError(t, err)
	require.Greater(t, est.MaxChargeQuota, int64(0))

	// 1. Admit language operation: reserves MaxChargeQuota and persists attempt #1 before dispatch.
	admitted, err := admissionSvc.AdmitLanguageOperation(ctx, AdmitLanguageInput{
		Principal:                keyPrincipal,
		ModelID:                  model.PublicModelID,
		Operation:                OperationChat,
		Scenario:                 DefaultScenario,
		PayloadHash:              SHA256Hex("payload-1"),
		IdempotencyKey:           "idem-chat-1",
		EstimatedPromptTokens:    1000,
		ExpectedCompletionTokens: 500,
		MaxTokens:                &maxTok,
	})
	require.NoError(t, err)
	assert.False(t, admitted.Replayed)
	assert.Equal(t, est.MaxChargeQuota, admitted.Operation.MaxChargeQuota)
	assert.Equal(t, est.MaxChargeQuota, admitted.Reservation.ReservedQuota)
	assert.Equal(t, ExecStateDispatching, admitted.Operation.ExecutionState)
	assert.Equal(t, 1, admitted.Attempt.AttemptNo)
	assert.Equal(t, AttemptSubmitPending, admitted.Attempt.SubmitState)
	assert.Equal(t, binding.ID, admitted.Binding.ID)

	acctAfterAdmit, err := ledgerSvc.GetAccountSummary(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, 1_000_000-est.MaxChargeQuota, acctAfterAdmit.Account.AvailableQuota)
	assert.Equal(t, est.MaxChargeQuota, acctAfterAdmit.Account.ReservedQuota)

	// 2. Idempotent replay with identical key + payload returns existing operation without double-reserving.
	replayed, err := admissionSvc.AdmitLanguageOperation(ctx, AdmitLanguageInput{
		Principal:                keyPrincipal,
		ModelID:                  model.PublicModelID,
		Operation:                OperationChat,
		Scenario:                 DefaultScenario,
		PayloadHash:              SHA256Hex("payload-1"),
		IdempotencyKey:           "idem-chat-1",
		EstimatedPromptTokens:    1000,
		ExpectedCompletionTokens: 500,
		MaxTokens:                &maxTok,
	})
	require.NoError(t, err)
	assert.True(t, replayed.Replayed)
	assert.Equal(t, admitted.Operation.ID, replayed.Operation.ID)
	assert.Equal(t, admitted.Attempt.ID, replayed.Attempt.ID)

	acctAfterReplay, err := ledgerSvc.GetAccountSummary(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, acctAfterAdmit.Account.AvailableQuota, acctAfterReplay.Account.AvailableQuota)
	assert.Equal(t, acctAfterAdmit.Account.ReservedQuota, acctAfterReplay.Account.ReservedQuota)

	// Idempotency conflict with different payload hash.
	_, err = admissionSvc.AdmitLanguageOperation(ctx, AdmitLanguageInput{
		Principal:             keyPrincipal,
		ModelID:               model.PublicModelID,
		Operation:             OperationChat,
		Scenario:              DefaultScenario,
		PayloadHash:           SHA256Hex("payload-different"),
		IdempotencyKey:        "idem-chat-1",
		EstimatedPromptTokens: 1000,
		MaxTokens:             &maxTok,
	})
	require.ErrorIs(t, err, ErrIdempotencyConflict)

	// 3. Settle with actual tokens < max -> partial capture + remainder release + sale/cost records + ledger reconciliation.
	settled, err := admissionSvc.SettleLanguageOperation(ctx, SettleLanguageInput{
		OrganizationID:    org.ID,
		OperationID:       admitted.Operation.ID,
		AttemptID:         admitted.Attempt.ID,
		ExpectedVersion:   admitted.Operation.Version,
		ProviderRequestID: "prov-req-1",
		HTTPStatus:        200,
		LatencyMs:         420,
		TTFTMs:            85,
		PromptTokens:      1000,
		CompletionTokens:  400,
	})
	require.NoError(t, err)
	assert.Equal(t, ExecStateSucceeded, settled.Operation.ExecutionState)
	assert.Equal(t, DeliveryStateReady, settled.Operation.DeliveryState)
	assert.Equal(t, FundingStateSettled, settled.Operation.FundingState)
	assert.Greater(t, settled.CapturedQuota, int64(0))
	assert.Less(t, settled.CapturedQuota, est.MaxChargeQuota)
	assert.Equal(t, est.MaxChargeQuota-settled.CapturedQuota, settled.ReleasedQuota)
	assert.Equal(t, ReservationStateSettled, settled.Reservation.State)
	assert.Equal(t, ChargeTypeSale, settled.SaleCharge.RecordType)
	assert.Equal(t, settled.CapturedQuota, settled.SaleCharge.AmountQuota)
	require.NotNil(t, settled.CostCharge)
	assert.Equal(t, ChargeTypeCost, settled.CostCharge.RecordType)
	assert.Equal(t, settled.ActualCostQuota, settled.CostCharge.AmountQuota)
	assert.Greater(t, settled.CapturedQuota, settled.ActualCostQuota)
	assert.NotZero(t, settled.UsageEvent.ID)
	assert.NotZero(t, settled.OutboxEvent.ID)
	assert.Equal(t, "maas.billing.settled", settled.OutboxEvent.EventType)

	// Verify no dead operation.settlement_pending outbox event was created.
	var pendingEvtCount int64
	require.NoError(t, db.Model(&OutboxEvent{}).Where("event_type = ?", "operation.settlement_pending").Count(&pendingEvtCount).Error)
	assert.Equal(t, int64(0), pendingEvtCount)

	// Re-entrant/idempotent SettleLanguageOperation returns the same result without bumping Operation.Version.
	settledAgain, err := admissionSvc.SettleLanguageOperation(ctx, SettleLanguageInput{
		OrganizationID:    org.ID,
		OperationID:       admitted.Operation.ID,
		AttemptID:         admitted.Attempt.ID,
		ExpectedVersion:   admitted.Operation.Version,
		ProviderRequestID: "prov-req-1",
		HTTPStatus:        200,
		LatencyMs:         420,
		TTFTMs:            85,
		PromptTokens:      1000,
		CompletionTokens:  400,
	})
	require.NoError(t, err)
	assert.Equal(t, settled.Operation.Version, settledAgain.Operation.Version)
	assert.Equal(t, settled.SaleCharge.ID, settledAgain.SaleCharge.ID)
	assert.Equal(t, settled.OutboxEvent.ID, settledAgain.OutboxEvent.ID)

	acctAfterSettle, err := ledgerSvc.GetAccountSummary(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, 1_000_000-settled.CapturedQuota, acctAfterSettle.Account.AvailableQuota)
	assert.Equal(t, int64(0), acctAfterSettle.Account.ReservedQuota)

	recon, err := ledgerSvc.ReconcileAccount(ctx, acct.ID)
	require.NoError(t, err)
	assert.False(t, recon.Drifted)

	// 4. Failure release with billable failure cost -> customer reservation 100% released, cost charge recorded.
	admittedFail, err := admissionSvc.AdmitLanguageOperation(ctx, AdmitLanguageInput{
		Principal:             keyPrincipal,
		ModelID:               model.PublicModelID,
		Operation:             OperationChat,
		Scenario:              DefaultScenario,
		PayloadHash:           SHA256Hex("payload-fail"),
		IdempotencyKey:        "idem-chat-fail",
		EstimatedPromptTokens: 1000,
		MaxTokens:             &maxTok,
	})
	require.NoError(t, err)

	err = admissionSvc.FailAndReleaseLanguageOperation(ctx, FailLanguageInput{
		OrganizationID:    org.ID,
		OperationID:       admittedFail.Operation.ID,
		AttemptID:         admittedFail.Attempt.ID,
		ExpectedVersion:   admittedFail.Operation.Version,
		ProviderRequestID: "prov-req-fail",
		HTTPStatus:        502,
		LatencyMs:         310,
		ErrorCode:         "upstream_bad_gateway",
		ErrorMessage:      "upstream aborted mid-stream",
		ActualCostQuota:   1200,
		BillableFailure:   true,
	})
	require.NoError(t, err)

	var failedOp Operation
	require.NoError(t, db.Where("id = ?", admittedFail.Operation.ID).First(&failedOp).Error)
	assert.Equal(t, ExecStateFailed, failedOp.ExecutionState)
	assert.Equal(t, FundingStateReleased, failedOp.FundingState)

	var releasedRes FundReservation
	require.NoError(t, db.Where("operation_id = ?", admittedFail.Operation.ID).First(&releasedRes).Error)
	assert.Equal(t, ReservationStateReleased, releasedRes.State)
	assert.Equal(t, int64(0), releasedRes.CapturedQuota)
	assert.Equal(t, admittedFail.Reservation.ReservedQuota, releasedRes.ReleasedQuota)

	var failCostCharge ChargeRecord
	require.NoError(t, db.Where("operation_id = ? AND record_type = ?", admittedFail.Operation.ID, ChargeTypeCost).First(&failCostCharge).Error)
	assert.Equal(t, int64(1200), failCostCharge.AmountQuota)

	acctAfterFail, err := ledgerSvc.GetAccountSummary(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, acctAfterSettle.Account.AvailableQuota, acctAfterFail.Account.AvailableQuota)
	assert.Equal(t, int64(0), acctAfterFail.Account.ReservedQuota)

	recon, err = ledgerSvc.ReconcileAccount(ctx, acct.ID)
	require.NoError(t, err)
	assert.False(t, recon.Drifted)

	// 5. Cost exposure cap rejection: lower binding MaxCostPerOperation below worst-case attempt cost.
	tinyCap := int64(10)
	binding, err = catalogSvc.UpdateBinding(ctx, binding.PublicID, UpdateBindingInput{
		MaxCostPerOperation: &tinyCap,
		ExpectedVersion:     binding.Version,
	})
	require.NoError(t, err)

	_, err = admissionSvc.AdmitLanguageOperation(ctx, AdmitLanguageInput{
		Principal:             keyPrincipal,
		ModelID:               model.PublicModelID,
		Operation:             OperationChat,
		Scenario:              DefaultScenario,
		PayloadHash:           SHA256Hex("payload-cap-exceeded"),
		EstimatedPromptTokens: 1000,
		MaxTokens:             &maxTok,
	})
	require.ErrorIs(t, err, ErrCostExposureExceeded)

	acctAfterCap, err := ledgerSvc.GetAccountSummary(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, acctAfterFail.Account.AvailableQuota, acctAfterCap.Account.AvailableQuota)
	assert.Equal(t, int64(0), acctAfterCap.Account.ReservedQuota)

	// Restore cap for P0/P1 regression checks below.
	binding, err = catalogSvc.UpdateBinding(ctx, binding.PublicID, UpdateBindingInput{
		MaxCostPerOperation: &maxCostCap,
		ExpectedVersion:     binding.Version,
	})
	require.NoError(t, err)

	// 6. FailAndReleaseLanguageOperation CAS & attempt ownership guard:
	// stale fail callback from attempt #1 after attempt #2 starts MUST NOT release reservation or mutate attempt #1.
	admittedRetry, err := admissionSvc.AdmitLanguageOperation(ctx, AdmitLanguageInput{
		Principal:             keyPrincipal,
		ModelID:               model.PublicModelID,
		Operation:             OperationChat,
		Scenario:              DefaultScenario,
		PayloadHash:           SHA256Hex("payload-retry-guard"),
		IdempotencyKey:        "idem-chat-retry-guard",
		EstimatedPromptTokens: 1000,
		MaxTokens:             &maxTok,
	})
	require.NoError(t, err)
	staleVersion := admittedRetry.Operation.Version

	// Cross-operation AttemptID is rejected with ErrNotFound before mutating anything.
	err = admissionSvc.FailAndReleaseLanguageOperation(ctx, FailLanguageInput{
		OrganizationID:  org.ID,
		OperationID:     admittedRetry.Operation.ID,
		AttemptID:       admitted.Attempt.ID, // belongs to a different operation
		ExpectedVersion: staleVersion,
		ErrorCode:       "cross_op",
	})
	require.ErrorIs(t, err, ErrNotFound)

	// Create attempt #2 (bumps Operation.Version).
	opSvc := NewOperationService(db)
	opSvc.now = func() int64 { return fixedTime.Unix() }
	_, err = opSvc.CreateAttemptBeforeDispatch(ctx, CreateAttemptInput{
		OperationID:    admittedRetry.Operation.ID,
		RetryNo:        1,
		BindingID:      binding.ID,
		ChannelID:      binding.ChannelID,
		CostPriceRevID: costRev.ID,
	})
	require.NoError(t, err)

	// Stale fail callback with attempt #1's ExpectedVersion MUST fail with ErrVersionConflict and leave reservation intact!
	err = admissionSvc.FailAndReleaseLanguageOperation(ctx, FailLanguageInput{
		OrganizationID:  org.ID,
		OperationID:     admittedRetry.Operation.ID,
		AttemptID:       admittedRetry.Attempt.ID,
		ExpectedVersion: staleVersion,
		ErrorCode:       "stale_attempt_1_fail",
	})
	require.ErrorIs(t, err, ErrVersionConflict)

	var intactRes FundReservation
	require.NoError(t, db.Where("operation_id = ?", admittedRetry.Operation.ID).First(&intactRes).Error)
	assert.Equal(t, ReservationStateReserved, intactRes.State)

	var intactAttempt1 OperationAttempt
	require.NoError(t, db.Where("id = ?", admittedRetry.Attempt.ID).First(&intactAttempt1).Error)
	assert.Equal(t, AttemptSubmitPending, intactAttempt1.SubmitState)

	// 7. Concurrent replay window: Operation+IdempotencyKey committed without reservation/attempt returns retryable ErrConflict.
	inFlightOp, _, err := opSvc.AdmitOperation(ctx, AdmitOperationInput{
		OrganizationID:     org.ID,
		ProjectID:          proj.ID,
		ProjectKeyID:       keyPrincipal.ProjectKeyID,
		ActorUserID:        keyPrincipal.ActorUserID,
		OperationType:      OperationChat,
		Scenario:           DefaultScenario,
		RequestedModel:     model.PublicModelID,
		CatalogModelID:     model.ID,
		ResolvedRevisionID: rev.ID,
		SalePriceRevID:     saleRev.ID,
		PayloadHash:        SHA256Hex("payload-inflight-replay"),
		MaxChargeQuota:     est.MaxChargeQuota,
		IdempotencyKey:     "idem-inflight-replay",
	})
	require.NoError(t, err)

	_, err = admissionSvc.AdmitLanguageOperation(ctx, AdmitLanguageInput{
		Principal:             keyPrincipal,
		ModelID:               model.PublicModelID,
		Operation:             OperationChat,
		Scenario:              DefaultScenario,
		PayloadHash:           SHA256Hex("payload-inflight-replay"),
		IdempotencyKey:        "idem-inflight-replay",
		EstimatedPromptTokens: 1000,
		MaxTokens:             &maxTok,
	})
	require.ErrorIs(t, err, ErrConflict)

	// 8. compensateFailedAdmission when ReleaseReservation fails marks FundingStateReconciliationRequired and keeps IdempotencyKey.
	compErr := admissionSvc.compensateFailedAdmission(ctx, db, inFlightOp, "attempt_failed", "release:op:missing", "create_attempt_failed")
	require.ErrorIs(t, compErr, ErrReconciliationRequired)

	var reconOp Operation
	require.NoError(t, db.Where("id = ?", inFlightOp.ID).First(&reconOp).Error)
	assert.Equal(t, FundingStateReconciliationRequired, reconOp.FundingState)
	var keptIdemCount int64
	require.NoError(t, db.Model(&IdempotencyKey{}).Where("operation_id = ?", inFlightOp.ID).Count(&keptIdemCount).Error)
	assert.Equal(t, int64(1), keptIdemCount)
}
