package oaichat

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	relaymedia "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/media"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAIChatRequestToGeminiFileMedia(t *testing.T) {
	relaymedia.SetMediaResolver(relaymedia.MediaResolver{
		GetBase64Data: func(c context.Context, source types.FileSource, reason ...string) (string, string, error) {
			t.Fatalf("unexpected download for %s", source.GetIdentifier())
			return "", "", nil
		},
		DecodeBase64FileData: func(base64String string) (string, string, error) {
			return "image/png", "aaa", nil
		},
	})

	videoMeta, err := kitutil.Marshal(map[string]any{
		"start_offset": "66.5s",
		"end_offset":   "76.5s",
		"fps":          1,
	})
	require.NoError(t, err)

	info := &convmeta.Values{
		Options: &convmeta.Options{
			Gemini: convmeta.GeminiOptions{AllowRemoteFileURI: true},
		},
	}
	req := dto.GeneralOpenAIRequest{
		Model: "gemini-3-flash-preview",
		Messages: []dto.Message{
			{
				Role: "user",
				Content: []any{
					map[string]any{"type": "text", "text": "你会收到一段视频"},
					map[string]any{
						"type": "file",
						"file": map[string]any{
							"file_id":        "https://aitoken-public.qnaigc.com/example/generate-video/kling-video-o1-first-end-frame.mp4",
							"format":         "video/mp4",
							"detail":         "high",
							"video_metadata": json.RawMessage(videoMeta),
						},
					},
				},
			},
		},
	}

	got, err := OpenAIChatRequestToGeminiGenerateContent(context.Background(), req, info)
	require.NoError(t, err)
	require.Len(t, got.Contents, 1)
	require.Len(t, got.Contents[0].Parts, 2)
	assert.Equal(t, "你会收到一段视频", got.Contents[0].Parts[0].Text)

	filePart := got.Contents[0].Parts[1]
	require.NotNil(t, filePart.FileData)
	assert.Equal(t, "video/mp4", filePart.FileData.MimeType)
	assert.Equal(t, "https://aitoken-public.qnaigc.com/example/generate-video/kling-video-o1-first-end-frame.mp4", filePart.FileData.FileUri)
	assert.Nil(t, filePart.InlineData)

	var mediaResolution map[string]string
	require.NoError(t, kitutil.Unmarshal(filePart.MediaResolution, &mediaResolution))
	assert.Equal(t, "MEDIA_RESOLUTION_HIGH", mediaResolution["level"])

	var metadata map[string]any
	require.NoError(t, kitutil.Unmarshal(filePart.VideoMetadata, &metadata))
	assert.Equal(t, "66.5s", metadata["startOffset"])
	assert.Equal(t, "76.5s", metadata["endOffset"])
	assert.EqualValues(t, 1, metadata["fps"])
	_, hasSnake := metadata["start_offset"]
	assert.False(t, hasSnake)
}

func TestOpenAIChatRequestToGeminiFileMediaInfersMimeFromExtension(t *testing.T) {
	relaymedia.SetMediaResolver(relaymedia.MediaResolver{
		GetBase64Data: func(c context.Context, source types.FileSource, reason ...string) (string, string, error) {
			t.Fatalf("unexpected download for %s", source.GetIdentifier())
			return "", "", nil
		},
	})
	info := &convmeta.Values{
		Options: &convmeta.Options{
			Gemini: convmeta.GeminiOptions{AllowRemoteFileURI: true},
		},
	}
	req := dto.GeneralOpenAIRequest{
		Messages: []dto.Message{{
			Role: "user",
			Content: []any{
				map[string]any{
					"type": "file",
					"file": map[string]any{
						"file_id": "https://cdn.example.com/clip.mp4",
					},
				},
			},
		}},
	}
	got, err := OpenAIChatRequestToGeminiGenerateContent(context.Background(), req, info)
	require.NoError(t, err)
	require.NotNil(t, got.Contents[0].Parts[0].FileData)
	assert.Equal(t, "video/mp4", got.Contents[0].Parts[0].FileData.MimeType)
}

