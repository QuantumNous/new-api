package oairesponses

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/internal/convdiag"
	relaymedia "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/media"
	sharedclaude "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/claude"
	sharedopenai "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/openai"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
	"github.com/QuantumNous/new-api/relaykit/types"
)

func convertOpenAIResponsesRequestToClaudeMessages(c context.Context, info convmeta.Meta, request any) (any, error) {
	responsesRequest, err := OpenAIResponsesRequestFromAny(request)
	if err != nil {
		return nil, err
	}
	return OpenAIResponsesRequestToClaudeMessages(c, info, responsesRequest)
}

func OpenAIResponsesRequestToClaudeMessages(c context.Context, info convmeta.Meta, req *dto.OpenAIResponsesRequest) (*dto.ClaudeRequest, error) {
	if req == nil {
		return nil, fmt.Errorf("request is nil")
	}
	if req.Model == "" {
		return nil, fmt.Errorf("model is required")
	}
	if _, err := statelessRequestOptions(c, info, types.RelayFormatClaude, req); err != nil {
		return nil, err
	}

	cache := sharedclaude.MessageCache{Enabled: convmeta.OptionsOf(info).Claude.ResponsesPromptCaching}
	claudeRequest := &dto.ClaudeRequest{
		Model:       req.Model,
		Temperature: req.Temperature,
		TopP:        req.TopP,
		Stream:      req.Stream,
	}
	if req.MaxOutputTokens != nil && *req.MaxOutputTokens > 0 {
		claudeRequest.MaxTokens = kitutil.GetPointer(*req.MaxOutputTokens)
	}
	functions, err := RequestFunctionDeclarations(req.Tools)
	if err != nil {
		return nil, err
	}
	if len(functions) > 0 {
		claudeRequest.Tools = responsesFunctionDeclarationsToClaudeTools(functions)
	}

	toolChoice, err := RequestToolChoiceToChat(req.ToolChoice)
	if err != nil {
		return nil, err
	}
	if toolChoice != nil || RawJSONPresent(req.ParallelToolCalls) {
		claudeRequest.ToolChoice = sharedclaude.MapOpenAIToolChoice(toolChoice, ParallelToolCalls(req.ParallelToolCalls))
	}
	sourceReasoning, diagnostics, err := reasoning.FromOpenAIResponses(req)
	if err != nil {
		return nil, reasoning.AsClientError(err)
	}
	convdiag.Add(c, diagnostics...)
	if err := sharedclaude.ApplyReasoning(c, claudeRequest, info, sourceReasoning, true); err != nil {
		return nil, reasoning.AsClientError(err)
	}
	if claudeRequest.MaxTokens == nil {
		if defaultMaxTokens, configured := convmeta.OptionsOf(info).Claude.DefaultMaxTokensFor(claudeRequest.Model); configured {
			value := uint(defaultMaxTokens)
			claudeRequest.MaxTokens = &value
		}
	}

	systemMessages := make([]dto.ClaudeMediaMessage, 0)
	if RawJSONPresent(req.Instructions) {
		instructions, err := JSONString(req.Instructions)
		if err != nil {
			return nil, fmt.Errorf("invalid instructions: %w", err)
		}
		if strings.TrimSpace(instructions) != "" {
			systemMessages = append(systemMessages, dto.ClaudeMediaMessage{
				Type: "text",
				Text: kitutil.GetPointer(instructions),
			})
		}
	}

	leadingInstructions := len(systemMessages)
	inputItems, err := InputItems(req.Input)
	if err != nil {
		return nil, err
	}
	for _, item := range inputItems {
		itemType := strings.TrimSpace(kitutil.Interface2String(item["type"]))
		switch itemType {
		case ResponsesInputTypeFunctionCall:
			claudeRequest.Messages = appendClaudeToolUse(claudeRequest.Messages, responsesFunctionCallItemToClaudeToolUse(item))
		case ResponsesInputTypeCustomToolCall:
			name := responsesCallName(item)
			if name == "" {
				return nil, fmt.Errorf("custom_tool_call item is missing name")
			}
			// The custom tool is declared as a function taking one string
			// argument, so its raw input is replayed in that shape.
			claudeRequest.Messages = appendClaudeToolUse(claudeRequest.Messages, dto.ClaudeMediaMessage{
				Type:  "tool_use",
				Id:    CallID(item),
				Name:  name,
				Input: map[string]any{convmeta.CustomToolInputArgument: responsesArgumentsString(item["input"])},
			})
		case ResponsesInputTypeFunctionCallOutput, ResponsesInputTypeCustomToolOutput:
			result, err := responsesToolOutputToClaude(c, CallID(item), item["output"], &cache)
			if err != nil {
				return nil, err
			}
			claudeRequest.Messages = appendClaudeToolResult(claudeRequest.Messages, result)
		default:
			sourceRole := strings.TrimSpace(kitutil.Interface2String(item["role"]))
			role := responsesClaudeRole(sourceRole)
			parts, err := responsesInputContentToClaudeMediaMessages(c, item["content"], role, &cache)
			if err != nil {
				return nil, err
			}
			if sourceRole == "" && len(parts) == 0 {
				continue
			}
			if role == "system" {
				systemMessages = append(systemMessages, parts...)
				if len(claudeRequest.Messages) == 0 {
					leadingInstructions = len(systemMessages)
				}
				continue
			}
			if len(parts) == 0 {
				parts = []dto.ClaudeMediaMessage{
					{
						Type: "text",
						Text: kitutil.GetPointer("..."),
					},
				}
			}
			claudeRequest.Messages = append(claudeRequest.Messages, dto.ClaudeMessage{
				Role:    role,
				Content: parts,
			})
		}
	}
	claudeRequest.Messages = omitTrailingAssistantText(c, claudeRequest.Messages,
		func(message dto.ClaudeMessage) bool { return message.Role == "user" },
		func(message dto.ClaudeMessage) bool {
			return message.Role == "assistant" && !slices.ContainsFunc(claudeMessageContentParts(message.Content), func(part dto.ClaudeMediaMessage) bool { return part.Type == "tool_use" })
		})

	cache.ReconcileInstructions(systemMessages[leadingInstructions:], claudeRequest.Messages)
	if err := cache.Check(c, info, types.RelayFormatOpenAIResponses, types.RelayFormatClaude); err != nil {
		return nil, err
	}
	if len(systemMessages) > 0 {
		claudeRequest.System = systemMessages
	}
	if len(claudeRequest.Messages) > 0 || len(systemMessages) > 0 {
		claudeRequest.Messages = ensureClaudeMessagesStartWithUser(claudeRequest.Messages)
	}
	// Checked last so every injection path has had its chance to satisfy the
	// required field.
	if claudeRequest.MaxTokens == nil {
		return nil, sharedclaude.ErrMissingMaxTokens
	}
	// A cache key or prior turns alone do not authorize a billed cache write.
	return claudeRequest, nil
}

