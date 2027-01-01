package claude

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/tokenkit"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func commonPointer[T any](value T) *T {
	return &value
}

func TestClaudeToChatThinkingBlocks(t *testing.T) {
	var in dto.ClaudeResponse
	require.NoError(t, common.UnmarshalJsonStr(`{"type":"message","id":"msg_1","stop_reason":"tool_use","content":[
		{"type":"thinking","thinking":"first "},{"type":"text","text":"answer"},
		{"type":"redacted_thinking","data":"hidden"},{"type":"thinking","thinking":"second"},
		{"type":"tool_use","id":"t","name":"read","input":{}}]}`, &in))
	out := ResponseClaude2OpenAI(&in)
	require.Len(t, out.Choices, 1)
	msg := out.Choices[0].Message
	assert.Equal(t, "first second", msg.GetReasoningContent())
	assert.Equal(t, "answer", msg.StringContent())
	assert.Len(t, msg.ParseToolCalls(), 1)
}

func TestClaudeToChatStreamFinishesOnlyOnConfirmedStop(t *testing.T) {
	const (
		start      = `{"type":"message_start","message":{"id":"msg_1","model":"claude","usage":{"input_tokens":11}}}`
		text       = `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"answer"}}`
		think      = `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"first "}}`
		delta      = `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"second"}}`
		sig        = `{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig"}}`
		call       = `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"t","name":"read","input":{}}}`
		closeBlock = `{"type":"content_block_stop","index":0}`
		partial    = `{"type":"message_delta","delta":{},"usage":{"output_tokens":9}}`
		limit      = `{"type":"message_delta","delta":{"stop_reason":"max_tokens"}}`
		stop       = `{"type":"message_stop"}`
	)
	for _, tc := range []struct {
		name              string
		events            []string
		finish, reasoning string
	}{
		{"text", []string{text, closeBlock, stop, stop}, "stop", ""},
		{"tool", []string{call, closeBlock, stop}, "tool_calls", ""},
		{"explicit stop wins", []string{call, closeBlock, limit, stop}, "length", ""},
		{"metadata only deltas", []string{think, delta, sig, closeBlock, partial, stop}, "stop", "first second"},
		{"bare EOF", []string{text, closeBlock}, "", ""},
		{"unclosed tool", []string{call, stop}, "", ""},
		{"empty", []string{stop}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAI, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude"}, StreamStatus: relaycommon.NewStreamStatus()}
			state := NewStream(c, info)
			require.Nil(t, state.HandleData(c, info, start))
			for _, ev := range tc.events {
				require.Nil(t, state.HandleData(c, info, ev))
			}
			usage, apiErr := state.Finish(c, info, nil)
			require.Nil(t, apiErr)
			var finishes []string
			var reasoning strings.Builder
			for line := range strings.SplitSeq(w.Body.String(), "\n") {
				data, ok := strings.CutPrefix(line, "data: ")
				if !ok || data == "[DONE]" {
					continue
				}
				var chunk dto.ChatCompletionsStreamResponse
				require.NoError(t, common.UnmarshalJsonStr(data, &chunk))
				assert.Equal(t, "msg_1", chunk.Id)
				for _, choice := range chunk.Choices {
					d := choice.Delta
					reasoning.WriteString(d.GetReasoningContent())
					if choice.FinishReason != nil {
						finishes = append(finishes, *choice.FinishReason)
					} else {
						assert.True(t, d.Role != "" || d.Content != nil || d.GetReasoningContent() != "" || len(d.ToolCalls) > 0, "empty delta: %s", data)
					}
				}
			}
			assert.Equal(t, tc.reasoning, reasoning.String())
			if tc.finish == "" {
				assert.Empty(t, finishes)
			} else {
				assert.Equal(t, []string{tc.finish}, finishes)
			}
			if tc.reasoning != "" {
				require.NotNil(t, usage)
				assert.Equal(t, 9, usage.CompletionTokens)
			}
		})
	}
}

func TestClaudeToolCompletionByFormat(t *testing.T) {
	const (
		start      = `{"type":"message_start","message":{"id":"msg","model":"claude"}}`
		call       = `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"t","name":"read","input":{}}}`
		part       = `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"id\":"}}`
		rest       = `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"7}"}}`
		closeBlock = `{"type":"content_block_stop","index":0}`
		stop       = `{"type":"message_stop"}`
	)
	for _, tc := range []struct {
		name     string
		frames   []string
		complete bool
	}{
		{"complete", []string{call, part, rest, closeBlock, stop}, true},
		{"no parameters", []string{call, closeBlock, stop}, true},
		{"missing ID", []string{strings.Replace(call, `"id":"t",`, "", 1), closeBlock, stop}, false},
		{"missing name", []string{strings.Replace(call, `"name":"read",`, "", 1), closeBlock, stop}, false},
		{"truncated JSON", []string{call, part, closeBlock, stop}, false},
		{"explicit limit", []string{call, part, closeBlock, `{"type":"message_delta","delta":{"stop_reason":"max_tokens"}}`, stop}, false},
		{"replayed start", []string{call, part, call, rest, closeBlock, stop}, true},
		{"conflicting start", []string{call, strings.Replace(call, `"id":"t"`, `"id":"other"`, 1), closeBlock, stop}, false},
		{"unclosed block", []string{call, part, rest, stop}, false},
		{"bare EOF", []string{call, part, rest, closeBlock}, false},
	} {
		for _, format := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatGemini} {
			t.Run(tc.name+"/"+string(format), func(t *testing.T) {
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
				info := &relaycommon.RelayInfo{RelayFormat: format, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude"}, StreamStatus: relaycommon.NewStreamStatus()}
				stream := NewStream(c, info)
				require.Nil(t, stream.HandleData(c, info, start))
				for _, data := range tc.frames {
					require.Nil(t, stream.HandleData(c, info, data))
				}
				_, err := stream.Finish(c, info, nil)
				require.Nil(t, err)
				body := w.Body.String()
				if format == types.RelayFormatGemini {
					assert.Equal(t, tc.complete, strings.Contains(body, `"functionCall":`), body)
					assert.Equal(t, tc.complete, strings.Contains(body, `"finishReason":"STOP"`), body)
					if tc.name == "complete" || tc.name == "replayed start" {
						assert.Contains(t, body, `"id":7`)
						assert.Equal(t, 1, strings.Count(body, `"functionCall":`))
					}
					if tc.name == "explicit limit" {
						assert.Contains(t, body, `"finishReason":"MAX_TOKENS"`)
					}
				} else {
					assert.Equal(t, tc.complete, strings.Contains(body, `"finish_reason":"tool_calls"`), body)
					assert.NotContains(t, body, `"finish_reason":"stop"`)
					if tc.name == "explicit limit" {
						assert.Contains(t, body, `"finish_reason":"length"`)
					}
				}
			})
		}
	}
}

