package gemini

import (
	"net/http"
	"testing"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertOpenAIResponsesRequestToGeminiInstructionsAndInput(t *testing.T) {
	got := mustConvertResponsesToGemini(t, dto.OpenAIResponsesRequest{
		Model:        "gemini-test",
		Instructions: mustGeminiRawMessage(t, "system rules"),
		Input:        mustGeminiRawMessage(t, "hello"),
	})

	require.NotNil(t, got.SystemInstructions)
	require.Len(t, got.SystemInstructions.Parts, 1)
	assert.Equal(t, "system rules", got.SystemInstructions.Parts[0].Text)
	require.Len(t, got.Contents, 1)
	assert.Equal(t, "user", got.Contents[0].Role)
	require.Len(t, got.Contents[0].Parts, 1)
	assert.Equal(t, "hello", got.Contents[0].Parts[0].Text)
}

func TestConvertOpenAIResponsesRequestToGeminiFunctionToolAndChoice(t *testing.T) {
	got := mustConvertResponsesToGemini(t, dto.OpenAIResponsesRequest{
		Model: "gemini-test",
		Input: mustGeminiRawMessage(t, "lookup weather"),
		Tools: mustGeminiRawMessage(t, []map[string]any{
			{
				"type":        "function",
				"name":        "lookup",
				"description": "Lookup data",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"q": map[string]any{"type": "string"},
					},
				},
			},
			{"type": "custom", "name": "freeform"},
		}),
		ToolChoice: mustGeminiRawMessage(t, map[string]any{
			"type": "function",
			"name": "lookup",
		}),
	})

	tools := got.GetTools()
	require.Len(t, tools, 1)
	assert.Equal(t, "lookup", ojson.GetBytes(got.Tools, "0.functionDeclarations.0.name").String())
	assert.Equal(t, "Lookup data", ojson.GetBytes(got.Tools, "0.functionDeclarations.0.description").String())
	require.NotNil(t, got.ToolConfig)
	require.NotNil(t, got.ToolConfig.FunctionCallingConfig)
	assert.Equal(t, dto.FunctionCallingConfigMode("ANY"), got.ToolConfig.FunctionCallingConfig.Mode)
	assert.Equal(t, []string{"lookup"}, got.ToolConfig.FunctionCallingConfig.AllowedFunctionNames)
}

func TestConvertOpenAIResponsesRequestToGeminiFunctionCallConversation(t *testing.T) {
	got := mustConvertResponsesToGemini(t, dto.OpenAIResponsesRequest{
		Model: "gemini-test",
		Input: mustGeminiRawMessage(t, []map[string]any{
			{
				"role": "assistant",
				"content": []map[string]any{
					{"type": "output_text", "text": "I will call."},
				},
			},
			{
				"type":      "function_call",
				"call_id":   "call_1",
				"name":      "lookup",
				"arguments": map[string]any{"q": "x"},
			},
			{
				"type":    "function_call_output",
				"call_id": "call_1",
				"output":  map[string]any{"ok": true},
			},
		}),
		Tools: mustGeminiRawMessage(t, []map[string]any{
			{"type": "function", "name": "lookup", "parameters": map[string]any{"type": "object"}},
		}),
	})

	require.Len(t, got.Contents, 2)
	assert.Equal(t, "model", got.Contents[0].Role)
	require.Len(t, got.Contents[0].Parts, 2)
	require.NotNil(t, got.Contents[0].Parts[0].FunctionCall)
	assert.Equal(t, "lookup", got.Contents[0].Parts[0].FunctionCall.FunctionName)
	assert.Equal(t, map[string]any{"q": "x"}, got.Contents[0].Parts[0].FunctionCall.Arguments)
	assert.Equal(t, "I will call.", got.Contents[0].Parts[1].Text)

	assert.Equal(t, "user", got.Contents[1].Role)
	require.Len(t, got.Contents[1].Parts, 1)
	require.NotNil(t, got.Contents[1].Parts[0].FunctionResponse)
	assert.Equal(t, "lookup", got.Contents[1].Parts[0].FunctionResponse.Name)
	assert.Equal(t, map[string]any{"ok": true}, got.Contents[1].Parts[0].FunctionResponse.Response)
}

