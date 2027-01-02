package controller

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v81/webhook"
)

func confirmPaymentComplianceForTest(t *testing.T) {
	t.Helper()
	paymentSetting := operation_setting.GetPaymentSetting()
	originalConfirmed := paymentSetting.ComplianceConfirmed
	originalTermsVersion := paymentSetting.ComplianceTermsVersion
	t.Cleanup(func() {
		paymentSetting.ComplianceConfirmed = originalConfirmed
		paymentSetting.ComplianceTermsVersion = originalTermsVersion
	})
	paymentSetting.ComplianceConfirmed = true
	paymentSetting.ComplianceTermsVersion = operation_setting.CurrentComplianceTermsVersion
}

func TestStripeWebhookEnabledRequiresTopUpAndWebhookConfig(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	originalAPISecret := setting.StripeApiSecret
	originalWebhookSecret := setting.StripeWebhookSecret
	originalPriceID := setting.StripePriceId
	t.Cleanup(func() {
		setting.StripeApiSecret = originalAPISecret
		setting.StripeWebhookSecret = originalWebhookSecret
		setting.StripePriceId = originalPriceID
	})

	setting.StripeWebhookSecret = ""
	setting.StripeApiSecret = "sk_test_123"
	setting.StripePriceId = "price_123"
	require.False(t, isStripeWebhookEnabled())

	setting.StripeWebhookSecret = "whsec_test"
	require.True(t, isStripeWebhookEnabled())

	setting.StripePriceId = ""
	require.False(t, isStripeWebhookEnabled())
}

func TestCreemWebhookEnabledRequiresTopUpAndWebhookConfig(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	originalAPIKey := setting.CreemApiKey
	originalProducts := setting.CreemProducts
	originalWebhookSecret := setting.CreemWebhookSecret
	t.Cleanup(func() {
		setting.CreemApiKey = originalAPIKey
		setting.CreemProducts = originalProducts
		setting.CreemWebhookSecret = originalWebhookSecret
	})

	setting.CreemWebhookSecret = ""
	setting.CreemApiKey = "creem_api_key"
	setting.CreemProducts = `[{"productId":"prod_123"}]`
	require.False(t, isCreemWebhookEnabled())

	setting.CreemWebhookSecret = "creem_secret"
	require.True(t, isCreemWebhookEnabled())

	setting.CreemProducts = "[]"
	require.False(t, isCreemWebhookEnabled())
}

func TestWaffoWebhookEnabledRequiresTopUpAndWebhookConfig(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	originalEnabled := setting.WaffoEnabled
	originalSandbox := setting.WaffoSandbox
	originalAPIKey := setting.WaffoApiKey
	originalPrivateKey := setting.WaffoPrivateKey
	originalPublicCert := setting.WaffoPublicCert
	originalSandboxAPIKey := setting.WaffoSandboxApiKey
	originalSandboxPrivateKey := setting.WaffoSandboxPrivateKey
	originalSandboxPublicCert := setting.WaffoSandboxPublicCert
	t.Cleanup(func() {
		setting.WaffoEnabled = originalEnabled
		setting.WaffoSandbox = originalSandbox
		setting.WaffoApiKey = originalAPIKey
		setting.WaffoPrivateKey = originalPrivateKey
		setting.WaffoPublicCert = originalPublicCert
		setting.WaffoSandboxApiKey = originalSandboxAPIKey
		setting.WaffoSandboxPrivateKey = originalSandboxPrivateKey
		setting.WaffoSandboxPublicCert = originalSandboxPublicCert
	})

	setting.WaffoEnabled = true
	setting.WaffoSandbox = false
	setting.WaffoApiKey = ""
	setting.WaffoPrivateKey = "private"
	setting.WaffoPublicCert = "public"
	require.False(t, isWaffoWebhookEnabled())

	setting.WaffoApiKey = "api"
	require.True(t, isWaffoWebhookEnabled())

	setting.WaffoEnabled = false
	require.False(t, isWaffoWebhookEnabled())

	setting.WaffoEnabled = true
	setting.WaffoSandbox = true
	setting.WaffoSandboxApiKey = ""
	setting.WaffoSandboxPrivateKey = "sandbox_private"
	setting.WaffoSandboxPublicCert = "sandbox_public"
	require.False(t, isWaffoWebhookEnabled())

	setting.WaffoSandboxApiKey = "sandbox_api"
	require.True(t, isWaffoWebhookEnabled())
}

