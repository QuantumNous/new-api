package dto

import (
	"testing"

	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGeminiPartPreservesMediaAndServerToolFields(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{
			name: "camelCase",
			raw: `{
				"contents": [
					{
						"role": "user",
						"parts": [
							{
								"fileData": {"fileUri": "gs://bucket/lecture.mp4", "mimeType": "video/mp4"},
								"mediaProcessing": "AGENTIC",
								"mediaResolution": {"level": "MEDIA_RESOLUTION_LOW"},
								"videoMetadata": {"fps": 0.5}
							},
							{"text": "Summarize the video"}
						]
					},
					{
						"role": "model",
						"parts": [
							{"toolCall": {"toolType": "MEDIA_PROCESSING", "id": "call_1"}, "thoughtSignature": "sig_call"},
							{"toolResponse": {"toolType": "MEDIA_PROCESSING", "id": "call_1"}, "thoughtSignature": "sig_resp"},
							{"text": "Summary", "thoughtSignature": "sig_text"}
						]
					}
				]
			}`,
		},
		{
			name: "snake_case",
			raw: `{
				"contents": [
					{
						"role": "user",
						"parts": [
							{
								"file_data": {"file_uri": "gs://bucket/lecture.mp4", "mime_type": "video/mp4"},
								"media_processing": "AGENTIC",
								"media_resolution": {"level": "MEDIA_RESOLUTION_LOW"},
								"video_metadata": {"fps": 0.5}
							},
							{"text": "Summarize the video"}
						]
					},
					{
						"role": "model",
						"parts": [
							{"tool_call": {"toolType": "MEDIA_PROCESSING", "id": "call_1"}, "thought_signature": "sig_call"},
							{"tool_response": {"toolType": "MEDIA_PROCESSING", "id": "call_1"}, "thought_signature": "sig_resp"},
							{"text": "Summary", "thought_signature": "sig_text"}
						]
					}
				]
			}`,
		},
	}

	const want = `{
		"contents": [
			{
				"role": "user",
				"parts": [
					{
						"fileData": {"fileUri": "gs://bucket/lecture.mp4", "mimeType": "video/mp4"},
						"mediaProcessing": "AGENTIC",
						"mediaResolution": {"level": "MEDIA_RESOLUTION_LOW"},
						"videoMetadata": {"fps": 0.5}
					},
					{"text": "Summarize the video"}
				]
			},
			{
				"role": "model",
				"parts": [
					{"toolCall": {"toolType": "MEDIA_PROCESSING", "id": "call_1"}, "thoughtSignature": "sig_call"},
					{"toolResponse": {"toolType": "MEDIA_PROCESSING", "id": "call_1"}, "thoughtSignature": "sig_resp"},
					{"text": "Summary", "thoughtSignature": "sig_text"}
				]
			}
		],
		"generationConfig": {}
	}`

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var req GeminiChatRequest
			require.NoError(t, kitutil.Unmarshal([]byte(tc.raw), &req))

			encoded, err := kitutil.Marshal(&req)
			require.NoError(t, err)
			assert.JSONEq(t, want, string(encoded))
		})
	}
}

func TestGeminiResponseToolTracesDecodeForReplay(t *testing.T) {
	const raw = `{
		"candidates": [{
			"content": {
				"role": "model",
				"parts": [
					{"tool_call": {"tool_type": "MEDIA_PROCESSING", "id": "call_1"}, "thought_signature": "sig_a"},
					{"tool_response": {"tool_type": "MEDIA_PROCESSING", "id": "call_1"}, "thought_signature": "sig_b"},
					{"text": "Done", "thoughtSignature": "sig_c"}
				]
			}
		}]
	}`

	var resp GeminiChatResponse
	require.NoError(t, kitutil.Unmarshal([]byte(raw), &resp))
	require.Len(t, resp.Candidates, 1)

	parts := resp.Candidates[0].Content.Parts
	require.Len(t, parts, 3)
	assert.JSONEq(t, `{"tool_type": "MEDIA_PROCESSING", "id": "call_1"}`, string(parts[0].ToolCall))
	assert.JSONEq(t, `"sig_a"`, string(parts[0].ThoughtSignature))
	assert.JSONEq(t, `{"tool_type": "MEDIA_PROCESSING", "id": "call_1"}`, string(parts[1].ToolResponse))
	assert.JSONEq(t, `"sig_b"`, string(parts[1].ThoughtSignature))
	assert.Equal(t, "Done", parts[2].Text)
	assert.JSONEq(t, `"sig_c"`, string(parts[2].ThoughtSignature))
}

