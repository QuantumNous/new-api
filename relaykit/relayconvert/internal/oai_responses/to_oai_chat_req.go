package oairesponses

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/internal/convdiag"
	relaymedia "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/media"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/internal/oaicache"
	sharedopenai "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/openai"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
	"github.com/QuantumNous/new-api/relaykit/types"
)

const (
	responsesInputTypeFunctionCall       = "function_call"
	responsesInputTypeFunctionCallOutput = "function_call_output"
	responsesInputTypeCustomToolCall     = "custom_tool_call"
	responsesInputTypeCustomToolOutput   = "custom_tool_call_output"
)

const (
	ResponsesInputTypeFunctionCall       = responsesInputTypeFunctionCall
	ResponsesInputTypeFunctionCallOutput = responsesInputTypeFunctionCallOutput
	ResponsesInputTypeCustomToolCall     = responsesInputTypeCustomToolCall
	ResponsesInputTypeCustomToolOutput   = responsesInputTypeCustomToolOutput
)

func ResponsesRequestToChatCompletionsRequest(ctx context.Context, info convmeta.Meta, req *dto.OpenAIResponsesRequest) (*dto.GeneralOpenAIRequest, error) {
	if req == nil {
		return nil, errors.New("request is nil")
	}
	if req.Model == "" {
		return nil, errors.New("model is required")
	}
	promptCacheOptions, err := statelessRequestOptions(ctx, info, types.RelayFormatOpenAI, req)
	if err != nil {
		return nil, err
	}

	messages, err := responsesRequestMessagesToChat(ctx, req)
	if err != nil {
		return nil, err
	}

	tools, err := responsesRequestToolsToChat(req.Tools)
	if err != nil {
		return nil, err
	}

	toolChoice, err := responsesRequestToolChoiceToChat(req.ToolChoice)
	if err != nil {
		return nil, err
	}

	responseFormat, err := responsesRequestTextToChatResponseFormat(req.Text)
	if err != nil {
		return nil, err
	}

	out := &dto.GeneralOpenAIRequest{
		Model:                req.Model,
		Messages:             messages,
		Stream:               req.Stream,
		StreamOptions:        req.StreamOptions,
		MaxCompletionTokens:  req.MaxOutputTokens,
		Temperature:          req.Temperature,
		TopP:                 req.TopP,
		TopLogProbs:          req.TopLogProbs,
		ResponseFormat:       responseFormat,
		Tools:                tools,
		ToolChoice:           toolChoice,
		User:                 req.User,
		Store:                req.Store,
		Metadata:             req.Metadata,
		SafetyIdentifier:     req.SafetyIdentifier,
		PromptCacheOptions:   promptCacheOptions,
		PromptCacheRetention: req.PromptCacheRetention,
		EnableThinking:       req.EnableThinking,
		ThinkingBudget:       req.ThinkingBudget,
	}

	out.FrequencyPenalty, err = responsesRawFloat(req.FrequencyPenalty)
	if err != nil {
		return nil, fmt.Errorf("invalid frequency_penalty: %w", err)
	}
	out.PresencePenalty, err = responsesRawFloat(req.PresencePenalty)
	if err != nil {
		return nil, fmt.Errorf("invalid presence_penalty: %w", err)
	}

	reasoningIntent, diagnostics, err := reasoning.FromOpenAIResponses(req)
	if err != nil {
		return nil, reasoning.AsClientError(err)
	}
	convdiag.Add(ctx, diagnostics...)
	if err := reasoning.ApplyToOpenAIChat(out, reasoningIntent); err != nil {
		return nil, reasoning.AsClientError(err)
	}
	if req.ServiceTier != "" {
		out.ServiceTier, _ = kitutil.Marshal(req.ServiceTier)
	}
	if len(req.ParallelToolCalls) > 0 && kitutil.GetJsonType(req.ParallelToolCalls) == "boolean" {
		var parallelToolCalls bool
		if err := kitutil.Unmarshal(req.ParallelToolCalls, &parallelToolCalls); err == nil {
			out.ParallelTooCalls = &parallelToolCalls
		}
	}
	if len(req.PromptCacheKey) > 0 && kitutil.GetJsonType(req.PromptCacheKey) == "string" {
		var promptCacheKey string
		if err := kitutil.Unmarshal(req.PromptCacheKey, &promptCacheKey); err == nil {
			out.PromptCacheKey = promptCacheKey
		}
	}

	return out, nil
}

