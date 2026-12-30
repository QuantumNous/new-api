package gemini

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/relaykit/dto"
	relaymedia "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/media"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
)

var videoMetadataKeyAliases = map[string]string{
	"start_offset": "startOffset",
	"end_offset":   "endOffset",
	"startOffset":  "startOffset",
	"endOffset":    "endOffset",
	"fps":          "fps",
}

// BuildGeminiPartFromOpenAIFile converts a Chat Completions type:file object into
// a Gemini part. Prefer file_data when present so an OpenAI Files API id
// (file-xxx) paired with inline bytes does not send the id to the media
// resolver. URI-shaped file_id values may be forwarded as fileData.fileUri when
// allowRemoteFileURI is true (Vertex); otherwise http(s) sources are downloaded
// into inlineData. Bare OpenAI Files API ids without file_data are rejected.
func BuildGeminiPartFromOpenAIFile(ctx context.Context, file *dto.MessageFile, allowRemoteFileURI bool, model string) (dto.GeminiPart, error) {
	if file == nil {
		return dto.GeminiPart{}, fmt.Errorf("%w: file requires file_id or file_data", types.ErrInvalidMediaInput)
	}

	passed := strings.TrimSpace(file.FileData)
	if passed == "" {
		passed = strings.TrimSpace(file.FileId)
	}
	if passed == "" {
		return dto.GeminiPart{}, fmt.Errorf("%w: file requires file_id or file_data", types.ErrInvalidMediaInput)
	}

	if strings.TrimSpace(file.FileData) == "" && !dto.IsRemoteMediaURI(passed) {
		return dto.GeminiPart{}, fmt.Errorf("%w: resolve file_id (OpenAI Files API id) to file_data or a media URI before Gemini conversion", types.ErrInvalidMediaInput)
	}
	if dto.IsRemoteMediaURI(passed) {
		uri, err := url.Parse(passed)
		if err != nil || uri.Hostname() == "" || uri.User != nil || (uri.Scheme == "gs" && len(uri.Path) < 2) {
			return dto.GeminiPart{}, fmt.Errorf("%w: invalid media URI", types.ErrInvalidMediaInput)
		}
	}
	resolution, err := mediaResolutionFromDetail(file.Detail)
	if err != nil {
		return dto.GeminiPart{}, fmt.Errorf("%w: %v", types.ErrInvalidMediaInput, err)
	}
	if len(resolution) > 0 && (strings.HasPrefix(model, "gemini-2") || strings.HasPrefix(model, "gemini-1")) {
		return dto.GeminiPart{}, fmt.Errorf("%w: this Gemini model does not support per-part media resolution", types.ErrInvalidMediaInput)
	}
	metadata, err := normalizeVideoMetadata(file.VideoMetadata)
	if err != nil {
		return dto.GeminiPart{}, fmt.Errorf("%w: %v", types.ErrInvalidMediaInput, err)
	}

	mimeType := strings.TrimSpace(file.Format)
	if mimeType == "" {
		mimeType = mimeTypeFromMediaRef(passed)
	}
	mimeType = strings.ToLower(mimeType)

	remote := strings.HasPrefix(passed, "gs://") || isGeminiFilesAPIURL(passed) ||
		(allowRemoteFileURI && strings.HasPrefix(passed, "https://") && mimeType != "")
	var data string
	if !remote {
		source := types.NewFileSourceFromData(passed, mimeType)
		var resolvedMIME string
		data, resolvedMIME, err = relaymedia.ResolveBase64Data(ctx, source, "formatting file for Gemini")
		if err != nil {
			return dto.GeminiPart{}, fmt.Errorf("get file data for Gemini: %w", err)
		}
		if mimeType == "" || (file.Format == "" && resolvedMIME != "" && strings.HasPrefix(resolvedMIME, "video/")) {
			mimeType = strings.ToLower(resolvedMIME)
		}
	}
	if mimeType == "" {
		return dto.GeminiPart{}, fmt.Errorf("%w: cannot infer file MIME type; set format", types.ErrInvalidMediaInput)
	}
	if !IsSupportedMimeType(mimeType) {
		return dto.GeminiPart{}, fmt.Errorf("%w: MIME type %q is not supported by Gemini", types.ErrInvalidMediaInput, mimeType)
	}
	if len(metadata) > 0 && !strings.HasPrefix(mimeType, "video/") {
		return dto.GeminiPart{}, fmt.Errorf("%w: video_metadata requires a video", types.ErrInvalidMediaInput)
	}
	part := dto.GeminiPart{}
	if remote {
		part.FileData = &dto.GeminiFileData{MimeType: mimeType, FileUri: passed}
	} else {
		part.InlineData = &dto.GeminiInlineData{MimeType: mimeType, Data: data}
	}
	part.MediaResolution = resolution
	part.VideoMetadata = metadata
	return part, nil
}

