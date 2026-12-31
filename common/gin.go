package common

import (
	"fmt"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/pkg/errors"

	"github.com/gin-gonic/gin"
	"golang.org/x/net/http/httpproxy"
)

const KeyRequestBody = "key_request_body"
const KeyBodyStorage = "key_body_storage"
const keyBodyReadError = "key_body_read_error"

var ErrRequestBodyTooLarge = errors.New("request body too large")

func IsRequestBodyTooLargeError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrRequestBodyTooLarge) {
		return true
	}
	var mbe *http.MaxBytesError
	return errors.As(err, &mbe)
}

// NormalizeRelayPath maps Playground relay paths (/pg/...) onto their canonical
// API path (/v1/...) for route matching while leaving other paths unchanged.
func NormalizeRelayPath(path string) string {
	if rest, ok := strings.CutPrefix(path, "/pg/"); ok {
		return "/v1/" + rest
	}
	return path
}

// RequestRelativeURL returns only the single-leading-slash escaped path and
// optional query string of an incoming request URL. It ignores scheme,
// userinfo, host, opaque data, and fragment so concatenating it onto a base
// URL or using it in a relative redirect cannot alter the target authority.
func RequestRelativeURL(u *url.URL) string {
	if u == nil {
		return "/"
	}
	path := "/" + strings.TrimLeft(u.EscapedPath(), "/")
	if u.ForceQuery || u.RawQuery != "" {
		return path + "?" + u.RawQuery
	}
	return path
}

// JoinBaseURLAndRequestPath appends a relative request path onto baseURL while
// guaranteeing that a non-empty suffix begins with "/" so it cannot alter
// baseURL's scheme, userinfo, or host.
func JoinBaseURLAndRequestPath(baseURL, requestPath string) string {
	if requestPath == "" {
		return baseURL
	}
	if !strings.HasPrefix(requestPath, "/") {
		requestPath = "/" + requestPath
	}
	return baseURL + requestPath
}

// IsValidModelPath reports whether model is a safe relative model path
// (single segment or slash-separated vendor/model segments) without empty
// segments, dot-segments, percent-encoding, URL delimiters, or control
// characters.
func IsValidModelPath(model string) bool {
	if model == "" {
		return false
	}
	for seg := range strings.SplitSeq(model, "/") {
		if seg == "" || seg == "." || strings.Contains(seg, "..") {
			return false
		}
		for _, r := range seg {
			if r <= 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) ||
				r == '\\' || r == ':' || r == '?' || r == '#' || r == '%' || r == ';' {
				return false
			}
		}
	}
	return true
}

// EncodeModelPath validates model with IsValidModelPath and returns a
// path-safe string with each slash-separated segment escaped via
// url.PathEscape.
func EncodeModelPath(model string) (string, bool) {
	if !IsValidModelPath(model) {
		return "", false
	}
	if !strings.Contains(model, "/") {
		return url.PathEscape(model), true
	}
	var b strings.Builder
	first := true
	for seg := range strings.SplitSeq(model, "/") {
		if !first {
			b.WriteByte('/')
		}
		first = false
		b.WriteString(url.PathEscape(seg))
	}
	return b.String(), true
}

func hasUnsafePathEncoding(u *url.URL) bool {
	for _, candidate := range []string{u.Path, u.RawPath, u.EscapedPath()} {
		if candidate == "" {
			continue
		}
		for _, r := range candidate {
			if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == '\\' {
				return true
			}
		}
		lower := strings.ToLower(candidate)
		for _, token := range []string{"%2f", "%2e", "%5c", "%3f", "%23", "%3a", "%3b", "%25"} {
			if strings.Contains(lower, token) {
				return true
			}
		}
	}
	return false
}

