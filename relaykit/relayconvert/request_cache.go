package relayconvert

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/MoeForge/moego/ojson"
	oaichat "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/oai_chat"
	oairesponses "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/oai_responses"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/internal/oaicache"
	"github.com/QuantumNous/new-api/relaykit/types"
)

// OpenAIPromptCacheHintPaths identifies optional cache fields on the final
// Chat or Responses body. Only downgrade a cache configuration we understand
// in full. Keys and retention are independent of explicit breakpoints.
func OpenAIPromptCacheHintPaths(body []byte, format types.RelayFormat) ([]string, error) {
	var root string
	switch format {
	case types.RelayFormatOpenAI:
		root = "messages"
	case types.RelayFormatOpenAIResponses:
		root = "input"
	default:
		return nil, nil
	}

	var paths []string
	if options := ojson.GetBytesNoCopy(body, "prompt_cache_options"); options.Exists() {
		if _, err := oaicache.ConvertOptions(context.Background(), nil, format, json.RawMessage(options.Raw)); err != nil {
			// Never turn a prewarm into a generation. Otherwise leave unknown
			// extensions to the upstream, as same-protocol forwarding always did.
			if options.Get("prewarm").Bool() {
				return nil, err
			}
			return nil, nil
		}
		paths = append(paths, "prompt_cache_options")
	}
	if !bytes.Contains(body, []byte("prompt_cache_breakpoint")) && !bytes.Contains(body, []byte(`\u`)) {
		return paths, nil
	}
	items := ojson.GetBytesNoCopy(body, root)
	if !items.IsArray() {
		return paths, nil
	}
	for i, item := range items.All() {
		field := "content"
		if format == types.RelayFormatOpenAIResponses {
			if mark := item.Get("prompt_cache_breakpoint"); mark.Exists() {
				path := fmt.Sprintf("input.%d", i.Int())
				if err := oaicache.ValidateBreakpoint(json.RawMessage(mark.Raw), path); err != nil {
					return nil, nil
				}
				paths = append(paths, path+".prompt_cache_breakpoint")
			}
			field = oairesponses.CachePartField(item.Get("type").String())
			if field == "" {
				continue
			}
		}
		parts := item.Get(field)
		if !parts.IsArray() {
			continue
		}
		if format == types.RelayFormatOpenAI {
			role := strings.TrimSpace(item.Get("role").String())
			if (role == "tool" || role == "function") && !oaichat.IsToolContent(parts.Value()) {
				continue
			}
		}
		for j, part := range parts.All() {
			mark := part.Get("prompt_cache_breakpoint")
			if !mark.Exists() {
				continue
			}
			if field == "output" && !oairesponses.IsToolOutputPart(part.Get("type").String()) {
				continue
			}
			path := fmt.Sprintf("%s.%d.%s.%d", root, i.Int(), field, j.Int())
			if err := oaicache.ValidateBreakpoint(json.RawMessage(mark.Raw), path); err != nil {
				return nil, nil
			}
			paths = append(paths, path+".prompt_cache_breakpoint")
		}
	}
	return paths, nil
}
