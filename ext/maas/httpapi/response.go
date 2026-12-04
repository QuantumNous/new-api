package httpapi

import (
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/maas"
	"github.com/gin-gonic/gin"
)

const (
	cacheControlPrivateNoStore = "private, no-store"
	cacheControlNoStore        = "no-store"
	maxJSONBodyBytes           = 1 << 20 // 1 MiB
)

// Envelope is the unified MaaS HTTP response wrapper.
type Envelope struct {
	Success   bool   `json:"success"`
	Message   string `json:"message,omitempty"`
	Data      any    `json:"data,omitempty"`
	Code      string `json:"code,omitempty"`
	RequestID string `json:"request_id,omitempty"`
}

// PageResponse is the standard paginated list payload returned inside Envelope.Data.
type PageResponse[T any] struct {
	Items []T   `json:"items"`
	Total int64 `json:"total"`
	Page  int   `json:"page"`
	Size  int   `json:"size"`
}

func requestIDFromContext(c *gin.Context) string {
	if c == nil {
		return ""
	}
	if id := c.GetString(common.RequestIdKey); id != "" {
		return id
	}
	return strings.TrimSpace(c.GetHeader(common.RequestIdKey))
}

func setPrivateNoStore(c *gin.Context) {
	c.Header("Cache-Control", cacheControlPrivateNoStore)
	c.Header("Pragma", "no-cache")
}

func setNoStore(c *gin.Context) {
	c.Header("Cache-Control", cacheControlNoStore)
	c.Header("Pragma", "no-cache")
}

func writeSuccess(c *gin.Context, status int, data any) {
	c.JSON(status, Envelope{
		Success:   true,
		Data:      data,
		RequestID: requestIDFromContext(c),
	})
}

func writeErrorWithStatus(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, Envelope{
		Success:   false,
		Message:   message,
		Code:      code,
		RequestID: requestIDFromContext(c),
	})
}

func writeError(c *gin.Context, err error) {
	if err == nil {
		writeSuccess(c, http.StatusOK, nil)
		return
	}
	status := maas.HTTPStatus(err)
	code := maas.ErrorCode(err)
	msg := err.Error()
	if status >= http.StatusInternalServerError {
		common.SysError(common.LogText("maas httpapi error (status=%d code=%s request_id=%s): %v", status, code, requestIDFromContext(c), err))
		if status == http.StatusServiceUnavailable {
			msg = "service temporarily unavailable"
		} else {
			msg = "internal server error"
		}
	}
	writeErrorWithStatus(c, status, code, msg)
}

// RequireMaaSReady ensures the MaaS schema and DB are ready before handling requests.
// When not ready, it fails closed with HTTP 503 and code "maas_unavailable".
func RequireMaaSReady(readyFn func() bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if readyFn != nil && !readyFn() {
			setPrivateNoStore(c)
			writeErrorWithStatus(c, http.StatusServiceUnavailable, "maas_unavailable", maas.ErrMaaSUnavailable.Error())
			return
		}
		c.Next()
	}
}

// PrivateNoStoreMiddleware applies Cache-Control: private, no-store to control-plane responses.
func PrivateNoStoreMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		setPrivateNoStore(c)
		c.Next()
	}
}

// MaaSPrefixNotFoundHandler writes a JSON 404 response for unmatched paths under MaaS prefixes.
func MaaSPrefixNotFoundHandler(c *gin.Context) {
	setPrivateNoStore(c)
	writeErrorWithStatus(c, http.StatusNotFound, "not_found", "maas endpoint not found")
}

// MaaSPrefixNotFoundMiddleware intercepts unmatched requests under /maas/v1 and /api/maas/v1
// before any static/SPA fallback can serve HTML or redirect.
func MaaSPrefixNotFoundMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.FullPath() == "" && c.Request != nil && c.Request.URL != nil {
			path := c.Request.URL.Path
			if isMaaSPrefixPath(path) {
				MaaSPrefixNotFoundHandler(c)
				return
			}
		}
		c.Next()
	}
}

func isMaaSPrefixPath(path string) bool {
	return path == "/maas/v1" ||
		strings.HasPrefix(path, "/maas/v1/") ||
		path == "/api/maas/v1" ||
		strings.HasPrefix(path, "/api/maas/v1/")
}

func decodeJSONBody(c *gin.Context, dst any) error {
	if c.Request == nil || c.Request.Body == nil {
		return maas.ErrInvalidInput
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxJSONBodyBytes+1))
	if err != nil {
		return maas.ErrInvalidInput
	}
	if len(body) > maxJSONBodyBytes {
		return maas.ErrInvalidInput
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return maas.ErrInvalidInput
	}
	if err := common.Unmarshal(body, dst); err != nil {
		return maas.ErrInvalidInput
	}
	return nil
}

func parsePageQuery(c *gin.Context) (maas.PageRequest, error) {
	var req maas.PageRequest
	if rawPage := strings.TrimSpace(c.Query("page")); rawPage != "" {
		v, err := strconv.Atoi(rawPage)
		if err != nil || v <= 0 {
			return req, maas.ErrInvalidInput
		}
		req.Page = v
	}
	if rawSize := strings.TrimSpace(c.Query("size")); rawSize != "" {
		v, err := strconv.Atoi(rawSize)
		if err != nil || v <= 0 {
			return req, maas.ErrInvalidInput
		}
		req.Size = v
	}
	return req, nil
}

func parsePositiveIntParam(c *gin.Context, name string) (int, error) {
	raw := strings.TrimSpace(c.Param(name))
	if raw == "" {
		return 0, maas.ErrInvalidInput
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return 0, maas.ErrInvalidInput
	}
	return v, nil
}

func paginateSlice[T any](all []T, req maas.PageRequest) PageResponse[T] {
	page, size, offset := maas.NormalizePage(req)
	total := int64(len(all))
	if offset >= len(all) {
		return PageResponse[T]{
			Items: []T{},
			Total: total,
			Page:  page,
			Size:  size,
		}
	}
	end := min(offset+size, len(all))
	return PageResponse[T]{
		Items: all[offset:end],
		Total: total,
		Page:  page,
		Size:  size,
	}
}
