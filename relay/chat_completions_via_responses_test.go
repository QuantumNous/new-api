package relay

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	openaichannel "github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	relaytypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/model_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestPrepareResponsesRequestRetainsConvertedAdaptor(t *testing.T) {
	type capturedRequest struct {
		path string
		body []byte
	}
	captured := make(chan capturedRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		captured <- capturedRequest{path: r.URL.Path, body: body}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl_1","object":"chat.completion","model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`))
	}))
	defer server.Close()

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Request.Header.Set("Content-Type", "application/json")
	common.SetContextKey(c, constant.ContextKeyOriginalModel, "gpt-4o")
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeAdvancedCustom)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, server.URL)
	common.SetContextKey(c, constant.ContextKeyChannelKey, "test-key")
	common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{SystemPrompt: "channel rules"})
	common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{
		AdvancedCustom: &dto.AdvancedCustomConfig{Routes: []dto.AdvancedCustomRoute{{
			IncomingPath: "/v1/responses", UpstreamPath: "/v1/chat/completions", Converter: relayconvert.ConverterOpenAIResponsesToOpenAIChat,
		}}},
	})
	request := &dto.OpenAIResponsesRequest{Model: "gpt-4o", Input: []byte(`"hello"`)}
	info := relaycommon.GenRelayInfoResponses(c, request)
	adaptor, body, closer, apiErr := PrepareResponsesRequest(c, info, request)
	require.Nil(t, apiErr)
	defer closer.Close()
	response, err := adaptor.DoRequest(c, info, body)
	require.NoError(t, err)
	httpResponse, ok := response.(*http.Response)
	require.True(t, ok)
	usage, apiErr := adaptor.DoResponse(c, httpResponse, info)
	require.Nil(t, apiErr)
	require.IsType(t, &dto.Usage{}, usage)
	assert.Equal(t, 5, usage.(*dto.Usage).TotalTokens)

	upstream := <-captured
	assert.Equal(t, "/v1/chat/completions", upstream.path)
	var upstreamRequest dto.GeneralOpenAIRequest
	require.NoError(t, common.Unmarshal(upstream.body, &upstreamRequest))
	require.Len(t, upstreamRequest.Messages, 2)
	assert.Equal(t, "system", upstreamRequest.Messages[0].Role)
	assert.Equal(t, "channel rules", upstreamRequest.Messages[0].StringContent())
	assert.Equal(t, "hello", upstreamRequest.Messages[1].StringContent())
	assert.Equal(t, []relaytypes.RelayFormat{relaytypes.RelayFormatOpenAIResponses, relaytypes.RelayFormatOpenAI}, info.RequestConversionChain)
}

func TestPrepareResponsesRequestSystemPrompt(t *testing.T) {
	settings := model_setting.GetGlobalSettings()
	originalPassthrough := settings.PassThroughRequestEnabled
	settings.PassThroughRequestEnabled = false
	t.Cleanup(func() { settings.PassThroughRequestEnabled = originalPassthrough })

	tests := []struct {
		name             string
		mode             int
		channelPass      bool
		globalPass       bool
		paramOverride    map[string]any
		wantInstructions string
	}{
		{name: "native responses", mode: relayconstant.RelayModeResponses, wantInstructions: `"channel rules\nuser rules"`},
		{name: "compact is unchanged", mode: relayconstant.RelayModeResponsesCompact, wantInstructions: `"user rules"`},
		{name: "internal chat mode is unchanged", mode: relayconstant.RelayModeChatCompletions, wantInstructions: `"user rules"`},
		{name: "channel passthrough is unchanged", mode: relayconstant.RelayModeResponses, channelPass: true, wantInstructions: `"user rules"`},
		{name: "global passthrough is unchanged", mode: relayconstant.RelayModeResponses, globalPass: true, wantInstructions: `"user rules"`},
		{name: "parameter override wins", mode: relayconstant.RelayModeResponses, paramOverride: map[string]any{"instructions": "override rules"}, wantInstructions: `"override rules"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			settings.PassThroughRequestEnabled = tt.globalPass
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			const rawBody = `{"model":"gpt-4o","input":"hello","instructions":"user rules"}`
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(rawBody))
			c.Request.Header.Set("Content-Type", "application/json")
			common.SetContextKey(c, constant.ContextKeyOriginalModel, "gpt-4o")
			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
			common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{
				SystemPrompt: "channel rules", SystemPromptOverride: true, PassThroughBodyEnabled: tt.channelPass,
			})
			common.SetContextKey(c, constant.ContextKeyChannelParamOverride, tt.paramOverride)
			t.Cleanup(func() { common.CleanupBodyStorage(c) })
			var request dto.OpenAIResponsesRequest
			require.NoError(t, common.Unmarshal([]byte(rawBody), &request))
			info := relaycommon.GenRelayInfoResponses(c, &request)
			info.RelayMode = tt.mode

			// Retries must start from the original request, not append the prompt again.
			for range 2 {
				_, body, closer, apiErr := PrepareResponsesRequest(c, info, &request)
				require.Nil(t, apiErr)
				outbound, err := io.ReadAll(body)
				require.NoError(t, closer.Close())
				require.NoError(t, err)
				var prepared dto.OpenAIResponsesRequest
				require.NoError(t, common.Unmarshal(outbound, &prepared))
				assert.Equal(t, tt.wantInstructions, string(prepared.Instructions))
				assert.Equal(t, `"user rules"`, string(request.Instructions))
				if tt.channelPass || tt.globalPass {
					assert.Equal(t, rawBody, string(outbound))
				}
			}
		})
	}
}

