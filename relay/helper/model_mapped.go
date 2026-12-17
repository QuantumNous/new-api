package helper

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	hostreasoning "github.com/QuantumNous/new-api/setting/reasoning"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// matchWildcard checks if modelName matches the pattern with wildcard support.
//
// Supported patterns:
//   - Exact match: "gpt-4" matches only "gpt-4"
//   - Universal wildcard: "*" matches any model name
//   - Prefix wildcard: "gpt-*" matches "gpt-4", "gpt-4-turbo", etc.
//   - Suffix wildcard: "*-turbo" matches "gpt-4-turbo", "claude-turbo", etc.
//   - Contains wildcard: "*deepseek*" matches any name containing "deepseek"
//
// If pattern contains no "*", it degrades to exact string equality.
func matchWildcard(pattern, modelName string) bool {
	if pattern == modelName {
		return true
	}

	if !strings.Contains(pattern, "*") {
		return false
	}

	if pattern == "*" {
		return true
	}

	if strings.HasPrefix(pattern, "*") && strings.HasSuffix(pattern, "*") && len(pattern) > 2 {
		// *contains* pattern (e.g., *deepseek*)
		middle := pattern[1 : len(pattern)-1]
		return strings.Contains(modelName, middle)
	} else if strings.HasPrefix(pattern, "*") {
		// *suffix pattern
		suffix := pattern[1:]
		return strings.HasSuffix(modelName, suffix)
	} else if strings.HasSuffix(pattern, "*") {
		// prefix* pattern
		prefix := pattern[:len(pattern)-1]
		return strings.HasPrefix(modelName, prefix)
	}

	return false
}

// applyWildcardReplacement handles "*" replacement in the target model name.
//
// If target contains "*", it is replaced with the matched portion from the
// source model name. This enables dynamic transformations such as:
//   - "Pro/*": "*" transforms "Pro/deepseek-ai/DeepSeek-R1" to "deepseek-ai/DeepSeek-R1"
//   - "*-preview": "*-stable" transforms "gpt-4-preview" to "gpt-4-stable"
//
// If target has no "*", it is returned unchanged.
func applyWildcardReplacement(pattern, modelName, target string) string {
	if !strings.Contains(target, "*") {
		return target
	}

	var matchedPart string
	switch {
	case pattern == "*":
		matchedPart = modelName
	case strings.HasPrefix(pattern, "*") && strings.HasSuffix(pattern, "*") && len(pattern) > 2:
		matchedPart = modelName
	case strings.HasPrefix(pattern, "*"):
		suffix := pattern[1:]
		matchedPart = strings.TrimSuffix(modelName, suffix)
	case strings.HasSuffix(pattern, "*"):
		prefix := pattern[:len(pattern)-1]
		matchedPart = strings.TrimPrefix(modelName, prefix)
	}

	return strings.Replace(target, "*", matchedPart, 1)
}

// findMappedModel looks up the mapped model name using order-preserving pattern matching.
//
// Rules:
//  1. Exact matches are checked first (highest priority).
//  2. Wildcard patterns are matched in JSON key order; the first match wins,
//     giving users control over priority by ordering their configuration.
//  3. Array-valued entries are skipped here (handled by tryArrayMapping).
//
// Returns the mapped model name (with wildcard replacements applied) and whether a match was found.
func findMappedModel(jsonStr string, modelName string) (string, bool) {
	result := gjson.Parse(jsonStr)
	var matchedPattern, matchedTarget string
	var exactMatchTarget string
	exactMatchFound := false

	result.ForEach(func(key, value gjson.Result) bool {
		pattern := key.String()

		// Skip array values (handled by tryArrayMapping).
		if value.Type != gjson.String {
			return true
		}

		target := value.String()
		if target == "" {
			return true
		}

		// Exact match: record it but keep scanning (wildcards still collected,
		// though exact always wins at the end).
		if pattern == modelName && !exactMatchFound {
			exactMatchTarget = target
			exactMatchFound = true
			return true
		}

		// Wildcard: first match in JSON order wins.
		if strings.Contains(pattern, "*") && matchedPattern == "" {
			if matchWildcard(pattern, modelName) {
				matchedPattern = pattern
				matchedTarget = target
			}
		}

		return true
	})

	if exactMatchFound {
		return exactMatchTarget, true
	}
	if matchedPattern != "" {
		return applyWildcardReplacement(matchedPattern, modelName, matchedTarget), true
	}
	return "", false
}

