package helper

import (
	"bytes"
	"errors"
	"fmt"
	"hash/fnv"
	"strconv"

	rootcommon "github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	hostreasoning "github.com/QuantumNous/new-api/setting/reasoning"
	"github.com/gin-gonic/gin"
)

// selectCandidate deterministically picks one upstream model name from candidates.
//
// The choice is FNV-1a 64 of "token_id:user_id:using_group" modulo the candidate
// count. Given the same identity, the same candidate list and order, and the same
// configuration, concurrent requests and process restarts select the same
// candidate. This is token-level stickiness: it keeps one token's upstream model
// name stable, but it does not guarantee upstream cache hits in every case -
// adding/removing/reordering candidates or a different token may select a
// different upstream model name, while a hash collision makes different
// identities select the same candidate.
func selectCandidate(info *relaycommon.RelayInfo, candidates []string) string {
	if len(candidates) == 1 {
		return candidates[0]
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(strconv.Itoa(info.TokenId) + ":" + strconv.Itoa(info.UserId) + ":" + info.UsingGroup))
	return candidates[h.Sum64()%uint64(len(candidates))]
}

// foldMappingValue collapses one model_mapping value into a single upstream
// model name:
//   - string value: kept as-is (an empty string keeps the legacy "no mapping"
//     behavior);
//   - array value: decoded into string candidates and one candidate is selected
//     deterministically for this request identity; an empty array or an array
//     whose items are all empty strings means "no mapping";
//   - anything else (non-string array items, numbers, objects, null, ...) is
//     rejected so the caller can surface unmarshal_model_mapping_failed.
func foldMappingValue(info *relaycommon.RelayInfo, raw rootcommon.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", false
	}
	switch trimmed[0] {
	case '"':
		var value string
		if err := rootcommon.Unmarshal(raw, &value); err != nil {
			return "", false
		}
		return value, true
	case '[':
		var items []rootcommon.RawMessage
		if err := rootcommon.Unmarshal(raw, &items); err != nil {
			return "", false
		}
		candidates := make([]string, 0, len(items))
		for _, item := range items {
			// Only JSON strings are valid candidates. Decoding straight into a
			// Go string would silently accept JSON null as "" (and then drop it),
			// so check the JSON token type first.
			trimmedItem := bytes.TrimSpace(item)
			if len(trimmedItem) == 0 || trimmedItem[0] != '"' {
				return "", false
			}
			var candidate string
			if err := rootcommon.Unmarshal(item, &candidate); err != nil {
				return "", false
			}
			if candidate != "" {
				candidates = append(candidates, candidate)
			}
		}
		if len(candidates) == 0 {
			return "", true
		}
		return selectCandidate(info, candidates), true
	default:
		return "", false
	}
}

func ModelMappedHelper(c *gin.Context, info *relaycommon.RelayInfo, request dto.Request) error {
	if info.ChannelMeta == nil {
		info.ChannelMeta = &relaycommon.ChannelMeta{}
	}

	// map model name
	modelMapping := c.GetString("model_mapping")
	if modelMapping != "" && modelMapping != "{}" {
		rawMap := make(map[string]rootcommon.RawMessage)
		if err := rootcommon.Unmarshal([]byte(modelMapping), &rawMap); err != nil {
			return fmt.Errorf("unmarshal_model_mapping_failed")
		}

		// Fold every value into a single upstream model name: string values stay
		// as-is, array values collapse to one deterministically-selected candidate.
		// Empty / all-empty results mean "no mapping" and are left out, so the
		// existing base-model fallback below still applies.
		modelMap := make(map[string]string, len(rawMap))
		for key, raw := range rawMap {
			folded, ok := foldMappingValue(info, raw)
			if !ok {
				return fmt.Errorf("unmarshal_model_mapping_failed")
			}
			if folded == "" {
				continue
			}
			modelMap[key] = folded
		}

		// 支持链式模型重定向，最终使用链尾的模型
		currentModel := info.OriginModelName
		visitedModels := map[string]bool{
			currentModel: true,
		}
		for {
			mappedModel, exists := modelMap[currentModel]
			baseModel := hostreasoning.BaseModelName(currentModel)
			if (!exists || mappedModel == "") && baseModel != currentModel {
				mappedModel, exists = modelMap[baseModel]
			}
			if exists && mappedModel != "" {
				// 模型重定向循环检测，避免无限循环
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
			} else {
				break
			}
		}
		if info.IsModelMapped {
			info.UpstreamModelName = currentModel
		}
	}

	if request != nil {
		request.SetModelName(info.UpstreamModelName)
	}
	return nil
}
