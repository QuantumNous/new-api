package sub2api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/channel/baidu"
	"github.com/QuantumNous/new-api/relay/channel/cloudflare"
	"github.com/QuantumNous/new-api/relay/channel/gemini"
	"github.com/QuantumNous/new-api/relay/channel/newapi"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	"github.com/QuantumNous/new-api/relay/channel/replicate"
	"github.com/QuantumNous/new-api/relay/channel/vertex"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetRequestURLAlphaSearch(t *testing.T) {
	adaptor := &Adaptor{}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:    constant.ChannelTypeSub2API,
			ChannelBaseUrl: "https://sub2api.example",
		},
		RequestURLPath: "/v1/alpha/search",
		RelayMode:      relayconstant.RelayModeAlphaSearch,
	}

	url, err := adaptor.GetRequestURL(info)
	require.NoError(t, err)
	assert.Equal(t, "https://sub2api.example/v1/alpha/search", url)
}

func TestAdaptorInheritsNewAPIResponsesCompactSupport(t *testing.T) {
	adaptor := &Adaptor{}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:    constant.ChannelTypeSub2API,
			ChannelBaseUrl: "https://sub2api.example",
		},
		RequestURLPath: "/v1/responses/compact",
		RelayMode:      relayconstant.RelayModeResponsesCompact,
	}

	url, err := adaptor.GetRequestURL(info)

	require.NoError(t, err)
	assert.Equal(t, "https://sub2api.example/v1/responses/compact", url)
	assert.Equal(t, "sub2api", adaptor.GetChannelName())
	assert.Empty(t, adaptor.GetModelList())
}

func TestConvertClaudeRequestPreservesAdaptiveThinkingForCompatibleModel(t *testing.T) {
	adaptor := &Adaptor{}
	maxTokens := uint(8192)
	temperature := 0.2
	topP := 0.99
	request := &dto.ClaudeRequest{
		Model:        "gpt-5.6-sol",
		MaxTokens:    &maxTokens,
		Temperature:  &temperature,
		TopP:         &topP,
		Thinking:     &dto.Thinking{Type: "adaptive", Display: "summarized"},
		OutputConfig: json.RawMessage(`{"effort":"xhigh","provider_option":true}`),
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: "hello"},
		},
	}
	info := &relaycommon.RelayInfo{
		OriginModelName: "gpt-5.6-sol",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeSub2API,
		},
	}

	converted, err := adaptor.ConvertClaudeRequest(nil, info, request)

	require.NoError(t, err)
	assert.Same(t, request, converted)
	require.NotNil(t, request.Thinking)
	assert.Equal(t, "adaptive", request.Thinking.Type)
	assert.Equal(t, "summarized", request.Thinking.Display)
	assert.JSONEq(t, `{"effort":"xhigh","provider_option":true}`, string(request.OutputConfig))
	assert.Same(t, &temperature, request.Temperature)
	assert.Same(t, &topP, request.TopP)
	assert.Equal(t, "xhigh", info.ReasoningEffort)
	assert.Equal(t, "gpt-5.6-sol", info.UpstreamModelName)
}

