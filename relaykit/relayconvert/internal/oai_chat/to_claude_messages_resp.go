package oaichat

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/reasonmap"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	sharedclaude "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/claude"
	sharedopenai "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/openai"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
)

func generateStopBlock(index int) *dto.ClaudeResponse {
	return &dto.ClaudeResponse{
		Type:  "content_block_stop",
		Index: kitutil.GetPointer[int](index),
	}
}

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
	state.HasToolUse = true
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

// An ID or a previously bound index wins over position. When a provider
// starts without indexes, only a full, aligned batch can establish them
// by position. A subset must identify the calls it continues.
func matchClaudeTool(state *convmeta.ClaudeConvertInfo, id, name string, index *int, position, batchSize int) (*convmeta.ClaudeStreamToolCall, error) {
	tool := state.ToolCallByID[id]
	if index != nil {
		indexed := state.ToolCallByIndex[*index]
		if *index < 0 || (tool != nil && indexed != nil && tool != indexed) {
			return nil, fmt.Errorf("conflicting tool call index and id")
		}
		if indexed != nil {
			if id != "" && indexed.ID != "" && id != indexed.ID {
				// Some Chat servers index the tool definition, not the call.
				// Rebind only after a complete call, with an unambiguous new ID
				// and name. Later index-only deltas then belong to the new call.
				if indexed.Started && name != "" && indexed.ArgumentsClosed && sharedopenai.IsToolArgumentObject(indexed.Arguments.String()) {
					return nil, nil
				}
				return nil, fmt.Errorf("tool call changed id")
			}
			return indexed, nil
		}
		if tool != nil && tool.UpstreamIndex != nil {
			return nil, fmt.Errorf("tool call changed index")
		}
	}
	if tool != nil || position >= len(state.ToolCalls) {
		return tool, nil
	}
	candidate := state.ToolCalls[position]
	if id != "" && candidate.ID != "" {
		return nil, nil
	}
	if index != nil {
		if candidate.UpstreamIndex != nil {
			return nil, nil
		}
		if batchSize != len(state.ToolCalls) || (batchSize > 1 && *index != position) {
			return nil, fmt.Errorf("ambiguous late tool call index")
		}
	} else if batchSize < len(state.ToolCalls) {
		return nil, fmt.Errorf("ambiguous tool call without an index")
	}
	return candidate, nil
}

