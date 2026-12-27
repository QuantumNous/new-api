package controller_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/router"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
	"gorm.io/gorm"
)

type oauth2ServerTestEnv struct {
	t           *testing.T
	router      *gin.Engine
	db          *gorm.DB
	user        *model.User
	identity    service.AuthIdentity
	accessToken string
	config      *system_setting.OAuth2ServerSettings
}

func setupOAuth2ServerTest(t *testing.T) *oauth2ServerTestEnv {
	t.Helper()
	require.NoError(t, i18n.Init())
	gin.SetMode(gin.TestMode)
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedis := common.RedisEnabled
	previousSecret := common.SessionSecret
	previousCritical := common.CriticalRateLimitEnable
	previousGlobalAPI := common.GlobalApiRateLimitEnable
	previousGlobalWeb := common.GlobalWebRateLimitEnable
	previousOptionMap := common.OptionMap
	previousServerAddress := system_setting.ServerAddress
	previousSQLitePath := common.SQLitePath
	previousSQLDSN, hadSQLDSN := os.LookupEnv("SQL_DSN")
	previousIsMaster := common.IsMasterNode
	previousTrustedURLs := common.SessionCookieTrustedURLs
	cfg := config.GlobalConfig.Get("oauth2_server").(*system_setting.OAuth2ServerSettings)
	require.NotNil(t, cfg)
	previousConfig := *cfg

	common.IsMasterNode = false
	common.SessionCookieTrustedURLs = nil
	common.SQLitePath = filepath.Join(t.TempDir(), "oauth2.db") + "?_pragma=busy_timeout(30000)&_pragma=journal_mode(WAL)&_txlock=immediate"
	require.NoError(t, os.Setenv("SQL_DSN", "local"))
	require.NoError(t, model.InitDB())
	db := model.DB
	model.LOG_DB = db
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}, &model.AuthFlow{}, &model.UserAccessToken{}, &model.AuditLog{}, &model.Token{}, &model.Option{}, &model.Log{}, &model.SystemTask{}))
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	common.SessionSecret = "oauth2-server-test-secret"
	common.CriticalRateLimitEnable = false
	common.GlobalApiRateLimitEnable = false
	common.GlobalWebRateLimitEnable = false
	common.OptionMap = make(map[string]string)
	system_setting.ServerAddress = "https://gateway.example"
	*cfg = system_setting.OAuth2ServerSettings{
		Issuer:                 "",
		DefaultTokenExpireDays: 30,
		AllowNeverExpire:       true,
		Clients:                system_setting.DefaultOAuth2ServerClientsJSON,
	}
	t.Cleanup(func() {
		*cfg = previousConfig
		system_setting.ServerAddress = previousServerAddress
		common.OptionMap = previousOptionMap
		common.GlobalWebRateLimitEnable = previousGlobalWeb
		common.GlobalApiRateLimitEnable = previousGlobalAPI
		common.CriticalRateLimitEnable = previousCritical
		common.SessionSecret = previousSecret
		common.RedisEnabled = previousRedis
		common.SetDatabaseTypes(previousMain, previousLog)
		common.SQLitePath = previousSQLitePath
		common.IsMasterNode = previousIsMaster
		common.SessionCookieTrustedURLs = previousTrustedURLs
		if hadSQLDSN {
			_ = os.Setenv("SQL_DSN", previousSQLDSN)
		} else {
			_ = os.Unsetenv("SQL_DSN")
		}
		model.DB, model.LOG_DB = previousDB, previousLogDB
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	require.NoError(t, model.EnsureLegacyAccessTokenRetireAt(time.Now().Unix()))
	model.InitOptionMap()

	user := &model.User{
		Username:    "oauth2-user",
		Password:    "placeholder",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AuthVersion: 1,
		Quota:       100000,
		AffCode:     "oauth2-user",
	}
	require.NoError(t, db.Create(user).Error)
	bundle, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "oauth2-test")
	require.NoError(t, err)
	identity, err := service.ParseAccessToken(bundle.AccessToken)
	require.NoError(t, err)

	engine := gin.New()
	router.SetOAuth2Router(engine)
	router.SetApiRouter(engine)
	return &oauth2ServerTestEnv{
		t:           t,
		router:      engine,
		db:          db,
		user:        user,
		identity:    identity,
		accessToken: bundle.AccessToken,
		config:      cfg,
	}
}

func (e *oauth2ServerTestEnv) apiRequest(method, target, body string, headers map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+e.accessToken)
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		if key == "Host" {
			request.Host = value
			continue
		}
		request.Header.Set(key, value)
	}
	request.RemoteAddr = "192.0.2.10:1234"
	response := httptest.NewRecorder()
	e.router.ServeHTTP(response, request)
	return response
}

func (e *oauth2ServerTestEnv) publicRequest(method, target, body, contentType string, headers map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	request.RemoteAddr = "192.0.2.11:1234"
	response := httptest.NewRecorder()
	e.router.ServeHTTP(response, request)
	return response
}

func decodeResponseMap(t *testing.T, response *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var result map[string]any
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result), response.Body.String())
	return result
}

func oauth2AuthorizeQuery(clientID, redirectURI, state, verifier string) string {
	values := url.Values{}
	values.Set("client_id", clientID)
	values.Set("redirect_uri", redirectURI)
	values.Set("response_type", "code")
	values.Set("code_challenge", oauth2.S256ChallengeFromVerifier(verifier))
	values.Set("code_challenge_method", "S256")
	values.Set("scope", "openid profile")
	if state != "" {
		values.Set("state", state)
	}
	return values.Encode()
}

func oauth2DecisionBody(clientID, redirectURI, state, verifier, decision string, tokenOptions map[string]any) string {
	body := map[string]any{
		"client_id":             clientID,
		"redirect_uri":          redirectURI,
		"response_type":         "code",
		"code_challenge":        oauth2.S256ChallengeFromVerifier(verifier),
		"code_challenge_method": "S256",
		"scope":                 "openid profile",
		"state":                 state,
		"decision":              decision,
	}
	if tokenOptions != nil {
		body["token"] = tokenOptions
	}
	encoded, _ := common.Marshal(body)
	return string(encoded)
}

func (e *oauth2ServerTestEnv) approveCode(redirectURI, state, verifier string, tokenOptions map[string]any) (string, string, string) {
	e.t.Helper()
	body := oauth2DecisionBody("opencode", redirectURI, state, verifier, "approve", tokenOptions)
	response := e.apiRequest(http.MethodPost, "/api/oauth2/authorize/decision", body, nil)
	require.Equal(e.t, http.StatusOK, response.Code, response.Body.String())
	result := decodeResponseMap(e.t, response)
	require.Equal(e.t, true, result["success"])
	data := result["data"].(map[string]any)
	redirectURL := data["redirect_url"].(string)
	parsed, err := url.Parse(redirectURL)
	require.NoError(e.t, err)
	query := parsed.Query()
	code := query.Get("code")
	require.NotEmpty(e.t, code)
	require.Equal(e.t, state, query.Get("state"))
	require.Equal(e.t, "https://gateway.example", query.Get("iss"))
	return code, redirectURL, verifier
}

func exchangeOAuth2Token(e *oauth2ServerTestEnv, body string, headers map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.publicRequest(http.MethodPost, "/oauth2/token", body, "application/x-www-form-urlencoded", headers)
}

func tokenForm(code, redirectURI, verifier, clientID string) string {
	values := url.Values{}
	values.Set("grant_type", "authorization_code")
	values.Set("code", code)
	values.Set("redirect_uri", redirectURI)
	values.Set("code_verifier", verifier)
	values.Set("client_id", clientID)
	return values.Encode()
}

