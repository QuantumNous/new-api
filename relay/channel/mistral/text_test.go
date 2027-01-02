package mistral

import (
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeMistralToolCallID(t *testing.T) {
	tests := []struct {
		name      string
		id        string
		unchanged bool
	}{
		{name: "valid 9-char alphanumeric stays unchanged", id: "Ab39Xy12Z", unchanged: true},
		{name: "openai call id", id: "call_abc123xyz"},
		{name: "bedrock-like hyphenated id", id: "i-nKGDr5g"},
		{name: "claude toolu id", id: "toolu_01ABCDEF"},
		{name: "shared prefix id 1", id: "call_function_1"},
		{name: "shared prefix id 2", id: "call_function_2"},
	}

	normalized := make(map[string]string, len(tests))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got1 := normalizeMistralToolCallID(tt.id)
			got2 := normalizeMistralToolCallID(tt.id)

			assert.Equal(t, got1, got2)
			assert.True(t, mistralToolCallIdRegexp.MatchString(got1), "id %q should match ^[a-zA-Z0-9]{9}$", got1)
			if tt.unchanged {
				assert.Equal(t, tt.id, got1)
			}
			normalized[tt.id] = got1
		})
	}

	assert.NotEqual(t, normalized["call_function_1"], normalized["call_function_2"])

	// Verify assistant tool_calls[].id and tool message tool_call_id match deterministically across repeated conversions.
	makeReq := func() *dto.GeneralOpenAIRequest {
		assistantMsg := dto.Message{Role: "assistant", Content: ""}
		assistantMsg.SetToolCalls([]dto.ToolCallRequest{
			{ID: "call_abc123xyz", Type: "function", Function: dto.FunctionRequest{Name: "get_weather", Arguments: `{"city":"Paris"}`}},
			{ID: "Ab39Xy12Z", Type: "function", Function: dto.FunctionRequest{Name: "get_time", Arguments: `{}`}},
		})
		return &dto.GeneralOpenAIRequest{
			Model: "mistral-large-latest",
			Messages: []dto.Message{
				{Role: "user", Content: "Weather and time?"},
				assistantMsg,
				{Role: "tool", ToolCallId: "call_abc123xyz", Content: "18C"},
				{Role: "tool", ToolCallId: "Ab39Xy12Z", Content: "12:00"},
			},
		}
	}

	out1 := requestOpenAI2Mistral(makeReq())
	out2 := requestOpenAI2Mistral(makeReq())

	require.Len(t, out1.Messages, 4)
	require.Len(t, out2.Messages, 4)

	tc1 := out1.Messages[1].ParseToolCalls()
	tc2 := out2.Messages[1].ParseToolCalls()
	require.Len(t, tc1, 2)
	require.Len(t, tc2, 2)

	assert.Equal(t, tc1[0].ID, tc2[0].ID)
	assert.Equal(t, tc1[0].ID, out1.Messages[2].ToolCallId)
	assert.Equal(t, tc2[0].ID, out2.Messages[2].ToolCallId)
	assert.True(t, mistralToolCallIdRegexp.MatchString(tc1[0].ID))

	assert.Equal(t, "Ab39Xy12Z", tc1[1].ID)
	assert.Equal(t, "Ab39Xy12Z", out1.Messages[3].ToolCallId)
}

