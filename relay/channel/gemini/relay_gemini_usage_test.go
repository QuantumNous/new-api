package gemini

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relaymode "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/tokenkit"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamResponseGeminiChat2OpenAIAttachesUsageMetadata(t *testing.T) {
	t.Parallel()

	withUsage, isStop := streamResponseGeminiChat2OpenAI(&dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			Content: dto.GeminiChatContent{
				Role:  "model",
				Parts: []dto.GeminiPart{{Text: "hello"}},
			},
		}},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount:     3868,
			CandidatesTokenCount: 0,
			TotalTokenCount:      3868,
		},
	})
	require.False(t, isStop)
	require.NotNil(t, withUsage)
	require.NotNil(t, withUsage.Usage)
	require.Equal(t, 3868, withUsage.Usage.PromptTokens)
	require.Equal(t, 3868, withUsage.Usage.TotalTokens)
	require.NotNil(t, withUsage.Usage.BillingUsage)
	require.Equal(t, dto.BillingUsageSourceGeminiChat, withUsage.Usage.BillingUsage.Source)
	require.Equal(t, dto.BillingUsageSemanticGemini, withUsage.Usage.BillingUsage.Semantic)
	require.NotNil(t, withUsage.Usage.BillingUsage.GeminiUsageMetadata)
	require.Equal(t, 3868, withUsage.Usage.BillingUsage.GeminiUsageMetadata.PromptTokenCount)
	require.False(t, withUsage.Usage.BillingUsage.Estimated)

	withoutUsage, _ := streamResponseGeminiChat2OpenAI(&dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			Content: dto.GeminiChatContent{
				Role:  "model",
				Parts: []dto.GeminiPart{{Text: "hello"}},
			},
		}},
	})
	require.NotNil(t, withoutUsage)
	require.Nil(t, withoutUsage.Usage)
}

func TestGeminiChatStreamHandlerClaudeFirstFrameUsesUpstreamUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)

	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})

	info := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatClaude,
		OriginModelName: "gemini-2.5-flash",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-2.5-flash",
		},
		ClaudeConvertInfo: &relaycommon.ClaudeConvertInfo{
			LastMessagesType: relaycommon.LastMessageTypeNone,
		},
	}
	info.SetEstimatePromptTokens(4994)

	chunkData, err := common.Marshal(dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			Content: dto.GeminiChatContent{
				Role:  "model",
				Parts: []dto.GeminiPart{{Text: "hello"}},
			},
		}},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount: 3868,
			TotalTokenCount:  3868,
		},
	})
	require.NoError(t, err)
	resp := &http.Response{
		Body: io.NopCloser(bytes.NewReader([]byte("data: " + string(chunkData) + "\n" + "data: [DONE]\n"))),
	}

	usage, newAPIError := GeminiChatStreamHandler(c, info, resp)
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Equal(t, 3868, usage.PromptTokens)

	var startUsage, deltaUsage *dto.ClaudeUsage
	for line := range strings.SplitSeq(recorder.Body.String(), "\n") {
		payload, ok := strings.CutPrefix(strings.TrimSpace(line), "data: ")
		if !ok {
			continue
		}
		var event dto.ClaudeResponse
		if err := common.UnmarshalJsonStr(payload, &event); err != nil {
			continue
		}
		switch event.Type {
		case "message_start":
			if event.Message != nil {
				startUsage = event.Message.Usage
			}
		case "message_delta":
			deltaUsage = event.Usage
		}
	}

	require.NotNil(t, startUsage)
	require.Equal(t, 3868, startUsage.InputTokens)
	require.NotNil(t, startUsage.BillingUsage)
	require.Equal(t, dto.BillingUsageSourceGeminiChat, startUsage.BillingUsage.Source)
	require.Equal(t, dto.BillingUsageSemanticGemini, startUsage.BillingUsage.Semantic)
	require.NotNil(t, startUsage.BillingUsage.GeminiUsageMetadata)
	require.Equal(t, 3868, startUsage.BillingUsage.GeminiUsageMetadata.PromptTokenCount)
	require.False(t, startUsage.BillingUsage.Estimated)

	require.NotNil(t, deltaUsage)
	require.Equal(t, 3868, deltaUsage.InputTokens)
	require.NotNil(t, deltaUsage.BillingUsage)
	require.Equal(t, dto.BillingUsageSourceGeminiChat, deltaUsage.BillingUsage.Source)
	require.Equal(t, dto.BillingUsageSemanticGemini, deltaUsage.BillingUsage.Semantic)
	require.NotNil(t, deltaUsage.BillingUsage.GeminiUsageMetadata)
	require.Equal(t, 3868, deltaUsage.BillingUsage.GeminiUsageMetadata.PromptTokenCount)
}

func TestGeminiChatHandlerCompletionTokensExcludeToolUsePromptTokens(t *testing.T) {
	t.Parallel()

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatGemini,
		OriginModelName: "gemini-3-flash-preview",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3-flash-preview",
		},
	}

	payload := dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Content: dto.GeminiChatContent{
					Role: "model",
					Parts: []dto.GeminiPart{
						{Text: "ok"},
					},
				},
			},
		},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount:        151,
			ToolUsePromptTokenCount: 18329,
			CandidatesTokenCount:    1089,
			ThoughtsTokenCount:      1120,
			TotalTokenCount:         20689,
		},
	}

	body, err := common.Marshal(payload)
	require.NoError(t, err)

	resp := &http.Response{
		Body: io.NopCloser(bytes.NewReader(body)),
	}

	usage, newAPIError := GeminiChatHandler(c, info, resp)
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Equal(t, 18480, usage.PromptTokens)
	require.Equal(t, 2209, usage.CompletionTokens)
	require.Equal(t, 20689, usage.TotalTokens)
	require.Equal(t, 1120, usage.CompletionTokenDetails.ReasoningTokens)
}

func TestGeminiStreamHandlerCompletionTokensExcludeToolUsePromptTokens(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})

	info := &relaycommon.RelayInfo{
		OriginModelName: "gemini-3-flash-preview",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3-flash-preview",
		},
	}

	chunk := dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Content: dto.GeminiChatContent{
					Role: "model",
					Parts: []dto.GeminiPart{
						{Text: "partial"},
					},
				},
			},
		},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount:        151,
			ToolUsePromptTokenCount: 18329,
			CandidatesTokenCount:    1089,
			ThoughtsTokenCount:      1120,
			TotalTokenCount:         20689,
		},
	}

	chunkData, err := common.Marshal(chunk)
	require.NoError(t, err)

	streamBody := []byte("data: " + string(chunkData) + "\n" + "data: [DONE]\n")
	resp := &http.Response{
		Body: io.NopCloser(bytes.NewReader(streamBody)),
	}

	usage, newAPIError := geminiStreamHandler(c, info, resp, func(_ string, _ *dto.GeminiChatResponse) bool {
		return true
	})
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Equal(t, 18480, usage.PromptTokens)
	require.Equal(t, 2209, usage.CompletionTokens)
	require.Equal(t, 20689, usage.TotalTokens)
	require.Equal(t, 1120, usage.CompletionTokenDetails.ReasoningTokens)
}

func TestGeminiTextGenerationHandlerPromptTokensIncludeToolUsePromptTokens(t *testing.T) {
	t.Parallel()

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-3-flash-preview:generateContent", nil)

	info := &relaycommon.RelayInfo{
		OriginModelName: "gemini-3-flash-preview",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3-flash-preview",
		},
	}

	payload := dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Content: dto.GeminiChatContent{
					Role: "model",
					Parts: []dto.GeminiPart{
						{Text: "ok"},
					},
				},
			},
		},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount:        151,
			ToolUsePromptTokenCount: 18329,
			CandidatesTokenCount:    1089,
			ThoughtsTokenCount:      1120,
			TotalTokenCount:         20689,
		},
	}

	body, err := common.Marshal(payload)
	require.NoError(t, err)

	resp := &http.Response{
		Body: io.NopCloser(bytes.NewReader(body)),
	}

	usage, newAPIError := GeminiTextGenerationHandler(c, info, resp)
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Equal(t, 18480, usage.PromptTokens)
	require.Equal(t, 2209, usage.CompletionTokens)
	require.Equal(t, 20689, usage.TotalTokens)
	require.Equal(t, 1120, usage.CompletionTokenDetails.ReasoningTokens)
}

func TestGeminiChatHandlerUsesEstimatedPromptTokensWhenUsagePromptMissing(t *testing.T) {
	t.Parallel()

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatGemini,
		OriginModelName: "gemini-3-flash-preview",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3-flash-preview",
		},
	}
	info.SetEstimatePromptTokens(20)

	payload := dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Content: dto.GeminiChatContent{
					Role: "model",
					Parts: []dto.GeminiPart{
						{Text: "ok"},
					},
				},
			},
		},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount:        0,
			ToolUsePromptTokenCount: 0,
			CandidatesTokenCount:    90,
			ThoughtsTokenCount:      10,
			TotalTokenCount:         110,
		},
	}

	body, err := common.Marshal(payload)
	require.NoError(t, err)

	resp := &http.Response{
		Body: io.NopCloser(bytes.NewReader(body)),
	}

	usage, newAPIError := GeminiChatHandler(c, info, resp)
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Equal(t, 20, usage.PromptTokens)
	require.Equal(t, 100, usage.CompletionTokens)
	require.Equal(t, 110, usage.TotalTokens)
}

