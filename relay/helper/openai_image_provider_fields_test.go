package helper

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetAndValidOpenAIImageRequestParsesProviderFieldsFromJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(
		http.MethodPost,
		"/v1/images/generations",
		bytes.NewBufferString(`{"model":"z-image","prompt":"a red fox","seed":0,"negative_prompt":"blurry","prompt_extend":false,"watermark":false}`),
	)
	c.Request.Header.Set("Content-Type", "application/json")

	req, err := GetAndValidOpenAIImageRequest(c, relayconstant.RelayModeImagesGenerations)
	require.NoError(t, err)
	require.NotNil(t, req.Seed)
	assert.Equal(t, int64(0), *req.Seed)
	assert.Equal(t, "blurry", req.NegativePrompt)
	require.NotNil(t, req.PromptExtend)
	assert.False(t, *req.PromptExtend)
	require.NotNil(t, req.Watermark)
	assert.False(t, *req.Watermark)
}

func TestGetAndValidOpenAIImageRequestParsesProviderFieldsFromMultipart(t *testing.T) {
	gin.SetMode(gin.TestMode)

	newContext := func(t *testing.T, fields map[string]string) *gin.Context {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		require.NoError(t, writer.WriteField("model", "z-image"))
		require.NoError(t, writer.WriteField("prompt", "edit this image"))
		for key, value := range fields {
			require.NoError(t, writer.WriteField(key, value))
		}
		part, err := writer.CreateFormFile("image", "input.png")
		require.NoError(t, err)
		_, err = part.Write([]byte("fake image"))
		require.NoError(t, err)
		require.NoError(t, writer.Close())

		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", &body)
		c.Request.Header.Set("Content-Type", writer.FormDataContentType())
		return c
	}

	t.Run("valid provider fields", func(t *testing.T) {
		c := newContext(t, map[string]string{
			"negative_prompt": "blurry",
			"seed":            "0",
			"prompt_extend":   "false",
			"watermark":       "false",
		})

		req, err := GetAndValidOpenAIImageRequest(c, relayconstant.RelayModeImagesEdits)
		require.NoError(t, err)
		require.NotNil(t, req.Seed)
		assert.Equal(t, int64(0), *req.Seed)
		assert.Equal(t, "blurry", req.NegativePrompt)
		require.NotNil(t, req.PromptExtend)
		assert.False(t, *req.PromptExtend)
		require.NotNil(t, req.Watermark)
		assert.False(t, *req.Watermark)
	})

	t.Run("invalid seed is rejected", func(t *testing.T) {
		c := newContext(t, map[string]string{"seed": "not-a-number"})
		_, err := GetAndValidOpenAIImageRequest(c, relayconstant.RelayModeImagesEdits)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid seed value")
	})

	t.Run("invalid prompt_extend is rejected", func(t *testing.T) {
		c := newContext(t, map[string]string{"prompt_extend": "maybe"})
		_, err := GetAndValidOpenAIImageRequest(c, relayconstant.RelayModeImagesEdits)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid prompt_extend value")
	})
}
