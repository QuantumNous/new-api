package openai_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenCodeAdaptorRequestURLs(t *testing.T) {
	defaultBaseURL := constant.GetChannelBaseURL(constant.ChannelTypeOpenCode)
	tests := []struct {
		name           string
		baseURL        string
		requestURLPath string
		relayMode      int
		want           string
	}{
		{
			name:           "chat completions",
			baseURL:        defaultBaseURL,
			requestURLPath: "/v1/chat/completions",
			relayMode:      relayconstant.RelayModeChatCompletions,
			want:           "https://opencode.ai/inference/openai/v1/chat/completions",
		},
		{
			name:           "responses",
			baseURL:        defaultBaseURL,
			requestURLPath: "/v1/responses",
			relayMode:      relayconstant.RelayModeResponses,
			want:           "https://opencode.ai/inference/openai/v1/responses",
		},
		{
			name:           "embeddings",
			baseURL:        defaultBaseURL,
			requestURLPath: "/v1/embeddings",
			relayMode:      relayconstant.RelayModeEmbeddings,
			want:           "https://opencode.ai/inference/openai/v1/embeddings",
		},
		{
			name:           "audio speech",
			baseURL:        defaultBaseURL,
			requestURLPath: "/v1/audio/speech",
			relayMode:      relayconstant.RelayModeAudioSpeech,
			want:           "https://opencode.ai/inference/openai/v1/audio/speech",
		},
		{
			name:           "audio transcriptions",
			baseURL:        defaultBaseURL,
			requestURLPath: "/v1/audio/transcriptions",
			relayMode:      relayconstant.RelayModeAudioTranscription,
			want:           "https://opencode.ai/inference/openai/v1/audio/transcriptions",
		},
		{
			name:           "custom base URL with path prefix",
			baseURL:        "https://gateway.example/proxy/opencode",
			requestURLPath: "/v1/chat/completions",
			relayMode:      relayconstant.RelayModeChatCompletions,
			want:           "https://gateway.example/proxy/opencode/v1/chat/completions",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			adaptor := &openai.Adaptor{}
			info := &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:    constant.ChannelTypeOpenCode,
					ChannelBaseUrl: tt.baseURL,
				},
				RequestURLPath: tt.requestURLPath,
				RelayMode:      tt.relayMode,
			}
			adaptor.Init(info)

			url, err := adaptor.GetRequestURL(info)
			require.NoError(t, err)
			assert.Equal(t, tt.want, url)
		})
	}
}

func TestOpenCodeAdaptorPreservesStreamUsageOption(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	stream := true
	request := &dto.GeneralOpenAIRequest{
		Model:         "deepseek-v4.1-flash",
		Stream:        &stream,
		StreamOptions: &dto.StreamOptions{IncludeUsage: true},
	}
	info := &relaycommon.RelayInfo{
		OriginModelName: "deepseek-v4.1-flash",
		IsStream:        true,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeOpenCode,
			ChannelBaseUrl:    constant.GetChannelBaseURL(constant.ChannelTypeOpenCode),
			UpstreamModelName: "deepseek-v4.1-flash",
		},
	}
	adaptor := &openai.Adaptor{}
	adaptor.Init(info)

	converted, err := adaptor.ConvertOpenAIRequest(c, info, request)
	require.NoError(t, err)
	convertedRequest, ok := converted.(*dto.GeneralOpenAIRequest)
	require.True(t, ok)

	body, err := common.Marshal(convertedRequest)
	require.NoError(t, err)
	var payload struct {
		Stream        bool `json:"stream"`
		StreamOptions *struct {
			IncludeUsage bool `json:"include_usage"`
		} `json:"stream_options"`
	}
	require.NoError(t, common.Unmarshal(body, &payload))
	assert.True(t, payload.Stream)
	require.NotNil(t, payload.StreamOptions)
	assert.True(t, payload.StreamOptions.IncludeUsage)
}

func TestOpenCodeAdaptorSessionHeaderPassthrough(t *testing.T) {
	tests := []struct {
		name        string
		channelType int
		session     string
		wantSession string
	}{
		{
			name:        "forwards client session header",
			channelType: constant.ChannelTypeOpenCode,
			session:     "sess-123",
			wantSession: "sess-123",
		},
		{
			name:        "ignores whitespace-only session header",
			channelType: constant.ChannelTypeOpenCode,
			session:     "   ",
		},
		{
			name:        "ignores missing session header",
			channelType: constant.ChannelTypeOpenCode,
		},
		{
			name:        "does not forward for non-OpenCode channels",
			channelType: constant.ChannelTypeOpenAI,
			session:     "sess-123",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			adaptor := &openai.Adaptor{}
			info := &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:    tt.channelType,
					ChannelBaseUrl: constant.GetChannelBaseURL(tt.channelType),
					ApiKey:         "test-opencode-key",
				},
				RequestURLPath: "/v1/chat/completions",
				RelayMode:      relayconstant.RelayModeChatCompletions,
			}
			adaptor.Init(info)

			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			if tt.session != "" {
				c.Request.Header.Set("x-opencode-session", tt.session)
			}
			headers := http.Header{}
			require.NoError(t, adaptor.SetupRequestHeader(c, &headers, info))
			assert.Equal(t, "Bearer test-opencode-key", headers.Get("Authorization"))
			assert.Equal(t, tt.wantSession, headers.Get("X-Opencode-Session"))
			assert.Empty(t, headers.Get("HTTP-Referer"))
			assert.Empty(t, headers.Get("X-OpenRouter-Title"))
		})
	}
}

func TestOpenCodeAdaptorIdentityAndStreamOptions(t *testing.T) {
	adaptor := &openai.Adaptor{}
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

func TestOpenCodeModelDiscovery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var gotMethod, gotPath, gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"deepseek-v4.1-flash"},{"id":"bge-m3"}]}`))
	}))
	t.Cleanup(upstream.Close)

	requestBody, err := common.Marshal(map[string]any{
		"type":     constant.ChannelTypeOpenCode,
		"base_url": upstream.URL,
		"key":      "test-opencode-key",
	})
	require.NoError(t, err)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/channel/fetch_models", bytes.NewReader(requestBody))
	c.Request.Header.Set("Content-Type", "application/json")

	controller.FetchModels(c)

	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool     `json:"success"`
		Message string   `json:"message"`
		Data    []string `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success, response.Message)
	assert.Equal(t, []string{"deepseek-v4.1-flash", "bge-m3"}, response.Data)
	assert.Equal(t, http.MethodGet, gotMethod)
	assert.Equal(t, "/v1/models", gotPath)
	assert.Equal(t, "Bearer test-opencode-key", gotAuth)
}
