package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func insertUserForPaymentGuardTest(t *testing.T, id int, quota int) *User {
	t.Helper()
	user := &User{
		Id:       id,
		Username: "payment_guard_user",
		Status:   common.UserStatusEnabled,
		Quota:    quota,
	}
	require.NoError(t, DB.Create(user).Error)
	return user
}

func insertSubscriptionPlanForPaymentGuardTest(t *testing.T, id int) *SubscriptionPlan {
	t.Helper()
	plan := &SubscriptionPlan{
		Id:            id,
		Title:         "Guard Plan",
		PriceAmount:   9.99,
		Currency:      "USD",
		DurationUnit:  SubscriptionDurationMonth,
		DurationValue: 1,
		Enabled:       true,
		TotalAmount:   1000,
	}
	require.NoError(t, DB.Create(plan).Error)
	return plan
}

func insertSubscriptionOrderForPaymentGuardTest(t *testing.T, tradeNo string, userID int, planID int, paymentProvider string) {
	t.Helper()
	order := &SubscriptionOrder{
		UserId:          userID,
		PlanId:          planID,
		Money:           9.99,
		TradeNo:         tradeNo,
		PaymentMethod:   paymentProvider,
		PaymentProvider: paymentProvider,
		Status:          common.TopUpStatusPending,
		CreateTime:      time.Now().Unix(),
	}
	require.NoError(t, order.Insert())
}

func insertTopUpForPaymentGuardTest(t *testing.T, tradeNo string, userID int, paymentProvider string) {
	t.Helper()
	topUp := &TopUp{
		UserId:          userID,
		Amount:          2,
		Money:           9.99,
		TradeNo:         tradeNo,
		PaymentMethod:   paymentProvider,
		PaymentProvider: paymentProvider,
		Status:          common.TopUpStatusPending,
		CreateTime:      time.Now().Unix(),
	}
	require.NoError(t, topUp.Insert())
}

func getTopUpStatusForPaymentGuardTest(t *testing.T, tradeNo string) string {
	t.Helper()
	topUp := GetTopUpByTradeNo(tradeNo)
	require.NotNil(t, topUp)
	return topUp.Status
}

func countUserSubscriptionsForPaymentGuardTest(t *testing.T, userID int) int64 {
	t.Helper()
	var count int64
	require.NoError(t, DB.Model(&UserSubscription{}).Where("user_id = ?", userID).Count(&count).Error)
	return count
}

func getUserQuotaForPaymentGuardTest(t *testing.T, userID int) int {
	t.Helper()
	var user User
	require.NoError(t, DB.Select("quota").Where("id = ?", userID).First(&user).Error)
	return user.Quota
}

func TestUpdatePendingTopUpStatus_RejectsMismatchedPaymentProvider(t *testing.T) {
	testCases := []struct {
		name                    string
		tradeNo                 string
		storedPaymentProvider   string
		expectedPaymentProvider string
		targetStatus            string
	}{
		{
			name:                    "epay expire",
			tradeNo:                 "epay-expire-guard",
			storedPaymentProvider:   PaymentProviderWechatPay,
			expectedPaymentProvider: PaymentProviderEpay,
			targetStatus:            common.TopUpStatusExpired,
		},
		{
			name:                    "wechatpay failed",
			tradeNo:                 "wechatpay-failed-guard",
			storedPaymentProvider:   PaymentProviderEpay,
			expectedPaymentProvider: PaymentProviderWechatPay,
			targetStatus:            common.TopUpStatusFailed,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			truncateTables(t)
			insertUserForPaymentGuardTest(t, 150, 0)
			insertTopUpForPaymentGuardTest(t, tc.tradeNo, 150, tc.storedPaymentProvider)

			err := UpdatePendingTopUpStatus(tc.tradeNo, tc.expectedPaymentProvider, tc.targetStatus)
			require.ErrorIs(t, err, ErrPaymentMethodMismatch)
			assert.Equal(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, tc.tradeNo))
		})
	}
}

