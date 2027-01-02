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

func TestChatToolJSONIsNotCacheMetadata(t *testing.T) {
	for _, payload := range []string{
		`{"id":"abc","cache_control":"private"}`,
		`[{"id":"abc","prompt_cache_breakpoint":"app","cache_control":"private"}]`,
		`[{"type":"record","id":7,"prompt_cache_breakpoint":{"mode":"explicit"},"cache_control":{"type":"ephemeral"}}]`,
		`[{"type":"text","text":"log"},{"type":"record","prompt_cache_breakpoint":"app"}]`,
	} {
		req := cacheHistory(t, types.RelayFormatOpenAI, `{"role":"system","content":"rules"},{"role":"user","content":"run"},{"role":"tool","tool_call_id":"call","content":`+payload+`}`)
		before, err := kitutil.Marshal(req)
		require.NoError(t, err)
		for _, dst := range []types.RelayFormat{types.RelayFormatOpenAIResponses, types.RelayFormatClaude} {
			result, err := ConvertRequest(t.Context(), cacheMeta(types.ConversionLossPolicyStrict), dst, req)
			require.NoError(t, err)
			assert.Empty(t, result.Diagnostics)
			switch out := result.Value.(type) {
			case *dto.OpenAIResponsesRequest:
				assert.JSONEq(t, `"rules"`, string(out.Instructions))
				var items []struct {
					Output string `json:"output"`
				}
				require.NoError(t, kitutil.Unmarshal(out.Input, &items))
				require.Len(t, items, 2)
				assert.JSONEq(t, payload, items[1].Output)
			case *dto.ClaudeRequest:
				require.Len(t, out.Messages, 1)
				blocks, err := out.Messages[0].ParseContent()
				require.NoError(t, err)
				require.Len(t, blocks, 2)
				assert.Empty(t, blocks[1].CacheControl)
				text, ok := blocks[1].Content.(string)
				require.True(t, ok, "Claude needs JSON text for non-block tool output")
				assert.JSONEq(t, payload, text)
			}
		}
		after, err := kitutil.Marshal(req)
		require.NoError(t, err)
		assert.JSONEq(t, string(before), string(after))
	}
}

