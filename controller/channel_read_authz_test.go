package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedSensitiveChannel(t *testing.T) *model.Channel {
	t.Helper()
	setting := `{"task_plugin_key":"review-vendor","pass_through_body_enabled":true,"proxy":"http://proxyuser:proxypass@127.0.0.1:8080","system_prompt":"setting-secret"}`
	headerOverride := `{"X-Custom-Auth":"Bearer literal-super-secret"}`
	paramOverride := `{"api_key":"param-secret"}`
	otherSettings := `{"upstream_model_update_check_enabled":true,"upstream_model_update_last_detected_models":["new-model"],"upstream_model_update_last_removed_models":["old-model"],"plugin_config":{"password":"plugin-secret"},"advanced_custom":{"routes":[{"auth":{"type":"header","name":"X-Key","value":"advanced-secret"}}]}}`
	baseURL := "https://url-user:url-secret@api.example.com?token=query-secret"
	channel := &model.Channel{
		Type:           1,
		Name:           "secret-channel",
		Key:            "sk-super-secret",
		Models:         "gpt-4o",
		Group:          "default",
		BaseURL:        &baseURL,
		Setting:        &setting,
		HeaderOverride: &headerOverride,
		ParamOverride:  &paramOverride,
		OtherSettings:  otherSettings,
	}
	require.NoError(t, model.DB.Create(channel).Error)
	return channel
}

func callChannelReadHandler(t *testing.T, handler gin.HandlerFunc, target string, userID, role int, params ...gin.Param) string {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Set("id", userID)
	c.Set("role", role)
	c.Request = httptest.NewRequest(http.MethodGet, target, nil)
	c.Params = params
	handler(c)
	return recorder.Body.String()
}

func assertNoChannelSecrets(t *testing.T, raw string) {
	t.Helper()
	for _, secret := range []string{"proxypass", "setting-secret", "literal-super-secret", "param-secret", "plugin-secret", "advanced-secret", "url-secret", "query-secret", "sk-super-secret"} {
		assert.NotContains(t, raw, secret)
	}
}

func TestChannelReadHidesSensitiveFieldsFromReadersWithoutSensitiveWrite(t *testing.T) {
	setupTaskPluginBindChannelTest(t)
	t.Setenv("LOG_SQL_DSN", "")
	require.NoError(t, model.InitLogDB())
	channel := seedSensitiveChannel(t)
	require.NoError(t, authz.SetUserPermissions(3, authz.PermissionsMap{
		authz.ResourceChannel: {authz.ActionSensitiveWrite: true},
	}))
	idParam := gin.Param{Key: "id", Value: fmt.Sprint(channel.Id)}

	for _, tc := range []struct {
		name    string
		handler gin.HandlerFunc
		target  string
	}{
		{name: "search", handler: SearchChannels, target: "/api/channel/search?keyword=secret-channel"},
		{name: "get", handler: GetChannel, target: fmt.Sprintf("/api/channel/%d", channel.Id)},
		{name: "list", handler: GetAllChannels, target: "/api/channel/?p=1&page_size=20"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adminRaw := callChannelReadHandler(t, tc.handler, tc.target, 2, common.RoleAdminUser, idParam)
			assert.Contains(t, adminRaw, "secret-channel")
			assertNoChannelSecrets(t, adminRaw)
			assert.Contains(t, adminRaw, "review-vendor")
			assert.Contains(t, adminRaw, `pass_through_body_enabled\":true`)
			assert.Contains(t, adminRaw, `has_param_override\":true`)
			assert.Contains(t, adminRaw, "new-model")
			assert.Contains(t, adminRaw, "old-model")

			rootRaw := callChannelReadHandler(t, tc.handler, tc.target, 1, common.RoleRootUser, idParam)
			assert.Contains(t, rootRaw, "proxypass")
			assert.Contains(t, rootRaw, "literal-super-secret")
			assert.NotContains(t, rootRaw, "sk-super-secret")
			editorRaw := callChannelReadHandler(t, tc.handler, tc.target, 3, common.RoleAdminUser, idParam)
			assert.Contains(t, editorRaw, "literal-super-secret")
			assert.NotContains(t, editorRaw, "sk-super-secret")
		})
	}
}

func TestChannelReadOverrideIndicatorWithoutSettings(t *testing.T) {
	setupTaskPluginBindChannelTest(t)
	for _, tc := range []struct {
		name, override string
		want           bool
	}{
		{"override only", `{"hidden":"private-value"}`, true},
		{"blank override", "  \t ", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			channel := &model.Channel{Name: tc.name, Key: "test", ParamOverride: &tc.override}
			require.NoError(t, model.DB.Create(channel).Error)
			raw := callChannelReadHandler(t, GetChannel, "/api/channel/", 2, common.RoleAdminUser, gin.Param{Key: "id", Value: fmt.Sprint(channel.Id)})
			require.Contains(t, raw, tc.name)
			assert.NotContains(t, raw, "private-value")
			assert.Equal(t, tc.want, strings.Contains(raw, `has_param_override\":true`))
		})
	}
}