// ParseGeminiModelActionURL parses and validates a Gemini relay path of the
// form /v1beta/models/{model}:{action} or /v1/models/{model}:{action}.
// It accepts single-segment and slash-namespaced model identifiers (such as
// google/gemini-2.5-flash) while rejecting dot-segments, empty segments,
// backslashes, encoded delimiters/traversal sequences, control characters,
// and actions outside the explicit Gemini relay allowlist.
func ParseGeminiModelActionURL(u *url.URL) (version, model, action string, ok bool) {
	if u == nil || hasUnsafePathEncoding(u) {
		return "", "", "", false
	}

	var rest string
	if cut, found := strings.CutPrefix(u.Path, "/v1beta/models/"); found {
		version = "v1beta"
		rest = cut
	} else if cut, found := strings.CutPrefix(u.Path, "/v1/models/"); found {
		version = "v1"
		rest = cut
	} else {
		return "", "", "", false
	}

	model, action, found := strings.Cut(rest, ":")
	if !found || !IsValidModelPath(model) {
		return "", "", "", false
	}

	switch action {
	case "generateContent", "streamGenerateContent", "embedContent", "batchEmbedContents":
		return version, model, action, true
	default:
		return "", "", "", false
	}
}

// ParseEngineEmbeddingsModelURL parses and validates a legacy
// /v1/engines/{model}/embeddings path, requiring a single safe model segment.
func ParseEngineEmbeddingsModelURL(u *url.URL) (string, bool) {
	if u == nil || hasUnsafePathEncoding(u) {
		return "", false
	}
	rest, ok := strings.CutPrefix(u.Path, "/v1/engines/")
	if !ok {
		return "", false
	}
	model, ok := strings.CutSuffix(rest, "/embeddings")
	if !ok || strings.Contains(model, "/") || !IsValidModelPath(model) {
		return "", false
	}
	return model, true
}

func GetRequestBody(c *gin.Context) (io.Seeker, error) {
	// 首先检查是否有 BodyStorage 缓存
	if storage, exists := c.Get(KeyBodyStorage); exists && storage != nil {
		if bs, ok := storage.(BodyStorage); ok {
			if _, err := bs.Seek(0, io.SeekStart); err != nil {
				return nil, fmt.Errorf("failed to seek body storage: %w", err)
			}
			return bs, nil
		}
	}

	// 检查旧的缓存方式
	cached, exists := c.Get(KeyRequestBody)
	if exists && cached != nil {
		if b, ok := cached.([]byte); ok {
			bs, err := CreateBodyStorage(b)
			if err != nil {
				return nil, err
			}
			c.Set(KeyBodyStorage, bs)
			return bs, nil
		}
	}

	// A failed read has consumed and closed the body. Later readers get the
	// same error instead of "http: invalid Read on closed Body".
	if readErr, failed := c.Get(keyBodyReadError); failed {
		return nil, readErr.(error)
	}

	maxMB := constant.MaxRequestBodyMB
	if maxMB <= 0 {
		maxMB = 128 // 默认 128MB
	}
	maxBytes := int64(maxMB) << 20

	contentLength := c.Request.ContentLength

	// 使用新的存储系统
	storage, err := CreateBodyStorageFromReader(c.Request.Body, contentLength, maxBytes)
	_ = c.Request.Body.Close()

	if err != nil {
		if IsRequestBodyTooLargeError(err) {
			err = errors.Wrap(ErrRequestBodyTooLarge, fmt.Sprintf("request body exceeds %d MB", maxMB))
		}
		c.Set(keyBodyReadError, err)
		return nil, err
	}

	// 缓存存储对象
	c.Set(KeyBodyStorage, storage)

	return storage, nil
}

// GetBodyStorage 获取请求体存储对象（用于需要多次读取的场景）
func GetBodyStorage(c *gin.Context) (BodyStorage, error) {
	seeker, err := GetRequestBody(c)
	if err != nil {
		return nil, err
	}
	bs, ok := seeker.(BodyStorage)
	if !ok {
		return nil, errors.New("unexpected body storage type")
	}
	return bs, nil
}

