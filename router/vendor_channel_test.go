package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type vendorFixture struct {
	engine                     *gin.Engine
	rootToken, adminToken      string
	vendorA, vendorB, plain    *model.User
	vendorAToken, vendorBToken string
	plainToken                 string
	platformID                 int
}

type vendorResponse struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// setupVendorChannelTest runs the full startup migration on a fresh database
// (SQLite, or TEST_CHANNEL_SQL_DSN for MySQL/PostgreSQL) and registers the
// real channel and vendor routes.
func setupVendorChannelTest(t *testing.T) *vendorFixture {
	t.Helper()
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousMaster, previousCache, previousRedis, previousSQLite := common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled, common.SQLitePath
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousType, previousLogType)
		common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled, common.SQLitePath = previousMaster, previousCache, previousRedis, previousSQLite
	})
	t.Setenv("SQL_DSN", os.Getenv("TEST_CHANNEL_SQL_DSN"))
	t.Setenv("LOG_SQL_DSN", "")
	common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled = true, false, false
	common.SQLitePath = filepath.Join(t.TempDir(), "vendor.db")
	require.NoError(t, model.InitDB())
	sqlDB, err := model.DB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	model.LOG_DB = model.DB
	common.SetLogDatabaseType(common.MainDatabaseType())
	require.NoError(t, model.EnsureLegacyAccessTokenRetireAt(time.Now().Unix()))
	require.NoError(t, authz.Init(model.DB))

	f := &vendorFixture{}
	newUser := func(name string, role int) (*model.User, string) {
		token := "legacy-" + name + "-token"
		user := &model.User{Username: name, Password: "password-placeholder", Role: role, Status: common.UserStatusEnabled,
			Group: "default", AccessToken: &token, AffCode: "aff-" + name}
		require.NoError(t, model.DB.Create(user).Error)
		return user, token
	}
	_, f.rootToken = newUser("vendor-test-root", common.RoleRootUser)
	_, f.adminToken = newUser("vendor-test-admin", common.RoleAdminUser)
	f.vendorA, f.vendorAToken = newUser("vendor-a", common.RoleCommonUser)
	f.vendorB, f.vendorBToken = newUser("vendor-b", common.RoleCommonUser)
	f.plain, f.plainToken = newUser("plain-user", common.RoleCommonUser)
	for _, vendor := range []*model.User{f.vendorA, f.vendorB} {
		require.NoError(t, authz.SetCommonUserPermissionsInTx(model.DB, vendor.Id, authz.PermissionsMap{
			authz.ResourceVendorChannel: {authz.ActionManage: true},
		}))
	}
	require.NoError(t, authz.ReloadPolicy())

	baseURL := "https://platform.example"
	platform := &model.Channel{Name: "platform", Type: 1, Key: "test-platform-key-1", BaseURL: &baseURL,
		Models: "gpt-x,claude-x", Group: "default", Status: common.ChannelStatusEnabled}
	require.NoError(t, platform.Insert())
	f.platformID = platform.Id

	gin.SetMode(gin.TestMode)
	f.engine = gin.New()
	api := f.engine.Group("/api")
	registerChannelRoutes(api)
	registerVendorStatsRoutes(api)
	return f
}

func (f *vendorFixture) call(t *testing.T, method, path, token, body string) (*httptest.ResponseRecorder, vendorResponse) {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	f.engine.ServeHTTP(recorder, request)
	var response vendorResponse
	if recorder.Code == http.StatusOK {
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response), recorder.Body.String())
	}
	return recorder, response
}