// All conversions away from Responses require a stateless request and must
// reject prewarming, even when the target has no cache options of its own.
func statelessRequestOptions(ctx context.Context, info convmeta.Meta, target types.RelayFormat, req *dto.OpenAIResponsesRequest) (json.RawMessage, error) {
	unsupported := make([]string, 0, 4)
	if rawJSONPresent(req.Conversation) {
		unsupported = append(unsupported, "conversation")
	}
	if strings.TrimSpace(req.PreviousResponseID) != "" {
		unsupported = append(unsupported, "previous_response_id")
	}
	if rawJSONPresent(req.Prompt) {
		unsupported = append(unsupported, "prompt")
	}
	if rawJSONPresent(req.ContextManagement) {
		unsupported = append(unsupported, "context_management")
	}
	if len(unsupported) > 0 {
		return nil, fmt.Errorf("responses to chat conversion does not support stateful fields: %s", strings.Join(unsupported, ", "))
	}
	return oaicache.ConvertOptions(ctx, info, target, req.PromptCacheOptions)
}

func responsesRequestMessagesToChat(ctx context.Context, req *dto.OpenAIResponsesRequest) ([]dto.Message, error) {
	messages := make([]dto.Message, 0)
	if rawJSONPresent(req.Instructions) {
		// Check structured instructions before they become a Chat system string.
		if kitutil.GetJsonType(req.Instructions) == "array" {
			var items []any
			if err := kitutil.Unmarshal(req.Instructions, &items); err != nil {
				return nil, fmt.Errorf("invalid instructions array: %w", err)
			}
			for index, value := range items {
				item, _ := value.(map[string]any)
				if err := validateResponsesItemBreakpoints(item, "instructions", index); err != nil {
					return nil, err
				}
			}
		}
		instructions, err := responsesJSONString(req.Instructions)
		if err != nil {
			return nil, fmt.Errorf("invalid instructions: %w", err)
		}
		if strings.TrimSpace(instructions) != "" {
			messages = append(messages, dto.Message{Role: "system", Content: instructions})
		}
	}

	if !rawJSONPresent(req.Input) {
		return messages, nil
	}

	switch kitutil.GetJsonType(req.Input) {
	case "string":
		input, err := responsesJSONString(req.Input)
		if err != nil {
			return nil, fmt.Errorf("invalid input string: %w", err)
		}
		messages = append(messages, dto.Message{Role: "user", Content: input})
		return messages, nil
	case "array":
		var items []map[string]any
		if err := kitutil.Unmarshal(req.Input, &items); err != nil {
			return nil, fmt.Errorf("invalid input array: %w", err)
		}
		// Chat Completions requires the tool messages answering one assistant tool_calls
		// batch to stay contiguous, so media hoisted out of tool output items is
		// held back and emitted as a single user message once the batch ends.
		var history responsesChatHistory
		var pendingReasoning, assistantReasoning strings.Builder
		for index, item := range items {
			if err := validateResponsesItemBreakpoints(item, "input", index); err != nil {
				return nil, err
			}
			itemType := strings.TrimSpace(kitutil.Interface2String(item["type"]))
			if itemType == responsesOutputTypeReasoning {
				appendSeparatedText(&pendingReasoning, responsesReasoningItemText(item))
				continue
			}
			if len(history.pendingMedia) > 0 && itemType != responsesInputTypeFunctionCallOutput && itemType != responsesInputTypeCustomToolOutput {
				messages = append(messages, dto.Message{Role: "user", Content: history.pendingMedia})
				history.pendingMedia = nil
				history.pendingMarkedMedia = false
			}
			nextMessages, media, err := history.appendItem(ctx, index, item, messages)
			if err != nil {
				return nil, err
			}
			messages = nextMessages
			history.pendingMedia = append(history.pendingMedia, media...)
			// A tool call can follow assistant text from the same turn. Never
			// carry pending reasoning past a user message or tool output.
			if itemType == responsesInputTypeFunctionCall || itemType == responsesInputTypeCustomToolCall {
				assistant := &messages[len(messages)-1]
				inline, _ := item["reasoning_content"].(string)
				alias, _ := item["reasoning"].(string)
				// Parallel calls share one assistant message. Keep new segments
				// from the same turn without repeating an inline snapshot.
				if assistant.ReasoningContent == nil {
					assistantReasoning.Reset()
				}
				if text := cmp.Or(inline, alias, pendingReasoning.String()); text != "" && text != assistantReasoning.String() {
					appendSeparatedText(&assistantReasoning, text)
					assistant.ReasoningContent = kitutil.GetPointer(assistantReasoning.String())
				}
				pendingReasoning.Reset()
			} else if item["role"] != "assistant" {
				pendingReasoning.Reset()
			}
		}
		if len(history.pendingMedia) > 0 {
			messages = append(messages, dto.Message{Role: "user", Content: history.pendingMedia})
		}
		return messages, nil
	default:
		return nil, fmt.Errorf("unsupported responses input type %q", kitutil.GetJsonType(req.Input))
	}
}

