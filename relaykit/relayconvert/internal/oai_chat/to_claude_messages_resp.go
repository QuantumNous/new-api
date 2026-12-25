package oaichat

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/reasonmap"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	sharedclaude "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/claude"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
)

func generateStopBlock(index int) *dto.ClaudeResponse {
	return &dto.ClaudeResponse{
		Type:  "content_block_stop",
		Index: kitutil.GetPointer[int](index),
	}
}

// Bound the validation copy of active arguments. Deltas still go to the
// client as soon as their tool is identifiable.
const maxToolCallBufferBytes = 8 << 20

func abortClaudeConversion(state *convmeta.ClaudeConvertInfo, message string) []*dto.ClaudeResponse {
	state.Done = true
	return []*dto.ClaudeResponse{{
		Type:  "error",
		Error: types.ClaudeError{Type: "api_error", Message: "relay stream conversion error: " + message},
	}}
}

func startClaudeTool(state *convmeta.ClaudeConvertInfo, tool *convmeta.ClaudeStreamToolCall) []*dto.ClaudeResponse {
	// A later tool can become identifiable first. Assign the downstream
	// index when we announce the block, not when the first fragment arrives.
	tool.BlockIndex = state.Index
	state.Index++
	tool.Started = true
	idx := tool.BlockIndex
	responses := []*dto.ClaudeResponse{{
		Index: &idx,
		Type:  "content_block_start",
		ContentBlock: &dto.ClaudeMediaMessage{
			Id:    tool.ID,
			Type:  "tool_use",
			Name:  tool.Name,
			Input: map[string]any{},
		},
	}}
	if tool.PendingArguments != "" {
		responses = append(responses, claudeToolDelta(idx, tool.PendingArguments))
		tool.PendingArguments = ""
	}
	return responses
}

func claudeToolDelta(index int, arguments string) *dto.ClaudeResponse {
	return &dto.ClaudeResponse{
		Index: &index,
		Type:  "content_block_delta",
		Delta: &dto.ClaudeMediaMessage{Type: "input_json_delta", PartialJson: &arguments},
	}
}

func isToolArgumentObject(arguments string) bool {
	raw := kitutil.StringToByteSlice(strings.TrimSpace(arguments))
	return len(raw) >= 2 && raw[0] == '{' && raw[len(raw)-1] == '}' && kitutil.Valid(raw)
}

func streamClaudeToolCalls(state *convmeta.ClaudeConvertInfo, calls []dto.ToolCallResponse) []*dto.ClaudeResponse {
	if state.LastMessagesType != convmeta.LastMessageTypeTools {
		state.LastMessagesType = convmeta.LastMessageTypeTools
		state.ToolCallBaseIndex = state.Index
		state.ToolCallByIndex = make(map[int]*convmeta.ClaudeStreamToolCall)
		state.ToolCallByID = make(map[string]*convmeta.ClaudeStreamToolCall)
	}
	var responses []*dto.ClaudeResponse
	seen := make(map[*convmeta.ClaudeStreamToolCall]bool, len(calls))
	for position, call := range calls {
		id := strings.TrimSpace(call.ID)
		tool := state.ToolCallByID[id]
		if call.Index != nil {
			indexed := state.ToolCallByIndex[*call.Index]
			if *call.Index < 0 || (tool != nil && indexed != nil && tool != indexed) {
				return abortClaudeConversion(state, "conflicting tool call index and id")
			}
			if indexed != nil {
				if id != "" && indexed.ID != "" && id != indexed.ID {
					return abortClaudeConversion(state, "tool call changed id")
				}
				tool = indexed
			} else if tool != nil && tool.UpstreamIndex != nil {
				return abortClaudeConversion(state, "tool call changed index")
			} else if tool == nil && len(state.ToolCalls) == 1 && len(calls) == 1 {
				// An index may arrive after the first fragment of a single call.
				only := state.ToolCalls[0]
				if only.UpstreamIndex == nil && (id == "" || only.ID == "") {
					tool = only
				}
			}
		} else if tool == nil && position < len(state.ToolCalls) {
			// A subset of parallel calls does not retain the original positions.
			// Never assign an unidentified fragment to the first tool by default.
			candidate := state.ToolCalls[position]
			if id == "" || candidate.ID == "" {
				if len(calls) < len(state.ToolCalls) {
					return abortClaudeConversion(state, "ambiguous tool call without an index")
				}
				tool = candidate
			}
		}
		if tool == nil {
			tool = &convmeta.ClaudeStreamToolCall{}
			state.ToolCalls = append(state.ToolCalls, tool)
		}
		if seen[tool] {
			return abortClaudeConversion(state, "ambiguous parallel tool calls")
		}
		seen[tool] = true
		if call.Index != nil && tool.UpstreamIndex == nil {
			tool.UpstreamIndex = kitutil.GetPointer(*call.Index)
			state.ToolCallByIndex[*call.Index] = tool
		}
		if tool.ID == "" && id != "" {
			tool.ID = id
			state.ToolCallByID[id] = tool
		}
		if name := strings.TrimSpace(call.Function.Name); name != "" {
			if tool.Name != "" && tool.Name != name {
				return abortClaudeConversion(state, "tool call changed name")
			}
			tool.Name = name
		}

		args := call.Function.Arguments
		// A complete object replay is unambiguous. Repeated partial strings
		// can be real deltas, so never deduplicate them by prefix or length.
		if tool.Arguments.Len() > 0 && isToolArgumentObject(args) && isToolArgumentObject(tool.Arguments.String()) {
			if args != tool.Arguments.String() {
				return abortClaudeConversion(state, "conflicting tool argument snapshots")
			}
			args = ""
		}
		if len(args) > maxToolCallBufferBytes-state.ToolBufferBytes {
			return abortClaudeConversion(state, "tool call arguments exceed the buffer limit")
		}
		state.ToolBufferBytes += len(args)
		tool.Arguments.WriteString(args)
		if !tool.Started {
			tool.PendingArguments = tool.Arguments.String()
			if tool.ID != "" && tool.Name != "" {
				responses = append(responses, startClaudeTool(state, tool)...)
			}
		} else if args != "" {
			responses = append(responses, claudeToolDelta(tool.BlockIndex, args))
		}
	}
	state.ToolCallMaxIndexOffset = len(state.ToolCalls) - 1
	return responses
}

