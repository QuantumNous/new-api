package claude

import (
	"encoding/json"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
)

// CacheControl keeps a caller's Claude lifetime. An explicit OpenAI breakpoint
// describes a boundary, but neither of its lifetimes maps to a Claude TTL.
func CacheControl(native, breakpoint json.RawMessage) json.RawMessage {
	if len(native) > 0 {
		var mark struct {
			Type string `json:"type"`
			TTL  string `json:"ttl"`
		}
		if kitutil.Unmarshal(native, &mark) == nil && mark.Type == "ephemeral" && (mark.TTL == "" || mark.TTL == "5m" || mark.TTL == "1h") {
			return native
		}
	}
	if len(breakpoint) > 0 {
		var point struct {
			Mode string `json:"mode"`
		}
		if kitutil.Unmarshal(breakpoint, &point) == nil && point.Mode == "explicit" {
			return json.RawMessage(`{"type":"ephemeral"}`)
		}
	}
	return nil
}

// BlockCacheControl reads a decoded OpenAI content part without changing the
// original map. The same request may be retried on a different channel.
func BlockCacheControl(block map[string]any) json.RawMessage {
	var native, point json.RawMessage
	if v := block["cache_control"]; v != nil {
		native, _ = kitutil.Marshal(v)
	}
	if v := block["prompt_cache_breakpoint"]; v != nil {
		point, _ = kitutil.Marshal(v)
	}
	return CacheControl(native, point)
}

// LimitCacheBreakpoints runs after tool attachment and history normalization.
// Only blocks that will actually be sent spend one of Claude's four slots.
func LimitCacheBreakpoints(req *dto.ClaudeRequest) []types.ConversionDiagnostic {
	const limit = 4
	count := 0
	keep := func(control *json.RawMessage) {
		if len(*control) == 0 {
			return
		}
		count++
		if count > limit {
			*control = nil
		}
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
	if count <= limit {
		return nil
	}
	return []types.ConversionDiagnostic{{
		Code: "cache_breakpoint_limit", Path: "cache_control",
		Message:  "Claude accepts four cache breakpoints; later breakpoints were omitted",
		Severity: types.ConversionDiagnosticWarning,
	}}
}
