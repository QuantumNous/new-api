package controller

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/MoeForge/moego/regexp"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/plugins"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupTaskPluginControllerTest(t *testing.T) {
	t.Helper()
	originalDB := model.DB
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, database.AutoMigrate(&model.TaskPlugin{}, &model.Channel{}, &model.Ability{}, &model.Task{}, &model.Option{}))
	model.DB = database
	t.Cleanup(func() { model.DB = originalDB })
}

const lifecyclePluginSource = `
export const meta = {apiVersion: 1, key: "lifecycle-only", name: "Lifecycle", version: "1.0.0", author: {name: "Test"}, models: ["doc"], fetchMode: "per_task"};
export function buildSubmitRequest() { return {}; }
export function parseSubmitResponse() { return {}; }
export function buildQueryRequest() { return {}; }
export function parseTaskResult() { return {}; }
`

func taskPluginControllerTestSource(key, version string) string {
	return fmt.Sprintf(`
export const meta = {apiVersion: 1, key: %q, name: "Test", version: %q, author: {name: "Test"}, models: ["doc-1"], fetchMode: "per_task"};
export function buildSubmitRequest() { return {}; }
export function parseSubmitResponse() { return {}; }
export function buildQueryRequest() { return {}; }
export function parseTaskResult() { return {}; }
`, key, version)
}

// taskPluginControllerModelSource is a task plugin with one model; two
// plugins whose model names differ only in case conflict.
func taskPluginControllerModelSource(key, version, modelName string) string {
	return fmt.Sprintf(`
export const meta = {apiVersion: 1, key: %q, name: "Test", version: %q, author: {name: "Test"}, models: [%q], fetchMode: "per_task"};
export function buildSubmitRequest() { return {}; }
export function parseSubmitResponse() { return {}; }
export function buildQueryRequest() { return {}; }
export function parseTaskResult() { return {}; }
`, key, version, modelName)
}

func cleanupTaskPluginControllerRuntime(t *testing.T, key string) {
	t.Helper()
	t.Cleanup(func() {
		jsplugin.DefaultRegistry.Unregister(key)
		taskPluginSyncState.Lock()
		delete(taskPluginSyncState.hashes, key)
		delete(taskPluginSyncState.errors, key)
		taskPluginSyncState.Unlock()
	})
}

func TestDeleteThirdPartyPluginReportsAssociatedChannelsAndInFlightTasks(t *testing.T) {
	setupTaskPluginControllerTest(t)
	loaded, err := jsplugin.DefaultRegistry.Register(lifecyclePluginSource, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { jsplugin.DefaultRegistry.Unregister("lifecycle-only") })
	require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{Key: loaded.Meta.Key, APIVersion: 1, Version: "1", Source: lifecyclePluginSource, SourceHash: "hash", Enabled: true}))
	baseURL := "https://example.com"
	setting := `{"task_plugin_key":"lifecycle-only"}`
	channel := model.Channel{Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusEnabled, Name: "linked", Models: "doc", Group: "default", BaseURL: &baseURL, Setting: &setting}
	require.NoError(t, channel.Insert())
	require.NoError(t, model.DB.Create(&model.Task{Platform: "lifecycle-only", Status: model.TaskStatusInProgress}).Error)

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Params = gin.Params{{Key: "key", Value: "lifecycle-only"}, {Key: "version", Value: "1"}}
	context.Request = httptest.NewRequest(http.MethodDelete, "/api/plugin/task/lifecycle-only/versions/1", nil)
	DeleteTaskPluginVersion(context)

	assert.Contains(t, recorder.Body.String(), `"name":"linked"`)
	assert.Contains(t, recorder.Body.String(), `"in_flight_count":1`)
}

func TestDisableThirdPartyPluginSupportsCascadeAndForce(t *testing.T) {
	setupTaskPluginControllerTest(t)
	loaded, err := jsplugin.DefaultRegistry.Register(lifecyclePluginSource, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { jsplugin.DefaultRegistry.Unregister("lifecycle-only") })
	require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{Key: loaded.Meta.Key, APIVersion: 1, Version: "1", Source: lifecyclePluginSource, SourceHash: "hash", Enabled: true}))
	baseURL := "https://example.com"
	setting := `{"task_plugin_key":"lifecycle-only"}`
	channel := model.Channel{Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusEnabled, Name: "linked", Models: "doc", Group: "default", BaseURL: &baseURL, Setting: &setting}
	require.NoError(t, channel.Insert())
	gatewaySetting := `{"task_extend_plugin_keys":["lifecycle-only","other"]}`
	gateway := model.Channel{Type: constant.ChannelTypeNewAPI, Status: common.ChannelStatusEnabled, Name: "gateway", Models: "doc,gpt", Group: "default", BaseURL: &baseURL, Setting: &gatewaySetting}
	require.NoError(t, gateway.Insert())
	require.NoError(t, model.DB.Create(&model.Task{Platform: "lifecycle-only", Status: model.TaskStatusSubmitted}).Error)

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Params = gin.Params{{Key: "key", Value: "lifecycle-only"}}
	context.Request = httptest.NewRequest(http.MethodPost, "/api/plugin/task/lifecycle-only/status?cascade=true&force=true", strings.NewReader(`{"enabled":false}`))
	context.Request.Header.Set("Content-Type", "application/json")
	SetTaskPluginStatus(context)

	assert.Contains(t, recorder.Body.String(), `"success":true`)
	assert.Contains(t, recorder.Body.String(), `"disabled_channels":1`)
	assert.Contains(t, recorder.Body.String(), `"unbound_channels":1`)
	updated, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusManuallyDisabled, updated.Status)
	updatedGateway, err := model.GetChannelById(gateway.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusEnabled, updatedGateway.Status, "a gateway channel keeps serving its other traffic")
	assert.Equal(t, []string{"other"}, updatedGateway.GetSetting().TaskExtendPluginKeys, "only the disabled plugin is unbound")
}

// klingFactoryVersion returns the version declared in the embedded kling factory
// manifest so tests do not hardcode a value that moves with every plugin release.
func klingFactoryVersion(t *testing.T) string {
	t.Helper()
	factorySource, err := plugins.Source("kling")
	require.NoError(t, err)
	match := regexp.MustCompile(`version:\s*"([^"]+)"`).FindStringSubmatch(factorySource)
	require.Len(t, match, 2, "kling factory manifest must declare a version")
	return match[1]
}

func setupTaskPluginFactoryDisableTest(t *testing.T) {
	t.Helper()
	setupTaskPluginControllerTest(t)
	originalMap := common.OptionMap
	common.OptionMapRWMutex.Lock()
	common.OptionMap = map[string]string{}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		jsplugin.DefaultRegistry.SetDisabledFactoryKeys(nil)
		common.OptionMapRWMutex.Lock()
		common.OptionMap = originalMap
		common.OptionMapRWMutex.Unlock()
	})
}

func postTaskPluginStatus(t *testing.T, key, query, body string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Params = gin.Params{{Key: "key", Value: key}}
	path := "/api/plugin/task/" + key + "/status"
	if query != "" {
		path += "?" + query
	}
	context.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	context.Request.Header.Set("Content-Type", "application/json")
	SetTaskPluginStatus(context)
	return recorder
}

