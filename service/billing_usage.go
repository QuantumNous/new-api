package service

import (
	"cmp"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/tokenkit"
)

const (
	usageBillingPathLocal              = "local"
	usageBillingPathUpstream           = "upstream"
	usageBillingPathOpenAI             = "billing-usage-openai"
	usageBillingPathOpenAIEstimated    = "billing-usage-openai-estimated"
	usageBillingPathAnthropic          = "billing-usage-anthropic"
	usageBillingPathAnthropicEstimated = "billing-usage-anthropic-estimated"
	usageBillingPathGemini             = "billing-usage-gemini"
	usageBillingPathGeminiEstimated    = "billing-usage-gemini-estimated"
)

func effectiveBillingUsage(usage *dto.Usage) *dto.Usage {
	if billingUsage, ok := usageFromBillingUsage(usage); ok {
		return billingUsage
	}
	return usage
}

// ObserveChatUsage 只累计计费用量。流式和非流式 Chat 使用同一规则，
// 上游对象留给转换器和客户端，不回写结算时才需要的字段。
func ObserveChatUsage(info *relaycommon.RelayInfo, src *dto.Usage, raw ojson.Result) {
	if src == nil {
		return
	}
	g := &info.Generation
	g.Usage = dto.MergeUsageNonZero(g.Usage, src)
	observeOpenAIUsageFields(&g.OpenAIFields, g.Usage, raw)
}

// EstimateForwardedOutput 仅处理跨网关转发的计费快照。内外层都缺少输出计数时，
// 才读取正文做估算。结果只用于结算，不改变发给客户端的 usage。
func EstimateForwardedOutput(info *relaycommon.RelayInfo, usage *dto.Usage, text func() string) {
	if usage == nil || usage.BillingUsage == nil || usage.CompletionTokens != 0 || usage.OutputTokens != 0 {
		return
	}
	native, ok := usage.BillingUsage.CanonicalUsage()
	if !ok || native.CompletionTokens != 0 {
		return
	}
	if tokens := tokenkit.Estimate(info.GetUpstreamModelName(), text()); tokens > 0 {
		billed := *usage
		billed.CompletionTokens = tokens
		billed.TotalTokens = billed.PromptTokens + tokens
		info.Generation.Usage = &billed
	}
}

// observeOpenAIUsageFields 在累计快照合并后处理原文中的显式零。
// 省略缓存数表示沿用。只有明确清零时，才撤回此前的缓存折扣。
func observeOpenAIUsageFields(fields *relaycommon.OpenAIUsageFields, usage *dto.Usage, raw ojson.Result) {
	if cache := reportedCacheRead(raw); cache.Exists() {
		// 单帧的 0 不应屏蔽同一响应中渠道特有的缓存字段（如 timings.cache_n）。
		fields.CacheReadCleared = cache.Num == 0 && (fields.CacheReadCleared || hasCacheRead(usage))
		if fields.CacheReadCleared {
			clearCacheRead(usage)
		}
	}
	if usage.BillingUsage == nil || usage.BillingUsage.OpenAIUsage == nil {
		*fields = relaycommon.OpenAIUsageFields{CacheReadCleared: fields.CacheReadCleared}
		return
	}
	native := raw.Get("billing_usage.openai_usage")
	if !native.IsObject() {
		return
	}
	fields.BillingInput = fields.BillingInput || native.Get("input_tokens").Type == ojson.Number || native.Get("prompt_tokens").Type == ojson.Number
	if cache := reportedCacheRead(native); cache.Exists() {
		fields.BillingCacheRead = true
		if cache.Num == 0 {
			clearCacheRead(usage.BillingUsage.OpenAIUsage)
		}
	}
}

func reportedCacheRead(raw ojson.Result) ojson.Result {
	// 兼容网关可能同时序列化 Chat 和 Responses 字段，未使用的一侧为 0。
	var cache ojson.Result
	for _, path := range []string{"prompt_tokens_details.cached_tokens", "input_tokens_details.cached_tokens", "prompt_cache_hit_tokens"} {
		v := raw.Get(path)
		if v.Type != ojson.Number {
			continue
		}
		cache = v
		if v.Num != 0 {
			break
		}
	}
	return cache
}

func hasCacheRead(usage *dto.Usage) bool {
	return usage.PromptTokensDetails.CachedTokens != 0 || usage.PromptCacheHitTokens != 0 ||
		usage.InputTokensDetails != nil && usage.InputTokensDetails.CachedTokens != 0
}

func clearCacheRead(usage *dto.Usage) {
	usage.PromptTokensDetails.CachedTokens = 0
	usage.PromptCacheHitTokens = 0
	if usage.InputTokensDetails != nil {
		usage.InputTokensDetails.CachedTokens = 0
	}
}

