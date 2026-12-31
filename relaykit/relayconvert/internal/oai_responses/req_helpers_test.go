package oairesponses

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestObjectValuePreservesNumbersAndRejectsNull(t *testing.T) {
	t.Run("object string preserves 64-bit integer", func(t *testing.T) {
		got := ObjectValue(`{"id":9007199254740993,"nested":{"seq":1234567890123456789}}`, "arguments")
		require.NotNil(t, got)
		expected := map[string]any{
			"id": json.Number("9007199254740993"),
			"nested": map[string]any{
				"seq": json.Number("1234567890123456789"),
			},
		}
		assert.Equal(t, expected, got)

		raw, err := kitutil.Marshal(got)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, kitutil.UnmarshalUseNumber(raw, &decoded))
		assert.Equal(t, expected, decoded)
		assert.IsType(t, json.Number(""), decoded["id"])
	})

	t.Run("array string preserves 64-bit integer", func(t *testing.T) {
		got := ObjectValue(`[9007199254740993]`, "arguments")
		require.NotNil(t, got)
		expected := map[string]any{"arguments": []any{json.Number("9007199254740993")}}
		assert.Equal(t, expected, got)

		raw, err := kitutil.Marshal(got)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, kitutil.UnmarshalUseNumber(raw, &decoded))
		assert.Equal(t, expected, decoded)
	})

	t.Run("null string returns non-nil fallback map", func(t *testing.T) {
		got := ObjectValue("null", "arguments")
		require.NotNil(t, got)
		assert.Equal(t, map[string]any{"arguments": "null"}, got)
		assert.IsType(t, "", got["arguments"])
	})
}

func TestGeminiResponseMapPreservesNumbersAndRejectsNull(t *testing.T) {
	t.Run("object string preserves 64-bit integer", func(t *testing.T) {
		got := GeminiResponseMap(`{"order_id":9007199254740993}`)
		require.NotNil(t, got)
		expected := map[string]any{"order_id": json.Number("9007199254740993")}
		assert.Equal(t, expected, got)

		raw, err := kitutil.Marshal(got)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, kitutil.UnmarshalUseNumber(raw, &decoded))
		assert.Equal(t, expected, decoded)
		assert.IsType(t, json.Number(""), decoded["order_id"])
	})

	t.Run("array string preserves 64-bit integer", func(t *testing.T) {
		got := GeminiResponseMap(`[9007199254740993]`)
		require.NotNil(t, got)
		expected := map[string]any{"result": []any{json.Number("9007199254740993")}}
		assert.Equal(t, expected, got)

		raw, err := kitutil.Marshal(got)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, kitutil.UnmarshalUseNumber(raw, &decoded))
		assert.Equal(t, expected, decoded)
	})

	t.Run("null string returns non-nil fallback map", func(t *testing.T) {
		got := GeminiResponseMap("null")
		require.NotNil(t, got)
		assert.Equal(t, map[string]any{"content": "null"}, got)
		assert.IsType(t, "", got["content"])
	})
}

