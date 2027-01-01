package router

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/gin-gonic/gin"
	"golang.org/x/net/http/httpguts"
)

// The envelope follows Yasin-cxh's proposal in #8209. Only the outer
// request authenticates. The inner request never enters the relay router.
type estimateEnvelope struct {
	Method        string            `json:"method"`
	Path          string            `json:"path"`
	Headers       http.Header       `json:"headers"`
	Body          common.RawMessage `json:"body"`
	BodyBase64    *string           `json:"body_base64"`
	targetHeaders estimateHeaders
}

// Separate declared pricing inputs from the HTTP defaults a target handler
// sees. Rules must never infer transport details from the wrapper.
type estimateHeaders struct {
	fixedLength, explicitAgent, explicitEncoding bool
	incomplete                                   bool
}

func (h estimateHeaders) available(key string) bool {
	key = strings.ToLower(strings.TrimSpace(key))
	switch key {
	case "content-length":
		return h.fixedLength
	case "user-agent":
		return h.explicitAgent
	case "accept-encoding":
		return h.explicitEncoding
	}
	return !excludedEstimateHeader(key)
}

func estimateCredentialHeader(key string) bool {
	switch key {
	case "authorization", "proxy-authorization", "api-key", "x-api-key", "x-goog-api-key", "mj-api-secret", "cookie":
		return true
	}
	return false
}

// excludedEstimateHeader receives a lowercase name. The same list guards
// both the inner request and expressions reading its headers at runtime.
func excludedEstimateHeader(key string) bool {
	switch key {
	case "host",
		"connection", "upgrade", "content-encoding", "transfer-encoding", "forwarded", "x-real-ip", "x-client-ip", "cf-connecting-ip", "true-client-ip":
		return true
	}
	return estimateCredentialHeader(key) || strings.HasPrefix(key, "x-forwarded-") || strings.HasPrefix(key, "sec-websocket-")
}

func (e *estimateEnvelope) request(outer *http.Request) (*http.Request, int) {
	target, err := url.ParseRequestURI(e.Path)
	if err != nil || !strings.HasPrefix(e.Path, "/") || target.IsAbs() || target.Host != "" ||
		path.Clean(target.Path) != strings.TrimSuffix(target.Path, "/") || strings.ContainsAny(e.Path, "#\\") ||
		strings.ContainsAny(target.Path, "\x00\r\n\\") {
		return nil, http.StatusBadRequest
	}
	// Veo clients may escape the action delimiter. Keep the entire prefix
	// literal so an encoded separator cannot change the matched route.
	if target.RawPath != "" {
		prefix, ok := strings.CutSuffix(target.Path, ":predictLongRunning")
		if e.Method != http.MethodPost || !ok ||
			(target.RawPath != prefix+"%3ApredictLongRunning" && target.RawPath != prefix+"%3apredictLongRunning") {
			return nil, http.StatusBadRequest
		}
	}
	if (e.Method != http.MethodPost && e.Method != http.MethodPut && e.Method != http.MethodPatch) ||
		(e.Method == http.MethodPost && strings.TrimSuffix(target.Path, "/") == requestEstimatePath) ||
		(e.Method == http.MethodPost && strings.HasPrefix(target.Path, "/v1beta/models/") && !strings.HasSuffix(target.Path, ":predictLongRunning")) {
		return nil, http.StatusUnprocessableEntity
	}
	query, err := url.ParseQuery(target.RawQuery)
	if err != nil || query.Has("key") || query.Has("access_token") {
		return nil, http.StatusBadRequest
	}
	if (len(e.Body) == 0) == (e.BodyBase64 == nil) {
		return nil, http.StatusBadRequest
	}
	body := []byte(e.Body)
	if e.BodyBase64 != nil {
		body, err = base64.StdEncoding.Strict().DecodeString(*e.BodyBase64)
		if err != nil || len(body) == 0 {
			return nil, http.StatusBadRequest
		}
	}
	if int64(len(body)) > middleware.RequestBodyLimitBytes() {
		return nil, http.StatusRequestEntityTooLarge
	}
	header := make(http.Header)
	seen := make(map[string]bool, len(e.Headers))
	var explicitLength, encoded, incomplete bool
	for name, values := range e.Headers {
		key := strings.ToLower(name)
		if !httpguts.ValidHeaderFieldName(name) || seen[key] {
			return nil, http.StatusBadRequest
		}
		seen[key] = true
		switch key {
		case "content-length":
			if len(values) != 1 {
				return nil, http.StatusBadRequest
			}
			if _, err := strconv.ParseUint(values[0], 10, 63); err != nil {
				return nil, http.StatusBadRequest
			}
			explicitLength = true
			continue
		case "content-encoding", "transfer-encoding":
			encoded = true
		}
		if excludedEstimateHeader(key) {
			// Gateway credentials are absent from the target handler on
			// submission too. Other excluded headers cannot be reproduced.
			if !estimateCredentialHeader(key) {
				incomplete = true
			}
			continue
		}
		for _, value := range values {
			if !httpguts.ValidHeaderFieldValue(value) {
				return nil, http.StatusBadRequest
			}
			header.Add(name, value)
		}
	}
	if len(header.Values("Content-Type")) > 1 {
		return nil, http.StatusBadRequest
	}
	if header.Get("Content-Type") == "" {
		header.Set("Content-Type", "application/json")
	}
	mediaType, params, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err != nil {
		return nil, http.StatusBadRequest
	}
	switch {
	case mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"):
		// Native routes accept JSON values such as batches. The target
		// decoder enforces its own schema, just as it does on submission.
	case mediaType == "multipart/form-data" || mediaType == "application/x-www-form-urlencoded":
		if e.BodyBase64 == nil || (mediaType == "multipart/form-data" && params["boundary"] == "") {
			return nil, http.StatusBadRequest
		}
	default:
		return nil, http.StatusUnsupportedMediaType
	}
	// Model normal HTTP delivery for native decoders. Pricing rules need
	// explicit confirmation of fixed-length transport. Never trust the supplied count.
	e.targetHeaders = estimateHeaders{
		fixedLength:      explicitLength && !encoded,
		explicitAgent:    len(header.Values("User-Agent")) > 0,
		explicitEncoding: len(header.Values("Accept-Encoding")) > 0,
		incomplete:       incomplete,
	}
	// A client commonly sets these automatically on both HTTP requests.
	// Never inherit authentication, proxy or arbitrary business headers.
	for _, name := range []string{"User-Agent", "Accept-Encoding"} {
		if !seen[strings.ToLower(name)] && outer.Header.Get(name) != "" {
			header.Set(name, outer.Header.Get(name))
		}
	}
	if !encoded {
		header.Set("Content-Length", strconv.Itoa(len(body)))
	}
	req := &http.Request{
		Method: e.Method, URL: target, RequestURI: target.RequestURI(), Header: header, Body: io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)), RemoteAddr: outer.RemoteAddr, Host: outer.Host, TLS: outer.TLS,
	}
	return req.WithContext(outer.Context()), 0
}