func TestGeminiStreamHandlerUsesEstimatedPromptTokensWhenUsagePromptMissing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})

	info := &relaycommon.RelayInfo{
		OriginModelName: "gemini-3-flash-preview",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3-flash-preview",
		},
	}
	info.SetEstimatePromptTokens(20)

	chunk := dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Content: dto.GeminiChatContent{
					Role: "model",
					Parts: []dto.GeminiPart{
						{Text: "partial"},
					},
				},
			},
		},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount:        0,
			ToolUsePromptTokenCount: 0,
			CandidatesTokenCount:    90,
			ThoughtsTokenCount:      10,
			TotalTokenCount:         110,
		},
	}

	chunkData, err := common.Marshal(chunk)
	require.NoError(t, err)

	streamBody := []byte("data: " + string(chunkData) + "\n" + "data: [DONE]\n")
	resp := &http.Response{
		Body: io.NopCloser(bytes.NewReader(streamBody)),
	}

	usage, newAPIError := geminiStreamHandler(c, info, resp, func(_ string, _ *dto.GeminiChatResponse) bool {
		return true
	})
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Equal(t, 20, usage.PromptTokens)
	require.Equal(t, 100, usage.CompletionTokens)
	require.Equal(t, 110, usage.TotalTokens)
}

func TestGeminiTextGenerationHandlerUsesEstimatedPromptTokensWhenUsagePromptMissing(t *testing.T) {
	t.Parallel()

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-3-flash-preview:generateContent", nil)

	info := &relaycommon.RelayInfo{
		OriginModelName: "gemini-3-flash-preview",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3-flash-preview",
		},
	}
	info.SetEstimatePromptTokens(20)

	payload := dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Content: dto.GeminiChatContent{
					Role: "model",
					Parts: []dto.GeminiPart{
						{Text: "ok"},
					},
				},
			},
		},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount:        0,
			ToolUsePromptTokenCount: 0,
			CandidatesTokenCount:    90,
			ThoughtsTokenCount:      10,
			TotalTokenCount:         110,
		},
	}

	body, err := common.Marshal(payload)
	require.NoError(t, err)

	resp := &http.Response{
		Body: io.NopCloser(bytes.NewReader(body)),
	}

	usage, newAPIError := GeminiTextGenerationHandler(c, info, resp)
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Equal(t, 20, usage.PromptTokens)
	require.Equal(t, 100, usage.CompletionTokens)
	require.Equal(t, 110, usage.TotalTokens)
}

func TestGeminiChatHandlerMissingUsageMetadataBuildsEstimatedBillingUsage(t *testing.T) {
	t.Parallel()

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatGemini,
		OriginModelName: "gemini-3-flash-preview",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3-flash-preview",
		},
	}
	info.SetEstimatePromptTokens(20)

	body := []byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]}}]}`)
	resp := &http.Response{
		Body: io.NopCloser(bytes.NewReader(body)),
	}

	usage, newAPIError := GeminiChatHandler(c, info, resp)
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Equal(t, 20, usage.PromptTokens)
	require.NotNil(t, usage.BillingUsage)
	require.True(t, usage.BillingUsage.Estimated)
	require.Equal(t, dto.BillingUsageSourceGeminiChat, usage.BillingUsage.Source)
	require.Equal(t, dto.BillingUsageSemanticGemini, usage.BillingUsage.Semantic)
	require.NotNil(t, usage.BillingUsage.GeminiUsageMetadata)
	require.Equal(t, usage.PromptTokens, usage.BillingUsage.GeminiUsageMetadata.PromptTokenCount)
	require.Equal(t, usage.CompletionTokens, usage.BillingUsage.GeminiUsageMetadata.CandidatesTokenCount)
	require.True(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
}

func TestGeminiStreamHandlerPromptOnlyUsageMetadataEstimatesCompletionTokens(t *testing.T) {
	gin.SetMode(gin.TestMode)

	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})

	for _, tc := range []struct {
		name      string
		part      dto.GeminiPart
		usageText string
	}{
		{"text", dto.GeminiPart{Text: "partial streamed answer before disconnect"}, "partial streamed answer before disconnect"},
		// An agent turn that only calls a tool still produced output tokens.
		{"function call", dto.GeminiPart{FunctionCall: &dto.FunctionCall{FunctionName: "read_file", Arguments: map[string]any{"path": "main.go"}}}, `read_file{"path":"main.go"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

			info := &relaycommon.RelayInfo{
				OriginModelName: "gemini-3-flash-preview",
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: "gemini-3-flash-preview",
				},
			}
			info.SetEstimatePromptTokens(20)

			// Simulates a client aborting the stream before the final chunk: output was
			// streamed but the last observed usageMetadata only carries prompt tokens.
			chunk := dto.GeminiChatResponse{
				Candidates: []dto.GeminiChatCandidate{
					{
						Content: dto.GeminiChatContent{
							Role:  "model",
							Parts: []dto.GeminiPart{tc.part},
						},
					},
				},
				UsageMetadata: dto.GeminiUsageMetadata{
					PromptTokenCount: 151,
					TotalTokenCount:  151,
				},
			}

			chunkData, err := common.Marshal(chunk)
			require.NoError(t, err)

			streamBody := []byte("data: " + string(chunkData) + "\n" + "data: [DONE]\n")
			resp := &http.Response{
				Body: io.NopCloser(bytes.NewReader(streamBody)),
			}

			usage, newAPIError := geminiStreamHandler(c, info, resp, func(_ string, _ *dto.GeminiChatResponse) bool {
				return true
			})
			require.Nil(t, newAPIError)
			require.NotNil(t, usage)
			require.Equal(t, 151, usage.PromptTokens)
			require.Equal(t, tokenkit.Estimate("gemini-3-flash-preview", tc.usageText), usage.CompletionTokens)
			require.Greater(t, usage.CompletionTokens, 0)
			require.Equal(t, usage.PromptTokens+usage.CompletionTokens, usage.TotalTokens)
			require.NotNil(t, usage.BillingUsage)
			require.True(t, usage.BillingUsage.Estimated)
			require.NotNil(t, usage.BillingUsage.GeminiUsageMetadata)
			require.Equal(t, usage.CompletionTokens, usage.BillingUsage.GeminiUsageMetadata.CandidatesTokenCount)
		})
	}
}

func TestGeminiChatHandlerPromptOnlyUsageMetadataEstimatesCompletionTokens(t *testing.T) {
	t.Parallel()

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatGemini,
		OriginModelName: "gemini-3-flash-preview",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3-flash-preview",
		},
	}

	payload := dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Content: dto.GeminiChatContent{
					Role: "model",
					Parts: []dto.GeminiPart{
						{Text: "answer text without candidate token count"},
					},
				},
			},
		},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount: 151,
			TotalTokenCount:  151,
		},
	}

	body, err := common.Marshal(payload)
	require.NoError(t, err)

	resp := &http.Response{
		Body: io.NopCloser(bytes.NewReader(body)),
	}

	usage, newAPIError := GeminiChatHandler(c, info, resp)
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Equal(t, 151, usage.PromptTokens)
	require.Greater(t, usage.CompletionTokens, 0)
	require.Equal(t, usage.PromptTokens+usage.CompletionTokens, usage.TotalTokens)
	require.NotNil(t, usage.BillingUsage)
	require.True(t, usage.BillingUsage.Estimated)
}

func TestGeminiStreamHandlerEmptyUsageMetadataBuildsEstimatedBillingUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})

	info := &relaycommon.RelayInfo{
		OriginModelName: "gemini-3-flash-preview",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3-flash-preview",
		},
	}
	info.SetEstimatePromptTokens(20)

	streamBody := []byte("data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"partial\"}]}}],\"usageMetadata\":{}}\n" + "data: [DONE]\n")
	resp := &http.Response{
		Body: io.NopCloser(bytes.NewReader(streamBody)),
	}

	usage, newAPIError := geminiStreamHandler(c, info, resp, func(_ string, _ *dto.GeminiChatResponse) bool {
		return true
	})
	require.Nil(t, newAPIError)
	require.NotNil(t, usage)
	require.Equal(t, 20, usage.PromptTokens)
	require.NotNil(t, usage.BillingUsage)
	require.True(t, usage.BillingUsage.Estimated)
	require.Equal(t, dto.BillingUsageSourceGeminiChat, usage.BillingUsage.Source)
	require.NotNil(t, usage.BillingUsage.GeminiUsageMetadata)
	require.Equal(t, usage.PromptTokens, usage.BillingUsage.GeminiUsageMetadata.PromptTokenCount)
	require.Equal(t, usage.CompletionTokens, usage.BillingUsage.GeminiUsageMetadata.CandidatesTokenCount)
	require.True(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
}

// geminiInlineFrame is one stream frame carrying a single inlineData part.
func geminiInlineFrame(mimeType, data string) string {
	return `{"candidates":[{"content":{"role":"model","parts":[{"inlineData":{"mimeType":"` + mimeType + `","data":"` + data + `"}}]},"index":0}],"modelVersion":"gemini-3.8-flash-lite-tts"}`
}

// pcm100ms is 4800 bytes of base64 PCM: 100 ms of 16-bit mono audio at 24 kHz.
var pcm100ms = strings.Repeat("A", 6400)