func TestCompleteSubscriptionOrder_RejectsMismatchedPaymentProvider(t *testing.T) {
	truncateTables(t)

	insertUserForPaymentGuardTest(t, 202, 0)
	plan := insertSubscriptionPlanForPaymentGuardTest(t, 301)
	insertSubscriptionOrderForPaymentGuardTest(t, "sub-guard-order", 202, plan.Id, PaymentProviderEpay)

	err := CompleteSubscriptionOrder("sub-guard-order", `{"provider":"wechatpay"}`, PaymentProviderWechatPay, "wechatpay")
	require.ErrorIs(t, err, ErrPaymentMethodMismatch)

	order := GetSubscriptionOrderByTradeNo("sub-guard-order")
	require.NotNil(t, order)
	assert.Equal(t, common.TopUpStatusPending, order.Status)
	assert.Zero(t, countUserSubscriptionsForPaymentGuardTest(t, 202))

	topUp := GetTopUpByTradeNo("sub-guard-order")
	assert.Nil(t, topUp)
}

func TestExpireSubscriptionOrder_RejectsMismatchedPaymentProvider(t *testing.T) {
	truncateTables(t)

	insertUserForPaymentGuardTest(t, 303, 0)
	plan := insertSubscriptionPlanForPaymentGuardTest(t, 401)
	insertSubscriptionOrderForPaymentGuardTest(t, "sub-expire-guard", 303, plan.Id, PaymentProviderEpay)

	err := ExpireSubscriptionOrder("sub-expire-guard", PaymentProviderWechatPay)
	require.ErrorIs(t, err, ErrPaymentMethodMismatch)

	order := GetSubscriptionOrderByTradeNo("sub-expire-guard")
	require.NotNil(t, order)
	assert.Equal(t, common.TopUpStatusPending, order.Status)
}

func createEpayTestOrder(t *testing.T, userId int, tradeNo string, provider string, status string) TopUp {
	t.Helper()
	topUp := TopUp{
		UserId:          userId,
		Amount:          2,
		Money:           10.0,
		TradeNo:         tradeNo,
		PaymentMethod:   "alipay",
		PaymentProvider: provider,
		CreateTime:      common.GetTimestamp(),
		Status:          status,
	}
	require.NoError(t, DB.Create(&topUp).Error)
	return topUp
}

func TestRechargeEpayCreditsQuotaExactlyOnce(t *testing.T) {
	truncateTables(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	user := insertUserForPaymentGuardTest(t, 501, 0)
	order := createEpayTestOrder(t, user.Id, "EPAYTESTONCE", PaymentProviderEpay, common.TopUpStatusPending)

	alreadyDone, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.Equal(t, 2*500000, getUserQuotaForPaymentGuardTest(t, user.Id))

	reloaded := GetTopUpByTradeNo(order.TradeNo)
	require.NotNil(t, reloaded)
	assert.Equal(t, common.TopUpStatusSuccess, reloaded.Status)
	assert.NotZero(t, reloaded.CompleteTime)

	alreadyDone, err = RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, alreadyDone)
	assert.Equal(t, 2*500000, getUserQuotaForPaymentGuardTest(t, user.Id))
}

func TestRechargeEpayKeepsRedisAndDatabaseCreditInSync(t *testing.T) {
	truncateTables(t)
	useUserCacheMiniRedis(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 5
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	user := insertUserForPaymentGuardTest(t, 502, 7)
	require.NoError(t, populateUserCache(*user))
	order := createEpayTestOrder(t, user.Id, "EPAYTESTREDISSYNC", PaymentProviderEpay, common.TopUpStatusPending)

	alreadyDone, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.Equal(t, 17, getUserQuotaForPaymentGuardTest(t, user.Id))
	cached, err := cacheGetUserBase(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 17, cached.Quota)

	alreadyDone, err = RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, alreadyDone)
	cached, err = cacheGetUserBase(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 17, cached.Quota)
}

func TestRechargeEpayUpdatesPaymentMethodToActual(t *testing.T) {
	truncateTables(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	user := insertUserForPaymentGuardTest(t, 503, 0)
	order := createEpayTestOrder(t, user.Id, "EPAYTESTMETHOD", PaymentProviderEpay, common.TopUpStatusPending)

	alreadyDone, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)

	reloaded := GetTopUpByTradeNo(order.TradeNo)
	require.NotNil(t, reloaded)
	assert.Equal(t, "alipay", reloaded.PaymentMethod)
	assert.Equal(t, 2*500000, getUserQuotaForPaymentGuardTest(t, user.Id))
}

