package middleware

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type streamedBodyStorage struct {
	common.BodyStorage
}

func (streamedBodyStorage) Bytes() ([]byte, error) {
	return nil, errors.New("disk body must be read through readers")
}

func TestJSONModelRoutingUsesReadersForDiskBodies(t *testing.T) {
	previous := common.GetDiskCacheConfig()
	t.Cleanup(func() { common.SetDiskCacheConfig(previous) })
	large := strings.Repeat("image-data", 32<<10)
	prefix := `{"model":"model-a",`
	acrossRead := prefix + strings.Repeat(" ", (64<<10)-len(prefix)-3) + `"\u006d\u006f\u0064\u0065\u006c":"model-b"}`
	for _, disk := range []bool{false, true} {
		storageName := "memory"
		if disk {
			storageName = "file"
		}
		t.Run(storageName, func(t *testing.T) {
			common.SetDiskCacheConfig(common.DiskCacheConfig{Enabled: disk, ThresholdMB: 0, MaxSizeMB: 16, Path: t.TempDir()})
			for _, tt := range []struct {
				name, body, model, group, wantError string
			}{
				{"large body", `{"model":"model-a","group":"g","stream":true,"background":false,"input":"` + large + `"}`, "model-a", "g", ""},
				{"fields after payload", `{"input":"` + large + `","model":"model-a","group":"g"}`, "model-a", "g", ""},
				{"escaped model key", `{"\u006d\u006f\u0064\u0065\u006c":"model-a"}`, "model-a", "", ""},
				{"nested models", `{"model":"model-a","nested":[{"model":"x"},{"model":"y"}],"text":"\"model\":false"}`, "model-a", "", ""},
				{"long unrelated key", `{"` + large + `":"x","model":"model-a"}`, "model-a", "", ""},
				{"duplicate model", `{"model":"model-a","model":"model-b"}`, "", "", "model must be provided once"},
				{"duplicate key across reads", acrossRead, "", "", "model must be provided once"},
				{"wrong model type", `{"model":false}`, "", "", "field model must be a string"},
				{"wrong group type", `{"model":"model-a","group":[]}`, "", "", "field group must be a string"},
				{"trailing JSON", `{"model":"model-a"} {}`, "", "", "invalid JSON request body"},
				{"truncated payload", `{"model":"model-a","input":"` + large, "", "", "invalid JSON request body"},
			} {
				t.Run(tt.name, func(t *testing.T) {
					storage, err := common.CreateBodyStorage([]byte(tt.body))
					require.NoError(t, err)
					t.Cleanup(func() { require.NoError(t, storage.Close()) })
					require.Equal(t, disk, storage.IsDisk())
					c, _ := gin.CreateTestContext(httptest.NewRecorder())
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(tt.body))
					c.Request.Header.Set("Content-Type", "application/json")
					if disk {
						c.Set(common.KeyBodyStorage, streamedBodyStorage{storage})
					} else {
						c.Set(common.KeyBodyStorage, storage)
					}
					request, err := getModelFromJSONBody(c)
					if tt.wantError != "" {
						require.EqualError(t, err, tt.wantError)
						return
					}
					require.NoError(t, err)
					assert.Equal(t, tt.model, request.Model)
					assert.Equal(t, tt.group, request.Group)
					if tt.name == "large body" {
						stream, background := jsonBodyBoolFlags(c)
						assert.True(t, stream)
						assert.False(t, background)
					}
					var decoded ModelRequest
					require.NoError(t, common.UnmarshalBodyReusableNoCopy(c, &decoded))
					assert.Equal(t, *request, decoded)
					replayed, err := io.ReadAll(c.Request.Body)
					require.NoError(t, err)
					assert.Equal(t, tt.body, string(replayed))
				})
			}
		})
	}
}

func TestChannelMatchesExpectedTaskPluginUsesGenericChannelSetting(t *testing.T) {
	channel := &model.Channel{Type: constant.ChannelTypeTaskPlugin}
	channel.SetSetting(dto.ChannelSettings{TaskPluginKey: "generic-alpha"})

	assert.True(t, channelMatchesExpectedTaskPlugin(nil, channel, "generic-alpha"))
	assert.False(t, channelMatchesExpectedTaskPlugin(nil, channel, "generic-beta"))
	assert.False(t, channelMatchesExpectedTaskPlugin(nil, channel, ""))
}

func TestChannelMatchesExpectedTaskPluginUsesPinnedLegacyIndex(t *testing.T) {
	registry := jsplugin.NewRegistry()
	alpha, err := registry.Register(distributorTaskPluginSource("legacy-alpha", constant.ChannelTypeKling), jsplugin.Options{})
	require.NoError(t, err)
	pinnedGeneration := registry.Generation()

	require.NoError(t, registry.Unregister("legacy-alpha"))
	_, err = registry.Register(distributorTaskPluginSource("legacy-beta", constant.ChannelTypeKling), jsplugin.Options{})
	require.NoError(t, err)

	c, _ := gin.CreateTestContext(nil)
	c.Set(jsplugin.ContextKeyPinnedPlugin, jsplugin.PinnedPlugin{
		Generation: pinnedGeneration,
		Plugin:     alpha,
	})
	channel := &model.Channel{Type: constant.ChannelTypeKling}

	assert.True(t, channelMatchesExpectedTaskPlugin(c, channel, "legacy-alpha"))
	assert.False(t, channelMatchesExpectedTaskPlugin(c, channel, "legacy-beta"))
	assert.False(t, channelMatchesExpectedTaskPlugin(c, &model.Channel{Type: constant.ChannelTypeJimeng}, "legacy-alpha"))
}