func TestClaudeChatRejectsLateBlocksBeforeAccounting(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAI, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude"}, StreamStatus: relaycommon.NewStreamStatus()}
	state := NewStream(c, info)
	require.Nil(t, state.HandleData(c, info, `{"type":"message_delta","delta":{"stop_reason":"end_turn"}}`))
	err := state.HandleData(c, info, `{"type":"content_block_start","content_block":{"type":"tool_use","id":"late","name":"read","input":{}}}`)
	require.NotNil(t, err)
	assert.Zero(t, state.ToolUseCount)
	assert.False(t, info.Generation.HasOutput)
}

func TestClaudeGeminiHTTPReadFailure(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })
	const frames = `data: {"type":"message_start","message":{"id":"msg","model":"claude"}}

data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"t","name":"read","input":{}}}

data: {"type":"content_block_stop","index":0}

data: {"type":"message_stop"}

`
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatGemini, IsStream: true, DisablePing: true, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude"}}
	resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(io.MultiReader(strings.NewReader(frames), iotest.ErrReader(io.ErrUnexpectedEOF)))}
	_, err := ClaudeStreamHandler(c, resp, info)
	require.Equal(t, relaycommon.StreamEndReasonScannerErr, info.StreamStatus.EndReason)
	assert.NotNil(t, err)
	assert.Empty(t, w.Body.String())
}

func TestClaudeToGeminiStreamViaChat(t *testing.T) {
	for _, tc := range []struct {
		name      string
		explicit  bool
		final     int
		readError bool
	}{
		{"tool completed by message_stop", false, 9, false},
		{"reader failed after message_stop", false, 9, true},
		{"unchanged usage after explicit stop", true, 9, false},
		{"updated usage after explicit stop", true, 12, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/test:streamGenerateContent", nil)
			info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatGemini, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude"}, StreamStatus: relaycommon.NewStreamStatus()}
			state := NewStream(c, info)
			for _, event := range []string{
				`{"type":"message_start","message":{"id":"msg_1","model":"claude","usage":{"input_tokens":11}}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"t","name":"read","input":{}}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"id\":7}"}}`,
				`{"type":"content_block_stop","index":0}`,
			} {
				require.Nil(t, state.HandleData(c, info, event))
			}
			if tc.explicit {
				require.Nil(t, state.HandleData(c, info, `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"input_tokens":11,"output_tokens":9}}`))
			}
			require.Nil(t, state.HandleData(c, info, fmt.Sprintf(`{"type":"message_delta","delta":{},"usage":{"output_tokens":%d}}`, tc.final)))
			require.Nil(t, state.HandleData(c, info, `{"type":"message_stop"}`))
			if !tc.explicit {
				assert.NotContains(t, w.Body.String(), `"functionCall"`)
			}
			if tc.readError {
				_, err := state.Finish(c, info, types.NewError(io.ErrUnexpectedEOF, types.ErrorCodeBadResponse))
				require.NotNil(t, err)
				assert.NotContains(t, w.Body.String(), `"functionCall"`)
				assert.NotContains(t, w.Body.String(), `"finishReason":"STOP"`)
				return
			}
			_, err := state.Finish(c, info, nil)
			require.Nil(t, err)
			got := w.Body.String()
			assert.Equal(t, 1, strings.Count(got, `"functionCall":`), got)
			assert.Contains(t, got, `"name":"read"`)
			assert.Contains(t, got, `"id":7`)
			assert.Equal(t, 1, strings.Count(got, `"finishReason":"STOP"`), got)
			assert.Equal(t, 1, strings.Count(got, fmt.Sprintf(`"candidatesTokenCount":%d`, tc.final)), got)
			assert.Contains(t, got, `"promptTokenCount":11`)
		})
	}
	t.Run("stateless conversion suppresses signature", func(t *testing.T) {
		event := &dto.ClaudeResponse{Type: "content_block_delta", Delta: &dto.ClaudeMediaMessage{Type: "signature_delta"}}
		result, err := relayconvert.ConvertStreamResponse(t.Context(), nil, types.RelayFormatGemini, event)
		require.NoError(t, err)
		require.NotNil(t, result)
		assert.Nil(t, result.Value)
	})
}

