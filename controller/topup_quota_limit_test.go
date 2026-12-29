package controller

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v81"
	"gorm.io/gorm"
)

func TestTopUpQuotaValidation(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	oldDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	common.QuotaPerUnit = 500000
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
	})

	testCases := []struct {
		name        string
		displayType string
		amount      int64
		wantQuota   int
		wantErr     bool
	}{
		{
			name:        "currency amount below limit",
			displayType: operation_setting.QuotaDisplayTypeUSD,
			amount:      4294,
			wantQuota:   2_147_000_000,
		},
		{
			name:        "currency amount above limit",
			displayType: operation_setting.QuotaDisplayTypeUSD,
			amount:      4295,
			wantQuota:   2_147_500_000,
		},
		{
			name:        "token amount preserves fractional price units",
			displayType: operation_setting.QuotaDisplayTypeTokens,
			amount:      2_147_500_001,
			wantQuota:   2_147_500_001,
		},
		{
			name:        "token amount above legacy int32 range",
			displayType: operation_setting.QuotaDisplayTypeTokens,
			amount:      4_294_500_000,
			wantQuota:   4_294_500_000,
		},
		{name: "wallet limit in tokens", displayType: operation_setting.QuotaDisplayTypeTokens, amount: common.MaxWalletQuota, wantQuota: common.MaxWalletQuota},
		{name: "one token over the wallet limit", displayType: operation_setting.QuotaDisplayTypeTokens, amount: common.MaxWalletQuota + 1, wantErr: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			operation_setting.GetGeneralSetting().QuotaDisplayType = tc.displayType
			quantity, err := parseTopUpQuantity(tc.amount)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantQuota, quantity.quota)
		})
	}
}

func TestValidateTopUpQuotaReturnsMaximumAmount(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	oldDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	common.QuotaPerUnit = 500000
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
	})

	maxAmount := decimal.NewFromInt(common.MaxWalletQuota).
		Div(decimal.NewFromFloat(common.QuotaPerUnit)).
		Floor().IntPart()

	_, err := parseTopUpQuantity(maxAmount)
	require.NoError(t, err)
	_, err = parseTopUpQuantity(maxAmount + 1)
	require.EqualError(t, err, fmt.Sprintf("Top-up amount cannot exceed %d", maxAmount))
}

func TestRequestAmountRejectsTopUpThatCannotBeSettled(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	oldDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	common.QuotaPerUnit = 500000
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
	})

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	maxAmount := decimal.NewFromInt(common.MaxWalletQuota).
		Div(decimal.NewFromFloat(common.QuotaPerUnit)).
		Floor().IntPart()
	ctx.Request = httptest.NewRequest(
		http.MethodPost,
		"/api/user/amount",
		strings.NewReader(fmt.Sprintf(`{"amount":%d}`, maxAmount+1)),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")

	RequestAmount(ctx)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.JSONEq(t, fmt.Sprintf(`{"message":"error","data":"Top-up amount cannot exceed %d","message_key":"Top-up amount cannot exceed {{max}}","message_params":{"max":%d}}`, maxAmount, maxAmount), recorder.Body.String())
}