// Two plugins may declare one built-in channel type, each with its own
// models: a channel of the type serves the plugin of the requested model, and
// when both declare it the first in key order runs.
func TestSharedChannelTypeServesEachDeclaringPlugin(t *testing.T) {
	registry := jsplugin.NewRegistry()
	_, err := registry.Register(distributorEndpointPluginSourceWithModels("zhipu-video", constant.ChannelTypeZhipu_v4, "glm-video", "glm-shared"), jsplugin.Options{})
	require.NoError(t, err)
	_, err = registry.Register(distributorEndpointPluginSourceWithModels("zhipu-image", constant.ChannelTypeZhipu_v4, "glm-image", "glm-shared"), jsplugin.Options{})
	require.NoError(t, err)
	generation := registry.Generation()
	require.Empty(t, registry.RoutingErrors())
	channel := &model.Channel{Id: 1, Type: constant.ChannelTypeZhipu_v4}

	for _, testCase := range []struct{ model, plugin string }{
		{model: "glm-video", plugin: "zhipu-video"},
		{model: "glm-image", plugin: "zhipu-image"},
		{model: "glm-shared", plugin: "zhipu-image"},
	} {
		t.Run(testCase.model, func(t *testing.T) {
			candidates := generation.LookupEndpointCandidates("POST", "/v1/responses", testCase.model)
			require.NotEmpty(t, candidates)
			c, _ := gin.CreateTestContext(nil)
			c.Set(jsplugin.ContextKeyPinnedPlugin, jsplugin.PinnedPlugin{Generation: generation, Plugin: candidates[len(candidates)-1].Plugin})
			c.Set(jsplugin.ContextKeyPinnedEndpoint, jsplugin.PinnedEndpoint{
				Generation: generation,
				Plugin:     candidates[len(candidates)-1].Plugin,
				Protocol:   candidates[len(candidates)-1].Protocol,
				Operation:  candidates[len(candidates)-1].Operation,
				Model:      testCase.model,
				Candidates: candidates,
			})
			expected := candidates[len(candidates)-1].Plugin.Meta.Key
			c.Set("expected_task_plugin_key", expected)

			assert.True(t, channelMatchesExpectedTaskPlugin(c, channel, expected))
			require.Nil(t, SetupContextForSelectedChannel(c, channel, testCase.model))
			value, exists := c.Get(jsplugin.ContextKeyPinnedEndpoint)
			require.True(t, exists)
			assert.Equal(t, testCase.plugin, value.(jsplugin.PinnedEndpoint).Plugin.Meta.Key)
		})
	}
}

func TestChannelMatchesExpectedTaskPluginRejectsUnindexedLegacyChannel(t *testing.T) {
	registry := jsplugin.NewRegistry()
	plugin, err := registry.Register(distributorTaskPluginSource("legacy-alpha", constant.ChannelTypeKling), jsplugin.Options{})
	require.NoError(t, err)

	c, _ := gin.CreateTestContext(nil)
	c.Set(jsplugin.ContextKeyPinnedPlugin, jsplugin.PinnedPlugin{
		Generation: registry.Generation(),
		Plugin:     plugin,
	})

	assert.False(t, channelMatchesExpectedTaskPlugin(c, &model.Channel{Type: constant.ChannelTypeJimeng}, "legacy-alpha"))
	assert.False(t, channelMatchesExpectedTaskPlugin(c, &model.Channel{Type: 0}, "legacy-alpha"))
	assert.True(t, channelMatchesExpectedTaskPlugin(c, &model.Channel{Type: constant.ChannelTypeJimeng}, ""))
	assert.False(t, channelMatchesExpectedTaskPlugin(nil, &model.Channel{Type: constant.ChannelTypeKling}, "legacy-alpha"))

	c.Set("expected_task_plugin_key", "legacy-alpha")
	setupErr := SetupContextForSelectedChannel(c, &model.Channel{Type: constant.ChannelTypeJimeng}, "task-model")
	require.NotNil(t, setupErr)
	assert.Contains(t, setupErr.Error(), "does not match")
}

func TestSetupContextForSelectedChannelReplacesOrganizationOnRetry(t *testing.T) {
	first, second, empty := "org-first", "org-second", ""
	for _, tt := range []struct {
		name         string
		organization *string
		want         string
	}{
		{"unset", nil, ""},
		{"empty", &empty, ""},
		{"different", &second, "org-second"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

			require.Nil(t, SetupContextForSelectedChannel(c, &model.Channel{Id: 1, Type: constant.ChannelTypeOpenAI, Key: "sk-first", OpenAIOrganization: &first}, "gpt-4o"))
			require.Equal(t, "org-first", common.GetContextKeyString(c, constant.ContextKeyChannelOrganization))

			require.Nil(t, SetupContextForSelectedChannel(c, &model.Channel{Id: 2, Type: constant.ChannelTypeOpenAI, Key: "sk-second", OpenAIOrganization: tt.organization}, "gpt-4o"))
			assert.Equal(t, "sk-second", common.GetContextKeyString(c, constant.ContextKeyChannelKey))
			assert.Equal(t, tt.want, common.GetContextKeyString(c, constant.ContextKeyChannelOrganization))
		})
	}
}