func TestChatToolResultKeepsClaudeBlocks(t *testing.T) {
	const blocks = `[
		{"type":"text","text":"matches"},
		{"type":"image","source":{"type":"url","url":"https://example.test/p.png"}},
		{"type":"document","source":{"type":"text","media_type":"text/plain","data":"notes"}},
		{"type":"search_result","source":"https://example.test","title":"source","content":[{"type":"text","text":"found"}]}
	]`
	req := cacheHistory(t, types.RelayFormatOpenAI, `{"role":"user","content":"run"},{"role":"tool","tool_call_id":"c","content":`+blocks+`}`)
	got, err := ConvertRequest(t.Context(), cacheMeta(""), types.RelayFormatClaude, req)
	require.NoError(t, err)
	parts, err := got.Value.(*dto.ClaudeRequest).Messages[0].ParseContent()
	require.NoError(t, err)
	require.Len(t, parts, 2)
	raw, err := kitutil.Marshal(parts[1].Content)
	require.NoError(t, err)
	assert.JSONEq(t, blocks, string(raw))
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

func TestChatResponsesAssistantCacheBoundary(t *testing.T) {
	req := cacheHistory(t, types.RelayFormatOpenAI, `{"role":"user","content":"hi"},
		{"role":"assistant","content":[{"type":"text","text":"answer","prompt_cache_breakpoint":{"mode":"explicit","ttl":"12h"}},{"type":"text","text":"tail"}]},
		{"role":"user","content":[{"type":"text","text":"next","prompt_cache_breakpoint":{"mode":"explicit"}}]}`)
	before, err := kitutil.Marshal(req)
	require.NoError(t, err)
	for _, policy := range []types.ConversionLossPolicy{types.ConversionLossPolicyAllow, types.ConversionLossPolicySafe} {
		got, err := ConvertRequest(t.Context(), cacheMeta(policy), types.RelayFormatOpenAIResponses, req)
		require.NoError(t, err)
		require.Len(t, got.Diagnostics, 1)
		assert.Equal(t, "cache_breakpoint_unrepresentable", got.Diagnostics[0].Code)
		assert.Equal(t, "messages[1].content[0].prompt_cache_breakpoint", got.Diagnostics[0].Path)
		assert.JSONEq(t, `[{"role":"user","content":"hi"},
			{"role":"assistant","content":[{"type":"output_text","text":"answer"},{"type":"output_text","text":"tail"}]},
			{"role":"user","content":[{"type":"input_text","text":"next","prompt_cache_breakpoint":{"mode":"explicit"}}]}]`, string(got.Value.(*dto.OpenAIResponsesRequest).Input))
	}
	_, err = ConvertRequest(t.Context(), cacheMeta(types.ConversionLossPolicyStrict), types.RelayFormatOpenAIResponses, req)
	var loss *types.ConversionLossError
	require.ErrorAs(t, err, &loss)
	after, err := kitutil.Marshal(req)
	require.NoError(t, err)
	assert.JSONEq(t, string(before), string(after))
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

func TestChatResponsesCacheRefusal(t *testing.T) {
	const mark = `{"role":"user","content":[{"type":"text","text":"question","prompt_cache_breakpoint":{"mode":"explicit"}}]}`
	const converted = `{"role":"user","content":[{"type":"input_text","text":"question","prompt_cache_breakpoint":{"mode":"explicit"}}]}`
	const refusal = `{"type":"refusal","refusal":"declined"}`
	const assistant = `{"role":"assistant","content":[` + refusal + `]}`
	for _, tc := range []struct{ name, history, want string }{
		{"before", assistant + "," + mark, assistant + "," + converted},
		{"after", mark + "," + assistant, converted + "," + assistant},
		{"mixed without marker", `{"role":"assistant","content":[{"type":"text","text":"one"},` + refusal + `,{"type":"text","text":"two"}]}`, `{"role":"assistant","content":[{"type":"output_text","text":"one"},` + refusal + `,{"type":"output_text","text":"two"}]}`},
		{"message field", `{"role":"assistant","content":null,"refusal":"declined"}`, assistant},
		{"normalized role", `{"role":" assistant ","content":null,"refusal":"declined"}`, assistant},
		{"normalized role block", `{"role":" assistant ","content":[` + refusal + `]}`, assistant},
		{"both forms", `{"role":"assistant","refusal":"declined","content":[` + refusal + `]}`, assistant},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := cacheHistory(t, types.RelayFormatOpenAI, tc.history)
			got, err := ConvertRequest(t.Context(), cacheMeta(types.ConversionLossPolicyStrict), types.RelayFormatOpenAIResponses, req)
			require.NoError(t, err)
			assert.Empty(t, got.Diagnostics)
			out := got.Value.(*dto.OpenAIResponsesRequest)
			assert.JSONEq(t, "["+tc.want+"]", string(out.Input))
			assert.Equal(t, 1, strings.Count(req.(*dto.GeneralOpenAIRequest).GetTokenCountMeta().CombineText, "declined"))
			assert.Equal(t, 1, strings.Count(out.GetTokenCountMeta().CombineText, "declined"))
		})
	}
}

