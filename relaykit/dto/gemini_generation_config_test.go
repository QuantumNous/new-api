package dto

import (
	"testing"

	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGeminiChatGenerationConfigPreservesExplicitZeroValuesCamelCase(t *testing.T) {
	raw := []byte(`{
		"contents":[{"role":"user","parts":[{"text":"hello"}]}],
		"generationConfig":{
			"topP":0,
			"topK":0,
			"maxOutputTokens":0,
			"candidateCount":0,
			"seed":0,
			"responseLogprobs":false
		}
	}`)

	var req GeminiChatRequest
	require.NoError(t, kitutil.Unmarshal(raw, &req))

	encoded, err := kitutil.Marshal(req)
	require.NoError(t, err)

	var out map[string]any
	require.NoError(t, kitutil.Unmarshal(encoded, &out))

	generationConfig, ok := out["generationConfig"].(map[string]any)
	require.True(t, ok)

	assert.Contains(t, generationConfig, "topP")
	assert.Contains(t, generationConfig, "topK")
	assert.Contains(t, generationConfig, "maxOutputTokens")
	assert.Contains(t, generationConfig, "candidateCount")
	assert.Contains(t, generationConfig, "seed")
	assert.Contains(t, generationConfig, "responseLogprobs")

	assert.Equal(t, float64(0), generationConfig["topP"])
	assert.Equal(t, float64(0), generationConfig["topK"])
	assert.Equal(t, float64(0), generationConfig["maxOutputTokens"])
	assert.Equal(t, float64(0), generationConfig["candidateCount"])
	assert.Equal(t, float64(0), generationConfig["seed"])
	assert.Equal(t, false, generationConfig["responseLogprobs"])
}

func TestGeminiChatGenerationConfigPreservesExplicitZeroValuesSnakeCase(t *testing.T) {
	raw := []byte(`{
		"contents":[{"role":"user","parts":[{"text":"hello"}]}],
		"generationConfig":{
			"top_p":0,
			"top_k":0,
			"max_output_tokens":0,
			"candidate_count":0,
			"seed":0,
			"response_logprobs":false
		}
	}`)

	var req GeminiChatRequest
	require.NoError(t, kitutil.Unmarshal(raw, &req))

	encoded, err := kitutil.Marshal(req)
	require.NoError(t, err)

	var out map[string]any
	require.NoError(t, kitutil.Unmarshal(encoded, &out))

	generationConfig, ok := out["generationConfig"].(map[string]any)
	require.True(t, ok)

	assert.Contains(t, generationConfig, "topP")
	assert.Contains(t, generationConfig, "topK")
	assert.Contains(t, generationConfig, "maxOutputTokens")
	assert.Contains(t, generationConfig, "candidateCount")
	assert.Contains(t, generationConfig, "seed")
	assert.Contains(t, generationConfig, "responseLogprobs")

	assert.Equal(t, float64(0), generationConfig["topP"])
	assert.Equal(t, float64(0), generationConfig["topK"])
	assert.Equal(t, float64(0), generationConfig["maxOutputTokens"])
	assert.Equal(t, float64(0), generationConfig["candidateCount"])
	assert.Equal(t, float64(0), generationConfig["seed"])
	assert.Equal(t, false, generationConfig["responseLogprobs"])
}

func TestGeminiPartImageMetadataCamelAndSnakeCase(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "camelCase preserved",
			raw:  `{"inlineData":{"mimeType":"image/png","data":"aGk="},"imageMetadata":{"referenceType":"BASE_IMAGE"}}`,
			want: `{"referenceType":"BASE_IMAGE"}`,
		},
		{
			name: "snake_case mapped to imageMetadata",
			raw:  `{"inline_data":{"mime_type":"image/png","data":"aGk="},"image_metadata":{"reference_type":"MASK"}}`,
			want: `{"reference_type":"MASK"}`,
		},
		{
			name: "null snake_case does not clobber camelCase",
			raw:  `{"inlineData":{"mimeType":"image/png","data":"aGk="},"imageMetadata":{"referenceType":"BASE_IMAGE"},"image_metadata":null}`,
			want: `{"referenceType":"BASE_IMAGE"}`,
		},
		{
			name: "null image_metadata omitted",
			raw:  `{"text":"hello","image_metadata":null}`,
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var part GeminiPart
			require.NoError(t, kitutil.Unmarshal([]byte(tt.raw), &part))

			encoded, err := kitutil.Marshal(part)
			require.NoError(t, err)

			var out map[string]any
			require.NoError(t, kitutil.Unmarshal(encoded, &out))
			if tt.want == "" {
				assert.NotContains(t, out, "imageMetadata")
				return
			}
			require.Contains(t, out, "imageMetadata")
			gotBytes, err := kitutil.Marshal(out["imageMetadata"])
			require.NoError(t, err)
			assert.JSONEq(t, tt.want, string(gotBytes))
		})
	}
}
