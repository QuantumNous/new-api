package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/tokenkit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResponsesUsageAccumulatorTerminalAccounting(t *testing.T) {
	operation_setting.SetToolPriceForTest("responses_priced_fn", 5)
	t.Cleanup(func() { operation_setting.DeleteToolPriceForTest("responses_priced_fn") })
	for _, tc := range []struct {
		eventType  string
		wantImages int
	}{
		{eventType: "response.completed", wantImages: 1},
		{eventType: "response.done", wantImages: 1},
		{eventType: "response.incomplete", wantImages: 1},
		{eventType: "response.failed", wantImages: 1},
		{eventType: "response.cancelled", wantImages: 1},
		{eventType: "response.canceled", wantImages: 1},
	} {
		t.Run(tc.eventType, func(t *testing.T) {
			info := &relaycommon.RelayInfo{OriginModelName: "gpt-5.1", StreamStatus: relaycommon.NewStreamStatus()}
			accumulator := NewResponsesUsageAccumulator(info)
			for _, item := range []dto.ResponsesOutput{
				{Type: dto.BuildInCallWebSearchCall},
				{Type: dto.BuildInCallFileSearchCall},
				{Type: dto.BuildInCallFunctionCall, Name: "responses_priced_fn"},
				{Type: dto.BuildInCallFunctionCall, Name: "responses_unpriced_fn"},
			} {
				accumulator.Observe(&dto.ResponsesStreamResponse{Type: dto.ResponsesOutputTypeItemDone, Item: &item}, nil)
			}
			image := dto.ResponsesOutput{ID: "image-1", Type: dto.ResponsesOutputTypeImageGenerationCall, Status: "completed", Result: "image-data"}
			accumulator.Observe(&dto.ResponsesStreamResponse{Type: dto.ResponsesOutputTypeItemDone, Item: &image}, nil)
			upstream := &dto.Usage{InputTokens: 20, OutputTokens: 5, TotalTokens: 25, InputTokensDetails: &dto.InputTokenDetails{CachedTokens: 4}}
			upstream.BillingUsage = dto.NewOpenAIResponsesBillingUsage(upstream)
			terminal := &dto.ResponsesStreamResponse{
				Type: tc.eventType,
				Response: &dto.OpenAIResponsesResponse{
					Usage: upstream, Output: []dto.ResponsesOutput{image},
				},
			}
			accumulator.Observe(terminal, nil)
			accumulator.Observe(terminal, nil)
			usage := accumulator.Finish()
			assert.Equal(t, tc.eventType == "response.failed", info.StreamStatus.ResponseFailed())
			assert.NotEmpty(t, info.StreamStatus.ResponseOutcome())

			assert.Equal(t, 20, usage.PromptTokens)
			assert.Equal(t, 5, usage.CompletionTokens)
			assert.Equal(t, 25, usage.TotalTokens)
			assert.Equal(t, 4, usage.PromptTokensDetails.CachedTokens)
			require.NotNil(t, usage.BillingUsage)
			assert.Equal(t, upstream.BillingUsage, usage.BillingUsage)
			assert.NotSame(t, upstream.BillingUsage, usage.BillingUsage)
			tools := info.ResponsesUsageInfo.BuiltInTools
			for _, name := range []string{dto.BuildInToolWebSearchPreview, dto.BuildInToolFileSearch, "responses_priced_fn"} {
				require.Contains(t, tools, name)
				assert.Equal(t, 1, tools[name].CallCount)
			}
			assert.NotContains(t, tools, "responses_unpriced_fn")
			require.Contains(t, tools, dto.BuildInToolImageGeneration)
			assert.Equal(t, tc.wantImages, tools[dto.BuildInToolImageGeneration].CallCount)
		})
	}
}