// CachePartField selects the array carrying protocol content for this Responses item.
func CachePartField(kind string) string {
	switch strings.TrimSpace(kind) {
	case "", "message":
		return "content"
	case responsesInputTypeFunctionCallOutput, responsesInputTypeCustomToolOutput:
		return "output"
	}
	return ""
}

// IsToolOutputPart distinguishes protocol parts from application JSON
// in tool output arrays, where a same-named field is user data.
func IsToolOutputPart(kind string) bool {
	switch strings.TrimSpace(kind) {
	case "input_text", "output_text", "text", "input_image", "input_file", "input_audio", "input_video", "refusal":
		return true
	}
	return false
}

func validateResponsesItemBreakpoints(item map[string]any, field string, index int) error {
	key := CachePartField(kitutil.Interface2String(item["type"]))
	if key == "" {
		return nil
	}
	parts, _ := item[key].([]any)
	for i, raw := range parts {
		part, _ := raw.(map[string]any)
		mark := part["prompt_cache_breakpoint"]
		if mark == nil {
			continue
		}
		partType, _ := part["type"].(string)
		// Tool output may also be plain application JSON. Only interpret the
		// field as a breakpoint on recognized protocol parts, including refusal.
		if key == "output" && !IsToolOutputPart(partType) {
			continue
		}
		path := fmt.Sprintf("%s[%d].%s[%d]", field, index, key, i)
		text := partType == "input_text" || partType == "text"
		media := key == "content" && (partType == "input_image" || partType == "input_file")
		if field == "instructions" || (!text && !media) {
			return oaicache.InvalidBreakpoint(path+".prompt_cache_breakpoint", "Chat cannot preserve a breakpoint on this part")
		}
		if err := oaicache.ValidateBreakpoint(mark, path); err != nil {
			return err
		}
	}
	return nil
}

// Match reasoningOutputText: prefer visible content to its summary, and
// never treat encrypted_content as replayable text.
func responsesReasoningItemText(item map[string]any) string {
	var text strings.Builder
	for _, field := range []string{"content", "summary"} {
		parts, _ := item[field].([]any)
		for _, raw := range parts {
			part, _ := raw.(map[string]any)
			value, _ := part["text"].(string)
			appendSeparatedText(&text, value)
		}
		if text.Len() > 0 {
			break
		}
	}
	return text.String()
}

// A breakpoint must still describe the same prefix after earlier items
// have been converted. Chat can defer tool media or omit unsupported files.
type responsesChatHistory struct {
	pendingMedia       []any
	pendingMarkedMedia bool
	prefixChanged      bool
}

