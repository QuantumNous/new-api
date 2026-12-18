package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateModelNameLengthCountsCharacters(t *testing.T) {
	require.NoError(t, validateModelNameLength([]string{strings.Repeat("m", 255)}))
	require.ErrorContains(t, validateModelNameLength([]string{strings.Repeat("m", 256)}), "Model name is too long")
	// 255 characters fit varchar(255) even when they take more than 255 bytes.
	require.NoError(t, validateModelNameLength([]string{strings.Repeat("界", 255)}))
	require.ErrorContains(t, validateModelNameLength([]string{strings.Repeat("界", 256)}), "Model name is too long")
}

// validateChannel also backs the read-only model preview, which must keep
// working for a saved channel that already holds a long model name.
func TestValidateChannelLeavesModelNameLengthToWritePaths(t *testing.T) {
	channel := &model.Channel{Type: constant.ChannelTypeOpenAI, Models: "gpt-4o," + strings.Repeat("m", 300)}
	require.NoError(t, validateChannel(channel, false))
}

func performChannelEdit(t *testing.T, handler gin.HandlerFunc, path string, body string) string {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPut, path, bytes.NewBufferString(body))
	c.Request.Header.Set("Content-Type", "application/json")
	handler(c)
	return recorder.Body.String()
}

func TestChannelEditsRejectLongModelName(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	tag := "batch"
	require.NoError(t, db.Create(&model.Channel{
		Id: 1, Type: constant.ChannelTypeOpenAI, Key: "k", Status: common.ChannelStatusEnabled,
		Name: "c1", Group: "default", Models: "gpt-4o", Tag: &tag,
	}).Error)
	long := strings.Repeat("m", 300)

	body := performChannelEdit(t, UpdateChannel, "/api/channel/",
		`{"id":1,"type":1,"name":"c1","models":"gpt-4o,`+long+`","group":"default"}`)
	assert.Contains(t, body, `"success":false`)
	assert.Contains(t, body, "Model name is too long")

	body = performChannelEdit(t, EditTagChannels, "/api/channel/tag",
		`{"tag":"batch","models":"gpt-4o,`+long+`"}`)
	assert.Contains(t, body, `"success":false`)
	assert.Contains(t, body, "Model name is too long")

	var stored model.Channel
	require.NoError(t, db.First(&stored, 1).Error)
	assert.Equal(t, "gpt-4o", stored.Models)
}

func TestUpstreamModelUpdateRejectsLongModelName(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	channel := &model.Channel{
		Id: 1, Type: constant.ChannelTypeOpenAI, Key: "k", Status: common.ChannelStatusEnabled,
		Name: "c1", Group: "default", Models: "gpt-4o",
	}
	require.NoError(t, db.Create(channel).Error)

	channel.Models = "gpt-4o," + strings.Repeat("m", 300)
	err := updateChannelUpstreamModelSettings(channel, channel.GetOtherSettings(), true)
	require.ErrorContains(t, err, "Model name is too long")

	var stored model.Channel
	require.NoError(t, db.First(&stored, 1).Error)
	assert.Equal(t, "gpt-4o", stored.Models)
}

func TestCopyChannelRejectsLongModelName(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.Create(&model.Channel{
		Id: 1, Type: constant.ChannelTypeOpenAI, Key: "k", Status: common.ChannelStatusEnabled,
		Name: "c1", Group: "default", Models: "gpt-4o," + strings.Repeat("m", 300),
	}).Error)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/channel/copy/1", nil)
	c.Params = gin.Params{{Key: "id", Value: "1"}}
	CopyChannel(c)

	assert.Contains(t, recorder.Body.String(), "Model name is too long")
	var count int64
	require.NoError(t, db.Model(&model.Channel{}).Count(&count).Error)
	assert.EqualValues(t, 1, count)
}

func TestUpstreamAutoSyncDropsLongModelName(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	long := strings.Repeat("m", 300)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4.1"},{"id":"new-model"},{"id":"` + long + `"}]}`))
	}))
	defer server.Close()

	channel := newAdvancedCustomModelListChannel(server.URL, "secret-key", "/v1/models", nil)
	channel.Models = "gpt-4.1"
	settings := channel.GetOtherSettings()
	settings.UpstreamModelUpdateCheckEnabled = true
	settings.UpstreamModelUpdateAutoSyncEnabled = true
	channel.SetOtherSettings(settings)
	require.NoError(t, db.Create(channel).Error)

	modelsChanged, autoAdded, err := checkAndPersistChannelUpstreamModelUpdates(channel, &settings, true, true)
	require.NoError(t, err)
	assert.True(t, modelsChanged)
	assert.Equal(t, 1, autoAdded)

	reloaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	assert.Equal(t, "gpt-4.1,new-model", reloaded.Models)
	persisted := reloaded.GetOtherSettings()
	assert.Empty(t, persisted.UpstreamModelUpdateLastDetectedModels)
	assert.NotZero(t, persisted.UpstreamModelUpdateLastCheckTime)
}