func TestWaffoPancakeWebhookEnabledRequiresTopUpAndWebhookConfig(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	originalMerchantID := setting.WaffoPancakeMerchantID
	originalPrivateKey := setting.WaffoPancakePrivateKey
	originalProductID := setting.WaffoPancakeProductID
	t.Cleanup(func() {
		setting.WaffoPancakeMerchantID = originalMerchantID
		setting.WaffoPancakePrivateKey = originalPrivateKey
		setting.WaffoPancakeProductID = originalProductID
	})

	// Presence of all three credentials enables the gateway. Webhook public
	// keys are bundled in the SDK and there is no separate Enabled toggle —
	// clear any of the three fields to disable.
	setting.WaffoPancakeMerchantID = ""
	setting.WaffoPancakePrivateKey = "private"
	setting.WaffoPancakeProductID = "product"
	require.False(t, isWaffoPancakeWebhookEnabled())

	setting.WaffoPancakeMerchantID = "merchant"
	require.True(t, isWaffoPancakeWebhookEnabled())

	setting.WaffoPancakeProductID = ""
	require.False(t, isWaffoPancakeWebhookEnabled())

	setting.WaffoPancakeProductID = "product"
	setting.WaffoPancakePrivateKey = ""
	require.False(t, isWaffoPancakeWebhookEnabled())
}

func TestEpayWebhookEnabledRequiresTopUpAndWebhookConfig(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	originalPayAddress := operation_setting.PayAddress
	originalEpayID := operation_setting.EpayId
	originalEpayKey := operation_setting.EpayKey
	paymentSetting := operation_setting.GetPaymentSetting()
	originalSignType := paymentSetting.EpaySignType
	originalMerchantPrivateKey := paymentSetting.EpayMerchantPrivateKey
	originalPlatformPublicKey := paymentSetting.EpayPlatformPublicKey
	originalPayMethods := operation_setting.PayMethods
	t.Cleanup(func() {
		operation_setting.PayAddress = originalPayAddress
		operation_setting.EpayId = originalEpayID
		operation_setting.EpayKey = originalEpayKey
		paymentSetting.EpaySignType = originalSignType
		paymentSetting.EpayMerchantPrivateKey = originalMerchantPrivateKey
		paymentSetting.EpayPlatformPublicKey = originalPlatformPublicKey
		operation_setting.PayMethods = originalPayMethods
	})

	operation_setting.PayAddress = "https://pay.example.com"
	operation_setting.EpayId = "epay_id"
	operation_setting.EpayKey = ""
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeMD5
	operation_setting.PayMethods = []map[string]string{{"type": "alipay"}}
	require.False(t, isEpayWebhookEnabled())

	operation_setting.EpayKey = "epay_key"
	require.True(t, isEpayWebhookEnabled())

	operation_setting.PayMethods = nil
	require.False(t, isEpayWebhookEnabled())

	// RSA needs both keys, and the MD5 key no longer counts.
	operation_setting.PayMethods = []map[string]string{{"type": "alipay"}}
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeRSA
	paymentSetting.EpayMerchantPrivateKey = "merchant_private_key"
	paymentSetting.EpayPlatformPublicKey = ""
	require.False(t, isEpayWebhookEnabled())

	paymentSetting.EpayPlatformPublicKey = "platform_public_key"
	operation_setting.EpayKey = ""
	require.True(t, isEpayWebhookEnabled())
}

// epayCallbackCase is one callback sent to every Epay callback endpoint.
type epayCallbackCase struct {
	name         string
	params       map[string]string
	validPending bool
}

// setupEpayCallbackTest configures an Epay gateway and leaves model.DB nil:
// rejected callbacks and valid non-success events must never reach settlement,
// so an accidental attempt to settle fails the test.
func setupEpayCallbackTest(t *testing.T) {
	t.Helper()
	confirmPaymentComplianceForTest(t)
	originalPayAddress := operation_setting.PayAddress
	originalEpayID := operation_setting.EpayId
	originalEpayKey := operation_setting.EpayKey
	paymentSetting := operation_setting.GetPaymentSetting()
	originalSignType := paymentSetting.EpaySignType
	originalMerchantPrivateKey := paymentSetting.EpayMerchantPrivateKey
	originalPlatformPublicKey := paymentSetting.EpayPlatformPublicKey
	originalPayMethods := operation_setting.PayMethods
	originalServerAddress := system_setting.ServerAddress
	originalDB := model.DB
	t.Cleanup(func() {
		operation_setting.PayAddress = originalPayAddress
		operation_setting.EpayId = originalEpayID
		operation_setting.EpayKey = originalEpayKey
		paymentSetting.EpaySignType = originalSignType
		paymentSetting.EpayMerchantPrivateKey = originalMerchantPrivateKey
		paymentSetting.EpayPlatformPublicKey = originalPlatformPublicKey
		operation_setting.PayMethods = originalPayMethods
		system_setting.ServerAddress = originalServerAddress
		model.DB = originalDB
	})
	operation_setting.PayAddress = "https://pay.example.com"
	operation_setting.EpayId = "epay_id"
	operation_setting.PayMethods = []map[string]string{{"type": "alipay"}}
	system_setting.ServerAddress = "https://dashboard.example.com"
	model.DB = nil
}

