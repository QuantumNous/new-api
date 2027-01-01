package relayconvert

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	sharedgemini "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/gemini"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAICacheBreakpointRoundTrip(t *testing.T) {
	var chat dto.GeneralOpenAIRequest
	require.NoError(t, kitutil.Unmarshal([]byte(`{
	"model":"gpt-5.6","prompt_cache_key":"stable","prompt_cache_options":{"mode":"explicit","ttl":"30m"},"prompt_cache_retention":"24h",
	"messages":[
	{"role":"developer","content":[{"type":"text","text":"rules","prompt_cache_breakpoint":{"mode":"explicit"}},{"type":"text","text":"rest"}]},
	{"role":"user","content":[{"type":"text","text":"prefix","prompt_cache_breakpoint":{"mode":"explicit","ttl":"12h"}},{"type":"text","text":"question"}]},
	{"role":"tool","tool_call_id":"fc","content":[{"type":"text","text":"result","prompt_cache_breakpoint":{"mode":"explicit"}}]}
	]}`), &chat))
	res, err := ChatCompletionsRequestToResponsesRequest(&chat)
	require.NoError(t, err)
	assert.Empty(t, res.Instructions)
	assert.JSONEq(t, `[{"role":"developer","content":[{"type":"input_text","text":"rules","prompt_cache_breakpoint":{"mode":"explicit"}},{"type":"input_text","text":"rest"}]},
	{"role":"user","content":[{"type":"input_text","text":"prefix","prompt_cache_breakpoint":{"mode":"explicit","ttl":"12h"}},{"type":"input_text","text":"question"}]},
	{"type":"function_call_output","call_id":"fc","output":[{"type":"input_text","text":"result","prompt_cache_breakpoint":{"mode":"explicit"}}]}]`, string(res.Input))
	out, err := ResponsesRequestToChatCompletionsRequest(res)
	require.NoError(t, err)
	assert.Equal(t, chat.PromptCacheKey, out.PromptCacheKey)
	assert.JSONEq(t, string(chat.PromptCacheOptions), string(out.PromptCacheOptions))
	assert.JSONEq(t, string(chat.PromptCacheRetention), string(out.PromptCacheRetention))
	want, err := kitutil.Marshal(chat.Messages)
	require.NoError(t, err)
	got, err := kitutil.Marshal(out.Messages)
	require.NoError(t, err)
	assert.JSONEq(t, string(want), string(got))
}

func TestResponsesPrewarmCannotBecomeGeneration(t *testing.T) {
	for _, target := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatClaude, types.RelayFormatGemini} {
		t.Run(string(target), func(t *testing.T) {
			req := &dto.OpenAIResponsesRequest{Model: "target", Input: []byte(`"hi"`), MaxOutputTokens: kitutil.GetPointer(uint(32)), PromptCacheOptions: []byte(`{"prewarm":true}`)}
			_, err := ConvertRequest(t.Context(), nil, target, req)
			require.ErrorContains(t, err, "prompt_cache_options.prewarm")
			var loss *types.ConversionLossError
			require.ErrorAs(t, err, &loss)
		})
	}
}

func TestResponsesCacheOptionLoss(t *testing.T) {
	for _, target := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatClaude, types.RelayFormatGemini} {
		for _, policy := range []types.ConversionLossPolicy{types.ConversionLossPolicyAllow, types.ConversionLossPolicySafe, types.ConversionLossPolicyStrict} {
			t.Run(string(target)+"/"+string(policy), func(t *testing.T) {
				req := &dto.OpenAIResponsesRequest{
					Model: "target", Input: []byte(`"question"`), MaxOutputTokens: kitutil.GetPointer(uint(32)),
					PromptCacheOptions: []byte(`{"ttl":"12h","comparison_response_id":"resp_123"}`),
				}
				result, err := ConvertRequest(t.Context(), cacheMeta(policy), target, req)
				if policy == types.ConversionLossPolicyStrict {
					var loss *types.ConversionLossError
					require.ErrorAs(t, err, &loss)
					assert.Len(t, loss.Diagnostics, 2)
					return
				}
				require.NoError(t, err)
				require.Len(t, result.Diagnostics, 2)
				assert.Equal(t, "prompt_cache_options.comparison_response_id", result.Diagnostics[0].Path)
				assert.Equal(t, "prompt_cache_options.ttl", result.Diagnostics[1].Path)
				body, err := kitutil.Marshal(result.Value)
				require.NoError(t, err)
				assert.Contains(t, string(body), "question")
				assert.NotContains(t, string(body), "prompt_cache_options")
			})
		}
	}
	req := &dto.OpenAIResponsesRequest{Model: "openai/gpt-5.6", Input: []byte(`"hi"`), PromptCacheOptions: []byte(`{"mode":"implicit","ttl":"12h"}`)}
	meta := &convmeta.Values{Options: &convmeta.Options{OpenRouterDialect: true, ToolLossPolicy: types.ConversionLossPolicyStrict}}
	out, err := ConvertRequest(t.Context(), meta, types.RelayFormatOpenAI, req)
	require.NoError(t, err)
	assert.JSONEq(t, string(req.PromptCacheOptions), string(out.Value.(*dto.GeneralOpenAIRequest).PromptCacheOptions))
	assert.Empty(t, out.Diagnostics)
}

func TestResponsesExistingCacheOptionsStayCompatible(t *testing.T) {
	for _, target := range []types.RelayFormat{types.RelayFormatClaude, types.RelayFormatGemini} {
		for _, mode := range []string{"implicit", "explicit"} {
			req := &dto.OpenAIResponsesRequest{
				Model: "target", Input: []byte(`"question"`), MaxOutputTokens: kitutil.GetPointer(uint(32)),
				PromptCacheOptions: []byte(`{"mode":"` + mode + `","ttl":"30m"}`),
			}
			got, err := ConvertRequest(t.Context(), cacheMeta(types.ConversionLossPolicyStrict), target, req)
			require.NoError(t, err, "%s %s", target, mode)
			body, err := kitutil.Marshal(got.Value)
			require.NoError(t, err)
			assert.NotContains(t, string(body), "prompt_cache_options")
			assert.Contains(t, string(body), "question")
		}
	}
}

func TestOpenAICachePrefixOrder(t *testing.T) {
	var chat dto.GeneralOpenAIRequest
	require.NoError(t, kitutil.Unmarshal([]byte(`{"model":"gpt-5.6","messages":[
		{"role":"user","content":[{"type":"text","text":"start","prompt_cache_breakpoint":{"mode":"explicit"}}]},
		{"role":"assistant","content":"reply"},{"role":"system","content":"later"}]}`), &chat))
	res, err := ChatCompletionsRequestToResponsesRequest(&chat)
	require.NoError(t, err)
	assert.Empty(t, res.Instructions)
	assert.JSONEq(t, `[{"role":"user","content":[{"type":"input_text","text":"start","prompt_cache_breakpoint":{"mode":"explicit"}}]},
		{"role":"assistant","content":"reply"},{"role":"system","content":"later"}]`, string(res.Input))
}