func (f *vendorFixture) addVendorChannels(t *testing.T, token, mode, key, tag string) []int {
	t.Helper()
	body := `{"mode":"` + mode + `","batch_add_set_key_prefix_2_name":true,"channel":{"type":33,"key":` + strconv.Quote(key) +
		`,"name":"vendor","models":"claude-x","tag":"` + tag + `","declared_tpm":1000,` +
		`"base_url":"https://evil.example","setting":"{\"proxy\":\"http://evil.example:8080\"}",` +
		`"header_override":"{\"X-Evil\":\"1\"}","param_override":"{\"a\":1}","model_mapping":"{\"a\":\"b\"}",` +
		`"status_code_mapping":"{\"429\":\"500\"}","group":"default","priority":99,"openai_organization":"org-evil",` +
		`"settings":"{\"aws_key_type\":\"api_key\",\"aws_api_type\":\"mantle\"}"}}`
	recorder, response := f.call(t, http.MethodPost, "/api/channel/", token, body)
	require.True(t, response.Success, recorder.Body.String())
	assertNoVendorKey(t, recorder.Body.String())
	var data struct {
		IDs []int `json:"ids"`
	}
	require.NoError(t, common.Unmarshal(response.Data, &data))
	return data.IDs
}

// assertNoVendorKey checks a vendor-visible body for any key or key fragment.
func assertNoVendorKey(t *testing.T, body string) {
	t.Helper()
	assert.NotContains(t, body, `"key"`)
	for _, fragment := range []string{"test-key", "test-platform-key", "us-east-1", "us-west-2"} {
		assert.NotContains(t, body, fragment)
	}
}

func loadChannel(t *testing.T, id int) *model.Channel {
	t.Helper()
	channel, err := model.GetChannelById(id, true)
	require.NoError(t, err)
	return channel
}

