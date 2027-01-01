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
	source, err := generationOptions(raw)
	if err != nil {
		return nil, err
	}
	options, err := parseCacheHints(source)
	if err != nil {
		return nil, err
	}
	var from types.RelayFormat = types.RelayFormatOpenAIResponses
	if target == types.RelayFormatOpenAIResponses {
		from = types.RelayFormatOpenAI
	}
	var loss Prefix
	if options.ComparisonResponseID != "" && target != types.RelayFormatOpenAIResponses {
		loss.Lose("cache_comparison_unsupported", "prompt_cache_options.comparison_response_id", "The target cannot provide prompt cache diagnostics")
		options.ComparisonResponseID = ""
	}
	// Native Chat supports 12h on parts, not at request level.
	if options.TTL == "12h" && target != types.RelayFormatOpenAIResponses {
		opts := convmeta.OptionsOf(info)
		if target != types.RelayFormatOpenAI || (!opts.OpenRouterDialect && !opts.ChatCacheTTL12h) {
			loss.Lose("cache_ttl_unsupported", "prompt_cache_options.ttl", "The target cannot preserve the requested cache lifetime")
			options.TTL = ""
		}
	}
	// Claude and Gemini have always ignored validated Chat mode and 30m
	// settings. Keep those requests working under strict policy as well.
	if err := loss.Check(ctx, info, from, target); err != nil {
		return nil, err
	}
	toOpenAI := target == types.RelayFormatOpenAI || target == types.RelayFormatOpenAIResponses
	if !toOpenAI || options == (cacheHints{}) {
		return nil, nil
	}
	return kitutil.Marshal(options)
}

// CanOmitOptions leaves unknown extensions intact on same-protocol requests.
// Prewarming is an operation, not a hint. Reject it before considering loss.
func CanOmitOptions(raw json.RawMessage) (bool, error) {
	source, err := generationOptions(raw)
	if err != nil {
		return false, err
	}
	_, err = parseCacheHints(source)
	return err == nil, nil
}

// Decode once so the effective prewarm flag follows the same last-key-wins
// semantics as every other option, including after parameter overrides.
func generationOptions(raw json.RawMessage) (map[string]json.RawMessage, error) {
	var source map[string]json.RawMessage
	if err := kitutil.Unmarshal(raw, &source); err != nil {
		return nil, invalidOption("prompt_cache_options", "expected an object")
	}
	if value, ok := source["prewarm"]; ok {
		var prewarm *bool
		if kitutil.Unmarshal(value, &prewarm) != nil || prewarm == nil {
			return nil, invalidOption("prompt_cache_options.prewarm", "expected a boolean")
		}
		if *prewarm {
			return nil, invalidOption("prompt_cache_options.prewarm", "prewarming cannot be converted to a generation request")
		}
		delete(source, "prewarm")
	}
	return source, nil
}

type cacheHints struct {
	Mode                 string `json:"mode,omitempty"`
	TTL                  string `json:"ttl,omitempty"`
	ComparisonResponseID string `json:"comparison_response_id,omitempty"`
}

func parseCacheHints(source map[string]json.RawMessage) (cacheHints, error) {
	var options cacheHints
	for _, key := range slices.Sorted(maps.Keys(source)) {
		value := source[key]
		path := "prompt_cache_options." + key
		switch key {
		case "mode":
			if kitutil.Unmarshal(value, &options.Mode) != nil || (options.Mode != "implicit" && options.Mode != "explicit") {
				return cacheHints{}, invalidOption(path, "expected implicit or explicit")
			}
		case "ttl":
			if kitutil.Unmarshal(value, &options.TTL) != nil || (options.TTL != "30m" && options.TTL != "12h") {
				return cacheHints{}, invalidOption(path, "expected 30m or 12h")
			}
		case "comparison_response_id":
			if kitutil.GetJsonType(value) == "null" {
				continue
			}
			if kitutil.Unmarshal(value, &options.ComparisonResponseID) != nil || strings.TrimSpace(options.ComparisonResponseID) == "" {
				return cacheHints{}, invalidOption(path, "expected a response ID")
			}
		default:
			return cacheHints{}, invalidOption("prompt_cache_options", fmt.Sprintf("unsupported field %q", key))
		}
	}
	return options, nil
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
