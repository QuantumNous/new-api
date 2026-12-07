package siwcrelay

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBufferSIWCResponses(t *testing.T) {
	for _, tt := range []struct {
		name, event string
		status      int
	}{
		{"complete", `{"type":"response.completed","response":{"model":"gpt-test","output":[],"usage":{"input_tokens":7,"output_tokens":3,"total_tokens":10}}}`, http.StatusOK},
		{"plan limit", `{"type":"response.failed","response":{"error":{"code":"subscription_sharing_usage_limit_exceeded","message":"limit reached"}}}`, http.StatusTooManyRequests},
		{"interrupted", `{"type":"response.created","response":{"id":"resp_1"}}`, http.StatusBadGateway},
	} {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := bufferResponse(&http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: " + tt.event + "\n\n"))})
			require.NoError(t, err)
			defer resp.Body.Close()
			assert.Equal(t, tt.status, resp.StatusCode)
			assert.Equal(t, "application/json", resp.Header.Get("Content-Type"))
			if tt.status == http.StatusOK {
				var result dto.OpenAIResponsesResponse
				require.NoError(t, common.DecodeJson(resp.Body, &result))
				require.NotNil(t, result.Usage)
				assert.Equal(t, 10, int(result.Usage.TotalTokens))
			}
		})
	}
}
