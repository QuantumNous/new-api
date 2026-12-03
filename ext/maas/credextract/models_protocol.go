package credextract

import (
	"net/http"
	"strings"
)

// ModelsProtocol identifies the wire protocol used for compatible models list endpoints.
type ModelsProtocol string

const (
	ProtocolOpenAI    ModelsProtocol = "openai"
	ProtocolAnthropic ModelsProtocol = "anthropic"
	ProtocolGemini    ModelsProtocol = "gemini"
)

// AnthropicModelsListResponse matches controller.ListModels for ChannelTypeAnthropic.
type AnthropicModelsListResponse struct {
	Data    []any  `json:"data"`
	FirstID string `json:"first_id"`
	LastID  string `json:"last_id"`
	HasMore bool   `json:"has_more"`
}

// GeminiModelsListResponse matches controller.ListModels for ChannelTypeGemini.
type GeminiModelsListResponse struct {
	Models        []any   `json:"models"`
	NextPageToken *string `json:"nextPageToken"`
}

// OpenAIModelsListResponse matches controller.ListModels default branch (OpenAI).
type OpenAIModelsListResponse struct {
	Success bool   `json:"success"`
	Data    []any  `json:"data"`
	Object  string `json:"object"`
}

// DetectModelsListProtocol determines the models list response protocol in the
// exact branch order of router/relay-router.go:
//  1. /v1beta/models -> ProtocolGemini
//  2. /v1beta/openai/models -> ProtocolOpenAI
//  3. /v1/models (and default):
//     - x-api-key AND anthropic-version -> ProtocolAnthropic
//     - x-goog-api-key OR ?key= -> ProtocolGemini
//     - otherwise -> ProtocolOpenAI
func DetectModelsListProtocol(req *http.Request) ModelsProtocol {
	if req == nil || req.URL == nil {
		return ProtocolOpenAI
	}

	path := req.URL.Path
	if path != "/" {
		path = strings.TrimRight(path, "/")
	}

	switch path {
	case "/v1beta/models":
		return ProtocolGemini
	case "/v1beta/openai/models":
		return ProtocolOpenAI
	default:
		if req.Header.Get("x-api-key") != "" && req.Header.Get("anthropic-version") != "" {
			return ProtocolAnthropic
		}
		if req.Header.Get("x-goog-api-key") != "" || req.URL.Query().Get("key") != "" {
			return ProtocolGemini
		}
		return ProtocolOpenAI
	}
}

// EmptyModelsListResponse returns the empty HTTP 200 payload matching the host
// controller/model.go wire format for proto.
func EmptyModelsListResponse(proto ModelsProtocol) any {
	switch proto {
	case ProtocolAnthropic:
		return AnthropicModelsListResponse{
			Data:    []any{},
			FirstID: "",
			LastID:  "",
			HasMore: false,
		}
	case ProtocolGemini:
		return GeminiModelsListResponse{
			Models:        []any{},
			NextPageToken: nil,
		}
	default:
		return OpenAIModelsListResponse{
			Success: true,
			Data:    []any{},
			Object:  "list",
		}
	}
}
