package claudemessages

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/internal/convdiag"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/internal/oaicache"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
	"github.com/QuantumNous/new-api/relaykit/types"
)

const (
	webSearchMaxUsesLow    = 1
	webSearchMaxUsesMedium = 5
	webSearchMaxUsesHigh   = 10
)

type openRouterRequestReasoning struct {
	Enabled   *bool  `json:"enabled,omitempty"`
	Effort    string `json:"effort,omitempty"`
	MaxTokens int    `json:"max_tokens,omitempty"`
	Exclude   bool   `json:"exclude,omitempty"`
}

func ClaudeMessagesRequestToOpenAIChat(ctx context.Context, claudeRequest dto.ClaudeRequest, info convmeta.Meta) (*dto.GeneralOpenAIRequest, error) {
	openAIRequest := dto.GeneralOpenAIRequest{
		Model:       claudeRequest.Model,
		Temperature: claudeRequest.Temperature,
	}
	if claudeRequest.MaxTokens != nil {
		openAIRequest.MaxTokens = kitutil.GetPointer(*claudeRequest.MaxTokens)
	}
	if claudeRequest.TopP != nil {
		openAIRequest.TopP = kitutil.GetPointer(*claudeRequest.TopP)
	}
	if claudeRequest.TopK != nil {
		openAIRequest.TopK = kitutil.GetPointer(*claudeRequest.TopK)
	}
	if claudeRequest.Stream != nil {
		openAIRequest.Stream = kitutil.GetPointer(*claudeRequest.Stream)
	}
	reasoningIntent, effectiveEffort, err := claudeRequestReasoningIntent(ctx, &claudeRequest, info)
	if err != nil {
		return nil, reasoning.AsClientError(err)
	}

	opts := convmeta.OptionsOf(info)
	isOpenRouter := opts.OpenRouterDialect
	keepCacheControl := isOpenRouter || opts.ChatCacheControl
	if isOpenRouter {
		if effort := claudeRequest.GetEfforts(); effort != "" {
			effortBytes, _ := kitutil.Marshal(effort)
			openAIRequest.Verbosity = effortBytes
		}
		if !reasoningIntent.IsEmpty() {
			var reasoningConfig openRouterRequestReasoning
			disabled := reasoningIntent.Mode == reasoning.ModeDisabled || reasoningIntent.Effort == reasoning.EffortNone
			enabled := !disabled
			reasoningConfig.Enabled = &enabled
			if enabled && reasoningIntent.BudgetTokens != nil && reasoningIntent.Mode != reasoning.ModeAdaptive {
				reasoningConfig = openRouterRequestReasoning{
					Enabled:   &enabled,
					MaxTokens: *reasoningIntent.BudgetTokens,
				}
			} else if enabled {
				reasoningConfig.Effort = string(reasoning.EffectiveEffort(reasoningIntent))
			}
			if reasoningIntent.IncludeThoughts != nil {
				reasoningConfig.Exclude = !*reasoningIntent.IncludeThoughts
			}
			reasoningJSON, err := kitutil.Marshal(reasoningConfig)
			if err != nil {
				return nil, fmt.Errorf("failed to marshal reasoning: %w", err)
			}
			openAIRequest.Reasoning = reasoningJSON
		}
	} else {
		if err := reasoning.ApplyToOpenAIChat(&openAIRequest, reasoningIntent); err != nil {
			return nil, reasoning.AsClientError(err)
		}
		if info != nil {
			// Keep the outgoing -thinking suffix so a cascaded downstream
			// new-api can recover reasoning intent from the model name. This
			// is an emission-side policy, not converter-side suffix parsing.
			thinkingSuffix := "-thinking"
			if strings.HasSuffix(info.GetOriginModelName(), thinkingSuffix) &&
				!strings.HasSuffix(openAIRequest.Model, thinkingSuffix) {
				openAIRequest.Model = openAIRequest.Model + thinkingSuffix
			}
		}
	}
	if info != nil && effectiveEffort != "" {
		info.SetReasoningEffort(string(effectiveEffort))
	}

	// Some Chat-compatible providers require an array even for one stop.
	if len(claudeRequest.StopSequences) > 0 {
		openAIRequest.Stop = claudeRequest.StopSequences
	}

	tools, _ := kitutil.Any2Type[[]dto.Tool](claudeRequest.Tools)
	openAITools := make([]dto.ToolCallRequest, 0)
	for _, claudeTool := range tools {
		openAITool := dto.ToolCallRequest{
			Type: "function",
			Function: dto.FunctionRequest{
				Name:        claudeTool.Name,
				Description: claudeTool.Description,
				Parameters:  claudeTool.InputSchema,
			},
		}
		openAITools = append(openAITools, openAITool)
	}
	openAIRequest.Tools = openAITools

	breakpoints := openAIBreakpoints(info, types.RelayFormatOpenAI)
	var prefix oaicache.Prefix
	openAIMessages := make([]dto.Message, 0)
	if claudeRequest.System != nil {
		if claudeRequest.IsStringSystem() && claudeRequest.GetStringSystem() != "" {
			openAIMessage := dto.Message{
				Role: "system",
			}
			openAIMessage.SetStringContent(claudeRequest.GetStringSystem())
			openAIMessages = append(openAIMessages, openAIMessage)
		} else {
			systems := claudeRequest.ParseSystem()
			if len(systems) > 0 {
				openAIMessage := dto.Message{
					Role: "system",
				}
				// Preserve the existing shape of unmarked system prompts.
				routerClaude := isOpenRouter && strings.HasPrefix(convmeta.UpstreamModelName(info), "anthropic/claude")
				if routerClaude || keepCacheControl && slices.ContainsFunc(systems, func(part dto.ClaudeMediaMessage) bool {
					return hasRawCacheControl(part.CacheControl)
				}) {
					systemMediaMessages := make([]dto.MediaContent, 0, len(systems))
					for systemIndex, system := range systems {
						message, ok := newTextMediaContent(system.GetText(), system.CacheControl)
						if !ok {
							if hasRawCacheControl(system.CacheControl) {
								prefix.Lose("cache_breakpoint_unrepresentable", fmt.Sprintf("system[%d].cache_control", systemIndex), "An empty system block carried a cache marker, so the marker was omitted")
							}
							continue
						}
						systemMediaMessages = append(systemMediaMessages, message)
					}
					if len(systemMediaMessages) > 0 {
						openAIMessage.SetMediaContent(systemMediaMessages)
						openAIMessages = append(openAIMessages, openAIMessage)
					}
				} else if breakpoints.hasMarker(systems) {
					parts := make([]dto.MediaContent, 0, len(systems))
					for systemIndex, system := range systems {
						message, ok := newTextMediaContent(system.GetText(), nil)
						if !ok {
							if breakpoints.hasBlockMarker(system) {
								prefix.Lose("cache_breakpoint_unrepresentable", fmt.Sprintf("system[%d].cache_control", systemIndex), "An empty system block carried a cache marker, so the marker was omitted")
							}
							continue
						}
						message.PromptCacheBreakpoint = breakpoints.marker(system)
						parts = append(parts, message)
					}
					if len(parts) > 0 {
						openAIMessage.SetMediaContent(parts)
						openAIMessages = append(openAIMessages, openAIMessage)
					}
				} else {
					var systemStr strings.Builder
					for systemIndex, system := range systems {
						if text := system.GetText(); text != "" {
							systemStr.WriteString(text)
						} else if breakpoints.hasBlockMarker(system) {
							prefix.Lose("cache_breakpoint_unrepresentable", fmt.Sprintf("system[%d].cache_control", systemIndex), "An empty system block carried a cache marker, so the marker was omitted")
						}
					}
					if systemStr.Len() > 0 {
						openAIMessage.SetStringContent(systemStr.String())
						openAIMessages = append(openAIMessages, openAIMessage)
					}
				}
			}
		}
	}

	type unnamedToolResult struct {
		index int
		id    string
	}
	toolNames := make(map[string]string)
	var unnamedToolResults []unnamedToolResult
	for messageIndex, claudeMessage := range claudeRequest.Messages {
		openAIMessage := dto.Message{
			Role: claudeMessage.Role,
		}
		if claudeMessage.IsStringContent() {
			openAIMessage.SetStringContent(claudeMessage.GetStringContent())
		} else {
			content, err := claudeMessage.ParseContent()
			if err != nil {
				return nil, err
			}
			var toolCalls []dto.ToolCallRequest
			mediaMessages := make([]dto.MediaContent, 0, len(content))

			lastResult := -1
			if breakpoints != noBreakpoints || keepCacheControl {
				for i := len(content) - 1; i >= 0; i-- {
					if content[i].Type == "tool_result" {
						lastResult = i
						break
					}
				}
			}
			for blockIndex, mediaMsg := range content {
				if _, exists := toolNames[mediaMsg.Id]; !exists {
					toolNames[mediaMsg.Id] = mediaMsg.Name
				}
				// Chat emits tool messages before the remaining user content.
				// A marker on that content would now include a later tool result.
				if blockIndex < lastResult && mediaMsg.Type != "tool_result" && hasRawCacheControl(mediaMsg.CacheControl) &&
					(len(breakpoints.marker(mediaMsg)) > 0 || keepCacheControl && (mediaMsg.Type == "text" || mediaMsg.Type == "input_text") && mediaMsg.GetText() != "") {
					prefix.Lose("cache_breakpoint_reordered", fmt.Sprintf("messages[%d].content[%d].cache_control", messageIndex, blockIndex), "Chat would move a later tool result before the cache boundary")
					mediaMsg.CacheControl = nil
				}
				switch mediaMsg.Type {
				case "text", "input_text":
					message, ok := newTextMediaContent(mediaMsg.GetText(), nil)
					if !ok {
						if (keepCacheControl && hasRawCacheControl(mediaMsg.CacheControl)) || breakpoints.hasBlockMarker(mediaMsg) {
							prefix.Lose("cache_breakpoint_unrepresentable", fmt.Sprintf("messages[%d].content[%d].cache_control", messageIndex, blockIndex), "An empty text block carried a cache marker, so the marker was omitted")
						}
						continue
					}
					if keepCacheControl {
						message.CacheControl = prefix.Keep(mediaMsg.CacheControl)
					}
					message.PromptCacheBreakpoint = prefix.Keep(breakpoints.marker(mediaMsg))
					mediaMessages = append(mediaMessages, message)
				case "image":
					url := claudeImageSourceURL(mediaMsg.Source)
					if url == "" {
						prefix.OmitContent(breakpoints.marker(mediaMsg))
						sourceType := ""
						if mediaMsg.Source != nil {
							sourceType = mediaMsg.Source.Type
						}
						convdiag.Add(ctx, types.ConversionDiagnostic{
							Code:     "unsupported_media_source",
							Path:     fmt.Sprintf("messages[%d].content[%d].source", messageIndex, blockIndex),
							Message:  fmt.Sprintf("OpenAI Chat Completions cannot reference a Claude image with source type %q; the image was omitted", sourceType),
							Severity: types.ConversionDiagnosticError,
						})
						continue
					}
					mediaMessages = append(mediaMessages, dto.MediaContent{
						Type:                  "image_url",
						ImageUrl:              &dto.MessageImageUrl{Url: url},
						PromptCacheBreakpoint: prefix.Keep(breakpoints.marker(mediaMsg)),
					})
				case "document":
					if mediaMsg.Source != nil && mediaMsg.Source.Type == "text" {
						// A plain-text document keeps its content as a Chat text part.
						if message, ok := newTextMediaContent(kitutil.Interface2String(mediaMsg.Source.Data), nil); ok {
							message.PromptCacheBreakpoint = prefix.Keep(breakpoints.marker(mediaMsg))
							mediaMessages = append(mediaMessages, message)
						} else if breakpoints.hasBlockMarker(mediaMsg) {
							prefix.Lose("cache_breakpoint_unrepresentable", fmt.Sprintf("messages[%d].content[%d].cache_control", messageIndex, blockIndex), "An empty text document carried a cache marker, so the marker was omitted")
						}
						continue
					}
					if mediaMsg.Source == nil || mediaMsg.Source.Type != "base64" || mediaMsg.Source.MediaType != "application/pdf" {
						prefix.OmitContent(breakpoints.marker(mediaMsg))
						sourceType, mediaType := "", ""
						if mediaMsg.Source != nil {
							sourceType, mediaType = mediaMsg.Source.Type, mediaMsg.Source.MediaType
						}
						convdiag.Add(ctx, types.ConversionDiagnostic{
							Code:     "unsupported_media_source",
							Path:     fmt.Sprintf("messages[%d].content[%d].source", messageIndex, blockIndex),
							Message:  fmt.Sprintf("OpenAI Chat Completions carries only base64 PDF and plain-text documents, not a %q source of type %q; the document was omitted", sourceType, mediaType),
							Severity: types.ConversionDiagnosticError,
						})
						continue
					}
					mediaMessages = append(mediaMessages, dto.MediaContent{
						Type:                  dto.ContentTypeFile,
						PromptCacheBreakpoint: prefix.Keep(breakpoints.marker(mediaMsg)),
						File: &dto.MessageFile{
							FileName: "document.pdf",
							FileData: "data:application/pdf;base64," + kitutil.Interface2String(mediaMsg.Source.Data),
						},
					})
				case "tool_use":
					toolCall := dto.ToolCallRequest{
						ID:   mediaMsg.Id,
						Type: "function",
						Function: dto.FunctionRequest{
							Name:      mediaMsg.Name,
							Arguments: requestToJSONString(mediaMsg.Input),
						},
					}
					toolCalls = append(toolCalls, toolCall)
				case "tool_result":
					toolName := mediaMsg.Name
					if toolName == "" {
						unnamedToolResults = append(unnamedToolResults, unnamedToolResult{index: len(openAIMessages), id: mediaMsg.ToolUseId})
					}
					oaiToolMessage := dto.Message{
						Role:       "tool",
						Name:       &toolName,
						ToolCallId: mediaMsg.ToolUseId,
					}
					var markedText []dto.MediaContent
					if mediaMsg.IsStringContent() {
						oaiToolMessage.SetStringContent(mediaMsg.GetStringContent())
					} else {
						blocks := mediaMsg.ParseMediaContent()
						markedText = breakpoints.markedToolText(&prefix, blocks, len(mediaMessages) > 0)
						if len(markedText) == 0 {
							content, media := claudeToolResultToChat(blocks)
							oaiToolMessage.SetStringContent(content)
							// A Chat tool message only carries text. Images from the tool result
							// join the user message this Claude message becomes, which lands right
							// after the tool batch and keeps the tool messages contiguous.
							mediaMessages = append(mediaMessages, media...)
						}
					}
					if marker := breakpoints.toolResultMarker(mediaMsg, &prefix); len(marker) > 0 {
						switch {
						case len(mediaMessages) > 0 && blockIndex != lastResult:
							// Parallel tool messages must precede all hoisted images.
							prefix.Lose("cache_breakpoint_reordered", fmt.Sprintf("messages[%d].content[%d].cache_control", messageIndex, blockIndex), "The cache boundary would split a Chat tool batch, so it was omitted")
						case len(mediaMessages) > 0:
							mediaMessages[len(mediaMessages)-1].PromptCacheBreakpoint = marker
						case len(markedText) > 0:
							markedText[len(markedText)-1].PromptCacheBreakpoint = marker
						case oaiToolMessage.StringContent() != "":
							oaiToolMessage.SetMediaContent([]dto.MediaContent{{Type: "text", Text: oaiToolMessage.StringContent(), PromptCacheBreakpoint: marker}})
						}
					}
					if len(markedText) > 0 {
						oaiToolMessage.SetMediaContent(markedText)
					}
					openAIMessages = append(openAIMessages, oaiToolMessage)
				}
			}

			if len(toolCalls) > 0 {
				openAIMessage.SetToolCalls(toolCalls)
			}
			if len(mediaMessages) > 0 {
				openAIMessage.SetMediaContent(mediaMessages)
			}
		}
		if len(openAIMessage.ParseContent()) > 0 || len(openAIMessage.ToolCalls) > 0 {
			openAIMessages = append(openAIMessages, openAIMessage)
		}
	}
	for _, result := range unnamedToolResults {
		*openAIMessages[result.index].Name = toolNames[result.id]
	}

	if err := prefix.Check(ctx, info, types.RelayFormatClaude, types.RelayFormatOpenAI); err != nil {
		return nil, err
	}
	openAIRequest.Messages = openAIMessages
	return &openAIRequest, nil
}