// appendItem appends the Chat messages for one Responses input item.
// The second result carries media content parts hoisted out of a tool output item,
// already in Chat shape; the caller decides where that user message lands.
func (history *responsesChatHistory) appendItem(ctx context.Context, index int, item map[string]any, messages []dto.Message) ([]dto.Message, []any, error) {
	itemType := strings.TrimSpace(kitutil.Interface2String(item["type"]))
	switch itemType {
	case responsesInputTypeFunctionCall:
		toolCall, err := responsesFunctionCallItemToChatToolCall(item)
		if err != nil {
			return nil, nil, err
		}
		return appendToolCallToLastAssistant(messages, toolCall), nil, nil
	case responsesInputTypeCustomToolCall:
		toolCall, err := responsesCustomToolCallItemToChatToolCall(item)
		if err != nil {
			return nil, nil, err
		}
		return appendToolCallToLastAssistant(messages, toolCall), nil, nil
	case responsesInputTypeFunctionCallOutput, responsesInputTypeCustomToolOutput:
		callID := strings.TrimSpace(kitutil.Interface2String(item["call_id"]))
		// Another tool splits a marked result from its trailing media.
		// An unmarked batch still finishes before the next user turn.
		if history.pendingMarkedMedia {
			history.prefixChanged = true
		}
		content, media, err := history.convertToolOutput(ctx, index, item["output"])
		if err != nil {
			return nil, nil, err
		}
		return append(messages, dto.Message{Role: "tool", ToolCallId: callID, Content: content}), media, nil
	}

	role := strings.TrimSpace(kitutil.Interface2String(item["role"]))
	// Bookkeeping items such as item_reference are not empty user turns.
	if role == "" && item["content"] == nil {
		return messages, nil, nil
	}
	if role == "" {
		role = "user"
	}
	content, err := history.convertContent(ctx, index, item["content"])
	if err != nil {
		return nil, nil, err
	}
	return append(messages, dto.Message{Role: role, Content: content}), nil, nil
}

func (history *responsesChatHistory) convertContent(ctx context.Context, index int, content any) (any, error) {
	if content == nil {
		return "", nil
	}

	switch value := content.(type) {
	case string:
		return value, nil
	case []any:
		return history.convertParts(ctx, index, value, nil)
	case []map[string]any:
		parts := make([]any, 0, len(value))
		for _, part := range value {
			parts = append(parts, part)
		}
		return history.convertParts(ctx, index, parts, nil)
	default:
		return content, nil
	}
}

func unsupportedMarkedToolMedia(index, position int, message string) error {
	return &types.ConversionLossError{Diagnostics: []types.ConversionDiagnostic{{
		Code:     "unsupported_media_type",
		Path:     fmt.Sprintf("input[%d].output[%d]", index, position),
		Message:  message,
		Severity: types.ConversionDiagnosticError,
	}}}
}