func TestChannelOverrideIndicatorIgnoresStoredDisplayFlag(t *testing.T) {
	setupTaskPluginBindChannelTest(t)
	setting := `{"has_param_override":true,"pass_through_body_enabled":true,"system_prompt":"private-prompt"}`
	channel := &model.Channel{Name: "manual channel", Key: "test", Setting: &setting}
	require.NoError(t, model.DB.Create(channel).Error)
	for _, role := range []int{common.RoleAdminUser, common.RoleRootUser} {
		raw := callChannelReadHandler(t, GetChannel, "/api/channel/", 2, role, gin.Param{Key: "id", Value: fmt.Sprint(channel.Id)})
		require.Contains(t, raw, "manual channel")
		assert.NotContains(t, raw, "has_param_override")
		assert.Contains(t, raw, "pass_through_body_enabled")
		if role == common.RoleRootUser {
			assert.Contains(t, raw, "private-prompt")
		} else {
			assert.NotContains(t, raw, "private-prompt")
		}
	}
	stored, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.NotNil(t, stored.Setting)
	assert.Equal(t, setting, *stored.Setting)
}

func TestChannelRedactionPreservesStoredConfiguration(t *testing.T) {
	setupTaskPluginBindChannelTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SystemTask{}))
	channel := seedSensitiveChannel(t)
	updated := putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"name":"renamed"}`, channel.Id))
	require.Contains(t, updated.Body.String(), `"success":true`)
	assertNoChannelSecrets(t, updated.Body.String())
	assert.Contains(t, updated.Body.String(), "review-vendor")

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Set("id", 2)
	c.Set("role", common.RoleAdminUser)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/channel/upstream_updates/apply", strings.NewReader(fmt.Sprintf(`{"id":%d,"ignore_models":["new-model"]}`, channel.Id)))
	ApplyChannelUpstreamModelUpdates(c)
	require.Contains(t, recorder.Body.String(), `"success":true`)
	assertNoChannelSecrets(t, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), "old-model")

	stored, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	assert.Equal(t, channel.Setting, stored.Setting)
	assert.Equal(t, channel.HeaderOverride, stored.HeaderOverride)
	assert.Contains(t, stored.OtherSettings, "plugin-secret")
	assert.Equal(t, "renamed", stored.Name)
	denied := putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"setting":"{}"}`, channel.Id))
	assert.Contains(t, denied.Body.String(), `"success":false`)
	reloaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	assert.Equal(t, channel.Setting, reloaded.Setting)
}

func TestChannelReadFailsClosedForMalformedSettings(t *testing.T) {
	setupTaskPluginBindChannelTest(t)
	channel := seedSensitiveChannel(t)
	const invalid = `{"task_plugin_key":"invalid-secret",`
	require.NoError(t, model.DB.Model(channel).Updates(map[string]any{"setting": invalid, "settings": invalid}).Error)
	raw := callChannelReadHandler(t, GetChannel, "/api/channel/", 2, common.RoleAdminUser, gin.Param{Key: "id", Value: fmt.Sprint(channel.Id)})
	assert.Contains(t, raw, "secret-channel")
	assert.NotContains(t, raw, "invalid-secret")
	stored, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.NotNil(t, stored.Setting)
	assert.Equal(t, invalid, *stored.Setting)
	assert.Equal(t, invalid, stored.OtherSettings)
}

func TestManageMultiKeysDoesNotReturnShortKeyPreview(t *testing.T) {
	setupTaskPluginBindChannelTest(t)
	channel := &model.Channel{
		Type:   1,
		Name:   "multi-key-short",
		Key:    "shortkey1\nthis-is-a-longer-key-value\n多字节验证用例-12345678901234567890",
		Models: "gpt-4o",
		Group:  "default",
		ChannelInfo: model.ChannelInfo{
			IsMultiKey:   true,
			MultiKeySize: 3,
		},
	}
	require.NoError(t, model.DB.Create(channel).Error)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Set("id", 2)
	c.Set("role", common.RoleAdminUser)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/channel/multi_key/manage", strings.NewReader(fmt.Sprintf(`{"channel_id":%d,"action":"get_key_status"}`, channel.Id)))
	c.Request.Header.Set("Content-Type", "application/json")
	ManageMultiKeys(c)
	raw := recorder.Body.String()

	assert.Contains(t, raw, `"success":true`)
	assert.NotContains(t, raw, "shortkey1")
	assert.NotContains(t, raw, "shor")
	assert.NotContains(t, raw, "多字节验")
	assert.Contains(t, raw, `"key_preview":"********"`)
	assert.NotContains(t, raw, "this-is-a-longer-key-value")
	assert.Contains(t, raw, "this-is-a-...")
}