func TestIsResponsesEventStreamContentType(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		want        bool
	}{
		{name: "plain", contentType: "text/event-stream", want: true},
		{name: "mixed case with charset", contentType: "Text/Event-Stream; charset=utf-8", want: true},
		{name: "json", contentType: "application/json", want: false},
		{name: "empty", contentType: "", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isResponsesEventStreamContentType(tt.contentType))
		})
	}
}

func TestRecalcQuotaFromRatiosIgnoresInvalidMultipliers(t *testing.T) {
	info := &relaycommon.RelayInfo{
		PriceData: hosttypes.PriceData{
			Quota: 100,
		},
	}
	info.PriceData.AddOtherRatio("duration", 2)

	quota, ok := recalcQuotaFromRatios(info, map[string]float64{
		"duration": 3,
		"zero":     0,
		"negative": -1,
		"nan":      math.NaN(),
		"inf":      math.Inf(1),
	})

	require.True(t, ok)
	assert.Equal(t, 150, quota)
	assert.True(t, info.PriceData.HasOtherRatio("duration"))
}

func TestRecalcQuotaFromRatiosRejectsAllInvalidAdjustedRatios(t *testing.T) {
	info := &relaycommon.RelayInfo{
		PriceData: hosttypes.PriceData{
			Quota: 100,
		},
	}
	info.PriceData.AddOtherRatio("duration", 2)

	quota, ok := recalcQuotaFromRatios(info, map[string]float64{
		"zero":     0,
		"negative": -1,
		"nan":      math.NaN(),
		"inf":      math.Inf(1),
	})

	require.False(t, ok)
	assert.Equal(t, 0, quota)
	assert.True(t, info.PriceData.HasOtherRatio("duration"))
}