// assertEpayCallbacksVerifyBeforeSettlement sends each callback to the top-up
// and subscription endpoints by GET and POST. Only a valid pending callback is
// accepted; every other callback is rejected.
func assertEpayCallbacksVerifyBeforeSettlement(t *testing.T, cases []epayCallbackCase) {
	t.Helper()
	endpoints := []struct {
		name             string
		path             string
		handler          gin.HandlerFunc
		status           int
		rejectedBody     string
		pendingBody      string
		rejectedLocation string
		pendingLocation  string
	}{
		{
			name: "topup notify", path: "/api/user/epay/notify", handler: EpayNotify,
			status: http.StatusOK, rejectedBody: "fail", pendingBody: "success",
		},
		{
			name: "subscription notify", path: "/api/subscription/epay/notify", handler: SubscriptionEpayNotify,
			status: http.StatusOK, rejectedBody: "fail", pendingBody: "fail",
		},
		{
			name: "subscription return", path: "/api/subscription/epay/return", handler: SubscriptionEpayReturn,
			status:           http.StatusFound,
			rejectedLocation: "https://dashboard.example.com/wallet?pay=fail",
			pendingLocation:  "https://dashboard.example.com/wallet?pay=pending",
		},
	}
	router := gin.New()
	for _, endpoint := range endpoints {
		router.Any(endpoint.path, endpoint.handler)
	}
	for _, endpoint := range endpoints {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			for _, tc := range cases {
				t.Run(endpoint.name+"/"+method+"/"+tc.name, func(t *testing.T) {
					params := url.Values{}
					for key, value := range tc.params {
						params.Set(key, value)
					}
					request := httptest.NewRequest(method, endpoint.path+"?"+params.Encode(), nil)
					if method == http.MethodPost {
						request = httptest.NewRequest(method, endpoint.path, strings.NewReader(params.Encode()))
						request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
					}
					recorder := httptest.NewRecorder()
					require.NotPanics(t, func() { router.ServeHTTP(recorder, request) })
					assert.Equal(t, endpoint.status, recorder.Code)
					wantBody, wantLocation := endpoint.rejectedBody, endpoint.rejectedLocation
					if tc.validPending {
						wantBody, wantLocation = endpoint.pendingBody, endpoint.pendingLocation
					}
					if wantBody != "" {
						assert.Equal(t, wantBody, recorder.Body.String())
					}
					assert.Equal(t, wantLocation, recorder.Header().Get("Location"))
				})
			}
		}
	}
}

// newEpayRSAKeyPairForTest returns a throwaway key pair as single-line Base64
// text, the format Epay merchant consoles show.
func newEpayRSAKeyPairForTest(t *testing.T) (string, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	privateDER, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	publicDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)
	return base64.StdEncoding.EncodeToString(privateDER), base64.StdEncoding.EncodeToString(publicDER)
}

func TestEpayCallbacksVerifyBeforeSettlement(t *testing.T) {
	setupEpayCallbackTest(t)
	paymentSetting := operation_setting.GetPaymentSetting()
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeMD5
	operation_setting.EpayKey = "test-key"
	require.True(t, isEpayWebhookEnabled())

	// Both ambiguous maps below had this same valid signing string in v0.0.4.
	// This must fail because of parameter ambiguity, not a mismatched signature.
	ambiguousSign := epay.MD5String("money=1.00&name=item&out_trade_no=other&out_trade_no=order&pid=epay_id&trade_status=TRADE_SUCCESS&type=alipay", "test-key")
	pendingSign := epay.MD5String("money=1.00&name=item%26other&out_trade_no=order&pid=epay_id&trade_status=WAIT_BUYER_PAY&type=alipay", "test-key")
	rows := []struct {
		name         string
		productName  string
		tradeNo      string
		status       string
		sign         string
		validPending bool
	}{
		{"separator in product name", "item&out_trade_no=other", "order", epay.StatusTradeSuccess, ambiguousSign, false},
		{"separator in order number", "item", "other&out_trade_no=order", epay.StatusTradeSuccess, ambiguousSign, false},
		{"invalid signature", "item", "order", epay.StatusTradeSuccess, "invalid", false},
		{"missing signature", "item", "order", epay.StatusTradeSuccess, "", false},
		{"valid pending with literal percent escape", "item%26other", "order", "WAIT_BUYER_PAY", pendingSign, true},
	}
	cases := make([]epayCallbackCase, 0, len(rows))
	for _, row := range rows {
		params := map[string]string{
			"pid": "epay_id", "type": "alipay", "money": "1.00",
			"name": row.productName, "out_trade_no": row.tradeNo,
			"trade_status": row.status, "sign_type": "MD5",
		}
		if row.sign != "" {
			params["sign"] = row.sign
		}
		cases = append(cases, epayCallbackCase{name: row.name, params: params, validPending: row.validPending})
	}
	assertEpayCallbacksVerifyBeforeSettlement(t, cases)
}

