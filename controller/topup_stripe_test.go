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
	"github.com/QuantumNous/new-api/ext/maas"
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

func TestStripeWebhookMaaSDepositCurrencyAndAudit(t *testing.T) {
	confirmPaymentComplianceForTest(t)

	oldAPISecret := setting.StripeApiSecret
	oldWebhookSecret := setting.StripeWebhookSecret
	oldPriceID := setting.StripePriceId
	oldDB := model.DB
	oldLogDB := model.LOG_DB
	oldQuotaPerUnit := common.QuotaPerUnit

	const webhookSecret = "whsec_test_maas_deposit"
	setting.StripeApiSecret = "sk_test_maas_deposit"
	setting.StripeWebhookSecret = webhookSecret
	setting.StripePriceId = "price_test_maas_deposit"
	common.QuotaPerUnit = 500000

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, maas.MigrateMaaS(db))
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

	now := time.Now().Unix()
	activeOrg := maas.Organization{
		PublicID:    "org_stripe_active_1",
		Name:        "Active MaaS Org",
		OwnerUserID: 201,
		Status:      maas.StatusActive,
		Version:     1,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	require.NoError(t, db.Create(&activeOrg).Error)

	suspendedOrg := maas.Organization{
		PublicID:    "org_stripe_suspended_1",
		Name:        "Suspended MaaS Org",
		OwnerUserID: 202,
		Status:      maas.StatusSuspended,
		Version:     1,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	require.NoError(t, db.Create(&suspendedOrg).Error)

	gin.SetMode(gin.TestMode)
	sendWebhook := func(payload string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodPost, "/api/stripe/webhook", strings.NewReader(payload))
		ctx.Request.Header.Set("Content-Type", "application/json")
		ctx.Request.Header.Set("Stripe-Signature", signStripeWebhookPayload(payload, webhookSecret, now))
		StripeWebhook(ctx)
		return recorder
	}

	t.Run("non-USD currency rejected and audited in PaymentEvent", func(t *testing.T) {
		payload := `{"id":"evt_maas_eur_1","type":"checkout.session.completed","data":{"object":{"id":"cs_maas_eur_1","status":"complete","payment_status":"paid","amount_total":1000,"currency":"eur","metadata":{"maas_org_id":"org_stripe_active_1"}}}}`
		rec := sendWebhook(payload)
		assert.Equal(t, http.StatusOK, rec.Code)

		var pe maas.PaymentEvent
		require.NoError(t, db.Where("provider = ? AND provider_event_id = ?", "stripe", "evt_maas_eur_1").First(&pe).Error)
		assert.Equal(t, maas.PaymentEventStateFailed, pe.State)
		assert.Equal(t, activeOrg.ID, pe.OrganizationID)
		assert.Equal(t, "EUR", pe.Currency)
		assert.Equal(t, "cs_maas_eur_1", pe.ProviderOrderID)
		assert.Contains(t, pe.ErrorMessage, "only USD is supported")

		var acctCount int64
		require.NoError(t, db.Model(&maas.BillingAccount{}).Where("organization_id = ?", activeOrg.ID).Count(&acctCount).Error)
		assert.Equal(t, int64(0), acctCount)
	})

	t.Run("inactive and missing orgs rejected and audited in PaymentEvent", func(t *testing.T) {
		inactivePayload := `{"id":"evt_maas_inactive_1","type":"checkout.session.completed","data":{"object":{"id":"cs_maas_inactive_1","status":"complete","payment_status":"paid","amount_total":1000,"currency":"usd","metadata":{"maas_org_id":"org_stripe_suspended_1"}}}}`
		rec := sendWebhook(inactivePayload)
		assert.Equal(t, http.StatusOK, rec.Code)

		var peInactive maas.PaymentEvent
		require.NoError(t, db.Where("provider = ? AND provider_event_id = ?", "stripe", "evt_maas_inactive_1").First(&peInactive).Error)
		assert.Equal(t, maas.PaymentEventStateFailed, peInactive.State)
		assert.Equal(t, suspendedOrg.ID, peInactive.OrganizationID)
		assert.Equal(t, "cs_maas_inactive_1", peInactive.ProviderOrderID)

		missingPayload := `{"id":"evt_maas_missing_1","type":"checkout.session.completed","data":{"object":{"id":"cs_maas_missing_1","status":"complete","payment_status":"paid","amount_total":1000,"currency":"usd","metadata":{"maas_org_id":"org_does_not_exist"}}}}`
		rec = sendWebhook(missingPayload)
		assert.Equal(t, http.StatusOK, rec.Code)

		var peMissing maas.PaymentEvent
		require.NoError(t, db.Where("provider = ? AND provider_event_id = ?", "stripe", "evt_maas_missing_1").First(&peMissing).Error)
		assert.Equal(t, maas.PaymentEventStateFailed, peMissing.State)
		assert.Equal(t, int64(0), peMissing.OrganizationID)
		assert.Equal(t, "cs_maas_missing_1", peMissing.ProviderOrderID)
	})

	t.Run("valid USD deposit credits account with session id fallback and deduplicates across events", func(t *testing.T) {
		payload1 := `{"id":"evt_maas_usd_1","type":"checkout.session.completed","data":{"object":{"id":"cs_maas_usd_1","status":"complete","payment_status":"paid","amount_total":1000,"currency":"usd","metadata":{"maas_org_id":"org_stripe_active_1"}}}}`
		rec := sendWebhook(payload1)
		assert.Equal(t, http.StatusOK, rec.Code)

		var acct maas.BillingAccount
		require.NoError(t, db.Where("organization_id = ?", activeOrg.ID).First(&acct).Error)
		assert.Equal(t, int64(5_000_000), acct.AvailableQuota)

		var pe maas.PaymentEvent
		require.NoError(t, db.Where("provider = ? AND provider_event_id = ?", "stripe", "evt_maas_usd_1").First(&pe).Error)
		assert.Equal(t, maas.PaymentEventStateApplied, pe.State)
		assert.Equal(t, "cs_maas_usd_1", pe.ProviderOrderID)

		// Second webhook for the same Checkout Session ID with a different event ID must not double-credit.
		payload2 := `{"id":"evt_maas_usd_2","type":"checkout.session.async_payment_succeeded","data":{"object":{"id":"cs_maas_usd_1","status":"complete","payment_status":"paid","amount_total":1000,"currency":"usd","metadata":{"maas_org_id":"org_stripe_active_1"}}}}`
		rec = sendWebhook(payload2)
		assert.Equal(t, http.StatusOK, rec.Code)

		var acctAfter maas.BillingAccount
		require.NoError(t, db.Where("organization_id = ?", activeOrg.ID).First(&acctAfter).Error)
		assert.Equal(t, int64(5_000_000), acctAfter.AvailableQuota)
	})
}