func TestUpdateChannelChecksStoredModelsWhenRequestOmitsModels(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.Create(&model.Channel{
		Id: 1, Type: constant.ChannelTypeOpenAI, Key: "k", Status: common.ChannelStatusEnabled,
		Name: "c1", Group: "default", Models: "gpt-4o," + strings.Repeat("m", 300),
	}).Error)

	for _, models := range []string{``, `,"models":""`, `,"models":null`} {
		body := performChannelEdit(t, UpdateChannel, "/api/channel/", `{"id":1,"type":1,"name":"c1-renamed","group":"default,extra"`+models+`}`)
		assert.Contains(t, body, `"success":false`, models)
		assert.Contains(t, body, "Model name is too long", models)
	}

	var stored model.Channel
	require.NoError(t, db.First(&stored, 1).Error)
	assert.Equal(t, "c1", stored.Name)
	assert.Equal(t, "default", stored.Group)
}

func TestUpstreamDetectionDropsLongModelName(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	long := strings.Repeat("m", 300)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4.1"},{"id":"new-model"},{"id":"` + long + `"}]}`))
	}))
	defer server.Close()

	channel := newAdvancedCustomModelListChannel(server.URL, "secret-key", "/v1/models", nil)
	channel.Models = "gpt-4.1"
	settings := channel.GetOtherSettings()
	settings.UpstreamModelUpdateCheckEnabled = true
	channel.SetOtherSettings(settings)
	require.NoError(t, db.Create(channel).Error)

	_, _, err := checkAndPersistChannelUpstreamModelUpdates(channel, &settings, true, false)
	require.NoError(t, err)
	reloaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	assert.Equal(t, []string{"new-model"}, reloaded.GetOtherSettings().UpstreamModelUpdateLastDetectedModels)
}

func TestEditTagChannelsChecksStoredModelsOnGroupChange(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	tag := "batch"
	require.NoError(t, db.Create(&model.Channel{
		Id: 1, Type: constant.ChannelTypeOpenAI, Key: "k", Status: common.ChannelStatusEnabled,
		Name: "c1", Group: "default", Models: "gpt-4o," + strings.Repeat("m", 300), Tag: &tag,
	}).Error)

	for _, models := range []string{``, `,"models":""`, `,"models":null`} {
		body := performChannelEdit(t, EditTagChannels, "/api/channel/tag", `{"tag":"batch","groups":"default,extra"`+models+`}`)
		assert.Contains(t, body, "Model name is too long", models)
	}
	body := performChannelEdit(t, EditTagChannels, "/api/channel/tag", `{"tag":"batch","groups":"default,extra","models":"gpt-4o"}`)
	assert.Contains(t, body, `"success":true`)

	var stored model.Channel
	require.NoError(t, db.First(&stored, 1).Error)
	assert.Equal(t, "default,extra", stored.Group)
	assert.Equal(t, "gpt-4o", stored.Models)
}

func TestEditTagChannelsChecksChannelsUnderTheNewTag(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	oldTag, newTag := "old", "existing"
	require.NoError(t, db.Create(&model.Channel{
		Id: 1, Type: constant.ChannelTypeOpenAI, Key: "k", Status: common.ChannelStatusEnabled,
		Name: "c1", Group: "default", Models: "gpt-4o", Tag: &oldTag,
	}).Error)
	require.NoError(t, db.Create(&model.Channel{
		Id: 2, Type: constant.ChannelTypeOpenAI, Key: "k", Status: common.ChannelStatusEnabled,
		Name: "c2", Group: "default", Models: "gpt-4o," + strings.Repeat("m", 300), Tag: &newTag,
	}).Error)

	body := performChannelEdit(t, EditTagChannels, "/api/channel/tag", `{"tag":"old","new_tag":"existing","groups":"default,extra"}`)
	assert.Contains(t, body, "Model name is too long")

	var stored model.Channel
	require.NoError(t, db.First(&stored, 1).Error)
	assert.Equal(t, "old", *stored.Tag)
	assert.Equal(t, "default", stored.Group)
}
