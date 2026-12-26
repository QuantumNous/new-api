package relayconvert

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Feed equivalent histories through the public converters so tool attachment,
// role normalization, and policy checks all run before we inspect the wire body.
func cacheHistory(t *testing.T, source types.RelayFormat, messages string) any {
	t.Helper()
	if source == types.RelayFormatOpenAI {
		var req dto.GeneralOpenAIRequest
		require.NoError(t, kitutil.Unmarshal([]byte(`{"model":"claude-test","max_tokens":32,"messages":[`+messages+`]}`), &req))
		return &req
	}
	messages = strings.ReplaceAll(messages, `"type":"text"`, `"type":"input_text"`)
	var req dto.OpenAIResponsesRequest
	require.NoError(t, kitutil.Unmarshal([]byte(`{"model":"claude-test","max_output_tokens":32,"input":[`+messages+`]}`), &req))
	return &req
}

func cacheMeta(policy types.ConversionLossPolicy) *convmeta.Values {
	return &convmeta.Values{ChannelMetaAttached: true, UpstreamModelName: "gpt-5.6", Options: &convmeta.Options{
		NativeOpenAI: true, Claude: convmeta.ClaudeOptions{ResponsesPromptCaching: true}, ToolLossPolicy: policy,
	}}
}

func TestClaudeCachePrefix(t *testing.T) {
	const initial = `{"role":"system","content":[{"type":"text","text":"start","cache_control":{"type":"ephemeral","ttl":"1h"}}]},`
	const long = `{"type":"text","text":"long","cache_control":{"type":"ephemeral","ttl":"1h"}}`
	const short = `{"type":"text","text":"short","cache_control":{"type":"ephemeral","ttl":"5m"}}`
	const point = `{"type":"text","text":"point","prompt_cache_breakpoint":{"mode":"explicit","ttl":"12h"}}`
	const tail = `{"role":"user","content":"tail"}`
	for _, src := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses} {
		for _, tc := range []struct {
			name, history, loss string
			want                []string
		}{
			{"valid order", initial + `{"role":"user","content":[` + long + "," + short + "," + point + `]}`, "", []string{"start", "long", "short", "point"}},
			{"conflict does not spend a slot", initial + `{"role":"user","content":[` + point + "," + long + "," + short + "," + point + `]}`, "cache_ttl_order", []string{"start", "point", "short", "point"}},
			{"late instruction crosses boundaries", initial + `{"role":"user","content":[` + long + `]},{"role":"developer","content":[` + short + `]},` + tail, "cache_prefix_changed", []string{"start"}},
			{"late plain instruction", initial + `{"role":"user","content":[` + point + `]},{"role":"system","content":"moved"},` + tail, "cache_prefix_changed", []string{"start"}},
		} {
			t.Run(string(src)+"/"+tc.name, func(t *testing.T) {
				req := cacheHistory(t, src, tc.history)
				for _, policy := range []types.ConversionLossPolicy{types.ConversionLossPolicyAllow, types.ConversionLossPolicySafe, types.ConversionLossPolicyStrict} {
					got, err := ConvertRequest(t.Context(), cacheMeta(policy), types.RelayFormatClaude, req)
					if tc.loss != "" && policy == types.ConversionLossPolicyStrict {
						var loss *types.ConversionLossError
						require.ErrorAs(t, err, &loss)
						require.NotEmpty(t, loss.Diagnostics)
						assert.Equal(t, tc.loss, loss.Diagnostics[0].Code)
						continue
					}
					require.NoError(t, err)
					if tc.loss == "" {
						assert.Empty(t, got.Diagnostics)
					} else {
						require.NotEmpty(t, got.Diagnostics)
						assert.Equal(t, tc.loss, got.Diagnostics[0].Code)
					}
					out := got.Value.(*dto.ClaudeRequest)
					marks := []string{}
					blocks := out.ParseSystem()
					for _, msg := range out.Messages {
						if !msg.IsStringContent() {
							parts, err := msg.ParseContent()
							require.NoError(t, err)
							blocks = append(blocks, parts...)
						}
					}
					for _, block := range blocks {
						if len(block.CacheControl) == 0 {
							continue
						}
						marks = append(marks, block.GetText())
						ttl := map[string]string{"start": "1h", "long": "1h", "short": "5m", "point": ""}[block.GetText()]
						var hint struct {
							TTL string `json:"ttl"`
						}
						require.NoError(t, kitutil.Unmarshal(block.CacheControl, &hint))
						assert.Equal(t, ttl, hint.TTL)
					}
					assert.Equal(t, tc.want, marks)
				}
			})
		}
	}
}

