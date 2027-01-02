package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/tokenkit"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newResponsesChatTestContext(t *testing.T, body string, isStream bool) (*gin.Context, *httptest.ResponseRecorder, *http.Response, *relaycommon.RelayInfo) {
	t.Helper()

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set(common.RequestIdKey, "responses-test")

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
	}
	info := &relaycommon.RelayInfo{
		ChannelMeta:        &relaycommon.ChannelMeta{UpstreamModelName: "gpt-test"},
		IsStream:           isStream,
		RelayFormat:        types.RelayFormatOpenAI,
		ShouldIncludeUsage: true,
		DisablePing:        true,
	}
	return c, recorder, resp, info
}

func TestOaiResponsesToChatStreamHandlerConvertsSSEOrderAndUsage(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	body := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-test","created_at":1710000000}}`,
		`data: {"type":"response.output_text.delta","delta":"hello"}`,
		`data: {"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup"}}`,
		`data: {"type":"response.function_call_arguments.delta","output_index":1,"delta":"{\"q\":\"x\"}"}`,
		`data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":2,"output_tokens":3,"total_tokens":5}}}`,
		`data: [DONE]`,
		``,
	}, "\n")

	c, recorder, resp, info := newResponsesChatTestContext(t, body, true)

	usage, err := OaiResponsesToChatStreamHandler(c, info, resp)
	require.Nil(t, err)
	require.NotNil(t, usage)
	require.Equal(t, 2, usage.PromptTokens)
	require.Equal(t, 3, usage.CompletionTokens)
	require.Equal(t, 5, usage.TotalTokens)

	got := recorder.Body.String()
	require.Equal(t, "text/event-stream", recorder.Header().Get("Content-Type"))
	require.Contains(t, got, `"role":"assistant"`)
	require.Contains(t, got, `"content":"hello"`)
	require.Contains(t, got, `"name":"lookup"`)
	require.Contains(t, got, `"arguments":"{\"q\":\"x\"}"`)
	require.Contains(t, got, `"finish_reason":"tool_calls"`)
	require.Contains(t, got, `"usage":{"prompt_tokens":2,"completion_tokens":3,"total_tokens":5`)
	require.Contains(t, got, `data: [DONE]`)
	requireOrderedSubstrings(t, got,
		`"role":"assistant"`,
		`"content":"hello"`,
		`"name":"lookup"`,
		`"arguments":"{\"q\":\"x\"}"`,
		`"finish_reason":"tool_calls"`,
		`"usage":{"prompt_tokens":2,"completion_tokens":3,"total_tokens":5`,
		`data: [DONE]`,
	)
}

func TestOaiResponsesToChatStreamHandlerConvertsClaudeSSETerminalsAndUsage(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	body := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-test","created_at":1710000000}}`,
		`data: {"type":"response.output_text.delta","delta":"hello"}`,
		`data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":2,"output_tokens":3,"total_tokens":5}}}`,
		`data: [DONE]`,
		``,
	}, "\n")

	c, recorder, resp, info := newResponsesChatTestContext(t, body, true)
	info.RelayFormat = types.RelayFormatClaude

	usage, err := OaiResponsesToChatStreamHandler(c, info, resp)
	require.Nil(t, err)
	require.NotNil(t, usage)
	assert.Equal(t, 2, usage.PromptTokens)
	assert.Equal(t, 3, usage.CompletionTokens)
	assert.Equal(t, 5, usage.TotalTokens)

	got := recorder.Body.String()
	assert.Equal(t, "text/event-stream", recorder.Header().Get("Content-Type"))
	assert.Equal(t, 1, strings.Count(got, "event: message_start\n"))
	assert.Equal(t, 1, strings.Count(got, "event: content_block_stop\n"))
	assert.Equal(t, 1, strings.Count(got, "event: message_delta\n"))
	assert.Equal(t, 1, strings.Count(got, "event: message_stop\n"))

	messageDeltaFrame := ""
	for frame := range strings.SplitSeq(got, "\n\n") {
		if strings.HasPrefix(frame, "event: message_delta\n") {
			messageDeltaFrame = frame
			break
		}
	}
	require.NotEmpty(t, messageDeltaFrame)
	assert.Contains(t, messageDeltaFrame, `"type":"message_delta"`)
	assert.Contains(t, messageDeltaFrame, `"stop_reason":"end_turn"`)
	assert.Contains(t, messageDeltaFrame, `"input_tokens":2`)
	assert.Contains(t, messageDeltaFrame, `"output_tokens":3`)
	requireOrderedSubstrings(t, got,
		"event: message_start\n",
		"event: content_block_stop\n",
		"event: message_delta\n",
		"event: message_stop\n",
	)
}

