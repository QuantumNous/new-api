package oaicache

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
)

// ConvertOptions distinguishes optional cache settings from requests that
// suppress generation. Only Chat and Responses can carry the options object.
func ConvertOptions(ctx context.Context, info convmeta.Meta, target types.RelayFormat, raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var source map[string]json.RawMessage
	if err := kitutil.Unmarshal(raw, &source); err != nil {
		return nil, invalidOption("prompt_cache_options", "expected an object")
	}

	var from types.RelayFormat = types.RelayFormatOpenAIResponses
	if target == types.RelayFormatOpenAIResponses {
		from = types.RelayFormatOpenAI
	}
	// Claude and Gemini have always ignored validated Chat mode and 30m
	// settings. Keep those requests working under strict policy as well.
	toOpenAI := target == types.RelayFormatOpenAI || target == types.RelayFormatOpenAIResponses
	var loss Prefix
	var options struct {
		Mode                 string `json:"mode,omitempty"`
		TTL                  string `json:"ttl,omitempty"`
		ComparisonResponseID string `json:"comparison_response_id,omitempty"`
	}
	for _, key := range slices.Sorted(maps.Keys(source)) {
		value := source[key]
		path := "prompt_cache_options." + key
		switch key {
		case "mode":
			var mode string
			if kitutil.Unmarshal(value, &mode) != nil || (mode != "implicit" && mode != "explicit") {
				return nil, invalidOption(path, "expected implicit or explicit")
			}
			if toOpenAI {
				options.Mode = mode
			}
		case "ttl":
			var ttl string
			if kitutil.Unmarshal(value, &ttl) != nil || (ttl != "30m" && ttl != "12h") {
				return nil, invalidOption(path, "expected 30m or 12h")
			}
			// Native Chat supports 12h on parts, not at request level.
			opts := convmeta.OptionsOf(info)
			longTTL := target == types.RelayFormatOpenAIResponses ||
				target == types.RelayFormatOpenAI && (opts.OpenRouterDialect || opts.ChatCacheTTL12h)
			if ttl == "12h" && !longTTL {
				loss.Lose("cache_ttl_unsupported", path, "The target cannot preserve the requested cache lifetime")
			} else if toOpenAI {
				options.TTL = ttl
			}
		case "prewarm":
			var prewarm *bool
			if kitutil.Unmarshal(value, &prewarm) != nil || prewarm == nil {
				return nil, invalidOption(path, "expected a boolean")
			}
			if *prewarm {
				return nil, invalidOption(path, "prewarming cannot be converted to a generation request")
			}
		case "comparison_response_id":
			if kitutil.GetJsonType(value) == "null" {
				continue
			}
			var id string
			if kitutil.Unmarshal(value, &id) != nil || strings.TrimSpace(id) == "" {
				return nil, invalidOption(path, "expected a response ID")
			}
			if target == types.RelayFormatOpenAIResponses {
				options.ComparisonResponseID = id
			} else {
				loss.Lose("cache_comparison_unsupported", path, "The target cannot provide prompt cache diagnostics")
			}
		default:
			return nil, invalidOption("prompt_cache_options", fmt.Sprintf("unsupported field %q", key))
		}
	}
	if err := loss.Check(ctx, info, from, target); err != nil {
		return nil, err
	}
	if options.Mode == "" && options.TTL == "" && options.ComparisonResponseID == "" {
		return nil, nil
	}
	return kitutil.Marshal(options)
}

func invalidOption(path, reason string) error {
	return &types.ConversionLossError{Diagnostics: []types.ConversionDiagnostic{{
		Code: "invalid_cache_option", Path: path, Message: reason, Severity: types.ConversionDiagnosticError,
	}}}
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