func TestSharedEndpointRebindsToSelectedLegacyProvider(t *testing.T) {
	registry := jsplugin.NewRegistry()
	_, err := registry.Register(distributorEndpointPluginSource("gemini-shared", constant.ChannelTypeGemini), jsplugin.Options{})
	require.NoError(t, err)
	_, err = registry.Register(distributorEndpointPluginSource("vertex-shared", constant.ChannelTypeVertexAi), jsplugin.Options{})
	require.NoError(t, err)
	candidates := registry.Generation().LookupEndpointCandidates("POST", "/v1/responses", "task-model")
	require.Len(t, candidates, 2)

	c, _ := gin.CreateTestContext(nil)
	c.Set(jsplugin.ContextKeyPinnedPlugin, jsplugin.PinnedPlugin{Generation: registry.Generation(), Plugin: candidates[0].Plugin})
	c.Set(jsplugin.ContextKeyPinnedEndpoint, jsplugin.PinnedEndpoint{
		Generation: registry.Generation(),
		Plugin:     candidates[0].Plugin,
		Protocol:   candidates[0].Protocol,
		Operation:  candidates[0].Operation,
		Model:      "task-model",
		Candidates: candidates,
	})
	c.Set("expected_task_plugin_key", candidates[0].Plugin.Meta.Key)

	geminiChannel := &model.Channel{Id: 1, Type: constant.ChannelTypeGemini}
	vertexChannel := &model.Channel{Id: 2, Type: constant.ChannelTypeVertexAi}
	assert.True(t, channelMatchesExpectedTaskPlugin(c, geminiChannel, candidates[0].Plugin.Meta.Key))
	assert.True(t, channelMatchesExpectedTaskPlugin(c, vertexChannel, candidates[0].Plugin.Meta.Key))
	assert.False(t, channelMatchesExpectedTaskPlugin(c, &model.Channel{Type: constant.ChannelTypeKling}, candidates[0].Plugin.Meta.Key))

	require.Nil(t, SetupContextForSelectedChannel(c, vertexChannel, "task-model"))
	pinnedValue, exists := c.Get(jsplugin.ContextKeyPinnedEndpoint)
	require.True(t, exists)
	pinned, ok := pinnedValue.(jsplugin.PinnedEndpoint)
	require.True(t, ok)
	assert.Equal(t, "vertex-shared", pinned.Plugin.Meta.Key)
	assert.Equal(t, "vertex-shared", c.GetString("expected_task_plugin_key"))
	assert.Equal(t, "vertex-shared", c.GetString("task_plugin_key"))
	assert.True(t, channelMatchesExpectedTaskPlugin(c, geminiChannel, "vertex-shared"), "a retry may select another declared provider")
}

func distributorTaskPluginSource(key string, channelType int) string {
	return fmt.Sprintf(`
export const meta = {
  apiVersion: 1,
  key: %q,
  name: %q,
  version: "1.0.0",
  author: {name: "Test"},
  channelTypes: [%d],
  models: ["task-model"],
  fetchMode: "per_task",
};
export function buildSubmitRequest() { return {}; }
export function parseSubmitResponse() { return {taskId: "task"}; }
export function buildQueryRequest() { return {}; }
export function parseTaskResult() { return {status: "SUCCESS"}; }
`, key, key, channelType)
}

func distributorEndpointPluginSource(key string, channelType int) string {
	return distributorEndpointPluginSourceWithModels(key, channelType, "task-model")
}

func distributorEndpointPluginSourceWithModels(key string, channelType int, models ...string) string {
	encoded, _ := common.Marshal(models)
	return fmt.Sprintf(`
export const meta = {
  apiVersion: 1,
  key: %q,
  name: %q,
  version: "1.0.0",
  author: {name: "Test"},
  channelTypes: [%d],
  models: %s,
  fetchMode: "per_task",
  protocols: [{name: "openai_responses", supports: ["stream", "sync", "background"]}],
};
export function buildSubmitRequest() { return {}; }
export function parseSubmitResponse() { return {taskId: "task"}; }
export function buildQueryRequest() { return {}; }
export function parseTaskResult() { return {status: "SUCCESS"}; }
export const protocols = {openai_responses: {
  decodeRequest: function(ctx) { return {kind: "submit", model: ctx.model, requestBody: ctx.body.value}; },
  renderEvents: function() { return {events: [], state: null, done: false}; },
  renderFinal: function() { return {output: []}; },
}};
`, key, key, channelType, encoded)
}

func TestTokenModelLimitAllowsLegacyAliasAndModifierVariant(t *testing.T) {
	aliasOnly := map[string]bool{"claude-3-7-sonnet-thinking": true}
	assert.True(t, TokenModelLimitAllows(aliasOnly, "claude-3-7-sonnet-thinking"))
	assert.False(t, TokenModelLimitAllows(aliasOnly, "claude-3-7-sonnet"))

	baseOnly := map[string]bool{"claude-3-7-sonnet": true}
	assert.True(t, TokenModelLimitAllows(baseOnly, "claude-3-7-sonnet@thinking:on"))
	assert.True(t, TokenModelLimitAllows(baseOnly, "claude-3-7-sonnet-thinking"))

	wildcard := map[string]bool{"gemini-2.5-flash-thinking-*": true}
	assert.True(t, TokenModelLimitAllows(wildcard, "gemini-2.5-flash-thinking-8192"))
}

// /v1/tools/search and /v1/tools/fetch always route and bill by the DeepSeek
// routing names. A model named in the body is ignored: a chat model there
// would price the call at zero tokens.
func TestGetModelRequestAssignsDeepSeekToolRoutingNames(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct{ path, body, want string }{
		{"/v1/tools/search", `{"query":"deepseek","count":3}`, constant.DeepSeekSearchModel},
		{"/v1/tools/fetch", `{"url":"https://example.com/"}`, constant.DeepSeekFetchModel},
		{"/v1/tools/search", `{"query":"deepseek","model":"deepseek-flash"}`, constant.DeepSeekSearchModel},
		{"/v1/tools/fetch", `{"url":"https://example.com/","model":"deepseek-v4-pro"}`, constant.DeepSeekFetchModel},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
		c.Request.Header.Set("Content-Type", "application/json")
		modelRequest, shouldSelectChannel, err := getModelRequest(c)
		require.NoError(t, err, tc.body)
		assert.True(t, shouldSelectChannel, tc.body)
		assert.Equal(t, tc.want, modelRequest.Model, tc.body)
	}
}