// For media split from a marked tool result, keep the original output
// positions so a failed conversion can identify the offending part.
func (history *responsesChatHistory) convertParts(ctx context.Context, index int, parts []any, markedToolPositions []int) (any, error) {
	chatParts := make([]any, 0, len(parts))
	var textOnly strings.Builder
	onlyText := true
	droppedFile := false

	for i, rawPart := range parts {
		part, ok := rawPart.(map[string]any)
		if !ok {
			onlyText = false
			chatParts = append(chatParts, rawPart)
			continue
		}

		partType := strings.TrimSpace(kitutil.Interface2String(part["type"]))
		switch partType {
		case "input_text", "output_text", "text":
			text := kitutil.Interface2String(part["text"])
			textOnly.WriteString(text)
			chatParts = append(chatParts, map[string]any{
				"type": dto.ContentTypeText,
				"text": text,
			})
		case "input_image":
			imageURL := responsesImagePartToChatImageURL(part)
			if markedToolPositions != nil {
				// Responses also accepts a file_id alone. Chat image parts need a URL.
				image, _ := imageURL.(map[string]any)
				url, _ := image["url"].(string)
				if strings.TrimSpace(url) == "" {
					return nil, unsupportedMarkedToolMedia(index, markedToolPositions[i], "Chat requires a URL or data URL for this image")
				}
			}
			onlyText = false
			chatParts = append(chatParts, map[string]any{
				"type":      dto.ContentTypeImageURL,
				"image_url": imageURL,
			})
		case "input_file":
			onlyText = false
			chatPart, reason := responsesFilePartToChat(ctx, part)
			if reason != "" {
				if markedToolPositions != nil {
					return nil, unsupportedMarkedToolMedia(index, markedToolPositions[i], "Chat cannot represent this file in a marked tool result")
				}
				if part["prompt_cache_breakpoint"] != nil {
					return nil, oaicache.InvalidBreakpoint(fmt.Sprintf("input[%d].content[%d].prompt_cache_breakpoint", index, i), "Chat cannot preserve a breakpoint on an omitted file")
				}
				convdiag.Add(ctx, types.ConversionDiagnostic{
					Code:     "unsupported_media_type",
					Path:     "input.content",
					Message:  reason + "; the file was omitted",
					Severity: types.ConversionDiagnosticError,
				})
				droppedFile = true
				history.prefixChanged = true
				continue
			}
			chatParts = append(chatParts, chatPart)
		case "input_audio":
			inputAudio := responsesPartPayload(part, "input_audio")
			if markedToolPositions != nil {
				audio, _ := inputAudio.(map[string]any)
				data, _ := audio["data"].(string)
				format, _ := audio["format"].(string)
				if strings.TrimSpace(data) == "" || (format != "wav" && format != "mp3") {
					return nil, unsupportedMarkedToolMedia(index, markedToolPositions[i], "Chat requires inline WAV or MP3 data for this audio")
				}
			}
			onlyText = false
			chatParts = append(chatParts, map[string]any{
				"type":        dto.ContentTypeInputAudio,
				"input_audio": inputAudio,
			})
		case "input_video":
			onlyText = false
			videoURL := responsesVideoPartToChatVideoURL(part)
			videoObject, _ := videoURL.(map[string]any)
			if url, _ := videoObject["url"].(string); url != "" {
				// ParseContent recognizes object video URLs only on typed media parts.
				chatParts = append(chatParts, dto.MediaContent{Type: dto.ContentTypeVideoUrl, VideoUrl: videoObject})
				break
			}
			chatParts = append(chatParts, map[string]any{
				"type":      dto.ContentTypeVideoUrl,
				"video_url": videoURL,
			})
		default:
			onlyText = false
			chatParts = append(chatParts, part)
			continue
		}
		if mark := part["prompt_cache_breakpoint"]; mark != nil {
			if history.prefixChanged {
				return nil, oaicache.InvalidBreakpoint(fmt.Sprintf("input[%d].content[%d].prompt_cache_breakpoint", index, i), "Earlier media was omitted or reordered")
			}
			onlyText = false
			last := len(chatParts) - 1
			switch block := chatParts[last].(type) {
			case map[string]any:
				block["prompt_cache_breakpoint"] = mark
			case dto.MediaContent:
				raw, err := kitutil.Marshal(mark)
				if err != nil {
					return nil, err
				}
				block.PromptCacheBreakpoint = raw
				chatParts[last] = block
			}
		}
	}

	if onlyText {
		return textOnly.String(), nil
	}
	if len(chatParts) == 0 && droppedFile {
		// Chat rejects an empty content array; name what was omitted instead.
		return "[file]", nil
	}
	return chatParts, nil
}

func responsesFunctionCallItemToChatToolCall(item map[string]any) (dto.ToolCallRequest, error) {
	name := responsesCallName(item)
	if name == "" {
		return dto.ToolCallRequest{}, errors.New("function_call item is missing name")
	}
	return dto.ToolCallRequest{
		ID:   responsesCallID(item),
		Type: "function",
		Function: dto.FunctionRequest{
			Name:      name,
			Arguments: responsesArgumentsString(item["arguments"]),
		},
	}, nil
}

// responsesCustomToolCallItemToChatToolCall encodes a custom tool call the same
// way its definition reaches Chat Completions: a function call whose arguments
// carry the raw input under the single "input" key.
func responsesCustomToolCallItemToChatToolCall(item map[string]any) (dto.ToolCallRequest, error) {
	name := responsesCallName(item)
	if name == "" {
		return dto.ToolCallRequest{}, errors.New("custom_tool_call item is missing name")
	}
	arguments, err := kitutil.Marshal(map[string]string{
		convmeta.CustomToolInputArgument: responsesArgumentsString(item["input"]),
	})
	if err != nil {
		return dto.ToolCallRequest{}, err
	}
	return dto.ToolCallRequest{
		ID:   responsesCallID(item),
		Type: "function",
		Function: dto.FunctionRequest{
			Name:      name,
			Arguments: string(arguments),
		},
	}, nil
}