func TestOAuth2ServerDiscoveryAndSettings(t *testing.T) {
	env := setupOAuth2ServerTest(t)

	t.Run("out-of-the-box discovery metadata and headers", func(t *testing.T) {
		assert.Empty(t, env.config.Issuer)
		assert.Equal(t, system_setting.DefaultOAuth2ServerClientsJSON, env.config.Clients)

		response := env.publicRequest(http.MethodGet, "/.well-known/oauth-authorization-server", "", "", nil)
		require.Equal(t, http.StatusOK, response.Code)
		assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
		assert.Equal(t, "no-cache", response.Header().Get("Pragma"))
		assert.Equal(t, "no-referrer", response.Header().Get("Referrer-Policy"))
		assert.Equal(t, "DENY", response.Header().Get("X-Frame-Options"))
		assert.Equal(t, "frame-ancestors 'none'", response.Header().Get("Content-Security-Policy"))
		assert.Equal(t, "nosniff", response.Header().Get("X-Content-Type-Options"))

		var metadata struct {
			Issuer                                     string   `json:"issuer"`
			AuthorizationEndpoint                      string   `json:"authorization_endpoint"`
			TokenEndpoint                              string   `json:"token_endpoint"`
			ResponseTypesSupported                     []string `json:"response_types_supported"`
			GrantTypesSupported                        []string `json:"grant_types_supported"`
			CodeChallengeMethodsSupported              []string `json:"code_challenge_methods_supported"`
			TokenEndpointAuthMethodsSupported          []string `json:"token_endpoint_auth_methods_supported"`
			AuthorizationResponseIssParameterSupported bool     `json:"authorization_response_iss_parameter_supported"`
			ScopesSupported                            []string `json:"scopes_supported"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &metadata))
		assert.Equal(t, "https://gateway.example", metadata.Issuer)
		assert.Equal(t, "https://gateway.example/oauth2/authorize", metadata.AuthorizationEndpoint)
		assert.Equal(t, "https://gateway.example/oauth2/token", metadata.TokenEndpoint)
		assert.Equal(t, []string{"code"}, metadata.ResponseTypesSupported)
		assert.Equal(t, []string{"authorization_code"}, metadata.GrantTypesSupported)
		assert.Equal(t, []string{"S256"}, metadata.CodeChallengeMethodsSupported)
		assert.Equal(t, []string{"none"}, metadata.TokenEndpointAuthMethodsSupported)
		assert.True(t, metadata.AuthorizationResponseIssParameterSupported)
		assert.Equal(t, []string{"email", "openid", "profile"}, metadata.ScopesSupported)

		redirectURI := "http://127.0.0.1:54321/callback"
		verifier := oauth2.GenerateVerifier()
		response = env.apiRequest(http.MethodGet, "/api/oauth2/authorize?"+oauth2AuthorizeQuery("opencode", redirectURI, "state-default", verifier), "", nil)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		result := decodeResponseMap(t, response)
		assert.Equal(t, true, result["success"])
		data := result["data"].(map[string]any)
		clientInfo := data["client"].(map[string]any)
		assert.Equal(t, "opencode", clientInfo["id"])
	})

	t.Run("openid configuration is always 404", func(t *testing.T) {
		response := env.publicRequest(http.MethodGet, "/.well-known/openid-configuration", "", "", nil)
		require.Equal(t, http.StatusNotFound, response.Code)
		var body map[string]any
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
		assert.Equal(t, "not_found", body["error"])
	})

	t.Run("invalid config is unavailable on discovery, authorize and token", func(t *testing.T) {
		previousServerAddress := system_setting.ServerAddress
		t.Cleanup(func() {
			system_setting.ServerAddress = previousServerAddress
			env.config.Issuer = ""
			env.config.Clients = system_setting.DefaultOAuth2ServerClientsJSON
		})
		redirectURI := "http://127.0.0.1:54321/callback"
		verifier := oauth2.GenerateVerifier()
		authorizeTarget := "/api/oauth2/authorize?" + oauth2AuthorizeQuery("opencode", redirectURI, "state-invalid-config", verifier)
		tokenBody := tokenForm("invalid-code", redirectURI, verifier, "opencode")
		assertUnavailable := func(name string) {
			t.Helper()
			discovery := env.publicRequest(http.MethodGet, "/.well-known/oauth-authorization-server", "", "", nil)
			require.Equal(t, http.StatusNotFound, discovery.Code, name)
			assert.JSONEq(t, `{"error":"not_found"}`, discovery.Body.String(), name)

			authorize := env.apiRequest(http.MethodGet, authorizeTarget, "", nil)
			require.Equal(t, http.StatusBadRequest, authorize.Code, name)
			authorizeResult := decodeResponseMap(t, authorize)
			assert.Equal(t, false, authorizeResult["success"], name)
			assert.Equal(t, "OAuth2 authorization server is not configured.", authorizeResult["message"], name)
			assert.Equal(t, "OAuth2 authorization server is not configured.", authorizeResult["message_key"], name)

			token := exchangeOAuth2Token(env, tokenBody, nil)
			require.Equal(t, http.StatusBadRequest, token.Code, name)
			tokenResult := decodeResponseMap(t, token)
			assert.Equal(t, "invalid_request", tokenResult["error"], name)
			assert.Equal(t, "OAuth2 authorization server is not configured.", tokenResult["error_description"], name)
		}

		env.config.Issuer = ""
		system_setting.ServerAddress = ""
		assertUnavailable("empty issuer")

		system_setting.ServerAddress = previousServerAddress
		env.config.Issuer = "http://192.168.1.10:3000"
		assertUnavailable("invalid http issuer")

		env.config.Issuer = ""
		env.config.Clients = "[]"
		assertUnavailable("empty clients")
	})

	t.Run("issuer validation", func(t *testing.T) {
		previous := system_setting.ServerAddress
		t.Cleanup(func() { system_setting.ServerAddress = previous })
		system_setting.ServerAddress = " https://issuer.example/ "
		resolved, err := system_setting.ResolveOAuth2Issuer("")
		require.NoError(t, err)
		assert.Equal(t, "https://issuer.example", resolved)

		_, err = system_setting.ResolveOAuth2Issuer(" https://issuer.example/path/ ")
		assert.EqualError(t, err, "OAuth2 issuer URL must not contain a path")

		for _, canonical := range []struct {
			raw  string
			want string
		}{
			{"https://Gateway.Example:443/", "https://gateway.example"},
			{"http://LOCALHOST:80", "http://localhost"},
			{"http://[::1]:18432/", "http://[::1]:18432"},
			{"https://Gateway.Example:8443/", "https://gateway.example:8443"},
			{"https://[2001:DB8::1]:443", "https://[2001:db8::1]"},
		} {
			resolved, err = system_setting.ResolveOAuth2Issuer(canonical.raw)
			require.NoError(t, err, canonical.raw)
			assert.Equal(t, canonical.want, resolved, canonical.raw)
		}

		for _, invalid := range []string{
			"http://example.com",
			"ftp://example.com",
			"https://user:pass@example.com",
			"https://example.com?x=1",
			"https://example.com#frag",
			"https://example.com:",
			"https://example.com/path",
		} {
			_, err = system_setting.ResolveOAuth2Issuer(invalid)
			assert.Error(t, err, invalid)
		}
		_, err = system_setting.ResolveOAuth2Issuer("http://localhost:3000/")
		require.NoError(t, err)
		_, err = system_setting.ResolveOAuth2Issuer("http://127.0.0.1:3000")
		require.NoError(t, err)
		_, err = system_setting.ResolveOAuth2Issuer("http://[::1]:3000")
		require.NoError(t, err)
		system_setting.ServerAddress = ""
		_, err = system_setting.ResolveOAuth2Issuer("")
		assert.Error(t, err)
	})

	t.Run("client JSON validation", func(t *testing.T) {
		clients, err := system_setting.ValidateOAuth2ClientsJSON(system_setting.DefaultOAuth2ServerClientsJSON)
		require.NoError(t, err)
		require.Len(t, clients, 1)
		assert.Equal(t, "opencode", clients[0].ClientID)
		assert.True(t, clients[0].Public)
		assert.True(t, clients[0].LoopbackAnyPort)

		invalidCases := []string{
			`not-json`,
			`{}`,
			`null`,
			`[{"client_id":"bad id","name":"X","public":true,"redirect_uris":["https://example.com/cb"],"scopes":["openid"]}]`,
			`[{"client_id":"dup","name":"A","public":true,"redirect_uris":["https://example.com/cb"],"scopes":["openid"]},{"client_id":"dup","name":"B","public":true,"redirect_uris":["https://example.com/cb"],"scopes":["openid"]}]`,
			`[{"client_id":"a","name":"","public":true,"redirect_uris":["https://example.com/cb"],"scopes":["openid"]}]`,
			`[{"client_id":"a","name":"A","public":false,"redirect_uris":["https://example.com/cb"],"scopes":["openid"]}]`,
			`[{"client_id":"a","name":"A","public":true,"redirect_uris":[],"scopes":["openid"]}]`,
			`[{"client_id":"a","name":"A","public":true,"redirect_uris":["https://example.com/*"],"scopes":["openid"]}]`,
			`[{"client_id":"a","name":"A","public":true,"redirect_uris":["http://example.com/cb"],"loopback_any_port":false,"scopes":["openid"]}]`,
			`[{"client_id":"a","name":"A","public":true,"redirect_uris":["https://127.0.0.1/cb"],"loopback_any_port":true,"scopes":["openid"]}]`,
			`[{"client_id":"a","name":"A","public":true,"redirect_uris":["https://example.com/cb"],"scopes":[]}]`,
			`[{"client_id":"a","name":"A","public":true,"redirect_uris":["https://example.com/cb"],"scopes":["open id"]}]`,
			`[{"client_id":"a","name":"A","public":true,"redirect_uris":["https://example.com/cb"],"scopes":[" "]}]`,
		}
		for _, raw := range invalidCases {
			_, err := system_setting.ValidateOAuth2ClientsJSON(raw)
			assert.Error(t, err, raw)
		}
	})

	t.Run("option validation and runtime config keys", func(t *testing.T) {
		update := func(key string, value any) (*httptest.ResponseRecorder, map[string]any) {
			payload, err := common.Marshal(map[string]any{"key": key, "value": value})
			require.NoError(t, err)
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPut, "/api/option/", strings.NewReader(string(payload)))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set("id", env.user.Id)
			c.Set("role", env.user.Role)
			c.Set("username", env.user.Username)
			controller.UpdateOption(c)
			var result map[string]any
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &result))
			return recorder, result
		}

		_, result := update("oauth2_server.issuer", "http://example.com")
		assert.Equal(t, false, result["success"])
		assert.Equal(t, "OAuth2 issuer URL must use HTTPS unless it points to localhost", result["message"])
		assert.Equal(t, "OAuth2 issuer URL must use HTTPS unless it points to localhost", result["message_key"])
		assert.Empty(t, env.config.Issuer)

		_, result = update("oauth2_server.issuer", "https://issuer.example/")
		assert.Equal(t, true, result["success"])
		assert.Equal(t, "https://issuer.example/", env.config.Issuer)
		assert.Equal(t, "https://issuer.example/", common.OptionMap["oauth2_server.issuer"])

		for _, invalidDays := range []any{-1, 3651, "3.5"} {
			_, result = update("oauth2_server.default_token_expire_days", invalidDays)
			assert.Equal(t, false, result["success"], fmt.Sprint(invalidDays))
		}
		_, result = update("oauth2_server.default_token_expire_days", 0)
		assert.Equal(t, true, result["success"])
		assert.Equal(t, 0, env.config.DefaultTokenExpireDays)

		_, result = update("oauth2_server.allow_never_expire", "maybe")
		assert.Equal(t, false, result["success"])
		_, result = update("oauth2_server.allow_never_expire", false)
		assert.Equal(t, true, result["success"])
		assert.False(t, env.config.AllowNeverExpire)

		_, result = update("oauth2_server.clients", `[{"client_id":"a","name":"A","public":true,"redirect_uris":["https://example.com/*"],"scopes":["openid"]}]`)
		assert.Equal(t, false, result["success"])

		_, result = update("oauth2_server.clients", system_setting.DefaultOAuth2ServerClientsJSON)
		assert.Equal(t, true, result["success"])

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/option/", nil)
		controller.GetOptions(c)
		var optionsResponse struct {
			Success bool `json:"success"`
			Data    []struct {
				Key   string `json:"key"`
				Value string `json:"value"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &optionsResponse))
		require.True(t, optionsResponse.Success)
		exposed := make(map[string]string, len(optionsResponse.Data))
		for _, option := range optionsResponse.Data {
			exposed[option.Key] = option.Value
		}
		for _, key := range []string{"oauth2_server.issuer", "oauth2_server.default_token_expire_days", "oauth2_server.allow_never_expire", "oauth2_server.clients"} {
			assert.Contains(t, exposed, key, key)
		}
		assert.Equal(t, "https://issuer.example/", exposed["oauth2_server.issuer"])
		assert.Equal(t, "0", exposed["oauth2_server.default_token_expire_days"])
		assert.Equal(t, "false", exposed["oauth2_server.allow_never_expire"])
		assert.Equal(t, system_setting.DefaultOAuth2ServerClientsJSON, exposed["oauth2_server.clients"])
	})
}