func TestRechargeEpayCreditsQuotaWithGroupRatio(t *testing.T) {
	truncateTables(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	oldTopupGroupRatio := common.TopupGroupRatio2JSONString()
	common.QuotaPerUnit = 500000
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"vip":2}`))
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		require.NoError(t, common.UpdateTopupGroupRatioByJSONString(oldTopupGroupRatio))
	})

	user := insertUserForPaymentGuardTest(t, 506, 0)
	require.NoError(t, DB.Model(user).Update(commonGroupCol, "vip").Error)
	order := createEpayTestOrder(t, user.Id, "EPAYTESTRATIO", PaymentProviderEpay, common.TopUpStatusPending)

	alreadyDone, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.Equal(t, 2*500000*2, getUserQuotaForPaymentGuardTest(t, user.Id))

	// The credited quota is persisted on the order for display in the
	// billing history. This order has no stored quote (a legacy order), so
	// settlement falls back to the group ratio in effect now.
	reloaded := GetTopUpByTradeNo(order.TradeNo)
	require.NotNil(t, reloaded)
	assert.Equal(t, int64(2*500000*2), reloaded.CreditedQuota)
}

func TestRechargeEpayCreditsStoredQuoteIgnoringCurrentRatio(t *testing.T) {
	truncateTables(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	oldTopupGroupRatio := common.TopupGroupRatio2JSONString()
	common.QuotaPerUnit = 500000
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"vip":2}`))
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		require.NoError(t, common.UpdateTopupGroupRatioByJSONString(oldTopupGroupRatio))
	})

	user := insertUserForPaymentGuardTest(t, 507, 0)
	require.NoError(t, DB.Model(user).Update(commonGroupCol, "vip").Error)
	// The order stores the quota promised at checkout while the ratio was 2.
	order := createEpayTestOrder(t, user.Id, "EPAYTESTSTOREDQUOTE", PaymentProviderEpay, common.TopUpStatusPending)
	order.CreditedQuota = 2 * 500000 * 2
	require.NoError(t, DB.Save(&order).Error)

	// The multiplier changes before payment settles: the credit must follow
	// the stored quote, not the current ratio (which would credit 3,000,000).
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"vip":3}`))

	alreadyDone, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.Equal(t, 2*500000*2, getUserQuotaForPaymentGuardTest(t, user.Id))

	reloaded := GetTopUpByTradeNo(order.TradeNo)
	require.NotNil(t, reloaded)
	assert.Equal(t, int64(2*500000*2), reloaded.CreditedQuota)
}

func TestRechargeEpayRejectsForeignAndNonPendingOrders(t *testing.T) {
	truncateTables(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	user := insertUserForPaymentGuardTest(t, 504, 7)

	t.Run("order from another payment provider", func(t *testing.T) {
		order := createEpayTestOrder(t, user.Id, "EPAYTESTFOREIGN", PaymentProviderWechatPay, common.TopUpStatusPending)
		_, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
		assert.ErrorIs(t, err, ErrPaymentMethodMismatch)
		assert.Equal(t, 7, getUserQuotaForPaymentGuardTest(t, user.Id))
	})

	t.Run("order that is not pending", func(t *testing.T) {
		order := createEpayTestOrder(t, user.Id, "EPAYTESTEXPIRED", PaymentProviderEpay, common.TopUpStatusExpired)
		_, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
		assert.ErrorIs(t, err, ErrTopUpStatusInvalid)
		assert.Equal(t, 7, getUserQuotaForPaymentGuardTest(t, user.Id))
	})

	t.Run("missing order", func(t *testing.T) {
		_, err := RechargeEpay("EPAYTESTMISSING", "alipay", "127.0.0.1")
		assert.ErrorIs(t, err, ErrTopUpNotFound)
	})
}

func TestRechargeEpayRejectsQuotaOverflowBeforeCompletingOrder(t *testing.T) {
	truncateTables(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = float64(common.MaxWalletQuota + 1)
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	user := insertUserForPaymentGuardTest(t, 505, 3)
	order := createEpayTestOrder(t, user.Id, "EPAYTESTOVERFLOW", PaymentProviderEpay, common.TopUpStatusPending)

	_, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.Error(t, err)
	assert.Equal(t, 3, getUserQuotaForPaymentGuardTest(t, user.Id))
	assert.Equal(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, order.TradeNo))
}

func TestRechargeEpayEnforcesFinalWalletQuotaLimit(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	testCases := []struct {
		name         string
		currentQuota int
		wantErr      bool
		wantQuota    int
		wantStatus   string
	}{
		{
			name:         "allows exact highest representable wallet balance",
			currentQuota: common.MaxWalletQuota - 1_000_000,
			wantQuota:    common.MaxWalletQuota,
			wantStatus:   common.TopUpStatusSuccess,
		},
		{
			name:         "rejects balance above wallet quota domain",
			currentQuota: common.MaxWalletQuota - 999_999,
			wantErr:      true,
			wantQuota:    common.MaxWalletQuota - 999_999,
			wantStatus:   common.TopUpStatusPending,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			truncateTables(t)
			user := insertUserForPaymentGuardTest(t, 506, tc.currentQuota)
			order := createEpayTestOrder(t, user.Id, "EPAYTESTWALLETLIMIT", PaymentProviderEpay, common.TopUpStatusPending)

			_, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
			if tc.wantErr {
				require.ErrorIs(t, err, ErrTopUpQuotaLimitExceeded)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.wantQuota, getUserQuotaForPaymentGuardTest(t, user.Id))
			assert.Equal(t, tc.wantStatus, getTopUpStatusForPaymentGuardTest(t, order.TradeNo))
		})
	}
}

func TestWechatPayQuotaForAmount(t *testing.T) {
	oldRatio := setting.WechatPayQuotaPerYuan
	t.Cleanup(func() { setting.WechatPayQuotaPerYuan = oldRatio })

	testCases := []struct {
		name       string
		amount     int64
		ratio      int
		groupRatio float64
		wantQuota  int
		wantErr    bool
	}{
		{
			name:       "ten yuan at one point per yuan",
			amount:     1000,
			ratio:      1,
			groupRatio: 1,
			wantQuota:  10,
		},
		{
			name:       "ten yuan at five points per yuan",
			amount:     1000,
			ratio:      5,
			groupRatio: 1,
			wantQuota:  50,
		},
		{
			name:       "ten yuan doubled by the group ratio",
			amount:     1000,
			ratio:      1,
			groupRatio: 2,
			wantQuota:  20,
		},
		{
			name:       "group ratio and per-yuan ratio combine",
			amount:     1000,
			ratio:      5,
			groupRatio: 2,
			wantQuota:  100,
		},
		{
			name:       "zero amount rejected",
			amount:     0,
			ratio:      1,
			groupRatio: 1,
			wantErr:    true,
		},
		{
			name:       "negative amount rejected",
			amount:     -100,
			ratio:      1,
			groupRatio: 1,
			wantErr:    true,
		},
		{
			name:       "fractional yuan rejected",
			amount:     1001,
			ratio:      1,
			groupRatio: 1,
			wantErr:    true,
		},
		{
			name:       "invalid ratio rejected",
			amount:     1000,
			ratio:      0,
			groupRatio: 1,
			wantErr:    true,
		},
		{
			name:       "zero group ratio rejected",
			amount:     1000,
			ratio:      1,
			groupRatio: 0,
			wantErr:    true,
		},
		{
			name:       "quota above wallet domain rejected",
			amount:     (int64(common.MaxWalletQuota) + 100) * 100,
			ratio:      1,
			groupRatio: 1,
			wantErr:    true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			setting.WechatPayQuotaPerYuan = tc.ratio
			quota, err := wechatPayQuotaForAmount(tc.amount, tc.groupRatio)
			if tc.wantErr {
				require.ErrorIs(t, err, ErrInvalidTopUpQuota)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantQuota, quota)
		})
	}
}

func createWechatPayTestOrder(t *testing.T, userID int, tradeNo string, amountCents int64) *TopUp {
	t.Helper()
	topUp := &TopUp{
		UserId:          userID,
		Amount:          amountCents,
		Money:           float64(amountCents) / 100,
		TradeNo:         tradeNo,
		PaymentMethod:   PaymentMethodWechatPay,
		PaymentProvider: PaymentProviderWechatPay,
		CreateTime:      common.GetTimestamp(),
		Status:          common.TopUpStatusPending,
	}
	require.NoError(t, DB.Create(&topUp).Error)
	return topUp
}

func TestRechargeWechatPayCreditsQuotaExactlyOnce(t *testing.T) {
	truncateTables(t)

	oldRatio := setting.WechatPayQuotaPerYuan
	setting.WechatPayQuotaPerYuan = 1
	t.Cleanup(func() { setting.WechatPayQuotaPerYuan = oldRatio })

	user := insertUserForPaymentGuardTest(t, 600, 0)
	order := createWechatPayTestOrder(t, user.Id, "WPTESTONCE", 1000)

	alreadyDone, err := RechargeWechatPay(order.TradeNo, "wx_txn_1", 1000, "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.Equal(t, 10, getUserQuotaForPaymentGuardTest(t, user.Id))

	reloaded := GetTopUpByTradeNo(order.TradeNo)
	require.NotNil(t, reloaded)
	assert.Equal(t, common.TopUpStatusSuccess, reloaded.Status)
	assert.NotZero(t, reloaded.CompleteTime)
	// The WeChat Pay transaction id is persisted for reconciliation and to
	// prevent a duplicate settle from overriding it.
	assert.Equal(t, "wx_txn_1", reloaded.TransactionId)

	// A duplicate callback answers idempotently without a second credit.
	alreadyDone, err = RechargeWechatPay(order.TradeNo, "wx_txn_1", 1000, "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, alreadyDone)
	assert.Equal(t, 10, getUserQuotaForPaymentGuardTest(t, user.Id))
}

func TestRechargeWechatPayCreditsQuotaWithGroupRatio(t *testing.T) {
	truncateTables(t)

	oldRatio := setting.WechatPayQuotaPerYuan
	oldTopupGroupRatio := common.TopupGroupRatio2JSONString()
	setting.WechatPayQuotaPerYuan = 1
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"vip":2}`))
	t.Cleanup(func() {
		setting.WechatPayQuotaPerYuan = oldRatio
		require.NoError(t, common.UpdateTopupGroupRatioByJSONString(oldTopupGroupRatio))
	})

	user := insertUserForPaymentGuardTest(t, 604, 0)
	require.NoError(t, DB.Model(user).Update(commonGroupCol, "vip").Error)
	order := createWechatPayTestOrder(t, user.Id, "WPTESTRATIO", 1000)

	alreadyDone, err := RechargeWechatPay(order.TradeNo, "wx_txn_ratio", 1000, "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.Equal(t, 20, getUserQuotaForPaymentGuardTest(t, user.Id))

	// The credited quota is persisted on the order for display in the
	// billing history. This order has no stored quote (a legacy order), so
	// settlement falls back to the group ratio in effect now.
	reloaded := GetTopUpByTradeNo(order.TradeNo)
	require.NotNil(t, reloaded)
	assert.Equal(t, int64(20), reloaded.CreditedQuota)
}

