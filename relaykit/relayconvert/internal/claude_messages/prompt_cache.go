package claudemessages

import (
	"encoding/json"
	"slices"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/internal/oaicache"
	sharedclaude "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/claude"
	"github.com/QuantumNous/new-api/relaykit/types"
)

type breakpointTarget uint8

const (
	noBreakpoints breakpointTarget = iota
	textBreakpoints
	nativeBreakpoints
)

func openAIBreakpoints(info convmeta.Meta, target types.RelayFormat) breakpointTarget {
	opts := convmeta.OptionsOf(info)
	// OpenRouter Chat accepts the original field. Responses uses only
	// prompt_cache_breakpoint on input_text for the same routed models.
	if opts.OpenRouterDialect && target == types.RelayFormatOpenAIResponses {
		return textBreakpoints
	}
	if opts.NativeOpenAI && dto.GetOpenAIChatCapabilities(convmeta.UpstreamModelName(info), "").SupportsPromptCacheBreakpoints {
		return nativeBreakpoints
	}
	return noBreakpoints
}

// hasBlockMarker reports whether block carries a cache control directive that
// this target translates for its block type, even if empty content prevents
// emitting a part to hold the breakpoint.
func (target breakpointTarget) hasBlockMarker(block dto.ClaudeMediaMessage) bool {
	if target == noBreakpoints || len(block.CacheControl) == 0 {
		return false
	}
	switch block.Type {
	case "image", "document":
		if target != nativeBreakpoints {
			return false
		}
	case "text", "input_text", "", "tool_result":
	default:
		return false
	}
	return sharedclaude.NativeCacheControl(block.CacheControl) != nil
}

// Keep only the prefix boundary. Claude's 5m/1h do not map to OpenAI's
// 30m/12h. In particular a 1h hint must not opt a caller into a 12h write.
func (target breakpointTarget) marker(block dto.ClaudeMediaMessage) json.RawMessage {
	if !target.hasBlockMarker(block) {
		return nil
	}
	if (block.Type == "text" || block.Type == "input_text" || block.Type == "") && block.GetText() == "" {
		return nil
	}
	return json.RawMessage(`{"mode":"explicit"}`)
}

func (target breakpointTarget) hasMarker(blocks []dto.ClaudeMediaMessage) bool {
	return target != noBreakpoints && slices.ContainsFunc(blocks, func(block dto.ClaudeMediaMessage) bool { return len(target.marker(block)) > 0 })
}

// An empty output has no content part to carry a boundary on either endpoint.
func (target breakpointTarget) toolResultMarker(block dto.ClaudeMediaMessage, prefix *oaicache.Prefix) json.RawMessage {
	mark := prefix.Keep(target.marker(block))
	parts, isArray := block.Content.([]any)
	if len(mark) > 0 && (block.Content == nil || block.Content == "" || (isArray && len(parts) == 0)) {
		prefix.Lose("cache_tool_result_boundary", "tool_result.cache_control", "An empty tool result cannot carry a cache breakpoint")
		return nil
	}
	return mark
}

// A missing marker does not change the content covered by a later marker.
func (target breakpointTarget) markResponsesPart(prefix *oaicache.Prefix, part map[string]any, role string, mark json.RawMessage) {
	if len(mark) == 0 {
		return
	}
	if role == "assistant" || part == nil || (target == textBreakpoints && part["type"] != "input_text") {
		prefix.Lose("cache_breakpoint_unrepresentable", "messages.content.cache_control", "The corresponding Responses part cannot carry a cache breakpoint")
		return
	}
	part["prompt_cache_breakpoint"] = mark
}

// A single Chat tool string cannot retain an interior boundary. Keep a
// text-only result structured when marked. Hoisted images would change the
// prefix, so do not move a nested marker across them.
func (target breakpointTarget) markedToolText(prefix *oaicache.Prefix, blocks []dto.ClaudeMediaMessage, pendingMedia bool) []dto.MediaContent {
	if !target.hasMarker(blocks) {
		return nil
	}
	parts := make([]dto.MediaContent, 0, len(blocks))
	var marked bool
	for _, block := range blocks {
		if pendingMedia || (block.Type != "text" && block.Type != "input_text") {
			prefix.Lose("cache_breakpoint_unrepresentable", "tool_result.content.cache_control", "Chat cannot preserve a nested breakpoint across tool media")
			return nil
		}
		if text := block.GetText(); text != "" {
			mark := prefix.Keep(target.marker(block))
			marked = marked || len(mark) > 0
			parts = append(parts, dto.MediaContent{Type: dto.ContentTypeText, Text: text, PromptCacheBreakpoint: mark})
		}
	}
	// Unmarked tool arrays become JSON text on a subsequent hop to Responses.
	if !marked {
		return nil
	}
	return parts
}