func TestResponsesCachePrefixCannotLoseEarlierMedia(t *testing.T) {
	const mark = `{"type":"input_text","text":"marked","prompt_cache_breakpoint":{"mode":"explicit"}}`
	const media = `{"type":"function_call_output","call_id":"a","output":[{"type":"input_image","image_url":"https://example.test/i.png"}]}`
	for _, tc := range []struct{ name, input string }{
		{"parallel calls", `[` + media + `,{"type":"function_call_output","call_id":"b","output":[` + mark + `]}]`},
		{"parallel custom call", `[` + media + `,{"type":"custom_tool_call_output","call_id":"b","output":[` + mark + `]}]`},
		{"same message", `[{"role":"user","content":[{"type":"input_file"},` + mark + `]}]`},
		{"earlier message", `[{"role":"user","content":[{"type":"input_file"}]},{"role":"user","content":[` + mark + `]}]`},
		{"earlier tool result", `[{"type":"function_call_output","call_id":"a","output":[{"type":"input_file"}]},{"role":"user","content":[` + mark + `]}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ResponsesRequestToChatCompletionsRequest(&dto.OpenAIResponsesRequest{Model: "gpt-5.6", Input: []byte(tc.input)})
			require.ErrorContains(t, err, "prompt_cache_breakpoint")
		})
	}
	res, err := ResponsesRequestToChatCompletionsRequest(&dto.OpenAIResponsesRequest{Model: "gpt-5.6", Input: []byte(`[{"role":"user","content":[` + mark + `,{"type":"input_file"}]}]`)})
	require.NoError(t, err)
	require.Len(t, res.Messages, 1)
	parts := res.Messages[0].ParseContent()
	require.Len(t, parts, 1)
	assert.JSONEq(t, `{"mode":"explicit"}`, string(parts[0].PromptCacheBreakpoint))
}

func TestOpenAIMarkedImageRoundTrip(t *testing.T) {
	const mark = `{"mode":"explicit"}`
	msg := dto.Message{Role: "user", Content: []dto.MediaContent{{Type: "image_url", ImageUrl: &dto.MessageImageUrl{Url: "https://example.com/ref.png", Detail: "high"}, PromptCacheBreakpoint: []byte(mark)}}}
	out, err := ChatCompletionsRequestToResponsesRequest(&dto.GeneralOpenAIRequest{Model: "gpt-5.6", Messages: []dto.Message{msg}})
	require.NoError(t, err)
	assert.Empty(t, out.PromptCacheOptions)
	assert.JSONEq(t, `[{"role":"user","content":[{"type":"input_image","image_url":"https://example.com/ref.png","detail":"high","prompt_cache_breakpoint":{"mode":"explicit"}}]}]`, string(out.Input))
	back, err := ResponsesRequestToChatCompletionsRequest(out)
	require.NoError(t, err)
	require.Len(t, back.Messages, 1)
	parts := back.Messages[0].ParseContent()
	require.Len(t, parts, 1)
	assert.JSONEq(t, mark, string(parts[0].PromptCacheBreakpoint))
}

func TestResponsesChatJSONSchemaRoundTrip(t *testing.T) {
	const schema = `{"type":"object","properties":{"z":{"type":"string"},"a":{"type":"integer"}}}`
	const fields = `"name":"answer","description":"example","strict":false,"schema":` + schema
	const flat = `{"format":{"type":"json_schema",` + fields + `}}`
	for _, tc := range []struct{ name, text string }{
		{"flat", flat},
		{"legacy wrapper", `{"format":{"type":"json_schema","json_schema":{` + fields + `}}}`},
		{"outer values win", `{"format":{"type":"json_schema","name":"answer","strict":false,"json_schema":{"type":"json_schema","name":"old","strict":true,"description":"example","schema":` + schema + `}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chat, err := ResponsesRequestToChatCompletionsRequest(&dto.OpenAIResponsesRequest{Model: "gpt-test", Input: []byte(`"hi"`), Text: []byte(tc.text)})
			require.NoError(t, err)
			require.NotNil(t, chat.ResponseFormat)
			assert.Equal(t, "json_schema", chat.ResponseFormat.Type)
			assert.JSONEq(t, `{`+fields+`}`, string(chat.ResponseFormat.JsonSchema))
			assert.Equal(t, schema, string(kitutil.ObjectMember(chat.ResponseFormat.JsonSchema, "schema")))
			back, err := ChatCompletionsRequestToResponsesRequest(chat)
			require.NoError(t, err)
			assert.JSONEq(t, flat, string(back.Text))
			assert.Contains(t, string(back.Text), schema)
		})
	}
}

func TestClaudeMessagesToOpenAIChatPreservesAssistantTextWithToolCalls(t *testing.T) {
	text := "I will look that up."
	request := dto.ClaudeRequest{
		Model: "claude-test",
		Messages: []dto.ClaudeMessage{
			{
				Role: "assistant",
				Content: []dto.ClaudeMediaMessage{
					{Type: "text", Text: &text},
					{
						Type:  "tool_use",
						Id:    "call_1",
						Name:  "lookup",
						Input: map[string]any{"query": "weather"},
					},
				},
			},
		},
	}

	result, err := ConvertRequest(
		context.Background(),
		&convmeta.Values{},
		types.RelayFormatOpenAI,
		&request,
	)
	require.NoError(t, err)

	converted, ok := result.Value.(*dto.GeneralOpenAIRequest)
	require.True(t, ok)
	require.Len(t, converted.Messages, 1)

	assistant := converted.Messages[0]
	assert.Equal(t, "assistant", assistant.Role)
	toolCalls := assistant.ParseToolCalls()
	require.Len(t, toolCalls, 1)
	assert.Equal(t, "call_1", toolCalls[0].ID)
	require.Len(t, assistant.ParseContent(), 1)
	assert.Equal(t, "text", assistant.ParseContent()[0].Type)
	assert.Equal(t, text, assistant.ParseContent()[0].Text)
}

func TestClaudeMessagesToOpenAIChatKeepsToolOnlyContentEmpty(t *testing.T) {
	request := dto.ClaudeRequest{
		Model: "claude-test",
		Messages: []dto.ClaudeMessage{
			{
				Role: "assistant",
				Content: []dto.ClaudeMediaMessage{
					{
						Type:  "tool_use",
						Id:    "call_1",
						Name:  "lookup",
						Input: map[string]any{"query": "weather"},
					},
				},
			},
		},
	}

	result, err := ConvertRequest(
		context.Background(),
		&convmeta.Values{},
		types.RelayFormatOpenAI,
		&request,
	)
	require.NoError(t, err)

	converted, ok := result.Value.(*dto.GeneralOpenAIRequest)
	require.True(t, ok)
	require.Len(t, converted.Messages, 1)

	assistant := converted.Messages[0]
	assert.Empty(t, assistant.ParseContent())
	toolCalls := assistant.ParseToolCalls()
	require.Len(t, toolCalls, 1)
	assert.Equal(t, "call_1", toolCalls[0].ID)
}

func TestRequestConverterRegistryListsSupportedTextConverters(t *testing.T) {
	tests := []struct {
		converter      string
		from           types.RelayFormat
		to             types.RelayFormat
		quality        RequestConverterQuality
		stepConverters []string
		advancedCustom bool
	}{
		{converter: ConverterClaudeMessagesToOpenAIChat, from: types.RelayFormatClaude, to: types.RelayFormatOpenAI, quality: RequestConverterQualityFair, advancedCustom: true},
		{converter: ConverterGeminiContentToOpenAIChat, from: types.RelayFormatGemini, to: types.RelayFormatOpenAI, quality: RequestConverterQualityFair, advancedCustom: true},
		{converter: ConverterOpenAIChatToClaudeMessages, from: types.RelayFormatOpenAI, to: types.RelayFormatClaude, quality: RequestConverterQualityFair, advancedCustom: true},
		{converter: ConverterOpenAIChatToGeminiContent, from: types.RelayFormatOpenAI, to: types.RelayFormatGemini, quality: RequestConverterQualityFair, advancedCustom: true},
		{converter: ConverterOpenAIChatToOpenAIResponses, from: types.RelayFormatOpenAI, to: types.RelayFormatOpenAIResponses, quality: RequestConverterQualityGood, advancedCustom: true},
		{converter: ConverterOpenAIResponsesToOpenAIChat, from: types.RelayFormatOpenAIResponses, to: types.RelayFormatOpenAI, quality: RequestConverterQualityGood, advancedCustom: true},
		{
			converter: requestConverterClaudeToGemini,
			from:      types.RelayFormatClaude,
			to:        types.RelayFormatGemini,
			quality:   RequestConverterQualityDiscouraged,
			stepConverters: []string{
				ConverterClaudeMessagesToOpenAIChat,
				ConverterOpenAIChatToGeminiContent,
			},
		},
		{
			converter:      requestConverterClaudeToResponses,
			from:           types.RelayFormatClaude,
			to:             types.RelayFormatOpenAIResponses,
			quality:        RequestConverterQualityFair,
			advancedCustom: true,
		},
		{
			converter: requestConverterGeminiToClaude,
			from:      types.RelayFormatGemini,
			to:        types.RelayFormatClaude,
			quality:   RequestConverterQualityDiscouraged,
			stepConverters: []string{
				ConverterGeminiContentToOpenAIChat,
				ConverterOpenAIChatToClaudeMessages,
			},
		},
		{
			converter: requestConverterGeminiToResponses,
			from:      types.RelayFormatGemini,
			to:        types.RelayFormatOpenAIResponses,
			quality:   RequestConverterQualityFair,
			stepConverters: []string{
				ConverterGeminiContentToOpenAIChat,
				ConverterOpenAIChatToOpenAIResponses,
			},
			advancedCustom: true,
		},
		{
			converter:      requestConverterResponsesToClaude,
			from:           types.RelayFormatOpenAIResponses,
			to:             types.RelayFormatClaude,
			quality:        RequestConverterQualityFair,
			advancedCustom: true,
		},
		{
			converter:      ConverterOpenAIResponsesToGemini,
			from:           types.RelayFormatOpenAIResponses,
			to:             types.RelayFormatGemini,
			quality:        RequestConverterQualityFair,
			advancedCustom: true,
		},
	}

	require.Len(t, requestConverters, len(tests))

	for _, tt := range tests {
		t.Run(tt.converter, func(t *testing.T) {
			spec, ok := LookupRequestConverter(tt.converter)

			require.True(t, ok)
			assert.Equal(t, tt.converter, spec.ID)
			assert.Equal(t, tt.from, spec.From)
			assert.Equal(t, tt.to, spec.To)
			assert.Equal(t, tt.quality, spec.Quality)
			assert.Equal(t, tt.stepConverters, spec.StepConverters)
			if len(tt.stepConverters) == 0 {
				assert.NotNil(t, spec.Convert)
			} else {
				assert.Nil(t, spec.Convert)
			}
			assert.Equal(t, tt.advancedCustom, dto.IsAdvancedCustomConverterAllowed(tt.converter))
		})
	}
}

func TestConvertRequestToTargetRecordsConversionChain(t *testing.T) {
	info := &convmeta.Values{
		ConversionChain: []types.RelayFormat{types.RelayFormatOpenAI},
	}
	req := &dto.GeneralOpenAIRequest{
		Model: "gpt-test",
		Messages: []dto.Message{
			{Role: "user", Content: "hello"},
		},
	}

	result, err := ConvertRequest(nil, info, types.RelayFormatOpenAIResponses, req)

	require.NoError(t, err)
	require.IsType(t, &dto.OpenAIResponsesRequest{}, result.Value)
	assert.Equal(t, types.RelayFormatOpenAI, result.From)
	assert.Equal(t, types.RelayFormat(types.RelayFormatOpenAIResponses), result.To)
	assert.Equal(t, ConverterOpenAIChatToOpenAIResponses, result.Converter)
	assert.Equal(t, RequestConverterQualityGood, result.Quality)
	assert.Equal(t, []RequestStep{
		{
			Converter: ConverterOpenAIChatToOpenAIResponses,
			From:      types.RelayFormatOpenAI,
			To:        types.RelayFormatOpenAIResponses,
		},
	}, result.Steps)
	assert.Equal(t, []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses}, info.ConversionChain)
}