type estimateContextKey struct{}

type estimateContext struct {
	outer   *gin.Context
	quote   *controller.RequestEstimate
	pricing bool
	headers estimateHeaders
}

// Only the typed quote leaves the private router. Validation, plugin and
// distribution errors may contain channel diagnostics or provider responses.
func requestEstimateHandler() gin.HandlerFunc {
	routes := estimateRouter()
	return func(c *gin.Context) {
		var envelope estimateEnvelope
		if c.ContentType() != "application/json" {
			estimateError(c, http.StatusUnsupportedMediaType, false)
			return
		}
		// Only the decoded target needs reusable storage. Read the wrapper
		// once through the estimate route's post-decompression limit.
		defer c.Request.Body.Close()
		if err := common.DecodeJsonBody(c.Request.Body, &envelope); err != nil {
			status := http.StatusBadRequest
			if common.IsRequestBodyTooLargeError(err) {
				status = http.StatusRequestEntityTooLarge
			}
			estimateError(c, status, false)
			return
		}
		req, status := envelope.request(c.Request)
		if status != 0 {
			estimateError(c, status, false)
			return
		}
		state := &estimateContext{outer: c, headers: envelope.targetHeaders}
		req = req.WithContext(context.WithValue(req.Context(), estimateContextKey{}, state))
		writer := newGatedResponseWriter(c.Writer)
		routes.ServeHTTP(writer, req)
		if state.quote == nil || writer.pendingStatus >= 400 {
			estimateError(c, writer.pendingStatus, state.pricing)
			return
		}
		c.JSON(http.StatusOK, state.quote)
	}
}

func estimateError(c *gin.Context, status int, pricing bool) {
	key, code := i18n.MsgEstimatePricingFailed, "estimate_pricing_failed"
	switch status {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType:
		if !pricing {
			key, code = i18n.MsgEstimateInvalidRequest, "invalid_request"
		}
	case http.StatusUnprocessableEntity:
		key, code = i18n.MsgEstimateUnsupported, "estimate_unsupported"
	default:
		if status < 400 || status > 599 {
			status = http.StatusBadRequest
		}
	}
	c.AbortWithStatusJSON(status, gin.H{"error": gin.H{"type": "invalid_request_error", "code": code, "message": i18n.T(c, key)}})
}

