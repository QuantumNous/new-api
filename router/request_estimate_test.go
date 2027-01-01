package router

import (
	"bytes"
	"encoding/base64"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/plugins"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Adapted from Yasin-cxh's #8209 acceptance tests. Check the public route
// against the same tables and fake upstream as a live relay request.
func estimateState(t *testing.T) map[string]string {
	t.Helper()
	state := map[string]string{}
	for _, table := range []string{"users", "tokens", "channels", "abilities", "logs", "tasks", "user_subscriptions", "subscription_pre_consume_records"} {
		var rows []map[string]any
		order := "id"
		if table == "abilities" {
			order = "channel_id, model"
		}
		require.NoError(t, model.DB.Table(table).Order(order).Find(&rows).Error)
		data, err := common.Marshal(rows)
		require.NoError(t, err)
		state[table] = string(data)
	}
	return state
}

func newEstimateHarness(t *testing.T) *relayHarness {
	t.Helper()
	t.Setenv("REQUEST_ESTIMATE_RATE_LIMIT", "1000")
	h := newRelayHarness(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SystemTask{}))
	savedRegistry, savedDispatch := jsplugin.DefaultRegistry, defaultPluginDispatcher.registry
	unit, group, prices := common.QuotaPerUnit, ratio_setting.GroupRatio2JSONString(), ratio_setting.ModelPrice2JSONString()
	savedConfig := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(k, v string) error { savedConfig[k] = v; return nil }))
	t.Cleanup(func() {
		jsplugin.DefaultRegistry, defaultPluginDispatcher.registry = savedRegistry, savedDispatch
		common.QuotaPerUnit = unit
		require.NoError(t, config.GlobalConfig.LoadFromDB(savedConfig))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(group))
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(prices))
	})
	common.QuotaPerUnit = 500000
	return h
}

func TestRequestEstimateNativeJSON(t *testing.T) {
	h := newEstimateHarness(t)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"probe-model":0.02}`))
	registry := jsplugin.NewRegistry()
	jsplugin.DefaultRegistry, defaultPluginDispatcher.registry = registry, registry
	engine := gin.New()
	SetRelayRouter(engine)
	engine.NoRoute(SetPluginRouter(engine))
	const src = `
export const meta = {apiVersion:1,key:"quote-json",name:"Test",version:"1.0.0",author:{name:"Test"},models:["probe-model"],fetchMode:"per_task",routes:[{path:"/json/jobs",method:"POST",type:"submit",decode:"job",render:"show"}]};
export const native={job(ctx){if(!ctx.requestHeaders["Content-Length"]) throw Error("expected length");return {kind:"submit",model:"probe-model",requestBody:{items:ctx.body.value}};},show(){return {ok:true};}};
export function buildSubmitRequest(ctx){return {method:"POST",url:ctx.baseUrl+"/submit",body:ctx.requestBody};}
export function parseSubmitResponse(){return {taskId:"mock-job"};}
export function buildQueryRequest(ctx){return {url:ctx.baseUrl+"/query"};}
export function parseTaskResult(){return {status:"SUCCESS"};}`
	_, err := registry.Register(src, jsplugin.Options{})
	require.NoError(t, err)
	ch := h.pluginChannel("quote-json", "secret")
	ch.Models = "probe-model"
	h.install(t, ch)
	send := func(path, media string, data []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(data))
		req.Header.Set("Content-Type", media)
		req.Header.Set("Content-Length", strconv.Itoa(len(data)))
		req.Header.Set("Authorization", "Bearer "+relayTestToken)
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		return w
	}
	for _, tc := range []struct {
		media, body string
		encoded     bool
	}{
		{"application/vnd.vendor+json; charset=utf-8", `{"prompt":"kite"}`, true},
		{"application/json", `[{"prompt":"kite"}]`, true},
		{"application/json", `[{"prompt":"kite"}]`, false},
	} {
		t.Run(tc.media, func(t *testing.T) {
			const path = "/json/jobs"
			input := gin.H{"method": "POST", "path": path, "headers": http.Header{"Content-Type": {tc.media}}}
			if tc.encoded {
				input["body_base64"] = base64.StdEncoding.EncodeToString([]byte(tc.body))
			} else {
				input["body"] = common.RawMessage(tc.body)
			}
			data, err := common.Marshal(input)
			require.NoError(t, err)
			hits := len(h.upstream.captured())
			before := estimateState(t)
			q := send(requestEstimatePath, "application/json", data)
			require.Equal(t, http.StatusOK, q.Code, q.Body.String())
			assert.Equal(t, before, estimateState(t))
			require.Len(t, h.upstream.captured(), hits)
			assert.Contains(t, q.Body.String(), `"quota":10000`)
			start, err := model.GetTokenById(h.tokenID)
			require.NoError(t, err)
			r := send(path, tc.media, []byte(tc.body))
			h.waitIdle(t)
			require.Equal(t, http.StatusOK, r.Code, r.Body.String())
			end, err := model.GetTokenById(h.tokenID)
			require.NoError(t, err)
			assert.Equal(t, 10000, start.RemainQuota-end.RemainQuota)
		})
	}
	for _, tc := range []struct {
		name    string
		headers http.Header
	}{
		{"gzip", http.Header{"Content-Encoding": {"gzip"}, "Content-Length": {"67"}}},
		{"chunked", http.Header{"Transfer-Encoding": {"chunked"}}},
		{"forwarded", http.Header{"X-Forwarded-For": {"192.0.2.1"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, hits := estimateState(t), len(h.upstream.captured())
			data, err := common.Marshal(gin.H{"method": "POST", "path": "/json/jobs", "body": gin.H{"prompt": "kite"}, "headers": tc.headers})
			require.NoError(t, err)
			q := send(requestEstimatePath, "application/json", data)
			require.Equal(t, http.StatusUnprocessableEntity, q.Code, q.Body.String())
			assert.Contains(t, q.Body.String(), "estimate_unsupported")
			assert.NotContains(t, q.Body.String(), `"quota"`)
			assert.Equal(t, before, estimateState(t))
			assert.Len(t, h.upstream.captured(), hits)
		})
	}
	t.Run("task egress checks run after reservation", func(t *testing.T) {
		start, err := model.GetTokenById(h.tokenID)
		require.NoError(t, err)
		check := newFakeUpstream(t)
		check.respond = func(w http.ResponseWriter, _ int, _ capturedRequest) {
			current, err := model.GetTokenById(h.tokenID)
			if assert.NoError(t, err) {
				assert.Equal(t, 10000, start.RemainQuota-current.RemainQuota)
			}
			w.WriteHeader(http.StatusOK)
		}
		registerRelayPlugin(t, `export const meta = {apiVersion:1, key:"rp-check", name:"Check", version:"1.0.0", author:{name:"Test"},
  configSchema:{type:"object", properties:{url:{type:"string", title:"URL", format:"url"}}}};