func TestRechargeWechatPayCreditsStoredQuoteIgnoringCurrentRatio(t *testing.T) {
	truncateTables(t)

	oldRatio := setting.WechatPayQuotaPerYuan
	oldTopupGroupRatio := common.TopupGroupRatio2JSONString()
	setting.WechatPayQuotaPerYuan = 1
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"vip":2}`))
	t.Cleanup(func() {
		setting.WechatPayQuotaPerYuan = oldRatio
		require.NoError(t, common.UpdateTopupGroupRatioByJSONString(oldTopupGroupRatio))
	})

	user := insertUserForPaymentGuardTest(t, 605, 0)
	require.NoError(t, DB.Model(user).Update(commonGroupCol, "vip").Error)
	// The order stores the quota promised at checkout while the ratio was 2:
	// 10 CNY × 1 quota per yuan × 2.
	order := createWechatPayTestOrder(t, user.Id, "WPTESTSTOREDQUOTE", 1000)
	order.CreditedQuota = 20
	require.NoError(t, DB.Save(&order).Error)

	// The multiplier changes before payment settles: the credit must follow
	// the stored quote, not the current ratio (which would credit 30).
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"vip":3}`))

	alreadyDone, err := RechargeWechatPay(order.TradeNo, "wx_txn_stored", 1000, "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.Equal(t, 20, getUserQuotaForPaymentGuardTest(t, user.Id))

	reloaded := GetTopUpByTradeNo(order.TradeNo)
	require.NotNil(t, reloaded)
	assert.Equal(t, int64(20), reloaded.CreditedQuota)
}