// Register preparation and pricing only. Gin itself resolves static vs.
// parameterized routes and catch-alls, including /{plugin-key} aliases.
func estimateRouter() *gin.Engine {
	prepare := func(c *gin.Context) {
		state := c.Request.Context().Value(estimateContextKey{}).(*estimateContext)
		c.Keys = maps.Clone(state.outer.Keys)
		c.Set(common.KeyRequestBody, nil)
		common.SetContextKey(c, constant.ContextKeyRequestEstimate, true)
		// Affinity can select a group or rewrite parameters before pricing.
		common.SetContextKey(c, constant.ContextKeyEstimateHeaderAvailable, func(name string) bool {
			if state.headers.available(name) {
				return true
			}
			c.AbortWithStatus(http.StatusUnprocessableEntity)
			return false
		})
		defer func() {
			if c.Request.MultipartForm != nil {
				_ = c.Request.MultipartForm.RemoveAll()
			}
		}()
		c.Next()
	}
	quote := func(c *gin.Context) {
		state := c.Request.Context().Value(estimateContextKey{}).(*estimateContext)
		state.pricing = true
		result, status := controller.EstimateRequest(c, state.headers.available)
		state.quote = result
		c.Status(status)
	}
	engine := gin.New()
	engine.RedirectTrailingSlash = false
	host := engine.Group("", prepare, middleware.BodyStorageCleanup())
	for _, target := range []string{"/v1/images/generations", "/v1/images/edits", "/v1/videos"} {
		host.POST(target, middleware.RouteTaskPluginEndpoint(), requireEstimateTaskHeaders, middleware.PrepareTaskPluginEndpoint(), middleware.Distribute(), quote)
	}
	host.POST("/v1/video/generations", middleware.PinTaskPluginEndpoint(), requireEstimateTaskHeaders, middleware.PrepareTaskPluginEndpoint(), middleware.Distribute(), quote)
	host.POST("/v1/tasks/:key", requireEstimateTaskHeaders, middleware.PrepareTaskPluginSubmit(), middleware.Distribute(), quote)
	// Preserve the two independent route trees used in production. In
	// particular a native /v1/tasks/:s2/... must not conflict with /:key.
	var mu sync.Mutex
	var cached *jsplugin.RoutingGeneration
	var native *gin.Engine
	nativeRouter := func(generation *jsplugin.RoutingGeneration) *gin.Engine {
		mu.Lock()
		defer mu.Unlock()
		if cached != generation {
			native = nativeEstimateRouter(generation, prepare, quote)
			cached = generation
		}
		return native
	}
	engine.NoRoute(func(c *gin.Context) {
		generation := jsplugin.DefaultRegistry.Generation()
		if generation == nil || generation.RuntimeHandler() == nil {
			c.AbortWithStatus(http.StatusUnprocessableEntity)
			return
		}
		nativeRouter(generation).ServeHTTP(c.Writer, c.Request)
	})
	return engine
}

// Task handlers can inspect the entire header map during decoding. If we had
// to discard transport headers, stop before decoding. Ordinary images only
// need the individual headers their pricing and routing rules actually read.
func requireEstimateTaskHeaders(c *gin.Context) {
	state := c.Request.Context().Value(estimateContextKey{}).(*estimateContext)
	if !state.headers.incomplete {
		return
	}
	_, pinned := c.Get(jsplugin.ContextKeyPinnedEndpoint)
	if !pinned && c.Request.Method == http.MethodPost && (c.Request.URL.Path == "/v1/images/generations" || c.Request.URL.Path == "/v1/images/edits") {
		return
	}
	c.AbortWithStatus(http.StatusUnprocessableEntity)
}

func nativeEstimateRouter(generation *jsplugin.RoutingGeneration, prepare, quote gin.HandlerFunc) *gin.Engine {
	engine := gin.New()
	engine.RedirectTrailingSlash = false
	engine.NoRoute(func(c *gin.Context) { c.AbortWithStatus(http.StatusUnprocessableEntity) })
	native := engine.Group("", prepare, middleware.BodyStorageCleanup(), requireEstimateTaskHeaders)
	for _, group := range generation.RouteGroups() {
		first := group.Bindings[0]
		submit := slices.ContainsFunc(group.Bindings, func(b jsplugin.RouteBinding) bool {
			return b.Route.Type == jsplugin.RouteTypeSubmit || b.Route.Type == jsplugin.RouteTypeDynamic
		})
		native.Handle(group.Method, group.GinPath, func(c *gin.Context) {
			if !submit {
				c.AbortWithStatus(http.StatusUnprocessableEntity)
				return
			}
			c.Set(jsplugin.ContextKeyPinnedRoute, jsplugin.PinnedRoute{
				Generation: generation, Plugin: first.Plugin, Route: first.Route, Candidates: group.Bindings,
			})
		}, middleware.PrepareTaskPluginRoute(), middleware.Distribute(), quote)
	}
	return engine
}