func TestClaudeStreamFinalUsageEstimatesOnlyUncountedUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, startUsage, deltaUsage, stopReason string // no deltaUsage: the stream broke before message_delta
		streamText                               bool
		wantInput, wantOutput                    int
		wantLocalCount                           bool
	}{
		{name: "cache-only refusal keeps zeros", startUsage: `{"input_tokens":0,"output_tokens":0,"cache_creation_input_tokens":20000,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":20000}}`, deltaUsage: `{"output_tokens":0}`, stopReason: "refusal"},
		{name: "broken stream keeps cache-only input", startUsage: `{"input_tokens":0,"output_tokens":1,"cache_read_input_tokens":50000}`, streamText: true, wantOutput: 2, wantLocalCount: true},
		{name: "zeros after streamed text are estimated", startUsage: `{"input_tokens":0,"output_tokens":0}`, deltaUsage: `{"output_tokens":0}`, stopReason: "end_turn", streamText: true, wantInput: 1200, wantOutput: 2, wantLocalCount: true},
		{name: "zero delta input keeps start input", startUsage: `{"input_tokens":1000,"output_tokens":1}`, deltaUsage: `{"input_tokens":0,"output_tokens":50}`, stopReason: "end_turn", streamText: true, wantInput: 1000, wantOutput: 50},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatClaude, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude-opus-4-8"}}
			info.SetEstimatePromptTokens(1200)
			state := NewStream(c, info)
			start := fmt.Sprintf(`{"type":"message_start","message":{"id":"msg_1","model":"claude-opus-4-8","usage":%s}}`, tc.startUsage)
			require.Nil(t, state.HandleData(c, info, start))
			if tc.streamText {
				require.Nil(t, state.HandleData(c, info, `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello"}}`))
			}
			if tc.deltaUsage != "" {
				delta := fmt.Sprintf(`{"type":"message_delta","delta":{"stop_reason":%q},"usage":%s}`, tc.stopReason, tc.deltaUsage)
				require.Nil(t, state.HandleData(c, info, delta))
				require.Nil(t, state.HandleData(c, info, `{"type":"message_stop"}`))
			}
			_, apiErr := state.Finish(c, info, nil)
			require.Nil(t, apiErr)
			assert.Equal(t, tc.wantInput, state.Usage.PromptTokens)
			assert.Equal(t, tc.wantOutput, state.Usage.CompletionTokens)
			assert.Equal(t, tc.wantLocalCount, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
			canonical, ok := state.Usage.BillingUsage.CanonicalUsage()
			require.True(t, ok)
			assert.Equal(t, tc.wantInput, canonical.PromptTokens, "settlement must bill the same input")
			assert.Equal(t, tc.wantOutput, canonical.CompletionTokens)
		})
	}
}

func TestClaudeStreamErrorRetriesOnlyBeforeTheClientGotEvents(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = previousTimeout })
	start := `{"type":"message_start","message":{"id":"msg_1","model":"claude-opus-4-8","usage":{"input_tokens":1000,"output_tokens":1}}}`
	thinking := `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hello"}}`
	textStart := `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"hello"}}`
	hosted := `{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"srv_1","name":"web_search","input":{}}}`
	input := `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{}"}}`
	ping := `{"type":"ping"}`
	overloaded := `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`
	for _, tc := range []struct {
		name       string
		format     types.RelayFormat
		events     []string
		wantErr    bool
		wantRetry  bool
		wantInput  int
		wantOutput int
		wantBody   []string
	}{
		{name: "error before any event may retry", format: types.RelayFormatClaude, events: []string{overloaded}, wantErr: true, wantRetry: true},
		{name: "filtered ping permits chat retry", format: types.RelayFormatOpenAI, events: []string{ping, overloaded}, wantErr: true, wantRetry: true},
		{name: "filtered ping permits responses retry", format: types.RelayFormatOpenAIResponses, events: []string{ping, overloaded}, wantErr: true, wantRetry: true},
		{name: "role and thinking filtered by Gemini allow retry", format: types.RelayFormatGemini, events: []string{start, thinking, overloaded}, wantErr: true, wantRetry: true},
		{name: "error after message_start ends the stream unbilled", format: types.RelayFormatClaude, events: []string{start, overloaded}, wantErr: true},
		{name: "filtered hosted tool arguments are not chat output", format: types.RelayFormatOpenAI, events: []string{start, hosted, input, overloaded}, wantErr: true},
		{name: "buffered hosted tool arguments are not responses output", format: types.RelayFormatOpenAIResponses, events: []string{start, hosted, input, overloaded}, wantErr: true, wantBody: []string{"event: response.failed\n"}},
		{name: "text in initial block is billed", format: types.RelayFormatClaude, events: []string{start, textStart, overloaded}, wantInput: 1000, wantOutput: 2, wantBody: []string{"event: error\n", "hello"}},
		{name: "initial block text reaches chat", format: types.RelayFormatOpenAI, events: []string{start, textStart, overloaded}, wantInput: 1000, wantOutput: 2, wantBody: []string{`"error":`, "hello"}},
		{name: "initial block text reaches Gemini", format: types.RelayFormatGemini, events: []string{start, textStart, overloaded}, wantInput: 1000, wantOutput: 2, wantBody: []string{`"error":`, "hello"}},
		{name: "error after output reaches the client and bills it", format: types.RelayFormatClaude, events: []string{start, thinking, overloaded}, wantInput: 1000, wantOutput: 2, wantBody: []string{"event: error\n", `"type":"overloaded_error"`}},
		{name: "converted chat stream gets the error and bills the output", format: types.RelayFormatOpenAI, events: []string{start, thinking, overloaded}, wantInput: 1000, wantOutput: 2, wantBody: []string{`"error":`, `"overloaded_error"`, "data: [DONE]"}},
		{name: "converted responses stream bills the output before response.failed", format: types.RelayFormatOpenAIResponses, events: []string{start, thinking, overloaded}, wantInput: 1000, wantOutput: 2, wantBody: []string{"event: response.failed\n"}},
		{name: "converted responses stream failing before output is free", format: types.RelayFormatOpenAIResponses, events: []string{start, overloaded}, wantErr: true, wantBody: []string{"event: response.failed\n"}},
		{name: "malformed frame after responses output", format: types.RelayFormatOpenAIResponses, events: []string{start, textStart, "{invalid"}, wantInput: 1000, wantOutput: 2, wantBody: []string{"event: response.failed\n", "hello"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			info := &relaycommon.RelayInfo{RelayFormat: tc.format, IsStream: true, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude-opus-4-8"}}
			info.SetEstimatePromptTokens(1200)
			var body strings.Builder
			for _, event := range tc.events {
				body.WriteString("data: " + event + "\n\n")
			}
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body.String()))}

			handler := ClaudeStreamHandler
			if tc.format == types.RelayFormatOpenAIResponses {
				handler = ClaudeResponsesStreamHandler
			}
			usage, apiErr := handler(c, resp, info)

			assert.True(t, info.StreamStatus.ResponseFailed())
			assert.NotEqual(t, relaycommon.StreamEndReasonPanic, info.StreamStatus.EndReason)
			// EOF can win the race with a recovered scanner panic. A typed nil
			// used to leave a blank error even when the end reason was EOF.
			require.Len(t, info.StreamStatus.Errors, 1)
			assert.NotEmpty(t, info.StreamStatus.Errors[0].Message)
			if len(tc.wantBody) > 0 {
				for _, want := range tc.wantBody {
					assert.Contains(t, recorder.Body.String(), want)
				}
				assert.Equal(t, 1, strings.Count(recorder.Body.String(), tc.wantBody[0]), "the failure is sent once")
			}
			if tc.wantErr {
				require.NotNil(t, apiErr)
				assert.Nil(t, usage, "a failure without output is refunded")
				assert.Equal(t, tc.wantRetry, !types.IsSkipRetryError(apiErr))
				if tc.wantRetry {
					assert.Empty(t, recorder.Body.String())
				} else if len(tc.wantBody) == 0 {
					assert.NotContains(t, recorder.Body.String(), "Overloaded", "the relay sends the error once")
				}
				return
			}
			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			assert.Equal(t, tc.wantInput, usage.PromptTokens)
			assert.Equal(t, tc.wantOutput, usage.CompletionTokens)
			canonical, ok := usage.BillingUsage.CanonicalUsage()
			require.True(t, ok)
			assert.Equal(t, tc.wantOutput, canonical.CompletionTokens, "settlement must bill the delivered output")
		})
	}
}

