package maas

import (
	"context"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupPricingTestEnv(t *testing.T) (*gorm.DB, *PricingService) {
	t.Helper()
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))
	fixedNow := time.Unix(testClockNow, 0).UTC()
	svc := NewPricingService(db, func() time.Time { return fixedNow })
	return db, svc
}

func TestPricingService_CreatePublishImmutabilityAndLookup(t *testing.T) {
	_, svc := setupPricingTestEnv(t)
	ctx := context.Background()

	created, err := svc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:                PriceKindSale,
		TargetType:          PriceTargetModelRevision,
		TargetID:            101,
		Revision:            "2026-05-v1",
		Expression:          `tier("base", p * 2.5 + c * 15)`,
		Unit:                "token",
		Currency:            "USD",
		MinChargeQuota:      50,
		MaxCostPerOperation: 100_000,
		Source:              "catalog_admin",
	})
	require.NoError(t, err)
	assert.True(t, len(created.PublicID) > len(PrefixPriceRevision))
	assert.Equal(t, PriceStatusDraft, created.Status)
	assert.Equal(t, int64(1), created.Version)
	assert.Equal(t, DefaultQuotaPerUnit, created.QuotaPerUnit)
	assert.Equal(t, "v1", created.ExpressionVersion)
	assert.Equal(t, RoundingModeHalfUp, created.RoundingMode)

	// Duplicate (kind, target_type, target_id, revision) rejected with ErrConflict.
	_, err = svc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:       PriceKindSale,
		TargetType: PriceTargetModelRevision,
		TargetID:   101,
		Revision:   "2026-05-v1",
		Expression: `tier("base", p * 3 + c * 15)`,
	})
	require.ErrorIs(t, err, ErrConflict)

	// Get by public ID.
	fetched, err := svc.GetPriceRevisionByPublicID(ctx, created.PublicID)
	require.NoError(t, err)
	assert.Equal(t, created.ID, fetched.ID)

	// Wrong expected_version fails CAS with ErrVersionConflict.
	_, err = svc.PublishPriceRevision(ctx, created.PublicID, 99)
	require.ErrorIs(t, err, ErrVersionConflict)

	// Valid publish transitions draft -> published and increments version.
	published, err := svc.PublishPriceRevision(ctx, created.PublicID, 1)
	require.NoError(t, err)
	assert.Equal(t, PriceStatusPublished, published.Status)
	assert.Equal(t, int64(2), published.Version)

	// Published revision is immutable: re-publishing fails with ErrConflict.
	_, err = svc.PublishPriceRevision(ctx, created.PublicID, 2)
	require.ErrorIs(t, err, ErrConflict)

	// List filtered by kind and status.
	items, total, err := svc.ListPriceRevisions(ctx, ListPriceRevisionsInput{
		Kind:       PriceKindSale,
		TargetType: PriceTargetModelRevision,
		TargetID:   101,
		Status:     PriceStatusPublished,
		Page:       1,
		PageSize:   10,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, items, 1)
	assert.Equal(t, published.PublicID, items[0].PublicID)
}

func TestPricingService_MagnitudeAnomalyAndInvalidExpressionsBlocked(t *testing.T) {
	_, svc := setupPricingTestEnv(t)
	ctx := context.Background()

	cases := []struct {
		name string
		expr string
	}{
		{
			name: "accidental_per_token_instead_of_per_million",
			expr: `tier("base", p * 2500000 + c * 15000000)`,
		},
		{
			name: "accidental_per_1k_exceeding_ceiling",
			expr: `tier("base", p * 3000 + c * 15000)`,
		},
		{
			name: "invalid_syntax",
			expr: `tier("base", p + )`,
		},
		{
			name: "negative_result",
			expr: `tier("base", p * -2.5)`,
		},
		{
			name: "nan_or_inf_division_by_zero",
			expr: `tier("base", p / 0)`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
				Kind:       PriceKindSale,
				TargetType: PriceTargetModelRevision,
				TargetID:   201,
				Revision:   "rev-" + tc.name,
				Expression: tc.expr,
			})
			require.ErrorIs(t, err, ErrInvalidInput)
		})
	}

	// Magnitude error is also blocked directly by ValidateAntiInversion even for in-memory revisions.
	badSale := &PriceRevision{
		PublicID:     "prc_bad_magnitude",
		Kind:         PriceKindSale,
		Unit:         "token",
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		Expression:   `tier("base", p * 3000000 + c * 15000000)`,
	}
	goodCost := &PriceRevision{
		PublicID:     "prc_good_cost",
		Kind:         PriceKindCost,
		Unit:         "token",
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		Expression:   `tier("base", p * 2 + c * 10)`,
	}
	_, err := svc.ValidateAntiInversion(ctx, badSale, goodCost, nil)
	require.ErrorIs(t, err, ErrInvalidInput)

	// MinChargeQuota exceeding common.MaxWalletQuota is rejected on creation and validation.
	_, err = svc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:           PriceKindSale,
		TargetType:     PriceTargetModelRevision,
		TargetID:       202,
		Revision:       "rev-excessive-min",
		Expression:     `tier("base", p * 2 + c * 10)`,
		MinChargeQuota: int64(common.MaxWalletQuota) + 1,
	})
	require.ErrorIs(t, err, ErrInvalidInput)

	badMinSale := *goodCost
	badMinSale.Kind = PriceKindSale
	badMinSale.MinChargeQuota = int64(common.MaxWalletQuota) + 1
	_, err = svc.ValidateAntiInversion(ctx, &badMinSale, goodCost, nil)
	require.ErrorIs(t, err, ErrInvalidInput)
}

