package oaichat

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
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

	got, err := OpenAIChatRequestToGeminiGenerateContent(context.Background(), req, nil)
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
	got, err := OpenAIChatRequestToGeminiGenerateContent(context.Background(), req, nil)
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
	got, err := OpenAIChatRequestToGeminiGenerateContent(context.Background(), req, nil)
	require.NoError(t, err)
	require.NotNil(t, got.Contents[0].Parts[0].FileData)
	assert.Equal(t, "gs://bucket/video.mp4", got.Contents[0].Parts[0].FileData.FileUri)
}

func TestChatGeminiRemoteFileIDNeverDownloads(t *testing.T) {
	relaymedia.SetMediaResolver(relaymedia.MediaResolver{
		GetBase64Data: func(context.Context, types.FileSource, ...string) (string, string, error) {
			t.Fatal("file_id must not go through the media resolver")
			return "", "", nil
		},
	})
	t.Cleanup(func() { relaymedia.SetMediaResolver(relaymedia.MediaResolver{}) })
	for _, tc := range []struct{ uri, format, mime string }{
		{"http://cdn.example.com/movie.mp4", "", "video/mp4"},
		{"http://cdn.example.com/clip", "", ""},
		{"https://cdn.example.com/clip?signature=sample", "", ""},
		{"https://cdn.example.com?name=movie.mp4", "", ""},
		{"https://cdn.example.com/clip.mp4", "video/webm", "video/webm"},
		{"gs://bucket/clip", "", ""},
		{"https://generativelanguage.googleapis.com/v1beta/files/abc", "", ""},
	} {
		req := dto.GeneralOpenAIRequest{Messages: []dto.Message{{Role: "user", Content: []any{
			map[string]any{"type": "file", "file": map[string]any{"file_id": tc.uri, "format": tc.format, "video_metadata": map[string]any{"fps": 4}}},
		}}}}
		meta, err := req.GetGeminiTokenCountMeta()
		require.NoError(t, err)
		require.Len(t, meta.Files, 1)
		assert.Nil(t, meta.Files[0].Source)
		got, err := OpenAIChatRequestToGeminiGenerateContent(t.Context(), req, nil)
		require.NoError(t, err, tc.uri)
		require.Len(t, got.Contents, 1)
		require.Len(t, got.Contents[0].Parts, 1)
		part := got.Contents[0].Parts[0]
		assert.Nil(t, part.InlineData)
		assert.Equal(t, &dto.GeminiFileData{FileUri: tc.uri, MimeType: tc.mime}, part.FileData)
		assert.JSONEq(t, `{"fps":4}`, string(part.VideoMetadata))
		if tc.mime == "" {
			data, err := kitutil.Marshal(part.FileData)
			require.NoError(t, err)
			assert.NotContains(t, string(data), "mimeType")
		}
	}
}

func TestOpenAIChatRequestToGeminiFileMediaRejectsOpenAIFilesID(t *testing.T) {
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
	_, err := OpenAIChatRequestToGeminiGenerateContent(context.Background(), req, nil)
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
	got, err := OpenAIChatRequestToGeminiGenerateContent(context.Background(), req, nil)
	require.NoError(t, err)
	assert.NotContains(t, downloaded, "file-6F2ksmvXxt4VdoqmHRw6kL")
	assert.Contains(t, downloaded, "data:application/pdf;base64,cGRm")
	require.NotNil(t, got.Contents[0].Parts[0].InlineData)
	assert.Equal(t, "application/pdf", got.Contents[0].Parts[0].InlineData.MimeType)
	assert.Nil(t, got.Contents[0].Parts[0].FileData)
}

func TestOpenAIChatRequestToGeminiFileMediaRejectsEmptyFile(t *testing.T) {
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
	_, err := OpenAIChatRequestToGeminiGenerateContent(t.Context(), req, nil)
	require.ErrorIs(t, err, types.ErrInvalidMediaInput)
}