func TestResponsesUsageAccumulatorInterruptedTextFallback(t *testing.T) {
	for _, withUsage := range []bool{false, true} {
		name := "disconnect without terminal usage"
		if withUsage {
			name = "failed response preserves native billing usage"
		}
		t.Run(name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"}}
			info.SetEstimatePromptTokens(100)
			accumulator := NewResponsesUsageAccumulator(info)
			accumulator.Observe(&dto.ResponsesStreamResponse{Type: "response.output_text.delta", Delta: "hello"}, nil)
			if withUsage {
				upstream := &dto.Usage{InputTokens: 20, InputTokensDetails: &dto.InputTokenDetails{CachedTokens: 4}}
				upstream.BillingUsage = dto.NewOpenAIResponsesBillingUsage(upstream)
				// A relaying gateway serializes both output counters as zero even for input-only usage.
				raw, err := common.Marshal(upstream)
				require.NoError(t, err)
				_, err = accumulator.Decode(`{"type":"response.failed","response":{"usage":` + string(raw) + `}}`)
				require.NoError(t, err)
			}
			usage := accumulator.Finish()
			assert.Equal(t, 1, usage.CompletionTokens)
			if withUsage {
				assert.Equal(t, 20, usage.PromptTokens)
				assert.Equal(t, 21, usage.TotalTokens)
				require.NotNil(t, usage.BillingUsage)
				assert.Equal(t, dto.BillingUsageSourceOAIResponses, usage.BillingUsage.Source)
				assert.True(t, usage.BillingUsage.Estimated)
				canonical, ok := usage.BillingUsage.CanonicalUsage()
				require.True(t, ok)
				assert.Equal(t, 4, canonical.PromptTokensDetails.CachedTokens)
				assert.Equal(t, 1, canonical.CompletionTokens)
			} else {
				assert.Equal(t, 100, usage.PromptTokens)
				assert.Equal(t, 101, usage.TotalTokens)
			}
			accumulator.Observe(&dto.ResponsesStreamResponse{Type: "response.output_text.delta", Delta: " late output"}, nil)
			assert.Equal(t, usage, accumulator.Finish())
			assert.Equal(t, 1, usage.CompletionTokens)
		})
	}
}

func TestResponsesUsageBeforeConversion(t *testing.T) {
	info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAIResponses, StreamStatus: relaycommon.NewStreamStatus()}
	info.StreamStatus.RequireTerminal()
	info.SetEstimatePromptTokens(5)
	accumulator := NewResponsesUsageAccumulator(info)
	event, err := accumulator.Decode(`{"type":"response.in_progress","response":{"usage":{"input_tokens":1000,"input_tokens_details":{"cached_tokens":300}}}}`)
	require.NoError(t, err)
	// Simulate the converter replacing a usage object before an interrupted stream ends.
	event.Response.Usage.InputTokens = 7
	event.Response.Usage.InputTokensDetails.CachedTokens = 1
	info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonEOF, nil)
	usage := accumulator.Finish()
	assert.Equal(t, 1000, usage.PromptTokens)
	assert.Equal(t, 300, usage.PromptTokensDetails.CachedTokens)
	assert.True(t, isEmptyGenerationFailure(info, usage))
}

func TestResponsesUsageSurvivesClientEstimates(t *testing.T) {
	// The upstream gateway carries a native Claude snapshot even though
	// the outer Responses usage and the client's Chat estimate are OpenAI.
	upstream := &dto.Usage{InputTokens: 900, OutputTokens: 5}
	upstream.BillingUsage = dto.NewClaudeMessagesBillingUsage(&dto.ClaudeUsage{
		InputTokens: 400, CacheReadInputTokens: 500,
	})
	info := &relaycommon.RelayInfo{}
	ObserveResponsesJSON(info, &dto.OpenAIResponsesResponse{Usage: upstream}, nil)
	client := &dto.Usage{PromptTokens: 10, CompletionTokens: 2}
	client.BillingUsage = dto.NewOpenAIChatBillingUsage(client)
	billed := effectiveBillingUsage(usageForSettlement(info, client))
	assert.Equal(t, 400, billed.PromptTokens)
	assert.Equal(t, 500, billed.PromptTokensDetails.CachedTokens)
	assert.Equal(t, 5, billed.CompletionTokens)
	assert.Equal(t, dto.BillingUsageSemanticAnthropic, billed.UsageSemantic)
	assert.Zero(t, upstream.BillingUsage.ClaudeUsage.OutputTokens)
	assert.Equal(t, 10, client.PromptTokens)
	require.NotNil(t, client.BillingUsage.OpenAIUsage)
	assert.Equal(t, 2, client.BillingUsage.OpenAIUsage.CompletionTokens)
}

