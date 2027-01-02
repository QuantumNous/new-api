package relay

import (
	"bytes"
	"cmp"
	stdbase64 "encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	kitreasoning "github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type imageReservation struct {
	held, limit int
}

func (s *imageReservation) Reserve(quota int) error {
	if quota > s.limit {
		return errors.New("insufficient image quota")
	}
	s.held = max(s.held, quota)
	return nil
}
func (s *imageReservation) GetPreConsumedQuota() int { return s.held }
func (*imageReservation) Settle(int) error           { return nil }
func (*imageReservation) Refund(*gin.Context)        {}
func (*imageReservation) NeedsRefund() bool          { return false }

func (s *imageReservation) ReserveBeforeSubmit(quota int) error { return s.Reserve(quota) }

func TestImageRequestReservesFinalQuantityBeforeUpstream(t *testing.T) {
	service.InitHttpClient()
	previous := common.GetDiskCacheConfig()
	common.SetDiskCacheConfig(common.DiskCacheConfig{Enabled: true, ThresholdMB: 0, MaxSizeMB: 16, Path: t.TempDir()})
	t.Cleanup(func() { common.SetDiskCacheConfig(previous) })
	for _, tc := range []struct {
		name, body, storedBody                        string
		tiered, passThrough, insufficient, retryReset bool
		// deleted makes the channel override delete the count member.
		deleted       bool
		override      any
		count, status int
		// channelType, model and member are the channel's, the model the
		// request names and the upstream member that carries the count;
		// OpenAI, gpt-image-2 and n when empty.
		channelType   int
		model, member string
	}{
		{name: "top-level count", body: `{"model":"gpt-image-2","n":2,"parameters":{}}`, count: 2},
		{name: "vendor count from the client body", body: `{"model":"flux","prompt":"cat","batch_size":4}`, count: 4,
			channelType: constant.ChannelTypeSiliconFlow, model: "flux", member: "batch_size"},
		{name: "vendor count channel override", body: `{"model":"flux","prompt":"cat","n":1}`, override: 3, count: 3,
			channelType: constant.ChannelTypeSiliconFlow, model: "flux", member: "batch_size"},
		{name: "nested vendor count channel override", body: `{"model":"imagen-4.0-generate-001","prompt":"cat","n":1}`, override: 3, count: 3,
			channelType: constant.ChannelTypeGemini, model: "imagen-4.0-generate-001", member: "parameters.sampleCount"},
		{name: "vendor default when the count member is deleted", body: `{"model":"imagen-4.0-generate-001","prompt":"cat","n":1}`, deleted: true, count: 4,
			channelType: constant.ChannelTypeGemini, model: "imagen-4.0-generate-001", member: "parameters.sampleCount"},
		{name: "vendor count in a nested client member", body: `{"model":"flux","prompt":"cat","input":{"num_outputs":3}}`, count: 3,
			channelType: constant.ChannelTypeReplicate, model: "flux", member: "input.num_outputs"},
		{name: "oversized vendor count rejected", body: `{"model":"flux","prompt":"cat","batch_size":129}`, status: http.StatusBadRequest,
			channelType: constant.ChannelTypeSiliconFlow, model: "flux", member: "batch_size"},
		{name: "legacy channel quantity override", body: `{"model":"gpt-image-2","n":1}`, override: 4, count: 4},
		{name: "expression channel quantity override", body: `{"model":"gpt-image-2","n":1}`, override: 4, count: 4, tiered: true},
		{name: "pass-through quantity", body: `{"model":"gpt-image-2","n":2,"parameters":{}}`, count: 2, passThrough: true},
		{name: "large pass-through file", body: `{"model":"gpt-image-2","image":"` + strings.Repeat("A", 1<<20) + `","n":2}`, count: 2, passThrough: true},
		{name: "pass-through duplicate quantity uses last value", body: `{"model":"gpt-image-2","n":1,"n":2}`, count: 2, passThrough: true},
		{name: "pass-through zero quantity", body: `{"model":"gpt-image-2","n":0}`, count: 1, passThrough: true},
		{name: "pass-through file quantity revalidated", body: `{"model":"gpt-image-2","n":1}`, storedBody: `{"model":"gpt-image-2","n":129}`, passThrough: true, status: http.StatusBadRequest},
		{name: "pass-through vendor count", body: `{"model":"flux","prompt":"cat","batch_size":3}`, count: 3, passThrough: true,
			channelType: constant.ChannelTypeSiliconFlow, model: "flux", member: "batch_size"},
		{name: "pass-through file vendor count revalidated", body: `{"model":"flux","prompt":"cat","batch_size":1}`, storedBody: `{"model":"flux","prompt":"cat","batch_size":129}`, passThrough: true, status: http.StatusBadRequest,
			channelType: constant.ChannelTypeSiliconFlow, model: "flux", member: "batch_size"},
		{name: "oversized override rejected", body: `{"model":"gpt-image-2","n":1}`, override: 129, status: http.StatusBadRequest},
		{name: "insufficient reservation blocks upstream", body: `{"model":"gpt-image-2","n":1}`, override: 4, count: 4, insufficient: true, status: http.StatusForbidden},
		{name: "retry drops the previous attempt's quantity", body: `{"model":"gpt-image-2","n":1}`, count: 1, retryReset: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			received := make(chan []byte, 1)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err == nil {
					received <- body
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadGateway)
				_, _ = io.WriteString(w, `{"error":{"message":"fixture upstream failure","type":"upstream_error"}}`)
			}))
			t.Cleanup(upstream.Close)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			t.Cleanup(func() { common.CleanupBodyStorage(c) })
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			channelType, model, member := cmp.Or(tc.channelType, constant.ChannelTypeOpenAI), cmp.Or(tc.model, "gpt-image-2"), cmp.Or(tc.member, "n")
			common.SetContextKey(c, constant.ContextKeyChannelType, channelType)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
			common.SetContextKey(c, constant.ContextKeyChannelKey, "fixture-key")
			common.SetContextKey(c, constant.ContextKeyOriginalModel, model)
			common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: tc.passThrough})
			if tc.override != nil {
				common.SetContextKey(c, constant.ContextKeyChannelParamOverride, map[string]any{"operations": []any{map[string]any{"path": member, "mode": "set", "value": tc.override}}})
			}
			if tc.deleted {
				common.SetContextKey(c, constant.ContextKeyChannelParamOverride, map[string]any{"operations": []any{map[string]any{"path": member, "mode": "delete"}}})
			}
			request, err := helper.GetAndValidOpenAIImageRequest(c, relayconstant.RelayModeImagesGenerations)
			require.NoError(t, err)
			if tc.storedBody != "" {
				common.CleanupBodyStorage(c)
				storage, err := common.CreateBodyStorage([]byte(tc.storedBody))
				require.NoError(t, err)
				c.Set(common.KeyBodyStorage, storage)
			}
			reservation := &imageReservation{held: 20000, limit: 500000}
			if tc.insufficient {
				reservation.limit = reservation.held
			}
			info := &relaycommon.RelayInfo{Request: request, OriginModelName: model, RelayMode: relayconstant.RelayModeImagesGenerations,
				RequestURLPath: c.Request.URL.Path, Billing: reservation,
				PriceData: hosttypes.PriceData{UsePrice: true, ModelPrice: 0.04, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
			}
			if tc.tiered {
				expr := `tier("image", fixed(0.04)) * image_count`
				info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{BillingMode: "tiered_expr", ExprString: expr, ExprHash: billingexpr.ExprHashString(expr), GroupRatio: 1, QuotaPerUnit: common.QuotaPerUnit, EstimatedImageCount: common.GetPointer(1)}
				info.BillingRequestInput = &billingexpr.RequestInput{Body: []byte(tc.body), ImageCount: common.GetPointer(1)}
				info.PriceData.UsePrice = false
			}
			if tc.retryReset {
				reservation.held = 80000
				info.PriceData.AddOtherRatio("n", 4)
				info.BillingImageCount = common.GetPointer(3)
			}
			apiErr := ImageHelper(c, info)
			require.NotNil(t, apiErr)
			if tc.status != 0 {
				assert.Equal(t, tc.status, apiErr.StatusCode)
				assert.Empty(t, received, "no upstream submission before quantity validation and reservation")
				return
			}
			assert.Equal(t, http.StatusBadGateway, apiErr.StatusCode)
			require.Len(t, received, 1)
			body := <-received
			switch {
			case tc.deleted:
				assert.False(t, ojson.GetBytes(body, member).Exists(), string(body))
			case tc.passThrough:
				assert.Equal(t, tc.body, string(body))
			default:
				assert.Equal(t, int64(tc.count), ojson.GetBytes(body, member).Int())
			}
			assert.Equal(t, tc.count*20000, info.PriceData.QuotaToPreConsume)
			assert.GreaterOrEqual(t, reservation.held, info.PriceData.QuotaToPreConsume)
			assert.Nil(t, info.BillingImageCount)
			if tc.tiered {
				assert.Equal(t, tc.body, string(info.BillingRequestInput.Body))
				assert.Equal(t, 1, *info.BillingRequestInput.ImageCount)
			}
		})
	}
}

