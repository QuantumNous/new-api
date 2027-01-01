package controller

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func studioTestPrices(t *testing.T) {
	t.Helper()
	previous := config.GlobalConfig.ExportAllConfigs()
	t.Cleanup(func() { require.NoError(t, config.GlobalConfig.LoadFromDB(previous)) })
	price, err := common.Marshal(map[string]string{
		studioPlugin + "::studio-video": `u("resolution") == "480p" ? tier("480p", u("seconds") * 0.18) : tier("720p", u("seconds") * 0.28)`,
		studioPlugin + "::studio-fixed": `tier("base", u("requests") * 1.5)`,
	})
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{billing_setting.PluginBillingExprOption: string(price)}))
}

func TestVideoStudioQuotes(t *testing.T) {
	studioTestPrices(t)
	schema := map[string]jsplugin.UsageFieldSchema{"seconds": {Type: "number"}, "resolution": {Enum: []string{"480p", "720p"}}, "requests": {Type: "number"}}
	cap := studioCapability{Resolutions: []string{"480p", "720p"}, Durations: []int{5, 10}}
	q := studioQuotes("studio-video", "studio-video", cap, 0.5, schema)
	assert.Equal(t, int(0.45*common.QuotaPerUnit), q["480p"][5])
	assert.Equal(t, int(1.4*common.QuotaPerUnit), q["720p"][10])
	q = studioQuotes("studio-fixed", "studio-fixed", cap, 2, schema)
	assert.Equal(t, int(3*common.QuotaPerUnit), q["480p"][5])
	assert.Equal(t, q["480p"][5], q["720p"][10])
	assert.Empty(t, studioQuotes("studio-video", "studio-video", cap, 1, nil))
}