func TestPricingService_EvaluateExpressionQuota(t *testing.T) {
	_, svc := setupPricingTestEnv(t)

	tests := []struct {
		name        string
		expr        string
		usage       UsageEstimateInput
		wantQuota   int64
		wantTier    string
		wantClamped bool
		wantErrIs   error
	}{
		{
			name: "flat_token_half_up",
			expr: `tier("base", p * 2.5 + c * 15)`,
			usage: UsageEstimateInput{
				PromptTokens:     1000,
				CompletionTokens: 500,
				QuotaPerUnit:     DefaultQuotaPerUnit,
			},
			// (1000*2.5 + 500*15) / 1e6 * 500000 = 10000 / 1e6 * 500000 = 5000
			wantQuota: 5000,
			wantTier:  "base",
		},
		{
			name: "tiered_long_context",
			expr: `len <= 128000 ? tier("standard", p * 3 + c * 15) : tier("long", p * 6 + c * 22.5)`,
			usage: UsageEstimateInput{
				PromptTokens:     200_000,
				CompletionTokens: 1_000,
				ContextLength:    200_000,
				QuotaPerUnit:     DefaultQuotaPerUnit,
			},
			// (200000*6 + 1000*22.5) / 1e6 * 500000 = 1222500 * 0.5 = 611250
			wantQuota: 611_250,
			wantTier:  "long",
		},
		{
			name: "min_charge_floor_applied",
			expr: `tier("base", p * 1 + c * 1)`,
			usage: UsageEstimateInput{
				PromptTokens:   10,
				MinChargeQuota: 250,
				QuotaPerUnit:   DefaultQuotaPerUnit,
			},
			wantQuota: 250,
			wantTier:  "base",
		},
		{
			name: "ceil_rounding_mode",
			expr: `tier("base", p * 1)`,
			usage: UsageEstimateInput{
				PromptTokens: 3, // 3 / 1e6 * 500000 = 1.5 -> ceil = 2
				RoundingMode: RoundingModeCeil,
				QuotaPerUnit: DefaultQuotaPerUnit,
			},
			wantQuota: 2,
			wantTier:  "base",
		},
		{
			name: "saturation_clamping_detected",
			expr: `tier("base", p * 5000000)`,
			usage: UsageEstimateInput{
				PromptTokens: 1_000_000,
				QuotaPerUnit: DefaultQuotaPerUnit,
			},
			wantQuota:   int64(math.MaxInt32),
			wantTier:    "base",
			wantClamped: true,
		},
		{
			name: "negative_token_input_rejected",
			expr: `tier("base", p * 2)`,
			usage: UsageEstimateInput{
				PromptTokens: -1,
			},
			wantErrIs: ErrInvalidInput,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := svc.EvaluateExpressionQuota(tc.expr, tc.usage)
			if tc.wantErrIs != nil {
				require.ErrorIs(t, err, tc.wantErrIs)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantQuota, res.Quota)
			assert.Equal(t, tc.wantTier, res.TierName)
			assert.Equal(t, tc.wantClamped, res.Clamped)
		})
	}
}

func TestPricingService_ValidateAntiInversionAndSubsidyWhitelist(t *testing.T) {
	_, svc := setupPricingTestEnv(t)
	ctx := context.Background()

	// 1. Healthy positive margin passes.
	healthySale := &PriceRevision{
		PublicID:     "prc_sale_healthy",
		Kind:         PriceKindSale,
		Unit:         "token",
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		Expression:   `tier("base", p * 3 + c * 15)`,
	}
	healthyCost := &PriceRevision{
		PublicID:     "prc_cost_healthy",
		Kind:         PriceKindCost,
		Unit:         "token",
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		Expression:   `tier("base", p * 2 + c * 10)`,
	}
	report, err := svc.ValidateAntiInversion(ctx, healthySale, healthyCost, nil)
	require.NoError(t, err)
	assert.True(t, report.Passed)
	assert.False(t, report.SubsidyBypassed)
	assert.Empty(t, report.Inversions)
	assert.NotEmpty(t, report.Scenarios)

	// 2. Tier-boundary inversion (sale stays standard at 32k+1 while cost jumps to long tier) blocked with 409 ErrPriceInversion.
	tieredSale := &PriceRevision{
		PublicID:     "prc_sale_tiered",
		Kind:         PriceKindSale,
		Unit:         "token",
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		Expression:   `len <= 128000 ? tier("std", p * 3 + c * 15) : tier("long", p * 6 + c * 22.5)`,
	}
	tieredCost := &PriceRevision{
		PublicID:     "prc_cost_tiered",
		Kind:         PriceKindCost,
		Unit:         "token",
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		Expression:   `len <= 32000 ? tier("std", p * 2 + c * 10) : tier("long", p * 5 + c * 20)`,
	}
	blockedBinding := &EndpointBinding{ID: 1, SubsidyApproved: 0}
	blockedReport, err := svc.ValidateAntiInversion(ctx, tieredSale, tieredCost, blockedBinding)
	require.ErrorIs(t, err, ErrPriceInversion)
	assert.Equal(t, http.StatusConflict, HTTPStatus(err))
	require.NotNil(t, blockedReport)
	assert.False(t, blockedReport.Passed)
	assert.False(t, blockedReport.SubsidyBypassed)
	assert.NotEmpty(t, blockedReport.Inversions)

	// 3. Same inverted pair passes with explicit warnings when binding has SubsidyApproved == 1.
	subsidyBinding := &EndpointBinding{ID: 2, SubsidyApproved: 1}
	subsidyReport, err := svc.ValidateAntiInversion(ctx, tieredSale, tieredCost, subsidyBinding)
	require.NoError(t, err)
	require.NotNil(t, subsidyReport)
	assert.True(t, subsidyReport.Passed)
	assert.True(t, subsidyReport.SubsidyBypassed)
	assert.NotEmpty(t, subsidyReport.Inversions)
	assert.NotEmpty(t, subsidyReport.Warnings)

	// 4. Currency mismatch rejected with ErrInvalidInput.
	eurCost := *healthyCost
	eurCost.Currency = "EUR"
	_, err = svc.ValidateAntiInversion(ctx, healthySale, &eurCost, nil)
	require.ErrorIs(t, err, ErrInvalidInput)
}

func TestPricingService_CheckCostExposure(t *testing.T) {
	_, svc := setupPricingTestEnv(t)

	// Within cap (including exact boundary) passes.
	require.NoError(t, svc.CheckCostExposure(100, 200, 300, 600))
	require.NoError(t, svc.CheckCostExposure(0, 0, 500, 1000))

	// Exceeding cap fails with ErrCostExposureExceeded (409).
	err := svc.CheckCostExposure(100, 200, 301, 600)
	require.ErrorIs(t, err, ErrCostExposureExceeded)
	assert.Equal(t, http.StatusConflict, HTTPStatus(err))

	// Int64 overflow rejected with ErrCostExposureExceeded.
	err = svc.CheckCostExposure(math.MaxInt64-10, 20, 1, math.MaxInt64)
	require.ErrorIs(t, err, ErrCostExposureExceeded)

	// Negative input rejected with ErrInvalidInput.
	err = svc.CheckCostExposure(-1, 0, 10, 100)
	require.ErrorIs(t, err, ErrInvalidInput)
}