func TestClaudeToolCacheBoundary(t *testing.T) {
	const marked = `{"type":"text","text":"prefix","prompt_cache_breakpoint":{"mode":"explicit"}}`
	const last = `{"type":"text","text":"tail","cache_control":{"type":"ephemeral","ttl":"1h"}}`
	const plain = `{"type":"text","text":"dynamic"}`
	for _, src := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses} {
		for _, tc := range []struct {
			name, parts string
			tail, loss  bool
		}{
			{"middle", marked + "," + plain, false, true},
			{"last", plain + "," + last, true, false},
			{"both", marked + "," + last, true, true},
		} {
			t.Run(string(src)+"/"+tc.name, func(t *testing.T) {
				tool := `{"role":"tool","tool_call_id":"call","content":[%s]}`
				if src == types.RelayFormatOpenAIResponses {
					tool = `{"type":"function_call_output","call_id":"call","output":[%s]}`
				}
				req := cacheHistory(t, src, `{"role":"user","content":"run"},`+fmt.Sprintf(tool, tc.parts))
				before, err := kitutil.Marshal(req)
				require.NoError(t, err)
				got, err := ConvertRequest(t.Context(), cacheMeta(""), types.RelayFormatClaude, req)
				require.NoError(t, err)
				out := got.Value.(*dto.ClaudeRequest)
				require.Len(t, out.Messages, 1)
				blocks, err := out.Messages[0].ParseContent()
				require.NoError(t, err)
				require.Len(t, blocks, 2)
				result := blocks[1]
				assert.Equal(t, "tool_result", result.Type)
				if tc.tail {
					assert.JSONEq(t, `{"type":"ephemeral","ttl":"1h"}`, string(result.CacheControl))
				} else {
					assert.Empty(t, result.CacheControl)
				}
				body, err := kitutil.Marshal(result.Content)
				require.NoError(t, err)
				assert.NotContains(t, string(body), "cache_control")
				assert.NotContains(t, string(body), "prompt_cache_breakpoint")
				require.Len(t, result.ParseMediaContent(), 2)
				if tc.loss {
					require.NotEmpty(t, got.Diagnostics)
				}
				_, err = ConvertRequest(t.Context(), cacheMeta(types.ConversionLossPolicyStrict), types.RelayFormatClaude, req)
				if tc.loss {
					var loss *types.ConversionLossError
					require.ErrorAs(t, err, &loss)
				} else {
					require.NoError(t, err)
				}
				after, err := kitutil.Marshal(req)
				require.NoError(t, err)
				assert.JSONEq(t, string(before), string(after))
			})
		}
	}
}

func TestChatResponsesCacheInvalidBreakpoint(t *testing.T) {
	for _, src := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses} {
		for _, mark := range []string{`{"mode":"explicit","ttl":"9h"}`, `{"mode":"other"}`, `{"mode":"explicit","caller_field":true}`} {
			req := cacheHistory(t, src, `{"role":"user","content":[{"type":"text","text":"test","prompt_cache_breakpoint":`+mark+`}]}`)
			for _, dst := range []types.RelayFormat{types.RelayFormatClaude, types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses} {
				if dst == src {
					continue
				}
				_, err := ConvertRequest(t.Context(), cacheMeta(""), dst, req)
				assert.ErrorContains(t, err, "prompt_cache_breakpoint", "%s to %s %s", src, dst, mark)
				var loss *types.ConversionLossError
				require.ErrorAs(t, err, &loss)
				require.Len(t, loss.Diagnostics, 1)
				assert.Equal(t, "invalid_cache_breakpoint", loss.Diagnostics[0].Code)
				assert.NotContains(t, err.Error(), "caller_field")
				assert.Equal(t, src, loss.Diagnostics[0].From)
				assert.Equal(t, dst, loss.Diagnostics[0].To)
			}
		}
	}
}

