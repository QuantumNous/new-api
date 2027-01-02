package middleware

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type capTransport func(*http.Request) (*http.Response, error)

func (f capTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCapVerification(t *testing.T) {
	oldClient, oldMap, oldEnabled := capClient, common.OptionMap, common.TurnstileCheckEnabled
	t.Cleanup(func() {
		capClient, common.OptionMap, common.TurnstileCheckEnabled = oldClient, oldMap, oldEnabled
	})
	common.TurnstileCheckEnabled = true
	common.OptionMap = map[string]string{
		"BotProtectionProvider": "cap",
		"CapConfigSecret":       `{"endpoint":"https://cap.example.com/site","secret":"private"}`,
	}
	for _, tc := range []struct {
		name, token, body string
		status            int
		allow             bool
	}{
		{"valid", "proof", `{"success":true}`, 200, true},
		{"missing", "", `{"success":true}`, 200, false},
		{"invalid", "proof", `{"success":false}`, 200, false},
		{"malformed", "proof", "not JSON", 200, false},
		{"unavailable", "proof", `{"success":true}`, 503, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capClient = &http.Client{Transport: capTransport(func(r *http.Request) (*http.Response, error) {
				var data map[string]string
				if r.Method != "POST" || r.URL.String() != "https://cap.example.com/site/siteverify" ||
					r.Header.Get("Content-Type") != "application/json" || common.DecodeJson(r.Body, &data) != nil ||
					data["secret"] != "private" || data["response"] != "proof" {
					t.Fatal("incorrect Cap request")
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "/?turnstile="+tc.token, nil)
			TurnstileCheck()(c)
			assert.Equal(t, tc.allow, !c.IsAborted())
			assert.NotContains(t, w.Body.String(), "private")
		})
	}
}

func TestCapRejectsUnsafeConfig(t *testing.T) {
	for _, endpoint := range []string{
		"https://127.0.0.1/site",
		"http://cap.example.com/site",
		"https://user@cap.example.com/key",
		"https://cap.example.com/site?secret=value",
		"https://cap.example.com/",
		"https://cap.example.com/site/siteverify",
		"https://cap.example.com/site/siteverify/",
		"https://cap.example.com/site/SITEVERIFY",
		"https://cap.example.com/siteverify",
		"https://cap.example.com/site/../other",
		"https://cap.example.com//site",
	} {
		body, err := common.Marshal(common.CapConfig{Endpoint: endpoint, Secret: "private"})
		require.NoError(t, err)
		_, ok := common.ParseCapConfig(string(body))
		assert.False(t, ok, "accepted invalid endpoint %q", endpoint)
	}
}

func TestCapClientTransportAndDialControl(t *testing.T) {
	transport, ok := capClient.Transport.(*http.Transport)
	require.True(t, ok)
	assert.True(t, transport.ForceAttemptHTTP2)
	assert.NotNil(t, transport.Proxy)
	assert.Greater(t, transport.IdleConnTimeout, time.Duration(0))
	assert.Greater(t, transport.TLSHandshakeTimeout, time.Duration(0))

	fetchSetting := system_setting.GetFetchSetting()
	oldEnable, oldAllowPrivate := fetchSetting.EnableSSRFProtection, fetchSetting.AllowPrivateIp
	t.Cleanup(func() {
		fetchSetting.EnableSSRFProtection = oldEnable
		fetchSetting.AllowPrivateIp = oldAllowPrivate
	})

	fetchSetting.EnableSSRFProtection = true
	fetchSetting.AllowPrivateIp = false
	assert.NoError(t, capDialControl("tcp4", "47.96.72.5:443", nil))
	assert.Error(t, capDialControl("tcp4", "172.16.84.130:443", nil))
	assert.Error(t, capDialControl("tcp4", "127.0.0.1:443", nil))

	fetchSetting.AllowPrivateIp = true
	assert.NoError(t, capDialControl("tcp4", "172.16.84.130:443", nil))
	assert.NoError(t, capDialControl("tcp4", "127.0.0.1:443", nil))
	assert.Error(t, capDialControl("tcp4", "0.0.0.0:443", nil))

	fetchSetting.AllowPrivateIp = false
	fetchSetting.EnableSSRFProtection = false
	assert.NoError(t, capDialControl("tcp4", "172.16.84.130:443", nil))
}