// CleanupBodyStorage 清理请求体存储（应在请求结束时调用）
func CleanupBodyStorage(c *gin.Context) {
	if storage, exists := c.Get(KeyBodyStorage); exists && storage != nil {
		if bs, ok := storage.(BodyStorage); ok {
			bs.Close()
		}
		c.Set(KeyBodyStorage, nil)
	}
}

func UnmarshalBodyReusable(c *gin.Context, v any) error {
	return unmarshalBodyReusable(c, v, false)
}

// UnmarshalBodyReusableNoCopy borrows from immutable memory bodies and decodes
// disk bodies through a file reader. Clone the decoded request before applying
// per-attempt edits, including edits to raw JSON, so retries keep their input.
func UnmarshalBodyReusableNoCopy(c *gin.Context, v any) error {
	return unmarshalBodyReusable(c, v, true)
}

func unmarshalBodyReusable(c *gin.Context, v any, noCopy bool) error {
	storage, err := GetBodyStorage(c)
	if err != nil {
		return err
	}
	contentType := c.Request.Header.Get("Content-Type")

	switch {
	case strings.HasPrefix(contentType, "application/json"):
		if storage.IsDisk() {
			// Seek lets the decoder read large values through a bounded window.
			reader, readErr := storage.NewReader()
			if readErr != nil {
				return readErr
			}
			defer reader.Close()
			err = DecodeJsonBody(reader, v)
		} else {
			requestBody, readErr := storage.Bytes()
			if readErr != nil {
				return readErr
			}
			if noCopy {
				err = UnmarshalNoCopy(requestBody, v)
			} else {
				err = Unmarshal(requestBody, v)
			}
		}
	case strings.Contains(contentType, gin.MIMEPOSTForm):
		requestBody, readErr := storage.Bytes()
		if readErr != nil {
			return readErr
		}
		err = parseFormData(requestBody, v)
	case strings.Contains(contentType, gin.MIMEMultipartPOSTForm):
		err = parseMultipartFormData(c, v)
	}
	if err != nil {
		return err
	}
	// Reset request body
	if _, seekErr := storage.Seek(0, io.SeekStart); seekErr != nil {
		return seekErr
	}
	c.Request.Body = io.NopCloser(storage)
	return nil
}

func SetContextKey(c *gin.Context, key constant.ContextKey, value any) {
	c.Set(string(key), value)
}

func GetContextKey(c *gin.Context, key constant.ContextKey) (any, bool) {
	return c.Get(string(key))
}

func GetContextKeyString(c *gin.Context, key constant.ContextKey) string {
	return c.GetString(string(key))
}

// presetUpstreamHosts are the hosts, with any port, of the default base URLs
// new-api presets for channel types. They are public endpoints, so errors keep
// them readable. The port keeps a configured localhost upstream apart from the
// Ollama preset.
var presetUpstreamHosts = sync.OnceValue(func() map[string]struct{} {
	hosts := make(map[string]struct{}, len(constant.ChannelBaseURLs))
	for _, baseURL := range constant.ChannelBaseURLs {
		if parsed, err := url.Parse(baseURL); err == nil && parsed.Host != "" {
			hosts[strings.ToLower(parsed.Host)] = struct{}{}
		}
	}
	return hosts
})