func TestResponsesGeminiBillingOutput(t *testing.T) {
	for _, tc := range []struct {
		name, metadata string
		output         int
	}{
		{"prompt only", `{"promptTokenCount":1000}`, 5},
		{"thoughts count as output", `{"promptTokenCount":1000,"thoughtsTokenCount":3}`, 3},
		{"total includes output", `{"promptTokenCount":1000,"totalTokenCount":1003}`, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{}
			acc := NewResponsesUsageAccumulator(info)
			_, err := acc.Decode(`{"type":"response.completed","response":{"usage":{"input_tokens":1000,"output_tokens":5,"billing_usage":{"source":"gemini_chat","gemini_usage_metadata":` + tc.metadata + `}}}}`)
			require.NoError(t, err)
			billed := effectiveBillingUsage(usageForSettlement(info, acc.Finish()))
			assert.Equal(t, tc.output, billed.CompletionTokens)
			assert.Equal(t, 1000+tc.output, billed.TotalTokens)
		})
	}
}

func TestOpenAIUsageSnapshotSettlement(t *testing.T) {
	const start = `{"type":"response.created","response":{"usage":{"input_tokens":1000,"input_tokens_details":{"cached_tokens":500}}}}`
	for _, tc := range []struct {
		name, snapshot       string
		input, cache, output int
	}{
		{"only output", `{"output_tokens":5,"total_tokens":1005}`, 1000, 500, 5},
		{"cache explicitly zero", `{"output_tokens":5,"input_tokens_details":{"cached_tokens":0}}`, 1000, 0, 5},
		{"input explicitly zero", `{"input_tokens":0,"output_tokens":5}`, 0, 0, 5},
		{"different native input", `{"prompt_tokens":80,"completion_tokens":5}`, 80, 0, 5},
		{"native cache wins", `{"prompt_tokens":1000,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":200}}`, 1000, 200, 5},
		{"output omitted", `{"input_tokens":1000}`, 1000, 500, 5},
		{"forwarded output zero", `{"input_tokens":1000,"output_tokens":0}`, 1000, 500, 5},
		{"forwarded completion zero", `{"prompt_tokens":1000,"completion_tokens":0}`, 1000, 500, 5},
		{"native output wins", `{"input_tokens":1000,"output_tokens":3}`, 1000, 500, 3},
		{"all-zero snapshot falls back to outer usage", `{"input_tokens":0}`, 1000, 500, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{StreamStatus: relaycommon.NewStreamStatus()}
			acc := NewResponsesUsageAccumulator(info)
			_, err := acc.Decode(start)
			require.NoError(t, err)
			final, err := acc.Decode(`{"type":"response.completed","response":{"usage":{"output_tokens":5,"billing_usage":{"source":"oai_responses","openai_usage":` + tc.snapshot + `}}}}`)
			require.NoError(t, err)
			before := dto.CloneBillingUsage(final.Response.Usage.BillingUsage)
			usage := acc.Finish()
			billed := effectiveBillingUsage(usageForSettlement(info, usage))
			assert.Equal(t, tc.input, billed.PromptTokens)
			assert.Equal(t, tc.cache, billed.PromptTokensDetails.CachedTokens)
			assert.Equal(t, tc.output, billed.CompletionTokens)
			assert.Equal(t, before, final.Response.Usage.BillingUsage)
		})
	}
}

func TestResponsesToolSnapshots(t *testing.T) {
	const item = `{"id":"s","type":"web_search_call","status":"completed"}`
	const anonymous = `{"type":"web_search_call","status":"completed"}`
	for _, tc := range []struct {
		name, done, final string
		want              int
	}{
		{"terminal omits ID", item, anonymous, 1},
		{"done omits ID", anonymous, item, 1},
		{"additional anonymous call", item, anonymous + "," + item, 2},
		{"two explicit calls", item, `{"id":"other","type":"web_search_call"}`, 2},
		{"open page cannot mask a terminal search", `{"type":"web_search_call","action":{"type":"open_page"}}`, anonymous, 1},
		{"open page is not a second search", item, `{"id":"page","type":"web_search_call","action":{"type":"open_page"}}`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{WebSearchBillingKey: dto.BuildInToolWebSearchPreview}
			acc := NewResponsesUsageAccumulator(info)
			_, err := acc.Decode(`{"type":"response.output_item.done","item":` + tc.done + `}`)
			require.NoError(t, err)
			_, err = acc.Decode(`{"type":"response.completed","response":{"output":[` + tc.final + `]}}`)
			require.NoError(t, err)
			acc.Finish()
			require.NotNil(t, info.ResponsesUsageInfo)
			tool := info.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolWebSearchPreview]
			require.NotNil(t, tool)
			assert.Equal(t, tc.want, tool.CallCount)
		})
	}
}