func TestResponsesReasoningOnlyPreservesEstimatedUsage(t *testing.T) {
	const response = `{"model":"gpt-test","status":"incomplete","output":[{"type":"reasoning","content":[{"type":"reasoning_text","text":"plan only"}]}]}`
	const summary = `{"model":"gpt-test","status":"incomplete","output":[{"type":"reasoning","summary":[{"type":"summary_text","text":"plan only"}]}]}`
	const delta = "data: " + `{"type":"response.reasoning_text.delta","item_id":"rs","output_index":0,"delta":"plan only"}` + "\n\n"
	const empty = "data: " + `{"type":"response.incomplete","response":{"output":[]}}` + "\n\n"
	for _, tc := range []struct {
		name, body string
		wantOutput int
	}{
		{"json", response, 2},
		{"json summary", summary, 2},
		{"buffered summary", "data: " + `{"type":"response.incomplete","response":` + summary + "}\n\n", 2},
		{"recovered delta", delta + empty, 2},
		{"upstream usage", delta + strings.Replace(empty, `"output":[]`, `"output":[],"usage":{"input_tokens":7,"output_tokens":12,"total_tokens":19}`, 1), 12},
		{"buffered", "data: " + `{"type":"response.incomplete","response":` + response + "}\n\n", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, w, resp, info := newResponsesChatTestContext(t, tc.body, false)
			info.SetEstimatePromptTokens(7)
			handle := OaiResponsesToChatBufferedStreamHandler
			if strings.HasPrefix(tc.name, "json") {
				resp.Header.Set("Content-Type", "application/json")
				handle = OaiResponsesToChatHandler
			}
			usage, err := handle(c, info, resp)
			require.Nil(t, err)
			require.NotNil(t, usage)
			var chat dto.OpenAITextResponse
			require.NoError(t, common.Unmarshal(w.Body.Bytes(), &chat))
			require.Len(t, chat.Choices, 1)
			choice := chat.Choices[0]
			assert.Empty(t, choice.Message.StringContent())
			assert.Equal(t, "plan only", choice.Message.GetReasoningContent())
			assert.Equal(t, "length", choice.FinishReason)
			assert.Equal(t, 7, usage.PromptTokens)
			assert.Equal(t, tc.wantOutput, usage.CompletionTokens)
			assert.Equal(t, tc.wantOutput, chat.Usage.CompletionTokens)
			assert.Equal(t, 7+tc.wantOutput, usage.TotalTokens)
			assert.Equal(t, usage.TotalTokens, chat.Usage.TotalTokens)
		})
	}
}

func TestBufferedResponsesReuseStreamUsage(t *testing.T) {
	const (
		reason  = `{"type":"reasoning","id":"rs","content":[{"type":"reasoning_text","text":"plan only"}],"summary":[{"type":"summary_text","text":"same thought"}]}`
		message = `{"type":"message","id":"m","role":"assistant","content":[{"type":"output_text","text":"ANSWER"}]}`
		body    = "data: " + `{"type":"response.output_item.done","output_index":0,"item":` + reason + "}\n\n" +
			"data: " + `{"type":"response.output_item.done","output_index":1,"item":` + message + "}\n\n" +
			"data: " + `{"type":"response.completed","response":{"status":"completed","output":[` + reason + "]}}\n\n"
	)
	for _, tc := range []struct {
		name, prefix string
		want         int
		estimated    bool
	}{
		{"recovered answer takes priority over reasoning", "", tokenkit.Count("gpt-test", "ANSWER"), true},
		{"earlier usage", "data: " + `{"type":"response.in_progress","response":{"usage":{"input_tokens":7,"output_tokens":12,"total_tokens":19}}}` + "\n\n", 12, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, w, resp, info := newResponsesChatTestContext(t, tc.prefix+body, false)
			info.SetEstimatePromptTokens(7)
			usage, err := OaiResponsesToChatBufferedStreamHandler(c, info, resp)
			require.Nil(t, err)
			var result dto.OpenAITextResponse
			require.NoError(t, common.Unmarshal(w.Body.Bytes(), &result))
			require.Len(t, result.Choices, 1)
			assert.Equal(t, "ANSWER", result.Choices[0].Message.StringContent())
			assert.Equal(t, "plan only", result.Choices[0].Message.GetReasoningContent())
			require.NotNil(t, info.Generation.Usage)
			assert.Equal(t, tc.want, info.Generation.Usage.CompletionTokens)
			assert.Equal(t, tc.want, usage.CompletionTokens)
			assert.Equal(t, tc.want, result.Usage.CompletionTokens)
			assert.Equal(t, tc.estimated, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
		})
	}
}

