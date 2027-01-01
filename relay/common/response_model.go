package common

import (
	"net/http"
	"strings"
)

// ResponseModel records upstream declarations before response conversion. It is
// diagnostic only: it must never change routing, pricing, or downstream output.
// Only the three names are stored; whether they disagree is computed on demand
// so every consumer applies the current comparison rule to old rows as well.
type ResponseModel struct {
	RequestedModel string `json:"requested_model"`
	UpstreamModel  string `json:"upstream_model"`
	ReturnedModel  string `json:"returned_model"`
}

// matches reports whether an upstream declaration is compatible with the
// requested or upstream model: equal ignoring case, a dated or variant name
// that extends it, or the same name behind a provider path such as
// "deepseek/deepseek-v4.1-flash".
func (r *ResponseModel) matches(model string) bool {
	returned := strings.ToLower(model)
	for _, expected := range []string{r.RequestedModel, r.UpstreamModel} {
		expected = strings.ToLower(expected)
		if expected != "" && (strings.HasPrefix(returned, expected) || strings.HasSuffix(returned, expected)) {
			return true
		}
	}
	return false
}

// Mismatch reports whether the retained upstream declaration disagrees with
// both the requested and upstream models.
func (r *ResponseModel) Mismatch() bool {
	return r != nil && r.ReturnedModel != "" && !r.matches(r.ReturnedModel)
}

// ObserveResponseModel retains the first differing model for inspection, with
// mismatches taking priority over provider-path, prefix, or case-only
// differences. A later matching or empty event cannot erase it. Only observe
// upstream declarations, never models synthesized by a response converter.
func (info *RelayInfo) ObserveResponseModel(model string) {
	if info == nil || strings.TrimSpace(model) == "" {
		return
	}
	if info.ResponseModel == nil {
		info.ResponseModel = &ResponseModel{
			RequestedModel: info.OriginModelName,
			UpstreamModel:  info.GetUpstreamModelName(),
		}
	}
	observation := info.ResponseModel
	if observation.Mismatch() {
		return
	}
	if observation.matches(model) && observation.ReturnedModel != "" &&
		observation.ReturnedModel != observation.RequestedModel && observation.ReturnedModel != observation.UpstreamModel {
		return
	}
	observation.ReturnedModel = model
}

const maxResponseModelHeaderLen = 256

// upstreamResponseModelHeaders lists HTTP response headers that upstream
// gateways and routers use to declare the concrete model that answered a
// request, especially for endpoints whose response bodies carry no model field
// (such as /v1/audio/transcriptions, /v1/audio/speech, or images).
var upstreamResponseModelHeaders = []string{
	"X-Magpie-Model",
	"X-Upstream-Model",
	"X-Model-Id",
	"X-Model",
}

// ObserveResponseModelFromHeader inspects upstream HTTP response headers for
// a declared model name. Later body-level observations still take precedence
// when they report a mismatch, while provider-qualified or header-only
// declarations (e.g. audio transcriptions) are retained.
func (info *RelayInfo) ObserveResponseModelFromHeader(header http.Header) {
	if info == nil || len(header) == 0 {
		return
	}
	for _, key := range upstreamResponseModelHeaders {
		model := strings.TrimSpace(header.Get(key))
		if model == "" || len(model) > maxResponseModelHeaderLen || strings.ContainsAny(model, "\r\n") {
			continue
		}
		info.ObserveResponseModel(model)
		return
	}
}