func isGeminiFilesAPIURL(s string) bool {
	if !strings.HasPrefix(s, "https://") {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && strings.EqualFold(u.Hostname(), "generativelanguage.googleapis.com") && strings.Contains(u.Path, "/files/")
}

func mimeTypeFromMediaRef(ref string) string {
	ref = strings.TrimSpace(ref)
	if strings.HasPrefix(ref, "data:") {
		header, _, ok := strings.Cut(ref, ";")
		if !ok {
			header, _, _ = strings.Cut(ref, ",")
		}
		if mime, ok := strings.CutPrefix(header, "data:"); ok {
			return strings.ToLower(strings.TrimSpace(mime))
		}
		return ""
	}
	pathName := ref
	if u, err := url.Parse(ref); err == nil && u.Path != "" {
		pathName = u.Path
	}
	ext := strings.ToLower(path.Ext(pathName))
	switch ext {
	case ".webm":
		return "video/webm"
	case ".mp4":
		return "video/mp4"
	case ".mov":
		return "video/mov"
	case ".mpeg", ".mpg":
		return "video/mpeg"
	case ".avi":
		return "video/avi"
	case ".wmv":
		return "video/wmv"
	case ".flv":
		return "video/flv"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".heic":
		return "image/heic"
	case ".heif":
		return "image/heif"
	case ".mp3":
		return "audio/mp3"
	case ".wav":
		return "audio/wav"
	case ".pdf":
		return "application/pdf"
	case ".txt":
		return "text/plain"
	default:
		return ""
	}
}

func mediaResolutionFromDetail(detail string) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(detail)) {
	case "":
		return nil, nil
	case "high":
		return kitutil.Marshal(map[string]string{"level": "MEDIA_RESOLUTION_HIGH"})
	case "low":
		return kitutil.Marshal(map[string]string{"level": "MEDIA_RESOLUTION_LOW"})
	case "medium":
		return kitutil.Marshal(map[string]string{"level": "MEDIA_RESOLUTION_MEDIUM"})
	case "auto":
		return nil, nil
	default:
		return nil, fmt.Errorf("messages[].content[].file.detail %q is not supported; use high, low, medium, or auto", detail)
	}
}

var videoOffset = regexp.MustCompile(`^[0-9]+(\.[0-9]{1,9})?s$`)

func normalizeVideoMetadata(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var incoming map[string]any
	if err := kitutil.Unmarshal(raw, &incoming); err != nil {
		return nil, fmt.Errorf("messages[].content[].file.video_metadata must be an object: %w", err)
	}
	if len(incoming) == 0 {
		return nil, nil
	}
	out := make(map[string]any, len(incoming))
	var start, end time.Duration
	for key, value := range incoming {
		canonical, ok := videoMetadataKeyAliases[key]
		if !ok {
			return nil, fmt.Errorf("unsupported video_metadata field")
		}
		if _, exists := out[canonical]; exists {
			return nil, fmt.Errorf("duplicate video_metadata.%s", canonical)
		}
		if canonical == "fps" {
			fps, ok := value.(float64)
			if !ok || fps <= 0 || fps > 24 {
				return nil, fmt.Errorf("video_metadata.fps must be greater than 0 and at most 24")
			}
		} else {
			offset, ok := value.(string)
			if !ok || !videoOffset.MatchString(offset) {
				return nil, fmt.Errorf("video_metadata.%s must be a non-negative duration in seconds", key)
			}
			d, err := time.ParseDuration(offset)
			if err != nil {
				return nil, fmt.Errorf("invalid video_metadata.%s", key)
			}
			if canonical == "startOffset" {
				start = d
			} else {
				end = d
			}
		}
		out[canonical] = value
	}
	if _, ok := out["endOffset"]; ok && end <= start {
		return nil, fmt.Errorf("video_metadata.end_offset must exceed start_offset")
	}
	return kitutil.Marshal(out)
}
