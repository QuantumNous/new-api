package controller

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServiceOutagesHideConnectionDetails(t *testing.T) {
	require.NoError(t, i18n.Init())
	service.InitHttpClient()
	server := httptest.NewServer(nil)
	server.Close()
	address := strings.TrimPrefix(server.URL, "http://")
	host, port, err := net.SplitHostPort(address)
	require.NoError(t, err)
	const public = "Network connection failed or server not responding"
	cache := redis.NewClient(&redis.Options{Addr: address, MaxRetries: -1})
	t.Cleanup(func() { _ = cache.Close() })
	cacheErr := cache.Ping(t.Context()).Err()
	require.ErrorContains(t, cacheErr, address)

	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousRedis := common.RedisEnabled
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.RedisEnabled = previousRedis
		common.SetDatabaseTypes(previousMain, previousLog)
	})
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.Create(&model.Channel{Id: 1, Type: constant.ChannelTypeOllama, BaseURL: &server.URL}).Error)
	configureEmailDelivery(t, map[string]string{"EmailProvider": "smtp"})
	oldPort, oldWeChat, oldAddress := common.SMTPPort, common.WeChatAuthEnabled, common.WeChatServerAddress
	t.Cleanup(func() {
		common.SMTPPort, common.WeChatAuthEnabled, common.WeChatServerAddress = oldPort, oldWeChat, oldAddress
	})
	common.SMTPFrom, common.SMTPServer = "sender@example.org", host
	common.SMTPPort, err = strconv.Atoi(port)
	require.NoError(t, err)
	common.WeChatAuthEnabled, common.WeChatServerAddress = true, server.URL

	// All HTTP services go to the closed local port, including Turnstile's
	// fixed Cloudflare URL. No verification code leaves the test process.
	http.DefaultTransport = emailHTTPTransport(func(req *http.Request) (*http.Response, error) {
		return nil, cacheErr
	})
	oldTurnstile, oldSecret := common.TurnstileCheckEnabled, common.TurnstileSecretKey
	oldRegister, oldPasswordRegister, oldVerification := common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled
	common.TurnstileCheckEnabled, common.TurnstileSecretKey = true, "test-secret"
	common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled = true, true, true
	t.Cleanup(func() {
		common.TurnstileCheckEnabled, common.TurnstileSecretKey = oldTurnstile, oldSecret
		common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled = oldRegister, oldPasswordRegister, oldVerification
	})

	for _, tc := range []struct {
		name, path, body, want string
		handler                gin.HandlerFunc
	}{
		{"cache", "/cache", "", public, func(c *gin.Context) { common.ApiError(c, fmt.Errorf("cache lookup: %w", cacheErr)) }},
		{"payment", "/payment", "", public, func(c *gin.Context) { paymentError(c, cacheErr) }},
		{"message parameters", "/error", "", public, func(c *gin.Context) {
			common.ApiErrorT(c, "Failed to fetch models: {{error}}", map[string]any{"error": cacheErr.Error()})
		}},
		{"SMTP", "/api/verification?email=reader@example.org", "", `"success":true`, SendEmailVerification},
		{"WeChat", "/api/oauth/wechat?code=private-test-code", "", public, WeChatAuth},
		{"Turnstile", "/api/verification?turnstile=private-test-code", "", "Turnstile verification failed", middleware.TurnstileCheck()},
		{"OIDC", "/api/custom-oauth-provider/discovery", fmt.Sprintf(`{"well_known_url":%q}`, server.URL+"/private-test-code"), "Unable to connect to OIDC server", FetchCustomOAuthDiscovery},
		{"Ollama stream", "/api/channel/ollama/pull/stream", `{"channel_id":1,"model_name":"demo"}`, public, OllamaPullModelStream},
		{"ratio sync", "/api/ratio_sync/fetch", fmt.Sprintf(`{"upstreams":[{"name":"local","base_url":%q}],"timeout":1}`, server.URL), public, FetchUpstreamRatios},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			method := http.MethodGet
			if tc.body != "" {
				method = http.MethodPost
			}
			c.Request = httptest.NewRequest(method, tc.path, strings.NewReader(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			tc.handler(c)
			if tc.name == "SMTP" {
				require.NoError(t, WaitForAccountEmails(t.Context()))
				assert.JSONEq(t, `{"success":true,"message":""}`, rec.Body.String())
			}
			body := rec.Body.String()
			assert.Contains(t, body, tc.want)
			assert.NotContains(t, body, host)
			assert.NotContains(t, body, port)
			assert.NotContains(t, body, "private-test-code")
			if tc.name == "Turnstile" {
				assert.True(t, c.IsAborted())
			}
		})
	}
}