func TestResponsesToolMediaCacheBoundary(t *testing.T) {
	const marked = `{"type":"input_text","text":"fixed","prompt_cache_breakpoint":{"mode":"explicit","ttl":"12h"}}`
	const image = `{"type":"input_image","image_url":"https://example.test/a.png"}`
	const file = `{"type":"input_file","file_id":"file_1"}`
	const tool = `{"type":"function_call_output","call_id":"a","output":[`
	const custom = `{"type":"custom_tool_call_output","call_id":"b","output":[`
	const later = `{"role":"user","content":[` + marked + `]}`

	for _, tc := range []struct{ name, batch string }{
		{"unmarked mixed result", tool + image + `,{"type":"input_text","text":"tail"}]}`},
		{"unmarked parallel batch", tool + image + `]},` + custom + `{"type":"input_text","text":"tail"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := cacheHistory(t, types.RelayFormatOpenAIResponses, tc.batch+","+later)
			got, err := ConvertRequest(t.Context(), cacheMeta(types.ConversionLossPolicyStrict), types.RelayFormatOpenAI, req)
			require.NoError(t, err)
			assert.Empty(t, got.Diagnostics)
			messages := got.Value.(*dto.GeneralOpenAIRequest).Messages
			require.GreaterOrEqual(t, len(messages), 3)
			wire, err := kitutil.Marshal(messages[len(messages)-2:])
			require.NoError(t, err)
			assert.JSONEq(t, `[
				{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.test/a.png"}}]},
				{"role":"user","content":[{"type":"text","text":"fixed","prompt_cache_breakpoint":{"mode":"explicit","ttl":"12h"}}]}
			]`, string(wire))
		})
	}

	t.Run("keep text boundary before media and keep tools together", func(t *testing.T) {
		req := cacheHistory(t, types.RelayFormatOpenAIResponses, tool+marked+`,{"type":"input_text","text":"tail"},`+image+","+file+`]},`+custom+`{"type":"input_text","text":"ok"}]}`)
		got, err := ConvertRequest(t.Context(), cacheMeta(types.ConversionLossPolicyStrict), types.RelayFormatOpenAI, req)
		require.NoError(t, err)
		assert.Empty(t, got.Diagnostics)
		wire, err := kitutil.Marshal(got.Value.(*dto.GeneralOpenAIRequest).Messages)
		require.NoError(t, err)
		assert.JSONEq(t, `[
			{"role":"tool","tool_call_id":"a","content":[{"type":"text","text":"fixed","prompt_cache_breakpoint":{"mode":"explicit","ttl":"12h"}},{"type":"text","text":"tail"}]},
			{"role":"tool","tool_call_id":"b","content":"ok"},
			{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.test/a.png"}},{"type":"file","file":{"file_id":"file_1"}}]}
		]`, string(wire))
	})

	for _, tc := range []struct{ name, part string }{
		{"missing file", `{"type":"input_file"}`},
		{"uploaded image without a Chat URL", `{"type":"input_image","file_id":"file_1"}`},
		{"uploaded audio without inline data", `{"type":"input_audio","file_id":"file_1"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := cacheHistory(t, types.RelayFormatOpenAIResponses, tool+marked+","+image+","+tc.part+`]}`)
			_, err := ConvertRequest(t.Context(), cacheMeta(types.ConversionLossPolicyStrict), types.RelayFormatOpenAI, req)
			var loss *types.ConversionLossError
			require.ErrorAs(t, err, &loss)
			require.Len(t, loss.Diagnostics, 1)
			assert.Equal(t, "unsupported_media_type", loss.Diagnostics[0].Code)
			assert.Equal(t, "input[0].output[2]", loss.Diagnostics[0].Path)
		})
	}

	for _, tc := range []struct{ name, history, path string }{
		{"media before marker", tool + image + "," + marked + `]}`, "input[0].output[1]"},
		{"second marker crosses media", custom + marked + "," + file + "," + marked + `]}`, "input[0].output[2]"},
		{"previous tool media", tool + image + `]},` + custom + marked + `]}`, "input[1].output[0]"},
		{"later marker after media moved", tool + marked + "," + image + `,{"type":"input_text","text":"tail"}]},` + later, "input[1].content[0]"},
		{"marker on tool image", tool + `{"type":"input_image","image_url":"https://example.test/a.png","prompt_cache_breakpoint":{"mode":"explicit"}}]}`, "input[0].output[0]"},
		{"unknown part cannot stringify marker", tool + marked + `,{"type":"record"}]}`, "input[0].output[0]"},
		{"previous file omitted", `{"role":"user","content":[{"type":"input_file"}]},` + tool + marked + `]}`, "input[1].output[0]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := cacheHistory(t, types.RelayFormatOpenAIResponses, tc.history)
			_, err := ConvertRequest(t.Context(), cacheMeta(""), types.RelayFormatOpenAI, req)
			var loss *types.ConversionLossError
			require.ErrorAs(t, err, &loss)
			require.Len(t, loss.Diagnostics, 1)
			d := loss.Diagnostics[0]
			assert.Equal(t, tc.path+".prompt_cache_breakpoint", d.Path)
			assert.Equal(t, types.ConversionDiagnosticError, d.Severity)
			assert.Equal(t, types.RelayFormat(types.RelayFormatOpenAIResponses), d.From)
			assert.Equal(t, types.RelayFormatOpenAI, d.To)
		})
	}
}