func TestOAuth2ServerAuthorizeAndConsent(t *testing.T) {
	env := setupOAuth2ServerTest(t)
	redirectURI := "http://127.0.0.1:54321/callback"
	verifier := oauth2.GenerateVerifier()
	state := "state-123"

	t.Run("authorize info and defaults", func(t *testing.T) {
		response := env.apiRequest(http.MethodGet, "/api/oauth2/authorize?"+oauth2AuthorizeQuery("opencode", redirectURI, state, verifier), "", nil)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var body struct {
			Success bool `json:"success"`
			Data    struct {
				Client      map[string]string `json:"client"`
				RedirectURI string            `json:"redirect_uri"`
				Scopes      []string          `json:"scopes"`
				State       string            `json:"state"`
				Defaults    struct {
					TokenName         string `json:"token_name"`
					TokenGroup        string `json:"token_group"`
					DefaultExpireDays int    `json:"default_expire_days"`
					AllowNeverExpire  bool   `json:"allow_never_expire"`
				} `json:"defaults"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
		require.True(t, body.Success)
		assert.Equal(t, "opencode", body.Data.Client["id"])
		assert.Equal(t, "OpenCode", body.Data.Client["name"])
		assert.Equal(t, redirectURI, body.Data.RedirectURI)
		assert.Equal(t, []string{"openid", "profile"}, body.Data.Scopes)
		assert.Equal(t, state, body.Data.State)
		assert.Equal(t, "OpenCode", body.Data.Defaults.TokenName)
		assert.Equal(t, "", body.Data.Defaults.TokenGroup)
		assert.Equal(t, 30, body.Data.Defaults.DefaultExpireDays)
		assert.True(t, body.Data.Defaults.AllowNeverExpire)
		assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
		assert.Equal(t, "no-referrer", response.Header().Get("Referrer-Policy"))
		assert.Equal(t, "nosniff", response.Header().Get("X-Content-Type-Options"))
		assert.Equal(t, "frame-ancestors 'none'", response.Header().Get("Content-Security-Policy"))
	})

	t.Run("default scope and never-expire fallback", func(t *testing.T) {
		values := url.Values{}
		values.Set("client_id", "opencode")
		values.Set("redirect_uri", redirectURI)
		values.Set("response_type", "code")
		values.Set("code_challenge", oauth2.S256ChallengeFromVerifier(verifier))
		values.Set("code_challenge_method", "S256")
		response := env.apiRequest(http.MethodGet, "/api/oauth2/authorize?"+values.Encode(), "", nil)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var body struct {
			Data struct {
				Scopes []string `json:"scopes"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
		assert.Equal(t, []string{"openid"}, body.Data.Scopes)

		env.config.AllowNeverExpire = false
		env.config.DefaultTokenExpireDays = 0
		response = env.apiRequest(http.MethodGet, "/api/oauth2/authorize?"+oauth2AuthorizeQuery("opencode", redirectURI, state, verifier), "", nil)
		require.Equal(t, http.StatusOK, response.Code)
		var defaults struct {
			Data struct {
				Defaults struct {
					DefaultExpireDays int  `json:"default_expire_days"`
					AllowNeverExpire  bool `json:"allow_never_expire"`
				} `json:"defaults"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &defaults))
		assert.Equal(t, 30, defaults.Data.Defaults.DefaultExpireDays)
		assert.False(t, defaults.Data.Defaults.AllowNeverExpire)
		env.config.AllowNeverExpire = true
		env.config.DefaultTokenExpireDays = 30
	})

	t.Run("non-redirectable validation errors have no redirect_url", func(t *testing.T) {
		invalidRedirects := []string{
			"http://127.0.0.1:54321/other",
			"https://127.0.0.1:54321/callback",
			"http://evil.example:54321/callback",
			"http://127.0.0.1:70000/callback",
			"http://127.0.0.1:0/callback",
		}
		for _, target := range invalidRedirects {
			response := env.apiRequest(http.MethodGet, "/api/oauth2/authorize?"+oauth2AuthorizeQuery("opencode", target, state, verifier), "", nil)
			require.Equal(t, http.StatusBadRequest, response.Code, target)
			assert.NotContains(t, response.Body.String(), "redirect_url", target)
		}
		response := env.apiRequest(http.MethodGet, "/api/oauth2/authorize?"+oauth2AuthorizeQuery("unknown-client", redirectURI, state, verifier), "", nil)
		require.Equal(t, http.StatusBadRequest, response.Code)
		assert.NotContains(t, response.Body.String(), "redirect_url")
	})

	t.Run("duplicate query parameter rejected", func(t *testing.T) {
		query := oauth2AuthorizeQuery("opencode", redirectURI, state, verifier) + "&client_id=bib"
		response := env.apiRequest(http.MethodGet, "/api/oauth2/authorize?"+query, "", nil)
		require.Equal(t, http.StatusBadRequest, response.Code)
		assert.NotContains(t, response.Body.String(), "redirect_url")
	})

	t.Run("redirectable PKCE, response_type and scope errors", func(t *testing.T) {
		values := url.Values{}
		values.Set("client_id", "opencode")
		values.Set("redirect_uri", redirectURI)
		values.Set("response_type", "code")
		values.Set("code_challenge", oauth2.S256ChallengeFromVerifier(verifier))
		values.Set("code_challenge_method", "plain")
		values.Set("state", state)
		response := env.apiRequest(http.MethodGet, "/api/oauth2/authorize?"+values.Encode(), "", nil)
		require.Equal(t, http.StatusBadRequest, response.Code)
		result := decodeResponseMap(t, response)
		require.Equal(t, false, result["success"])
		data := result["data"].(map[string]any)
		redirectURL := data["redirect_url"].(string)
		parsed, err := url.Parse(redirectURL)
		require.NoError(t, err)
		assert.Equal(t, "invalid_request", parsed.Query().Get("error"))
		assert.Equal(t, "PKCE code_challenge_method must be S256.", parsed.Query().Get("error_description"))
		assert.Equal(t, state, parsed.Query().Get("state"))
		assert.Equal(t, "https://gateway.example", parsed.Query().Get("iss"))

		for _, testCase := range []struct {
			name         string
			responseType string
			scope        string
			challenge    string
			wantError    string
		}{
			{"response_type", "token", "openid", oauth2.S256ChallengeFromVerifier(verifier), "unsupported_response_type"},
			{"scope", "code", "openid unknown", oauth2.S256ChallengeFromVerifier(verifier), "invalid_scope"},
			{"challenge", "code", "openid", "short", "invalid_request"},
		} {
			values := url.Values{}
			values.Set("client_id", "opencode")
			values.Set("redirect_uri", redirectURI)
			values.Set("response_type", testCase.responseType)
			values.Set("code_challenge", testCase.challenge)
			values.Set("code_challenge_method", "S256")
			values.Set("scope", testCase.scope)
			values.Set("state", state)
			response := env.apiRequest(http.MethodGet, "/api/oauth2/authorize?"+values.Encode(), "", nil)
			require.Equal(t, http.StatusBadRequest, response.Code, testCase.name)
			result := decodeResponseMap(t, response)
			data := result["data"].(map[string]any)
			parsed, err := url.Parse(data["redirect_url"].(string))
			require.NoError(t, err)
			assert.Equal(t, testCase.wantError, parsed.Query().Get("error"), testCase.name)
			assert.Equal(t, state, parsed.Query().Get("state"), testCase.name)
			assert.Equal(t, "https://gateway.example", parsed.Query().Get("iss"), testCase.name)
		}
	})

	t.Run("PAT cannot approve or read consent", func(t *testing.T) {
		suffix, err := common.GenerateRandomCharsKey(43)
		require.NoError(t, err)
		rawPAT := model.AccessTokenPrefix + suffix
		pat := &model.UserAccessToken{Name: "oauth2-pat", TokenHash: model.AccessTokenFingerprint(rawPAT), TokenHint: model.AccessTokenHint(rawPAT)}
		require.NoError(t, pat.SetScopes([]string{"profile:read"}))
		require.NoError(t, model.CreateUserAccessToken(env.user.Id, pat, service.AccessTokenMaxPerUser))

		response := env.apiRequest(http.MethodGet, "/api/oauth2/authorize?"+oauth2AuthorizeQuery("opencode", redirectURI, state, verifier), "", map[string]string{"Authorization": "Bearer " + rawPAT})
		require.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
		result := decodeResponseMap(t, response)
		assert.Equal(t, "AUTH_SESSION_REQUIRED", result["code"])
		assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))

		body := oauth2DecisionBody("opencode", redirectURI, state, verifier, "approve", map[string]any{"name": "PAT"})
		response = env.apiRequest(http.MethodPost, "/api/oauth2/authorize/decision", body, map[string]string{"Authorization": "Bearer " + rawPAT})
		require.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
		result = decodeResponseMap(t, response)
		assert.Equal(t, "AUTH_SESSION_REQUIRED", result["code"])
	})

	t.Run("deny and origin checks", func(t *testing.T) {
		body := oauth2DecisionBody("opencode", redirectURI, state, verifier, "deny", nil)
		response := env.apiRequest(http.MethodPost, "/api/oauth2/authorize/decision", body, map[string]string{"Origin": "https://evil.example"})
		require.Equal(t, http.StatusForbidden, response.Code)
		result := decodeResponseMap(t, response)
		assert.Equal(t, "AUTH_ORIGIN_FORBIDDEN", result["code"])

		response = env.apiRequest(http.MethodPost, "/api/oauth2/authorize/decision", body, map[string]string{"Host": "evil.example", "Origin": "http://evil.example"})
		require.Equal(t, http.StatusForbidden, response.Code)
		result = decodeResponseMap(t, response)
		assert.Equal(t, "AUTH_ORIGIN_FORBIDDEN", result["code"])

		response = env.apiRequest(http.MethodPost, "/api/oauth2/authorize/decision", body, map[string]string{"Sec-Fetch-Site": "cross-site"})
		require.Equal(t, http.StatusForbidden, response.Code)
		result = decodeResponseMap(t, response)
		assert.Equal(t, "AUTH_ORIGIN_FORBIDDEN", result["code"])

		response = env.apiRequest(http.MethodPost, "/api/oauth2/authorize/decision", body, map[string]string{"Origin": "https://gateway.example", "Sec-Fetch-Site": "same-origin"})
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		result = decodeResponseMap(t, response)
		require.Equal(t, true, result["success"])
		data := result["data"].(map[string]any)
		parsed, err := url.Parse(data["redirect_url"].(string))
		require.NoError(t, err)
		assert.Equal(t, "access_denied", parsed.Query().Get("error"))
		assert.Equal(t, "The user denied the request.", parsed.Query().Get("error_description"))
		assert.Equal(t, state, parsed.Query().Get("state"))
		assert.Equal(t, "https://gateway.example", parsed.Query().Get("iss"))

		t.Setenv("FRONTEND_BASE_URL", "https://frontend.example/")
		for _, fetchSite := range []string{"same-origin", "same-site"} {
			response = env.apiRequest(http.MethodPost, "/api/oauth2/authorize/decision", body, map[string]string{"Origin": "https://frontend.example", "Sec-Fetch-Site": fetchSite})
			require.Equal(t, http.StatusOK, response.Code, fetchSite+": "+response.Body.String())
		}

		previousTrusted := common.SessionCookieTrustedURLs
		t.Cleanup(func() { common.SessionCookieTrustedURLs = previousTrusted })
		common.SessionCookieTrustedURLs = []string{"https://trusted.example"}
		response = env.apiRequest(http.MethodPost, "/api/oauth2/authorize/decision", body, map[string]string{"Origin": "https://trusted.example", "Sec-Fetch-Site": "same-site"})
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())

		response = env.apiRequest(http.MethodPost, "/api/oauth2/authorize/decision", body, map[string]string{"Origin": "https://unlisted.example", "Sec-Fetch-Site": "same-site"})
		require.Equal(t, http.StatusForbidden, response.Code)
		result = decodeResponseMap(t, response)
		assert.Equal(t, "AUTH_ORIGIN_FORBIDDEN", result["code"])
	})

	t.Run("existing redirect query preserved and approval token options validated", func(t *testing.T) {
		env.config.Clients = `[{"client_id":"desktop","name":"Desktop","public":true,"redirect_uris":["https://client.example/callback?app=1"],"loopback_any_port":false,"scopes":["openid","profile"]}]`
		t.Cleanup(func() { env.config.Clients = system_setting.DefaultOAuth2ServerClientsJSON })
		desktopRedirect := "https://client.example/callback?app=1"
		query := url.Values{}
		query.Set("client_id", "desktop")
		query.Set("redirect_uri", desktopRedirect)
		query.Set("response_type", "code")
		query.Set("code_challenge", oauth2.S256ChallengeFromVerifier(verifier))
		query.Set("code_challenge_method", "S256")
		query.Set("state", state)
		response := env.apiRequest(http.MethodGet, "/api/oauth2/authorize?"+query.Encode(), "", nil)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())

		body := oauth2DecisionBody("desktop", desktopRedirect, state, verifier, "deny", nil)
		response = env.apiRequest(http.MethodPost, "/api/oauth2/authorize/decision", body, nil)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		result := decodeResponseMap(t, response)
		data := result["data"].(map[string]any)
		parsed, err := url.Parse(data["redirect_url"].(string))
		require.NoError(t, err)
		assert.Equal(t, "1", parsed.Query().Get("app"))
		assert.Equal(t, "access_denied", parsed.Query().Get("error"))

		env.config.Clients = system_setting.DefaultOAuth2ServerClientsJSON
		invalidDecision := oauth2DecisionBody("opencode", redirectURI, state, verifier, "other", nil)
		response = env.apiRequest(http.MethodPost, "/api/oauth2/authorize/decision", invalidDecision, nil)
		require.Equal(t, http.StatusBadRequest, response.Code)
		result = decodeResponseMap(t, response)
		assert.Equal(t, "Invalid authorization decision", result["message"])

		response = env.apiRequest(http.MethodPost, "/api/oauth2/authorize/decision", oauth2DecisionBody("opencode", redirectURI, state, verifier, "approve", map[string]any{"group": "auto"}), nil)
		require.Equal(t, http.StatusBadRequest, response.Code)
		response = env.apiRequest(http.MethodPost, "/api/oauth2/authorize/decision", oauth2DecisionBody("opencode", redirectURI, state, verifier, "approve", map[string]any{"group": "missing"}), nil)
		require.Equal(t, http.StatusBadRequest, response.Code)
		response = env.apiRequest(http.MethodPost, "/api/oauth2/authorize/decision", oauth2DecisionBody("opencode", redirectURI, state, verifier, "approve", map[string]any{"name": strings.Repeat("n", 51)}), nil)
		require.Equal(t, http.StatusBadRequest, response.Code)

		env.config.AllowNeverExpire = false
		response = env.apiRequest(http.MethodPost, "/api/oauth2/authorize/decision", oauth2DecisionBody("opencode", redirectURI, state, verifier, "approve", map[string]any{"expired_time": int64(-1)}), nil)
		require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
		result = decodeResponseMap(t, response)
		assert.Equal(t, "Never-expiring tokens are disabled", result["message"])
		env.config.AllowNeverExpire = true
	})

	t.Run("oversized decision body rejected", func(t *testing.T) {
		oversized := oauth2DecisionBody("opencode", redirectURI, state, verifier, "deny", nil) + strings.Repeat(" ", 16*1024)
		response := env.apiRequest(http.MethodPost, "/api/oauth2/authorize/decision", oversized, nil)
		require.Equal(t, http.StatusRequestEntityTooLarge, response.Code, response.Body.String())
		result := decodeResponseMap(t, response)
		assert.Equal(t, false, result["success"])
		assert.Equal(t, "Request body is too large.", result["message"])
		assert.Equal(t, "Request body is too large.", result["message_key"])
	})

	t.Run("fallback client name truncated to 50 runes", func(t *testing.T) {
		longName := strings.Repeat("界", 60)
		clientsJSON, err := common.Marshal([]system_setting.OAuth2ServerClient{{
			ClientID:     "long-name-client",
			Name:         longName,
			Public:       true,
			RedirectURIs: []string{"https://client.example/callback"},
			Scopes:       []string{"openid", "profile"},
		}})
		require.NoError(t, err)
		env.config.Clients = string(clientsJSON)
		t.Cleanup(func() { env.config.Clients = system_setting.DefaultOAuth2ServerClientsJSON })

		clientRedirect := "https://client.example/callback"
		longVerifier := oauth2.GenerateVerifier()
		body := oauth2DecisionBody("long-name-client", clientRedirect, state, longVerifier, "approve", nil)
		response := env.apiRequest(http.MethodPost, "/api/oauth2/authorize/decision", body, nil)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		result := decodeResponseMap(t, response)
		data := result["data"].(map[string]any)
		parsed, err := url.Parse(data["redirect_url"].(string))
		require.NoError(t, err)
		code := parsed.Query().Get("code")
		require.NotEmpty(t, code)

		response = exchangeOAuth2Token(env, tokenForm(code, clientRedirect, longVerifier, "long-name-client"), nil)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var tokenResponse struct {
			AccessToken string `json:"access_token"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &tokenResponse))
		token, err := model.GetTokenByKey(strings.TrimPrefix(tokenResponse.AccessToken, "sk-"), true)
		require.NoError(t, err)
		assert.Equal(t, string([]rune(longName)[:50]), token.Name)
		assert.Len(t, []rune(token.Name), 50)
	})
}

func TestOAuth2ServerTokenFlowAndSecurity(t *testing.T) {
	env := setupOAuth2ServerTest(t)
	redirectURI := "http://127.0.0.1:54321/callback"
	state := "state-token"
	visitedCodes := []string{}
	visitedVerifiers := []string{}
	visitedTokens := []string{}

	t.Run("happy path issues usable relay key", func(t *testing.T) {
		verifier := oauth2.GenerateVerifier()
		expiresAt := time.Now().Unix() + 3600
		code, _, _ := env.approveCode(redirectURI, state, verifier, map[string]any{
			"name":         "CLI key",
			"group":        "vip",
			"expired_time": expiresAt,
		})
		visitedCodes = append(visitedCodes, code)
		visitedVerifiers = append(visitedVerifiers, verifier)
		response := exchangeOAuth2Token(env, tokenForm(code, redirectURI, verifier, "opencode"), nil)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
		var tokenResponse struct {
			AccessToken string `json:"access_token"`
			TokenType   string `json:"token_type"`
			Scope       string `json:"scope"`
			ExpiresIn   *int64 `json:"expires_in"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &tokenResponse))
		require.True(t, strings.HasPrefix(tokenResponse.AccessToken, "sk-"))
		assert.Equal(t, "Bearer", tokenResponse.TokenType)
		assert.Equal(t, "openid profile", tokenResponse.Scope)
		require.NotNil(t, tokenResponse.ExpiresIn)
		assert.Greater(t, *tokenResponse.ExpiresIn, int64(0))
		visitedTokens = append(visitedTokens, tokenResponse.AccessToken)

		key := strings.TrimPrefix(tokenResponse.AccessToken, "sk-")
		token, err := model.GetTokenByKey(key, true)
		require.NoError(t, err)
		assert.Equal(t, env.user.Id, token.UserId)
		assert.Equal(t, "CLI key", token.Name)
		assert.Equal(t, "vip", token.Group)
		assert.Equal(t, expiresAt, token.ExpiredTime)
		assert.True(t, token.UnlimitedQuota)
		assert.Zero(t, token.RemainQuota)
		assert.Equal(t, common.TokenStatusEnabled, token.Status)
		assert.True(t, token.AllowUserQuotaQuery)

		authEngine := gin.New()
		authEngine.GET("/v1/models", middleware.TokenAuth(), func(c *gin.Context) { c.Status(http.StatusOK) })
		request := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
		request.Header.Set("Authorization", "Bearer "+tokenResponse.AccessToken)
		recorder := httptest.NewRecorder()
		authEngine.ServeHTTP(recorder, request)
		assert.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	})

	t.Run("never-expiring token omits expires_in", func(t *testing.T) {
		verifier := oauth2.GenerateVerifier()
		code, _, _ := env.approveCode(redirectURI, state, verifier, map[string]any{
			"name":         "Never key",
			"expired_time": int64(-1),
		})
		visitedCodes = append(visitedCodes, code)
		visitedVerifiers = append(visitedVerifiers, verifier)
		response := exchangeOAuth2Token(env, tokenForm(code, redirectURI, verifier, "opencode"), nil)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var tokenResponse map[string]any
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &tokenResponse))
		_, hasExpiresIn := tokenResponse["expires_in"]
		assert.False(t, hasExpiresIn)
		accessToken := tokenResponse["access_token"].(string)
		visitedTokens = append(visitedTokens, accessToken)
		token, err := model.GetTokenByKey(strings.TrimPrefix(accessToken, "sk-"), true)
		require.NoError(t, err)
		assert.EqualValues(t, -1, token.ExpiredTime)
	})

	t.Run("wrong verifier burns code", func(t *testing.T) {
		verifier := oauth2.GenerateVerifier()
		code, _, _ := env.approveCode(redirectURI, state, verifier, map[string]any{"name": "Burn key"})
		visitedCodes = append(visitedCodes, code)
		visitedVerifiers = append(visitedVerifiers, verifier)
		wrongVerifier := strings.Repeat("A", 43)
		response := exchangeOAuth2Token(env, tokenForm(code, redirectURI, wrongVerifier, "opencode"), nil)
		require.Equal(t, http.StatusBadRequest, response.Code)
		result := decodeResponseMap(t, response)
		assert.Equal(t, "invalid_grant", result["error"])
		assert.Equal(t, "The authorization code is invalid, expired, or has already been used.", result["error_description"])

		response = exchangeOAuth2Token(env, tokenForm(code, redirectURI, verifier, "opencode"), nil)
		require.Equal(t, http.StatusBadRequest, response.Code)
		result = decodeResponseMap(t, response)
		assert.Equal(t, "invalid_grant", result["error"])
	})

	t.Run("replay revokes issued token", func(t *testing.T) {
		verifier := oauth2.GenerateVerifier()
		code, _, _ := env.approveCode(redirectURI, state, verifier, map[string]any{"name": "Replay key"})
		visitedCodes = append(visitedCodes, code)
		visitedVerifiers = append(visitedVerifiers, verifier)
		response := exchangeOAuth2Token(env, tokenForm(code, redirectURI, verifier, "opencode"), nil)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var tokenResponse struct {
			AccessToken string `json:"access_token"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &tokenResponse))
		visitedTokens = append(visitedTokens, tokenResponse.AccessToken)
		token, err := model.GetTokenByKey(strings.TrimPrefix(tokenResponse.AccessToken, "sk-"), true)
		require.NoError(t, err)
		require.Equal(t, common.TokenStatusEnabled, token.Status)

		response = exchangeOAuth2Token(env, tokenForm(code, redirectURI, verifier, "opencode"), nil)
		require.Equal(t, http.StatusBadRequest, response.Code)
		result := decodeResponseMap(t, response)
		assert.Equal(t, "invalid_grant", result["error"])
		token, err = model.GetTokenById(token.Id)
		require.NoError(t, err)
		assert.Equal(t, common.TokenStatusDisabled, token.Status)
		var replayAudit model.AuditLog
		require.NoError(t, env.db.Where("action = ?", "oauth2.code_replay_detected").First(&replayAudit).Error)
		assert.Equal(t, http.StatusBadRequest, replayAudit.Status)
	})

	t.Run("token endpoint request validation and failures", func(t *testing.T) {
		// Wrong redirect_uri burns the code and fails.
		verifier := oauth2.GenerateVerifier()
		code, _, _ := env.approveCode(redirectURI, state, verifier, map[string]any{"name": "Redirect key"})
		visitedCodes = append(visitedCodes, code)
		response := exchangeOAuth2Token(env, tokenForm(code, "http://127.0.0.1:54321/other", verifier, "opencode"), nil)
		require.Equal(t, http.StatusBadRequest, response.Code)
		assert.Equal(t, "invalid_grant", decodeResponseMap(t, response)["error"])
		response = exchangeOAuth2Token(env, tokenForm(code, redirectURI, verifier, "opencode"), nil)
		require.Equal(t, http.StatusBadRequest, response.Code)
		assert.Equal(t, "invalid_grant", decodeResponseMap(t, response)["error"])

		// Unknown client, client_secret, Basic auth, duplicate form, wrong content type.
		verifier = oauth2.GenerateVerifier()
		code, _, _ = env.approveCode(redirectURI, state, verifier, map[string]any{"name": "Client validation key"})
		visitedCodes = append(visitedCodes, code)
		response = exchangeOAuth2Token(env, tokenForm(code, redirectURI, verifier, "missing-client"), nil)
		require.Equal(t, http.StatusUnauthorized, response.Code)
		assert.Equal(t, "invalid_client", decodeResponseMap(t, response)["error"])

		response = exchangeOAuth2Token(env, tokenForm(code, redirectURI, verifier, "opencode")+"&client_secret=secret", nil)
		require.Equal(t, http.StatusUnauthorized, response.Code)
		assert.Equal(t, "invalid_client", decodeResponseMap(t, response)["error"])

		response = env.publicRequest(http.MethodPost, "/oauth2/token", tokenForm(code, redirectURI, verifier, "opencode"), "application/x-www-form-urlencoded", map[string]string{"Authorization": "Basic Zm9vOmJhcg=="})
		require.Equal(t, http.StatusUnauthorized, response.Code)
		assert.Equal(t, "invalid_client", decodeResponseMap(t, response)["error"])

		duplicateBody := tokenForm(code, redirectURI, verifier, "opencode") + "&code=" + code
		response = exchangeOAuth2Token(env, duplicateBody, nil)
		require.Equal(t, http.StatusBadRequest, response.Code)
		assert.Equal(t, "invalid_request", decodeResponseMap(t, response)["error"])

		response = env.publicRequest(http.MethodPost, "/oauth2/token", tokenForm(code, redirectURI, verifier, "opencode"), "application/json", nil)
		require.Equal(t, http.StatusBadRequest, response.Code)
		assert.Equal(t, "invalid_request", decodeResponseMap(t, response)["error"])

		// Expired code.
		verifier = oauth2.GenerateVerifier()
		code, _, _ = env.approveCode(redirectURI, state, verifier, map[string]any{"name": "Expired key"})
		visitedCodes = append(visitedCodes, code)
		flow, err := model.GetAuthFlow(code, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeOAuth2Code})
		require.NoError(t, err)
		require.NoError(t, env.db.Model(&model.AuthFlow{}).Where("id = ?", flow.Id).Update("expires_at", time.Now().Add(-time.Minute)).Error)
		response = exchangeOAuth2Token(env, tokenForm(code, redirectURI, verifier, "opencode"), nil)
		require.Equal(t, http.StatusBadRequest, response.Code)
		assert.Equal(t, "invalid_grant", decodeResponseMap(t, response)["error"])

		// Disabled user.
		verifier = oauth2.GenerateVerifier()
		code, _, _ = env.approveCode(redirectURI, state, verifier, map[string]any{"name": "Disabled user key"})
		visitedCodes = append(visitedCodes, code)
		require.NoError(t, env.db.Model(&model.User{}).Where("id = ?", env.user.Id).Update("status", common.UserStatusDisabled).Error)
		response = exchangeOAuth2Token(env, tokenForm(code, redirectURI, verifier, "opencode"), nil)
		require.Equal(t, http.StatusBadRequest, response.Code)
		assert.Equal(t, "invalid_grant", decodeResponseMap(t, response)["error"])
		require.NoError(t, env.db.Model(&model.User{}).Where("id = ?", env.user.Id).Update("status", common.UserStatusEnabled).Error)
	})

	t.Run("oversized token body rejected", func(t *testing.T) {
		body := "grant_type=authorization_code&padding=" + strings.Repeat("a", 64*1024)
		response := exchangeOAuth2Token(env, body, nil)
		require.Equal(t, http.StatusRequestEntityTooLarge, response.Code, response.Body.String())
		result := decodeResponseMap(t, response)
		assert.Equal(t, "invalid_request", result["error"])
		assert.Equal(t, "Request body is too large.", result["error_description"])
	})

	t.Run("concurrent exchange has exactly one winner", func(t *testing.T) {
		verifier := oauth2.GenerateVerifier()
		code, _, _ := env.approveCode(redirectURI, state, verifier, map[string]any{"name": "Concurrent key"})
		visitedCodes = append(visitedCodes, code)
		visitedVerifiers = append(visitedVerifiers, verifier)
		body := tokenForm(code, redirectURI, verifier, "opencode")
		type exchangeResult struct {
			status      int
			accessToken string
		}
		results := make(chan exchangeResult, 2)
		var wg sync.WaitGroup
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				request := httptest.NewRequest(http.MethodPost, "/oauth2/token", strings.NewReader(body))
				request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				request.RemoteAddr = "192.0.2.12:1234"
				recorder := httptest.NewRecorder()
				env.router.ServeHTTP(recorder, request)
				result := exchangeResult{status: recorder.Code}
				if recorder.Code == http.StatusOK {
					var tokenResponse struct {
						AccessToken string `json:"access_token"`
					}
					if common.Unmarshal(recorder.Body.Bytes(), &tokenResponse) == nil {
						result.accessToken = tokenResponse.AccessToken
					}
				}
				results <- result
			}()
		}
		wg.Wait()
		close(results)
		successes, failures := 0, 0
		var winningAccessToken string
		for result := range results {
			switch result.status {
			case http.StatusOK:
				successes++
				winningAccessToken = result.accessToken
			case http.StatusBadRequest:
				failures++
			}
		}
		require.Equal(t, 1, successes)
		require.Equal(t, 1, failures)
		require.True(t, strings.HasPrefix(winningAccessToken, "sk-"))
		visitedTokens = append(visitedTokens, winningAccessToken)
		winningToken, err := model.GetTokenByKey(strings.TrimPrefix(winningAccessToken, "sk-"), true)
		require.NoError(t, err)
		assert.Equal(t, common.TokenStatusDisabled, winningToken.Status)

		var tokenRows int64
		require.NoError(t, env.db.Model(&model.Token{}).Where("name = ?", "Concurrent key").Count(&tokenRows).Error)
		assert.EqualValues(t, 1, tokenRows)

		var replayAudit model.AuditLog
		require.NoError(t, env.db.Where("action = ?", "oauth2.code_replay_detected").Order("id DESC").First(&replayAudit).Error)
		assert.Equal(t, http.StatusBadRequest, replayAudit.Status)
		require.NotNil(t, replayAudit.Other.Op)
		auditParams, err := common.Marshal(replayAudit.Other.Op.Params)
		require.NoError(t, err)
		var replayParams struct {
			TokenID int `json:"token_id"`
		}
		require.NoError(t, common.Unmarshal(auditParams, &replayParams))
		assert.Equal(t, winningToken.Id, replayParams.TokenID)
	})

	t.Run("audit logs contain no secrets", func(t *testing.T) {
		var logs []model.AuditLog
		require.NoError(t, env.db.Find(&logs).Error)
		require.NotEmpty(t, logs)
		encoded, err := common.Marshal(logs)
		require.NoError(t, err)
		for _, secret := range append(append(visitedCodes, visitedVerifiers...), visitedTokens...) {
			if secret == "" {
				continue
			}
			assert.NotContains(t, string(encoded), secret)
		}
		actions := map[string]bool{}
		failedCount := 0
		for i := range logs {
			actions[logs[i].Action] = true
			switch logs[i].Action {
			case "oauth2.token_failed":
				failedCount++
				assert.Equal(t, http.StatusBadRequest, logs[i].Status)
			case "oauth2.code_replay_detected":
				assert.Equal(t, http.StatusBadRequest, logs[i].Status)
			}
		}
		assert.True(t, actions["oauth2.authorize_approved"])
		assert.True(t, actions["oauth2.token_issued"])
		assert.True(t, actions["oauth2.token_failed"])
		assert.True(t, actions["oauth2.code_replay_detected"])
		assert.Greater(t, failedCount, 0)
	})

	t.Run("token creation failure returns server_error", func(t *testing.T) {
		verifier := oauth2.GenerateVerifier()
		code, _, _ := env.approveCode(redirectURI, state, verifier, map[string]any{"name": "Broken insert key"})
		visitedCodes = append(visitedCodes, code)
		visitedVerifiers = append(visitedVerifiers, verifier)
		require.NoError(t, env.db.Exec("CREATE TRIGGER fail_oauth2_token_insert BEFORE INSERT ON tokens BEGIN SELECT RAISE(ABORT, 'forced token insert failure'); END").Error)
		t.Cleanup(func() {
			_ = env.db.Exec("DROP TRIGGER IF EXISTS fail_oauth2_token_insert").Error
		})
		response := exchangeOAuth2Token(env, tokenForm(code, redirectURI, verifier, "opencode"), nil)
		require.Equal(t, http.StatusInternalServerError, response.Code, response.Body.String())
		result := decodeResponseMap(t, response)
		assert.Equal(t, "server_error", result["error"])
		assert.Equal(t, "Failed to issue access token.", result["error_description"])
		var audit model.AuditLog
		require.NoError(t, env.db.Where("action = ? AND status = ?", "oauth2.token_failed", http.StatusInternalServerError).First(&audit).Error)
	})

	t.Run("payload update failure rolls back token issuance", func(t *testing.T) {
		verifier := oauth2.GenerateVerifier()
		code, _, _ := env.approveCode(redirectURI, state, verifier, map[string]any{"name": "Payload update rollback key"})
		visitedCodes = append(visitedCodes, code)
		visitedVerifiers = append(visitedVerifiers, verifier)
		require.NoError(t, env.db.Exec("CREATE TRIGGER fail_oauth2_flow_payload BEFORE UPDATE OF payload ON auth_flows BEGIN SELECT RAISE(ABORT, 'forced payload update failure'); END").Error)
		t.Cleanup(func() {
			_ = env.db.Exec("DROP TRIGGER IF EXISTS fail_oauth2_flow_payload").Error
		})
		response := exchangeOAuth2Token(env, tokenForm(code, redirectURI, verifier, "opencode"), nil)
		require.Equal(t, http.StatusInternalServerError, response.Code, response.Body.String())
		result := decodeResponseMap(t, response)
		assert.Equal(t, "server_error", result["error"])
		assert.Equal(t, "Failed to issue access token.", result["error_description"])

		var tokenRows int64
		require.NoError(t, env.db.Model(&model.Token{}).Where("name = ?", "Payload update rollback key").Count(&tokenRows).Error)
		assert.Zero(t, tokenRows)
		flow, err := model.GetAuthFlow(code, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeOAuth2Code})
		require.NoError(t, err)
		assert.Nil(t, flow.ConsumedAt)
		var audit model.AuditLog
		require.NoError(t, env.db.Where("action = ? AND status = ?", "oauth2.token_failed", http.StatusInternalServerError).Order("id DESC").First(&audit).Error)
	})
}