func TestConvertOpenAIResponsesRequestToGeminiKeepsCustomToolCalls(t *testing.T) {
	got := mustConvertResponsesToGemini(t, dto.OpenAIResponsesRequest{
		Model: "gemini-test",
		Input: mustGeminiRawMessage(t, []map[string]any{
			{
				"role": "assistant",
				"content": []map[string]any{
					{"type": "output_text", "text": "before custom"},
				},
			},
			{
				"type":    "custom_tool_call",
				"call_id": "call_custom",
				"name":    "apply_patch",
				"input":   "patch body",
			},
			{
				"type":    "custom_tool_call_output",
				"call_id": "call_custom",
				"output":  "ok",
			},
			{
				"type":    "function_call_output",
				"call_id": "call_custom",
				"output":  "legacy custom output",
			},
			{
				"role":    "user",
				"content": "next turn",
			},
		}),
		Tools: mustGeminiRawMessage(t, []map[string]any{
			{"type": "custom", "name": "apply_patch"},
			{"type": "unknown", "name": "unknown"},
		}),
	})

	// The cleaned schema has no additionalProperties, and the unknown tool is dropped.
	assert.JSONEq(t, `[{"functionDeclarations":[{
		"name":"apply_patch",
		"description":"This tool takes freeform text. Put the complete raw text in the \"input\" argument.",
		"parameters":{"type":"OBJECT","properties":{"input":{"type":"STRING","description":"Raw input for the tool."}},"required":["input"]}
	}]}]`, string(got.Tools))

	require.Len(t, got.Contents, 3)
	assert.Equal(t, "model", got.Contents[0].Role)
	require.Len(t, got.Contents[0].Parts, 2)
	require.NotNil(t, got.Contents[0].Parts[0].FunctionCall)
	assert.Equal(t, "apply_patch", got.Contents[0].Parts[0].FunctionCall.FunctionName)
	assert.Equal(t, map[string]any{"input": "patch body"}, got.Contents[0].Parts[0].FunctionCall.Arguments)
	assert.Equal(t, "before custom", got.Contents[0].Parts[1].Text)

	assert.Equal(t, "user", got.Contents[1].Role)
	require.Len(t, got.Contents[1].Parts, 2)
	for i, output := range []string{"ok", "legacy custom output"} {
		response := got.Contents[1].Parts[i].FunctionResponse
		require.NotNil(t, response)
		assert.Equal(t, "apply_patch", response.Name)
		assert.Equal(t, map[string]any{"content": output}, response.Response)
		assert.JSONEq(t, `"call_custom"`, string(response.ID))
	}

	assert.Equal(t, "user", got.Contents[2].Role)
	require.Len(t, got.Contents[2].Parts, 1)
	assert.Equal(t, "next turn", got.Contents[2].Parts[0].Text)
}

func mustConvertResponsesToGemini(t *testing.T, req dto.OpenAIResponsesRequest) *dto.GeminiChatRequest {
	t.Helper()
	info := &relaycommon.RelayInfo{
		OriginModelName: req.Model,
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: req.Model,
		},
	}
	got, err := (&Adaptor{}).ConvertOpenAIResponsesRequest(nil, info, req)
	require.NoError(t, err)
	geminiReq, ok := got.(*dto.GeminiChatRequest)
	require.True(t, ok)
	return geminiReq
}

func mustGeminiRawMessage(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := common.Marshal(value)
	require.NoError(t, err)
	return raw
}

// Gemini embeds plain text only. A content part fails the request with a 400
// that skips retries, because the request estimate billed for this channel
// counts parts Gemini would never receive.
func TestConvertEmbeddingRequestRejectsContentParts(t *testing.T) {
	imagePart := map[string]any{"type": "image_url", "image_url": map[string]any{"url": "https://example.com/cat.png"}}
	textPart := map[string]any{"type": "text", "text": "a cat"}
	for _, input := range []any{[]any{"a cat", imagePart}, []any{textPart}} {
		info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-embedding-001"}}
		_, err := (&Adaptor{}).ConvertEmbeddingRequest(nil, info, dto.EmbeddingRequest{Model: "gemini-embedding-001", Input: input})
		var apiErr *types.NewAPIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
		assert.True(t, types.IsSkipRetryError(apiErr))
	}

	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-embedding-001"}}
	got, err := (&Adaptor{}).ConvertEmbeddingRequest(nil, info, dto.EmbeddingRequest{Model: "gemini-embedding-001", Input: []any{"a cat", "a dog"}})
	require.NoError(t, err)
	wire, err := common.Marshal(got)
	require.NoError(t, err)
	assert.JSONEq(t, `["a cat","a dog"]`, ojson.GetBytes(wire, "requests.#.content.parts.0.text").Raw)
}

