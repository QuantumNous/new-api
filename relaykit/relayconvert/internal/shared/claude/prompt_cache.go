package claude

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/internal/oaicache"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
)

type cacheHint struct {
	Type string `json:"type"`
	TTL  string `json:"ttl"`
}

func NativeCacheControl(raw json.RawMessage) json.RawMessage {
	var hint cacheHint
	if len(raw) == 0 || kitutil.Unmarshal(raw, &hint) != nil || hint.Type != "ephemeral" {
		return nil
	}
	switch hint.TTL {
	case "", "5m", "1h":
		return raw
	}
	return nil
}

// MessageCache is local to a single conversion. Request-level and tool-definition
// limits are applied later, once all tools have been attached.
type MessageCache struct {
	oaicache.Prefix
	Enabled bool
}

// A native lifetime takes precedence. OpenAI 30m/12h markers only describe
// the boundary on Claude, and must be valid before they can request a write.
func (p *MessageCache) Control(native, point json.RawMessage) (json.RawMessage, error) {
	if !p.Enabled {
		return nil, nil
	}
	if valid := NativeCacheControl(native); valid != nil {
		return p.Keep(valid), nil
	}
	if len(point) == 0 || kitutil.GetJsonType(point) == "null" {
		return nil, nil
	}
	if err := oaicache.ValidateBreakpoint(point, "content"); err != nil {
		return nil, err
	}
	return p.Keep(json.RawMessage(`{"type":"ephemeral"}`)), nil
}

func (p *MessageCache) Block(block map[string]any) (json.RawMessage, error) {
	if !p.Enabled {
		return nil, nil
	}
	var native, point json.RawMessage
	if v := block["cache_control"]; v != nil {
		native, _ = kitutil.Marshal(v)
	}
	if v := block["prompt_cache_breakpoint"]; v != nil {
		point, _ = kitutil.Marshal(v)
	}
	return p.Control(native, point)
}

// Claude can only mark the result as a whole, never an inner part.
func (p *MessageCache) toolBoundary(mark json.RawMessage, last bool) json.RawMessage {
	if len(mark) == 0 {
		return nil
	}
	if !last {
		p.Lose("cache_tool_result_boundary", "tool_result.content", "A marker inside a tool result would include its unmarked suffix")
		return nil
	}
	return p.Keep(mark)
}

// ToolResult strips nested hints from a copy so retries see the original.
// Keep map payloads intact except for the two protocol fields.
func (p *MessageCache) ToolResult(id string, content any) (dto.ClaudeMediaMessage, error) {
	result := dto.ClaudeMediaMessage{Type: "tool_result", ToolUseId: id, Content: content}
	var parts []any
	switch v := content.(type) {
	case []any:
		parts = v
	case []map[string]any:
		parts = make([]any, len(v))
		for i := range v {
			parts[i] = v[i]
		}
	case []dto.MediaContent:
		parts = make([]any, len(v))
		for i := range v {
			parts[i] = v[i]
		}
	}
	var cleaned []any
	for i, value := range parts {
		var mark json.RawMessage
		var err error
		switch part := value.(type) {
		case map[string]any:
			if part["cache_control"] == nil && part["prompt_cache_breakpoint"] == nil {
				continue
			}
			mark, err = p.Block(part)
			copyPart := maps.Clone(part)
			delete(copyPart, "cache_control")
			delete(copyPart, "prompt_cache_breakpoint")
			value = copyPart
		case dto.MediaContent:
			if len(part.CacheControl) == 0 && len(part.PromptCacheBreakpoint) == 0 {
				continue
			}
			mark, err = p.Control(part.CacheControl, part.PromptCacheBreakpoint)
			part.CacheControl = nil
			part.PromptCacheBreakpoint = nil
			value = part
		default:
			continue
		}
		if err != nil {
			return result, err
		}
		if cleaned == nil {
			cleaned = slices.Clone(parts)
		}
		cleaned[i] = value
		result.CacheControl = p.toolBoundary(mark, i == len(parts)-1)
	}
	if cleaned != nil {
		result.Content = cleaned
	}
	return result, nil
}

// Moving an instruction across a conversation changes the prefix both of
// the instruction and of the conversation. Leading instructions stay valid.
func (p *MessageCache) ReconcileInstructions(moved []dto.ClaudeMediaMessage, history []dto.ClaudeMessage) {
	if !p.Enabled || len(moved) == 0 {
		return
	}
	p.OmitContent(nil)
	for i := range moved {
		moved[i].CacheControl = p.Keep(moved[i].CacheControl)
	}
	for _, msg := range history {
		parts, _ := msg.Content.([]dto.ClaudeMediaMessage)
		for i := range parts {
			parts[i].CacheControl = p.Keep(parts[i].CacheControl)
		}
	}
}

// FinalizeCacheControl runs in Claude's effective prompt order. An omitted
// breakpoint spends no slot. Never lengthen or shorten a requested lifetime.
func FinalizeCacheControl(req *dto.ClaudeRequest) []types.ConversionDiagnostic {
	const limit = 4
	count := 0
	var shortSeen, invalidOrder, overLimit bool
	keep := func(control *json.RawMessage) {
		if len(*control) == 0 {
			return
		}
		if count == limit {
			overLimit = true
			*control = nil
			return
		}
		var hint cacheHint
		_ = kitutil.Unmarshal(*control, &hint)
		if hint.TTL == "1h" && shortSeen {
			invalidOrder = true
			*control = nil
			return
		}
		shortSeen = hint.TTL != "1h"
		count++
	}
	tools, _ := req.Tools.([]any)
	for _, raw := range tools {
		if tool, ok := raw.(*dto.Tool); ok && tool != nil {
			keep(&tool.CacheControl)
		}
	}
	system, _ := req.System.([]dto.ClaudeMediaMessage)
	for i := range system {
		keep(&system[i].CacheControl)
	}
	for _, message := range req.Messages {
		blocks, _ := message.Content.([]dto.ClaudeMediaMessage)
		for i := range blocks {
			keep(&blocks[i].CacheControl)
		}
	}
	keep(&req.CacheControl)
	var losses []types.ConversionDiagnostic
	if invalidOrder {
		losses = append(losses, types.ConversionDiagnostic{
			Code: "cache_ttl_order", Path: "cache_control",
			Message:  "Claude requires 1h breakpoints before 5m breakpoints, so later 1h breakpoints were omitted",
			Severity: types.ConversionDiagnosticWarning,
		})
	}
	if overLimit {
		losses = append(losses, types.ConversionDiagnostic{
			Code: "cache_breakpoint_limit", Path: "cache_control",
			Message:  "Claude accepts four cache breakpoints, so later breakpoints were omitted",
			Severity: types.ConversionDiagnosticWarning,
		})
	}
	return losses
}