// A mixed frame can finish old calls and introduce new ones. Apply the
// continuations before closing the active blocks, then start new calls
// after the frame's text so later argument fragments still have a target.
func streamClaudeToolCalls(state *convmeta.ClaudeConvertInfo, calls []dto.ToolCallResponse, beforeContent bool) ([]*dto.ClaudeResponse, []dto.ToolCallResponse) {
	if state.LastMessagesType != convmeta.LastMessageTypeTools {
		state.LastMessagesType = convmeta.LastMessageTypeTools
		state.ToolCallBaseIndex = state.Index
		state.ToolCallByIndex = make(map[int]*convmeta.ClaudeStreamToolCall)
		state.ToolCallByID = make(map[string]*convmeta.ClaudeStreamToolCall)
	}
	var responses []*dto.ClaudeResponse
	var pending []dto.ToolCallResponse
	seen := make(map[*convmeta.ClaudeStreamToolCall]bool, len(calls))
	for position, call := range calls {
		id := strings.TrimSpace(call.ID)
		name := strings.TrimSpace(call.Function.Name)
		tool, err := matchClaudeTool(state, id, name, call.Index, position, len(calls))
		if err != nil {
			return abortClaudeConversion(state, err.Error()), nil
		}
		if tool == nil {
			if beforeContent {
				pending = append(pending, call)
				continue
			}
			tool = &convmeta.ClaudeStreamToolCall{}
			state.ToolCalls = append(state.ToolCalls, tool)
		}
		if seen[tool] {
			return abortClaudeConversion(state, "ambiguous parallel tool calls"), nil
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
		if name != "" {
			if tool.Name != "" && tool.Name != name {
				return abortClaudeConversion(state, "tool call changed name"), nil
			}
			tool.Name = name
		}

		args := call.Function.Arguments
		// A complete replay is unambiguous. Never reparse the accumulated
		// prefix for each fragment that happens to look like an object.
		if tool.ArgumentsClosed && sharedopenai.IsToolArgumentObject(args) {
			if args != tool.Arguments.String() {
				return abortClaudeConversion(state, "conflicting tool argument snapshots"), nil
			}
			args = ""
		}
		if len(args) > sharedopenai.MaxToolCallBufferBytes-state.ToolBufferBytes {
			return abortClaudeConversion(state, "tool call arguments exceed the buffer limit"), nil
		}
		state.ToolBufferBytes += len(args)
		tool.AppendArgumentDelta(args)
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
	return responses, pending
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
				if args := tool.Arguments.String(); args != "" && !sharedopenai.IsToolArgumentObject(args) {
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
	responses := closeClaudeBlocks(state)
	if state.Done {
		return responses
	}
	stopReason := stopReasonOpenAI2Claude(state.FinishReason)
	if stopReason == "" {
		stopReason = "end_turn"
		if state.HasToolUse {
			stopReason = "tool_use"
		}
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
	// Preserve metadata from a role-only preamble without opening a message
	// that would be left dangling if no content or finish ever followed.
	if !state.MessageStarted {
		state.MessageID = cmp.Or(state.MessageID, openAIResponse.Id)
		state.MessageModel = cmp.Or(state.MessageModel, openAIResponse.Model)
	}
	// Usage snapshots can arrive before, between or after content chunks.
	// Only an explicit finish can make a snapshot terminal. A clean transport
	// terminator without a finish is handled by the stream finalizer.
	if openAIResponse.IsFinished() {
		state.FinishReason = *openAIResponse.Choices[0].FinishReason
	}
	var terminalUsage *dto.ClaudeUsage
	if openAIResponse.Usage != nil {
		if state.FinishReason != "" {
			terminalUsage = clientVisibleClaudeStreamUsage(state, openAIResponse.Usage)
		} else {
			state.Usage = dto.MergeUsageNonZero(state.Usage, openAIResponse.Usage)
		}
	}
	if len(openAIResponse.Choices) == 0 {
		if !state.MessageStarted || terminalUsage == nil {
			return nil
		}
		return finishClaudeMessage(state, terminalUsage)
	}

	delta := openAIResponse.Choices[0].Delta
	calls := delta.ToolCalls
	reasoning := delta.GetReasoningContent()
	text := delta.GetContentString()
	if (state.LastMessagesType == convmeta.LastMessageTypeTools || len(calls) > 0) && strings.TrimSpace(text) == "" {
		text = ""
	}
	citations := chatAnnotationsToClaude(delta.Annotations, "")
	hasContent := reasoning != "" || text != "" || len(citations) != 0

	var claudeResponses []*dto.ClaudeResponse
	if !state.MessageStarted {
		if !hasContent && len(calls) == 0 && state.FinishReason == "" {
			return nil
		}
		state.MessageStarted = true
		state.LastMessagesType = convmeta.LastMessageTypeNone
		startUsage := &dto.ClaudeUsage{
			InputTokens:  info.GetEstimatePromptTokens(),
			OutputTokens: 0,
		}
		if dto.HasOpenAIUsageTokens(state.Usage) {
			startUsage = buildClaudeUsageFromOpenAIUsage(state.Usage)
		}
		msg := &dto.ClaudeMediaMessage{
			Id:    state.MessageID,
			Model: state.MessageModel,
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

	if hasContent && state.LastMessagesType == convmeta.LastMessageTypeTools && len(calls) > 0 {
		continuations, pending := streamClaudeToolCalls(state, calls, true)
		claudeResponses = append(claudeResponses, continuations...)
		if state.Done {
			return claudeResponses
		}
		calls = pending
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
		if state.LastMessagesType != convmeta.LastMessageTypeTools {
			claudeResponses = append(claudeResponses, closeClaudeBlocks(state)...)
		}
		tools, _ := streamClaudeToolCalls(state, calls, false)
		claudeResponses = append(claudeResponses, tools...)
	}

	if terminalUsage != nil && !state.Done {
		claudeResponses = append(claudeResponses, finishClaudeMessage(state, terminalUsage)...)
	}
	return claudeResponses
}

func FinalizeStreamResponseOpenAI2Claude(info convmeta.Meta) []*dto.ClaudeResponse {
	if info == nil {
		return nil
	}
	state := info.EnsureClaudeConvertInfo()
	if state.Done || !state.MessageStarted {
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
