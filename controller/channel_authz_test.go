package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChannelHasSensitiveChanges(t *testing.T) {
	baseURL := "https://api.example.com"
	headerOverride := `{"Authorization":"Bearer {api_key}"}`
	origin := &model.Channel{
		Type:           1,
		Key:            "old-key",
		BaseURL:        &baseURL,
		HeaderOverride: &headerOverride,
		Models:         "gpt-4o",
		Group:          "default",
	}

	t.Run("non-sensitive routing fields", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Models = "gpt-4o,gpt-4o-mini"
		updated.Group = "vip"

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{
			"models": updated.Models,
			"group":  updated.Group,
		}))
	})

	t.Run("key change", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Key = "new-key"

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"key": updated.Key}))
	})

	t.Run("scheduled test opt out is non-sensitive", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.SkipAutoTest = common.GetPointer(1)

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"skip_auto_test": 1}))
	})

	t.Run("scheduled test opt out does not bypass key permissions", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.SkipAutoTest = common.GetPointer(1)
		updated.Key = "new-key"

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"skip_auto_test": 1, "key": updated.Key}))
	})

	t.Run("base url change", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		newBaseURL := "https://leak.example.com"
		updated.BaseURL = &newBaseURL

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"base_url": newBaseURL}))
	})

	t.Run("header override change", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		newHeaderOverride := `{"X-Key":"{api_key}"}`
		updated.HeaderOverride = &newHeaderOverride

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"header_override": newHeaderOverride}))
	})

	t.Run("omitted sensitive fields do not use zero values", func(t *testing.T) {
		updated := PatchChannel{}
		updated.Id = origin.Id
		updated.Priority = origin.Priority

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"priority": 10}))
	})

	t.Run("unknown field fails closed", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"future_secret_field": "x"}))
	})

	t.Run("status is operational", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Status = common.ChannelStatusManuallyDisabled

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"status": updated.Status}))
	})

	t.Run("read-only fields are ignored by sensitivity check", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Balance = 99
		updated.UsedQuota = 100
		updated.ResponseTime = 200

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{
			"balance":       updated.Balance,
			"used_quota":    updated.UsedQuota,
			"response_time": updated.ResponseTime,
		}))
	})
}

func TestClearChannelReadOnlyFields(t *testing.T) {
	channel := PatchChannel{Channel: model.Channel{
		CreatedTime:        11,
		TestTime:           22,
		ResponseTime:       33,
		Balance:            44.5,
		BalanceUpdatedTime: 55,
		UsedQuota:          66,
		Models:             "gpt-4o",
		Group:              "default",
	}}

	clearChannelReadOnlyFields(&channel, map[string]any{
		"created_time":         channel.CreatedTime,
		"test_time":            channel.TestTime,
		"response_time":        channel.ResponseTime,
		"balance":              channel.Balance,
		"balance_updated_time": channel.BalanceUpdatedTime,
		"used_quota":           channel.UsedQuota,
		"models":               channel.Models,
		"group":                channel.Group,
	})

	assert.Zero(t, channel.CreatedTime)
	assert.Zero(t, channel.TestTime)
	assert.Zero(t, channel.ResponseTime)
	assert.Zero(t, channel.Balance)
	assert.Zero(t, channel.BalanceUpdatedTime)
	assert.Zero(t, channel.UsedQuota)
	assert.Equal(t, "gpt-4o", channel.Models)
	assert.Equal(t, "default", channel.Group)
}