func TestConvertRequestChatToResponsesCustomTools(t *testing.T) {
	const flatTool = `{"type":"custom","name":"ApplyPatch","description":"Apply a patch","format":{"type":"grammar","syntax":"lark","definition":"start: \"x\""}}`
	const nestedTool = `{"type":"custom","custom":{"name":"ApplyPatch","description":"Apply a patch","format":{"type":"grammar","grammar":{"syntax":"lark","definition":"start: \"x\""}}}}`
	const flatChoice = `{"type":"custom","name":"ApplyPatch"}`
	const nestedChoice = `{"type":"custom","custom":{"name":"ApplyPatch"}}`

	for _, tc := range []struct {
		name, tool, choice, wantTool, wantChoice string
	}{
		{"flat tool and choice", flatTool, flatChoice, flatTool, flatChoice},
		{"nested tool and flat choice", nestedTool, flatChoice, flatTool, flatChoice},
		{"flat tool and nested choice", flatTool, nestedChoice, flatTool, flatChoice},
		{
			"nested takes precedence over flat",
			`{"type":"custom","name":"FlatPatch","custom":{"name":"ApplyPatch","description":"Apply a patch","format":{"type":"grammar","grammar":{"syntax":"lark","definition":"start: \"x\""}}}}`,
			`{"type":"custom","name":"FlatPatch","custom":{"name":"ApplyPatch"}}`,
			flatTool,
			flatChoice,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var req dto.GeneralOpenAIRequest
			require.NoError(t, kitutil.UnmarshalJsonStr(`{
				"model":"gpt-test","messages":[{"role":"user","content":"edit"}],
				"tools":[`+tc.tool+`],"tool_choice":`+tc.choice+`
			}`, &req))

			result, err := ConvertRequest(t.Context(), nil, types.RelayFormatOpenAIResponses, &req)
			require.NoError(t, err)
			responses, ok := result.Value.(*dto.OpenAIResponsesRequest)
			require.True(t, ok)
			assert.JSONEq(t, "["+tc.wantTool+"]", string(responses.Tools))
			assert.JSONEq(t, tc.wantChoice, string(responses.ToolChoice))
		})
	}
}

func TestConvertRequestRejectsInvalidChatCustomTools(t *testing.T) {
	for _, tc := range []struct {
		name    string
		target  types.RelayFormat
		fields  string
		wantErr string
	}{
		{"missing name", types.RelayFormatOpenAIResponses, `"tools":[{"type":"custom","format":{"type":"text"}}]`, "tools[0]"},
		{"non-string name", types.RelayFormatOpenAIResponses, `"tools":[{"type":"custom","name":123}]`, "tools[0]"},
		{"empty nested custom does not fall back to flat", types.RelayFormatOpenAIResponses, `"tools":[{"type":"custom","custom":{},"name":"edit"}]`, "tools[0]"},
		{"blank choice", types.RelayFormatOpenAIResponses, `"tools":[{"type":"custom","custom":{"name":"edit"}}],"tool_choice":{"type":"custom","name":" "}`, "tool_choice"},
		{"non-string choice name", types.RelayFormatOpenAIResponses, `"tools":[{"type":"custom","name":"edit"}],"tool_choice":{"type":"custom","name":123}`, "tool_choice"},
		{"unsupported tool", types.RelayFormatOpenAIResponses, `"tools":[{"type":"unknown","name":"edit"}]`, "unsupported type"},
		{"flat custom tool rejected for claude", types.RelayFormatClaude, `"tools":[{"type":"custom","name":"ApplyPatch","format":{"type":"text"}}]`, "without a native payload"},
		{"flat custom choice rejected for claude", types.RelayFormatClaude, `"tools":[{"type":"custom","custom":{"name":"ApplyPatch"}}],"tool_choice":{"type":"custom","name":"ApplyPatch"}`, "tool_choice"},
		{"flat custom tool rejected for gemini", types.RelayFormatGemini, `"tools":[{"type":"custom","name":"ApplyPatch","format":{"type":"text"}}]`, "without a native payload"},
		{"flat custom choice rejected for gemini", types.RelayFormatGemini, `"tools":[{"type":"custom","custom":{"name":"ApplyPatch"}}],"tool_choice":{"type":"custom","name":"ApplyPatch"}`, "tool_choice"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var req dto.GeneralOpenAIRequest
			require.NoError(t, kitutil.UnmarshalJsonStr(`{"model":"gpt-test",`+tc.fields+`}`, &req))
			_, err := ConvertRequest(t.Context(), nil, tc.target, &req)
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestConvertRequestClaudeToResponsesUsesDirectPath(t *testing.T) {
	info := &convmeta.Values{
		ConversionChain: []types.RelayFormat{types.RelayFormatClaude},
	}
	req := &dto.ClaudeRequest{
		Model: "claude-test",
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: "hello"},
		},
	}

	result, err := ConvertRequest(nil, info, types.RelayFormatOpenAIResponses, req)

	require.NoError(t, err)
	require.IsType(t, &dto.OpenAIResponsesRequest{}, result.Value)
	assert.Equal(t, types.RelayFormat(types.RelayFormatClaude), result.From)
	assert.Equal(t, types.RelayFormat(types.RelayFormatOpenAIResponses), result.To)
	assert.Equal(t, requestConverterClaudeToResponses, result.Converter)
	assert.Equal(t, RequestConverterQualityFair, result.Quality)
	assert.Equal(t, []RequestStep{
		{
			Converter: requestConverterClaudeToResponses,
			From:      types.RelayFormatClaude,
			To:        types.RelayFormatOpenAIResponses,
		},
	}, result.Steps)
	assert.Equal(t, []types.RelayFormat{types.RelayFormatClaude, types.RelayFormatOpenAIResponses}, info.ConversionChain)
}

func TestConvertRequestClaudeToChatResolvesToolResultNames(t *testing.T) {
	req := &dto.ClaudeRequest{
		Model: "claude-test",
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: []dto.ClaudeMediaMessage{
				{Type: "tool_result", ToolUseId: "call_1", Content: "before call"},
			}},
			{Role: "assistant", Content: []dto.ClaudeMediaMessage{
				{Type: "tool_use", Id: "call_1", Name: "first", Input: map[string]any{}},
			}},
			{Role: "user", Content: []dto.ClaudeMediaMessage{
				{Type: "tool_result", ToolUseId: "call_1", Content: "after call"},
				{Type: "tool_result", ToolUseId: "missing", Content: "unknown"},
				{Type: "tool_result", ToolUseId: "call_1", Name: "explicit", Content: "named"},
			}},
			{Role: "assistant", Content: []dto.ClaudeMediaMessage{
				{Type: "tool_use", Id: "call_1", Name: "later", Input: map[string]any{}},
			}},
		},
	}

	result, err := ConvertRequestByID(nil, nil, ConverterClaudeMessagesToOpenAIChat, req)
	require.NoError(t, err)
	chatReq, ok := result.Value.(*dto.GeneralOpenAIRequest)
	require.True(t, ok)
	require.Len(t, chatReq.Messages, 6)
	for _, tt := range []struct {
		index int
		id    string
		name  string
	}{
		{0, "call_1", "first"},
		{2, "call_1", "first"},
		{3, "missing", ""},
		{4, "call_1", "explicit"},
	} {
		message := chatReq.Messages[tt.index]
		assert.Equal(t, "tool", message.Role)
		assert.Equal(t, tt.id, message.ToolCallId)
		require.NotNil(t, message.Name)
		assert.Equal(t, tt.name, *message.Name)
	}
	assert.Equal(t, "assistant", chatReq.Messages[1].Role)
	assert.Equal(t, "assistant", chatReq.Messages[5].Role)
}

