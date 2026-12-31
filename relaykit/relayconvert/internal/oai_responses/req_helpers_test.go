package oairesponses

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
)

func TestObjectValuePreservesNumbersAndRejectsNull(t *testing.T) {
	t.Run("object string preserves 64-bit integer", func(t *testing.T) {
		got := ObjectValue(`{"id":9007199254740993,"nested":{"seq":1234567890123456789}}`, "arguments")
		raw, err := kitutil.Marshal(got)
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		if !strings.Contains(string(raw), "9007199254740993") || !strings.Contains(string(raw), "1234567890123456789") {
			t.Fatalf("lost integer precision in ObjectValue: %s", string(raw))
		}
	})

	t.Run("array string preserves 64-bit integer", func(t *testing.T) {
		got := ObjectValue(`[9007199254740993]`, "arguments")
		raw, err := kitutil.Marshal(got)
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		if !strings.Contains(string(raw), "9007199254740993") {
			t.Fatalf("lost integer precision in array ObjectValue: %s", string(raw))
		}
	})

	t.Run("null string returns non-nil fallback map", func(t *testing.T) {
		got := ObjectValue("null", "arguments")
		if got == nil {
			t.Fatal("expected non-nil map for JSON null string, got nil")
		}
		if got["arguments"] != "null" {
			t.Fatalf("expected fallback key arguments=null, got %#v", got)
		}
	})
}

func TestGeminiResponseMapPreservesNumbersAndRejectsNull(t *testing.T) {
	t.Run("object string preserves 64-bit integer", func(t *testing.T) {
		got := GeminiResponseMap(`{"order_id":9007199254740993}`)
		raw, err := kitutil.Marshal(got)
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		if !strings.Contains(string(raw), "9007199254740993") {
			t.Fatalf("lost integer precision in GeminiResponseMap: %s", string(raw))
		}
	})

	t.Run("array string preserves 64-bit integer", func(t *testing.T) {
		got := GeminiResponseMap(`[9007199254740993]`)
		raw, err := kitutil.Marshal(got)
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		if !strings.Contains(string(raw), "9007199254740993") {
			t.Fatalf("lost integer precision in array GeminiResponseMap: %s", string(raw))
		}
	})

	t.Run("null string returns non-nil fallback map", func(t *testing.T) {
		got := GeminiResponseMap("null")
		if got == nil {
			t.Fatal("expected non-nil map for JSON null string, got nil")
		}
		if got["content"] != "null" {
			t.Fatalf("expected fallback key content=null, got %#v", got)
		}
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

	t.Run("to Claude Messages", func(t *testing.T) {
		out, err := OpenAIResponsesRequestToClaudeMessages(context.Background(), nil, req)
		if err != nil {
			t.Fatalf("OpenAIResponsesRequestToClaudeMessages failed: %v", err)
		}
		raw, err := kitutil.Marshal(out)
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		if !strings.Contains(string(raw), "9007199254740993") || !strings.Contains(string(raw), "1234567890123456789") {
			t.Fatalf("lost integer precision converting Responses to Claude Messages: %s", string(raw))
		}
	})

	t.Run("to Gemini Chat", func(t *testing.T) {
		out, err := OpenAIResponsesRequestToGeminiChat(context.Background(), req, nil)
		if err != nil {
			t.Fatalf("OpenAIResponsesRequestToGeminiChat failed: %v", err)
		}
		raw, err := kitutil.Marshal(out)
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		if !strings.Contains(string(raw), "9007199254740993") || !strings.Contains(string(raw), "1234567890123456789") {
			t.Fatalf("lost integer precision converting Responses to Gemini Chat: %s", string(raw))
		}
	})

	t.Run("to OpenAI Chat", func(t *testing.T) {
		out, err := ResponsesRequestToChatCompletionsRequest(context.Background(), nil, req)
		if err != nil {
			t.Fatalf("ResponsesRequestToChatCompletionsRequest failed: %v", err)
		}
		raw, err := kitutil.Marshal(out)
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		if !strings.Contains(string(raw), "9007199254740993") || !strings.Contains(string(raw), "1234567890123456789") {
			t.Fatalf("lost integer precision converting Responses to OpenAI Chat: %s", string(raw))
		}
	})
}