func TestTextRequestViaResponsesConvertsClaudeDirectly(t *testing.T) {
	type capturedRequest struct {
		path string
		body []byte
	}
	captured := make(chan capturedRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		captured <- capturedRequest{path: r.URL.Path, body: body}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"resp_1",
			"object":"response",
			"status":"completed",
			"model":"gpt-5.6-sol",
			"output":[{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],
			"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}
		}`))
	}))
	defer server.Close()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	c.Request.Header.Set("Content-Type", "application/json")

	info := &relaycommon.RelayInfo{
		RelayMode:              relayconstant.RelayModeChatCompletions,
		RelayFormat:            relaytypes.RelayFormatClaude,
		OriginModelName:        "gpt-5.6-sol",
		RequestConversionChain: []relaytypes.RelayFormat{relaytypes.RelayFormatClaude},
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeOpenAI,
			ChannelBaseUrl:    server.URL,
			ApiKey:            "test-key",
			UpstreamModelName: "gpt-5.6-sol",
		},
	}
	adaptor := &openaichannel.Adaptor{}
	adaptor.Init(info)
	request := &dto.ClaudeRequest{
		Model:    "gpt-5.6-sol",
		Thinking: &dto.Thinking{Type: "adaptive", Display: "summarized"},
		Messages: []dto.ClaudeMessage{{Role: "user", Content: "hello"}},
	}

	usage, apiErr := textRequestViaResponses(c, info, adaptor, request)

	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, 5, usage.TotalTokens)
	assert.Equal(t, []relaytypes.RelayFormat{relaytypes.RelayFormatClaude, relaytypes.RelayFormatOpenAIResponses}, info.RequestConversionChain)

	upstream := <-captured
	assert.Equal(t, "/v1/responses", upstream.path)
	var upstreamBody map[string]any
	require.NoError(t, common.Unmarshal(upstream.body, &upstreamBody))
	assert.NotContains(t, upstreamBody, "messages")
	reasoning, ok := upstreamBody["reasoning"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "high", reasoning["effort"])
	assert.Equal(t, "detailed", reasoning["summary"])

	var response dto.ClaudeResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.Len(t, response.Content, 1)
	assert.Equal(t, "ok", response.Content[0].GetText())
}

func TestTextRequestViaResponsesPreservesFlatCustomTool(t *testing.T) {
	const flatTool = `{"type":"custom","name":"ApplyPatch","description":"Apply a patch","format":{"type":"grammar","syntax":"lark","definition":"start: \"x\""}}`
	const flatChoice = `{"type":"custom","name":"ApplyPatch"}`

	type capturedRequest struct {
		path string
		body []byte
	}
	captured := make(chan capturedRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		captured <- capturedRequest{path: r.URL.Path, body: body}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"resp_1",
			"object":"response",
			"status":"completed",
			"model":"gpt-test",
			"output":[{"type":"custom_tool_call","id":"ct_1","call_id":"call_1","name":"ApplyPatch","input":"*** Begin Patch\n*** End Patch"}],
			"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}
		}`))
	}))
	defer server.Close()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Request.Header.Set("Content-Type", "application/json")

	rawBody := []byte(`{"model":"gpt-test","messages":[{"role":"user","content":"edit"}],"tools":[` + flatTool + `],"tool_choice":` + flatChoice + `}`)
	var ingressReq dto.GeneralOpenAIRequest
	require.NoError(t, common.UnmarshalNoCopy(rawBody, &ingressReq))
	// TextHelper deep-copies the ingress request before every attempt.
	request, err := common.DeepCopy(&ingressReq)
	require.NoError(t, err)

	info := &relaycommon.RelayInfo{
		RelayMode:              relayconstant.RelayModeChatCompletions,
		RelayFormat:            relaytypes.RelayFormatOpenAI,
		OriginModelName:        "gpt-test",
		RequestConversionChain: []relaytypes.RelayFormat{relaytypes.RelayFormatOpenAI},
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeOpenAI,
			ChannelBaseUrl:    server.URL,
			ApiKey:            "test-key",
			UpstreamModelName: "gpt-test",
		},
	}
	adaptor := &openaichannel.Adaptor{}
	adaptor.Init(info)

	usage, apiErr := textRequestViaResponses(c, info, adaptor, request)

	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, 5, usage.TotalTokens)

	upstream := <-captured
	assert.Equal(t, "/v1/responses", upstream.path)
	var upstreamReq dto.OpenAIResponsesRequest
	require.NoError(t, common.Unmarshal(upstream.body, &upstreamReq))
	assert.JSONEq(t, "["+flatTool+"]", string(upstreamReq.Tools))
	assert.JSONEq(t, flatChoice, string(upstreamReq.ToolChoice))

	var response dto.OpenAITextResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.Len(t, response.Choices, 1)
	toolCalls := response.Choices[0].Message.ParseToolCalls()
	require.Len(t, toolCalls, 1)
	assert.Equal(t, dto.CustomType, toolCalls[0].Type)
	assert.JSONEq(t, `{"name":"ApplyPatch","input":"*** Begin Patch\n*** End Patch"}`, string(toolCalls[0].Custom))
}

