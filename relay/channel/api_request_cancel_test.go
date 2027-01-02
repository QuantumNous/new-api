package channel

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/constant"
	"github.com/gin-gonic/gin"
)

func TestClosingResponsesStreamCancelsUpstreamRequest(t *testing.T) {
	stop := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"response.completed\"}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-stop:
		}
	}))
	defer upstream.Close()
	defer close(stop)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader("{}"))
	req := httptest.NewRequest(http.MethodPost, upstream.URL, strings.NewReader("{}"))
	req.RequestURI = ""
	info := &relaycommon.RelayInfo{
		IsStream: true, RelayMode: constant.RelayModeResponses, DisablePing: true, ChannelMeta: &relaycommon.ChannelMeta{},
	}

	resp, err := doRequest(c, req, info)
	if err != nil {
		t.Fatal(err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if err := resp.Request.Context().Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("upstream request context after Close = %v, want context.Canceled", err)
	}
}