func TestBufferedResponsesMergePromptOnlyTerminal(t *testing.T) {
	const (
		early  = `data: {"type":"response.in_progress","response":{"usage":{"input_tokens":7,"input_tokens_details":{"cached_tokens":4},"output_tokens":12,"total_tokens":19}}}` + "\n"
		prefix = `data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":9,"total_tokens":9`
		end    = `},"output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"OK"}]}]}}` + "\n"
	)
	for _, tc := range []struct {
		name, previous, details string
		cached, output          int
		estimated               bool
	}{
		{"terminal updates cache", early, `,"input_tokens_details":{"cached_tokens":3}`, 3, 12, false},
		{"omitted cache preserves snapshot", early, "", 4, 12, false},
		{"explicit zero clears cache", early, `,"input_tokens_details":{"cached_tokens":0}`, 0, 12, false},
		{"estimated output", "", "", 0, tokenkit.Count("gpt-test", "OK"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, w, resp, info := newResponsesChatTestContext(t, tc.previous+prefix+tc.details+end, false)
			usage, err := OaiResponsesToChatBufferedStreamHandler(c, info, resp)
			require.Nil(t, err)
			var result dto.OpenAITextResponse
			require.NoError(t, common.Unmarshal(w.Body.Bytes(), &result))
			for _, u := range []*dto.Usage{info.Generation.Usage, usage, &result.Usage} {
				require.NotNil(t, u)
				assert.Equal(t, 9, u.PromptTokens)
				assert.Equal(t, tc.cached, u.PromptTokensDetails.CachedTokens)
				assert.Equal(t, tc.output, u.CompletionTokens)
				assert.Equal(t, 9+tc.output, u.TotalTokens)
			}
			assert.Equal(t, tc.estimated, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
		})
	}
}

func TestBufferedResponsesEstimateIncludesRecoveredMessage(t *testing.T) {
	const body = `data: {"type":"response.output_text.delta","output_index":0,"item_id":"m1","delta":"Hello"}
data: {"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"m1","role":"assistant","content":[{"type":"output_text","text":"Hello"}]}}
data: {"type":"response.output_item.done","output_index":1,"item":{"type":"message","id":"m2","role":"assistant","content":[{"type":"output_text","text":"Here is the rest of the answer."}]}}
data: {"type":"response.completed","response":{"status":"completed","output":[]}}
`
	c, w, resp, info := newResponsesChatTestContext(t, body, false)
	usage, err := OaiResponsesToChatBufferedStreamHandler(c, info, resp)
	require.Nil(t, err)
	var result dto.OpenAITextResponse
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &result))
	require.Len(t, result.Choices, 1)
	answer := result.Choices[0].Message.StringContent()
	assert.Equal(t, "Hello\n\nHere is the rest of the answer.", answer)
	want := tokenkit.Count(info.UpstreamModelName, answer)
	require.NotNil(t, info.Generation.Usage)
	assert.Equal(t, want, info.Generation.Usage.CompletionTokens)
	assert.Equal(t, want, usage.CompletionTokens)
	assert.Equal(t, want, result.Usage.CompletionTokens)
	assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
}

func TestBufferedResponsesPreserveNonAnswerDeltas(t *testing.T) {
	const (
		thought = `data: {"type":"response.reasoning_text.delta","output_index":0,"delta":"plan only"}` + "\n"
		answer  = `data: {"type":"response.output_text.delta","output_index":1,"delta":"Hello"}` + "\n"
		tool    = `data: {"type":"response.output_item.added","output_index":2,"item":{"type":"function_call","id":"fc","call_id":"call","name":"read"}}
data: {"type":"response.function_call_arguments.delta","output_index":2,"delta":"{\"q\":\"example query\"}"}
`
		end  = `data: {"type":"response.completed","response":{"status":"completed","output":[]}}` + "\n"
		args = `{"q":"example query"}`
	)
	for _, tc := range []struct{ name, body, output string }{
		{"answer and tool", answer + tool, "Hello" + args},
		{"reasoning and tool", thought + tool, "plan only" + args},
		{"reasoning and answer", thought + answer, "plan onlyHello"},
		{"all three", thought + answer + tool, "plan onlyHello" + args},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, w, resp, info := newResponsesChatTestContext(t, tc.body+end, false)
			usage, err := OaiResponsesToChatBufferedStreamHandler(c, info, resp)
			require.Nil(t, err)
			var result dto.OpenAITextResponse
			require.NoError(t, common.Unmarshal(w.Body.Bytes(), &result))
			want := tokenkit.Count(info.UpstreamModelName, tc.output)
			require.NotNil(t, info.Generation.Usage)
			assert.Equal(t, want, info.Generation.Usage.CompletionTokens)
			assert.Equal(t, want, usage.CompletionTokens)
			assert.Equal(t, want, result.Usage.CompletionTokens)
		})
	}
}

func TestOaiResponsesToChatBufferedStreamHandlerReturnsJSONFromSSE(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	body := strings.Join([]string{
		`data: {"type":"response.output_text.delta","delta":"buffered text"}`,
		`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup"}}`,
		`data: {"type":"response.function_call_arguments.delta","output_index":0,"delta":"{\"q\":\"x\"}"}`,
		`data: {"type":"response.done","response":{"model":"gpt-test","status":"completed","usage":{"input_tokens":1,"output_tokens":2,"total_tokens":3}}}`,
		`data: [DONE]`,
		``,
	}, "\n")

	c, recorder, resp, info := newResponsesChatTestContext(t, body, false)

	usage, err := OaiResponsesToChatBufferedStreamHandler(c, info, resp)
	require.Nil(t, err)
	require.NotNil(t, usage)
	require.Equal(t, 3, usage.TotalTokens)

	got := recorder.Body.String()
	require.NotContains(t, got, `data:`)
	require.Contains(t, got, `"object":"chat.completion"`)
	require.Contains(t, got, `"content":"buffered text"`)
	require.Contains(t, got, `"name":"lookup"`)
	require.Contains(t, got, `"arguments":"{\"q\":\"x\"}"`)
	require.Contains(t, got, `"finish_reason":"tool_calls"`)
}