func TestConvertedImageBillingUsesDeliveredPayloads(t *testing.T) {
	const imagen = "imagen-4.0-generate-001"
	const jimeng = "jimeng_high_aes_general_v21_L"
	oversized := strings.Repeat(`"YQ==",`, dto.MaxImageN) + `"Yg=="`
	for _, tc := range []struct {
		name             string
		api              int
		model, response  string
		reserved, billed int
	}{
		{"Imagen filtered and empty", constant.APITypeGemini, imagen, `{"predictions":[{"bytesBase64Encoded":"YQ=="},{"raiFilteredReason":"filtered","bytesBase64Encoded":"Yg=="},{}]}`, 3, 1},
		{"Imagen all filtered", constant.APITypeGemini, imagen, `{"predictions":[{"raiFilteredReason":"filtered"}]}`, 2, 2},
		{"Jimeng fewer URLs", constant.APITypeJimeng, jimeng, `{"code":10000,"data":{"image_urls":["https://example.invalid/1",""]}}`, 3, 1},
		{"Jimeng extra images", constant.APITypeJimeng, jimeng, `{"code":10000,"data":{"binary_data_base64":["YQ==","Yg=="]}}`, 1, 2},
		{"Jimeng both representations", constant.APITypeJimeng, jimeng, `{"code":10000,"data":{"image_urls":["https://example.invalid/1"],"binary_data_base64":["YQ==",""]}}`, 3, 1},
		{"Jimeng out of range", constant.APITypeJimeng, jimeng, `{"code":10000,"data":{"binary_data_base64":[` + oversized + `]}}`, 3, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, expression := range []bool{false, true} {
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
				info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: tc.model}, RelayMode: relayconstant.RelayModeImagesGenerations}
				if expression {
					info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{EstimatedImageCount: common.GetPointer(tc.reserved)}
				} else {
					info.PriceData.UsePrice = true
					info.PriceData.AddOtherRatio("n", float64(tc.reserved))
				}
				resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(tc.response))}
				_, apiErr := GetAdaptor(tc.api).DoResponse(c, resp, info)
				require.Nil(t, apiErr)
				if expression {
					billed := info.RequestedImageCount()
					if info.BillingImageCount != nil {
						billed = *info.BillingImageCount
					}
					assert.Equal(t, tc.billed, billed)
					assert.Equal(t, tc.reserved, *info.TieredBillingSnapshot.EstimatedImageCount)
				} else {
					assert.Equal(t, float64(tc.billed), info.PriceData.OtherRatios()["n"])
				}
			}
		})
	}
}

