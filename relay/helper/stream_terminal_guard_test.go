package helper

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/i18n"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTerminalGuardContext builds a gin test context with an SSE recorder and a
// RelayInfo whose stream status the test controls.
func newTerminalGuardContext(t *testing.T, format types.RelayFormat) (*gin.Context, *httptest.ResponseRecorder, *relaycommon.RelayInfo) {
	t.Helper()
	require.NoError(t, i18n.Init())
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	info := &relaycommon.RelayInfo{RelayFormat: format, StreamStatus: relaycommon.NewStreamStatus()}
	return c, recorder, info
}

// resetReader delivers some SSE frames and then fails the read the way a
// connection reset does (an error, not a clean io.EOF).
type resetReader struct {
	data []byte
	pos  int
}

func (r *resetReader) Read(p []byte) (int, error) {
	if r.pos < len(r.data) {
		n := copy(p, r.data[r.pos:])
		r.pos += n
		return n, nil
	}
	return 0, errors.New("read tcp 192.0.2.10:443: connection reset by peer")
}

func (r *resetReader) Close() error { return nil }

func TestStreamEndedWithoutTerminal(t *testing.T) {
	tests := []struct {
		name       string
		reason     relaycommon.StreamEndReason
		terminal   func(*relaycommon.StreamStatus)
		expectsEnd bool
		want       bool
	}{
		{name: "done with completed response", reason: relaycommon.StreamEndReasonDone,
			terminal: func(s *relaycommon.StreamStatus) { s.MarkCompleted() }, expectsEnd: true, want: false},
		{name: "clean eof without terminal event", reason: relaycommon.StreamEndReasonEOF,
			expectsEnd: true, want: true},
		{name: "clean eof after completed response", reason: relaycommon.StreamEndReasonEOF,
			terminal: func(s *relaycommon.StreamStatus) { s.MarkCompleted() }, expectsEnd: true, want: false},
		{name: "clean eof when protocol needs no terminal", reason: relaycommon.StreamEndReasonEOF,
			expectsEnd: false, want: false},
		{name: "clean eof after failed response", reason: relaycommon.StreamEndReasonEOF,
			terminal:   func(s *relaycommon.StreamStatus) { s.MarkFailed("server_error", "upstream_error", 500) },
			expectsEnd: true, want: false},
		{name: "scanner error", reason: relaycommon.StreamEndReasonScannerErr, expectsEnd: true, want: true},
		{name: "timeout", reason: relaycommon.StreamEndReasonTimeout, expectsEnd: true, want: true},
		{name: "timeout after completed response", reason: relaycommon.StreamEndReasonTimeout,
			terminal: func(s *relaycommon.StreamStatus) { s.MarkCompleted() }, expectsEnd: true, want: false},
		{name: "panic", reason: relaycommon.StreamEndReasonPanic, expectsEnd: true, want: true},
		{name: "ping failure", reason: relaycommon.StreamEndReasonPingFail, expectsEnd: true, want: true},
		{name: "incomplete response", reason: relaycommon.StreamEndReasonScannerErr,
			terminal: func(s *relaycommon.StreamStatus) { s.MarkIncomplete("max_output_tokens") }, expectsEnd: true, want: false},
		{name: "cancelled response", reason: relaycommon.StreamEndReasonTimeout,
			terminal: func(s *relaycommon.StreamStatus) { s.MarkCancelled() }, expectsEnd: true, want: false},
		{name: "handler stop", reason: relaycommon.StreamEndReasonHandlerStop, expectsEnd: true, want: false},
		{name: "client gone", reason: relaycommon.StreamEndReasonClientGone, expectsEnd: true, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{StreamStatus: relaycommon.NewStreamStatus()}
			info.StreamStatus.SetEndReason(tc.reason, nil)
			if tc.expectsEnd {
				info.StreamStatus.RequireTerminal()
			}
			if tc.terminal != nil {
				tc.terminal(info.StreamStatus)
			}
			assert.Equal(t, tc.want, StreamEndedWithoutTerminal(info))
		})
	}

	assert.False(t, StreamEndedWithoutTerminal(nil))
	assert.False(t, StreamEndedWithoutTerminal(&relaycommon.RelayInfo{}))
}

func TestEmitRelayFailureTerminalNormalEndIsNoop(t *testing.T) {
	c, recorder, info := newTerminalGuardContext(t, types.RelayFormatOpenAI)
	info.StreamStatus.RequireTerminal()
	info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonDone, nil)
	info.StreamStatus.MarkCompleted()

	assert.False(t, EmitRelayFailureTerminal(c, info))
	assert.Empty(t, recorder.Body.String())
}

