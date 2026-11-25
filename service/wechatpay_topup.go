package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/wechatpay"
	"github.com/QuantumNous/new-api/setting"
)

// WechatPayOrderLifetime is how long a Native payment order stays payable
// after creation. The same value is passed as time_expire when the order is
// created and used by the sweep to close overdue orders.
const WechatPayOrderLifetime = 15 * time.Minute

const (
	wechatPaySweepInterval      = time.Minute
	wechatPaySweepBatchLimit    = 200
	wechatPaySweepGraceSeconds  = int64(45) // give a fresh order time to be paid before querying it
	wechatPaySweepWindowSeconds = int64(2 * 60 * 60)
)

// IsWechatPayChannelConfigured reports whether every credential the WeChat Pay
// channel needs is present and the notify URL has the required shape.
func IsWechatPayChannelConfigured() bool {
	if !setting.WechatPayEnabled {
		return false
	}
	if strings.TrimSpace(setting.WechatPayMchId) == "" ||
		strings.TrimSpace(setting.WechatPayAppId) == "" ||
		strings.TrimSpace(setting.WechatPayApiV3Key) == "" ||
		strings.TrimSpace(setting.WechatPayMchSerialNo) == "" ||
		strings.TrimSpace(setting.WechatPayMchPrivateKeyPath) == "" ||
		strings.TrimSpace(setting.WechatPayPublicKeyId) == "" ||
		strings.TrimSpace(setting.WechatPayPublicKeyPath) == "" {
		return false
	}
	if setting.WechatPayMinTopUp < 1 || setting.WechatPayQuotaPerYuan < 1 {
		return false
	}
	return wechatpay.ValidateNotifyURL(setting.WechatPayNotifyUrl) == nil
}

// NewWechatPayClient builds a WeChat Pay client from the channel settings.
func NewWechatPayClient() (*wechatpay.Client, error) {
	if !IsWechatPayChannelConfigured() {
		return nil, errors.New("wechatpay channel is not configured")
	}
	config, err := wechatpay.LoadMchConfig(
		setting.WechatPayMchId,
		setting.WechatPayMchSerialNo,
		setting.WechatPayMchPrivateKeyPath,
		setting.WechatPayPublicKeyId,
		setting.WechatPayPublicKeyPath,
	)
	if err != nil {
		return nil, err
	}
	return wechatpay.NewClient(config, setting.WechatPayApiV3Key), nil
}