func TestResponsesBufferedToolRecoveryByFormat(t *testing.T) {
	const text = `{"type":"message","id":"m","role":"assistant","content":[{"type":"output_text","text":"answer"}]}`
	const pre = "data: " + `{"type":"response.output_item.done","output_index":0,"item":` + text + "}\n\n" +
		"data: " + `{"type":"response.output_item.done","output_index":1,"item":{"type":"custom_tool_call","id":"fc","call_id":"call","name":"read","input":"raw input"}}` + "\n\n"
	for _, tc := range []struct {
		name                  string
		format                types.RelayFormat
		event, status, finish string
	}{
		{"Chat preserves custom input", types.RelayFormatOpenAI, "response.completed", `"completed"`, `"finish_reason":"tool_calls"`},
		{"Claude cannot return custom results", types.RelayFormatClaude, "response.completed", `"completed"`, `"stop_reason":"end_turn"`},
		{"incomplete with null status", types.RelayFormatOpenAI, "response.incomplete", "null", `"finish_reason":"length"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := pre + "data: " + `{"type":"` + tc.event + `","response":{"status":` + tc.status + `,"output":[` + text + "]}}\n\n"
			c, w, resp, info := newResponsesChatTestContext(t, body, false)
			info.RelayFormat = tc.format
			_, apiErr := OaiResponsesToChatBufferedStreamHandler(c, info, resp)
			require.Nil(t, apiErr)
			got := w.Body.String()
			assert.Contains(t, got, tc.finish)
			assert.Contains(t, got, "answer")
			if tc.event == "response.completed" && tc.format == types.RelayFormatOpenAI {
				assert.Contains(t, got, "raw input")
			} else {
				assert.NotContains(t, got, `"name":"read"`)
			}
		})
	}
}

func TestOaiResponsesToChatBufferedStreamHandlerPreservesInterleavedClaudeContent(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	body := strings.Join([]string{
		`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"reasoning","id":"rs_1","summary":[]}}`,
		`data: {"type":"response.reasoning_summary_text.delta","output_index":0,"item_id":"rs_1","delta":"**Planning file inspection**"}`,
		`data: {"type":"response.output_item.added","output_index":1,"item":{"type":"message","id":"msg_1","role":"assistant","content":[]}}`,
		`data: {"type":"response.output_text.delta","output_index":1,"item_id":"msg_1","delta":"I’ll inspect the starter repository."}`,
		`data: {"type":"response.output_item.added","output_index":2,"item":{"type":"reasoning","id":"rs_2","summary":[]}}`,
		`data: {"type":"response.reasoning_summary_text.delta","output_index":2,"item_id":"rs_2","delta":"**Clarifying environment task requirements**"}`,
		`data: {"type":"response.output_item.added","output_index":3,"item":{"type":"message","id":"msg_2","role":"assistant","content":[]}}`,
		`data: {"type":"response.output_text.delta","output_index":3,"item_id":"msg_2","delta":"What would you like me to build?"}`,
		`data: {"type":"response.done","response":{"id":"resp_1","model":"gpt-test","status":"completed","usage":{"input_tokens":1,"output_tokens":2,"total_tokens":3}}}`,
		`data: [DONE]`,
		``,
	}, "\n")

	c, recorder, resp, info := newResponsesChatTestContext(t, body, false)
	info.RelayFormat = types.RelayFormatClaude

	usage, apiErr := OaiResponsesToChatBufferedStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, 3, usage.TotalTokens)

	var claudeResponse dto.ClaudeResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &claudeResponse))
	require.Len(t, claudeResponse.Content, 4)
	assert.Equal(t, []string{"thinking", "text", "thinking", "text"}, []string{
		claudeResponse.Content[0].Type,
		claudeResponse.Content[1].Type,
		claudeResponse.Content[2].Type,
		claudeResponse.Content[3].Type,
	})
	require.NotNil(t, claudeResponse.Content[0].Thinking)
	require.NotNil(t, claudeResponse.Content[2].Thinking)
	assert.Equal(t, "**Planning file inspection**", *claudeResponse.Content[0].Thinking)
	assert.Equal(t, "I’ll inspect the starter repository.", claudeResponse.Content[1].GetText())
	assert.Equal(t, "**Clarifying environment task requirements**", *claudeResponse.Content[2].Thinking)
	assert.Equal(t, "What would you like me to build?", claudeResponse.Content[3].GetText())
}

func TestOaiResponsesToChatHandlersRejectErrorEvents(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	cases := []struct {
		name    string
		event   string
		code    types.ErrorCode
		message string
		param   string
	}{
		{"standard", `{"type":"error","code":"server_error","message":"upstream overloaded","param":"model","sequence_number":1}`, "server_error", "upstream overloaded", "model"},
		{"nullable code", `{"type":"error","code":null,"message":"upstream overloaded","sequence_number":1}`, types.ErrorCodeBadResponse, "upstream overloaded", ""},
		{"legacy error", `{"type":"response.error"}`, types.ErrorCodeBadResponse, "responses stream error: response.error", ""},
		{"failed status", `{"type":"response.done","response":{"status":"failed","error":{"code":"failed","message":"not completed"}}}`, "failed", "not completed", ""},
		{"legacy failed", `{"type":"response.failed"}`, types.ErrorCodeBadResponse, "responses stream error: response.failed", ""},
		{"empty standard", `{"type":"error"}`, types.ErrorCodeBadResponse, "responses stream error: error", ""},
		{"nested error takes precedence", `{"type":"error","code":"server_error","message":"outer message","response":{"error":{"type":"invalid_request_error","code":"nested_error","message":"nested message"}}}`, "nested_error", "nested message", ""},
		{"nested failed", `{"type":"response.failed","response":{"error":{"type":"server_error","code":"nested_error","message":"nested message"}}}`, "nested_error", "nested message", ""},
		{"top-level error object", `{"error":{"type":"stream_error","code":"server_error","message":"The system is currently experiencing high demand"}}`, "server_error", "The system is currently experiencing high demand", ""},
		{"top-level error numeric code", `{"error":{"type":"stream_error","code":500,"message":"upstream gateway 500"}}`, "500", "upstream gateway 500", ""},
		{"top-level error type fallback", `{"error":{"type":"overloaded_error","message":"Overloaded"}}`, "overloaded_error", "Overloaded", ""},
		{"hybrid type error with nested error object", `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded","param":"model"}}`, "overloaded_error", "Overloaded", "model"},
		{"top-level string error", `{"error":"upstream stream failed"}`, "error", "upstream stream failed", ""},
	}
	for _, isStream := range []bool{false, true} {
		for _, tc := range cases {
			name := "buffered/"
			if isStream {
				name = "stream/"
			}
			t.Run(name+tc.name, func(t *testing.T) {
				body := "data: " + tc.event + "\n\n"
				c, recorder, resp, info := newResponsesChatTestContext(t, body, isStream)
				var usage *dto.Usage
				var apiErr *types.NewAPIError
				if isStream {
					usage, apiErr = OaiResponsesToChatStreamHandler(c, info, resp)
				} else {
					usage, apiErr = OaiResponsesToChatBufferedStreamHandler(c, info, resp)
				}
				require.NotNil(t, apiErr, "an upstream error must fail before any output is sent")
				assert.Nil(t, usage)
				assert.Empty(t, recorder.Body.String(), "do not synthesize a successful response after an error")
				clientErr := apiErr.ForClient()
				assert.Equal(t, tc.code, clientErr.GetErrorCode())
				assert.Equal(t, tc.message, clientErr.Error())
				assert.Equal(t, tc.param, clientErr.ToOpenAIError().Param)
				assert.Equal(t, string(tc.code), clientErr.ToClaudeError().Type)
				assert.False(t, types.IsSkipRetryError(apiErr), "errors before output may retry")
			})
		}
	}
}

func TestResponsesDiagnosticsDoNotDriveFailurePolicy(t *testing.T) {
	const upstream = "private-upstream.example"
	events := []*dto.ResponsesStreamResponse{
		{Type: "error", Code: string(types.ErrorCodeViolationFeeGrokCSAM), Message: service.CSAMViolationMarker, Param: upstream},
		{Error: map[string]any{"code": string(types.ErrorCodeViolationFeeGrokCSAM), "message": service.CSAMViolationMarker, "param": upstream}},
	}
	for _, event := range events {
		apiErr := service.NormalizeViolationFeeError(responsesStreamAPIError(event))
		require.NotNil(t, apiErr)
		assert.Equal(t, types.ErrorCodeBadResponse, apiErr.GetErrorCode())
		assert.False(t, service.HasCSAMViolationMarker(apiErr))
		assert.False(t, types.IsSkipRetryError(apiErr))
		client := apiErr.ForClient()
		assert.Equal(t, string(types.ErrorCodeViolationFeeGrokCSAM), client.ToOpenAIError(upstream).Code)
		assert.Equal(t, service.CSAMViolationMarker, client.ToClaudeError(upstream).Message)
		assert.Empty(t, client.ToOpenAIError(upstream).Param)
	}
	codeEvent := &dto.ResponsesStreamResponse{Type: "error", Code: upstream, Message: service.CSAMViolationMarker, Param: upstream}
	client := responsesStreamAPIError(codeEvent).ForClient()
	assert.NotEqual(t, upstream, client.ToOpenAIError(upstream).Code)
	assert.NotEqual(t, upstream, client.ToClaudeError(upstream).Type)
}

func TestOaiResponsesToChatStreamHandlerFailsOnMalformedOrInterruptedStream(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	const (
		created = "data: " + `{"type":"response.created","response":{"id":"resp_1","model":"gpt-test"}}` + "\n\n"
		hello   = "data: " + `{"type":"response.output_text.delta","delta":"hello"}` + "\n\n"
		badJSON = "data: not-json\n\n"
	)

	for _, format := range []types.RelayFormat{types.RelayFormatClaude, types.RelayFormatOpenAI} {
		for _, kind := range []string{"malformed", "read_error"} {
			makeBody := func(prefix string) io.Reader {
				if kind == "malformed" {
					return strings.NewReader(prefix + badJSON)
				}
				return io.MultiReader(strings.NewReader(prefix), iotest.ErrReader(io.ErrUnexpectedEOF))
			}

			t.Run(string(format)+"/"+kind+"/before_created", func(t *testing.T) {
				c, recorder, resp, info := newResponsesChatTestContext(t, "", true)
				resp.Body = io.NopCloser(makeBody(""))
				info.RelayFormat = format
				usage, apiErr := OaiResponsesToChatStreamHandler(c, info, resp)
				require.NotNil(t, apiErr)
				assert.Nil(t, usage)
				assert.False(t, types.IsSkipRetryError(apiErr))
				assert.Empty(t, recorder.Body.String())
			})

			t.Run(string(format)+"/"+kind+"/after_created_no_output", func(t *testing.T) {
				c, recorder, resp, info := newResponsesChatTestContext(t, "", true)
				resp.Body = io.NopCloser(makeBody(created))
				info.RelayFormat = format
				usage, apiErr := OaiResponsesToChatStreamHandler(c, info, resp)
				require.NotNil(t, apiErr)
				assert.Nil(t, usage)
				assert.True(t, types.IsSkipRetryError(apiErr))
				got := recorder.Body.String()
				if format == types.RelayFormatClaude {
					assert.Contains(t, got, "event: message_start\n")
					assert.NotContains(t, got, "event: message_delta\n")
					assert.NotContains(t, got, "event: message_stop\n")
				} else {
					assert.Contains(t, got, `"role":"assistant"`)
					assert.NotContains(t, got, `"finish_reason":"stop"`)
					assert.NotContains(t, got, "data: [DONE]")
				}
			})

			t.Run(string(format)+"/"+kind+"/after_partial_output", func(t *testing.T) {
				c, recorder, resp, info := newResponsesChatTestContext(t, "", true)
				resp.Body = io.NopCloser(makeBody(created + hello))
				info.RelayFormat = format
				info.SetEstimatePromptTokens(2)
				usage, apiErr := OaiResponsesToChatStreamHandler(c, info, resp)
				require.Nil(t, apiErr)
				require.NotNil(t, usage)
				assert.Positive(t, usage.CompletionTokens)
				got := recorder.Body.String()
				assert.Contains(t, got, "hello")
				assert.True(t, info.StreamStatus.ResponseFailed())
				if format == types.RelayFormatClaude {
					assert.Contains(t, got, "event: error\n")
					assert.NotContains(t, got, "event: message_stop\n")
					assert.NotContains(t, got, `"stop_reason":"end_turn"`)
				} else {
					assert.Contains(t, got, `"error":`)
					assert.NotContains(t, got, "data: [DONE]")
				}
			})
		}
	}
}

func TestOaiResponsesToChatStreamHandlerStopsOnErrorAfterOutput(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	const start = "data: " + `{"type":"response.created","response":{"id":"resp_1","model":"gpt-test"}}` + "\n\ndata: " + `{"type":"response.output_text.delta","delta":"hello"}` + "\n\n"
	for _, tc := range []struct {
		name, event string
		format      types.RelayFormat
	}{
		{"standard", `{"type":"error","code":"server_error","message":"upstream overloaded at https://private-upstream.example/v1/responses","sequence_number":3}`, types.RelayFormatOpenAI},
		{"failed with usage", `{"type":"response.failed","response":{"status":"failed","error":{"type":"server_error","code":"server_error","message":"upstream overloaded"},"usage":{"input_tokens":2,"output_tokens":8,"total_tokens":10}}}`, types.RelayFormatOpenAI},
		{"Claude", `{"type":"error","code":"server_error","message":"upstream overloaded"}`, types.RelayFormatClaude},
		{"Gemini", `{"type":"error","code":"server_error","message":"upstream overloaded"}`, types.RelayFormatGemini},
	} {
		t.Run(tc.name, func(t *testing.T) {
			format := tc.format
			c, recorder, resp, info := newResponsesChatTestContext(t, start+"data: "+tc.event+"\n\n", true)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "https://private-upstream.example")
			info.RelayFormat = format
			info.SetEstimatePromptTokens(2)
			usage, apiErr := OaiResponsesToChatStreamHandler(c, info, resp)
			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			assert.Equal(t, 2, usage.PromptTokens)
			assert.Positive(t, usage.CompletionTokens)
			if tc.name == "failed with usage" {
				assert.Equal(t, 8, usage.CompletionTokens)
			}
			got := recorder.Body.String()
			assert.Contains(t, got, "hello")
			assert.NotContains(t, got, "private-upstream.example")
			assert.Equal(t, "text/event-stream", recorder.Header().Get("Content-Type"))
			assert.True(t, strings.HasSuffix(got, "\n\n"), "the final SSE event must end with a blank line")
			errorEvents := 0
			for frame := range strings.SplitSeq(got, "\n\n") {
				if frame == "" {
					continue
				}
				eventName, data := "", ""
				for line := range strings.SplitSeq(frame, "\n") {
					if value, ok := strings.CutPrefix(line, "event: "); ok {
						eventName = value
					} else if value, ok := strings.CutPrefix(line, "data: "); ok {
						data = value
					} else {
						assert.Failf(t, "invalid SSE line", "%q", line)
					}
				}
				require.NotEmpty(t, data, "every event must have an SSE data field")
				var event struct {
					Type  string             `json:"type"`
					Error *types.OpenAIError `json:"error"`
				}
				require.NoError(t, common.UnmarshalJsonStr(data, &event))
				if event.Error != nil {
					if format == types.RelayFormatClaude {
						assert.Equal(t, "error", eventName)
						assert.Equal(t, "error", event.Type)
					} else if format == types.RelayFormatGemini {
						assert.Equal(t, float64(http.StatusInternalServerError), event.Error.Code)
					} else {
						assert.Equal(t, "server_error", event.Error.Code)
					}
					assert.Contains(t, event.Error.Message, "upstream overloaded")
					errorEvents++
				}
			}
			assert.Equal(t, 1, errorEvents)
			assert.Equal(t, "failed", info.StreamStatus.ResponseOutcome())
			for _, marker := range []string{`"finish_reason":"stop"`, `"stop_reason":"end_turn"`, `"finishReason":"STOP"`, `message_stop`, `data: [DONE]`} {
				assert.NotContains(t, got, marker)
			}
		})
	}
}

func TestResponsesFailureBeforeGeminiOutput(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })
	const (
		created = `data: {"type":"response.created","response":{"id":"r","model":"gpt-test"}}` + "\n\n"
		call    = `data: {"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc","call_id":"call","name":"read"}}` + "\n\n"
		args    = `data: {"type":"response.function_call_arguments.delta","output_index":0,"delta":"{}"}` + "\n\n"
		think   = `data: {"type":"response.reasoning_summary_text.delta","output_index":0,"delta":"plan"}` + "\n\n"
	)
	for _, tc := range []struct{ name, pending, failure string }{
		{"pending tool", call + args, `{"type":"response.failed","response":{"status":"failed","usage":{"input_tokens":8,"output_tokens":3,"total_tokens":11}}}`},
		{"hidden reasoning", think, `{"type":"error","code":"server_error","message":"unavailable"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, w, resp, info := newResponsesChatTestContext(t, created+tc.pending+"data: "+tc.failure+"\n\n", true)
			info.RelayFormat = types.RelayFormatGemini
			usage, err := OaiResponsesToChatStreamHandler(c, info, resp)
			require.NotNil(t, err)
			assert.False(t, types.IsSkipRetryError(err))
			assert.Nil(t, usage)
			assert.False(t, c.Writer.Written())
			assert.Empty(t, w.Body.String())
			assert.Equal(t, "failed", info.StreamStatus.ResponseOutcome())
			if tc.pending == call+args {
				require.NotNil(t, info.Generation.Usage)
				assert.Equal(t, 11, info.Generation.Usage.TotalTokens)
			}
		})
	}
}

func TestResponsesCancellationNeverReplaysTools(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })
	const item = `{"type":"function_call","status":"completed","id":"fc","call_id":"c","name":"read","arguments":"{}"}`
	const call = `data: {"type":"response.output_item.done","output_index":0,"item":` + item + "}\n\n"
	for _, tc := range []struct {
		name, body string
		cancelled  bool
	}{
		{"JSON", `{"status":"cancelled","output":[` + item + `]}`, true},
		{"typed error", `{"status":"canceled","error":{"type":"server_error","message":"cancelled"}}`, true},
		{"invalid payload", `{"status":"cancelled","output":true}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, w, resp, info := newResponsesChatTestContext(t, tc.body, false)
			resp.Header.Set("Content-Type", "application/json")
			usage, err := OaiResponsesToChatHandler(c, info, resp)
			require.NotNil(t, err)
			assert.Equal(t, tc.cancelled, types.IsSkipRetryError(err))
			assert.Nil(t, usage)
			assert.Empty(t, w.Body.String())
		})
	}
	for _, tc := range []struct{ name, terminal string }{
		{"cancelled", `{"type":"response.cancelled","response":{"status":"cancelled","output":[]}}`},
		{"canceled", `{"type":"response.canceled"}`},
		{"nested", `{"type":"response.done","response":{"status":"canceled","output":[]}}`},
	} {
		for _, stream := range []bool{false, true} {
			name := "buffered"
			handle := OaiResponsesToChatBufferedStreamHandler
			if stream {
				name = "gemini"
				handle = OaiResponsesToChatStreamHandler
			}
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				c, w, resp, info := newResponsesChatTestContext(t, call+"data: "+tc.terminal+"\n\n", stream)
				if stream {
					info.RelayFormat = types.RelayFormatGemini
				}
				usage, err := handle(c, info, resp)
				require.NotNil(t, err)
				assert.True(t, types.IsSkipRetryError(err))
				assert.Nil(t, usage)
				assert.Empty(t, w.Body.String())
				assert.Equal(t, "cancelled", info.StreamStatus.ResponseOutcome())
			})
		}
	}
}