export function egress(ctx, req) {
  utils.fetch({url:ctx.config.url, method:"POST", body:JSON.stringify(req.body)});
  return {action:"reject", code:"check.denied", message:"Rejected"};
}`)
		instances := `[{"id":"check","name":"Check","plugin":"rp-check","enabled":true,"global":true,"config":{"url":"` + check.URL + `"}}]`
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: instances}))

		const body = `{"value":"kite"}`
		before, hits := estimateState(t), len(h.upstream.captured())
		q := send(requestEstimatePath, "application/json", []byte(`{"method":"POST","path":"/json/jobs","body":`+body+`}`))
		require.Equal(t, http.StatusOK, q.Code, q.Body.String())
		assert.JSONEq(t, `{"quota":10000,"amount":"0.02","currency":"USD","model":"probe-model","group":"default"}`, q.Body.String())
		require.Empty(t, check.captured())
		require.Len(t, h.upstream.captured(), hits)
		require.Equal(t, before, estimateState(t))

		live := send("/json/jobs", "application/json", []byte(body))
		h.waitIdle(t)
		require.Equal(t, http.StatusBadRequest, live.Code, live.Body.String())
		assert.Contains(t, live.Body.String(), "check.denied")
		assert.Len(t, check.captured(), 1)
		assert.Len(t, h.upstream.captured(), hits)
		end, err := model.GetTokenById(h.tokenID)
		require.NoError(t, err)
		assert.Equal(t, start.RemainQuota, end.RemainQuota)
	})
}

func TestRequestEstimateTargetHeaders(t *testing.T) {
	outer := httptest.NewRequest(http.MethodPost, requestEstimatePath, nil)
	outer.Header = http.Header{"User-Agent": {"client/1"}, "Accept-Encoding": {"gzip"}, "Authorization": {"Bearer secret"}, "X-Forwarded-For": {"192.0.2.1"}, "X-Outer": {"private"}}
	for _, tc := range []struct {
		name            string
		headers         http.Header
		agent, encoding string
	}{
		{"client defaults", nil, "client/1", "gzip"},
		{"explicit", http.Header{"user-agent": {"target/2"}, "accept-encoding": {"br"}}, "target/2", "br"},
		{"explicit empty", http.Header{"User-Agent": {""}, "Accept-Encoding": {""}}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := estimateEnvelope{Method: "POST", Path: "/json/jobs", Body: common.RawMessage(`{}`), Headers: tc.headers}
			r, status := e.request(outer)
			require.Zero(t, status)
			assert.Equal(t, tc.agent, r.UserAgent())
			assert.Equal(t, tc.encoding, r.Header.Get("Accept-Encoding"))
			for _, name := range []string{"Authorization", "X-Forwarded-For", "X-Outer"} {
				assert.Empty(t, r.Header.Get(name))
			}
		})
	}
}

func TestRequestEstimateEnvelopeLimits(t *testing.T) {
	h := newEstimateHarness(t)
	old := constant.MaxRequestBodyMB
	constant.MaxRequestBodyMB = 1
	t.Cleanup(func() { constant.MaxRequestBodyMB = old })
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"quote-image":0.02}`))
	ch := h.newChannel(constant.ChannelTypeOpenAI, "secret")
	ch.Models = "quote-image"
	h.install(t, ch)
	const limit = 1 << 20
	var form bytes.Buffer
	w := multipart.NewWriter(&form)
	require.NoError(t, w.WriteField("model", "quote-image"))
	require.NoError(t, w.WriteField("prompt", "edit"))
	file, err := w.CreateFormFile("image", "test.png")
	require.NoError(t, err)
	_, err = file.Write(bytes.Repeat([]byte("b"), 850<<10))
	require.NoError(t, err)
	require.NoError(t, w.Close())
	// Pad the multipart epilogue up to the normal upload limit.
	form.Write(bytes.Repeat([]byte(" "), limit-form.Len()))
	const path = "/v1/images/edits"
	before := estimateState(t)
	for _, size := range []int{limit, limit + 1, 2 * limit} {
		body := form.Bytes()
		if size > len(body) {
			body = append(body, bytes.Repeat([]byte(" "), size-len(body))...)
		}
		data, err := common.Marshal(gin.H{"method": "POST", "path": path, "headers": http.Header{"Content-Type": {w.FormDataContentType()}}, "body_base64": base64.StdEncoding.EncodeToString(body)})
		require.NoError(t, err)
		require.Greater(t, len(data), limit)
		quoted := h.post(t, requestEstimatePath, string(data))
		if size == limit {
			assert.Equal(t, http.StatusOK, quoted.status, quoted.body)
		} else {
			assert.Equal(t, http.StatusRequestEntityTooLarge, quoted.status, quoted.body)
		}
	}
	const target = "/v1/images/generations"
	oversized := `{"model":"quote-image","prompt":"` + strings.Repeat("a", limit) + `"}`
	assert.Equal(t, http.StatusRequestEntityTooLarge, h.post(t, requestEstimatePath, `{"method":"POST","path":"`+target+`","body":`+oversized+`}`).status)
	assert.Equal(t, http.StatusRequestEntityTooLarge, h.post(t, target, oversized).status)
	assert.Empty(t, h.upstream.captured())
	assert.Equal(t, before, estimateState(t))
}