// usageForSettlement 优先使用转换前的累计用量，仅用原有估算补缺失项。
// 合并写入独立对象，避免给客户端返回的 usage 增加字段或重复计算累计快照。
func usageForSettlement(info *relaycommon.RelayInfo, usage *dto.Usage) *dto.Usage {
	reported := info.Generation.Usage
	if reported == nil {
		return usage
	}
	fields := info.Generation.OpenAIFields
	merged := reported
	if usage != nil && reported != usage {
		// 转换器自行生成的 billing_usage 可能只含末帧数据，不能覆盖上游快照。
		fallback := *usage
		fallback.BillingUsage = nil
		merged = dto.MergeUsageNonZero(nil, &fallback)
		dto.MergeUsageNonZero(merged, reported)
		if fields.CacheReadCleared {
			clearCacheRead(merged)
		}
	}

	// 部分 OpenAI 兼容上游把输入放在首帧，只在末帧的 billing_usage 中报告
	// 输出。原生计数优先，不能把包含缓存的 OpenAI 输入填入 Claude 的独立计数。
	billing := reported.BillingUsage
	if billing == nil || !dto.HasOpenAIUsageTokens(billing.OpenAIUsage) ||
		(reported.UsageSemantic != "" && reported.UsageSemantic != dto.BillingUsageSemanticOpenAI) {
		return merged
	}
	native := billing.OpenAIUsage
	nativeInput := cmp.Or(native.PromptTokens, native.InputTokens)
	fillInput := !fields.BillingInput && nativeInput == 0 && reported.PromptTokens > 0
	// 输入数不一致的两份快照不能共用缓存折扣。
	fillCache := (fillInput || nativeInput == reported.PromptTokens) && !fields.BillingCacheRead &&
		reported.PromptTokensDetails.CachedTokens > 0 && reported.PromptTokensDetails.CachedTokens <= reported.PromptTokens &&
		!hasCacheRead(native)
	if !fillInput && !fillCache {
		return merged
	}
	result := *merged
	result.BillingUsage = dto.CloneBillingUsage(billing)
	native = result.BillingUsage.OpenAIUsage
	if fillInput {
		native.PromptTokens = reported.PromptTokens
	}
	if fillCache {
		native.PromptTokensDetails.CachedTokens = reported.PromptTokensDetails.CachedTokens
	}
	return &result
}

// UsageHasOutputTokens includes output details even if the upstream omits the total.
func UsageHasOutputTokens(usage *dto.Usage) bool {
	if usage == nil {
		return false
	}
	return usage.CompletionTokens > 0 || usage.OutputTokens > 0 ||
		usage.CompletionTokenDetails != (dto.OutputTokenDetails{}) ||
		usage.OutputTokensDetails != nil && *usage.OutputTokensDetails != (dto.OutputTokenDetails{})
}

// A tool invocation can be billed even without an output item or tokens.
func hasBillableOutput(info *relaycommon.RelayInfo, usage *dto.Usage) bool {
	if UsageHasOutputTokens(usage) {
		return true
	}
	if native, ok := usageFromBillingUsage(usage); ok && UsageHasOutputTokens(native) {
		return true
	}
	if info.ResponsesUsageInfo != nil {
		for _, tool := range info.ResponsesUsageInfo.BuiltInTools {
			if tool != nil && tool.CallCount > 0 {
				return true
			}
		}
	}
	return false
}

func usageBillingPathForLog(isLocalCountTokens bool, usage *dto.Usage) string {
	effectiveUsage, ok := usageFromBillingUsage(usage)
	if !ok {
		if isLocalCountTokens {
			return usageBillingPathLocal
		}
		return usageBillingPathUpstream
	}

	switch effectiveUsage.UsageSemantic {
	case dto.BillingUsageSemanticOpenAI:
		if effectiveUsage.BillingUsage.Estimated {
			return usageBillingPathOpenAIEstimated
		}
		return usageBillingPathOpenAI
	case dto.BillingUsageSemanticAnthropic:
		if effectiveUsage.BillingUsage.Estimated {
			return usageBillingPathAnthropicEstimated
		}
		return usageBillingPathAnthropic
	case dto.BillingUsageSemanticGemini:
		if effectiveUsage.BillingUsage.Estimated {
			return usageBillingPathGeminiEstimated
		}
		return usageBillingPathGemini
	}

	return usageBillingPathUpstream
}

func appendUsageBillingPathForLog(other *model.LogOther, isLocalCountTokens bool, usage *dto.Usage) {
	if other == nil {
		return
	}
	other.SetAdmin("usage_billing_path", usageBillingPathForLog(isLocalCountTokens, usage))
}

// usageFromBillingUsage 先按原始协议确认计费用量。转发时缺失的输出数可能被写成 0，
// 此时用外层已报告或已估算的输出补齐。全零快照仍回退到外层，已有输出（含 Gemini
// 推理或总量推导出的输出）优先。只修改计费副本，不回写响应。
func usageFromBillingUsage(usage *dto.Usage) (*dto.Usage, bool) {
	if usage == nil || usage.BillingUsage == nil {
		return nil, false
	}
	native, ok := usage.BillingUsage.CanonicalUsage()
	if output := cmp.Or(usage.CompletionTokens, usage.OutputTokens); ok && native.CompletionTokens == 0 && output > 0 {
		return dto.CloneBillingUsageWithEstimatedCompletion(usage.BillingUsage, output).CanonicalUsage()
	}
	return native, ok
}
