package openai

import (
	"strings"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/MoeForge/moego/ojson"
)

const decimalDigits = "0123456789"

// responsesWebSearchRequests reads the web search request count an OpenAI
// Responses body reports in tool_usage.web_search.num_requests (terminal
// stream frames carry it under response.tool_usage). A missing, non-numeric,
// negative or fractional count proves nothing and returns ok=false, which
// leaves the per-item web_search_call count in place.
func responsesWebSearchRequests(raw []byte) (int, bool) {
	count := ojson.GetBytes(raw, "tool_usage.web_search.num_requests")
	if !count.Exists() {
		count = ojson.GetBytes(raw, "response.tool_usage.web_search.num_requests")
	}
	if count.Type != ojson.Number {
		return 0, false
	}
	return billableCountFromJSONNumber(strings.TrimSpace(count.Raw))
}

// billableCountFromJSONNumber reads a JSON number literal as an exact whole
// tool count without float rounding or exponent expansion, in time linear in
// the literal: 9999.9999999999999 and 1e-400 are fractional, not 10000 and 0,
// and 1e100000000 costs no more than 1e5. A negative, fractional or malformed
// literal returns ok=false; zero in any spelling is 0. A count above
// MaxBillableToolCallCount, however large its exponent, comes back as
// MaxBillableToolCallCount+1, which fits in an int and still reaches the
// settlement clamp and its warning.
func billableCountFromJSONNumber(literal string) (int, bool) {
	negative := false
	if rest, ok := strings.CutPrefix(literal, "-"); ok {
		negative, literal = true, rest
	}
	mantissa, exponent, hasExponent := literal, "", false
	if i := strings.IndexAny(literal, "eE"); i >= 0 {
		mantissa, exponent, hasExponent = literal[:i], literal[i+1:], true
	}
	intPart, fracPart, hasFraction := strings.Cut(mantissa, ".")
	if intPart == "" || strings.Trim(intPart, decimalDigits) != "" ||
		(hasFraction && (fracPart == "" || strings.Trim(fracPart, decimalDigits) != "")) {
		return 0, false
	}
	exponentNegative := false
	if hasExponent {
		if rest, ok := strings.CutPrefix(exponent, "-"); ok {
			exponentNegative, exponent = true, rest
		} else {
			exponent = strings.TrimPrefix(exponent, "+")
		}
		if exponent == "" || strings.Trim(exponent, decimalDigits) != "" {
			return 0, false
		}
	}

	digits := strings.TrimLeft(intPart+fracPart, "0")
	if digits == "" {
		return 0, true
	}
	if negative {
		return 0, false
	}
	significant := strings.TrimRight(digits, "0")

	// The exponent saturates far beyond any literal length, so the sum
	// below cannot overflow and keeps its sign.
	const exponentLimit = int64(1) << 40
	var exp int64
	for _, d := range exponent {
		exp = min(exp*10+int64(d-'0'), exponentLimit)
	}
	if exponentNegative {
		exp = -exp
	}
	// Power of ten of the last significant digit.
	scale := exp + int64(len(digits)-len(significant)) - int64(len(fracPart))
	if scale < 0 {
		return 0, false
	}

	value := int64(0)
	for _, d := range significant {
		value = value*10 + int64(d-'0')
		if value > relaycommon.MaxBillableToolCallCount {
			return relaycommon.MaxBillableToolCallCount + 1, true
		}
	}
	// value is at least 1, so this loop ends within a few iterations.
	for range scale {
		value *= 10
		if value > relaycommon.MaxBillableToolCallCount {
			return relaycommon.MaxBillableToolCallCount + 1, true
		}
	}
	return int(value), true
}

// azureResponsesToolUsage bills Azure Responses web search by the Bing request
// count the service reports (tool_usage.web_search.num_requests, $14 per 1,000
// transactions) under its own key, and silences the web_search_call items:
// Azure documents "Use tool_usage.web_search.num_requests" rather than
// counting web_search_call. Settlement applies MaxBillableToolCallCount.
func azureResponsesToolUsage(raw []byte) map[string]int {
	count, ok := responsesWebSearchRequests(raw)
	if !ok {
		return nil
	}
	return map[string]int{
		"bing_web_search":               count,
		dto.BuildInToolWebSearch:        0,
		dto.BuildInToolWebSearchPreview: 0,
	}
}

// openAIResponsesToolUsage bills OpenAI Responses web search by
// tool_usage.web_search.num_requests, the count of search calls OpenAI
// charges; open_page and find_in_page actions are not in it. The count goes
// to the web search key the request bills under and zeroes the other OpenAI
// web search key when the request has one, so one surcharge row remains. The
// other key is not created, which keeps the key choice stable when a stream
// carries more than one terminal frame.
func openAIResponsesToolUsage(info *relaycommon.RelayInfo) func(raw []byte) map[string]int {
	return func(raw []byte) map[string]int {
		count, ok := responsesWebSearchRequests(raw)
		if !ok {
			return nil
		}
		key := info.WebSearchToolKey()
		counts := map[string]int{key: count}
		for _, other := range []string{dto.BuildInToolWebSearch, dto.BuildInToolWebSearchPreview} {
			if _, declared := info.ResponsesUsageInfo.BuiltInTools[other]; declared && other != key {
				counts[other] = 0
			}
		}
		return counts
	}
}