func TestChatResponsesInstructionMedia(t *testing.T) {
	const image = `{"type":"image_url","image_url":{"url":"https://example.test/a.png"}}`
	const user = `{"role":"user","content":"run"}`
	for _, tc := range []struct{ name, message, path, instructions string }{
		{"system image only", `{"role":"system","content":[` + image + `]}`, "messages[0].content[0]", ""},
		{"developer media between texts", `{"role":"developer","content":[{"type":"text","text":"first"},{"type":"file","file":{"file_id":"file_1"}},{"type":"text","text":"last"}]}`, "messages[0].content[1]", `"first\nlast"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := cacheHistory(t, types.RelayFormatOpenAI, tc.message+","+user).(*dto.GeneralOpenAIRequest)
			req.PromptCacheKey = "key"
			for _, policy := range []types.ConversionLossPolicy{"", types.ConversionLossPolicySafe, types.ConversionLossPolicyStrict} {
				got, err := ConvertRequest(t.Context(), cacheMeta(policy), types.RelayFormatOpenAIResponses, req)
				if policy == types.ConversionLossPolicyStrict {
					var loss *types.ConversionLossError
					require.ErrorAs(t, err, &loss)
					require.Len(t, loss.Diagnostics, 1)
					assert.Equal(t, tc.path, loss.Diagnostics[0].Path)
					continue
				}
				require.NoError(t, err)
				out := got.Value.(*dto.OpenAIResponsesRequest)
				assert.Equal(t, tc.instructions, string(out.Instructions))
				assert.JSONEq(t, "["+user+"]", string(out.Input))
				require.Len(t, got.Diagnostics, 1)
				assert.Equal(t, "unsupported_content_part", got.Diagnostics[0].Code)
				assert.Equal(t, tc.path, got.Diagnostics[0].Path)
			}
		})
	}

	t.Run("marked history retains structured instructions", func(t *testing.T) {
		req := cacheHistory(t, types.RelayFormatOpenAI, `{"role":"system","content":[`+image+`]},{"role":"user","content":[{"type":"text","text":"run","prompt_cache_breakpoint":{"mode":"explicit"}}]}`)
		got, err := ConvertRequest(t.Context(), cacheMeta(types.ConversionLossPolicyStrict), types.RelayFormatOpenAIResponses, req)
		require.NoError(t, err)
		assert.Empty(t, got.Diagnostics)
		out := got.Value.(*dto.OpenAIResponsesRequest)
		assert.Empty(t, out.Instructions)
		assert.JSONEq(t, `[{"role":"system","content":[{"type":"input_image","image_url":"https://example.test/a.png","detail":"auto"}]},{"role":"user","content":[{"type":"input_text","text":"run","prompt_cache_breakpoint":{"mode":"explicit"}}]}]`, string(out.Input))
	})
}

func TestChatResponsesCachePrefix(t *testing.T) {
	const marked = `{"role":"user","content":[{"type":"text","text":"question","prompt_cache_breakpoint":{"mode":"explicit"}}]}`
	const unknown = `{"role":"assistant","content":[{"type":"text","text":"kept"},{"type":"future"}]}`
	for _, earlier := range []string{unknown, `{"role":"assistant","refusal":"declined","content":[{"type":"future"}]}`} {
		req := cacheHistory(t, types.RelayFormatOpenAI, earlier+","+marked)
		_, err := ConvertRequest(t.Context(), nil, types.RelayFormatOpenAIResponses, req)
		require.ErrorContains(t, err, "prompt_cache_breakpoint")
	}
	for _, history := range []string{marked + "," + unknown, unknown, `{"role":"user","content":[{"type":"text","text":"kept","prompt_cache_breakpoint":{"mode":"explicit"}},{"type":"future"}]}`} {
		req := cacheHistory(t, types.RelayFormatOpenAI, history)
		out, err := ConvertRequest(t.Context(), nil, types.RelayFormatOpenAIResponses, req)
		require.NoError(t, err)
		input := string(out.Value.(*dto.OpenAIResponsesRequest).Input)
		assert.Contains(t, input, "kept")
		assert.Equal(t, strings.Count(history, "prompt_cache_breakpoint"), strings.Count(input, "prompt_cache_breakpoint"))
		require.Len(t, out.Diagnostics, 1)
		assert.Equal(t, "unsupported_content_part", out.Diagnostics[0].Code)
		_, err = ConvertRequest(t.Context(), cacheMeta(types.ConversionLossPolicyStrict), types.RelayFormatOpenAIResponses, req)
		var loss *types.ConversionLossError
		require.ErrorAs(t, err, &loss)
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

func TestGeminiPreservesMidConversationDeveloperInContents(t *testing.T) {
	const history = `{"role":"system","content":"base system"},` +
		`{"role":"developer","content":"leading developer rules"},` +
		`{"role":"user","content":"turn 1"},` +
		`{"role":"assistant","content":"reply 1"},` +
		`{"role":"developer","content":"mid-conversation developer update"},` +
		`{"role":"user","content":"turn 2"}`

	for _, src := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses} {
		t.Run(string(src), func(t *testing.T) {
			req := cacheHistory(t, src, history)
			got, err := ConvertRequest(t.Context(), &convmeta.Values{UpstreamModelName: "gemini-4-neon"}, types.RelayFormatGemini, req)
			require.NoError(t, err)
			out, ok := got.Value.(*dto.GeminiChatRequest)
			require.True(t, ok)

			require.NotNil(t, out.SystemInstructions)
			require.Len(t, out.SystemInstructions.Parts, 1)
			assert.Equal(t, "base system\nleading developer rules", out.SystemInstructions.Parts[0].Text)

			require.Len(t, out.Contents, 4)
			assert.Equal(t, "user", out.Contents[0].Role)
			assert.Equal(t, "turn 1", out.Contents[0].Parts[0].Text)
			assert.Equal(t, "model", out.Contents[1].Role)
			assert.Equal(t, "reply 1", out.Contents[1].Parts[0].Text)
			assert.Equal(t, "user", out.Contents[2].Role)
			assert.Equal(t, "mid-conversation developer update", out.Contents[2].Parts[0].Text)
			assert.Equal(t, "user", out.Contents[3].Role)
			assert.Equal(t, "turn 2", out.Contents[3].Parts[0].Text)
		})
	}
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

func TestMessagesCacheUnrepresentableParts(t *testing.T) {
	const hint = `"cache_control":{"type":"ephemeral"}`
	const image = `{"type":"image","source":{"type":"url","url":"https://example.test/shot.png"}}`
	const tool = `{"role":"user","content":[{"type":"tool_result","tool_use_id":"c",` + hint + `,"content":[{"type":"text","text":"caption"},` + image + `]}]}`
	const assistant = `{"role":"assistant","content":[{"type":"text","text":"answer",` + hint + `}]}`
	const tail = `{"role":"user","content":[{"type":"text","text":"next",` + hint + `}]}`
	for _, tc := range []struct {
		name, history, kept string
		router              bool
	}{
		{"assistant", assistant, "answer", false},
		{"router assistant", assistant, "answer", true},
		{"router image at end", tool, "shot.png", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var req dto.ClaudeRequest
			require.NoError(t, kitutil.Unmarshal([]byte(`{"model":"gpt-5.6","messages":[`+tc.history+","+tail+`]}`), &req))
			for _, policy := range []types.ConversionLossPolicy{"", types.ConversionLossPolicySafe, types.ConversionLossPolicyStrict} {
				meta := cacheMeta(policy)
				meta.Options.OpenRouterDialect = tc.router
				meta.Options.NativeOpenAI = !tc.router
				got, err := ConvertRequest(t.Context(), meta, types.RelayFormatOpenAIResponses, &req)
				if policy == types.ConversionLossPolicyStrict {
					var loss *types.ConversionLossError
					require.ErrorAs(t, err, &loss)
					require.Len(t, loss.Diagnostics, 1)
					assert.Equal(t, "cache_breakpoint_unrepresentable", loss.Diagnostics[0].Code)
					continue
				}
				require.NoError(t, err)
				var items []struct {
					Output  []dto.MediaContent `json:"output"`
					Content []dto.MediaContent `json:"content"`
				}
				input := got.Value.(*dto.OpenAIResponsesRequest).Input
				require.NoError(t, kitutil.Unmarshal(input, &items))
				require.Len(t, items, 2)
				assert.Contains(t, string(input), tc.kept)
				assert.Equal(t, 1, strings.Count(string(input), "prompt_cache_breakpoint"))
				require.Len(t, items[1].Content, 1)
				assert.NotEmpty(t, items[1].Content[0].PromptCacheBreakpoint)
				if tc.history == tool {
					require.Len(t, items[0].Output, 2)
					assert.Equal(t, "caption", items[0].Output[0].Text)
					assert.Equal(t, "input_image", items[0].Output[1].Type)
				}
				require.Len(t, got.Diagnostics, 1)
				assert.Equal(t, "cache_breakpoint_unrepresentable", got.Diagnostics[0].Code)
			}
		})
	}
}

func TestMessagesCacheNestedToolText(t *testing.T) {
	const mark = `,"cache_control":{"type":"ephemeral","ttl":"1h"}`
	const point = `,"prompt_cache_breakpoint":{"mode":"explicit"}`
	for _, dst := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses} {
		for _, outer := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/outer=%t", dst, outer), func(t *testing.T) {
				var req dto.ClaudeRequest
				extra, tail := "", ""
				if outer {
					extra, tail = mark, point
				}
				raw := `{"model":"gpt-5.6","messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"c","content":[{"type":"text","text":"fixed"` + mark + `},{"type":"text","text":"changing"}]` + extra + `}]}]}`
				require.NoError(t, kitutil.Unmarshal([]byte(raw), &req))
				got, err := ConvertRequest(t.Context(), cacheMeta(types.ConversionLossPolicyStrict), dst, &req)
				require.NoError(t, err)
				assert.Empty(t, got.Diagnostics)
				var wire []byte
				kind := "text"
				if dst == types.RelayFormatOpenAI {
					messages := got.Value.(*dto.GeneralOpenAIRequest).Messages
					require.Len(t, messages, 1)
					wire, err = kitutil.Marshal(messages[0].Content)
					require.NoError(t, err)
				} else {
					var items []struct {
						Output []dto.MediaContent `json:"output"`
					}
					require.NoError(t, kitutil.Unmarshal(got.Value.(*dto.OpenAIResponsesRequest).Input, &items))
					require.Len(t, items, 1)
					wire, err = kitutil.Marshal(items[0].Output)
					require.NoError(t, err)
					kind = "input_text"
				}
				assert.JSONEq(t, `[{"type":"`+kind+`","text":"fixed"`+point+`},{"type":"`+kind+`","text":"changing"`+tail+`}]`, string(wire))
			})
		}
	}
}