func TestEpayRSAModeSignsOrdersAndVerifiesCallbacks(t *testing.T) {
	setupEpayCallbackTest(t)
	paymentSetting := operation_setting.GetPaymentSetting()
	merchantPrivateKey, merchantPublicKey := newEpayRSAKeyPairForTest(t)
	platformPrivateKey, platformPublicKey := newEpayRSAKeyPairForTest(t)
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeRSA
	// A leftover MD5 key must not be accepted once RSA is selected.
	operation_setting.EpayKey = "test-key"
	paymentSetting.EpayMerchantPrivateKey = merchantPrivateKey
	paymentSetting.EpayPlatformPublicKey = platformPublicKey
	require.True(t, isEpayWebhookEnabled())

	client := GetEpayClient()
	require.NotNil(t, client)
	notifyURL, err := url.Parse("https://dashboard.example.com/api/user/epay/notify")
	require.NoError(t, err)
	returnURL, err := url.Parse("https://dashboard.example.com/usage-logs")
	require.NoError(t, err)
	paymentURL, order, err := client.Purchase(&epay.PurchaseArgs{
		Type: "alipay", ServiceTradeNo: "order", Name: "TUC1", Money: "1.00",
		Device: epay.PC, NotifyUrl: notifyURL, ReturnUrl: returnURL,
	})
	require.NoError(t, err)
	assert.Equal(t, "https://pay.example.com/api/pay/submit", paymentURL)
	assert.Equal(t, epay.SignTypeRSA, order["sign_type"])

	// The platform side holds the merchant public key and signs callbacks with its own private key.
	platform, err := epay.NewClient(&epay.Config{
		PartnerID: "epay_id", SignType: epay.SignTypeRSA,
		MerchantPrivateKey: platformPrivateKey, PlatformPublicKey: merchantPublicKey,
	}, "https://pay.example.com")
	require.NoError(t, err)
	verifiedOrder, err := platform.Verify(order)
	require.NoError(t, err)
	assert.True(t, verifiedOrder.VerifyStatus)

	pending, err := platform.SignParams(map[string]string{
		"type": "alipay", "money": "1.00", "name": "item", "out_trade_no": "order", "trade_status": "WAIT_BUYER_PAY",
	})
	require.NoError(t, err)
	paidFields := map[string]string{
		"type": "alipay", "money": "1.00", "name": "item", "out_trade_no": "order", "trade_status": epay.StatusTradeSuccess,
	}
	paid, err := platform.SignParams(paidFields)
	require.NoError(t, err)
	tampered := maps.Clone(paid)
	tampered["money"] = "100.00"
	merchantSigned, err := client.SignParams(paidFields)
	require.NoError(t, err)
	md5Client, err := epay.NewClient(&epay.Config{PartnerID: "epay_id", Key: "test-key"}, "https://pay.example.com")
	require.NoError(t, err)
	md5Signed, err := md5Client.SignParams(paidFields)
	require.NoError(t, err)
	unsigned := maps.Clone(paid)
	delete(unsigned, "sign")

	assertEpayCallbacksVerifyBeforeSettlement(t, []epayCallbackCase{
		{name: "valid pending signed by platform", params: pending, validPending: true},
		{name: "tampered amount", params: tampered},
		{name: "signed with merchant key", params: merchantSigned},
		{name: "MD5 signature in RSA mode", params: md5Signed},
		{name: "missing signature", params: unsigned},
	})
}