func TestOpenAIChatRequestToGeminiFileMediaGSURI(t *testing.T) {
	relaymedia.SetMediaResolver(relaymedia.MediaResolver{
		GetBase64Data: func(c context.Context, source types.FileSource, reason ...string) (string, string, error) {
			t.Fatalf("unexpected download for %s", source.GetIdentifier())
			return "", "", nil
		},
	})
	info := &convmeta.Values{
		Options: &convmeta.Options{
			Gemini: convmeta.GeminiOptions{AllowRemoteFileURI: false},
		},
	}
	req := dto.GeneralOpenAIRequest{
		Messages: []dto.Message{{
			Role: "user",
			Content: []any{
				map[string]any{
					"type": "file",
					"file": map[string]any{
						"file_id": "gs://bucket/video.mp4",
						"format":  "video/mp4",
					},
				},
			},
		}},
	}
	got, err := OpenAIChatRequestToGeminiGenerateContent(context.Background(), req, info)
	require.NoError(t, err)
	require.NotNil(t, got.Contents[0].Parts[0].FileData)
	assert.Equal(t, "gs://bucket/video.mp4", got.Contents[0].Parts[0].FileData.FileUri)
}

func TestOpenAIChatRequestToGeminiFileMediaInlineWhenRemoteURIDisabled(t *testing.T) {
	var downloaded string
	relaymedia.SetMediaResolver(relaymedia.MediaResolver{
		GetBase64Data: func(c context.Context, source types.FileSource, reason ...string) (string, string, error) {
			downloaded = source.GetIdentifier()
			return "YmFzZTY0", "video/mp4", nil
		},
	})
	info := &convmeta.Values{
		Options: &convmeta.Options{
			Gemini: convmeta.GeminiOptions{AllowRemoteFileURI: false},
		},
	}
	req := dto.GeneralOpenAIRequest{
		Messages: []dto.Message{{
			Role: "user",
			Content: []any{
				map[string]any{
					"type": "file",
					"file": map[string]any{
						"file_id": "https://cdn.example.com/clip.mp4",
						"format":  "video/mp4",
					},
				},
			},
		}},
	}
	got, err := OpenAIChatRequestToGeminiGenerateContent(context.Background(), req, info)
	require.NoError(t, err)
	assert.Equal(t, "https://cdn.example.com/clip.mp4", downloaded)
	require.NotNil(t, got.Contents[0].Parts[0].InlineData)
	assert.Equal(t, "video/mp4", got.Contents[0].Parts[0].InlineData.MimeType)
	assert.Equal(t, "YmFzZTY0", got.Contents[0].Parts[0].InlineData.Data)
	assert.Nil(t, got.Contents[0].Parts[0].FileData)
}

func TestOpenAIChatRequestToGeminiFileMediaRejectsOpenAIFilesID(t *testing.T) {
	info := &convmeta.Values{
		Options: &convmeta.Options{
			Gemini: convmeta.GeminiOptions{AllowRemoteFileURI: true},
		},
	}
	req := dto.GeneralOpenAIRequest{
		Messages: []dto.Message{{
			Role: "user",
			Content: []any{
				map[string]any{
					"type": "file",
					"file": map[string]any{"file_id": "file-6F2ksmvXxt4VdoqmHRw6kL"},
				},
			},
		}},
	}
	_, err := OpenAIChatRequestToGeminiGenerateContent(context.Background(), req, info)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "file_id")
	assert.Contains(t, err.Error(), "OpenAI Files API")
}

func TestOpenAIChatRequestToGeminiPrefersFileDataOverOpenAIFilesID(t *testing.T) {
	var downloaded string
	relaymedia.SetMediaResolver(relaymedia.MediaResolver{
		GetBase64Data: func(c context.Context, source types.FileSource, reason ...string) (string, string, error) {
			downloaded = source.GetIdentifier()
			return "cGRm", "application/pdf", nil
		},
	})
	info := &convmeta.Values{
		Options: &convmeta.Options{
			Gemini: convmeta.GeminiOptions{AllowRemoteFileURI: true},
		},
	}
	req := dto.GeneralOpenAIRequest{
		Messages: []dto.Message{{
			Role: "user",
			Content: []any{
				map[string]any{
					"type": "file",
					"file": map[string]any{
						"file_id":   "file-6F2ksmvXxt4VdoqmHRw6kL",
						"file_data": "data:application/pdf;base64,cGRm",
						"format":    "application/pdf",
					},
				},
			},
		}},
	}
	got, err := OpenAIChatRequestToGeminiGenerateContent(context.Background(), req, info)
	require.NoError(t, err)
	assert.NotContains(t, downloaded, "file-6F2ksmvXxt4VdoqmHRw6kL")
	assert.Contains(t, downloaded, "data:application/pdf;base64,cGRm")
	require.NotNil(t, got.Contents[0].Parts[0].InlineData)
	assert.Equal(t, "application/pdf", got.Contents[0].Parts[0].InlineData.MimeType)
	assert.Nil(t, got.Contents[0].Parts[0].FileData)
}

