package gemini

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const geminiPerImageExpr = `tier("image", fixed(0.01)) * image_count`

func newGeminiPerImageRelayInfo() *relaycommon.RelayInfo {
	estimated := 1
	info := &relaycommon.RelayInfo{
		OriginModelName: "gemini-3-pro-image",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3-pro-image",
		},
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{
			BillingMode:         "tiered_expr",
			ModelName:           "gemini-3-pro-image",
			ExprString:          geminiPerImageExpr,
			ExprHash:            billingexpr.ExprHashString(geminiPerImageExpr),
			GroupRatio:          1,
			QuotaPerUnit:        common.QuotaPerUnit,
			EstimatedImageCount: &estimated,
		},
	}
	info.SetEstimatePromptTokens(100)
	return info
}

func geminiImagesBody(images int) string {
	parts := make([]string, images)
	for i := range parts {
		parts[i] = `{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}`
	}
	return `{"candidates":[{"content":{"role":"model","parts":[` + strings.Join(parts, ",") + `]},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":20,"totalTokenCount":120}}`
}

// Gemini native generateContent bills every returned image as image_count, as
// /v1/images/generations does.
func TestGeminiTextGenerationHandlerBillsReturnedImageCount(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, images := range []int{1, 3} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-3-pro-image:generateContent", nil)
		info := newGeminiPerImageRelayInfo()
		resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(geminiImagesBody(images)))}

		usage, apiErr := GeminiTextGenerationHandler(c, info, resp)
		require.Nil(t, apiErr)
		require.NotNil(t, usage)
		require.NotNil(t, info.BillingImageCount)
		assert.Equal(t, images, *info.BillingImageCount)

		ok, quota, result := service.TryTieredSettle(info, billingexpr.TokenParams{P: 100, C: 20})
		require.True(t, ok)
		require.NotNil(t, result)
		assert.Equal(t, int(0.01*float64(images)*common.QuotaPerUnit), quota)
	}
}

// streamGenerateContent counts the images of every frame.
func TestGeminiTextGenerationStreamHandlerBillsReturnedImageCount(t *testing.T) {
	gin.SetMode(gin.TestMode)
	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() { constant.StreamingTimeout = oldStreamingTimeout })

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-3-pro-image:streamGenerateContent?alt=sse", nil)
	info := newGeminiPerImageRelayInfo()
	frame := geminiInlineFrame("image/png", "iVBORw0KGgo=")
	body := "data: " + frame + "\n\n" + "data: " + frame + "\n\n" + "data: " + geminiImagesBody(1) + "\n\n"
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}

	_, apiErr := GeminiTextGenerationStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, info.BillingImageCount)
	assert.Equal(t, 3, *info.BillingImageCount)
}

// Without a per-image expression the request price is unchanged.
func TestGeminiTextGenerationHandlerKeepsPerRequestPrice(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-3-pro-image:generateContent", nil)
	info := &relaycommon.RelayInfo{
		OriginModelName: "gemini-3-pro-image",
		ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "gemini-3-pro-image"},
	}
	info.PriceData.UsePrice = true
	info.SetEstimatePromptTokens(100)
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(geminiImagesBody(3)))}

	_, apiErr := GeminiTextGenerationHandler(c, info, resp)
	require.Nil(t, apiErr)
	assert.Nil(t, info.BillingImageCount)
	_, ok := info.PriceData.OtherRatios()["n"]
	assert.False(t, ok)
}