func hasRawCacheControl(raw json.RawMessage) bool {
	jsonType := kitutil.GetJsonType(raw)
	return jsonType != "unknown" && jsonType != "null"
}

// newTextMediaContent builds a Chat text content part and reports whether it should be emitted.
// MediaContent.Text uses omitempty, so an empty text part would marshal as {"type":"text"}
// without the required text field.
func newTextMediaContent(text string, cacheControl json.RawMessage) (dto.MediaContent, bool) {
	if text == "" {
		return dto.MediaContent{}, false
	}
	return dto.MediaContent{
		Type:         "text",
		Text:         text,
		CacheControl: cacheControl,
	}, true
}

// claudeToolResultToChat maps a structured tool_result content array onto Chat Completions,
// where a tool message may only carry text. Text blocks stay on the tool message and image
// blocks come back in Chat shape for the caller to place on the following user message;
// stringifying them instead would hand base64 image data to the upstream text tokenizer.
// Arrays holding any other block type keep the historical stringified form so nothing is lost.
func claudeToolResultToChat(blocks []dto.ClaudeMediaMessage) (string, []dto.MediaContent) {
	texts := make([]string, 0, len(blocks))
	media := make([]dto.MediaContent, 0, len(blocks))
	for _, block := range blocks {
		switch {
		case block.Type == "text" || block.Type == "input_text":
			if text := block.GetText(); text != "" {
				texts = append(texts, text)
			}
		case block.Type == "image":
			url := claudeImageSourceURL(block.Source)
			if url == "" {
				return requestToJSONString(blocks), nil
			}
			media = append(media, dto.MediaContent{Type: "image_url", ImageUrl: &dto.MessageImageUrl{Url: url}})
		default:
			return requestToJSONString(blocks), nil
		}
	}
	switch {
	case len(texts) == 0 && len(media) == 0:
		return requestToJSONString(blocks), nil
	case len(texts) == 0:
		// Upstreams reject empty tool content; the images ride on the following user message.
		return "[image]", media
	default:
		return strings.Join(texts, "\n"), media
	}
}

// claudeImageSourceURL is the Chat image_url for a Claude image source: a data
// URL for base64 data or the URL of a url source. Other sources, such as Files
// API references, have no Chat equivalent and yield "".
func claudeImageSourceURL(source *dto.ClaudeMessageSource) string {
	if source == nil || source.Type == "file" {
		return ""
	}
	if source.Url != "" {
		return source.Url
	}
	data := kitutil.Interface2String(source.Data)
	if data == "" {
		return ""
	}
	return fmt.Sprintf("data:%s;base64,%s", source.MediaType, data)
}

func requestToJSONString(v any) string {
	b, err := kitutil.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}