// isPresetUpstreamHost reports whether address points at one of the preset
// default base URL hosts.
func isPresetUpstreamHost(address string) bool {
	rawURL := strings.TrimSpace(address)
	if !strings.Contains(rawURL, "://") {
		rawURL = "//" + rawURL
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	_, preset := presetUpstreamHosts()[strings.ToLower(parsed.Host)]
	return preset
}

// UpstreamAddresses returns the addresses masked in errors shown to users: the
// upstream the admin configured for the selected channel and the proxies its
// requests may go through. Preset default base URLs are public and stay
// readable. The origin actually requested only counts for a configured base
// URL or an Advanced Custom or provider plugin channel, whose routes may
// target absolute URLs; other adaptors build official endpoints themselves.
func UpstreamAddresses(c *gin.Context) []string {
	// A channel without its own proxy dials through the environment proxy.
	environmentProxy := httpproxy.FromEnvironment()
	candidates := []string{environmentProxy.HTTPProxy, environmentProxy.HTTPSProxy}
	if setting, ok := GetContextKeyType[dto.ChannelSettings](c, constant.ContextKeyChannelSetting); ok {
		candidates = append(candidates, setting.Proxy)
	}
	baseURL := strings.TrimSpace(GetContextKeyString(c, constant.ContextKeyChannelBaseUrl))
	candidates = append(candidates, baseURL)
	providerPlugin, _ := GetContextKey(c, constant.ContextKeyProviderPlugin)
	if GetContextKeyInt(c, constant.ContextKeyChannelType) == constant.ChannelTypeAdvancedCustom || providerPlugin != nil || (baseURL != "" && !isPresetUpstreamHost(baseURL)) {
		candidates = append(candidates, GetContextKeyString(c, constant.ContextKeyUpstreamRequestOrigin))
	}
	addresses := make([]string, 0, len(candidates))
	for _, address := range candidates {
		if strings.TrimSpace(address) != "" && !isPresetUpstreamHost(address) {
			addresses = append(addresses, address)
		}
	}
	return addresses
}

func GetContextKeyInt(c *gin.Context, key constant.ContextKey) int {
	return c.GetInt(string(key))
}

func GetContextKeyBool(c *gin.Context, key constant.ContextKey) bool {
	return c.GetBool(string(key))
}

func GetContextKeyStringSlice(c *gin.Context, key constant.ContextKey) []string {
	return c.GetStringSlice(string(key))
}

func GetContextKeyStringMap(c *gin.Context, key constant.ContextKey) map[string]any {
	return c.GetStringMap(string(key))
}

func GetContextKeyTime(c *gin.Context, key constant.ContextKey) time.Time {
	return c.GetTime(string(key))
}

func GetContextKeyType[T any](c *gin.Context, key constant.ContextKey) (T, bool) {
	if value, ok := c.Get(string(key)); ok {
		if v, ok := value.(T); ok {
			return v, true
		}
	}
	var t T
	return t, false
}

// ApiError responds with err's text. When err is or wraps a *Message, the
// response also carries message_key and message_params for the web console.
func ApiError(c *gin.Context, err error) {
	ApiErrorStatus(c, http.StatusOK, err)
}

// ApiErrorStatus is ApiError with another HTTP status. fields adds response
// fields such as a stable error code or data.
func ApiErrorStatus(c *gin.Context, status int, err error, fields ...gin.H) {
	err = PublicError(err)
	body := gin.H{
		"success": false,
		"message": err.Error(),
	}
	var message *Message
	if errors.As(err, &message) {
		maps.Copy(body, message.Fields())
	}
	for _, extra := range fields {
		maps.Copy(body, extra)
	}
	c.JSON(status, body)
}

// ApiErrorT responds with a web console message; key is the English source
// text, which the web console translates with params.
func ApiErrorT(c *gin.Context, key string, params ...map[string]any) {
	ApiError(c, NewMessage(key, params...))
}

// ApiSuccessT is the success counterpart of ApiErrorT.
func ApiSuccessT(c *gin.Context, key string, data any, params ...map[string]any) {
	message := NewMessage(key, params...)
	body := gin.H{
		"success": true,
		"message": message.Error(),
		"data":    data,
	}
	maps.Copy(body, message.Fields())
	c.JSON(http.StatusOK, body)
}

func ApiErrorMsg(c *gin.Context, msg string) {
	ApiError(c, errors.New(msg))
}

func ApiSuccess(c *gin.Context, data any) {
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    data,
	})
}

// ApiErrorI18n returns a translated error message based on the user's language preference
// key is the i18n message key, args is optional template data
func ApiErrorI18n(c *gin.Context, key string, args ...map[string]any) {
	msg := TranslateMessage(c, key, args...)
	c.JSON(http.StatusOK, gin.H{
		"success": false,
		"message": msg,
	})
}