func TestUpdateChannelRejectsStatusField(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(
		http.MethodPut,
		"/api/channel/",
		bytes.NewBufferString(`{"id":1,"status":2}`),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")

	UpdateChannel(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.False(t, response.Success)
}

func TestChannelStatusValidation(t *testing.T) {
	assert.True(t, isManageableChannelStatus(common.ChannelStatusEnabled))
	assert.True(t, isManageableChannelStatus(common.ChannelStatusManuallyDisabled))
	assert.False(t, isManageableChannelStatus(common.ChannelStatusAutoDisabled))
	assert.False(t, isManageableChannelStatus(0))
}

// TestChannelFieldsAreClassified guards the fail-closed sensitivity check: every
// JSON field of PatchChannel (including the embedded model.Channel) must be listed
// in channelSensitiveFields, channelNonSensitiveFields, or
// channelOperationalFields. A newly added field that is left unclassified will
// fail this test, forcing a conscious permission decision instead of silently
// defaulting either way.
func TestChannelFieldsAreClassified(t *testing.T) {
	classified := func(name string) bool {
		if _, ok := channelSensitiveFields[name]; ok {
			return true
		}
		if _, ok := channelNonSensitiveFields[name]; ok {
			return true
		}
		if _, ok := channelOperationalFields[name]; ok {
			return true
		}
		_, ok := channelReadOnlyFields[name]
		return ok
	}

	var collect func(rt reflect.Type) []string
	collect = func(rt reflect.Type) []string {
		var names []string
		for i := 0; i < rt.NumField(); i++ {
			field := rt.Field(i)
			if field.Anonymous && field.Type.Kind() == reflect.Struct {
				names = append(names, collect(field.Type)...)
				continue
			}
			name := strings.Split(field.Tag.Get("json"), ",")[0]
			if name == "" || name == "-" {
				continue
			}
			names = append(names, name)
		}
		return names
	}

	for _, name := range collect(reflect.TypeFor[PatchChannel]()) {
		assert.Truef(t, classified(name),
			"channel field %q is not classified; add it to channelSensitiveFields, channelNonSensitiveFields, channelOperationalFields, or channelReadOnlyFields in channel_authz.go", name)
	}
}

func TestChannelReaderResponses(t *testing.T) {
	setupChannelManagementTest(t)
	common.IsMasterNode = true
	require.NoError(t, model.DB.AutoMigrate(&model.CasbinRule{}, &model.AuthzRole{}))
	require.NoError(t, authz.Init(model.DB))
	row := model.Channel{
		Type: 1, Name: "routing-only", Models: "test-model", Group: "default",
		Key: "short-key\nlong-private-credential", ChannelInfo: model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2},
		Setting:       new(`{"proxy":"http://hidden-proxy","task_extend_plugin_keys":["image"],"pass_through_body_enabled":true,"system_prompt":"hidden-prompt"}`),
		OtherSettings: `{"plugin_config":{"key":"hidden-plugin"},"upstream_model_update_last_detected_models":["pending-model"]}`,
		ParamOverride: new(`{"k":"hidden-param"}`), HeaderOverride: new(`{"X-Key":"hidden-header"}`),
	}
	require.NoError(t, model.DB.Create(&row).Error)
	t.Cleanup(func() { require.NoError(t, model.DB.Unscoped().Delete(&row).Error) })
	id := strconv.Itoa(row.Id)
	request := func(t *testing.T, handler gin.HandlerFunc, path, body string, user, role int) string {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("id", user)
		c.Set("role", role)
		c.Params = gin.Params{{Key: "id", Value: id}}
		method := http.MethodGet
		if body != "" {
			method = http.MethodPost
		}
		c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		handler(c)
		require.Equal(t, http.StatusOK, w.Code)
		require.Contains(t, w.Body.String(), `"success":true`)
		return w.Body.String()
	}
	require.NoError(t, authz.SetUserPermissions(43, authz.PermissionsMap{
		authz.ResourceChannel: {authz.ActionRead: true, authz.ActionSensitiveWrite: true},
	}))
	for user, role := range map[int]int{1: common.RoleRootUser, 43: common.RoleAdminUser} {
		full := request(t, GetChannel, "/api/channel/"+id, "", user, role)
		assert.Contains(t, full, "hidden-plugin")
		assert.Contains(t, full, "hidden-header")
		assert.NotContains(t, full, "short-key")
	}
	for _, tc := range []struct {
		name       string
		handler    gin.HandlerFunc
		path, body string
	}{
		{"list", GetAllChannels, "/api/channel/", ""},
		{"search", SearchChannels, "/api/channel/search?keyword=routing-only", ""},
		{"detail", GetChannel, "/api/channel/" + id, ""},
		{"upstream", ApplyChannelUpstreamModelUpdates, "/api/channel/upstream", fmt.Sprintf(`{"id":%d}`, row.Id)},
		{"keys", ManageMultiKeys, "/api/channel/multi_key", fmt.Sprintf(`{"channel_id":%d,"action":"get_key_status"}`, row.Id)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := request(t, tc.handler, tc.path, tc.body, 2, common.RoleAdminUser)
			assert.NotContains(t, reply, "hidden-")
			assert.NotContains(t, reply, "short-key")
			assert.NotContains(t, reply, "long-private-credential")
			if tc.name == "keys" {
				assert.Contains(t, reply, `"total":2`)
				return
			}
			assert.Contains(t, reply, "pending-model")
			if tc.name != "upstream" {
				assert.Contains(t, reply, "pass_through_body_enabled")
				assert.Contains(t, reply, "task_extend_plugin_keys")
				assert.Contains(t, reply, `"has_param_override":true`)
			}
		})
	}
	rename := putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"name":"renamed"}`, row.Id))
	require.Contains(t, rename.Body.String(), `"success":true`)
	assert.NotContains(t, rename.Body.String(), "hidden-")
	denied := putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"param_override":"{}"}`, row.Id))
	assert.Contains(t, denied.Body.String(), `"success":false`)
	var stored model.Channel
	require.NoError(t, model.DB.First(&stored, row.Id).Error)
	assert.Equal(t, "renamed", stored.Name)
	assert.Equal(t, row.HeaderOverride, stored.HeaderOverride)
	assert.Equal(t, row.ParamOverride, stored.ParamOverride)
	assert.Equal(t, row.Setting, stored.Setting)
	assert.Equal(t, row.Key, stored.Key)
	require.NoError(t, model.DB.Model(&row).Updates(map[string]any{"setting": "hidden-bad", "settings": "hidden-data"}).Error)
	assert.NotContains(t, request(t, GetChannel, "/api/channel/"+id, "", 2, common.RoleAdminUser), "hidden-")
	require.NoError(t, model.DB.First(&stored, row.Id).Error)
	assert.Equal(t, "hidden-data", stored.OtherSettings)
	assert.Equal(t, new("hidden-bad"), stored.Setting)
}