// Without billable usageMetadata, inline output is estimated from the payload:
// 1400 tokens per image, and 25 tokens per second of PCM audio (the Gemini TTS
// rate) with the length taken from the PCM byte count. Audio whose length
// cannot be measured, and non-image media, add nothing. A relay that answered
// a text request with audio/l16 chunks must not bill each chunk as an image.
func TestGeminiStreamHandlerWithoutUsageMetadataEstimatesInlineOutput(t *testing.T) {
	gin.SetMode(gin.TestMode)

	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})

	l16Chunk := geminiInlineFrame("audio/l16; rate=24000; channels=1", pcm100ms)
	for _, tc := range []struct {
		name                 string
		frames               []string
		wantCompletionTokens int
		wantAudioTokens      int
	}{
		{
			// 0.3 s of audio: ceil(0.3 * 25) = 8.
			name: "pcm audio chunks then in-stream error",
			frames: []string{
				l16Chunk,
				l16Chunk,
				l16Chunk,
				`{"error":{"code":504,"message":"context deadline exceeded","status":"DEADLINE_EXCEEDED"}}`,
			},
			wantCompletionTokens: 8,
			wantAudioTokens:      8,
		},
		{
			// 1 s of audio in the Gemini API's own mimeType form.
			name:                 "pcm audio with codec parameter",
			frames:               []string{geminiInlineFrame("audio/L16;codec=pcm;rate=24000", strings.Repeat(pcm100ms, 10))},
			wantCompletionTokens: 25,
			wantAudioTokens:      25,
		},
		{
			name:                 "audio without a measurable length",
			frames:               []string{geminiInlineFrame("audio/mpeg", pcm100ms), geminiInlineFrame("audio/l16; rate=1", pcm100ms)},
			wantCompletionTokens: 0,
		},
		{
			// One byte is not a whole 16-bit sample.
			name:                 "pcm audio with a partial sample",
			frames:               []string{geminiInlineFrame("audio/l16; rate=24000; channels=1", "AA==")},
			wantCompletionTokens: 0,
		},
		{
			// Invalid base64 is not audio, so its length bills nothing.
			name:                 "pcm audio with invalid base64",
			frames:               []string{geminiInlineFrame("audio/l16; rate=24000; channels=1", strings.Repeat("A!", 3200))},
			wantCompletionTokens: 0,
		},
		{
			name:                 "image chunks",
			frames:               []string{geminiInlineFrame("image/png", "iVBORw0KGgo="), geminiInlineFrame("image/png", "iVBORw0KGgo=")},
			wantCompletionTokens: 2 * 1400,
		},
		{
			// MIME types are case-insensitive (RFC 2045).
			name:                 "uppercase image mimeType",
			frames:               []string{geminiInlineFrame("IMAGE/PNG", "iVBORw0KGgo=")},
			wantCompletionTokens: 1400,
		},
		{
			// Payload-less image parts bill nothing.
			name:                 "image chunk without payload",
			frames:               []string{geminiInlineFrame("image/png", "")},
			wantCompletionTokens: 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

			info := &relaycommon.RelayInfo{
				OriginModelName: "gemini-3.8-flash",
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: "gemini-3.8-flash",
				},
			}
			info.SetEstimatePromptTokens(20)

			var streamBody strings.Builder
			for _, frame := range tc.frames {
				streamBody.WriteString("data: " + frame + "\n")
			}
			resp := &http.Response{
				Body: io.NopCloser(strings.NewReader(streamBody.String())),
			}

			usage, newAPIError := geminiStreamHandler(c, info, resp, func(_ string, _ *dto.GeminiChatResponse) bool {
				return true
			})
			require.Nil(t, newAPIError)
			require.NotNil(t, usage)
			assert.Equal(t, tc.wantCompletionTokens, usage.CompletionTokens)
			assert.Equal(t, usage.PromptTokens+usage.CompletionTokens, usage.TotalTokens)
			require.NotNil(t, usage.BillingUsage)
			require.NotNil(t, usage.BillingUsage.GeminiUsageMetadata)
			assert.Equal(t, usage.CompletionTokens, usage.BillingUsage.GeminiUsageMetadata.CandidatesTokenCount)
			// Tiered expressions price ao from the settled audio output detail.
			settled, ok := usage.BillingUsage.CanonicalUsage()
			require.True(t, ok)
			assert.Equal(t, tc.wantAudioTokens, settled.CompletionTokenDetails.AudioTokens)
		})
	}
}

// When upstream reports no completion tokens, with prompt-only usageMetadata or
// none at all, the stream and non-stream paths apply the same inline output
// estimate.
func TestGeminiHandlersWithoutCompletionUsageEstimateInlineOutput(t *testing.T) {
	gin.SetMode(gin.TestMode)

	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})

	audioPart := dto.GeminiPart{InlineData: &dto.GeminiInlineData{MimeType: "audio/l16; rate=24000; channels=1", Data: pcm100ms}}
	imagePart := dto.GeminiPart{InlineData: &dto.GeminiInlineData{MimeType: "image/png", Data: "iVBORw0KGgo="}}

	for _, tc := range []struct {
		name                 string
		parts                []dto.GeminiPart
		wantCompletionTokens int
		wantAudioTokens      int
	}{
		{"audio", []dto.GeminiPart{audioPart, audioPart, audioPart}, 8, 8},
		{"image", []dto.GeminiPart{imagePart, imagePart}, 2 * 1400, 0},
	} {
		for _, metadata := range []struct {
			name                 string
			usageMetadata        dto.GeminiUsageMetadata
			wantPromptTokens     int
			overrideCompletion   int
			hasUpstreamUsageComp bool
		}{
			{"prompt-only usage", dto.GeminiUsageMetadata{PromptTokenCount: 151, TotalTokenCount: 151}, 151, 0, false},
			{"no usage", dto.GeminiUsageMetadata{}, 20, 0, false},
			{"upstream completion usage", dto.GeminiUsageMetadata{PromptTokenCount: 151, CandidatesTokenCount: 42, TotalTokenCount: 193}, 151, 42, true},
		} {
			payload := dto.GeminiChatResponse{
				Candidates: []dto.GeminiChatCandidate{
					{Content: dto.GeminiChatContent{Role: "model", Parts: tc.parts}},
				},
				UsageMetadata: metadata.usageMetadata,
			}
			body, err := common.Marshal(payload)
			require.NoError(t, err)

			for _, stream := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/stream=%t", tc.name, metadata.name, stream), func(t *testing.T) {
					c, _ := gin.CreateTestContext(httptest.NewRecorder())
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

					info := &relaycommon.RelayInfo{
						RelayFormat:     types.RelayFormatGemini,
						OriginModelName: "gemini-3.8-flash",
						ChannelMeta: &relaycommon.ChannelMeta{
							UpstreamModelName: "gemini-3.8-flash",
						},
					}
					info.SetEstimatePromptTokens(20)

					var usage *dto.Usage
					var newAPIError *types.NewAPIError
					if stream {
						resp := &http.Response{
							Body: io.NopCloser(strings.NewReader("data: " + string(body) + "\n" + "data: [DONE]\n")),
						}
						usage, newAPIError = geminiStreamHandler(c, info, resp, func(_ string, _ *dto.GeminiChatResponse) bool {
							return true
						})
					} else {
						resp := &http.Response{
							Body: io.NopCloser(bytes.NewReader(body)),
						}
						usage, newAPIError = GeminiChatHandler(c, info, resp)
					}
					require.Nil(t, newAPIError)
					require.NotNil(t, usage)
					wantCompletion := tc.wantCompletionTokens
					wantAudio := tc.wantAudioTokens
					if metadata.hasUpstreamUsageComp {
						wantCompletion = metadata.overrideCompletion
						wantAudio = 0
					}
					assert.Equal(t, metadata.wantPromptTokens, usage.PromptTokens)
					assert.Equal(t, wantCompletion, usage.CompletionTokens)
					assert.Equal(t, usage.PromptTokens+usage.CompletionTokens, usage.TotalTokens)
					require.NotNil(t, usage.BillingUsage)
					require.NotNil(t, usage.BillingUsage.GeminiUsageMetadata)
					assert.Equal(t, usage.CompletionTokens, usage.BillingUsage.GeminiUsageMetadata.CandidatesTokenCount)
					settled, ok := usage.BillingUsage.CanonicalUsage()
					require.True(t, ok)
					assert.Equal(t, wantAudio, settled.CompletionTokenDetails.AudioTokens)
				})
			}
		}
	}
}

// Prompt-only usageMetadata that already lists an AUDIO candidate detail
// without a candidate token count settles with the inline estimate once
// (replacing it for audio, or clearing it when only images were estimated).
func TestGeminiChatHandlerPromptOnlyUsageReplacesAudioCandidateDetail(t *testing.T) {
	gin.SetMode(gin.TestMode)

	audioPart := dto.GeminiPart{InlineData: &dto.GeminiInlineData{MimeType: "audio/l16; rate=24000; channels=1", Data: pcm100ms}}
	imagePart := dto.GeminiPart{InlineData: &dto.GeminiInlineData{MimeType: "image/png", Data: "iVBORw0KGgo="}}

	for _, tc := range []struct {
		name                 string
		parts                []dto.GeminiPart
		wantCompletionTokens int
		wantAudioTokens      int
	}{
		{"audio replaces stale detail", []dto.GeminiPart{audioPart, audioPart, audioPart}, 8, 8},
		{"image clears stale audio detail", []dto.GeminiPart{imagePart}, 1400, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

			info := &relaycommon.RelayInfo{
				RelayFormat:     types.RelayFormatGemini,
				OriginModelName: "gemini-3.8-flash",
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: "gemini-3.8-flash",
				},
			}

			payload := dto.GeminiChatResponse{
				Candidates: []dto.GeminiChatCandidate{
					{Content: dto.GeminiChatContent{Role: "model", Parts: tc.parts}},
				},
				UsageMetadata: dto.GeminiUsageMetadata{
					PromptTokenCount:        151,
					TotalTokenCount:         151,
					CandidatesTokensDetails: []dto.GeminiPromptTokensDetails{{Modality: "audio", TokenCount: 5}},
				},
			}
			body, err := common.Marshal(payload)
			require.NoError(t, err)

			usage, newAPIError := GeminiChatHandler(c, info, &http.Response{Body: io.NopCloser(bytes.NewReader(body))})
			require.Nil(t, newAPIError)
			require.NotNil(t, usage)
			assert.Equal(t, tc.wantCompletionTokens, usage.CompletionTokens)
			assert.Equal(t, tc.wantAudioTokens, usage.CompletionTokenDetails.AudioTokens)
			require.NotNil(t, usage.BillingUsage)
			settled, ok := usage.BillingUsage.CanonicalUsage()
			require.True(t, ok)
			assert.Equal(t, tc.wantCompletionTokens, settled.CompletionTokens)
			assert.Equal(t, tc.wantAudioTokens, settled.CompletionTokenDetails.AudioTokens)
		})
	}
}