func TestMessagesCacheNestedToolMedia(t *testing.T) {
	const raw = `{"model":"gpt-5.6","messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"c","cache_control":{"type":"ephemeral"},"content":[{"type":"text","text":"fixed","cache_control":{"type":"ephemeral"}},{"type":"image","source":{"type":"url","url":"https://example.test/a.png"}}]}]}]}`
	var req dto.ClaudeRequest
	require.NoError(t, kitutil.Unmarshal([]byte(raw), &req))

	// Responses can keep both boundaries. Chat has to move the image to a user message.
	got, err := ConvertRequest(t.Context(), cacheMeta(types.ConversionLossPolicyStrict), types.RelayFormatOpenAIResponses, &req)
	require.NoError(t, err)
	assert.JSONEq(t, `[{"type":"function_call_output","call_id":"c","output":[{"type":"input_text","text":"fixed","prompt_cache_breakpoint":{"mode":"explicit"}},{"type":"input_image","image_url":"https://example.test/a.png","detail":"auto","prompt_cache_breakpoint":{"mode":"explicit"}}]}]`, string(got.Value.(*dto.OpenAIResponsesRequest).Input))

	got, err = ConvertRequest(t.Context(), cacheMeta(types.ConversionLossPolicySafe), types.RelayFormatOpenAI, &req)
	require.NoError(t, err)
	messages := got.Value.(*dto.GeneralOpenAIRequest).Messages
	require.Len(t, messages, 2)
	assert.Equal(t, "fixed", messages[0].StringContent())
	image := messages[1].ParseContent()
	require.Len(t, image, 1)
	assert.NotEmpty(t, image[0].PromptCacheBreakpoint)
	require.Len(t, got.Diagnostics, 1)
	assert.Equal(t, "cache_breakpoint_unrepresentable", got.Diagnostics[0].Code)
	_, err = ConvertRequest(t.Context(), cacheMeta(types.ConversionLossPolicyStrict), types.RelayFormatOpenAI, &req)
	var loss *types.ConversionLossError
	require.ErrorAs(t, err, &loss)
}