func TestPricingService_EstimateOperation(t *testing.T) {
	db, svc := setupPricingTestEnv(t)
	ctx := context.Background()

	prodPubID, err := NewPublicID(PrefixModelProduct)
	require.NoError(t, err)
	prod := ModelProduct{
		PublicID:     prodPubID,
		ProductKey:   "openai-gpt",
		Name:         "OpenAI GPT",
		DeveloperKey: "openai",
		Status:       CatalogStatusActive,
		Version:      1,
		CreatedAt:    testClockNow,
		UpdatedAt:    testClockNow,
	}
	require.NoError(t, db.Create(&prod).Error)

	mdlPubID, err := NewPublicID(PrefixCatalogModel)
	require.NoError(t, err)
	mdl := CatalogModel{
		PublicID:      mdlPubID,
		PublicModelID: "gpt-4o-maas",
		ModelKeyHash:  SHA256Hex("gpt-4o-maas"),
		ProductID:     prod.ID,
		Visibility:    VisibilityPublic,
		Status:        CatalogStatusActive,
		Version:       1,
		CreatedAt:     testClockNow,
		UpdatedAt:     testClockNow,
	}
	require.NoError(t, db.Create(&mdl).Error)

	revPubID, err := NewPublicID(PrefixModelRevision)
	require.NoError(t, err)
	capSchema := `{
		"modalities": ["text"],
		"operations": [
			{
				"operation": "chat",
				"scenario": "default",
				"input_modalities": ["text"],
				"output_modalities": ["text"],
				"parameters": {
					"max_tokens": {"type": "integer", "min": 1, "max": 8192, "default": 1024}
				}
			}
		]
	}`
	modelRev := ModelRevision{
		PublicID:         revPubID,
		CatalogModelID:   mdl.ID,
		Revision:         "2026-05",
		CapabilitySchema: capSchema,
		SchemaVersion:    1,
		SchemaHash:       SHA256Hex(capSchema),
		Lifecycle:        RevisionLifecyclePublished,
		Version:          1,
		CreatedAt:        testClockNow,
		UpdatedAt:        testClockNow,
	}
	require.NoError(t, db.Create(&modelRev).Error)

	// Create draft sale price revision and attach to model revision.
	saleDraft, err := svc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:           PriceKindSale,
		TargetType:     PriceTargetModelRevision,
		TargetID:       modelRev.ID,
		Revision:       "v1",
		Expression:     `tier("base", p * 2.5 + c * 15)`,
		MinChargeQuota: 100,
	})
	require.NoError(t, err)

	require.NoError(t, db.Model(&modelRev).Update("sale_price_revision_id", saleDraft.ID).Error)
	require.NoError(t, db.Model(&mdl).Updates(map[string]any{
		"active_revision_id":  modelRev.ID,
		"preview_revision_id": modelRev.ID,
	}).Error)

	// Unpublished draft sale price revision must fail with ErrPricingNotReady.
	_, err = svc.EstimateOperation(ctx, EstimateInput{
		ModelPublicID:         "gpt-4o-maas",
		Operation:             OperationChat,
		Scenario:              DefaultScenario,
		EstimatedPromptTokens: 2000,
	})
	require.ErrorIs(t, err, ErrPricingNotReady)

	// Publish sale price revision.
	salePub, err := svc.PublishPriceRevision(ctx, saleDraft.PublicID, saleDraft.Version)
	require.NoError(t, err)

	// Estimate with explicit max_tokens within schema ceiling (8192).
	reqMaxTokens := int64(2000)
	est, err := svc.EstimateOperation(ctx, EstimateInput{
		ModelPublicID:            "gpt-4o-maas",
		Operation:                OperationChat,
		Scenario:                 DefaultScenario,
		EstimatedPromptTokens:    4000,
		ExpectedCompletionTokens: 500,
		MaxTokens:                &reqMaxTokens,
	})
	require.NoError(t, err)
	assert.Equal(t, "gpt-4o-maas", est.ModelPublicID)
	assert.Equal(t, modelRev.PublicID, est.RevisionPublicID)
	assert.Equal(t, salePub.ID, est.SalePriceRevisionID)
	assert.Equal(t, salePub.PublicID, est.SalePriceRevisionPubID)
	assert.Equal(t, "v1", est.ExpressionVersion)
	assert.Equal(t, "base", est.EstimatedTier)
	assert.Equal(t, "base", est.MaxChargeTier)
	// Expected: (4000*2.5 + 500*15) / 1e6 * 500000 = 17500 * 0.5 = 8750
	assert.Equal(t, int64(8750), est.EstimatedQuota)
	// Max charge: (4000*2.5 + 2000*15) / 1e6 * 500000 = 40000 * 0.5 = 20000
	assert.Equal(t, int64(20_000), est.MaxChargeQuota)
	assert.GreaterOrEqual(t, est.MaxChargeQuota, est.EstimatedQuota)

	// Requesting max_tokens above capability_schema max (8192) is rejected with ErrInvalidInput.
	tooLargeMax := int64(16_384)
	_, err = svc.EstimateOperation(ctx, EstimateInput{
		ModelPublicID:         "gpt-4o-maas",
		Operation:             OperationChat,
		Scenario:              DefaultScenario,
		EstimatedPromptTokens: 1000,
		MaxTokens:             &tooLargeMax,
	})
	require.ErrorIs(t, err, ErrInvalidInput)

	// Omitting max_tokens defaults to schema ceiling (8192) and records assumption.
	// Preview/revision estimation requires AllowUnpublished=true; unauthorized callers get ErrForbidden.
	_, err = svc.EstimateOperation(ctx, EstimateInput{
		ModelPublicID:         mdl.PublicID,
		UsePreview:            true,
		Operation:             OperationChat,
		Scenario:              DefaultScenario,
		EstimatedPromptTokens: 1000,
	})
	require.ErrorIs(t, err, ErrForbidden)

	_, err = svc.EstimateOperation(ctx, EstimateInput{
		RevisionPublicID:      modelRev.PublicID,
		Operation:             OperationChat,
		Scenario:              DefaultScenario,
		EstimatedPromptTokens: 1000,
	})
	require.ErrorIs(t, err, ErrForbidden)

	estDefault, err := svc.EstimateOperation(ctx, EstimateInput{
		ModelPublicID:         mdl.PublicID,
		UsePreview:            true,
		AllowUnpublished:      true,
		Operation:             OperationChat,
		Scenario:              DefaultScenario,
		EstimatedPromptTokens: 1000,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(8192), estDefault.BoundedMaxOutTokens)
	assert.NotEmpty(t, estDefault.Assumptions)
	assert.Greater(t, estDefault.MaxChargeQuota, estDefault.EstimatedQuota)

	// Inactive catalog model cannot be estimated.
	require.NoError(t, db.Model(&mdl).Update("status", CatalogStatusDisabled).Error)
	_, err = svc.EstimateOperation(ctx, EstimateInput{
		ModelPublicID:         "gpt-4o-maas",
		Operation:             OperationChat,
		Scenario:              DefaultScenario,
		EstimatedPromptTokens: 1000,
	})
	require.ErrorIs(t, err, ErrNotFound)
}

