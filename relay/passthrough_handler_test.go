package relay

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
)

func ginTestContext(contentType string) (*gin.Context, *httptest.ResponseRecorder) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/file_parse", strings.NewReader(""))
	if contentType != "" {
		c.Request.Header.Set("Content-Type", contentType)
	}
	return c, recorder
}

func TestBuildPassthroughURL(t *testing.T) {
	cases := []struct {
		name  string
		base  string
		path  string
		query string
		want  string
	}{
		{
			name: "host without version suffix",
			base: "https://api.playground.ai.gcable.cc",
			path: "/v1/systemone",
			want: "https://api.playground.ai.gcable.cc/v1/systemone",
		},
		{
			name: "host with trailing slash",
			base: "https://api.playground.ai.gcable.cc/",
			path: "/v1/systemone",
			want: "https://api.playground.ai.gcable.cc/v1/systemone",
		},
		{
			name: "base already carries /v1",
			base: "https://api.playground.ai.gcable.cc/v1",
			path: "/v1/systemone",
			want: "https://api.playground.ai.gcable.cc/v1/systemone",
		},
		{
			name: "base with /v1 for file_parse",
			base: "https://api.playground.ai.gcable.cc/v1",
			path: "/v1/file_parse",
			want: "https://api.playground.ai.gcable.cc/v1/file_parse",
		},
		{
			name: "local mineru container",
			base: "http://mineru-api:8000",
			path: "/v1/file_parse",
			want: "http://mineru-api:8000/v1/file_parse",
		},
		{
			name: "path with non version prefix keeps both",
			base: "http://10.252.191.6:8805",
			path: "/file_parse",
			want: "http://10.252.191.6:8805/file_parse",
		},
		{
			name:  "query appended",
			base:  "http://10.252.191.6:8805",
			path:  "/v1/file_parse",
			query: "wait_timeout=300&output_formats=markdown",
			want:  "http://10.252.191.6:8805/v1/file_parse?wait_timeout=300&output_formats=markdown",
		},
		{
			name:  "query appended after /v1 dedup",
			base:  "http://mineru-api:8000/v1",
			path:  "/v1/file_parse",
			query: "page_range=2-3",
			want:  "http://mineru-api:8000/v1/file_parse?page_range=2-3",
		},
		{
			name:  "blank query adds nothing",
			base:  "http://mineru-api:8000",
			path:  "/v1/file_parse",
			query: "   ",
			want:  "http://mineru-api:8000/v1/file_parse",
		},
		{
			name:  "query with multiple params preserves order",
			base:  "https://host",
			path:  "/v1/systemone",
			query: "b=2&a=1",
			want:  "https://host/v1/systemone?b=2&a=1",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := buildPassthroughURL(tc.base, tc.path, tc.query)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("url = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBuildPassthroughURLRejectsBadBase(t *testing.T) {
	if _, err := buildPassthroughURL("", "/v1/systemone", ""); err == nil {
		t.Fatal("expected error for empty base URL")
	}
	if _, err := buildPassthroughURL("api.example.com", "/v1/systemone", ""); err == nil {
		t.Fatal("expected error for scheme-less base URL")
	}
}

func TestSystemOneUsageMapsInputTokens(t *testing.T) {
	info := &relaycommon.RelayInfo{}
	body := []byte(`{"answers":{},"model":"d3-turbo","usage":{"input_tokens":215,"output_tokens":0}}`)
	usage := systemOneUsage(body, nil, info)
	if usage.PromptTokens != 215 {
		t.Fatalf("prompt tokens = %d, want 215", usage.PromptTokens)
	}
	if usage.CompletionTokens != 0 {
		t.Fatalf("completion tokens = %d, want 0", usage.CompletionTokens)
	}
	if usage.TotalTokens != 215 {
		t.Fatalf("total tokens = %d, want 215", usage.TotalTokens)
	}
}

func TestSystemOneUsageFallsBackToEstimate(t *testing.T) {
	info := &relaycommon.RelayInfo{}
	// 响应体很长但请求体很短：回退估算必须来自请求体，不能按回答长度计费。
	respBody := []byte(`{"answers":{"q":{"type":"noul","noul":0.9,"text":"` + strings.Repeat("x", 4000) + `"}},"model":"d3-turbo"}`)
	reqBody := []byte(`{"model":"d3-turbo","state":{},"questions":{}}`)
	usage := systemOneUsage(respBody, reqBody, info)
	want := (len(reqBody) + 3) / 4
	if usage.PromptTokens != want {
		t.Fatalf("fallback prompt tokens = %d, want %d (request body estimate, not response length)", usage.PromptTokens, want)
	}
}

func TestPassthroughContentTypePreservesMultipartBoundary(t *testing.T) {
	// multipart 的 boundary 必须逐字保留，否则上游无法解析表单。
	cases := []struct {
		name        string
		contentType string
		want        string
	}{
		{"empty defaults to json", "", "application/json"},
		{"json passthrough", "application/json; charset=utf-8", "application/json; charset=utf-8"},
		{"multipart boundary", "multipart/form-data; boundary=----WebKitFormBoundaryAbC123", "multipart/form-data; boundary=----WebKitFormBoundaryAbC123"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := ginTestContext(tc.contentType)
			if got := passthroughContentType(c); got != tc.want {
				t.Fatalf("content type = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestUpstreamPassthroughErrorTruncatesBody(t *testing.T) {
	body := []byte(`{"detail":"` + strings.Repeat("x", 4096) + `"}`)
	apiErr := upstreamPassthroughError(http.StatusBadGateway, body)
	if apiErr == nil {
		t.Fatal("expected an error")
	}
	if len(apiErr.Error()) > maxPassthroughErrorMessageBytes+64 {
		t.Fatalf("error message not truncated: %d bytes", len(apiErr.Error()))
	}
	if !strings.Contains(apiErr.Error(), "...") {
		t.Fatalf("expected truncation marker, got %q", apiErr.Error()[:80])
	}
}

func TestUpstreamPassthroughErrorTruncatesStructuredMessage(t *testing.T) {
	// Structured error.message previously bypassed the 512-byte limit.
	body := []byte(`{"error":{"message":"` + strings.Repeat("y", 4096) + `"}}`)
	apiErr := upstreamPassthroughError(http.StatusConflict, body)
	if apiErr == nil {
		t.Fatal("expected an error")
	}
	if len(apiErr.Error()) > maxPassthroughErrorMessageBytes+128 {
		t.Fatalf("structured error message not truncated: %d bytes", len(apiErr.Error()))
	}
	if !strings.Contains(apiErr.Error(), "...") {
		t.Fatalf("expected truncation marker, got %q", apiErr.Error()[:80])
	}
}

func TestUpstreamPassthroughErrorRetryPolicy(t *testing.T) {
	cases := []struct {
		status    int
		skipRetry bool
	}{
		{http.StatusBadRequest, true},
		{http.StatusUnprocessableEntity, true},
		{http.StatusRequestEntityTooLarge, true},
		{http.StatusRequestTimeout, false},
		{http.StatusTooManyRequests, false},
		{http.StatusInternalServerError, false},
		{http.StatusBadGateway, false},
		{http.StatusServiceUnavailable, false},
	}
	for _, tc := range cases {
		apiErr := upstreamPassthroughError(tc.status, []byte(`{"error":{"message":"boom"}}`))
		if apiErr == nil {
			t.Fatalf("status %d: expected error", tc.status)
		}
		if got := types.IsSkipRetryError(apiErr); got != tc.skipRetry {
			t.Fatalf("status %d: skipRetry = %v, want %v", tc.status, got, tc.skipRetry)
		}
	}
}

func TestReadLimited(t *testing.T) {
	body, err := readLimited(strings.NewReader("1234567890"), 10)
	if err != nil || string(body) != "1234567890" {
		t.Fatalf("exact limit: body=%q err=%v", body, err)
	}
	if _, err := readLimited(strings.NewReader("12345678901"), 10); err == nil {
		t.Fatal("expected error when response exceeds limit")
	}
}