func TestResponsesRequestConversionsPreserveLargeIntegers(t *testing.T) {
	input := json.RawMessage(`[
		{"type":"message","role":"user","content":"lookup"},
		{"type":"function_call","call_id":"call_1","name":"get_order","arguments":"{\"order_id\":9007199254740993}"},
		{"type":"function_call_output","call_id":"call_1","output":{"order_id":9007199254740993,"amount":1234567890123456789}}
	]`)
	maxTokens := uint(1024)
	req := &dto.OpenAIResponsesRequest{
		Model:           "gpt-4o",
		Input:           input,
		MaxOutputTokens: &maxTokens,
	}

	expectedArguments := map[string]any{
		"order_id": json.Number("9007199254740993"),
	}
	expectedOutput := map[string]any{
		"order_id": json.Number("9007199254740993"),
		"amount":   json.Number("1234567890123456789"),
	}

	t.Run("to Claude Messages", func(t *testing.T) {
		out, err := OpenAIResponsesRequestToClaudeMessages(context.Background(), nil, req)
		require.NoError(t, err)
		require.NotNil(t, out)
		raw, err := kitutil.Marshal(out)
		require.NoError(t, err)

		var decoded struct {
			Messages []struct {
				Role    string           `json:"role"`
				Content []map[string]any `json:"content"`
			} `json:"messages"`
		}
		require.NoError(t, kitutil.UnmarshalUseNumber(raw, &decoded))
		require.Len(t, decoded.Messages, 3)
		require.Len(t, decoded.Messages[1].Content, 1)
		require.Len(t, decoded.Messages[2].Content, 1)

		call := decoded.Messages[1].Content[0]
		require.NotNil(t, call)
		assert.Equal(t, "tool_use", call["type"])
		assert.Equal(t, "call_1", call["id"])
		assert.IsType(t, map[string]any{}, call["input"])
		assert.Equal(t, expectedArguments, call["input"])

		result := decoded.Messages[2].Content[0]
		require.NotNil(t, result)
		assert.Equal(t, "tool_result", result["type"])
		assert.Equal(t, "call_1", result["tool_use_id"])
		assert.IsType(t, map[string]any{}, result["content"])
		assert.Equal(t, expectedOutput, result["content"])
	})

	t.Run("to Gemini Chat", func(t *testing.T) {
		out, err := OpenAIResponsesRequestToGeminiChat(context.Background(), req, nil)
		require.NoError(t, err)
		require.NotNil(t, out)
		raw, err := kitutil.Marshal(out)
		require.NoError(t, err)

		var decoded struct {
			Contents []struct {
				Parts []struct {
					FunctionCall     map[string]any `json:"functionCall"`
					FunctionResponse map[string]any `json:"functionResponse"`
				} `json:"parts"`
			} `json:"contents"`
		}
		require.NoError(t, kitutil.UnmarshalUseNumber(raw, &decoded))
		require.Len(t, decoded.Contents, 3)
		require.Len(t, decoded.Contents[1].Parts, 1)
		require.Len(t, decoded.Contents[2].Parts, 1)

		call := decoded.Contents[1].Parts[0].FunctionCall
		require.NotNil(t, call)
		assert.Equal(t, "get_order", call["name"])
		assert.IsType(t, map[string]any{}, call["args"])
		assert.Equal(t, expectedArguments, call["args"])

		result := decoded.Contents[2].Parts[0].FunctionResponse
		require.NotNil(t, result)
		assert.Equal(t, "get_order", result["name"])
		assert.IsType(t, map[string]any{}, result["response"])
		assert.Equal(t, expectedOutput, result["response"])
	})

	t.Run("to OpenAI Chat", func(t *testing.T) {
		out, err := ResponsesRequestToChatCompletionsRequest(context.Background(), nil, req)
		require.NoError(t, err)
		require.NotNil(t, out)
		raw, err := kitutil.Marshal(out)
		require.NoError(t, err)

		var decoded struct {
			Messages []struct {
				Role      string `json:"role"`
				Content   any    `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Function struct {
						Arguments any `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
				ToolCallID string `json:"tool_call_id"`
			} `json:"messages"`
		}
		require.NoError(t, kitutil.UnmarshalUseNumber(raw, &decoded))
		require.Len(t, decoded.Messages, 3)
		require.Len(t, decoded.Messages[1].ToolCalls, 1)

		call := decoded.Messages[1].ToolCalls[0]
		assert.Equal(t, "call_1", call.ID)
		arguments, ok := call.Function.Arguments.(string)
		require.True(t, ok, "tool call arguments must be a JSON-encoded string")
		var decodedArguments map[string]any
		require.NoError(t, kitutil.UnmarshalUseNumber([]byte(arguments), &decodedArguments))
		assert.Equal(t, expectedArguments, decodedArguments)
		assert.IsType(t, json.Number(""), decodedArguments["order_id"])

		result := decoded.Messages[2]
		assert.Equal(t, "tool", result.Role)
		assert.Equal(t, "call_1", result.ToolCallID)
		output, ok := result.Content.(string)
		require.True(t, ok, "tool output must be a JSON-encoded string")
		var decodedOutput map[string]any
		require.NoError(t, kitutil.UnmarshalUseNumber([]byte(output), &decodedOutput))
		assert.Equal(t, expectedOutput, decodedOutput)
		assert.IsType(t, json.Number(""), decodedOutput["order_id"])
		assert.IsType(t, json.Number(""), decodedOutput["amount"])
	})
}