func TestRequestOpenAI2MistralMessageOrderingAndRoles(t *testing.T) {
	t.Run("inserts single assistant Done. transition between consecutive tool messages and user", func(t *testing.T) {
		assistantMsg := dto.Message{Role: "assistant", Content: ""}
		assistantMsg.SetToolCalls([]dto.ToolCallRequest{
			{ID: "call_tool_a", Type: "function", Function: dto.FunctionRequest{Name: "a", Arguments: `{}`}},
			{ID: "call_tool_b", Type: "function", Function: dto.FunctionRequest{Name: "b", Arguments: `{}`}},
		})

		req := &dto.GeneralOpenAIRequest{
			Model: "mistral-large-latest",
			Messages: []dto.Message{
				{Role: "user", Content: "run tools"},
				assistantMsg,
				{Role: "tool", ToolCallId: "call_tool_a", Content: "res a"},
				{Role: "tool", ToolCallId: "call_tool_b", Content: "res b"},
				{Role: "user", Content: "next question"},
			},
		}

		out := requestOpenAI2Mistral(req)
		require.Len(t, out.Messages, 6)
		assert.Equal(t, "user", out.Messages[0].Role)
		assert.Equal(t, "assistant", out.Messages[1].Role)
		assert.Equal(t, "tool", out.Messages[2].Role)
		assert.Equal(t, "tool", out.Messages[3].Role)
		assert.Equal(t, "assistant", out.Messages[4].Role)
		assert.Equal(t, []dto.MediaContent{{Type: dto.ContentTypeText, Text: "Done."}}, out.Messages[4].Content)
		assert.Equal(t, "user", out.Messages[5].Role)
	})

	t.Run("does not insert transition when tool is already followed by assistant", func(t *testing.T) {
		assistantMsg := dto.Message{Role: "assistant", Content: ""}
		assistantMsg.SetToolCalls([]dto.ToolCallRequest{
			{ID: "call_tool_a", Type: "function", Function: dto.FunctionRequest{Name: "a", Arguments: `{}`}},
		})

		req := &dto.GeneralOpenAIRequest{
			Model: "mistral-large-latest",
			Messages: []dto.Message{
				{Role: "user", Content: "run tool"},
				assistantMsg,
				{Role: "tool", ToolCallId: "call_tool_a", Content: "res a"},
				{Role: "assistant", Content: "reply"},
				{Role: "user", Content: "next question"},
			},
		}

		out := requestOpenAI2Mistral(req)
		require.Len(t, out.Messages, 5)
		assert.Equal(t, []string{"user", "assistant", "tool", "assistant", "user"}, []string{
			out.Messages[0].Role,
			out.Messages[1].Role,
			out.Messages[2].Role,
			out.Messages[3].Role,
			out.Messages[4].Role,
		})
	})

	t.Run("maps developer role to system and handles string image_url safely", func(t *testing.T) {
		req := &dto.GeneralOpenAIRequest{
			Model: "mistral-large-latest",
			Messages: []dto.Message{
				{Role: "developer", Content: "be concise"},
				{
					Role: "user",
					Content: []dto.MediaContent{
						{Type: dto.ContentTypeText, Text: "describe"},
						{Type: dto.ContentTypeImageURL, ImageUrl: "https://example.com/cat.png"},
						{Type: dto.ContentTypeImageURL, ImageUrl: &dto.MessageImageUrl{Url: "https://example.com/dog.png"}},
					},
				},
			},
		}

		out := requestOpenAI2Mistral(req)
		require.Len(t, out.Messages, 2)
		assert.Equal(t, "system", out.Messages[0].Role)

		parts := out.Messages[1].ParseContent()
		require.Len(t, parts, 3)
		assert.Equal(t, "https://example.com/cat.png", parts[1].ImageUrl)
		assert.Equal(t, "https://example.com/dog.png", parts[2].ImageUrl)
	})
}

