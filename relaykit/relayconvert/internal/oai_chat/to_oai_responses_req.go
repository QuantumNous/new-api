package oaichat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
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
	"github.com/samber/lo"
)

func normalizeChatImageURLToString(v any) any {
	switch vv := v.(type) {
	case string:
		return vv
	case map[string]any:
		if url := kitutil.Interface2String(vv["url"]); url != "" {
			return url
		}
		return v
	case dto.MessageImageUrl:
		if vv.Url != "" {
			return vv.Url
		}
		return v
	case *dto.MessageImageUrl:
		if vv != nil && vv.Url != "" {
			return vv.Url
		}
		return v
	default:
		return v
	}
}

func convertChatResponseFormatToResponsesText(reqFormat *dto.ResponseFormat) json.RawMessage {
	if reqFormat == nil || strings.TrimSpace(reqFormat.Type) == "" {
		return nil
	}

	format := map[string]any{
		"type": reqFormat.Type,
	}

	if reqFormat.Type == "json_schema" && len(reqFormat.JsonSchema) > 0 {
		var chatSchema map[string]json.RawMessage
		if err := kitutil.Unmarshal(reqFormat.JsonSchema, &chatSchema); err == nil {
			for key, value := range sharedopenai.JSONSchemaFields(chatSchema) {
				format[key] = value
			}
		} else {
			format["json_schema"] = reqFormat.JsonSchema
		}
	}

	textRaw, _ := kitutil.Marshal(map[string]any{
		"format": format,
	})
	return textRaw
}