func responsesFunctionDeclarationsToClaudeTools(functions []dto.FunctionRequest) []any {
	tools := make([]any, 0, len(functions))
	for _, function := range functions {
		inputSchema, _, _ := sharedclaude.FunctionParametersToInputSchema(function.Parameters)
		tools = append(tools, &dto.Tool{
			Name:        function.Name,
			Description: function.Description,
			InputSchema: inputSchema,
		})
	}
	return tools
}

func responsesInputContentToClaudeMediaMessages(c context.Context, content any, role string, cache *sharedclaude.MessageCache) ([]dto.ClaudeMediaMessage, error) {
	contentParts, err := ContentParts(content)
	if err != nil {
		return nil, err
	}

	parts := make([]dto.ClaudeMediaMessage, 0, len(contentParts))
	for _, contentPart := range contentParts {
		cacheControl, err := cache.Block(contentPart)
		if err != nil {
			return nil, err
		}
		partType := strings.TrimSpace(kitutil.Interface2String(contentPart["type"]))
		switch partType {
		case "input_text", "output_text", "text":
			text := kitutil.Interface2String(contentPart["text"])
			if text != "" {
				parts = append(parts, dto.ClaudeMediaMessage{
					Type:         "text",
					Text:         kitutil.GetPointer(text),
					CacheControl: cacheControl,
				})
			}
		case "input_image", "input_file", "input_audio", "input_video":
			source := ContentPartToFileSource(contentPart)
			if source == nil {
				cache.OmitContent(cacheControl)
				continue
			}
			// Claude content blocks carry images, PDF documents, and text
			// documents; audio and video have no Claude block.
			reason := fmt.Sprintf("Claude Messages cannot carry %s content", partType)
			var block dto.ClaudeMediaMessage
			if partType == "input_image" || partType == "input_file" {
				base64Data, mimeType, err := relaymedia.ResolveBase64Data(c, source, "formatting Responses input for Claude")
				if err != nil {
					return nil, fmt.Errorf("get file data failed: %s", err.Error())
				}
				block, reason = sharedclaude.MediaBlock(base64Data, mimeType, partType == "input_image")
			}
			if reason != "" {
				cache.OmitContent(cacheControl)
				convdiag.Add(c, types.ConversionDiagnostic{
					Code:     "unsupported_media_type",
					Path:     "input.content",
					Message:  reason + "; the part was omitted",
					Severity: types.ConversionDiagnosticError,
				})
				continue
			}
			if role == "system" && block.Type != "text" {
				cache.OmitContent(cacheControl)
				continue
			}
			block.CacheControl = cacheControl
			parts = append(parts, block)
		default:
			cache.OmitContent(cacheControl)
		}
	}
	return parts, nil
}