func TestRequestOpenAI2MistralFieldsAndZeroPreservation(t *testing.T) {
	t.Run("forwards supported fields, maps seed to random_seed, and omits forbidden fields", func(t *testing.T) {
		reasoningText := "secret chain of thought"
		assistantName := "helper"
		req := &dto.GeneralOpenAIRequest{
			Model:               "mistral-large-latest",
			Stream:              common.GetPointer(true),
			StreamOptions:       &dto.StreamOptions{IncludeUsage: true},
			MaxCompletionTokens: common.GetPointer(uint(512)),
			ReasoningEffort:     "high",
			Reasoning:           common.RawMessage(`{"effort":"high"}`),
			Temperature:         common.GetPointer(0.7),
			TopP:                common.GetPointer(0.9),
			TopK:                common.GetPointer(40),
			Stop:                []string{"END"},
			N:                   common.GetPointer(2),
			PresencePenalty:     common.GetPointer(0.25),
			FrequencyPenalty:    common.GetPointer(0.5),
			ResponseFormat: &dto.ResponseFormat{
				Type:       "json_schema",
				JsonSchema: common.RawMessage(`{"name":"answer","schema":{"type":"object"}}`),
			},
			Seed:             common.GetPointer(42.0),
			ParallelTooCalls: common.GetPointer(true),
			PromptCacheKey:   "session-123",
			Tools: []dto.ToolCallRequest{
				{Type: "function", Function: dto.FunctionRequest{Name: "search"}},
			},
			ToolChoice: "auto",
			Messages: []dto.Message{
				{
					Role:             "assistant",
					Name:             &assistantName,
					Content:          "hello",
					ReasoningContent: &reasoningText,
					Reasoning:        &reasoningText,
				},
			},
		}

		out := requestOpenAI2Mistral(req)
		wire, err := common.Marshal(out)
		require.NoError(t, err)

		var payload map[string]any
		require.NoError(t, common.Unmarshal(wire, &payload))

		assert.Equal(t, "mistral-large-latest", payload["model"])
		assert.Equal(t, true, payload["stream"])
		assert.Equal(t, float64(512), payload["max_tokens"])
		assert.Equal(t, "high", payload["reasoning_effort"])
		assert.Equal(t, 0.7, payload["temperature"])
		assert.Equal(t, 0.9, payload["top_p"])
		assert.Equal(t, float64(40), payload["top_k"])
		assert.Equal(t, []any{"END"}, payload["stop"])
		assert.Equal(t, float64(2), payload["n"])
		assert.Equal(t, 0.25, payload["presence_penalty"])
		assert.Equal(t, 0.5, payload["frequency_penalty"])
		assert.Equal(t, float64(42), payload["random_seed"])
		assert.Equal(t, true, payload["parallel_tool_calls"])
		assert.Equal(t, "session-123", payload["prompt_cache_key"])
		assert.Equal(t, "auto", payload["tool_choice"])
		assert.Contains(t, payload, "response_format")
		assert.Contains(t, payload, "tools")

		assert.NotContains(t, payload, "seed")
		assert.NotContains(t, payload, "stream_options")
		assert.NotContains(t, payload, "reasoning")

		msgs, ok := payload["messages"].([]any)
		require.True(t, ok)
		require.Len(t, msgs, 1)
		msgMap, ok := msgs[0].(map[string]any)
		require.True(t, ok)
		assert.NotContains(t, msgMap, "reasoning_content")
		assert.NotContains(t, msgMap, "reasoning")
		assert.NotContains(t, msgMap, "name")
	})

	t.Run("preserves explicit zero and false values and skips non-finite seed", func(t *testing.T) {
		nan := math.NaN()
		req := &dto.GeneralOpenAIRequest{
			Model:            "mistral-small-latest",
			Stream:           common.GetPointer(false),
			MaxTokens:        common.GetPointer(uint(0)),
			Temperature:      common.GetPointer(0.0),
			TopP:             common.GetPointer(0.0),
			TopK:             common.GetPointer(0),
			PresencePenalty:  common.GetPointer(0.0),
			FrequencyPenalty: common.GetPointer(0.0),
			Seed:             common.GetPointer(0.0),
			ParallelTooCalls: common.GetPointer(false),
			Messages:         []dto.Message{{Role: "user", Content: "hi"}},
		}

		out := requestOpenAI2Mistral(req)
		wire, err := common.Marshal(out)
		require.NoError(t, err)

		var payload map[string]any
		require.NoError(t, common.Unmarshal(wire, &payload))

		assert.Equal(t, false, payload["stream"])
		assert.Equal(t, float64(0), payload["max_tokens"])
		assert.Equal(t, 0.0, payload["temperature"])
		assert.Equal(t, 0.0, payload["top_p"])
		assert.Equal(t, float64(0), payload["top_k"])
		assert.Equal(t, 0.0, payload["presence_penalty"])
		assert.Equal(t, 0.0, payload["frequency_penalty"])
		assert.Equal(t, float64(0), payload["random_seed"])
		assert.Equal(t, false, payload["parallel_tool_calls"])

		req.Seed = &nan
		outNaN := requestOpenAI2Mistral(req)
		assert.Nil(t, outNaN.RandomSeed)
	})
}