func TestConvertRequestClaudeToResponsesPreservesMixedBlockOrder(t *testing.T) {
	info := &convmeta.Values{ConversionChain: []types.RelayFormat{types.RelayFormatClaude}}
	stream := true
	strict := true
	maxTokens := uint(4096)
	req := &dto.ClaudeRequest{
		Model:     "gpt-test",
		System:    []dto.ClaudeMediaMessage{{Type: "text", Text: kitutil.GetPointer("system ")}, {Type: "text", Text: kitutil.GetPointer("rules")}},
		MaxTokens: &maxTokens,
		Stream:    &stream,
		Tools: []dto.Tool{{
			Name:        "lookup",
			Description: "Look up a value",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}}}`),
			Strict:      &strict,
		}},
		ToolChoice: dto.ClaudeToolChoice{Type: "tool", Name: "lookup", DisableParallelToolUse: true},
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: []dto.ClaudeMediaMessage{{Type: "text", Text: kitutil.GetPointer("question")}}},
			{Role: "assistant", Content: []dto.ClaudeMediaMessage{
				{Type: "text", Text: kitutil.GetPointer("before")},
				{Type: "tool_use", Id: "call_1", Name: "lookup", Input: map[string]any{"q": "x"}},
				{Type: "text", Text: kitutil.GetPointer("after")},
			}},
			{Role: "user", Content: []dto.ClaudeMediaMessage{
				{Type: "tool_result", ToolUseId: "call_1", Content: "result"},
				{Type: "text", Text: kitutil.GetPointer("continue")},
			}},
		},
	}

	result, err := ConvertRequest(nil, info, types.RelayFormatOpenAIResponses, req)
	require.NoError(t, err)
	responsesReq := result.Value.(*dto.OpenAIResponsesRequest)
	assert.Equal(t, "gpt-test", responsesReq.Model)
	assert.Equal(t, maxTokens, *responsesReq.MaxOutputTokens)
	assert.True(t, *responsesReq.Stream)
	assert.JSONEq(t, `"system rules"`, string(responsesReq.Instructions))
	assert.JSONEq(t, `[{"type":"function","name":"lookup","description":"Look up a value","parameters":{"type":"object","properties":{"q":{"type":"string"}}},"strict":true}]`, string(responsesReq.Tools))
	assert.JSONEq(t, `{"type":"function","name":"lookup"}`, string(responsesReq.ToolChoice))
	assert.JSONEq(t, `false`, string(responsesReq.ParallelToolCalls))

	var input []map[string]any
	require.NoError(t, kitutil.Unmarshal(responsesReq.Input, &input))
	require.Len(t, input, 6)
	assert.Equal(t, "user", input[0]["role"])
	assert.Equal(t, "question", inputContentText(t, input[0]))
	assert.Equal(t, "assistant", input[1]["role"])
	assert.Equal(t, "before", inputContentText(t, input[1]))
	assert.Equal(t, "function_call", input[2]["type"])
	assert.Equal(t, "call_1", input[2]["call_id"])
	assert.Equal(t, "lookup", input[2]["name"])
	assert.JSONEq(t, `{"q":"x"}`, input[2]["arguments"].(string))
	assert.Equal(t, "assistant", input[3]["role"])
	assert.Equal(t, "after", inputContentText(t, input[3]))
	assert.Equal(t, "function_call_output", input[4]["type"])
	assert.Equal(t, "result", input[4]["output"])
	assert.Equal(t, "user", input[5]["role"])
	assert.Equal(t, "continue", inputContentText(t, input[5]))
}

func TestConvertRequestClaudeToResponsesDefaultsImageDetail(t *testing.T) {
	const imageData = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+Xoy8AAAAASUVORK5CYII="
	req := &dto.ClaudeRequest{
		Model: "gpt-test",
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: []dto.ClaudeMediaMessage{{
				Type:   "image",
				Source: &dto.ClaudeMessageSource{Type: "url", Url: "https://example.test/a.png"},
			}}},
			{Role: "assistant", Content: []dto.ClaudeMediaMessage{{
				Type: "tool_use", Id: "call_1", Name: "screenshot", Input: map[string]any{},
			}}},
			{Role: "user", Content: []dto.ClaudeMediaMessage{{
				Type: "tool_result", ToolUseId: "call_1",
				Content: []dto.ClaudeMediaMessage{{
					Type:   "image",
					Source: &dto.ClaudeMessageSource{Type: "base64", MediaType: "image/png", Data: imageData},
				}},
			}}},
		},
	}

	result, err := ConvertRequestByID(context.Background(), nil, ConverterClaudeMessagesToOpenAIResponses, req)
	require.NoError(t, err)
	responsesReq, ok := result.Value.(*dto.OpenAIResponsesRequest)
	require.True(t, ok)
	assert.JSONEq(t, `[
		{"role":"user","content":[
			{"type":"input_image","image_url":"https://example.test/a.png","detail":"auto"}
		]},
		{"type":"function_call","call_id":"call_1","name":"screenshot","arguments":"{}"},
		{"type":"function_call_output","call_id":"call_1","output":[
			{"type":"input_image","image_url":"data:image/png;base64,`+imageData+`","detail":"auto"}
		]}
	]`, string(responsesReq.Input))
}

func TestConvertRequestClaudeToResponsesDropsIncompatibleContextManagement(t *testing.T) {
	req := &dto.ClaudeRequest{
		Model: "gpt-test",
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: "hello"},
		},
		ContextManagement: mustRawMessage(t, map[string]any{
			"edits": []map[string]any{{"type": "clear_tool_uses_20250919"}},
		}),
	}

	result, err := ConvertRequest(nil, nil, types.RelayFormatOpenAIResponses, req)

	require.NoError(t, err)
	responsesReq, ok := result.Value.(*dto.OpenAIResponsesRequest)
	require.True(t, ok)
	assert.Empty(t, responsesReq.ContextManagement)
}

func TestConvertRequestClaudeAdaptiveThinkingPreservesEffort(t *testing.T) {
	tests := []struct {
		name         string
		outputConfig []byte
		wantEffort   string
	}{
		{name: "adaptive default", wantEffort: "high"},
		{name: "explicit low", outputConfig: mustRawMessage(t, map[string]any{"effort": "low"}), wantEffort: "low"},
		{name: "explicit xhigh", outputConfig: mustRawMessage(t, map[string]any{"effort": "xhigh"}), wantEffort: "xhigh"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := &convmeta.Values{
				OriginModelName: "gpt-5.6-sol",
				ConversionChain: []types.RelayFormat{types.RelayFormatClaude},
			}
			req := &dto.ClaudeRequest{
				Model:        "gpt-5.6-sol",
				OutputConfig: tt.outputConfig,
				Thinking:     &dto.Thinking{Type: "adaptive", Display: "summarized"},
				Messages: []dto.ClaudeMessage{
					{Role: "user", Content: "hello"},
				},
			}

			result, err := ConvertRequest(nil, info, types.RelayFormatOpenAIResponses, req)

			require.NoError(t, err)
			responsesReq, ok := result.Value.(*dto.OpenAIResponsesRequest)
			require.True(t, ok)
			require.NotNil(t, responsesReq.Reasoning)
			assert.Equal(t, tt.wantEffort, responsesReq.Reasoning.Effort)
			assert.Equal(t, "detailed", responsesReq.Reasoning.Summary)
			assert.Equal(t, tt.wantEffort, info.GetReasoningEffort())
		})
	}
}

func TestGeminiThinkingLevelCaseInsensitiveAcrossPaths(t *testing.T) {
	newRequest := func(level string) *dto.GeminiChatRequest {
		return &dto.GeminiChatRequest{
			Contents: []dto.GeminiChatContent{{Role: "user", Parts: []dto.GeminiPart{{Text: "hello"}}}},
			GenerationConfig: dto.GeminiChatGenerationConfig{
				ThinkingConfig: &dto.GeminiThinkingConfig{ThinkingLevel: level},
			},
		}
	}

	t.Run("native passthrough records canonical effort without rewriting wire value", func(t *testing.T) {
		info := &convmeta.Values{OriginModelName: "gemini-3.7-flash", UpstreamModelName: "gemini-3.7-flash"}
		req := newRequest(" MEDIUM ")
		require.NoError(t, ApplyGeminiThinkingConfigChecked(req, info))
		assert.Equal(t, "medium", info.GetReasoningEffort())
		assert.Equal(t, " MEDIUM ", req.GenerationConfig.ThinkingConfig.ThinkingLevel)
	})

	t.Run("native passthrough keeps unknown level as sent", func(t *testing.T) {
		info := &convmeta.Values{OriginModelName: "gemini-3.7-flash", UpstreamModelName: "gemini-3.7-flash"}
		req := newRequest("ULTRA")
		require.NoError(t, ApplyGeminiThinkingConfigChecked(req, info))
		assert.Equal(t, "ULTRA", info.GetReasoningEffort())
	})

	t.Run("suffix state canonicalizes uppercase level against normalized effort", func(t *testing.T) {
		info := &convmeta.Values{
			OriginModelName:     "gemini-3.7-flash-thinking-medium",
			UpstreamModelName:   "gemini-3.7-flash",
			ChannelMetaAttached: true,
			ReasoningConversion: &dto.ReasoningConversionState{Mode: "enabled", Effort: "medium"},
		}
		req := newRequest("MEDIUM")
		require.NoError(t, ApplyGeminiThinkingConfigChecked(req, info))
		assert.Equal(t, "medium", info.GetReasoningEffort())
		assert.Equal(t, "medium", req.GenerationConfig.ThinkingConfig.ThinkingLevel)
	})

	t.Run("gemini to openai conversion accepts uppercase level", func(t *testing.T) {
		info := &convmeta.Values{
			OriginModelName:   "gemini-3.7-flash",
			UpstreamModelName: "gemini-3.7-flash",
			ConversionChain:   []types.RelayFormat{types.RelayFormatGemini},
		}
		result, err := ConvertRequest(nil, info, types.RelayFormatOpenAI, newRequest("MEDIUM"))
		require.NoError(t, err)
		openaiReq, ok := result.Value.(*dto.GeneralOpenAIRequest)
		require.True(t, ok)
		assert.Equal(t, "medium", openaiReq.ReasoningEffort)
		assert.Equal(t, "medium", info.GetReasoningEffort())
	})

	t.Run("gemini to openai conversion adjusts unsupported level with a diagnostic", func(t *testing.T) {
		info := &convmeta.Values{
			OriginModelName:   "gemini-3-pro-preview",
			UpstreamModelName: "gemini-3-pro-preview",
			ConversionChain:   []types.RelayFormat{types.RelayFormatGemini},
		}
		result, err := ConvertRequest(nil, info, types.RelayFormatOpenAI, newRequest("MINIMAL"))
		require.NoError(t, err)
		openaiReq, ok := result.Value.(*dto.GeneralOpenAIRequest)
		require.True(t, ok)
		assert.Equal(t, "low", openaiReq.ReasoningEffort)
		assert.Equal(t, "low", info.GetReasoningEffort())
		codes := make([]string, 0, len(result.Diagnostics))
		for _, diagnostic := range result.Diagnostics {
			codes = append(codes, diagnostic.Code)
		}
		assert.Contains(t, codes, "gemini_level_adjusted")
	})
}

func TestConvertRequestViaExecutesExplicitPath(t *testing.T) {
	info := &convmeta.Values{
		ConversionChain: []types.RelayFormat{types.RelayFormatOpenAI},
	}
	req := &dto.GeneralOpenAIRequest{
		Model: "gpt-test",
		Messages: []dto.Message{
			{Role: "user", Content: "hello"},
		},
	}

	result, err := ConvertRequestVia(nil, info, req, types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses)

	require.NoError(t, err)
	require.IsType(t, &dto.OpenAIResponsesRequest{}, result.Value)
	assert.Equal(t, []RequestStep{
		{
			Converter: ConverterOpenAIChatToOpenAIResponses,
			From:      types.RelayFormatOpenAI,
			To:        types.RelayFormatOpenAIResponses,
		},
	}, result.Steps)
	assert.Equal(t, []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses}, info.ConversionChain)
}

// customToolInputs are custom_tool_call inputs that must reach the upstream
// as the raw string, including ones that happen to look like JSON.
var customToolInputs = []struct {
	name  string
	input string
}{
	{"json object", `{"a":1}`},
	{"json array", `[1,2]`},
	{"plain text", "*** Begin Patch\n*** End Patch"},
}

func customToolHistoryRequest(t *testing.T, items ...map[string]any) *dto.OpenAIResponsesRequest {
	t.Helper()
	input := append([]map[string]any{{"role": "user", "content": "apply the patch"}}, items...)
	return &dto.OpenAIResponsesRequest{
		Model:           "model-test",
		MaxOutputTokens: lo.ToPtr(uint(64)),
		Input:           mustRawMessage(t, input),
		Tools:           mustRawMessage(t, []map[string]any{{"type": "custom", "name": "apply_patch"}}),
	}
}

func TestConvertRequestResponsesToClaudeKeepsCustomToolHistory(t *testing.T) {
	for _, tc := range customToolInputs {
		t.Run(tc.name, func(t *testing.T) {
			req := customToolHistoryRequest(t,
				map[string]any{"type": "custom_tool_call", "call_id": "call_custom", "name": "apply_patch", "input": tc.input},
				map[string]any{"type": "custom_tool_call_output", "call_id": "call_custom", "output": "ok"},
			)

			result, err := ConvertRequest(nil, &convmeta.Values{}, types.RelayFormatClaude, req)
			require.NoError(t, err)
			claudeReq, ok := result.Value.(*dto.ClaudeRequest)
			require.True(t, ok)
			require.Len(t, claudeReq.Messages, 3)

			assert.Equal(t, "assistant", claudeReq.Messages[1].Role)
			toolUse, err := claudeReq.Messages[1].ParseContent()
			require.NoError(t, err)
			assert.Equal(t, []dto.ClaudeMediaMessage{{
				Type:  "tool_use",
				Id:    "call_custom",
				Name:  "apply_patch",
				Input: map[string]any{"input": tc.input},
			}}, toolUse)

			assert.Equal(t, "user", claudeReq.Messages[2].Role)
			toolResult, err := claudeReq.Messages[2].ParseContent()
			require.NoError(t, err)
			assert.Equal(t, []dto.ClaudeMediaMessage{{Type: "tool_result", ToolUseId: "call_custom", Content: "ok"}}, toolResult)
		})
	}

	t.Run("missing name", func(t *testing.T) {
		req := customToolHistoryRequest(t, map[string]any{"type": "custom_tool_call", "call_id": "call_custom", "input": "ls"})
		_, err := ConvertRequest(nil, &convmeta.Values{}, types.RelayFormatClaude, req)
		require.ErrorContains(t, err, "custom_tool_call item is missing name")
	})
}

func TestConvertRequestResponsesToGeminiKeepsCustomToolHistory(t *testing.T) {
	info := func() *convmeta.Values {
		return &convmeta.Values{Options: &convmeta.Options{Gemini: convmeta.GeminiOptions{FunctionCallThoughtSignatureEnabled: true}}}
	}
	for _, tc := range customToolInputs {
		t.Run(tc.name, func(t *testing.T) {
			// Older Codex history may answer a custom call with function_call_output.
			req := customToolHistoryRequest(t,
				map[string]any{"type": "custom_tool_call", "call_id": "call_custom", "name": "apply_patch", "input": tc.input},
				map[string]any{"type": "custom_tool_call_output", "call_id": "call_custom", "output": "ok"},
				map[string]any{"type": "function_call_output", "call_id": "call_custom", "output": "legacy"},
			)

			result, err := ConvertRequest(nil, info(), types.RelayFormatGemini, req)
			require.NoError(t, err)
			geminiReq, ok := result.Value.(*dto.GeminiChatRequest)
			require.True(t, ok)
			tools := geminiReq.GetTools()
			require.Len(t, tools, 1)
			functions, err := kitutil.Any2Type[[]dto.FunctionRequest](tools[0].FunctionDeclarations)
			require.NoError(t, err)
			require.Len(t, functions, 1)
			assert.Equal(t, "apply_patch", functions[0].Name)
			require.Len(t, geminiReq.Contents, 3)

			model := geminiReq.Contents[1]
			assert.Equal(t, "model", model.Role)
			require.Len(t, model.Parts, 1)
			assert.Equal(t, &dto.FunctionCall{
				ID:           "call_custom",
				FunctionName: "apply_patch",
				Arguments:    map[string]any{"input": tc.input},
			}, model.Parts[0].FunctionCall)
			var thoughtSignature string
			require.NoError(t, kitutil.Unmarshal(model.Parts[0].ThoughtSignature, &thoughtSignature))
			assert.Equal(t, sharedgemini.ThoughtSignatureBypassValue, thoughtSignature)

			user := geminiReq.Contents[2]
			assert.Equal(t, "user", user.Role)
			require.Len(t, user.Parts, 2)
			for index, output := range []string{"ok", "legacy"} {
				assert.Equal(t, &dto.GeminiFunctionResponse{
					Name:     "apply_patch",
					Response: map[string]any{"content": output},
					ID:       []byte(`"call_custom"`),
				}, user.Parts[index].FunctionResponse)
			}
		})
	}

	t.Run("missing name", func(t *testing.T) {
		req := customToolHistoryRequest(t, map[string]any{"type": "custom_tool_call", "call_id": "call_custom", "input": "ls"})
		_, err := ConvertRequest(nil, info(), types.RelayFormatGemini, req)
		require.ErrorContains(t, err, "custom_tool_call item is missing name")
	})
}

func TestConvertRequestResponsesToGeminiUsesDirectConverter(t *testing.T) {
	info := &convmeta.Values{
		Options:             &convmeta.Options{Gemini: convmeta.GeminiOptions{FunctionCallThoughtSignatureEnabled: true}},
		ConversionChain:     []types.RelayFormat{types.RelayFormatOpenAIResponses},
		ChannelMetaAttached: true,
		UpstreamModelName:   "gemini-test",
	}
	maxOutputTokens := uint(256)
	req := &dto.OpenAIResponsesRequest{
		Model:           "gemini-test",
		Instructions:    mustRawMessage(t, "system rules"),
		MaxOutputTokens: &maxOutputTokens,
		Input: mustRawMessage(t, []map[string]any{
			{
				"role": "assistant",
				"content": []map[string]any{
					{"type": "output_text", "text": "I will call."},
				},
			},
			{
				"type":      "function_call",
				"call_id":   "call_1",
				"name":      "lookup",
				"arguments": map[string]any{"q": "x"},
			},
			{
				"type":    "function_call_output",
				"call_id": "call_1",
				"output":  map[string]any{"ok": true},
			},
		}),
		Tools: mustRawMessage(t, []map[string]any{
			{
				"type":        "function",
				"name":        "lookup",
				"description": "Lookup data",
				"parameters": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"propertyNames":        map[string]any{"pattern": "^[a-z]+$"},
					"properties": map[string]any{
						"q": map[string]any{
							"type":             "string",
							"exclusiveMinimum": 0,
						},
						"filters": map[string]any{
							"type": "array",
							"items": map[string]any{
								"type":                 "object",
								"additionalProperties": true,
								"properties": map[string]any{
									"name": map[string]any{"type": "string"},
								},
							},
						},
					},
				},
			},
		}),
		Text: mustRawMessage(t, map[string]any{
			"format": map[string]any{
				"type":   "json_schema",
				"name":   "answer",
				"schema": map[string]any{"type": "object"},
			},
		}),
	}

	result, err := ConvertRequest(nil, info, types.RelayFormatGemini, req)

	require.NoError(t, err)
	geminiReq, ok := result.Value.(*dto.GeminiChatRequest)
	require.True(t, ok)
	assert.Equal(t, ConverterOpenAIResponsesToGemini, result.Converter)
	assert.Equal(t, []RequestStep{
		{
			Converter: ConverterOpenAIResponsesToGemini,
			From:      types.RelayFormatOpenAIResponses,
			To:        types.RelayFormatGemini,
		},
	}, result.Steps)
	assert.Equal(t, []types.RelayFormat{types.RelayFormatOpenAIResponses, types.RelayFormatGemini}, info.ConversionChain)

	require.NotNil(t, geminiReq.SystemInstructions)
	require.Len(t, geminiReq.SystemInstructions.Parts, 1)
	assert.Equal(t, "system rules", geminiReq.SystemInstructions.Parts[0].Text)
	assert.Equal(t, "application/json", geminiReq.GenerationConfig.ResponseMimeType)
	assert.Equal(t, maxOutputTokens, *geminiReq.GenerationConfig.MaxOutputTokens)

	tools := geminiReq.GetTools()
	require.Len(t, tools, 1)
	functions, err := kitutil.Any2Type[[]dto.FunctionRequest](tools[0].FunctionDeclarations)
	require.NoError(t, err)
	require.Len(t, functions, 1)
	assert.Equal(t, "lookup", functions[0].Name)
	var params map[string]any
	require.NoError(t, kitutil.Unmarshal(functions[0].Parameters, &params))
	assert.Equal(t, "OBJECT", params["type"])
	assert.NotContains(t, params, "additionalProperties")
	assert.NotContains(t, params, "propertyNames")
	properties, ok := params["properties"].(map[string]any)
	require.True(t, ok)
	queryParam, ok := properties["q"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "STRING", queryParam["type"])
	assert.NotContains(t, queryParam, "exclusiveMinimum")
	filterParam, ok := properties["filters"].(map[string]any)
	require.True(t, ok)
	filterItems, ok := filterParam["items"].(map[string]any)
	require.True(t, ok)
	assert.NotContains(t, filterItems, "additionalProperties")

	require.Len(t, geminiReq.Contents, 2)
	assert.Equal(t, "model", geminiReq.Contents[0].Role)
	require.Len(t, geminiReq.Contents[0].Parts, 2)
	functionCall := geminiReq.Contents[0].Parts[0].FunctionCall
	require.NotNil(t, functionCall)
	assert.Equal(t, "lookup", functionCall.FunctionName)
	assert.Equal(t, map[string]any{"q": "x"}, functionCall.Arguments)
	var thoughtSignature string
	require.NoError(t, kitutil.Unmarshal(geminiReq.Contents[0].Parts[0].ThoughtSignature, &thoughtSignature))
	assert.Equal(t, sharedgemini.ThoughtSignatureBypassValue, thoughtSignature)
	assert.Equal(t, "I will call.", geminiReq.Contents[0].Parts[1].Text)

	assert.Equal(t, "user", geminiReq.Contents[1].Role)
	require.Len(t, geminiReq.Contents[1].Parts, 1)
	functionResponse := geminiReq.Contents[1].Parts[0].FunctionResponse
	require.NotNil(t, functionResponse)
	assert.Equal(t, "lookup", functionResponse.Name)
	assert.Equal(t, true, functionResponse.Response["ok"])
	assert.Empty(t, geminiReq.Contents[1].Parts[0].ThoughtSignature)
}

func TestConvertRequestResponsesToGeminiSkipsThoughtSignatureWhenDisabled(t *testing.T) {
	info := &convmeta.Values{
		Options:             &convmeta.Options{Gemini: convmeta.GeminiOptions{FunctionCallThoughtSignatureEnabled: false}},
		ConversionChain:     []types.RelayFormat{types.RelayFormatOpenAIResponses},
		ChannelMetaAttached: true,
		UpstreamModelName:   "gemini-test",
	}
	req := &dto.OpenAIResponsesRequest{
		Model: "gemini-test",
		Input: mustRawMessage(t, []map[string]any{
			{
				"type":      "function_call",
				"call_id":   "call_1",
				"name":      "lookup",
				"arguments": map[string]any{"q": "x"},
			},
		}),
		Tools: mustRawMessage(t, []map[string]any{
			{"type": "function", "name": "lookup", "parameters": map[string]any{"type": "object"}},
		}),
	}

	result, err := ConvertRequest(nil, info, types.RelayFormatGemini, req)

	require.NoError(t, err)
	geminiReq, ok := result.Value.(*dto.GeminiChatRequest)
	require.True(t, ok)
	require.Len(t, geminiReq.Contents, 1)
	require.Len(t, geminiReq.Contents[0].Parts, 1)
	require.NotNil(t, geminiReq.Contents[0].Parts[0].FunctionCall)
	assert.Empty(t, geminiReq.Contents[0].Parts[0].ThoughtSignature)
}

func TestConvertRequestOpenAIChatToGeminiImageConfig(t *testing.T) {
	tests := []struct {
		name   string
		fields string
		want   string
	}{
		{
			name: "omitted",
		},
		{
			name:   "top level 4K",
			fields: `,"imageConfig":{"imageSize":"4K"}`,
			want:   `{"imageSize":"4K"}`,
		},
		{
			name:   "top level aspect ratio",
			fields: `,"imageConfig":{"imageSize":"4K","aspectRatio":"16:9"}`,
			want:   `{"imageSize":"4K","aspectRatio":"16:9"}`,
		},
		{
			name:   "google extra body",
			fields: `,"extra_body":{"google":{"image_config":{"image_size":"4K","aspect_ratio":"16:9"}}}`,
			want:   `{"imageSize":"4K","aspectRatio":"16:9"}`,
		},
		{
			name:   "google extra body takes precedence",
			fields: `,"imageConfig":{"imageSize":"1K"},"extra_body":{"google":{"image_config":{"image_size":"4K"}}}`,
			want:   `{"imageSize":"4K"}`,
		},
		{
			name:   "empty google image config keeps top level config",
			fields: `,"imageConfig":{"imageSize":"4K"},"extra_body":{"google":{"image_config":{}}}`,
			want:   `{"imageSize":"4K"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := `{"model":"gemini-3.1-flash-image-preview","temperature":0.7,"top_p":1,"messages":[{"role":"user","content":[{"type":"text","text":"Remove the distant car"}]}]` + tt.fields + `}`
			var request dto.GeneralOpenAIRequest
			require.NoError(t, kitutil.Unmarshal([]byte(raw), &request))

			body, err := kitutil.Marshal(request)
			require.NoError(t, err)
			var copiedRequest dto.GeneralOpenAIRequest
			require.NoError(t, kitutil.Unmarshal(body, &copiedRequest))

			result, err := ConvertRequest(context.Background(), nil, types.RelayFormatGemini, &copiedRequest)
			require.NoError(t, err)
			body, err = kitutil.Marshal(result.Value)
			require.NoError(t, err)
			var upstream map[string]json.RawMessage
			require.NoError(t, kitutil.Unmarshal(body, &upstream))
			var generationConfig map[string]json.RawMessage
			require.NoError(t, kitutil.Unmarshal(upstream["generationConfig"], &generationConfig))

			assert.NotContains(t, upstream, "imageConfig")
			if tt.want == "" {
				assert.NotContains(t, generationConfig, "imageConfig")
				return
			}
			require.Contains(t, generationConfig, "imageConfig")
			assert.JSONEq(t, tt.want, string(generationConfig["imageConfig"]))
		})
	}
}

