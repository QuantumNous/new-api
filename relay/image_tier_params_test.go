package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// aspect_ratio and resolution select the tier of models such as grok-imagine.
// They must survive the relay entry binding and reach the upstream of every
// channel that reads them, and an unset field must leave the upstream body as
// it was.
func TestImageTierParametersReachUpstream(t *testing.T) {
	service.InitHttpClient()
	for _, tc := range []struct {
		name        string
		channelType int
		body        string
		// want and absent are upstream body members by path.
		want   map[string]string
		absent []string
	}{
		{
			name: "xai forwards both tiers", channelType: constant.ChannelTypeXai,
			body: `{"model":"grok-imagine-image","prompt":"cat","aspect_ratio":"9:20","resolution":"2k"}`,
			want: map[string]string{"aspect_ratio": "9:20", "resolution": "2k"},
		},
		{
			name: "xai omits unset tiers", channelType: constant.ChannelTypeXai,
			body:   `{"model":"grok-imagine-image","prompt":"cat"}`,
			absent: []string{"aspect_ratio", "resolution"},
		},
		{
			name: "xai drops an empty tier so the upstream default applies", channelType: constant.ChannelTypeXai,
			body:   `{"model":"grok-imagine-image","prompt":"cat","aspect_ratio":"","resolution":""}`,
			absent: []string{"aspect_ratio", "resolution"},
		},
		{
			name: "openai compatible channel forwards the bound fields", channelType: constant.ChannelTypeOpenAI,
			body: `{"model":"grok-imagine-image","prompt":"cat","aspect_ratio":"9:20","resolution":"2k"}`,
			want: map[string]string{"aspect_ratio": "9:20", "resolution": "2k"},
		},
		{
			name: "minimax explicit aspect ratio wins over the size ratio", channelType: constant.ChannelTypeMiniMax,
			body: `{"model":"image-01","prompt":"cat","size":"1536x1024","aspect_ratio":"21:9"}`,
			want: map[string]string{"aspect_ratio": "21:9"},
		},
		{
			name: "minimax empty aspect ratio derives from size", channelType: constant.ChannelTypeMiniMax,
			body: `{"model":"image-01","prompt":"cat","size":"1536x1024","aspect_ratio":""}`,
			want: map[string]string{"aspect_ratio": "3:2"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			received := make(chan []byte, 1)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err == nil {
					received <- body
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadGateway)
				_, _ = io.WriteString(w, `{"error":{"message":"fixture upstream failure","type":"upstream_error"}}`)
			}))
			t.Cleanup(upstream.Close)

			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			t.Cleanup(func() { common.CleanupBodyStorage(c) })
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			common.SetContextKey(c, constant.ContextKeyChannelType, tc.channelType)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
			common.SetContextKey(c, constant.ContextKeyChannelKey, "fixture-key")

			request, err := helper.GetAndValidOpenAIImageRequest(c, relayconstant.RelayModeImagesGenerations)
			require.NoError(t, err)
			info := &relaycommon.RelayInfo{Request: request, OriginModelName: request.Model, RelayMode: relayconstant.RelayModeImagesGenerations,
				RequestURLPath: c.Request.URL.Path, Billing: &imageReservation{limit: 500000},
				PriceData: hosttypes.PriceData{UsePrice: true, ModelPrice: 0.04, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}},
			}
			apiErr := ImageHelper(c, info)
			require.NotNil(t, apiErr)
			assert.Equal(t, http.StatusBadGateway, apiErr.StatusCode)
			require.Len(t, received, 1)
			body := <-received
			for path, value := range tc.want {
				assert.Equal(t, value, ojson.GetBytes(body, path).String(), path)
			}
			for _, path := range tc.absent {
				assert.False(t, ojson.GetBytes(body, path).Exists(), "%s must not be sent: %s", path, body)
			}
		})
	}
}