func TestTokenModelLimitAllowsExemptAtNameByFullName(t *testing.T) {
	settings := model_setting.GetGlobalSettings()
	original := append([]string(nil), settings.ThinkingModelBlacklist...)
	t.Cleanup(func() { settings.ThinkingModelBlacklist = original })
	settings.ThinkingModelBlacklist = append(original, "re:.*@sha256:.*")

	fullOnly := map[string]bool{"opaque@sha256:deadbeef": true}
	assert.True(t, TokenModelLimitAllows(fullOnly, "opaque@sha256:deadbeef"))

	baseOnly := map[string]bool{"opaque": true}
	assert.False(t, TokenModelLimitAllows(baseOnly, "opaque@sha256:deadbeef"))
}

func TestDistributeModelAvailability(t *testing.T) {
	require.NoError(t, i18n.Init())
	autoGroups := setting.AutoGroups2JsonString()
	usableGroups := setting.UserUsableGroups2JSONString()
	groupRatios := ratio_setting.GroupRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, setting.UpdateAutoGroupsByJsonString(autoGroups))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(usableGroups))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(groupRatios))
	})
	require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["default","vip"]`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","vip":"VIP"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))

	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := setupChannelRoutingTestDB(t, dialect)
			for _, channel := range []*model.Channel{
				{Group: "default", Models: "online", Status: common.ChannelStatusEnabled},
				{Group: "default", Models: "auto-paused", Status: common.ChannelStatusAutoDisabled},
				{Group: "vip", Models: "deepseek-flash", Status: common.ChannelStatusManuallyDisabled},
				{Group: "private", Models: "private-only", Status: common.ChannelStatusEnabled},
			} {
				channel.Type = constant.ChannelTypeOpenAI
				channel.Key = "routing-test"
				require.NoError(t, db.Create(channel).Error)
				require.NoError(t, channel.AddAbilities(db))
			}
			for _, cache := range []bool{false, true} {
				common.MemoryCacheEnabled = cache
				model.InitChannelCache()
				for _, tc := range []struct {
					name, group, model, path string
					tokenGroups              []string
					status                   int
					lookupFailure            bool
				}{
					{name: "unknown", group: "default", model: "unknown", status: http.StatusNotFound},
					{name: "other group only", path: "/v1/messages", group: "default", model: "private-only", status: http.StatusNotFound},
					{name: "manually disabled", path: "/v1/messages", group: "vip", model: "deepseek-flash", status: http.StatusServiceUnavailable},
					{name: "automatically disabled", group: "default", model: "auto-paused", status: http.StatusServiceUnavailable},
					{name: "normalized model in later auto group", group: "auto", model: "deepseek-flash@effort:max", status: http.StatusServiceUnavailable},
					{name: "restricted auto groups", group: "auto", tokenGroups: []string{"default"}, model: "deepseek-flash", status: http.StatusNotFound},
					{name: "enabled", group: "auto", model: "online", status: http.StatusNoContent},
					{name: "lookup error", group: "auto", model: "unknown", status: http.StatusServiceUnavailable, lookupFailure: true},
					{name: "healthy group after lookup error", group: "auto", tokenGroups: []string{"vip", "default"}, model: "online", status: http.StatusNoContent, lookupFailure: true},
				} {
					t.Run(fmt.Sprintf("cache=%t/%s", cache, tc.name), func(t *testing.T) {
						if tc.lookupFailure {
							failNext := true
							queries := db.Callback().Query()
							abilityTable := db.NamingStrategy.TableName("Ability")
							const callback = "test:fail_first_route_lookup"
							require.NoError(t, queries.Before("gorm:query").Register(callback, func(tx *gorm.DB) {
								if failNext && tx.Statement.Table == abilityTable {
									failNext = false
									tx.AddError(errors.New("channel lookup failed"))
								}
							}))
							t.Cleanup(func() {
								require.NoError(t, queries.Remove(callback))
								assert.Equal(t, cache && tc.status == http.StatusNoContent, failNext)
							})
						}
						path := common.GetStringIfEmpty(tc.path, "/v1/chat/completions")
						router := gin.New()
						router.POST(path, func(c *gin.Context) {
							common.SetContextKey(c, constant.ContextKeyUsingGroup, tc.group)
							common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
							if tc.tokenGroups != nil {
								common.SetContextKey(c, constant.ContextKeyTokenAutoGroups, tc.tokenGroups)
							}
						}, Distribute(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
						req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(fmt.Sprintf(`{"model":%q}`, tc.model)))
						req.Header.Set("Content-Type", "application/json")
						req.Header.Set("Accept-Language", "en")
						w := httptest.NewRecorder()
						router.ServeHTTP(w, req)
						require.Equal(t, tc.status, w.Code, w.Body.String())
						if tc.status == http.StatusNotFound {
							assert.Contains(t, w.Body.String(), `"code":"model_not_found"`)
							assert.Contains(t, w.Body.String(), "Model "+tc.model+" is not configured for any group available to this request")
						}
					})
				}
			}
		})
	}
}

func TestDistributeHidesTaskPluginDetailsButLogsDiagnostics(t *testing.T) {
	require.NoError(t, i18n.Init())
	const group = "private-plugin-error-test-group"
	db := setupChannelRoutingTestDB(t, "sqlite")
	channel := &model.Channel{Type: constant.ChannelTypeKling, Group: group, Models: "task-model", Status: common.ChannelStatusManuallyDisabled}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, channel.AddAbilities(db))
	common.MemoryCacheEnabled = true
	model.InitChannelCache()
	for _, locale := range []struct{ language, message string }{
		{"en", "No available channel for model task-model under group " + group + ": the model is claimed by a task plugin, which has no enabled channel serving it (distributor)"},
		{"zh-CN", "分组 " + group + " 下模型 task-model 无可用渠道：该模型由任务插件认领，但当前没有启用的渠道可服务此模型（distributor）"},
		{"zh-TW", "分組 " + group + " 下模型 task-model 無可用管道：該模型由任務插件認領，但目前沒有啟用的管道可服務此模型（distributor）"},
	} {
		for _, providerCount := range []int{1, 2} {
			t.Run(fmt.Sprintf("%s/%d_providers", locale.language, providerCount), func(t *testing.T) {
				registry := jsplugin.NewRegistry()
				keys := []string{"private-provider-alpha", "private-provider-beta"}[:providerCount]
				for index, key := range keys {
					_, err := registry.Register(distributorEndpointPluginSource(key, constant.ChannelTypeKling+index), jsplugin.Options{})
					require.NoError(t, err)
				}
				generation := registry.Generation()
				candidates := generation.LookupEndpointCandidates("POST", "/v1/responses", "task-model")
				require.Len(t, candidates, providerCount)

				var logs bytes.Buffer
				common.LogWriterMu.Lock()
				previousWriter := gin.DefaultErrorWriter
				gin.DefaultErrorWriter = &logs
				common.LogWriterMu.Unlock()
				t.Cleanup(func() {
					common.LogWriterMu.Lock()
					gin.DefaultErrorWriter = previousWriter
					common.LogWriterMu.Unlock()
				})

				router := gin.New()
				router.POST("/v1/responses", RequestId(), func(c *gin.Context) {
					common.SetContextKey(c, constant.ContextKeyUsingGroup, group)
					c.Set("resolved_task_model", "task-model")
					c.Set("expected_task_plugin_key", keys[0])
					c.Set(jsplugin.ContextKeyPinnedPlugin, jsplugin.PinnedPlugin{Generation: generation, Plugin: candidates[0].Plugin})
					if providerCount > 1 {
						c.Set(jsplugin.ContextKeyPinnedEndpoint, jsplugin.PinnedEndpoint{
							Generation: generation, Plugin: candidates[0].Plugin,
							Protocol: candidates[0].Protocol, Operation: candidates[0].Operation,
							Model: "task-model", Candidates: candidates,
						})
					}
				}, Distribute(), func(c *gin.Context) {
					t.Error("unavailable requests must stop before the relay handler")
					c.Status(http.StatusNoContent)
				})
				request := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
				request.Header.Set("Accept-Language", locale.language)
				recorder := httptest.NewRecorder()
				router.ServeHTTP(recorder, request)

				require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
				requestID := recorder.Header().Get(common.RequestIdKey)
				require.NotEmpty(t, requestID)
				assert.JSONEq(t, fmt.Sprintf(`{"error":{"message":%q,"type":"new_api_error","code":"model_not_found"}}`,
					locale.message+" (request id: "+requestID+")"), recorder.Body.String())
				assert.NotContains(t, recorder.Body.String(), "disable or override")
				for _, key := range keys {
					assert.NotContains(t, recorder.Body.String(), key)
					assert.Contains(t, logs.String(), key)
				}
				assert.Contains(t, logs.String(), requestID)
				assert.Contains(t, logs.String(), `group="`+group+`"`)
				assert.Contains(t, logs.String(), `model="task-model"`)
				assert.Contains(t, logs.String(), "reason=no_eligible_channel")
			})
		}
	}
}

func TestNoAvailableChannelMessageWithoutPlugin(t *testing.T) {
	require.NoError(t, i18n.Init())
	plain, _ := gin.CreateTestContext(nil)
	plain.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	plain.Request.Header.Set("Accept-Language", "en")
	generic := noAvailableChannelMessage(plain, "default", "gpt-4o", i18n.MsgDistributorNoAvailableChannel)
	assert.NotContains(t, generic, "task plugin")
	assert.Contains(t, generic, "gpt-4o")
}

func TestSharedEndpointRebindsToSelectedType61Plugin(t *testing.T) {
	registry := jsplugin.NewRegistry()
	for _, key := range []string{"alpha", "beta"} {
		source := strings.Replace(distributorEndpointPluginSource(key, 0), "channelTypes: [0],", "", 1)
		_, err := registry.Register(source, jsplugin.Options{})
		require.NoError(t, err)
	}
	generation := registry.Generation()
	candidates := generation.LookupEndpointCandidates("POST", "/v1/responses", "task-model")
	require.Len(t, candidates, 2)
	c, _ := gin.CreateTestContext(nil)
	c.Set(jsplugin.ContextKeyPinnedPlugin, jsplugin.PinnedPlugin{Generation: generation, Plugin: candidates[0].Plugin})
	c.Set(jsplugin.ContextKeyPinnedEndpoint, jsplugin.PinnedEndpoint{Generation: generation, Plugin: candidates[0].Plugin, Protocol: candidates[0].Protocol, Operation: candidates[0].Operation, Model: "task-model", Candidates: candidates})
	c.Set("expected_task_plugin_key", "alpha")
	channel := &model.Channel{Id: 2, Type: constant.ChannelTypeTaskPlugin}
	channel.SetSetting(dto.ChannelSettings{TaskPluginKey: "unrelated"})
	assert.False(t, channelMatchesExpectedTaskPlugin(c, channel, "alpha"))
	channel.SetSetting(dto.ChannelSettings{TaskPluginKey: "beta"})
	require.Nil(t, SetupContextForSelectedChannel(c, channel, "task-model"))
	assert.Equal(t, "beta", c.GetString("task_plugin_key"))
	assert.Equal(t, "beta", c.GetString("expected_task_plugin_key"))
	assert.Equal(t, "beta", c.MustGet(jsplugin.ContextKeyPinnedEndpoint).(jsplugin.PinnedEndpoint).Plugin.Meta.Key)
}

// On a native path two plugins declare, the selected channel names the
// executing plugin, which takes over the route and the task identity.
func TestSharedNativeRouteRebindsToSelectedPlugin(t *testing.T) {
	registry := jsplugin.NewRegistry()
	for _, key := range []string{"route-alpha", "route-beta"} {
		_, err := registry.Register(fmt.Sprintf(`
