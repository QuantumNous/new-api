package jsplugin

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay/channel"
	vertexcore "github.com/QuantumNous/new-api/relay/channel/vertex"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOAuth2JWTAuthCachesAndRefreshes(t *testing.T) {
	pluginAuthCache = sync.Map{}
	original := acquireAccessToken
	t.Cleanup(func() { acquireAccessToken = original; pluginAuthCache = sync.Map{} })
	calls := 0
	acquireAccessToken = func(_ vertexcore.Credentials, _ string) (string, error) {
		calls++
		return fmt.Sprintf("token-%d", calls), nil
	}
	credentials, err := common.Marshal(vertexcore.Credentials{ProjectID: "project", ClientEmail: "a@example.com", PrivateKey: "secret"})
	require.NoError(t, err)
	meta := pluginruntime.AuthMeta{Type: "oauth2_jwt"}
	first, err := resolveAuth(meta, string(credentials), "")
	require.NoError(t, err)
	second, err := resolveAuth(meta, string(credentials), "")
	require.NoError(t, err)
	assert.Equal(t, "Bearer token-1", first["authHeader"])
	assert.Equal(t, first, second)
	assert.Equal(t, 1, calls)
	pluginAuthCache.Store(string(credentials)+"\x00", cachedAuth{expiresAt: time.Now().Add(-time.Second)})
	refreshed, err := resolveAuth(meta, string(credentials), "")
	require.NoError(t, err)
	assert.Equal(t, "Bearer token-2", refreshed["authHeader"])
	assert.Equal(t, 2, calls)
}

func TestOAuth2JWTContextDoesNotExposeServiceAccountKey(t *testing.T) {
	pluginAuthCache = sync.Map{}
	original := acquireAccessToken
	t.Cleanup(func() { acquireAccessToken = original; pluginAuthCache = sync.Map{} })
	exchanges := 0
	acquireAccessToken = func(_ vertexcore.Credentials, _ string) (string, error) {
		exchanges++
		return "access-token", nil
	}
	credentials, err := common.Marshal(vertexcore.Credentials{ProjectID: "project", ClientEmail: "a@example.com", PrivateKey: "secret"})
	require.NoError(t, err)
	source := `
export const meta = {apiVersion:1,key:"oauth-probe",name:"OAuth",version:"1.0.0",author:{name:"Test"},models:["m"],fetchMode:"per_task",auth:{type:"oauth2_jwt"}};
export function buildSubmitRequest(ctx) {
  if (ctx.apiKey !== undefined) throw new Error("raw key exposed");
  if (ctx.auth.projectId !== "project") throw new Error("wrong project");
  return {url:ctx.baseUrl+"/submit",headers:{Authorization:ctx.authHeader}};
}
export function extractUsage(ctx) {
  if (ctx.apiKey !== undefined || ctx.authHeader !== "Bearer access-token" || ctx.auth.projectId !== "project") throw new Error("wrong credentials");
  return {units: 3};
}
export function parseSubmitResponse(){return {taskId:"1"}}
export function buildQueryRequest(){return {url:"https://example.com"}}
export function parseTaskResult(){return {status:"SUCCESS"}}
`
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example", ApiKey: string(credentials)}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
	adaptor.Init(info)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
	c.Set("task_request", relaycommon.TaskSubmitReq{Prompt: "p"})
	common.SetContextKey(c, constant.ContextKeyRequestEstimate, true)
	require.NotNil(t, adaptor.ValidateRequestAndSetAction(c, info))
	assert.Zero(t, exchanges)
	common.SetContextKey(c, constant.ContextKeyRequestEstimate, false)
	require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
	req := httptest.NewRequest(http.MethodPost, "https://provider.example/submit", nil)
	require.NoError(t, adaptor.BuildRequestHeader(c, req, info))
	assert.Equal(t, "Bearer access-token", req.Header.Get("Authorization"))
	require.Equal(t, 1, exchanges)

	common.SetContextKey(c, constant.ContextKeyRequestEstimate, true)
	quote := New(plugin)
	quote.Init(info)
	require.Nil(t, quote.ValidateRequestAndSetAction(c, info))
	// Expiry or replacement in the shared cache between the build and usage
	// hooks must not cause an exchange or change an in-flight quote.
	cacheKey := string(credentials) + "\x00"
	expired := cachedAuth{header: "Bearer expired", projectID: "old", expiresAt: time.Now().Add(-time.Second)}
	pluginAuthCache.Store(cacheKey, expired)
	ratios, err := quote.EstimateBillingValidated(c, info)
	require.NoError(t, err)
	assert.Equal(t, 3.0, ratios["units"])
	assert.Equal(t, 1, exchanges)

	cold := New(plugin)
	cold.Init(info)
	taskErr := cold.ValidateRequestAndSetAction(c, info)
	require.NotNil(t, taskErr)
	assert.Equal(t, "task request cannot be estimated", taskErr.Message)
	stored, _ := pluginAuthCache.Load(cacheKey)
	assert.Equal(t, expired, stored)

	// A quote cannot borrow another proxy's token or another service account's.
	pluginAuthCache.Store(cacheKey, cachedAuth{header: "Bearer access-token", projectID: "project", expiresAt: time.Now().Add(time.Minute)})
	info.ChannelSetting.Proxy = "https://proxy.example"
	other := New(plugin)
	other.Init(info)
	require.NotNil(t, other.ValidateRequestAndSetAction(c, info))
	info.ChannelSetting.Proxy = ""
	info.ApiKey = strings.Replace(info.ApiKey, "a@example.com", "b@example.com", 1)
	require.NotNil(t, other.ValidateRequestAndSetAction(c, info))
	assert.Equal(t, 1, exchanges)
}

