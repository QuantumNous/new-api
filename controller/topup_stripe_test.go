package controller

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func signStripeWebhookPayload(payload, secret string, ts int64) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(fmt.Sprintf("%d.%s", ts, payload)))
	return fmt.Sprintf("t=%d,v1=%s", ts, hex.EncodeToString(mac.Sum(nil)))
}

func TestStripeWebhookRetryableErrorsAndIdempotency(t *testing.T) {
	confirmPaymentComplianceForTest(t)

	oldAPISecret := setting.StripeApiSecret
	oldWebhookSecret := setting.StripeWebhookSecret
	oldPriceID := setting.StripePriceId
	oldDB := model.DB
	oldLogDB := model.LOG_DB
	oldQuotaPerUnit := common.QuotaPerUnit

	const webhookSecret = "whsec_test_retry_policy"
	setting.StripeApiSecret = "sk_test_retry_policy"
	setting.StripeWebhookSecret = webhookSecret
	setting.StripePriceId = "price_test_retry_policy"
	common.QuotaPerUnit = 500000

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.TopUp{}, &model.SubscriptionOrder{}, &model.Log{}))
	model.DB = db
	model.LOG_DB = db

	t.Cleanup(func() {
		setting.StripeApiSecret = oldAPISecret
		setting.StripeWebhookSecret = oldWebhookSecret
		setting.StripePriceId = oldPriceID
		model.DB = oldDB
		model.LOG_DB = oldLogDB
		common.QuotaPerUnit = oldQuotaPerUnit
		if sqlDB, dbErr := db.DB(); dbErr == nil {
			require.NoError(t, sqlDB.Close())
		}
	})

	require.NoError(t, db.Create(&model.User{
		Id:       101,
		Username: "stripe_webhook_user",
		Quota:    0,
		Status:   common.UserStatusEnabled,
	}).Error)

	require.NoError(t, db.Create(&model.TopUp{
		UserId:          101,
		Amount:          10,
		Money:           10,
		TradeNo:         "ref_already_done",
		PaymentMethod:   model.PaymentMethodStripe,
		PaymentProvider: model.PaymentProviderStripe,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusSuccess,
	}).Error)

	require.NoError(t, db.Create(&model.TopUp{
		UserId:          101,
		Amount:          10,
		Money:           10,
		TradeNo:         "ref_pending_transient",
		PaymentMethod:   model.PaymentMethodStripe,
		PaymentProvider: model.PaymentProviderStripe,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusPending,
	}).Error)

	gin.SetMode(gin.TestMode)
	sendWebhook := func(payload string, sig string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodPost, "/api/stripe/webhook", strings.NewReader(payload))
		ctx.Request.Header.Set("Content-Type", "application/json")
		if sig != "" {
			ctx.Request.Header.Set("Stripe-Signature", sig)
		}
		StripeWebhook(ctx)
		return recorder
	}

	now := time.Now().Unix()

	t.Run("invalid signature returns 400", func(t *testing.T) {
		payload := `{"id":"evt_bad_sig","type":"checkout.session.completed","data":{"object":{"client_reference_id":"ref_already_done","status":"complete","payment_status":"paid"}}}`
		rec := sendWebhook(payload, "t=12345,v1=deadbeef")
		assert.Equal(t, http.StatusBadRequest, rec.Code)
	})

	t.Run("already processed order returns 200 idempotently", func(t *testing.T) {
		payload := `{"id":"evt_dup","type":"checkout.session.completed","data":{"object":{"client_reference_id":"ref_already_done","customer":"cus_1","status":"complete","payment_status":"paid","amount_total":1000,"currency":"usd"}}}`
		rec := sendWebhook(payload, signStripeWebhookPayload(payload, webhookSecret, now))
		assert.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("transient DB error during fulfillment returns 500", func(t *testing.T) {
		require.NoError(t, db.Callback().Update().Before("gorm:update").Register("stripe-test:fail-update", func(tx *gorm.DB) {
			tx.AddError(errors.New("transient database write error"))
		}))
		defer func() {
			require.NoError(t, db.Callback().Update().Remove("stripe-test:fail-update"))
		}()

		payload := `{"id":"evt_transient","type":"checkout.session.completed","data":{"object":{"client_reference_id":"ref_pending_transient","customer":"cus_1","status":"complete","payment_status":"paid","amount_total":1000,"currency":"usd"}}}`
		rec := sendWebhook(payload, signStripeWebhookPayload(payload, webhookSecret, now))
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
	})

	t.Run("transient DB error on subscription order lookup returns 500", func(t *testing.T) {
		require.NoError(t, db.Callback().Query().Before("gorm:query").Register("stripe-test:fail-sub-query", func(tx *gorm.DB) {
			if tx.Statement == nil {
				return
			}
			if _, ok := tx.Statement.Dest.(*model.SubscriptionOrder); ok {
				tx.AddError(errors.New("lock wait timeout exceeded"))
			}
		}))
		defer func() {
			require.NoError(t, db.Callback().Query().Remove("stripe-test:fail-sub-query"))
		}()

		completePayload := `{"id":"evt_sub_transient","type":"checkout.session.completed","data":{"object":{"client_reference_id":"sub_transient_only","customer":"cus_1","status":"complete","payment_status":"paid","amount_total":1000,"currency":"usd"}}}`
		rec := sendWebhook(completePayload, signStripeWebhookPayload(completePayload, webhookSecret, now))
		assert.Equal(t, http.StatusInternalServerError, rec.Code)

		expirePayload := `{"id":"evt_sub_expire_transient","type":"checkout.session.expired","data":{"object":{"client_reference_id":"sub_transient_only","status":"expired"}}}`
		rec = sendWebhook(expirePayload, signStripeWebhookPayload(expirePayload, webhookSecret, now))
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
	})

	t.Run("async payment failed does not overwrite succeeded order", func(t *testing.T) {
		payload := `{"id":"evt_async_fail_done","type":"checkout.session.async_payment_failed","data":{"object":{"client_reference_id":"ref_already_done"}}}`
		rec := sendWebhook(payload, signStripeWebhookPayload(payload, webhookSecret, now))
		assert.Equal(t, http.StatusOK, rec.Code)

		var topUp model.TopUp
		require.NoError(t, db.Where("trade_no = ?", "ref_already_done").First(&topUp).Error)
		assert.Equal(t, common.TopUpStatusSuccess, topUp.Status)
	})

	t.Run("transient DB error on async payment failed lookup returns 500", func(t *testing.T) {
		require.NoError(t, db.Callback().Query().Before("gorm:query").Register("stripe-test:fail-async-query", func(tx *gorm.DB) {
			if tx.Statement == nil {
				return
			}
			if _, ok := tx.Statement.Dest.(*model.TopUp); ok {
				tx.AddError(errors.New("lock wait timeout exceeded"))
			}
		}))
		defer func() {
			require.NoError(t, db.Callback().Query().Remove("stripe-test:fail-async-query"))
		}()

		payload := `{"id":"evt_async_fail_query","type":"checkout.session.async_payment_failed","data":{"object":{"client_reference_id":"ref_pending_transient"}}}`
		rec := sendWebhook(payload, signStripeWebhookPayload(payload, webhookSecret, now))
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
	})

	t.Run("transient DB error during async payment failed returns 500", func(t *testing.T) {
		require.NoError(t, db.Callback().Update().Before("gorm:update").Register("stripe-test:fail-async-update", func(tx *gorm.DB) {
			tx.AddError(errors.New("transient database write error"))
		}))
		defer func() {
			require.NoError(t, db.Callback().Update().Remove("stripe-test:fail-async-update"))
		}()

		payload := `{"id":"evt_async_fail","type":"checkout.session.async_payment_failed","data":{"object":{"client_reference_id":"ref_pending_transient"}}}`
		rec := sendWebhook(payload, signStripeWebhookPayload(payload, webhookSecret, now))
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
	})
}