func TestPricingService_GenerateMarginSummary(t *testing.T) {
	db, svc := setupPricingTestEnv(t)
	ctx := context.Background()

	windowStart := testClockNow - 3600
	windowEnd := testClockNow + 3600

	// Two operations: model 10 (inverted: sale=20, cost=40 => margin=-20), model 20 (healthy: sale=100, cost=40 => margin=60).
	opInverted := Operation{
		PublicID:           "op_margin_inverted",
		RootRequestID:      "req_inv",
		RequestID:          "req_inv",
		OrganizationID:     1,
		ProjectID:          11,
		OperationType:      OperationChat,
		Scenario:           DefaultScenario,
		RequestedModel:     "model-inverted",
		CatalogModelID:     10,
		ResolvedRevisionID: 100,
		SalePriceRevID:     1000,
		PayloadHash:        SHA256Hex("inv"),
		MaxChargeQuota:     100,
		CreatedAt:          testClockNow,
		UpdatedAt:          testClockNow,
	}
	require.NoError(t, db.Create(&opInverted).Error)

	opHealthy := Operation{
		PublicID:           "op_margin_healthy",
		RootRequestID:      "req_ok",
		RequestID:          "req_ok",
		OrganizationID:     1,
		ProjectID:          11,
		OperationType:      OperationChat,
		Scenario:           DefaultScenario,
		RequestedModel:     "model-healthy",
		CatalogModelID:     20,
		ResolvedRevisionID: 200,
		SalePriceRevID:     2000,
		PayloadHash:        SHA256Hex("ok"),
		MaxChargeQuota:     200,
		CreatedAt:          testClockNow,
		UpdatedAt:          testClockNow,
	}
	require.NoError(t, db.Create(&opHealthy).Error)

	attemptInv := OperationAttempt{
		OperationID:    opInverted.ID,
		AttemptNo:      1,
		BindingID:      501,
		ChannelID:      1,
		CostPriceRevID: 1001,
		SubmitState:    AttemptSubmitSucceeded,
		CreatedAt:      testClockNow,
		UpdatedAt:      testClockNow,
	}
	require.NoError(t, db.Create(&attemptInv).Error)

	records := []ChargeRecord{
		{
			PublicID:        "chg_inv_sale",
			BusinessKey:     "biz_inv_sale",
			RecordType:      ChargeTypeSale,
			OrganizationID:  1,
			ProjectID:       11,
			OperationID:     opInverted.ID,
			PriceRevisionID: 1000,
			AmountQuota:     20,
			CreatedAt:       windowStart, // inclusive boundary
		},
		{
			PublicID:        "chg_inv_cost",
			BusinessKey:     "biz_inv_cost",
			RecordType:      ChargeTypeCost,
			OrganizationID:  1,
			ProjectID:       11,
			OperationID:     opInverted.ID,
			AttemptID:       attemptInv.ID,
			PriceRevisionID: 1001,
			AmountQuota:     40,
			CreatedAt:       testClockNow,
		},
		{
			PublicID:        "chg_ok_sale",
			BusinessKey:     "biz_ok_sale",
			RecordType:      ChargeTypeSale,
			OrganizationID:  1,
			ProjectID:       11,
			OperationID:     opHealthy.ID,
			PriceRevisionID: 2000,
			AmountQuota:     100,
			CreatedAt:       testClockNow,
		},
		{
			PublicID:        "chg_ok_cost",
			BusinessKey:     "biz_ok_cost",
			RecordType:      ChargeTypeCost,
			OrganizationID:  1,
			ProjectID:       11,
			OperationID:     opHealthy.ID,
			PriceRevisionID: 2001,
			AmountQuota:     40,
			CreatedAt:       testClockNow,
		},
		{
			// Outside window (exact toUnix is exclusive) — must not be counted.
			PublicID:        "chg_out_of_window",
			BusinessKey:     "biz_out_of_window",
			RecordType:      ChargeTypeCost,
			OrganizationID:  1,
			ProjectID:       11,
			OperationID:     opHealthy.ID,
			PriceRevisionID: 2001,
			AmountQuota:     9999,
			CreatedAt:       windowEnd,
		},
	}
	for i := range records {
		require.NoError(t, db.Create(&records[i]).Error)
	}

	report, err := svc.GenerateMarginSummary(ctx, windowStart, windowEnd)
	require.NoError(t, err)
	assert.Equal(t, int64(120), report.TotalSaleQuota)
	assert.Equal(t, int64(80), report.TotalCostQuota)
	assert.Equal(t, int64(40), report.TotalMarginQuota)
	require.Len(t, report.Items, 2)
	require.Len(t, report.NegativeMarginItems, 1)

	// Assert exact inverted model bucket: sale=20, cost=40 => margin=-20.
	neg := report.NegativeMarginItems[0]
	assert.Equal(t, int64(1), neg.OrganizationID)
	assert.Equal(t, int64(10), neg.CatalogModelID)
	assert.Equal(t, "model-inverted", neg.RequestedModel)
	assert.Equal(t, []int64{501}, neg.BindingIDs)
	assert.Equal(t, int64(20), neg.SaleQuota)
	assert.Equal(t, int64(40), neg.CostQuota)
	assert.Equal(t, int64(-20), neg.GrossMarginQuota)
	assert.True(t, neg.NegativeMargin)
	assert.InDelta(t, -1.0, neg.MarginRate, 1e-9)

	// Invalid window rejected.
	_, err = svc.GenerateMarginSummary(ctx, windowEnd, windowStart)
	require.ErrorIs(t, err, ErrInvalidInput)

	// Procurement adjustment (+80 vendor cost overrun on previously healthy model 20: sale=100, cost=40, adj=+80 => margin=-20)
	// must reduce GrossMarginQuota and TotalMarginQuota and trigger a NegativeMarginItems alert.
	require.NoError(t, db.Create(&ChargeRecord{
		PublicID:        "chg_ok_proc_adj",
		BusinessKey:     "vrec:adj:vri_overrun",
		RecordType:      ChargeTypeAdjustment,
		OrganizationID:  1,
		ProjectID:       11,
		OperationID:     opHealthy.ID,
		PriceRevisionID: 0,
		AmountQuota:     80,
		CreatedAt:       testClockNow,
	}).Error)

	reportWithAdj, err := svc.GenerateMarginSummary(ctx, windowStart, windowEnd)
	require.NoError(t, err)
	assert.Equal(t, int64(120), reportWithAdj.TotalSaleQuota)
	assert.Equal(t, int64(80), reportWithAdj.TotalCostQuota)
	assert.Equal(t, int64(80), reportWithAdj.TotalAdjustmentQuota)
	assert.Equal(t, int64(-40), reportWithAdj.TotalMarginQuota) // 120 - 80 - 80
	require.Len(t, reportWithAdj.NegativeMarginItems, 2)
	var healthyAfterAdj MarginSummaryItem
	for _, it := range reportWithAdj.NegativeMarginItems {
		if it.CatalogModelID == 20 {
			healthyAfterAdj = it
		}
	}
	assert.Equal(t, int64(20), healthyAfterAdj.CatalogModelID)
	assert.Equal(t, int64(80), healthyAfterAdj.AdjustmentQuota)
	assert.Equal(t, int64(-20), healthyAfterAdj.GrossMarginQuota) // 100 - 40 - 80
	assert.True(t, healthyAfterAdj.NegativeMargin)
	assert.InDelta(t, -0.2, healthyAfterAdj.MarginRate, 1e-9)
}