func TestTaskEstimateKeepsCredentialsAndBlocksDriverFetch(t *testing.T) {
	useCredentialTestDB(t, &model.Channel{})
	upstream := newTaskUpstream(t)
	const key = "estimate-credential"
	source := strings.ReplaceAll(credentialTaskPlugin, "%KEY%", key)
	source = strings.Replace(source, "export const meta = {", `export const meta = {
  channelConfig: {type:"object",properties:{project:{type:"string",title:"Project"}}},`, 1)
	source = strings.Replace(source, "export function buildSubmitRequest(ctx) {", `export function buildSubmitRequest(ctx) {
  if (ctx.requestBody.requiresProject && ctx.config.project !== "test") throw new Error("missing project");
  if (ctx.requestBody.lookup) {
    try { utils.fetch({url:ctx.baseUrl + "/lookup"}); } catch (e) {}
  }`, 1)
	plugin, err := pluginruntime.DefaultRegistry.Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = pluginruntime.DefaultRegistry.Unregister(key) })
	login, err := pluginruntime.Credential{Plugin: key, NeedsLogin: true}.Line()
	require.NoError(t, err)
	fresh := taskCredentialLine(t, key, "access", "account", 0)
	expiring := taskCredentialLine(t, key, "access", "account", time.Now().Add(time.Second).Unix())
	for _, tc := range []struct {
		name, line, settings string
		lookup, ok           bool
	}{
		{"usable", fresh, "", false, true},
		{"refresh required", expiring, "", false, false},
		{"login required", login, "", false, false},
		{"caught fetch error", fresh, "", true, false},
		{"valid project", fresh, `{"plugin_config":{"project":"test"}}`, false, true},
		{"cleared partial project", fresh, `{"plugin_config":{"project":"test"},"allow_speed":2}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stored := insertCredentialChannel(t, key, upstream.URL, tc.line, false)
			info := credentialTaskInfo(upstream.URL, tc.line, constant.ChannelTypeTaskPlugin)
			info.ChannelId = stored.Id
			adaptor := New(plugin)
			adaptor.Init(info)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
			c.Set("task_request", map[string]any{"prompt": "test", "lookup": tc.lookup, "requiresProject": tc.settings != ""})
			common.SetContextKey(c, constant.ContextKeyRequestEstimate, true)
			if tc.settings != "" {
				require.NoError(t, model.DB.Model(stored).Update("settings", tc.settings).Error)
				stored.OtherSettings = tc.settings
				info.ChannelOtherSettings = stored.RoutingOtherSettings(service.ChannelSettingsPreview(c))
			}
			taskErr := adaptor.ValidateRequestAndSetAction(c, info)
			if tc.ok {
				require.Nil(t, taskErr)
			} else {
				require.NotNil(t, taskErr)
				assert.Equal(t, "plugin_request_invalid", taskErr.Code)
			}
			got, err := model.GetChannelById(stored.Id, true)
			require.NoError(t, err)
			assert.Equal(t, tc.line, got.Key)
			assert.Equal(t, stored.OtherSettings, got.OtherSettings)
			assert.Equal(t, common.ChannelStatusEnabled, got.Status)
		})
	}
	upstream.mu.Lock()
	defer upstream.mu.Unlock()
	assert.Empty(t, upstream.requests)
}

func TestUpstreamContextsUseGatewayBearerOnNewAPIChannels(t *testing.T) {
	pluginAuthCache = sync.Map{}
	original := acquireAccessToken
	exchanges := 0
	acquireAccessToken = func(_ vertexcore.Credentials, _ string) (string, error) {
		exchanges++
		return "access-token", nil
	}
	t.Cleanup(func() { acquireAccessToken = original; pluginAuthCache = sync.Map{} })
	credentials, err := common.Marshal(vertexcore.Credentials{ProjectID: "project", ClientEmail: "a@example.com", PrivateKey: "secret"})
	require.NoError(t, err)
	const base = "https://upstream.example"

	testCases := []struct {
		name           string
		auth           string
		channelType    int
		key            string
		wantKind       string
		wantAuthHeader string
		wantAPIKey     any // nil when the raw key must stay hidden from the plugin
	}{
		{"api key plugin on a New API channel", "", constant.ChannelTypeNewAPI, "sk-gateway", pluginruntime.UpstreamKindNewAPI, "Bearer sk-gateway", "sk-gateway"},
		{"api key plugin on a Task Plugin channel", "", constant.ChannelTypeTaskPlugin, "vendor-key", pluginruntime.UpstreamKindVendor, "vendor-key", "vendor-key"},
		{"api key plugin on a legacy channel", "", 1002, "vendor-key", pluginruntime.UpstreamKindVendor, "vendor-key", "vendor-key"},
		{"oauth2_jwt plugin on a New API channel", `,auth:{type:"oauth2_jwt"}`, constant.ChannelTypeNewAPI, "sk-gateway", pluginruntime.UpstreamKindNewAPI, "Bearer sk-gateway", "sk-gateway"},
		{"oauth2_jwt plugin on a Task Plugin channel", `,auth:{type:"oauth2_jwt"}`, constant.ChannelTypeTaskPlugin, string(credentials), pluginruntime.UpstreamKindVendor, "Bearer access-token", nil},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			source := `
export const meta = {apiVersion:1,key:"upstream-probe",name:"Upstream Probe",version:"1.0.0",author:{name:"Test"},channelTypes:[1002],models:["probe"],fetchMode:"per_task",upstreams:["vendor","new_api"]` + tc.auth + `};
export function buildSubmitRequest(ctx){return {url:ctx.baseUrl+"/submit"}}
export function parseSubmitResponse(){return {taskId:"1"}}
export function buildQueryRequest(ctx){return {url:ctx.baseUrl+"/tasks/"+ctx.taskId}}
export function parseTaskResult(){return {status:"SUCCESS"}}
export function listArtifacts(){return [{key:"video",type:"video"}]}
export function buildContentRequest(ctx){return {url:ctx.baseUrl+"/content/"+ctx.upstream.kind,headers:{Authorization:ctx.authHeader,"X-Api-Key":String(ctx.apiKey)}}}
`
			plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
			require.NoError(t, err)
			adaptor := New(plugin)
			info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: tc.channelType, ChannelBaseUrl: base, ApiKey: tc.key}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
			adaptor.Init(info)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
			task := &model.Task{PrivateData: model.TaskPrivateData{UpstreamTaskID: "t1"}}

			submit := adaptor.submitContext(c, info)
			query, err := adaptor.queryContext(task, tc.key, base, "")
			require.NoError(t, err)
			batch, err := adaptor.batchQueryContext(tc.key, base, "", nil)
			require.NoError(t, err)
			assert.NotContains(t, submit, "authError")
			for name, ctx := range map[string]map[string]any{"submit": submit, "query": query, "batch": batch} {
				assert.Equal(t, map[string]any{"kind": tc.wantKind}, ctx["upstream"], name)
				assert.Equal(t, tc.wantAuthHeader, ctx["authHeader"], name)
				assert.Equal(t, tc.wantAPIKey, ctx["apiKey"], name)
				assert.Equal(t, tc.wantAuthHeader, ctx["auth"].(map[string]any)["authHeader"], name)
			}

			if tc.channelType == constant.ChannelTypeNewAPI {
				quote := New(plugin)
				quote.Init(info)
				common.SetContextKey(c, constant.ContextKeyRequestEstimate, true)
				c.Set("task_request", relaycommon.TaskSubmitReq{Prompt: "p"})
				require.Nil(t, quote.ValidateRequestAndSetAction(c, info))
				assert.Equal(t, tc.wantAuthHeader, quote.submitContext(c, info)["authHeader"])
			}

			content, err := adaptor.BuildContentRequest(t.Context(), task, "video", channel.TaskArtifactClientRequest{Method: http.MethodGet})
			require.NoError(t, err)
			assert.Equal(t, base+"/content/"+tc.wantKind, content.URL)
			assert.Equal(t, tc.wantAuthHeader, content.Headers["Authorization"])
			if tc.wantAPIKey == nil {
				assert.Equal(t, "undefined", content.Headers["X-Api-Key"])
			} else {
				assert.Equal(t, tc.wantAPIKey, content.Headers["X-Api-Key"])
			}
		})
	}
	assert.Equal(t, 1, exchanges, "the vendor token exchange runs only for the oauth2_jwt vendor channel, never for a New API channel")
}