func TestOptInSafeToolLossRejectedAsBadRequestWithAdminDiagnostics(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		OriginModelName: "gpt-4o",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gpt-4o",
			ChannelOtherSettings: dto.ChannelOtherSettings{
				ToolLossPolicy: string(types.ConversionLossPolicySafe),
			},
		},
	}

	tools, err := common.Marshal([]map[string]any{{"codeExecution": map[string]any{}}})
	require.NoError(t, err)
	req := &dto.GeminiChatRequest{
		Contents: []dto.GeminiChatContent{
			{Role: "user", Parts: []dto.GeminiPart{{Text: "run this"}}},
		},
		Tools: tools,
	}

	result, convErr := service.ConvertRequest(c, info, types.RelayFormatOpenAI, req)
	require.Error(t, convErr)
	var loss *types.ConversionLossError
	require.ErrorAs(t, convErr, &loss)
	require.NotEmpty(t, loss.Diagnostics)
	require.NotNil(t, result)

	apiErr := newConvertRequestFailedError(c, info, convErr)
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
	assert.Equal(t, types.ErrorCodeConvertRequestFailed, apiErr.GetErrorCode())
	assert.True(t, types.IsSkipRetryError(apiErr))

	diagnostics := info.ConversionDiagnostics()
	require.NotEmpty(t, diagnostics)
	assert.True(t, hasHostDiagnosticCode(diagnostics, "unsupported_hosted_tool"))

	other := service.GenerateTextOtherInfo(c, info, 1, 1, 1, 0, 0, 0, 1)
	adminInfo, ok := other.Snapshot()["admin_info"].(map[string]any)
	require.True(t, ok)
	require.Contains(t, adminInfo, "conversion_diagnostics")
}

func TestUnknownModelModifierIsBadRequestWithoutRetry(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		OriginModelName: "m@thinkin:on",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "m@thinkin:on",
		},
	}
	err := helper.ApplyReasoningModelSuffix(c, info)
	require.Error(t, err)
	require.True(t, kitreasoning.IsClientError(err))
	assert.Contains(t, err.Error(), `unsupported model modifier "thinkin"`)
	assert.Contains(t, err.Error(), "re:")

	apiErr := newConvertRequestFailedError(c, info, err)
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
	assert.Equal(t, types.ErrorCodeConvertRequestFailed, apiErr.GetErrorCode())
	assert.True(t, types.IsSkipRetryError(apiErr))
}

func hasHostDiagnosticCode(diagnostics []types.ConversionDiagnostic, code string) bool {
	for _, diagnostic := range diagnostics {
		if diagnostic.Code == code {
			return true
		}
	}
	return false
}

func TestGeminiThinkingControlsConvertBestEffort(t *testing.T) {
	gin.SetMode(gin.TestMode)
	settings := model_setting.GetGeminiSettings()
	originalAdapter := settings.ThinkingAdapterEnabled
	t.Cleanup(func() { settings.ThinkingAdapterEnabled = originalAdapter })

	t.Run("openai thinking_budget on gemini 3 becomes thinkingLevel", func(t *testing.T) {
		settings.ThinkingAdapterEnabled = false
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		req := &dto.GeneralOpenAIRequest{
			Model:     "gemini-3.1-pro-preview-thinking",
			Messages:  []dto.Message{{Role: "user", Content: "hello"}},
			ExtraBody: []byte(`{"google":{"thinking_config":{"thinking_budget":8192}}}`),
		}
		info := &relaycommon.RelayInfo{
			RelayFormat:     types.RelayFormatOpenAI,
			OriginModelName: "gemini-3.1-pro-preview-thinking",
			Request:         req,
			ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "gemini-3.1-pro-preview"},
		}
		require.NoError(t, helper.ApplyReasoningModelSuffix(c, info, req))

		result, err := service.ConvertRequest(c, info, types.RelayFormatGemini, req)
		require.NoError(t, err)
		converted, ok := result.Value.(*dto.GeminiChatRequest)
		require.True(t, ok)
		require.NotNil(t, converted.GenerationConfig.ThinkingConfig)
		assert.Equal(t, "medium", converted.GenerationConfig.ThinkingConfig.ThinkingLevel)
		assert.Nil(t, converted.GenerationConfig.ThinkingConfig.ThinkingBudget)
		assert.True(t, hasHostDiagnosticCode(info.ConversionDiagnostics(), "gemini_budget_to_level"))
	})

	t.Run("thinking alias with native thinking_level keeps the level", func(t *testing.T) {
		settings.ThinkingAdapterEnabled = true
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		req := &dto.GeneralOpenAIRequest{
			Model:     "gemini-3.1-pro-preview-thinking",
			Messages:  []dto.Message{{Role: "user", Content: "hello"}},
			ExtraBody: []byte(`{"google":{"thinking_config":{"thinking_level":"low"}}}`),
		}
		info := &relaycommon.RelayInfo{
			RelayFormat:     types.RelayFormatOpenAI,
			OriginModelName: "gemini-3.1-pro-preview-thinking",
			Request:         req,
			ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "gemini-3.1-pro-preview-thinking"},
		}
		require.NoError(t, helper.ApplyReasoningModelSuffix(c, info, req))
		assert.Equal(t, "gemini-3.1-pro-preview", info.UpstreamModelName)

		result, err := service.ConvertRequest(c, info, types.RelayFormatGemini, req)
		require.NoError(t, err)
		converted, ok := result.Value.(*dto.GeminiChatRequest)
		require.True(t, ok)
		require.NotNil(t, converted.GenerationConfig.ThinkingConfig)
		assert.Equal(t, "low", converted.GenerationConfig.ThinkingConfig.ThinkingLevel)
		assert.Nil(t, converted.GenerationConfig.ThinkingConfig.ThinkingBudget)
	})

	t.Run("gemini thinkingBudget converts to openai reasoning_effort", func(t *testing.T) {
		settings.ThinkingAdapterEnabled = false
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-3.1-pro-preview:generateContent", nil)
		budget := 8192
		req := &dto.GeminiChatRequest{
			Contents: []dto.GeminiChatContent{{Role: "user", Parts: []dto.GeminiPart{{Text: "hello"}}}},
			GenerationConfig: dto.GeminiChatGenerationConfig{
				ThinkingConfig: &dto.GeminiThinkingConfig{ThinkingBudget: &budget},
			},
		}
		info := &relaycommon.RelayInfo{
			RelayFormat:     types.RelayFormatGemini,
			OriginModelName: "gemini-3.1-pro-preview",
			Request:         req,
			ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5"},
		}

		result, err := service.ConvertRequest(c, info, types.RelayFormatOpenAI, req)
		require.NoError(t, err)
		converted, ok := result.Value.(*dto.GeneralOpenAIRequest)
		require.True(t, ok)
		assert.Equal(t, "medium", converted.ReasoningEffort)
		assert.True(t, hasHostDiagnosticCode(info.ConversionDiagnostics(), "gemini_budget_to_level"))
	})
}