func TestApplySystemPromptIfNeededSkipsToolLoadingMessages(t *testing.T) {
	tools := json.RawMessage(`[{"type":"function","function":{"name":"get_current_time","parameters":{"type":"object","properties":{"city":{"type":"string"}}}}}]`)
	toolLoading := dto.Message{Role: "system", Tools: tools}
	user := dto.Message{Role: "user", Content: "What time is it in Beijing?"}

	tests := []struct {
		name         string
		messages     []dto.Message
		wantMessages []dto.Message
		wantOverride bool
	}{
		{
			name:     "tool loading message alone is not a system prompt",
			messages: []dto.Message{toolLoading, user},
			wantMessages: []dto.Message{
				{Role: "system", Content: "Answer in English."},
				toolLoading,
				user,
			},
		},
		{
			name:     "override targets the real system prompt only",
			messages: []dto.Message{toolLoading, {Role: "system", Content: "You are Kimi."}, user},
			wantMessages: []dto.Message{
				toolLoading,
				{Role: "system", Content: "Answer in English.\nYou are Kimi."},
				user,
			},
			wantOverride: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			info := &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelSetting: dto.ChannelSettings{
						SystemPrompt:         "Answer in English.",
						SystemPromptOverride: true,
					},
				},
			}
			request := &dto.GeneralOpenAIRequest{
				Model:    "kimi-k3",
				Messages: append([]dto.Message(nil), tt.messages...),
			}

			applySystemPromptIfNeeded(c, info, request)

			require.Len(t, request.Messages, len(tt.wantMessages))
			for i, want := range tt.wantMessages {
				got := request.Messages[i]
				assert.Equal(t, want.Role, got.Role, "message %d role", i)
				assert.Equal(t, want.Content, got.Content, "message %d content", i)
				if len(want.Tools) > 0 {
					assert.JSONEq(t, string(want.Tools), string(got.Tools), "message %d tools", i)
				} else {
					assert.Empty(t, got.Tools, "message %d tools", i)
				}
			}
			_, overrideSet := common.GetContextKey(c, constant.ContextKeySystemPromptOverride)
			assert.Equal(t, tt.wantOverride, overrideSet)
		})
	}
}

func TestMessagesChatCacheControlByEndpoint(t *testing.T) {
	const raw = `{"model":"local-alias","max_tokens":16,"messages":[{"role":"user","content":[
		{"type":"text","text":"prefix","cache_control":{"type":"ephemeral","ttl":"1h"}},{"type":"text","text":"question"}]}]}`
	enabled, disabled := true, false
	for _, tc := range []struct {
		name, base, model string
		override          *bool
		keep              bool
	}{
		{"Claude bridge", "https://compatible.example", "claude-sonnet-4-5", nil, true},
		{"DashScope", "https://dashscope.aliyuncs.com/compatible-mode", "qwen-plus", nil, true},
		{"OpenRouter behind plain OpenAI", "https://openrouter.ai/api/", "anthropic/claude-sonnet-4.5", nil, true},
		{"strict compatible", "https://api.fireworks.ai/inference", "accounts/fireworks/models/glm-5p2", nil, false},
		{"strict Claude proxy", "https://compatible.example", "claude-sonnet-4-5", &disabled, false},
		{"explicit support", "https://compatible.example", "alias", &enabled, true},
		{"unknown proxy", "https://compatible.example", "gpt-5.6", nil, false},
		{"lookalike", "https://openrouter.ai.example/api", "qwen-plus", nil, false},
		{"official", "https://api.openai.com/", "claude-sonnet-4-5", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var req dto.ClaudeRequest
			require.NoError(t, common.Unmarshal([]byte(raw), &req))
			info := &relaycommon.RelayInfo{OriginModelName: req.Model, ChannelMeta: &relaycommon.ChannelMeta{
				ChannelType: constant.ChannelTypeOpenAI, ChannelBaseUrl: tc.base, UpstreamModelName: tc.model,
				ChannelOtherSettings: dto.ChannelOtherSettings{ChatCacheControl: tc.override},
			}}
			out, err := relayconvert.ConvertRequest(t.Context(), info, relaytypes.RelayFormatOpenAI, &req)
			require.NoError(t, err)
			wire, err := common.Marshal(out.Value)
			require.NoError(t, err)
			assert.NotContains(t, string(wire), "prompt_cache_breakpoint")
			assert.Equal(t, "question", gjson.GetBytes(wire, "messages.0.content.1.text").String())
			if tc.keep {
				assert.JSONEq(t, `{"type":"ephemeral","ttl":"1h"}`, gjson.GetBytes(wire, "messages.0.content.0.cache_control").Raw)
				assert.Equal(t, 1, strings.Count(string(wire), "cache_control"))
			} else {
				assert.NotContains(t, string(wire), "cache_control")
			}
		})
	}
}