func TestMessagesCacheOmittedPrefix(t *testing.T) {
	const first = `{"type":"text","text":"first","cache_control":{"type":"ephemeral"}}`
	const later = `{"type":"text","text":"later","cache_control":{"type":"ephemeral"}}`
	for _, target := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses} {
		for _, kind := range []string{"image", "document"} {
			t.Run(string(target)+"/"+kind, func(t *testing.T) {
				var req dto.ClaudeRequest
				content := `{"model":"gpt-5.6","messages":[{"role":"user","content":[` + first + `,{"type":"` + kind + `","source":{"type":"file","file_id":"file_example"}}]},{"role":"user","content":[` + later + `]}]}`
				require.NoError(t, kitutil.Unmarshal([]byte(content), &req))
				got, err := ConvertRequest(t.Context(), cacheMeta(""), target, &req)
				require.NoError(t, err)
				raw, err := kitutil.Marshal(got.Value)
				require.NoError(t, err)
				assert.Equal(t, 1, strings.Count(string(raw), "prompt_cache_breakpoint"))
				assert.Contains(t, string(raw), "later")
				switch req := got.Value.(type) {
				case *dto.GeneralOpenAIRequest:
					parts := req.Messages[0].ParseContent()
					require.Len(t, parts, 1)
					assert.Equal(t, "first", parts[0].Text)
					assert.NotEmpty(t, parts[0].PromptCacheBreakpoint)
				case *dto.OpenAIResponsesRequest:
					var items []struct {
						Content []dto.MediaContent `json:"content"`
					}
					require.NoError(t, kitutil.Unmarshal(req.Input, &items))
					require.Len(t, items, 2)
					require.Len(t, items[0].Content, 1)
					assert.Equal(t, "first", items[0].Content[0].Text)
					assert.NotEmpty(t, items[0].Content[0].PromptCacheBreakpoint)
				}
				assert.NotEmpty(t, got.Diagnostics)
				_, err = ConvertRequest(t.Context(), cacheMeta(types.ConversionLossPolicyStrict), target, &req)
				var loss *types.ConversionLossError
				require.ErrorAs(t, err, &loss)
			})
		}
	}
}

func TestChatResponsesCachePrefix(t *testing.T) {
	const marked = `{"role":"user","content":[{"type":"text","text":"question","prompt_cache_breakpoint":{"mode":"explicit"}}]}`
	const refusal = `{"role":"assistant","content":[{"type":"refusal","refusal":"declined"}]}`
	for _, tc := range []struct {
		input        string
		lost, suffix bool
	}{
		{input: refusal + "," + marked, lost: true},
		{input: marked + "," + refusal},
		{input: `{"role":"user","content":[{"type":"text","text":"ok","prompt_cache_breakpoint":{"mode":"explicit"}},{"type":"future"}]}`, suffix: true},
	} {
		req := cacheHistory(t, types.RelayFormatOpenAI, tc.input)
		out, err := ConvertRequest(t.Context(), nil, types.RelayFormatOpenAIResponses, req)
		if tc.lost {
			require.ErrorContains(t, err, "prompt_cache_breakpoint")
			continue
		}
		require.NoError(t, err)
		assert.Contains(t, string(out.Value.(*dto.OpenAIResponsesRequest).Input), "prompt_cache_breakpoint")
		if tc.suffix {
			assert.NotEmpty(t, out.Diagnostics)
			_, err = ConvertRequest(t.Context(), cacheMeta(types.ConversionLossPolicyStrict), types.RelayFormatOpenAIResponses, req)
			var loss *types.ConversionLossError
			require.ErrorAs(t, err, &loss)
		}
	}
}

func TestClaudeCacheOmittedRefusal(t *testing.T) {
	const marked = `{"role":"user","content":[{"type":"text","text":"prefix","prompt_cache_breakpoint":{"mode":"explicit"}}]}`
	const refusal = `{"role":"assistant","content":[{"type":"refusal","refusal":"declined"}]}`
	for _, src := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses} {
		req := cacheHistory(t, src, marked+","+refusal+","+marked)
		got, err := ConvertRequest(t.Context(), cacheMeta(""), types.RelayFormatClaude, req)
		require.NoError(t, err)
		body, err := kitutil.Marshal(got.Value)
		require.NoError(t, err)
		assert.Equal(t, 1, strings.Count(string(body), "cache_control"), src)
		assert.NotEmpty(t, got.Diagnostics)
	}
}

func TestClaudeCacheToolDefinitionPrecedesSystem(t *testing.T) {
	var req dto.GeneralOpenAIRequest
	require.NoError(t, kitutil.Unmarshal([]byte(`{"model":"claude-test","max_tokens":32,
	"tools":[{"type":"function","function":{"name":"run","parameters":{"type":"object"}},"cache_control":{"type":"ephemeral"}}],
	"messages":[{"role":"system","content":[{"type":"text","text":"instructions","cache_control":{"type":"ephemeral","ttl":"1h"}}]},{"role":"user","content":"question"}]}`), &req))
	got, err := ConvertRequest(t.Context(), nil, types.RelayFormatClaude, &req)
	require.NoError(t, err)
	wire, err := kitutil.Marshal(got.Value)
	require.NoError(t, err)
	assert.NotContains(t, string(wire), "1h")
	assert.Equal(t, 1, strings.Count(string(wire), "cache_control"))
	assert.Contains(t, string(wire), "instructions")
	require.Len(t, got.Diagnostics, 1)
	assert.Equal(t, "cache_ttl_order", got.Diagnostics[0].Code)
}