func TestGeminiPartNullAndMixedFieldEdgeCases(t *testing.T) {
	t.Run("null fields are cleared and do not override camelCase", func(t *testing.T) {
		const raw = `{
			"text": "hello",
			"toolCall": {"id": "call_1"},
			"tool_call": null,
			"toolResponse": null,
			"tool_response": null,
			"thoughtSignature": "sig_1",
			"thought_signature": null,
			"mediaProcessing": null,
			"media_resolution": null,
			"video_metadata": null
		}`

		var part GeminiPart
		require.NoError(t, kitutil.Unmarshal([]byte(raw), &part))
		assert.JSONEq(t, `{"id": "call_1"}`, string(part.ToolCall))
		assert.Nil(t, part.ToolResponse)
		assert.JSONEq(t, `"sig_1"`, string(part.ThoughtSignature))
		assert.Nil(t, part.MediaProcessing)
		assert.Nil(t, part.MediaResolution)
		assert.Nil(t, part.VideoMetadata)

		encoded, err := kitutil.Marshal(&part)
		require.NoError(t, err)
		assert.JSONEq(t, `{"text": "hello", "toolCall": {"id": "call_1"}, "thoughtSignature": "sig_1"}`, string(encoded))
	})

	t.Run("standalone null thought_signature leaves slice empty", func(t *testing.T) {
		const raw = `{"text": "hi", "thought_signature": null, "tool_call": null}`

		var part GeminiPart
		require.NoError(t, kitutil.Unmarshal([]byte(raw), &part))
		assert.Empty(t, part.ThoughtSignature)
		assert.Empty(t, part.ToolCall)

		encoded, err := kitutil.Marshal(&part)
		require.NoError(t, err)
		assert.JSONEq(t, `{"text": "hi"}`, string(encoded))
	})

	t.Run("non-null snake_case overrides camelCase", func(t *testing.T) {
		const raw = `{
			"toolCall": {"id": "camel"},
			"tool_call": {"id": "snake"},
			"thoughtSignature": "sig_camel",
			"thought_signature": "sig_snake",
			"fileData": {"fileUri": "gs://camel.mp4", "mimeType": "video/mp4"},
			"file_data": {"file_uri": "gs://snake.mp4", "mime_type": "video/webm"}
		}`

		var part GeminiPart
		require.NoError(t, kitutil.Unmarshal([]byte(raw), &part))
		assert.JSONEq(t, `{"id": "snake"}`, string(part.ToolCall))
		assert.JSONEq(t, `"sig_snake"`, string(part.ThoughtSignature))
		require.NotNil(t, part.FileData)
		assert.Equal(t, "gs://snake.mp4", part.FileData.FileUri)
		assert.Equal(t, "video/webm", part.FileData.MimeType)
	})

	t.Run("partial or null file_data merges without erasing camelCase fileData", func(t *testing.T) {
		const nullOverride = `{
			"fileData": {"fileUri": "gs://a.mp4", "mimeType": "video/mp4"},
			"file_data": {"file_uri": null}
		}`
		var preserved GeminiPart
		require.NoError(t, kitutil.Unmarshal([]byte(nullOverride), &preserved))
		require.NotNil(t, preserved.FileData)
		assert.Equal(t, "gs://a.mp4", preserved.FileData.FileUri)
		assert.Equal(t, "video/mp4", preserved.FileData.MimeType)

		const partialOverride = `{
			"fileData": {"fileUri": "gs://a.mp4", "mimeType": "video/mp4"},
			"file_data": {"mime_type": "video/webm"}
		}`
		var merged GeminiPart
		require.NoError(t, kitutil.Unmarshal([]byte(partialOverride), &merged))
		require.NotNil(t, merged.FileData)
		assert.Equal(t, "gs://a.mp4", merged.FileData.FileUri)
		assert.Equal(t, "video/webm", merged.FileData.MimeType)

		const standaloneEmpty = `{"text": "hi", "file_data": {"file_uri": null, "mime_type": null}}`
		var emptyPart GeminiPart
		require.NoError(t, kitutil.Unmarshal([]byte(standaloneEmpty), &emptyPart))
		assert.Nil(t, emptyPart.FileData)
		encoded, err := kitutil.Marshal(&emptyPart)
		require.NoError(t, err)
		assert.JSONEq(t, `{"text": "hi"}`, string(encoded))
	})

	t.Run("file data mixed fields and empty snake_case fallback", func(t *testing.T) {
		var mixed GeminiFileData
		require.NoError(t, kitutil.Unmarshal([]byte(`{"fileUri": "gs://a.mp4", "mime_type": "video/mp4", "file_uri": ""}`), &mixed))
		assert.Equal(t, "gs://a.mp4", mixed.FileUri)
		assert.Equal(t, "video/mp4", mixed.MimeType)

		var invalidPart GeminiPart
		assert.Error(t, kitutil.Unmarshal([]byte(`{"tool_call": `), &invalidPart))

		var invalidFileData GeminiFileData
		assert.Error(t, kitutil.Unmarshal([]byte(`{"file_uri": 123}`), &invalidFileData))
	})
}