export const meta = {apiVersion: 1, key: %q, name: %q, version: "1.0.0", author: {name: "Test"}, models: ["task-model"], fetchMode: "per_task",
	routes: [{method: "POST", path: "/probe/v1/jobs", type: "submit", decode: "decode", render: "render"}]};
export const native = {decode() { return {}; }, render() { return {}; }};
export function buildSubmitRequest() { return {}; }
export function parseSubmitResponse() { return {}; }
export function buildQueryRequest() { return {}; }
export function parseTaskResult() { return {}; }
`, key, key), jsplugin.Options{})
		require.NoError(t, err)
	}
	generation := registry.Generation()
	candidates := generation.LookupDeclaredRoutes("POST", "/probe/v1/jobs")
	require.Len(t, candidates, 2)
	c, _ := gin.CreateTestContext(nil)
	c.Set(jsplugin.ContextKeyPinnedPlugin, jsplugin.PinnedPlugin{Generation: generation, Plugin: candidates[0].Plugin})
	c.Set(jsplugin.ContextKeyPinnedRoute, jsplugin.PinnedRoute{Generation: generation, Plugin: candidates[0].Plugin, Route: candidates[0].Route, Candidates: candidates})
	c.Set("expected_task_plugin_key", "route-alpha")
	channel := &model.Channel{Id: 3, Type: constant.ChannelTypeTaskPlugin}
	channel.SetSetting(dto.ChannelSettings{TaskPluginKey: "unrelated"})
	assert.False(t, channelMatchesExpectedTaskPlugin(c, channel, "route-alpha"))
	channel.SetSetting(dto.ChannelSettings{TaskPluginKey: "route-beta"})

	require.Nil(t, SetupContextForSelectedChannel(c, channel, "task-model"))
	pinned := c.MustGet(jsplugin.ContextKeyPinnedRoute).(jsplugin.PinnedRoute)
	assert.Same(t, candidates[1].Plugin, pinned.Plugin)
	assert.Equal(t, candidates[1].Route, pinned.Route)
	assert.Same(t, candidates[1].Plugin, c.MustGet(jsplugin.ContextKeyPinnedPlugin).(jsplugin.PinnedPlugin).Plugin)
	for _, key := range []string{"expected_task_plugin_key", "task_plugin_key", "platform"} {
		assert.Equal(t, "route-beta", c.GetString(key), key)
	}
}

func TestChannelMatchesExpectedTaskPluginUsesNewAPIExtensions(t *testing.T) {
	channel := &model.Channel{Type: constant.ChannelTypeNewAPI}
	channel.SetSetting(dto.ChannelSettings{TaskPluginKey: "single", TaskExtendPluginKeys: []string{"ext-alpha", "ext-beta"}})

	assert.True(t, channelMatchesExpectedTaskPlugin(nil, channel, "ext-alpha"))
	assert.True(t, channelMatchesExpectedTaskPlugin(nil, channel, "single"), "the single key stays valid on a New API channel")
	assert.False(t, channelMatchesExpectedTaskPlugin(nil, channel, "ext-gamma"))
	assert.True(t, channelMatchesExpectedTaskPlugin(nil, channel, ""), "requests without a pinned plugin still use the gateway")
	assert.False(t, channelMatchesExpectedTaskPlugin(nil, &model.Channel{Type: constant.ChannelTypeNewAPI}, "ext-alpha"))
}

func TestSharedEndpointRebindsToBoundNewAPIExtension(t *testing.T) {
	registry := jsplugin.NewRegistry()
	for _, key := range []string{"alpha", "beta"} {
		source := strings.Replace(distributorEndpointPluginSource(key, 0), "channelTypes: [0],", "", 1)
		_, err := registry.Register(source, jsplugin.Options{})
		require.NoError(t, err)
	}
	generation := registry.Generation()
	candidates := generation.LookupEndpointCandidates("POST", "/v1/responses", "task-model")
	require.Len(t, candidates, 2)
	pin := func(expected string) *gin.Context {
		pinned := candidates[0]
		if candidates[1].Plugin.Meta.Key == expected {
			pinned = candidates[1]
		}
		c, _ := gin.CreateTestContext(nil)
		c.Set(jsplugin.ContextKeyPinnedPlugin, jsplugin.PinnedPlugin{Generation: generation, Plugin: pinned.Plugin})
		c.Set(jsplugin.ContextKeyPinnedEndpoint, jsplugin.PinnedEndpoint{Generation: generation, Plugin: pinned.Plugin, Protocol: pinned.Protocol, Operation: pinned.Operation, Model: "task-model", Candidates: candidates})
		c.Set("expected_task_plugin_key", expected)
		return c
	}

	channel := &model.Channel{Id: 3, Type: constant.ChannelTypeNewAPI}
	channel.SetSetting(dto.ChannelSettings{TaskExtendPluginKeys: []string{"unrelated"}})
	assert.False(t, channelMatchesExpectedTaskPlugin(pin("alpha"), channel, "alpha"))

	channel.SetSetting(dto.ChannelSettings{TaskExtendPluginKeys: []string{"beta"}})
	c := pin("alpha")
	require.Nil(t, SetupContextForSelectedChannel(c, channel, "task-model"))
	assert.Equal(t, "beta", c.GetString("task_plugin_key"), "the only bound candidate executes")
	assert.Equal(t, "beta", c.GetString("expected_task_plugin_key"))
	assert.Equal(t, "beta", c.MustGet(jsplugin.ContextKeyPinnedEndpoint).(jsplugin.PinnedEndpoint).Plugin.Meta.Key)

	channel.SetSetting(dto.ChannelSettings{TaskExtendPluginKeys: []string{"alpha", "beta"}})
	c = pin("beta")
	require.Nil(t, SetupContextForSelectedChannel(c, channel, "task-model"))
	assert.Equal(t, "alpha", c.GetString("task_plugin_key"), "the first bound candidate executes regardless of the earlier pin")
	assert.Equal(t, "alpha", c.MustGet(jsplugin.ContextKeyPinnedEndpoint).(jsplugin.PinnedEndpoint).Plugin.Meta.Key)
}

func TestGeminiModelPathParsingAndRejection(t *testing.T) {
	tests := []struct {
		name      string
		target    string
		body      string
		wantModel string
		wantErr   bool
	}{
		{
			name:      "v1beta generateContent",
			target:    "/v1beta/models/gemini-2.5-flash:generateContent",
			wantModel: "gemini-2.5-flash",
		},
		{
			name:      "v1beta streamGenerateContent with query",
			target:    "/v1beta/models/gemini-2.5-pro-preview-03-25:streamGenerateContent?alt=sse",
			wantModel: "gemini-2.5-pro-preview-03-25",
		},
		{
			name:      "v1 embedContent",
			target:    "/v1/models/gemini-embedding-001:embedContent",
			wantModel: "gemini-embedding-001",
		},
		{
			name:      "v1beta batchEmbedContents",
			target:    "/v1beta/models/text-embedding-004:batchEmbedContents",
			wantModel: "text-embedding-004",
		},
		{
			name:      "v1beta slash-namespaced vendor/model",
			target:    "/v1beta/models/google/gemini-2.5-flash:generateContent",
			wantModel: "google/gemini-2.5-flash",
		},
		{
			name:      "v1 slash-namespaced vendor/model streaming",
			target:    "/v1/models/deepseek-ai/DeepSeek-R1:streamGenerateContent?alt=sse",
			wantModel: "deepseek-ai/DeepSeek-R1",
		},
		{
			name:      "legacy v1 engines embeddings",
			target:    "/v1/engines/text-embedding-ada-002/embeddings",
			body:      `{"input":"hi"}`,
			wantModel: "text-embedding-ada-002",
		},
		{
			name:    "dot-segment traversal to another model",
			target:  "/v1beta/models/cheap-model:generateContent/../expensive-model:generateContent",
			wantErr: true,
		},
		{
			name:    "dot-segment traversal to another endpoint on v1",
			target:  "/v1/models/cheap-model:generateContent/../../v1/chat/completions",
			wantErr: true,
		},
		{
			name:    "dot-segment traversal inside namespaced model",
			target:  "/v1beta/models/google/../gemini-2.5-pro:generateContent",
			wantErr: true,
		},
		{
			name:    "single dot segment inside namespaced model",
			target:  "/v1beta/models/google/./gemini-2.5-pro:generateContent",
			wantErr: true,
		},
		{
			name:    "empty segment double slash in model",
			target:  "/v1beta/models/google//gemini-2.5-flash:generateContent",
			wantErr: true,
		},
		{
			name:    "leading slash before model",
			target:  "/v1beta/models//gemini-2.5-flash:generateContent",
			wantErr: true,
		},
		{
			name:    "trailing slash before colon",
			target:  "/v1beta/models/gemini-2.5-flash/:generateContent",
			wantErr: true,
		},
		{
			name:    "percent-encoded slash traversal",
			target:  "/v1beta/models/cheap-model:generateContent%2f..%2fexpensive-model:generateContent",
			wantErr: true,
		},
		{
			name:    "percent-encoded dot traversal",
			target:  "/v1beta/models/cheap-model%2e%2e:generateContent",
			wantErr: true,
		},
		{
			name:    "double-encoded query delimiter in model",
			target:  "/v1beta/models/gpt-4-gizmo-%253fextra=1:generateContent",
			wantErr: true,
		},
		{
			name:    "triple-encoded slash in model",
			target:  "/v1beta/models/gpt-4-gizmo-%25252f:generateContent",
			wantErr: true,
		},
		{
			name:    "backslash in model segment",
			target:  "/v1beta/models/cheap%5cexpensive:generateContent",
			wantErr: true,
		},
		{
			name:    "matrix semicolon in model segment",
			target:  "/v1beta/models/gemini-2.5-flash;param=1:generateContent",
			wantErr: true,
		},
		{
			name:    "trailing slash after action",
			target:  "/v1beta/models/gemini-2.5-flash:generateContent/",
			wantErr: true,
		},
		{
			name:    "unallowlisted action",
			target:  "/v1beta/models/gemini-2.5-flash:predict",
			wantErr: true,
		},
		{
			name:    "countTokens on v1 models path",
			target:  "/v1/models/gemini-2.5-flash:countTokens",
			wantErr: true,
		},
		{
			name:    "missing action",
			target:  "/v1beta/models/gemini-2.5-flash",
			wantErr: true,
		},
		{
			name:    "empty model before colon",
			target:  "/v1beta/models/:generateContent",
			wantErr: true,
		},
		{
			name:    "control character in model",
			target:  "/v1beta/models/gemini-2.5-flash%0d%0a:generateContent",
			wantErr: true,
		},
		{
			name:    "c1 control character in model",
			target:  "/v1beta/models/gemini-2.5-flash%c2%85:generateContent",
			wantErr: true,
		},
		{
			name:    "legacy engines traversal with body model",
			target:  "/v1/engines/../embeddings",
			body:    `{"model":"allowed-model","input":"hi"}`,
			wantErr: true,
		},
		{
			name:    "legacy engines encoded slash traversal",
			target:  "/v1/engines/..%2fchat/embeddings",
			body:    `{"model":"allowed-model","input":"hi"}`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := tt.body
			if body == "" {
				body = `{"contents":[{"parts":[{"text":"hi"}]}]}`
			}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, tt.target, strings.NewReader(body))

			req, shouldSelect, err := getModelRequest(c)
			if tt.wantErr {
				require.Error(t, err)
				assert.False(t, shouldSelect)
				assert.Nil(t, req)
				return
			}
			require.NoError(t, err)
			assert.True(t, shouldSelect)
			require.NotNil(t, req)
			assert.Equal(t, tt.wantModel, req.Model)
		})
	}
}

func TestTokenAuthStripsGeminiQueryKey(t *testing.T) {
	require.NoError(t, i18n.Init())
	gin.SetMode(gin.TestMode)
	setupDashboardAuthMiddlewareTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Token{}))
	t.Setenv("LOG_SQL_DSN", "")
	require.NoError(t, model.InitLogDB())

	user := createMiddlewarePATUser(t, "gemini-key-owner", "gemini-key-owner-pat")
	rawKey := "geminiquerykey1234567890"
	require.NoError(t, model.DB.Create(&model.Token{
		UserId:         user.Id,
		Key:            rawKey,
		Name:           "gemini query key",
		Status:         common.TokenStatusEnabled,
		ExpiredTime:    -1,
		UnlimitedQuota: true,
	}).Error)

	var seenQuery, seenRequestURI string
	var seenFlag bool
	router := gin.New()
	capture := func(c *gin.Context) {
		seenQuery = c.Request.URL.RawQuery
		seenRequestURI = c.Request.RequestURI
		seenFlag = common.GetContextKeyBool(c, constant.ContextKeyGeminiQueryKey)
		c.Status(http.StatusOK)
	}
	router.GET("/v1/models", TokenAuth(), capture)
	router.POST("/v1beta/models/*path", TokenAuth(), capture)

	tests := []struct {
		name       string
		method     string
		target     string
		authHeader string
		wantStatus int
		wantQuery  string
		wantReqURI string
		wantFlag   bool
	}{
		{
			name:       "strips key while preserving alt=sse on v1beta relay",
			method:     http.MethodPost,
			target:     "/v1beta/models/gemini-2.5-flash:streamGenerateContent?key=sk-" + rawKey + "&alt=sse",
			wantStatus: http.StatusOK,
			wantQuery:  "alt=sse",
			wantReqURI: "/v1beta/models/gemini-2.5-flash:streamGenerateContent?alt=sse",
			wantFlag:   true,
		},
		{
			name:       "strips sole key on v1 models list and marks Gemini query flag",
			method:     http.MethodGet,
			target:     "/v1/models?key=sk-" + rawKey,
			wantStatus: http.StatusOK,
			wantQuery:  "",
			wantReqURI: "/v1/models",
			wantFlag:   true,
		},
		{
			name:       "strips percent-encoded key parameter name",
			method:     http.MethodPost,
			target:     "/v1beta/models/gemini-2.5-flash:generateContent?%6bey=sk-" + rawKey + "&alt=sse",
			wantStatus: http.StatusOK,
			wantQuery:  "alt=sse",
			wantReqURI: "/v1beta/models/gemini-2.5-flash:generateContent?alt=sse",
			wantFlag:   true,
		},
		{
			name:       "strips empty key without marking Gemini query flag",
			method:     http.MethodPost,
			target:     "/v1beta/models/gemini-2.5-flash:generateContent?key=&alt=sse",
			authHeader: "Bearer sk-" + rawKey,
			wantStatus: http.StatusOK,
			wantQuery:  "alt=sse",
			wantReqURI: "/v1beta/models/gemini-2.5-flash:generateContent?alt=sse",
			wantFlag:   false,
		},
		{
			name:       "strips invalid key even when authentication fails",
			method:     http.MethodPost,
			target:     "/v1beta/models/gemini-2.5-flash:generateContent?key=sk-invalid-secret&alt=sse",
			wantStatus: http.StatusUnauthorized,
			wantQuery:  "alt=sse",
			wantReqURI: "/v1beta/models/gemini-2.5-flash:generateContent?alt=sse",
			wantFlag:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			seenQuery, seenRequestURI, seenFlag = "", "", false
			req := httptest.NewRequest(tt.method, tt.target, nil)
			if tt.authHeader != "" {
				req.Header.Set("Authorization", tt.authHeader)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Equal(t, tt.wantQuery, req.URL.RawQuery)
			assert.Equal(t, tt.wantReqURI, req.RequestURI)
			if tt.wantStatus == http.StatusOK {
				assert.Equal(t, tt.wantQuery, seenQuery)
				assert.Equal(t, tt.wantReqURI, seenRequestURI)
				assert.Equal(t, tt.wantFlag, seenFlag)
			}
		})
	}
}