func TestStripeMinimumInTokenMode(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	oldQuota, oldDisplay := common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType
	oldMethods, oldMin := operation_setting.PayMethods, setting.StripeMinTopUp
	oldKey, oldSecret, oldPrice := setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId
	t.Cleanup(func() {
		common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = oldQuota, oldDisplay
		operation_setting.PayMethods, setting.StripeMinTopUp = oldMethods, oldMin
		setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId = oldKey, oldSecret, oldPrice
	})
	common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = 500000, operation_setting.QuotaDisplayTypeTokens
	setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId = "sk_test_fixture", "whsec_fixture", "price_local"
	setting.StripeMinTopUp = 2
	for _, tc := range []struct{ configured, want string }{
		{"", "1000000"}, {"1", "1000000"}, {"2000000", "2000000"},
	} {
		operation_setting.PayMethods = nil
		if tc.configured != "" {
			operation_setting.PayMethods = []map[string]string{{"type": "stripe", "min_topup": tc.configured}}
		}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		GetTopUpInfo(c)
		var response struct {
			Data struct {
				StripeMin int64               `json:"stripe_min_topup"`
				Methods   []map[string]string `json:"pay_methods"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &response))
		assert.Equal(t, int64(1000000), response.Data.StripeMin)
		require.NotEmpty(t, response.Data.Methods)
		assert.Equal(t, tc.want, response.Data.Methods[0]["min_topup"])
		if tc.configured != "" {
			assert.Equal(t, tc.configured, operation_setting.PayMethods[0]["min_topup"])
		}
	}
}

func TestWaffoTopUpQuotes(t *testing.T) {
	oldDB, oldLog, oldRedis := model.DB, model.LOG_DB, common.RedisEnabled
	oldType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	oldQuota, oldDisplay := common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType
	oldPancakePrice, oldPancakeMin := setting.WaffoPancakeUnitPrice, setting.WaffoPancakeMinTopUp
	oldUnit, oldMin, oldCurrency := setting.WaffoUnitPrice, setting.WaffoMinTopUp, setting.WaffoCurrency
	oldDiscounts, oldRatio := operation_setting.GetPaymentSetting().AmountDiscount, common.TopupGroupRatio2JSONString()
	t.Cleanup(func() {
		model.DB, model.LOG_DB, common.RedisEnabled = oldDB, oldLog, oldRedis
		common.SetDatabaseTypes(oldType, oldLogType)
		common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = oldQuota, oldDisplay
		setting.WaffoUnitPrice, setting.WaffoMinTopUp, setting.WaffoCurrency = oldUnit, oldMin, oldCurrency
		setting.WaffoPancakeUnitPrice, setting.WaffoPancakeMinTopUp = oldPancakePrice, oldPancakeMin
		operation_setting.GetPaymentSetting().AmountDiscount = oldDiscounts
		require.NoError(t, common.UpdateTopupGroupRatioByJSONString(oldRatio))
	})
	common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = 500000, operation_setting.QuotaDisplayTypeTokens
	setting.WaffoUnitPrice, setting.WaffoMinTopUp = 1, 200000
	setting.WaffoPancakeUnitPrice, setting.WaffoPancakeMinTopUp = 1, 500000
	operation_setting.GetPaymentSetting().AmountDiscount = nil
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"default":1}`))
	db := setupModelListControllerTestDB(t)
	user := model.User{Username: "waffo-currency", Group: "default"}
	require.NoError(t, db.Create(&user).Error)
	request := func(handler gin.HandlerFunc, amount int) string {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Set("id", user.Id)
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(fmt.Sprintf(`{"amount":%d}`, amount)))
		handler(c)
		return rec.Body.String()
	}
	info := request(GetTopUpInfo, 0)
	assert.Contains(t, info, `"waffo_min_topup":200000`)
	assert.Contains(t, info, `"waffo_pancake_min_topup":500000`)
	assert.Contains(t, request(RequestWaffoPancakeAmount, 499999), "cannot be less than 500000")
	assert.Contains(t, request(RequestWaffoPancakeAmount, 500000), `"data":"1.00"`)
	// 1.005 must use the same cent rounding as the checkout request.
	assert.Contains(t, request(RequestWaffoPancakeAmount, 502500), `"data":"1.01"`)
	// Stop before the SDK call and inspect the order retained for reconciliation.
	confirmPaymentComplianceForTest(t)
	merchant, key := setting.WaffoPancakeMerchantID, setting.WaffoPancakePrivateKey
	product, store := setting.WaffoPancakeProductID, setting.WaffoPancakeStoreID
	t.Cleanup(func() {
		setting.WaffoPancakeMerchantID, setting.WaffoPancakePrivateKey = merchant, key
		setting.WaffoPancakeProductID, setting.WaffoPancakeStoreID = product, store
	})
	setting.WaffoPancakeMerchantID, setting.WaffoPancakePrivateKey = "local", "unused"
	setting.WaffoPancakeProductID, setting.WaffoPancakeStoreID = "test", ""
	require.NoError(t, db.AutoMigrate(&model.TopUp{}))
	request(RequestWaffoPancakePay, 502500)
	var order model.TopUp
	require.NoError(t, db.Where("user_id = ?", user.Id).First(&order).Error)
	assert.Equal(t, 1.01, order.Money)
	require.NotNil(t, order.CreditQuota)
	assert.Equal(t, 502500, *order.CreditQuota)

	setting.WaffoCurrency = "USD"
	assert.Contains(t, request(RequestWaffoAmount, 199999), "cannot be less than 200000")
	assert.Contains(t, request(RequestWaffoAmount, 750000), `"data":"1.50"`)
	setting.WaffoCurrency = "JPY"
	assert.Contains(t, request(RequestWaffoAmount, 750000), `"data":"2"`)
	assert.Contains(t, request(RequestWaffoAmount, 200000), "Payment amount is too low")
}

