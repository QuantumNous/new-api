package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/wechatpay"
	"github.com/QuantumNous/new-api/setting"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

// WechatPayPayRequest creates a Native payment order. Amount is the top-up
// amount in whole CNY yuan; the backend derives the WeChat Pay amount in cents
// and the credited quota, never trusting frontend-derived money values.
type WechatPayPayRequest struct {
	Amount        int64  `json:"amount"`
	PaymentMethod string `json:"payment_method"`
}

// wechatPayTradeNo builds the merchant order number for a Native payment:
// 6-32 characters of digits and letters, unique per millisecond plus a random
// suffix.
func wechatPayTradeNo(userId int) string {
	return fmt.Sprintf("WP%dT%d%s", userId, time.Now().UnixMilli(), common.GetRandomString(6))
}

// RequestWechatPayPay creates a pending top-up order and a WeChat Pay Native
// payment order, returning the QR code link and the order number.
func RequestWechatPayPay(c *gin.Context) {
	var req WechatPayPayRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	if req.PaymentMethod != model.PaymentMethodWechatPay {
		paymentError(c, common.NewMessage("Unsupported payment channel"))
		return
	}
	if !isWechatPayTopUpEnabled() {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}
	if req.Amount < int64(setting.WechatPayMinTopUp) {
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": setting.WechatPayMinTopUp}))
		return
	}

	id := c.GetInt("id")
	group, err := model.GetUserGroup(id, true)
	if err != nil {
		paymentError(c, common.NewMessage("Failed to get the user group"))
		return
	}
	// The credited quota is guantou coins: one yuan credits one coin times
	// the pricing group's recharge multiplier. It and the user's wallet
	// ceiling are validated server-side before any order exists, then stored
	// on the order so settlement credits exactly what the checkout quoted
	// even if the multiplier changes before payment completes. req.Amount is
	// bounded by this check, so the cents conversion below cannot overflow
	// int64.
	creditedQuota, err := validateCreditedQuota(decimal.NewFromInt(req.Amount).
		Mul(decimal.NewFromFloat(getTopupGroupRatio(group))))
	if err == nil {
		err = model.ValidateTopUpQuotaCapacity(id, creditedQuota)
	}
	if err != nil {
		paymentError(c, err)
		return
	}
	// Snapshot the wallet balance so the billing history can show the
	// before/after balances even after the user spends quota while the
	// order is pending. Read from the DB, not the possibly stale cache.
	quotaBefore, err := model.GetUserQuota(id, true)
	if err != nil {
		paymentError(c, common.NewMessage("Failed to create order"))
		return
	}

	client, err := service.NewWechatPayClient()
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("wechatpay client unavailable user_id=%d error=%q", id, err.Error()))
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}

	tradeNo := wechatPayTradeNo(id)
	topUp := &model.TopUp{
		UserId:          id,
		Amount:          req.Amount * 100, // stored in cents, integer-safe
		Money:           float64(req.Amount),
		CreditedQuota:   int64(creditedQuota),
		QuotaBefore:     int64(quotaBefore),
		TradeNo:         tradeNo,
		PaymentMethod:   model.PaymentMethodWechatPay,
		PaymentProvider: model.PaymentProviderWechatPay,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusPending,
	}
	if err := topUp.Insert(); err != nil {
		logger.LogError(c.Request.Context(), common.LogText("wechatpay failed to create top-up order user_id=%d trade_no=%s amount=%d error=%q", id, tradeNo, req.Amount, err.Error()))
		paymentError(c, common.NewMessage("Failed to create order"))
		return
	}

	// All fields sent to WeChat Pay come from server-side configuration and
	// the stored order, never from the frontend.
	codeURL, requestID, err := client.NativePrepay(c.Request.Context(), &wechatpay.NativePrepayRequest{
		Appid:       setting.WechatPayAppId,
		Mchid:       setting.WechatPayMchId,
		Description: fmt.Sprintf("Account top-up: %d CNY", req.Amount),
		OutTradeNo:  tradeNo,
		TimeExpire:  time.Now().Add(service.WechatPayOrderLifetime).Format(time.RFC3339),
		NotifyUrl:   setting.WechatPayNotifyUrl,
		Amount:      wechatpay.AmountInfo{Total: topUp.Amount, Currency: "CNY"},
	})
	if err != nil {
		if ex, ok := wechatpay.AsApiException(err); ok {
			// Definitive rejection: log the Request-ID for support and mark
			// the local order failed so it is not swept forever.
			logger.LogError(c.Request.Context(), common.LogText("wechatpay native prepay rejected user_id=%d trade_no=%s status=%d code=%s request_id=%s", id, tradeNo, ex.StatusCode, ex.ErrorCode, ex.RequestID))
			if ex.StatusCode >= 400 && ex.StatusCode < 500 {
				if markErr := model.UpdatePendingTopUpStatus(tradeNo, model.PaymentProviderWechatPay, common.TopUpStatusFailed); markErr != nil {
					logger.LogError(c.Request.Context(), common.LogText("wechatpay failed to mark rejected order failed trade_no=%s error=%q", tradeNo, markErr.Error()))
				}
			}
		} else {
			// The request outcome is undetermined (timeout / network): the
			// local order stays pending and the sweep converges it via query.
			logger.LogWarn(c.Request.Context(), common.LogText("wechatpay native prepay undetermined user_id=%d trade_no=%s error=%q", id, tradeNo, err.Error()))
		}
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}

	logger.LogInfo(c.Request.Context(), common.LogText("wechatpay order created user_id=%d trade_no=%s amount_cents=%d code_url=%q request_id=%s", id, tradeNo, topUp.Amount, codeURL, requestID))
	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data": gin.H{
			"trade_no":    tradeNo,
			"code_url":    codeURL,
			"time_expire": topUp.CreateTime + int64(service.WechatPayOrderLifetime/time.Second),
		},
	})
}