func TestVendorChannelIsolation(t *testing.T) {
	f := setupVendorChannelTest(t)
	aIDs := f.addVendorChannels(t, f.vendorAToken, "batch", "test-key-a1|us-east-1\n\ntest-key-a2|us-east-1", "shared")
	require.Len(t, aIDs, 2)
	bIDs := f.addVendorChannels(t, f.vendorBToken, "single", "test-key-b1|us-east-1", "shared")
	require.Len(t, bIDs, 1)
	a1, a2, b1 := aIDs[0], aIDs[1], bIDs[0]

	t.Run("create keeps only whitelisted fields", func(t *testing.T) {
		stored := loadChannel(t, a1)
		assert.Equal(t, f.vendorA.Id, stored.OwnerId)
		assert.Equal(t, model.VendorChannelGroup, stored.Group)
		assert.Equal(t, "vendor", stored.Name, "the key prefix is never put into the name")
		assert.Equal(t, "test-key-a1|us-east-1", stored.Key)
		assert.Equal(t, int64(1000), stored.DeclaredTPM)
		assert.Equal(t, `{"aws_key_type":"api_key"}`, stored.OtherSettings)
		assert.True(t, stored.BaseURL == nil || *stored.BaseURL == "")
		assert.Empty(t, stored.GetSetting().Proxy)
		for name, value := range map[string]*string{"setting": stored.Setting, "header_override": stored.HeaderOverride,
			"param_override": stored.ParamOverride, "model_mapping": stored.ModelMapping, "status_code_mapping": stored.StatusCodeMapping,
			"openai_organization": stored.OpenAIOrganization} {
			assert.True(t, value == nil || *value == "", "%s = %v", name, value)
		}
		assert.Equal(t, int64(0), stored.GetPriority())
		var abilities int64
		require.NoError(t, model.DB.Model(&model.Ability{}).Where("channel_id IN ?", aIDs).Count(&abilities).Error)
		assert.Zero(t, abilities, "vendor channels get no abilities")
	})

	t.Run("create rejects types outside the allow list and multi-key", func(t *testing.T) {
		_, response := f.call(t, http.MethodPost, "/api/channel/", f.vendorAToken, `{"mode":"single","channel":{"type":1,"key":"test-key-x"}}`)
		assert.False(t, response.Success)
		_, response = f.call(t, http.MethodPost, "/api/channel/", f.vendorAToken, `{"mode":"multi_to_single","channel":{"type":33,"key":"test-key-x\ntest-key-y"}}`)
		assert.False(t, response.Success)
		t.Setenv("VENDOR_ALLOWED_CHANNEL_TYPES", "33, 14")
		recorder, response := f.call(t, http.MethodPost, "/api/channel/", f.vendorAToken, `{"mode":"single","channel":{"type":14,"key":"test-key-env|us-east-1","name":"env-type"}}`)
		require.True(t, response.Success, recorder.Body.String())
		var data struct {
			ID int `json:"id"`
		}
		require.NoError(t, common.Unmarshal(response.Data, &data))
		_, err := model.DeleteVendorChannels(f.vendorA.Id, []int{data.ID})
		require.NoError(t, err)
	})

	t.Run("list search and get see only own channels without keys", func(t *testing.T) {
		recorder, response := f.call(t, http.MethodGet, "/api/channel/?p=1&page_size=10", f.vendorAToken, "")
		require.True(t, response.Success, recorder.Body.String())
		assertNoVendorKey(t, recorder.Body.String())
		var page struct {
			Items []struct {
				ID int `json:"id"`
			} `json:"items"`
			Total int `json:"total"`
		}
		require.NoError(t, common.Unmarshal(response.Data, &page))
		assert.Equal(t, 2, page.Total)
		assert.ElementsMatch(t, aIDs, []int{page.Items[0].ID, page.Items[1].ID})
		assert.NotContains(t, recorder.Body.String(), "platform.example")

		for _, keyword := range []string{strconv.Itoa(b1), strconv.Itoa(f.platformID), "test-key-b1|us-east-1", "platform"} {
			recorder, response = f.call(t, http.MethodGet, "/api/channel/search?keyword="+keyword, f.vendorAToken, "")
			require.True(t, response.Success)
			assert.Contains(t, string(response.Data), `"total":0`, keyword)
		}
		recorder, response = f.call(t, http.MethodGet, "/api/channel/search?keyword=vendor", f.vendorAToken, "")
		assert.Contains(t, string(response.Data), `"total":2`)
		assertNoVendorKey(t, recorder.Body.String())

		recorder, response = f.call(t, http.MethodGet, "/api/channel/"+strconv.Itoa(a1), f.vendorAToken, "")
		require.True(t, response.Success)
		assertNoVendorKey(t, recorder.Body.String())
		for _, id := range []int{b1, f.platformID} {
			recorder, response = f.call(t, http.MethodGet, "/api/channel/"+strconv.Itoa(id), f.vendorAToken, "")
			assert.False(t, response.Success)
			assert.Equal(t, "record not found", response.Message)
			assertNoVendorKey(t, recorder.Body.String())
		}
	})

	t.Run("update edits own channel and clears upstream overrides", func(t *testing.T) {
		require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", a1).Updates(map[string]any{
			"setting": `{"proxy":"http://admin-set.example:3128"}`, "model_mapping": `{"x":"y"}`,
		}).Error)
		body := `{"id":` + strconv.Itoa(a1) + `,"name":"a1-renamed","key":"test-key-a1b|us-west-2","declared_tpm":5,` +
			`"base_url":"https://evil.example","header_override":"{\"X-Evil\":\"1\"}","setting":"{\"proxy\":\"http://evil\"}","group":"default","owner_id":` + strconv.Itoa(f.vendorB.Id) + `}`
		recorder, response := f.call(t, http.MethodPut, "/api/channel/", f.vendorAToken, body)
		require.True(t, response.Success, recorder.Body.String())
		assertNoVendorKey(t, recorder.Body.String())
		stored := loadChannel(t, a1)
		assert.Equal(t, "a1-renamed", stored.Name)
		assert.Equal(t, "test-key-a1b|us-west-2", stored.Key)
		assert.Equal(t, int64(5), stored.DeclaredTPM)
		assert.Equal(t, f.vendorA.Id, stored.OwnerId)
		assert.Equal(t, model.VendorChannelGroup, stored.Group)
		assert.True(t, stored.BaseURL == nil || *stored.BaseURL == "")
		assert.Empty(t, stored.GetSetting().Proxy)
		assert.True(t, stored.HeaderOverride == nil || *stored.HeaderOverride == "")
		assert.True(t, stored.ModelMapping == nil || *stored.ModelMapping == "")

		_, response = f.call(t, http.MethodPut, "/api/channel/", f.vendorAToken, `{"id":`+strconv.Itoa(a1)+`,"status":2}`)
		assert.False(t, response.Success)
		for _, id := range []int{b1, f.platformID} {
			before := loadChannel(t, id)
			_, response = f.call(t, http.MethodPut, "/api/channel/", f.vendorAToken, `{"id":`+strconv.Itoa(id)+`,"name":"hijacked","key":"test-key-hijack"}`)
			assert.False(t, response.Success)
			assert.Equal(t, "record not found", response.Message)
			after := loadChannel(t, id)
			assert.Equal(t, before.Name, after.Name)
			assert.Equal(t, before.Key, after.Key)
		}
	})

	t.Run("batch status and delete refuse other owners as a whole", func(t *testing.T) {
		_, response := f.call(t, http.MethodPost, "/api/channel/status/batch", f.vendorAToken, `{"ids":[`+strconv.Itoa(a1)+`,`+strconv.Itoa(b1)+`],"status":2}`)
		assert.False(t, response.Success)
		assert.Equal(t, common.ChannelStatusEnabled, loadChannel(t, a1).Status)
		assert.Equal(t, common.ChannelStatusEnabled, loadChannel(t, b1).Status)

		_, response = f.call(t, http.MethodPost, "/api/channel/batch", f.vendorAToken, `{"ids":[`+strconv.Itoa(a2)+`,`+strconv.Itoa(f.platformID)+`]}`)
		assert.False(t, response.Success)
		loadChannel(t, a2)
		loadChannel(t, f.platformID)

		_, response = f.call(t, http.MethodDelete, "/api/channel/"+strconv.Itoa(b1), f.vendorAToken, "")
		assert.False(t, response.Success)
		loadChannel(t, b1)

		recorder, response := f.call(t, http.MethodPost, "/api/channel/status/batch", f.vendorAToken, `{"ids":[`+strconv.Itoa(a1)+`,`+strconv.Itoa(a2)+`],"status":2}`)
		require.True(t, response.Success, recorder.Body.String())
		assert.Equal(t, "2", string(response.Data))
		assert.Equal(t, common.ChannelStatusManuallyDisabled, loadChannel(t, a2).Status)
	})

	t.Run("tag operations touch only own channels", func(t *testing.T) {
		_, response := f.call(t, http.MethodPost, "/api/channel/tag/enabled", f.vendorAToken, `{"tag":"shared"}`)
		require.True(t, response.Success)
		assert.Equal(t, common.ChannelStatusEnabled, loadChannel(t, a2).Status)
		_, response = f.call(t, http.MethodPost, "/api/channel/tag/disabled", f.vendorAToken, `{"tag":"shared"}`)
		require.True(t, response.Success)
		assert.Equal(t, common.ChannelStatusManuallyDisabled, loadChannel(t, a1).Status)
		assert.Equal(t, common.ChannelStatusEnabled, loadChannel(t, b1).Status)

		_, response = f.call(t, http.MethodPut, "/api/channel/tag", f.vendorAToken,
			`{"tag":"shared","new_tag":"a-only","models":"claude-y","groups":"default","priority":7,"header_override":"{\"X\":\"1\"}"}`)
		require.True(t, response.Success)
		a := loadChannel(t, a1)
		assert.Equal(t, "a-only", a.GetTag())
		assert.Equal(t, "claude-y", a.Models)
		assert.Equal(t, model.VendorChannelGroup, a.Group)
		assert.Equal(t, int64(0), a.GetPriority())
		assert.True(t, a.HeaderOverride == nil || *a.HeaderOverride == "")
		b := loadChannel(t, b1)
		assert.Equal(t, "shared", b.GetTag())
		assert.Equal(t, "claude-x", b.Models)
	})

	t.Run("vendors are refused every other channel route", func(t *testing.T) {
		id := strconv.Itoa(a1)
		for _, route := range [][2]string{
			{http.MethodGet, "/api/channel/test/" + id}, {http.MethodGet, "/api/channel/test"},
			{http.MethodGet, "/api/channel/fetch_models/" + id}, {http.MethodPost, "/api/channel/fetch_models"},
			{http.MethodGet, "/api/channel/update_balance/" + id}, {http.MethodGet, "/api/channel/update_balance"},
			{http.MethodPost, "/api/channel/" + id + "/key"}, {http.MethodPost, "/api/channel/" + id + "/status"},
			{http.MethodDelete, "/api/channel/disabled"}, {http.MethodPost, "/api/channel/copy/" + id},
			{http.MethodPost, "/api/channel/multi_key/manage"}, {http.MethodGet, "/api/channel/ops"},
			{http.MethodGet, "/api/channel/models"}, {http.MethodPost, "/api/channel/batch/tag"},
			{http.MethodGet, "/api/channel/tag/models"}, {http.MethodPost, "/api/channel/fix"},
			{http.MethodPost, "/api/channel/upstream_updates/detect"}, {http.MethodGet, "/api/channel/default_base_urls"},
		} {
			recorder, _ := f.call(t, route[0], route[1], f.vendorAToken, `{"id":`+id+`}`)
			assert.Equal(t, http.StatusForbidden, recorder.Code, "%s %s", route[0], route[1])
			assertNoVendorKey(t, recorder.Body.String())
		}
		for _, path := range []string{"/api/channel/", "/api/vendor/key_stats", "/api/vendor/summary"} {
			recorder, _ := f.call(t, http.MethodGet, path, f.plainToken, "")
			assert.Equal(t, http.StatusForbidden, recorder.Code, "a common user without the grant: %s", path)
		}
	})

	t.Run("scoped access tokens need the vendor scope", func(t *testing.T) {
		newPAT := func(scope string) string {
			suffix, err := common.GenerateRandomCharsKey(43)
			require.NoError(t, err)
			raw := model.AccessTokenPrefix + suffix
			token := model.UserAccessToken{Name: scope, TokenHash: model.AccessTokenFingerprint(raw), TokenHint: model.AccessTokenHint(raw)}
			require.NoError(t, token.SetScopes([]string{scope}))
			require.NoError(t, model.CreateUserAccessToken(f.vendorA.Id, &token, service.AccessTokenMaxPerUser))
			return raw
		}
		vendorScope := service.AccessTokenScopeOf(authz.VendorChannelManage)
		_, err := service.NormalizeAccessTokenScopes(f.vendorA.Id, common.RoleCommonUser, []string{vendorScope})
		require.NoError(t, err, "a vendor may grant its token the vendor scope")
		_, err = service.NormalizeAccessTokenScopes(f.plain.Id, common.RoleCommonUser, []string{vendorScope})
		require.ErrorIs(t, err, service.ErrAccessTokenScopeForbidden)
		_, err = service.NormalizeAccessTokenScopes(f.vendorA.Id, common.RoleCommonUser, []string{"channel:read"})
		require.ErrorIs(t, err, service.ErrAccessTokenScopeForbidden)

		recorder, _ := f.call(t, http.MethodGet, "/api/channel/", newPAT(vendorScope), "")
		assert.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		recorder, _ = f.call(t, http.MethodGet, "/api/vendor/summary", newPAT(vendorScope), "")
		assert.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		recorder, _ = f.call(t, http.MethodGet, "/api/channel/", newPAT("profile:read"), "")
		assert.Equal(t, http.StatusForbidden, recorder.Code)
		assert.Contains(t, recorder.Body.String(), "ACCESS_TOKEN_SCOPE_DENIED")
	})

	t.Run("key stats and summary cover only own channels", func(t *testing.T) {
		recorder, response := f.call(t, http.MethodGet, "/api/vendor/key_stats", f.vendorAToken, "")
		require.True(t, response.Success, recorder.Body.String())
		assert.JSONEq(t, `[]`, string(response.Data), "no key_stats table yet")
		_, response = f.call(t, http.MethodGet, "/api/vendor/summary", f.vendorAToken, "")
		assert.JSONEq(t, `{"total_keys":0,"state_counts":{},"active_declared_tpm":0,"last_min_tokens":0}`, string(response.Data))

		require.NoError(t, model.DB.Exec(`CREATE TABLE key_stats (channel_id BIGINT PRIMARY KEY, state VARCHAR(16), state_reason VARCHAR(64),
			state_since TIMESTAMP NULL, active_at TIMESTAMP NULL, ended_at TIMESTAMP NULL, cooldown_until TIMESTAMP NULL,
			cooldown_count INT, ramp_pct INT, last_min_tokens BIGINT, requests BIGINT, rate_limited BIGINT, input_tokens BIGINT,
			output_tokens BIGINT, cache_read_tokens BIGINT, cache_write_tokens BIGINT, list_cost_usd NUMERIC(18,6), updated_at TIMESTAMP NULL)`).Error)
		t.Cleanup(func() { require.NoError(t, model.DB.Exec("DROP TABLE key_stats").Error) })
		since := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
		insert := `INSERT INTO key_stats (channel_id, state, state_reason, state_since, cooldown_count, ramp_pct, last_min_tokens,
			requests, rate_limited, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, list_cost_usd, updated_at)
			VALUES (?, ?, 'ok', ?, 1, 50, ?, 10, 2, 300, 400, 5, 6, 1.5, ?)`
		require.NoError(t, model.DB.Exec(insert, a1, "active", since, 120, since).Error)
		require.NoError(t, model.DB.Exec(insert, b1, "active", since, 999, since).Error)

		recorder, response = f.call(t, http.MethodGet, "/api/vendor/key_stats", f.vendorAToken, "")
		require.True(t, response.Success, recorder.Body.String())
		assertNoVendorKey(t, recorder.Body.String())
		var stats []model.VendorKeyStat
		require.NoError(t, common.Unmarshal(response.Data, &stats))
		require.Len(t, stats, 2)
		byID := map[int]model.VendorKeyStat{stats[0].ChannelId: stats[0], stats[1].ChannelId: stats[1]}
		require.Contains(t, byID, a1)
		require.Contains(t, byID, a2)
		got := byID[a1]
		require.NotNil(t, got.State)
		assert.Equal(t, "active", *got.State)
		assert.Equal(t, int64(120), *got.LastMinTokens)
		assert.Equal(t, int64(5), got.DeclaredTPM)
		assert.InDelta(t, 1.5, *got.ListCostUsd, 1e-9)
		require.NotNil(t, got.StateSince)
		assert.True(t, since.Equal(*got.StateSince), "state_since = %v", got.StateSince)
		assert.Nil(t, byID[a2].State, "a channel without stats keeps null stats")

		_, response = f.call(t, http.MethodGet, "/api/vendor/summary", f.vendorAToken, "")
		assert.JSONEq(t, `{"total_keys":2,"state_counts":{"active":1,"untracked":1},"active_declared_tpm":5,"last_min_tokens":120}`, string(response.Data))
	})

	t.Run("admins keep the original handlers", func(t *testing.T) {
		recorder, response := f.call(t, http.MethodGet, "/api/channel/?p=1&page_size=50", f.adminToken, "")
		require.True(t, response.Success, recorder.Body.String())
		assert.Contains(t, string(response.Data), `"total":4`)
		assert.Contains(t, string(response.Data), "platform.example", "admins still see base URLs")
		_, response = f.call(t, http.MethodPost, "/api/channel/status/batch", f.adminToken, `{"ids":[`+strconv.Itoa(f.platformID)+`],"status":2}`)
		require.True(t, response.Success)
		assert.Equal(t, common.ChannelStatusManuallyDisabled, loadChannel(t, f.platformID).Status)
		_, response = f.call(t, http.MethodPost, "/api/channel/status/batch", f.adminToken, `{"ids":[`+strconv.Itoa(f.platformID)+`],"status":1}`)
		require.True(t, response.Success)

		_, response = f.call(t, http.MethodPut, "/api/channel/", f.rootToken, `{"id":`+strconv.Itoa(b1)+`,"owner_id":0,"declared_tpm":77}`)
		require.True(t, response.Success, response.Message)
		stored := loadChannel(t, b1)
		assert.Equal(t, f.vendorB.Id, stored.OwnerId, "an edit never moves ownership")
		assert.Equal(t, int64(77), stored.DeclaredTPM)

		recorder, response = f.call(t, http.MethodPost, "/api/channel/", f.rootToken,
			`{"mode":"single","channel":{"type":1,"key":"test-key-root","name":"root-made","models":"gpt-x","group":"default","owner_id":`+strconv.Itoa(f.vendorA.Id)+`}}`)
		require.True(t, response.Success, recorder.Body.String())
		var created struct {
			ID int `json:"id"`
		}
		require.NoError(t, common.Unmarshal(response.Data, &created))
		assert.Zero(t, loadChannel(t, created.ID).OwnerId)

		for _, path := range []string{"/api/channel/test/", "/api/channel/update_balance/", "/api/channel/fetch_models/"} {
			recorder, response = f.call(t, http.MethodGet, path+strconv.Itoa(b1), f.rootToken, "")
			assert.False(t, response.Success, path)
			assert.Contains(t, response.Message, "never used by New API", path)
		}
		_, response = f.call(t, http.MethodPost, "/api/channel/copy/"+strconv.Itoa(b1), f.rootToken, "")
		assert.False(t, response.Success)
	})

	t.Run("relay never selects a vendor channel", func(t *testing.T) {
		// Even moved into a served group by an admin, the channel stays out.
		require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", b1).Update("group", "default").Error)
		require.NoError(t, loadChannel(t, b1).UpdateAbilities(nil))
		for _, cached := range []bool{false, true} {
			common.MemoryCacheEnabled = cached
			model.InitChannelCache()
			for range 20 {
				channel, err := model.GetRandomSatisfiedChannel("default", "claude-x", 0, nil)
				require.NoError(t, err)
				require.NotNil(t, channel, "cache=%v", cached)
				assert.Equal(t, f.platformID, channel.Id, "cache=%v", cached)
			}
			channel, err := model.GetRandomSatisfiedChannel(model.VendorChannelGroup, "claude-x", 0, nil)
			require.NoError(t, err)
			assert.Nil(t, channel, "cache=%v", cached)
			assert.False(t, model.IsChannelEnabledForGroupModel("default", "claude-x", b1), "cache=%v", cached)

			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			service.GetChannelConstraints(c).AddPin(dto.ChannelPin{ChannelId: b1, Source: dto.PinSourceToken, Rank: dto.PinRankToken, RetryMode: dto.PinRetrySingleAttempt})
			selected, _, selectErr := service.SelectChannelForRequest(c, "claude-x", &service.RetryParam{Ctx: c, TokenGroup: "default", ModelName: "claude-x"})
			assert.Nil(t, selected, "cache=%v", cached)
			require.NotNil(t, selectErr, "cache=%v", cached)
		}
		common.MemoryCacheEnabled = false
	})

	t.Run("vendor grant survives a root edit and admits no admin permission", func(t *testing.T) {
		require.NoError(t, authz.ClearAdminOnlyPermissionsInTx(model.DB, f.vendorA.Id))
		require.NoError(t, authz.SetCommonUserPermissionsInTx(model.DB, f.vendorA.Id, authz.PermissionsMap{
			authz.ResourceChannel: {authz.ActionRead: true, authz.ActionSecretView: true},
		}))
		require.NoError(t, authz.ReloadPolicy())
		assert.True(t, authz.IsVendor(f.vendorA.Id, common.RoleCommonUser))
		assert.False(t, authz.Can(f.vendorA.Id, common.RoleCommonUser, authz.ChannelRead))
		assert.False(t, authz.Can(f.vendorA.Id, common.RoleCommonUser, authz.ChannelSecretView))
		assert.False(t, authz.IsVendor(f.plain.Id, common.RoleCommonUser))
		assert.False(t, authz.Can(f.plain.Id, common.RoleCommonUser, authz.VendorChannelManage))

		require.NoError(t, authz.SetCommonUserPermissionsInTx(model.DB, f.vendorA.Id, authz.PermissionsMap{
			authz.ResourceVendorChannel: {authz.ActionManage: false},
		}))
		require.NoError(t, authz.ReloadPolicy())
		assert.False(t, authz.IsVendor(f.vendorA.Id, common.RoleCommonUser))
		recorder, _ := f.call(t, http.MethodGet, "/api/channel/", f.vendorAToken, "")
		assert.Equal(t, http.StatusForbidden, recorder.Code, "a revoked vendor loses access")
	})
}