func TestOpenAIChatRequestToGeminiFileMediaRejectsEmptyFile(t *testing.T) {
	info := &convmeta.Values{Options: &convmeta.Options{}}
	req := dto.GeneralOpenAIRequest{
		Messages: []dto.Message{{
			Role: "user",
			Content: []any{
				map[string]any{
					"type": "file",
					"file": map[string]any{"filename": "a.mp4"},
				},
			},
		}},
	}
	_, err := OpenAIChatRequestToGeminiGenerateContent(t.Context(), req, info)
	require.ErrorIs(t, err, types.ErrInvalidMediaInput)
}

func TestOpenAIChatRequestToGeminiFileDataStillInlines(t *testing.T) {
	relaymedia.SetMediaResolver(relaymedia.MediaResolver{
		GetBase64Data: func(c context.Context, source types.FileSource, reason ...string) (string, string, error) {
			return "cGRm", "application/pdf", nil
		},
	})
	info := &convmeta.Values{Options: &convmeta.Options{}}
	req := dto.GeneralOpenAIRequest{
		Messages: []dto.Message{{
			Role: "user",
			Content: []any{
				map[string]any{
					"type": "file",
					"file": map[string]any{
						"filename":  "doc.pdf",
						"file_data": "data:application/pdf;base64,cGRm",
						"format":    "application/pdf",
					},
				},
			},
		}},
	}
	got, err := OpenAIChatRequestToGeminiGenerateContent(context.Background(), req, info)
	require.NoError(t, err)
	require.NotNil(t, got.Contents[0].Parts[0].InlineData)
	assert.Equal(t, "application/pdf", got.Contents[0].Parts[0].InlineData.MimeType)
}

func TestParseMessageFileMapKeepsVideoMetadata(t *testing.T) {
	raw := json.RawMessage(`{"start_offset":"1s","fps":2}`)
	mf := dto.ParseMessageFileMap(map[string]any{
		"file_id":        "https://example.com/a.mp4",
		"format":         "video/mp4",
		"detail":         "high",
		"mime_type":      "ignored-when-format-set",
		"video_metadata": raw,
	})
	require.NotNil(t, mf)
	assert.Equal(t, "https://example.com/a.mp4", mf.FileId)
	assert.Equal(t, "video/mp4", mf.Format)
	assert.Equal(t, "high", mf.Detail)
	assert.JSONEq(t, `{"start_offset":"1s","fps":2}`, string(mf.VideoMetadata))
}