func listTaskPluginItem(t *testing.T, key string) taskPluginListItem {
	t.Helper()
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/plugin/task", nil)
	ListTaskPlugins(context)
	var response struct {
		Success bool                 `json:"success"`
		Data    []taskPluginListItem `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	for _, item := range response.Data {
		if item.Meta.Key == key {
			return item
		}
	}
	t.Fatalf("task plugin %q not found", key)
	return taskPluginListItem{}
}

func taskPluginOptionsHasKey(t *testing.T, key string) bool {
	t.Helper()
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/task_plugin_options", nil)
	GetTaskPluginOptions(context)
	var response struct {
		Success bool `json:"success"`
		Data    []struct {
			Key string `json:"key"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	for _, option := range response.Data {
		if option.Key == key {
			return true
		}
	}
	return false
}

func TestDisableFactoryPluginPersistsOptionAndHidesFromBindOptions(t *testing.T) {
	setupTaskPluginFactoryDisableTest(t)
	const key = "kling"

	recorder := postTaskPluginStatus(t, key, "", `{"enabled":false}`)
	assert.Contains(t, recorder.Body.String(), `"success":true`)
	assert.Equal(t, []string{key}, setting.GetTaskPluginDisabledFactoryKeys())
	var stored model.Option
	require.NoError(t, model.DB.Where("key = ?", setting.TaskPluginDisabledFactoryKeysKey).First(&stored).Error)
	assert.Equal(t, `["kling"]`, stored.Value)

	item := listTaskPluginItem(t, key)
	assert.Equal(t, "factory", item.Source)
	assert.False(t, item.Enabled)
	assert.Equal(t, "disabled", item.RuntimeStatus)
	assert.False(t, taskPluginOptionsHasKey(t, key))
	_, ok := jsplugin.DefaultRegistry.Get(key)
	assert.False(t, ok)

	recorder = postTaskPluginStatus(t, key, "", `{"enabled":true}`)
	assert.Contains(t, recorder.Body.String(), `"success":true`)
	assert.Empty(t, setting.GetTaskPluginDisabledFactoryKeys())
	item = listTaskPluginItem(t, key)
	assert.True(t, item.Enabled)
	assert.Equal(t, "registered", item.RuntimeStatus)
	assert.True(t, taskPluginOptionsHasKey(t, key))
	_, ok = jsplugin.DefaultRegistry.Get(key)
	assert.True(t, ok)
}

func TestDisableFactoryPluginRespectsInUseGuard(t *testing.T) {
	setupTaskPluginFactoryDisableTest(t)
	const key = "kling"
	baseURL := "https://example.com"
	channelSetting := `{"task_plugin_key":"kling"}`
	channel := model.Channel{Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusEnabled, Name: "linked-factory", Models: "doc", Group: "default", BaseURL: &baseURL, Setting: &channelSetting}
	require.NoError(t, channel.Insert())

	recorder := postTaskPluginStatus(t, key, "", `{"enabled":false}`)
	assert.Contains(t, recorder.Body.String(), `"success":false`)
	assert.Contains(t, recorder.Body.String(), "task plugin is still in use")
	assert.Empty(t, setting.GetTaskPluginDisabledFactoryKeys())
	_, ok := jsplugin.DefaultRegistry.Get(key)
	assert.True(t, ok)
}

func TestDisableFactoryOverrideRowSuppressesBothLayers(t *testing.T) {
	setupTaskPluginFactoryDisableTest(t)
	factorySource, err := plugins.Source("kling")
	require.NoError(t, err)
	factoryVersion := klingFactoryVersion(t)
	overrideSource := strings.Replace(factorySource, `version: "`+factoryVersion+`"`, `version: "`+factoryVersion+`-test-factory-status"`, 1)
	require.NotEqual(t, factorySource, overrideSource, "factory version marker must be found in kling source")
	loaded, err := jsplugin.DefaultRegistry.Register(overrideSource, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { jsplugin.DefaultRegistry.Unregister("kling") })
	plugin := model.TaskPlugin{
		Key: "kling", APIVersion: loaded.Meta.APIVersion, Version: loaded.Meta.Version,
		Source: model.LongText(overrideSource), SourceHash: "test-hash", Enabled: true,
	}
	require.NoError(t, model.SaveTaskPlugin(&plugin))
	require.NoError(t, syncTaskPluginsOnce())

	recorder := postTaskPluginStatus(t, "kling", "", `{"enabled":false}`)
	assert.Contains(t, recorder.Body.String(), `"success":true`)
	assert.Equal(t, []string{"kling"}, setting.GetTaskPluginDisabledFactoryKeys())
	row, err := model.GetTaskPluginVersion("kling", "")
	require.NoError(t, err)
	assert.False(t, row.Enabled)
	item := listTaskPluginItem(t, "kling")
	assert.Equal(t, "override_over_factory", item.Source)
	assert.False(t, item.Enabled)
	assert.Equal(t, "disabled", item.RuntimeStatus)
	assert.False(t, taskPluginOptionsHasKey(t, "kling"))
	_, ok := jsplugin.DefaultRegistry.Get("kling")
	assert.False(t, ok, "factory built-in must not keep serving after the plugin is switched off")

	recorder = postTaskPluginStatus(t, "kling", "", `{"enabled":true}`)
	assert.Contains(t, recorder.Body.String(), `"success":true`)
	assert.Empty(t, setting.GetTaskPluginDisabledFactoryKeys())
	row, err = model.GetTaskPluginVersion("kling", "")
	require.NoError(t, err)
	assert.True(t, row.Enabled)
	got, ok := jsplugin.DefaultRegistry.Get("kling")
	require.True(t, ok)
	assert.Equal(t, loaded.Meta.Version, got.Meta.Version)
	assert.Equal(t, "registered", listTaskPluginItem(t, "kling").RuntimeStatus)

	// Regression: with every kling layer off, a plugin whose model differs from
	// a built-in kling model only by case must upload without a routing conflict.
	recorder = postTaskPluginStatus(t, "kling", "", `{"enabled":false}`)
	require.Contains(t, recorder.Body.String(), `"success":true`)
	cleanupTaskPluginControllerRuntime(t, "kling-shadow")
	const shadowSource = `
export const meta = {apiVersion: 1, key: "kling-shadow", name: "Shadow", version: "1.0.0", author: {name: "Test"}, models: ["KLING-V1"], fetchMode: "per_task"};
export function buildSubmitRequest() { return {}; }
export function parseSubmitResponse() { return {}; }
export function buildQueryRequest() { return {}; }
export function parseTaskResult() { return {}; }
`
	body, err := common.Marshal(map[string]any{"source": shadowSource})
	require.NoError(t, err)
	uploadRecorder := httptest.NewRecorder()
	uploadContext, _ := gin.CreateTestContext(uploadRecorder)
	uploadContext.Request = httptest.NewRequest(http.MethodPost, "/api/plugin/task", strings.NewReader(string(body)))
	uploadContext.Request.Header.Set("Content-Type", "application/json")
	UploadTaskPlugin(uploadContext)
	assert.Contains(t, uploadRecorder.Body.String(), `"success":true`)
	_, ok = jsplugin.DefaultRegistry.Get("kling-shadow")
	assert.True(t, ok)
}

// The shipped alibaba plugin is already larger than a MySQL TEXT column
// (64 KiB), so storing it through the model path the upload endpoint uses and
// reading it back unchanged proves the source and icon columns are not
// truncated. Set TEST_TASK_DB_DIALECT plus TEST_MYSQL_DSN or TEST_POSTGRES_DSN
// to run the same contract against a real MySQL or PostgreSQL server.
func TestTaskPluginSourceAboveMySQLTextLimitRoundTrips(t *testing.T) {
	database, _ := openTaskDialectDatabase(t, &model.TaskPlugin{})
	originalDB := model.DB
	model.DB = database
	t.Cleanup(func() { model.DB = originalDB })

	source, err := plugins.Source("alibaba")
	require.NoError(t, err)
	require.Greater(t, len(source), 65535, "fixture must exceed the MySQL TEXT limit")
	icon := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(strings.Repeat(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`, 2048)))
	require.Greater(t, len(icon), 65535, "icon fixture must exceed the MySQL TEXT limit")

	plugin := model.TaskPlugin{Key: "alibaba", APIVersion: 1, Version: "roundtrip", Source: model.LongText(source), SourceHash: "hash", Enabled: true}
	require.NoError(t, model.SaveTaskPlugin(&plugin))
	// Re-saving the same version attaches the icon through the update path.
	withIcon := model.TaskPlugin{Key: "alibaba", APIVersion: 1, Version: "roundtrip", Source: model.LongText(source), SourceHash: "hash", Icon: model.LongText(icon), Enabled: true}
	require.NoError(t, model.SaveTaskPlugin(&withIcon))

	stored, err := model.GetTaskPluginVersion("alibaba", "roundtrip")
	require.NoError(t, err)
	assert.Equal(t, source, string(stored.Source))
	assert.Equal(t, icon, string(stored.Icon))

	// The 30-second sync poll must not pull these payloads; it reads hashes
	// and fetches source only for rows it has to recompile.
	snapshot, err := model.GetTaskPluginSyncSnapshot()
	require.NoError(t, err)
	require.Len(t, snapshot.Plugins, 1)
	assert.Equal(t, stored.Id, snapshot.Plugins[0].Id)
	assert.Equal(t, "hash", snapshot.Plugins[0].SourceHash)
	assert.Empty(t, snapshot.Plugins[0].Source)
	assert.Empty(t, snapshot.Plugins[0].Icon)
	loaded, err := model.GetTaskPluginSource(snapshot.Plugins[0].Id)
	require.NoError(t, err)
	assert.Equal(t, source, string(loaded))
}

func TestUploadTaskPluginAcceptsSourcesUpToEightMiB(t *testing.T) {
	setupTaskPluginControllerTest(t)
	cleanupTaskPluginControllerRuntime(t, "large-source")
	upload := func(source string) *httptest.ResponseRecorder {
		body, err := common.Marshal(map[string]any{"source": source})
		require.NoError(t, err)
		recorder := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(recorder)
		context.Request = httptest.NewRequest(http.MethodPost, "/api/plugin/task", bytes.NewReader(body))
		context.Request.Header.Set("Content-Type", "application/json")
		UploadTaskPlugin(context)
		return recorder
	}

	// A trailing comment pads a valid plugin past the former 1 MiB cap.
	accepted := taskPluginControllerTestSource("large-source", "1.0.0") + "// " + strings.Repeat("x", 2<<20) + "\n"
	recorder := upload(accepted)
	require.Contains(t, recorder.Body.String(), `"success":true`)
	stored, err := model.GetTaskPluginVersion("large-source", "1.0.0")
	require.NoError(t, err)
	assert.Equal(t, accepted, string(stored.Source))

	rejected := upload(accepted + strings.Repeat("x", 6<<20))
	assert.Contains(t, rejected.Body.String(), `"success":false`)
	assert.Contains(t, rejected.Body.String(), "plugin source exceeds 8 MiB")
	_, err = model.GetTaskPluginVersion("large-source", "2.0.0")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestListTaskPluginsIncludesFactoryWithoutDatabaseRows(t *testing.T) {
	setupTaskPluginControllerTest(t)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/plugin/task", nil)

	ListTaskPlugins(context)

	var response struct {
		Success bool                 `json:"success"`
		Data    []taskPluginListItem `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	var factoryItem *taskPluginListItem
	for i := range response.Data {
		if response.Data[i].Meta.Key == "kling" {
			factoryItem = &response.Data[i]
			break
		}
	}
	require.NotNil(t, factoryItem)
	assert.Equal(t, "factory", factoryItem.Source)
	assert.Equal(t, "registered", factoryItem.RuntimeStatus)
	assert.NotEmpty(t, factoryItem.SourceHash)
}

func TestMasterSwitchEmptiesOptionsAndKeepsList(t *testing.T) {
	setupTaskPluginControllerTest(t)
	originalEnabled := constant.TaskPluginEnabled
	jsplugin.DefaultRegistry.SetEnabled(false)
	t.Cleanup(func() {
		constant.TaskPluginEnabled = originalEnabled
		jsplugin.DefaultRegistry.SetEnabled(originalEnabled)
	})

	assert.False(t, taskPluginOptionsHasKey(t, "kling"))
	item := listTaskPluginItem(t, "kling")
	assert.Equal(t, "factory", item.Source)
	assert.Equal(t, "kling", item.Meta.Key)
}

// The master switch covers task and provider plugin channels only: with it
// off, a plugin's request processing part is still offered and its instances
// are still checked when saved.
func TestMasterSwitchKeepsRequestProcessingPlugins(t *testing.T) {
	setupTaskPluginControllerTest(t)
	originalOptions := common.OptionMap
	common.OptionMap = map[string]string{}
	t.Cleanup(func() { common.OptionMap = originalOptions })
	plugin, err := jsplugin.DefaultRegistry.Register(`export const meta = {apiVersion: 1, key: "rp-master-off", name: "Both", version: "1.0.0", author: {name: "Test"}, models: ["m"], fetchMode: "per_task",
  configSchema: {type: "object", properties: {limit: {type: "integer", title: "Limit", default: 3, minimum: 1}}}};
export function buildSubmitRequest() { return {}; }
export function parseSubmitResponse() { return {}; }
export function buildQueryRequest() { return {}; }
export function parseTaskResult() { return {}; }
export function ingress() { return {action: "continue"}; }
export function validateConfig(config) { if (config.limit === 13) throw new Error("13 is unlucky"); }`, jsplugin.Options{})
	require.NoError(t, err)
	cleanupTaskPluginControllerRuntime(t, plugin.Meta.Key)
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: "[]"}))
	})
	originalEnabled := constant.TaskPluginEnabled
	jsplugin.DefaultRegistry.SetEnabled(false)
	t.Cleanup(func() {
		constant.TaskPluginEnabled = originalEnabled
		jsplugin.DefaultRegistry.SetEnabled(originalEnabled)
	})

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/task_plugin_options", nil)
	GetTaskPluginOptions(c)
	var options struct {
		Data []struct {
			Key       string `json:"key"`
			Task      bool   `json:"task"`
			Provider  bool   `json:"provider"`
			Transform bool   `json:"transform"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &options))
	var listed []string
	for _, option := range options.Data {
		listed = append(listed, option.Key)
		if option.Key == "rp-master-off" {
			assert.True(t, option.Transform)
			assert.False(t, option.Task)
			assert.False(t, option.Provider)
		}
	}
	assert.Contains(t, listed, "rp-master-off")
	assert.NotContains(t, listed, "kling")

	save := func(body string) (int, string) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPut, "/api/request_plugin/instances", strings.NewReader(body))
		c.Set("role", common.RoleRootUser)
		UpdateRequestPluginInstances(c)
		return recorder.Code, recorder.Body.String()
	}
	code, body := save(`{"instances":[{"name":"A","plugin":"rp-master-off","enabled":true,"global":true,"config":{"limit":13}}]}`)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Contains(t, body, "13 is unlucky")
	code, body = save(`{"instances":[{"name":"A","plugin":"rp-master-off","enabled":true,"global":true}]}`)
	require.Equal(t, http.StatusOK, code, body)
	instances := request_plugin_setting.GetInstances()
	require.Len(t, instances, 1)
	assert.JSONEq(t, `{"limit":3}`, string(instances[0].Config))
}

func TestGetTaskPluginOptionsIncludesDescriptionUsageSchemaIconBaseURLAndChannelTypes(t *testing.T) {
	setupTaskPluginControllerTest(t)
	const key = "usage-options-probe"
	source := `
export const meta = {
  apiVersion: 1, key: "usage-options-probe", name: "Usage Options", version: "1.0.0", author: {name: "Test"},
  description: {en: "Video generation via the vendor API", zh: "通过厂商接口生成视频"},
  icon: "text:UO", baseUrl: "http://localhost:9000/",
  channelTypes: [1990, 1991],
  upstreams: ["vendor", "new_api"],
  models: ["usage-options-model"], fetchMode: "per_task",
  usageSchema: {seconds: {type: "number", unit: "second", description: "Video generation unit price"}},
  usageProfiles: [{models:["usage-options-model"],schema:{image_count:{type:"number",unit:"count"}}}]
};
export function buildSubmitRequest() { return {}; }
export function parseSubmitResponse() { return {}; }
export function buildQueryRequest() { return {}; }
export function parseTaskResult() { return {}; }
`
	_, err := jsplugin.DefaultRegistry.Register(source, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { jsplugin.DefaultRegistry.Unregister(key) })

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/task_plugin_options", nil)

	GetTaskPluginOptions(context)

	var response struct {
		Success bool `json:"success"`
		Data    []struct {
			Key           string                               `json:"key"`
			Description   jsplugin.LocalizedText               `json:"description"`
			Icon          string                               `json:"icon"`
			BaseURL       string                               `json:"baseUrl"`
			ChannelTypes  []int                                `json:"channelTypes"`
			Upstreams     []string                             `json:"upstreams"`
			UsageSchema   map[string]jsplugin.UsageFieldSchema `json:"usageSchema"`
			UsageProfiles []jsplugin.UsageProfile              `json:"usageProfiles"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	for _, option := range response.Data {
		if option.Key != key {
			continue
		}
		assert.Equal(t, jsplugin.LocalizedText{"en": "Video generation via the vendor API", "zh": "通过厂商接口生成视频"}, option.Description)
		assert.Equal(t, "second", option.UsageSchema["seconds"].Unit)
		assert.Equal(t, "Video generation unit price", option.UsageSchema["seconds"].Description["en"])
		require.Len(t, option.UsageProfiles, 1)
		assert.Equal(t, []string{"usage-options-model"}, option.UsageProfiles[0].Models)
		assert.Equal(t, "count", option.UsageProfiles[0].Schema["image_count"].Unit)
		assert.Equal(t, "text:UO", option.Icon)
		assert.Equal(t, []int{1990, 1991}, option.ChannelTypes)
		assert.Equal(t, []string{"vendor", "new_api"}, option.Upstreams, "the New API channel form lists only plugins declaring new_api")
		assert.Equal(t, "http://localhost:9000", option.BaseURL, "the drawer prefills the normalized plugin default")
		return
	}
	t.Fatal("task plugin option not found")
}

// The bind options carry what the channel form needs from a provider plugin:
// its channel config schema, key hint, key check, balance hooks, relay paths
// and whether it serves the Responses WebSocket.
func TestGetTaskPluginOptionsReportChannelCapabilities(t *testing.T) {
	setupTaskPluginControllerTest(t)
	const head = `export const meta = {apiVersion: 1, key: %q, name: "Caps", version: "1.0.0", author: {name: "Test"}, relay: %s%s};`
	register := func(key, relay, extra, exports string) {
		_, err := jsplugin.DefaultRegistry.Register(fmt.Sprintf(head, key, relay, extra)+exports, jsplugin.Options{})
		require.NoError(t, err)
		t.Cleanup(func() { jsplugin.DefaultRegistry.Unregister(key) })
	}
	register("caps-full", `[
  {incoming_path: "/v1/responses", upstream_path: "/responses"},
  {incoming_path: "/v1/chat/completions", upstream_path: "/chat-pro", models: ["pro"]},
  {incoming_path: "/v1/chat/completions", upstream_path: "/chat"},
]`, `, channelConfig: {type: "object", properties: {region: {type: "string", title: {en: "Region"}, default: "us"}}}, keyHint: {en: "AccessKey|SecretKey"}`, `
export function checkKey() {}
export function buildBalanceRequest() { return {path: "/balance"}; }
export function parseBalance() { return {unlimited: true}; }
`)
	register("caps-bare", `[{incoming_path: "/v1/chat/completions", upstream_path: "/chat"}]`, "", "")

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/task_plugin_options", nil)
	GetTaskPluginOptions(context)

	var response struct {
		Success bool `json:"success"`
		Data    []struct {
			Key                string                 `json:"key"`
			ChannelConfig      json.RawMessage        `json:"channelConfig"`
			KeyHint            jsplugin.LocalizedText `json:"keyHint"`
			CheckKey           bool                   `json:"checkKey"`
			Balance            bool                   `json:"balance"`
			RelayPaths         []string               `json:"relayPaths"`
			ResponsesWebsocket bool                   `json:"responsesWebsocket"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	found := 0
	for _, option := range response.Data {
		switch option.Key {
		case "caps-full":
			found++
			assert.JSONEq(t, `{"type":"object","properties":{"region":{"type":"string","title":{"en":"Region"},"default":"us"}}}`, string(option.ChannelConfig))
			assert.Equal(t, jsplugin.LocalizedText{"en": "AccessKey|SecretKey"}, option.KeyHint)
			assert.True(t, option.CheckKey)
			assert.True(t, option.Balance)
			assert.Equal(t, []string{"/v1/responses", "/v1/chat/completions"}, option.RelayPaths, "each incoming path once")
			assert.True(t, option.ResponsesWebsocket)
		case "caps-bare":
			found++
			assert.Equal(t, "null", string(option.ChannelConfig))
			assert.Nil(t, option.KeyHint)
			assert.False(t, option.CheckKey)
			assert.False(t, option.Balance)
			assert.Equal(t, []string{"/v1/chat/completions"}, option.RelayPaths)
			assert.False(t, option.ResponsesWebsocket)
		}
	}
	assert.Equal(t, 2, found)
}

// The plugin list, the plugin detail and the bind options report the same
// parts, stage hooks and credential hooks for a version the runtime serves. A
// version it does not serve reports the parts its manifest and exports declare
// and no credential hooks.
func TestTaskPluginPagesReportPartsAndCredentialHooks(t *testing.T) {
	setupTaskPluginControllerTest(t)
	const head = `export const meta = {apiVersion: 1, key: %q, name: "Parts", version: %q, author: {name: "Test"}, %s};`
	const task = `models: ["m"], fetchMode: "per_task"`
	const relay = `relay: [{incoming_path: "/v1/chat/completions", upstream_path: "/chat"}]`
	const taskPart = `
export function buildSubmitRequest() { return {}; }
export function parseSubmitResponse() { return {}; }
export function buildQueryRequest() { return {}; }
export function parseTaskResult() { return {}; }
`
	const configSchema = `name: {en: "Limit", "zh-cn": "限额"}, optional: true, configSchema: {type: "object", properties: {limit: {type: "integer", title: "Limit", default: 3}}},
  samples: [{name: "Try", format: "openai", body: {model: "m", messages: []}, reply: "Hi"}]`
	const stages = "export function egress() {}\nexport function ingress() {}"
	for _, upload := range []struct {
		key, version, manifest, exports string
		enabled                         bool
	}{
		{"parts-task", "1.0.0", task, taskPart + "export function login() {}\nexport function refresh() {}", true},
		{"parts-relay", "1.0.0", relay, "export function login() {}", true},
		{"parts-both", "1.0.0", task + ", " + relay, taskPart, true},
		{"parts-both", "2.0.0", task + ", " + relay, taskPart + "export function login() {}", true},
		{"parts-off", "1.0.0", relay, "export function login() {}", false},
		{"parts-task-off", "1.0.0", task, taskPart + "export function login() {}\nexport function refresh() {}", false},
		{"parts-transform", "1.0.0", configSchema, stages, true},
		{"parts-transform-off", "1.0.0", configSchema, stages, false},
	} {
		cleanupTaskPluginControllerRuntime(t, upload.key)
		source := fmt.Sprintf(head, upload.key, upload.version, upload.manifest) + upload.exports
		recorder := postTaskPluginUpload(t, map[string]any{"source": source, "enabled": upload.enabled})
		require.Contains(t, recorder.Body.String(), `"success":true`, upload.key+"@"+upload.version)
	}
	type flags struct {
		Task           bool     `json:"task"`
		Provider       bool     `json:"provider"`
		Transform      bool     `json:"transform"`
		TransformHooks []string `json:"transform_hooks"`
		Login          bool     `json:"login"`
		Refresh        bool     `json:"refresh"`
	}
	noStages := []string{}
	transformFlags := flags{Transform: true, TransformHooks: []string{"ingress", "egress"}}
	get := func(handler gin.HandlerFunc, key, target string, into any) {
		recorder := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(recorder)
		context.Params = gin.Params{{Key: "key", Value: key}}
		context.Request = httptest.NewRequest(http.MethodGet, target, nil)
		handler(context)
		require.Contains(t, recorder.Body.String(), `"success":true`, target)
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), into))
	}
	var list struct {
		Data []struct {
			Meta struct {
				Key      string          `json:"key"`
				NameI18n json.RawMessage `json:"name_i18n"`
			} `json:"meta"`
			flags
		} `json:"data"`
	}
	var options struct {
		Data []struct {
			Key          string          `json:"key"`
			Name         string          `json:"name"`
			NameI18n     json.RawMessage `json:"name_i18n"`
			ConfigSchema json.RawMessage `json:"configSchema"`
			Optional     *bool           `json:"optional"`
			Samples      json.RawMessage `json:"samples"`
			flags
		} `json:"data"`
	}
	get(ListTaskPlugins, "", "/api/plugin/task", &list)
	get(GetTaskPluginOptions, "", "/api/task_plugin_options", &options)
	listed, offered := map[string]flags{}, map[string]flags{}
	offeredSchemas := map[string]json.RawMessage{}
	offeredOptional := map[string]*bool{}
	listedNames, offeredNames := map[string]json.RawMessage{}, map[string]json.RawMessage{}
	for _, item := range list.Data {
		listed[item.Meta.Key] = item.flags
		listedNames[item.Meta.Key] = item.Meta.NameI18n
	}
	for _, option := range options.Data {
		offered[option.Key] = option.flags
		offeredSchemas[option.Key] = option.ConfigSchema
		offeredOptional[option.Key] = option.Optional
		offeredNames[option.Key] = option.NameI18n
		if option.Key == "parts-transform" {
			assert.Equal(t, "Limit", option.Name)
			// Samples as written, names as locale objects.
			assert.JSONEq(t, `[{"name":{"en":"Try"},"format":"openai","body":{"model":"m","messages":[]},"reply":"Hi"}]`, string(option.Samples))
		} else if strings.HasPrefix(option.Key, "parts-") {
			assert.JSONEq(t, `[]`, string(option.Samples), option.Key)
		}
	}
	for key, want := range map[string]flags{
		"parts-task":      {Task: true, TransformHooks: noStages, Login: true, Refresh: true},
		"parts-relay":     {Provider: true, TransformHooks: noStages, Login: true},
		"parts-both":      {Task: true, Provider: true, TransformHooks: noStages},
		"parts-transform": transformFlags,
	} {
		var detail struct {
			Data flags `json:"data"`
		}
		get(GetTaskPlugin, key, "/api/plugin/task/"+key, &detail)
		assert.Equal(t, want, detail.Data, key)
		assert.Equal(t, want, listed[key], key)
		assert.Equal(t, want, offered[key], key)
	}
	// The instance editor reads the normalized config schema from the detail
	// meta and from the bind options.
	const normalizedSchema = `{"type":"object","properties":{"limit":{"type":"integer","title":{"en":"Limit"},"default":3}}}`
	var transformDetail struct {
		Data struct {
			Meta struct {
				NameI18n     json.RawMessage `json:"name_i18n"`
				ConfigSchema json.RawMessage `json:"configSchema"`
			} `json:"meta"`
		} `json:"data"`
	}
	get(GetTaskPlugin, "parts-transform", "/api/plugin/task/parts-transform", &transformDetail)
	assert.JSONEq(t, normalizedSchema, string(transformDetail.Data.Meta.ConfigSchema))
	assert.JSONEq(t, normalizedSchema, string(offeredSchemas["parts-transform"]))
	assert.Equal(t, "null", string(offeredSchemas["parts-task"]))
	// The request plugin settings read meta.optional from the bind options;
	// a plugin that does not declare it is offered with false.
	for key, want := range map[string]bool{"parts-transform": true, "parts-task": false} {
		require.NotNil(t, offeredOptional[key], key)
		assert.Equal(t, want, *offeredOptional[key], key)
	}
	// A name given in several locales is sent as name_i18n, next to the en
	// name; a plain name sends none.
	const nameI18n = `{"en":"Limit","zh-CN":"限额"}`
	assert.JSONEq(t, nameI18n, string(transformDetail.Data.Meta.NameI18n))
	assert.JSONEq(t, nameI18n, string(listedNames["parts-transform"]))
	assert.JSONEq(t, nameI18n, string(offeredNames["parts-transform"]))
	assert.Nil(t, listedNames["parts-task"])
	assert.Nil(t, offeredNames["parts-task"])

	// A provider plugin, a task plugin and a request processing plugin are
	// switched off, and version 2.0.0 of a fourth is stored but not active.
	for key, want := range map[string]flags{
		"parts-off":           {Provider: true, TransformHooks: noStages},
		"parts-task-off":      {Task: true, TransformHooks: noStages},
		"parts-transform-off": transformFlags,
	} {
		var detail struct {
			Data flags `json:"data"`
		}
		get(GetTaskPlugin, key, "/api/plugin/task/"+key, &detail)
		assert.Equal(t, want, detail.Data, key)
		assert.Equal(t, want, listed[key], key)
		assert.NotContains(t, offered, key)
	}
	var inactive struct {
		Data flags `json:"data"`
	}
	get(GetTaskPlugin, "parts-both", "/api/plugin/task/parts-both?version=2.0.0", &inactive)
	assert.Equal(t, flags{Task: true, Provider: true, TransformHooks: noStages}, inactive.Data)
}

func TestDeleteActiveOverrideFallsBackToFactoryAndDeletesRecord(t *testing.T) {
	setupTaskPluginControllerTest(t)
	factorySource, err := plugins.Source("kling")
	require.NoError(t, err)
	factoryVersion := klingFactoryVersion(t)
	overrideSource := strings.Replace(factorySource, `version: "`+factoryVersion+`"`, `version: "`+factoryVersion+`-test-override"`, 1)
	require.NotEqual(t, factorySource, overrideSource, "factory version marker must be found in kling source")
	loaded, err := jsplugin.DefaultRegistry.Register(overrideSource, jsplugin.Options{Key: "kling", Version: "test-override"})
	require.NoError(t, err)
	t.Cleanup(func() { jsplugin.DefaultRegistry.Unregister("kling") })
	plugin := model.TaskPlugin{
		Key: "kling", APIVersion: loaded.Meta.APIVersion, Version: loaded.Meta.Version,
		Source: model.LongText(overrideSource), SourceHash: "test-hash", Enabled: true,
	}
	require.NoError(t, model.SaveTaskPlugin(&plugin))
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Params = gin.Params{{Key: "key", Value: "kling"}, {Key: "version", Value: loaded.Meta.Version}}
	context.Request = httptest.NewRequest(http.MethodDelete, "/api/plugin/task/kling/versions/"+loaded.Meta.Version, nil)

	DeleteTaskPluginVersion(context)

	assert.Contains(t, recorder.Body.String(), `"success":true`)
	versions, err := model.ListTaskPluginVersions("kling")
	require.NoError(t, err)
	assert.Empty(t, versions)
	runtimePlugin, ok := jsplugin.DefaultRegistry.Get("kling")
	require.True(t, ok)
	assert.NotEqual(t, loaded.Meta.Version, runtimePlugin.Meta.Version)
}

func TestDeleteActiveTaskPluginPromotesEnabledVersionInRuntime(t *testing.T) {
	setupTaskPluginControllerTest(t)
	key := "delete-promote-probe"
	cleanupTaskPluginControllerRuntime(t, key)
	v1Source := taskPluginControllerTestSource(key, "1.0.0")
	v2Source := taskPluginControllerTestSource(key, "2.0.0")
	require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{
		Key: key, APIVersion: 1, Version: "1.0.0", Source: model.LongText(v1Source), SourceHash: "hash-v1", Enabled: true,
	}))
	require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{
		Key: key, APIVersion: 1, Version: "2.0.0", Source: model.LongText(v2Source), SourceHash: "hash-v2", Enabled: true,
	}))
	_, err := jsplugin.DefaultRegistry.Register(v1Source, jsplugin.Options{Key: key, Version: "1.0.0"})
	require.NoError(t, err)
	taskPluginSyncState.Lock()
	taskPluginSyncState.hashes[key] = "hash-v1"
	taskPluginSyncState.errors[key] = "stale compile error"
	taskPluginSyncState.Unlock()

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Params = gin.Params{{Key: "key", Value: key}, {Key: "version", Value: "1.0.0"}}
	context.Request = httptest.NewRequest(http.MethodDelete, "/api/plugin/task/"+key+"/versions/1.0.0", nil)
	DeleteTaskPluginVersion(context)

	assert.Contains(t, recorder.Body.String(), `"success":true`)
	active, err := model.GetTaskPluginVersion(key, "")
	require.NoError(t, err)
	assert.Equal(t, "2.0.0", active.Version)
	runtimePlugin, ok := jsplugin.DefaultRegistry.Get(key)
	require.True(t, ok)
	assert.Equal(t, "2.0.0", runtimePlugin.Meta.Version)
	taskPluginSyncState.Lock()
	syncedHash := taskPluginSyncState.hashes[key]
	_, hasSyncError := taskPluginSyncState.errors[key]
	taskPluginSyncState.Unlock()
	assert.Equal(t, "hash-v2", syncedHash)
	assert.False(t, hasSyncError)
}

func TestUploadTaskPluginRefreshesRuntimeSyncState(t *testing.T) {
	setupTaskPluginControllerTest(t)
	key := "upload-sync-probe"
	cleanupTaskPluginControllerRuntime(t, key)
	source := taskPluginControllerTestSource(key, "1.0.0")
	taskPluginSyncState.Lock()
	taskPluginSyncState.hashes[key] = "stale-hash"
	taskPluginSyncState.errors[key] = "stale compile error"
	taskPluginSyncState.Unlock()
	body, err := common.Marshal(map[string]any{"source": source})
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPost, "/api/plugin/task", strings.NewReader(string(body)))
	context.Request.Header.Set("Content-Type", "application/json")
	UploadTaskPlugin(context)

	assert.Contains(t, recorder.Body.String(), `"success":true`)
	stored, err := model.GetTaskPluginVersion(key, "")
	require.NoError(t, err)
	taskPluginSyncState.Lock()
	syncedHash := taskPluginSyncState.hashes[key]
	_, hasSyncError := taskPluginSyncState.errors[key]
	taskPluginSyncState.Unlock()
	assert.Equal(t, stored.SourceHash, syncedHash)
	assert.False(t, hasSyncError)
}

func TestActivateTaskPluginRefreshesRuntimeSyncState(t *testing.T) {
	setupTaskPluginControllerTest(t)
	key := "activate-sync-probe"
	cleanupTaskPluginControllerRuntime(t, key)
	v1Source := taskPluginControllerTestSource(key, "1.0.0")
	v2Source := taskPluginControllerTestSource(key, "2.0.0")
	require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{
		Key: key, APIVersion: 1, Version: "1.0.0", Source: model.LongText(v1Source), SourceHash: "hash-v1", Enabled: true,
	}))
	require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{
		Key: key, APIVersion: 1, Version: "2.0.0", Source: model.LongText(v2Source), SourceHash: "hash-v2", Enabled: true,
	}))
	_, err := jsplugin.DefaultRegistry.Register(v1Source, jsplugin.Options{Key: key, Version: "1.0.0"})
	require.NoError(t, err)
	taskPluginSyncState.Lock()
	taskPluginSyncState.hashes[key] = "hash-v1"
	taskPluginSyncState.errors[key] = "stale compile error"
	taskPluginSyncState.Unlock()

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Params = gin.Params{{Key: "key", Value: key}}
	context.Request = httptest.NewRequest(http.MethodPost, "/api/plugin/task/"+key+"/activate", strings.NewReader(`{"version":"2.0.0"}`))
	context.Request.Header.Set("Content-Type", "application/json")
	ActivateTaskPlugin(context)

	assert.Contains(t, recorder.Body.String(), `"success":true`)
	runtimePlugin, ok := jsplugin.DefaultRegistry.Get(key)
	require.True(t, ok)
	assert.Equal(t, "2.0.0", runtimePlugin.Meta.Version)
	taskPluginSyncState.Lock()
	syncedHash := taskPluginSyncState.hashes[key]
	_, hasSyncError := taskPluginSyncState.errors[key]
	taskPluginSyncState.Unlock()
	assert.Equal(t, "hash-v2", syncedHash)
	assert.False(t, hasSyncError)
}

// Every change that puts a version into service answers with the prices the
// serving plugin cannot charge, read after the registry sync.
func TestTaskPluginChangesReportPricingIssuesOfServingPlugin(t *testing.T) {
	setupTaskPluginControllerTest(t)
	// Pricing reads need the production key-column quoting.
	previousLogDB := model.LOG_DB
	t.Cleanup(func() { model.LOG_DB = previousLogDB })
	t.Setenv("LOG_SQL_DSN", "")
	require.NoError(t, model.InitLogDB())
	key := "pricing-notice-probe"
	cleanupTaskPluginControllerRuntime(t, key)
	channel := model.Channel{Id: 1, Type: 9100, Status: common.ChannelStatusEnabled, Name: key}
	require.NoError(t, model.DB.Create(&channel).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: "default", Model: "doc-1", ChannelId: 1, Enabled: true}).Error)
	upload := func(version string) string {
		body, err := common.Marshal(map[string]any{"source": strings.Replace(taskPluginControllerTestSource(key, version), "fetchMode:", "channelTypes: [9100], fetchMode:", 1)})
		require.NoError(t, err)
		return string(body)
	}
	unpriced := []model.ModelPricingIssue{{ModelName: "doc-1", PluginKey: key, PluginName: "Test", Reason: model.ModelPricingIssueUnconfigured}}
	statusPath := "/api/plugin/task/" + key + "/status"
	for _, step := range []struct {
		name, method, path, body string
		params                   gin.Params
		handler                  gin.HandlerFunc
		want                     []model.ModelPricingIssue
	}{
		{"first upload serves", http.MethodPost, "/api/plugin/task", upload("1.0.0"), nil, UploadTaskPlugin, unpriced},
		{"later upload waits for activation", http.MethodPost, "/api/plugin/task", upload("2.0.0"), nil, UploadTaskPlugin, nil},
		{"activation", http.MethodPost, "/api/plugin/task/" + key + "/activate", `{"version":"2.0.0"}`, gin.Params{{Key: "key", Value: key}}, ActivateTaskPlugin, unpriced},
		{"switching off", http.MethodPost, statusPath, `{"enabled":false}`, gin.Params{{Key: "key", Value: key}}, SetTaskPluginStatus, nil},
		{"switching on", http.MethodPost, statusPath, `{"enabled":true}`, gin.Params{{Key: "key", Value: key}}, SetTaskPluginStatus, unpriced},
		{"deleting the active version promotes another", http.MethodDelete, "/api/plugin/task/" + key + "/versions/2.0.0", "", gin.Params{{Key: "key", Value: key}, {Key: "version", Value: "2.0.0"}}, DeleteTaskPluginVersion, unpriced},
	} {
		recorder := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(recorder)
		context.Params = step.params
		context.Request = httptest.NewRequest(step.method, step.path, strings.NewReader(step.body))
		context.Request.Header.Set("Content-Type", "application/json")
		step.handler(context)

		var response struct {
			Success bool   `json:"success"`
			Message string `json:"message"`
			Data    struct {
				PricingIssues []model.ModelPricingIssue `json:"pricing_issues"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response), step.name)
		require.True(t, response.Success, "%s: %s", step.name, response.Message)
		assert.Equal(t, step.want, response.Data.PricingIssues, step.name)
	}
	active, err := model.GetTaskPluginVersion(key, "")
	require.NoError(t, err)
	assert.Equal(t, "1.0.0", active.Version)
}

