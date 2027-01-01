package controller

import (
	"errors"
	"math"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

// RequestEstimate is the nominal first-attempt reservation, before wallet
// optimizations. It neither locks a channel nor promises a settlement price.
type RequestEstimate struct {
	Quota    int    `json:"quota"`
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
	Model    string `json:"model"`
	Group    string `json:"group"`
}

func EstimateRequest(c *gin.Context, headerAvailable func(string) bool) (*RequestEstimate, int) {
	if !common.GetContextKeyBool(c, constant.ContextKeyRequestEstimate) || c.GetInt("channel_id") == 0 {
		return nil, http.StatusBadRequest
	}
	_, endpoint := c.Get(jsplugin.ContextKeyPinnedEndpoint)
	if !endpoint && c.Request.Method == http.MethodPost && (c.Request.URL.Path == "/v1/images/generations" || c.Request.URL.Path == "/v1/images/edits") {
		steps, record, ingressErr := requestplugin.Ingress(c, types.RelayFormatOpenAIImage)
		if ingressErr != nil {
			return nil, ingressErr.StatusCode
		}
		request, err := helper.GetAndValidateRequest(c, types.RelayFormatOpenAIImage)
		if err != nil {
			return nil, http.StatusBadRequest
		}
		info, err := relaycommon.GenRelayInfo(c, types.RelayFormatOpenAIImage, request, nil)
		if err != nil {
			return nil, http.StatusBadRequest
		}
		info.SetRequestPluginIngress(steps, record)
		info.BillingRequestInput = &billingexpr.RequestInput{HeaderAvailable: headerAvailable}
		quota, apiErr := relay.EstimateImageQuota(c, info)
		if apiErr != nil {
			if errors.Is(apiErr, billingexpr.ErrHeaderUnavailable) {
				return nil, http.StatusUnprocessableEntity
			}
			return nil, apiErr.StatusCode
		}
		return nominalEstimate(info, quota)
	}
	info, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
	if err != nil {
		return nil, http.StatusBadRequest
	}
	if endpoint {
		info.OriginModelName = c.GetString("resolved_task_model")
		info.BillingRequestInput = &billingexpr.RequestInput{HeaderAvailable: headerAvailable}
	}
	info.Action = c.GetString("task_action")
	// The legacy remix handler can switch credentials outside the distributor.
	// Plugin-declared origin tasks have already passed its ownership checks.
	if info.Action == constant.TaskActionRemix || info.OriginTaskID != "" ||
		(strings.Contains(c.Request.URL.Path, "/v1/videos/") && strings.HasSuffix(c.Request.URL.Path, "/remix")) {
		return nil, http.StatusUnprocessableEntity
	}
	if taskErr := relay.ApplyOriginTaskAffinity(c, info); taskErr != nil {
		return nil, taskErr.StatusCode
	}
	changed, ingressErr := prepareTaskIngress(c, info)
	if ingressErr != nil {
		return nil, ingressErr.StatusCode
	}
	if changed {
		if taskErr := middleware.RefreshTaskPluginRequest(c); taskErr != nil {
			return nil, taskErr.StatusCode
		}
	}
	quota, taskErr := relay.EstimateTaskQuota(c, info)
	if taskErr != nil {
		return nil, taskErr.StatusCode
	}
	return nominalEstimate(info, quota)
}

func nominalEstimate(info *relaycommon.RelayInfo, quota int) (*RequestEstimate, int) {
	if info.QuotaClamp != nil || quota < 0 || common.QuotaPerUnit <= 0 || math.IsNaN(common.QuotaPerUnit) || math.IsInf(common.QuotaPerUnit, 0) {
		return nil, http.StatusBadRequest
	}
	quota, err := service.EstimatePreConsumeQuota(info, quota)
	if err != nil {
		return nil, http.StatusInternalServerError
	}
	// DivRound counts fractional places. Allow for leading zeros so even
	// a single quota unit retains the normal division precision.
	unit := decimal.NewFromFloat(common.QuotaPerUnit)
	precision := int32(decimal.DivisionPrecision) + max(0, int32(unit.NumDigits())+unit.Exponent()-1)
	amount := decimal.NewFromInt(int64(quota)).DivRound(unit, precision)
	return &RequestEstimate{
		Quota: quota, Amount: amount.String(),
		Currency: "USD", Model: info.OriginModelName, Group: info.UsingGroup,
	}, http.StatusOK
}
