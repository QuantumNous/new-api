package controller

import (
	"context"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestFormatWaffoPancakeAmount_UsesDisplayPriceString(t *testing.T) {
	testCases := []struct {
		name     string
		amount   float64
		expected string
	}{
		{name: "whole amount", amount: 29, expected: "29.00"},
		{name: "decimal amount", amount: 29.9, expected: "29.90"},
		{name: "round half up to cents", amount: 29.999, expected: "30.00"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			amount, _ := formatWaffoPancakeAmount(tc.amount)
			require.Equal(t, tc.expected, amount)
		})
	}
}

func TestGetWaffoPancakePayMoney(t *testing.T) {
	originalUnitPrice := setting.WaffoPancakeUnitPrice
	originalQuotaDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	originalDiscounts := make(map[int]float64, len(operation_setting.GetPaymentSetting().AmountDiscount))
	maps.Copy(originalDiscounts, operation_setting.GetPaymentSetting().AmountDiscount)
	originalTopupGroupRatio := common.TopupGroupRatio2JSONString()

	t.Cleanup(func() {
		setting.WaffoPancakeUnitPrice = originalUnitPrice
		operation_setting.GetGeneralSetting().QuotaDisplayType = originalQuotaDisplayType
		operation_setting.GetPaymentSetting().AmountDiscount = originalDiscounts
		require.NoError(t, common.UpdateTopupGroupRatioByJSONString(originalTopupGroupRatio))
	})

	setting.WaffoPancakeUnitPrice = 2.5
	operation_setting.GetPaymentSetting().AmountDiscount = map[int]float64{
		10:                           0.8,
		int(common.QuotaPerUnit * 3): 0.5,
		20:                           0,
	}
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"default":1,"vip":1.2}`))

	testCases := []struct {
		name             string
		amount           int64
		group            string
		quotaDisplayType string
		expected         float64
	}{
		{
			name:             "currency display applies unit price group ratio and discount",
			amount:           10,
			group:            "vip",
			quotaDisplayType: operation_setting.QuotaDisplayTypeUSD,
			expected:         24,
		},
		{
			name:             "tokens display converts quota to display units before pricing",
			amount:           int64(common.QuotaPerUnit * 3),
			group:            "vip",
			quotaDisplayType: operation_setting.QuotaDisplayTypeTokens,
			expected:         4.5,
		},
		{
			name:             "non-positive discount falls back to no discount",
			amount:           20,
			group:            "default",
			quotaDisplayType: operation_setting.QuotaDisplayTypeUSD,
			expected:         50,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			operation_setting.GetGeneralSetting().QuotaDisplayType = tc.quotaDisplayType
			quantity, err := parseTopUpQuantity(tc.amount)
			require.NoError(t, err)
			actual := quantity.payMoney(setting.WaffoPancakeUnitPrice, tc.group)
			require.InDelta(t, tc.expected, actual, 0.000001)
		})
	}
}

func TestPancakeOrderLookupRetry(t *testing.T) {
	oldDB, oldLog, oldRedis := model.DB, model.LOG_DB, common.RedisEnabled
	oldMain, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	t.Cleanup(func() {
		model.DB, model.LOG_DB, common.RedisEnabled = oldDB, oldLog, oldRedis
		common.SetDatabaseTypes(oldMain, oldLogType)
		_ = model.PurgeSubscriptionPlanCache()
	})
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.TopUp{}, &model.Log{}, &model.SubscriptionPlan{}, &model.SubscriptionOrder{}, &model.UserSubscription{}))
	user := model.User{Username: "pancake-retry", Quota: 7}
	require.NoError(t, db.Create(&user).Error)
	plan := model.SubscriptionPlan{Title: "Pancake", PriceAmount: 2, Enabled: true, DurationUnit: "day", DurationValue: 1, TotalAmount: 5000}
	require.NoError(t, db.Create(&plan).Error)
	_ = model.PurgeSubscriptionPlanCache()
	const topup = "WAFFO_PANCAKE-retry"
	const subscription = "WAFFO_PANCAKE_SUB-retry"
	walletOrder := model.TopUp{
		UserId: user.Id, TradeNo: topup, Money: 2, CreditQuota: common.GetPointer(10000),
		PaymentProvider: model.PaymentProviderWaffoPancake, PaymentMethod: model.PaymentMethodWaffoPancake, Status: common.TopUpStatusPending,
	}
	planOrder := model.SubscriptionOrder{
		UserId: user.Id, PlanId: plan.Id, TradeNo: subscription, Money: 2,
		PaymentProvider: model.PaymentProviderWaffoPancake, PaymentMethod: model.PaymentMethodWaffoPancake, Status: common.TopUpStatusPending,
	}
	require.NoError(t, walletOrder.Insert())
	require.NoError(t, planOrder.Insert())

	buyer := service.WaffoPancakeBuyerIdentityFromUserID(user.Id)
	deliver := func(tradeNo, identity string) int {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
		event := &service.WaffoPancakeWebhookEvent{
			EventType: "order.completed",
			Data:      service.WaffoPancakeWebhookData{OrderMerchantExternalID: tradeNo, MerchantProvidedBuyerIdentity: identity},
		}
		handleWaffoPancakeOrderCompleted(c, event, []byte("{}"))
		return w.Code
	}
	for _, order := range []struct {
		tradeNo string
		table   any
	}{{topup, &model.TopUp{}}, {subscription, &model.SubscriptionOrder{}}} {
		assert.Equal(t, http.StatusOK, deliver(order.tradeNo+"-missing", buyer))
		assert.Equal(t, http.StatusOK, deliver(order.tradeNo, "wrong-buyer"))
		const hook = "pancake:lookup_timeout"
		require.NoError(t, db.Callback().Query().Before("gorm:query").Register(hook, func(tx *gorm.DB) { tx.AddError(context.DeadlineExceeded) }))
		status := deliver(order.tradeNo, buyer)
		require.NoError(t, db.Callback().Query().Remove(hook))
		assert.Equal(t, http.StatusServiceUnavailable, status, order.tradeNo)
		var state string
		require.NoError(t, db.Model(order.table).Where("trade_no = ?", order.tradeNo).Select("status").Scan(&state).Error)
		require.Equal(t, common.TopUpStatusPending, state)
		for range 2 {
			require.Equal(t, http.StatusOK, deliver(order.tradeNo, buyer))
		}
	}
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 10007, user.Quota)
	var count int64
	require.NoError(t, db.Model(&model.UserSubscription{}).Where("user_id = ? AND plan_id = ?", user.Id, plan.Id).Count(&count).Error)
	assert.Equal(t, int64(1), count)
}