func TestConvertRequestOpenAIChatToGeminiAddsThoughtSignatureForAdvancedCustom(t *testing.T) {
	assistantMessage := dto.Message{Role: "assistant", Content: ""}
	assistantMessage.SetToolCalls([]dto.ToolCallRequest{
		{
			ID:   "call_1",
			Type: "function",
			Function: dto.FunctionRequest{
				Name:      "lookup",
				Arguments: `{"q":"x"}`,
			},
		},
	})
	info := &convmeta.Values{
		Options:             &convmeta.Options{Gemini: convmeta.GeminiOptions{FunctionCallThoughtSignatureEnabled: true}},
		ConversionChain:     []types.RelayFormat{types.RelayFormatOpenAI},
		ChannelMetaAttached: true,
		ChannelType:         58, // advanced-custom in the host
		UpstreamModelName:   "gemini-test",
	}
	req := &dto.GeneralOpenAIRequest{
		Model: "gemini-test",
		Messages: []dto.Message{
			{Role: "user", Content: "hi"},
			assistantMessage,
			{Role: "tool", ToolCallId: "call_1", Content: `{"ok":true}`},
		},
		Tools: []dto.ToolCallRequest{
			{
				Type: "function",
				Function: dto.FunctionRequest{
					Name:       "lookup",
					Parameters: json.RawMessage(`{"type":"object"}`),
				},
			},
		},
	}

	result, err := ConvertRequest(nil, info, types.RelayFormatGemini, req)

	require.NoError(t, err)
	geminiReq, ok := result.Value.(*dto.GeminiChatRequest)
	require.True(t, ok)
	require.Len(t, geminiReq.Contents, 3)
	assert.Equal(t, "model", geminiReq.Contents[1].Role)
	require.Len(t, geminiReq.Contents[1].Parts, 1)
	require.NotNil(t, geminiReq.Contents[1].Parts[0].FunctionCall)
	var thoughtSignature string
	require.NoError(t, kitutil.Unmarshal(geminiReq.Contents[1].Parts[0].ThoughtSignature, &thoughtSignature))
	assert.Equal(t, sharedgemini.ThoughtSignatureBypassValue, thoughtSignature)
}

