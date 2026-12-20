package model

import (
	"bytes"
	"errors"
	"slices"

	"github.com/QuantumNous/new-api/common"
	hostreasoning "github.com/QuantumNous/new-api/setting/reasoning"
)

// ParseModelMappingTargets decodes a channel model_mapping document into the
// possible upstream names for each request name. A string value yields one
// target; a candidate array yields every non-empty string item in order.
// Values that are neither a string nor an array of strings are rejected, like
// the relay does when it resolves the mapping.
func ParseModelMappingTargets(mappingJSON string) (map[string][]string, error) {
	rawMap := make(map[string]common.RawMessage)
	if err := common.UnmarshalJsonStr(mappingJSON, &rawMap); err != nil {
		return nil, err
	}
	targets := make(map[string][]string, len(rawMap))
	for key, raw := range rawMap {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 {
			return nil, errors.New("model_mapping value is empty")
		}
		switch trimmed[0] {
		case '"':
			var value string
			if err := common.Unmarshal(raw, &value); err != nil {
				return nil, err
			}
			if value != "" {
				targets[key] = []string{value}
			}
		case '[':
			var items []common.RawMessage
			if err := common.Unmarshal(raw, &items); err != nil {
				return nil, err
			}
			candidates := make([]string, 0, len(items))
			for _, item := range items {
				trimmedItem := bytes.TrimSpace(item)
				if len(trimmedItem) == 0 || trimmedItem[0] != '"' {
					return nil, errors.New("model_mapping array items must be strings")
				}
				var candidate string
				if err := common.Unmarshal(item, &candidate); err != nil {
					return nil, err
				}
				if candidate != "" {
					candidates = append(candidates, candidate)
				}
			}
			if len(candidates) > 0 {
				targets[key] = candidates
			}
		default:
			return nil, errors.New("model_mapping values must be strings or string arrays")
		}
	}
	return targets, nil
}

// resolveModelMappingUpstreams returns every upstream model name reachable from
// start through any candidate selection. It mirrors the relay chain walk: a
// name without a mapping falls back to its base model's mapping, a self-map
// stops at the current name, and a cycle on any reachable path reports cyclic.
func resolveModelMappingUpstreams(targets map[string][]string, start string) ([]string, bool) {
	var upstreams []string
	completed := make(map[string]bool)
	var walk func(current string, path map[string]bool) bool
	walk = func(current string, path map[string]bool) bool {
		if completed[current] {
			return false
		}
		candidates := targets[current]
		if len(candidates) == 0 {
			if base := hostreasoning.BaseModelName(current); base != current {
				candidates = targets[base]
			}
		}
		if len(candidates) == 0 {
			if current != start && !slices.Contains(upstreams, current) {
				upstreams = append(upstreams, current)
			}
			completed[current] = true
			return false
		}
		for _, candidate := range candidates {
			if candidate == current {
				if current != start && !slices.Contains(upstreams, current) {
					upstreams = append(upstreams, current)
				}
				continue
			}
			if path[candidate] {
				return true
			}
			if completed[candidate] {
				continue
			}
			path[candidate] = true
			if walk(candidate, path) {
				return true
			}
			delete(path, candidate)
		}
		completed[current] = true
		return false
	}
	return upstreams, walk(start, map[string]bool{start: true})
}