// closeClaudeBlocks is shared by content transitions, explicit finishes and
// stream finalization. Never finish a malformed tool as a successful call.
func closeClaudeBlocks(state *convmeta.ClaudeConvertInfo) []*dto.ClaudeResponse {
	var responses []*dto.ClaudeResponse
	switch state.LastMessagesType {
	case convmeta.LastMessageTypeText, convmeta.LastMessageTypeThinking:
		responses = append(responses, generateStopBlock(state.Index))
		state.Index++
	case convmeta.LastMessageTypeTools:
		for _, tool := range state.ToolCalls {
			if tool.Name == "" {
				return abortClaudeConversion(state, "incomplete tool call missing name")
			}
			// A provider can legitimately truncate a call at its token limit.
			switch state.FinishReason {
			case "length", "max_tokens", "content_filter":
			default:
				if args := strings.TrimSpace(tool.Arguments.String()); args != "" && !isToolArgumentObject(args) {
					return abortClaudeConversion(state, "tool arguments do not form a JSON object")
				}
			}
			if !tool.Started {
				if tool.ID == "" {
					tool.ID = fmt.Sprintf("toolu_%s", kitutil.GetUUID())
				}
				responses = append(responses, startClaudeTool(state, tool)...)
			}
			responses = append(responses, generateStopBlock(tool.BlockIndex))
		}
		state.ToolCallBaseIndex = 0
		state.ToolCallMaxIndexOffset = 0
		state.ToolBufferBytes = 0
		state.ToolCalls = nil
		state.ToolCallByIndex = nil
		state.ToolCallByID = nil
	}
	state.LastMessagesType = convmeta.LastMessageTypeNone
	return responses
}

func finishClaudeMessage(state *convmeta.ClaudeConvertInfo, usage *dto.ClaudeUsage) []*dto.ClaudeResponse {
	stopReason := stopReasonOpenAI2Claude(state.FinishReason)
	if stopReason == "" {
		stopReason = "end_turn"
		if state.LastMessagesType == convmeta.LastMessageTypeTools {
			stopReason = "tool_use"
		}
	}
	responses := closeClaudeBlocks(state)
	if state.Done {
		return responses
	}
	state.Done = true
	return append(responses,
		&dto.ClaudeResponse{Type: "message_delta", Usage: usage, Delta: &dto.ClaudeMediaMessage{StopReason: &stopReason}},
		&dto.ClaudeResponse{Type: "message_stop"},
	)
}

func buildClaudeUsageFromOpenAIUsage(oaiUsage *dto.Usage) *dto.ClaudeUsage {
	return sharedclaude.UsageFromOpenAI(oaiUsage)
}