func TestConvertRequestViaResponsesToGeminiStillUsesDirectSteps(t *testing.T) {
	info := &convmeta.Values{
		ConversionChain:     []types.RelayFormat{types.RelayFormatOpenAIResponses},
		ChannelMetaAttached: true,
		UpstreamModelName:   "gemini-test",
	}
	req := &dto.OpenAIResponsesRequest{
		Model: "gemini-test",
		Input: mustRawMessage(t, []map[string]any{
			{
				"role":    "user",
				"content": "hello",
			},
		}),
	}

	result, err := ConvertRequestVia(nil, info, req, types.RelayFormatOpenAI, types.RelayFormatGemini)

	require.NoError(t, err)
	require.IsType(t, &dto.GeminiChatRequest{}, result.Value)
	assert.Equal(t, ConverterOpenAIResponsesToOpenAIChat+","+ConverterOpenAIChatToGeminiContent, result.Converter)
	assert.Equal(t, []RequestStep{
		{
			Converter: ConverterOpenAIResponsesToOpenAIChat,
			From:      types.RelayFormatOpenAIResponses,
			To:        types.RelayFormatOpenAI,
		},
		{
			Converter: ConverterOpenAIChatToGeminiContent,
			From:      types.RelayFormatOpenAI,
			To:        types.RelayFormatGemini,
		},
	}, result.Steps)
}