// A plugin switched off keeps its saved prices for when it is switched back
// on, whether its override row is stored disabled or its built-in sits in the
// disabled set: prices for models its installed version declares are not
// issues, and none of its models counts as unpriced. Prices turn stale once the
// installed version stops declaring the model or the plugin is gone.
func TestSwitchedOffPluginPricesAreNotPricingIssues(t *testing.T) {
	setupTaskPluginFactoryDisableTest(t)
	// Pricing reads need the production key-column quoting.
	previousLogDB := model.LOG_DB
	t.Cleanup(func() { model.LOG_DB = previousLogDB })
	t.Setenv("LOG_SQL_DSN", "")
	require.NoError(t, model.InitLogDB())
	savedConfig := config.GlobalConfig.ExportAllConfigs()
	t.Cleanup(func() { require.NoError(t, config.GlobalConfig.LoadFromDB(savedConfig)) })
	key := "pricing-off-probe"
	cleanupTaskPluginControllerRuntime(t, key)
	body, err := common.Marshal(map[string]any{"source": taskPluginControllerTestSource(key, "1.0.0")})
	require.NoError(t, err)
	upload := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(upload)
	context.Request = httptest.NewRequest(http.MethodPost, "/api/plugin/task", strings.NewReader(string(body)))
	context.Request.Header.Set("Content-Type", "application/json")
	UploadTaskPlugin(context)
	require.Contains(t, upload.Body.String(), `"success":true`)
	var kling jsplugin.Meta
	for _, meta := range jsplugin.DefaultRegistry.Snapshot().Factory {
		if meta.Key == "kling" {
			kling = meta
		}
	}
	require.NotEmpty(t, kling.Models)
	_, live := jsplugin.DefaultRegistry.Get("kling")
	require.True(t, live)
	// Live plugins, built-ins included, have nothing to price before a channel
	// serves their models or a provider price is saved.
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{billing_setting.PluginBillingExprOption: `{}`}))
	freshIssues, err := model.GetModelPricingIssues("")
	require.NoError(t, err)
	assert.Empty(t, freshIssues)
	require.NoError(t, model.DB.Create(&model.Channel{Id: 1, Type: constant.ChannelTypeKling, Status: common.ChannelStatusEnabled, Name: "kling"}).Error)
	for _, name := range kling.Models {
		require.NoError(t, model.DB.Create(&model.Ability{Group: "default", Model: name, ChannelId: 1, Enabled: true}).Error)
	}
	prices, err := common.Marshal(map[string]string{
		key + "::doc-1":              `tier("base", u("units") * 0.1)`,
		key + "::retired-model":      `tier("base", u("units") * 0.1)`,
		"kling::" + kling.Models[0]:  `tier("base", u("units") * 0.1)`,
		"kling::kling-retired-model": `tier("base", u("units") * 0.1)`,
	})
	require.NoError(t, err)
	require.NoError(t, model.DB.Save(&model.Option{Key: billing_setting.PluginBillingExprOption, Value: string(prices)}).Error)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{billing_setting.PluginBillingExprOption: string(prices)}))
	readIssues := func() []model.ModelPricingIssue {
		recorder := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(recorder)
		context.Request = httptest.NewRequest(http.MethodGet, "/api/option/model_pricing/issues", nil)
		GetModelPricingIssues(context)
		var response struct {
			Success bool                      `json:"success"`
			Data    []model.ModelPricingIssue `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
		require.True(t, response.Success)
		return slices.DeleteFunc(response.Data, func(issue model.ModelPricingIssue) bool {
			return issue.PluginKey != key && issue.PluginKey != "kling"
		})
	}
	unpricedKling := func(issue model.ModelPricingIssue) bool {
		return issue.PluginKey == "kling" && issue.Reason == model.ModelPricingIssueUnconfigured
	}
	if len(kling.Models) > 1 {
		require.True(t, slices.ContainsFunc(readIssues(), unpricedKling), "a serving built-in reports its unpriced models")
	}

	for _, plugin := range []string{key, "kling"} {
		require.Contains(t, postTaskPluginStatus(t, plugin, "", `{"enabled":false}`).Body.String(), `"success":true`)
	}
	row, err := model.GetTaskPluginVersion(key, "")
	require.NoError(t, err)
	require.False(t, row.Enabled)
	require.Equal(t, []string{"kling"}, setting.GetTaskPluginDisabledFactoryKeys())
	_, serving := jsplugin.DefaultRegistry.Get("kling")
	require.False(t, serving)
	// A plugin missing from the live generation is named by its key.
	stale := func(name, plugin string) model.ModelPricingIssue {
		return model.ModelPricingIssue{ModelName: name, PluginKey: plugin, PluginName: plugin, Reason: model.ModelPricingIssueStale}
	}
	assert.Equal(t, []model.ModelPricingIssue{stale("kling-retired-model", "kling"), stale("retired-model", key)}, readIssues())

	remove := httptest.NewRecorder()
	context, _ = gin.CreateTestContext(remove)
	context.Params = gin.Params{{Key: "key", Value: key}, {Key: "version", Value: "1.0.0"}}
	context.Request = httptest.NewRequest(http.MethodDelete, "/api/plugin/task/"+key+"/versions/1.0.0", nil)
	DeleteTaskPluginVersion(context)
	require.Contains(t, remove.Body.String(), `"success":true`)
	assert.Equal(t, []model.ModelPricingIssue{stale("doc-1", key), stale("kling-retired-model", "kling"), stale("retired-model", key)}, readIssues())
}

func TestSyncTaskPluginsPublishesOneGenerationForWholeBatch(t *testing.T) {
	setupTaskPluginControllerTest(t)
	firstKey := "batch-sync-first"
	secondKey := "batch-sync-second"
	cleanupTaskPluginControllerRuntime(t, firstKey)
	cleanupTaskPluginControllerRuntime(t, secondKey)
	firstSource := taskPluginControllerTestSource(firstKey, "1.0.0")
	secondSource := taskPluginControllerTestSource(secondKey, "1.0.0")
	require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{
		Key: firstKey, APIVersion: 1, Version: "1.0.0", Source: model.LongText(firstSource), SourceHash: "first-hash", Enabled: true,
	}))
	require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{
		Key: secondKey, APIVersion: 1, Version: "1.0.0", Source: model.LongText(secondSource), SourceHash: "second-hash", Enabled: true,
	}))
	before := jsplugin.DefaultRegistry.Generation().Number

	SyncTaskPluginsOnce()

	assert.Equal(t, before+1, jsplugin.DefaultRegistry.Generation().Number)
	_, firstRegistered := jsplugin.DefaultRegistry.Get(firstKey)
	_, secondRegistered := jsplugin.DefaultRegistry.Get(secondKey)
	assert.True(t, firstRegistered)
	assert.True(t, secondRegistered)

	published := jsplugin.DefaultRegistry.Generation()
	SyncTaskPluginsOnce()
	assert.Same(t, published, jsplugin.DefaultRegistry.Generation())
}

func TestTaskPluginRuntimeExposesDatabaseRevisionAheadOfLocalGeneration(t *testing.T) {
	setupTaskPluginControllerTest(t)
	key := "runtime-revision-probe"
	cleanupTaskPluginControllerRuntime(t, key)
	taskPluginSyncState.Lock()
	previousRebuild := taskPluginSyncState.lastRebuild
	taskPluginSyncState.Unlock()
	t.Cleanup(func() {
		taskPluginSyncState.Lock()
		taskPluginSyncState.lastRebuild = previousRebuild
		taskPluginSyncState.Unlock()
	})

	v1Source := taskPluginControllerTestSource(key, "1.0.0")
	require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{
		Key: key, APIVersion: 1, Version: "1.0.0",
		Source: model.LongText(v1Source), SourceHash: "runtime-v1", Enabled: true,
	}))
	require.NoError(t, syncTaskPluginsOnce())
	localGeneration := jsplugin.DefaultRegistry.Generation().Number
	taskPluginSyncState.Lock()
	syncedRevision := taskPluginSyncState.lastRebuild.DatabaseRevision
	taskPluginSyncState.Unlock()

	v2Source := taskPluginControllerTestSource(key, "2.0.0")
	require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{
		Key: key, APIVersion: 1, Version: "2.0.0",
		Source: model.LongText(v2Source), SourceHash: "runtime-v2", Enabled: true,
	}))
	require.NoError(t, model.ActivateTaskPlugin(key, "2.0.0"))

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/plugin/task/runtime/status", nil)
	GetTaskPluginRuntime(context)

	var response struct {
		Success bool                    `json:"success"`
		Data    taskPluginRuntimeStatus `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	assert.Equal(t, localGeneration, response.Data.CurrentGeneration)
	assert.NotZero(t, response.Data.GenerationPublishedAt)
	assert.NotEqual(t, syncedRevision, response.Data.DatabaseRevision)
	assert.Equal(t, "success", response.Data.LastRebuild.Status)
	assert.Equal(t, syncedRevision, response.Data.LastRebuild.DatabaseRevision)
	assert.Empty(t, response.Data.PluginErrors)

	active, ok := jsplugin.DefaultRegistry.Get(key)
	require.True(t, ok)
	assert.Equal(t, "1.0.0", active.Meta.Version)
}

func TestTaskPluginRuntimeReportsPluginLevelCompileErrors(t *testing.T) {
	setupTaskPluginControllerTest(t)
	key := "runtime-error-probe"
	cleanupTaskPluginControllerRuntime(t, key)
	taskPluginSyncState.Lock()
	previousRebuild := taskPluginSyncState.lastRebuild
	taskPluginSyncState.Unlock()
	t.Cleanup(func() {
		taskPluginSyncState.Lock()
		taskPluginSyncState.lastRebuild = previousRebuild
		taskPluginSyncState.Unlock()
	})
	require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{
		Key: key, APIVersion: 1, Version: "1.0.0",
		Source: "export const meta = {", SourceHash: "broken-source", Enabled: true,
	}))
	require.NoError(t, syncTaskPluginsOnce())

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/plugin/task/runtime/status", nil)
	GetTaskPluginRuntime(context)

	var response struct {
		Success bool                    `json:"success"`
		Data    taskPluginRuntimeStatus `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	assert.Equal(t, "partial", response.Data.LastRebuild.Status)
	assert.Equal(t, response.Data.DatabaseRevision, response.Data.LastRebuild.DatabaseRevision)
	assert.GreaterOrEqual(t, response.Data.LastRebuild.PluginErrorCount, 1)
	assert.NotEmpty(t, response.Data.PluginErrors[key])
	_, registered := jsplugin.DefaultRegistry.Get(key)
	assert.False(t, registered)
	// The node registry lists the plugin this node failed to load.
	assert.Equal(t, response.Data.PluginErrors[key], service.NodeSyncStates()[model.SyncTopicPlugins].Errors[key])
}

func TestTaskPluginRuntimeSurvivesDatabaseSyncFailure(t *testing.T) {
	setupTaskPluginControllerTest(t)
	key := "runtime-database-failure"
	cleanupTaskPluginControllerRuntime(t, key)
	taskPluginSyncState.Lock()
	previousRebuild := taskPluginSyncState.lastRebuild
	taskPluginSyncState.Unlock()
	t.Cleanup(func() {
		taskPluginSyncState.Lock()
		taskPluginSyncState.lastRebuild = previousRebuild
		taskPluginSyncState.Unlock()
	})

	source := taskPluginControllerTestSource(key, "1.0.0")
	require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{
		Key: key, APIVersion: 1, Version: "1.0.0",
		Source: model.LongText(source), SourceHash: "runtime-database-v1", Enabled: true,
	}))
	require.NoError(t, syncTaskPluginsOnce())
	generation := jsplugin.DefaultRegistry.Generation().Number
	taskPluginSyncState.Lock()
	syncedRevision := taskPluginSyncState.lastRebuild.DatabaseRevision
	taskPluginSyncState.Unlock()

	sqlDatabase, err := model.DB.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDatabase.Close())
	require.Error(t, syncTaskPluginsOnce())

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/plugin/task/runtime/status", nil)
	GetTaskPluginRuntime(context)

	var response struct {
		Success bool                    `json:"success"`
		Data    taskPluginRuntimeStatus `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	assert.Equal(t, generation, response.Data.CurrentGeneration)
	assert.Equal(t, syncedRevision, response.Data.DatabaseRevision)
	assert.Equal(t, "database snapshot unavailable", response.Data.DatabaseError)
	assert.Equal(t, "failed", response.Data.LastRebuild.Status)
	assert.Equal(t, syncedRevision, response.Data.LastRebuild.DatabaseRevision)
	assert.Contains(t, response.Data.LastRebuild.Error, "sync task plugins")
}