func clientVisibleClaudeStreamUsage(state *convmeta.ClaudeConvertInfo, incoming *dto.Usage) *dto.ClaudeUsage {
	prior := buildClaudeUsageFromOpenAIUsage(state.Usage)
	converted := buildClaudeUsageFromOpenAIUsage(incoming)
	if incoming != nil {
		state.Usage = dto.MergeUsageNonZero(state.Usage, incoming)
	}
	if prior == nil {
		return converted
	}
	if converted == nil {
		return prior
	}
	return dto.MergeClaudeUsageNonZero(prior, converted)
}

func NormalizeCacheCreationSplit(totalTokens int, tokens5m int, tokens1h int) (int, int) {
	return sharedclaude.NormalizeCacheCreationSplit(totalTokens, tokens5m, tokens1h)
}

func StreamResponseOpenAI2Claude(openAIResponse *dto.ChatCompletionsStreamResponse, info convmeta.Meta) []*dto.ClaudeResponse {
	if info == nil {
		info = &convmeta.Values{}
	}
	state := info.EnsureClaudeConvertInfo()
	if state.Done || openAIResponse == nil {
		return nil
	}
	if len(openAIResponse.Choices) == 0 {
		// A host may supply estimated usage even for an empty trailer.
		// That alone does not make an empty chunk a completion signal.
		usage := clientVisibleClaudeStreamUsage(state, openAIResponse.Usage)
		if !state.MessageStarted || usage == nil || (openAIResponse.Usage == nil && state.FinishReason == "") {
			return nil
		}
		return finishClaudeMessage(state, usage)
	}

	var claudeResponses []*dto.ClaudeResponse
	if !state.MessageStarted {
		state.MessageStarted = true
		state.LastMessagesType = convmeta.LastMessageTypeNone
		// Client-visible Claude stream usage matches billing merge: first
		// frame records first, a later non-zero field overrides, and a later
		// zero/missing field never erases a first-frame positive. Anthropic
		// clients treat message_delta as authoritative for the fields it
		// carries, including a corrected input_tokens.
		startUsage := &dto.ClaudeUsage{
			InputTokens:  info.GetEstimatePromptTokens(),
			OutputTokens: 0,
		}
		if openAIResponse.Usage != nil && dto.HasOpenAIUsageTokens(openAIResponse.Usage) {
			if real := buildClaudeUsageFromOpenAIUsage(openAIResponse.Usage); real != nil {
				startUsage = real
			}
			state.Usage = dto.MergeUsageNonZero(state.Usage, openAIResponse.Usage)
		}
		msg := &dto.ClaudeMediaMessage{
			Id:    openAIResponse.Id,
			Model: openAIResponse.Model,
			Type:  "message",
			Role:  "assistant",
			Usage: startUsage,
		}
		msg.SetContent(make([]any, 0))
		claudeResponses = append(claudeResponses, &dto.ClaudeResponse{
			Type:    "message_start",
			Message: msg,
		})
	}

	choice := openAIResponse.Choices[0]
	doneChunk := openAIResponse.IsFinished()
	if doneChunk {
		state.FinishReason = *choice.FinishReason
	}

	// Process a continuing tool's last argument before closing its block.
	// For a new call, emit same-chunk thinking and text first so the tool
	// stays open for subsequent argument fragments.
	calls := choice.Delta.ToolCalls
	if state.LastMessagesType == convmeta.LastMessageTypeTools && len(calls) > 0 {
		claudeResponses = append(claudeResponses, streamClaudeToolCalls(state, calls)...)
		if state.Done {
			return claudeResponses
		}
		calls = nil
	}

	reasoning := choice.Delta.GetReasoningContent()
	text := choice.Delta.GetContentString()
	if (state.LastMessagesType == convmeta.LastMessageTypeTools || len(calls) > 0) && strings.TrimSpace(text) == "" {
		text = ""
	}
	if reasoning != "" {
		if state.LastMessagesType != convmeta.LastMessageTypeThinking {
			claudeResponses = append(claudeResponses, closeClaudeBlocks(state)...)
			if state.Done {
				return claudeResponses
			}
			claudeResponses = append(claudeResponses, &dto.ClaudeResponse{
				Index: kitutil.GetPointer(state.Index), Type: "content_block_start",
				ContentBlock: &dto.ClaudeMediaMessage{Type: "thinking", Thinking: kitutil.GetPointer("")},
			})
			state.LastMessagesType = convmeta.LastMessageTypeThinking
		}
		claudeResponses = append(claudeResponses, &dto.ClaudeResponse{
			Index: kitutil.GetPointer(state.Index), Type: "content_block_delta",
			Delta: &dto.ClaudeMediaMessage{Type: "thinking_delta", Thinking: &reasoning},
		})
	}

	citations := chatAnnotationsToClaude(choice.Delta.Annotations, "")
	if text != "" || len(citations) > 0 {
		if state.LastMessagesType != convmeta.LastMessageTypeText {
			claudeResponses = append(claudeResponses, closeClaudeBlocks(state)...)
			if state.Done {
				return claudeResponses
			}
			claudeResponses = append(claudeResponses, &dto.ClaudeResponse{
				Index: kitutil.GetPointer(state.Index), Type: "content_block_start",
				ContentBlock: &dto.ClaudeMediaMessage{Type: "text", Text: kitutil.GetPointer("")},
			})
			state.LastMessagesType = convmeta.LastMessageTypeText
		}
		if text != "" {
			claudeResponses = append(claudeResponses, &dto.ClaudeResponse{
				Index: kitutil.GetPointer(state.Index), Type: "content_block_delta",
				Delta: &dto.ClaudeMediaMessage{Type: "text_delta", Text: &text},
			})
		}
		for _, citation := range citations {
			claudeResponses = append(claudeResponses, &dto.ClaudeResponse{
				Index: kitutil.GetPointer(state.Index), Type: "content_block_delta",
				Delta: &dto.ClaudeMediaMessage{Type: "citations_delta", Citation: citation},
			})
		}
	}

	if len(calls) > 0 {
		claudeResponses = append(claudeResponses, closeClaudeBlocks(state)...)
		claudeResponses = append(claudeResponses, streamClaudeToolCalls(state, calls)...)
	}

	if doneChunk && !state.Done {
		// Some providers follow finish_reason with a separate usage chunk.
		if usage := clientVisibleClaudeStreamUsage(state, openAIResponse.Usage); usage != nil {
			claudeResponses = append(claudeResponses, finishClaudeMessage(state, usage)...)
		}
	}
	return claudeResponses
}

