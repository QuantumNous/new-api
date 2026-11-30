package openai

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newAzureRouterInfo(relayMode int, format types.RelayFormat, path, model string, settings dto.ChannelOtherSettings) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		RelayMode:       relayMode,
		RelayFormat:     format,
		RequestURLPath:  path,
		OriginModelName: model,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:          constant.ChannelTypeAzure,
			ChannelBaseUrl:       "https://example.openai.azure.com",
			ApiVersion:           "2025-04-01-preview",
			ChannelCreateTime:    time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC).Unix(),
			UpstreamModelName:    model,
			ChannelOtherSettings: settings,
		},
	}
}

func TestAzureModelRouterRequestURL(t *testing.T) {
	enabled := dto.ChannelOtherSettings{AzureModelRouterEnabled: true}
	custom := dto.ChannelOtherSettings{AzureModelRouterEnabled: true, AzureModelRouterDeployment: " my-router "}

	tests := []struct {
		name     string
		info     *relaycommon.RelayInfo
		expected string
	}{
		{
			name:     "chat for a gpt model uses the default router deployment",
			info:     newAzureRouterInfo(relayconstant.RelayModeChatCompletions, types.RelayFormatOpenAI, "/v1/chat/completions", "gpt-4.1", enabled),
			expected: "https://example.openai.azure.com/openai/deployments/model-router/chat/completions?api-version=2025-04-01-preview",
		},
		{
			name:     "chat for a non-gpt model also uses the router",
			info:     newAzureRouterInfo(relayconstant.RelayModeChatCompletions, types.RelayFormatOpenAI, "/v1/chat/completions", "DeepSeek-V3.1", enabled),
			expected: "https://example.openai.azure.com/openai/deployments/model-router/chat/completions?api-version=2025-04-01-preview",
		},
		{
			name:     "custom deployment name is trimmed",
			info:     newAzureRouterInfo(relayconstant.RelayModeChatCompletions, types.RelayFormatOpenAI, "/v1/chat/completions", "gpt-5", custom),
			expected: "https://example.openai.azure.com/openai/deployments/my-router/chat/completions?api-version=2025-04-01-preview",
		},
		{
			name:     "claude messages relayed as chat use the router",
			info:     newAzureRouterInfo(relayconstant.RelayModeUnknown, types.RelayFormatClaude, "/v1/messages", "claude-sonnet-5", enabled),
			expected: "https://example.openai.azure.com/openai/deployments/model-router/chat/completions?api-version=2025-04-01-preview",
		},
		{
			name:     "disabled router keeps the model deployment",
			info:     newAzureRouterInfo(relayconstant.RelayModeChatCompletions, types.RelayFormatOpenAI, "/v1/chat/completions", "gpt-4.1", dto.ChannelOtherSettings{}),
			expected: "https://example.openai.azure.com/openai/deployments/gpt-4.1/chat/completions?api-version=2025-04-01-preview",
		},
		{
			name:     "embeddings are not routed",
			info:     newAzureRouterInfo(relayconstant.RelayModeEmbeddings, types.RelayFormatOpenAI, "/v1/embeddings", "text-embedding-3-small", enabled),
			expected: "https://example.openai.azure.com/openai/deployments/text-embedding-3-small/embeddings?api-version=2025-04-01-preview",
		},
		{
			name:     "images are not routed",
			info:     newAzureRouterInfo(relayconstant.RelayModeImagesGenerations, types.RelayFormatOpenAI, "/v1/images/generations", "gpt-image-1", enabled),
			expected: "https://example.openai.azure.com/openai/deployments/gpt-image-1/images/generations?api-version=2025-04-01-preview",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url, err := (&Adaptor{}).GetRequestURL(tt.info)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, url)
		})
	}
}

func TestAzureModelRouterIgnoredOutsideAzure(t *testing.T) {
	info := newAzureRouterInfo(relayconstant.RelayModeChatCompletions, types.RelayFormatOpenAI, "/v1/chat/completions", "gpt-4.1", dto.ChannelOtherSettings{AzureModelRouterEnabled: true})
	info.ChannelType = constant.ChannelTypeOpenAI
	_, ok := azureModelRouterDeployment(info)
	assert.False(t, ok)
}

func TestAzureModelRouterChatRequestBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)

	t.Run("routes model and moves max_tokens", func(t *testing.T) {
		info := newAzureRouterInfo(relayconstant.RelayModeChatCompletions, types.RelayFormatOpenAI, "/v1/chat/completions", "gpt-4o", dto.ChannelOtherSettings{AzureModelRouterEnabled: true})
		request := &dto.GeneralOpenAIRequest{
			Model:       "gpt-4o",
			MaxTokens:   lo.ToPtr(uint(256)),
			Temperature: lo.ToPtr(0.2),
			Messages:    []dto.Message{{Role: "user", Content: "hi"}},
		}
		converted, err := (&Adaptor{}).ConvertOpenAIRequest(c, info, request)
		require.NoError(t, err)
		out := converted.(*dto.GeneralOpenAIRequest)
		assert.Equal(t, "model-router", out.Model)
		assert.Nil(t, out.MaxTokens)
		assert.Equal(t, uint(256), lo.FromPtr(out.MaxCompletionTokens))
		assert.Equal(t, 0.2, lo.FromPtr(out.Temperature))
		assert.Equal(t, "gpt-4o", info.UpstreamModelName, "the requested model stays the upstream model for billing and logs")
	})

	t.Run("explicit max_completion_tokens wins", func(t *testing.T) {
		info := newAzureRouterInfo(relayconstant.RelayModeChatCompletions, types.RelayFormatOpenAI, "/v1/chat/completions", "gpt-4o", dto.ChannelOtherSettings{AzureModelRouterEnabled: true})
		request := &dto.GeneralOpenAIRequest{
			Model:               "gpt-4o",
			MaxTokens:           lo.ToPtr(uint(256)),
			MaxCompletionTokens: lo.ToPtr(uint(512)),
			Messages:            []dto.Message{{Role: "user", Content: "hi"}},
		}
		converted, err := (&Adaptor{}).ConvertOpenAIRequest(c, info, request)
		require.NoError(t, err)
		out := converted.(*dto.GeneralOpenAIRequest)
		assert.Equal(t, uint(256), lo.FromPtr(out.MaxTokens))
		assert.Equal(t, uint(512), lo.FromPtr(out.MaxCompletionTokens))
	})

	t.Run("disabled router leaves the request untouched", func(t *testing.T) {
		info := newAzureRouterInfo(relayconstant.RelayModeChatCompletions, types.RelayFormatOpenAI, "/v1/chat/completions", "gpt-4o", dto.ChannelOtherSettings{})
		request := &dto.GeneralOpenAIRequest{
			Model:     "gpt-4o",
			MaxTokens: lo.ToPtr(uint(256)),
			Messages:  []dto.Message{{Role: "user", Content: "hi"}},
		}
		converted, err := (&Adaptor{}).ConvertOpenAIRequest(c, info, request)
		require.NoError(t, err)
		out := converted.(*dto.GeneralOpenAIRequest)
		assert.Equal(t, "gpt-4o", out.Model)
		assert.Equal(t, uint(256), lo.FromPtr(out.MaxTokens))
		assert.Nil(t, out.MaxCompletionTokens)
	})
}

func TestAzureModelRouterResponsesRequestBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)

	tests := []struct {
		name   string
		model  string
		effort string
	}{
		{name: "plain model", model: "gpt-5"},
		{name: "model with reasoning effort suffix keeps the effort", model: "gpt-5-high", effort: "high"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := newAzureRouterInfo(relayconstant.RelayModeResponses, types.RelayFormatOpenAIResponses, "/v1/responses", tt.model, dto.ChannelOtherSettings{AzureModelRouterEnabled: true})
			converted, err := (&Adaptor{}).ConvertOpenAIResponsesRequest(c, info, dto.OpenAIResponsesRequest{Model: tt.model})
			require.NoError(t, err)
			out := converted.(dto.OpenAIResponsesRequest)
			assert.Equal(t, "model-router", out.Model)
			if tt.effort == "" {
				assert.Nil(t, out.Reasoning)
			} else {
				require.NotNil(t, out.Reasoning)
				assert.Equal(t, tt.effort, out.Reasoning.Effort)
			}

			url, err := (&Adaptor{}).GetRequestURL(info)
			require.NoError(t, err)
			assert.Equal(t, "https://example.openai.azure.com/openai/v1/responses?api-version=preview", url)
		})
	}
}

func TestAzureModelRouterSelectedModels(t *testing.T) {
	selected := dto.ChannelOtherSettings{
		AzureModelRouterEnabled: true,
		AzureModelRouterModels:  []string{"gpt-4o", "gpt-5"},
	}
	routerURL := "https://example.openai.azure.com/openai/deployments/model-router/chat/completions?api-version=2025-04-01-preview"

	tests := []struct {
		name          string
		originModel   string
		upstreamModel string
		expected      string
	}{
		{name: "selected model is routed", originModel: "gpt-4o", upstreamModel: "gpt-4o", expected: routerURL},
		{name: "model with reasoning effort suffix matches its base", originModel: "gpt-5-high", upstreamModel: "gpt-5-high", expected: routerURL},
		{name: "mapped model matches by client model name", originModel: "gpt-4o", upstreamModel: "gpt-4o-prod", expected: routerURL},
		{
			name:          "unselected model keeps its own deployment",
			originModel:   "gpt-4.1",
			upstreamModel: "gpt-4.1",
			expected:      "https://example.openai.azure.com/openai/deployments/gpt-4.1/chat/completions?api-version=2025-04-01-preview",
		},
		{
			name:          "selection uses the client model name, not the mapped one",
			originModel:   "my-alias",
			upstreamModel: "gpt-4o",
			expected:      "https://example.openai.azure.com/openai/deployments/gpt-4o/chat/completions?api-version=2025-04-01-preview",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := newAzureRouterInfo(relayconstant.RelayModeChatCompletions, types.RelayFormatOpenAI, "/v1/chat/completions", tt.originModel, selected)
			info.UpstreamModelName = tt.upstreamModel
			url, err := (&Adaptor{}).GetRequestURL(info)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, url)
		})
	}

	t.Run("unselected model keeps its body model and max_tokens", func(t *testing.T) {
		gin.SetMode(gin.TestMode)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
		info := newAzureRouterInfo(relayconstant.RelayModeChatCompletions, types.RelayFormatOpenAI, "/v1/chat/completions", "gpt-4.1", selected)
		request := &dto.GeneralOpenAIRequest{
			Model:     "gpt-4.1",
			MaxTokens: lo.ToPtr(uint(64)),
			Messages:  []dto.Message{{Role: "user", Content: "hi"}},
		}
		converted, err := (&Adaptor{}).ConvertOpenAIRequest(c, info, request)
		require.NoError(t, err)
		out := converted.(*dto.GeneralOpenAIRequest)
		assert.Equal(t, "gpt-4.1", out.Model)
		assert.Equal(t, uint(64), lo.FromPtr(out.MaxTokens))
		assert.Nil(t, out.MaxCompletionTokens)
	})
}