func ChatCompletionsRequestToResponsesRequest(ctx context.Context, info convmeta.Meta, req *dto.GeneralOpenAIRequest) (*dto.OpenAIResponsesRequest, error) {
	if req == nil {
		return nil, errors.New("request is nil")
	}
	if req.Model == "" {
		return nil, errors.New("model is required")
	}
	if lo.FromPtrOr(req.N, 1) > 1 {
		return nil, fmt.Errorf("n>1 is not supported in responses compatibility mode")
	}

	promptCacheOptions, err := oaicache.ConvertOptions(ctx, info, types.RelayFormatOpenAIResponses, req.PromptCacheOptions)
	if err != nil {
		return nil, err
	}

	if kitutil.GetJsonType(req.Prediction) == "object" {
		var prediction struct {
			Content any `json:"content"`
		}
		if err := kitutil.Unmarshal(req.Prediction, &prediction); err == nil {
			if index := oaicache.BreakpointIndex(prediction.Content); index >= 0 {
				return nil, fmt.Errorf("conversion to responses does not support prediction.content[%d].prompt_cache_breakpoint", index)
			}
		}
	}

	var instructionsParts []string
	inputItems := make([]map[string]any, 0, len(req.Messages))
	customCallIDs := make(map[string]struct{})

	// Markers constrain instruction order and whether content loss changes
	// the prefix. A lost part is still a loss when no later marker exists.
	var loss oaicache.Prefix
	lastMarked := len(req.Messages) - 1
	for lastMarked >= 0 && chatMessageBreakpoint(&req.Messages[lastMarked]) < 0 {
		lastMarked--
	}
	for index, msg := range req.Messages {
		role := strings.TrimSpace(msg.Role)
		marked := chatMessageBreakpoint(&msg)
		isTool := role == "tool" || role == "function"
		hasRefusal := role == "assistant" && msg.Refusal != nil
		// Unmarked tool output is serialized intact, including application JSON.
		var parts []dto.MediaContent
		if marked >= 0 || hasRefusal || (!isTool && msg.Content != nil && !msg.IsStringContent()) {
			msg.Role = role
			var omitted int
			parts, omitted = chatContentParts(&msg)
			if omitted >= 0 {
				raw, _ := msg.Content.([]any)
				if err := recordChatPartLoss(&loss, index, omitted, index < lastMarked || oaicache.BreakpointIndex(raw[omitted:]) >= 0); err != nil {
					return nil, err
				}
			}
			if err := validateChatBreakpoints(parts, role, index, &loss); err != nil {
				return nil, err
			}
		}
		if role == "" {
			continue
		}

		if isTool {
			callID := strings.TrimSpace(msg.ToolCallId)

			var output any
			if marked >= 0 {
				if callID == "" {
					return nil, fmt.Errorf("messages[%d] requires a tool_call_id for prompt_cache_breakpoint", index)
				}
				var content []map[string]any
				for _, part := range parts {
					if part.Type != dto.ContentTypeText {
						return nil, fmt.Errorf("messages[%d]: marked tool output must contain text only", index)
					}
					content = append(content, responsesTextPart(part, "input_text"))
				}
				output = content
			} else if msg.Content == nil {
				output = ""
			} else if msg.IsStringContent() {
				output = msg.StringContent()
			} else {
				if b, err := kitutil.Marshal(msg.Content); err == nil {
					output = string(b)
				} else {
					output = fmt.Sprintf("%v", msg.Content)
				}
			}

			if callID == "" {
				inputItems = append(inputItems, map[string]any{
					"role":    "user",
					"content": fmt.Sprintf("[tool_output_missing_call_id] %v", output),
				})
				continue
			}

			outputType := "function_call_output"
			if _, ok := customCallIDs[callID]; ok {
				outputType = "custom_tool_call_output"
			}
			inputItems = append(inputItems, map[string]any{
				"type":    outputType,
				"call_id": callID,
				"output":  output,
			})
			continue
		}

		// Prefer mapping system/developer messages into `instructions`.
		if lastMarked < 0 && (role == "system" || role == "developer") {
			if msg.Content == nil {
				continue
			}
			if msg.IsStringContent() {
				if s := strings.TrimSpace(msg.StringContent()); s != "" {
					instructionsParts = append(instructionsParts, s)
				}
				continue
			}
			var sb strings.Builder
			for i, part := range parts {
				if part.Type != dto.ContentTypeText {
					loss.Lose("unsupported_content_part", fmt.Sprintf("messages[%d].content[%d]", index, i), "Responses instructions only carry text")
					continue
				}
				if strings.TrimSpace(part.Text) == "" {
					continue
				}
				if sb.Len() > 0 {
					sb.WriteString("\n")
				}
				sb.WriteString(part.Text)
			}
			if s := strings.TrimSpace(sb.String()); s != "" {
				instructionsParts = append(instructionsParts, s)
			}
			continue
		}

		item := map[string]any{
			"role": role,
		}

		if msg.Content == nil && !hasRefusal {
			item["content"] = ""
		} else if msg.IsStringContent() && !hasRefusal {
			item["content"] = msg.StringContent()
		} else {
			contentParts := make([]map[string]any, 0, len(parts))
			for i, part := range parts {
				switch part.Type {
				case dto.ContentTypeRefusal:
					if role != "assistant" || part.Refusal == nil {
						return nil, fmt.Errorf("messages[%d]: expected an assistant refusal with a string value", index)
					}
					contentParts = append(contentParts, map[string]any{"type": "refusal", "refusal": *part.Refusal})
				case dto.ContentTypeText:
					textType := "input_text"
					if role == "assistant" {
						textType = "output_text"
					}
					contentParts = append(contentParts, responsesTextPart(part, textType))
				case dto.ContentTypeImageURL:
					var sourceDetail string
					if img := part.GetImageMedia(); img != nil {
						sourceDetail = img.Detail
					}
					contentParts = append(contentParts, map[string]any{
						"type":      "input_image",
						"image_url": normalizeChatImageURLToString(part.ImageUrl),
						"detail":    relaymedia.ResponsesImageDetail(sourceDetail),
					})
				case dto.ContentTypeInputAudio:
					contentParts = append(contentParts, map[string]any{
						"type":        "input_audio",
						"input_audio": part.InputAudio,
					})
				case dto.ContentTypeFile:
					// Responses carries the file fields on the input_file part itself.
					inputFile := map[string]any{"type": "input_file"}
					if file := part.GetFile(); file != nil {
						if file.FileName != "" {
							inputFile["filename"] = file.FileName
						}
						if file.FileData != "" {
							inputFile["file_data"] = file.FileData
						}
						if file.FileId != "" {
							inputFile["file_id"] = file.FileId
						}
					}
					contentParts = append(contentParts, inputFile)
				case dto.ContentTypeVideoUrl:
					contentParts = append(contentParts, map[string]any{
						"type":      "input_video",
						"video_url": part.VideoUrl,
					})
				default:
					// Typed MediaContent values bypass the raw JSON parser.
					if err := recordChatPartLoss(&loss, index, i, index < lastMarked || oaicache.BreakpointIndex(parts[i:]) >= 0); err != nil {
						return nil, err
					}
					continue
				}
				if part.Type != dto.ContentTypeText && len(part.PromptCacheBreakpoint) > 0 {
					contentParts[len(contentParts)-1]["prompt_cache_breakpoint"] = part.PromptCacheBreakpoint
				}
			}
			item["content"] = contentParts
		}
		inputItems = append(inputItems, item)

		if role == "assistant" {
			for _, tc := range msg.ParseToolCalls() {
				callID := strings.TrimSpace(tc.ID)
				if callID == "" {
					continue
				}
				if tc.Type == "" || tc.Type == "function" {
					name := strings.TrimSpace(tc.Function.Name)
					if name == "" {
						continue
					}
					inputItems = append(inputItems, map[string]any{
						"type":      "function_call",
						"call_id":   tc.ID,
						"name":      name,
						"arguments": tc.Function.Arguments,
					})
					continue
				}
				if tc.Type == dto.CustomType && len(tc.Custom) > 0 {
					var custom struct {
						Name  string `json:"name"`
						Input string `json:"input"`
					}
					if err := kitutil.Unmarshal(tc.Custom, &custom); err != nil {
						continue
					}
					name := strings.TrimSpace(custom.Name)
					if name == "" {
						continue
					}
					customCallIDs[callID] = struct{}{}
					inputItems = append(inputItems, map[string]any{
						"type":    "custom_tool_call",
						"call_id": tc.ID,
						"name":    name,
						"input":   custom.Input,
					})
				}
			}
		}
	}

	if err := loss.Check(ctx, info, types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses); err != nil {
		return nil, err
	}
	inputRaw, err := kitutil.Marshal(inputItems)
	if err != nil {
		return nil, err
	}

	var instructionsRaw json.RawMessage
	if len(instructionsParts) > 0 {
		instructions := strings.Join(instructionsParts, "\n\n")
		instructionsRaw, _ = kitutil.Marshal(instructions)
	}

	var toolsRaw json.RawMessage
	if req.Tools != nil {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, tool := range req.Tools {
			switch tool.Type {
			case "function":
				tools = append(tools, map[string]any{
					"type":        "function",
					"name":        tool.Function.Name,
					"description": tool.Function.Description,
					"parameters":  tool.Function.Parameters,
				})
			case dto.CustomType:
				if len(tool.Custom) > 0 {
					var custom map[string]any
					if err := kitutil.Unmarshal(tool.Custom, &custom); err == nil && len(custom) > 0 {
						m := make(map[string]any, len(custom)+1)
						for key, value := range custom {
							if key == "format" {
								if formatMap, ok := value.(map[string]any); ok && strings.TrimSpace(kitutil.Interface2String(formatMap["type"])) == "grammar" {
									if grammarMap, ok := formatMap["grammar"].(map[string]any); ok {
										flattened := make(map[string]any, len(grammarMap)+1)
										maps.Copy(flattened, grammarMap)
										flattened["type"] = "grammar"
										m[key] = flattened
										continue
									}
								}
							}
							m[key] = value
						}
						m["type"] = dto.CustomType
						tools = append(tools, m)
						continue
					}
				}
				var m map[string]any
				if b, err := kitutil.Marshal(tool); err == nil {
					_ = kitutil.Unmarshal(b, &m)
				}
				if len(m) == 0 {
					m = map[string]any{"type": tool.Type}
				}
				tools = append(tools, m)
			default:
				// Best-effort: keep original tool shape for unknown types.
				var m map[string]any
				if b, err := kitutil.Marshal(tool); err == nil {
					_ = kitutil.Unmarshal(b, &m)
				}
				if len(m) == 0 {
					m = map[string]any{"type": tool.Type}
				}
				tools = append(tools, m)
			}
		}
		toolsRaw, _ = kitutil.Marshal(tools)
	}

	var toolChoiceRaw json.RawMessage
	if req.ToolChoice != nil {
		switch v := req.ToolChoice.(type) {
		case string:
			toolChoiceRaw, _ = kitutil.Marshal(v)
		default:
			var m map[string]any
			if b, err := kitutil.Marshal(v); err == nil {
				_ = kitutil.Unmarshal(b, &m)
			}
			if m == nil {
				toolChoiceRaw, _ = kitutil.Marshal(v)
			} else if t, _ := m["type"].(string); t == "function" {
				// Chat: {"type":"function","function":{"name":"..."}}
				// Responses: {"type":"function","name":"..."}
				if name, ok := m["name"].(string); ok && name != "" {
					toolChoiceRaw, _ = kitutil.Marshal(map[string]any{
						"type": "function",
						"name": name,
					})
				} else if fn, ok := m["function"].(map[string]any); ok {
					if name, ok := fn["name"].(string); ok && name != "" {
						toolChoiceRaw, _ = kitutil.Marshal(map[string]any{
							"type": "function",
							"name": name,
						})
					} else {
						toolChoiceRaw, _ = kitutil.Marshal(v)
					}
				} else {
					toolChoiceRaw, _ = kitutil.Marshal(v)
				}
			} else if t, _ := m["type"].(string); t == dto.CustomType {
				if name, ok := m["name"].(string); ok && name != "" {
					toolChoiceRaw, _ = kitutil.Marshal(map[string]any{
						"type": dto.CustomType,
						"name": name,
					})
				} else if custom, ok := m["custom"].(map[string]any); ok {
					if name, ok := custom["name"].(string); ok && name != "" {
						toolChoiceRaw, _ = kitutil.Marshal(map[string]any{
							"type": dto.CustomType,
							"name": name,
						})
					} else {
						toolChoiceRaw, _ = kitutil.Marshal(v)
					}
				} else {
					toolChoiceRaw, _ = kitutil.Marshal(v)
				}
			} else {
				toolChoiceRaw, _ = kitutil.Marshal(v)
			}
		}
	}

	var parallelToolCallsRaw json.RawMessage
	if req.ParallelTooCalls != nil {
		parallelToolCallsRaw, _ = kitutil.Marshal(*req.ParallelTooCalls)
	}

	textRaw := convertChatResponseFormatToResponsesText(req.ResponseFormat)

	maxOutputTokens := lo.FromPtrOr(req.MaxTokens, uint(0))
	if req.MaxCompletionTokens != nil {
		maxOutputTokens = *req.MaxCompletionTokens
	}
	// OpenAI Responses API rejects max_output_tokens < 16 when explicitly provided.
	//if maxOutputTokens > 0 && maxOutputTokens < 16 {
	//	maxOutputTokens = 16
	//}

	var topP *float64
	if req.TopP != nil {
		topP = kitutil.GetPointer(lo.FromPtr(req.TopP))
	}

	var frequencyPenaltyRaw, presencePenaltyRaw json.RawMessage
	if req.FrequencyPenalty != nil {
		frequencyPenaltyRaw, _ = kitutil.Marshal(req.FrequencyPenalty)
	}
	if req.PresencePenalty != nil {
		presencePenaltyRaw, _ = kitutil.Marshal(req.PresencePenalty)
	}

	var promptCacheKeyRaw json.RawMessage
	if req.PromptCacheKey != "" {
		promptCacheKeyRaw, err = kitutil.Marshal(req.PromptCacheKey)
		if err != nil {
			return nil, fmt.Errorf("marshal prompt_cache_key: %w", err)
		}
	}

	out := &dto.OpenAIResponsesRequest{
		Model:                req.Model,
		Input:                inputRaw,
		Instructions:         instructionsRaw,
		Stream:               req.Stream,
		Temperature:          req.Temperature,
		Text:                 textRaw,
		ToolChoice:           toolChoiceRaw,
		Tools:                toolsRaw,
		TopP:                 topP,
		FrequencyPenalty:     frequencyPenaltyRaw,
		PresencePenalty:      presencePenaltyRaw,
		User:                 req.User,
		ParallelToolCalls:    parallelToolCallsRaw,
		Store:                req.Store,
		Metadata:             req.Metadata,
		PromptCacheKey:       promptCacheKeyRaw,
		PromptCacheOptions:   promptCacheOptions,
		PromptCacheRetention: req.PromptCacheRetention,
		EnableThinking:       req.EnableThinking,
		ThinkingBudget:       req.ThinkingBudget,
	}
	if req.MaxTokens != nil || req.MaxCompletionTokens != nil {
		out.MaxOutputTokens = lo.ToPtr(maxOutputTokens)
	}

	reasoningIntent, diagnostics, err := reasoning.FromOpenAIChat(req)
	if err != nil {
		return nil, reasoning.AsClientError(err)
	}
	convdiag.Add(ctx, diagnostics...)
	if err := reasoning.ApplyToOpenAIResponses(out, reasoningIntent); err != nil {
		return nil, reasoning.AsClientError(err)
	}

	return out, nil
}