func FinalizeStreamResponseOpenAI2Claude(info convmeta.Meta) []*dto.ClaudeResponse {
	if info == nil {
		return nil
	}
	state := info.EnsureClaudeConvertInfo()
	if state.Done || !state.MessageStarted || (state.LastMessagesType == convmeta.LastMessageTypeNone && state.FinishReason == "") {
		return nil
	}
	return finishClaudeMessage(state, clientVisibleClaudeStreamUsage(state, nil))
}

func ResponseOpenAI2Claude(openAIResponse *dto.OpenAITextResponse, info convmeta.Meta) *dto.ClaudeResponse {
	var stopReason string
	contents := make([]dto.ClaudeMediaMessage, 0)
	claudeResponse := &dto.ClaudeResponse{
		Id:    openAIResponse.Id,
		Type:  "message",
		Role:  "assistant",
		Model: openAIResponse.Model,
	}
	for _, choice := range openAIResponse.Choices {
		stopReason = stopReasonOpenAI2Claude(choice.FinishReason)
		reasoningContent := choice.Message.GetReasoningContent()
		textContent := choice.Message.StringContent()
		toolCalls := choice.Message.ParseToolCalls()
		if reasoningContent != "" {
			claudeContent := dto.ClaudeMediaMessage{Type: "thinking"}
			claudeContent.Thinking = kitutil.GetPointer(reasoningContent)
			contents = append(contents, claudeContent)
		}
		if textContent != "" || (reasoningContent == "" && len(toolCalls) == 0) {
			claudeContent := dto.ClaudeMediaMessage{}
			claudeContent.Type = "text"
			claudeContent.SetText(textContent)
			citations := chatAnnotationsToClaude(choice.Message.Annotations, textContent)
			if len(citations) > 0 {
				claudeContent.Citations, _ = kitutil.Marshal(citations)
			}
			contents = append(contents, claudeContent)
		}
		for _, toolUse := range toolCalls {
			claudeContent := dto.ClaudeMediaMessage{}
			claudeContent.Type = "tool_use"
			claudeContent.Id = toolUse.ID
			claudeContent.Name = toolUse.Function.Name
			mapParams := map[string]json.RawMessage{}
			if strings.TrimSpace(toolUse.Function.Arguments) != "" {
				var parsed map[string]json.RawMessage
				if err := kitutil.Unmarshal([]byte(toolUse.Function.Arguments), &parsed); err == nil && parsed != nil {
					mapParams = parsed
				}
			}
			claudeContent.Input = mapParams
			contents = append(contents, claudeContent)
		}
	}
	claudeResponse.Content = contents
	claudeResponse.StopReason = stopReason
	claudeResponse.Usage = buildClaudeUsageFromOpenAIUsage(&openAIResponse.Usage)

	return claudeResponse
}

func stopReasonOpenAI2Claude(reason string) string {
	return reasonmap.OpenAIFinishReasonToClaudeStopReason(reason)
}
