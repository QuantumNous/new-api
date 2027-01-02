package providerplugin

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChatToolDiagnosticsPreservesNativeProviderStream(t *testing.T) {
	t.Setenv("CHAT_TOOL_ARGUMENT_DIAGNOSTICS", "true")
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	plugin, err := jsplugin.NewRegistry().Register(`
export const meta = {
  apiVersion: 1, key: "test-chat-tool-diagnostics", name: "Test chat tool diagnostics", version: "1.0.0", author: {name: "Test"},
  relay: [{incoming_path: "/v1/chat/completions", upstream_path: "/chat", converter: "plugin"}],
};
export function convertRequest(ctx, request) { return {body: request.body}; }
export function convertResponse(ctx, response) { return {body: response.body, contentType: "text/event-stream"}; }
export function convertStreamEvent(ctx, input) {
  return input.done ? {} : {events: [{data: input.data}]};
}
`, jsplugin.Options{})
	require.NoError(t, err)

	// Both routes deliver byte-identical client Chat SSE. Only the native
	// response is evidence of what the upstream actually emitted.
	wire := "data: " + `{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call1","type":"function","function":{"name":"test_tool","arguments":"{}"}}]}}]}` + "\n\n" +
		"data: " + `{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"\""}}]}}]}` + "\n\n" +
		"data: " + `{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}` + "\n\n" +
		"data: " + `{"choices":[],"usage":{"prompt_tokens":7,"completion_tokens":4,"total_tokens":11}}` + "\n\n" +
		"data: [DONE]\n\n"
	for _, tc := range []struct {
		name     string
		native   bool
		buffered bool
		warning  string
	}{
		{name: "converted"},
		{name: "buffered response converted to SSE", buffered: true},
		{name: "native response", native: true, warning: "invalid_json choice=0 tool=0 fragments=2 bytes=4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			stream := true
			info, err := relaycommon.GenRelayInfo(c, types.RelayFormatOpenAI, &dto.GeneralOpenAIRequest{Model: "gpt-4o", Stream: &stream}, nil)
			require.NoError(t, err)
			info.ChannelMeta = &relaycommon.ChannelMeta{
				ChannelType:          constant.ChannelTypeTaskPlugin,
				ApiType:              constant.APITypeProviderPlugin,
				UpstreamModelName:    "gpt-4o",
				ChannelBaseUrl:       "https://example.invalid",
				ChannelOtherSettings: dto.ChannelOtherSettings{AdvancedCustom: plugin.Meta.ChannelRelayConfig(nil, nil)},
			}
			info.DisablePing = true
			info.ShouldIncludeUsage = true
			adaptor := &Adaptor{plugin: plugin}
			adaptor.Init(info)

			upstream := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(wire))}
			step := jsplugin.ConvertedRequest{NativeResponse: tc.native}
			if tc.buffered {
				stepStream := false
				step.Stream = &stepStream
			}
			outcome, err := adaptor.readStep(c, info, upstream, step, nil, true)
			require.NoError(t, err)
			require.NotNil(t, outcome.response)
			got, apiErr := adaptor.DoResponse(c, outcome.response, info)
			require.Nil(t, apiErr)
			usage := got.(*dto.Usage)
			assert.Equal(t, 7, usage.PromptTokens)
			assert.Equal(t, 4, usage.CompletionTokens)
			assert.Equal(t, 11, usage.TotalTokens)
			assert.Equal(t, wire, recorder.Body.String())
			assert.Equal(t, "completed", info.StreamStatus.ResponseOutcome())
			assert.Equal(t, tc.warning, info.StreamStatus.ToolArgumentWarning)
			log := service.GenerateTextOtherInfo(c, info, 1, 1, 1, 0, 1, 0, 1).Snapshot()
			assert.NotContains(t, log, "tool_argument_warning")
			admin, _ := log["admin_info"].(map[string]any)
			if tc.warning == "" {
				assert.NotContains(t, admin, "tool_argument_warning")
			} else {
				assert.Equal(t, tc.warning, admin["tool_argument_warning"])
			}
		})
	}
}