func TestPricingService_TokenNormalizationAndExpandedProbeMatrix(t *testing.T) {
	_, svc := setupPricingTestEnv(t)
	ctx := context.Background()

	tests := []struct {
		name      string
		expr      string
		usage     UsageEstimateInput
		wantQuota int64
		wantTier  string
	}{
		{
			name: "openai_inclusive_subtracts_used_cr_keeps_unused_img",
			expr: `tier("base", p * 2 + c * 10 + cr * 0.2)`,
			usage: UsageEstimateInput{
				PromptTokens:     1000,
				CompletionTokens: 100,
				CacheReadTokens:  400,
				ImageInputTokens: 200,
				QuotaPerUnit:     DefaultQuotaPerUnit,
			},
			// p = 1000 - 400 = 600 (img not in expr, stays in p); c = 100; cr = 400
			// (600*2 + 100*10 + 400*0.2) / 1e6 * 500000 = 2280 * 0.5 = 1140
			wantQuota: 1140,
			wantTier:  "base",
		},
		{
			name: "openai_inclusive_folds_unpriced_cc12h_2x_into_cc",
			expr: `tier("base", p * 2 + cc * 3)`,
			usage: UsageEstimateInput{
				PromptTokens:        1000,
				CacheCreationTokens: 200,
				CacheCreation12h:    100,
				QuotaPerUnit:        DefaultQuotaPerUnit,
			},
			// real cc tokens subtracted from p = 200 + 100 = 300 => p = 700
			// cc billed = 200 + 100*2 = 400
			// (700*2 + 400*3) / 1e6 * 500000 = 2600 * 0.5 = 1300
			wantQuota: 1300,
			wantTier:  "base",
		},
		{
			name: "openai_inclusive_clamps_p_and_c_at_zero",
			expr: `tier("base", p * 2 + c * 10 + cr * 0.5 + ao * 20)`,
			usage: UsageEstimateInput{
				PromptTokens:      100,
				CompletionTokens:  50,
				CacheReadTokens:   300,
				AudioOutputTokens: 100,
				QuotaPerUnit:      DefaultQuotaPerUnit,
			},
			// p clamped to 0, c clamped to 0 => (300*0.5 + 100*20) * 0.5 = 2150 * 0.5 = 1075
			wantQuota: 1075,
			wantTier:  "base",
		},
		{
			name: "claude_exclusive_folds_unpriced_cr_and_cc1h_into_cc_and_uses_full_len",
			expr: `len <= 1000 ? tier("std", p * 3 + cc * 3.75) : tier("long", p * 6 + cc * 7.5)`,
			usage: UsageEstimateInput{
				PromptTokens:           400,
				CacheReadTokens:        500,
				CacheCreationTokens:    200,
				CacheCreation1h:        100,
				ExclusiveSubcategories: true,
				QuotaPerUnit:           DefaultQuotaPerUnit,
			},
			// len = 400 + 500 + 200 + 100 = 1200 > 1000 => long tier
			// !usedVars["cr"] => p = 400 + 500 = 900
			// !usedVars["cc1h"] => cc = 200 + 100*(6/3.75) = 360
			// (900*6 + 360*7.5) / 1e6 * 500000 = (5400 + 2700) * 0.5 = 4050
			wantQuota: 4050,
			wantTier:  "long",
		},
		{
			name: "openai_inclusive_folds_unpriced_cc1h_multiplier_into_cc",
			expr: `tier("base", p * 3 + cc * 3.75)`,
			usage: UsageEstimateInput{
				PromptTokens:        1000,
				CacheCreationTokens: 200,
				CacheCreation1h:     100,
				QuotaPerUnit:        DefaultQuotaPerUnit,
			},
			// real cc tokens subtracted from p = 200 + 100 = 300 => p = 700
			// cc billed = 200 + 100*(6/3.75) = 360
			// (700*3 + 360*3.75) / 1e6 * 500000 = (2100 + 1350) * 0.5 = 1725
			wantQuota: 1725,
			wantTier:  "base",
		},
		{
			name: "openai_inclusive_folds_unpriced_cc1h_into_p_when_cc_also_omitted",
			expr: `tier("base", p * 3)`,
			usage: UsageEstimateInput{
				PromptTokens:        1000,
				CacheCreationTokens: 200,
				CacheCreation1h:     100,
				QuotaPerUnit:        DefaultQuotaPerUnit,
			},
			// p already has 1x cc and 1x cc1h; extra cc1h weight = 100*(6/3.75 - 1) = 60 => p = 1060
			// 1060*3 / 1e6 * 500000 = 3180 * 0.5 = 1590
			wantQuota: 1590,
			wantTier:  "base",
		},
		{
			name: "openai_inclusive_len_defaults_to_prompt_tokens_without_double_counting_cache",
			expr: `len <= 1000 ? tier("std", p * 2 + cr * 0.5) : tier("long", p * 6 + cr * 1.5)`,
			usage: UsageEstimateInput{
				PromptTokens:    900,
				CacheReadTokens: 400,
				QuotaPerUnit:    DefaultQuotaPerUnit,
			},
			// inclusive len = PromptTokens = 900 <= 1000 => std tier
			// p = 900 - 400 = 500; cr = 400
			// (500*2 + 400*0.5) / 1e6 * 500000 = 1200 * 0.5 = 600
			wantQuota: 600,
			wantTier:  "std",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := svc.EvaluateExpressionQuota(tc.expr, tc.usage)
			require.NoError(t, err)
			assert.Equal(t, tc.wantQuota, res.Quota)
			assert.Equal(t, tc.wantTier, res.TierName)
		})
	}

	// Expanded probe matrix catches cost inversion on subcategory variables (e.g. audio output).
	saleNoAudio := &PriceRevision{
		PublicID:     "prc_sale_no_ao",
		Kind:         PriceKindSale,
		Unit:         "token",
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		Expression:   `tier("base", p * 4 + c * 12)`,
	}
	costExpensiveAudio := &PriceRevision{
		PublicID:     "prc_cost_exp_ao",
		Kind:         PriceKindCost,
		Unit:         "token",
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		Expression:   `tier("base", p * 2 + c * 8 + ao * 40)`,
	}
	report, err := svc.ValidateAntiInversion(ctx, saleNoAudio, costExpensiveAudio, nil)
	require.ErrorIs(t, err, ErrPriceInversion)
	require.NotNil(t, report)
	assert.False(t, report.Passed)
	assert.NotEmpty(t, report.Inversions)
}