func TestOpenAIChatRequestToGeminiFileDataStillInlines(t *testing.T) {
	relaymedia.SetMediaResolver(relaymedia.MediaResolver{
		GetBase64Data: func(c context.Context, source types.FileSource, reason ...string) (string, string, error) {
			return "cGRm", "application/pdf", nil
		},
	})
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
	got, err := OpenAIChatRequestToGeminiGenerateContent(context.Background(), req, nil)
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

func TestChatGeminiFileDataURLStaysInline(t *testing.T) {
	var req dto.GeneralOpenAIRequest
	require.NoError(t, kitutil.UnmarshalJsonStr(`{"messages":[{"role":"user","content":[
		{"type":"file","file":{"filename":"clip.mp4","file_data":"https://example.org/clip.mp4"}},
		{"type":"file","file":{"filename":"clip.mp4","file_id":"","file_data":"https://example.org/clip.mp4"}},
		{"type":"file","file":{"file_data":"https://example.org/ignored.mp4"}},
		{"type":"file","file":{"file_id":"gs://bucket/clip.mp4","filename":"clip.mp4","file_data":"https://example.org/ignored.mp4"}}
	]}]}`, &req))
	meta, err := req.GetGeminiTokenCountMeta()
	require.NoError(t, err)
	require.Len(t, meta.Files, 3)
	assert.Nil(t, meta.Files[2].Source)
	assert.Equal(t, meta.Files[0].Source, meta.Files[1].Source)
	require.NotNil(t, meta.Files[0].Source)
	assert.Equal(t, "https://example.org/clip.mp4", meta.Files[0].Source.GetIdentifier())
	relaymedia.SetMediaResolver(relaymedia.MediaResolver{GetBase64Data: func(_ context.Context, source types.FileSource, _ ...string) (string, string, error) {
		assert.Equal(t, "https://example.org/clip.mp4", source.GetIdentifier())
		return "YWJj", "video/webm", nil
	}})
	t.Cleanup(func() { relaymedia.SetMediaResolver(relaymedia.MediaResolver{}) })
	out, err := OpenAIChatRequestToGeminiGenerateContent(t.Context(), req, nil)
	require.NoError(t, err)
	require.Len(t, out.Contents, 1)
	require.Len(t, out.Contents[0].Parts, 3)
	assert.Equal(t, &dto.GeminiFileData{FileUri: "gs://bucket/clip.mp4", MimeType: "video/mp4"}, out.Contents[0].Parts[2].FileData)
	part := out.Contents[0].Parts[0]
	assert.Equal(t, part, out.Contents[0].Parts[1])
	assert.Nil(t, part.FileData)
	assert.Equal(t, &dto.GeminiInlineData{Data: "YWJj", MimeType: "video/webm"}, part.InlineData)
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
	out, err := OpenAIChatRequestToGeminiGenerateContent(t.Context(), req, nil)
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
	assert.IsType(t, &types.URLSource{}, files[3].Source)
	assert.IsType(t, &types.URLSource{}, files[4].Source)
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

func TestChatGeminiFilePathAndRequestResolution(t *testing.T) {
	var req dto.GeneralOpenAIRequest
	require.NoError(t, kitutil.UnmarshalJsonStr(`{"model":"gemini-2.5-flash","messages":[{"role":"user","content":[
 {"type":"file","file":{"file_id":"https://cdn.example.org/report.pdf?name=clip.mp4","detail":"low"}},
 {"type":"file","file":{"file_id":"gs://bucket/movie.mp4","detail":"low"}}
 ]}]}`, &req))
	meta, err := req.GetGeminiTokenCountMeta()
	require.NoError(t, err)
	require.Len(t, meta.Files, 2)
	assert.Equal(t, types.FileTypeFile, meta.Files[0].FileType)
	assert.Equal(t, types.FileTypeVideo, meta.Files[1].FileType)
	got, err := OpenAIChatRequestToGeminiGenerateContent(t.Context(), req, nil)
	require.NoError(t, err)
	assert.Equal(t, dto.MediaResolution("MEDIA_RESOLUTION_LOW"), got.GenerationConfig.MediaResolution)
	require.Len(t, got.Contents, 1)
	require.Len(t, got.Contents[0].Parts, 2)
	assert.Equal(t, "application/pdf", got.Contents[0].Parts[0].FileData.MimeType)
	for _, part := range got.Contents[0].Parts {
		assert.Empty(t, part.MediaResolution)
	}
	req.Messages = append(req.Messages, dto.Message{Role: "user", Content: []any{map[string]any{"type": "file", "file": map[string]any{"file_id": "gs://bucket/other.mp4", "detail": "high"}}}})
	_, err = OpenAIChatRequestToGeminiGenerateContent(t.Context(), req, nil)
	require.ErrorIs(t, err, types.ErrInvalidMediaInput)
	req.Model = "gemini-3-flash-preview"
	_, err = OpenAIChatRequestToGeminiGenerateContent(t.Context(), req, nil)
	require.NoError(t, err)
}