func TestResponsesToolCallIdentity(t *testing.T) {
	const tool = "priced_lookup"
	operation_setting.SetToolPriceForTest(tool, 1)
	t.Cleanup(func() { operation_setting.DeleteToolPriceForTest(tool) })
	first := dto.ResponsesOutput{Type: dto.BuildInCallFunctionCall, ID: "fc1", CallId: "call1", Name: tool}
	second := dto.ResponsesOutput{Type: dto.BuildInCallFunctionCall, ID: "fc2", CallId: "call2", Name: tool}
	search := dto.ResponsesOutput{Type: dto.BuildInCallWebSearchCall, ID: "search"}
	file := dto.ResponsesOutput{Type: dto.BuildInCallFileSearchCall}
	final := &dto.OpenAIResponsesResponse{Output: []dto.ResponsesOutput{first, second, search, first, file, file}}
	for _, stream := range []bool{false, true} {
		info := &relaycommon.RelayInfo{VendorToolUsage: func([]byte) map[string]int {
			return map[string]int{dto.BuildInToolWebSearchPreview: 0}
		}}
		raw := []byte(`{"usage":{"search_count":0}}`)
		if stream {
			acc := NewResponsesUsageAccumulator(info)
			// The terminal list is compacted. Position 1 now belongs to a
			// different call, and the first call has two aliases.
			acc.Observe(&dto.ResponsesStreamResponse{Type: dto.ResponsesOutputTypeItemDone, OutputIndex: common.GetPointer(1), Item: &first}, nil)
			acc.Observe(&dto.ResponsesStreamResponse{Type: dto.ResponsesOutputTypeItemDone, ItemID: first.ID,
				Item: &dto.ResponsesOutput{Type: first.Type, Name: first.Name}}, nil)
			for _, item := range []dto.ResponsesOutput{
				{Type: first.Type, CallId: first.CallId, Name: first.Name}, file, file,
			} {
				acc.Observe(&dto.ResponsesStreamResponse{Type: dto.ResponsesOutputTypeItemDone, Item: &item}, nil)
			}
			acc.Observe(&dto.ResponsesStreamResponse{Type: "response.completed", Response: final}, raw)
			acc.Finish()
		} else {
			ObserveResponsesJSON(info, final, raw)
		}
		tools := info.ResponsesUsageInfo.BuiltInTools
		require.Contains(t, tools, tool)
		assert.Equal(t, 2, tools[tool].CallCount, "stream=%t", stream)
		require.Contains(t, tools, dto.BuildInToolFileSearch)
		assert.Equal(t, 2, tools[dto.BuildInToolFileSearch].CallCount)
		require.Contains(t, tools, dto.BuildInToolWebSearchPreview)
		assert.Zero(t, tools[dto.BuildInToolWebSearchPreview].CallCount)
	}
}

func TestObserveResponsesOutcomeRecordsProtocolFacts(t *testing.T) {
	for _, tc := range []struct {
		name        string
		event       string
		wantOutcome relaycommon.ResponseOutcome
		wantCode    string
		wantType    string
		wantIncompl string
	}{
		{"flat sse error", `{"type":"error","code":"context_length_exceeded","message":"too long"}`, relaycommon.ResponseOutcomeFailed, "context_length_exceeded", "", ""},
		{"done with failed status", `{"type":"response.done","response":{"status":"failed","error":{"code":"invalid_api_key","type":"invalid_request_error","message":"bad key"}}}`, relaycommon.ResponseOutcomeFailed, "invalid_api_key", "invalid_request_error", ""},
		{"incomplete keeps reason", `{"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"}}}`, relaycommon.ResponseOutcomeIncomplete, "", "", "max_output_tokens"},
		{"in progress is not terminal", `{"type":"response.created","response":{"status":"in_progress"}}`, relaycommon.ResponseOutcomeUnknown, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var event dto.ResponsesStreamResponse
			require.NoError(t, common.UnmarshalJsonStr(tc.event, &event))
			info := &relaycommon.RelayInfo{StreamStatus: relaycommon.NewStreamStatus()}
			ObserveResponsesOutcome(info, &event)
			outcome := info.StreamStatus.OutcomeSnapshot()
			assert.Equal(t, tc.wantOutcome, outcome.Response)
			assert.Equal(t, tc.wantCode, outcome.ErrorCode)
			assert.Equal(t, tc.wantType, outcome.ErrorType)
			assert.Equal(t, tc.wantIncompl, outcome.IncompleteReason)
		})
	}
}

