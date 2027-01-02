package relay

import (
	"cmp"
	"errors"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relay/channel/advancedcustom"
	"github.com/QuantumNous/new-api/relay/channel/vertex"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
)

func requestTokenMeta(c *gin.Context, info *relaycommon.RelayInfo) (*types.TokenCountMeta, error) {
	if request, ok := info.Request.(*dto.OpenAIResponsesRequest); ok {
		return request.GetTokenCountMetaNoCopy(), nil
	}
	req, ok := info.Request.(*dto.GeneralOpenAIRequest)
	if !ok {
		return info.Request.GetTokenCountMeta(), nil
	}
	channelType := info.GetChannelType()
	if channelType == 0 && c != nil {
		channelType = common.GetContextKeyInt(c, constant.ContextKeyChannelType)
	}
	switch channelType {
	case constant.ChannelTypeGemini, constant.ChannelTypeVertexAi, constant.ChannelTypeAdvancedCustom, constant.ChannelTypeTaskPlugin:
	default:
		return req.GetTokenCountMeta(), nil
	}
	// Billing precedes the first attempt. Resolve its settings without resetting
	// the original request, retry state or conversion history.
	target := &relaycommon.RelayInfo{
		OriginModelName: cmp.Or(info.OriginModelName, req.Model),
		RelayMode:       info.RelayMode,
		RequestURLPath:  info.RequestURLPath,
	}
	if info.GetChannelType() != 0 {
		channel := *info.ChannelMeta
		target.ChannelMeta = &channel
	} else {
		target.InitChannelMeta(c)
	}
	if target.UsePassThroughBody() || chatUsesResponses(target) {
		return req.GetTokenCountMeta(), nil
	}
	switch channelType {
	case constant.ChannelTypeGemini:
		return req.GetGeminiTokenCountMeta()
	case constant.ChannelTypeAdvancedCustom, constant.ChannelTypeTaskPlugin:
		if channelType == constant.ChannelTypeTaskPlugin && target.ApiType != constant.APITypeProviderPlugin {
			return req.GetTokenCountMeta(), nil
		}
		route, matched := advancedcustom.MatchRoute(c, target)
		if matched && strings.TrimSpace(route.Converter) == relayconvert.ConverterOpenAIChatToGeminiContent {
			return req.GetGeminiTokenCountMeta()
		}
	case constant.ChannelTypeVertexAi:
		target.UpstreamModelName = cmp.Or(target.UpstreamModelName, target.OriginModelName)
		if c != nil {
			if err := helper.ModelMappedHelper(c, target, nil); err != nil {
				return nil, err
			}
		}
		var adaptor vertex.Adaptor
		adaptor.Init(target)
		if adaptor.RequestMode == vertex.RequestModeGemini {
			return req.GetGeminiTokenCountMeta()
		}
	}
	return info.Request.GetTokenCountMeta(), nil
}

// PrepareRequestBilling estimates and reserves one request's charge. Transports
// provide the current request body through BodyStorage or BillingRequestInput;
// channel retries retain the resulting billing session and pricing snapshot.
func PrepareRequestBilling(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	meta := &types.TokenCountMeta{TokenType: types.TokenTypeTokenizer}
	if info.Request != nil && constant.CountToken {
		var err error
		meta, err = requestTokenMeta(c, info)
		if err != nil {
			return types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
	} else {
		// Avoid building CombineText when only the pricing quantities are needed.
		switch request := info.Request.(type) {
		case *dto.GeneralOpenAIRequest:
			meta.MaxTokens = int(max(lo.FromPtr(request.MaxTokens), lo.FromPtr(request.MaxCompletionTokens)))
		case *dto.OpenAIResponsesRequest:
			meta.MaxTokens = int(lo.FromPtr(request.MaxOutputTokens))
		case *dto.ClaudeRequest:
			meta.MaxTokens = int(lo.FromPtr(request.MaxTokens))
		case *dto.ImageRequest:
			meta = request.GetTokenCountMeta()
		}
	}

	tokens, err := service.EstimateRequestToken(c, meta, info)
	if err != nil {
		if service.IsMediaInputError(err) {
			return types.NewError(err, types.ErrorCodeCountTokenFailed, types.ErrOptionWithStatusCode(http.StatusBadRequest), types.ErrOptionWithSkipRetry())
		}
		return types.NewError(err, types.ErrorCodeCountTokenFailed)
	}
	info.SetEstimatePromptTokens(tokens)

	priceData, err := helper.ModelPriceHelper(c, info, tokens, meta)
	if err != nil {
		return types.NewError(err, types.ErrorCodeModelPriceError, types.ErrOptionWithStatusCode(http.StatusBadRequest))
	}
	if priceData.FreeModel {
		logger.LogInfo(c, common.LogText("model %s is free, skipping pre-consume", info.OriginModelName))
		return nil
	}
	return service.PreConsumeBilling(c, priceData.QuotaToPreConsume, info)
}

// RefundFailedRequestBilling applies the common final-failure policy after all
// eligible attempts have ended. A settled BillingSession never refunds again.
func RefundFailedRequestBilling(c *gin.Context, info *relaycommon.RelayInfo, apiErr *types.NewAPIError) *types.NewAPIError {
	if apiErr == nil {
		return nil
	}
	apiErr = service.NormalizeViolationFeeError(apiErr)
	if info.Billing != nil {
		info.Billing.Refund(c)
	}
	service.ChargeViolationFeeIfNeeded(c, info, apiErr)
	return apiErr
}

// WaiveEmptyStreamFailure 只保留上游一条 SSE 事件都未发送时原有的报错和重试逻辑。
// 收到过事件但无输出的请求仍须正常响应，由 service.settleUsageQuota 判断是否免扣费。
func WaiveEmptyStreamFailure(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	if !info.ChannelSetting.NoChargeEmptyFailure || !info.StreamStatus.EndedWithoutEvent() {
		return nil
	}
	message := i18n.T(c, i18n.MsgRelayUpstreamNoOutput)
	if text := info.StreamStatus.NonEventText(); text != "" {
		detail := text
		var errResponse dto.GeneralErrorResponse
		if common.UnmarshalJsonStr(text, &errResponse) == nil {
			if msg := errResponse.ToMessage(); msg != "" {
				detail = msg
			}
		}
		message += ": " + detail
	}
	var options []types.NewAPIErrorOptions
	if info.StreamStatus.WroteAfterNoEvent(c.Writer.Size()) {
		options = append(options, types.ErrOptionWithSkipRetry())
	}
	return types.NewErrorWithStatusCode(errors.New(message), types.ErrorCodeEmptyResponse, http.StatusBadGateway, options...)
}