func TestClaudeCacheTypedResult(t *testing.T) {
	part := dto.MediaContent{Type: "text", Text: "part", PromptCacheBreakpoint: []byte(`{"mode":"explicit"}`)}
	raw := map[string]any{"type": "text", "text": "part", "prompt_cache_breakpoint": map[string]any{"mode": "explicit"}}
	for _, content := range []any{[]dto.MediaContent{part}, []map[string]any{raw}, []any{part}} {
		req := dto.GeneralOpenAIRequest{Model: "claude-test", MaxTokens: kitutil.GetPointer(uint(32)), Messages: []dto.Message{{Role: "tool", ToolCallId: "call", Content: content}}}
		out, err := OpenAIChatRequestToClaudeMessages(t.Context(), nil, req)
		require.NoError(t, err)
		b, err := kitutil.Marshal(out)
		require.NoError(t, err)
		assert.NotContains(t, string(b), "prompt_cache_breakpoint")
		assert.Equal(t, 1, strings.Count(string(b), "cache_control"))
	}
}

func TestMessagesCacheMarkedMissingBlock(t *testing.T) {
	var req dto.ClaudeRequest
	require.NoError(t, kitutil.Unmarshal([]byte(`{"model":"gpt-5.6","messages":[{"role":"user","content":[{"type":"text","text":"before"},{"type":"image","source":{"type":"file","file_id":"file_unknown"},"cache_control":{"type":"ephemeral"}}]}]}`), &req))
	for _, target := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses} {
		_, err := ConvertRequest(t.Context(), cacheMeta(types.ConversionLossPolicyStrict), target, &req)
		var loss *types.ConversionLossError
		require.ErrorAs(t, err, &loss)
	}
}

func TestClaudeCacheInvalidToolBreakpoint(t *testing.T) {
	for _, src := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses} {
		result := `{"role":"tool","tool_call_id":"call","content":[%s]}`
		if src == types.RelayFormatOpenAIResponses {
			result = `{"type":"function_call_output","call_id":"call","output":[%s]}`
		}
		req := cacheHistory(t, src, fmt.Sprintf(result, `{"type":"text","text":"output","prompt_cache_breakpoint":{"mode":"explicit","ttl":"9h"}}`))
		_, err := ConvertRequest(t.Context(), cacheMeta(""), types.RelayFormatClaude, req)
		require.ErrorContains(t, err, "prompt_cache_breakpoint.ttl")
	}
}

func TestClaudeToolCacheMediaFallback(t *testing.T) {
	const history = `{"role":"user","content":[{"type":"input_text","text":"prefix","prompt_cache_breakpoint":{"mode":"explicit"}}]},
		{"type":"function_call","call_id":"c","name":"inspect","arguments":"{}"},
		{"type":"function_call_output","call_id":"c","output":[{"type":"input_image","image_url":"` + unavailableImageURL + `"},{"type":"input_text","text":"caption","prompt_cache_breakpoint":{"mode":"explicit"}}]},
		{"role":"user","content":[{"type":"input_text","text":"later","prompt_cache_breakpoint":{"mode":"explicit"}}]}`
	req := cacheHistory(t, types.RelayFormatOpenAIResponses, history)
	got, err := ConvertRequest(t.Context(), cacheMeta(""), types.RelayFormatClaude, req)
	require.NoError(t, err)
	messages := got.Value.(*dto.ClaudeRequest).Messages
	require.Len(t, messages, 4)
	first, err := messages[0].ParseContent()
	require.NoError(t, err)
	require.Len(t, first, 1)
	assert.NotEmpty(t, first[0].CacheControl)
	result, err := messages[2].ParseContent()
	require.NoError(t, err)
	require.Len(t, result, 1)
	assert.Contains(t, result[0].GetStringContent(), "caption")
	assert.Empty(t, result[0].CacheControl)
	later, err := messages[3].ParseContent()
	require.NoError(t, err)
	require.Len(t, later, 1)
	assert.Empty(t, later[0].CacheControl)
	require.Len(t, got.Diagnostics, 1)
	assert.Equal(t, "cache_prefix_changed", got.Diagnostics[0].Code)

	_, err = ConvertRequest(t.Context(), cacheMeta(types.ConversionLossPolicyStrict), types.RelayFormatClaude, req)
	var loss *types.ConversionLossError
	require.ErrorAs(t, err, &loss)
}