func TestResponsesUsageAccumulatorDisconnectBillsCompletedImage(t *testing.T) {
	info := &relaycommon.RelayInfo{OriginModelName: "gpt-5.1", StreamStatus: relaycommon.NewStreamStatus()}
	accumulator := NewResponsesUsageAccumulator(info)
	accumulator.Observe(&dto.ResponsesStreamResponse{
		Type: dto.ResponsesOutputTypeItemDone,
		Item: &dto.ResponsesOutput{ID: "complete-image", Type: dto.ResponsesOutputTypeImageGenerationCall, Status: "completed", Result: "final-image-data"},
	}, nil)
	accumulator.Observe(&dto.ResponsesStreamResponse{
		Type: dto.ResponsesOutputTypeItemDone,
		Item: &dto.ResponsesOutput{ID: "partial-image", Type: dto.ResponsesOutputTypeImageGenerationCall, Status: "partial", Result: "partial-image-data"},
	}, nil)
	info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonScannerErr, nil)
	usage := accumulator.Finish()
	assert.Zero(t, usage.TotalTokens)
	require.Contains(t, info.ResponsesUsageInfo.BuiltInTools, dto.BuildInToolImageGeneration)
	assert.Equal(t, 1, info.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolImageGeneration].CallCount)
	accumulator.Finish()
	assert.Equal(t, 1, info.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolImageGeneration].CallCount)
	info.RelayFormat = types.RelayFormatOpenAIResponses
	assert.False(t, isEmptyGenerationFailure(info, usage))
}

func TestResponsesStreamFailureWithoutOutput(t *testing.T) {
	for _, tc := range []struct {
		name         string
		event        string
		end          relaycommon.StreamEndReason
		emptyFailure bool
	}{
		{"startup only", `{"type":"response.in_progress"}`, relaycommon.StreamEndReasonTimeout, true},
		{"empty message before EOF", `{"type":"response.output_item.added","item":{"type":"message","content":[]}}`, relaycommon.StreamEndReasonEOF, true},
		{"empty search before EOF", `{"type":"response.output_item.added","item":{"type":"file_search_call","status":"in_progress","queries":[],"results":null}}`, relaycommon.StreamEndReasonEOF, true},
		{"query before EOF", `{"type":"response.output_item.added","item":{"type":"file_search_call","status":"in_progress","queries":["example"]}}`, relaycommon.StreamEndReasonEOF, false},
		{"error frame", `{"type":"error","code":"server_error"}`, relaycommon.StreamEndReasonDone, true},
		{"client disconnected", `{"type":"response.in_progress"}`, relaycommon.StreamEndReasonClientGone, false},
		{"client cancelled", `{"type":"response.cancelled"}`, relaycommon.StreamEndReasonDone, false},
		{"completed empty", `{"type":"response.completed","response":{"output":[]}}`, relaycommon.StreamEndReasonDone, false},
		{"content filter", `{"type":"response.incomplete","response":{"incomplete_details":{"reason":"content_filter"},"output":[]}}`, relaycommon.StreamEndReasonDone, false},
		{"encrypted reasoning only", `{"type":"response.incomplete","response":{"output":[{"type":"reasoning","summary":[],"encrypted_content":"opaque"}]}}`, relaycommon.StreamEndReasonDone, false},
		{"empty encrypted reasoning placeholder", `{"type":"response.output_item.added","item":{"type":"reasoning","summary":[],"encrypted_content":""}}`, relaycommon.StreamEndReasonEOF, true},
		{"reasoning before timeout", `{"type":"response.reasoning_summary_text.delta","delta":"hello"}`, relaycommon.StreamEndReasonTimeout, false},
		{"tool before disconnect", `{"type":"response.output_item.added","item":{"type":"function_call","name":"shell"}}`, relaycommon.StreamEndReasonScannerErr, false},
		{"terminal output only", `{"type":"response.failed","response":{"output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}]}}`, relaycommon.StreamEndReasonDone, false},
		{"output details only", `{"type":"response.incomplete","response":{"usage":{"output_tokens_details":{"reasoning_tokens":3}}}}`, relaycommon.StreamEndReasonDone, false},
		{"native billing output", `{"type":"response.failed","response":{"usage":{"billing_usage":{"source":"oai_responses","openai_usage":{"output_tokens":3}}}}}`, relaycommon.StreamEndReasonDone, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{
				RelayFormat:  types.RelayFormatOpenAIResponses,
				ChannelMeta:  &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"},
				StreamStatus: relaycommon.NewStreamStatus(),
			}
			info.StreamStatus.RequireTerminal()
			info.SetEstimatePromptTokens(100)
			accumulator := NewResponsesUsageAccumulator(info)
			accumulator.Observe(&dto.ResponsesStreamResponse{Type: "response.created"}, nil)
			_, err := accumulator.Decode(tc.event)
			require.NoError(t, err)
			info.StreamStatus.SetEndReason(tc.end, nil)
			usage := accumulator.Finish()
			assert.Equal(t, tc.emptyFailure, isEmptyGenerationFailure(info, usage))
		})
	}
}