func TestGeminiGetRequestURLRebuildsCanonicalPath(t *testing.T) {
	tests := []struct {
		name    string
		info    *relaycommon.RelayInfo
		wantURL string
		wantErr bool
	}{
		{
			name: "rebuilds generateContent with mapped upstream model and drops traversal and key query",
			info: &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:       constant.ChannelTypeNewAPI,
					ChannelBaseUrl:    "https://upstream.example",
					UpstreamModelName: "gemini-2.5-flash-mapped",
				},
				OriginModelName: "gemini-2.5-flash",
				RelayFormat:     types.RelayFormatGemini,
				RelayMode:       relayconstant.RelayModeGemini,
				RequestURLPath:  "/v1beta/models/gemini-2.5-flash:generateContent/../gemini-2.5-pro:generateContent?key=sk-client-secret",
			},
			wantURL: "https://upstream.example/v1beta/models/gemini-2.5-flash-mapped:generateContent",
		},
		{
			name: "rebuilds canonical URL for slash-namespaced vendor/model mapping",
			info: &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:       constant.ChannelTypeNewAPI,
					ChannelBaseUrl:    "https://upstream.example",
					UpstreamModelName: "google/gemini-2.5-flash-mapped",
				},
				OriginModelName: "google/gemini-2.5-flash",
				RelayFormat:     types.RelayFormatGemini,
				RelayMode:       relayconstant.RelayModeGemini,
				RequestURLPath:  "/v1beta/models/google/gemini-2.5-flash:generateContent?key=sk-client-secret",
			},
			wantURL: "https://upstream.example/v1beta/models/google/gemini-2.5-flash-mapped:generateContent",
		},
		{
			name: "preserves v1 version and adds alt=sse for streaming",
			info: &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:       constant.ChannelTypeSub2API,
					ChannelBaseUrl:    "https://sub2api.example",
					UpstreamModelName: "gemini-2.5-pro",
				},
				RelayFormat:    types.RelayFormatGemini,
				RelayMode:      relayconstant.RelayModeGemini,
				IsStream:       true,
				RequestURLPath: "/v1/models/gemini-2.5-pro:streamGenerateContent?key=sk-client-secret",
			},
			wantURL: "https://sub2api.example/v1/models/gemini-2.5-pro:streamGenerateContent?alt=sse",
		},
		{
			name: "preserves decoded v1 version when fixed prefix contains percent-encoded characters",
			info: &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:       constant.ChannelTypeSub2API,
					ChannelBaseUrl:    "https://sub2api.example",
					UpstreamModelName: "gemini-2.5-pro",
				},
				RelayFormat:    types.RelayFormatGemini,
				RelayMode:      relayconstant.RelayModeGemini,
				IsStream:       true,
				RequestURLPath: "/%761/models/gemini-2.5-pro:streamGenerateContent?key=sk-client-secret",
			},
			wantURL: "https://sub2api.example/v1/models/gemini-2.5-pro:streamGenerateContent?alt=sse",
		},
		{
			name: "rebuilds embedContent from validated embedding request",
			info: &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:       constant.ChannelTypeNewAPI,
					ChannelBaseUrl:    "https://upstream.example",
					UpstreamModelName: "gemini-embedding-001",
				},
				RelayFormat:    types.RelayFormatGemini,
				RelayMode:      relayconstant.RelayModeGemini,
				Request:        &dto.GeminiEmbeddingRequest{},
				RequestURLPath: "/v1beta/models/alias:embedContent?key=sk-secret",
			},
			wantURL: "https://upstream.example/v1beta/models/gemini-embedding-001:embedContent",
		},
		{
			name: "rebuilds batchEmbedContents from validated batch embedding request",
			info: &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:       constant.ChannelTypeSub2API,
					ChannelBaseUrl:    "https://sub2api.example",
					UpstreamModelName: "text-embedding-004",
				},
				RelayFormat:            types.RelayFormatGemini,
				RelayMode:              relayconstant.RelayModeGemini,
				Request:                &dto.GeminiBatchEmbeddingRequest{},
				IsGeminiBatchEmbedding: true,
				RequestURLPath:         "/v1beta/models/alias:batchEmbedContents",
			},
			wantURL: "https://sub2api.example/v1beta/models/text-embedding-004:batchEmbedContents",
		},
		{
			name: "rejects traversal in upstream model name",
			info: &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:       constant.ChannelTypeNewAPI,
					ChannelBaseUrl:    "https://upstream.example",
					UpstreamModelName: "../expensive-model",
				},
				RelayFormat:    types.RelayFormatGemini,
				RelayMode:      relayconstant.RelayModeGemini,
				RequestURLPath: "/v1beta/models/gemini-2.5-flash:generateContent",
			},
			wantErr: true,
		},
		{
			name: "rejects wildcard fragment traversal in upstream model name",
			info: &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:       constant.ChannelTypeNewAPI,
					ChannelBaseUrl:    "https://upstream.example",
					UpstreamModelName: "gpt-4-gizmo-/../gemini-2.5-pro:generateContent#",
				},
				RelayFormat:    types.RelayFormatGemini,
				RelayMode:      relayconstant.RelayModeGemini,
				RequestURLPath: "/v1beta/models/gemini-2.5-flash:generateContent",
			},
			wantErr: true,
		},
	}

	adaptors := []struct {
		name string
		get  func(*relaycommon.RelayInfo) (string, error)
	}{
		{name: "newapi", get: (&newapi.Adaptor{}).GetRequestURL},
		{name: "sub2api", get: (&Adaptor{}).GetRequestURL},
	}

	for _, adaptor := range adaptors {
		for _, tt := range tests {
			t.Run(adaptor.name+"/"+tt.name, func(t *testing.T) {
				got, err := adaptor.get(tt.info)
				if tt.wantErr {
					require.Error(t, err)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, tt.wantURL, got)
			})
		}
	}
}