// ApiSuccessI18n returns a translated success message based on the user's language preference
func ApiSuccessI18n(c *gin.Context, key string, data any, args ...map[string]any) {
	msg := TranslateMessage(c, key, args...)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": msg,
		"data":    data,
	})
}

// TranslateMessage is a helper function that calls i18n.T
// This function is defined here to avoid circular imports
// The actual implementation will be set during init
var TranslateMessage func(c *gin.Context, key string, args ...map[string]any) string

func init() {
	// Default implementation that returns the key as-is
	// This will be replaced by i18n.T during i18n initialization
	TranslateMessage = func(c *gin.Context, key string, args ...map[string]any) string {
		c.Header("X-Translate-id", "d5e7afdfc7f03414b941f9c1e7096be9966510e7")
		return key
	}
}

func ParseMultipartFormReusable(c *gin.Context) (*multipart.Form, error) {
	storage, err := GetBodyStorage(c)
	if err != nil {
		return nil, err
	}
	// Use the original Content-Type saved on first call to avoid boundary
	// mismatch when callers overwrite c.Request.Header after multipart rebuild.
	var contentType string
	if saved, ok := c.Get("_original_multipart_ct"); ok {
		contentType = saved.(string)
	} else {
		contentType = c.Request.Header.Get("Content-Type")
		c.Set("_original_multipart_ct", contentType)
	}
	boundary, err := parseBoundary(contentType)
	if err != nil {
		return nil, err
	}

	body, err := storage.NewReader()
	if err != nil {
		return nil, err
	}
	defer body.Close()
	reader := multipart.NewReader(body, boundary)
	form, err := reader.ReadForm(multipartMemoryLimit())
	if err != nil {
		return nil, err
	}

	// Reset request body
	if _, seekErr := storage.Seek(0, io.SeekStart); seekErr != nil {
		_ = form.RemoveAll()
		return nil, seekErr
	}
	c.Request.Body = io.NopCloser(storage)
	return form, nil
}

func processFormMap(formMap map[string]any, v any) error {
	jsonData, err := Marshal(formMap)
	if err != nil {
		return err
	}

	err = Unmarshal(jsonData, v)
	if err != nil {
		return err
	}

	return nil
}

func parseFormData(data []byte, v any) error {
	values, err := url.ParseQuery(string(data))
	if err != nil {
		return err
	}
	formMap := make(map[string]any)
	for key, vals := range values {
		if len(vals) == 1 {
			formMap[key] = vals[0]
		} else {
			formMap[key] = vals
		}
	}

	return processFormMap(formMap, v)
}

func parseMultipartFormData(c *gin.Context, v any) error {
	form, err := ParseMultipartFormReusable(c)
	if err != nil {
		if errors.Is(err, errBoundaryNotFound) {
			storage, err := GetBodyStorage(c)
			if err != nil {
				return err
			}
			reader, err := storage.NewReader()
			if err != nil {
				return err
			}
			defer reader.Close()
			return DecodeJsonBody(reader, v)
		}
		return err
	}
	defer form.RemoveAll()
	formMap := make(map[string]any)
	for key, vals := range form.Value {
		if len(vals) == 1 {
			formMap[key] = vals[0]
		} else {
			formMap[key] = vals
		}
	}

	return processFormMap(formMap, v)
}

var errBoundaryNotFound = errors.New("multipart boundary not found")

// parseBoundary extracts the multipart boundary from the Content-Type header using mime.ParseMediaType
func parseBoundary(contentType string) (string, error) {
	if contentType == "" {
		return "", errBoundaryNotFound
	}
	// Boundary-UUID / boundary-------xxxxxx
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return "", err
	}
	boundary, ok := params["boundary"]
	if !ok || boundary == "" {
		return "", errBoundaryNotFound
	}
	return boundary, nil
}

// multipartMemoryLimit returns the configured multipart memory limit in bytes
func multipartMemoryLimit() int64 {
	limitMB := constant.MaxFileDownloadMB
	if limitMB <= 0 {
		limitMB = 32
	}
	return int64(limitMB) << 20
}