func TestCustomOpenRouterChatCacheLifetime(t *testing.T) {
	req := &dto.OpenAIResponsesRequest{
		Model: "openai/gpt-5.6", Input: []byte(`"hi"`), PromptCacheOptions: []byte(`{"ttl":"12h"}`),
	}
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
		ChannelType: constant.ChannelTypeAdvancedCustom, ChannelBaseUrl: "https://openrouter.ai/api", UpstreamModelName: req.Model,
	}}
	out, err := relayconvert.ConvertRequest(t.Context(), info, relaytypes.RelayFormatOpenAI, req)
	require.NoError(t, err)
	assert.JSONEq(t, string(req.PromptCacheOptions), string(out.Value.(*dto.GeneralOpenAIRequest).PromptCacheOptions))
	assert.Empty(t, out.Diagnostics)
}

func TestClaudeExplicitBreakpointsByUpstream(t *testing.T) {
	const raw = `{
	"model":"alias","system":[{"type":"text","text":"prefix","cache_control":{"type":"ephemeral","ttl":"1h"}},{"type":"text","text":"suffix"}],
	"messages":[{"role":"user","content":[{"type":"text","text":"reference","cache_control":{"type":"ephemeral"}},{"type":"text","text":"question"}]},
	{"role":"assistant","content":[{"type":"tool_use","id":"t","name":"read","input":{}}]},
	{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":"result","cache_control":{"type":"ephemeral"}}]}]}`
	native := constant.GetChannelBaseURL(constant.ChannelTypeOpenAI)
	for _, tc := range []struct {
		name       string
		channel    int
		url, model string
		target     relaytypes.RelayFormat
		want       bool
	}{
		{"chat", constant.ChannelTypeOpenAI, native, "gpt-5.6-sol", relaytypes.RelayFormatOpenAI, true},
		{"responses", constant.ChannelTypeOpenAI, native + "/", "gpt-6.2-astra", relaytypes.RelayFormatOpenAIResponses, true},
		{"snapshot", constant.ChannelTypeOpenAI, native, "gpt-5.6-2026-07-01", relaytypes.RelayFormatOpenAIResponses, true},
		{"OpenRouter Responses", constant.ChannelTypeOpenRouter, "https://openrouter.ai/api", "anthropic/claude-sonnet-4", relaytypes.RelayFormatOpenAIResponses, true},
		{"old model", constant.ChannelTypeOpenAI, native, "gpt-5.5", relaytypes.RelayFormatOpenAI, false},
		{"unknown compat", constant.ChannelTypeOpenAI, "https://other.example", "gpt-5.6", relaytypes.RelayFormatOpenAIResponses, false},
		{"strict", constant.ChannelTypeOpenCode, "https://other.example", "glm-5.2", relaytypes.RelayFormatOpenAI, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var req dto.ClaudeRequest
			require.NoError(t, common.Unmarshal([]byte(raw), &req))
			info := &relaycommon.RelayInfo{OriginModelName: "alias", ChannelMeta: &relaycommon.ChannelMeta{ChannelType: tc.channel, ChannelBaseUrl: tc.url, UpstreamModelName: tc.model}}
			result, err := relayconvert.ConvertRequest(t.Context(), info, tc.target, &req)
			require.NoError(t, err)
			wire, err := common.Marshal(result.Value)
			require.NoError(t, err)
			assert.NotContains(t, string(wire), "cache_control")
			assert.NotContains(t, string(wire), "prompt_cache_options")
			if !tc.want {
				assert.NotContains(t, string(wire), "prompt_cache_breakpoint")
				return
			}
			paths := []string{"messages.0.content.0", "messages.1.content.0", "messages.3.content.0"}
			if tc.target == relaytypes.RelayFormatOpenAIResponses {
				paths = []string{"input.0.content.0", "input.1.content.0", "input.3.output.0"}
				assert.Equal(t, "developer", gjson.GetBytes(wire, "input.0.role").String())
				assert.False(t, gjson.GetBytes(wire, "instructions").Exists())
			}
			assert.Equal(t, len(paths), strings.Count(string(wire), `"prompt_cache_breakpoint"`))
			for _, path := range paths {
				assert.JSONEq(t, `{"mode":"explicit"}`, gjson.GetBytes(wire, path+".prompt_cache_breakpoint").Raw, path)
			}
		})
	}
}