func appendToolCallToLastAssistant(messages []dto.Message, toolCall dto.ToolCallRequest) []dto.Message {
	if len(messages) == 0 || messages[len(messages)-1].Role != "assistant" {
		messages = append(messages, dto.Message{Role: "assistant"})
	}

	idx := len(messages) - 1
	toolCalls := messages[idx].ParseToolCalls()
	toolCalls = append(toolCalls, toolCall)
	toolCallsRaw, _ := kitutil.Marshal(toolCalls)
	messages[idx].ToolCalls = toolCallsRaw
	return messages
}

func responsesRequestToolsToChat(raw json.RawMessage) ([]dto.ToolCallRequest, error) {
	if !rawJSONPresent(raw) {
		return nil, nil
	}

	var tools []json.RawMessage
	if err := kitutil.Unmarshal(raw, &tools); err != nil {
		return nil, fmt.Errorf("invalid tools: %w", err)
	}

	out := make([]dto.ToolCallRequest, 0, len(tools))
	for _, rawTool := range tools {
		var tool map[string]any
		if err := kitutil.Unmarshal(rawTool, &tool); err != nil {
			return nil, fmt.Errorf("invalid tools: %w", err)
		}
		toolType := strings.TrimSpace(kitutil.Interface2String(tool["type"]))
		if toolType == "function" {
			out = append(out, dto.ToolCallRequest{
				Type: "function",
				Function: dto.FunctionRequest{
					Name:        strings.TrimSpace(kitutil.Interface2String(tool["name"])),
					Description: kitutil.Interface2String(tool["description"]),
					Parameters:  kitutil.ObjectMember(rawTool, "parameters"),
				},
			})
			continue
		}

		out = append(out, dto.ToolCallRequest{
			Type:   toolType,
			Custom: rawTool,
		})
	}
	return out, nil
}

func responsesRequestToolChoiceToChat(raw json.RawMessage) (any, error) {
	if !rawJSONPresent(raw) {
		return nil, nil
	}
	if kitutil.GetJsonType(raw) == "string" {
		var choice string
		if err := kitutil.Unmarshal(raw, &choice); err != nil {
			return nil, fmt.Errorf("invalid tool_choice: %w", err)
		}
		return choice, nil
	}

	var choice map[string]any
	if err := kitutil.Unmarshal(raw, &choice); err != nil {
		return nil, fmt.Errorf("invalid tool_choice: %w", err)
	}
	if kitutil.Interface2String(choice["type"]) == "function" {
		name := strings.TrimSpace(kitutil.Interface2String(choice["name"]))
		if name != "" {
			return map[string]any{
				"type": "function",
				"function": map[string]any{
					"name": name,
				},
			}, nil
		}
	}
	return choice, nil
}

func RequestToolChoiceToChat(raw json.RawMessage) (any, error) {
	return responsesRequestToolChoiceToChat(raw)
}

func responsesRequestTextToChatResponseFormat(raw json.RawMessage) (*dto.ResponseFormat, error) {
	if !rawJSONPresent(raw) {
		return nil, nil
	}

	var textConfig map[string]json.RawMessage
	if err := kitutil.Unmarshal(raw, &textConfig); err != nil {
		return nil, fmt.Errorf("invalid text config: %w", err)
	}
	var format map[string]json.RawMessage
	if kitutil.Unmarshal(textConfig["format"], &format) != nil || format == nil {
		return nil, nil
	}
	var formatType string
	if kitutil.Unmarshal(format["type"], &formatType) != nil || strings.TrimSpace(formatType) == "" {
		return nil, nil
	}

	out := &dto.ResponseFormat{Type: strings.TrimSpace(formatType)}
	if out.Type == "json_schema" {
		schema, err := kitutil.Marshal(sharedopenai.JSONSchemaFields(format))
		if err != nil {
			return nil, fmt.Errorf("invalid JSON schema format: %w", err)
		}
		out.JsonSchema = schema
	}
	return out, nil
}

func RequestTextToChatResponseFormat(raw json.RawMessage) (*dto.ResponseFormat, error) {
	return responsesRequestTextToChatResponseFormat(raw)
}