func TestChatResponsesCacheRefusalIsolation(t *testing.T) {
	req := cacheHistory(t, types.RelayFormatOpenAI, `{"role":"assistant","content":[{"type":"text","text":"intro"},{"type":"refusal","refusal":"declined"}]}`).(*dto.GeneralOpenAIRequest)
	// Other channel adaptors marshal ParseContent directly. The Responses
	// view must not affect that representation, regardless of call order.
	message := &req.Messages[0]
	textOnly := []dto.MediaContent{{Type: dto.ContentTypeText, Text: "intro"}}
	assert.Equal(t, textOnly, message.ParseContent())
	got, err := ConvertRequest(t.Context(), nil, types.RelayFormatOpenAIResponses, req)
	require.NoError(t, err)
	assert.JSONEq(t, `[{"role":"assistant","content":[{"type":"output_text","text":"intro"},{"type":"refusal","refusal":"declined"}]}]`, string(got.Value.(*dto.OpenAIResponsesRequest).Input))
	assert.Equal(t, textOnly, message.ParseContent())
	assert.Equal(t, 1, strings.Count(req.GetTokenCountMeta().CombineText, "declined"))
}

func TestMessagesCacheIncompleteToolPrefix(t *testing.T) {
	var req dto.ClaudeRequest
	require.NoError(t, kitutil.Unmarshal([]byte(`{"model":"gpt-5.6","messages":[
		{"role":"user","content":[{"type":"image","source":{"type":"file","file_id":"omitted"}}]},
		{"role":"assistant","content":[{"type":"tool_use","id":"a","name":"read","input":{}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":[{"type":"text","text":"ok","cache_control":{"type":"ephemeral"}}]}]}]}`), &req))
	got, err := ConvertRequestVia(t.Context(), cacheMeta(""), &req, types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses)
	require.NoError(t, err)
	var input []struct {
		Type   string `json:"type"`
		Output any    `json:"output"`
	}
	require.NoError(t, kitutil.Unmarshal(got.Value.(*dto.OpenAIResponsesRequest).Input, &input))
	require.NotEmpty(t, input)
	last := input[len(input)-1]
	assert.Equal(t, "function_call_output", last.Type)
	assert.Equal(t, "ok", last.Output)
	assert.NotEmpty(t, got.Diagnostics)
}

