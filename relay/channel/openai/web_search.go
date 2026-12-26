package openai

import (
	"strconv"
	"strings"

	"github.com/MoeForge/moego/ojson"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// Only a reported whole count overrides output items. A reported zero is final.
func responsesWebSearchUsage(key string) func([]byte) map[string]int {
	return func(raw []byte) map[string]int {
		count := ojson.GetBytes(raw, "tool_usage.web_search.num_requests")
		if !count.Exists() {
			count = ojson.GetBytes(raw, "response.tool_usage.web_search.num_requests")
		}
		if count.Type != ojson.Number {
			return nil
		}
		n, ok := webSearchCount(count.Raw)
		if !ok {
			return nil
		}
		if key == "bing_web_search" {
			// Azure replaces both OpenAI item counters with Bing transactions.
			return map[string]int{key: n, dto.BuildInToolWebSearch: 0, dto.BuildInToolWebSearchPreview: 0}
		}
		return map[string]int{key: n}
	}
}

// The response decoder already checked the JSON syntax. Keep the count exact:
// rounding a fractional value to zero would erase valid per-item charges.
func webSearchCount(raw string) (int, bool) {
	number, negative := strings.CutPrefix(raw, "-")
	var exponent int64
	if i := strings.IndexAny(number, "eE"); i >= 0 {
		// ParseInt saturates out-of-range exponents. Never expand them.
		exponent, _ = strconv.ParseInt(number[i+1:], 10, 32)
		number = number[:i]
	}
	whole, fraction, _ := strings.Cut(number, ".")
	digits := strings.TrimLeft(whole+fraction, "0")
	if digits == "" {
		return 0, true
	}
	significant := strings.TrimRight(digits, "0")
	zeros := exponent + int64(len(digits)-len(significant)-len(fraction))
	if negative || zeros < 0 {
		return 0, false
	}
	// Let settlement apply its normal cap and warning.
	const overflow = relaycommon.MaxBillableToolCallCount + 1
	if int64(len(significant))+zeros > int64(len(strconv.Itoa(overflow))) {
		return overflow, true
	}
	n, err := strconv.Atoi(significant + strings.Repeat("0", int(zeros)))
	return min(n, overflow), err == nil
}