// Google Search grounding records the unique trimmed non-empty queries
// (webSearchQueries and imageSearchQueries of every candidate, across every
// stream frame) under google_search and one grounded prompt when any query
// exists; the tool price table decides which of the two a model pays for.
func TestGeminiHandlersCountGroundingQueries(t *testing.T) {
	gin.SetMode(gin.TestMode)
	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})
	const text = `"content":{"role":"model","parts":[{"text":"ok"}]}`
	grounded := func(queries int) map[string]int {
		return map[string]int{dto.BuildInToolGoogleSearch: queries, relaycommon.GoogleSearchGroundedPromptTool: 1}
	}

	tests := []struct {
		name   string
		stream bool
		frames []string
		want   map[string]int
	}{
		{
			name:   "native non-stream",
			frames: []string{`{"candidates":[{` + text + `,"groundingMetadata":{"webSearchQueries":["Shanghai weather today","current weather in Shanghai"],"groundingChunks":[{"web":{"uri":"https://a.example"}}]}}]}`},
			want:   grounded(2),
		},
		{
			name:   "duplicates, whitespace and empty queries",
			frames: []string{`{"candidates":[{` + text + `,"groundingMetadata":{"webSearchQueries":["go release",""," go release ","   ","tokyo"]}}]}`},
			want:   grounded(2),
		},
		{
			name:   "union across candidates",
			frames: []string{`{"candidates":[{"index":0,` + text + `,"groundingMetadata":{"webSearchQueries":["q1","q2"]}},{"index":1,` + text + `,"groundingMetadata":{"webSearchQueries":["q2","q3"]}}]}`},
			want:   grounded(3),
		},
		{
			name:   "image queries count like web queries",
			frames: []string{`{"candidates":[{` + text + `,"groundingMetadata":{"webSearchQueries":["cat breeds","orange cat"],"imageSearchQueries":["orange tabby cat photo","orange cat"]}}]}`},
			want:   grounded(3),
		},
		{
			name:   "only empty queries",
			frames: []string{`{"candidates":[{` + text + `,"groundingMetadata":{"webSearchQueries":["","  "],"imageSearchQueries":[""]}}]}`},
			want:   map[string]int{},
		},
		{
			name:   "no grounding metadata",
			frames: []string{`{"candidates":[{` + text + `,"finishReason":"STOP"}]}`},
			want:   map[string]int{},
		},
		{
			name:   "stream union across frames",
			stream: true,
			frames: []string{
				`{"candidates":[{` + text + `,"groundingMetadata":{"webSearchQueries":["q1"]}}]}`,
				`{"candidates":[{` + text + `,"groundingMetadata":{"webSearchQueries":["q2","q1 "]}}]}`,
				`{"candidates":[{` + text + `,"groundingMetadata":{"webSearchQueries":["q3"]}}]}`,
			},
			want: grounded(3),
		},
		{
			name:   "stream repeats are not added up",
			stream: true,
			frames: []string{
				`{"candidates":[{` + text + `,"groundingMetadata":{"webSearchQueries":["q1","q2"]}}]}`,
				`{"candidates":[{` + text + `,"groundingMetadata":{"webSearchQueries":["q1","q2"]}}]}`,
			},
			want: grounded(2),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-3.7-flash:generateContent", nil)
			info := &relaycommon.RelayInfo{
				OriginModelName: "gemini-3.7-flash",
				ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "gemini-3.7-flash"},
			}
			var apiErr *types.NewAPIError
			if tt.stream {
				body := "data: " + strings.Join(tt.frames, "\ndata: ") + "\ndata: [DONE]\n"
				_, apiErr = geminiStreamHandler(c, info, &http.Response{Body: io.NopCloser(strings.NewReader(body))}, func(string, *dto.GeminiChatResponse) bool {
					return true
				})
			} else {
				_, apiErr = GeminiTextGenerationHandler(c, info, &http.Response{Body: io.NopCloser(strings.NewReader(tt.frames[0]))})
			}
			require.Nil(t, apiErr)
			counts := map[string]int{}
			if info.ResponsesUsageInfo != nil {
				for name, tool := range info.ResponsesUsageInfo.BuiltInTools {
					counts[name] = tool.CallCount
				}
			}
			assert.Equal(t, tt.want, counts)
		})
	}
}

type geminiStreamCancelOnClose struct {
	io.Reader
	cancel context.CancelFunc
}

func (s geminiStreamCancelOnClose) Close() error {
	s.cancel()
	return nil
}

func TestNativeImageQuotaAtSettlement(t *testing.T) {
	previous := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = previous })

	const image = `{"inlineData":{"mimeType":"image/png","data":"aQ=="}}`
	const draft = `{"thought":true,"inlineData":{"mimeType":"image/jpeg","data":"YQ=="}}`
	const empty = `{"inlineData":{"mimeType":"image/png","data":" "}}`
	const pattern = `{"candidates":[{"content":{"parts":[%s]}}],"usageMetadata":{"promptTokenCount":2,"candidatesTokenCount":8,"totalTokenCount":10}}`
	const expr = `tier("render", fixed(0.01)) * image_count`
	frame := fmt.Sprintf(pattern, image)
	mixed := fmt.Sprintf(pattern, strings.Join([]string{image, draft, empty, image, image}, ","))
	const end = "data: {\"candidates\":[{\"finishReason\":\"STOP\"}]}\n\n"
	single := "data: " + frame + "\n\n"
	for _, tc := range []struct {
		name     string
		body     string
		reserved int
		want     int
	}{
		{"metadata does not hide rendered images", mixed, 1, 15000},
		{"only drafts and placeholders", fmt.Sprintf(pattern, draft+","+empty), 2, 10000},
		{"untrusted excess", fmt.Sprintf(pattern, strings.Repeat(image+",", dto.MaxImageN)+image), 2, 10000},
		{"no token metadata", geminiInlineFrame("image/jpeg", "Zg=="), 3, 5000},
		{"complete stream", single + single + end, 3, 10000},
		{"done marker", single + "data: [DONE]\n\n", 2, 5000},
		{"cut short", single, 2, 10000},
		{"cut after additional output", single + single, 1, 10000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/test:generateContent", nil)
			info := &relaycommon.RelayInfo{
				RelayMode: relaymode.RelayModeGemini, IsStream: strings.HasPrefix(tc.body, "data:"),
				ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-test"},
				TieredBillingSnapshot: &billingexpr.BillingSnapshot{
					BillingMode: "tiered_expr", ExprString: expr, ExprHash: billingexpr.ExprHashString(expr),
					QuotaPerUnit: 500000, GroupRatio: 1, EstimatedImageCount: new(tc.reserved),
				},
			}
			_, apiErr := new(Adaptor).DoResponse(c, &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(tc.body))}, info)
			require.Nil(t, apiErr)
			ok, cost, result := service.TryTieredSettle(info, billingexpr.TokenParams{})
			require.True(t, ok)
			require.NotNil(t, result)
			assert.Equal(t, tc.want, cost)
			assert.Equal(t, tc.reserved, info.RequestedImageCount())
			assert.Contains(t, w.Body.String(), "inlineData")
		})
	}

	for _, tc := range []struct {
		name     string
		first    string
		reserved int
		want     int
	}{
		{"disconnect keeps reservation after buffered DONE", frame, 3, 15000},
		{"disconnect charges additional images already seen", mixed, 1, 15000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1beta/models/test:streamGenerateContent", nil)
			info := &relaycommon.RelayInfo{
				RelayMode: relaymode.RelayModeGemini, IsStream: true,
				ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-test"},
				TieredBillingSnapshot: &billingexpr.BillingSnapshot{
					BillingMode: "tiered_expr", ExprString: expr, ExprHash: billingexpr.ExprHashString(expr),
					QuotaPerUnit: 500000, GroupRatio: 1, EstimatedImageCount: new(tc.reserved),
				},
			}
			body := "data: " + tc.first + "\n\n" + single + single + "data: [DONE]\n\n"
			resp := &http.Response{Body: geminiStreamCancelOnClose{strings.NewReader(body), cancel}}
			_, apiErr := geminiStreamHandler(c, info, resp, func(string, *dto.GeminiChatResponse) bool {
				// Stall the first write until the scanner has buffered the rest and closed the upstream.
				<-ctx.Done()
				return false
			})
			require.Nil(t, apiErr)
			ok, cost, _ := service.TryTieredSettle(info, billingexpr.TokenParams{})
			require.True(t, ok)
			assert.Equal(t, tc.want, cost)
		})
	}

	t.Run("flat price stays per request", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/test:generateContent", nil)
		info := &relaycommon.RelayInfo{RelayMode: relaymode.RelayModeGemini, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-test"}}
		info.PriceData.UsePrice = true
		_, err := GeminiTextGenerationHandler(c, info, &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(mixed))})
		require.Nil(t, err)
		assert.NotContains(t, info.PriceData.OtherRatios(), "n")
	})
	t.Run("conversion can discard image candidates", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		info := newGeminiResponsesRelayInfo(false)
		info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{BillingMode: "tiered_expr", EstimatedImageCount: new(1)}
		_, err := GeminiResponsesHandler(c, info, &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(mixed))})
		require.Nil(t, err)
		assert.Nil(t, info.BillingImageCount)
	})
}