func TestMessagesCacheToolOutputBoundaries(t *testing.T) {
	const text = `{"type":"text","text":"before","cache_control":{"type":"ephemeral"}}`
	const result = `{"type":"tool_result","tool_use_id":"a","content":"done"}`
	const empty = `{"type":"tool_result","tool_use_id":"a","content":"","cache_control":{"type":"ephemeral"}}`
	const emptyParts = `{"type":"tool_result","tool_use_id":"a","content":[],"cache_control":{"type":"ephemeral"}}`
	for _, tc := range []struct {
		name, content, loss string
		dst                 types.RelayFormat
		router              bool
	}{
		{"Chat reordered text", text + "," + result, "cache_breakpoint_reordered", types.RelayFormatOpenAI, false},
		{"OpenRouter reordered text", text + "," + result, "cache_breakpoint_reordered", types.RelayFormatOpenAI, true},
		{"Chat empty output", empty, "cache_tool_result_boundary", types.RelayFormatOpenAI, false},
		{"Responses empty output", empty, "cache_tool_result_boundary", types.RelayFormatOpenAIResponses, false},
		{"Chat empty array", emptyParts, "cache_tool_result_boundary", types.RelayFormatOpenAI, false},
		{"Responses empty array", emptyParts, "cache_tool_result_boundary", types.RelayFormatOpenAIResponses, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var req dto.ClaudeRequest
			require.NoError(t, kitutil.Unmarshal([]byte(`{"model":"gpt-5.6","messages":[{"role":"user","content":"run"},{"role":"assistant","content":[{"type":"tool_use","id":"a","name":"read","input":{}}]},{"role":"user","content":[`+tc.content+`]}]}`), &req))
			meta := cacheMeta("")
			meta.Options.NativeOpenAI = !tc.router
			meta.Options.OpenRouterDialect = tc.router
			got, err := ConvertRequest(t.Context(), meta, tc.dst, &req)
			require.NoError(t, err)
			raw, err := kitutil.Marshal(got.Value)
			require.NoError(t, err)
			assert.NotContains(t, string(raw), "prompt_cache_breakpoint")
			assert.NotContains(t, string(raw), "cache_control")
			if tc.loss == "cache_breakpoint_reordered" {
				assert.Contains(t, string(raw), "before")
				assert.Contains(t, string(raw), "done")
			}
			require.Len(t, got.Diagnostics, 1)
			assert.Equal(t, tc.loss, got.Diagnostics[0].Code)
			meta.Options.ToolLossPolicy = types.ConversionLossPolicyStrict
			_, err = ConvertRequest(t.Context(), meta, tc.dst, &req)
			var loss *types.ConversionLossError
			require.ErrorAs(t, err, &loss)
		})
	}
}

func TestClaudeCacheSystemMedia(t *testing.T) {
	req := cacheHistory(t, types.RelayFormatOpenAIResponses, `{"role":"developer","content":[
		{"type":"input_text","text":"start","prompt_cache_breakpoint":{"mode":"explicit"}},
		{"type":"input_image","image_url":"https://example.invalid/a.png"},
		{"type":"input_text","text":"after","prompt_cache_breakpoint":{"mode":"explicit"}}]},
		{"role":"user","content":[{"type":"input_text","text":"question","prompt_cache_breakpoint":{"mode":"explicit"}}]}`)
	got, err := ConvertRequest(t.Context(), cacheMeta(""), types.RelayFormatClaude, req)
	require.NoError(t, err)
	out := got.Value.(*dto.ClaudeRequest)
	system := out.ParseSystem()
	require.Len(t, system, 2)
	assert.NotEmpty(t, system[0].CacheControl)
	assert.Empty(t, system[1].CacheControl)
	require.Len(t, out.Messages, 1)
	parts, err := out.Messages[0].ParseContent()
	require.NoError(t, err)
	require.Len(t, parts, 1)
	assert.Empty(t, parts[0].CacheControl)
	require.NotEmpty(t, got.Diagnostics)
	_, err = ConvertRequest(t.Context(), cacheMeta(types.ConversionLossPolicyStrict), types.RelayFormatClaude, req)
	var loss *types.ConversionLossError
	require.ErrorAs(t, err, &loss)
}