func TestPricingService_ValidateAntiInversion_ImageAndTaskProbes(t *testing.T) {
	_, svc := setupPricingTestEnv(t)
	ctx := context.Background()

	// 1. PriceUnitImage: inverted when cost per image > sale per image.
	saleImg := &PriceRevision{
		PublicID:     "prc_sale_img_low",
		Kind:         PriceKindSale,
		Unit:         PriceUnitImage,
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		Expression:   `tier("image", fixed(0.04)) * image_count`,
	}
	costImg := &PriceRevision{
		PublicID:     "prc_cost_img_high",
		Kind:         PriceKindCost,
		Unit:         PriceUnitImage,
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		Expression:   `tier("image", fixed(0.06)) * image_count`,
	}
	report, err := svc.ValidateAntiInversion(ctx, saleImg, costImg, nil)
	require.ErrorIs(t, err, ErrPriceInversion)
	require.NotNil(t, report)
	assert.False(t, report.Passed)

	// Verify image_count probes {1, 2, 4, 10} were all evaluated.
	seenProbes := make(map[string]AntiInversionScenarioResult)
	for _, sc := range report.Scenarios {
		seenProbes[sc.Name] = sc
	}
	for _, name := range []string{"image_count_1", "image_count_2", "image_count_4", "image_count_10"} {
		sc, ok := seenProbes[name]
		require.True(t, ok, "expected probe scenario %s", name)
		assert.True(t, sc.Inverted)
	}
	assert.Equal(t, int64(200_000), seenProbes["image_count_10"].SaleQuota)
	assert.Equal(t, int64(300_000), seenProbes["image_count_10"].CostQuota)

	// 2. PriceUnitTask with u("image_count"): inverted when cost > sale, passes when sale >= cost.
	saleTaskLow := &PriceRevision{
		PublicID:     "prc_sale_task_low",
		Kind:         PriceKindSale,
		Unit:         PriceUnitTask,
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		Expression:   `u("image_count") * 0.03`,
	}
	costTaskHigh := &PriceRevision{
		PublicID:     "prc_cost_task_high",
		Kind:         PriceKindCost,
		Unit:         PriceUnitTask,
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		Expression:   `u("image_count") * 0.05`,
	}
	report, err = svc.ValidateAntiInversion(ctx, saleTaskLow, costTaskHigh, nil)
	require.ErrorIs(t, err, ErrPriceInversion)
	require.NotNil(t, report)
	assert.False(t, report.Passed)

	saleTaskHealthy := &PriceRevision{
		PublicID:     "prc_sale_task_ok",
		Kind:         PriceKindSale,
		Unit:         PriceUnitTask,
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		Expression:   `u("image_count") * 0.08`,
	}
	report, err = svc.ValidateAntiInversion(ctx, saleTaskHealthy, costTaskHigh, nil)
	require.NoError(t, err)
	require.NotNil(t, report)
	assert.True(t, report.Passed)
	assert.Empty(t, report.Inversions)
}