type chunkedTestReader struct {
	chunks     [][]byte
	index      int
	failAfter  int
	failErr    error
	afterChunk func(int)
}

func (r *chunkedTestReader) Read(p []byte) (int, error) {
	if r.failErr != nil && r.index >= r.failAfter {
		return 0, r.failErr
	}
	if r.index >= len(r.chunks) {
		return 0, io.EOF
	}
	chunk := r.chunks[r.index]
	n := copy(p, chunk)
	if n < len(chunk) {
		r.chunks[r.index] = chunk[n:]
		return n, nil
	}
	doneIdx := r.index
	r.index++
	if r.afterChunk != nil {
		r.afterChunk(doneIdx)
	}
	return n, nil
}

func (r *chunkedTestReader) Close() error { return nil }

type recordingFlushWriter struct {
	*httptest.ResponseRecorder
	firstWriteBytes int
	flushCount      int
	onFirstWrite    func()
}

func (w *recordingFlushWriter) Write(p []byte) (int, error) {
	if w.firstWriteBytes == 0 && len(p) > 0 {
		w.firstWriteBytes = len(p)
		if w.onFirstWrite != nil {
			w.onFirstWrite()
		}
	}
	return w.ResponseRecorder.Write(p)
}

func (w *recordingFlushWriter) Flush() {
	w.flushCount++
	w.ResponseRecorder.Flush()
}

func TestGeminiTextGenerationStreamingPreservesBytesAndBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)
	pcmPayload := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x01, 0x00}, 24000)) // 1s at 24kHz mono 16-bit
	imgPayload := strings.Repeat("QUJDRA==", 4096)

	t.Run("matches buffered usage, image count, grounding, and SHA-256", func(t *testing.T) {
		body := fmt.Sprintf(`{"candidates":[{"content":{"role":"model","parts":[{"text":"hi"},{"inlineData":{"data":"%s","mimeType":"image/png"}},{"thought":true,"inlineData":{"mimeType":"image/png","data":"%s"}},{"inlineData":{"mimeType":"image/png","data":"   \n\t  "}}]},"finishReason":"STOP","groundingMetadata":{"webSearchQueries":["alpha","beta","alpha"]}}],"modelVersion":"gemini-test","usageMetadata":{"promptTokenCount":12,"candidatesTokenCount":34,"totalTokenCount":46}}`, imgPayload, imgPayload)
		wantHash := sha256.Sum256([]byte(body))

		run := func(buffered bool) (*dto.Usage, *int, int, []byte) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-test:generateContent", nil)
			info := &relaycommon.RelayInfo{
				RelayMode:   relaymode.RelayModeGemini,
				ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-test"},
				TieredBillingSnapshot: &billingexpr.BillingSnapshot{
					BillingMode: "tiered_expr", EstimatedImageCount: new(1),
				},
			}
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(body)),
			}
			var usage *dto.Usage
			var apiErr *types.NewAPIError
			if buffered {
				usage, apiErr = handleBufferedGeminiTextGeneration(c, info, resp)
			} else {
				usage, apiErr = handleStreamingGeminiTextGeneration(c, info, resp)
			}
			require.Nil(t, apiErr)
			searchCount := 0
			if info.ResponsesUsageInfo != nil && info.ResponsesUsageInfo.BuiltInTools != nil && info.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolGoogleSearch] != nil {
				searchCount = info.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolGoogleSearch].CallCount
			}
			return usage, info.BillingImageCount, searchCount, rec.Body.Bytes()
		}

		bufUsage, bufImages, bufSearch, bufBody := run(true)
		strUsage, strImages, strSearch, strBody := run(false)

		assert.Equal(t, wantHash, sha256.Sum256(strBody))
		assert.Equal(t, bufBody, strBody)
		assert.Equal(t, bufUsage, strUsage)
		assert.Equal(t, bufImages, strImages)
		require.NotNil(t, strImages)
		assert.Equal(t, 1, *strImages)
		assert.Equal(t, bufSearch, strSearch)
		assert.Equal(t, 2, strSearch)
	})

	t.Run("preserves PCM audio without usageMetadata and no text", func(t *testing.T) {
		body := fmt.Sprintf(`{"candidates":[{"content":{"role":"model","parts":[{"inlineData":{"mimeType":"audio/pcm;rate=24000","data":"%s"}}]},"finishReason":"STOP"}]}`, pcmPayload)
		run := func(buffered bool) *dto.Usage {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-test:generateContent", nil)
			info := &relaycommon.RelayInfo{
				RelayMode:   relaymode.RelayModeGemini,
				ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-test"},
			}
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(body)),
			}
			var usage *dto.Usage
			var apiErr *types.NewAPIError
			if buffered {
				usage, apiErr = handleBufferedGeminiTextGeneration(c, info, resp)
			} else {
				usage, apiErr = handleStreamingGeminiTextGeneration(c, info, resp)
			}
			require.Nil(t, apiErr)
			return usage
		}

		bufUsage := run(true)
		strUsage := run(false)
		assert.Equal(t, bufUsage, strUsage)
		assert.Equal(t, 25, strUsage.CompletionTokens)
		assert.Equal(t, 25, strUsage.CompletionTokenDetails.AudioTokens)
	})

	t.Run("validates escapes, unicode decoding, chunk boundaries, schema path, alias precedence, and headers", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			body string
		}{
			{"invalid escape", `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"abc\q"}}]}}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`},
			{"invalid unicode hex", `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"\uZZZZ"}}]}}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`},
			{"unescaped control char", "{\"candidates\":[{\"content\":{\"parts\":[{\"inlineData\":{\"mimeType\":\"image/png\",\"data\":\"abc\n\"}}]}}],\"usageMetadata\":{\"promptTokenCount\":1,\"candidatesTokenCount\":1,\"totalTokenCount\":2}}"},
		} {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-test:generateContent", nil)
			_, apiErr := GeminiTextGenerationHandler(c, &relaycommon.RelayInfo{
				RelayMode:   relaymode.RelayModeGemini,
				ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-test"},
			}, &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			})
			require.NotNil(t, apiErr, tc.name)
			assert.Equal(t, types.ErrorCodeBadResponseBody, apiErr.GetErrorCode(), tc.name)
		}

		escapedPCM := `\u0041` + pcmPayload[1:]
		unicodeBody := fmt.Sprintf(`{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"audio/pcm;rate=24000","data":"%s"}}]},"finishReason":"STOP"}]}`, escapedPCM)
		for _, chunkSize := range []int{1, 2, 3, 7, geminiStreamCopyBufSize} {
			var compactor geminiStreamCompactor
			raw := []byte(unicodeBody)
			for i := 0; i < len(raw); i += chunkSize {
				end := min(i+chunkSize, len(raw))
				compactor.write(raw[i:end])
			}
			require.NoError(t, compactor.invalidJSON)
			var parsed dto.GeminiChatResponse
			info := &relaycommon.RelayInfo{RelayMode: relaymode.RelayModeGemini, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-test"}}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			usage, apiErr := decodeGeminiResponseWithStreamMeta(c, info, compactor.compact.Bytes(), &parsed, compactor.inlineMeta)
			require.Nil(t, apiErr)
			assert.Equal(t, 25, usage.CompletionTokens, "chunkSize=%d", chunkSize)
			assert.Equal(t, 25, usage.CompletionTokenDetails.AudioTokens, "chunkSize=%d", chunkSize)
		}

		wsImgBody := `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"\u0020\f\u00a0"}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":0,"totalTokenCount":1}}`
		wsInfo := &relaycommon.RelayInfo{
			RelayMode:             relaymode.RelayModeGemini,
			ChannelMeta:           &relaycommon.ChannelMeta{UpstreamModelName: "gemini-test"},
			TieredBillingSnapshot: &billingexpr.BillingSnapshot{BillingMode: "tiered_expr", EstimatedImageCount: new(1)},
		}
		wsRec := httptest.NewRecorder()
		wsC, _ := gin.CreateTestContext(wsRec)
		wsUsage, wsErr := handleStreamingGeminiTextGeneration(wsC, wsInfo, &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(wsImgBody)),
		})
		require.Nil(t, wsErr)
		assert.Equal(t, 0, wsUsage.CompletionTokens)
		assert.Nil(t, wsInfo.BillingImageCount)

		nestedBody := `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"fn","args":{"inlineData":{"mimeType":"image/png","data":"keep-me"}}},"extra":{"inlineData":{"mimeType":"image/png","data":"also-keep"}}}]},"finishReason":"STOP"}]}`
		var nestedCompactor geminiStreamCompactor
		nestedCompactor.write([]byte(nestedBody))
		require.NoError(t, nestedCompactor.invalidJSON)
		assert.Equal(t, nestedBody, nestedCompactor.compact.String())

		aliasBody := `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"QUJD"},"inline_data":{"mimeType":"image/png","data":"   "}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":0,"totalTokenCount":1}}`
		aliasInfo := &relaycommon.RelayInfo{
			RelayMode:             relaymode.RelayModeGemini,
			ChannelMeta:           &relaycommon.ChannelMeta{UpstreamModelName: "gemini-test"},
			TieredBillingSnapshot: &billingexpr.BillingSnapshot{BillingMode: "tiered_expr", EstimatedImageCount: new(1)},
		}
		aliasRec := httptest.NewRecorder()
		aliasC, _ := gin.CreateTestContext(aliasRec)
		_, aliasErr := handleStreamingGeminiTextGeneration(aliasC, aliasInfo, &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(aliasBody)),
		})
		require.Nil(t, aliasErr)
		assert.Nil(t, aliasInfo.BillingImageCount)

		multiRec := httptest.NewRecorder()
		multiC, _ := gin.CreateTestContext(multiRec)
		_, multiErr := handleStreamingGeminiTextGeneration(multiC, &relaycommon.RelayInfo{
			RelayMode:   relaymode.RelayModeGemini,
			ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-test"},
		}, &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Set-Cookie": []string{"a=1", "b=2"}},
			Body:       io.NopCloser(strings.NewReader(`{"candidates":[],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`)),
		})
		require.Nil(t, multiErr)
		assert.Equal(t, []string{"a=1", "b=2"}, multiRec.Header().Values("Set-Cookie"))

		gzipC, _ := gin.CreateTestContext(httptest.NewRecorder())
		assert.True(t, shouldBufferGeminiNativeResponse(gzipC, &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Encoding": []string{"gzip"}},
			Body:       io.NopCloser(strings.NewReader("ignored")),
		}))
	})

	t.Run("flushes first chunk before remaining body arrives", func(t *testing.T) {
		part1 := []byte(`{"candidates":[{"content":{"role":"model","parts":[{"inlineData":{"mimeType":"image/png","data":"`)
		part2 := []byte(strings.Repeat("QUJD", 200))
		part3 := []byte(`"}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":2,"totalTokenCount":3}}`)

		sawRemaining := false
		readIndex := 0
		reader := &chunkedTestReader{
			chunks: [][]byte{part1, part2, part3},
			afterChunk: func(idx int) {
				readIndex = idx
			},
		}
		firstWriteSawIdx := -1
		rec := httptest.NewRecorder()
		writer := &recordingFlushWriter{
			ResponseRecorder: rec,
			onFirstWrite: func() {
				firstWriteSawIdx = readIndex
				sawRemaining = readIndex >= 2
			},
		}
		c, _ := gin.CreateTestContext(writer)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-test:generateContent", nil)
		c.Writer = &ginResponseWriterAdapter{ResponseWriter: c.Writer, flushWriter: writer}

		info := &relaycommon.RelayInfo{
			RelayMode:   relaymode.RelayModeGemini,
			ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-test"},
		}
		usage, apiErr := GeminiTextGenerationHandler(c, info, &http.Response{
			StatusCode: http.StatusOK,
			Body:       reader,
		})
		require.Nil(t, apiErr)
		require.NotNil(t, usage)
		assert.Equal(t, 0, firstWriteSawIdx)
		assert.False(t, sawRemaining)
		assert.GreaterOrEqual(t, writer.flushCount, 2)
		assert.Equal(t, string(part1)+string(part2)+string(part3), rec.Body.String())
	})

	t.Run("handles error JSON, read truncation, non-200 and debug fallback", func(t *testing.T) {
		errJSON := `{"error":{"code":500,"status":"INTERNAL","message":"boom"}}`
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-test:generateContent", nil)
		status := relaycommon.NewStreamStatus()
		info := &relaycommon.RelayInfo{
			RelayMode:    relaymode.RelayModeGemini,
			ChannelMeta:  &relaycommon.ChannelMeta{UpstreamModelName: "gemini-test"},
			StreamStatus: status,
		}
		_, apiErr := GeminiTextGenerationHandler(c, info, &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(errJSON)),
		})
		require.Nil(t, apiErr)
		assert.Equal(t, errJSON, rec.Body.String())
		assert.True(t, status.ResponseFailed())

		truncRec := httptest.NewRecorder()
		truncC, _ := gin.CreateTestContext(truncRec)
		truncC.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-test:generateContent", nil)
		_, truncErr := GeminiTextGenerationHandler(truncC, &relaycommon.RelayInfo{
			RelayMode:   relaymode.RelayModeGemini,
			ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-test"},
		}, &http.Response{
			StatusCode: http.StatusOK,
			Body: &chunkedTestReader{
				chunks:    [][]byte{[]byte(`{"candidates":[`)},
				failAfter: 1,
				failErr:   errors.New("unexpected EOF"),
			},
		})
		require.NotNil(t, truncErr)
		assert.Equal(t, types.ErrorCodeBadResponseBody, truncErr.GetErrorCode())

		assert.True(t, shouldBufferGeminiNativeResponse(c, &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader(errJSON))}))
		prevDebug := common.DebugEnabled
		common.DebugEnabled = true
		defer func() { common.DebugEnabled = prevDebug }()
		assert.True(t, shouldBufferGeminiNativeResponse(c, &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(errJSON))}))
	})
}