func TestUpdateOptionValidatesEpaySignSettings(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	originalOptionMap := common.OptionMap
	paymentSetting := operation_setting.GetPaymentSetting()
	originalSignType := paymentSetting.EpaySignType
	originalMerchantPrivateKey := paymentSetting.EpayMerchantPrivateKey
	originalPlatformPublicKey := paymentSetting.EpayPlatformPublicKey
	t.Cleanup(func() {
		common.OptionMap = originalOptionMap
		paymentSetting.EpaySignType = originalSignType
		paymentSetting.EpayMerchantPrivateKey = originalMerchantPrivateKey
		paymentSetting.EpayPlatformPublicKey = originalPlatformPublicKey
	})
	// A site upgraded from an MD5-only release has no saved RSA settings.
	common.OptionMap = map[string]string{
		operation_setting.EpaySignTypeOptionKey:           operation_setting.EpaySignTypeMD5,
		operation_setting.EpayMerchantPrivateKeyOptionKey: "",
		operation_setting.EpayPlatformPublicKeyOptionKey:  "",
	}
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeMD5
	paymentSetting.EpayMerchantPrivateKey = ""
	paymentSetting.EpayPlatformPublicKey = ""
	signTypeKey := operation_setting.EpaySignTypeOptionKey
	privateKeyKey := operation_setting.EpayMerchantPrivateKeyOptionKey
	publicKeyKey := operation_setting.EpayPlatformPublicKeyOptionKey
	merchantPrivateKey, _ := newEpayRSAKeyPairForTest(t)
	_, platformPublicKey := newEpayRSAKeyPairForTest(t)
	const privateKeyError = "The Epay merchant private key is missing or invalid"
	const publicKeyError = "The Epay platform public key is missing or invalid"

	steps := []struct {
		name      string
		key       string
		value     string
		wantError string
	}{
		{"unknown signature type", signTypeKey, "SHA1", "Epay signature type must be MD5 or RSA"},
		{"RSA before keys are saved", signTypeKey, "RSA", privateKeyError},
		{"malformed private key", privateKeyKey, "not a key", privateKeyError},
		{"public key in the private key field", privateKeyKey, platformPublicKey, privateKeyError},
		{"save private key", privateKeyKey, merchantPrivateKey, ""},
		{"RSA before the public key is saved", signTypeKey, "RSA", publicKeyError},
		{"private key in the public key field", publicKeyKey, merchantPrivateKey, publicKeyError},
		{"save public key", publicKeyKey, platformPublicKey, ""},
		{"switch to RSA", signTypeKey, "RSA", ""},
		{"clear private key while RSA is active", privateKeyKey, "", privateKeyError},
		{"switch back to MD5", signTypeKey, "MD5", ""},
	}
	for _, step := range steps {
		err := model.UpdateOption(step.key, step.value)
		if step.wantError == "" {
			require.NoError(t, err, step.name)
			continue
		}
		require.Error(t, err, step.name)
		assert.Equal(t, step.wantError, err.Error(), step.name)
	}
	assert.Equal(t, operation_setting.EpaySignTypeMD5, paymentSetting.EpaySignType)
	assert.Equal(t, merchantPrivateKey, paymentSetting.EpayMerchantPrivateKey)
	assert.Equal(t, platformPublicKey, paymentSetting.EpayPlatformPublicKey)

	// The private key is never sent back to the settings page; the public key may be.
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/option/", nil)
	GetOptions(context)
	var response struct {
		Success bool           `json:"success"`
		Data    []model.Option `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	returned := make(map[string]string, len(response.Data))
	for _, option := range response.Data {
		returned[option.Key] = option.Value
	}
	assert.Equal(t, operation_setting.EpaySignTypeMD5, returned[signTypeKey])
	assert.Equal(t, platformPublicKey, returned[publicKeyKey])
	assert.NotContains(t, returned, privateKeyKey)
}

func TestStripePaidWebhookRetries(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	oldDB, oldLog, oldRedis := model.DB, model.LOG_DB, common.RedisEnabled
	oldType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	oldKey, oldSecret, oldPrice := setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId
	oldQuota := common.QuotaPerUnit
	t.Cleanup(func() {
		model.DB, model.LOG_DB, common.RedisEnabled = oldDB, oldLog, oldRedis
		common.SetDatabaseTypes(oldType, oldLogType)
		setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId = oldKey, oldSecret, oldPrice
		common.QuotaPerUnit = oldQuota
		_ = model.PurgeSubscriptionPlanCache()
	})
	setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId = "sk_test_fixture", "whsec_fixture", "price_test"
	common.QuotaPerUnit = 500000
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.TopUp{}, &model.Log{}, &model.SubscriptionPlan{}, &model.SubscriptionOrder{}, &model.UserSubscription{}))
	u := model.User{Username: "stripe-test", Quota: 7}
	require.NoError(t, db.Create(&u).Error)
	plan := model.SubscriptionPlan{Title: "Test", PriceAmount: 2, Enabled: true, DurationUnit: "day", DurationValue: 1, TotalAmount: 5000}
	require.NoError(t, db.Create(&plan).Error)
	_ = model.PurgeSubscriptionPlanCache()

	deliver := func(session, eventType, status string, valid bool) int {
		body, err := common.Marshal(gin.H{"type": eventType, "data": gin.H{"object": gin.H{
			"id": session, "status": "complete", "payment_status": status, "customer": "cus_fixture", "amount_total": 200, "currency": "usd",
		}}})
		require.NoError(t, err)
		signature := "invalid"
		if valid {
			signed := webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{Payload: body, Secret: setting.StripeWebhookSecret})
			signature = signed.Header
		}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/stripe/webhook", bytes.NewReader(body))
		c.Request.Header.Set("Stripe-Signature", signature)
		StripeWebhook(c)
		c.Writer.WriteHeaderNow()
		return w.Code
	}
	const completed = "checkout.session.completed"
	const asyncPaid = "checkout.session.async_payment_succeeded"
	topup := model.TopUp{UserId: u.Id, TradeNo: stripeTradeNo("cs_wallet"), Amount: 2, Money: 2, PaymentProvider: model.PaymentProviderStripe, PaymentMethod: model.PaymentMethodStripe, Status: common.TopUpStatusPending}
	require.NoError(t, topup.Insert())
	assert.Equal(t, http.StatusBadRequest, deliver("cs_wallet", completed, "paid", false))
	assert.Equal(t, http.StatusOK, deliver("cs_unrelated", completed, "paid", true))
	assert.Equal(t, http.StatusOK, deliver("cs_wallet", completed, "unpaid", true))
	require.NoError(t, db.First(&topup, topup.Id).Error)
	require.Equal(t, common.TopUpStatusPending, topup.Status)
	// A broken subscription lookup must not be treated as an absent subscription.
	require.NoError(t, db.Migrator().RenameTable("subscription_orders", "unavailable_orders"))
	assert.Equal(t, http.StatusServiceUnavailable, deliver("cs_wallet", completed, "paid", true))
	require.NoError(t, db.Migrator().RenameTable("unavailable_orders", "subscription_orders"))

	require.NoError(t, db.Exec("CREATE TRIGGER fail_credit BEFORE UPDATE OF quota ON users BEGIN SELECT RAISE(ABORT, 'credit failed'); END").Error)
	assert.Equal(t, http.StatusServiceUnavailable, deliver("cs_wallet", completed, "paid", true))
	require.NoError(t, db.First(&topup, topup.Id).Error)
	require.Equal(t, common.TopUpStatusPending, topup.Status)
	require.NoError(t, db.First(&u, u.Id).Error)
	assert.Equal(t, 7, u.Quota)
	require.NoError(t, db.Exec("DROP TRIGGER fail_credit").Error)
	assert.Equal(t, http.StatusOK, deliver("cs_wallet", completed, "paid", true))
	assert.Equal(t, http.StatusOK, deliver("cs_wallet", asyncPaid, "paid", true))
	require.NoError(t, db.First(&u, u.Id).Error)
	assert.Equal(t, 1000007, u.Quota)
	var logs int64
	require.NoError(t, db.Model(&model.Log{}).Where("user_id = ? AND type = ?", u.Id, model.LogTypeTopup).Count(&logs).Error)
	assert.Equal(t, int64(1), logs)

	sub := model.SubscriptionOrder{UserId: u.Id, PlanId: plan.Id, TradeNo: stripeTradeNo("cs_plan"), Money: 2, PaymentProvider: model.PaymentProviderStripe, PaymentMethod: model.PaymentMethodStripe, Status: common.TopUpStatusPending}
	require.NoError(t, sub.Insert())
	require.NoError(t, db.Exec("CREATE TRIGGER fail_plan BEFORE INSERT ON user_subscriptions BEGIN SELECT RAISE(ABORT, 'activation failed'); END").Error)
	assert.Equal(t, http.StatusServiceUnavailable, deliver("cs_plan", asyncPaid, "paid", true))
	require.NoError(t, db.First(&sub, sub.Id).Error)
	assert.Equal(t, common.TopUpStatusPending, sub.Status)
	require.NoError(t, db.Exec("DROP TRIGGER fail_plan").Error)
	for range 2 {
		assert.Equal(t, http.StatusOK, deliver("cs_plan", asyncPaid, "paid", true))
	}
	var count int64
	require.NoError(t, db.Model(&model.UserSubscription{}).Where("user_id = ? AND plan_id = ?", u.Id, plan.Id).Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

func TestEpayRSAModeCreatesOrdersServerSide(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupEpayCallbackTest(t)

	oldPrice, oldMin, oldQuota := operation_setting.Price, operation_setting.MinTopUp, common.QuotaPerUnit
	oldDiscounts := operation_setting.GetPaymentSetting().AmountDiscount
	oldRatio := common.TopupGroupRatio2JSONString()
	t.Cleanup(func() {
		operation_setting.Price, operation_setting.MinTopUp, common.QuotaPerUnit = oldPrice, oldMin, oldQuota
		operation_setting.GetPaymentSetting().AmountDiscount = oldDiscounts
		require.NoError(t, common.UpdateTopupGroupRatioByJSONString(oldRatio))
	})
	operation_setting.Price = 1
	operation_setting.MinTopUp = 1
	common.QuotaPerUnit = 500000
	operation_setting.GetPaymentSetting().AmountDiscount = nil
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"default":1}`))

	merchantPriv, merchantPub := newEpayRSAKeyPairForTest(t)
	platformPriv, platformPub := newEpayRSAKeyPairForTest(t)
	paymentSetting := operation_setting.GetPaymentSetting()
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeRSA
	paymentSetting.EpayMerchantPrivateKey = merchantPriv
	paymentSetting.EpayPlatformPublicKey = platformPub

	platformClient, err := epay.NewClient(&epay.Config{
		PartnerID:          "epay_id",
		SignType:           epay.SignTypeRSA,
		MerchantPrivateKey: platformPriv,
		PlatformPublicKey:  merchantPub,
	}, "https://pay.example.com")
	require.NoError(t, err)

	mode := "ok"
	var requestCount int
	var seenPath string
	var seenForm map[string]string
	const expectedJumpURL = "https://pay.example.com/pay/submit/202612310001/?from=epay"

	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount++
		seenPath = r.URL.Path
		if mode == "redirect" {
			http.Redirect(w, r, "https://attacker.example/api/pay/refund", http.StatusTemporaryRedirect)
			return
		}
		if mode == "drop" {
			if hijacker, ok := w.(http.Hijacker); ok {
				conn, _, hErr := hijacker.Hijack()
				if hErr == nil {
					_ = conn.Close()
					return
				}
			}
			return
		}
		require.NoError(t, r.ParseForm())
		seenForm = make(map[string]string, len(r.PostForm))
		for key := range r.PostForm {
			seenForm[key] = r.PostForm.Get(key)
		}
		verified, vErr := platformClient.Verify(seenForm)
		require.NoError(t, vErr)
		require.True(t, verified.VerifyStatus)
		assert.Equal(t, "jump", seenForm["method"])
		assert.NotEmpty(t, seenForm["clientip"])

		respFields := map[string]string{
			"code":     "0",
			"trade_no": "202612310001",
			"pay_type": "jump",
			"pay_info": expectedJumpURL,
		}
		switch mode {
		case "bad_code":
			respFields["code"] = "-1"
			respFields["msg"] = "gateway rejected"
		case "bad_pay_type":
			respFields["pay_type"] = "qrcode"
		case "bad_url":
			respFields["pay_info"] = "javascript:alert(1)"
		}

		signer := platformClient
		if mode == "bad_pid" {
			signer, err = epay.NewClient(&epay.Config{
				PartnerID:          "9999",
				SignType:           epay.SignTypeRSA,
				MerchantPrivateKey: platformPriv,
				PlatformPublicKey:  merchantPub,
			}, "https://pay.example.com")
			require.NoError(t, err)
		}
		signed, sErr := signer.SignParams(respFields)
		require.NoError(t, sErr)
		if mode == "bad_sig" {
			signed["sign"] = "invalid-signature"
		}
		payload, mErr := common.Marshal(signed)
		require.NoError(t, mErr)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
	}))
	defer gateway.Close()
	operation_setting.PayAddress = gateway.URL

	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.TopUp{}, &model.SubscriptionPlan{}, &model.SubscriptionOrder{}, &model.UserSubscription{}, &model.Log{}))
	user := model.User{Username: "epay_rsa_user", Group: "default", Quota: 0}
	require.NoError(t, db.Create(&user).Error)
	plan := model.SubscriptionPlan{Title: "Pro", PriceAmount: 19.9, Enabled: true, DurationUnit: "month", DurationValue: 1, TotalAmount: 1000}
	require.NoError(t, db.Create(&plan).Error)
	_ = model.PurgeSubscriptionPlanCache()

	callTopUp := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Set("id", user.Id)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/user/pay", strings.NewReader(`{"amount":2,"payment_method":"alipay"}`))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Request.RemoteAddr = "203.0.113.10:12345"
		RequestEpay(c)
		return rec
	}
	callSubscription := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Set("id", user.Id)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/subscription/epay/pay", strings.NewReader(fmt.Sprintf(`{"plan_id":%d,"payment_method":"alipay"}`, plan.Id)))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Request.RemoteAddr = "203.0.113.11:12345"
		SubscriptionRequestEpay(c)
		return rec
	}

	var payResp struct {
		Message string            `json:"message"`
		URL     string            `json:"url"`
		Data    map[string]string `json:"data"`
	}

	// Wallet top-up RSA checkout returns only the verified jump URL and empty params.
	rec := callTopUp()
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, epayRSACreatePath, seenPath)
	assert.Equal(t, "203.0.113.10", seenForm["clientip"])
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &payResp))
	assert.Equal(t, "success", payResp.Message)
	assert.Equal(t, expectedJumpURL, payResp.URL)
	assert.Empty(t, payResp.Data)
	var latestTopUp model.TopUp
	require.NoError(t, db.Last(&latestTopUp).Error)
	assert.Equal(t, common.TopUpStatusPending, latestTopUp.Status)

	// Subscription RSA checkout enforces the same server-side creation invariant.
	rec = callSubscription()
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, epayRSACreatePath, seenPath)
	assert.Equal(t, "203.0.113.11", seenForm["clientip"])
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &payResp))
	assert.Equal(t, "success", payResp.Message)
	assert.Equal(t, expectedJumpURL, payResp.URL)
	assert.Empty(t, payResp.Data)
	var latestSub model.SubscriptionOrder
	require.NoError(t, db.Last(&latestSub).Error)
	assert.Equal(t, common.TopUpStatusPending, latestSub.Status)

	// Definite gateway failures mark top-up orders failed and subscription orders expired.
	for _, failMode := range []string{"bad_sig", "bad_code", "bad_pay_type", "bad_url", "bad_pid", "redirect"} {
		t.Run("definite_failure/"+failMode, func(t *testing.T) {
			mode = failMode
			rec := callTopUp()
			assert.Contains(t, rec.Body.String(), `"message":"error"`)
			var failedTopUp model.TopUp
			require.NoError(t, db.Last(&failedTopUp).Error)
			assert.Equal(t, common.TopUpStatusFailed, failedTopUp.Status)

			rec = callSubscription()
			assert.Contains(t, rec.Body.String(), `"success":false`)
			var expiredSub model.SubscriptionOrder
			require.NoError(t, db.Last(&expiredSub).Error)
			assert.Equal(t, common.TopUpStatusExpired, expiredSub.Status)
		})
	}

	// Uncertain transport failures keep orders pending for reconciliation.
	mode = "drop"
	rec = callTopUp()
	assert.Contains(t, rec.Body.String(), `"message":"error"`)
	var droppedTopUp model.TopUp
	require.NoError(t, db.Last(&droppedTopUp).Error)
	assert.Equal(t, common.TopUpStatusPending, droppedTopUp.Status)

	rec = callSubscription()
	assert.Contains(t, rec.Body.String(), `"success":false`)
	var droppedSub model.SubscriptionOrder
	require.NoError(t, db.Last(&droppedSub).Error)
	assert.Equal(t, common.TopUpStatusPending, droppedSub.Status)

	// RequestEpay must refuse to call the remote gateway when compliance or Epay config is disabled.
	mode = "ok"
	beforeCount := requestCount
	paymentSetting.ComplianceConfirmed = false
	rec = callTopUp()
	assert.Contains(t, rec.Body.String(), `"message":"error"`)
	assert.Equal(t, beforeCount, requestCount)

	paymentSetting.ComplianceConfirmed = true
	operation_setting.PayMethods = nil
	rec = callTopUp()
	assert.Contains(t, rec.Body.String(), `"message":"error"`)
	assert.Equal(t, beforeCount, requestCount)
}

func TestEpayCallbacksRejectedWhenDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupEpayCallbackTest(t)

	merchantPriv, merchantPub := newEpayRSAKeyPairForTest(t)
	platformPriv, platformPub := newEpayRSAKeyPairForTest(t)
	paymentSetting := operation_setting.GetPaymentSetting()
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeRSA
	paymentSetting.EpayMerchantPrivateKey = merchantPriv
	paymentSetting.EpayPlatformPublicKey = platformPub

	platformClient, err := epay.NewClient(&epay.Config{
		PartnerID:          "epay_id",
		SignType:           epay.SignTypeRSA,
		MerchantPrivateKey: platformPriv,
		PlatformPublicKey:  merchantPub,
	}, "https://pay.example.com")
	require.NoError(t, err)
	validPaid, err := platformClient.SignParams(map[string]string{
		"type":         "alipay",
		"trade_no":     "G202612310001",
		"out_trade_no": "SUBUSR1NOabcdef",
		"name":         "SUB:Pro",
		"money":        "19.90",
		"trade_status": epay.StatusTradeSuccess,
	})
	require.NoError(t, err)

	cases := []struct {
		name    string
		disable func()
	}{
		{
			name: "pay methods cleared",
			disable: func() {
				paymentSetting.ComplianceConfirmed = true
				operation_setting.PayMethods = nil
			},
		},
		{
			name: "compliance unconfirmed",
			disable: func() {
				paymentSetting.ComplianceConfirmed = false
				operation_setting.PayMethods = []map[string]string{{"type": "alipay"}}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.disable()
			require.False(t, isEpayWebhookEnabled())
			// model.DB is nil from setupEpayCallbackTest; any attempt to settle fails.
			assertEpayCallbacksVerifyBeforeSettlement(t, []epayCallbackCase{
				{name: "valid paid callback rejected while disabled", params: validPaid, validPending: false},
			})
		})
	}
}