func TestConvertRequestByIDDeduplicatesConversionChain(t *testing.T) {
	info := &convmeta.Values{
		ConversionChain: []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses},
	}
	req := &dto.GeneralOpenAIRequest{
		Model: "gpt-test",
		Messages: []dto.Message{
			{Role: "user", Content: "hello"},
		},
	}

	result, err := ConvertRequestByID(nil, info, ConverterOpenAIChatToOpenAIResponses, req)

	require.NoError(t, err)
	require.IsType(t, &dto.OpenAIResponsesRequest{}, result.Value)
	require.Len(t, result.Steps, 1)
	assert.Equal(t, []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses}, info.ConversionChain)
}

func TestConvertRequestByIDExecutesDirectClaudeToResponsesConverter(t *testing.T) {
	info := &convmeta.Values{
		ConversionChain: []types.RelayFormat{types.RelayFormatClaude},
	}
	req := &dto.ClaudeRequest{
		Model: "claude-test",
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: "hello"},
		},
	}

	result, err := ConvertRequestByID(nil, info, requestConverterClaudeToResponses, req)

	require.NoError(t, err)
	require.IsType(t, &dto.OpenAIResponsesRequest{}, result.Value)
	assert.Equal(t, requestConverterClaudeToResponses, result.Converter)
	assert.Equal(t, RequestConverterQualityFair, result.Quality)
	assert.Equal(t, []RequestStep{
		{
			Converter: requestConverterClaudeToResponses,
			From:      types.RelayFormatClaude,
			To:        types.RelayFormatOpenAIResponses,
		},
	}, result.Steps)
	assert.Equal(t, []types.RelayFormat{types.RelayFormatClaude, types.RelayFormatOpenAIResponses}, info.ConversionChain)
}

func TestConvertRequestRejectsUnsupportedConverterAndNilRequest(t *testing.T) {
	_, err := ConvertRequestByID(nil, &convmeta.Values{}, "missing_converter", &dto.GeneralOpenAIRequest{Model: "gpt-test"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not registered")

	_, err = ConvertRequest(nil, &convmeta.Values{}, types.RelayFormatOpenAIResponses, (*dto.GeneralOpenAIRequest)(nil))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "request is nil")
}

func TestConvertRequestByIDRejectsWrongSourceFormat(t *testing.T) {
	_, err := ConvertRequestByID(
		nil,
		&convmeta.Values{},
		ConverterOpenAIChatToOpenAIResponses,
		&dto.ClaudeRequest{Model: "claude-test"},
	)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "expects openai request")
}

func TestConvertRequestRejectsUnregisteredExplicitPath(t *testing.T) {
	_, err := ConvertRequest(
		nil,
		&convmeta.Values{},
		types.RelayFormatEmbedding,
		&dto.ClaudeRequest{Model: "claude-test"},
	)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "from claude to embedding is not registered")
}

func mustRawMessage(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := kitutil.Marshal(value)
	require.NoError(t, err)
	return raw
}

func inputContentText(t *testing.T, item map[string]any) string {
	t.Helper()
	content, ok := item["content"].([]any)
	require.True(t, ok)
	require.Len(t, content, 1)
	part, ok := content[0].(map[string]any)
	require.True(t, ok)
	text, ok := part["text"].(string)
	require.True(t, ok)
	return text
}

func TestConvertRequestRecordsResponsesCustomToolsForEachTarget(t *testing.T) {
	codexRequest := func(tools ...map[string]any) *dto.OpenAIResponsesRequest {
		return &dto.OpenAIResponsesRequest{
			Model:           "model-test",
			MaxOutputTokens: lo.ToPtr(uint(64)),
			Input:           mustMarshalRequestJSON(t, "hello"),
			Tools:           mustMarshalRequestJSON(t, tools),
		}
	}
	execTool := map[string]any{"type": "custom", "name": "exec", "description": "Run code", "format": map[string]any{"type": "text"}}
	waitTool := map[string]any{"type": "function", "name": "wait", "parameters": map[string]any{"type": "object"}}

	for _, target := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatClaude, types.RelayFormatGemini} {
		t.Run(string(target), func(t *testing.T) {
			info := &convmeta.Values{}
			_, err := ConvertRequest(nil, info, target, codexRequest(execTool, waitTool))
			require.NoError(t, err)
			require.NotNil(t, info.ResponsesTools)
			assert.True(t, info.ResponsesTools.IsCustomTool("exec"))
			assert.False(t, info.ResponsesTools.IsCustomTool("wait"))

			_, err = ConvertRequest(nil, info, target, codexRequest(waitTool))
			require.NoError(t, err)
			assert.Nil(t, info.ResponsesTools, "a retry without custom tools must not keep the previous record")
		})
	}
}

func mustMarshalRequestJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := kitutil.Marshal(value)
	require.NoError(t, err)
	return raw
}

func TestGeminiToOpenAIChatPreservesTextAlongsideToolCalls(t *testing.T) {
	const text = "I will check the weather."
	call := dto.GeminiPart{FunctionCall: &dto.FunctionCall{
		ID: "call_weather", FunctionName: "get_weather", Arguments: map[string]any{"city": "Paris"},
	}}
	for _, tt := range []struct {
		name      string
		parts     []dto.GeminiPart
		wantText  []string
		wantCalls int
	}{
		{name: "text and call", parts: []dto.GeminiPart{{Text: text}, call}, wantText: []string{text}, wantCalls: 1},
		{name: "text around call", parts: []dto.GeminiPart{{Text: text}, call, {Text: "Please wait."}}, wantText: []string{text, "Please wait."}, wantCalls: 1},
		{name: "call only", parts: []dto.GeminiPart{call}, wantCalls: 1},
		{name: "text only", parts: []dto.GeminiPart{{Text: text}}, wantText: []string{text}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			request := &dto.GeminiChatRequest{Contents: []dto.GeminiChatContent{{Role: "model", Parts: tt.parts}}}
			result, err := ConvertRequest(context.Background(), &convmeta.Values{
				UpstreamModelName: "gpt-4o", ChannelMetaAttached: true,
			}, types.RelayFormatOpenAI, request)
			require.NoError(t, err)
			converted, ok := result.Value.(*dto.GeneralOpenAIRequest)
			require.True(t, ok)
			// Verify the JSON sent upstream, including custom DTO serialization.
			body, err := kitutil.Marshal(converted)
			require.NoError(t, err)
			var wire dto.GeneralOpenAIRequest
			require.NoError(t, kitutil.Unmarshal(body, &wire))
			require.Len(t, wire.Messages, 1)
			assistant := wire.Messages[0]
			assert.Equal(t, "assistant", assistant.Role)
			content := assistant.ParseContent()
			require.Len(t, content, len(tt.wantText))
			for i, want := range tt.wantText {
				assert.Equal(t, "text", content[i].Type)
				assert.Equal(t, want, content[i].Text)
			}
			calls := assistant.ParseToolCalls()
			require.Len(t, calls, tt.wantCalls)
			if tt.wantCalls > 0 {
				assert.Equal(t, "call_weather", calls[0].ID)
				assert.Equal(t, "get_weather", calls[0].Function.Name)
				assert.JSONEq(t, `{"city":"Paris"}`, calls[0].Function.Arguments)
			}
		})
	}
}

