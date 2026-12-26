package oaicache

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
)

func OptionsToResponses(raw json.RawMessage) (json.RawMessage, error) {
	return convertOptions(raw, "responses")
}

// OptionsFromResponses checks execution semantics before any conversion
// away from Responses. Prewarming must never become a generation request.
func OptionsFromResponses(raw json.RawMessage) (json.RawMessage, error) {
	return convertOptions(raw, "chat")
}

// convertOptions maps only request-level settings that both endpoints can express.
func convertOptions(raw json.RawMessage, target string) (json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, nil
	}

	var source map[string]json.RawMessage
	if err := kitutil.Unmarshal(raw, &source); err != nil {
		return nil, fmt.Errorf("invalid prompt_cache_options: %w", err)
	}
	var options struct {
		Mode string `json:"mode,omitempty"`
		TTL  string `json:"ttl,omitempty"`
	}
	for _, key := range slices.Sorted(maps.Keys(source)) {
		value := source[key]
		switch key {
		case "mode":
			if err := kitutil.Unmarshal(value, &options.Mode); err != nil {
				return nil, fmt.Errorf("invalid prompt_cache_options.mode: %w", err)
			}
			if options.Mode != "implicit" && options.Mode != "explicit" {
				return nil, fmt.Errorf("invalid prompt_cache_options.mode: expected implicit or explicit")
			}
		case "ttl":
			if err := kitutil.Unmarshal(value, &options.TTL); err != nil {
				return nil, fmt.Errorf("invalid prompt_cache_options.ttl: %w", err)
			}
			if options.TTL == "12h" && target != "responses" {
				return nil, fmt.Errorf("conversion from Responses does not support prompt_cache_options.ttl=12h")
			}
			if options.TTL != "30m" {
				return nil, fmt.Errorf("invalid prompt_cache_options.ttl: expected 30m")
			}
		case "prewarm":
			if target == "responses" {
				return nil, fmt.Errorf("invalid chat prompt_cache_options: unsupported field %q", key)
			}
			var prewarm *bool
			if err := kitutil.Unmarshal(value, &prewarm); err != nil {
				return nil, fmt.Errorf("invalid prompt_cache_options.prewarm: %w", err)
			}
			if prewarm == nil {
				return nil, fmt.Errorf("invalid prompt_cache_options.prewarm: expected a boolean")
			}
			// true suppresses generation; dropping it would generate a response.
			if *prewarm {
				return nil, fmt.Errorf("conversion from Responses does not support prompt_cache_options.prewarm")
			}
		case "comparison_response_id":
			if target == "responses" {
				return nil, fmt.Errorf("invalid chat prompt_cache_options: unsupported field %q", key)
			}
			if kitutil.GetJsonType(value) != "null" {
				return nil, fmt.Errorf("conversion from Responses does not support prompt_cache_options.comparison_response_id")
			}
		default:
			return nil, fmt.Errorf("invalid prompt_cache_options: unsupported field %q", key)
		}
	}
	if options.Mode == "" && options.TTL == "" {
		return nil, nil
	}
	return kitutil.Marshal(options)
}

// BreakpointIndex returns the index of the first block with a cache breakpoint,
// or -1. Part types can narrow the search in arrays that also carry plain JSON.
func BreakpointIndex(content any, partTypes ...string) int {
	hasBreakpoint := func(part map[string]any) bool {
		if part["prompt_cache_breakpoint"] == nil {
			return false
		}
		partType, _ := part["type"].(string)
		return len(partTypes) == 0 || slices.Contains(partTypes, strings.TrimSpace(partType))
	}
	switch parts := content.(type) {
	case []dto.MediaContent:
		return slices.IndexFunc(parts, func(part dto.MediaContent) bool { return len(part.PromptCacheBreakpoint) > 0 })
	case []any:
		return slices.IndexFunc(parts, func(value any) bool {
			if media, ok := value.(dto.MediaContent); ok {
				return len(media.PromptCacheBreakpoint) > 0
			}
			part, _ := value.(map[string]any)
			return hasBreakpoint(part)
		})
	case []map[string]any:
		return slices.IndexFunc(parts, hasBreakpoint)
	default:
		return -1
	}
}

// ValidateBreakpoint is shared by both OpenAI endpoints. Unlike the Chat
// request-level option, an individual content part may carry a 12h TTL.
func ValidateBreakpoint(value any, path string) error {
	point, err := kitutil.Any2Type[map[string]any](value)
	if err != nil || point["mode"] != "explicit" {
		return InvalidBreakpoint(path+".prompt_cache_breakpoint.mode", "expected explicit")
	}
	if ttl, ok := point["ttl"]; ok && ttl != "30m" && ttl != "12h" {
		return InvalidBreakpoint(path+".prompt_cache_breakpoint.ttl", "expected 30m or 12h")
	}
	for key := range point {
		if key != "mode" && key != "ttl" {
			return InvalidBreakpoint(path+".prompt_cache_breakpoint", "unsupported field, only mode and ttl are accepted")
		}
	}
	return nil
}

// InvalidBreakpoint is always a request error. Dropping the invalid input
// would silently replace the caller's settings with the target defaults.
func InvalidBreakpoint(path, reason string) error {
	return &types.ConversionLossError{Diagnostics: []types.ConversionDiagnostic{{
		Code: "invalid_cache_breakpoint", Path: path, Message: reason, Severity: types.ConversionDiagnosticError,
	}}}
}