func TestRequestEstimate(t *testing.T) {
	h := newEstimateHarness(t)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1.5}`))
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"quote-image":0.02}`))
	registry := jsplugin.NewRegistry()
	jsplugin.DefaultRegistry, defaultPluginDispatcher.registry = registry, registry
	engine := gin.New()
	require.NoError(t, engine.SetTrustedProxies(nil))
	SetRelayRouter(engine)
	SetTaskRouter(engine)
	SetTaskPluginProtocolRouter(engine)
	SetVideoRouter(engine)
	engine.NoRoute(SetPluginRouter(engine))
	for _, key := range []string{"alibaba", "doubao"} {
		src, err := plugins.Source(key)
		require.NoError(t, err)
		_, err = registry.RegisterFactory(src, jsplugin.Options{Key: key})
		require.NoError(t, err)
	}
	exprs, err := common.Marshal(map[string]string{
		billing_setting.PluginBillingExprKey("alibaba", "happywan"):                      `tier("base", u("seconds") * 0.001)`,
		billing_setting.PluginBillingExprKey("alibaba", "wan2.7-image"):                  `tier("base", u("image_count") * 0.001)`,
		billing_setting.PluginBillingExprKey("doubao", "doubao-seedance-1-0-pro-250528"): `tier("base", u("tokens") * 1 / 1000000)`,
	})
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{billing_setting.PluginBillingExprOption: string(exprs)}))

	send := func(key string, body any) *httptest.ResponseRecorder {
		t.Helper()
		data, err := common.Marshal(body)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/v1/requests/estimate", bytes.NewReader(data))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		assert.NotContains(t, w.Body.String(), "channel-secret")
		assert.NotContains(t, w.Body.String(), h.upstream.URL)
		assert.NotContains(t, w.Body.String(), "billing_expr")
		return w
	}
	quote := func(path, body string) *httptest.ResponseRecorder {
		t.Helper()
		return send(relayTestToken, gin.H{"method": "POST", "path": path, "body": common.RawMessage(body)})
	}
	channel := h.newChannel(constant.ChannelTypeOpenAI, "channel-secret-a\nchannel-secret-b")
	channel.ChannelInfo = model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2, MultiKeyMode: constant.MultiKeyModePolling, MultiKeyPollingIndex: 1}
	channel.Models = "quote-image"
	h.install(t, channel)
	const target = "/v1/images/generations"
	const image = `{"model":"quote-image","prompt":"a red kite","n":2}`
	before := estimateState(t)
	w := quote(target, image)
	require.Equal(t, 200, w.Code, w.Body.String())
	assert.JSONEq(t, `{"model":"quote-image","group":"default","quota":30000,"amount":"0.06","currency":"USD"}`, w.Body.String())
	assert.Contains(t, w.Header().Get("Cache-Control"), "no-store")
	assert.Equal(t, 400, quote(target, `{"model":"quote-image","prompt":"kite","n":129}`).Code)
	assert.Equal(t, 422, quote("/v1/chat/completions", image).Code)
	assert.Equal(t, 422, quote("/v1/requests/estimate", image).Code)
	assert.Equal(t, 422, quote("/v1/requests/estimate/", image).Code)
	assert.Equal(t, 400, quote("https://example.invalid/v1/videos", image).Code)
	assert.Equal(t, 400, quote("/v1/../api/users", image).Code)
	assert.Equal(t, 400, send(relayTestToken, gin.H{"method": "POST", "path": target, "body": common.RawMessage(image), "headers": http.Header{"X-Rate": {"a"}, "x-rate": {"b"}}}).Code)
	for _, headers := range []http.Header{
		{"Content-Length": {"123"}, "content-length": {}},
		{"Content-Length": {"42", "43"}},
		{"X-Rate": {}, "x-rate": {}},
	} {
		assert.Equal(t, 400, send(relayTestToken, gin.H{"method": "POST", "path": target, "body": common.RawMessage(image), "headers": headers}).Code)
	}
	assert.Equal(t, 400, send(relayTestToken, gin.H{"method": "POST", "path": target, "body": gin.H{}, "body_base64": "e30="}).Code)
	assert.Equal(t, before, estimateState(t))
	cached, err := model.CacheGetChannel(channel.Id)
	require.NoError(t, err)
	assert.Equal(t, 1, cached.ChannelInfo.MultiKeyPollingIndex)

	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	require.NoError(t, writer.WriteField("model", "quote-image"))
	require.NoError(t, writer.WriteField("prompt", "draw a kite"))
	part, err := writer.CreateFormFile("image", "input.png")
	require.NoError(t, err)
	_, err = part.Write([]byte("input"))
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	edit := send(relayTestToken, gin.H{"method": "POST", "path": "/v1/images/edits", "body_base64": base64.StdEncoding.EncodeToString(form.Bytes()), "headers": http.Header{"Content-Type": {writer.FormDataContentType()}}})
	require.Equal(t, 200, edit.Code, edit.Body.String())
	assert.Contains(t, edit.Body.String(), `"quota":15000`)
	assert.Equal(t, before, estimateState(t))

	for _, tc := range []struct {
		token  model.Token
		status int
	}{
		{model.Token{Key: "quoteexpired", ExpiredTime: 1}, 401},
		{model.Token{Key: "quotedisabled", Status: common.TokenStatusDisabled}, 401},
		{model.Token{Key: "quoteforbidden", ModelLimitsEnabled: true, ModelLimits: "unrelated"}, 403},
		{model.Token{Key: "quoteiprestricted", AllowIps: common.GetPointer("127.0.0.1")}, 403},
		{model.Token{Key: "quoteexhausted", Status: common.TokenStatusExhausted}, 200},
	} {
		token := tc.token
		token.UserId = h.userID
		require.NoError(t, model.DB.Create(&token).Error)
		before = estimateState(t)
		w = send(token.Key, gin.H{"method": "POST", "path": target, "body": common.RawMessage(image), "headers": http.Header{"Authorization": {"Bearer " + relayTestToken}, "X-Forwarded-For": {"127.0.0.1"}}})
		assert.Equal(t, tc.status, w.Code, token.Key)
		assert.Equal(t, before, estimateState(t))
	}

	// A higher-priority channel overrides n before the provider would see it.
	priority := h.newChannel(constant.ChannelTypeOpenAI, "channel-secret-priority")
	priority.Priority = common.GetPointer(int64(10))
	priority.Models = channel.Models
	priority.ParamOverride = common.GetPointer(`{"operations":[{"mode":"set","path":"n","value":3}]}`)
	require.NoError(t, priority.Insert())
	model.InitChannelCache()
	before = estimateState(t)
	w = quote(target, image)
	require.Equal(t, 200, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"quota":45000`)
	assert.Equal(t, before, estimateState(t))

	// The billing expression sees the target headers and final image count,
	// including the channel's quantity override, not the envelope's headers.
	imageExpr, err := common.Marshal(map[string]string{
		"quote-image": `tier("image", fixed(0.02)) * image_count * (header("x-quote-tier") == "double" ? 2 : 1)`,
	})
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"quote-image":"tiered_expr"}`,
		"billing_setting.billing_expr": string(imageExpr),
	}))
	w = send(relayTestToken, gin.H{"method": "POST", "path": target, "body": common.RawMessage(image), "headers": http.Header{"X-Quote-Tier": {"double"}}})
	require.Equal(t, 200, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"quota":90000`)
	assert.Contains(t, quote(target, image).Body.String(), `"quota":45000`)
	assert.Equal(t, before, estimateState(t))

	const seedance = "doubao-seedance-1-0-pro-250528"
	for _, tc := range []struct {
		plugin, name, path, body string
		status, quota            int
	}{
		{"alibaba", "happywan", "/v1/videos", `{"model":"happywan","prompt":"kite","seconds":5}`, 200, 3750},
		{"alibaba", "happywan", "/v1/videos", `{"model":"happywan","prompt":"kite","seconds":-1}`, 200, 33750},
		{"alibaba", "happywan", "/v1/videos", `{"model":"happywan","prompt":"kite","seconds":46}`, 400, 0},
		{"alibaba", "wan2.7-image", target, `{"model":"wan2.7-image","prompt":"kite","n":1,"parameters":{"n":3}}`, 200, 2250},
		{"alibaba", "wan2.7-image", target, `{"model":"wan2.7-image","prompt":"kite","parameters":{"n":129}}`, 400, 0},
		{"doubao", seedance, "/v1/videos", `{"model":"doubao-seedance-1-0-pro-250528","prompt":"kite","seconds":5,"size":"720p"}`, 200, 81000},
		{"doubao", seedance, "/v1/tasks/doubao", `{"model":"doubao-seedance-1-0-pro-250528","prompt":"kite","seconds":5,"metadata":{"resolution":"720p"}}`, 200, 81000},
		{"doubao", seedance, "/api/v3/contents/generations/tasks", `{"model":"doubao-seedance-1-0-pro-250528","content":[{"type":"text","text":"kite"}],"duration":5,"resolution":"720p"}`, 200, 81000},
	} {
		t.Run(tc.path[1:]+"/"+tc.name, func(t *testing.T) {
			ch := h.pluginChannel(tc.plugin, "channel-secret")
			ch.Models = tc.name
			h.install(t, ch)
			before := estimateState(t)
			w := quote(tc.path, tc.body)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			if tc.status == 200 {
				var result struct {
					Quota int `json:"quota"`
				}
				require.NoError(t, common.Unmarshal(w.Body.Bytes(), &result))
				assert.Equal(t, tc.quota, result.Quota, w.Body.String())
			} else {
				assert.NotContains(t, w.Body.String(), `"quota"`)
			}
			assert.Equal(t, before, estimateState(t))
		})
	}
	t.Run("image protocol header override", func(t *testing.T) {
		ch := h.pluginChannel("alibaba", "channel-secret")
		ch.Models = "wan2.7-image"
		ch.ParamOverride = common.GetPointer(`{"operations":[{"mode":"set","path":"parameters.n","value":3,"conditions":[{"path":"request_headers.user-agent","mode":"full","value":"quote-client"}]}]}`)
		h.install(t, ch)
		const body = `{"model":"wan2.7-image","prompt":"kite","n":1,"parameters":{"n":1}}`
		before := estimateState(t)
		missing := quote(target, body)
		assert.Equal(t, http.StatusUnprocessableEntity, missing.Code, missing.Body.String())
		assert.NotContains(t, missing.Body.String(), `"quota"`)
		explicit := send(relayTestToken, gin.H{"method": "POST", "path": target, "body": common.RawMessage(body), "headers": http.Header{"User-Agent": {"quote-client"}}})
		require.Equal(t, http.StatusOK, explicit.Code, explicit.Body.String())
		assert.Contains(t, explicit.Body.String(), `"quota":2250`)
		assert.Equal(t, before, estimateState(t))
	})
	t.Run("partially decoded binding does not survive a second read", func(t *testing.T) {
		ch := h.pluginChannel("alibaba", "channel-secret")
		ch.Models = "happywan"
		h.install(t, ch)
		require.NoError(t, model.DB.Model(ch).Update("setting", `{"task_plugin_key":"alibaba","proxy":2}`).Error)
		model.InitChannelCache()
		const body = `{"model":"happywan","prompt":"kite","seconds":5}`
		before := estimateState(t)
		q := quote("/v1/videos", body)
		require.Equal(t, before, estimateState(t))
		real := h.post(t, "/v1/videos", body)
		require.Equal(t, http.StatusServiceUnavailable, real.status)
		assert.Equal(t, real.status, q.Code)
		assert.NotContains(t, q.Body.String(), `"quota"`)
	})
	registry.SetDisabledFactoryKeys([]string{"doubao"})
	require.NoError(t, registry.ReplaceOverrides(nil))
	assert.Equal(t, 422, quote("/api/v3/contents/generations/tasks", image).Code)
	assert.Empty(t, h.upstream.captured())
}

// Observe the token while the upstream is handling the first request. Final
// settlement alone cannot tell whether a temporary reservation was correct.
func TestRequestEstimatePrechargeParity(t *testing.T) {
	h := newEstimateHarness(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionPlan{}))
	operation_setting.GetQuotaSetting().TrustQuotaUSD = 0
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"quote-image":0.02}`))
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"billing_setting.billing_mode": `{}`}))
	const target = "/v1/images/generations"
	const body = `{"model":"quote-image","n":1,"prompt":"kite"}`
	const envelope = `{"method":"POST","path":"/v1/images/generations","headers":{"Content-Length":["999"],"X-Client-Trace":["trace-1"]},"body":` + body + `}`
	var remaining atomic.Int64
	h.upstream.respond = func(w http.ResponseWriter, _ int, req capturedRequest) {
		token, err := model.GetTokenById(h.tokenID)
		if assert.NoError(t, err) {
			remaining.Store(int64(token.RemainQuota))
		}
		w.Header().Set("Content-Type", "application/json")
		var input struct {
			N int `json:"n"`
		}
		if !assert.NoError(t, common.Unmarshal([]byte(req.Body), &input)) {
			return
		}
		data := make([]gin.H, input.N)
		for i := range data {
			data[i] = gin.H{"url": "https://example.invalid/image"}
		}
		response, err := common.Marshal(gin.H{"data": data})
		if assert.NoError(t, err) {
			_, _ = w.Write(response)
		}
	}
	check := func(t *testing.T, wantHold, wantFinal int) {
		t.Helper()
		token, err := model.GetTokenById(h.tokenID)
		require.NoError(t, err)
		hits := len(h.upstream.captured())
		before := estimateState(t)
		q := h.post(t, "/v1/requests/estimate", envelope)
		require.Equal(t, http.StatusOK, q.status, q.body)
		require.Equal(t, before, estimateState(t))
		require.Len(t, h.upstream.captured(), hits)
		var quote struct {
			Quota int `json:"quota"`
		}
		require.NoError(t, common.Unmarshal([]byte(q.body), &quote))
		real := h.post(t, target, body)
		require.Equal(t, http.StatusOK, real.status, real.body)
		require.Len(t, h.upstream.captured(), hits+1)
		held := token.RemainQuota - int(remaining.Load())
		assert.Equal(t, wantHold, held)
		assert.Equal(t, held, quote.Quota, "estimate versus actual reservation")
		assert.Equal(t, wantFinal, real.quota)
	}
	ch := h.newChannel(constant.ChannelTypeOpenAI, "key")
	ch.Models = "quote-image"
	t.Run("damaged settings preserve priority and quantity", func(t *testing.T) {
		h.install(t, ch)
		hi := h.newChannel(constant.ChannelTypeOpenAI, "priority")
		hi.Models = ch.Models
		hi.Priority = common.GetPointer(int64(10))
		hi.ParamOverride = common.GetPointer(`{"operations":[{"mode":"set","path":"n","value":3}]}`)
		require.NoError(t, hi.Insert())
		require.NoError(t, model.DB.Model(hi).Update("setting", `{"proxy":2}`).Error)
		model.InitChannelCache()
		check(t, 30000, 30000)
	})

	h.install(t, ch)
	setPrice := func(t *testing.T, expr string) {
		t.Helper()
		exprs, err := common.Marshal(map[string]string{"quote-image": expr})
		require.NoError(t, err)
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
			"billing_setting.billing_mode": `{"quote-image":"tiered_expr"}`,
			"billing_setting.billing_expr": string(exprs),
		}))
	}
	t.Run("single quota unit with a large conversion factor", func(t *testing.T) {
		unit, prices := common.QuotaPerUnit, ratio_setting.ModelPrice2JSONString()
		t.Cleanup(func() {
			common.QuotaPerUnit = unit
			require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(prices))
		})
		for _, tc := range []struct {
			unit          float64
			price, amount string
		}{
			{1e17, "1e-17", "0.00000000000000001"},
			{8e16, "1.25e-17", "0.0000000000000000125"},
		} {
			common.QuotaPerUnit = tc.unit
			require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"quote-image":`+tc.price+`}`))
			before, hits := estimateState(t), len(h.upstream.captured())
			q := h.post(t, requestEstimatePath, envelope)
			require.Equal(t, http.StatusOK, q.status, q.body)
			assert.JSONEq(t, `{"quota":1,"amount":"`+tc.amount+`","currency":"USD","model":"quote-image","group":"default"}`, q.body)
			assert.Equal(t, before, estimateState(t))
			assert.Len(t, h.upstream.captured(), hits)
		}
	})
	t.Run("affinity rules only use reproducible inputs", func(t *testing.T) {
		settings := operation_setting.GetChannelAffinitySetting()
		saved := *settings
		defer func() { *settings = saved }()
		settings.Enabled = true
		header := func(name string) operation_setting.ChannelAffinityKeySource {
			return operation_setting.ChannelAffinityKeySource{Type: "request_header", Key: name}
		}
		trace := header("X-Client-Trace")
		for _, tc := range []struct {
			name                               string
			sources                            []operation_setting.ChannelAffinityKeySource
			agentFilter, explicit, unsupported bool
		}{
			{"credential", []operation_setting.ChannelAffinityKeySource{header("Authorization")}, false, false, true},
			{"implicit length", []operation_setting.ChannelAffinityKeySource{header("Content-Length")}, false, false, true},
			{"implicit encoding", []operation_setting.ChannelAffinityKeySource{header("accept-encoding")}, false, false, true},
			{"implicit agent", []operation_setting.ChannelAffinityKeySource{header("User-Agent")}, false, false, true},
			{"implicit agent filter", []operation_setting.ChannelAffinityKeySource{trace}, true, false, true},
			{"explicit filter and header", []operation_setting.ChannelAffinityKeySource{header("Accept-Encoding")}, true, true, false},
			{"earlier key wins", []operation_setting.ChannelAffinityKeySource{trace, header("Authorization")}, false, false, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rule := operation_setting.ChannelAffinityRule{Name: t.Name(), ModelRegex: []string{"^quote-image$"}, SessionMode: "off", KeySources: tc.sources,
					ParamOverrideTemplate: map[string]any{"operations": []any{map[string]any{"mode": "set", "path": "n", "value": 3}}}}
				if tc.agentFilter {
					rule.UserAgentInclude = []string{"Go-http"}
				}
				settings.Rules = []operation_setting.ChannelAffinityRule{
					{ModelRegex: rule.ModelRegex, PathRegex: []string{"^/v1/videos$"}, KeySources: []operation_setting.ChannelAffinityKeySource{header("Authorization")}},
					rule,
				}
				headers := http.Header{"X-Client-Trace": {"trace-1"}}
				if tc.explicit {
					headers.Set("User-Agent", "Go-http-client/1.1")
					headers.Set("Accept-Encoding", "gzip")
				}
				data, err := common.Marshal(gin.H{"method": "POST", "path": target, "body": common.RawMessage(body), "headers": headers})
				require.NoError(t, err)
				before, hits := estimateState(t), len(h.upstream.captured())
				q := h.post(t, requestEstimatePath, string(data))
				require.Equal(t, before, estimateState(t))
				require.Len(t, h.upstream.captured(), hits)
				if tc.unsupported {
					require.Equal(t, http.StatusUnprocessableEntity, q.status, q.body)
					assert.NotContains(t, q.body, `"quota"`)
				} else {
					require.Equal(t, http.StatusOK, q.status, q.body)
					assert.Contains(t, q.body, `"quota":30000`)
				}
				start, err := model.GetTokenById(h.tokenID)
				require.NoError(t, err)
				live := h.post(t, target, body)
				require.Equal(t, http.StatusOK, live.status, live.body)
				assert.Equal(t, 30000, start.RemainQuota-int(remaining.Load()))
				assert.Equal(t, 30000, live.quota)
			})
		}
	})
	t.Run("channel overrides cannot infer headers", func(t *testing.T) {
		defer h.install(t, ch)
		setPrice(t, `tier("price",fixed(0.02)) * image_count`)
		const implicit = `{"method":"POST","path":"/v1/images/generations","body":` + body + `}`
		for _, tc := range []struct{ key, value string }{
			{"authorization", "Bearer "},
			{"user-agent", "Go-http"},
			{"accept-encoding", "gzip"},
			{"content-length", strconv.Itoa(len(body))},
		} {
			t.Run(tc.key, func(t *testing.T) {
				channel := h.newChannel(constant.ChannelTypeOpenAI, "override")
				channel.Models = ch.Models
				channel.ParamOverride = common.GetPointer(`{"operations":[{"mode":"set","path":"n","value":3,"conditions":[{"path":"request_headers.` + tc.key + `","mode":"contains","value":"` + tc.value + `"}]}]}`)
				h.install(t, channel)
				before, hits := estimateState(t), len(h.upstream.captured())
				q := h.post(t, requestEstimatePath, implicit)
				assert.Equal(t, http.StatusUnprocessableEntity, q.status, q.body)
				assert.NotContains(t, q.body, `"quota"`)
				assert.Equal(t, before, estimateState(t))
				require.Len(t, h.upstream.captured(), hits)
				if tc.key == "content-length" {
					// A declared fixed length is reconstructed, including for channel conditions.
					check(t, 30000, 30000)
					return
				}
				live := h.post(t, target, body)
				require.Equal(t, http.StatusOK, live.status, live.body)
				assert.Equal(t, 30000, live.quota)
			})
		}
		for _, tc := range []struct {
			name, ops string
			status    int
		}{
			{"pipe", `{"mode":"set","path":"n","value":3,"conditions":[{"path":"request_headers|authorization","mode":"prefix","value":"Bearer"}]}`, 422},
			{"unrelated wildcard", `{"mode":"set","path":"n","value":3,"conditions":[{"path":"extra_*","mode":"full","value":"x"}]}`, 200},
			{"matching wildcard", `{"mode":"set","path":"n","value":3,"conditions":[{"path":"*headers.authorization","mode":"prefix","value":"Bearer"}]}`, 422},
			{"wildcard", `{"mode":"set","path":"n","value":3,"conditions":[{"path":"request_*.authorization","mode":"prefix","value":"Bearer"}]}`, 422},
			{"copy from client", `{"mode":"copy_header","from":"User-Agent","to":"X-Source"},{"mode":"set","path":"n","value":3,"conditions":[{"path":"header_override.x-source","mode":"prefix","value":"Go-http"}]}`, 422},
			{"unmatched operation", `{"mode":"pass_headers","value":["User-Agent"],"conditions":[{"path":"model","mode":"full","value":"other-model"}]}`, 200},
			{"copy from channel", `{"mode":"set_header","path":"User-Agent","value":"fixed"},{"mode":"copy_header","from":"User-Agent","to":"X-Source"}`, 200},
		} {
			t.Run(tc.name, func(t *testing.T) {
				channel := h.newChannel(constant.ChannelTypeOpenAI, "override")
				channel.Models = ch.Models
				channel.ParamOverride = common.GetPointer(`{"operations":[` + tc.ops + `]}`)
				h.install(t, channel)
				if tc.status == 200 {
					check(t, 10000, 10000)
					return
				}
				q := h.post(t, requestEstimatePath, implicit)
				assert.Equal(t, tc.status, q.status, q.body)
				assert.NotContains(t, q.body, `"quota"`)
			})
		}
		channel := h.newChannel(constant.ChannelTypeOpenAI, "override")
		channel.Models = ch.Models
		channel.ParamOverride = common.GetPointer(`{"operations":[{"mode":"set","path":"n","value":3,"conditions":[{"path":"request_headers.content-type","mode":"full","value":"application/json"}]}]}`)
		h.install(t, channel)
		check(t, 30000, 30000)
		channel.ParamOverride = common.GetPointer(`{"operations":[{"mode":"set","path":"n","value":3,"conditions":[{"path":"request_headers.x-client-trace","mode":"full","value":"trace-1"}]}]}`)
		h.install(t, channel)
		check(t, 30000, 30000)
		// The first evaluation short-circuits. Only the final quantity needs the header.
		setPrice(t, `tier("price",fixed(0.02)) * image_count * (image_count > 1 && header("authorization") != "" ? 2 : 1)`)
		q := h.post(t, requestEstimatePath, envelope)
		assert.Equal(t, http.StatusUnprocessableEntity, q.status, q.body)
		assert.NotContains(t, q.body, `"quota"`)
	})
	t.Run("unavailable billing headers", func(t *testing.T) {
		before := estimateState(t)
		hits := len(h.upstream.captured())
		for _, tc := range []struct {
			name, condition string
			headers         http.Header
		}{
			{"credential", `header(" AUTHORIZATION ") != ""`, http.Header{"Authorization": {"Bearer ignored"}}},
			{"proxy", `header("x-forwarded-for") != ""`, nil},
			{"implicit length", `header("content-length") != ""`, nil},
			{"gzip", `header("content-length") != ""`, http.Header{"Content-Encoding": {"gzip"}, "Content-Length": {"47"}}},
			{"chunked", `header("content-length") != ""`, http.Header{"Transfer-Encoding": {"chunked"}, "Content-Length": {"47"}}},
			{"implicit agent", `header("user-agent") != ""`, nil},
			{"implicit encoding", `header("accept-encoding") != ""`, nil},
			{"no agent values", `header("user-agent") != ""`, http.Header{"User-Agent": {}}},
			{"null encoding", `header("accept-encoding") != ""`, http.Header{"Accept-Encoding": nil}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				setPrice(t, `tier("price",fixed(0.02)) * image_count * (`+tc.condition+` ? 3 : 1)`)
				data, err := common.Marshal(gin.H{"method": "POST", "path": target, "headers": tc.headers, "body_base64": base64.StdEncoding.EncodeToString([]byte(body))})
				require.NoError(t, err)
				resp := h.post(t, requestEstimatePath, string(data))
				assert.Equal(t, http.StatusUnprocessableEntity, resp.status, resp.body)
				assert.NotContains(t, resp.body, `"quota"`)
			})
		}
		assert.Equal(t, before, estimateState(t))
		assert.Len(t, h.upstream.captured(), hits)
	})
	t.Run("explicitly empty billing headers", func(t *testing.T) {
		before, hits := estimateState(t), len(h.upstream.captured())
		for _, name := range []string{"User-Agent", "Accept-Encoding"} {
			t.Run(name, func(t *testing.T) {
				setPrice(t, `tier("price",fixed(0.02)) * image_count * (header("`+name+`") == "" ? 3 : 1)`)
				data, err := common.Marshal(gin.H{"method": "POST", "path": target, "headers": http.Header{name: {""}}, "body": common.RawMessage(body)})
				require.NoError(t, err)
				q := h.post(t, requestEstimatePath, string(data))
				require.Equal(t, http.StatusOK, q.status, q.body)
				assert.JSONEq(t, `{"quota":30000,"amount":"0.06","currency":"USD","model":"quote-image","group":"default"}`, q.body)
			})
		}
		assert.Equal(t, before, estimateState(t))
		assert.Len(t, h.upstream.captured(), hits)
	})
	t.Run("content length reflects target bytes", func(t *testing.T) {
		setPrice(t, `tier("image", fixed(0.02)) * image_count * (header("content-length") == "`+strconv.Itoa(len(body))+`" ? 3 : 1)`)
		check(t, 30000, 30000)
	})
	setPrice(t, `tier("image", fixed(0)) * image_count`)
	t.Run("zero price without a subscription", func(t *testing.T) { check(t, 0, 0) })
	plan := &model.SubscriptionPlan{Title: "estimate", TotalAmount: 10000}
	require.NoError(t, model.DB.Create(plan).Error)
	model.InvalidateSubscriptionPlanCache(plan.Id)
	t.Cleanup(func() { model.InvalidateSubscriptionPlanCache(plan.Id) })
	now := common.GetTimestamp()
	sub := &model.UserSubscription{
		UserId: h.userID, PlanId: plan.Id, AmountTotal: plan.TotalAmount, Status: "active",
		StartTime: now - 300, EndTime: now + 3600, AllowWalletOverflow: true,
	}
	require.NoError(t, model.DB.Create(sub).Error)
	t.Run("subscription minimum refunded", func(t *testing.T) {
		check(t, 1, 0)
		var record model.SubscriptionPreConsumeRecord
		require.NoError(t, model.DB.Where("user_id = ?", h.userID).First(&record).Error)
		assert.Equal(t, int64(1), record.PreConsumed)
	})
	for _, tc := range []struct {
		name, preference string
		wallet, hold     int
	}{
		{"wallet only", "wallet_only", 100, 0},
		{"subscription only", "subscription_only", 100, 1},
		{"wallet first with balance", "wallet_first", 100, 0},
		{"wallet first without balance", "wallet_first", 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings, err := common.Marshal(gin.H{"billing_preference": tc.preference})
			require.NoError(t, err)
			require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", h.userID).Updates(map[string]any{"setting": string(settings), "quota": tc.wallet}).Error)
			check(t, tc.hold, 0)
		})
	}
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", h.userID).Updates(map[string]any{"setting": "{}", "quota": 100}).Error)
	require.NoError(t, model.DB.Model(sub).Update("amount_used", sub.AmountTotal).Error)
	t.Run("exhausted subscription with wallet fallback", func(t *testing.T) { check(t, 0, 0) })
	t.Run("due reset is projected without writing", func(t *testing.T) {
		require.NoError(t, model.DB.Model(plan).Updates(map[string]any{
			"quota_reset_period": model.SubscriptionResetCustom, "quota_reset_custom_seconds": 120,
		}).Error)
		model.InvalidateSubscriptionPlanCache(plan.Id)
		check(t, 1, 0)
	})
	t.Run("free group skips the entire reservation", func(t *testing.T) {
		operation_setting.GetQuotaSetting().EnableFreeModelPreConsume = false
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":0}`))
		check(t, 0, 0)
	})
}