type failingResponsesWriter struct {
	*httptest.ResponseRecorder
	failEvent string
}

func (w *failingResponsesWriter) Write(p []byte) (int, error) {
	if strings.Contains(string(p), "event: "+w.failEvent) {
		return 0, io.ErrClosedPipe
	}
	return w.ResponseRecorder.Write(p)
}

func TestClaudeResponsesWriteFailureKeepsOnlyDeliveredOutput(t *testing.T) {
	previous := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = previous })
	const body = `data: {"type":"message_start","message":{"model":"claude-test","usage":{"input_tokens":12}}}

data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":"hello"}}

data: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}

`
	for _, event := range []string{"response.output_text.delta", "response.failed"} {
		t.Run(event, func(t *testing.T) {
			writer := &failingResponsesWriter{ResponseRecorder: httptest.NewRecorder(), failEvent: event}
			c, _ := gin.CreateTestContext(writer)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAIResponses, IsStream: true, DisablePing: true, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude-test"}}
			usage, apiErr := ClaudeResponsesStreamHandler(c, &http.Response{Body: io.NopCloser(strings.NewReader(body))}, info)
			assert.True(t, info.StreamStatus.ResponseFailed())
			if event == "response.output_text.delta" {
				assert.NotContains(t, writer.Body.String(), "hello")
				assert.Nil(t, usage)
				require.NotNil(t, apiErr)
				assert.True(t, types.IsSkipRetryError(apiErr))
				return
			}
			assert.Contains(t, writer.Body.String(), "hello")
			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			assert.Equal(t, 12, usage.PromptTokens)
			assert.Positive(t, usage.CompletionTokens)
		})
	}
}

func TestResponseOpenAI2ClaudeToolUseInputIsObject(t *testing.T) {
	tests := []struct {
		name string
		args string
		want map[string]any
	}{
		{name: "object", args: `{"q":"x"}`, want: map[string]any{"q": "x"}},
		{name: "empty", args: "", want: map[string]any{}},
		{name: "invalid", args: "{", want: map[string]any{}},
		{name: "null", args: "null", want: map[string]any{}},
		{name: "array", args: `["x"]`, want: map[string]any{}},
		{name: "string", args: `"x"`, want: map[string]any{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg := dto.Message{Role: "assistant"}
			msg.SetToolCalls([]dto.ToolCallRequest{
				{
					ID:   "call_1",
					Type: "function",
					Function: dto.FunctionRequest{
						Name:      "lookup",
						Arguments: tt.args,
					},
				},
			})
			resp := relayconvert.ResponseOpenAI2Claude(&dto.OpenAITextResponse{
				Id:    "chatcmpl_1",
				Model: "gpt-test",
				Choices: []dto.OpenAITextResponseChoice{
					{Message: msg, FinishReason: "tool_calls"},
				},
			}, nil)

			require.Len(t, resp.Content, 1)
			assert.Equal(t, "tool_use", resp.Content[0].Type)
			encoded, err := common.Marshal(resp.Content[0].Input)
			require.NoError(t, err)
			want, err := common.Marshal(tt.want)
			require.NoError(t, err)
			assert.Equal(t, string(want), string(encoded))
		})
	}
}