func TestClaudeToolResultBreakpointFollowsImages(t *testing.T) {
	const image = `{"type":"image","source":{"type":"url","url":"https://example.test/i.png"}}`
	const mark = `,"cache_control":{"type":"ephemeral"}`
	for _, tc := range []struct{ name, results, path string }{
		{"image only", `{"type":"tool_result","tool_use_id":"a","content":[` + image + `]` + mark + `}`, "messages.1.content.0"},
		{"text and image", `{"type":"tool_result","tool_use_id":"a","content":[{"type":"text","text":"seen"},` + image + `]` + mark + `}`, "messages.1.content.0"},
		{"earlier parallel image", `{"type":"tool_result","tool_use_id":"a","content":[` + image + `]},{"type":"tool_result","tool_use_id":"b","content":"ok"` + mark + `}`, "messages.2.content.0"},
		{"later parallel result", `{"type":"tool_result","tool_use_id":"a","content":[` + image + `]` + mark + `},{"type":"tool_result","tool_use_id":"b","content":"ok"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var req dto.ClaudeRequest
			require.NoError(t, common.Unmarshal([]byte(`{"model":"gpt-5.6","messages":[{"role":"user","content":[`+tc.results+`,{"type":"text","text":"next"}]}]}`), &req))
			info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, ChannelBaseUrl: constant.GetChannelBaseURL(constant.ChannelTypeOpenAI), UpstreamModelName: req.Model}}
			out, err := relayconvert.ConvertRequest(t.Context(), info, relaytypes.RelayFormatOpenAI, &req)
			require.NoError(t, err)
			wire, err := common.Marshal(out.Value)
			require.NoError(t, err)
			assert.Contains(t, string(wire), "https://example.test/i.png")
			if tc.path == "" {
				assert.NotContains(t, string(wire), "prompt_cache_breakpoint")
				require.Len(t, out.Diagnostics, 1)
				assert.Equal(t, "cache_breakpoint_reordered", out.Diagnostics[0].Code)
				strict := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType: constant.ChannelTypeOpenAI, ChannelBaseUrl: info.ChannelBaseUrl, UpstreamModelName: req.Model,
					ChannelOtherSettings: dto.ChannelOtherSettings{ToolLossPolicy: "strict"},
				}}
				_, err = relayconvert.ConvertRequest(t.Context(), strict, relaytypes.RelayFormatOpenAI, &req)
				var loss *relaytypes.ConversionLossError
				require.ErrorAs(t, err, &loss)
				assert.Equal(t, out.Diagnostics, loss.Diagnostics)
				return
			}
			assert.Equal(t, 1, strings.Count(string(wire), "prompt_cache_breakpoint"))
			assert.Equal(t, "image_url", gjson.GetBytes(wire, tc.path+".type").String())
			assert.Equal(t, "explicit", gjson.GetBytes(wire, tc.path+".prompt_cache_breakpoint.mode").String())
		})
	}
}