func responsesImagePartToChatImageURL(part map[string]any) any {
	if imageURL, ok := part["image_url"]; ok {
		// Chat Completions takes the URL inside an object. detail is left out:
		// Chat upstreams that validate it with older OpenAI SDKs reject newer
		// values such as "original".
		if url, ok := imageURL.(string); ok {
			return map[string]any{"url": url}
		}
		return imageURL
	}
	imageURL := map[string]any{}
	for _, key := range []string{"url", "file_id", "detail"} {
		if value, ok := part[key]; ok {
			imageURL[key] = value
		}
	}
	if len(imageURL) == 0 {
		return part
	}
	return imageURL
}

// responsesFilePartToChat maps a Responses input_file onto Chat Completions,
// whose file part takes only PDF data or an uploaded file_id and no file URL.
// Files given by data or URL are loaded through the media resolver: PDF
// becomes a Chat file part with inline data and text files become a text
// part. A non-empty reason means Chat cannot carry the file.
func responsesFilePartToChat(ctx context.Context, part map[string]any) (map[string]any, string) {
	fields := part
	if nested, ok := part["file"].(map[string]any); ok {
		fields = nested
	}
	filename := strings.TrimSpace(kitutil.Interface2String(fields["filename"]))
	source := ContentPartToFileSource(part)
	if source == nil {
		fileID := strings.TrimSpace(kitutil.Interface2String(fields["file_id"]))
		if fileID == "" {
			return nil, "input_file carries no file_data, file_url, or file_id"
		}
		file := map[string]any{"file_id": fileID}
		if filename != "" {
			file["filename"] = filename
		}
		return map[string]any{"type": dto.ContentTypeFile, "file": file}, ""
	}
	base64Data, mimeType, err := relaymedia.ResolveBase64Data(ctx, source, "formatting Responses input file for Chat")
	if err != nil {
		return nil, fmt.Sprintf("input_file could not be loaded: %s", err.Error())
	}
	mediaType, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(mimeType)), ";")
	mediaType = strings.TrimSpace(mediaType)
	switch {
	case mediaType == "application/pdf":
		if filename == "" {
			filename = "document.pdf"
		}
		return map[string]any{"type": dto.ContentTypeFile, "file": map[string]any{
			"filename":  filename,
			"file_data": "data:application/pdf;base64," + base64Data,
		}}, ""
	case relaymedia.IsTextMimeType(mediaType):
		text, ok := relaymedia.DecodeText(base64Data)
		if !ok {
			return nil, fmt.Sprintf("input_file of MIME type %q could not be decoded as UTF-8 text", mimeType)
		}
		return map[string]any{"type": dto.ContentTypeText, "text": text}, ""
	}
	return nil, fmt.Sprintf("OpenAI Chat Completions file parts accept only PDF, not %q", mimeType)
}

func responsesVideoPartToChatVideoURL(part map[string]any) any {
	if videoURL, ok := part["video_url"]; ok {
		return videoURL
	}
	if url := kitutil.Interface2String(part["url"]); url != "" {
		return url
	}
	return responsesPartPayload(part, "video_url")
}

func responsesPartPayload(part map[string]any, key string) any {
	if value, ok := part[key]; ok {
		return value
	}
	payload := make(map[string]any, len(part))
	for k, value := range part {
		if k == "type" {
			continue
		}
		payload[k] = value
	}
	return payload
}

func responsesCallID(item map[string]any) string {
	callID := strings.TrimSpace(kitutil.Interface2String(item["call_id"]))
	if callID != "" {
		return callID
	}
	return strings.TrimSpace(kitutil.Interface2String(item["id"]))
}

func CallID(item map[string]any) string {
	return responsesCallID(item)
}

// responsesCallName is the upstream function name of a function_call or
// custom_tool_call item: a call made in a tool namespace uses the name its
// flattened definition was sent with.
func responsesCallName(item map[string]any) string {
	name := strings.TrimSpace(kitutil.Interface2String(item["name"]))
	if name == "" {
		return ""
	}
	return convmeta.NamespacedToolName(strings.TrimSpace(kitutil.Interface2String(item["namespace"])), name)
}

