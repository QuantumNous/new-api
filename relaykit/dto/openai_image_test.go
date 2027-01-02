package dto

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageRequestPreservesProviderFieldsAndExplicitZeroValues(t *testing.T) {
	raw := []byte(`{
		"model":"z-image",
		"prompt":"a red fox",
		"size":"1024x1024",
		"seed":0,
		"negative_prompt":"blurry",
		"prompt_extend":false,
		"watermark":false
	}`)

	var req ImageRequest
	require.NoError(t, json.Unmarshal(raw, &req))
	require.NotNil(t, req.Seed)
	assert.Equal(t, int64(0), *req.Seed)
	assert.Equal(t, "blurry", req.NegativePrompt)
	require.NotNil(t, req.PromptExtend)
	assert.False(t, *req.PromptExtend)
	require.NotNil(t, req.Watermark)
	assert.False(t, *req.Watermark)

	encoded, err := json.Marshal(req)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"seed":0`)
	assert.Contains(t, string(encoded), `"negative_prompt":"blurry"`)
	assert.Contains(t, string(encoded), `"prompt_extend":false`)
	assert.Contains(t, string(encoded), `"watermark":false`)
}

func TestImageRequestWithoutProviderFields(t *testing.T) {
	seed := int64(0)
	promptExtend := false
	watermark := false
	req := ImageRequest{
		Model:          "gpt-image-1",
		Prompt:         "a red fox",
		Size:           "1024x1024",
		Quality:        "high",
		Seed:           &seed,
		NegativePrompt: "blurry",
		PromptExtend:   &promptExtend,
		Watermark:      &watermark,
	}

	stripped := req.WithoutProviderFields()
	assert.Nil(t, stripped.Seed)
	assert.Empty(t, stripped.NegativePrompt)
	assert.Nil(t, stripped.PromptExtend)
	assert.Nil(t, stripped.Watermark)
	assert.Equal(t, "gpt-image-1", stripped.Model)
	assert.Equal(t, "a red fox", stripped.Prompt)
	assert.Equal(t, "1024x1024", stripped.Size)
	assert.Equal(t, "high", stripped.Quality)

	// Stripping returns a copy and must not mutate the shared request.
	require.NotNil(t, req.Seed)
	require.NotNil(t, req.PromptExtend)
	require.NotNil(t, req.Watermark)

	encoded, err := json.Marshal(stripped)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), `"seed"`)
	assert.NotContains(t, string(encoded), `"negative_prompt"`)
	assert.NotContains(t, string(encoded), `"prompt_extend"`)
	assert.NotContains(t, string(encoded), `"watermark"`)
}