func TestSyncTaskPluginsCachesRejectedDesiredSourceWithoutLosingIncumbent(t *testing.T) {
	setupTaskPluginControllerTest(t)
	pluginKey := "sync-retained-plugin"
	ownerKey := "sync-retained-owner"
	cleanupTaskPluginControllerRuntime(t, pluginKey)
	cleanupTaskPluginControllerRuntime(t, ownerKey)
	v1Source := taskPluginControllerModelSource(pluginKey, "1.0.0", "retained-v1")
	v2Source := taskPluginControllerModelSource(pluginKey, "2.0.0", "OWNED-MODEL")
	ownerSource := taskPluginControllerModelSource(ownerKey, "1.0.0", "owned-model")
	require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{
		Key: pluginKey, APIVersion: 1, Version: "1.0.0", Source: model.LongText(v1Source), SourceHash: "retained-v1", Enabled: true,
	}))
	require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{
		Key: ownerKey, APIVersion: 1, Version: "1.0.0", Source: model.LongText(ownerSource), SourceHash: "owner-v1", Enabled: true,
	}))
	require.NoError(t, syncTaskPluginsOnce())

	incumbent, ok := jsplugin.DefaultRegistry.Get(pluginKey)
	require.True(t, ok)
	require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{
		Key: pluginKey, APIVersion: 1, Version: "2.0.0", Source: model.LongText(v2Source), SourceHash: "retained-v2", Enabled: true,
	}))
	require.NoError(t, model.ActivateTaskPlugin(pluginKey, "2.0.0"))

	require.NoError(t, syncTaskPluginsOnce())
	rejectedGeneration := jsplugin.DefaultRegistry.Generation()
	for range 2 {
		require.NoError(t, syncTaskPluginsOnce())
		active, found := jsplugin.DefaultRegistry.Get(pluginKey)
		require.True(t, found)
		assert.Same(t, incumbent, active)
		assert.Equal(t, "2.0.0", jsplugin.DefaultRegistry.OverridePlugins()[pluginKey].Meta.Version)
		assert.Same(t, incumbent, jsplugin.DefaultRegistry.ActiveOverridePlugins()[pluginKey])
		assert.Contains(t, jsplugin.DefaultRegistry.RoutingErrors()[pluginKey], `model "OWNED-MODEL" conflicts`)
		nodeError := service.NodeSyncStates()[model.SyncTopicPlugins].Errors[pluginKey]
		assert.Contains(t, nodeError, `model "OWNED-MODEL" conflicts`)
		taskPluginSyncState.Lock()
		assert.Equal(t, "retained-v2", taskPluginSyncState.hashes[pluginKey])
		taskPluginSyncState.Unlock()
		assert.Same(t, rejectedGeneration, jsplugin.DefaultRegistry.Generation())
	}

	require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{
		Key: ownerKey, APIVersion: 1, Version: "2.0.0",
		Source: model.LongText(taskPluginControllerModelSource(ownerKey, "2.0.0", "owner-v2")), SourceHash: "owner-v2", Enabled: true,
	}))
	require.NoError(t, model.ActivateTaskPlugin(ownerKey, "2.0.0"))
	require.NoError(t, syncTaskPluginsOnce())
	active, ok := jsplugin.DefaultRegistry.Get(pluginKey)
	require.True(t, ok)
	assert.Equal(t, "2.0.0", active.Meta.Version)
	assert.NotContains(t, jsplugin.DefaultRegistry.RoutingErrors(), pluginKey)
	assert.NotContains(t, service.NodeSyncStates()[model.SyncTopicPlugins].Errors, pluginKey)
}