func TestRequestAmountRejectsTopUpThatWouldOverflowWallet(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	oldDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	oldDB := model.DB
	common.QuotaPerUnit = 500000
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}))
	model.DB = db
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
		model.DB = oldDB
		sqlDB, dbErr := db.DB()
		if dbErr == nil {
			require.NoError(t, sqlDB.Close())
		}
	})

	require.NoError(t, model.DB.Create(&model.User{
		Id:       42,
		Username: "topup_capacity_user",
		Quota:    common.MaxWalletQuota - 100_000,
		Status:   common.UserStatusEnabled,
	}).Error)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", 42)
	ctx.Request = httptest.NewRequest(
		http.MethodPost,
		"/api/user/amount",
		strings.NewReader(`{"amount":1}`),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")

	RequestAmount(ctx)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.JSONEq(t, `{"message":"error","data":"Top-up quota limit exceeded","message_key":"Top-up quota limit exceeded"}`, recorder.Body.String())
}

func TestValidateCreditedQuotaRejectsOverflow(t *testing.T) {
	_, err := validateCreditedQuota(decimal.NewFromInt(int64(common.MaxWalletQuota / 2)))
	require.NoError(t, err)
	_, err = validateCreditedQuota(decimal.Zero)
	require.EqualError(t, err, "Top-up quota must be greater than 0")
	_, err = validateCreditedQuota(decimal.NewFromInt(common.MaxWalletQuota + 1))
	require.EqualError(
		t,
		err,
		"Top-up quota exceeds the range the system can represent",
	)
}

