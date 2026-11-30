package relay

import (
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

func TestBuildPassthroughURL(t *testing.T) {
	cases := []struct {
		name string
		base string
		path string
		want string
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
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := buildPassthroughURL(tc.base, tc.path)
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
	if _, err := buildPassthroughURL("", "/v1/systemone"); err == nil {
		t.Fatal("expected error for empty base URL")
	}
	if _, err := buildPassthroughURL("api.example.com", "/v1/systemone"); err == nil {
		t.Fatal("expected error for scheme-less base URL")
	}
}

func TestSystemOneUsageMapsInputTokens(t *testing.T) {
	info := &relaycommon.RelayInfo{}
	body := []byte(`{"answers":{},"model":"d3-turbo","usage":{"input_tokens":215,"output_tokens":0}}`)
	usage := systemOneUsage(body, info)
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
	body := []byte(`{"answers":{"q":{"type":"noul","noul":0.9}},"model":"d3-turbo"}`)
	usage := systemOneUsage(body, info)
	if usage.PromptTokens <= 0 {
		t.Fatalf("expected a positive fallback estimate, got %d", usage.PromptTokens)
	}
}