// The video endpoint can select once with the client's model spelling and
// again with the plugin's canonical model. Both reads must see the same
// binding changes as a real submission without mutating the shared cache.
func TestRequestEstimateStrictAffinity(t *testing.T) {
	h := newEstimateHarness(t)
	usable, auto := setting.UserUsableGroups2JSONString(), setting.AutoGroups2JsonString()
	t.Cleanup(func() {
		assert.NoError(t, setting.UpdateUserUsableGroupsByJSONString(usable))
		assert.NoError(t, setting.UpdateAutoGroupsByJsonString(auto))
	})
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","vip":"VIP","auto":"Auto"}`))
	require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["default","vip"]`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1.5,"vip":0.5}`))
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", h.tokenID).Update("group", "auto").Error)
	registry := jsplugin.NewRegistry()
	jsplugin.DefaultRegistry, defaultPluginDispatcher.registry = registry, registry
	src, err := plugins.Source("alibaba")
	require.NoError(t, err)
	_, err = registry.RegisterFactory(src, jsplugin.Options{Key: "alibaba"})
	require.NoError(t, err)
	exprs, err := common.Marshal(map[string]string{
		billing_setting.PluginBillingExprKey("alibaba", "happywan"): `tier("base", u("seconds") * 0.001)`,
	})
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{billing_setting.PluginBillingExprOption: string(exprs)}))
	base := h.pluginChannel("alibaba", "base")
	base.Models = "happywan"
	h.install(t, base)
	vip := h.pluginChannel("alibaba", "vip")
	vip.Group, vip.Models = "vip", base.Models
	require.NoError(t, vip.Insert())
	model.InitChannelCache()
	h.upstream.respond = func(w http.ResponseWriter, attempt int, _ capturedRequest) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"output":{"task_id":"job-` + strconv.Itoa(attempt) + `","task_status":"PENDING"}}`))
	}

	affinity := operation_setting.GetChannelAffinitySetting()
	affinity.Enabled = true
	missing := vip.Id + 1
	for _, tc := range []struct {
		name, model string
		binding     int
		keep        bool
		group       string
		quota       int
	}{
		{"canonical model clears stale match", "HappyWan", vip.Id, false, "default", 3750},
		{"removed channel", "happywan", missing, false, "default", 3750},
		{"keep unavailable binding", "happywan", missing, true, "", 0},
		{"active binding", "happywan", vip.Id, false, "vip", 1250},
	} {
		t.Run(tc.name, func(t *testing.T) {
			affinity.KeepOnChannelDisabled = tc.keep
			affinity.Rules = []operation_setting.ChannelAffinityRule{{
				Name: t.Name(), ModelRegex: []string{"(?i)^happywan$"}, SessionMode: "strict", IncludeRuleName: true,
				KeySources: []operation_setting.ChannelAffinityKeySource{{Type: "context_int", Key: "id"}},
			}}
			seed, _ := gin.CreateTestContext(httptest.NewRecorder())
			seed.Set("id", h.userID)
			_, found := service.GetPreferredChannelByAffinity(seed, "happywan", "auto")
			require.False(t, found)
			service.RecordChannelAffinity(seed, tc.binding)
			t.Cleanup(func() { service.ClearCurrentChannelAffinityCache(seed) })

			body := `{"model":"` + tc.model + `","prompt":"kite","seconds":5}`
			before, hits := estimateState(t), len(h.upstream.captured())
			q := h.post(t, "/v1/requests/estimate", `{"method":"POST","path":"/v1/videos","body":`+body+`}`)
			require.Equal(t, before, estimateState(t))
			require.Len(t, h.upstream.captured(), hits)
			id, found := service.GetPreferredChannelByAffinity(seed, "happywan", "auto")
			require.True(t, found)
			require.Equal(t, tc.binding, id)

			real := h.post(t, "/v1/videos", body)
			require.Equal(t, tc.quota, real.quota)
			require.Equal(t, real.status, q.status, q.body)
			if tc.keep {
				require.Equal(t, http.StatusServiceUnavailable, real.status)
				require.Len(t, h.upstream.captured(), hits)
				return
			}
			require.Equal(t, http.StatusOK, real.status, real.body)
			require.Len(t, h.upstream.captured(), hits+1)
			var quote struct {
				Group string `json:"group"`
				Quota int    `json:"quota"`
			}
			require.NoError(t, common.Unmarshal([]byte(q.body), &quote))
			assert.Equal(t, tc.group, quote.Group)
			assert.Equal(t, real.quota, quote.Quota)
		})
	}
}