func TestFormatClaudeResponseInfo_MessageStart(t *testing.T) {
	claudeInfo := &ClaudeResponseInfo{
		Usage: &dto.Usage{},
	}
	claudeResponse := &dto.ClaudeResponse{
		Type: "message_start",
		Message: &dto.ClaudeMediaMessage{
			Id:    "msg_123",
			Model: "claude-3-5-sonnet",
			Usage: &dto.ClaudeUsage{
				InputTokens:              100,
				OutputTokens:             1,
				CacheCreationInputTokens: 50,
				CacheReadInputTokens:     30,
			},
		},
	}

	ok := FormatClaudeResponseInfo(claudeResponse, nil, claudeInfo)
	if !ok {
		t.Fatal("expected true")
	}
	if claudeInfo.Usage.PromptTokens != 100 {
		t.Errorf("PromptTokens = %d, want 100", claudeInfo.Usage.PromptTokens)
	}
	if claudeInfo.Usage.PromptTokensDetails.CachedTokens != 30 {
		t.Errorf("CachedTokens = %d, want 30", claudeInfo.Usage.PromptTokensDetails.CachedTokens)
	}
	if claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens != 50 {
		t.Errorf("CachedCreationTokens = %d, want 50", claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens)
	}
	if claudeInfo.ResponseId != "msg_123" {
		t.Errorf("ResponseId = %s, want msg_123", claudeInfo.ResponseId)
	}
	if claudeInfo.Model != "claude-3-5-sonnet" {
		t.Errorf("Model = %s, want claude-3-5-sonnet", claudeInfo.Model)
	}
}

func TestFormatClaudeResponseInfo_MessageDelta_FullUsage(t *testing.T) {
	// message_start 先积累 usage
	claudeInfo := &ClaudeResponseInfo{
		Usage: &dto.Usage{
			PromptTokens: 100,
			PromptTokensDetails: dto.InputTokenDetails{
				CachedTokens:         30,
				CachedCreationTokens: 50,
			},
			CompletionTokens: 1,
		},
	}

	// message_delta 带完整 usage（原生 Anthropic 场景）
	claudeResponse := &dto.ClaudeResponse{
		Type: "message_delta",
		Usage: &dto.ClaudeUsage{
			InputTokens:              100,
			OutputTokens:             200,
			CacheCreationInputTokens: 50,
			CacheReadInputTokens:     30,
		},
	}

	ok := FormatClaudeResponseInfo(claudeResponse, nil, claudeInfo)
	if !ok {
		t.Fatal("expected true")
	}
	if claudeInfo.Usage.PromptTokens != 100 {
		t.Errorf("PromptTokens = %d, want 100", claudeInfo.Usage.PromptTokens)
	}
	if claudeInfo.Usage.CompletionTokens != 200 {
		t.Errorf("CompletionTokens = %d, want 200", claudeInfo.Usage.CompletionTokens)
	}
	if claudeInfo.Usage.TotalTokens != 300 {
		t.Errorf("TotalTokens = %d, want 300", claudeInfo.Usage.TotalTokens)
	}
	if !claudeInfo.Done {
		t.Error("expected Done = true")
	}
}

func TestFormatClaudeResponseInfo_MessageDelta_OnlyOutputTokens(t *testing.T) {
	// 模拟 Bedrock: message_start 已积累 usage
	claudeInfo := &ClaudeResponseInfo{
		Usage: &dto.Usage{
			PromptTokens: 100,
			PromptTokensDetails: dto.InputTokenDetails{
				CachedTokens:         30,
				CachedCreationTokens: 50,
			},
			CompletionTokens:            1,
			ClaudeCacheCreation5mTokens: 10,
			ClaudeCacheCreation1hTokens: 20,
		},
	}

	// Bedrock 的 message_delta 只有 output_tokens，缺少 input_tokens 和 cache 字段
	claudeResponse := &dto.ClaudeResponse{
		Type: "message_delta",
		Usage: &dto.ClaudeUsage{
			OutputTokens: 200,
			// InputTokens, CacheCreationInputTokens, CacheReadInputTokens 都是 0
		},
	}

	ok := FormatClaudeResponseInfo(claudeResponse, nil, claudeInfo)
	if !ok {
		t.Fatal("expected true")
	}
	// PromptTokens 应保持 message_start 的值（因为 message_delta 的 InputTokens=0，不更新）
	if claudeInfo.Usage.PromptTokens != 100 {
		t.Errorf("PromptTokens = %d, want 100", claudeInfo.Usage.PromptTokens)
	}
	if claudeInfo.Usage.CompletionTokens != 200 {
		t.Errorf("CompletionTokens = %d, want 200", claudeInfo.Usage.CompletionTokens)
	}
	if claudeInfo.Usage.TotalTokens != 300 {
		t.Errorf("TotalTokens = %d, want 300", claudeInfo.Usage.TotalTokens)
	}
	// cache 字段应保持 message_start 的值
	if claudeInfo.Usage.PromptTokensDetails.CachedTokens != 30 {
		t.Errorf("CachedTokens = %d, want 30", claudeInfo.Usage.PromptTokensDetails.CachedTokens)
	}
	if claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens != 50 {
		t.Errorf("CachedCreationTokens = %d, want 50", claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens)
	}
	if claudeInfo.Usage.ClaudeCacheCreation5mTokens != 10 {
		t.Errorf("ClaudeCacheCreation5mTokens = %d, want 10", claudeInfo.Usage.ClaudeCacheCreation5mTokens)
	}
	if claudeInfo.Usage.ClaudeCacheCreation1hTokens != 20 {
		t.Errorf("ClaudeCacheCreation1hTokens = %d, want 20", claudeInfo.Usage.ClaudeCacheCreation1hTokens)
	}
	if !claudeInfo.Done {
		t.Error("expected Done = true")
	}
}