const dryRunPluginSource = `
export const meta = {apiVersion: 1, key: "dryrun-probe", name: "DryRun", version: "1.0.0", author: {name: "Test"}, models: ["doc-1"], fetchMode: "per_task"};
export function buildSubmitRequest(payload) {
	if (!payload || !payload.model) { throw new Error("model required"); }
	return {model: payload.model};
}
export function parseSubmitResponse() { return {}; }
export function buildQueryRequest() { return {}; }
export function parseTaskResult() { return {}; }
export const native = { info: function(ctx, task) { return "task:" + task.id; } };
`

func runTaskPluginDryRun(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Params = gin.Params{{Key: "key", Value: "dryrun-probe"}}
	context.Request = httptest.NewRequest(http.MethodPost, "/api/plugin/task/dryrun-probe/dryrun", strings.NewReader(body))
	context.Request.Header.Set("Content-Type", "application/json")
	DryRunTaskPlugin(context)
	return recorder
}

func TestDryRunTaskPluginExecutesHookAndRendererMember(t *testing.T) {
	setupTaskPluginControllerTest(t)
	require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{Key: "dryrun-probe", APIVersion: 1, Version: "1.0.0", Source: dryRunPluginSource, SourceHash: "hash", Enabled: true}))

	hookRecorder := runTaskPluginDryRun(t, `{"hook":"buildSubmitRequest","args":[{"model":"doc-1"}]}`)
	assert.Contains(t, hookRecorder.Body.String(), `"success":true`)
	assert.Contains(t, hookRecorder.Body.String(), `"model":"doc-1"`)

	memberRecorder := runTaskPluginDryRun(t, `{"hook":"native","member":"info","args":[{}, {"id":"t-1"}]}`)
	assert.Contains(t, memberRecorder.Body.String(), `"success":true`)
	assert.Contains(t, memberRecorder.Body.String(), "task:t-1")
}

func TestDryRunTaskPluginReportsUnknownHook(t *testing.T) {
	setupTaskPluginControllerTest(t)
	require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{Key: "dryrun-probe", APIVersion: 1, Version: "1.0.0", Source: dryRunPluginSource, SourceHash: "hash", Enabled: true}))

	recorder := runTaskPluginDryRun(t, `{"hook":"missingHook"}`)

	assert.Contains(t, recorder.Body.String(), `"success":false`)
	assert.Contains(t, recorder.Body.String(), `plugin export \"missingHook\" not found`)
}

func TestDryRunTaskPluginSurfacesBadArgumentErrors(t *testing.T) {
	setupTaskPluginControllerTest(t)
	require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{Key: "dryrun-probe", APIVersion: 1, Version: "1.0.0", Source: dryRunPluginSource, SourceHash: "hash", Enabled: true}))

	malformedRecorder := runTaskPluginDryRun(t, `{"hook":"buildSubmitRequest","args":[{`)
	assert.Contains(t, malformedRecorder.Body.String(), `"success":false`)

	rejectedRecorder := runTaskPluginDryRun(t, `{"hook":"buildSubmitRequest","args":[{}]}`)
	assert.Contains(t, rejectedRecorder.Body.String(), `"success":false`)
	assert.Contains(t, rejectedRecorder.Body.String(), "model required")
}

func TestUploadTaskPluginPreflightConflict(t *testing.T) {
	setupTaskPluginControllerTest(t)
	enabledFalse := false
	tests := []struct {
		name        string
		key         string
		enabled     *bool
		force       bool
		wantSuccess bool
		wantError   string
	}{
		{
			name:      "enabled conflict rejected",
			key:       "preflight-reject",
			wantError: "conflicts with plugin kling",
		},
		{
			name:      "force does not bypass a conflict",
			key:       "preflight-force",
			force:     true,
			wantError: "conflicts with plugin kling",
		},
		{
			name:        "disabled skips preflight",
			key:         "preflight-disabled",
			enabled:     &enabledFalse,
			wantSuccess: true,
		},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			cleanupTaskPluginControllerRuntime(t, testCase.key)
			source := taskPluginControllerModelSource(testCase.key, "1.0.0", "KLING-V3")
			payload := map[string]any{"source": source}
			if testCase.enabled != nil {
				payload["enabled"] = *testCase.enabled
			}
			if testCase.force {
				payload["force"] = true
			}
			body, err := common.Marshal(payload)
			require.NoError(t, err)
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Request = httptest.NewRequest(http.MethodPost, "/api/plugin/task", strings.NewReader(string(body)))
			context.Request.Header.Set("Content-Type", "application/json")

			UploadTaskPlugin(context)

			if testCase.wantSuccess {
				assert.Contains(t, recorder.Body.String(), `"success":true`)
				stored, err := model.GetTaskPluginVersion(testCase.key, "")
				require.NoError(t, err)
				assert.False(t, stored.Enabled)
				return
			}
			assert.Contains(t, recorder.Body.String(), `"success":false`)
			assert.Contains(t, recorder.Body.String(), testCase.wantError)
			assert.Contains(t, recorder.Body.String(), "kling")
			var count int64
			require.NoError(t, model.DB.Model(&model.TaskPlugin{}).Where("key = ?", testCase.key).Count(&count).Error)
			assert.Zero(t, count)
		})
	}
}

func taskPluginControllerRouteSource(key, version, routePath string) string {
	return fmt.Sprintf(`
export const meta = {apiVersion: 1, key: %q, name: "Test", version: %q, author: {name: "Test"}, models: ["doc-1"], fetchMode: "per_task",
	routes: [{method: "POST", path: %q, type: "submit", decode: "createJob", render: "jobCreated"}]};
export const native = {
	createJob(ctx) { return {kind: "submit", model: ctx.body.value.model, requestBody: ctx.body.value}; },
	jobCreated(ctx, task) { return {id: task.task_id}; },
};
export function buildSubmitRequest() { return {}; }
export function parseSubmitResponse() { return {}; }
export function buildQueryRequest() { return {}; }
export function parseTaskResult() { return {}; }
`, key, version, routePath)
}

func postTaskPluginUpload(t *testing.T, payload map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	body, err := common.Marshal(payload)
	require.NoError(t, err)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPost, "/api/plugin/task", strings.NewReader(string(body)))
	context.Request.Header.Set("Content-Type", "application/json")
	UploadTaskPlugin(context)
	return recorder
}

func deleteTaskPluginVersionRequest(t *testing.T, key, version string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Params = gin.Params{{Key: "key", Value: key}, {Key: "version", Value: version}}
	context.Request = httptest.NewRequest(http.MethodDelete, "/api/plugin/task/"+key+"/versions/"+version, nil)
	DeleteTaskPluginVersion(context)
	return recorder
}