func TestChatResponsesCacheTypedLoss(t *testing.T) {
	parts := []dto.MediaContent{{Type: "text", Text: "known", PromptCacheBreakpoint: []byte(`{"mode":"explicit"}`)}, {Type: "future"}}
	req := &dto.GeneralOpenAIRequest{Model: "gpt-5.6", Messages: []dto.Message{{Role: "user", Content: parts}}}
	got, err := ConvertRequest(t.Context(), nil, types.RelayFormatOpenAIResponses, req)
	require.NoError(t, err)
	assert.JSONEq(t, `[{"role":"user","content":[{"type":"input_text","text":"known","prompt_cache_breakpoint":{"mode":"explicit"}}]}]`, string(got.Value.(*dto.OpenAIResponsesRequest).Input))
	require.Len(t, got.Diagnostics, 1)
	assert.Equal(t, "unsupported_content_part", got.Diagnostics[0].Code)
	_, err = ConvertRequest(t.Context(), cacheMeta(types.ConversionLossPolicyStrict), types.RelayFormatOpenAIResponses, req)
	var loss *types.ConversionLossError
	require.ErrorAs(t, err, &loss)
	req.Messages[0].Content = []dto.MediaContent{parts[1], parts[0]}
	_, err = ConvertRequest(t.Context(), nil, types.RelayFormatOpenAIResponses, req)
	require.ErrorContains(t, err, "prompt_cache_breakpoint")
}

