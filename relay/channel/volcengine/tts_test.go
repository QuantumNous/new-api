package volcengine

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSpeechDisconnectRetriesOnlyBeforeAudio(t *testing.T) {
	for _, tt := range []struct{ name, audio string }{{"before audio", ""}, {"after audio", "first-chunk"}} {
		t.Run(tt.name, func(t *testing.T) {
			upgrader := websocket.Upgrader{}
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := upgrader.Upgrade(w, r, nil)
				if !assert.NoError(t, err) {
					return
				}
				defer conn.Close()
				_, _, err = conn.ReadMessage()
				assert.NoError(t, err)
				if tt.audio == "" {
					return
				}
				message, err := NewMessage(MsgTypeAudioOnlyServer, MsgTypeFlagNoSeq)
				assert.NoError(t, err)
				message.Payload = []byte(tt.audio)
				frame, err := message.Marshal()
				assert.NoError(t, err)
				assert.NoError(t, conn.WriteMessage(websocket.BinaryMessage, frame))
			}))
			defer upstream.Close()
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ApiKey: "app|token"}}

			_, apiErr := handleTTSWebSocketResponse(c, "ws"+strings.TrimPrefix(upstream.URL, "http"), VolcengineTTSRequest{}, info, "mp3")

			require.NotNil(t, apiErr)
			assert.Equal(t, tt.audio, recorder.Body.String())
			assert.Equal(t, tt.audio != "", types.IsSkipRetryError(apiErr))
		})
	}
}