func TestChatGeminiVideoParts(t *testing.T) {
	var req dto.GeneralOpenAIRequest
	require.NoError(t, kitutil.UnmarshalJsonStr(`{"model":"gemini-3-flash-preview","messages":[{"role":"user","content":[
 {"type":"file","file":{"file_id":"gs://cloud-samples-data/video/animals.mp4","format":"video/mp4","detail":"low","video_metadata":{"start_offset":"30s","end_offset":"35s","fps":4}}},
 {"type":"text","text":"Which animals?"},
 {"type":"file","file":{"file_id":"https://example.org/clip.webm?version=2","video_metadata":{"start_offset":"0s","end_offset":"2.5s","fps":0.5}}},
 {"type":"file","file":{"file_data":"YWJj","format":"video/mp4","video_metadata":{"fps":24}}},
 {"type":"video_url","video_url":"https://example.org/movie.mp4"},
 {"type":"video_url","video_url":"https://example.org/movie.mp4","video_metadata":{"fps":2}}
 ]}]}`, &req))
	relaymedia.SetMediaResolver(relaymedia.MediaResolver{GetBase64Data: func(_ context.Context, source types.FileSource, _ ...string) (string, string, error) {
		if src, ok := source.(*types.Base64Source); ok {
			return src.Base64Data, src.MimeType, nil
		}
		assert.Equal(t, "https://example.org/movie.mp4", source.(*types.URLSource).URL)
		return "ZGVm", "video/mp4", nil
	}})
	t.Cleanup(func() { relaymedia.SetMediaResolver(relaymedia.MediaResolver{}) })
	out, err := OpenAIChatRequestToGeminiGenerateContent(t.Context(), req, &convmeta.Values{Options: &convmeta.Options{Gemini: convmeta.GeminiOptions{AllowRemoteFileURI: true}}})
	require.NoError(t, err)
	require.Len(t, out.Contents, 1)
	parts := out.Contents[0].Parts
	require.Len(t, parts, 6)
	b, err := kitutil.Marshal(parts)
	require.NoError(t, err)
	assert.JSONEq(t, `[
 {"fileData":{"fileUri":"gs://cloud-samples-data/video/animals.mp4","mimeType":"video/mp4"},"mediaResolution":{"level":"MEDIA_RESOLUTION_LOW"},"videoMetadata":{"startOffset":"30s","endOffset":"35s","fps":4}},
 {"text":"Which animals?"},
 {"fileData":{"fileUri":"https://example.org/clip.webm?version=2","mimeType":"video/webm"},"videoMetadata":{"startOffset":"0s","endOffset":"2.5s","fps":0.5}},
 {"inlineData":{"data":"YWJj","mimeType":"video/mp4"},"videoMetadata":{"fps":24}},
 {"inlineData":{"data":"ZGVm","mimeType":"video/mp4"}},
 {"inlineData":{"data":"ZGVm","mimeType":"video/mp4"},"videoMetadata":{"fps":2}}
 ]`, string(b))
	meta, err := req.GetGeminiTokenCountMeta()
	require.NoError(t, err)
	files := meta.Files
	assert.Nil(t, req.Messages[0].ParseContent()[0].ToFileSource(), "other channels must not download file_id")
	require.Len(t, files, 5)
	for _, f := range files {
		assert.Equal(t, types.FileTypeVideo, f.FileType)
	}
}

func TestChatGeminiInvalidVideo(t *testing.T) {
	for _, item := range []string{
		`{"type":"file","file":{"file_id":"gs://bucket/a.mp4","videoMetadata":{"fps":4}}}`,
		`{"type":"file","file":{"file_id":"gs://bucket/a.mp4"},"video_metadata":{"fps":4}}`,
		`{"type":"video_url","video_url":"https://example.org/a.mp4","videoMetadata":{"fps":4}}`,
		`{"type":"file","file":{"file_id":"gs://bucket/a.mp4","video_metadata":{"endOffset":"1s"}}}`,
		`{"type":"file","file":{"file_id":"file-opaque"}}`,
		`{"type":"file","file":{"file_id":"gs://bucket/"}}`,
		`{"type":"file","file":{"file_id":"gs://bucket/a.mp4","detail":"tiny"}}`,
		`{"type":"file","file":{"file_id":"gs://bucket/a.mp4","video_metadata":{"fps":0}}}`,
		`{"type":"file","file":{"file_id":"gs://bucket/a.mp4","video_metadata":{"fps":24.1}}}`,
		`{"type":"file","file":{"file_id":"gs://bucket/a.mp4","video_metadata":{"fps":"1"}}}`,
		`{"type":"file","file":{"file_id":"gs://bucket/a.mp4","video_metadata":{"start_offset":"5s","end_offset":"5s"}}}`,
		`{"type":"file","file":{"file_id":"gs://bucket/a.mp4","video_metadata":{"start_offset":"-1s"}}}`,
		`{"type":"file","file":{"file_id":"gs://bucket/a.mp4","video_metadata":{"end_offset":"1m"}}}`,
		`{"type":"file","file":{"file_id":"gs://bucket/a.mp4","video_metadata":{"rate":2}}}`,
		`{"type":"video_url","video_url":""}`,
		`{"type":"video_url","video_url":"https://example.org/a.mp4","video_metadata":{"fps":-1}}`,
		`{"type":"file","file":{"file_id":"gs://bucket/a.mp4","video_metadata":{"startOffset":"1s","start_offset":"2s"}}}`,
		`{"type":"file","file":{"file_id":"gs://bucket/a.pdf","video_metadata":{"fps":1}}}`,
	} {
		var req dto.GeneralOpenAIRequest
		require.NoError(t, kitutil.UnmarshalJsonStr(`{"messages":[{"role":"user","content":[{"type":"text","text":"describe"},`+item+`]}]}`, &req))
		_, err := OpenAIChatRequestToGeminiGenerateContent(t.Context(), req, nil)
		assert.ErrorIs(t, err, types.ErrInvalidMediaInput, item)
	}
}