func TestStripeCreditedQuotaIncludesGroupRatio(t *testing.T) {
	oldQuota, oldDisplay := common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType
	oldRatio := common.TopupGroupRatio2JSONString()
	oldPrice, oldMin := setting.StripeUnitPrice, setting.StripeMinTopUp
	oldDiscounts := operation_setting.GetPaymentSetting().AmountDiscount
	t.Cleanup(func() {
		common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = oldQuota, oldDisplay
		setting.StripeUnitPrice, setting.StripeMinTopUp = oldPrice, oldMin
		operation_setting.GetPaymentSetting().AmountDiscount = oldDiscounts
		require.NoError(t, common.UpdateTopupGroupRatioByJSONString(oldRatio))
	})
	common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = 500000, operation_setting.QuotaDisplayTypeUSD
	setting.StripeUnitPrice, setting.StripeMinTopUp = 1, 1
	operation_setting.GetPaymentSetting().AmountDiscount = nil
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"vip":2,"free":0,"bonus":4}`))
	for _, amount := range []int64{2147, 2148} {
		q, err := quoteStripeTopUp(amount, "vip")
		require.NoError(t, err)
		assert.Equal(t, int(amount)*1000000, q.creditQuota)
	}
	q, err := quoteStripeTopUp(1, "free")
	require.NoError(t, err)
	assert.Equal(t, 500000, q.creditQuota)
	common.QuotaPerUnit = 1.5
	q, err = quoteStripeTopUp(1, "vip")
	require.NoError(t, err)
	assert.Equal(t, 3, q.creditQuota)
	common.QuotaPerUnit = 0.25
	q, err = quoteStripeTopUp(1, "bonus")
	require.NoError(t, err)
	assert.Equal(t, 1, q.creditQuota)
	_, err = quoteStripeTopUp(1, "free")
	require.Error(t, err)
	common.QuotaPerUnit = common.MaxWalletQuota
	_, err = quoteStripeTopUp(1, "vip")
	require.Error(t, err)
}

func TestTokenTopUpSettlement(t *testing.T) {
	oldDB, oldLog, oldRedis := model.DB, model.LOG_DB, common.RedisEnabled
	oldType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	oldQuota, oldDisplay := common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType
	oldPrice, oldMin := operation_setting.Price, operation_setting.MinTopUp
	oldDiscounts := operation_setting.GetPaymentSetting().AmountDiscount
	oldRatio := common.TopupGroupRatio2JSONString()
	t.Cleanup(func() {
		model.DB, model.LOG_DB, common.RedisEnabled = oldDB, oldLog, oldRedis
		common.SetDatabaseTypes(oldType, oldLogType)
		common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = oldQuota, oldDisplay
		operation_setting.Price, operation_setting.MinTopUp = oldPrice, oldMin
		operation_setting.GetPaymentSetting().AmountDiscount = oldDiscounts
		require.NoError(t, common.UpdateTopupGroupRatioByJSONString(oldRatio))
	})
	setupEpayCallbackTest(t)
	operation_setting.GetPaymentSetting().AmountDiscount = nil
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"default":1}`))
	operation_setting.EpayKey = "test-key"
	operation_setting.GetPaymentSetting().EpaySignType = operation_setting.EpaySignTypeMD5
	operation_setting.Price, operation_setting.MinTopUp = 1, 1
	common.QuotaPerUnit = 500000
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeTokens
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.TopUp{}, &model.Log{}))
	user := model.User{Username: "token-topup", Group: "default", Quota: 7}
	require.NoError(t, db.Create(&user).Error)
	submit := func(amount int64) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Set("id", user.Id)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/user/pay", strings.NewReader(fmt.Sprintf(`{"amount":%d,"payment_method":"alipay"}`, amount)))
		c.Request.Header.Set("Content-Type", "application/json")
		RequestEpay(c)
		return rec
	}
	for _, manual := range []bool{false, true} {
		before := user.Quota
		rec := submit(750000)
		require.Contains(t, rec.Body.String(), `"money":"1.50"`)
		var order model.TopUp
		require.NoError(t, db.Last(&order).Error)
		assert.Equal(t, 1.5, order.Money)
		if manual {
			// The credit must not depend on a later change of the display type or rate.
			common.QuotaPerUnit = 1000000
			operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
			require.NoError(t, model.ManualCompleteTopUp(order.TradeNo, "127.0.0.1"))
		} else {
			done, err := model.RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
			require.NoError(t, err)
			assert.False(t, done)
		}
		done, err := model.RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
		require.NoError(t, err)
		assert.True(t, done)
		require.NoError(t, db.First(&user, user.Id).Error)
		assert.Equal(t, before+750000, user.Quota)
		require.NoError(t, db.First(&order, order.Id).Error)
		history, err := common.Marshal(topUpHistory([]*model.TopUp{&order}))
		require.NoError(t, err)
		var items []struct {
			Amount       float64  `json:"amount"`
			CreditQuota  int      `json:"credit_quota"`
			QuotaBefore  *int     `json:"quota_before"`
			QuotaAfter   *int     `json:"quota_after"`
			QuotaPerUnit *float64 `json:"quota_per_unit"`
			TradeNo      string   `json:"trade_no"`
		}
		require.NoError(t, common.Unmarshal(history, &items))
		require.Len(t, items, 1)
		assert.Equal(t, 1.5, items[0].Amount)
		assert.Equal(t, 750000, items[0].CreditQuota)
		assert.Equal(t, &before, items[0].QuotaBefore)
		assert.Equal(t, &user.Quota, items[0].QuotaAfter)
		assert.Equal(t, new(common.QuotaPerUnit), items[0].QuotaPerUnit)
		assert.Equal(t, order.TradeNo, items[0].TradeNo)
	}
	common.QuotaPerUnit = 500000
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeTokens
	require.NoError(t, db.Model(&user).Update("quota", common.MaxWalletQuota-600000).Error)
	assert.Contains(t, submit(750000).Body.String(), "Top-up quota limit exceeded")
	var count int64
	require.NoError(t, db.Model(&model.TopUp{}).Count(&count).Error)
	assert.Equal(t, int64(2), count)
}

