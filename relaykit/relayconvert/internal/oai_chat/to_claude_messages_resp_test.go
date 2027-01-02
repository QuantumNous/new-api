package oaichat

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	sharedopenai "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/openai"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResponseOpenAI2ClaudeToolUseInputIsObject(t *testing.T) {
	tests := []struct {
		name string
		args string
		want string
	}{
		{name: "large integer", args: `{"id":9007199254740993}`, want: `{"id":9007199254740993}`},
		{name: "nested integer", args: `{"ids":[18446744073709551615]}`, want: `{"ids":[18446744073709551615]}`},
		{name: "precise decimal", args: `{"value":0.123456789012345678901}`, want: `{"value":0.123456789012345678901}`},
		{name: "object", args: `{"q":"x"}`, want: `{"q":"x"}`},
		{name: "empty", args: "", want: `{}`},
		{name: "invalid", args: "{", want: `{}`},
		{name: "null", args: "null", want: `{}`},
		{name: "array", args: `["x"]`, want: `{}`},
		{name: "string", args: `"x"`, want: `{}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg := dto.Message{Role: "assistant"}
			msg.SetToolCalls([]dto.ToolCallRequest{
				{
					ID:   "call_1",
					Type: "function",
					Function: dto.FunctionRequest{
						Name:      "lookup",
						Arguments: tt.args,
					},
				},
			})

			resp := ResponseOpenAI2Claude(&dto.OpenAITextResponse{
				Id:    "chatcmpl_1",
				Model: "gpt-test",
				Choices: []dto.OpenAITextResponseChoice{
					{Message: msg, FinishReason: "tool_calls"},
				},
			}, nil)

			require.Len(t, resp.Content, 1)
			assert.Equal(t, "tool_use", resp.Content[0].Type)
			encoded, err := kitutil.Marshal(resp.Content[0].Input)
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(encoded))
		})
	}
}

func TestResponseOpenAI2ClaudeUsageCarriesOpenAIBillingUsage(t *testing.T) {
	resp := ResponseOpenAI2Claude(&dto.OpenAITextResponse{
		Id:    "chatcmpl_1",
		Model: "gpt-test",
		Choices: []dto.OpenAITextResponseChoice{
			{Message: dto.Message{Role: "assistant", Content: "hello"}, FinishReason: "stop"},
		},
		Usage: dto.Usage{
			PromptTokens:     11,
			CompletionTokens: 5,
			TotalTokens:      16,
		},
	}, nil)

	require.NotNil(t, resp.Usage)
	assert.Equal(t, 11, resp.Usage.InputTokens)
	assert.Equal(t, 5, resp.Usage.OutputTokens)
	require.NotNil(t, resp.Usage.BillingUsage)
	require.NotNil(t, resp.Usage.BillingUsage.OpenAIUsage)
	assert.Equal(t, dto.BillingUsageSourceOAIChat, resp.Usage.BillingUsage.Source)
	assert.Equal(t, dto.BillingUsageSemanticOpenAI, resp.Usage.BillingUsage.Semantic)
	assert.Equal(t, 11, resp.Usage.BillingUsage.OpenAIUsage.PromptTokens)
	assert.Equal(t, 5, resp.Usage.BillingUsage.OpenAIUsage.CompletionTokens)
	assert.Equal(t, 16, resp.Usage.BillingUsage.OpenAIUsage.TotalTokens)
	assert.Nil(t, resp.Usage.BillingUsage.OpenAIUsage.BillingUsage)
}

func TestResponseOpenAI2ClaudePreservesReasoningBeforeText(t *testing.T) {
	message := dto.Message{Role: "assistant", Content: "final answer"}
	message.ReasoningContent = ptr("considering the request")
	resp := ResponseOpenAI2Claude(&dto.OpenAITextResponse{
		Id:    "chatcmpl_1",
		Model: "gpt-test",
		Choices: []dto.OpenAITextResponseChoice{
			{Message: message, FinishReason: "stop"},
		},
	}, nil)

	require.Len(t, resp.Content, 2)
	assert.Equal(t, "thinking", resp.Content[0].Type)
	require.NotNil(t, resp.Content[0].Thinking)
	assert.Equal(t, "considering the request", *resp.Content[0].Thinking)
	assert.Equal(t, "text", resp.Content[1].Type)
	assert.Equal(t, "final answer", resp.Content[1].GetText())
}

func TestBuildClaudeUsageFromOpenAICacheWriteUsage(t *testing.T) {
	usage := buildClaudeUsageFromOpenAIUsage(&dto.Usage{
		PromptTokens:     3619,
		CompletionTokens: 36,
		TotalTokens:      3655,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens:     2921,
			CacheWriteTokens: 3616,
		},
	})

	require.NotNil(t, usage)
	// Claude semantics reports input_tokens excluding cache read/write; the
	// overlapping unadjusted prefixes drive the remainder negative, clamp to 0.
	assert.Equal(t, 0, usage.InputTokens)
	assert.Equal(t, 2921, usage.CacheReadInputTokens)
	assert.Equal(t, 3616, usage.CacheCreationInputTokens)
	assert.Equal(t, 36, usage.OutputTokens)
	require.NotNil(t, usage.BillingUsage)
	require.NotNil(t, usage.BillingUsage.OpenAIUsage)
	assert.Equal(t, dto.BillingUsageSemanticOpenAI, usage.BillingUsage.Semantic)
	assert.Equal(t, 3616, usage.BillingUsage.OpenAIUsage.PromptTokensDetails.CacheWriteTokens)
}

func TestStreamResponseOpenAI2ClaudeClosesTextThinkingAndToolBlocks(t *testing.T) {
	info := &convmeta.Values{
		ClaudeConvertInfo: &convmeta.ClaudeConvertInfo{
			LastMessagesType: convmeta.LastMessageTypeNone,
		},
	}

	info.SendResponseCount = 1
	textResponses := StreamResponseOpenAI2Claude(&dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl_1",
		Model: "gpt-test",
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{
				Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
					Content: ptr("hello"),
				},
			},
		},
	}, info)
	require.Len(t, textResponses, 3)
	assert.Equal(t, "message_start", textResponses[0].Type)
	assert.Equal(t, "content_block_start", textResponses[1].Type)
	assert.Equal(t, 0, textResponses[1].GetIndex())
	assert.Equal(t, "content_block_delta", textResponses[2].Type)

	info.SendResponseCount = 2
	thinkingResponses := StreamResponseOpenAI2Claude(&dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl_1",
		Model: "gpt-test",
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{
				Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
					ReasoningContent: ptr("thinking"),
				},
			},
		},
	}, info)
	require.Len(t, thinkingResponses, 3)
	assert.Equal(t, "content_block_stop", thinkingResponses[0].Type)
	assert.Equal(t, 0, thinkingResponses[0].GetIndex())
	assert.Equal(t, "content_block_start", thinkingResponses[1].Type)
	assert.Equal(t, 1, thinkingResponses[1].GetIndex())
	assert.Equal(t, "thinking", thinkingResponses[1].ContentBlock.Type)
	assert.Equal(t, "content_block_delta", thinkingResponses[2].Type)

	info.SendResponseCount = 3
	toolResponses := StreamResponseOpenAI2Claude(&dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl_1",
		Model: "gpt-test",
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{
				Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
					ToolCalls: []dto.ToolCallResponse{
						{
							Index: ptr(0),
							ID:    "call_1",
							Type:  "function",
							Function: dto.FunctionResponse{
								Name:      "lookup",
								Arguments: `{"q":"x"}`,
							},
						},
					},
				},
			},
		},
	}, info)
	require.Len(t, toolResponses, 3)
	assert.Equal(t, "content_block_stop", toolResponses[0].Type)
	assert.Equal(t, 1, toolResponses[0].GetIndex())
	assert.Equal(t, "content_block_start", toolResponses[1].Type)
	assert.Equal(t, 2, toolResponses[1].GetIndex())
	assert.Equal(t, "tool_use", toolResponses[1].ContentBlock.Type)
	assert.Equal(t, "content_block_delta", toolResponses[2].Type)

	info.SendResponseCount = 4
	finishResponses := StreamResponseOpenAI2Claude(&dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl_1",
		Model: "gpt-test",
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{FinishReason: ptr("tool_calls")},
		},
		Usage: &dto.Usage{
			PromptTokens:     7,
			CompletionTokens: 3,
			TotalTokens:      10,
		},
	}, info)
	require.Len(t, finishResponses, 3)
	assert.Equal(t, "content_block_stop", finishResponses[0].Type)
	assert.Equal(t, 2, finishResponses[0].GetIndex())
	assert.Equal(t, "message_delta", finishResponses[1].Type)
	assert.Equal(t, "tool_use", *finishResponses[1].Delta.StopReason)
	require.NotNil(t, finishResponses[1].Usage)
	require.NotNil(t, finishResponses[1].Usage.BillingUsage)
	require.NotNil(t, finishResponses[1].Usage.BillingUsage.OpenAIUsage)
	assert.Equal(t, 7, finishResponses[1].Usage.BillingUsage.OpenAIUsage.PromptTokens)
	assert.Equal(t, 3, finishResponses[1].Usage.BillingUsage.OpenAIUsage.CompletionTokens)
	assert.Equal(t, "message_stop", finishResponses[2].Type)
}

func TestStreamResponseOpenAI2ClaudeFirstFrameUsesUpstreamUsageWhenPresent(t *testing.T) {
	info := &convmeta.Values{
		EstimatePromptTokens: 32,
		SendResponseCount:    1,
		ClaudeConvertInfo:    &convmeta.ClaudeConvertInfo{LastMessagesType: convmeta.LastMessageTypeNone},
	}

	responses := StreamResponseOpenAI2Claude(&dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl_1",
		Model: "gpt-test",
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{Content: ptr("hello")},
		}},
		Usage: &dto.Usage{PromptTokens: 29, CompletionTokens: 0, TotalTokens: 29},
	}, info)
	require.NotEmpty(t, responses)
	require.Equal(t, "message_start", responses[0].Type)
	require.NotNil(t, responses[0].Message)
	require.NotNil(t, responses[0].Message.Usage)
	assert.Equal(t, 29, responses[0].Message.Usage.InputTokens)
}

func TestStreamResponseOpenAI2ClaudeMessageDeltaCorrectsEstimatedFirstFrame(t *testing.T) {
	info := &convmeta.Values{
		EstimatePromptTokens: 32,
		SendResponseCount:    1,
		ClaudeConvertInfo:    &convmeta.ClaudeConvertInfo{LastMessagesType: convmeta.LastMessageTypeNone},
	}

	first := StreamResponseOpenAI2Claude(&dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl_1",
		Model: "gpt-test",
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{Content: ptr("hello")},
		}},
	}, info)
	require.NotEmpty(t, first)
	require.Equal(t, "message_start", first[0].Type)
	require.NotNil(t, first[0].Message.Usage)
	assert.Equal(t, 32, first[0].Message.Usage.InputTokens)

	info.SendResponseCount = 2
	finish := StreamResponseOpenAI2Claude(&dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl_1",
		Model: "gpt-test",
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			FinishReason: ptr("stop"),
		}},
		Usage: &dto.Usage{PromptTokens: 29, CompletionTokens: 4, TotalTokens: 33},
	}, info)
	var delta *dto.ClaudeResponse
	for _, resp := range finish {
		if resp.Type == "message_delta" {
			delta = resp
			break
		}
	}
	require.NotNil(t, delta)
	require.NotNil(t, delta.Usage)
	assert.Equal(t, 29, delta.Usage.InputTokens)
	assert.Equal(t, 4, delta.Usage.OutputTokens)
}

func TestStreamResponseOpenAI2ClaudeMessageDeltaDoesNotZeroFirstFrameCache(t *testing.T) {
	info := &convmeta.Values{
		EstimatePromptTokens: 8,
		SendResponseCount:    1,
		ClaudeConvertInfo:    &convmeta.ClaudeConvertInfo{LastMessagesType: convmeta.LastMessageTypeNone},
	}

	first := StreamResponseOpenAI2Claude(&dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl_1",
		Model: "gpt-test",
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{Content: ptr("hello")},
		}},
		Usage: &dto.Usage{
			PromptTokens:     40,
			CompletionTokens: 0,
			TotalTokens:      40,
			PromptTokensDetails: dto.InputTokenDetails{
				CachedTokens:         20,
				CachedCreationTokens: 10,
			},
		},
	}, info)
	require.Equal(t, "message_start", first[0].Type)
	require.NotNil(t, first[0].Message.Usage)
	assert.Equal(t, 20, first[0].Message.Usage.CacheReadInputTokens)
	assert.Equal(t, 10, first[0].Message.Usage.CacheCreationInputTokens)

	info.SendResponseCount = 2
	finish := StreamResponseOpenAI2Claude(&dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl_1",
		Model: "gpt-test",
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			FinishReason: ptr("stop"),
		}},
		Usage: &dto.Usage{PromptTokens: 29, CompletionTokens: 4, TotalTokens: 33},
	}, info)
	var delta *dto.ClaudeResponse
	for _, resp := range finish {
		if resp.Type == "message_delta" {
			delta = resp
			break
		}
	}
	require.NotNil(t, delta)
	require.NotNil(t, delta.Usage)
	assert.Equal(t, 29, delta.Usage.InputTokens)
	assert.Equal(t, 20, delta.Usage.CacheReadInputTokens)
	assert.Equal(t, 10, delta.Usage.CacheCreationInputTokens)
}

func TestStreamResponseOpenAI2ClaudeGeminiBillingUsageOnStartAndDelta(t *testing.T) {
	info := &convmeta.Values{
		EstimatePromptTokens: 4994,
		SendResponseCount:    1,
		ClaudeConvertInfo:    &convmeta.ClaudeConvertInfo{LastMessagesType: convmeta.LastMessageTypeNone},
	}

	firstUsage := &dto.Usage{
		PromptTokens:     3868,
		CompletionTokens: 0,
		TotalTokens:      3868,
		BillingUsage: dto.NewGeminiChatBillingUsage(&dto.GeminiUsageMetadata{
			PromptTokenCount: 3868,
			TotalTokenCount:  3868,
		}),
	}
	first := StreamResponseOpenAI2Claude(&dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl_1",
		Model: "gpt-test",
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{Content: ptr("hello")},
		}},
		Usage: firstUsage,
	}, info)
	require.NotEmpty(t, first)
	require.Equal(t, "message_start", first[0].Type)
	require.NotNil(t, first[0].Message)
	require.NotNil(t, first[0].Message.Usage)
	assert.Equal(t, 3868, first[0].Message.Usage.InputTokens)
	require.NotNil(t, first[0].Message.Usage.BillingUsage)
	assert.Equal(t, dto.BillingUsageSourceGeminiChat, first[0].Message.Usage.BillingUsage.Source)
	assert.Equal(t, dto.BillingUsageSemanticGemini, first[0].Message.Usage.BillingUsage.Semantic)
	require.NotNil(t, first[0].Message.Usage.BillingUsage.GeminiUsageMetadata)
	assert.Equal(t, 3868, first[0].Message.Usage.BillingUsage.GeminiUsageMetadata.PromptTokenCount)

	info.SendResponseCount = 2
	finish := StreamResponseOpenAI2Claude(&dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl_1",
		Model: "gpt-test",
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			FinishReason: ptr("stop"),
		}},
		Usage: &dto.Usage{
			PromptTokens:     3868,
			CompletionTokens: 12,
			TotalTokens:      3880,
			BillingUsage: dto.NewGeminiChatBillingUsage(&dto.GeminiUsageMetadata{
				PromptTokenCount:     3868,
				CandidatesTokenCount: 12,
				TotalTokenCount:      3880,
			}),
		},
	}, info)
	var delta *dto.ClaudeResponse
	for _, resp := range finish {
		if resp.Type == "message_delta" {
			delta = resp
			break
		}
	}
	require.NotNil(t, delta)
	require.NotNil(t, delta.Usage)
	assert.Equal(t, 3868, delta.Usage.InputTokens)
	assert.Equal(t, 12, delta.Usage.OutputTokens)
	require.NotNil(t, delta.Usage.BillingUsage)
	assert.Equal(t, dto.BillingUsageSourceGeminiChat, delta.Usage.BillingUsage.Source)
	assert.Equal(t, dto.BillingUsageSemanticGemini, delta.Usage.BillingUsage.Semantic)
	require.NotNil(t, delta.Usage.BillingUsage.GeminiUsageMetadata)
	assert.Equal(t, 3868, delta.Usage.BillingUsage.GeminiUsageMetadata.PromptTokenCount)
	assert.Equal(t, 12, delta.Usage.BillingUsage.GeminiUsageMetadata.CandidatesTokenCount)
}

func TestNormalizeCacheCreationSplit(t *testing.T) {
	cache5m, cache1h := NormalizeCacheCreationSplit(10, 3, 2)
	assert.Equal(t, 8, cache5m)
	assert.Equal(t, 2, cache1h)

	cache5m, cache1h = NormalizeCacheCreationSplit(3, 5, 1)
	assert.Equal(t, 5, cache5m)
	assert.Equal(t, 1, cache1h)
}

func ptr[T any](value T) *T {
	return &value
}

func claudeToolChunk(t *testing.T, info *convmeta.Values, data string) []*dto.ClaudeResponse {
	t.Helper()
	var choice dto.ChatCompletionsStreamResponseChoice
	require.NoError(t, kitutil.UnmarshalJsonStr(data, &choice))
	info.IncrSendResponseCount()
	chunk := &dto.ChatCompletionsStreamResponse{Choices: []dto.ChatCompletionsStreamResponseChoice{choice}}
	if choice.FinishReason != nil {
		chunk.Usage = &dto.Usage{PromptTokens: 5, CompletionTokens: 3}
	}
	return StreamResponseOpenAI2Claude(chunk, info)
}

func TestClaudeStreamLifecycleIndependentOfHostCounter(t *testing.T) {
	info := &convmeta.Values{}
	assert.Empty(t, FinalizeStreamResponseOpenAI2Claude(info))
	chunk := &dto.ChatCompletionsStreamResponse{Choices: []dto.ChatCompletionsStreamResponseChoice{{
		Delta: dto.ChatCompletionsStreamResponseChoiceDelta{Content: ptr("a")},
	}}}
	first := StreamResponseOpenAI2Claude(chunk, info)
	require.Len(t, first, 3)
	assert.Equal(t, "message_start", first[0].Type)
	info.SendResponseCount = 1
	for range 2 {
		next := StreamResponseOpenAI2Claude(chunk, info)
		require.Len(t, next, 1)
		assert.Equal(t, "content_block_delta", next[0].Type)
	}
	last := FinalizeStreamResponseOpenAI2Claude(info)
	require.Len(t, last, 3)
	assert.Equal(t, "message_stop", last[2].Type)
	assert.Empty(t, FinalizeStreamResponseOpenAI2Claude(info))
}

func TestClaudeToolArgumentLimitAcrossCalls(t *testing.T) {
	info := &convmeta.Values{}
	args := strings.Repeat("x", sharedopenai.MaxToolCallBufferBytes/2+1)
	events := StreamResponseOpenAI2Claude(&dto.ChatCompletionsStreamResponse{
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{ToolCalls: []dto.ToolCallResponse{
				{ID: "a", Function: dto.FunctionResponse{Name: "a", Arguments: args}},
				{ID: "b", Function: dto.FunctionResponse{Name: "b", Arguments: args}},
			}},
		}},
	}, info)
	require.NotEmpty(t, events)
	assert.Equal(t, "error", events[len(events)-1].Type)
	assert.Empty(t, FinalizeStreamResponseOpenAI2Claude(info))
}

func TestClaudeStreamingMixedToolCalls(t *testing.T) {
	info := &convmeta.Values{}
	first := claudeToolChunk(t, info, `{"delta":{"reasoning_content":"think","content":"answer","tool_calls":[{"index":4,"id":"call_1","function":{"name":"lookup","arguments":"{\"q\":"}}]}}`)
	require.Len(t, first, 9)
	assert.Equal(t, "message_start", first[0].Type)
	for i, kind := range []string{"thinking", "text", "tool_use"} {
		start := first[1+3*i]
		require.Equal(t, "content_block_start", start.Type)
		assert.Equal(t, i, start.GetIndex())
		assert.Equal(t, kind, start.ContentBlock.Type)
		assert.Equal(t, "content_block_delta", first[2+3*i].Type)
	}
	assert.Equal(t, "think", *first[2].Delta.Thinking)
	assert.Equal(t, "answer", *first[5].Delta.Text)
	assert.Equal(t, `{"q":`, *first[8].Delta.PartialJson)
	assert.Empty(t, claudeToolChunk(t, info, `{"delta":{"content":"\n"}}`))
	last := claudeToolChunk(t, info, `{"delta":{"tool_calls":[{"index":4,"function":{"arguments":"1}"}}]},"finish_reason":"tool_calls"}`)
	require.Len(t, last, 4)
	assert.Equal(t, "1}", *last[0].Delta.PartialJson)
	assert.Equal(t, 2, last[0].GetIndex())
	assert.Equal(t, "content_block_stop", last[1].Type)
	assert.Equal(t, "tool_use", *last[2].Delta.StopReason)
	assert.Equal(t, "message_stop", last[3].Type)
}

func TestClaudeMixedFrameContinuesOneToolAndStartsAnother(t *testing.T) {
	info := &convmeta.Values{}
	first := claudeToolChunk(t, info, `{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"lookup","arguments":"{\"x\":"}}]}}`)
	require.Len(t, first, 3)
	assert.Equal(t, "a", first[1].ContentBlock.Id)
	mixed := claudeToolChunk(t, info, `{"delta":{"content":"next","tool_calls":[{"index":0,"function":{"arguments":"1}"}},{"index":1,"id":"b","function":{"name":"read","arguments":"{\"y\":"}}]}}`)
	require.Len(t, mixed, 7)
	assert.Equal(t, 0, mixed[0].GetIndex())
	assert.Equal(t, `{"x":1}`, *first[2].Delta.PartialJson+*mixed[0].Delta.PartialJson)
	assert.Equal(t, "content_block_stop", mixed[1].Type)
	assert.Equal(t, "next", *mixed[3].Delta.Text)
	assert.Equal(t, "b", mixed[5].ContentBlock.Id)
	assert.Equal(t, 2, mixed[5].GetIndex())
	last := claudeToolChunk(t, info, `{"delta":{"tool_calls":[{"index":1,"function":{"arguments":"2}"}}],"content":"done"}}`)
	require.Len(t, last, 4)
	assert.Equal(t, 2, last[0].GetIndex())
	assert.Equal(t, `{"y":2}`, *mixed[6].Delta.PartialJson+*last[0].Delta.PartialJson)
	assert.Equal(t, "done", *last[3].Delta.Text)
	tail := FinalizeStreamResponseOpenAI2Claude(info)
	require.Len(t, tail, 3)
	assert.Equal(t, "tool_use", *tail[1].Delta.StopReason)
	assert.Equal(t, "message_stop", tail[2].Type)
}

func TestClaudeParallelToolIndexesArriveAfterIDs(t *testing.T) {
	const first = `{"delta":{"tool_calls":[{"id":"a","function":{"name":"read","arguments":"{\"x\":"}},{"id":"b","function":{"name":"read","arguments":"{\"y\":"}}]}}`
	info := &convmeta.Values{}
	starts := claudeToolChunk(t, info, first)
	require.Len(t, starts, 5)
	last := claudeToolChunk(t, info, `{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"1}"}},{"index":1,"function":{"arguments":"2}"}}]},"finish_reason":"tool_calls"}`)
	require.Len(t, last, 6)
	for i, want := range []string{`{"x":1}`, `{"y":2}`} {
		assert.Equal(t, i, last[i].GetIndex())
		assert.Equal(t, want, *starts[2+i*2].Delta.PartialJson+*last[i].Delta.PartialJson)
	}
	assert.Equal(t, "tool_use", *last[4].Delta.StopReason)
	assert.Equal(t, "message_stop", last[5].Type)

	for _, fragment := range []string{
		`{"delta":{"tool_calls":[{"index":1,"function":{"arguments":"2}"}}]}}`,
		`{"delta":{"tool_calls":[{"index":1,"function":{"arguments":"2}"}},{"index":0,"function":{"arguments":"1}"}}]}}`,
	} {
		info := &convmeta.Values{}
		claudeToolChunk(t, info, first)
		events := claudeToolChunk(t, info, fragment)
		require.Len(t, events, 1)
		assert.Equal(t, "error", events[0].Type)
	}
}

func TestClaudeStreamingToolIdentity(t *testing.T) {
	info := &convmeta.Values{}
	first := claudeToolChunk(t, info, `{"delta":{"tool_calls":[{"id":"call_a","function":{"name":"a"}},{"id":"call_b","function":{"name":"b"}}]}}`)
	require.Len(t, first, 3)
	second := claudeToolChunk(t, info, `{"delta":{"tool_calls":[{"id":"call_b","function":{"arguments":"{}"}}]}}`)
	require.Len(t, second, 1)
	assert.Equal(t, 1, second[0].GetIndex())
	ambiguous := claudeToolChunk(t, info, `{"delta":{"tool_calls":[{"function":{"arguments":"{}"}}]}}`)
	require.Len(t, ambiguous, 1)
	assert.Equal(t, "error", ambiguous[0].Type)
	assert.Empty(t, FinalizeStreamResponseOpenAI2Claude(info))
}

func TestClaudeStreamingReusedToolIndex(t *testing.T) {
	const first = `{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"read","arguments":"{\"file\":1}"}}]}}`
	for _, tc := range []struct{ name, second, tail string }{
		{"complete", `{"delta":{"tool_calls":[{"index":0,"id":"b","function":{"name":"read","arguments":"{\"file\":2}"}}]}}`, `{"delta":{},"finish_reason":"tool_calls"}`},
		{"later arguments", `{"delta":{"tool_calls":[{"index":0,"id":"b","function":{"name":"read","arguments":""}}]}}`, `{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"file\":2}"}}]},"finish_reason":"tool_calls"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := &convmeta.Values{}
			events := claudeToolChunk(t, info, first)
			events = append(events, claudeToolChunk(t, info, tc.second)...)
			events = append(events, claudeToolChunk(t, info, tc.tail)...)
			require.Len(t, events, 9)
			assert.Equal(t, "message_start", events[0].Type)
			for i, id := range []string{"a", "b"} {
				start, delta, stop := events[1+2*i], events[2+2*i], events[5+i]
				require.Equal(t, "content_block_start", start.Type)
				assert.Equal(t, id, start.ContentBlock.Id)
				assert.Equal(t, i, start.GetIndex())
				require.Equal(t, "content_block_delta", delta.Type)
				assert.Equal(t, i, delta.GetIndex())
				assert.JSONEq(t, []string{`{"file":1}`, `{"file":2}`}[i], *delta.Delta.PartialJson)
				assert.Equal(t, "content_block_stop", stop.Type)
				assert.Equal(t, i, stop.GetIndex())
			}
			assert.Equal(t, "tool_use", *events[7].Delta.StopReason)
			assert.Equal(t, "message_stop", events[8].Type)
		})
	}
	for _, tc := range []struct{ previous, next string }{
		{`{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"read","arguments":"{"}}]}}`, `{"delta":{"tool_calls":[{"index":0,"id":"b","function":{"name":"read","arguments":"{}"}}]}}`},
		{first, `{"delta":{"tool_calls":[{"index":0,"id":"b","function":{"arguments":"{}"}}]}}`},
	} {
		info := &convmeta.Values{}
		claudeToolChunk(t, info, tc.previous)
		got := claudeToolChunk(t, info, tc.next)
		require.Len(t, got, 1)
		assert.Equal(t, "error", got[0].Type)
		assert.Empty(t, FinalizeStreamResponseOpenAI2Claude(info))
	}
}