func TestMistralAdaptorConvertOpenAIRequest(t *testing.T) {
	adaptor := &Adaptor{}

	t.Run("records reasoning_effort without clobbering existing suffix effort and handles nil ChannelMeta", func(t *testing.T) {
		info := &relaycommon.RelayInfo{ReasoningEffort: "medium"}
		converted, err := adaptor.ConvertOpenAIRequest(nil, info, &dto.GeneralOpenAIRequest{
			Model:    "mistral-large-latest",
			Messages: []dto.Message{{Role: "user", Content: "hi"}},
		})
		require.NoError(t, err)
		require.IsType(t, &MistralChatRequest{}, converted)
		assert.Equal(t, "medium", info.GetReasoningEffort())

		converted, err = adaptor.ConvertOpenAIRequest(nil, info, &dto.GeneralOpenAIRequest{
			Model:           "mistral-large-latest",
			ReasoningEffort: "high",
			Messages:        []dto.Message{{Role: "user", Content: "hi"}},
		})
		require.NoError(t, err)
		assert.Equal(t, "high", info.GetReasoningEffort())
		assert.Equal(t, "high", converted.(*MistralChatRequest).ReasoningEffort)
	})

	t.Run("applies channel system prompt across absent, keep, and override cases", func(t *testing.T) {
		cases := []struct {
			name         string
			override     bool
			messages     []dto.Message
			wantRoles    []string
			wantFirstTxt string
			wantCtxFlag  bool
		}{
			{
				name:         "prepends system prompt when absent",
				override:     false,
				messages:     []dto.Message{{Role: "user", Content: "hello"}},
				wantRoles:    []string{"system", "user"},
				wantFirstTxt: "Channel system prompt",
				wantCtxFlag:  false,
			},
			{
				name:         "keeps existing developer/system prompt when override is false",
				override:     false,
				messages:     []dto.Message{{Role: "developer", Content: "Client prompt"}, {Role: "user", Content: "hello"}},
				wantRoles:    []string{"system", "user"},
				wantFirstTxt: "Client prompt",
				wantCtxFlag:  false,
			},
			{
				name:         "prepends channel prompt into existing system message when override is true",
				override:     true,
				messages:     []dto.Message{{Role: "developer", Content: "Client prompt"}, {Role: "user", Content: "hello"}},
				wantRoles:    []string{"system", "user"},
				wantFirstTxt: "Channel system prompt",
				wantCtxFlag:  true,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				gin.SetMode(gin.TestMode)
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

				info := &relaycommon.RelayInfo{
					ChannelMeta: &relaycommon.ChannelMeta{
						ChannelSetting: dto.ChannelSettings{
							SystemPrompt:         "Channel system prompt",
							SystemPromptOverride: tc.override,
						},
					},
				}
				converted, err := adaptor.ConvertOpenAIRequest(c, info, &dto.GeneralOpenAIRequest{
					Model:    "mistral-large-latest",
					Messages: tc.messages,
				})
				require.NoError(t, err)
				out := converted.(*MistralChatRequest)

				require.Len(t, out.Messages, len(tc.wantRoles))
				for i, role := range tc.wantRoles {
					assert.Equal(t, role, out.Messages[i].Role)
				}
				parts := out.Messages[0].ParseContent()
				require.NotEmpty(t, parts)
				assert.Equal(t, tc.wantFirstTxt, parts[0].Text)
				if tc.wantCtxFlag {
					require.Len(t, parts, 2)
					assert.Equal(t, "Client prompt", parts[1].Text)
				}

				_, overrideSet := common.GetContextKey(c, constant.ContextKeySystemPromptOverride)
				assert.Equal(t, tc.wantCtxFlag, overrideSet)
			})
		}
	})
}
