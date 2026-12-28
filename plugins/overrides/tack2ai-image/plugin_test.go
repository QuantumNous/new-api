package tack2aiimage_test

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	taskplugin "github.com/QuantumNous/new-api/relay/channel/task/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestTack2AIPluginFixture(t *testing.T) {
	source, err := os.ReadFile("plugin.js")
	require.NoError(t, err)
	fixture, err := os.ReadFile("fixture.json")
	require.NoError(t, err)
	report, err := jsplugin.ReplayFixture(context.Background(), string(source), fixture)
	require.NoError(t, err)
	assert.Equal(t, report.Total, report.Passed)
}

func checkMidjourneyV9Edit(t *testing.T, req *http.Request, expected string, fetch func(string)) {
	t.Helper()
	source, err := os.ReadFile("plugin.js")
	require.NoError(t, err)
	plugin, err := jsplugin.DefaultRegistry.Register(string(source), jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, jsplugin.DefaultRegistry.Unregister(plugin.Meta.Key)) })
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	prevDB, prevCache := model.DB, common.MemoryCacheEnabled
	model.DB, common.MemoryCacheEnabled = db, false
	t.Cleanup(func() {
		model.DB, common.MemoryCacheEnabled = prevDB, prevCache
		require.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(&model.Channel{}))
	require.NoError(t, db.Create(&model.Channel{
		Id: 44, Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusEnabled,
		Models: "midjourney-v9", Group: "svip", Key: "fixture",
	}).Error)

	service.InitHttpClient()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/v1/images/edits", r.URL.Path)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		assert.Equal(t, []string{"td.image.v1"}, r.Header.Values("X-TD-Contract"))
		body, err := io.ReadAll(r.Body)
		if assert.NoError(t, err) {
			if fetch != nil {
				var payload struct{ Image []string }
				if assert.NoError(t, common.Unmarshal(body, &payload)) && assert.Len(t, payload.Image, 1) {
					fetch(payload.Image[0])
					body = bytes.Replace(body, []byte(payload.Image[0]), []byte("verified"), 1)
				}
			}
			assert.JSONEq(t, expected, string(body))
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()

	router := gin.New()
	router.Use(middleware.BodyStorageCleanup(), middleware.PinTaskPluginEndpoint(), middleware.PrepareTaskPluginEndpoint())
	router.POST("/v1/images/edits", func(c *gin.Context) {
		model := c.GetString("resolved_task_model")
		info := &relaycommon.RelayInfo{
			OriginModelName: model,
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelId:         44,
				ChannelType:       constant.ChannelTypeTaskPlugin,
				ChannelBaseUrl:    upstream.URL,
				UpstreamModelName: model,
				ApiKey:            "fixture",
			},
			TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: "task_image_edit"},
		}
		adaptor := taskplugin.New(plugin)
		adaptor.Init(info)
		require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
		body, err := adaptor.BuildRequestBody(c, info)
		require.NoError(t, err)
		resp, err := adaptor.DoRequest(c, info, body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		c.Status(resp.StatusCode)
	})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	require.Equal(t, http.StatusNoContent, recorder.Code, recorder.Body.String())
}

func TestMidjourneyV9CanvasSignedEdit(t *testing.T) {
	const ref = "https://assets.example.org/scene%201.jpg?Expires=1800000000&Signature=a%2Bb%2Fc%3D"
	body := `{"model":"midjourney-v9","prompt":"lake","n":1,"size":"1360x1024","image":["` + ref + `"]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/images/edits", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	checkMidjourneyV9Edit(t, req, `{
		"model":"midjourney-v9", "prompt":"lake", "n":1, "aspect_ratio":"4:3",
		"image":["`+ref+`"]
	}`, nil)
}

func TestMidjourneyV9UploadedEditUsesTDContract(t *testing.T) {
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	require.NoError(t, writer.WriteField("model", "midjourney-v9"))
	require.NoError(t, writer.WriteField("prompt", "lake"))
	require.NoError(t, writer.WriteField("n", "1"))
	require.NoError(t, writer.WriteField("output_format", "png"))
	require.NoError(t, writer.WriteField("response_format", "b64_json"))
	require.NoError(t, writer.WriteField("size", "1824x1024"))
	for _, upload := range []struct{ name, data string }{{"first.png", "AAA"}, {"second.jpg", "BBB"}} {
		part, err := writer.CreateFormFile("image", upload.name)
		require.NoError(t, err)
		_, err = io.WriteString(part, upload.data)
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	req := httptest.NewRequest(http.MethodPost, "/v1/images/edits", &form)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	checkMidjourneyV9Edit(t, req, `{
		"model":"midjourney-v9", "prompt":"lake", "n":1, "aspect_ratio":"16:9",
		"image":["data:image/png;base64,QUFB","data:image/jpeg;base64,QkJC"]
	}`, nil)
}