func TestAdaptorsValidateUpstreamModelPathAndSanitizeToString(t *testing.T) {
	const badModel = "gpt-4-gizmo-/../gemini-2.5-pro:generateContent#"

	t.Run("gemini", func(t *testing.T) {
		got, err := (&gemini.Adaptor{}).GetRequestURL(&relaycommon.RelayInfo{
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelBaseUrl:    "https://generativelanguage.googleapis.com",
				UpstreamModelName: "google/gemini-2.5-flash",
			},
			RelayMode: relayconstant.RelayModeGemini,
		})
		require.NoError(t, err)
		assert.Equal(t, "https://generativelanguage.googleapis.com/v1beta/models/google/gemini-2.5-flash:generateContent", got)

		_, err = (&gemini.Adaptor{}).GetRequestURL(&relaycommon.RelayInfo{
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelBaseUrl:    "https://generativelanguage.googleapis.com",
				UpstreamModelName: badModel,
			},
			RelayMode: relayconstant.RelayModeGemini,
		})
		require.Error(t, err)
	})

	t.Run("vertex", func(t *testing.T) {
		va := &vertex.Adaptor{RequestMode: vertex.RequestModeGemini}
		_, err := va.GetRequestURL(&relaycommon.RelayInfo{
			OriginModelName: "gemini-2.5-flash",
			ChannelMeta: &relaycommon.ChannelMeta{
				ApiVersion:        `{"default":"global"}`,
				ApiKey:            "k",
				UpstreamModelName: badModel,
				ChannelOtherSettings: dto.ChannelOtherSettings{
					VertexKeyType: dto.VertexKeyTypeAPIKey,
				},
			},
		})
		require.Error(t, err)
	})

	t.Run("cloudflare", func(t *testing.T) {
		got, err := (&cloudflare.Adaptor{}).GetRequestURL(&relaycommon.RelayInfo{
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelBaseUrl:    "https://api.cloudflare.com",
				ApiVersion:        "acct",
				UpstreamModelName: "@cf/meta/llama-3.1-8b-instruct",
			},
			RelayMode: relayconstant.RelayModeCompletions,
		})
		require.NoError(t, err)
		assert.Equal(t, "https://api.cloudflare.com/client/v4/accounts/acct/ai/run/@cf/meta/llama-3.1-8b-instruct", got)

		_, err = (&cloudflare.Adaptor{}).GetRequestURL(&relaycommon.RelayInfo{
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelBaseUrl:    "https://api.cloudflare.com",
				ApiVersion:        "acct",
				UpstreamModelName: badModel,
			},
			RelayMode: relayconstant.RelayModeCompletions,
		})
		require.Error(t, err)
	})

	t.Run("replicate", func(t *testing.T) {
		gin.SetMode(gin.TestMode)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)

		okInfo := &relaycommon.RelayInfo{
			ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "black-forest-labs/flux-1.1-pro"},
		}
		_, err := (&replicate.Adaptor{}).ConvertImageRequest(c, okInfo, dto.ImageRequest{Prompt: "hi"})
		require.NoError(t, err)
		assert.Equal(t, "/v1/models/black-forest-labs/flux-1.1-pro/predictions", okInfo.RequestURLPath)

		badInfo := &relaycommon.RelayInfo{
			ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: badModel},
		}
		_, err = (&replicate.Adaptor{}).ConvertImageRequest(c, badInfo, dto.ImageRequest{Prompt: "hi"})
		require.Error(t, err)
	})

	t.Run("baidu", func(t *testing.T) {
		_, err := (&baidu.Adaptor{}).GetRequestURL(&relaycommon.RelayInfo{
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelBaseUrl:    "https://aip.baidubce.com",
				UpstreamModelName: badModel,
			},
		})
		require.Error(t, err)
	})

	t.Run("azure", func(t *testing.T) {
		got, err := (&openai.Adaptor{}).GetRequestURL(&relaycommon.RelayInfo{
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelType:       constant.ChannelTypeAzure,
				ChannelBaseUrl:    "https://az.example",
				UpstreamModelName: "gpt-4o",
				ChannelCreateTime: constant.AzureNoRemoveDotTime + 1,
			},
			RequestURLPath: "/v1/chat/completions",
		})
		require.NoError(t, err)
		assert.Contains(t, got, "/openai/deployments/gpt-4o/chat/completions")

		_, err = (&openai.Adaptor{}).GetRequestURL(&relaycommon.RelayInfo{
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelType:       constant.ChannelTypeAzure,
				ChannelBaseUrl:    "https://az.example",
				UpstreamModelName: badModel,
				ChannelCreateTime: constant.AzureNoRemoveDotTime + 1,
			},
			RequestURLPath: "/v1/chat/completions",
		})
		require.Error(t, err)
	})

	t.Run("relay_info_to_string_sanitizes_key_query", func(t *testing.T) {
		info := &relaycommon.RelayInfo{
			RequestURLPath: "/v1/chat/completions?key=sk-secret&alt=sse",
		}
		got := info.ToString()
		assert.NotContains(t, got, "sk-secret")
		assert.Contains(t, got, "masked")
	})
}