func TestOaiResponsesToChatStreamHandlerRejectsRetryAfterStart(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	for _, format := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatClaude} {
		for _, started := range []bool{false, true} {
			for _, code := range []string{"server_error", "channel:no_available_key"} {
				name := string(format) + "/heartbeat"
				body := ""
				if started {
					name = string(format) + "/role only"
					body = "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"model\":\"gpt-test\"}}\n\n"
				}
				t.Run(name+"/"+code, func(t *testing.T) {
					body += "data: {\"type\":\"error\",\"code\":\"" + code + "\",\"message\":\"upstream overloaded\"}\n\n"
					c, recorder, resp, info := newResponsesChatTestContext(t, body, true)
					info.RelayFormat = format
					info.SetEstimatePromptTokens(100)
					if !started {
						helper.SetEventStreamHeaders(c)
						require.NoError(t, helper.PingData(c))
					}
					usage, apiErr := OaiResponsesToChatStreamHandler(c, info, resp)
					require.NotNil(t, apiErr, "no generated content must remain a failed request so billing can refund")
					assert.Nil(t, usage, "a role-only event must not produce billable usage")
					assert.NotEmpty(t, recorder.Body.String())
					assert.Equal(t, started, types.IsSkipRetryError(apiErr), "only business output prevents retry")
					if started {
						assert.Equal(t, "stop", service.DecideRelayRetry(c, apiErr, 1).Action)
					}
				})
			}
		}
	}
}