func responsesArgumentsString(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	default:
		raw, err := kitutil.Marshal(v)
		if err != nil {
			return kitutil.Interface2String(v)
		}
		return string(raw)
	}
}

// convertToolOutput maps a function_call_output payload onto Chat Completions, where a
// tool message may only carry text. A Responses content-part array keeps its text on the tool
// message and returns the media parts in Chat shape for the caller to hoist into a user message;
// stringifying them instead would hand base64 image data to the upstream text tokenizer. Any
// other payload shape (string, object, plain JSON array) keeps the historical stringified form.
func (history *responsesChatHistory) convertToolOutput(ctx context.Context, index int, value any) (any, []any, error) {
	rawParts, ok := value.([]any)
	if !ok || len(rawParts) == 0 {
		return sharedopenai.ToolOutputText(value), nil, nil
	}

	marked := oaicache.BreakpointIndex(rawParts, "input_text", "text")
	var texts, labels []string
	var markedText, mediaParts []any
	var mediaPositions []int
	var reordered bool
	for i, rawPart := range rawParts {
		part, _ := rawPart.(map[string]any)
		partType := strings.TrimSpace(kitutil.Interface2String(part["type"]))
		switch partType {
		case "input_text", "output_text", "text":
			// Hoisting media after a marker leaves its prefix intact. A marker
			// after that media would move ahead of it, changing the prefix.
			if marked >= 0 {
				reordered = len(mediaParts) > 0
				if part["prompt_cache_breakpoint"] != nil && (history.prefixChanged || len(history.pendingMedia) > 0 || reordered) {
					return nil, nil, oaicache.InvalidBreakpoint(fmt.Sprintf("input[%d].output[%d].prompt_cache_breakpoint", index, i), "Earlier media was omitted or reordered")
				}
				markedText = append(markedText, part)
			} else if text := kitutil.Interface2String(part["text"]); text != "" {
				texts = append(texts, text)
			}
		case "input_image", "input_file", "input_audio", "input_video":
			mediaParts = append(mediaParts, part)
			if marked >= 0 {
				mediaPositions = append(mediaPositions, i)
				continue
			}
			label := "[" + strings.TrimPrefix(partType, "input_") + "]"
			if !slices.Contains(labels, label) {
				labels = append(labels, label)
			}
		default:
			if marked >= 0 {
				return nil, nil, oaicache.InvalidBreakpoint(fmt.Sprintf("input[%d].output[%d].prompt_cache_breakpoint", index, marked), "Chat cannot stringify tool output with a cache breakpoint")
			}
			return sharedopenai.ToolOutputText(value), nil, nil
		}
	}

	var content any
	if marked >= 0 {
		var err error
		content, err = history.convertParts(ctx, index, markedText, nil)
		if err != nil {
			return nil, nil, err
		}
		history.prefixChanged = history.prefixChanged || reordered
		history.pendingMarkedMedia = len(mediaParts) > 0
	} else if len(texts) == 0 {
		// Upstreams reject empty tool content. Media rides on the user message.
		content = strings.Join(labels, " ")
	} else {
		content = strings.Join(texts, "\n")
	}
	if len(mediaParts) == 0 {
		return content, nil, nil
	}

	converted, err := history.convertParts(ctx, index, mediaParts, mediaPositions)
	if err != nil {
		return nil, nil, err
	}
	media, _ := converted.([]any)
	return content, media, nil
}

func responsesRawFloat(raw json.RawMessage) (*float64, error) {
	if !rawJSONPresent(raw) {
		return nil, nil
	}
	var value float64
	if err := kitutil.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	return &value, nil
}

func responsesJSONString(raw json.RawMessage) (string, error) {
	if kitutil.GetJsonType(raw) != "string" {
		return string(raw), nil
	}
	var value string
	if err := kitutil.Unmarshal(raw, &value); err != nil {
		return "", err
	}
	return value, nil
}

func rawJSONPresent(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	return kitutil.GetJsonType(raw) != "null"
}

func JSONString(raw json.RawMessage) (string, error) {
	return responsesJSONString(raw)
}

func RawJSONPresent(raw json.RawMessage) bool {
	return rawJSONPresent(raw)
}