// GetWechatPayOrderStatus converges the user's own order with WeChat Pay and
// returns its status. Frontend polling calls this until the order succeeds or
// expires.
func GetWechatPayOrderStatus(c *gin.Context) {
	tradeNo := c.Query("trade_no")
	if tradeNo == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	id := c.GetInt("id")
	topUp := model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil || topUp.UserId != id {
		common.ApiErrorT(c, "Top-up order does not exist")
		return
	}
	status, err := service.SyncWechatPayOrder(c.Request.Context(), tradeNo)
	if err != nil {
		logger.LogWarn(c.Request.Context(), common.LogText("wechatpay status query unsettled user_id=%d trade_no=%s error=%q", id, tradeNo, err.Error()))
	}
	common.ApiSuccess(c, gin.H{"status": status, "trade_no": tradeNo})
}

// WechatPayNotify is the payment success callback endpoint. It must stay free
// of login checks: WeChat Pay retries it until it receives 200/204 for a
// verified notification, or 4xx/5xx when verification fails.
func WechatPayNotify(c *gin.Context) {
	if !isWechatPayWebhookEnabled() {
		logger.LogWarn(c.Request.Context(), common.LogText("wechatpay notify rejected reason=channel_disabled path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		c.JSON(http.StatusForbidden, gin.H{"code": "FAIL", "message": "channel disabled"})
		return
	}
	client, err := service.NewWechatPayClient()
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("wechatpay notify client unavailable path=%q error=%q", c.Request.RequestURI, err.Error()))
		c.JSON(http.StatusInternalServerError, gin.H{"code": "FAIL", "message": "client unavailable"})
		return
	}
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("wechatpay notify failed to read body path=%q error=%q", c.Request.RequestURI, err.Error()))
		c.JSON(http.StatusBadRequest, gin.H{"code": "FAIL", "message": "bad request"})
		return
	}

	// Signature probe traffic (WECHATPAY/SIGNTEST/ prefix) is verified like
	// any other callback and rejected here when the signature is invalid.
	notification, err := client.ParseNotification(c.Request.Header, body)
	if err != nil {
		logger.LogWarn(c.Request.Context(), common.LogText("wechatpay notify verification failed path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		c.JSON(http.StatusUnauthorized, gin.H{"code": "FAIL", "message": "signature verification failed"})
		return
	}

	if notification.EventType != "TRANSACTION.SUCCESS" {
		logger.LogInfo(c.Request.Context(), common.LogText("wechatpay notify ignored event id=%s event_type=%s", notification.ID, notification.EventType))
		c.Status(http.StatusOK)
		return
	}
	transaction := notification.Transaction
	if transaction.TradeState != "SUCCESS" {
		logger.LogInfo(c.Request.Context(), common.LogText("wechatpay notify ignored state id=%s out_trade_no=%s trade_state=%s", notification.ID, transaction.OutTradeNo, transaction.TradeState))
		c.Status(http.StatusOK)
		return
	}
	// Verify the payment belongs to this merchant before touching any order.
	if transaction.Mchid != setting.WechatPayMchId || transaction.Appid != setting.WechatPayAppId {
		logger.LogWarn(c.Request.Context(), common.LogText("wechatpay notify merchant mismatch id=%s out_trade_no=%s mchid=%s appid=%s", notification.ID, transaction.OutTradeNo, transaction.Mchid, transaction.Appid))
		c.Status(http.StatusOK)
		return
	}

	// Answer the callback first (the spec wants an answer within 5 seconds),
	// then settle the order asynchronously. Duplicate callbacks answer 200
	// again; the sweep converges any order the asynchronous step cannot.
	c.Status(http.StatusOK)
	go settleWechatPayNotification(transaction)
}

// settleWechatPayNotification credits the order from a verified notification.
// It runs after the HTTP answer, so its latency cannot make WeChat Pay retry
// the callback; RechargeWechatPay stays idempotent under duplicates.
func settleWechatPayNotification(transaction *wechatpay.TransactionNotification) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// In-process lock is an optimization only; correctness (single credit) is
	// guaranteed by the row lock inside RechargeWechatPay.
	LockOrder(transaction.OutTradeNo)
	defer UnlockOrder(transaction.OutTradeNo)

	alreadyDone, rechargeErr := model.RechargeWechatPay(transaction.OutTradeNo, transaction.TransactionID, transaction.Amount.Total, "")
	if rechargeErr != nil {
		switch {
		case errors.Is(rechargeErr, model.ErrTopUpNotFound):
			logger.LogWarn(ctx, common.LogText("wechatpay settle order not found out_trade_no=%s transaction_id=%s", transaction.OutTradeNo, transaction.TransactionID))
		case errors.Is(rechargeErr, model.ErrTopUpAmountMismatch):
			// Paid amount does not match the stored order: human attention
			// required, never credit.
			logger.LogError(ctx, common.LogText("wechatpay settle amount mismatch out_trade_no=%s transaction_id=%s paid_cents=%d", transaction.OutTradeNo, transaction.TransactionID, transaction.Amount.Total))
		default:
			logger.LogError(ctx, common.LogText("wechatpay settle processing failed out_trade_no=%s transaction_id=%s error=%q", transaction.OutTradeNo, transaction.TransactionID, rechargeErr.Error()))
		}
		return
	}
	if alreadyDone {
		logger.LogInfo(ctx, common.LogText("wechatpay duplicate notify ignored out_trade_no=%s transaction_id=%s", transaction.OutTradeNo, transaction.TransactionID))
	} else {
		logger.LogInfo(ctx, common.LogText("wechatpay notify settled out_trade_no=%s transaction_id=%s", transaction.OutTradeNo, transaction.TransactionID))
	}
}