func TestOaiChatToResponsesStreamHandlerConvertsSSEOrderAndUsage(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	body := strings.Join([]string{
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"content":"hello"},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"lookup"}}]},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"q\":\"x\"}"}}]},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[],"usage":{"prompt_tokens":2,"completion_tokens":3,"total_tokens":5}}`,
		`data: [DONE]`,
		``,
	}, "\n")

	c, recorder, resp, info := newResponsesChatTestContext(t, body, true)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	usage, err := OaiChatToResponsesStreamHandler(c, info, resp)
	require.Nil(t, err)
	require.NotNil(t, usage)
	require.Equal(t, 2, usage.PromptTokens)
	require.Equal(t, 3, usage.CompletionTokens)
	require.Equal(t, 5, usage.TotalTokens)

	got := recorder.Body.String()
	require.Equal(t, "text/event-stream", recorder.Header().Get("Content-Type"))
	require.Contains(t, got, `event: response.created`)
	require.Contains(t, got, `event: response.output_text.delta`)
	require.Contains(t, got, `"delta":"hello"`)
	require.Contains(t, got, `event: response.function_call_arguments.delta`)
	require.Contains(t, got, `"delta":"{\"q\":\"x\"}"`)
	require.Contains(t, got, `event: response.completed`)
	require.Contains(t, got, `"input_tokens":2`)
	require.Contains(t, got, `"output_tokens":3`)
	requireOrderedSubstrings(t, got,
		`event: response.created`,
		`event: response.output_item.added`,
		`event: response.output_text.delta`,
		`event: response.output_item.added`,
		`event: response.function_call_arguments.delta`,
		`event: response.output_text.done`,
		`event: response.function_call_arguments.done`,
		`event: response.completed`,
	)
}

func TestOaiChatToResponsesStreamHandlerRestoresCodexCustomToolCall(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	body := strings.Join([]string{
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_exec","type":"function","function":{"name":"exec","arguments":"{\"input\":"}}]},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"ls -la\"}"}}]},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		`data: [DONE]`,
		``,
	}, "\n")

	c, recorder, resp, info := newResponsesChatTestContext(t, body, true)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	tools, marshalErr := common.Marshal([]map[string]any{
		{"type": "custom", "name": "exec", "description": "Run a shell command", "format": map[string]any{"type": "text"}},
	})
	require.NoError(t, marshalErr)
	converted, convertErr := service.ConvertRequestByID(c, info, relayconvert.ConverterOpenAIResponsesToOpenAIChat, &dto.OpenAIResponsesRequest{
		Model: "gpt-test",
		Input: []byte(`"list files"`),
		Tools: tools,
	})
	require.NoError(t, convertErr)
	chatRequest, ok := converted.Value.(*dto.GeneralOpenAIRequest)
	require.True(t, ok)
	require.Len(t, chatRequest.Tools, 1)
	assert.Equal(t, "function", chatRequest.Tools[0].Type)
	assert.Equal(t, "exec", chatRequest.Tools[0].Function.Name)

	_, err := OaiChatToResponsesStreamHandler(c, info, resp)
	require.Nil(t, err)

	got := recorder.Body.String()
	assert.NotContains(t, got, `event: response.function_call_arguments`)
	assert.Contains(t, got, `"delta":"ls -la"`)
	assert.Contains(t, got, `"input":"ls -la"`)
	requireOrderedSubstrings(t, got,
		`event: response.output_item.added`,
		`"type":"custom_tool_call"`,
		`event: response.custom_tool_call_input.delta`,
		`event: response.custom_tool_call_input.done`,
		`event: response.output_item.done`,
		`event: response.completed`,
		`"type":"custom_tool_call"`,
	)
}

func requireOrderedSubstrings(t *testing.T, s string, parts ...string) {
	t.Helper()

	offset := 0
	for _, part := range parts {
		idx := strings.Index(s[offset:], part)
		require.NotEqualf(t, -1, idx, "missing %q after byte offset %d", part, offset)
		offset += idx + len(part)
	}
}