func responsesFunctionCallItemToClaudeToolUse(item map[string]any) dto.ClaudeMediaMessage {
	return dto.ClaudeMediaMessage{
		Type:  "tool_use",
		Id:    CallID(item),
		Name:  responsesCallName(item),
		Input: ObjectValue(item["arguments"], "arguments"),
	}
}

// responsesToolOutputToClaude maps a function_call_output payload onto Claude
// tool_result content. A Responses content-part array becomes the text, image,
// and document blocks tool_result accepts; stringifying it instead would hand
// base64 media to the upstream text tokenizer. An array holding any other part
// type, or media that cannot be resolved, keeps the stringified form, and other
// payload shapes pass through unchanged.
func responsesToolOutputToClaude(c context.Context, id string, value any, cache *sharedclaude.MessageCache) (dto.ClaudeMediaMessage, error) {
	result := dto.ClaudeMediaMessage{Type: "tool_result", ToolUseId: id, Content: value}
	rawParts, ok := value.([]any)
	if !ok || len(rawParts) == 0 {
		if value == nil {
			result.Content = ""
		}
		return result, nil
	}
	labels := make([]string, 0, len(rawParts))
	for _, rawPart := range rawParts {
		part, isMap := rawPart.(map[string]any)
		if !isMap {
			result.Content = sharedopenai.ToolOutputText(value)
			return result, nil
		}
		switch partType := strings.TrimSpace(kitutil.Interface2String(part["type"])); partType {
		case "input_text", "output_text", "text":
		case "input_image", "input_file", "input_audio", "input_video":
			if label := "[" + strings.TrimPrefix(partType, "input_") + "]"; !slices.Contains(labels, label) {
				labels = append(labels, label)
			}
		default:
			result.Content = sharedopenai.ToolOutputText(value)
			return result, nil
		}
	}
	// Only recognized arrays are content parts. Arbitrary tool JSON above
	// may contain application fields named like protocol cache hints.
	result, err := cache.ToolResult(id, rawParts)
	if err != nil {
		return result, err
	}
	blocks, err := responsesInputContentToClaudeMediaMessages(c, result.Content, "tool", cache)
	if err != nil {
		// Serialized JSON cannot stand in for the media in a cached prefix.
		cache.OmitContent(nil)
		result.Content = sharedopenai.ToolOutputText(result.Content)
	} else if len(blocks) == 0 {
		// Every media part was omitted. Claude requires a nonempty result.
		result.Content = strings.Join(labels, " ")
	} else {
		result.Content = blocks
	}
	result.CacheControl = cache.Keep(result.CacheControl)
	return result, nil
}

func appendClaudeToolUse(messages []dto.ClaudeMessage, toolUse dto.ClaudeMediaMessage) []dto.ClaudeMessage {
	if len(messages) > 0 && messages[len(messages)-1].Role == "assistant" {
		last := messages[len(messages)-1]
		parts := claudeMessageContentParts(last.Content)
		parts = append(parts, toolUse)
		last.Content = parts
		messages[len(messages)-1] = last
		return messages
	}
	return append(messages, dto.ClaudeMessage{
		Role:    "assistant",
		Content: []dto.ClaudeMediaMessage{toolUse},
	})
}

func appendClaudeToolResult(messages []dto.ClaudeMessage, toolResult dto.ClaudeMediaMessage) []dto.ClaudeMessage {
	if len(messages) > 0 && messages[len(messages)-1].Role == "user" {
		last := messages[len(messages)-1]
		parts := claudeMessageContentParts(last.Content)
		parts = append(parts, toolResult)
		last.Content = parts
		messages[len(messages)-1] = last
		return messages
	}
	return append(messages, dto.ClaudeMessage{
		Role:    "user",
		Content: []dto.ClaudeMediaMessage{toolResult},
	})
}

func claudeMessageContentParts(content any) []dto.ClaudeMediaMessage {
	switch typed := content.(type) {
	case []dto.ClaudeMediaMessage:
		return typed
	case string:
		if typed == "" {
			return nil
		}
		return []dto.ClaudeMediaMessage{
			{
				Type: "text",
				Text: kitutil.GetPointer(typed),
			},
		}
	default:
		parts, _ := kitutil.Any2Type[[]dto.ClaudeMediaMessage](content)
		return parts
	}
}

func responsesClaudeRole(role string) string {
	switch role {
	case "assistant":
		return "assistant"
	case "system", "developer":
		return "system"
	default:
		return "user"
	}
}

func ensureClaudeMessagesStartWithUser(messages []dto.ClaudeMessage) []dto.ClaudeMessage {
	if len(messages) > 0 && messages[0].Role == "user" {
		return messages
	}
	return append([]dto.ClaudeMessage{
		{
			Role: "user",
			Content: []dto.ClaudeMediaMessage{
				{
					Type: "text",
					Text: kitutil.GetPointer("..."),
				},
			},
		},
	}, messages...)
}
