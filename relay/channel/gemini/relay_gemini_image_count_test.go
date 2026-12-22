package gemini

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	geminiPerImageExpr     = `tier("image", fixed(0.01)) * image_count`
	geminiImagePart        = `{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}`
	geminiThoughtImagePart = `{"thought":true,"inlineData":{"mimeType":"image/png","data":"ZHJhZnQ="}}`
	geminiImageCandidates  = `{"candidates":[{"index":0,"content":{"parts":[` + geminiImagePart + `]}},{"index":1,"content":{"parts":[` + geminiImagePart + `]}}],"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":20,"totalTokenCount":120}}`
)

func newGeminiPerImageRelayInfo(estimated int) *relaycommon.RelayInfo {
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
			QuotaPerUnit:        500000,
			EstimatedImageCount: &estimated,
		},
	}
	info.SetEstimatePromptTokens(100)
	return info
}

func geminiImagesBody(parts ...string) string {
	return `{"candidates":[{"content":{"role":"model","parts":[` + strings.Join(parts, ",") + `]},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":20,"totalTokenCount":120}}`
}

func TestGeminiTextGenerationHandlerBillsReturnedImageCount(t *testing.T) {
	gin.SetMode(gin.TestMode)
	// Final images can carry a thought signature without being thoughts.
	const signed = `{"thoughtSignature":"c2ln","inlineData":{"mimeType":"image/png","data":"ZmluYWw="}}`
	const empty = `{"inlineData":{"mimeType":"image/png","data":" "}}`
	const audio = `{"inlineData":{"mimeType":"audio/wav","data":"UklGRg=="}}`
	tooMany := strings.Repeat(geminiImagePart+",", dto.MaxImageN) + geminiImagePart
	for _, tc := range []struct {
		name, body                       string
		reserved, want, completionTokens int
	}{
		{"single", geminiImagesBody(geminiImagePart), 1, 1, 20},
		{"multiple", geminiImagesBody(geminiImagePart, geminiImagePart, geminiImagePart), 1, 3, 20},
		{"all native candidates", geminiImageCandidates, 1, 2, 20},
		{"drafts and signed final", geminiImagesBody(geminiThoughtImagePart, geminiThoughtImagePart, signed), 2, 1, 20},
		{"skip empty data and audio", geminiImagesBody(empty, audio, geminiImagePart, signed), 1, 2, 20},
		{"draft only keeps reservation", geminiImagesBody(geminiThoughtImagePart), 2, 2, 20},
		{"over limit keeps reservation", geminiImagesBody(tooMany), 2, 2, 20},
		// Token estimation still includes all three inline images.
		{"without usage", `{"candidates":[{"content":{"parts":[` + geminiThoughtImagePart + "," + geminiImagePart + "," + signed + `]}}]}`, 1, 2, 4200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-3-pro-image:generateContent", nil)
			info := newGeminiPerImageRelayInfo(tc.reserved)
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(tc.body))}

			usage, apiErr := GeminiTextGenerationHandler(c, info, resp)
			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			assert.Equal(t, tc.body, recorder.Body.String())
			assert.Equal(t, tc.completionTokens, usage.CompletionTokens)

			ok, quota, result := service.TryTieredSettle(info, billingexpr.TokenParams{P: float64(usage.PromptTokens), C: float64(usage.CompletionTokens)})
			require.True(t, ok)
			require.NotNil(t, result)
			other := model.NewLogOther()
			service.InjectTieredBillingInfo(other, info, result)
			assert.Equal(t, tc.want, other.Snapshot()["image_count"])
			assert.Equal(t, 5000*tc.want, quota)
		})
	}
}

func TestGeminiTextGenerationStreamHandlerBillsReturnedImageCount(t *testing.T) {
	gin.SetMode(gin.TestMode)
	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() { constant.StreamingTimeout = oldStreamingTimeout })

	frame := "data: " + geminiInlineFrame("image/png", "iVBORw0KGgo=") + "\n\n"
	draft := "data: " + `{"candidates":[{"content":{"parts":[` + geminiThoughtImagePart + `]}}]}` + "\n\n"
	final := "data: " + geminiImagesBody(geminiImagePart) + "\n\n"
	for _, tc := range []struct {
		name           string
		body           io.Reader
		reserved, want int
	}{
		{"multiple frames", strings.NewReader(frame + frame + final), 1, 3},
		{"skip drafts", strings.NewReader(draft + draft + final), 1, 1},
		{"complete stream lowers reservation", strings.NewReader(final), 3, 1},
		{"bare EOF keeps reservation", strings.NewReader(frame), 3, 3},
		{"bare EOF can raise reservation", strings.NewReader(frame + frame), 1, 2},
		{"explicit done lowers reservation", strings.NewReader(frame + "data: [DONE]\n\n"), 3, 1},
		{"interrupted stream keeps reservation", io.MultiReader(strings.NewReader(frame), iotest.ErrReader(io.ErrUnexpectedEOF)), 3, 3},
		{"interrupted stream can raise reservation", io.MultiReader(strings.NewReader(frame+frame), iotest.ErrReader(io.ErrUnexpectedEOF)), 1, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-3-pro-image:streamGenerateContent?alt=sse", nil)
			info := newGeminiPerImageRelayInfo(tc.reserved)
			info.IsStream = true
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(tc.body)}

			_, apiErr := GeminiTextGenerationStreamHandler(c, info, resp)
			require.Nil(t, apiErr)
			ok, quota, result := service.TryTieredSettle(info, billingexpr.TokenParams{P: 100, C: 20})
			require.True(t, ok)
			require.NotNil(t, result)
			require.NotNil(t, result.ImageCount)
			assert.Equal(t, tc.want, *result.ImageCount)
			assert.Equal(t, 5000*tc.want, quota)
		})
	}

	t.Run("failed attempt does not publish a partial image count", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-3-pro-image:streamGenerateContent?alt=sse", nil)
		info := newGeminiPerImageRelayInfo(1)
		info.IsStream = true
		body := frame + frame + "data: {invalid}\n\n"
		resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
		_, apiErr := GeminiTextGenerationStreamHandler(c, info, resp)
		require.NotNil(t, apiErr)
		assert.Nil(t, info.BillingImageCount)
	})
}

func TestGeminiResponsesDoesNotBillDiscardedCandidates(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	info := newGeminiResponsesRelayInfo(false)
	info.TieredBillingSnapshot = newGeminiPerImageRelayInfo(1).TieredBillingSnapshot
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(geminiImageCandidates))}
	_, apiErr := GeminiResponsesHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.Equal(t, 1, strings.Count(recorder.Body.String(), "image/png"))
	ok, quota, _ := service.TryTieredSettle(info, billingexpr.TokenParams{})
	require.True(t, ok)
	assert.Equal(t, 5000, quota)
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
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(geminiImagesBody(geminiImagePart, geminiImagePart, geminiImagePart)))}

	_, apiErr := GeminiTextGenerationHandler(c, info, resp)
	require.Nil(t, apiErr)
	assert.Nil(t, info.BillingImageCount)
	_, ok := info.PriceData.OtherRatios()["n"]
	assert.False(t, ok)
}
