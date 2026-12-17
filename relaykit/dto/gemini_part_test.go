package dto

import (
	"encoding/json"
	"testing"

	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A masked edit on gemini-nano-banana-3 marks one input image as BASE_IMAGE and
// one as MASK. The relay re-marshals the request, so the roles and the
// imageConfig options must survive the round trip.
func TestGeminiChatRequestKeepsMaskedEditFields(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{
			name: "camelCase",
			raw: `{
				"contents":[{"role":"user","parts":[
					{"text":"Replace the sky"},
					{"inlineData":{"mimeType":"image/png","data":"AAAA"},"imageMetadata":{"referenceType":"BASE_IMAGE"}},
					{"inlineData":{"mimeType":"image/png","data":"BBBB"},"imageMetadata":{"referenceType":"MASK"}}
				]}],
				"generationConfig":{"responseModalities":["IMAGE"],"imageConfig":{"imageSize":"8K","background":"TRANSPARENT","task":"UPSCALE"}}
			}`,
		},
		{
			name: "snake_case",
			raw: `{
				"contents":[{"role":"user","parts":[
					{"text":"Replace the sky"},
					{"inline_data":{"mime_type":"image/png","data":"AAAA"},"image_metadata":{"referenceType":"BASE_IMAGE"}},
					{"inline_data":{"mime_type":"image/png","data":"BBBB"},"image_metadata":{"referenceType":"MASK"}}
				]}],
				"generationConfig":{"response_modalities":["IMAGE"],"image_config":{"imageSize":"8K","background":"TRANSPARENT","task":"UPSCALE"}}
			}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var req GeminiChatRequest
			require.NoError(t, kitutil.Unmarshal([]byte(tt.raw), &req))

			encoded, err := kitutil.Marshal(req)
			require.NoError(t, err)

			var out struct {
				Contents []struct {
					Parts []map[string]json.RawMessage `json:"parts"`
				} `json:"contents"`
				GenerationConfig map[string]json.RawMessage `json:"generationConfig"`
			}
			require.NoError(t, kitutil.Unmarshal(encoded, &out))
			require.Len(t, out.Contents, 1)
			parts := out.Contents[0].Parts
			require.Len(t, parts, 3)

			assert.NotContains(t, parts[0], "imageMetadata")
			require.Contains(t, parts[1], "imageMetadata")
			assert.JSONEq(t, `{"referenceType":"BASE_IMAGE"}`, string(parts[1]["imageMetadata"]))
			require.Contains(t, parts[2], "imageMetadata")
			assert.JSONEq(t, `{"referenceType":"MASK"}`, string(parts[2]["imageMetadata"]))
			assert.NotContains(t, parts[1], "image_metadata")

			require.Contains(t, out.GenerationConfig, "imageConfig")
			assert.JSONEq(t, `{"imageSize":"8K","background":"TRANSPARENT","task":"UPSCALE"}`, string(out.GenerationConfig["imageConfig"]))
		})
	}
}