func TestVideoStudioSubmit(t *testing.T) {
	setupTaskPluginBindChannelTest(t)
	studioTestPrices(t)
	service.InitHttpClient()
	require.NoError(t, i18n.Init())
	prevCache, prevBatch := common.MemoryCacheEnabled, common.BatchUpdateEnabled
	common.MemoryCacheEnabled, common.BatchUpdateEnabled = true, false
	t.Cleanup(func() {
		common.MemoryCacheEnabled, common.BatchUpdateEnabled = prevCache, prevBatch
		model.InitChannelCache()
	})
	require.NoError(t, model.DB.AutoMigrate(&model.Task{}, &model.UserSubscription{}))
	require.NoError(t, model.DB.Create(&model.User{Id: 71, Username: "studio", Status: common.UserStatusEnabled, Group: "default", Quota: 5000000}).Error)
	source := `export const meta={apiVersion:1,key:"ctmoai-seedance",name:"Studio test",version:"1.0.0",author:{name:"Test"},models:["studio-video"],fetchMode:"per_task",usageSchema:{seconds:{type:"number",unit:"second"},resolution:{enum:["480p","720p"]}}};
 export function buildSubmitRequest(ctx){return {url:ctx.baseUrl+"/submit",method:"POST",body:ctx.requestBody}}
 export function parseSubmitResponse(){return {taskId:"private-task"}}
 export function buildQueryRequest(ctx){return {url:ctx.baseUrl+"/query"}}
 export function parseTaskResult(){return {status:"SUCCESS"}}
 export function extractUsage(ctx){return {seconds:ctx.requestBody.seconds,resolution:ctx.requestBody.resolution}}`
	_, err := jsplugin.DefaultRegistry.Register(source, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { jsplugin.DefaultRegistry.Unregister(studioPlugin) })
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/submit", r.URL.Path)
		body, _ := io.ReadAll(r.Body)
		assert.NotContains(t, string(body), "group")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"private-task"}`)
	}))
	defer upstream.Close()
	channel := model.Channel{Type: constant.ChannelTypeTaskPlugin, Name: "studio-test", Key: "test-only", BaseURL: &upstream.URL, Status: common.ChannelStatusEnabled, Models: "studio-video", Group: "default"}
	channel.SetSetting(dto.ChannelSettings{TaskPluginKey: studioPlugin})
	require.NoError(t, model.DB.Create(&channel).Error)
	require.NoError(t, channel.AddAbilities(model.DB))
	model.InitChannelCache()
	engine := gin.New()
	engine.Use(middleware.BodyStorageCleanup(), func(c *gin.Context) { c.Set("id", 71) }, VideoSession)
	engine.GET("/pg/video/models", VideoModels)
	engine.POST("/pg/tasks/:key", middleware.PrepareTaskPluginSubmit(), middleware.Distribute(), RelayTask)
	engine.POST("/pg/video/upload", VideoUpload)
	submit := func(key, group string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/pg/tasks/"+key+"?group="+group, strings.NewReader(`{"model":"studio-video","seconds":5,"resolution":"720p","aspect_ratio":"16:9","prompt":"a sunset"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		return w
	}
	assert.Equal(t, 403, submit(studioPlugin, "private").Code)
	assert.Equal(t, 403, submit("other", "default").Code)
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	require.NoError(t, form.WriteField("type", "images"))
	part, err := form.CreateFormFile("file", "bad.png")
	require.NoError(t, err)
	_, _ = io.WriteString(part, "not an image")
	require.NoError(t, form.Close())
	req := httptest.NewRequest(http.MethodPost, "/pg/video/upload?group=default&model=studio-video", &buf)
	req.Header.Set("Content-Type", form.FormDataContentType())
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	require.Equal(t, 400, w.Code, w.Body.String())
	w = submit(studioPlugin, "default")
	require.Equal(t, 200, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"task_id"`)
	assert.NotContains(t, w.Body.String(), "private-task")
	var task model.Task
	require.NoError(t, model.DB.First(&task).Error)
	assert.Equal(t, 71, task.UserId)
	assert.Equal(t, studioPlugin, string(task.Platform))
	assert.Equal(t, "default", task.Group)
	assert.Equal(t, "a sunset", task.Properties.Input)
	assert.Equal(t, "text_to_video", task.Action)
	assert.Equal(t, int(1.4*common.QuotaPerUnit), task.Quota)
	quota, err := model.GetUserQuota(71, true)
	require.NoError(t, err)
	assert.Equal(t, 5000000-task.Quota, quota)
	t.Run("catalog and media", func(t *testing.T) {
		require.NoError(t, model.DB.Model(&channel).Update("base_url", studioOrigin).Error)
		client := service.GetHttpClient()
		original := client.Transport
		t.Cleanup(func() { client.Transport = original })
		client.Transport = studioTransport(func(req *http.Request) (*http.Response, error) {
			require.Equal(t, "Bearer test-only", req.Header.Get("Authorization"))
			var body string
			switch req.URL.String() {
			case studioOrigin + "/v1/models":
				body = `{"data":[{"id":"studio-video","resolution":["720P","4k"],"durations_seconds":[5],"ratios":["16:9"],"max_images":2,"max_videos":0,"max_audios":0,"pricing":{"mode":"per_second","amount":0.1}},{"id":"private-model"}]}`
			case studioOrigin + "/api/sd-media/upload":
				require.Equal(t, "images", req.FormValue("type"))
				f, header, err := req.FormFile("file")
				require.NoError(t, err)
				defer f.Close()
				assert.Equal(t, "image/png", header.Header.Get("Content-Type"))
				assert.Equal(t, "reference.png", header.Filename)
				body = `{"url":"https://video.ctmoai.com/sd-media/images/sample.png"}`
			default:
				t.Fatal("unexpected studio request")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
		})
		catalog := httptest.NewRecorder()
		engine.ServeHTTP(catalog, httptest.NewRequest(http.MethodGet, "/pg/video/models", nil))
		require.Equal(t, 200, catalog.Code, catalog.Body.String())
		var result struct {
			Data []studioModel `json:"data"`
		}
		require.NoError(t, common.Unmarshal(catalog.Body.Bytes(), &result))
		require.Len(t, result.Data, 1)
		assert.Equal(t, []string{"720p"}, result.Data[0].Resolutions)
		assert.Equal(t, task.Quota, result.Data[0].Quotes["720p"][5])
		assert.NotContains(t, catalog.Body.String(), "pricing")
		assert.NotContains(t, catalog.Body.String(), "test-only")
		var buf bytes.Buffer
		form := multipart.NewWriter(&buf)
		require.NoError(t, form.WriteField("type", "images"))
		part, err := form.CreateFormFile("file", "original.png")
		require.NoError(t, err)
		_, err = io.WriteString(part, "\x89PNG\r\n\x1a\n")
		require.NoError(t, err)
		require.NoError(t, form.Close())
		req := httptest.NewRequest(http.MethodPost, "/pg/video/upload?group=default&model=studio-video", &buf)
		req.Header.Set("Content-Type", form.FormDataContentType())
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		require.Equal(t, 200, w.Code, w.Body.String())
		assert.Contains(t, w.Body.String(), "/sd-media/images/sample.png")
	})
}

type studioTransport func(*http.Request) (*http.Response, error)

func (f studioTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