func TestConvertOpenAIResponsesRequestToGeminiKeepsMidConversationDeveloperInContents(t *testing.T) {
	got := mustConvertResponsesToGemini(t, dto.OpenAIResponsesRequest{
		Model:        "gemini-test",
		Instructions: mustGeminiRawMessage(t, "base system"),
		Input: mustGeminiRawMessage(t, []map[string]any{
			{"role": "developer", "content": "leading developer rules"},
			{"role": "user", "content": "turn 1"},
			{"role": "assistant", "content": "reply 1"},
			{"role": "developer", "content": "mid-conversation developer update"},
			{"role": "user", "content": "turn 2"},
		}),
	})

	require.NotNil(t, got.SystemInstructions)
	require.Len(t, got.SystemInstructions.Parts, 1)
	assert.Equal(t, "base system\nleading developer rules", got.SystemInstructions.Parts[0].Text)

	require.Len(t, got.Contents, 4)
	assert.Equal(t, "user", got.Contents[0].Role)
	assert.Equal(t, "turn 1", got.Contents[0].Parts[0].Text)
	assert.Equal(t, "model", got.Contents[1].Role)
	assert.Equal(t, "reply 1", got.Contents[1].Parts[0].Text)
	assert.Equal(t, "user", got.Contents[2].Role)
	assert.Equal(t, "mid-conversation developer update", got.Contents[2].Parts[0].Text)
	assert.Equal(t, "user", got.Contents[3].Role)
	assert.Equal(t, "turn 2", got.Contents[3].Parts[0].Text)
}

func TestConvertOpenAIResponsesRequestToGeminiDefersDeveloperBetweenFunctionCallAndOutput(t *testing.T) {
	got := mustConvertResponsesToGemini(t, dto.OpenAIResponsesRequest{
		Model:        "gemini-test",
		Instructions: mustGeminiRawMessage(t, "base system"),
		Input: mustGeminiRawMessage(t, []map[string]any{
			{"role": "user", "content": "spawn worker"},
			{"type": "function_call", "call_id": "call_1", "name": "lookup", "arguments": map[string]any{"q": "a"}},
			{"type": "function_call", "call_id": "call_2", "name": "create_thread", "arguments": map[string]any{"title": "t"}},
			{"type": "function_call_output", "call_id": "call_1", "output": "ok"},
			{"role": "developer", "content": "mid-tool developer update"},
			{"type": "function_call_output", "call_id": "call_2", "output": "thread_123"},
		}),
	})

	require.NotNil(t, got.SystemInstructions)
	assert.Equal(t, "base system", got.SystemInstructions.Parts[0].Text)

	require.Len(t, got.Contents, 4)
	assert.Equal(t, "user", got.Contents[0].Role)
	assert.Equal(t, "model", got.Contents[1].Role)
	require.Len(t, got.Contents[1].Parts, 2)
	assert.Equal(t, "lookup", got.Contents[1].Parts[0].FunctionCall.FunctionName)
	assert.Equal(t, "create_thread", got.Contents[1].Parts[1].FunctionCall.FunctionName)

	assert.Equal(t, "user", got.Contents[2].Role)
	require.Len(t, got.Contents[2].Parts, 2)
	require.NotNil(t, got.Contents[2].Parts[0].FunctionResponse)
	require.NotNil(t, got.Contents[2].Parts[1].FunctionResponse)
	assert.Equal(t, "lookup", got.Contents[2].Parts[0].FunctionResponse.Name)
	assert.Equal(t, "create_thread", got.Contents[2].Parts[1].FunctionResponse.Name)

	assert.Equal(t, "user", got.Contents[3].Role)
	assert.Equal(t, "mid-tool developer update", got.Contents[3].Parts[0].Text)
}

func TestConvertOpenAIResponsesRequestToGeminiFallsBackOrphanedFunctionOutputToUserText(t *testing.T) {
	got := mustConvertResponsesToGemini(t, dto.OpenAIResponsesRequest{
		Model: "gemini-test",
		Input: mustGeminiRawMessage(t, []map[string]any{
			{"role": "user", "content": "compacted summary"},
			{"type": "function_call_output", "call_id": "call_orphan", "name": "create_thread", "output": "thread_123"},
			{"role": "user", "content": "continue"},
		}),
	})

	require.Len(t, got.Contents, 3)
	assert.Equal(t, "user", got.Contents[1].Role)
	require.Len(t, got.Contents[1].Parts, 1)
	assert.Nil(t, got.Contents[1].Parts[0].FunctionResponse)
	assert.Contains(t, got.Contents[1].Parts[0].Text, "create_thread")
	assert.Contains(t, got.Contents[1].Parts[0].Text, "thread_123")

	emptyGot := mustConvertResponsesToGemini(t, dto.OpenAIResponsesRequest{
		Model: "gemini-test",
		Input: mustGeminiRawMessage(t, []map[string]any{
			{"role": "user", "content": "compacted summary"},
			{"type": "function_call_output", "call_id": "call_empty", "name": "create_thread", "output": map[string]any{}},
		}),
	})
	require.Len(t, emptyGot.Contents, 2)
	assert.Contains(t, emptyGot.Contents[1].Parts[0].Text, "create_thread")
	assert.Contains(t, emptyGot.Contents[1].Parts[0].Text, "{}")
}
