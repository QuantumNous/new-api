package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/maas"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/stripe/stripe-go/v81"
	"github.com/stripe/stripe-go/v81/checkout/session"
	"github.com/stripe/stripe-go/v81/webhook"
	"github.com/thanhpk/randstr"
	"gorm.io/gorm"
)

var stripeAdaptor = &StripeAdaptor{}

// StripePayRequest represents a payment request for Stripe checkout.
type StripePayRequest struct {
	// Amount is the quantity of units to purchase.
	Amount int64 `json:"amount"`
	// PaymentMethod specifies the payment method (e.g., "stripe").
	PaymentMethod string `json:"payment_method"`
	// SuccessURL is the optional custom URL to redirect after successful payment.
	// If empty, defaults to the server's console log page.
	SuccessURL string `json:"success_url,omitempty"`
	// CancelURL is the optional custom URL to redirect when payment is canceled.
	// If empty, defaults to the server's console topup page.
	CancelURL string `json:"cancel_url,omitempty"`
}

type StripeAdaptor struct {
}

func (*StripeAdaptor) RequestAmount(c *gin.Context, req *StripePayRequest) {
	if req.Amount < getStripeMinTopup() {
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": getStripeMinTopup()}))
		return
	}
	if req.Amount > 10000 {
		paymentError(c, common.NewMessage("Top-up amount cannot exceed {{max}}", map[string]any{"max": 10000}))
		return
	}
	id := c.GetInt("id")
	group, err := model.GetUserGroup(id, true)
	if err != nil {
		paymentError(c, common.NewMessage("Failed to get the user group"))
		return
	}
	if rejectInvalidCreditedQuota(c, id, getStripeCreditedQuota(req.Amount, group)) {
		return
	}
	payMoney := getStripePayMoney(float64(req.Amount), group)
	if payMoney <= 0.01 {
		paymentError(c, common.NewMessage("Payment amount is too low"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "success", "data": strconv.FormatFloat(payMoney, 'f', 2, 64)})
}

func (*StripeAdaptor) RequestPay(c *gin.Context, req *StripePayRequest) {
	if req.PaymentMethod != model.PaymentMethodStripe {
		paymentError(c, common.NewMessage("Unsupported payment channel"))
		return
	}
	if req.Amount < getStripeMinTopup() {
		common.ApiErrorStatus(c, http.StatusOK, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": getStripeMinTopup()}), gin.H{"data": 10})
		return
	}
	if req.Amount > 10000 {
		common.ApiErrorStatus(c, http.StatusOK, common.NewMessage("Top-up amount cannot exceed {{max}}", map[string]any{"max": 10000}), gin.H{"data": 10})
		return
	}

	if req.SuccessURL != "" && common.ValidateRedirectURL(req.SuccessURL) != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Payment success redirect URL is not in the trusted domain list"), gin.H{"data": ""})
		return
	}

	if req.CancelURL != "" && common.ValidateRedirectURL(req.CancelURL) != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Payment cancel redirect URL is not in the trusted domain list"), gin.H{"data": ""})
		return
	}

	id := c.GetInt("id")
	user, err := model.GetUserById(id, false)
	if err != nil || user == nil {
		paymentError(c, common.NewMessage("User does not exist"))
		return
	}
	chargedMoney := GetChargedAmount(float64(req.Amount), *user)
	if rejectInvalidCreditedQuota(c, id,
		decimal.NewFromFloat(chargedMoney).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
	) {
		return
	}

	reference := fmt.Sprintf("new-api-ref-%d-%d-%s", user.Id, time.Now().UnixMilli(), randstr.String(4))
	referenceId := "ref_" + common.Sha1([]byte(reference))

	payLink, err := genStripeLink(referenceId, user.StripeCustomer, user.Email, req.Amount, req.SuccessURL, req.CancelURL)
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Stripe failed to create Checkout Session user_id=%d trade_no=%s amount=%d error=%q", id, referenceId, req.Amount, err.Error()))
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}

	topUp := &model.TopUp{
		UserId:          id,
		Amount:          req.Amount,
		Money:           chargedMoney,
		TradeNo:         referenceId,
		PaymentMethod:   model.PaymentMethodStripe,
		PaymentProvider: model.PaymentProviderStripe,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusPending,
	}
	err = topUp.Insert()
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Stripe failed to create top-up order user_id=%d trade_no=%s amount=%d error=%q", id, referenceId, req.Amount, err.Error()))
		paymentError(c, common.NewMessage("Failed to create order"))
		return
	}
	logger.LogInfo(c.Request.Context(), common.LogText("Stripe top-up order created user_id=%d trade_no=%s amount=%d money=%.2f", id, referenceId, req.Amount, chargedMoney))
	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data": gin.H{
			"pay_link": payLink,
		},
	})
}