// The plugin list and detail name the declared routes the gateway leaves to
// the /{key} address, for the version that serves.
func TestTaskPluginListAndDetailReportSkippedRoutes(t *testing.T) {
	setupTaskPluginControllerTest(t)
	cleanupTaskPluginControllerRuntime(t, "skipped-probe")
	// Stands in for the router, which skips a route a host route answers
	// first.
	require.NoError(t, jsplugin.DefaultRegistry.SetGenerationPreparer(func(candidate, _ *jsplugin.RoutingGeneration) (jsplugin.PreparedRoutingGeneration, error) {
		var skipped []jsplugin.SkippedRoute
		if plugin, ok := candidate.Get("skipped-probe"); ok {
			skipped = append(skipped, jsplugin.SkippedRoute{PluginKey: "skipped-probe", Route: plugin.Meta.Routes[0], Reason: "host_route"})
		}
		return jsplugin.PreparedRoutingGeneration{Generation: candidate.WithSkippedRoutes(skipped)}, nil
	}))
	t.Cleanup(func() { require.NoError(t, jsplugin.DefaultRegistry.SetGenerationPreparer(nil)) })
	require.Contains(t, postTaskPluginUpload(t, map[string]any{"source": taskPluginControllerRouteSource("skipped-probe", "1.0.0", "/v1/videos/probe")}).Body.String(), `"success":true`)

	assert.Equal(t, []string{"POST /v1/videos/probe"}, listTaskPluginItem(t, "skipped-probe").SkippedRoutes)
	assert.Equal(t, []string{}, listTaskPluginItem(t, "doubao").SkippedRoutes)
	for key, want := range map[string][]string{"skipped-probe": {"POST /v1/videos/probe"}, "doubao": {}} {
		recorder := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(recorder)
		context.Params = gin.Params{{Key: "key", Value: key}}
		context.Request = httptest.NewRequest(http.MethodGet, "/api/plugin/task/"+key, nil)
		GetTaskPlugin(context)
		var response struct {
			Data taskPluginDetail `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
		assert.Equal(t, want, response.Data.SkippedRoutes, key)
	}
}

// With two enabled plugins whose routing conflicts, the restart order would
// pick the one that serves. Every path that puts a plugin into service refuses
// a conflict and changes nothing.
func TestTaskPluginSwitchOnPathsRejectRoutingConflicts(t *testing.T) {
	t.Run("switching on a stored plugin", func(t *testing.T) {
		setupTaskPluginControllerTest(t)
		cleanupTaskPluginControllerRuntime(t, "conflict-zeta")
		cleanupTaskPluginControllerRuntime(t, "conflict-alpha")
		require.Contains(t, postTaskPluginUpload(t, map[string]any{"source": taskPluginControllerModelSource("conflict-zeta", "1.0.0", "conflict-model")}).Body.String(), `"success":true`)
		require.Contains(t, postTaskPluginUpload(t, map[string]any{"source": taskPluginControllerModelSource("conflict-alpha", "1.0.0", "CONFLICT-MODEL"), "enabled": false}).Body.String(), `"success":true`)

		recorder := postTaskPluginStatus(t, "conflict-alpha", "", `{"enabled":true}`)
		assert.Contains(t, recorder.Body.String(), `"success":false`)
		assert.Contains(t, recorder.Body.String(), "conflicts with plugin conflict-alpha")
		assert.Contains(t, recorder.Body.String(), "conflict-zeta")
		stored, err := model.GetTaskPluginVersion("conflict-alpha", "")
		require.NoError(t, err)
		assert.False(t, stored.Enabled)

		require.Contains(t, postTaskPluginStatus(t, "conflict-zeta", "", `{"enabled":false}`).Body.String(), `"success":true`)
		assert.Contains(t, postTaskPluginStatus(t, "conflict-alpha", "", `{"enabled":true}`).Body.String(), `"success":true`)
		_, ok := jsplugin.DefaultRegistry.Get("conflict-alpha")
		assert.True(t, ok)
	})

	t.Run("switching on a factory built-in", func(t *testing.T) {
		setupTaskPluginFactoryDisableTest(t)
		cleanupTaskPluginControllerRuntime(t, "kling-rival")
		require.Contains(t, postTaskPluginStatus(t, "kling", "", `{"enabled":false}`).Body.String(), `"success":true`)
		// With the built-in off, another plugin may take its model name.
		require.Contains(t, postTaskPluginUpload(t, map[string]any{"source": taskPluginControllerModelSource("kling-rival", "1.0.0", "KLING-V3")}).Body.String(), `"success":true`)

		recorder := postTaskPluginStatus(t, "kling", "", `{"enabled":true}`)
		assert.Contains(t, recorder.Body.String(), `"success":false`)
		assert.Contains(t, recorder.Body.String(), "conflicts with plugin kling")
		assert.Equal(t, []string{"kling"}, setting.GetTaskPluginDisabledFactoryKeys())
		_, ok := jsplugin.DefaultRegistry.Get("kling")
		assert.False(t, ok)

		require.Contains(t, postTaskPluginStatus(t, "kling-rival", "", `{"enabled":false}`).Body.String(), `"success":true`)
		assert.Contains(t, postTaskPluginStatus(t, "kling", "", `{"enabled":true}`).Body.String(), `"success":true`)
		_, ok = jsplugin.DefaultRegistry.Get("kling")
		assert.True(t, ok)
	})

	t.Run("activating a version", func(t *testing.T) {
		setupTaskPluginControllerTest(t)
		cleanupTaskPluginControllerRuntime(t, "activate-conflict")
		cleanupTaskPluginControllerRuntime(t, "activate-rival")
		require.Contains(t, postTaskPluginUpload(t, map[string]any{"source": taskPluginControllerModelSource("activate-rival", "1.0.0", "activate-model")}).Body.String(), `"success":true`)
		require.Contains(t, postTaskPluginUpload(t, map[string]any{"source": taskPluginControllerTestSource("activate-conflict", "1.0.0")}).Body.String(), `"success":true`)
		require.Contains(t, postTaskPluginUpload(t, map[string]any{"source": taskPluginControllerModelSource("activate-conflict", "2.0.0", "ACTIVATE-MODEL"), "enabled": false}).Body.String(), `"success":true`)

		recorder := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(recorder)
		context.Params = gin.Params{{Key: "key", Value: "activate-conflict"}}
		context.Request = httptest.NewRequest(http.MethodPost, "/api/plugin/task/activate-conflict/activate", strings.NewReader(`{"version":"2.0.0"}`))
		context.Request.Header.Set("Content-Type", "application/json")
		ActivateTaskPlugin(context)

		assert.Contains(t, recorder.Body.String(), `"success":false`)
		assert.Contains(t, recorder.Body.String(), "activate-rival")
		active, err := model.GetTaskPluginVersion("activate-conflict", "")
		require.NoError(t, err)
		assert.Equal(t, "1.0.0", active.Version)
		runtimePlugin, ok := jsplugin.DefaultRegistry.Get("activate-conflict")
		require.True(t, ok)
		assert.Equal(t, "1.0.0", runtimePlugin.Meta.Version)
	})

	t.Run("deleting the active version promotes a conflicting one", func(t *testing.T) {
		setupTaskPluginControllerTest(t)
		cleanupTaskPluginControllerRuntime(t, "delete-conflict")
		cleanupTaskPluginControllerRuntime(t, "delete-rival")
		require.Contains(t, postTaskPluginUpload(t, map[string]any{"source": taskPluginControllerTestSource("delete-conflict", "1.0.0")}).Body.String(), `"success":true`)
		// Stored switched on before the rival existed, so its own check passed.
		require.Contains(t, postTaskPluginUpload(t, map[string]any{"source": taskPluginControllerModelSource("delete-conflict", "2.0.0", "delete-model")}).Body.String(), `"success":true`)
		require.Contains(t, postTaskPluginUpload(t, map[string]any{"source": taskPluginControllerModelSource("delete-rival", "1.0.0", "DELETE-MODEL")}).Body.String(), `"success":true`)

		recorder := deleteTaskPluginVersionRequest(t, "delete-conflict", "1.0.0")
		assert.Contains(t, recorder.Body.String(), `"success":false`)
		assert.Contains(t, recorder.Body.String(), "delete-rival")
		active, err := model.GetTaskPluginVersion("delete-conflict", "")
		require.NoError(t, err)
		assert.Equal(t, "1.0.0", active.Version)

		// Deleting a version that promotes nothing is unaffected.
		assert.Contains(t, deleteTaskPluginVersionRequest(t, "delete-conflict", "2.0.0").Body.String(), `"success":true`)
		versions, err := model.ListTaskPluginVersions("delete-conflict")
		require.NoError(t, err)
		require.Len(t, versions, 1)
		assert.Equal(t, "1.0.0", versions[0].Version)
	})

	t.Run("deleting or switching off the active version hands back a conflicting built-in", func(t *testing.T) {
		setupTaskPluginFactoryDisableTest(t)
		cleanupTaskPluginControllerRuntime(t, "kling")
		cleanupTaskPluginControllerRuntime(t, "kling-rival")
		const overrideVersion = "9.9.9-no-channel-type"
		overrideSource := taskPluginControllerTestSource("kling", overrideVersion)
		require.Contains(t, postTaskPluginUpload(t, map[string]any{"source": overrideSource}).Body.String(), `"success":true`)
		// The override serving kling does not declare kling-v3, so the rival may.
		require.Contains(t, postTaskPluginUpload(t, map[string]any{"source": taskPluginControllerModelSource("kling-rival", "1.0.0", "KLING-V3")}).Body.String(), `"success":true`)

		recorder := deleteTaskPluginVersionRequest(t, "kling", overrideVersion)
		assert.Contains(t, recorder.Body.String(), `"success":false`)
		assert.Contains(t, recorder.Body.String(), "conflicts with plugin kling")
		recorder = postTaskPluginUpload(t, map[string]any{"source": overrideSource, "enabled": false})
		assert.Contains(t, recorder.Body.String(), `"success":false`)
		assert.Contains(t, recorder.Body.String(), "conflicts with plugin kling")

		active, err := model.GetTaskPluginVersion("kling", "")
		require.NoError(t, err)
		assert.True(t, active.Enabled)
		runtimePlugin, ok := jsplugin.DefaultRegistry.Get("kling")
		require.True(t, ok)
		assert.Equal(t, overrideVersion, runtimePlugin.Meta.Version)
	})
}

func TestUploadTaskPluginReportsUnknownMetaField(t *testing.T) {
	body, err := common.Marshal(map[string]any{
		"source": `export const meta = { futureField: true };`,
	})
	require.NoError(t, err)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/plugin/task", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.Header.Set("Accept-Language", "zh-CN")
	UploadTaskPlugin(c)
	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success       bool           `json:"success"`
		Message       string         `json:"message"`
		MessageKey    string         `json:"message_key"`
		MessageParams map[string]any `json:"message_params"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.False(t, response.Success)
	assert.Equal(t, `Plugin metadata contains an unknown field "futureField". If this plugin was downloaded from the official marketplace, it may require a newer version of new-api. Try updating new-api and installing the plugin again.`, response.Message)
	assert.Equal(t, `Plugin metadata contains an unknown field "{{field}}". If this plugin was downloaded from the official marketplace, it may require a newer version of new-api. Try updating new-api and installing the plugin again.`, response.MessageKey)
	assert.Equal(t, map[string]any{"field": "futureField"}, response.MessageParams)
}

func TestUploadTaskPluginRejectsMetaViolatingV1Schema(t *testing.T) {
	setupTaskPluginControllerTest(t)
	cases := []struct {
		name          string
		meta          string
		expectedError string
	}{
		{
			name:          "key with uppercase characters",
			meta:          `{apiVersion: 1, key: "Bad-Key", name: "Bad", version: "1.0.0", author: {name: "Test"}, models: ["doc-1"], fetchMode: "per_task"}`,
			expectedError: "plugin meta key must match",
		},
		{
			name:          "version that is not semver",
			meta:          `{apiVersion: 1, key: "bad-plugin", name: "Bad", version: "one", author: {name: "Test"}, models: ["doc-1"], fetchMode: "per_task"}`,
			expectedError: "plugin meta version must be semver",
		},
		{
			name:          "unsupported fetch mode",
			meta:          `{apiVersion: 1, key: "bad-plugin", name: "Bad", version: "1.0.0", author: {name: "Test"}, models: ["doc-1"], fetchMode: "sometimes"}`,
			expectedError: "plugin meta fetchMode must be per_task or batch",
		},
		{
			name:          "empty model list",
			meta:          `{apiVersion: 1, key: "bad-plugin", name: "Bad", version: "1.0.0", author: {name: "Test"}, models: [], fetchMode: "per_task"}`,
			expectedError: "plugin meta models must contain at least one model",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			source := "export const meta = " + testCase.meta + `;
export function buildSubmitRequest() { return {}; }
export function parseSubmitResponse() { return {}; }
export function buildQueryRequest() { return {}; }
export function parseTaskResult() { return {}; }
`
			body, err := common.Marshal(map[string]any{"source": source})
			require.NoError(t, err)
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Request = httptest.NewRequest(http.MethodPost, "/api/plugin/task", strings.NewReader(string(body)))
			context.Request.Header.Set("Content-Type", "application/json")

			UploadTaskPlugin(context)

			assert.Contains(t, recorder.Body.String(), `"success":false`)
			assert.Contains(t, recorder.Body.String(), testCase.expectedError)
			var count int64
			require.NoError(t, model.DB.Model(&model.TaskPlugin{}).Count(&count).Error)
			assert.Zero(t, count)
		})
	}
}

func TestDeletePureFactoryPluginIsRejected(t *testing.T) {
	for _, query := range []string{"", "?force=true"} {
		t.Run(query, func(t *testing.T) {
			setupTaskPluginControllerTest(t)
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Params = gin.Params{{Key: "key", Value: "kling"}, {Key: "version", Value: "1.0.0"}}
			context.Request = httptest.NewRequest(http.MethodDelete, "/api/plugin/task/kling/versions/1.0.0"+query, nil)

			DeleteTaskPluginVersion(context)

			assert.Contains(t, recorder.Body.String(), `"success":false`)
			assert.Contains(t, recorder.Body.String(), "factory plugins cannot be deleted")
			_, ok := jsplugin.DefaultRegistry.Get("kling")
			assert.True(t, ok)
		})
	}
}

func TestOfficialMarketplaceCannotReplaceSameVersionBuiltInSource(t *testing.T) {
	setupTaskPluginMarketplaceSourcesTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SystemTask{}))
	const key = "google"
	cleanupTaskPluginControllerRuntime(t, key)
	source, err := plugins.Source(key)
	require.NoError(t, err)
	builtIn := listTaskPluginItem(t, key)
	require.Equal(t, "factory", builtIn.Source)

	// A valid download digest only proves agreement with the marketplace.
	changed := source + "\n// different release\n"
	for _, marketplace := range setting.GetTaskPluginMarketplaceSources() {
		if setting.TaskPluginMarketplaceSourceKind(marketplace.IndexURL) != setting.TaskPluginMarketplaceKindOfficial {
			continue
		}
		recorder := postTaskPluginUpload(t, map[string]any{
			"source": changed, "sourceSha256": fmt.Sprintf("%x", sha256.Sum256([]byte(changed))),
			"marketplaceIndexUrl": marketplace.IndexURL,
		})
		assert.Contains(t, recorder.Body.String(), `"success":false`)
		assert.Contains(t, recorder.Body.String(), "same version")
	}
	versions, err := model.ListTaskPluginVersions(key)
	require.NoError(t, err)
	require.Empty(t, versions)
	assert.Equal(t, builtIn.SourceHash, listTaskPluginItem(t, key).SourceHash)

	recorder := postTaskPluginUpload(t, map[string]any{
		"source": source, "marketplaceIndexUrl": setting.GetTaskPluginMarketplaceSources()[0].IndexURL,
	})
	require.Contains(t, recorder.Body.String(), `"success":true`)
	installed := listTaskPluginItem(t, key)
	assert.Equal(t, "override_over_factory", installed.Source)
	assert.Equal(t, builtIn.SourceHash, installed.SourceHash)
	assert.Equal(t, builtIn.SourceHash, installed.FactorySourceHash)
}

func TestOfficialMarketplaceChecksTheHiddenBuiltInBeforeSavingAnInactiveVersion(t *testing.T) {
	setupTaskPluginMarketplaceSourcesTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SystemTask{}))
	const key = "google"
	cleanupTaskPluginControllerRuntime(t, key)
	source, err := plugins.Source(key)
	require.NoError(t, err)
	// Manual overrides and version switches remain available to administrators.
	manual := postTaskPluginUpload(t, map[string]any{"source": taskPluginControllerTestSource(key, "0.9.0")})
	require.Contains(t, manual.Body.String(), `"success":true`)
	current := listTaskPluginItem(t, key)
	require.Equal(t, "override_over_factory", current.Source)
	require.Equal(t, "0.9.0", current.Meta.Version)
	require.NotEmpty(t, current.FactorySourceHash)
	require.NotEqual(t, current.SourceHash, current.FactorySourceHash)

	response := postTaskPluginUpload(t, map[string]any{
		"marketplaceIndexUrl": setting.GetTaskPluginMarketplaceSources()[0].IndexURL,
		"source":              source + "\n// different release", "enabled": false,
	})
	assert.Contains(t, response.Body.String(), `"success":false`)
	assert.Contains(t, response.Body.String(), "same version")
	versions, err := model.ListTaskPluginVersions(key)
	require.NoError(t, err)
	require.Len(t, versions, 1)
	assert.Equal(t, current.SourceHash, versions[0].SourceHash)
	assert.True(t, versions[0].Active)
}

func TestUploadTaskPluginSourceSha256(t *testing.T) {
	setupTaskPluginControllerTest(t)
	tests := []struct {
		name        string
		key         string
		withHash    bool
		hash        string
		wantSuccess bool
		wantError   string
	}{
		{
			name:        "matching hash succeeds",
			key:         "sha256-match",
			withHash:    true,
			wantSuccess: true,
		},
		{
			name:      "mismatching hash rejected",
			key:       "sha256-mismatch",
			withHash:  true,
			hash:      "deadbeef",
			wantError: "plugin source sha256 mismatch",
		},
		{
			name:        "absent field unchanged",
			key:         "sha256-absent",
			wantSuccess: true,
		},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			cleanupTaskPluginControllerRuntime(t, testCase.key)
			source := taskPluginControllerTestSource(testCase.key, "1.0.0")
			payload := map[string]any{"source": source}
			if testCase.withHash {
				hash := testCase.hash
				if hash == "" {
					hash = "  " + strings.ToUpper(fmt.Sprintf("%x", sha256.Sum256([]byte(source)))) + "  "
				}
				payload["sourceSha256"] = hash
			}
			body, err := common.Marshal(payload)
			require.NoError(t, err)
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Request = httptest.NewRequest(http.MethodPost, "/api/plugin/task", strings.NewReader(string(body)))
			context.Request.Header.Set("Content-Type", "application/json")

			UploadTaskPlugin(context)

			if testCase.wantSuccess {
				assert.Contains(t, recorder.Body.String(), `"success":true`)
				_, err = model.GetTaskPluginVersion(testCase.key, "")
				require.NoError(t, err)
				return
			}
			assert.Contains(t, recorder.Body.String(), `"success":false`)
			assert.Contains(t, recorder.Body.String(), testCase.wantError)
			var count int64
			require.NoError(t, model.DB.Model(&model.TaskPlugin{}).Where("key = ?", testCase.key).Count(&count).Error)
			assert.Zero(t, count)
		})
	}
}

func setupTaskPluginMarketplaceSourcesTest(t *testing.T) {
	t.Helper()
	setupTaskPluginControllerTest(t)
	originalMap := common.OptionMap
	common.OptionMapRWMutex.Lock()
	common.OptionMap = map[string]string{}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = originalMap
		common.OptionMapRWMutex.Unlock()
	})
}