func TestFormatClaudeResponseInfo_NilClaudeInfo(t *testing.T) {
	claudeResponse := &dto.ClaudeResponse{Type: "message_start"}
	ok := FormatClaudeResponseInfo(claudeResponse, nil, nil)
	if ok {
		t.Error("expected false for nil claudeInfo")
	}
}

func TestFormatClaudeResponseInfo_ContentBlockDelta(t *testing.T) {
	text := "hello"
	claudeInfo := &ClaudeResponseInfo{
		Usage:        &dto.Usage{},
		ResponseText: strings.Builder{},
	}
	claudeResponse := &dto.ClaudeResponse{
		Type: "content_block_delta",
		Delta: &dto.ClaudeMediaMessage{
			Text: &text,
		},
	}

	ok := FormatClaudeResponseInfo(claudeResponse, nil, claudeInfo)
	if !ok {
		t.Fatal("expected true")
	}
	if claudeInfo.ResponseText.String() != "hello" {
		t.Errorf("ResponseText = %q, want %q", claudeInfo.ResponseText.String(), "hello")
	}
}

// A stream cut off during an agent tool call must still estimate the call's
// output tokens when the final usage never arrives.
func TestClaudeStreamFallbackCountsInterruptedToolUse(t *testing.T) {
	claudeInfo := &ClaudeResponseInfo{Usage: &dto.Usage{}}
	events := []*dto.ClaudeResponse{
		{Type: "content_block_start", ContentBlock: &dto.ClaudeMediaMessage{Type: "tool_use", Id: "toolu_1", Name: "read_file"}},
		{Type: "content_block_delta", Delta: &dto.ClaudeMediaMessage{Type: "input_json_delta", PartialJson: commonPointer(`{"path":`)}},
		{Type: "content_block_delta", Delta: &dto.ClaudeMediaMessage{Type: "input_json_delta", PartialJson: commonPointer(`"main.go"}`)}},
	}
	for _, event := range events {
		require.True(t, FormatClaudeResponseInfo(event, nil, claudeInfo))
	}
	require.Equal(t, `read_file{"path":"main.go"}`, claudeInfo.ResponseText.String())

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatClaude,
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude-sonnet-5"},
	}
	info.SetEstimatePromptTokens(100)
	completeClaudeStreamUsage(c, info, claudeInfo)

	// Text estimate plus the per-tool_use framing the upstream bills.
	assert.Equal(t, tokenkit.Estimate("claude-sonnet-5", `read_file{"path":"main.go"}`)+40, claudeInfo.Usage.CompletionTokens)
	assert.Equal(t, 100, claudeInfo.Usage.PromptTokens)
}

func TestBuildOpenAIStyleUsageFromClaudeUsage(t *testing.T) {
	usage := &dto.Usage{
		PromptTokens:     100,
		CompletionTokens: 20,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens:         30,
			CachedCreationTokens: 50,
		},
		ClaudeCacheCreation5mTokens: 10,
		ClaudeCacheCreation1hTokens: 20,
		UsageSemantic:               "anthropic",
	}

	openAIUsage := buildOpenAIStyleUsageFromClaudeUsage(usage)

	if openAIUsage.PromptTokens != 180 {
		t.Fatalf("PromptTokens = %d, want 180", openAIUsage.PromptTokens)
	}
	if openAIUsage.InputTokens != 180 {
		t.Fatalf("InputTokens = %d, want 180", openAIUsage.InputTokens)
	}
	if openAIUsage.TotalTokens != 200 {
		t.Fatalf("TotalTokens = %d, want 200", openAIUsage.TotalTokens)
	}
	if openAIUsage.UsageSemantic != "openai" {
		t.Fatalf("UsageSemantic = %s, want openai", openAIUsage.UsageSemantic)
	}
	if openAIUsage.UsageSource != "anthropic" {
		t.Fatalf("UsageSource = %s, want anthropic", openAIUsage.UsageSource)
	}
}

func TestBuildOpenAIStyleUsageFromClaudeUsagePreservesCacheCreationRemainder(t *testing.T) {
	tests := []struct {
		name                    string
		cachedCreationTokens    int
		cacheCreationTokens5m   int
		cacheCreationTokens1h   int
		expectedTotalInputToken int
	}{
		{
			name:                    "prefers aggregate when it includes remainder",
			cachedCreationTokens:    50,
			cacheCreationTokens5m:   10,
			cacheCreationTokens1h:   20,
			expectedTotalInputToken: 180,
		},
		{
			name:                    "falls back to split tokens when aggregate missing",
			cachedCreationTokens:    0,
			cacheCreationTokens5m:   10,
			cacheCreationTokens1h:   20,
			expectedTotalInputToken: 160,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			usage := &dto.Usage{
				PromptTokens:     100,
				CompletionTokens: 20,
				PromptTokensDetails: dto.InputTokenDetails{
					CachedTokens:         30,
					CachedCreationTokens: tt.cachedCreationTokens,
				},
				ClaudeCacheCreation5mTokens: tt.cacheCreationTokens5m,
				ClaudeCacheCreation1hTokens: tt.cacheCreationTokens1h,
				UsageSemantic:               "anthropic",
			}

			openAIUsage := buildOpenAIStyleUsageFromClaudeUsage(usage)

			if openAIUsage.PromptTokens != tt.expectedTotalInputToken {
				t.Fatalf("PromptTokens = %d, want %d", openAIUsage.PromptTokens, tt.expectedTotalInputToken)
			}
			if openAIUsage.InputTokens != tt.expectedTotalInputToken {
				t.Fatalf("InputTokens = %d, want %d", openAIUsage.InputTokens, tt.expectedTotalInputToken)
			}
		})
	}
}

