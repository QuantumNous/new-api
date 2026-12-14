package service

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupWalletGroupBillingTestEnv(t *testing.T) *gorm.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)

	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousRedis := common.RedisEnabled
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousGroupRatio := ratio_setting.GetGroupRatioCopy()
	previousGroupGroupRatioJSON := ratio_setting.GroupGroupRatio2JSONString()
	previousQuotaSetting := *operation_setting.GetQuotaSetting()

	db, err := gorm.Open(
		sqlite.Open("file:"+strings.ReplaceAll(t.Name(), "/", "_")+"?mode=memory&cache=shared"),
		&gorm.Config{},
	)
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.Token{},
		&model.Channel{},
		&model.Log{},
		&model.SubscriptionPlan{},
		&model.UserSubscription{},
		&model.SubscriptionPreConsumeRecord{},
	))

	model.DB, model.LOG_DB = db, db
	common.RedisEnabled = false
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	t.Setenv("LOG_SQL_DSN", "")
	require.NoError(t, model.InitLogDB())

	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"sub_high":5,"sub_free":0,"free_wallet":0,"vip":2,"cheap":0.5,"partner":3}`))
	require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(`{"default":{"vip":1.5},"sub_high":{"vip":4.0}}`))
	*operation_setting.GetQuotaSetting() = operation_setting.QuotaSetting{
		TrustQuotaUSD:             0,
		PreConsumeMultiplier:      1,
		EnableFreeModelPreConsume: false,
	}

	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.RedisEnabled = previousRedis
		common.SetDatabaseTypes(previousMainType, previousLogType)
		if b, err := common.Marshal(previousGroupRatio); err == nil {
			_ = ratio_setting.UpdateGroupRatioByJSONString(string(b))
		}
		_ = ratio_setting.UpdateGroupGroupRatioByJSONString(previousGroupGroupRatioJSON)
		*operation_setting.GetQuotaSetting() = previousQuotaSetting
		_ = sqlDB.Close()
	})
	return db
}

func newTestBillingGinContext() *gin.Context {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	return c
}

func TestBillingSessionWalletGroupMatrix(t *testing.T) {
	db := setupWalletGroupBillingTestEnv(t)
	now := time.Now().Unix()

	plan := model.SubscriptionPlan{
		Title:         "High Ratio Plan",
		DurationUnit:  model.SubscriptionDurationMonth,
		DurationValue: 1,
		Enabled:       true,
		TotalAmount:   10000,
		UpgradeGroup:  "sub_high",
	}
	require.NoError(t, db.Create(&plan).Error)
	model.InvalidateSubscriptionPlanCache(plan.Id)

	channel := model.Channel{Name: "test-ch", Status: common.ChannelStatusEnabled}
	require.NoError(t, db.Create(&channel).Error)

	// Base tiered expression: $2/1M prompt, $2/1M completion.
	// With QuotaPerUnit=500000: 1000 tokens => rawCost=2000 => quotaBeforeGroup = 2000/1e6 * 500000 = 1000.
	// At sub_high (5.0x) => 5000; at default (1.0x) => 1000.
	const testExpr = `tier("base", p * 2 + c * 2)`

	tests := []struct {
		name               string
		userGroup          string
		billingPref        string
		explicitTokenGroup string
		autoGroup          string
		walletQuota        int
		subTotal           int64
		subUsed            int64
		allowOverflow      bool
		subs               []model.UserSubscription // optional custom subscription chain
		wantErrCode        types.ErrorCode
		wantBillingSource  string
		wantUserGroup      string
		wantUsingGroup     string
		wantGroupRatio     float64
		wantPreConsume     int
		wantWalletAfter    int
		wantSubUsedAfter   int64
	}{
		{
			name:              "M1 subscription_first with sufficient subscription uses 5x subscription group",
			userGroup:         "sub_high",
			billingPref:       "subscription_first",
			walletQuota:       2000,
			subTotal:          10000,
			allowOverflow:     true,
			wantBillingSource: BillingSourceSubscription,
			wantUserGroup:     "sub_high",
			wantUsingGroup:    "sub_high",
			wantGroupRatio:    5.0,
			wantPreConsume:    5000,
			wantWalletAfter:   2000,
			wantSubUsedAfter:  5000,
		},
		{
			name:              "M2 subscription_first overflow to wallet reprices from 5x to 1x before balance check",
			userGroup:         "sub_high",
			billingPref:       "subscription_first",
			walletQuota:       2000, // < 5000 (sub_high), >= 1000 (default)
			subTotal:          1000,
			subUsed:           900, // only 100 left
			allowOverflow:     true,
			wantBillingSource: BillingSourceWallet,
			wantUserGroup:     "default",
			wantUsingGroup:    "default",
			wantGroupRatio:    1.0,
			wantPreConsume:    1000,
			wantWalletAfter:   1000, // 2000 - 1000
			wantSubUsedAfter:  900,
		},
		{
			name:             "M3 subscription_first without allow_wallet_overflow rejects and leaves wallet untouched",
			userGroup:        "sub_high",
			billingPref:      "subscription_first",
			walletQuota:      2000,
			subTotal:         1000,
			subUsed:          900,
			allowOverflow:    false,
			wantErrCode:      types.ErrorCodeInsufficientUserQuota,
			wantWalletAfter:  2000,
			wantSubUsedAfter: 900,
		},
		{
			name:              "M4 wallet_only charges 1x baseline group",
			userGroup:         "sub_high",
			billingPref:       "wallet_only",
			walletQuota:       2000,
			subTotal:          10000,
			allowOverflow:     true,
			wantBillingSource: BillingSourceWallet,
			wantUserGroup:     "default",
			wantUsingGroup:    "default",
			wantGroupRatio:    1.0,
			wantPreConsume:    1000,
			wantWalletAfter:   1000,
			wantSubUsedAfter:  0,
		},
		{
			name:             "M5 wallet_only insufficient wallet rejects using 1x needed quota",
			userGroup:        "sub_high",
			billingPref:      "wallet_only",
			walletQuota:      500,
			subTotal:         10000,
			allowOverflow:    true,
			wantErrCode:      types.ErrorCodeInsufficientUserQuota,
			wantUserGroup:    "default",
			wantUsingGroup:   "default",
			wantGroupRatio:   1.0,
			wantWalletAfter:  500,
			wantSubUsedAfter: 0,
		},
		{
			name:              "M6 wallet_first with sufficient wallet uses 1x baseline group",
			userGroup:         "sub_high",
			billingPref:       "wallet_first",
			walletQuota:       2000,
			subTotal:          10000,
			allowOverflow:     true,
			wantBillingSource: BillingSourceWallet,
			wantUserGroup:     "default",
			wantUsingGroup:    "default",
			wantGroupRatio:    1.0,
			wantPreConsume:    1000,
			wantWalletAfter:   1000,
			wantSubUsedAfter:  0,
		},
		{
			name:              "M7 wallet_first insufficient wallet falls back to subscription and restores 5x ratio",
			userGroup:         "sub_high",
			billingPref:       "wallet_first",
			walletQuota:       500, // insufficient even at 1x
			subTotal:          10000,
			allowOverflow:     true,
			wantBillingSource: BillingSourceSubscription,
			wantUserGroup:     "sub_high",
			wantUsingGroup:    "sub_high",
			wantGroupRatio:    5.0,
			wantPreConsume:    5000,
			wantWalletAfter:   500,
			wantSubUsedAfter:  5000,
		},
		{
			name:              "M8 subscription_only keeps 5x subscription group",
			userGroup:         "sub_high",
			billingPref:       "subscription_only",
			walletQuota:       2000,
			subTotal:          10000,
			allowOverflow:     true,
			wantBillingSource: BillingSourceSubscription,
			wantUserGroup:     "sub_high",
			wantUsingGroup:    "sub_high",
			wantGroupRatio:    5.0,
			wantPreConsume:    5000,
			wantWalletAfter:   2000,
			wantSubUsedAfter:  5000,
		},
		{
			name:               "M9 explicit token group vip stays vip while UserGroup switches to default for GroupGroupRatio",
			userGroup:          "sub_high",
			billingPref:        "wallet_only",
			explicitTokenGroup: "vip",
			walletQuota:        3000,
			subTotal:           10000,
			allowOverflow:      true,
			wantBillingSource:  BillingSourceWallet,
			wantUserGroup:      "default",
			wantUsingGroup:     "vip",
			wantGroupRatio:     1.5, // GroupGroupRatio["default"]["vip"] = 1.5 (not sub_high->vip = 4.0)
			wantPreConsume:     1500,
			wantWalletAfter:    1500,
			wantSubUsedAfter:   0,
		},
		{
			name:               "M10 auto_group keeps selected group while UserGroup switches to baseline",
			userGroup:          "sub_high",
			billingPref:        "wallet_only",
			explicitTokenGroup: "auto",
			autoGroup:          "cheap",
			walletQuota:        2000,
			subTotal:           10000,
			allowOverflow:      true,
			wantBillingSource:  BillingSourceWallet,
			wantUserGroup:      "default",
			wantUsingGroup:     "cheap",
			wantGroupRatio:     0.5,
			wantPreConsume:     500,
			wantWalletAfter:    1500,
			wantSubUsedAfter:   0,
		},
		{
			name:              "M11 admin manually assigned partner group is never overridden by wallet billing",
			userGroup:         "partner",
			billingPref:       "wallet_only",
			walletQuota:       5000,
			subTotal:          10000,
			allowOverflow:     true,
			wantBillingSource: BillingSourceWallet,
			wantUserGroup:     "partner",
			wantUsingGroup:    "partner",
			wantGroupRatio:    3.0,
			wantPreConsume:    3000,
			wantWalletAfter:   2000,
			wantSubUsedAfter:  0,
		},
		{
			name:          "M12 renewed chain with empty prev_user_group recovers baseline default",
			userGroup:     "sub_high",
			billingPref:   "wallet_only",
			walletQuota:   2000,
			allowOverflow: true,
			subs: []model.UserSubscription{
				{PlanId: plan.Id, Status: "expired", StartTime: now - 7200, EndTime: now - 100, UpgradeGroup: "sub_high", PrevUserGroup: "default", AmountTotal: 10000, AllowWalletOverflow: true},
				{PlanId: plan.Id, Status: "active", StartTime: now - 100, EndTime: now + 3600, UpgradeGroup: "sub_high", PrevUserGroup: "", AmountTotal: 10000, AllowWalletOverflow: true},
			},
			wantBillingSource: BillingSourceWallet,
			wantUserGroup:     "default",
			wantUsingGroup:    "default",
			wantGroupRatio:    1.0,
			wantPreConsume:    1000,
			wantWalletAfter:   1000,
		},
		{
			name:          "M13 chained multi-tier upgrade recovers original baseline default",
			userGroup:     "sub_high",
			billingPref:   "wallet_only",
			walletQuota:   2000,
			allowOverflow: true,
			subs: []model.UserSubscription{
				{PlanId: plan.Id, Status: "active", StartTime: now - 500, EndTime: now + 1800, UpgradeGroup: "vip", PrevUserGroup: "default", AmountTotal: 10000, AllowWalletOverflow: true},
				{PlanId: plan.Id, Status: "active", StartTime: now - 100, EndTime: now + 3600, UpgradeGroup: "sub_high", PrevUserGroup: "vip", AmountTotal: 10000, AllowWalletOverflow: true},
			},
			wantBillingSource: BillingSourceWallet,
			wantUserGroup:     "default",
			wantUsingGroup:    "default",
			wantGroupRatio:    1.0,
			wantPreConsume:    1000,
			wantWalletAfter:   1000,
		},
		{
			name:          "M15 overflow into zero-ratio free wallet group succeeds even with zero wallet balance",
			userGroup:     "sub_high",
			billingPref:   "subscription_first",
			walletQuota:   0,
			allowOverflow: true,
			subs: []model.UserSubscription{
				{PlanId: plan.Id, Status: "active", StartTime: now - 100, EndTime: now + 3600, UpgradeGroup: "sub_high", PrevUserGroup: "free_wallet", AmountTotal: 1000, AmountUsed: 950, AllowWalletOverflow: true},
			},
			wantBillingSource: BillingSourceWallet,
			wantUserGroup:     "free_wallet",
			wantUsingGroup:    "free_wallet",
			wantGroupRatio:    0.0,
			wantPreConsume:    0,
			wantWalletAfter:   0,
			wantSubUsedAfter:  950,
		},
		{
			name:          "M16 subscription_first awaiting expiry sweep still reverts wallet billing to 1x baseline",
			userGroup:     "sub_high",
			billingPref:   "subscription_first",
			walletQuota:   2000,
			allowOverflow: false,
			subs: []model.UserSubscription{
				{PlanId: plan.Id, Status: "active", StartTime: now - 3600, EndTime: now - 15, UpgradeGroup: "sub_high", PrevUserGroup: "default", AmountTotal: 10000, AllowWalletOverflow: false},
			},
			wantBillingSource: BillingSourceWallet,
			wantUserGroup:     "default",
			wantUsingGroup:    "default",
			wantGroupRatio:    1.0,
			wantPreConsume:    1000,
			wantWalletAfter:   1000,
		},
	}

	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			user := model.User{
				Username:    fmt.Sprintf("matrix-user-%d", i),
				Password:    "unused-hash",
				Status:      common.UserStatusEnabled,
				Group:       tc.userGroup,
				Quota:       tc.walletQuota,
				AuthVersion: 1,
				AffCode:     fmt.Sprintf("matrix-aff-%d", i),
			}
			require.NoError(t, db.Create(&user).Error)

			tok := model.Token{
				UserId:         user.Id,
				Key:            fmt.Sprintf("matrixtoken%d", i),
				Name:           "matrix-key",
				Status:         common.TokenStatusEnabled,
				RemainQuota:    50000,
				UnlimitedQuota: false,
				Group:          tc.explicitTokenGroup,
				ExpiredTime:    -1,
			}
			require.NoError(t, db.Create(&tok).Error)

			var activeSub model.UserSubscription
			if len(tc.subs) > 0 {
				for idx := range tc.subs {
					s := tc.subs[idx]
					s.UserId = user.Id
					require.NoError(t, db.Create(&s).Error)
					activeSub = s
				}
			} else {
				activeSub = model.UserSubscription{
					UserId:              user.Id,
					PlanId:              plan.Id,
					AmountTotal:         tc.subTotal,
					AmountUsed:          tc.subUsed,
					StartTime:           now - 300,
					EndTime:             now + 3600,
					Status:              "active",
					UpgradeGroup:        "sub_high",
					PrevUserGroup:       "default",
					AllowWalletOverflow: tc.allowOverflow,
				}
				require.NoError(t, db.Create(&activeSub).Error)
			}

			c := newTestBillingGinContext()
			usingGroup := tc.userGroup
			if tc.explicitTokenGroup != "" {
				usingGroup = tc.explicitTokenGroup
			}
			if tc.autoGroup != "" {
				c.Set("auto_group", tc.autoGroup)
				usingGroup = tc.autoGroup
			}
			initRatioInfo := computeGroupRatioInfo(tc.userGroup, usingGroup)
			initPreConsume := int(1000 * initRatioInfo.GroupRatio)

			info := &relaycommon.RelayInfo{
				RequestId:          fmt.Sprintf("req-matrix-%d", i),
				UserId:             user.Id,
				TokenId:            tok.Id,
				TokenKey:           tok.Key,
				TokenGroup:         usingGroup,
				ExplicitTokenGroup: tc.explicitTokenGroup,
				UserGroup:          tc.userGroup,
				UsingGroup:         usingGroup,
				OriginalUserGroup:  tc.userGroup,
				OriginalUsingGroup: usingGroup,
				OriginModelName:    "test-tiered-model",
				StartTime:          time.Now(),
				ChannelMeta:        &relaycommon.ChannelMeta{ChannelId: channel.Id},
				UserSetting:        dto.UserSetting{BillingPreference: tc.billingPref},
				PriceData: hosttypes.PriceData{
					GroupRatioInfo:    initRatioInfo,
					QuotaToPreConsume: initPreConsume,
				},
				TieredBillingSnapshot: &billingexpr.BillingSnapshot{
					BillingMode:               billing_setting.BillingModeTieredExpr,
					ModelName:                 "test-tiered-model",
					ExprString:                testExpr,
					ExprHash:                  billingexpr.ExprHashString(testExpr),
					GroupRatio:                initRatioInfo.GroupRatio,
					EstimatedPromptTokens:     1000,
					PreConsumeMultiplier:      1,
					EstimatedQuotaBeforeGroup: 1000,
					EstimatedQuotaAfterGroup:  initPreConsume,
					EstimatedTier:             "base",
					QuotaPerUnit:              common.QuotaPerUnit,
					ExprVersion:               billingexpr.ExprVersion(testExpr),
				},
			}
			info.SetEstimatePromptTokens(1000)

			apiErr := PreConsumeBilling(c, initPreConsume, info)
			if tc.wantErrCode != "" {
				require.NotNil(t, apiErr)
				assert.Equal(t, tc.wantErrCode, apiErr.GetErrorCode())
				if tc.wantUserGroup != "" {
					assert.Equal(t, tc.wantUserGroup, info.UserGroup)
					assert.Equal(t, tc.wantUsingGroup, info.UsingGroup)
					assert.InDelta(t, tc.wantGroupRatio, info.PriceData.GroupRatioInfo.GroupRatio, 1e-9)
				}
			} else {
				require.Nil(t, apiErr)
				assert.Equal(t, tc.wantBillingSource, info.BillingSource)
				assert.Equal(t, tc.wantUserGroup, info.UserGroup)
				assert.Equal(t, tc.wantUsingGroup, info.UsingGroup)
				assert.InDelta(t, tc.wantGroupRatio, info.PriceData.GroupRatioInfo.GroupRatio, 1e-9)
				assert.InDelta(t, tc.wantGroupRatio, info.TieredBillingSnapshot.GroupRatio, 1e-9)
				assert.Equal(t, tc.wantPreConsume, info.FinalPreConsumedQuota)

				// Settle with actual usage = 1000 prompt + 500 completion => 1500 before group.
				PostTextConsumeQuota(c, info, &dto.Usage{PromptTokens: 1000, CompletionTokens: 500, TotalTokens: 1500}, nil)
				expectedActual := int(1500 * tc.wantGroupRatio)
				if tc.wantBillingSource == BillingSourceWallet {
					var afterUser model.User
					require.NoError(t, db.First(&afterUser, user.Id).Error)
					assert.Equal(t, tc.walletQuota-expectedActual, afterUser.Quota)
				} else {
					var afterSub model.UserSubscription
					require.NoError(t, db.First(&afterSub, activeSub.Id).Error)
					assert.EqualValues(t, tc.subUsed+int64(expectedActual), afterSub.AmountUsed)
				}

				// Verify consume log records the effective billed group & ratio.
				var logRow model.Log
				require.NoError(t, db.Where("user_id = ? AND type = ?", user.Id, model.LogTypeConsume).Order("id desc").First(&logRow).Error)
				assert.Equal(t, tc.wantUsingGroup, logRow.Group)
				assert.Equal(t, expectedActual, logRow.Quota)
			}

			// Verify pre-settlement expectations on failure cases too.
			if tc.wantErrCode != "" {
				var afterUser model.User
				require.NoError(t, db.First(&afterUser, user.Id).Error)
				assert.Equal(t, tc.wantWalletAfter, afterUser.Quota)
				var afterSub model.UserSubscription
				require.NoError(t, db.First(&afterSub, activeSub.Id).Error)
				assert.EqualValues(t, tc.wantSubUsedAfter, afterSub.AmountUsed)
			}
		})
	}
}

func TestWalletGroupRepricingZeroRatioGuardAndModes(t *testing.T) {
	db := setupWalletGroupBillingTestEnv(t)
	now := time.Now().Unix()

	plan := model.SubscriptionPlan{Title: "Plan", DurationUnit: model.SubscriptionDurationMonth, DurationValue: 1, Enabled: true, TotalAmount: 10000}
	require.NoError(t, db.Create(&plan).Error)
	model.InvalidateSubscriptionPlanCache(plan.Id)

	t.Run("M14 zero-ratio upgrade_group does not allow free wallet ride", func(t *testing.T) {
		user := model.User{Username: "zero-sub-user", Password: "unused", Status: common.UserStatusEnabled, Group: "sub_free", Quota: 5000, AuthVersion: 1, AffCode: "zero-sub-aff"}
		require.NoError(t, db.Create(&user).Error)
		require.NoError(t, db.Create(&model.UserSubscription{
			UserId: user.Id, PlanId: plan.Id, Status: "active", StartTime: now - 60, EndTime: now + 3600,
			UpgradeGroup: "sub_free", PrevUserGroup: "default", AmountTotal: 10000, AllowWalletOverflow: true,
		}).Error)

		c := newTestBillingGinContext()
		paidInfo := &relaycommon.RelayInfo{
			RequestId: "req-m14-paid", UserId: user.Id, IsPlayground: true,
			UserGroup: "sub_free", UsingGroup: "sub_free", OriginalUserGroup: "sub_free", OriginalUsingGroup: "sub_free",
			OriginModelName: "paid-per-call",
			UserSetting:     dto.UserSetting{BillingPreference: "wallet_only"},
			PriceData: hosttypes.PriceData{
				FreeModel:      true,
				UsePrice:       true,
				ModelPrice:     0.002, // 0.002 * 500000 = 1000 at 1.0x
				GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 0, GroupSpecialRatio: -1},
			},
		}
		assert.True(t, ShouldForcePreConsumeForWalletGroup(c, paidInfo))

		apiErr := PreConsumeBilling(c, 0, paidInfo)
		require.Nil(t, apiErr)
		assert.Equal(t, BillingSourceWallet, paidInfo.BillingSource)
		assert.Equal(t, "default", paidInfo.UsingGroup)
		assert.False(t, paidInfo.PriceData.FreeModel)
		assert.Equal(t, 1000, paidInfo.FinalPreConsumedQuota)

		var afterUser model.User
		require.NoError(t, db.First(&afterUser, user.Id).Error)
		assert.Equal(t, 4000, afterUser.Quota)

		// Truly free model (ModelPrice == 0) must still skip pre-consume.
		freeInfo := &relaycommon.RelayInfo{
			UserId: user.Id, UserGroup: "sub_free", UsingGroup: "sub_free",
			UserSetting: dto.UserSetting{BillingPreference: "wallet_only"},
			PriceData:   hosttypes.PriceData{FreeModel: true, UsePrice: true, ModelPrice: 0, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 0}},
		}
		assert.False(t, ShouldForcePreConsumeForWalletGroup(c, freeInfo))
	})

	t.Run("legacy per-call, legacy token-ratio, and task pricing modes reprice losslessly", func(t *testing.T) {
		user := model.User{Username: "modes-user", Password: "unused", Status: common.UserStatusEnabled, Group: "sub_high", Quota: 20000, AuthVersion: 1, AffCode: "modes-aff"}
		require.NoError(t, db.Create(&user).Error)
		require.NoError(t, db.Create(&model.UserSubscription{
			UserId: user.Id, PlanId: plan.Id, Status: "active", StartTime: now - 60, EndTime: now + 3600,
			UpgradeGroup: "sub_high", PrevUserGroup: "default", AmountTotal: 10000, AllowWalletOverflow: true,
		}).Error)

		c := newTestBillingGinContext()

		// 1) Legacy per-call with OtherRatios (0.002 * 500000 * 2 = 2000 at 1x, 10000 at 5x)
		perCall := &relaycommon.RelayInfo{
			RequestId: "req-mode-percall", UserId: user.Id, IsPlayground: true,
			UserGroup: "sub_high", UsingGroup: "sub_high", OriginalUserGroup: "sub_high", OriginalUsingGroup: "sub_high",
			OriginModelName: "img-per-call",
			UserSetting:     dto.UserSetting{BillingPreference: "wallet_only"},
			PriceData: hosttypes.PriceData{
				UsePrice:          true,
				ModelPrice:        0.002,
				GroupRatioInfo:    hosttypes.GroupRatioInfo{GroupRatio: 5.0, GroupSpecialRatio: -1},
				QuotaToPreConsume: 10000,
			},
		}
		perCall.PriceData.AddOtherRatio("n", 2)
		require.Nil(t, PreConsumeBilling(c, 10000, perCall))
		assert.Equal(t, 2000, perCall.FinalPreConsumedQuota)
		assert.InDelta(t, 1.0, perCall.PriceData.GroupRatioInfo.GroupRatio, 1e-9)

		// 2) Legacy token-ratio (1000 prompt * 1.5 modelRatio * 1x = 1500 vs 7500 at 5x)
		tokenRatio := &relaycommon.RelayInfo{
			RequestId: "req-mode-ratio", UserId: user.Id, IsPlayground: true,
			UserGroup: "sub_high", UsingGroup: "sub_high", OriginalUserGroup: "sub_high", OriginalUsingGroup: "sub_high",
			OriginModelName: "legacy-chat",
			UserSetting:     dto.UserSetting{BillingPreference: "wallet_only"},
			PriceData: hosttypes.PriceData{
				UsePrice:          false,
				ModelRatio:        1.5,
				GroupRatioInfo:    hosttypes.GroupRatioInfo{GroupRatio: 5.0, GroupSpecialRatio: -1},
				QuotaToPreConsume: 7500,
			},
		}
		tokenRatio.SetEstimatePromptTokens(1000)
		require.Nil(t, PreConsumeBilling(c, 7500, tokenRatio))
		assert.Equal(t, 1500, tokenRatio.FinalPreConsumedQuota)
		assert.InDelta(t, 1.0, tokenRatio.PriceData.GroupRatioInfo.GroupRatio, 1e-9)

		// 3) Async Task legacy per-call + OtherRatios (0.004 * 500000 * 1.5 = 3000 at 1x vs 15000 at 5x)
		taskLegacy := &relaycommon.RelayInfo{
			RequestId: "req-mode-task-legacy", UserId: user.Id, IsPlayground: true, ForcePreConsume: true,
			UserGroup: "sub_high", UsingGroup: "sub_high", OriginalUserGroup: "sub_high", OriginalUsingGroup: "sub_high",
			OriginModelName: "video-gen",
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
			UserSetting:     dto.UserSetting{BillingPreference: "wallet_only"},
			PriceData: hosttypes.PriceData{
				UsePrice:       true,
				ModelPrice:     0.004,
				Quota:          15000,
				GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 5.0, GroupSpecialRatio: -1},
			},
		}
		taskLegacy.PriceData.AddOtherRatio("duration", 1.5)
		require.Nil(t, PreConsumeBilling(c, 15000, taskLegacy))
		assert.Equal(t, 3000, taskLegacy.FinalPreConsumedQuota)
		assert.Equal(t, 3000, taskLegacy.PriceData.Quota)
		assert.InDelta(t, 1.0, taskLegacy.PriceData.GroupRatioInfo.GroupRatio, 1e-9)

		// 4) Async Task tiered_expr (beforeGroup=2500 => 12500 at 5x, 2500 at 1x)
		taskTiered := &relaycommon.RelayInfo{
			RequestId: "req-mode-task-tiered", UserId: user.Id, IsPlayground: true, ForcePreConsume: true,
			UserGroup: "sub_high", UsingGroup: "sub_high", OriginalUserGroup: "sub_high", OriginalUsingGroup: "sub_high",
			OriginModelName: "video-expr",
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
			UserSetting:     dto.UserSetting{BillingPreference: "wallet_only"},
			PriceData: hosttypes.PriceData{
				Quota:             12500,
				QuotaToPreConsume: 12500,
				GroupRatioInfo:    hosttypes.GroupRatioInfo{GroupRatio: 5.0, GroupSpecialRatio: -1},
			},
			TieredBillingSnapshot: &billingexpr.BillingSnapshot{
				BillingMode:               billing_setting.BillingModeTieredExpr,
				ModelName:                 "video-expr",
				ExprString:                `tier("base", u("seconds") * 0.005)`,
				GroupRatio:                5.0,
				EstimatedQuotaBeforeGroup: 2500,
				EstimatedQuotaAfterGroup:  12500,
				QuotaPerUnit:              common.QuotaPerUnit,
				TaskUsageBilling:          true,
			},
		}
		require.Nil(t, PreConsumeBilling(c, 12500, taskTiered))
		assert.Equal(t, 2500, taskTiered.FinalPreConsumedQuota)
		assert.Equal(t, 2500, taskTiered.PriceData.Quota)
		assert.InDelta(t, 1.0, taskTiered.TieredBillingSnapshot.GroupRatio, 1e-9)
		assert.Equal(t, 2500, taskTiered.TieredBillingSnapshot.EstimatedQuotaAfterGroup)

		// Total deducted from wallet: 2000 + 1500 + 3000 + 2500 = 9000.
		var afterUser model.User
		require.NoError(t, db.First(&afterUser, user.Id).Error)
		assert.Equal(t, 20000-9000, afterUser.Quota)
	})

	t.Run("midjourney ApplyWalletBaselineGroup and realtime PreWssConsumeQuota use baseline group", func(t *testing.T) {
		user := model.User{Username: "mj-wss-user", Password: "unused", Status: common.UserStatusEnabled, Group: "sub_high", Quota: 10000, AuthVersion: 1, AffCode: "mj-wss-aff"}
		require.NoError(t, db.Create(&user).Error)
		tok := model.Token{UserId: user.Id, Key: "mjwsskey", Name: "mj-wss", Status: common.TokenStatusEnabled, RemainQuota: 10000, ExpiredTime: -1}
		require.NoError(t, db.Create(&tok).Error)
		sub := model.UserSubscription{
			UserId: user.Id, PlanId: plan.Id, Status: "active", StartTime: now - 60, EndTime: now + 3600,
			UpgradeGroup: "sub_high", PrevUserGroup: "default", AmountTotal: 10000, AllowWalletOverflow: true,
		}
		require.NoError(t, db.Create(&sub).Error)

		c := newTestBillingGinContext()
		mjInfo := &relaycommon.RelayInfo{UserId: user.Id, UserGroup: "sub_high", UsingGroup: "sub_high"}
		require.NoError(t, ApplyWalletBaselineGroup(c, mjInfo))
		assert.Equal(t, "default", mjInfo.UserGroup)
		assert.Equal(t, "default", mjInfo.UsingGroup)

		origModelRatio := ratio_setting.GetModelRatioCopy()
		t.Cleanup(func() {
			if b, err := common.Marshal(origModelRatio); err == nil {
				_ = ratio_setting.UpdateModelRatioByJSONString(string(b))
			}
		})
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"gpt-realtime-test":1}`))

		// 1) Wallet-funded Realtime PreWssConsumeQuota uses baseline 1x group.
		wssWalletInfo := &relaycommon.RelayInfo{
			UserId:          user.Id,
			TokenId:         tok.Id,
			TokenKey:        tok.Key,
			UserGroup:       "sub_high",
			UsingGroup:      "sub_high",
			OriginModelName: "gpt-realtime-test",
			BillingSource:   BillingSourceWallet,
		}
		_, err := PreWssConsumeQuota(c, wssWalletInfo, &dto.RealtimeUsage{
			InputTokenDetails: dto.InputTokenDetails{TextTokens: 100},
		})
		require.NoError(t, err)
		// 100 text tokens * modelRatio(1) * baseline(1) = 100 (NOT 500 from sub_high).
		var afterUser model.User
		require.NoError(t, db.First(&afterUser, user.Id).Error)
		assert.Equal(t, 10000-100, afterUser.Quota)
		assert.Equal(t, "default", wssWalletInfo.UserGroup)
		assert.Equal(t, "default", wssWalletInfo.UsingGroup)

		// 2) Subscription-funded Realtime PreWssConsumeQuota keeps 5x subscription group.
		wssSubInfo := &relaycommon.RelayInfo{
			UserId:          user.Id,
			TokenId:         tok.Id,
			TokenKey:        tok.Key,
			UserGroup:       "sub_high",
			UsingGroup:      "sub_high",
			OriginModelName: "gpt-realtime-test",
			BillingSource:   BillingSourceSubscription,
			SubscriptionId:  sub.Id,
		}
		_, err = PreWssConsumeQuota(c, wssSubInfo, &dto.RealtimeUsage{
			InputTokenDetails: dto.InputTokenDetails{TextTokens: 100},
		})
		require.NoError(t, err)
		var afterSub model.UserSubscription
		require.NoError(t, db.First(&afterSub, sub.Id).Error)
		assert.EqualValues(t, 500, afterSub.AmountUsed)
		assert.Equal(t, "sub_high", wssSubInfo.UserGroup)
		assert.Equal(t, "sub_high", wssSubInfo.UsingGroup)
	})

	t.Run("refund after overflow wallet pre-consume restores exact repriced wallet and token quota", func(t *testing.T) {
		user := model.User{Username: "refund-user", Password: "unused", Status: common.UserStatusEnabled, Group: "sub_high", Quota: 2000, AuthVersion: 1, AffCode: "refund-aff"}
		require.NoError(t, db.Create(&user).Error)
		tok := model.Token{UserId: user.Id, Key: "refundtokenkey", Name: "refund-tok", Status: common.TokenStatusEnabled, RemainQuota: 5000, ExpiredTime: -1}
		require.NoError(t, db.Create(&tok).Error)
		require.NoError(t, db.Create(&model.UserSubscription{
			UserId: user.Id, PlanId: plan.Id, Status: "active", StartTime: now - 60, EndTime: now + 3600,
			UpgradeGroup: "sub_high", PrevUserGroup: "default", AmountTotal: 1000, AmountUsed: 950, AllowWalletOverflow: true,
		}).Error)

		c := newTestBillingGinContext()
		info := &relaycommon.RelayInfo{
			RequestId: "req-refund-overflow", UserId: user.Id, TokenId: tok.Id, TokenKey: tok.Key,
			UserGroup: "sub_high", UsingGroup: "sub_high", OriginalUserGroup: "sub_high", OriginalUsingGroup: "sub_high",
			OriginModelName: "per-call-refund",
			UserSetting:     dto.UserSetting{BillingPreference: "subscription_first"},
			PriceData: hosttypes.PriceData{
				UsePrice:          true,
				ModelPrice:        0.002, // 1000 at 1x, 5000 at 5x
				GroupRatioInfo:    hosttypes.GroupRatioInfo{GroupRatio: 5.0, GroupSpecialRatio: -1},
				QuotaToPreConsume: 5000,
			},
		}
		require.Nil(t, PreConsumeBilling(c, 5000, info))
		assert.Equal(t, BillingSourceWallet, info.BillingSource)
		assert.Equal(t, 1000, info.FinalPreConsumedQuota)

		// Synchronously verify pre-consume deduction before Refund.
		var midUser model.User
		var midTok model.Token
		require.NoError(t, db.First(&midUser, user.Id).Error)
		require.NoError(t, db.First(&midTok, tok.Id).Error)
		assert.Equal(t, 1000, midUser.Quota)
		assert.Equal(t, 4000, midTok.RemainQuota)

		info.Billing.Refund(c)
		require.Eventually(t, func() bool {
			var u model.User
			var tk model.Token
			if db.First(&u, user.Id).Error != nil || db.First(&tk, tok.Id).Error != nil {
				return false
			}
			return u.Quota == 2000 && tk.RemainQuota == 5000
		}, 3*time.Second, 20*time.Millisecond)
	})

	t.Run("explicit fixed(0), expiry race cache, negative ratio guard, wallet overflow fallback, and 0x subscription preservation", func(t *testing.T) {
		c := newTestBillingGinContext()

		// 1) Explicit fixed(0) remains free even when upgrade_group is 0x and baseline is 1x.
		user1 := model.User{Username: "fixed0-user", Password: "unused", Status: common.UserStatusEnabled, Group: "sub_free", Quota: 0, AuthVersion: 1, AffCode: "fixed0-aff"}
		require.NoError(t, db.Create(&user1).Error)
		sub1 := model.UserSubscription{
			UserId: user1.Id, PlanId: plan.Id, Status: "active", StartTime: now - 60, EndTime: now + 3600,
			UpgradeGroup: "sub_free", PrevUserGroup: "default", AmountTotal: 1000, AmountUsed: 1000, AllowWalletOverflow: false,
		}
		require.NoError(t, db.Create(&sub1).Error)

		zeroFixed := 0.0
		fixedZeroInfo := &relaycommon.RelayInfo{
			UserId: user1.Id, UserGroup: "sub_free", UsingGroup: "sub_free",
			UserSetting: dto.UserSetting{BillingPreference: "wallet_only"},
			PriceData:   hosttypes.PriceData{FreeModel: true, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 0}},
			TieredBillingSnapshot: &billingexpr.BillingSnapshot{
				BillingMode:          billing_setting.BillingModeTieredExpr,
				EstimatedBillingUnit: billingexpr.BillingUnitRequest,
				EstimatedFixedPrice:  &zeroFixed,
			},
		}
		assert.False(t, ShouldForcePreConsumeForWalletGroup(c, fixedZeroInfo))

		// 2) subscription_first on 0x subscription keeps free subscription path even when quota is full and overflow is disabled.
		freeSubInfo := &relaycommon.RelayInfo{
			RequestId: "req-0x-sub-free", UserId: user1.Id, IsPlayground: true,
			UserGroup: "sub_free", UsingGroup: "sub_free", OriginalUserGroup: "sub_free", OriginalUsingGroup: "sub_free",
			OriginModelName: "paid-per-call",
			UserSetting:     dto.UserSetting{BillingPreference: "subscription_first"},
			PriceData:       hosttypes.PriceData{FreeModel: true, UsePrice: true, ModelPrice: 0.002, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 0, GroupSpecialRatio: -1}},
		}
		assert.True(t, ShouldForcePreConsumeForWalletGroup(c, freeSubInfo))
		require.Nil(t, PreConsumeBilling(c, 0, freeSubInfo))
		assert.Equal(t, BillingSourceSubscription, freeSubInfo.BillingSource)
		assert.Equal(t, 0, freeSubInfo.FinalPreConsumedQuota)

		// 3) Guard caches resolved baseline so expiry between guard and PreConsumeBilling still charges wallet at 1x.
		user2 := model.User{Username: "race-user", Password: "unused", Status: common.UserStatusEnabled, Group: "sub_free", Quota: 5000, AuthVersion: 1, AffCode: "race-aff"}
		require.NoError(t, db.Create(&user2).Error)
		sub2 := model.UserSubscription{
			UserId: user2.Id, PlanId: plan.Id, Status: "active", StartTime: now - 60, EndTime: now + 3600,
			UpgradeGroup: "sub_free", PrevUserGroup: "default", AmountTotal: 1000, AllowWalletOverflow: true,
		}
		require.NoError(t, db.Create(&sub2).Error)
		raceInfo := &relaycommon.RelayInfo{
			RequestId: "req-race-guard", UserId: user2.Id, IsPlayground: true,
			UserGroup: "sub_free", UsingGroup: "sub_free", OriginalUserGroup: "sub_free", OriginalUsingGroup: "sub_free",
			OriginModelName: "paid-per-call",
			UserSetting:     dto.UserSetting{BillingPreference: "wallet_only"},
			PriceData:       hosttypes.PriceData{FreeModel: true, UsePrice: true, ModelPrice: 0.002, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 0, GroupSpecialRatio: -1}},
		}
		assert.True(t, ShouldForcePreConsumeForWalletGroup(c, raceInfo))
		// Simulate expiry sweep completing before PreConsumeBilling runs.
		require.NoError(t, db.Model(&sub2).Update("status", "expired").Error)
		require.Nil(t, PreConsumeBilling(c, 0, raceInfo))
		assert.Equal(t, BillingSourceWallet, raceInfo.BillingSource)
		assert.Equal(t, "default", raceInfo.UsingGroup)
		assert.Equal(t, 1000, raceInfo.FinalPreConsumedQuota)

		// 4) Negative repriced quota (from negative GroupGroupRatio) is rejected before mutating RelayInfo.
		require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(`{"default":{"vip":-1.0}}`))
		user3 := model.User{Username: "neg-ratio-user", Password: "unused", Status: common.UserStatusEnabled, Group: "sub_high", Quota: 5000, AuthVersion: 1, AffCode: "neg-aff"}
		require.NoError(t, db.Create(&user3).Error)
		require.NoError(t, db.Create(&model.UserSubscription{
			UserId: user3.Id, PlanId: plan.Id, Status: "active", StartTime: now - 60, EndTime: now + 3600,
			UpgradeGroup: "sub_high", PrevUserGroup: "default", AmountTotal: 10000,
		}).Error)
		negInfo := &relaycommon.RelayInfo{
			RequestId: "req-neg-ratio", UserId: user3.Id, IsPlayground: true,
			UserGroup: "sub_high", UsingGroup: "vip", OriginalUserGroup: "sub_high", OriginalUsingGroup: "vip",
			ExplicitTokenGroup: "vip", OriginModelName: "paid-per-call",
			UserSetting: dto.UserSetting{BillingPreference: "wallet_only"},
			PriceData:   hosttypes.PriceData{UsePrice: true, ModelPrice: 0.002, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 2.0, GroupSpecialRatio: -1}, QuotaToPreConsume: 2000},
		}
		negErr := PreConsumeBilling(c, 2000, negInfo)
		require.NotNil(t, negErr)
		assert.Equal(t, types.ErrorCodeModelPriceError, negErr.GetErrorCode())
		assert.Equal(t, "sub_high", negInfo.UserGroup)

		// 5) wallet_first falls back to valid subscription when only wallet baseline overflows int32 quota.
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":10,"sub_low":1}`))
		user4 := model.User{Username: "overflow-fallback-user", Password: "unused", Status: common.UserStatusEnabled, Group: "sub_low", Quota: 0, AuthVersion: 1, AffCode: "overflow-aff"}
		require.NoError(t, db.Create(&user4).Error)
		sub4 := model.UserSubscription{
			UserId: user4.Id, PlanId: plan.Id, Status: "active", StartTime: now - 60, EndTime: now + 3600,
			UpgradeGroup: "sub_low", PrevUserGroup: "default", AmountTotal: 600_000_000, AllowWalletOverflow: true,
		}
		require.NoError(t, db.Create(&sub4).Error)
		overflowInfo := &relaycommon.RelayInfo{
			RequestId: "req-wallet-overflow-fallback", UserId: user4.Id, IsPlayground: true,
			UserGroup: "sub_low", UsingGroup: "sub_low", OriginalUserGroup: "sub_low", OriginalUsingGroup: "sub_low",
			OriginModelName: "huge-per-call",
			UserSetting:     dto.UserSetting{BillingPreference: "wallet_first"},
			PriceData:       hosttypes.PriceData{UsePrice: true, ModelPrice: 1000, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1.0, GroupSpecialRatio: -1}, QuotaToPreConsume: 500_000_000},
		}
		require.Nil(t, PreConsumeBilling(c, 500_000_000, overflowInfo))
		assert.Equal(t, BillingSourceSubscription, overflowInfo.BillingSource)
		assert.Equal(t, "sub_low", overflowInfo.UsingGroup)
		assert.Equal(t, 500_000_000, overflowInfo.FinalPreConsumedQuota)
		assert.Nil(t, overflowInfo.QuotaClamp)

		// 6) wallet_first with an expired-awaiting-sweep 0x subscription and empty wallet does not fall back to free subscription.
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"sub_free":0}`))
		user5 := model.User{Username: "expired-0x-wallet-first", Password: "unused", Status: common.UserStatusEnabled, Group: "sub_free", Quota: 0, AuthVersion: 1, AffCode: "exp0x-aff"}
		require.NoError(t, db.Create(&user5).Error)
		require.NoError(t, db.Create(&model.UserSubscription{
			UserId: user5.Id, PlanId: plan.Id, Status: "active", StartTime: now - 3600, EndTime: now - 10,
			UpgradeGroup: "sub_free", PrevUserGroup: "default", AmountTotal: 1000, AllowWalletOverflow: true,
		}).Error)
		expZeroInfo := &relaycommon.RelayInfo{
			RequestId: "req-expired-0x-wallet-first", UserId: user5.Id, IsPlayground: true,
			UserGroup: "sub_free", UsingGroup: "sub_free", OriginalUserGroup: "sub_free", OriginalUsingGroup: "sub_free",
			OriginModelName: "paid-per-call",
			UserSetting:     dto.UserSetting{BillingPreference: "wallet_first"},
			PriceData:       hosttypes.PriceData{FreeModel: true, UsePrice: true, ModelPrice: 0.002, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 0, GroupSpecialRatio: -1}},
		}
		expZeroErr := PreConsumeBilling(c, 0, expZeroInfo)
		require.NotNil(t, expZeroErr)
		assert.Equal(t, types.ErrorCodeInsufficientUserQuota, expZeroErr.GetErrorCode())

		// 7) Paid retry after a free 0x subscription attempt acquires an eligible subscription or falls back to wallet instead of reserving ID 0.
		autoCtx := newTestBillingGinContext()
		autoCtx.Set("auto_group", "auto")
		user6 := model.User{Username: "auto-free-to-paid-sub", Password: "unused", Status: common.UserStatusEnabled, Group: "sub_free", Quota: 5000, AuthVersion: 1, AffCode: "auto-sub-aff"}
		require.NoError(t, db.Create(&user6).Error)
		sub6 := model.UserSubscription{
			UserId: user6.Id, PlanId: plan.Id, Status: "active", StartTime: now - 60, EndTime: now + 3600,
			UpgradeGroup: "sub_free", PrevUserGroup: "default", AmountTotal: 10000, AmountUsed: 0, AllowWalletOverflow: true,
		}
		require.NoError(t, db.Create(&sub6).Error)
		autoRetryInfo := &relaycommon.RelayInfo{
			RequestId: "req-auto-free-to-paid-sub", UserId: user6.Id, IsPlayground: true,
			UserGroup: "sub_free", UsingGroup: "sub_free", OriginalUserGroup: "sub_free", OriginalUsingGroup: "sub_free",
			OriginModelName: "paid-per-call",
			UserSetting:     dto.UserSetting{BillingPreference: "subscription_first"},
			PriceData:       hosttypes.PriceData{FreeModel: true, UsePrice: true, ModelPrice: 0.002, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 0, GroupSpecialRatio: -1}},
		}
		require.Nil(t, PreConsumeBilling(autoCtx, 0, autoRetryInfo))
		assert.Equal(t, 0, autoRetryInfo.SubscriptionId)
		// Retry shifts to paid route default (1x, 1000 quota).
		autoRetryInfo.UsingGroup = "default"
		autoRetryInfo.PriceData = hosttypes.PriceData{FreeModel: false, UsePrice: true, ModelPrice: 0.002, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1.0, GroupSpecialRatio: -1}, QuotaToPreConsume: 1000}
		require.Nil(t, PreConsumeBilling(autoCtx, 1000, autoRetryInfo))
		assert.Equal(t, BillingSourceSubscription, autoRetryInfo.BillingSource)
		assert.Equal(t, sub6.Id, autoRetryInfo.SubscriptionId)
		assert.Equal(t, 1000, autoRetryInfo.FinalPreConsumedQuota)

		// Exhausted subscription falls back to wallet on paid retry after free 0x attempt.
		user7 := model.User{Username: "auto-free-to-paid-wallet", Password: "unused", Status: common.UserStatusEnabled, Group: "sub_free", Quota: 5000, AuthVersion: 1, AffCode: "auto-wal-aff"}
		require.NoError(t, db.Create(&user7).Error)
		require.NoError(t, db.Create(&model.UserSubscription{
			UserId: user7.Id, PlanId: plan.Id, Status: "active", StartTime: now - 60, EndTime: now + 3600,
			UpgradeGroup: "sub_free", PrevUserGroup: "default", AmountTotal: 1000, AmountUsed: 1000, AllowWalletOverflow: true,
		}).Error)
		autoWalletInfo := &relaycommon.RelayInfo{
			RequestId: "req-auto-free-to-paid-wallet", UserId: user7.Id, IsPlayground: true,
			UserGroup: "sub_free", UsingGroup: "sub_free", OriginalUserGroup: "sub_free", OriginalUsingGroup: "sub_free",
			OriginModelName: "paid-per-call",
			UserSetting:     dto.UserSetting{BillingPreference: "subscription_first"},
			PriceData:       hosttypes.PriceData{FreeModel: true, UsePrice: true, ModelPrice: 0.002, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 0, GroupSpecialRatio: -1}},
		}
		require.Nil(t, PreConsumeBilling(autoCtx, 0, autoWalletInfo))
		assert.Equal(t, 0, autoWalletInfo.SubscriptionId)
		autoWalletInfo.UsingGroup = "default"
		autoWalletInfo.PriceData = hosttypes.PriceData{FreeModel: false, UsePrice: true, ModelPrice: 0.002, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1.0, GroupSpecialRatio: -1}, QuotaToPreConsume: 1000}
		require.Nil(t, PreConsumeBilling(autoCtx, 1000, autoWalletInfo))
		assert.Equal(t, BillingSourceWallet, autoWalletInfo.BillingSource)
		assert.Equal(t, 1000, autoWalletInfo.FinalPreConsumedQuota)

		// 8) Explicit fixed(0) stays free on non-zero wallet baseline even with an empty wallet.
		user8 := model.User{Username: "fixed0-empty-wallet", Password: "unused", Status: common.UserStatusEnabled, Group: "sub_free", Quota: 0, AuthVersion: 1, AffCode: "fixed0-empty-aff"}
		require.NoError(t, db.Create(&user8).Error)
		require.NoError(t, db.Create(&model.UserSubscription{
			UserId: user8.Id, PlanId: plan.Id, Status: "active", StartTime: now - 60, EndTime: now + 3600,
			UpgradeGroup: "sub_free", PrevUserGroup: "default", AmountTotal: 1000, AllowWalletOverflow: true,
		}).Error)
		zeroFixedWalletInfo := &relaycommon.RelayInfo{
			RequestId: "req-fixed0-empty-wallet", UserId: user8.Id, IsPlayground: true,
			UserGroup: "sub_free", UsingGroup: "sub_free", OriginalUserGroup: "sub_free", OriginalUsingGroup: "sub_free",
			OriginModelName: "free-fixed-model",
			UserSetting:     dto.UserSetting{BillingPreference: "wallet_only"},
			PriceData:       hosttypes.PriceData{FreeModel: false, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 0, GroupSpecialRatio: -1}},
			TieredBillingSnapshot: &billingexpr.BillingSnapshot{
				BillingMode:          billing_setting.BillingModeTieredExpr,
				EstimatedBillingUnit: billingexpr.BillingUnitRequest,
				EstimatedFixedPrice:  &zeroFixed,
			},
		}
		require.Nil(t, PreConsumeBilling(c, 0, zeroFixedWalletInfo))
		assert.Equal(t, BillingSourceWallet, zeroFixedWalletInfo.BillingSource)
		assert.True(t, zeroFixedWalletInfo.PriceData.FreeModel)
		assert.Equal(t, 0, zeroFixedWalletInfo.FinalPreConsumedQuota)
	})
}