func TestGeminiLateInstructionKeepsTextOnlyAndPreservesToolAdjacency(t *testing.T) {
	t.Run("chat keeps markdown image literal in late developer text", func(t *testing.T) {
		const msg = `before ![x](data:image/png;base64,aQ==) KEEP_THIS_TAIL`
		req := cacheHistory(t, types.RelayFormatOpenAI,
			`{"role":"system","content":"base"},`+
				`{"role":"user","content":"turn 1"},`+
				`{"role":"developer","content":"`+msg+`"}`)
		got, err := ConvertRequest(t.Context(), &convmeta.Values{UpstreamModelName: "gemini-4-neon"}, types.RelayFormatGemini, req)
		require.NoError(t, err)
		out := got.Value.(*dto.GeminiChatRequest)
		require.Len(t, out.Contents, 2)
		require.Len(t, out.Contents[1].Parts, 1)
		assert.Nil(t, out.Contents[1].Parts[0].InlineData)
		assert.Equal(t, msg, out.Contents[1].Parts[0].Text)
	})

	t.Run("responses ignores media inside late developer instruction", func(t *testing.T) {
		req := cacheHistory(t, types.RelayFormatOpenAIResponses,
			`{"role":"system","content":"base"},`+
				`{"role":"user","content":"turn 1"},`+
				`{"role":"developer","content":[{"type":"input_text","text":"keep text"},{"type":"input_image","image_url":"`+unavailableImageURL+`"}]}`)
		got, err := ConvertRequest(t.Context(), &convmeta.Values{UpstreamModelName: "gemini-4-neon"}, types.RelayFormatGemini, req)
		require.NoError(t, err)
		out := got.Value.(*dto.GeminiChatRequest)
		require.Len(t, out.Contents, 2)
		require.Len(t, out.Contents[1].Parts, 1)
		assert.Nil(t, out.Contents[1].Parts[0].InlineData)
		assert.Equal(t, "keep text", out.Contents[1].Parts[0].Text)
	})

	t.Run("chat defers developer between tool calls and outputs and degrades orphan tool", func(t *testing.T) {
		req := cacheHistory(t, types.RelayFormatOpenAI,
			`{"role":"user","content":"run"},`+
				`{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"a","arguments":"{}"}},{"id":"c2","type":"function","function":{"name":"b","arguments":"{}"}}]},`+
				`{"role":"tool","tool_call_id":"c1","content":"r1"},`+
				`{"role":"developer","content":"late dev"},`+
				`{"role":"tool","tool_call_id":"c2","content":"r2"},`+
				`{"role":"tool","tool_call_id":"orphan","name":"create_thread","content":"orphaned"}`)
		got, err := ConvertRequest(t.Context(), &convmeta.Values{UpstreamModelName: "gemini-4-neon"}, types.RelayFormatGemini, req)
		require.NoError(t, err)
		out := got.Value.(*dto.GeminiChatRequest)
		require.Len(t, out.Contents, 5)
		assert.Equal(t, "model", out.Contents[1].Role)
		require.Len(t, out.Contents[2].Parts, 2)
		assert.Equal(t, "a", out.Contents[2].Parts[0].FunctionResponse.Name)
		assert.Equal(t, "b", out.Contents[2].Parts[1].FunctionResponse.Name)
		assert.Equal(t, "late dev", out.Contents[3].Parts[0].Text)
		assert.Nil(t, out.Contents[4].Parts[0].FunctionResponse)
		assert.Contains(t, out.Contents[4].Parts[0].Text, "create_thread")
	})

	t.Run("chat assistant turn with empty tool_calls array flushes deferred developer turn", func(t *testing.T) {
		req := cacheHistory(t, types.RelayFormatOpenAI,
			`{"role":"user","content":"run"},`+
				`{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"a","arguments":"{}"}}]},`+
				`{"role":"developer","content":"late dev"},`+
				`{"role":"assistant","content":"moved on","tool_calls":[]}`)
		got, err := ConvertRequest(t.Context(), &convmeta.Values{UpstreamModelName: "gemini-4-neon"}, types.RelayFormatGemini, req)
		require.NoError(t, err)
		out := got.Value.(*dto.GeminiChatRequest)
		require.Len(t, out.Contents, 4)
		assert.Equal(t, "user", out.Contents[2].Role)
		assert.Equal(t, "late dev", out.Contents[2].Parts[0].Text)
		assert.Equal(t, "model", out.Contents[3].Role)
		assert.Equal(t, "moved on", out.Contents[3].Parts[0].Text)
	})
}