func TestRechargeWechatPayRejectsInvalidOrders(t *testing.T) {
	oldRatio := setting.WechatPayQuotaPerYuan
	setting.WechatPayQuotaPerYuan = 1
	t.Cleanup(func() { setting.WechatPayQuotaPerYuan = oldRatio })

	t.Run("paid amount does not match stored order", func(t *testing.T) {
		truncateTables(t)
		user := insertUserForPaymentGuardTest(t, 601, 7)
		order := createWechatPayTestOrder(t, user.Id, "WPTESTAMOUNT", 1000)
		_, err := RechargeWechatPay(order.TradeNo, "wx_txn_2", 900, "127.0.0.1")
		assert.ErrorIs(t, err, ErrTopUpAmountMismatch)
		assert.Equal(t, 7, getUserQuotaForPaymentGuardTest(t, user.Id))
		assert.Equal(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, order.TradeNo))
		// A mismatched payment must not leave a transaction id behind.
		assert.Empty(t, GetTopUpByTradeNo(order.TradeNo).TransactionId)
	})

	t.Run("order from another payment provider", func(t *testing.T) {
		truncateTables(t)
		user := insertUserForPaymentGuardTest(t, 602, 7)
		insertTopUpForPaymentGuardTest(t, "WPTESTFOREIGN", user.Id, PaymentProviderEpay)
		_, err := RechargeWechatPay("WPTESTFOREIGN", "wx_txn_3", 200, "127.0.0.1")
		assert.ErrorIs(t, err, ErrPaymentMethodMismatch)
		assert.Equal(t, 7, getUserQuotaForPaymentGuardTest(t, user.Id))
	})

	t.Run("order that is not pending", func(t *testing.T) {
		truncateTables(t)
		user := insertUserForPaymentGuardTest(t, 603, 7)
		topUp := createWechatPayTestOrder(t, user.Id, "WPTESTEXPIRED", 1000)
		topUp.Status = common.TopUpStatusExpired
		require.NoError(t, DB.Save(topUp).Error)
		_, err := RechargeWechatPay(topUp.TradeNo, "wx_txn_4", 1000, "127.0.0.1")
		assert.ErrorIs(t, err, ErrTopUpStatusInvalid)
		assert.Equal(t, 7, getUserQuotaForPaymentGuardTest(t, user.Id))
	})

	t.Run("missing order", func(t *testing.T) {
		truncateTables(t)
		_, err := RechargeWechatPay("WPTESTMISSING", "wx_txn_5", 1000, "127.0.0.1")
		assert.ErrorIs(t, err, ErrTopUpNotFound)
	})

	t.Run("quota above wallet domain keeps the order pending", func(t *testing.T) {
		truncateTables(t)
		user := insertUserForPaymentGuardTest(t, 604, 3)
		order := createWechatPayTestOrder(t, user.Id, "WPTESTOVERFLOW", (int64(common.MaxWalletQuota)+100)*100)
		_, err := RechargeWechatPay(order.TradeNo, "wx_txn_6", order.Amount, "127.0.0.1")
		assert.ErrorIs(t, err, ErrInvalidTopUpQuota)
		assert.Equal(t, 3, getUserQuotaForPaymentGuardTest(t, user.Id))
		assert.Equal(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, order.TradeNo))
	})
}