type deadlineTestHTTPWriter struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (w *deadlineTestHTTPWriter) SetWriteDeadline(deadline time.Time) error {
	w.deadlines = append(w.deadlines, deadline)
	return nil
}

type deadlineGinWriter struct {
	gin.ResponseWriter
	base *deadlineTestHTTPWriter
}

func (w *deadlineGinWriter) Header() http.Header         { return w.base.Header() }
func (w *deadlineGinWriter) WriteHeader(code int)        { w.base.WriteHeader(code) }
func (w *deadlineGinWriter) Write(p []byte) (int, error) { return w.base.Write(p) }
func (w *deadlineGinWriter) Flush()                      { w.base.Flush() }
func (w *deadlineGinWriter) Unwrap() http.ResponseWriter { return w.base }

func TestGeminiTextGenerationStreamingReviewFixes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	pcmPayload := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x01, 0x00}, 24000)) // 1s at 24kHz mono 16-bit

	newInfo := func(withImageBilling bool) *relaycommon.RelayInfo {
		info := &relaycommon.RelayInfo{
			RelayMode:   relaymode.RelayModeGemini,
			ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-test"},
		}
		if withImageBilling {
			info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{
				BillingMode: "tiered_expr", EstimatedImageCount: new(1),
			}
		}
		return info
	}

	t.Run("applies and clears write deadline via ResponseController", func(t *testing.T) {
		body := `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`
		base := &deadlineTestHTTPWriter{ResponseRecorder: httptest.NewRecorder()}
		c, _ := gin.CreateTestContext(base.ResponseRecorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-test:generateContent", nil)
		c.Writer = &deadlineGinWriter{ResponseWriter: c.Writer, base: base}

		before := time.Now()
		usage, apiErr := handleStreamingGeminiTextGeneration(c, newInfo(false), &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
		})
		require.Nil(t, apiErr)
		require.NotNil(t, usage)
		require.GreaterOrEqual(t, len(base.deadlines), 2)
		assert.False(t, base.deadlines[0].Before(before.Add(30*time.Second)))
		assert.True(t, base.deadlines[len(base.deadlines)-1].IsZero())
		assert.Equal(t, body, base.Body.String())
	})

	t.Run("settles complete JSON delivered before unexpected EOF and rejects truncated or trailing garbage", func(t *testing.T) {
		complete := `{"candidates":[{"content":{"role":"model","parts":[{"inlineData":{"mimeType":"image/png","data":"QUJDRA=="}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":0,"totalTokenCount":5}}`
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-test:generateContent", nil)
		info := newInfo(true)
		usage, apiErr := handleStreamingGeminiTextGeneration(c, info, &http.Response{
			StatusCode: http.StatusOK,
			Body: &chunkedTestReader{
				chunks:    [][]byte{[]byte(complete)},
				failAfter: 1,
				failErr:   io.ErrUnexpectedEOF,
			},
		})
		require.Nil(t, apiErr)
		require.NotNil(t, usage)
		assert.Equal(t, 1400, usage.CompletionTokens)
		require.NotNil(t, info.BillingImageCount)
		assert.Equal(t, 1, *info.BillingImageCount)
		assert.Equal(t, complete, rec.Body.String())

		for _, tc := range []struct {
			name string
			raw  string
		}{
			{"truncated object", `{"candidates":[{"content":{"parts":[{"text":"hi"}]}}`},
			{"trailing garbage", complete + `garbage`},
			{"multiple json objects", complete + complete},
		} {
			badRec := httptest.NewRecorder()
			badC, _ := gin.CreateTestContext(badRec)
			badC.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-test:generateContent", nil)
			badUsage, badErr := handleStreamingGeminiTextGeneration(badC, newInfo(true), &http.Response{
				StatusCode: http.StatusOK,
				Body: &chunkedTestReader{
					chunks:    [][]byte{[]byte(tc.raw)},
					failAfter: 1,
					failErr:   io.ErrUnexpectedEOF,
				},
			})
			assert.Nil(t, badUsage, tc.name)
			require.NotNil(t, badErr, tc.name)
			assert.Equal(t, types.ErrorCodeBadResponseBody, badErr.GetErrorCode(), tc.name)
		}
	})

	t.Run("handles escape-dense base64 payload in a single chunk", func(t *testing.T) {
		escapedChunk := strings.Repeat(`QUJ\/`, 10000) // 40,000 base64 chars = 30,000 decoded bytes
		body := fmt.Sprintf(`{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"audio/pcm;rate=24000","data":"%s"}}]},"finishReason":"STOP"}]}`, escapedChunk)
		var compactor geminiStreamCompactor
		compactor.write([]byte(body))
		require.NoError(t, compactor.invalidJSON)
		meta, ok := compactor.inlineMeta[geminiPartKey{candidate: 0, part: 0}]
		require.True(t, ok)
		assert.True(t, meta.nonEmpty)
		assert.True(t, meta.pcmValid)
		assert.Equal(t, int64(30000), meta.pcmDecodedLen)
	})

	t.Run("matches buffered Unicode whitespace semantics across chunk boundaries", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			rawData    []byte
			wantTokens int
			wantImages *int
		}{
			{"literal U+00A0", []byte("\u00a0"), 0, nil},
			{"literal U+2000 and spaces", []byte(" \u2000\u00a0 "), 0, nil},
			{"non-whitespace UTF-8", []byte("\u4e2d"), 1400, new(1)},
			{"truncated UTF-8 byte", []byte{0xc2}, 1400, new(1)},
			{"invalid UTF-8 sequence before ASCII", []byte{0xc2, ' '}, 1400, new(1)},
		} {
			body := append(append([]byte(`{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"`), tc.rawData...), []byte(`"}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":0,"totalTokenCount":1}}`)...)
			bufInfo := newInfo(true)
			bufC, _ := gin.CreateTestContext(httptest.NewRecorder())
			bufUsage, bufErr := handleBufferedGeminiTextGeneration(bufC, bufInfo, &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(body)),
			})
			require.Nil(t, bufErr, tc.name)
			assert.Equal(t, tc.wantTokens, bufUsage.CompletionTokens, tc.name)
			assert.Equal(t, tc.wantImages, bufInfo.BillingImageCount, tc.name)

			for _, chunkSize := range []int{1, 2, len(body)} {
				var compactor geminiStreamCompactor
				for i := 0; i < len(body); i += chunkSize {
					compactor.write(body[i:min(i+chunkSize, len(body))])
				}
				require.NoError(t, compactor.invalidJSON, "%s chunkSize=%d", tc.name, chunkSize)
				strInfo := newInfo(true)
				strC, _ := gin.CreateTestContext(httptest.NewRecorder())
				var parsed dto.GeminiChatResponse
				strUsage, strErr := decodeGeminiResponseWithStreamMeta(strC, strInfo, compactor.compact.Bytes(), &parsed, compactor.inlineMeta)
				require.Nil(t, strErr, "%s chunkSize=%d", tc.name, chunkSize)
				assert.Equal(t, tc.wantTokens, strUsage.CompletionTokens, "%s chunkSize=%d", tc.name, chunkSize)
				assert.Equal(t, tc.wantImages, strInfo.BillingImageCount, "%s chunkSize=%d", tc.name, chunkSize)
			}
		}
	})

	t.Run("preserves PCM length regardless of MIME field order and alias precedence", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			body string
		}{
			{"snake before camel before data", fmt.Sprintf(`{"candidates":[{"content":{"parts":[{"inlineData":{"mime_type":"audio/pcm;rate=24000","mimeType":"image/png","data":"%s"}}]},"finishReason":"STOP"}]}`, pcmPayload)},
			{"camel before data before snake", fmt.Sprintf(`{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"%s","mime_type":"audio/pcm;rate=24000"}}]},"finishReason":"STOP"}]}`, pcmPayload)},
		} {
			bufC, _ := gin.CreateTestContext(httptest.NewRecorder())
			bufUsage, bufErr := handleBufferedGeminiTextGeneration(bufC, newInfo(false), &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			})
			require.Nil(t, bufErr, tc.name)

			strC, _ := gin.CreateTestContext(httptest.NewRecorder())
			strUsage, strErr := handleStreamingGeminiTextGeneration(strC, newInfo(false), &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			})
			require.Nil(t, strErr, tc.name)
			assert.Equal(t, bufUsage, strUsage, tc.name)
			assert.Equal(t, 25, strUsage.CompletionTokens, tc.name)
			assert.Equal(t, 25, strUsage.CompletionTokenDetails.AudioTokens, tc.name)
		}
	})

	t.Run("ignores nested content.parts inside a candidate part", func(t *testing.T) {
		extraOnly := `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"QUJD"},"extra":{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":""}}]}}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":0,"totalTokenCount":1}}`
		var extraCompactor geminiStreamCompactor
		extraCompactor.write([]byte(extraOnly))
		require.NoError(t, extraCompactor.invalidJSON)
		assert.Contains(t, extraCompactor.compact.String(), `"extra":{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":""}}]}}`)

		extraBufInfo := newInfo(true)
		extraBufC, _ := gin.CreateTestContext(httptest.NewRecorder())
		extraBufUsage, extraBufErr := handleBufferedGeminiTextGeneration(extraBufC, extraBufInfo, &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(extraOnly)),
		})
		require.Nil(t, extraBufErr)

		extraStrInfo := newInfo(true)
		extraStrC, _ := gin.CreateTestContext(httptest.NewRecorder())
		extraStrUsage, extraStrErr := handleStreamingGeminiTextGeneration(extraStrC, extraStrInfo, &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(extraOnly)),
		})
		require.Nil(t, extraStrErr)
		assert.Equal(t, extraBufUsage, extraStrUsage)
		assert.Equal(t, extraBufInfo.BillingImageCount, extraStrInfo.BillingImageCount)
		require.NotNil(t, extraStrInfo.BillingImageCount)
		assert.Equal(t, 1, *extraStrInfo.BillingImageCount)
		assert.Equal(t, 1400, extraStrUsage.CompletionTokens)

		withFn := `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"QUJD"},"extra":{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":""}}]}},"functionCall":{"name":"fn","args":{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"nested-keep"}}]}}}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":0,"totalTokenCount":1}}`
		var fnCompactor geminiStreamCompactor
		fnCompactor.write([]byte(withFn))
		require.NoError(t, fnCompactor.invalidJSON)
		assert.Contains(t, fnCompactor.compact.String(), `"nested-keep"`)

		fnBufInfo := newInfo(true)
		fnBufC, _ := gin.CreateTestContext(httptest.NewRecorder())
		fnBufUsage, fnBufErr := handleBufferedGeminiTextGeneration(fnBufC, fnBufInfo, &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(withFn)),
		})
		require.Nil(t, fnBufErr)

		fnStrInfo := newInfo(true)
		fnStrC, _ := gin.CreateTestContext(httptest.NewRecorder())
		fnStrUsage, fnStrErr := handleStreamingGeminiTextGeneration(fnStrC, fnStrInfo, &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(withFn)),
		})
		require.Nil(t, fnStrErr)
		assert.Equal(t, fnBufUsage, fnStrUsage)
		assert.Equal(t, fnBufInfo.BillingImageCount, fnStrInfo.BillingImageCount)
		require.NotNil(t, fnStrInfo.BillingImageCount)
		assert.Equal(t, 1, *fnStrInfo.BillingImageCount)
	})

	t.Run("validates SIMD base64 fast path boundaries and rejects embedded control characters", func(t *testing.T) {
		pure64 := strings.Repeat("QUJD", 20) // 80 chars = 60 decoded bytes
		var b streamingBase64Counter
		b.reset()
		require.NoError(t, b.addPlain([]byte(pure64)))
		gotLen, ok := b.finish()
		assert.True(t, ok)
		assert.Equal(t, int64(60), gotLen)

		for _, tc := range []struct {
			name    string
			payload string
			wantLen int64
		}{
			{"single pad", strings.Repeat("QUJD", 20) + "QUI=", 62},
			{"double pad", strings.Repeat("QUJD", 20) + "QU==", 61},
			{"exact 64", strings.Repeat("QUJD", 16), 48},
			{"64 plus tail", strings.Repeat("QUJD", 16) + "QUJD", 51},
		} {
			var c streamingBase64Counter
			c.reset()
			require.NoError(t, c.addPlain([]byte(tc.payload)), tc.name)
			n, valid := c.finish()
			assert.True(t, valid, tc.name)
			assert.Equal(t, tc.wantLen, n, tc.name)
		}

		for _, tc := range []struct {
			name string
			bad  string
		}{
			{"embedded LF", strings.Repeat("QUJD", 10) + "\n" + strings.Repeat("QUJD", 10)},
			{"embedded CR", strings.Repeat("QUJD", 10) + "\r" + strings.Repeat("QUJD", 10)},
			{"four embedded LFs", strings.Repeat("QUJD", 8) + "\n\n\n\n" + strings.Repeat("QUJD", 8)},
			{"embedded NUL", strings.Repeat("QUJD", 10) + "\x00" + strings.Repeat("QUJD", 10)},
		} {
			var c streamingBase64Counter
			c.reset()
			err := c.addPlain([]byte(tc.bad))
			require.Error(t, err, tc.name)
			assert.Contains(t, err.Error(), "invalid control character", tc.name)
		}
	})

	t.Run("does not fall back from empty inline_data object to inlineData while null still falls back", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			body       string
			wantTokens int
			wantImages *int
		}{
			{
				name:       "empty inline_data object without data field",
				body:       `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"QUJD"},"inline_data":{"mimeType":"image/png"}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":0,"totalTokenCount":1}}`,
				wantTokens: 0,
				wantImages: nil,
			},
			{
				name:       "null inline_data falls back to inlineData",
				body:       `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"QUJD"},"inline_data":null}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":0,"totalTokenCount":1}}`,
				wantTokens: 1400,
				wantImages: new(1),
			},
		} {
			bufInfo := newInfo(true)
			bufC, _ := gin.CreateTestContext(httptest.NewRecorder())
			bufUsage, bufErr := handleBufferedGeminiTextGeneration(bufC, bufInfo, &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			})
			require.Nil(t, bufErr, tc.name)
			assert.Equal(t, tc.wantTokens, bufUsage.CompletionTokens, tc.name)
			assert.Equal(t, tc.wantImages, bufInfo.BillingImageCount, tc.name)

			strInfo := newInfo(true)
			strC, _ := gin.CreateTestContext(httptest.NewRecorder())
			strUsage, strErr := handleStreamingGeminiTextGeneration(strC, strInfo, &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			})
			require.Nil(t, strErr, tc.name)
			assert.Equal(t, tc.wantTokens, strUsage.CompletionTokens, tc.name)
			assert.Equal(t, tc.wantImages, strInfo.BillingImageCount, tc.name)
		}
	})

	t.Run("rejects trailing non-JSON whitespace before unexpected EOF", func(t *testing.T) {
		completeWithNBSP := `{"candidates":[{"content":{"role":"model","parts":[{"inlineData":{"mimeType":"image/png","data":"QUJDRA=="}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":0,"totalTokenCount":5}}` + "\u00a0"
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-test:generateContent", nil)
		usage, apiErr := handleStreamingGeminiTextGeneration(c, newInfo(true), &http.Response{
			StatusCode: http.StatusOK,
			Body: &chunkedTestReader{
				chunks:    [][]byte{[]byte(completeWithNBSP)},
				failAfter: 1,
				failErr:   io.ErrUnexpectedEOF,
			},
		})
		assert.Nil(t, usage)
		require.NotNil(t, apiErr)
		assert.Equal(t, types.ErrorCodeBadResponseBody, apiErr.GetErrorCode())
	})

	t.Run("handles escaped data keys and uncompacted uppercase keys", func(t *testing.T) {
		escapedKeyBody := `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","d\u0061ta":"QUJD"}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":0,"totalTokenCount":1}}`
		for _, chunkSize := range []int{1, 3, len(escapedKeyBody)} {
			var compactor geminiStreamCompactor
			raw := []byte(escapedKeyBody)
			for i := 0; i < len(raw); i += chunkSize {
				compactor.write(raw[i:min(i+chunkSize, len(raw))])
			}
			require.NoError(t, compactor.invalidJSON, "chunkSize=%d", chunkSize)
			assert.Contains(t, compactor.compact.String(), `"d\u0061ta":"x"`, "chunkSize=%d", chunkSize)
			meta, ok := compactor.inlineMeta[geminiPartKey{candidate: 0, part: 0}]
			require.True(t, ok, "chunkSize=%d", chunkSize)
			assert.True(t, meta.compacted, "chunkSize=%d", chunkSize)
			assert.True(t, meta.nonEmpty, "chunkSize=%d", chunkSize)

			strInfo := newInfo(true)
			strC, _ := gin.CreateTestContext(httptest.NewRecorder())
			var parsed dto.GeminiChatResponse
			strUsage, strErr := decodeGeminiResponseWithStreamMeta(strC, strInfo, compactor.compact.Bytes(), &parsed, compactor.inlineMeta)
			require.Nil(t, strErr, "chunkSize=%d", chunkSize)
			assert.Equal(t, 1400, strUsage.CompletionTokens, "chunkSize=%d", chunkSize)
			require.NotNil(t, strInfo.BillingImageCount, "chunkSize=%d", chunkSize)
			assert.Equal(t, 1, *strInfo.BillingImageCount, "chunkSize=%d", chunkSize)
		}

		upperKeyBody := `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","DATA":"QUJD"}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":0,"totalTokenCount":1}}`
		var upperCompactor geminiStreamCompactor
		upperCompactor.write([]byte(upperKeyBody))
		require.NoError(t, upperCompactor.invalidJSON)
		meta, ok := upperCompactor.inlineMeta[geminiPartKey{candidate: 0, part: 0}]
		require.True(t, ok)
		assert.False(t, meta.compacted)

		bufInfo := newInfo(true)
		bufC, _ := gin.CreateTestContext(httptest.NewRecorder())
		bufUsage, bufErr := handleBufferedGeminiTextGeneration(bufC, bufInfo, &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(upperKeyBody)),
		})
		require.Nil(t, bufErr)

		strInfo := newInfo(true)
		strC, _ := gin.CreateTestContext(httptest.NewRecorder())
		strUsage, strErr := handleStreamingGeminiTextGeneration(strC, strInfo, &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(upperKeyBody)),
		})
		require.Nil(t, strErr)
		assert.Equal(t, bufUsage, strUsage)
		assert.Equal(t, 1400, strUsage.CompletionTokens)
		require.NotNil(t, strInfo.BillingImageCount)
		assert.Equal(t, 1, *strInfo.BillingImageCount)
	})

	t.Run("handles empty inlineData with escaped inline_data carrying PCM audio", func(t *testing.T) {
		body := fmt.Sprintf(`{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":""},"inline\u005fdata":{"mimeType":"audio/pcm;rate=24000","data":"%s"}}]},"finishReason":"STOP"}]}`, pcmPayload)
		bufC, _ := gin.CreateTestContext(httptest.NewRecorder())
		bufUsage, bufErr := handleBufferedGeminiTextGeneration(bufC, newInfo(false), &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
		})
		require.Nil(t, bufErr)
		assert.Equal(t, 25, bufUsage.CompletionTokens)
		assert.Equal(t, 25, bufUsage.CompletionTokenDetails.AudioTokens)

		for _, chunkSize := range []int{7, 64, len(body)} {
			var compactor geminiStreamCompactor
			raw := []byte(body)
			for i := 0; i < len(raw); i += chunkSize {
				compactor.write(raw[i:min(i+chunkSize, len(raw))])
			}
			require.NoError(t, compactor.invalidJSON, "chunkSize=%d", chunkSize)
			assert.Contains(t, compactor.compact.String(), `"data":"x"`, "chunkSize=%d", chunkSize)
			assert.NotContains(t, compactor.compact.String(), pcmPayload[:64], "chunkSize=%d", chunkSize)

			strC, _ := gin.CreateTestContext(httptest.NewRecorder())
			var parsed dto.GeminiChatResponse
			strUsage, strErr := decodeGeminiResponseWithStreamMeta(strC, newInfo(false), compactor.compact.Bytes(), &parsed, compactor.inlineMeta)
			require.Nil(t, strErr, "chunkSize=%d", chunkSize)
			assert.Equal(t, bufUsage, strUsage, "chunkSize=%d", chunkSize)
			assert.Equal(t, 25, strUsage.CompletionTokens, "chunkSize=%d", chunkSize)
			assert.Equal(t, 25, strUsage.CompletionTokenDetails.AudioTokens, "chunkSize=%d", chunkSize)
		}
	})
}