func TestBuildOpenAIStyleUsageFromClaudeUsageDefaultsAggregateCacheCreationTo5m(t *testing.T) {
	usage := &dto.Usage{
		PromptTokens:     100,
		CompletionTokens: 20,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens:         30,
			CachedCreationTokens: 50,
		},
		UsageSemantic: "anthropic",
	}

	openAIUsage := buildOpenAIStyleUsageFromClaudeUsage(usage)

	require.Equal(t, 50, openAIUsage.ClaudeCacheCreation5mTokens)
	require.Equal(t, 0, openAIUsage.ClaudeCacheCreation1hTokens)
}

func applyOpenAIChatReasoningThroughHandlerOrder(t *testing.T, original dto.GeneralOpenAIRequest) (*dto.GeneralOpenAIRequest, *relaycommon.RelayInfo) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	info := &relaycommon.RelayInfo{
		OriginModelName: original.Model,
		Request:         &original,
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: original.Model,
		},
	}
	outbound, err := common.DeepCopy(&original)
	require.NoError(t, err)
	require.NoError(t, helper.ModelMappedHelper(c, info, outbound))
	err = helper.ApplyReasoningModelSuffix(nil, info, outbound)
	require.NoError(t, err)
	return outbound, info
}

func TestOpenAIChatRequestToClaudeMessages_ClaudeOpus48HighUsesAdaptiveThinking(t *testing.T) {
	original := dto.GeneralOpenAIRequest{
		Model:       "claude-opus-4-8-high",
		Temperature: commonPointer(0.7),
		TopP:        commonPointer(0.9),
		TopK:        commonPointer(40),
		Messages: []dto.Message{
			{
				Role:    "user",
				Content: "hello",
			},
		},
	}

	outbound, info := applyOpenAIChatReasoningThroughHandlerOrder(t, original)
	claudeRequest, err := relayconvert.OpenAIChatRequestToClaudeMessages(nil, info, *outbound)
	require.NoError(t, err)
	require.Equal(t, "claude-opus-4-8", claudeRequest.Model)
	require.NotNil(t, claudeRequest.Thinking)
	require.Equal(t, "adaptive", claudeRequest.Thinking.Type)
	require.Equal(t, "summarized", claudeRequest.Thinking.Display)
	require.JSONEq(t, `{"effort":"high"}`, string(claudeRequest.OutputConfig))
	require.Nil(t, claudeRequest.Temperature)
	require.Nil(t, claudeRequest.TopP)
	require.Nil(t, claudeRequest.TopK)
}

func TestOpenAIChatRequestToClaudeMessages_ClaudeOpus48ThinkingUsesAdaptiveHighEffort(t *testing.T) {
	original := dto.GeneralOpenAIRequest{
		Model:       "claude-opus-4-8-thinking",
		Temperature: commonPointer(0.7),
		TopP:        commonPointer(0.9),
		TopK:        commonPointer(40),
		Messages: []dto.Message{
			{
				Role:    "user",
				Content: "hello",
			},
		},
	}

	outbound, info := applyOpenAIChatReasoningThroughHandlerOrder(t, original)
	claudeRequest, err := relayconvert.OpenAIChatRequestToClaudeMessages(nil, info, *outbound)
	require.NoError(t, err)
	require.Equal(t, "claude-opus-4-8", claudeRequest.Model)
	require.NotNil(t, claudeRequest.Thinking)
	require.Equal(t, "adaptive", claudeRequest.Thinking.Type)
	require.Equal(t, "summarized", claudeRequest.Thinking.Display)
	require.JSONEq(t, `{"effort":"high"}`, string(claudeRequest.OutputConfig))
	require.Nil(t, claudeRequest.Temperature)
	require.Nil(t, claudeRequest.TopP)
	require.Nil(t, claudeRequest.TopK)
}

func TestClaudeResponsePassesInputTransformationsThrough(t *testing.T) {
	gin.SetMode(gin.TestMode)
	info := &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatClaude,
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude-opus-5-5"},
	}
	transformations := `"input_transformations":[{"type":"thinking_dropped","path":"messages.1.content.0","reason":"prefix_binding_mismatch"}]`

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
	body := `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"hi"}],` +
		`"stop_reason":"end_turn",` + transformations + `,"usage":{"input_tokens":5,"output_tokens":1}}`
	require.Nil(t, HandleClaudeResponseData(c, info, &ClaudeResponseInfo{Usage: &dto.Usage{}}, nil, []byte(body)))
	assert.Equal(t, body, w.Body.String())

	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
	event := `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],` +
		transformations + `,"usage":{"input_tokens":5,"output_tokens":1}}}`
	require.Nil(t, NewStream(c, info).HandleData(c, info, event))
	assert.Contains(t, w.Body.String(), "data: "+event+"\n")
}