func responsesTextPart(part dto.MediaContent, kind string) map[string]any {
	out := map[string]any{"type": kind, "text": part.Text}
	if kind == "input_text" && len(part.PromptCacheBreakpoint) > 0 {
		out["prompt_cache_breakpoint"] = part.PromptCacheBreakpoint
	}
	return out
}

// A tool may return arbitrary application JSON. Treat an array containing
// records as one opaque value, even when a record uses a cache field name.
func isChatToolContent(content any) bool {
	switch parts := content.(type) {
	case []dto.MediaContent:
		return true
	case []map[string]any:
		for _, part := range parts {
			if !isChatToolPart(part) {
				return false
			}
		}
	case []any:
		for _, value := range parts {
			if _, ok := value.(dto.MediaContent); ok {
				continue
			}
			part, _ := value.(map[string]any)
			if !isChatToolPart(part) {
				return false
			}
		}
	default:
		return false
	}
	return true
}

func isChatToolPart(part map[string]any) bool {
	switch part["type"] {
	case dto.ContentTypeText, dto.ContentTypeImageURL, dto.ContentTypeInputAudio, dto.ContentTypeFile, dto.ContentTypeVideoUrl, "image", "document":
		return true
	}
	return false
}

func chatMessageBreakpoint(msg *dto.Message) int {
	index := oaicache.BreakpointIndex(msg.Content)
	if index < 0 {
		return -1
	}
	role := strings.TrimSpace(msg.Role)
	if (role == "tool" || role == "function") && !isChatToolContent(msg.Content) {
		return -1
	}
	return index
}