func TestClaudeStreamingToolSnapshots(t *testing.T) {
	info := &convmeta.Values{}
	const first = `{"delta":{"tool_calls":[{"id":"call_a","function":{"name":"read","arguments":"{\"path\":\"long-name\"}"}}]}}`
	require.Len(t, claudeToolChunk(t, info, first), 3)
	assert.Empty(t, claudeToolChunk(t, info, first))
	other := claudeToolChunk(t, info, `{"delta":{"tool_calls":[{"id":"call_b","function":{"name":"read","arguments":"{}"}}]}}`)
	require.Len(t, other, 2)
	assert.Equal(t, 1, other[0].GetIndex())
	assert.Equal(t, "call_b", other[0].ContentBlock.Id)
	changed := claudeToolChunk(t, info, `{"delta":{"tool_calls":[{"id":"call_a","function":{"arguments":"{\"path\":\"new\"}"}}]},"finish_reason":"tool_calls"}`)
	require.NotEmpty(t, changed)
	assert.Equal(t, "error", changed[len(changed)-1].Type)
}

func TestClaudeToolReplayAfterFragmentedObject(t *testing.T) {
	info := &convmeta.Values{}
	// The quote is escaped across chunks. None of the braces inside the
	// string end the outer object, even when a delta is a whole "{}".
	parts := []string{`{"q":"a\`, `"}`, `{}`, `{}`, `","nested":`, `{}`, `}`}
	for i, part := range parts {
		call := dto.ToolCallResponse{Index: ptr(0), Function: dto.FunctionResponse{Arguments: part}}
		if i == 0 {
			call.ID, call.Function.Name = "a", "read"
		}
		events := StreamResponseOpenAI2Claude(&dto.ChatCompletionsStreamResponse{
			Choices: []dto.ChatCompletionsStreamResponseChoice{{
				Delta: dto.ChatCompletionsStreamResponseChoiceDelta{ToolCalls: []dto.ToolCallResponse{call}},
			}},
		}, info)
		require.NotEmpty(t, events)
		delta := events[len(events)-1]
		require.Equal(t, "content_block_delta", delta.Type)
		assert.Equal(t, part, *delta.Delta.PartialJson)
	}
	replay := claudeToolChunk(t, info, `{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"q\":\"a\\\"}{}{}\",\"nested\":{}}"}}]},"finish_reason":"tool_calls"}`)
	require.Len(t, replay, 3)
	assert.Equal(t, "content_block_stop", replay[0].Type)
	assert.Equal(t, "message_stop", replay[2].Type)
}

func TestClaudeIncompleteToolFailsClosed(t *testing.T) {
	for _, data := range []string{
		`{"delta":{"tool_calls":[{"id":"same","function":{"name":"read","arguments":"{}"}},{"id":"same","function":{"name":"read","arguments":"{}"}}]}}`,
		`{"delta":{"tool_calls":[{"index":99,"id":"call_a","function":{"arguments":"{}"}}]},"finish_reason":"tool_calls"}`,
		`{"delta":{"tool_calls":[{"index":0,"id":"call_b","function":{"name":"read","arguments":"{"}}]},"finish_reason":"tool_calls"}`,
		`{"delta":{"tool_calls":[{"index":0,"id":"call_b","function":{"name":"read","arguments":"null"}}]},"finish_reason":"tool_calls"}`,
	} {
		info := &convmeta.Values{}
		events := claudeToolChunk(t, info, data)
		require.NotEmpty(t, events)
		assert.Equal(t, "error", events[len(events)-1].Type)
		assert.Empty(t, FinalizeStreamResponseOpenAI2Claude(info))
	}
}

func TestClaudeStreamingLateToolMetadataAndRepeatedDeltas(t *testing.T) {
	info := &convmeta.Values{}
	first := claudeToolChunk(t, info, `{"delta":{"tool_calls":[{"function":{"arguments":"{\"x\":\""}}]}}`)
	require.Len(t, first, 1)
	started := claudeToolChunk(t, info, `{"delta":{"tool_calls":[{"index":7,"id":"call_a","function":{"name":"read","arguments":"ha"}}]}}`)
	require.Len(t, started, 2)
	assert.Equal(t, "call_a", started[0].ContentBlock.Id)
	assert.Equal(t, `{"x":"ha`, *started[1].Delta.PartialJson)
	middle := claudeToolChunk(t, info, `{"delta":{"tool_calls":[{"index":7,"function":{"arguments":"ha"}}]}}`)
	require.Len(t, middle, 1)
	assert.Equal(t, "ha", *middle[0].Delta.PartialJson)
	end := claudeToolChunk(t, info, `{"delta":{"tool_calls":[{"index":7,"function":{"arguments":"\"}"}}],"content":"done"},"finish_reason":"stop"}`)
	require.Len(t, end, 7)
	assert.Equal(t, `"}`, *end[0].Delta.PartialJson)
	assert.Equal(t, "content_block_stop", end[1].Type)
	assert.Equal(t, "done", *end[3].Delta.Text)
	assert.Equal(t, "end_turn", *end[5].Delta.StopReason)
	assert.Equal(t, "message_stop", end[6].Type)
}

