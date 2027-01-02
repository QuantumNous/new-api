package openai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	appcommon "github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestOpenaiHandlerClientCancelDuringBodyReadIsNotRetried pins the cancelled
// body read: the upstream sent headers and then stalled, the client left, and
// the read error comes back as a plain 500. That failure must not be retried
// on another channel or counted against the channel that was in use.
func TestOpenaiHandlerClientCancelDuringBodyReadIsNotRetried(t *testing.T) {
	headersFlushed := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		close(headersFlushed)
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer upstream.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	upstreamReq, err := http.NewRequestWithContext(ctx, http.MethodPost, upstream.URL, nil)
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(upstreamReq)
	require.NoError(t, err)
	<-headersFlushed

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil).WithContext(ctx)
	cancel()

	_, apiErr := OpenaiHandler(c, &common.RelayInfo{ChannelMeta: &common.ChannelMeta{}}, resp)
	require.NotNil(t, apiErr)
	assert.Equal(t, types.ErrorCodeReadResponseBodyFailed, apiErr.GetErrorCode())

	prevEnabled := appcommon.AutomaticDisableChannelEnabled
	prevRanges := operation_setting.AutomaticDisableStatusCodeRanges
	appcommon.AutomaticDisableChannelEnabled = true
	operation_setting.AutomaticDisableStatusCodeRanges = []operation_setting.StatusCodeRange{{Start: http.StatusInternalServerError, End: http.StatusInternalServerError}}
	t.Cleanup(func() {
		appcommon.AutomaticDisableChannelEnabled = prevEnabled
		operation_setting.AutomaticDisableStatusCodeRanges = prevRanges
	})
	// Baseline: the unmarked 500 would disable the channel.
	assert.True(t, service.ShouldDisableChannel(apiErr))

	apiErr = service.SkipRetryOnClientCancel(c, apiErr)
	assert.True(t, types.IsSkipRetryError(apiErr))
	assert.Equal(t, "stop", service.DecideRelayRetry(c, apiErr, 1).Action)
	assert.False(t, service.ShouldDisableChannel(apiErr))
}