// chatContentParts reports where the first input part disappeared. Only
// recheck individual parts on the exceptional path where parsing lost one.
func chatContentParts(msg *dto.Message) ([]dto.MediaContent, int) {
	if blocks, ok := msg.Content.([]map[string]any); ok {
		parts := make([]any, len(blocks))
		for i := range blocks {
			parts[i] = blocks[i]
		}
		msg.Content = parts
	}
	parts := msg.ContentWithRefusal()
	// A scalar refusal can replace the count of a skipped array element.
	if raw, ok := msg.Content.([]any); ok && (len(raw) != len(parts) || msg.Refusal != nil) {
		for i := range raw {
			one := dto.Message{Role: msg.Role, Content: raw[i : i+1]}
			if len(one.ContentWithRefusal()) == 0 {
				return parts, i
			}
		}
	}
	return parts, -1
}

func recordChatPartLoss(loss *oaicache.Prefix, index, part int, affectsPrefix bool) error {
	if affectsPrefix {
		return oaicache.InvalidBreakpoint(fmt.Sprintf("messages[%d].content with prompt_cache_breakpoint", index), "unrecognized part in the cache prefix")
	}
	loss.Lose("unsupported_content_part", fmt.Sprintf("messages[%d].content[%d]", index, part), "An unrecognized Chat content part was omitted")
	return nil
}

func validateChatBreakpoints(parts []dto.MediaContent, role string, index int, loss *oaicache.Prefix) error {
	for i, part := range parts {
		if len(part.PromptCacheBreakpoint) == 0 {
			continue
		}
		path := fmt.Sprintf("messages[%d].content[%d]", index, i)
		if err := oaicache.ValidateBreakpoint(part.PromptCacheBreakpoint, path); err != nil {
			return err
		}
		if role == "assistant" && part.Type == dto.ContentTypeText {
			// Losing a marker leaves the text and every later prefix intact.
			loss.Lose("cache_breakpoint_unrepresentable", path+".prompt_cache_breakpoint", "Responses output_text cannot carry a cache breakpoint")
			continue
		}
		text := part.Type == dto.ContentTypeText && slices.Contains([]string{"system", "developer", "tool", "function", "user"}, role)
		media := role == "user" && (part.Type == dto.ContentTypeImageURL || part.Type == dto.ContentTypeFile)
		if !text && !media {
			return oaicache.InvalidBreakpoint(path+".prompt_cache_breakpoint", "Responses cannot preserve a breakpoint on this part")
		}
	}
	return nil
}
