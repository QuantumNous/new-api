package oaichat

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const largeNumberToolArgs = `{"id":9007199254740993,"amount":1.50,"nested":{"ids":[9007199254740995]}}`

func TestOpenAIChatRequestToClaudeMessagesPreservesToolArgumentNumbers(t *testing.T) {
	msg := dto.Message{Role: "assistant"}
	msg.SetToolCalls([]dto.ToolCallRequest{
		{
			ID:   "call_1",
			Type: "function",
			Function: dto.FunctionRequest{
				Name:      "lookup",
				Arguments: largeNumberToolArgs,
			},
		},
	})

	maxTokens := uint(16)
	got, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, dto.GeneralOpenAIRequest{
		Model:     "claude-test",
		MaxTokens: &maxTokens,
		Messages:  []dto.Message{{Role: "user", Content: "find it"}, msg},
	})
	require.NoError(t, err)
	require.Len(t, got.Messages, 2)

	blocks, ok := got.Messages[1].Content.([]dto.ClaudeMediaMessage)
	require.True(t, ok)

	var toolUse *dto.ClaudeMediaMessage
	for i := range blocks {
		if blocks[i].Type == "tool_use" {
			toolUse = &blocks[i]
			break
		}
	}
	require.NotNil(t, toolUse)

	encoded, err := json.Marshal(toolUse.Input)
	require.NoError(t, err)
	assert.JSONEq(t, largeNumberToolArgs, string(encoded))
	assert.Contains(t, string(encoded), "9007199254740993")
	assert.Contains(t, string(encoded), "1.50")
	assert.Contains(t, string(encoded), "9007199254740995")
}

func TestOpenAIChatRequestToGeminiPreservesToolArgumentNumbers(t *testing.T) {
	msg := dto.Message{Role: "assistant"}
	msg.SetToolCalls([]dto.ToolCallRequest{
		{
			ID:   "call_1",
			Type: "function",
			Function: dto.FunctionRequest{
				Name:      "lookup",
				Arguments: largeNumberToolArgs,
			},
		},
	})

	got, err := OpenAIChatRequestToGeminiGenerateContent(context.Background(), dto.GeneralOpenAIRequest{
		Model:    "gemini-2.5-pro",
		Messages: []dto.Message{msg},
	}, nil)
	require.NoError(t, err)
	require.Len(t, got.Contents, 1)
	require.Len(t, got.Contents[0].Parts, 1)
	require.NotNil(t, got.Contents[0].Parts[0].FunctionCall)

	encoded, err := json.Marshal(got.Contents[0].Parts[0].FunctionCall.Arguments)
	require.NoError(t, err)
	assert.JSONEq(t, largeNumberToolArgs, string(encoded))
	assert.Contains(t, string(encoded), "9007199254740993")
	assert.Contains(t, string(encoded), "1.50")
	assert.Contains(t, string(encoded), "9007199254740995")
}

func TestResponseOpenAI2GeminiPreservesToolArgumentNumbers(t *testing.T) {
	msg := dto.Message{Role: "assistant"}
	msg.SetToolCalls([]dto.ToolCallRequest{
		{
			ID:   "call_1",
			Type: "function",
			Function: dto.FunctionRequest{
				Name:      "lookup",
				Arguments: largeNumberToolArgs,
			},
		},
	})

	resp := ResponseOpenAI2Gemini(&dto.OpenAITextResponse{
		Model: "gpt-test",
		Choices: []dto.OpenAITextResponseChoice{
			{
				Index:        0,
				Message:      msg,
				FinishReason: "tool_calls",
			},
		},
	}, nil)
	require.Len(t, resp.Candidates, 1)
	require.Len(t, resp.Candidates[0].Content.Parts, 1)
	require.NotNil(t, resp.Candidates[0].Content.Parts[0].FunctionCall)

	encoded, err := json.Marshal(resp.Candidates[0].Content.Parts[0].FunctionCall.Arguments)
	require.NoError(t, err)
	assert.JSONEq(t, largeNumberToolArgs, string(encoded))
	assert.Contains(t, string(encoded), "9007199254740993")
	assert.Contains(t, string(encoded), "1.50")
	assert.Contains(t, string(encoded), "9007199254740995")
}

func TestOpenAIChatRequestToClaudeMessagesDiscardsPartiallyDecodedToolArguments(t *testing.T) {
	msg := dto.Message{Role: "assistant"}
	msg.SetToolCalls([]dto.ToolCallRequest{
		{
			ID:   "call_trailing",
			Type: "function",
			Function: dto.FunctionRequest{
				Name:      "lookup",
				Arguments: `{"id":1} trailing`,
			},
		},
	})

	maxTokens := uint(16)
	got, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, dto.GeneralOpenAIRequest{
		Model:     "claude-test",
		MaxTokens: &maxTokens,
		Messages:  []dto.Message{{Role: "user", Content: "find it"}, msg},
	})
	require.NoError(t, err)
	require.Len(t, got.Messages, 2)

	blocks, ok := got.Messages[1].Content.([]dto.ClaudeMediaMessage)
	require.True(t, ok)

	var toolUse *dto.ClaudeMediaMessage
	for i := range blocks {
		if blocks[i].Type == "tool_use" {
			toolUse = &blocks[i]
			break
		}
	}
	require.NotNil(t, toolUse)
	assert.Empty(t, toolUse.Input)
}
