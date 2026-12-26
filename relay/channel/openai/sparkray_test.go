package openai_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSparkRayAdaptorRequestURLs(t *testing.T) {
	defaultBaseURL := constant.GetChannelBaseURL(constant.ChannelTypeSparkRay)
	tests := []struct {
		name           string
		baseURL        string
		requestURLPath string
		relayMode      int
		relayFormat    types.RelayFormat
		want           string
	}{
		{
			name:           "chat completions",
			baseURL:        defaultBaseURL,
			requestURLPath: "/v1/chat/completions",
			relayMode:      relayconstant.RelayModeChatCompletions,
			want:           "https://api.sparkray.ai/v1/chat/completions",
		},
		{
			name:           "responses",
			baseURL:        defaultBaseURL,
			requestURLPath: "/v1/responses",
			relayMode:      relayconstant.RelayModeResponses,
			want:           "https://api.sparkray.ai/v1/responses",
		},
		{
			name:           "embeddings",
			baseURL:        defaultBaseURL,
			requestURLPath: "/v1/embeddings",
			relayMode:      relayconstant.RelayModeEmbeddings,
			want:           "https://api.sparkray.ai/v1/embeddings",
		},
		{
			name:           "images generations",
			baseURL:        defaultBaseURL,
			requestURLPath: "/v1/images/generations",
			relayMode:      relayconstant.RelayModeImagesGenerations,
			want:           "https://api.sparkray.ai/v1/images/generations",
		},
		{
			name:           "images edits",
			baseURL:        defaultBaseURL,
			requestURLPath: "/v1/images/edits",
			relayMode:      relayconstant.RelayModeImagesEdits,
			want:           "https://api.sparkray.ai/v1/images/edits",
		},
		{
			name:           "audio speech",
			baseURL:        defaultBaseURL,
			requestURLPath: "/v1/audio/speech",
			relayMode:      relayconstant.RelayModeAudioSpeech,
			want:           "https://api.sparkray.ai/v1/audio/speech",
		},
		{
			name:           "audio transcriptions",
			baseURL:        defaultBaseURL,
			requestURLPath: "/v1/audio/transcriptions",
			relayMode:      relayconstant.RelayModeAudioTranscription,
			want:           "https://api.sparkray.ai/v1/audio/transcriptions",
		},
		{
			name:           "claude protocol conversion routes to chat completions",
			baseURL:        defaultBaseURL,
			requestURLPath: "/v1/messages",
			relayMode:      relayconstant.RelayModeChatCompletions,
			relayFormat:    types.RelayFormatClaude,
			want:           "https://api.sparkray.ai/v1/chat/completions",
		},
		{
			name:           "custom base URL with path prefix",
			baseURL:        "https://gateway.example/proxy/sparkray",
			requestURLPath: "/v1/chat/completions",
			relayMode:      relayconstant.RelayModeChatCompletions,
			want:           "https://gateway.example/proxy/sparkray/v1/chat/completions",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			adaptor := &openai.Adaptor{}
			info := &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:    constant.ChannelTypeSparkRay,
					ChannelBaseUrl: tt.baseURL,
				},
				RequestURLPath: tt.requestURLPath,
				RelayMode:      tt.relayMode,
				RelayFormat:    tt.relayFormat,
			}
			adaptor.Init(info)

			url, err := adaptor.GetRequestURL(info)
			require.NoError(t, err)
			assert.Equal(t, tt.want, url)
		})
	}
}

func TestSparkRayAdaptorPreservesStreamUsageOption(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	stream := true
	request := &dto.GeneralOpenAIRequest{
		Model:         "deepseek/v4.1-flash/chat",
		Stream:        &stream,
		StreamOptions: &dto.StreamOptions{IncludeUsage: true},
	}
	info := &relaycommon.RelayInfo{
		OriginModelName: "deepseek/v4.1-flash/chat",
		IsStream:        true,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeSparkRay,
			ChannelBaseUrl:    constant.GetChannelBaseURL(constant.ChannelTypeSparkRay),
			UpstreamModelName: "deepseek/v4.1-flash/chat",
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

func TestSparkRayAdaptorClearsProjectedReasoning(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	request := &dto.GeneralOpenAIRequest{
		Model:     "anthropic/claude-sonnet-5.6/chat",
		Reasoning: json.RawMessage(`{"effort":"high"}`),
	}
	info := &relaycommon.RelayInfo{
		OriginModelName: "anthropic/claude-sonnet-5.6/chat",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeSparkRay,
			ChannelBaseUrl:    constant.GetChannelBaseURL(constant.ChannelTypeSparkRay),
			UpstreamModelName: "anthropic/claude-sonnet-5.6/chat",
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
	var payload map[string]any
	require.NoError(t, common.Unmarshal(body, &payload))
	assert.Equal(t, "high", payload["reasoning_effort"])
	assert.NotContains(t, payload, "reasoning")
}

func TestSparkRayAdaptorAuthHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	adaptor := &openai.Adaptor{}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:    constant.ChannelTypeSparkRay,
			ChannelBaseUrl: constant.GetChannelBaseURL(constant.ChannelTypeSparkRay),
			ApiKey:         "test-sparkray-key",
		},
		RequestURLPath: "/v1/chat/completions",
		RelayMode:      relayconstant.RelayModeChatCompletions,
	}
	adaptor.Init(info)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	headers := http.Header{}
	require.NoError(t, adaptor.SetupRequestHeader(c, &headers, info))
	assert.Equal(t, "Bearer test-sparkray-key", headers.Get("Authorization"))
	assert.Empty(t, headers.Get("HTTP-Referer"))
	assert.Empty(t, headers.Get("X-OpenRouter-Title"))
	assert.NotContains(t, headers, "X-Opencode-Session")
}

func TestSparkRayAdaptorIdentityAndStreamOptions(t *testing.T) {
	adaptor := &openai.Adaptor{}
	adaptor.Init(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
		ChannelType: constant.ChannelTypeSparkRay,
	}})
	assert.Equal(t, "sparkray", adaptor.GetChannelName())
	assert.Empty(t, adaptor.GetModelList())

	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	common.SetContextKey(ctx, constant.ContextKeyChannelType, constant.ChannelTypeSparkRay)
	info := &relaycommon.RelayInfo{}
	info.InitChannelMeta(ctx)
	assert.True(t, info.SupportStreamOptions)
}