func RequestStripeAmount(c *gin.Context) {
	var req StripePayRequest
	err := c.ShouldBindJSON(&req)
	if err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	stripeAdaptor.RequestAmount(c, &req)
}

func RequestStripePay(c *gin.Context) {
	var req StripePayRequest
	err := c.ShouldBindJSON(&req)
	if err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	stripeAdaptor.RequestPay(c, &req)
}

func StripeWebhook(c *gin.Context) {
	ctx := c.Request.Context()
	if !isStripeWebhookEnabled() {
		logger.LogWarn(ctx, common.LogText("Stripe webhook rejected reason=webhook_disabled path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		c.AbortWithStatus(http.StatusForbidden)
		return
	}

	payload, err := io.ReadAll(c.Request.Body)
	if err != nil {
		logger.LogError(ctx, common.LogText("Stripe webhook failed to read request body path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}

	signature := c.GetHeader("Stripe-Signature")
	logger.LogInfo(ctx, common.LogText("Stripe webhook received request path=%q client_ip=%s signature=%q body=%q", c.Request.RequestURI, c.ClientIP(), signature, string(payload)))
	event, err := webhook.ConstructEventWithOptions(payload, signature, setting.StripeWebhookSecret, webhook.ConstructEventOptions{
		IgnoreAPIVersionMismatch: true,
	})

	if err != nil {
		logger.LogWarn(ctx, common.LogText("Stripe webhook signature verification failed path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}

	callerIp := c.ClientIP()
	logger.LogInfo(ctx, common.LogText("Stripe webhook signature verified event_type=%s client_ip=%s path=%q", string(event.Type), callerIp, c.Request.RequestURI))
	var handleErr error
	switch event.Type {
	case stripe.EventTypeCheckoutSessionCompleted:
		handleErr = sessionCompleted(ctx, event, callerIp)
	case stripe.EventTypeCheckoutSessionExpired:
		handleErr = sessionExpired(ctx, event)
	case stripe.EventTypeCheckoutSessionAsyncPaymentSucceeded:
		handleErr = sessionAsyncPaymentSucceeded(ctx, event, callerIp)
	case stripe.EventTypeCheckoutSessionAsyncPaymentFailed:
		handleErr = sessionAsyncPaymentFailed(ctx, event, callerIp)
	default:
		logger.LogInfo(ctx, common.LogText("Stripe webhook ignored event event_type=%s client_ip=%s", string(event.Type), callerIp))
	}
	if handleErr != nil {
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}

	c.Status(http.StatusOK)
}

func sessionCompleted(ctx context.Context, event stripe.Event, callerIp string) error {
	customerId := event.GetObjectValue("customer")
	referenceId := event.GetObjectValue("client_reference_id")
	status := event.GetObjectValue("status")
	if "complete" != status {
		logger.LogWarn(ctx, common.LogText("Stripe checkout.completed has unexpected status, ignored trade_no=%s status=%s client_ip=%s", referenceId, status, callerIp))
		return nil
	}

	paymentStatus := event.GetObjectValue("payment_status")
	if paymentStatus != "paid" {
		logger.LogInfo(ctx, common.LogText("Stripe Checkout payment not completed, waiting for async result trade_no=%s payment_status=%s client_ip=%s", referenceId, paymentStatus, callerIp))
		return nil
	}

	return fulfillOrder(ctx, event, referenceId, customerId, callerIp)
}

// sessionAsyncPaymentSucceeded handles delayed payment methods (bank transfer, SEPA, etc.)
// that confirm payment after the checkout session completes.
func sessionAsyncPaymentSucceeded(ctx context.Context, event stripe.Event, callerIp string) error {
	customerId := event.GetObjectValue("customer")
	referenceId := event.GetObjectValue("client_reference_id")
	logger.LogInfo(ctx, common.LogText("Stripe async payment succeeded trade_no=%s client_ip=%s", referenceId, callerIp))

	return fulfillOrder(ctx, event, referenceId, customerId, callerIp)
}

// sessionAsyncPaymentFailed marks orders as failed when delayed payment methods
// ultimately fail (e.g. bank transfer not received, SEPA rejected).
func sessionAsyncPaymentFailed(ctx context.Context, event stripe.Event, callerIp string) error {
	referenceId := event.GetObjectValue("client_reference_id")
	logger.LogWarn(ctx, common.LogText("Stripe async payment failed trade_no=%s client_ip=%s", referenceId, callerIp))

	if len(referenceId) == 0 {
		logger.LogWarn(ctx, common.LogText("Stripe async payment failed event missing order number client_ip=%s", callerIp))
		return nil
	}

	LockOrder(referenceId)
	defer UnlockOrder(referenceId)

	if model.DB == nil {
		return errors.New("database not initialized")
	}

	err := model.UpdatePendingTopUpStatus(referenceId, model.PaymentProviderStripe, common.TopUpStatusFailed)
	if errors.Is(err, model.ErrTopUpNotFound) {
		logger.LogWarn(ctx, common.LogText("Stripe async payment failed but local order not found trade_no=%s client_ip=%s", referenceId, callerIp))
		return nil
	}
	if errors.Is(err, model.ErrPaymentMethodMismatch) {
		logger.LogWarn(ctx, common.LogText("Stripe async payment failed but order payment gateway mismatch trade_no=%s client_ip=%s", referenceId, callerIp))
		return nil
	}
	if errors.Is(err, model.ErrTopUpStatusInvalid) {
		logger.LogInfo(ctx, common.LogText("Stripe async payment failed but order not pending, ignored trade_no=%s client_ip=%s", referenceId, callerIp))
		return nil
	}
	if err != nil {
		logger.LogError(ctx, common.LogText("Stripe failed to mark top-up order as failed trade_no=%s client_ip=%s error=%q", referenceId, callerIp, err.Error()))
		return err
	}
	logger.LogInfo(ctx, common.LogText("Stripe top-up order marked as failed trade_no=%s client_ip=%s", referenceId, callerIp))
	return nil
}

// fulfillOrder is the shared logic for crediting quota after payment is confirmed.
func fulfillOrder(ctx context.Context, event stripe.Event, referenceId string, customerId string, callerIp string) error {
	if event.Data != nil && event.Data.Object != nil {
		if meta, ok := event.Data.Object["metadata"].(map[string]any); ok {
			if rawOrgID, ok := meta["maas_org_id"].(string); ok {
				if maasOrgPublicID := strings.TrimSpace(rawOrgID); maasOrgPublicID != "" {
					return fulfillMaaSStripeDeposit(ctx, event, maasOrgPublicID, referenceId, callerIp)
				}
			}
		}
	}

	if len(referenceId) == 0 {
		logger.LogWarn(ctx, common.LogText("Stripe order completion missing order number client_ip=%s", callerIp))
		return nil
	}

	LockOrder(referenceId)
	defer UnlockOrder(referenceId)
	payload := map[string]any{
		"customer":     customerId,
		"amount_total": event.GetObjectValue("amount_total"),
		"currency":     strings.ToUpper(event.GetObjectValue("currency")),
		"event_type":   string(event.Type),
	}
	if err := model.CompleteSubscriptionOrder(referenceId, common.GetJsonString(payload), model.PaymentProviderStripe, ""); err == nil {
		logger.LogInfo(ctx, common.LogText("Stripe subscription order processed trade_no=%s event_type=%s client_ip=%s", referenceId, string(event.Type), callerIp))
		return nil
	} else if !errors.Is(err, model.ErrSubscriptionOrderNotFound) {
		logger.LogError(ctx, common.LogText("Stripe subscription order processing failed trade_no=%s event_type=%s client_ip=%s error=%q", referenceId, string(event.Type), callerIp, err.Error()))
		if errors.Is(err, model.ErrSubscriptionOrderStatusInvalid) || errors.Is(err, model.ErrPaymentMethodMismatch) {
			return nil
		}
		return err
	}

	err := model.Recharge(referenceId, customerId, callerIp)
	if err != nil {
		if model.DB == nil {
			logger.LogError(ctx, common.LogText("Stripe top-up processing failed trade_no=%s event_type=%s client_ip=%s error=%q", referenceId, string(event.Type), callerIp, err.Error()))
			return err
		}
		var existing model.TopUp
		lookupErr := model.DB.Where("trade_no = ?", referenceId).First(&existing).Error
		if lookupErr != nil {
			if errors.Is(lookupErr, gorm.ErrRecordNotFound) {
				logger.LogWarn(ctx, common.LogText("Stripe top-up order not found trade_no=%s event_type=%s client_ip=%s", referenceId, string(event.Type), callerIp))
				return nil
			}
			logger.LogError(ctx, common.LogText("Stripe top-up processing failed trade_no=%s event_type=%s client_ip=%s error=%q", referenceId, string(event.Type), callerIp, err.Error()))
			return err
		}
		if existing.PaymentProvider != model.PaymentProviderStripe {
			logger.LogWarn(ctx, common.LogText("Stripe top-up order payment gateway mismatch trade_no=%s payment_provider=%s client_ip=%s", referenceId, existing.PaymentProvider, callerIp))
			return nil
		}
		if existing.Status == common.TopUpStatusSuccess {
			logger.LogInfo(ctx, common.LogText("Stripe top-up order already processed, ignored duplicate webhook trade_no=%s event_type=%s client_ip=%s", referenceId, string(event.Type), callerIp))
			return nil
		}
		if existing.Status != common.TopUpStatusPending {
			logger.LogWarn(ctx, common.LogText("Stripe top-up order not pending, ignored trade_no=%s status=%s event_type=%s client_ip=%s", referenceId, existing.Status, string(event.Type), callerIp))
			return nil
		}
		logger.LogError(ctx, common.LogText("Stripe top-up processing failed trade_no=%s event_type=%s client_ip=%s error=%q", referenceId, string(event.Type), callerIp, err.Error()))
		return err
	}

	total, _ := strconv.ParseFloat(event.GetObjectValue("amount_total"), 64)
	currency := strings.ToUpper(event.GetObjectValue("currency"))
	logger.LogInfo(ctx, common.LogText("Stripe top-up succeeded trade_no=%s amount_total=%.2f currency=%s event_type=%s client_ip=%s", referenceId, total/100, currency, string(event.Type), callerIp))
	return nil
}

func fulfillMaaSStripeDeposit(ctx context.Context, event stripe.Event, maasOrgPublicID string, referenceId string, callerIp string) error {
	if model.DB == nil {
		return errors.New("database not initialized")
	}

	eventID := strings.TrimSpace(event.ID)
	if eventID == "" {
		logger.LogWarn(ctx, common.LogText("Stripe MaaS org deposit missing event id org_public_id=%s client_ip=%s", maasOrgPublicID, callerIp))
		return nil
	}

	sessionID := strings.TrimSpace(event.GetObjectValue("id"))
	providerOrderID := strings.TrimSpace(referenceId)
	if providerOrderID == "" {
		providerOrderID = sessionID
	}
	businessKey := "stripe:" + eventID
	if sessionID != "" && len("stripe:session:"+sessionID) <= 128 {
		businessKey = "stripe:session:" + sessionID
	}

	currency := strings.ToUpper(strings.TrimSpace(event.GetObjectValue("currency")))
	amountTotalRaw := strings.TrimSpace(event.GetObjectValue("amount_total"))
	auditPayload := common.GetJsonString(map[string]any{
		"maas_org_id":  maasOrgPublicID,
		"session_id":   sessionID,
		"reference_id": referenceId,
		"amount_total": amountTotalRaw,
		"currency":     currency,
		"event_type":   string(event.Type),
	})

	ledgerSvc := maas.NewLedgerService(model.DB, nil)
	recordRejected := func(orgID, amountQuota int64, sourceAmount, reason string) error {
		if _, recErr := ledgerSvc.RecordRejectedPaymentEvent(ctx, maas.RecordRejectedPaymentEventInput{
			Provider:        "stripe",
			ProviderEventID: eventID,
			ProviderOrderID: providerOrderID,
			OrganizationID:  orgID,
			EventType:       string(event.Type),
			AmountQuota:     amountQuota,
			Currency:        currency,
			SourceAmount:    sourceAmount,
			Payload:         auditPayload,
			State:           maas.PaymentEventStateFailed,
			ErrorMessage:    reason,
		}); recErr != nil {
			logger.LogError(ctx, common.LogText("Stripe MaaS org deposit failed to persist rejected payment event org_public_id=%s event_id=%s client_ip=%s error=%q", maasOrgPublicID, eventID, callerIp, recErr.Error()))
			return recErr
		}
		return nil
	}

	var org maas.Organization
	if err := model.DB.WithContext(ctx).
		Where("public_id = ?", maasOrgPublicID).
		First(&org).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			reason := fmt.Sprintf("organization %s not found", maasOrgPublicID)
			logger.LogWarn(ctx, common.LogText("Stripe MaaS org deposit rejected: active organization not found org_public_id=%s event_id=%s client_ip=%s", maasOrgPublicID, eventID, callerIp))
			return recordRejected(0, 0, amountTotalRaw, reason)
		}
		logger.LogError(ctx, common.LogText("Stripe MaaS org lookup failed org_public_id=%s event_id=%s client_ip=%s error=%q", maasOrgPublicID, eventID, callerIp, err.Error()))
		return err
	}
	if org.Status != maas.StatusActive {
		reason := fmt.Sprintf("organization %s is not active (status=%s)", maasOrgPublicID, org.Status)
		logger.LogWarn(ctx, common.LogText("Stripe MaaS org deposit rejected: organization inactive org_public_id=%s org_id=%d status=%s event_id=%s client_ip=%s", maasOrgPublicID, org.ID, org.Status, eventID, callerIp))
		return recordRejected(org.ID, 0, amountTotalRaw, reason)
	}

	if currency != "USD" {
		reason := fmt.Sprintf("unsupported currency %q: only USD is supported", currency)
		logger.LogWarn(ctx, common.LogText("Stripe MaaS org deposit rejected: unsupported currency=%q org_public_id=%s org_id=%d event_id=%s client_ip=%s", currency, maasOrgPublicID, org.ID, eventID, callerIp))
		return recordRejected(org.ID, 0, amountTotalRaw, reason)
	}

	amountTotalCents, err := decimal.NewFromString(amountTotalRaw)
	if err != nil || !amountTotalCents.IsPositive() {
		reason := fmt.Sprintf("invalid amount_total %q", amountTotalRaw)
		logger.LogWarn(ctx, common.LogText("Stripe MaaS org deposit rejected: invalid amount_total=%q org_public_id=%s org_id=%d event_id=%s client_ip=%s", amountTotalRaw, maasOrgPublicID, org.ID, eventID, callerIp))
		return recordRejected(org.ID, 0, amountTotalRaw, reason)
	}

	sourceAmountDec := amountTotalCents.Div(decimal.NewFromInt(100))
	sourceAmountStr := sourceAmountDec.StringFixed(2)
	quotaDec := sourceAmountDec.Mul(decimal.NewFromFloat(common.QuotaPerUnit))
	quota, err := common.WalletQuotaFromDecimalStrict(quotaDec)
	if err != nil || quota <= 0 {
		reason := fmt.Sprintf("quota conversion failed for amount_total=%s: %v", amountTotalRaw, err)
		logger.LogError(ctx, common.LogText("Stripe MaaS org deposit quota conversion failed org_public_id=%s org_id=%d event_id=%s amount_total=%s error=%v", maasOrgPublicID, org.ID, eventID, amountTotalRaw, err))
		return recordRejected(org.ID, 0, sourceAmountStr, reason)
	}

	_, err = ledgerSvc.Deposit(ctx, maas.DepositInput{
		OrganizationID:  org.ID,
		BusinessKey:     businessKey,
		AmountQuota:     int64(quota),
		Currency:        currency,
		SourceAmount:    sourceAmountStr,
		ChargeRef:       providerOrderID,
		Provider:        "stripe",
		ProviderEventID: eventID,
		ProviderOrderID: providerOrderID,
		EventType:       string(event.Type),
		Payload:         auditPayload,
	})
	if err != nil {
		if errors.Is(err, maas.ErrBillingIntentMismatch) || errors.Is(err, maas.ErrInvalidInput) {
			logger.LogWarn(ctx, common.LogText("Stripe MaaS org deposit rejected org_public_id=%s org_id=%d event_id=%s client_ip=%s error=%q", maasOrgPublicID, org.ID, eventID, callerIp, err.Error()))
			return recordRejected(org.ID, int64(quota), sourceAmountStr, err.Error())
		}
		logger.LogError(ctx, common.LogText("Stripe MaaS org deposit failed org_public_id=%s org_id=%d event_id=%s client_ip=%s error=%q", maasOrgPublicID, org.ID, eventID, callerIp, err.Error()))
		return err
	}

	logger.LogInfo(ctx, common.LogText("Stripe MaaS org deposit succeeded org_public_id=%s org_id=%d event_id=%s order_id=%s quota=%d source_amount=%s currency=%s client_ip=%s", maasOrgPublicID, org.ID, eventID, providerOrderID, quota, sourceAmountStr, currency, callerIp))
	return nil
}

func sessionExpired(ctx context.Context, event stripe.Event) error {
	referenceId := event.GetObjectValue("client_reference_id")
	status := event.GetObjectValue("status")
	if "expired" != status {
		logger.LogWarn(ctx, common.LogText("Stripe checkout.expired has unexpected status, ignored trade_no=%s status=%s", referenceId, status))
		return nil
	}

	if len(referenceId) == 0 {
		logger.LogWarn(ctx, common.LogText("Stripe checkout.expired missing order number"))
		return nil
	}

	// Subscription order expiration
	LockOrder(referenceId)
	defer UnlockOrder(referenceId)
	if err := model.ExpireSubscriptionOrder(referenceId, model.PaymentProviderStripe); err == nil {
		logger.LogInfo(ctx, common.LogText("Stripe subscription order expired trade_no=%s", referenceId))
		return nil
	} else if !errors.Is(err, model.ErrSubscriptionOrderNotFound) {
		logger.LogError(ctx, common.LogText("Stripe subscription order expiry processing failed trade_no=%s error=%q", referenceId, err.Error()))
		if errors.Is(err, model.ErrPaymentMethodMismatch) {
			return nil
		}
		return err
	}

	err := model.UpdatePendingTopUpStatus(referenceId, model.PaymentProviderStripe, common.TopUpStatusExpired)
	if errors.Is(err, model.ErrTopUpNotFound) {
		logger.LogWarn(ctx, common.LogText("Stripe top-up order not found, cannot mark as expired trade_no=%s", referenceId))
		return nil
	}
	if errors.Is(err, model.ErrTopUpStatusInvalid) || errors.Is(err, model.ErrPaymentMethodMismatch) {
		logger.LogInfo(ctx, common.LogText("Stripe top-up order not pending for expiry, ignored trade_no=%s error=%q", referenceId, err.Error()))
		return nil
	}
	if err != nil {
		logger.LogError(ctx, common.LogText("Stripe top-up order expiry processing failed trade_no=%s error=%q", referenceId, err.Error()))
		return err
	}

	logger.LogInfo(ctx, common.LogText("Stripe top-up order expired trade_no=%s", referenceId))
	return nil
}

// genStripeLink generates a Stripe Checkout session URL for payment.
// It creates a new checkout session with the specified parameters and returns the payment URL.
//
// Parameters:
//   - referenceId: unique reference identifier for the transaction
//   - customerId: existing Stripe customer ID (empty string if new customer)
//   - email: customer email address for new customer creation
//   - amount: quantity of units to purchase
//   - successURL: custom URL to redirect after successful payment (empty for default)
//   - cancelURL: custom URL to redirect when payment is canceled (empty for default)
//
// Returns the checkout session URL or an error if the session creation fails.
func genStripeLink(referenceId string, customerId string, email string, amount int64, successURL string, cancelURL string) (string, error) {
	if !strings.HasPrefix(setting.StripeApiSecret, "sk_") && !strings.HasPrefix(setting.StripeApiSecret, "rk_") {
		return "", errors.New("invalid Stripe API key")
	}

	stripe.Key = setting.StripeApiSecret

	// Use custom URLs if provided, otherwise use defaults
	if successURL == "" {
		successURL = paymentReturnPath("/usage-logs")
	}
	if cancelURL == "" {
		cancelURL = paymentReturnPath("/wallet")
	}

	params := &stripe.CheckoutSessionParams{
		ClientReferenceID: stripe.String(referenceId),
		SuccessURL:        stripe.String(successURL),
		CancelURL:         stripe.String(cancelURL),
		LineItems: []*stripe.CheckoutSessionLineItemParams{
			{
				Price:    stripe.String(setting.StripePriceId),
				Quantity: stripe.Int64(amount),
			},
		},
		Mode:                stripe.String(string(stripe.CheckoutSessionModePayment)),
		AllowPromotionCodes: stripe.Bool(setting.StripePromotionCodesEnabled),
	}

	if "" == customerId {
		if "" != email {
			params.CustomerEmail = stripe.String(email)
		}

		params.CustomerCreation = stripe.String(string(stripe.CheckoutSessionCustomerCreationAlways))
	} else {
		params.Customer = stripe.String(customerId)
	}

	result, err := session.New(params)
	if err != nil {
		return "", err
	}

	return result.URL, nil
}

// CreateMaaSOrgStripeCheckoutSession creates a Stripe Checkout Session for a MaaS organization
// deposit, tagging session metadata with {"maas_org_id": orgPublicID} so the Stripe webhook
// credits the organization's MaaS ledger account on payment completion.
func CreateMaaSOrgStripeCheckoutSession(ctx context.Context, orgPublicID, orgName string, actorUserID int, amountUSD float64, successURL, cancelURL string) (string, string, error) {
	orgPublicID = strings.TrimSpace(orgPublicID)
	minAmountUSD := 0.50
	if setting.StripeMinTopUp > 0 && float64(setting.StripeMinTopUp) > minAmountUSD {
		minAmountUSD = float64(setting.StripeMinTopUp)
	}
	if orgPublicID == "" || math.IsNaN(amountUSD) || math.IsInf(amountUSD, 0) || amountUSD < minAmountUSD {
		return "", "", maas.ErrInvalidInput
	}

	centsDec := decimal.NewFromFloat(amountUSD).Mul(decimal.NewFromInt(100)).Round(0)
	if centsDec.LessThan(decimal.NewFromInt(50)) || centsDec.GreaterThan(decimal.NewFromInt(100_000_000)) {
		return "", "", maas.ErrInvalidInput
	}
	amountCents := centsDec.IntPart()

	// Ensure the deposited USD amount converts safely to MaaS wallet quota.
	sourceAmountDec := decimal.NewFromInt(amountCents).Div(decimal.NewFromInt(100))
	quotaDec := sourceAmountDec.Mul(decimal.NewFromFloat(common.QuotaPerUnit))
	if quota, err := common.WalletQuotaFromDecimalStrict(quotaDec); err != nil || quota <= 0 {
		return "", "", maas.ErrInvalidInput
	}

	successURL = strings.TrimSpace(successURL)
	cancelURL = strings.TrimSpace(cancelURL)
	if successURL != "" && common.ValidateRedirectURL(successURL) != nil {
		return "", "", maas.ErrInvalidInput
	}
	if cancelURL != "" && common.ValidateRedirectURL(cancelURL) != nil {
		return "", "", maas.ErrInvalidInput
	}
	if successURL == "" {
		successURL = paymentReturnPath("/maas")
	}
	if cancelURL == "" {
		cancelURL = paymentReturnPath("/maas")
	}

	stripeSecret := setting.StripeApiSecret
	if !strings.HasPrefix(stripeSecret, "sk_") && !strings.HasPrefix(stripeSecret, "rk_") {
		return "", "", fmt.Errorf("%w: stripe api key not configured", maas.ErrMaaSUnavailable)
	}

	reference := fmt.Sprintf("maas-org-%s-%d-%s", orgPublicID, time.Now().UnixMilli(), randstr.String(4))
	referenceID := "maas_" + common.Sha1([]byte(reference))

	productName := "MaaS Organization Credit"
	if trimmedName := strings.TrimSpace(orgName); trimmedName != "" {
		productName = fmt.Sprintf("MaaS Organization Credit (%s)", trimmedName)
	}

	params := &stripe.CheckoutSessionParams{
		ClientReferenceID: stripe.String(referenceID),
		SuccessURL:        stripe.String(successURL),
		CancelURL:         stripe.String(cancelURL),
		Mode:              stripe.String(string(stripe.CheckoutSessionModePayment)),
		Metadata: map[string]string{
			"maas_org_id": orgPublicID,
		},
		LineItems: []*stripe.CheckoutSessionLineItemParams{
			{
				PriceData: &stripe.CheckoutSessionLineItemPriceDataParams{
					Currency:   stripe.String("usd"),
					UnitAmount: stripe.Int64(amountCents),
					ProductData: &stripe.CheckoutSessionLineItemPriceDataProductDataParams{
						Name: stripe.String(productName),
					},
				},
				Quantity: stripe.Int64(1),
			},
		},
		AllowPromotionCodes: stripe.Bool(setting.StripePromotionCodesEnabled),
	}

	if actorUserID > 0 && model.DB != nil {
		if user, err := model.GetUserById(actorUserID, false); err == nil && user != nil {
			if user.StripeCustomer != "" {
				params.Customer = stripe.String(user.StripeCustomer)
			} else if user.Email != "" {
				params.CustomerEmail = stripe.String(user.Email)
				params.CustomerCreation = stripe.String(string(stripe.CheckoutSessionCustomerCreationAlways))
			}
		}
	}

	client := &session.Client{
		B:   stripe.GetBackend(stripe.APIBackend),
		Key: stripeSecret,
	}
	result, err := client.New(params)
	if err != nil {
		logger.LogError(ctx, common.LogText("Stripe failed to create MaaS org Checkout Session org_public_id=%s actor_user_id=%d amount_cents=%d error=%q", orgPublicID, actorUserID, amountCents, err.Error()))
		return "", "", fmt.Errorf("%w: failed to create stripe checkout session", maas.ErrMaaSUnavailable)
	}

	logger.LogInfo(ctx, common.LogText("Stripe MaaS org Checkout Session created org_public_id=%s actor_user_id=%d session_id=%s amount_cents=%d", orgPublicID, actorUserID, result.ID, amountCents))
	return result.URL, result.ID, nil
}

func GetChargedAmount(count float64, user model.User) float64 {
	topUpGroupRatio := common.GetTopupGroupRatio(user.Group)
	if topUpGroupRatio == 0 {
		topUpGroupRatio = 1
	}

	return count * topUpGroupRatio
}

func getStripeCreditedQuota(amount int64, group string) decimal.Decimal {
	topUpGroupRatio := common.GetTopupGroupRatio(group)
	if topUpGroupRatio == 0 {
		topUpGroupRatio = 1
	}
	return decimal.NewFromInt(amount).
		Mul(decimal.NewFromFloat(topUpGroupRatio)).
		Mul(decimal.NewFromFloat(common.QuotaPerUnit))
}

func getStripePayMoney(amount float64, group string) float64 {
	originalAmount := amount
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		amount = amount / common.QuotaPerUnit
	}
	// Using float64 for monetary calculations is acceptable here due to the small amounts involved
	topupGroupRatio := common.GetTopupGroupRatio(group)
	if topupGroupRatio == 0 {
		topupGroupRatio = 1
	}
	// apply optional preset discount by the original request amount (if configured), default 1.0
	discount := 1.0
	if ds, ok := operation_setting.GetPaymentSetting().AmountDiscount[int(originalAmount)]; ok {
		if ds > 0 {
			discount = ds
		}
	}
	payMoney := amount * setting.StripeUnitPrice * topupGroupRatio * discount
	return payMoney
}

func getStripeMinTopup() int64 {
	minTopup := setting.StripeMinTopUp
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		minTopup = minTopup * int(common.QuotaPerUnit)
	}
	return int64(minTopup)
}