// SyncWechatPayOrder converges one pending WeChat Pay order with the WeChat
// Pay side:
//   - SUCCESS: credits the order exactly once (RechargeWechatPay is idempotent),
//   - NOTPAY past the payment deadline: closes the order at WeChat Pay and
//     marks it expired locally (a payment racing the close is re-queried and
//     handled as SUCCESS),
//   - CLOSED: marks the local order expired,
//   - query errors (network / 5xx): the local order stays pending and a later
//     sweep or callback converges it.
//
// The returned status is one of the common.TopUpStatus* values.
func SyncWechatPayOrder(ctx context.Context, tradeNo string) (string, error) {
	client, err := NewWechatPayClient()
	if err != nil {
		return common.TopUpStatusPending, err
	}
	topUp := model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil {
		return "", model.ErrTopUpNotFound
	}
	if topUp.PaymentProvider != model.PaymentProviderWechatPay {
		return "", model.ErrPaymentMethodMismatch
	}
	if topUp.Status == common.TopUpStatusSuccess {
		return common.TopUpStatusSuccess, nil
	}

	order, requestID, err := client.QueryOrderByOutTradeNo(ctx, tradeNo)
	if err != nil {
		if ex, ok := wechatpay.AsApiException(err); ok && ex.StatusCode == http.StatusNotFound {
			// WeChat Pay has no record of this order number: the prepay never
			// reached it, so the local pending row can no longer be paid.
			logger.LogWarn(ctx, common.LogText("wechatpay sweep order missing at wechatpay trade_no=%s request_id=%s", tradeNo, ex.RequestID))
			if markErr := model.UpdatePendingTopUpStatus(tradeNo, model.PaymentProviderWechatPay, common.TopUpStatusExpired); markErr != nil {
				logger.LogError(ctx, common.LogText("wechatpay sweep failed to mark missing order expired trade_no=%s error=%q", tradeNo, markErr.Error()))
			}
			return common.TopUpStatusExpired, nil
		}
		// Network failure or server error: the result is undetermined, keep
		// the order pending and converge on the next sweep.
		return common.TopUpStatusPending, err
	}

	// The query response must belong to this merchant and appid before any
	// local order is touched.
	if order.Mchid != setting.WechatPayMchId || order.Appid != setting.WechatPayAppId {
		logger.LogWarn(ctx, common.LogText("wechatpay order query identity mismatch trade_no=%s mchid=%s appid=%s request_id=%s", tradeNo, order.Mchid, order.Appid, requestID))
		return common.TopUpStatusPending, nil
	}

	switch order.TradeState {
	case "SUCCESS":
		alreadyDone, rechargeErr := model.RechargeWechatPay(tradeNo, order.TransactionID, order.Amount.Total, "")
		if rechargeErr != nil {
			logger.LogError(ctx, common.LogText("wechatpay order query succeeded but recharge failed trade_no=%s transaction_id=%s request_id=%s error=%q", tradeNo, order.TransactionID, requestID, rechargeErr.Error()))
			return common.TopUpStatusPending, rechargeErr
		}
		if alreadyDone {
			logger.LogInfo(ctx, common.LogText("wechatpay duplicate settle ignored trade_no=%s transaction_id=%s request_id=%s", tradeNo, order.TransactionID, requestID))
		} else {
			logger.LogInfo(ctx, common.LogText("wechatpay settled via order query trade_no=%s transaction_id=%s request_id=%s", tradeNo, order.TransactionID, requestID))
		}
		return common.TopUpStatusSuccess, nil
	case "NOTPAY":
		expireAt := topUp.CreateTime + int64(WechatPayOrderLifetime/time.Second)
		if common.GetTimestamp() <= expireAt {
			return common.TopUpStatusPending, nil
		}
		// The user may have paid between the query above and the close below;
		// WeChat Pay rejects the close then, so re-query once to converge.
		closeRequestID, closeErr := client.CloseOrder(ctx, tradeNo)
		if closeErr != nil {
			if reorder, reRequestID, reqErr := client.QueryOrderByOutTradeNo(ctx, tradeNo); reqErr == nil && reorder.TradeState == "SUCCESS" {
				_, rechargeErr := model.RechargeWechatPay(tradeNo, reorder.TransactionID, reorder.Amount.Total, "")
				if rechargeErr != nil {
					logger.LogError(ctx, common.LogText("wechatpay paid during close but recharge failed trade_no=%s transaction_id=%s request_id=%s error=%q", tradeNo, reorder.TransactionID, reRequestID, rechargeErr.Error()))
					return common.TopUpStatusPending, rechargeErr
				}
				return common.TopUpStatusSuccess, nil
			}
			logger.LogWarn(ctx, common.LogText("wechatpay close failed trade_no=%s request_id=%s error=%q", tradeNo, closeRequestID, closeErr.Error()))
			return common.TopUpStatusPending, closeErr
		}
		if markErr := model.UpdatePendingTopUpStatus(tradeNo, model.PaymentProviderWechatPay, common.TopUpStatusExpired); markErr != nil {
			logger.LogError(ctx, common.LogText("wechatpay failed to mark closed order expired trade_no=%s error=%q", tradeNo, markErr.Error()))
		}
		logger.LogInfo(ctx, common.LogText("wechatpay order closed after expiry trade_no=%s request_id=%s", tradeNo, closeRequestID))
		return common.TopUpStatusExpired, nil
	case "CLOSED":
		if markErr := model.UpdatePendingTopUpStatus(tradeNo, model.PaymentProviderWechatPay, common.TopUpStatusExpired); markErr != nil {
			logger.LogError(ctx, common.LogText("wechatpay failed to mark closed order expired trade_no=%s error=%q", tradeNo, markErr.Error()))
		}
		return common.TopUpStatusExpired, nil
	default:
		// REFUND and anything else are outside the first-release scope
		// (no refund flow yet); keep the local state untouched.
		logger.LogWarn(ctx, common.LogText("wechatpay order in unexpected state trade_no=%s trade_state=%s desc=%q", tradeNo, order.TradeState, order.TradeStateDesc))
		return fmt.Sprintf("wechatpay_%s", order.TradeState), nil
	}
}

// StartWechatPayOrderSweep periodically converges pending WeChat Pay orders
// whose callback never arrived. Only the master instance runs the sweep.
func StartWechatPayOrderSweep() {
	if !common.IsMasterNode {
		return
	}
	go func() {
		sweepWechatPayOrders()
		ticker := time.NewTicker(wechatPaySweepInterval)
		defer ticker.Stop()
		for range ticker.C {
			sweepWechatPayOrders()
		}
	}()
}

func sweepWechatPayOrders() {
	if !IsWechatPayChannelConfigured() {
		return
	}
	now := common.GetTimestamp()
	orders, err := model.ListPendingWechatPayTopUps(now-wechatPaySweepWindowSeconds, now-wechatPaySweepGraceSeconds, wechatPaySweepBatchLimit)
	if err != nil {
		common.SysError(common.LogText("wechatpay sweep failed to list pending orders: %s", err.Error()))
		return
	}
	for _, order := range orders {
		if _, err := SyncWechatPayOrder(context.Background(), order.TradeNo); err != nil {
			common.SysLog(common.LogText("wechatpay sweep order unsettled trade_no=%s error=%q", order.TradeNo, err.Error()))
		}
	}
}