func TestApplyResponsesUsageCopiesTokenDetails(t *testing.T) {
	dst := &dto.Usage{}
	src := &dto.Usage{
		InputTokens:  11,
		OutputTokens: 7,
		TotalTokens:  18,
		InputTokensDetails: &dto.InputTokenDetails{
			CachedTokens:         3,
			CachedCreationTokens: 2,
			TextTokens:           6,
			AudioTokens:          4,
			ImageTokens:          5,
		},
		OutputTokensDetails: &dto.OutputTokenDetails{
			TextTokens:      1,
			AudioTokens:     2,
			ImageTokens:     3,
			ReasoningTokens: 4,
		},
		PromptCacheHitTokens: 3,
		UsageSemantic:        "openai",
		UsageSource:          "upstream",
	}

	ApplyResponsesUsage(dst, src)

	assert.Equal(t, 11, dst.PromptTokens)
	assert.Equal(t, 7, dst.CompletionTokens)
	assert.Equal(t, 18, dst.TotalTokens)
	require.NotNil(t, dst.InputTokensDetails)
	assert.Equal(t, *src.InputTokensDetails, dst.PromptTokensDetails)
	assert.Equal(t, src.InputTokensDetails, dst.InputTokensDetails)
	assert.NotSame(t, src.InputTokensDetails, dst.InputTokensDetails)
	assert.Equal(t, *src.OutputTokensDetails, dst.CompletionTokenDetails)
	require.NotNil(t, dst.OutputTokensDetails)
	assert.Equal(t, *src.OutputTokensDetails, *dst.OutputTokensDetails)
	assert.NotSame(t, src.OutputTokensDetails, dst.OutputTokensDetails)
	assert.Equal(t, 3, dst.PromptCacheHitTokens)
	assert.Equal(t, "openai", dst.UsageSemantic)
	assert.Equal(t, "upstream", dst.UsageSource)
}

func TestApplyResponsesUsageFallsBackToCompletionTokenDetails(t *testing.T) {
	dst := &dto.Usage{}
	src := &dto.Usage{
		CompletionTokenDetails: dto.OutputTokenDetails{
			ReasoningTokens: 9,
		},
	}

	ApplyResponsesUsage(dst, src)

	assert.Equal(t, 9, dst.CompletionTokenDetails.ReasoningTokens)
	require.NotNil(t, dst.OutputTokensDetails)
	assert.Equal(t, 9, dst.OutputTokensDetails.ReasoningTokens)
}

func TestApplyResponsesUsagePreservesBillingSnapshotAcrossPartialUpdates(t *testing.T) {
	dst := &dto.Usage{}
	src := &dto.Usage{
		InputTokens:  20,
		OutputTokens: 10,
		TotalTokens:  30,
		InputTokensDetails: &dto.InputTokenDetails{
			CachedTokens: 3,
			AudioTokens:  2,
		},
		CompletionTokenDetails: dto.OutputTokenDetails{AudioTokens: 4},
		UsageSemantic:          "openai",
		UsageSource:            "upstream",
	}
	src.BillingUsage = dto.NewOpenAIResponsesBillingUsage(src)
	ApplyResponsesUsage(dst, src)
	ApplyResponsesUsage(dst, &dto.Usage{
		OutputTokens:        12,
		InputTokensDetails:  &dto.InputTokenDetails{},
		OutputTokensDetails: &dto.OutputTokenDetails{ReasoningTokens: 5},
	})

	assert.Equal(t, 20, dst.PromptTokens)
	assert.Equal(t, 12, dst.CompletionTokens)
	assert.Equal(t, 32, dst.TotalTokens)
	assert.Equal(t, 3, dst.PromptTokensDetails.CachedTokens)
	assert.Equal(t, 2, dst.PromptTokensDetails.AudioTokens)
	assert.Equal(t, 4, dst.CompletionTokenDetails.AudioTokens)
	assert.Equal(t, 5, dst.CompletionTokenDetails.ReasoningTokens)
	require.NotNil(t, dst.OutputTokensDetails)
	assert.Equal(t, dst.CompletionTokenDetails, *dst.OutputTokensDetails)
	assert.Equal(t, "openai", dst.UsageSemantic)
	assert.Equal(t, "upstream", dst.UsageSource)
	require.NotNil(t, dst.BillingUsage)
	assert.Equal(t, src.BillingUsage, dst.BillingUsage)
	assert.NotSame(t, src.BillingUsage, dst.BillingUsage)
}