func TestPricingService_PriceUnitVideoConsistencyAndBoundaryProbes(t *testing.T) {
	_, svc := setupPricingTestEnv(t)
	ctx := context.Background()

	// 1. PriceUnitVideo must reject fixed() (which carries a 1,000,000x token-scale factor).
	_, err := svc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:       PriceKindSale,
		TargetType: PriceTargetModelRevision,
		TargetID:   301,
		Revision:   "vid-fixed-bad",
		Unit:       PriceUnitVideo,
		Expression: `fixed(0.50)`,
	})
	require.ErrorIs(t, err, ErrInvalidInput)

	// 2. Flat USD expression with PriceUnitVideo evaluates with TaskUsageBilling=true (0.50 USD = 250,000 quota, NOT 0.25 quota).
	flatSale := &PriceRevision{
		PublicID:     "prc_vid_flat_sale",
		Kind:         PriceKindSale,
		Unit:         PriceUnitVideo,
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		RoundingMode: RoundingModeHalfUp,
		Expression:   `0.50`,
	}
	flatCost := &PriceRevision{
		PublicID:     "prc_vid_flat_cost",
		Kind:         PriceKindCost,
		Unit:         PriceUnitVideo,
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		RoundingMode: RoundingModeHalfUp,
		Expression:   `0.30`,
	}
	flatReport, err := svc.ValidateAntiInversion(ctx, flatSale, flatCost, nil)
	require.NoError(t, err)
	assert.True(t, flatReport.Passed)

	probesByName := make(map[string]AntiInversionScenarioResult, len(flatReport.Scenarios))
	for _, sc := range flatReport.Scenarios {
		probesByName[sc.Name] = sc
	}
	for _, name := range []string{"video_seconds_1", "video_seconds_5", "video_seconds_10", "video_seconds_30", "video_seconds_300"} {
		sc, ok := probesByName[name]
		require.True(t, ok, "expected video probe %s", name)
		assert.Equal(t, int64(250_000), sc.SaleQuota)
		assert.Equal(t, int64(150_000), sc.CostQuota)
	}

	// 3. Boundary probes at 1s and 300s catch inversions that {5, 10, 30} would miss.
	tieredSale := &PriceRevision{
		PublicID:     "prc_vid_tier_sale",
		Kind:         PriceKindSale,
		Unit:         PriceUnitVideo,
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		RoundingMode: RoundingModeHalfUp,
		Expression:   `u("seconds") <= 60 ? u("seconds") * 0.10 : u("seconds") * 0.05`,
	}
	linearCost := &PriceRevision{
		PublicID:     "prc_vid_linear_cost",
		Kind:         PriceKindCost,
		Unit:         PriceUnitVideo,
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		RoundingMode: RoundingModeHalfUp,
		Expression:   `u("seconds") * 0.08`,
	}
	inv300Report, err := svc.ValidateAntiInversion(ctx, tieredSale, linearCost, nil)
	require.ErrorIs(t, err, ErrPriceInversion)
	require.NotNil(t, inv300Report)
	assert.False(t, inv300Report.Passed)
	require.NotEmpty(t, inv300Report.Inversions)
	assert.Equal(t, "video_seconds_300", inv300Report.Inversions[0].Name)

	// 1s minimum charge inversion: cost has MinChargeQuota=100,000 ($0.20) while sale is $0.10/s (50,000 at 1s).
	sale1s := &PriceRevision{
		PublicID:     "prc_vid_1s_sale",
		Kind:         PriceKindSale,
		Unit:         PriceUnitVideo,
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		RoundingMode: RoundingModeHalfUp,
		Expression:   `u("seconds") * 0.10`,
	}
	cost1sFloor := &PriceRevision{
		PublicID:       "prc_vid_1s_cost",
		Kind:           PriceKindCost,
		Unit:           PriceUnitVideo,
		Currency:       "USD",
		QuotaPerUnit:   DefaultQuotaPerUnit,
		RoundingMode:   RoundingModeHalfUp,
		MinChargeQuota: 100_000,
		Expression:     `u("seconds") * 0.02`,
	}
	inv1sReport, err := svc.ValidateAntiInversion(ctx, sale1s, cost1sFloor, nil)
	require.ErrorIs(t, err, ErrPriceInversion)
	require.NotNil(t, inv1sReport)
	assert.False(t, inv1sReport.Passed)
	require.NotEmpty(t, inv1sReport.Inversions)
	assert.Equal(t, "video_seconds_1", inv1sReport.Inversions[0].Name)
}