func TestClaudeThinkingTokensMapToOpenAIReasoningTokens(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("non-stream", func(t *testing.T) {
		info := &relaycommon.RelayInfo{
			RelayFormat: types.RelayFormatOpenAI,
			ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude-opus-5-5"},
		}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		body := `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5",` +
			`"content":[{"type":"thinking","thinking":"short summary","signature":"sig"},{"type":"text","text":"hi"}],` +
			`"stop_reason":"end_turn","usage":{"input_tokens":4,"output_tokens":120,"output_tokens_details":{"thinking_tokens":40}}}`
		claudeInfo := &ClaudeResponseInfo{Usage: &dto.Usage{}}
		require.Nil(t, HandleClaudeResponseData(c, info, claudeInfo, nil, []byte(body)))

		var resp dto.OpenAITextResponse
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))
		assert.Equal(t, 120, resp.Usage.CompletionTokens)
		assert.Equal(t, 40, resp.Usage.CompletionTokenDetails.ReasoningTokens)
	})

	t.Run("stream message_delta", func(t *testing.T) {
		claudeInfo := &ClaudeResponseInfo{Usage: &dto.Usage{PromptTokens: 4, CompletionTokens: 2}}
		ok := FormatClaudeResponseInfo(&dto.ClaudeResponse{
			Type: "message_delta",
			Usage: &dto.ClaudeUsage{
				OutputTokens:        300,
				OutputTokensDetails: &dto.ClaudeOutputTokensDetails{ThinkingTokens: 75},
			},
		}, nil, claudeInfo)
		require.True(t, ok)
		usage := buildOpenAIStyleUsageFromClaudeUsage(claudeInfo.Usage)
		assert.Equal(t, 300, usage.CompletionTokens)
		assert.Equal(t, 75, usage.CompletionTokenDetails.ReasoningTokens)
	})

	t.Run("stream message_delta reported zero replaces, absent keeps", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			details *dto.ClaudeOutputTokensDetails
			want    int
		}{
			{name: "explicit zero", details: &dto.ClaudeOutputTokensDetails{ThinkingTokens: 0}, want: 0},
			{name: "absent", details: nil, want: 40},
		} {
			claudeInfo := &ClaudeResponseInfo{Usage: &dto.Usage{PromptTokens: 4, CompletionTokens: 50}}
			claudeInfo.Usage.CompletionTokenDetails.ReasoningTokens = 40
			require.True(t, FormatClaudeResponseInfo(&dto.ClaudeResponse{
				Type:  "message_delta",
				Usage: &dto.ClaudeUsage{OutputTokens: 120, OutputTokensDetails: tc.details},
			}, nil, claudeInfo))
			assert.Equal(t, tc.want, claudeInfo.Usage.CompletionTokenDetails.ReasoningTokens, tc.name)
		}
	})

	t.Run("bounded by output_tokens", func(t *testing.T) {
		for _, tc := range []struct{ thinking, output, want int }{
			{thinking: 500, output: 100, want: 100},
			{thinking: -5, output: 100, want: 0},
		} {
			usage := relayconvert.UsageFromClaudeAPIUsage(&dto.ClaudeUsage{
				InputTokens:         1,
				OutputTokens:        tc.output,
				OutputTokensDetails: &dto.ClaudeOutputTokensDetails{ThinkingTokens: tc.thinking},
			})
			assert.Equal(t, tc.want, usage.CompletionTokenDetails.ReasoningTokens)
		}
	})
}

func TestClaudeStreamHandler_FirstResponseTimeSkipsMetadataEvents(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = previousTimeout })

	messageStart := `{"type":"message_start","message":{"id":"msg_1","model":"claude-opus-4-8","usage":{"input_tokens":100,"output_tokens":1}}}`
	messageDelta := `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":0}}`
	messageStop := `{"type":"message_stop"}`

	for _, tc := range []struct {
		name         string
		events       []string
		wantResponse bool
	}{
		{
			name:   "metadata only leaves first response pending",
			events: []string{messageStart, `{"type":"ping"}`, messageDelta, messageStop},
		},
		{
			name: "content block start sets first response",
			events: []string{
				messageStart,
				`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello"}}`,
				messageDelta,
				messageStop,
			},
			wantResponse: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			common.SetContextKey(c, constant.ContextKeyRequestStartTime, time.Now().Add(-time.Second))
			stream := true
			info, err := relaycommon.GenRelayInfo(c, types.RelayFormatClaude, &dto.ClaudeRequest{Model: "claude-opus-4-8", Stream: &stream}, nil)
			require.NoError(t, err)
			info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: "claude-opus-4-8"}
			info.DisablePing = true

			var body strings.Builder
			for _, event := range tc.events {
				body.WriteString("data: " + event + "\n\n")
			}
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(body.String())),
			}

			usage, apiErr := ClaudeStreamHandler(c, resp, info)

			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			if tc.wantResponse {
				assert.False(t, info.IsFirstResponsePending())
				assert.True(t, info.HasSendResponse())
				assert.Contains(t, recorder.Body.String(), "hello")
			} else {
				assert.True(t, info.IsFirstResponsePending())
				assert.False(t, info.HasSendResponse())
			}
		})
	}
}

func TestHasClaudeStreamOutput(t *testing.T) {
	tests := []struct {
		name string
		data string
		want bool
	}{
		{
			name: "message start",
			data: `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-4-8","content":[],"usage":{"input_tokens":100,"output_tokens":1}}}`,
		},
		{
			name: "message delta",
			data: `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":50}}`,
		},
		{
			name: "message stop",
			data: `{"type":"message_stop"}`,
		},
		{
			name: "content block stop",
			data: `{"type":"content_block_stop","index":0}`,
		},
		{
			name: "ping",
			data: `{"type":"ping"}`,
		},
		{
			name: "error",
			data: `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`,
		},
		{
			name: "signature delta",
			data: `{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig"}}`,
		},
		{
			name: "content block start without block",
			data: `{"type":"content_block_start","index":0}`,
		},
		{
			name: "non json payload",
			data: `not-json`,
		},
		{
			name: "text block start",
			data: `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			want: true,
		},
		{
			name: "thinking block start",
			data: `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
			want: true,
		},
		{
			name: "tool use block start",
			data: `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{}}}`,
			want: true,
		},
		{
			name: "server tool use block start",
			data: `{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"srv_1","name":"web_search","input":{}}}`,
			want: true,
		},
		{
			name: "redacted thinking block start",
			data: `{"type":"content_block_start","index":0,"content_block":{"type":"redacted_thinking","data":"opaque"}}`,
			want: true,
		},
		{
			name: "text delta",
			data: `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello"}}`,
			want: true,
		},
		{
			name: "thinking delta",
			data: `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Let me check."}}`,
			want: true,
		},
		{
			name: "tool input delta",
			data: `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"city\":\"Paris\"}"}}`,
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, hasClaudeStreamOutput(tt.data))
		})
	}
}