func TestFetchCustomOAuthDiscoveryRespectsSSRFProtection(t *testing.T) {
	require.NoError(t, i18n.Init())
	service.InitHttpClient()

	discovery := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"issuer":"https://issuer.example","authorization_endpoint":"https://issuer.example/authorize"}`))
	}))
	t.Cleanup(discovery.Close)

	fetchSetting := system_setting.GetFetchSetting()
	saved := *fetchSetting
	t.Cleanup(func() { *fetchSetting = saved })
	_, port, err := net.SplitHostPort(strings.TrimPrefix(discovery.URL, "http://"))
	require.NoError(t, err)
	fetchSetting.AllowedPorts = []string{port}

	request := func() string {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/custom-oauth-provider/discovery",
			strings.NewReader(fmt.Sprintf(`{"well_known_url":%q}`, discovery.URL+"/.well-known/openid-configuration")))
		c.Request.Header.Set("Content-Type", "application/json")
		FetchCustomOAuthDiscovery(c)
		return rec.Body.String()
	}

	fetchSetting.EnableSSRFProtection = true
	fetchSetting.AllowPrivateIp = false
	assert.Contains(t, request(), "Unable to connect to OIDC server")

	fetchSetting.AllowPrivateIp = true
	body := request()
	assert.Contains(t, body, `"success":true`)
	assert.Contains(t, body, "issuer.example")
}

func TestStoredFailureHidesEndpointsInEveryRepresentation(t *testing.T) {
	const private = "dial tcp [fd00::7]:16379: i/o timeout"
	const public = "Network connection failed or server not responding"
	task := &model.Task{Status: model.TaskStatusFailure, FailReason: private}
	task.SetData(map[string]any{"error": map[string]any{"message": private}})
	projected := relay.TaskModel2Dto(task)
	assert.Equal(t, public, projected.FailReason)
	assert.Empty(t, projected.ResultURL)
	task.PrivateData.ResultURL = private
	assert.Empty(t, task.GetResultURL())
	assert.JSONEq(t, `{"error":{"message":"Network connection failed or server not responding"}}`, string(projected.Data))
	assert.Equal(t, private, task.FailReason)
	encoded := ` {"balance_detail":{"keys":{"0":{"error":"dial tcp \u0031\u0030.0.0.1:6379: i/o timeout"}}},"base_url":"http://10.0.0.1:6379","id":9007199254740993}`
	expected := ` {"balance_detail":{"keys":{"0":{"error":"Network connection failed or server not responding"}}},"base_url":"http://10.0.0.1:6379","id":9007199254740993}`
	assert.Equal(t, expected, common.PublicErrorFieldsJSON(encoded))
	assert.JSONEq(t, `{"error":{"message":"Network connection failed or server not responding","address":null,"port":null},"status":502}`,
		common.PublicErrorFieldsJSON(`{"error":{"message":"getaddrinfo ENOTFOUND redis.internal","address":"redis.internal","port":6379},"status":502}`))
	provider := types.WithOpenAIError(types.OpenAIError{Message: "Service unavailable", Code: "unavailable", Metadata: []byte(`{"cause":{"host":"redis.internal","port":6379}}`)}, http.StatusBadGateway)
	apiError := provider.ToOpenAIError()
	assert.Equal(t, public, apiError.Message)
	assert.Empty(t, apiError.Metadata)
	assert.Equal(t, public, provider.ToClaudeError().Message)
	domainErr := errors.New("model not found")
	assert.Same(t, domainErr, common.PublicError(domainErr))
}