func TestOAuth2ServerConcurrentOptionUpdates(t *testing.T) {
	env := setupOAuth2ServerTest(t)
	passkeyCfg := config.GlobalConfig.Get("passkey").(*system_setting.PasskeySettings)
	previousPasskey := *passkeyCfg
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		*passkeyCfg = previousPasskey
		common.OptionMapRWMutex.Unlock()
	})

	redirectURI := "http://127.0.0.1:54321/callback"
	verifier := oauth2.GenerateVerifier()
	authorizeTarget := "/api/oauth2/authorize?" + oauth2AuthorizeQuery("opencode", redirectURI, "state-concurrent", verifier)
	tokenBody := "grant_type=client_credentials&client_id=opencode"

	errCh := make(chan error, 128)
	report := func(err error) {
		select {
		case errCh <- err:
		default:
		}
	}
	start := make(chan struct{})
	var readers, writer sync.WaitGroup
	for range 3 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			<-start
			for range 20 {
				discovery := env.publicRequest(http.MethodGet, "/.well-known/oauth-authorization-server", "", "", nil)
				if discovery.Code != http.StatusOK {
					report(fmt.Errorf("discovery status = %d", discovery.Code))
				}
				authorize := env.apiRequest(http.MethodGet, authorizeTarget, "", nil)
				if authorize.Code != http.StatusOK {
					report(fmt.Errorf("authorize status = %d", authorize.Code))
				}
				token := exchangeOAuth2Token(env, tokenBody, nil)
				if token.Code != http.StatusBadRequest {
					report(fmt.Errorf("token status = %d", token.Code))
				}
			}
		}()
	}
	updates := []struct {
		key  string
		vals [2]string
	}{
		{"oauth2_server.issuer", [2]string{"https://issuer-a.example.com", "https://issuer-b.example.com"}},
		{"oauth2_server.default_token_expire_days", [2]string{"30", "45"}},
		{"oauth2_server.allow_never_expire", [2]string{"true", "false"}},
		{"oauth2_server.clients", [2]string{system_setting.DefaultOAuth2ServerClientsJSON, system_setting.DefaultOAuth2ServerClientsJSON}},
		{"ServerAddress", [2]string{"https://gateway-a.example.com", "https://gateway-b.example.com"}},
	}
	writer.Add(1)
	go func() {
		defer writer.Done()
		<-start
		for round := range 10 {
			for _, update := range updates {
				if err := model.UpdateOption(update.key, update.vals[round%2]); err != nil {
					report(fmt.Errorf("update %s: %w", update.key, err))
				}
			}
		}
	}()
	close(start)
	readers.Wait()
	writer.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}