func TestGetTaskPluginMarketplaceSourcesDefaultWhenUnset(t *testing.T) {
	setupTaskPluginMarketplaceSourcesTest(t)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/plugin/task/marketplace/sources", nil)

	GetTaskPluginMarketplaceSources(context)

	var response struct {
		Success bool                                  `json:"success"`
		Data    []setting.TaskPluginMarketplaceSource `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	require.Equal(t, []setting.TaskPluginMarketplaceSource{
		{Name: "Official", IndexURL: "https://www.newapi.ai/api/v1/plugins/index.json"},
		{Name: "GitHub", IndexURL: "https://raw.githubusercontent.com/QuantumNous/new-api-plugins/main/index.json"},
		{Name: "Community", IndexURL: "https://www.newapi.ai/api/v1/community/index.json"},
	}, response.Data)
	var count int64
	require.NoError(t, model.DB.Model(&model.Option{}).Where("key = ?", setting.TaskPluginMarketplaceSourcesKey).Count(&count).Error)
	assert.Zero(t, count)
}

func TestUpdateTaskPluginMarketplaceSourcesRoundTrip(t *testing.T) {
	setupTaskPluginMarketplaceSourcesTest(t)
	payload := []setting.TaskPluginMarketplaceSource{
		{Name: "Mirror", IndexURL: "https://example.com/plugins/index.json"},
		{Name: "Official", IndexURL: "https://www.newapi.ai/api/v1/plugins/index.json"},
	}
	body, err := common.Marshal(payload)
	require.NoError(t, err)
	putRecorder := httptest.NewRecorder()
	putContext, _ := gin.CreateTestContext(putRecorder)
	putContext.Request = httptest.NewRequest(http.MethodPut, "/api/plugin/task/marketplace/sources", strings.NewReader(string(body)))
	putContext.Request.Header.Set("Content-Type", "application/json")

	UpdateTaskPluginMarketplaceSources(putContext)

	assert.Contains(t, putRecorder.Body.String(), `"success":true`)

	getRecorder := httptest.NewRecorder()
	getContext, _ := gin.CreateTestContext(getRecorder)
	getContext.Request = httptest.NewRequest(http.MethodGet, "/api/plugin/task/marketplace/sources", nil)
	GetTaskPluginMarketplaceSources(getContext)

	var response struct {
		Success bool                                  `json:"success"`
		Data    []setting.TaskPluginMarketplaceSource `json:"data"`
	}
	require.NoError(t, common.Unmarshal(getRecorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	assert.Equal(t, payload, response.Data)
}

func TestUpdateTaskPluginMarketplaceSourcesValidation(t *testing.T) {
	setupTaskPluginMarketplaceSourcesTest(t)
	tests := []struct {
		name    string
		body    string
		wantErr string
	}{
		{
			name:    "empty name",
			body:    `[{"name":"","index_url":"https://example.com/index.json"}]`,
			wantErr: "marketplace source name is required",
		},
		{
			name:    "invalid URL",
			body:    `[{"name":"Local","index_url":"not-a-url"}]`,
			wantErr: "marketplace source index_url must be an absolute http(s) URL",
		},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Request = httptest.NewRequest(http.MethodPut, "/api/plugin/task/marketplace/sources", strings.NewReader(testCase.body))
			context.Request.Header.Set("Content-Type", "application/json")

			UpdateTaskPluginMarketplaceSources(context)

			assert.Contains(t, recorder.Body.String(), `"success":false`)
			assert.Contains(t, recorder.Body.String(), testCase.wantErr)
			assert.Empty(t, common.OptionMap[setting.TaskPluginMarketplaceSourcesKey])
			var count int64
			require.NoError(t, model.DB.Model(&model.Option{}).Where("key = ?", setting.TaskPluginMarketplaceSourcesKey).Count(&count).Error)
			assert.Zero(t, count)
		})
	}
}

func TestTaskPluginDisplayOrderAndMetadata(t *testing.T) {
	setupTaskPluginControllerTest(t)
	const website = "https://example.com/plugins"
	keys := []string{"display-low", "display-zero", "display-beta", "display-alpha"}
	priorities := []int{-10, 0, 50, 50}
	for i, key := range keys {
		source := strings.Replace(taskPluginControllerTestSource(key, "1.0.0"), "apiVersion: 1,", fmt.Sprintf("apiVersion: 1, sortPriority: %d, website: %q,", priorities[i], website), 1)
		_, err := jsplugin.DefaultRegistry.Register(source, jsplugin.Options{})
		require.NoError(t, err)
		cleanupTaskPluginControllerRuntime(t, key)
		require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{Key: key, Version: "1.0.0", APIVersion: 1, Source: model.LongText(source), Enabled: true}))
	}
	for _, endpoint := range []string{"list", "options"} {
		t.Run(endpoint, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Request = httptest.NewRequest(http.MethodGet, "/", nil)
			var metas []jsplugin.Meta
			if endpoint == "list" {
				ListTaskPlugins(context)
				var response struct {
					Success bool
					Data    []taskPluginListItem
				}
				require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
				require.True(t, response.Success)
				for _, item := range response.Data {
					metas = append(metas, item.Meta)
				}
			} else {
				GetTaskPluginOptions(context)
				var response struct {
					Success bool
					Data    []jsplugin.Meta
				}
				require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
				require.True(t, response.Success)
				metas = response.Data
			}
			var ordered []string
			for _, meta := range metas {
				if strings.HasPrefix(meta.Key, "display-") {
					ordered = append(ordered, meta.Key)
					assert.Equal(t, website, meta.Website)
				}
			}
			assert.Equal(t, []string{"display-alpha", "display-beta", "display-zero", "display-low"}, ordered)
		})
	}
}

func TestUploadTaskPluginStoresSidecarIconAndServesIt(t *testing.T) {
	setupTaskPluginControllerTest(t)
	const key = "icon-sidecar"
	source := taskPluginControllerTestSource(key, "1.0.0")
	t.Cleanup(func() { jsplugin.DefaultRegistry.Unregister(key) })
	svgIcon := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><circle cx="4" cy="4" r="4"/></svg>`))
	upload := func(icon string) *httptest.ResponseRecorder {
		body, err := common.Marshal(map[string]any{"source": source, "icon": icon})
		require.NoError(t, err)
		recorder := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(recorder)
		context.Request = httptest.NewRequest(http.MethodPost, "/api/plugin/task", bytes.NewReader(body))
		context.Request.Header.Set("Content-Type", "application/json")
		UploadTaskPlugin(context)
		return recorder
	}

	rejected := upload("data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>1</script></svg>`)))
	assert.Contains(t, rejected.Body.String(), `"success":false`)
	assert.Contains(t, rejected.Body.String(), "script")
	_, err := model.GetTaskPluginVersion(key, "1.0.0")
	require.ErrorIs(t, err, gorm.ErrRecordNotFound, "a rejected icon must not store the plugin")

	accepted := upload(svgIcon)
	require.Contains(t, accepted.Body.String(), `"success":true`)
	assert.Contains(t, accepted.Body.String(), `"has_icon":true`)
	assert.NotContains(t, accepted.Body.String(), "base64,", "icon bytes never travel inside detail JSON")
	stored, err := model.GetTaskPluginVersion(key, "1.0.0")
	require.NoError(t, err)
	assert.Equal(t, svgIcon, string(stored.Icon))

	item := listTaskPluginItem(t, key)
	assert.True(t, item.HasIcon)

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Params = gin.Params{{Key: "key", Value: key}}
	context.Request = httptest.NewRequest(http.MethodGet, "/api/plugin/task/"+key+"/icon", nil)
	GetTaskPluginIcon(context)
	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "image/svg+xml", recorder.Header().Get("Content-Type"))
	assert.Equal(t, "nosniff", recorder.Header().Get("X-Content-Type-Options"))
	assert.Contains(t, recorder.Body.String(), "<circle")

	missing := httptest.NewRecorder()
	context, _ = gin.CreateTestContext(missing)
	context.Params = gin.Params{{Key: "key", Value: "no-such-plugin"}}
	context.Request = httptest.NewRequest(http.MethodGet, "/api/plugin/task/no-such-plugin/icon", nil)
	GetTaskPluginIcon(context)
	assert.Equal(t, http.StatusNotFound, missing.Code)
}

func TestRequestPluginInstancesAPI(t *testing.T) {
	setupTaskPluginControllerTest(t)
	originalOptions := common.OptionMap
	common.OptionMap = map[string]string{}
	t.Cleanup(func() { common.OptionMap = originalOptions })
	for _, source := range []string{
		`export const meta = {apiVersion: 1, key: "rp-api", name: {en: "Limit", zh: "限制"}, version: "1.0.0", author: {name: "Test"},
  configSchema: {type: "object", properties: {limit: {type: "integer", title: "Limit", default: 3, minimum: 1}}}};
export function ingress() { return {action: "continue", findings: [{rule: "seen", count: 1}]}; }
export function validateConfig(config) { if (config.limit === 13) throw new Error("13 is unlucky"); }`,
		`export const meta = {apiVersion: 1, key: "rp-api-task", name: "Task", version: "1.0.0", author: {name: "Test"}, models: ["m"], fetchMode: "per_task"};
export function buildSubmitRequest() { return {}; }
export function parseSubmitResponse() { return {}; }
export function buildQueryRequest() { return {}; }
export function parseTaskResult() { return {}; }`,
	} {
		plugin, err := jsplugin.DefaultRegistry.Register(source, jsplugin.Options{})
		require.NoError(t, err)
		t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(plugin.Meta.Key) })
	}
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: "[]"}))
	})
	call := func(handler gin.HandlerFunc, method, body string) (int, string) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(method, "/api/request_plugin/instances", strings.NewReader(body))
		c.Set("role", common.RoleRootUser)
		handler(c)
		return recorder.Code, recorder.Body.String()
	}

	models := make([]string, 101)
	for index := range models {
		models[index] = fmt.Sprintf("model-%d", index)
	}
	for name, tc := range map[string]struct{ body, message string }{
		"enabled missing plugin": {`{"instances":[{"name":"A","plugin":"missing","enabled":true}]}`, "Plugin missing is not installed or is turned off"},
		"undeclared media":       {`{"instances":[{"name":"A","plugin":"rp-api","media_read_hash":"unapproved"}]}`, "Review media access for rp-api"},
		"no stage hooks":         {`{"instances":[{"name":"A","plugin":"rp-api-task"}]}`, "Plugin rp-api-task has no request processing hooks"},
		"schema":                 {`{"instances":[{"name":"A","plugin":"rp-api","config":{"limit":0}}]}`, "Request plugin instance A has an invalid config"},
		"validateConfig":         {`{"instances":[{"name":"A","plugin":"rp-api","config":{"limit":13}}]}`, "13 is unlucky"},
		"empty name":             {`{"instances":[{"name":"  ","plugin":"rp-api"}]}`, "names must be 1 to 64 characters"},
		"long name":              {`{"instances":[{"name":"` + strings.Repeat("名", 65) + `","plugin":"rp-api"}]}`, "names must be 1 to 64 characters"},
		"duplicate ids":          {`{"instances":[{"id":"rp_same","name":"A","plugin":"rp-api"},{"id":"rp_same","name":"B","plugin":"rp-api"}]}`, "rp_same is used more than once"},
		"empty group":            {`{"instances":[{"name":"A","plugin":"rp-api","groups":["vip",""]}]}`, "has an empty group"},
		"too large":              {`{"instances":[{"name":"A","plugin":"rp-api","groups":["` + strings.Repeat("g", maxRequestPluginOptionBytes) + `"]}]}`, fmt.Sprintf("must not exceed %d bytes", maxRequestPluginOptionBytes)},
		"empty model":            {`{"instances":[{"name":"A","plugin":"rp-api","models":["gpt"," "]}]}`, "Request plugin instance A has an empty model name"},
		"empty model regex":      {`{"instances":[{"name":"A","plugin":"rp-api","models":[" re: "]}]}`, "Request plugin instance A has an invalid model regex"},
		"invalid model regex":    {`{"instances":[{"name":"A","plugin":"rp-api","models":["gpt","re:["]}]}`, "Request plugin instance A has an invalid model regex"},
		"long model":             {`{"instances":[{"name":"A","plugin":"rp-api","models":["` + strings.Repeat("m", 129) + `"]}]}`, "has a model name longer than 128 characters"},
		"too many models":        {`{"instances":[{"name":"A","plugin":"rp-api","models":["` + strings.Join(models, `","`) + `"]}]}`, "lists more than 100 models"},
	} {
		t.Run(name, func(t *testing.T) {
			code, body := call(UpdateRequestPluginInstances, http.MethodPut, tc.body)
			assert.Equal(t, http.StatusBadRequest, code)
			assert.Contains(t, body, tc.message)
			assert.Empty(t, request_plugin_setting.GetInstances())
		})
	}

	// An older console still sends required; the plugin decides failures now.
	code, body := call(UpdateRequestPluginInstances, http.MethodPut, `{"instances":[
		{"name":" First ","plugin":"rp-api","enabled":true,"required":true,"global":true},
		{"id":"rp_keepme1","name":"Second","plugin":"rp-api","groups":["vip"],"models":[" gpt-4o ","gpt-4o"," re:^claude- ","re:^claude-"],"config":{"limit":5}},
		{"name":"Gone","plugin":"missing"}]}`)
	require.Equal(t, http.StatusOK, code, body)
	assert.NotContains(t, body, `"required"`)
	var saved struct {
		Data struct {
			Instances []request_plugin_setting.Instance `json:"instances"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal([]byte(body), &saved))
	instances := saved.Data.Instances
	require.Len(t, instances, 3)
	assert.Regexp(t, `^rp_[a-z0-9]{8}$`, instances[0].ID)
	assert.Equal(t, "First", instances[0].Name)
	assert.JSONEq(t, `{"limit":3}`, string(instances[0].Config))
	assert.Equal(t, []string{}, instances[0].Groups)
	// Models are trimmed and listed once; none means every model.
	assert.Equal(t, []string{}, instances[0].Models)
	assert.Contains(t, body, `"models":[]`)
	assert.Equal(t, []string{"gpt-4o", "re:^claude-"}, instances[1].Models)
	assert.Equal(t, "rp_keepme1", instances[1].ID)
	assert.JSONEq(t, `{"limit":5}`, string(instances[1].Config))
	assert.JSONEq(t, `{}`, string(instances[2].Config))
	assert.Equal(t, instances, request_plugin_setting.GetInstances())

	code, body = call(GetRequestPluginInstances, http.MethodGet, "")
	require.Equal(t, http.StatusOK, code)
	var read struct {
		Data struct {
			Instances []request_plugin_setting.Instance `json:"instances"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal([]byte(body), &read))
	assert.Equal(t, instances, read.Data.Instances)

	// The general settings API cannot skip the checks.
	code, body = call(UpdateOption, http.MethodPut, `{"key":"request_plugin_setting.instances","value":"[]"}`)
	assert.Equal(t, http.StatusOK, code)
	assert.Contains(t, body, `"success":false`)
	assert.Len(t, request_plugin_setting.GetInstances(), 3)

	code, body = call(DryRunRequestPlugins, http.MethodPost, `{"format":"openai","model":"gpt","body":{"model":"gpt"}}`)
	require.Equal(t, http.StatusOK, code, body)
	assert.Contains(t, body, `"success":true`)
	assert.Contains(t, body, `"instance":"`+instances[0].ID+`"`)
	assert.Contains(t, body, `"record":[{"plugin":"rp-api","name":{"en":"Limit","zh":"限制"},"stage":"ingress","findings":[{"count":1}]}]`)

	// An editor tries its unsaved settings: that instance runs alone, even
	// while it is switched off or bound to channels only.
	code, body = call(DryRunRequestPlugins, http.MethodPost, `{"format":"openai","model":"gpt","body":{"model":"gpt"},
		"instance":{"id":"rp_keepme1","name":"","plugin":"rp-api","enabled":false,"config":{"limit":5}}}`)
	require.Equal(t, http.StatusOK, code, body)
	assert.Contains(t, body, `"instance":"rp_keepme1"`)
	assert.NotContains(t, body, instances[0].ID)
	code, body = call(DryRunRequestPlugins, http.MethodPost, `{"format":"openai","model":"gpt","body":{"model":"gpt"},
		"instance":{"name":"A","plugin":"rp-api","config":{"limit":13}}}`)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Contains(t, body, "13 is unlucky")
	// A reply runs the reply checks; without one the result has no reply.
	code, body = call(DryRunRequestPlugins, http.MethodPost, `{"format":"openai","model":"gpt@effort:low","body":{"model":"gpt"},"reply":"Hello"}`)
	require.Equal(t, http.StatusOK, code, body)
	assert.Contains(t, body, `"reply":{"text":"Hello","stopped":null}`)
	assert.Contains(t, body, `"reasoning_effort_before":"low"`)
	code, body = call(DryRunRequestPlugins, http.MethodPost, `{"format":"openai","model":"gpt","body":{"model":"gpt"}}`)
	require.Equal(t, http.StatusOK, code, body)
	assert.NotContains(t, body, `"reply"`)
	assert.Contains(t, body, `"reasoning_effort_before":""`)
	for _, bad := range []string{`{"format":"openai","model":"gpt"}`, `{"format":"openai","model":"gpt","body":[1]}`, `{"model":"gpt","body":{}}`, `{"format":"openai","model":"gpt","body":{},"channel_id":99}`,
		`{"format":"openai","model":"gpt","body":{},"reply":"` + strings.Repeat("a", 16<<10+1) + `"}`} {
		code, body = call(DryRunRequestPlugins, http.MethodPost, bad)
		assert.Equal(t, http.StatusBadRequest, code, bad)
		assert.Contains(t, body, `"success":false`)
	}

	const reader = `export const meta = {apiVersion:1, key:"rp-read", name:"Reader", version:"1.0.0", author:{name:"Test"}, requiredCapabilities:["media-read@1"]};
export function ingress(ctx, req) { utils.mediaRead(req.body.image); return {action:"continue"}; }`
	plugin, err := jsplugin.DefaultRegistry.Register(reader, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(plugin.Meta.Key) })
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(reader)))
	code, body = call(GetTaskPluginOptions, http.MethodGet, "")
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, body, `"media_read_hash":"`+hash+`"`)
	instance := `{"id":"rp_media","name":"Reader","plugin":"rp-read","enabled":true,"global":true,"media_read_hash":"` + hash + `"}`
	code, body = call(DryRunRequestPlugins, http.MethodPost, `{"format":"openai","model":"gpt","body":{"image":"data:image/png;base64,YQ=="},"instance":`+instance+`}`)
	require.Equal(t, http.StatusOK, code, body)
	assert.Contains(t, body, `"status":"checked"`)
	code, body = call(UpdateRequestPluginInstances, http.MethodPut, `{"instances":[`+instance+`]}`)
	require.Equal(t, http.StatusOK, code, body)
	assert.Equal(t, hash, request_plugin_setting.GetInstances()[0].MediaReadHash)
	_, err = jsplugin.DefaultRegistry.Register(reader+"\n// updated", jsplugin.Options{})
	require.NoError(t, err)
	code, body = call(UpdateRequestPluginInstances, http.MethodPut, `{"instances":[`+instance+`]}`)
	require.Equal(t, http.StatusOK, code, body)
	assert.Equal(t, hash, request_plugin_setting.GetInstances()[0].MediaReadHash)
	code, body = call(UpdateRequestPluginInstances, http.MethodPut, `{"instances":[`+strings.Replace(instance, "rp_media", "rp_new", 1)+`]}`)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Contains(t, body, "Review media access for rp-read")
}