// An Ali image model the alibaba task plugin does not claim is rejected by the
// adaptor with a classified 400 that skips retries. ImageHelper must surface
// that classification unchanged instead of wrapping it into a retryable
// conversion failure that other channels would then be asked to serve.
func TestImageHelperKeepsAdaptorClassifiedConvertError(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(`{"model":"wanx-style-repaint-v1","prompt":"a cat"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeAli)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "https://dashscope.invalid")
	request, err := helper.GetAndValidOpenAIImageRequest(c, relayconstant.RelayModeImagesGenerations)
	require.NoError(t, err)
	info := &relaycommon.RelayInfo{Request: request, OriginModelName: "wanx-style-repaint-v1", RelayMode: relayconstant.RelayModeImagesGenerations,
		RequestURLPath: c.Request.URL.Path, Billing: &imageReservation{limit: 500000},
		PriceData: hosttypes.PriceData{UsePrice: true, ModelPrice: 0.04, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
	}

	apiErr := ImageHelper(c, info)

	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
	assert.Equal(t, types.ErrorCodeInvalidRequest, apiErr.GetErrorCode())
	assert.True(t, types.IsSkipRetryError(apiErr), "other channels must not be asked to serve the same name")
	assert.Contains(t, apiErr.Error(), "not served by the alibaba task plugin")
}

// Image request failures the gateway raises before contacting the upstream are
// request errors: a conversion the adaptor rejects, and a channel override
// condition that meets a request value of another type. Neither may be retried
// on other channels nor count as a channel error that could disable the
// channel.
func TestImageHelperLocalFailuresAreRequestErrors(t *testing.T) {
	for _, tc := range []struct {
		name        string
		channelType int
		override    map[string]any
		code        types.ErrorCode
		status      int
	}{
		{name: "adaptor conversion failure", channelType: constant.ChannelTypeAnthropic, code: types.ErrorCodeConvertRequestFailed, status: http.StatusInternalServerError},
		{
			name:        "override condition meets a request value of another type",
			channelType: constant.ChannelTypeOpenAI,
			override: map[string]any{"operations": []any{map[string]any{
				"path": "size", "mode": "set", "value": "1024x1024",
				"conditions": []any{map[string]any{"path": "quality", "mode": "gt", "value": 1}},
			}}},
			code:   types.ErrorCodeInvalidRequest,
			status: http.StatusBadRequest,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(`{"model":"gpt-image-2","prompt":"a cat","quality":"high"}`))
			c.Request.Header.Set("Content-Type", "application/json")
			common.SetContextKey(c, constant.ContextKeyChannelType, tc.channelType)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "https://upstream.invalid")
			common.SetContextKey(c, constant.ContextKeyChannelKey, "fixture-key")
			common.SetContextKey(c, constant.ContextKeyOriginalModel, "gpt-image-2")
			if tc.override != nil {
				common.SetContextKey(c, constant.ContextKeyChannelParamOverride, tc.override)
			}
			request, err := helper.GetAndValidOpenAIImageRequest(c, relayconstant.RelayModeImagesGenerations)
			require.NoError(t, err)
			info := &relaycommon.RelayInfo{Request: request, OriginModelName: "gpt-image-2", RelayMode: relayconstant.RelayModeImagesGenerations,
				RequestURLPath: c.Request.URL.Path, Billing: &imageReservation{limit: 500000},
				PriceData: hosttypes.PriceData{UsePrice: true, ModelPrice: 0.04, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
			}

			apiErr := ImageHelper(c, info)

			require.NotNil(t, apiErr)
			assert.Equal(t, tc.code, apiErr.GetErrorCode())
			assert.Equal(t, tc.status, apiErr.StatusCode)
			assert.False(t, types.IsChannelError(apiErr))
			assert.True(t, types.IsSkipRetryError(apiErr), "the same request fails the same way on every channel")
			assert.Equal(t, "local", service.RelayErrorSource(apiErr))
		})
	}
}

func captureGeminiRequest(t *testing.T, endpoint, input string, channelPass bool) ([]byte, *types.NewAPIError) {
	t.Helper()
	received := make(chan []byte, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		expected := endpoint
		if endpoint == "/v1/chat/completions" {
			expected = ojson.Get(input, "model").Str + ":generateContent"
		}
		assert.Equal(t, "/v1beta/models/"+expected, r.URL.RequestURI())
		data, err := io.ReadAll(r.Body)
		if assert.NoError(t, err) {
			received <- data
		}
		// Stop after observing the outbound body, before settlement.
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, `{"error":{"message":"fixture upstream failure"}}`)
	}))
	t.Cleanup(upstream.Close)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	t.Cleanup(func() { common.CleanupBodyStorage(c) })
	var format types.RelayFormat = types.RelayFormatGemini
	path := "/v1beta/models/" + endpoint
	model, _, _ := strings.Cut(endpoint, ":")
	if endpoint == "/v1/chat/completions" {
		path, format = endpoint, types.RelayFormatOpenAI
		model = ojson.Get(input, "model").Str
	}
	c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(input))
	c.Request.Header.Set("Content-Type", "application/json")
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeGemini)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(c, constant.ContextKeyOriginalModel, model)
	common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: channelPass})
	req, err := helper.GetAndValidateRequest(c, format)
	require.NoError(t, err)
	req.SetModelName(model)
	var info *relaycommon.RelayInfo
	if format == types.RelayFormatGemini {
		info = relaycommon.GenRelayInfoGemini(c, req)
	} else {
		info = relaycommon.GenRelayInfoOpenAI(c, req)
		meta, err := requestTokenMeta(c, info)
		require.NoError(t, err)
		tokens, err := service.CountRequestToken(c, meta, info)
		require.NoError(t, err)
		assert.GreaterOrEqual(t, tokens, 8192)
	}
	before, err := common.Marshal(req)
	require.NoError(t, err)
	var apiErr *types.NewAPIError
	if format == types.RelayFormatOpenAI {
		apiErr = TextHelper(c, info)
	} else if _, ok := req.(*dto.GeminiChatRequest); ok {
		apiErr = GeminiHelper(c, info)
	} else {
		apiErr = GeminiEmbeddingHandler(c, info)
	}
	require.NotNil(t, apiErr)
	after, err := common.Marshal(req)
	require.NoError(t, err)
	assert.JSONEq(t, string(before), string(after), "retries must see the original input")
	select {
	case data := <-received:
		require.Equal(t, http.StatusBadGateway, apiErr.StatusCode, apiErr.Error())
		return data, apiErr
	default:
		return nil, apiErr
	}
}

func TestGeminiCacheControlForwarding(t *testing.T) {
	service.InitHttpClient()
	settings := model_setting.GetGlobalSettings()
	previous := settings.PassThroughRequestEnabled
	settings.PassThroughRequestEnabled = false
	t.Cleanup(func() { settings.PassThroughRequestEnabled = previous })

	const generate = "gemini-4-neon:generateContent"
	const stream = "gemini-4-neon:streamGenerateContent?alt=sse"
	const input = `{"contents":[{"parts":[{"text":"hello"}]}],"cacheControl":{"mode":"OFF"}}`
	for _, tc := range []struct {
		name, endpoint, body string
	}{
		{"generateContent", generate, input},
		{"streamGenerateContent", stream, input},
		{"snake case", generate, strings.Replace(input, "cacheControl", "cache_control", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := captureGeminiRequest(t, tc.endpoint, tc.body, false)
			require.NotEmpty(t, got)
			assert.Equal(t, "OFF", ojson.GetBytes(got, "cacheControl.mode").Str, "upstream body: %s", got)
			assert.False(t, ojson.GetBytes(got, "cache_control").Exists())
		})
	}
	t.Run("omitted", func(t *testing.T) {
		got, _ := captureGeminiRequest(t, generate, `{"contents":[{"parts":[{"text":"hello"}]}]}`, false)
		require.NotEmpty(t, got)
		assert.False(t, ojson.GetBytes(got, "cacheControl").Exists())
	})
}

func TestGeminiInlineDataForwarding(t *testing.T) {
	service.InitHttpClient()
	settings := model_setting.GetGlobalSettings()
	previous := settings.PassThroughRequestEnabled
	settings.PassThroughRequestEnabled = false
	t.Cleanup(func() { settings.PassThroughRequestEnabled = previous })

	const generate = "gemini-2.5-flash:generateContent"
	// A 70x70 WebP whose standard encoding needs both + and / and padding.
	const webp = "UklGRj4AAABXRUJQVlA4TDEAAAAvRUARAP8nEEjx+8M3ARMw/xmfPgEQKW5/9SP6nz4QCZDY/H/TLSYKETEB6cf5P7gBAA=="
	imageBytes, err := stdbase64.StdEncoding.DecodeString(webp)
	require.NoError(t, err)
	urlSafe := stdbase64.RawURLEncoding.EncodeToString(imageBytes)
	body := `{"contents":[
		{"role":"user","parts":[{"text":"-_8"},{"inlineData":{"mimeType":"image/webp","data":"` + urlSafe + `"}}]},
		{"role":"model","parts":[{"inline_data":{"mime_type":"audio/wav","data":"-_8="},"thoughtSignature":"-_8"}]},
		{"role":"user","parts":[
			{"inlineData":{"mimeType":"application/pdf","data":"+/8"}},
			{"inlineData":{"mimeType":"image/webp","data":"` + webp + `"}},
			{"fileData":{"fileUri":"gs://bucket/-_8"}},
			{"functionResponse":{"name":"capture","response":{"data":"-_8"},"parts":[
				{"inlineData":{"mimeType":"image/webp","displayName":"capture","data":"` + urlSafe + `"}}
			]}}
		]}
	]}`
	t.Run("normalize each inline part", func(t *testing.T) {
		got, _ := captureGeminiRequest(t, generate, body, false)
		contents := ojson.GetBytes(got, "contents")
		assert.Equal(t, "-_8", contents.Get("0.parts.0.text").Str)
		assert.Equal(t, webp, contents.Get("0.parts.1.inlineData.data").Str)
		assert.Equal(t, "+/8=", contents.Get("1.parts.0.inlineData.data").Str)
		assert.Equal(t, "-_8", contents.Get("1.parts.0.thoughtSignature").Str)
		assert.Equal(t, "+/8=", contents.Get("2.parts.0.inlineData.data").Str)
		assert.Equal(t, webp, contents.Get("2.parts.1.inlineData.data").Str)
		assert.Equal(t, "gs://bucket/-_8", contents.Get("2.parts.2.fileData.fileUri").Str)
		response := contents.Get("2.parts.3.functionResponse")
		assert.Equal(t, "-_8", response.Get("response.data").Str)
		assert.Equal(t, webp, response.Get("parts.0.inlineData.data").Str)
		assert.Equal(t, "capture", response.Get("parts.0.inlineData.displayName").Str)
	})

	malformed := strings.Replace(body, "+/8", "a!b=", 1)
	t.Run("malformed media stays local", func(t *testing.T) {
		got, apiErr := captureGeminiRequest(t, generate, malformed, false)
		assert.Nil(t, got)
		assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
		assert.Equal(t, types.ErrorCodeConvertRequestFailed, apiErr.GetErrorCode())
		assert.True(t, types.IsSkipRetryError(apiErr))
	})

	t.Run("channel pass-through", func(t *testing.T) {
		got, _ := captureGeminiRequest(t, generate, body, true)
		assert.Equal(t, body, string(got))
	})

	t.Run("global pass-through", func(t *testing.T) {
		settings.PassThroughRequestEnabled = true
		t.Cleanup(func() { settings.PassThroughRequestEnabled = false })
		got, _ := captureGeminiRequest(t, generate, malformed, false)
		assert.Equal(t, malformed, string(got))
	})

	t.Run("batched contents and system instruction", func(t *testing.T) {
		input := `{"requests":[{
			"systemInstruction":{"parts":[{"text":"read this"},{"inlineData":{"mimeType":"text/plain","data":"YQ"}}]},
			"contents":[{"parts":[{"inlineData":{"mimeType":"text/plain","data":" YWJj\r\nZA== "}}]}]
		}]}`
		got, _ := captureGeminiRequest(t, generate, input, false)
		request := ojson.GetBytes(got, "requests.0")
		assert.Equal(t, "YQ==", request.Get("systemInstruction.parts.1.inlineData.data").Str)
		assert.Equal(t, "YWJjZA==", request.Get("contents.0.parts.0.inlineData.data").Str)
	})

	t.Run("embeddings", func(t *testing.T) {
		input := `{"content":{"parts":[{"inlineData":{"mimeType":"image/webp","data":"data:image/webp;base64,` + urlSafe + `"}}]}}`
		got, _ := captureGeminiRequest(t, "gemini-embedding-2:embedContent", input, false)
		assert.Equal(t, webp, ojson.GetBytes(got, "content.parts.0.inlineData.data").Str)
		got, _ = captureGeminiRequest(t, "gemini-embedding-2:batchEmbedContents", `{"requests":[`+input+`]}`, false)
		assert.Equal(t, webp, ojson.GetBytes(got, "requests.0.content.parts.0.inlineData.data").Str)
		got, _ = captureGeminiRequest(t, "gemini-embedding-2:embedContent", input, true)
		assert.Equal(t, "data:image/webp;base64,"+urlSafe, ojson.GetBytes(got, "content.parts.0.inlineData.data").Str)
	})
}

func TestBase64MediaVariantsAndClientErrorClassification(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 5, 4))
	for y := range 4 {
		for x := range 5 {
			img.SetNRGBA(x, y, color.NRGBA{
				R: byte(255 - x*17),
				G: byte(250 - y*23),
				B: byte(248 - (x+y)*19),
				A: 255,
			})
		}
	}
	var pngBuf bytes.Buffer
	require.NoError(t, png.Encode(&pngBuf, img))
	pngBytes := pngBuf.Bytes()
	stdB64 := stdbase64.StdEncoding.EncodeToString(pngBytes)
	urlB64 := stdbase64.URLEncoding.EncodeToString(pngBytes)
	require.Contains(t, urlB64, "-", "fixture must exercise URL-safe alphabet")
	require.Contains(t, urlB64, "_", "fixture must exercise URL-safe alphabet")
	require.True(t, strings.HasSuffix(stdB64, "="), "fixture must exercise padding removal")

	t.Run("accepts RFC 4648 base64 variants and normalizes cached payload", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			data string
		}{
			{name: "standard padded", data: stdB64},
			{name: "standard unpadded", data: stdbase64.RawStdEncoding.EncodeToString(pngBytes)},
			{name: "url-safe padded", data: urlB64},
			{name: "url-safe unpadded", data: stdbase64.RawURLEncoding.EncodeToString(pngBytes)},
			{name: "data url with surrounding whitespace", data: "  data:image/png;base64, " + urlB64 + "\n"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				source := types.NewBase64FileSource(tc.data, "image/png")

				cfg, format, err := service.GetImageConfig(c, source)
				require.NoError(t, err)
				assert.Equal(t, 5, cfg.Width)
				assert.Equal(t, 4, cfg.Height)
				assert.Equal(t, "png", format)

				normalized, mimeType, err := service.GetBase64Data(c, source)
				require.NoError(t, err)
				assert.Equal(t, "image/png", mimeType)
				assert.Equal(t, stdB64, normalized)

				imgCfg, imgFmt, clean, err := service.DecodeBase64ImageData(tc.data)
				require.NoError(t, err)
				assert.Equal(t, 5, imgCfg.Width)
				assert.Equal(t, 4, imgCfg.Height)
				assert.Equal(t, "png", imgFmt)
				assert.Equal(t, stdB64, clean)
			})
		}
	})

	t.Run("invalid base64 and unsupported image return non-retryable 400", func(t *testing.T) {
		prevCountToken := constant.CountToken
		prevGetMediaToken := constant.GetMediaToken
		prevGetMediaTokenNotStream := constant.GetMediaTokenNotStream
		constant.CountToken = true
		constant.GetMediaToken = true
		constant.GetMediaTokenNotStream = true
		t.Cleanup(func() {
			constant.CountToken = prevCountToken
			constant.GetMediaToken = prevGetMediaToken
			constant.GetMediaTokenNotStream = prevGetMediaTokenNotStream
		})

		corruptB64 := strings.Repeat("A", 75) + "!" + strings.Repeat("A", 20)
		nonImageB64 := stdbase64.StdEncoding.EncodeToString([]byte("not a valid image payload"))
		wantOffset := stdbase64.CorruptInputError(75)

		for _, tc := range []struct {
			name        string
			data        string
			wantCorrupt *stdbase64.CorruptInputError
		}{
			{
				name:        "corrupt base64 at byte 75",
				data:        corruptB64,
				wantCorrupt: &wantOffset,
			},
			{
				name: "valid base64 with unsupported image bytes",
				data: nonImageB64,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				common.SetContextKey(c, constant.ContextKeyOriginalModel, "claude-sonnet-4-5")
				req := &dto.ClaudeRequest{
					Model: "claude-sonnet-4-5",
					Messages: []dto.ClaudeMessage{{
						Role: "user",
						Content: []any{map[string]any{
							"type": "image",
							"source": map[string]any{
								"type":       "base64",
								"media_type": "image/webp",
								"data":       tc.data,
							},
						}},
					}},
				}
				info := &relaycommon.RelayInfo{
					RelayFormat:     types.RelayFormatClaude,
					OriginModelName: "claude-sonnet-4-5",
					Request:         req,
				}

				apiErr := PrepareRequestBilling(c, info)
				require.NotNil(t, apiErr)
				assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
				assert.Equal(t, types.ErrorCodeCountTokenFailed, apiErr.GetErrorCode())
				assert.True(t, types.IsSkipRetryError(apiErr))
				if tc.wantCorrupt != nil {
					var corruptErr stdbase64.CorruptInputError
					require.ErrorAs(t, apiErr, &corruptErr)
					assert.Equal(t, *tc.wantCorrupt, corruptErr)
				}
			})
		}

		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		_, _, loadErr := service.GetImageConfig(c, types.NewBase64FileSource(corruptB64, "image/webp"))
		require.Error(t, loadErr)
		convErr := newConvertRequestFailedError(c, &relaycommon.RelayInfo{}, loadErr)
		assert.Equal(t, http.StatusBadRequest, convErr.StatusCode)
		assert.Equal(t, types.ErrorCodeConvertRequestFailed, convErr.GetErrorCode())
		assert.True(t, types.IsSkipRetryError(convErr))
	})
}

func TestGeminiChatVideoForwarding(t *testing.T) {
	oldMedia, oldNonStream := constant.GetMediaToken, constant.GetMediaTokenNotStream
	constant.GetMediaToken, constant.GetMediaTokenNotStream = true, true
	t.Cleanup(func() { constant.GetMediaToken, constant.GetMediaTokenNotStream = oldMedia, oldNonStream })
	service.InitHttpClient()
	settings := model_setting.GetGlobalSettings()
	previous := settings.PassThroughRequestEnabled
	settings.PassThroughRequestEnabled = false
	t.Cleanup(func() { settings.PassThroughRequestEnabled = previous })
	const input = `{"model":"gemini-3-flash-preview","messages":[{"role":"user","content":[{"type":"file","file":{"file_id":"gs://bucket/clip.mp4","detail":"low","video_metadata":{"start_offset":"30s","end_offset":"35s","fps":4}}},{"type":"text","text":"Describe"}]}]}`
	body, _ := captureGeminiRequest(t, "/v1/chat/completions", input, false)
	require.NotEmpty(t, body)
	assert.JSONEq(t, `{"fileData":{"fileUri":"gs://bucket/clip.mp4","mimeType":"video/mp4"},"videoMetadata":{"startOffset":"30s","endOffset":"35s","fps":4},"mediaResolution":{"level":"MEDIA_RESOLUTION_LOW"}}`, ojson.GetBytes(body, "contents.0.parts.0").Raw)
	for _, uri := range []string{"https://cdn.example.invalid/clip.mp4", "https://generativelanguage.googleapis.com/v1beta/files/abc"} {
		remote := strings.Replace(input, "gs://bucket/clip.mp4", uri, 1)
		remote = strings.Replace(remote, `"detail":"low"`, `"format":"video/mp4","detail":"low"`, 1)
		remote = strings.Replace(remote, "gemini-3-flash-preview", "gemini-2.5-flash", 1)
		got, _ := captureGeminiRequest(t, "/v1/chat/completions", remote, false)
		part := ojson.GetBytes(got, "contents.0.parts.0")
		assert.Equal(t, uri, part.Get("fileData.fileUri").Str)
		assert.False(t, part.Get("mediaResolution").Exists())
		assert.Equal(t, "MEDIA_RESOLUTION_LOW", ojson.GetBytes(got, "generationConfig.mediaResolution").Str)
	}
	body, apiErr := captureGeminiRequest(t, "/v1/chat/completions", strings.Replace(input, `"fps":4`, `"fps":0`, 1), false)
	assert.Empty(t, body)
	assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
	assert.Contains(t, apiErr.Error(), "video_metadata.fps")
}

func TestChatRemoteVideoEstimateUsesSelectedProtocol(t *testing.T) {
	var req dto.GeneralOpenAIRequest
	require.NoError(t, common.UnmarshalJsonStr(`{"model":"alias","messages":[{"role":"user","content":[{"type":"file","file":{"file_id":"https://example.invalid/movie.mp4"}}]}]}`, &req))
	info := &relaycommon.RelayInfo{OriginModelName: req.Model, Request: &req, RelayFormat: types.RelayFormatOpenAI, IsStream: true}
	const path = "/v1/chat/completions"
	for _, tc := range []struct {
		channel int
		mapping string
		video   bool
	}{
		{constant.ChannelTypeVertexAi, `{"alias":"gemini-2.5-flash"}`, true},
		{constant.ChannelTypeVertexAi, `{"alias":"claude-sonnet-4"}`, false},
		{constant.ChannelTypeGemini, "", true},
		{constant.ChannelTypeAnthropic, "", false},
		{constant.ChannelTypeAdvancedCustom, "", true},
		{constant.ChannelTypeTaskPlugin, "", true},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		common.SetContextKey(c, constant.ContextKeyChannelType, tc.channel)
		c.Set("model_mapping", tc.mapping)
		c.Request = httptest.NewRequest(http.MethodPost, path, nil)
		if tc.channel == constant.ChannelTypeAdvancedCustom || tc.channel == constant.ChannelTypeTaskPlugin {
			route := dto.AdvancedCustomRoute{IncomingPath: path, Models: []string{"alias"}, Converter: relayconvert.ConverterOpenAIChatToGeminiContent}
			config := &dto.AdvancedCustomConfig{Routes: []dto.AdvancedCustomRoute{route}}
			if tc.channel == constant.ChannelTypeTaskPlugin {
				route.Converter += "+plugin"
				plugin := &jsplugin.LoadedPlugin{Meta: jsplugin.Meta{Relay: []dto.AdvancedCustomRoute{route}}}
				common.SetContextKey(c, constant.ContextKeyProviderPlugin, jsplugin.PinnedPlugin{Plugin: plugin})
				config = plugin.Meta.ChannelRelayConfig(nil, nil)
				common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: true})
			}
			common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{AdvancedCustom: config})
		}
		meta, err := requestTokenMeta(c, info)
		require.NoError(t, err)
		if !tc.video {
			assert.Empty(t, meta.Files)
			continue
		}
		require.Len(t, meta.Files, 1)
		assert.Equal(t, types.FileTypeVideo, meta.Files[0].FileType)
		assert.Nil(t, meta.Files[0].Source)
		total, err := service.CountRequestToken(c, meta, info)
		require.NoError(t, err)
		meta.Files = nil
		framing, err := service.CountRequestToken(c, meta, info)
		require.NoError(t, err)
		assert.Equal(t, 8192, total-framing)
	}
	assert.Equal(t, "alias", req.Model)
	assert.Nil(t, info.ChannelMeta)
}

func TestGeminiChatFileImageResolutionEstimate(t *testing.T) {
	const model = "gemini-3-flash-preview"
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyOriginalModel, model)
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeGemini)
	const pngData = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	const dataURI = "data:image/png;base64," + pngData
	for _, tc := range []struct {
		detail, data, format string
		tokens               int
	}{
		{"low", pngData, "image/png", 280},
		{"medium", pngData, "image/png", 560},
		{"high", pngData, "image/png", 1120},
		{"auto", pngData, "image/png", 1120},
		{"", pngData, "image/png", 1120},
		{"low", dataURI, "image/png", 280},
		{"low", dataURI, "", 280},
	} {
		file := map[string]any{"file_data": tc.data, "file_id": "gs://bucket/ignored.mp4"}
		if tc.format != "" {
			file["format"] = tc.format
		}
		if tc.detail != "" {
			file["detail"] = tc.detail
		}
		req := &dto.GeneralOpenAIRequest{Model: model, Messages: []dto.Message{{Role: "user", Content: []any{
			map[string]any{"type": "file", "file": file},
		}}}}
		info := &relaycommon.RelayInfo{Request: req, OriginModelName: model, RelayFormat: types.RelayFormatOpenAI}
		meta, err := requestTokenMeta(c, info)
		require.NoError(t, err)
		total, err := service.CountRequestToken(c, meta, info)
		require.NoError(t, err)
		meta.Files = nil
		framing, err := service.CountRequestToken(c, meta, info)
		require.NoError(t, err)
		assert.Equal(t, tc.tokens, total-framing, "detail=%q", tc.detail)
	}
}

func TestGeminiChatPassThroughSkipsMediaValidation(t *testing.T) {
	var req dto.GeneralOpenAIRequest
	require.NoError(t, common.UnmarshalJsonStr(`{"model":"gemini-2.5-flash","messages":[{"role":"user","content":[{"type":"file","file":{"file_id":"gs://bucket/clip.mp4","videoMetadata":{"fps":2}}}]}]}`, &req))
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeGemini)
	info := &relaycommon.RelayInfo{Request: &req, OriginModelName: req.Model}
	settings := model_setting.GetGlobalSettings()
	old := settings.PassThroughRequestEnabled
	t.Cleanup(func() { settings.PassThroughRequestEnabled = old })
	settings.PassThroughRequestEnabled = false
	_, err := requestTokenMeta(c, info)
	require.ErrorIs(t, err, types.ErrInvalidMediaInput)
	for _, global := range []bool{true, false} {
		settings.PassThroughRequestEnabled = global
		common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: !global})
		meta, err := requestTokenMeta(c, info)
		require.NoError(t, err)
		assert.Empty(t, meta.Files)
	}
}