func TestResponsesUsageAccumulatorMissingUsageEstimation(t *testing.T) {
	const model = "gpt-4o"
	const summary = "Inspect the repository before editing."
	const arguments = `{"command":["bash","-lc","ls"]}`
	inProgress := &dto.OpenAIResponsesResponse{Status: []byte(`"in_progress"`)}
	for _, tc := range []struct {
		name           string
		events         []dto.ResponsesStreamResponse
		wantPrompt     int
		wantCompletion int
	}{
		{
			name: "tool call stream cut before terminal usage",
			events: []dto.ResponsesStreamResponse{
				{Type: "response.created", Response: inProgress},
				{Type: "response.reasoning_summary_text.delta", Delta: summary},
				{Type: "response.function_call_arguments.delta", Delta: arguments},
				{Type: dto.ResponsesOutputTypeItemDone, Item: &dto.ResponsesOutput{Type: dto.BuildInCallFunctionCall, Name: "shell"}},
			},
			wantPrompt:     100,
			wantCompletion: tokenkit.Count(model, summary+arguments),
		},
		{
			name: "created only then disconnect bills the prompt",
			events: []dto.ResponsesStreamResponse{
				{Type: "response.created", Response: inProgress},
			},
			wantPrompt: 100,
		},
		{
			name: "incomplete without usage bills the prompt",
			events: []dto.ResponsesStreamResponse{
				{Type: "response.created", Response: inProgress},
				{Type: "response.incomplete", Response: &dto.OpenAIResponsesResponse{Status: []byte(`"incomplete"`)}},
			},
			wantPrompt: 100,
		},
		{
			name: "completed without usage estimates from terminal output",
			events: []dto.ResponsesStreamResponse{
				{Type: "response.completed", Response: &dto.OpenAIResponsesResponse{
					Status: []byte(`"completed"`),
					Output: []dto.ResponsesOutput{{
						Type:    "message",
						Role:    "assistant",
						Content: []dto.ResponsesOutputContent{{Type: "output_text", Text: "final answer"}},
					}},
				}},
			},
			wantPrompt:     100,
			wantCompletion: tokenkit.Count(model, "final answer"),
		},
		{
			name: "explicit failure without usage bills nothing",
			events: []dto.ResponsesStreamResponse{
				{Type: "response.created", Response: inProgress},
				{Type: "response.failed", Response: &dto.OpenAIResponsesResponse{Status: []byte(`"failed"`)}},
			},
		},
		{
			name: "flat error event bills nothing",
			events: []dto.ResponsesStreamResponse{
				{Type: "response.created", Response: inProgress},
				{Type: "error", Code: "server_error"},
			},
		},
		{
			name: "no upstream events bills nothing",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{
				ChannelMeta:  &relaycommon.ChannelMeta{UpstreamModelName: model},
				StreamStatus: relaycommon.NewStreamStatus(),
			}
			info.SetEstimatePromptTokens(100)
			accumulator := NewResponsesUsageAccumulator(info)
			for i := range tc.events {
				accumulator.Observe(&tc.events[i], nil)
			}
			usage := accumulator.Finish()
			assert.Equal(t, tc.wantPrompt, usage.PromptTokens)
			assert.Equal(t, tc.wantCompletion, usage.CompletionTokens)
			assert.Equal(t, tc.wantPrompt+tc.wantCompletion, usage.TotalTokens)
		})
	}
}
