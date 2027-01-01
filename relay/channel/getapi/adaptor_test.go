package getapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdaptorIdentity(t *testing.T) {
	adaptor := &Adaptor{}
	assert.Equal(t, "getapi", adaptor.GetChannelName())
	assert.Empty(t, adaptor.GetModelList())
}

func TestGetRequestURL(t *testing.T) {
	adaptor := &Adaptor{}
	tests := []struct {
		name    string
		info    *relaycommon.RelayInfo
		wantURL string
	}{
		{
			name: "openai chat completions",
			info: &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:    constant.ChannelTypeGetAPI,
					ChannelBaseUrl: "https://api.getapi.pro",
				},
				RelayFormat:    types.RelayFormatOpenAI,
				RequestURLPath: "/v1/chat/completions",
			},
			wantURL: "https://api.getapi.pro/v1/chat/completions",
		},
		{
			name: "openai responses",
			info: &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:    constant.ChannelTypeGetAPI,
					ChannelBaseUrl: "https://api.getapi.pro",
				},
				RelayFormat:    types.RelayFormatOpenAIResponses,
				RequestURLPath: "/v1/responses",
			},
			wantURL: "https://api.getapi.pro/v1/responses",
		},
		{
			name: "anthropic messages",
			info: &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:    constant.ChannelTypeGetAPI,
					ChannelBaseUrl: "https://api.getapi.pro",
				},
				RelayFormat:    types.RelayFormatClaude,
				RequestURLPath: "/v1/messages",
			},
			wantURL: "https://api.getapi.pro/v1/messages",
		},
		{
			name: "native gemini generateContent",
			info: &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:       constant.ChannelTypeGetAPI,
					ChannelBaseUrl:    "https://api.getapi.pro",
					UpstreamModelName: "google/gemini-2.5-pro",
				},
				OriginModelName: "google/gemini-2.5-pro",
				RelayFormat:     types.RelayFormatGemini,
				RelayMode:       relayconstant.RelayModeGemini,
				RequestURLPath:  "/v1beta/models/google/gemini-2.5-pro:generateContent",
			},
			wantURL: "https://api.getapi.pro/v1beta/models/google/gemini-2.5-pro:generateContent",
		},
		{
			name: "native gemini streamGenerateContent",
			info: &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:       constant.ChannelTypeGetAPI,
					ChannelBaseUrl:    "https://api.getapi.pro",
					UpstreamModelName: "google/gemini-2.5-pro",
				},
				OriginModelName: "google/gemini-2.5-pro",
				RelayFormat:     types.RelayFormatGemini,
				RelayMode:       relayconstant.RelayModeGemini,
				IsStream:        true,
				RequestURLPath:  "/v1beta/models/google/gemini-2.5-pro:streamGenerateContent",
			},
			wantURL: "https://api.getapi.pro/v1beta/models/google/gemini-2.5-pro:streamGenerateContent?alt=sse",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			url, err := adaptor.GetRequestURL(tc.info)
			require.NoError(t, err)
			assert.Equal(t, tc.wantURL, url)
		})
	}
}

func TestSetupRequestHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	adaptor := &Adaptor{}

	t.Run("openai bearer auth", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		header := make(http.Header)
		info := &relaycommon.RelayInfo{
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelType: constant.ChannelTypeGetAPI,
				ApiKey:      "sk-getapi-test",
			},
			RelayFormat: types.RelayFormatOpenAI,
		}
		require.NoError(t, adaptor.SetupRequestHeader(c, &header, info))
		assert.Equal(t, "Bearer sk-getapi-test", header.Get("Authorization"))
	})

	t.Run("anthropic headers with default version", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		header := make(http.Header)
		info := &relaycommon.RelayInfo{
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelType: constant.ChannelTypeGetAPI,
				ApiKey:      "sk-getapi-test",
			},
			RelayFormat: types.RelayFormatClaude,
		}
		require.NoError(t, adaptor.SetupRequestHeader(c, &header, info))
		assert.Equal(t, "Bearer sk-getapi-test", header.Get("Authorization"))
		assert.Equal(t, "sk-getapi-test", header.Get("x-api-key"))
		assert.Equal(t, "2023-06-01", header.Get("anthropic-version"))
	})

	t.Run("anthropic preserves explicit version", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		c.Request.Header.Set("anthropic-version", "2026-01-01")
		header := make(http.Header)
		info := &relaycommon.RelayInfo{
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelType: constant.ChannelTypeGetAPI,
				ApiKey:      "sk-getapi-test",
			},
			RelayFormat: types.RelayFormatClaude,
		}
		require.NoError(t, adaptor.SetupRequestHeader(c, &header, info))
		assert.Equal(t, "2026-01-01", header.Get("anthropic-version"))
	})

	t.Run("gemini x-goog-api-key header", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/google/gemini-2.5-pro:generateContent", nil)
		header := make(http.Header)
		info := &relaycommon.RelayInfo{
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelType: constant.ChannelTypeGetAPI,
				ApiKey:      "sk-getapi-test",
			},
			RelayFormat: types.RelayFormatGemini,
		}
		require.NoError(t, adaptor.SetupRequestHeader(c, &header, info))
		assert.Equal(t, "Bearer sk-getapi-test", header.Get("Authorization"))
		assert.Equal(t, "sk-getapi-test", header.Get("x-goog-api-key"))
	})
}