func TestOAuth2ServerSPARouteHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	router.SetWebRouter(engine, router.WebAssets{IndexPage: []byte("dashboard")}, func(c *gin.Context) { c.Next() })
	for _, target := range []string{
		"/oauth2/authorize?client_id=opencode",
		"/oauth2/authorize/",
		"/OAuth2/Authorize",
		"/OAUTH2/AUTHORIZE/",
	} {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, target, nil)
		engine.ServeHTTP(response, request)
		require.Equal(t, http.StatusOK, response.Code, target)
		assert.Equal(t, "dashboard", response.Body.String(), target)
		assert.Equal(t, "no-store", response.Header().Get("Cache-Control"), target)
		assert.Equal(t, "no-cache", response.Header().Get("Pragma"), target)
		assert.Equal(t, "no-referrer", response.Header().Get("Referrer-Policy"), target)
		assert.Equal(t, "DENY", response.Header().Get("X-Frame-Options"), target)
		assert.Equal(t, "frame-ancestors 'none'", response.Header().Get("Content-Security-Policy"), target)
		assert.Equal(t, "nosniff", response.Header().Get("X-Content-Type-Options"), target)
	}
	for _, target := range []string{"/", "/dashboard"} {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, target, nil)
		engine.ServeHTTP(response, request)
		require.Equal(t, http.StatusOK, response.Code, target)
		assert.Equal(t, "dashboard", response.Body.String(), target)
		assert.NotEqual(t, "no-store", response.Header().Get("Cache-Control"), target)
		assert.Empty(t, response.Header().Get("Pragma"), target)
		assert.Empty(t, response.Header().Get("Referrer-Policy"), target)
		assert.Empty(t, response.Header().Get("X-Frame-Options"), target)
		assert.Empty(t, response.Header().Get("Content-Security-Policy"), target)
		assert.Empty(t, response.Header().Get("X-Content-Type-Options"), target)
	}
}