func TestStripeCheckoutQuote(t *testing.T) {
	oldAdaptor := stripeAdaptor
	stripeAdaptor = &StripeAdaptor{}
	t.Cleanup(func() { stripeAdaptor = oldAdaptor })
	oldDB, oldLog, oldRedis := model.DB, model.LOG_DB, common.RedisEnabled
	oldType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	oldQuota, oldDisplay := common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType
	oldKey, oldSecret, oldPrice := setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId
	oldUnit, oldMin := setting.StripeUnitPrice, setting.StripeMinTopUp
	oldDiscounts := operation_setting.GetPaymentSetting().AmountDiscount
	oldRatio, oldBackend := common.TopupGroupRatio2JSONString(), stripe.GetBackend(stripe.APIBackend)
	t.Cleanup(func() {
		model.DB, model.LOG_DB, common.RedisEnabled = oldDB, oldLog, oldRedis
		common.SetDatabaseTypes(oldType, oldLogType)
		common.QuotaPerUnit, operation_setting.GetGeneralSetting().QuotaDisplayType = oldQuota, oldDisplay
		setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId = oldKey, oldSecret, oldPrice
		setting.StripeUnitPrice, setting.StripeMinTopUp = oldUnit, oldMin
		operation_setting.GetPaymentSetting().AmountDiscount = oldDiscounts
		stripe.SetBackend(stripe.APIBackend, oldBackend)
		require.NoError(t, common.UpdateTopupGroupRatioByJSONString(oldRatio))
	})
	confirmPaymentComplianceForTest(t)
	setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId = "sk_test_fixture", "whsec_fixture", "price_local"
	common.QuotaPerUnit, setting.StripeUnitPrice, setting.StripeMinTopUp = 500000, 1, 1
	operation_setting.GetPaymentSetting().AmountDiscount = map[int]float64{100: 0.9, 200: 0.9, 1500000: 0.8}
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"default":1,"vip":1.5}`))
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.TopUp{}, &model.Log{}))
	user := model.User{Username: "stripe-checkout", Group: "default", Quota: 7, AffCode: "new"}
	require.NoError(t, db.Create(&user).Error)

	// Capture the SDK's actual form and calculate the subtotal as Stripe would.
	forms := make(chan url.Values, 8)
	var sessions, yenReads atomic.Int64
	expired := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/prices/price_local":
			_, _ = io.WriteString(w, `{"id":"price_local","active":true,"type":"one_time","billing_scheme":"per_unit","currency":"usd","unit_amount":100,"product":"prod_test","tax_behavior":"exclusive"}`)
		case "GET /v1/prices/price_dinar":
			_, _ = io.WriteString(w, `{"id":"price_dinar","active":true,"type":"one_time","billing_scheme":"per_unit","currency":"kwd","unit_amount":1000,"product":"prod_test"}`)
		case "GET /v1/prices/price_restricted":
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"type":"invalid_request_error","message":"No read permission"}}`)
		case "GET /v1/prices/price_yen":
			yenReads.Add(1)
			_, _ = io.WriteString(w, `{"id":"price_yen","active":true,"type":"one_time","billing_scheme":"per_unit","currency":"jpy","unit_amount":85,"product":"prod_test"}`)
		case "GET /v1/prices/price_fraction":
			_, _ = io.WriteString(w, `{"id":"price_fraction","active":true,"type":"one_time","billing_scheme":"per_unit","currency":"usd","unit_amount":null,"unit_amount_decimal":"0.5","product":"prod_test","tax_behavior":"exclusive"}`)
		case "POST /v1/checkout/sessions":
			if r.ParseForm() != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			forms <- r.PostForm
			quantity, _ := strconv.ParseInt(r.PostForm.Get("line_items[0][quantity]"), 10, 64)
			unit, _ := strconv.ParseInt(r.PostForm.Get("line_items[0][price_data][unit_amount]"), 10, 64)
			if r.PostForm.Get("line_items[0][price]") == "price_local" {
				unit = 100
			}
			_, _ = fmt.Fprintf(w, `{"id":"cs_test_%d","status":"open","currency":"usd","amount_subtotal":%d,"url":"https://example.invalid/pay"}`, sessions.Add(1), unit*quantity)
		default:
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/expire") {
				expired <- r.URL.Path
				_, _ = io.WriteString(w, `{"status":"expired"}`)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	stripe.SetBackend(stripe.APIBackend, stripe.GetBackendWithConfig(stripe.APIBackend, &stripe.BackendConfig{
		URL: stripe.String(server.URL), HTTPClient: server.Client(), MaxNetworkRetries: stripe.Int64(0),
	}))

	request := func(handler gin.HandlerFunc, amount int64) string {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Set("id", user.Id)
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(fmt.Sprintf(`{"amount":%d,"payment_method":"stripe"}`, amount)))
		c.Request.Header.Set("Content-Type", "application/json")
		handler(c)
		return rec.Body.String()
	}
	for _, tc := range []struct {
		name, display, group string
		price                float64
		amount               int64
		quote, inlineCents   string
		credit               int
	}{
		{"discount", operation_setting.QuotaDisplayTypeUSD, "default", 1, 100, "90.00", "9000", 50000000},
		{"group and discount", operation_setting.QuotaDisplayTypeUSD, "vip", 1, 100, "135.00", "13500", 75000000},
		{"token minimum", operation_setting.QuotaDisplayTypeTokens, "default", 1, 500000, "1.00", "", 500000},
		{"fractional unit", operation_setting.QuotaDisplayTypeTokens, "default", 1, 750000, "1.50", "150", 750000},
		{"token discount", operation_setting.QuotaDisplayTypeTokens, "default", 1, 1500000, "2.40", "240", 1500000},
		{"fractional price", operation_setting.QuotaDisplayTypeUSD, "default", 0.005, 200, "0.90", "90", 100000000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			operation_setting.GetGeneralSetting().QuotaDisplayType = tc.display
			if tc.price != 1 {
				setting.StripeUnitPrice, setting.StripePriceId = tc.price, "price_fraction"
				t.Cleanup(func() { setting.StripeUnitPrice, setting.StripePriceId = 1, "price_local" })
			}
			require.NoError(t, db.Model(&user).Update("group", tc.group).Error)
			require.JSONEq(t, fmt.Sprintf(`{"message":"success","data":%q}`, tc.quote), request(RequestStripeAmount, tc.amount))
			require.Contains(t, request(RequestStripePay, tc.amount), "https://example.invalid/pay")
			require.Len(t, forms, 1)
			form := <-forms
			assert.Equal(t, "1", form.Get("line_items[0][quantity]"))
			if tc.inlineCents == "" {
				assert.Equal(t, "price_local", form.Get("line_items[0][price]"))
			} else {
				assert.Empty(t, form.Get("line_items[0][price]"))
				assert.Equal(t, "prod_test", form.Get("line_items[0][price_data][product]"))
				assert.Equal(t, "usd", form.Get("line_items[0][price_data][currency]"))
				assert.Equal(t, "exclusive", form.Get("line_items[0][price_data][tax_behavior]"))
				assert.Equal(t, tc.inlineCents, form.Get("line_items[0][price_data][unit_amount]"))
			}
			var order model.TopUp
			require.NoError(t, db.Where("user_id = ?", user.Id).Last(&order).Error)
			assert.Equal(t, stripeTradeNo(fmt.Sprintf("cs_test_%d", sessions.Load())), order.TradeNo)
			// History and fulfillment must both honor the original quote.
			common.QuotaPerUnit = 1000000
			t.Cleanup(func() { common.QuotaPerUnit = 500000 })
			history := topUpHistory([]*model.TopUp{&order})
			require.NotNil(t, history[0].CreditQuota)
			assert.Equal(t, tc.credit, *history[0].CreditQuota)
			assert.Equal(t, tc.quote, fmt.Sprintf("%.2f", history[0].Money))
			assert.Equal(t, float64(tc.credit)/500000, history[0].Amount)
			before := user.Quota
			require.NoError(t, model.Recharge(order.TradeNo, "cus_fixture", "127.0.0.1"))
			require.NoError(t, db.First(&user, user.Id).Error)
			assert.Equal(t, before+tc.credit, user.Quota)
		})
	}

	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeTokens
	assert.Contains(t, request(RequestStripeAmount, 5000000000), `"10000.00"`)
	for _, handler := range []gin.HandlerFunc{RequestStripeAmount, RequestStripePay} {
		assert.Contains(t, request(handler, 499999), "cannot be less than 500000")
		assert.Contains(t, request(handler, 5000000001), "cannot exceed 5000000000")
	}
	// A missing webhook secret or unconfirmed terms would prevent fulfillment.
	for _, disabled := range []string{"webhook", "terms"} {
		t.Run(disabled, func(t *testing.T) {
			if disabled == "webhook" {
				setting.StripeWebhookSecret = ""
				t.Cleanup(func() { setting.StripeWebhookSecret = "whsec_fixture" })
			} else {
				operation_setting.GetPaymentSetting().ComplianceConfirmed = false
				t.Cleanup(func() { operation_setting.GetPaymentSetting().ComplianceConfirmed = true })
			}
			before := sessions.Load()
			for _, handler := range []gin.HandlerFunc{RequestStripeAmount, RequestStripePay} {
				assert.Contains(t, request(handler, 750000), "Unsupported payment channel")
			}
			assert.Equal(t, before, sessions.Load())
		})
	}
	// The configured Price and the adjusted subtotal use thousandths of a dinar.
	setting.StripePriceId = "price_dinar"
	q, err := quoteStripeTopUp(750000, "default")
	require.NoError(t, err)
	item, err := q.lineItem(t.Context())
	require.NoError(t, err)
	require.NotNil(t, item.PriceData)
	assert.Equal(t, stripe.Int64(1500), item.PriceData.UnitAmount)
	// Without Prices read permission the direct Price still works, while
	// adjusted charges cannot be quoted or paid.
	setting.StripeUnitPrice, setting.StripePriceId = 1.50, "price_restricted"
	require.JSONEq(t, `{"message":"success","data":"1.50"}`, request(RequestStripeAmount, 500000))
	assert.Contains(t, request(RequestStripeAmount, 750000), "Failed to start payment")
	setting.StripeUnitPrice = 2
	assert.Contains(t, request(RequestStripeAmount, 750000), "Failed to start payment")
	// With whole-yen prices, 1.5 units at 85 JPY cannot be charged as 127.50.
	setting.StripeUnitPrice, setting.StripePriceId = 85, "price_yen"
	for _, tokens := range []int64{750000, 1250000} {
		assert.Contains(t, request(RequestStripeAmount, tokens), "Invalid top-up amount")
	}
	assert.Equal(t, int64(1), yenReads.Load())
	assert.Contains(t, request(RequestStripePay, 750000), "Failed to start payment")
	require.JSONEq(t, `{"message":"success","data":"85.00"}`, request(RequestStripeAmount, 500000))
	setting.StripeUnitPrice, setting.StripePriceId = 1, "price_local"
	require.JSONEq(t, `{"message":"success","data":"1.50"}`, request(RequestStripeAmount, 750000))

	setting.StripeUnitPrice = 2
	assert.Contains(t, request(RequestStripePay, 750000), "Failed to start payment")
	assert.Contains(t, request(RequestStripePay, 500000), "Failed to start payment")
	require.Len(t, expired, 1)
	assert.Equal(t, fmt.Sprintf("/v1/checkout/sessions/cs_test_%d/expire", sessions.Load()), <-expired)
	// The wallet can fit the raw token amount but not the group-adjusted credit.
	setting.StripeUnitPrice = 1
	require.NoError(t, db.Model(&user).Updates(map[string]any{"group": "vip", "quota": common.MaxWalletQuota - 600000}).Error)
	for _, handler := range []gin.HandlerFunc{RequestStripeAmount, RequestStripePay} {
		assert.Contains(t, request(handler, 500000), "Top-up quota limit exceeded")
	}
	var count int64
	require.NoError(t, db.Model(&model.TopUp{}).Where("user_id = ?", user.Id).Count(&count).Error)
	assert.Equal(t, int64(6), count)
}

func TestStripeMinorAmount(t *testing.T) {
	for _, tc := range []struct {
		currency stripe.Currency
		amount   string
		want     int64
	}{
		{"usd", "1.50", 150},
		{"kwd", "1.00", 1000},
		{"bhd", "1.23", 1230},
		{"jod", "1.23", 1230},
		{"omr", "1.23", 1230},
		{"tnd", "1.23", 1230},
		{"jpy", "150", 150},
		{"jpy", "1.50", 0},
		{"ugx", "150", 15000},
		{"isk", "1.50", 0},
		{"usd", "92233720368547758.08", 0},
	} {
		amount, err := decimal.NewFromString(tc.amount)
		require.NoError(t, err)
		minor, err := stripeMinorAmount(amount, tc.currency)
		if tc.want == 0 {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		assert.Equal(t, tc.want, minor)
	}
}
