package coze

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestChatCancellation(t *testing.T) {
	service.InitHttpClient()
	for _, target := range []string{"/v3/chat/retrieve", "/v3/chat/message/list"} {
		t.Run(target, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			stopped := make(chan struct{})
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == target {
					cancel()
					select {
					case <-r.Context().Done():
						close(stopped)
					case <-time.After(2 * time.Second):
						w.WriteHeader(http.StatusGatewayTimeout)
					}
					return
				}
				switch r.URL.Path {
				case "/v3/chat":
					io.WriteString(w, `{"data":{"conversation_id":"c","id":"m"}}`)
				case "/v3/chat/retrieve":
					io.WriteString(w, `{"data":{"status":"completed"}}`)
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
				}
			}))
			defer upstream.Close()
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/chat/completions", nil)
			info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: upstream.URL}}
			_, err := new(Adaptor).DoRequest(c, info, strings.NewReader("{}"))
			require.ErrorIs(t, err, context.Canceled)
			select {
			case <-stopped:
			case <-time.After(time.Second):
				t.Fatal("upstream did not observe cancellation")
			}
		})
	}
}
