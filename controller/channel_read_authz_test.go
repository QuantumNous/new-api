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
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupChannelReadAuthzTest(t *testing.T) {
	t.Helper()
	wasMaster := common.IsMasterNode
	common.IsMasterNode = true
	previousRedisEnabled := common.RedisEnabled
	common.RedisEnabled = false
	originalDB, originalLogDB := model.DB, model.LOG_DB
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := database.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, database.AutoMigrate(&model.Channel{}, &model.CasbinRule{}, &model.AuthzRole{}, &model.Log{}, &model.AuditLog{}))
	model.DB = database
	model.LOG_DB = database
	require.NoError(t, authz.Init(database))
	t.Cleanup(func() {
		common.IsMasterNode = wasMaster
		common.RedisEnabled = previousRedisEnabled
		model.DB = originalDB
		model.LOG_DB = originalLogDB
	})
}

func seedSensitiveChannel(t *testing.T) *model.Channel {
	t.Helper()
	setting := `{"proxy":"http://proxyuser:proxypass@127.0.0.1:8080","system_prompt":"setting-secret"}`
	headerOverride := `{"X-Custom-Auth":"Bearer literal-super-secret"}`
	paramOverride := `{"api_key":"param-secret"}`
	otherSettings := `{"plugin_config":{"password":"plugin-secret"},"advanced_custom":{"routes":[{"auth":{"type":"header","name":"X-Key","value":"advanced-secret"}}]}}`
	baseURL := "https://api.example.com"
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
	for _, secret := range []string{"proxypass", "setting-secret", "literal-super-secret", "param-secret", "plugin-secret", "advanced-secret"} {
		assert.NotContains(t, raw, secret)
	}
}

func TestChannelReadHidesSensitiveFieldsFromReadersWithoutSensitiveWrite(t *testing.T) {
	setupChannelReadAuthzTest(t)
	channel := seedSensitiveChannel(t)
	idParam := gin.Param{Key: "id", Value: fmt.Sprint(channel.Id)}

	for _, tc := range []struct {
		name    string
		handler gin.HandlerFunc
		target  string
	}{
		{name: "get", handler: GetChannel, target: fmt.Sprintf("/api/channel/%d", channel.Id)},
		{name: "list", handler: GetAllChannels, target: "/api/channel/?p=1&page_size=20"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adminRaw := callChannelReadHandler(t, tc.handler, tc.target, 2, common.RoleAdminUser, idParam)
			assert.Contains(t, adminRaw, "secret-channel")
			assertNoChannelSecrets(t, adminRaw)

			rootRaw := callChannelReadHandler(t, tc.handler, tc.target, 1, common.RoleRootUser, idParam)
			assert.Contains(t, rootRaw, "proxypass")
			assert.Contains(t, rootRaw, "literal-super-secret")
		})
	}
}

func TestManageMultiKeysDoesNotReturnShortKeyPreview(t *testing.T) {
	setupChannelReadAuthzTest(t)
	channel := &model.Channel{
		Type:   1,
		Name:   "multi-key-short",
		Key:    "shortkey1\nthis-is-a-longer-key-value",
		Models: "gpt-4o",
		Group:  "default",
		ChannelInfo: model.ChannelInfo{
			IsMultiKey:   true,
			MultiKeySize: 2,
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
	assert.NotContains(t, raw, "this-is-a-longer-key-value")
	assert.Contains(t, raw, "key_preview")
}