func TestPricingService_PriceUnitAudioAntiInversionProbes(t *testing.T) {
	_, svc := setupPricingTestEnv(t)
	ctx := context.Background()

	// 1. PriceUnitAudio must reject fixed() (token-scale factor).
	_, err := svc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:       PriceKindSale,
		TargetType: PriceTargetModelRevision,
		TargetID:   401,
		Revision:   "audio-fixed-bad",
		Unit:       PriceUnitAudio,
		Expression: `fixed(0.02)`,
	})
	require.ErrorIs(t, err, ErrInvalidInput)

	// 2. Healthy TTS characters pricing passes and evaluates all audio_characters_* and audio_seconds_* probes.
	ttsSale := &PriceRevision{
		PublicID:     "prc_audio_tts_sale",
		Kind:         PriceKindSale,
		Unit:         PriceUnitAudio,
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		RoundingMode: RoundingModeHalfUp,
		Expression:   `u("characters") * 0.000015`,
	}
	ttsCost := &PriceRevision{
		PublicID:     "prc_audio_tts_cost",
		Kind:         PriceKindCost,
		Unit:         PriceUnitAudio,
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		RoundingMode: RoundingModeHalfUp,
		Expression:   `u("characters") * 0.000010`,
	}
	report, err := svc.ValidateAntiInversion(ctx, ttsSale, ttsCost, nil)
	require.NoError(t, err)
	assert.True(t, report.Passed)
	assert.Empty(t, report.Inversions)

	probesByName := make(map[string]AntiInversionScenarioResult, len(report.Scenarios))
	for _, sc := range report.Scenarios {
		probesByName[sc.Name] = sc
	}
	for _, name := range []string{
		"audio_characters_100",
		"audio_characters_1000",
		"audio_characters_50000",
		"audio_seconds_1",
		"audio_seconds_60",
		"audio_seconds_600",
	} {
		_, ok := probesByName[name]
		require.True(t, ok, "expected audio probe %s", name)
	}
	// 50,000 chars * $0.000015 = $0.75 * 500,000 = 375,000 quota
	assert.Equal(t, int64(375_000), probesByName["audio_characters_50000"].SaleQuota)
	assert.Equal(t, int64(250_000), probesByName["audio_characters_50000"].CostQuota)

	// 3. Inverted TTS pricing at 50,000 chars tier is caught with ErrPriceInversion.
	ttsTieredSale := &PriceRevision{
		PublicID:     "prc_audio_tts_tiered_sale",
		Kind:         PriceKindSale,
		Unit:         PriceUnitAudio,
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		RoundingMode: RoundingModeHalfUp,
		Expression:   `u("characters") <= 10000 ? u("characters") * 0.000015 : u("characters") * 0.000008`,
	}
	invCharsReport, err := svc.ValidateAntiInversion(ctx, ttsTieredSale, ttsCost, nil)
	require.ErrorIs(t, err, ErrPriceInversion)
	require.NotNil(t, invCharsReport)
	assert.False(t, invCharsReport.Passed)
	require.NotEmpty(t, invCharsReport.Inversions)
	assert.Equal(t, "audio_characters_50000", invCharsReport.Inversions[0].Name)

	// 4. Inverted ASR audio_seconds pricing is caught at audio_seconds_600.
	asrSale := &PriceRevision{
		PublicID:     "prc_audio_asr_sale",
		Kind:         PriceKindSale,
		Unit:         PriceUnitAudio,
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		RoundingMode: RoundingModeHalfUp,
		Expression:   `u("audio_seconds") <= 120 ? u("audio_seconds") * 0.0002 : u("audio_seconds") * 0.00005`,
	}
	asrCost := &PriceRevision{
		PublicID:     "prc_audio_asr_cost",
		Kind:         PriceKindCost,
		Unit:         PriceUnitAudio,
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		RoundingMode: RoundingModeHalfUp,
		Expression:   `u("audio_seconds") * 0.0001`,
	}
	invSecReport, err := svc.ValidateAntiInversion(ctx, asrSale, asrCost, nil)
	require.ErrorIs(t, err, ErrPriceInversion)
	require.NotNil(t, invSecReport)
	assert.False(t, invSecReport.Passed)
	require.NotEmpty(t, invSecReport.Inversions)
	assert.Equal(t, "audio_seconds_600", invSecReport.Inversions[0].Name)

	// 5. Token-billed PriceUnitAudio (no u(...)) evaluates at $/1M-token scale (TaskUsageBilling=false),
	// runs the full antiInversionProbeMatrix (including audio_input_heavy / audio_output_heavy),
	// and enforces $/1M-token magnitude checks.
	tokenAudioSale := &PriceRevision{
		PublicID:     "prc_audio_tok_sale",
		Kind:         PriceKindSale,
		Unit:         PriceUnitAudio,
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		RoundingMode: RoundingModeHalfUp,
		Expression:   `tier("base", p * 2 + c * 8 + ai * 30 + ao * 60)`,
	}
	tokenAudioCost := &PriceRevision{
		PublicID:     "prc_audio_tok_cost",
		Kind:         PriceKindCost,
		Unit:         PriceUnitAudio,
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		RoundingMode: RoundingModeHalfUp,
		Expression:   `tier("base", p * 1 + c * 4 + ai * 15 + ao * 30)`,
	}
	tokReport, err := svc.ValidateAntiInversion(ctx, tokenAudioSale, tokenAudioCost, nil)
	require.NoError(t, err)
	assert.True(t, tokReport.Passed)
	assert.Empty(t, tokReport.Inversions)

	tokProbes := make(map[string]AntiInversionScenarioResult, len(tokReport.Scenarios))
	for _, sc := range tokReport.Scenarios {
		tokProbes[sc.Name] = sc
	}
	// audio_input_heavy: p=2000, c=1000, ai=20000 -> sale = (4000 + 8000 + 600000) / 1M * 500k = 306,000 quota.
	aiProbe, ok := tokProbes["audio_input_heavy"]
	require.True(t, ok, "expected audio_input_heavy in token-billed PriceUnitAudio probe matrix")
	assert.Equal(t, int64(306_000), aiProbe.SaleQuota)
	assert.Equal(t, int64(153_000), aiProbe.CostQuota)
	// audio_output_heavy: p=2000, c=1000, ao=10000 -> sale = (4000 + 8000 + 600000) / 1M * 500k = 306,000 quota.
	aoProbe, ok := tokProbes["audio_output_heavy"]
	require.True(t, ok, "expected audio_output_heavy in token-billed PriceUnitAudio probe matrix")
	assert.Equal(t, int64(306_000), aoProbe.SaleQuota)
	assert.Equal(t, int64(153_000), aoProbe.CostQuota)

	// 6. Token-billed PriceUnitAudio catches inversion on audio_output_heavy.
	tokenAudioInvertedSale := &PriceRevision{
		PublicID:     "prc_audio_tok_inv_sale",
		Kind:         PriceKindSale,
		Unit:         PriceUnitAudio,
		Currency:     "USD",
		QuotaPerUnit: DefaultQuotaPerUnit,
		RoundingMode: RoundingModeHalfUp,
		Expression:   `tier("base", p * 2 + c * 8 + ai * 30 + ao * 20)`,
	}
	tokInvReport, err := svc.ValidateAntiInversion(ctx, tokenAudioInvertedSale, tokenAudioCost, nil)
	require.ErrorIs(t, err, ErrPriceInversion)
	require.NotNil(t, tokInvReport)
	assert.False(t, tokInvReport.Passed)
	require.NotEmpty(t, tokInvReport.Inversions)
	assert.Equal(t, "audio_output_heavy", tokInvReport.Inversions[0].Name)

	// 7. Token-billed PriceUnitAudio rejects $/token magnitude mistakes (e.g. ai * 5000).
	_, err = svc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:       PriceKindSale,
		TargetType: PriceTargetModelRevision,
		TargetID:   402,
		Revision:   "audio-tok-magnitude-bad",
		Unit:       PriceUnitAudio,
		Expression: `tier("base", p * 2 + ai * 5000)`,
	})
	require.ErrorIs(t, err, ErrInvalidInput)
}