type ginResponseWriterAdapter struct {
	gin.ResponseWriter
	flushWriter *recordingFlushWriter
}

func (a *ginResponseWriterAdapter) Write(p []byte) (int, error) {
	return a.flushWriter.Write(p)
}

func (a *ginResponseWriterAdapter) WriteHeader(code int) {
	a.flushWriter.WriteHeader(code)
}

func (a *ginResponseWriterAdapter) Header() http.Header {
	return a.flushWriter.Header()
}

func (a *ginResponseWriterAdapter) Flush() {
	a.flushWriter.Flush()
}

type discardFlushWriter struct {
	gin.ResponseWriter
	header       http.Header
	status       int
	wroteHeader  bool
	firstWritten bool
	onFirstWrite func()
}

func (w *discardFlushWriter) Header() http.Header { return w.header }
func (w *discardFlushWriter) WriteHeader(code int) {
	w.status = code
	w.wroteHeader = true
}
func (w *discardFlushWriter) Write(p []byte) (int, error) {
	if !w.firstWritten && len(p) > 0 {
		w.firstWritten = true
		if w.onFirstWrite != nil {
			w.onFirstWrite()
		}
	}
	return len(p), nil
}
func (w *discardFlushWriter) Flush() {}

func BenchmarkGeminiTextGenerationLargeImage(b *testing.B) {
	gin.SetMode(gin.TestMode)
	const payloadBytes = 40 * 1024 * 1024
	prefix := `{"candidates":[{"content":{"role":"model","parts":[{"inlineData":{"mimeType":"image/png","data":"`
	suffix := `"}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":1400,"totalTokenCount":1410}}`
	body := make([]byte, 0, len(prefix)+payloadBytes+len(suffix))
	body = append(body, prefix...)
	block := bytes.Repeat([]byte("QUJD"), 1024)
	for len(body)-len(prefix) < payloadBytes {
		rem := payloadBytes - (len(body) - len(prefix))
		if rem < len(block) {
			body = append(body, block[:rem]...)
		} else {
			body = append(body, block...)
		}
	}
	body = append(body, suffix...)

	for _, tc := range []struct {
		name     string
		buffered bool
	}{
		{name: "buffered", buffered: true},
		{name: "streaming", buffered: false},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			var firstByteSum time.Duration
			for b.Loop() {
				start := time.Now()
				var ttft time.Duration
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-test:generateContent", nil)
				c.Writer = &discardFlushWriter{
					ResponseWriter: c.Writer,
					header:         make(http.Header),
					onFirstWrite: func() {
						ttft = time.Since(start)
					},
				}
				info := &relaycommon.RelayInfo{
					RelayMode:   relaymode.RelayModeGemini,
					ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-test"},
				}
				resp := &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(bytes.NewReader(body)),
				}
				var apiErr *types.NewAPIError
				if tc.buffered {
					_, apiErr = handleBufferedGeminiTextGeneration(c, info, resp)
				} else {
					_, apiErr = handleStreamingGeminiTextGeneration(c, info, resp)
				}
				if apiErr != nil {
					b.Fatal(apiErr)
				}
				firstByteSum += ttft
			}
			b.ReportMetric(float64(firstByteSum.Microseconds())/float64(b.N), "ttft_us/op")
		})
	}
}
