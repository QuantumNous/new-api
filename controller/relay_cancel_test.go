package controller

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRelayClientCancellation(t *testing.T) {
	service.InitHttpClient()
	quota := operation_setting.GetQuotaSetting()
	previous := quota.EnableFreeModelPreConsume
	quota.EnableFreeModelPreConsume = false
	t.Cleanup(func() { quota.EnableFreeModelPreConsume = previous })
	prices, retries := ratio_setting.ModelPrice2JSONString(), common.RetryTimes
	t.Cleanup(func() {
		common.RetryTimes = retries
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(prices))
	})
	common.RetryTimes = 2
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"claude-test":0}`))

	// Cancel only after the upstream has read the request, before it sends headers.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	canceled := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		cancel()
		select {
		case <-r.Context().Done():
			close(canceled)
		case <-time.After(2 * time.Second):
			w.WriteHeader(http.StatusTooManyRequests)
		}
	}))
	defer upstream.Close()

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	body := `{"model":"claude-test","max_tokens":16,"stream":false,"messages":[{"role":"user","content":"hello"}]}`
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/messages", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	common.SetContextKey(c, constant.ContextKeyOriginalModel, "claude-test")
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)
	common.SetContextKey(c, constant.ContextKeyChannelId, 1)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
	Relay(c, types.RelayFormatClaude)
	require.ErrorIs(t, ctx.Err(), context.Canceled, recorder.Body.String())
	require.Equal(t, http.StatusRequestTimeout, recorder.Code)
	require.Equal(t, 1, service.RequestPolicy(c).Attempts)
	for _, event := range service.RequestPolicy(c).Events() {
		require.NotEqual(t, "retry", event.Decision.Action)
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("upstream request remained active after client cancellation")
	}
}

func TestCanceledRelayErrorPreservesViolationForSettlement(t *testing.T) {
	for _, attempt := range []*types.NewAPIError{
		types.NewOpenAIError(errors.New(service.CSAMViolationMarker), types.ErrorCodeBadResponseStatusCode, http.StatusBadRequest),
		types.WithOpenAIError(types.OpenAIError{Code: string(types.ErrorCodeViolationFeeGrokCSAM), Message: "blocked"}, http.StatusBadRequest),
	} {
		got := canceledRelayError(context.Canceled, attempt)
		require.Equal(t, types.ErrorCodeViolationFeeGrokCSAM, got.GetErrorCode())
		require.True(t, types.IsSkipRetryError(got))
	}
	for _, attempt := range []*types.NewAPIError{nil, types.NewError(io.ErrUnexpectedEOF, types.ErrorCodeDoRequestFailed)} {
		got := canceledRelayError(context.Canceled, attempt)
		require.ErrorIs(t, got, context.Canceled)
		require.Equal(t, http.StatusRequestTimeout, got.StatusCode)
		require.True(t, types.IsSkipRetryError(got))
	}
}
