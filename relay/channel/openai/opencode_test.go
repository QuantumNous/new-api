package openai

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenCodeAdaptorRequestURLs(t *testing.T) {
	adaptor := &Adaptor{ChannelType: constant.ChannelTypeOpenCode}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:    constant.ChannelTypeOpenCode,
			ChannelBaseUrl: constant.GetChannelBaseURL(constant.ChannelTypeOpenCode),
		},
	}

	for _, path := range []string{"/v1/chat/completions", "/v1/responses", "/v1/embeddings"} {
		info.RequestURLPath = path
		url, err := adaptor.GetRequestURL(info)
		require.NoError(t, err)
		assert.Equal(t, "https://opencode.ai/inference/openai"+path, url)
	}
}

func TestOpenCodeAdaptorPassesThroughClientSessionHeader(t *testing.T) {
	adaptor := &Adaptor{ChannelType: constant.ChannelTypeOpenCode}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:    constant.ChannelTypeOpenCode,
			ChannelBaseUrl: constant.GetChannelBaseURL(constant.ChannelTypeOpenCode),
			ApiKey:         "test-opencode-key",
		},
		RequestURLPath: "/v1/chat/completions",
		RelayMode:      relayconstant.RelayModeChatCompletions,
	}

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Request.Header.Set("x-opencode-session", "sess-123")
	headers := http.Header{}
	require.NoError(t, adaptor.SetupRequestHeader(c, &headers, info))
	assert.Equal(t, "Bearer test-opencode-key", headers.Get("Authorization"))
	assert.Equal(t, "sess-123", headers.Get("X-Opencode-Session"))
	assert.Empty(t, headers.Get("HTTP-Referer"))
	assert.Empty(t, headers.Get("X-OpenRouter-Title"))

	withoutSession, _ := gin.CreateTestContext(httptest.NewRecorder())
	withoutSession.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	headersWithoutSession := http.Header{}
	require.NoError(t, adaptor.SetupRequestHeader(withoutSession, &headersWithoutSession, info))
	_, present := headersWithoutSession["X-Opencode-Session"]
	assert.False(t, present)
}

func TestOpenCodeAdaptorIdentityAndStreamOptions(t *testing.T) {
	adaptor := &Adaptor{}
	adaptor.Init(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
		ChannelType: constant.ChannelTypeOpenCode,
	}})
	assert.Equal(t, "opencode", adaptor.GetChannelName())
	assert.Empty(t, adaptor.GetModelList())

	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeOpenCode)
	info := &relaycommon.RelayInfo{}
	info.InitChannelMeta(ctx)
	assert.True(t, info.SupportStreamOptions)
}