// tryArrayMapping implements one-to-many (array) mapping: a unified model name
// maps to a list of candidate upstream model names, and one candidate is picked
// at random per request.
//
// Format: {"DeepSeek-R1": ["Pro/deepseek-ai/DeepSeek-R1", "deepseek-ai/DeepSeek-R1"]}
//
// Requesting "DeepSeek-R1" (exact) or a name matching a wildcard key picks a
// random candidate as the upstream model name. If the picked candidate contains
// "*", wildcard replacement from the matched key is applied.
//
// Returns true when a match was found and info was updated.
func tryArrayMapping(jsonStr string, info *relaycommon.RelayInfo) bool {
	if info.ChannelMeta == nil {
		info.ChannelMeta = &relaycommon.ChannelMeta{}
	}
	origin := info.OriginModelName
	matched := false

	gjson.Parse(jsonStr).ForEach(func(key, value gjson.Result) bool {
		if !value.IsArray() {
			return true
		}

		target := key.String()
		if target == "" {
			return true
		}

		// The unified name (key) must match the requested model name,
		// either exactly or via wildcard.
		if target != origin && !matchWildcard(target, origin) {
			return true
		}

		// Collect candidate upstream model names.
		var candidates []string
		value.ForEach(func(_, item gjson.Result) bool {
			s := item.String()
			if s != "" {
				candidates = append(candidates, s)
			}
			return true
		})

		if len(candidates) == 0 {
			return true
		}

		picked := candidates[rand.IntN(len(candidates))]
		info.UpstreamModelName = applyWildcardReplacement(target, origin, picked)
		info.IsModelMapped = true
		matched = true
		return false
	})

	return matched
}

// resolveChainMapping resolves chain mappings (A→B→C) with cycle detection.
//
// It follows the mapping chain until no further mapping is found or a cycle is
// detected. String-valued mappings only; array entries are handled elsewhere.
// Falls back to the base model name (e.g. "gpt-4-0125" → "gpt-4") when the exact
// model name has no mapping, preserving the legacy base-model matching behavior.
func resolveChainMapping(jsonStr string, info *relaycommon.RelayInfo) error {
	if info.ChannelMeta == nil {
		info.ChannelMeta = &relaycommon.ChannelMeta{}
	}
	currentModel := info.OriginModelName
	visitedModels := map[string]bool{currentModel: true}

	for {
		mappedModel, found := findMappedModel(jsonStr, currentModel)

		// Base-model fallback: try the base name when the exact name is unmapped.
		baseModel := hostreasoning.BaseModelName(currentModel)
		if !found && baseModel != currentModel {
			mappedModel, found = findMappedModel(jsonStr, baseModel)
		}

		if !found || mappedModel == "" {
			break
		}

		// Cycle detection.
		if visitedModels[mappedModel] {
			if mappedModel == currentModel {
				if currentModel == info.OriginModelName {
					info.IsModelMapped = false
					return nil
				}
				info.IsModelMapped = true
				break
			}
			return errors.New("model_mapping_contains_cycle")
		}

		visitedModels[mappedModel] = true
		currentModel = mappedModel
		info.IsModelMapped = true
	}

	if info.IsModelMapped {
		info.UpstreamModelName = currentModel
	}
	return nil
}

// ModelMappedHelper processes model name mapping for API requests.
//
// It supports, in order:
//  1. One-to-many (array) mapping: {"DeepSeek-R1": ["cand1", "cand2"]} — picks a
//     random candidate when the unified name is requested.
//  2. Chain mapping with cycle detection: A→B→C, including base-model fallback.
//  3. Wildcard patterns and replacements: "Pro/*": "*".
//
// String-valued mappings behave exactly as before (backward compatible).
func ModelMappedHelper(c *gin.Context, info *relaycommon.RelayInfo, request dto.Request) error {
	if info.ChannelMeta == nil {
		info.ChannelMeta = &relaycommon.ChannelMeta{}
	}

	modelMapping := c.GetString("model_mapping")
	if modelMapping == "" || modelMapping == "{}" {
		if request != nil {
			request.SetModelName(info.UpstreamModelName)
		}
		return nil
	}

	// Validate JSON before parsing.
	if !gjson.Valid(modelMapping) {
		return fmt.Errorf("unmarshal_model_mapping_failed")
	}

	// Phase 1: one-to-many array mapping (request unified name → random candidate).
	if tryArrayMapping(modelMapping, info) {
		if request != nil {
			request.SetModelName(info.UpstreamModelName)
		}
		return nil
	}

	// Phase 2: chain mapping with cycle detection + base-model fallback.
	if err := resolveChainMapping(modelMapping, info); err != nil {
		return err
	}

	if request != nil {
		request.SetModelName(info.UpstreamModelName)
	}
	return nil
}