func TestChatClaudeCacheControl(t *testing.T) {
	const input = `{
	"model":"claude-test","max_tokens":32,
	"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object","properties":{}}},"cache_control":{"type":"ephemeral","ttl":"1h"}}],
	"messages":[
	{"role":"developer","content":[{"type":"text","text":"rules","cache_control":{"type":"ephemeral"}}]},
	{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.com/a.png"},"cache_control":{"type":"ephemeral"}},{"type":"text","text":"tail"}]},
	{"role":"assistant","tool_calls":[{"id":"read","type":"function","function":{"name":"lookup","arguments":"{}"}}]},
	{"role":"tool","tool_call_id":"read","content":[{"type":"text","text":"answer","cache_control":{"type":"ephemeral"}}]}
	]}`
	var req dto.GeneralOpenAIRequest
	require.NoError(t, kitutil.Unmarshal([]byte(input), &req))
	before, err := kitutil.Marshal(req)
	require.NoError(t, err)
	chatTools, err := kitutil.Marshal(req.Tools)
	require.NoError(t, err)
	assert.NotContains(t, string(chatTools), "cache_control")
	result, err := ConvertRequest(t.Context(), nil, types.RelayFormatClaude, &req)
	require.NoError(t, err)
	body, err := kitutil.Marshal(result.Value)
	require.NoError(t, err)
	var wire struct {
		Tools    []dto.Tool               `json:"tools"`
		System   []dto.ClaudeMediaMessage `json:"system"`
		Messages []struct {
			Content []dto.ClaudeMediaMessage `json:"content"`
		} `json:"messages"`
	}
	require.NoError(t, kitutil.Unmarshal(body, &wire))
	require.Len(t, wire.Tools, 1)
	assert.JSONEq(t, `{"type":"ephemeral","ttl":"1h"}`, string(wire.Tools[0].CacheControl))
	require.Len(t, wire.System, 1)
	require.Len(t, wire.Messages, 3)
	user, tool := wire.Messages[0].Content, wire.Messages[2].Content
	require.Len(t, user, 2)
	require.Len(t, tool, 1)
	assert.Equal(t, "image", user[0].Type)
	assert.Empty(t, user[1].CacheControl)
	assert.Equal(t, "tool_result", tool[0].Type)
	for _, part := range []dto.ClaudeMediaMessage{wire.System[0], user[0], tool[0]} {
		assert.JSONEq(t, `{"type":"ephemeral"}`, string(part.CacheControl))
	}
	nested, err := kitutil.Marshal(tool[0].Content)
	require.NoError(t, err)
	assert.JSONEq(t, `[{"type":"text","text":"answer"}]`, string(nested))
	after, err := kitutil.Marshal(req)
	require.NoError(t, err)
	assert.JSONEq(t, string(before), string(after))
}

func TestChatClaudeCacheControlText(t *testing.T) {
	var req dto.GeneralOpenAIRequest
	require.NoError(t, kitutil.Unmarshal([]byte(`{"max_tokens":32,"messages":[{"role":"user","content":[{"type":"text","text":"prefix","cache_control":{"type":"ephemeral","ttl":"1h"}},{"type":"text","text":"suffix"}]}],"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object"}}}]}`), &req))
	out, err := OpenAIChatRequestToClaudeMessages(t.Context(), nil, req)
	require.NoError(t, err)
	require.Len(t, out.Messages, 1)
	parts, err := out.Messages[0].ParseContent()
	require.NoError(t, err)
	require.Len(t, parts, 2)
	assert.JSONEq(t, `{"type":"ephemeral","ttl":"1h"}`, string(parts[0].CacheControl))
	assert.Empty(t, parts[1].CacheControl)
	raw, err := kitutil.Marshal(out.Tools)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "cache_control")
}

func TestChatClaudeBreakpointsShareBudget(t *testing.T) {
	var req dto.GeneralOpenAIRequest
	require.NoError(t, kitutil.Unmarshal([]byte(`{
		"max_tokens":32,"tools":[{"type":"function","function":{"name":"read","parameters":{"type":"object"}},"cache_control":{"type":"ephemeral","ttl":"1h"}}],
		"messages":[{"role":"user","content":[
		{"type":"text","text":"native","cache_control":{"type":"ephemeral","ttl":"1h"},"prompt_cache_breakpoint":{"mode":"explicit"}},
		{"type":"text","text":"unsupported","cache_control":{"type":"other"}},
		{"type":"text","text":"a","prompt_cache_breakpoint":{"mode":"explicit","ttl":"12h"}},
		{"type":"text","text":"b","prompt_cache_breakpoint":{"mode":"explicit"}},
		{"type":"text","text":"extra","prompt_cache_breakpoint":{"mode":"explicit"}}]}]
	}`), &req))
	res, err := ConvertRequest(t.Context(), nil, types.RelayFormatClaude, &req)
	require.NoError(t, err)
	out := res.Value.(*dto.ClaudeRequest)
	require.Len(t, out.Messages, 1)
	blocks, err := out.Messages[0].ParseContent()
	require.NoError(t, err)
	require.Len(t, blocks, 5)
	assert.JSONEq(t, `{"type":"ephemeral","ttl":"1h"}`, string(blocks[0].CacheControl))
	assert.Empty(t, blocks[1].CacheControl)
	for _, index := range []int{2, 3} {
		assert.JSONEq(t, `{"type":"ephemeral"}`, string(blocks[index].CacheControl))
	}
	assert.Empty(t, blocks[4].CacheControl)
	require.Len(t, res.Diagnostics, 1)
	assert.Equal(t, "cache_breakpoint_limit", res.Diagnostics[0].Code)
}

func TestChatClaudeMergedToolCallsKeepCacheControl(t *testing.T) {
	var req dto.GeneralOpenAIRequest
	require.NoError(t, kitutil.Unmarshal([]byte(`{"max_tokens":32,"messages":[
		{"role":"user","content":"run it"},
		{"role":"assistant","content":"","tool_calls":[{"id":"a","type":"function","function":{"name":"look","arguments":"{}"},"cache_control":{"type":"ephemeral","ttl":"1h"}}]},
		{"role":"assistant","content":"checking","tool_calls":[{"id":"b","type":"function","function":{"name":"next","arguments":"{}"}}]}
	]}`), &req))
	out, err := OpenAIChatRequestToClaudeMessages(t.Context(), nil, req)
	require.NoError(t, err)
	require.Len(t, out.Messages, 2)
	blocks, err := out.Messages[1].ParseContent()
	require.NoError(t, err)
	require.Len(t, blocks, 3)
	assert.Equal(t, "a", blocks[1].Id)
	assert.JSONEq(t, `{"type":"ephemeral","ttl":"1h"}`, string(blocks[1].CacheControl))
	assert.Equal(t, "b", blocks[2].Id)
	assert.Empty(t, blocks[2].CacheControl)
}

func TestClaudeBreakpointLimitHonorsLossPolicy(t *testing.T) {
	var req dto.GeneralOpenAIRequest
	require.NoError(t, kitutil.Unmarshal([]byte(`{
		"max_tokens":32,
		"messages":[{"role":"user","content":[
			{"type":"text","text":"one","cache_control":{"type":"ephemeral"}},
			{"type":"text","text":"two","cache_control":{"type":"ephemeral"}},
			{"type":"text","text":"three","cache_control":{"type":"ephemeral"}},
			{"type":"text","text":"four","cache_control":{"type":"ephemeral"}},
			{"type":"text","text":"five","cache_control":{"type":"ephemeral"}}]}]
	}`), &req))
	meta := &convmeta.Values{Options: &convmeta.Options{ToolLossPolicy: types.ConversionLossPolicyStrict}}
	_, err := ConvertRequest(t.Context(), meta, types.RelayFormatClaude, &req)
	var loss *types.ConversionLossError
	require.ErrorAs(t, err, &loss)
	require.Len(t, loss.Diagnostics, 1)
	assert.Equal(t, "cache_breakpoint_limit", loss.Diagnostics[0].Code)
	assert.Equal(t, types.RelayFormatOpenAI, loss.Diagnostics[0].From)
	assert.Equal(t, types.RelayFormat(types.RelayFormatClaude), loss.Diagnostics[0].To)
}

func TestClaudeResponsesStructuredOutput(t *testing.T) {
	const schema = `{"type":"object","properties":{"answer":{"type":"integer"}},"required":["answer"],"additionalProperties":false}`
	const format = `{"type":"json_schema","schema":` + schema + `}`
	for _, tc := range []struct {
		name, config, legacy string
	}{
		{"current", `{"format":` + format + `,"effort":"high"}`, ""},
		{"legacy", `{"effort":"high"}`, format},
		{"null format keeps legacy", `{"format":null,"effort":"high"}`, format},
		{"prefer current", `{"format":` + format + `,"effort":"high"}`, `{"type":"json_schema","schema":{}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := &dto.ClaudeRequest{Model: "gpt-test", Messages: []dto.ClaudeMessage{{Role: "user", Content: "hello"}}, OutputConfig: json.RawMessage(tc.config), OutputFormat: json.RawMessage(tc.legacy)}
			result, err := ConvertRequestByID(context.Background(), nil, ConverterClaudeMessagesToOpenAIResponses, req)
			require.NoError(t, err)
			converted := result.Value.(*dto.OpenAIResponsesRequest)
			assert.JSONEq(t, `{"format":{"type":"json_schema","name":"response","strict":true,"schema":`+schema+`}}`, string(converted.Text))
			require.NotNil(t, converted.Reasoning)
			assert.Equal(t, "high", converted.Reasoning.Effort)
		})
	}
	for _, format := range []string{`{"type":"json_schema"}`, `{"type":"json_schema","schema":null}`, `{"type":"json_schema","schema":[]}`} {
		req := &dto.ClaudeRequest{Model: "gpt-test", Messages: []dto.ClaudeMessage{{Role: "user", Content: "hello"}}, OutputFormat: json.RawMessage(format)}
		_, err := ConvertRequestByID(context.Background(), nil, ConverterClaudeMessagesToOpenAIResponses, req)
		require.Error(t, err)
	}
}