func TestRequestPluginInstancesConfirmThePluginScope(t *testing.T) {
	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			if dialect.env != "" && os.Getenv(dialect.env) == "" {
				t.Skip("set " + dialect.env + " to run this database")
			}
			db := modelManagementDB(t, dialect.kind, os.Getenv(dialect.env))
			require.NoError(t, db.AutoMigrate(&model.SystemTask{}))
			testRequestPluginScopeConfirmation(t, db)
		})
	}
}

func testRequestPluginScopeConfirmation(t *testing.T, db *gorm.DB) {
	t.Helper()
	register := func(scope string) {
		t.Helper()
		plugin, err := jsplugin.DefaultRegistry.Register(`export const meta = {apiVersion: 1, key: "rp-scoped", name: "Scoped", version: "1.0.0", author: {name: "Test"}`+scope+`};
export function outbound() { return {action: "continue"}; }`, jsplugin.Options{})
		require.NoError(t, err)
		t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(plugin.Meta.Key) })
	}
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: "[]"}))
	})
	save := func(body string) (int, string) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPut, "/api/request_plugin/instances", strings.NewReader(body))
		c.Set("role", common.RoleRootUser)
		UpdateRequestPluginInstances(c)
		return recorder.Code, recorder.Body.String()
	}
	register(`, scope: {models: ["gpt-4o", "claude"], channelTypes: [1]}`)

	// Confirming the plugin's scope, in any order, saves it; the members of a
	// hand-placed instance are cleared.
	code, body := save(`{"instances":[{"id":"rp_scoped1","name":"Scoped","plugin":"rp-scoped","enabled":true,"global":true,"groups":["vip"],"models":["x"],
		"plugin_scope":{"models":["claude","gpt-4o"],"channel_types":[1]}}]}`)
	require.Equal(t, http.StatusOK, code, body)
	saved := request_plugin_setting.GetInstances()
	require.Len(t, saved, 1)
	assert.Equal(t, &request_plugin_setting.Scope{Models: []string{"claude", "gpt-4o"}, ChannelTypes: []int{1}}, saved[0].PluginScope)
	assert.False(t, saved[0].Global)
	assert.Equal(t, []string{}, saved[0].Groups)
	assert.Equal(t, []string{}, saved[0].Models)

	// A scope the plugin does not declare cannot be confirmed: the console
	// cannot widen it, and a new instance cannot take one.
	for name, scope := range map[string]string{
		"wider":       `{"models":["gpt-4o","claude","gemini"],"channel_types":[1]}`,
		"open models": `{"models":[],"channel_types":[1]}`,
		"open":        `{"models":[],"channel_types":[]}`,
	} {
		code, body = save(`{"instances":[{"name":"New","plugin":"rp-scoped","enabled":true,"plugin_scope":` + scope + `}]}`)
		assert.Equal(t, http.StatusBadRequest, code, name)
		assert.Contains(t, body, "Plugin rp-scoped changed where it runs", name)
	}
	assert.Equal(t, saved, request_plugin_setting.GetInstances())

	// The plugin widens its scope: the saved instance keeps the scope it
	// confirmed while other edits save, and confirms the new one on review.
	register(`, scope: {models: ["gpt-4o", "claude", "gemini"], channelTypes: [1, 3]}`)
	code, body = save(`{"instances":[{"id":"rp_scoped1","name":"Renamed","plugin":"rp-scoped","enabled":false,
		"plugin_scope":{"models":["claude","gpt-4o"],"channel_types":[1]}}]}`)
	require.Equal(t, http.StatusOK, code, body)
	assert.Equal(t, "Renamed", request_plugin_setting.GetInstances()[0].Name)
	code, body = save(`{"instances":[{"id":"rp_scoped1","name":"Renamed","plugin":"rp-scoped","enabled":true,
		"plugin_scope":{"models":["gpt-4o","claude","gemini"],"channel_types":[1,3]}}]}`)
	require.Equal(t, http.StatusOK, code, body)
	assert.Equal(t, []int{1, 3}, request_plugin_setting.GetInstances()[0].PluginScope.ChannelTypes)

	// Matching a requested model is different from confirming the exact rules
	// on screen. A client cannot substitute a broader expression.
	register(`, scope: {models: ["re:^gpt-", "claude"], channelTypes: [1]}`)
	for _, rules := range []string{`["re:.*","claude"]`, `["re:^gpt-","re:^gpt-"]`} {
		code, body = save(`{"instances":[{"id":"rp_scoped1","name":"Scoped","plugin":"rp-scoped","enabled":true,
			"plugin_scope":{"models":` + rules + `,"channel_types":[1]}}]}`)
		require.Equal(t, http.StatusBadRequest, code, body)
	}

	// Before regex support this exact text did not grant the GPT family.
	// Re-saving the whole list must not silently confirm the broader scope.
	const previous = `[{"id":"rp_scoped1","name":"Scoped","plugin":"rp-scoped","enabled":true,
		"plugin_scope":{"models":["claude","re:^gpt-"],"channel_types":[1]}}]`
	require.NoError(t, model.UpdateOption(request_plugin_setting.InstancesOption, previous))
	before := request_plugin_setting.GetInstances()
	require.Len(t, before, 1)
	require.NotNil(t, before[0].PluginScope)
	assert.True(t, before[0].PluginScope.Covers("re:^gpt-", "re:^gpt-", 1))
	assert.False(t, before[0].PluginScope.Covers("gpt-next", "gpt-next", 1))
	payload, err := common.Marshal(requestPluginInstancesRequest{Instances: before})
	require.NoError(t, err)
	code, body = save(string(payload))
	require.Equal(t, http.StatusOK, code, body)
	resaved := request_plugin_setting.GetInstances()
	require.Len(t, resaved, 1)
	assert.Equal(t, before[0].PluginScope, resaved[0].PluginScope)

	// Sending the current declaration confirms the expression.
	code, body = save(`{"instances":` + previous + `}`)
	require.Equal(t, http.StatusOK, code, body)
	var persisted model.Option
	require.NoError(t, db.Where(&model.Option{Key: request_plugin_setting.InstancesOption}).First(&persisted).Error)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: persisted.Value}))
	saved = request_plugin_setting.GetInstances()
	require.Len(t, saved, 1)
	require.NotNil(t, saved[0].PluginScope)
	assert.True(t, saved[0].PluginScope.Covers("gpt-next", "gpt-next", 1))
	assert.False(t, saved[0].PluginScope.Covers("glm-5", "glm-5", 1))

	// A plugin without a scope has none to confirm.
	register(``)
	code, body = save(`{"instances":[{"name":"New","plugin":"rp-scoped","enabled":true,"plugin_scope":{"models":["claude"],"channel_types":[]}}]}`)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Contains(t, body, "Plugin rp-scoped changed where it runs")
}

func TestUploadTaskPluginAppliesMarketplaceKeyRulesAndCountsCommunityInstalls(t *testing.T) {
	setupTaskPluginFactoryDisableTest(t)
	// The install count runs beside the request; :memory: needs one connection.
	sqlDB, err := model.DB.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	received := make(chan map[string]string, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := map[string]string{}
		_ = common.DecodeJson(r.Body, &body)
		body["path"] = r.URL.Path
		received <- body
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	// newapi.ai cannot be reached, so the count goes to the second site.
	unreachable, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	unreachableURL := "http://" + unreachable.Addr().String() + "/api/v1/community/installs"
	require.NoError(t, unreachable.Close())
	previousInstallsURLs := communityPluginInstallsURLs
	communityPluginInstallsURLs = []string{unreachableURL, server.URL + "/api/v1/community/installs"}
	t.Cleanup(func() { communityPluginInstallsURLs = previousInstallsURLs })

	const officialURL = "https://www.newapi.ai/api/v1/plugins/index.json"
	const thirdPartyURL = "https://plugins.example.com/index.json"
	common.OptionMapRWMutex.Lock()
	common.OptionMap[setting.TaskPluginMarketplaceSourcesKey] = fmt.Sprintf(`[{"name":"Official","index_url":%q},{"name":"Community","index_url":%q},{"name":"Mirror","index_url":%q}]`,
		officialURL, setting.CommunityTaskPluginMarketplaceIndexURL, thirdPartyURL)
	common.OptionMapRWMutex.Unlock()

	upload := func(key, indexURL string) string {
		body, err := common.Marshal(map[string]any{"source": taskPluginControllerTestSource(key, "1.0.0"), "marketplaceIndexUrl": indexURL})
		require.NoError(t, err)
		recorder := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(recorder)
		context.Request = httptest.NewRequest(http.MethodPost, "/api/plugin/task", bytes.NewReader(body))
		context.Request.Header.Set("Content-Type", "application/json")
		UploadTaskPlugin(context)
		return recorder.Body.String()
	}
	for _, key := range []string{"official-only", "bob_bar", "alice_foo"} {
		cleanupTaskPluginControllerRuntime(t, key)
	}

	rejected := []struct{ key, indexURL, message string }{
		{"alice_foo", "https://unlisted.example.com/index.json", "not in the source list"},
		{"kling", setting.CommunityTaskPluginMarketplaceIndexURL, "cannot use the key of the built-in plugin kling"},
		{"foo", setting.CommunityTaskPluginMarketplaceIndexURL, "an underscore, like alice_foo"},
		{"bar", thirdPartyURL, "an underscore, like alice_foo"},
	}
	for _, tc := range rejected {
		body := upload(tc.key, tc.indexURL)
		assert.Contains(t, body, `"success":false`, tc.key)
		assert.Contains(t, body, tc.message, tc.key)
		_, err := model.GetTaskPluginVersion(tc.key, "1.0.0")
		assert.ErrorIs(t, err, gorm.ErrRecordNotFound, tc.key)
	}

	assert.Contains(t, upload("official-only", officialURL), `"success":true`)
	assert.Contains(t, upload("bob_bar", thirdPartyURL), `"success":true`)
	assert.Contains(t, upload("alice_foo", setting.CommunityTaskPluginMarketplaceIndexURL), `"success":true`)

	communityInstallReports.Wait()
	require.Len(t, received, 1, "only the built-in community source counts installs")
	count := <-received
	gateway, err := model.GetTaskPluginGatewayID()
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"key": "alice_foo", "version": "1.0.0", "gateway": gateway, "path": "/api/v1/community/installs"}, count)
	assert.Regexp(t, `^[0-9a-f]{64}$`, gateway)
}
