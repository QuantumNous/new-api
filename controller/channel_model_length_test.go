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

func TestValidateChannelRejectsLongModelNameOnEdit(t *testing.T) {
	channel := &model.Channel{Type: constant.ChannelTypeOpenAI, Models: "gpt-4o," + strings.Repeat("m", 256)}
	require.ErrorContains(t, validateChannel(channel, false), "Model name is too long")

	channel.Models = "gpt-4o," + strings.Repeat("m", 255)
	require.NoError(t, validateChannel(channel, false))
}

func TestEditTagChannelsRejectsLongModelName(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	tag := "batch"
	require.NoError(t, db.Create(&model.Channel{
		Id: 1, Type: constant.ChannelTypeOpenAI, Key: "k", Status: common.ChannelStatusEnabled,
		Name: "c1", Group: "default", Models: "gpt-4o", Tag: &tag,
	}).Error)

	body := `{"tag":"batch","models":"gpt-4o,` + strings.Repeat("m", 300) + `"}`
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPut, "/api/channel/tag", bytes.NewBufferString(body))
	c.Request.Header.Set("Content-Type", "application/json")

	EditTagChannels(c)

	assert.Contains(t, recorder.Body.String(), `"success":false`)
	assert.Contains(t, recorder.Body.String(), "Model name is too long")
	var stored model.Channel
	require.NoError(t, db.First(&stored, 1).Error)
	assert.Equal(t, "gpt-4o", stored.Models)
}
