package openai

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestObserveStreamChoicesDedupesFunctionCallNames(t *testing.T) {
	info := &relaycommon.RelayInfo{StreamStatus: relaycommon.NewStreamStatus()}
	seen := make(map[string]struct{})
	var names []string

	chunks := []string{
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"get_weather","arguments":""}}]}}]}`,
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"q\":"}}]}}]}`,
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"x\"}"}}]}}]}`,
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"c2","type":"function","function":{"name":"get_time","arguments":""}}]}}]}`,
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"function":{"arguments":"{}"}}]}}]}`,
	}
	for _, chunk := range chunks {
		observeStreamChoices(info, chunk, seen, &names, nil)
	}

	require.Len(t, names, 2)
	assert.Equal(t, []string{"get_weather", "get_time"}, names)
	assert.Empty(t, info.StreamStatus.ResponseOutcome(), "tool call deltas carry no finish reason")

	observeStreamChoices(info, `{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`, seen, &names, nil)
	assert.Equal(t, "completed", info.StreamStatus.ResponseOutcome())
	assert.False(t, info.PerformanceBusinessRejection)

	filtered := &relaycommon.RelayInfo{StreamStatus: relaycommon.NewStreamStatus()}
	observeStreamChoices(filtered, `{"choices":[{"index":0,"delta":{},"finish_reason":"content_filter"}]}`, map[string]struct{}{}, &names, nil)
	assert.True(t, filtered.PerformanceBusinessRejection)
}

func TestChatToolArgumentDiagnostics(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })
	const done = "data: [DONE]\n\n"
	const usage = "data: " + `{"choices":[],"usage":{"prompt_tokens":7,"completion_tokens":4,"total_tokens":11}}` + "\n\n"
	delta := func(choice, tool int, part string) string {
		b, err := common.Marshal(part)
		require.NoError(t, err)
		return fmt.Sprintf(`data: {"choices":[{"index":%d,"delta":{"tool_calls":[{"index":%d,"function":{"arguments":%s}}]}}]}`+"\n\n", choice, tool, b)
	}
	finish := func(choice int, reason string) string {
		return fmt.Sprintf(`data: {"choices":[{"index":%d,"delta":{},"finish_reason":"%s"}]}`+"\n\n", choice, reason)
	}
	bad := delta(0, 2, "") + delta(0, 2, "{}") + delta(0, 2, `""`)
	end := finish(0, "tool_calls")
	interleaved := delta(0, 2, `{"text":"private\`) + delta(0, 0, "{") + delta(1, 2, "{}") + delta(0, 2, `"quoted"}`) + delta(0, 0, "}") + finish(1, "tool_calls")
	var many strings.Builder
	for i := range maxChatArgumentCalls + 1 {
		many.WriteString(delta(0, i, "{}"))
	}
	for _, tc := range []struct {
		name, frames, warning              string
		disabled, missingDone, passthrough bool
	}{
		{name: "off", frames: bad + end, disabled: true},
		{name: "extra JSON", frames: bad + end, warning: "invalid_json choice=0 tool=2 fragments=2 bytes=4"},
		{name: "escaped and interleaved", frames: interleaved + end},
		{name: "bad sibling", frames: interleaved + delta(0, 1, `{"private":!}`) + end, warning: "invalid_json choice=0 tool=1 fragments=1 bytes=13"},
		{name: "truncated", frames: bad + finish(0, "length")},
		{name: "missing done", frames: bad + end, missingDone: true},
		{name: "passthrough", frames: bad + end, passthrough: true},
		{name: "ambiguous", frames: strings.Replace(bad, `"index":2,`, "", 1) + end, warning: "skipped_missing_index"},
		{name: "total bytes", frames: delta(0, 0, strings.Repeat(" ", maxChatArgumentBytes-1)) + delta(0, 1, "{}") + end, warning: "skipped_limit"},
		{name: "call count", frames: many.String() + end, warning: "skipped_limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CHAT_TOOL_ARGUMENT_DIAGNOSTICS", fmt.Sprint(!tc.disabled))
			wire := tc.frames + usage
			if !tc.missingDone {
				wire += done
			}
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			stream := true
			info, err := relaycommon.GenRelayInfo(c, types.RelayFormatOpenAI, &dto.GeneralOpenAIRequest{Model: "gpt-4o", Stream: &stream}, nil)
			require.NoError(t, err)
			info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o"}
			info.ChannelSetting.PassThroughBodyEnabled = tc.passthrough
			info.DisablePing = true
			info.ShouldIncludeUsage = true
			got, apiErr := OaiStreamHandler(c, info, &http.Response{Body: io.NopCloser(strings.NewReader(wire))})
			require.Nil(t, apiErr)
			require.Equal(t, 11, got.TotalTokens)
			if !tc.missingDone {
				require.Equal(t, wire, recorder.Body.String())
			}
			other := service.GenerateTextOtherInfo(c, info, 1, 1, 1, 0, 1, 0, 1)
			log := other.Snapshot()
			assert.NotContains(t, log, "tool_argument_warning")
			assert.NotContains(t, other.JSONString(), "private")
			admin, _ := log["admin_info"].(map[string]any)
			if tc.warning == "" {
				assert.NotContains(t, admin, "tool_argument_warning")
				return
			}
			assert.Equal(t, tc.warning, admin["tool_argument_warning"])
			status, _ := log["stream_status"].(map[string]any)
			assert.Equal(t, "ok", status["status"])
			assert.Equal(t, "completed", status["response_status"])
		})
	}
}