func TestClaudeToolTruncatedAtTokenLimit(t *testing.T) {
	events := claudeToolChunk(t, &convmeta.Values{}, `{"delta":{"tool_calls":[{"index":0,"id":"call_a","function":{"name":"read","arguments":"{"}}]},"finish_reason":"length"}`)
	require.Len(t, events, 6)
	assert.Equal(t, "max_tokens", *events[4].Delta.StopReason)
	assert.Equal(t, "message_stop", events[5].Type)
}

func TestClaudeParallelToolsAnnounceInReadyOrder(t *testing.T) {
	info := &convmeta.Values{}
	first := claudeToolChunk(t, info, `{"delta":{"tool_calls":[{"index":7,"function":{"arguments":"{}"}},{"index":42,"id":"call_b","function":{"name":"b","arguments":"{}"}}]}}`)
	require.Len(t, first, 3)
	assert.Equal(t, 0, first[1].GetIndex())
	assert.Equal(t, "call_b", first[1].ContentBlock.Id)
	last := claudeToolChunk(t, info, `{"delta":{"tool_calls":[{"index":7,"id":"call_a","function":{"name":"a"}}]},"finish_reason":"tool_calls"}`)
	require.Len(t, last, 6)
	assert.Equal(t, 1, last[0].GetIndex())
	assert.Equal(t, "call_a", last[0].ContentBlock.Id)
	assert.Equal(t, "{}", *last[1].Delta.PartialJson)
	assert.ElementsMatch(t, []int{0, 1}, []int{last[2].GetIndex(), last[3].GetIndex()})
}