func TestEmitRelayFailureTerminalOpenAIStream(t *testing.T) {
	c, recorder, info := newTerminalGuardContext(t, types.RelayFormatOpenAI)
	info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonScannerErr, errors.New("connection reset by peer"))

	require.True(t, EmitRelayFailureTerminal(c, info))

	body := recorder.Body.String()
	message := i18n.T(c, i18n.MsgRelayStreamIncomplete)
	assert.NotEqual(t, i18n.MsgRelayStreamIncomplete, message)
	assert.Contains(t, body, `"error"`)
	assert.Contains(t, body, message)
	assert.Contains(t, body, string(types.ErrorCodeBadResponse))
	assert.Contains(t, body, string(types.ErrorTypeUpstreamError))
	assert.Contains(t, body, "data: [DONE]")
	// The failure becomes the recorded stream outcome, so health sampling and
	// the request log see a failed stream rather than a completed one.
	assert.True(t, info.StreamStatus.ResponseFailed())
}

func TestEmitRelayFailureTerminalCleanEOFWithoutTerminal(t *testing.T) {
	c, recorder, info := newTerminalGuardContext(t, types.RelayFormatOpenAI)
	info.StreamStatus.RequireTerminal()
	info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonEOF, nil)

	require.True(t, EmitRelayFailureTerminal(c, info))
	assert.Contains(t, recorder.Body.String(), i18n.T(c, i18n.MsgRelayStreamIncomplete))
}

func TestEmitRelayFailureTerminalResponsesStream(t *testing.T) {
	c, recorder, info := newTerminalGuardContext(t, types.RelayFormatOpenAIResponses)
	info.StreamStatus.RequireTerminal()
	info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonTimeout, nil)
	info.ReceivedResponseCount = 7

	require.True(t, EmitRelayFailureTerminal(c, info))

	body := recorder.Body.String()
	// Responses clients read the terminal state from the event, and there is no
	// [DONE] marker in this protocol.
	assert.Contains(t, body, "event: error")
	assert.Contains(t, body, `"type":"error"`)
	assert.Contains(t, body, `"sequence_number":7`)
	assert.NotContains(t, body, "chat.completion.chunk")
	assert.NotContains(t, body, "[DONE]")
}

func TestEmitRelayFailureTerminalClaudeStream(t *testing.T) {
	c, recorder, info := newTerminalGuardContext(t, types.RelayFormatClaude)
	info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonScannerErr, errors.New("connection reset by peer"))

	require.True(t, EmitRelayFailureTerminal(c, info))

	body := recorder.Body.String()
	assert.Contains(t, body, "event: error")
	assert.Contains(t, body, `"api_error"`)
	assert.NotContains(t, body, "chat.completion.chunk")
	assert.NotContains(t, body, "[DONE]")
}

func TestEmitRelayFailureTerminalGeminiStream(t *testing.T) {
	c, recorder, info := newTerminalGuardContext(t, types.RelayFormatGemini)
	info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonScannerErr, errors.New("connection reset by peer"))

	require.True(t, EmitRelayFailureTerminal(c, info))

	body := recorder.Body.String()
	// Gemini has no [DONE] sentinel, and its error envelope carries a canonical
	// code, the message and a status name.
	assert.Contains(t, body, `"error"`)
	assert.Contains(t, body, `"code":500`)
	assert.Contains(t, body, `"status":"INTERNAL"`)
	assert.Contains(t, body, i18n.T(c, i18n.MsgRelayStreamIncomplete))
	assert.NotContains(t, body, "[DONE]")
	assert.NotContains(t, body, "chat.completion.chunk")
}

func TestEmitRelayFailureTerminalHidesUpstreamDetail(t *testing.T) {
	c, recorder, info := newTerminalGuardContext(t, types.RelayFormatOpenAI)
	info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonScannerErr,
		errors.New("read tcp 192.0.2.10:443: connection reset by peer"))

	require.True(t, EmitRelayFailureTerminal(c, info))

	// Upstream error text can carry internal hosts; the client gets a fixed
	// message and the detail stays in the server log.
	assert.NotContains(t, recorder.Body.String(), "192.0.2.10")
}

func TestEmitRelayFailureTerminalAfterUpstreamReset(t *testing.T) {
	c, recorder, info := newTerminalGuardContext(t, types.RelayFormatOpenAI)
	body := "data: {\"choices\":[{\"delta\":{\"content\":\"partial answer\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\" more\"}}]}\n\n"
	resp := &http.Response{Body: io.NopCloser(&resetReader{data: []byte(body)})}

	StreamScannerHandler(c, resp, info, func(data string, sr *StreamResult) {
		_ = StringData(c, data)
	})
	info.StreamStatus.RequireTerminal()

	require.Equal(t, relaycommon.StreamEndReasonScannerErr, info.StreamStatus.EndReason)
	require.True(t, EmitRelayFailureTerminal(c, info))

	out := recorder.Body.String()
	assert.Contains(t, out, "partial answer")
	assert.Contains(t, out, i18n.T(c, i18n.MsgRelayStreamIncomplete))
	assert.NotContains(t, out, `"finish_reason":"stop"`)
}
