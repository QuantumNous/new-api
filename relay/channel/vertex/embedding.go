package vertex

import (
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// vertexEmbedContentRequest is Vertex AI's embedContent payload. Unlike the
// Gemini Developer API, Vertex AI rejects a top-level "model" field and nests
// options under embedContentConfig.
type vertexEmbedContentRequest struct {
	Content            dto.GeminiChatContent     `json:"content"`
	EmbedContentConfig *vertexEmbedContentConfig `json:"embedContentConfig,omitempty"`
}

// vertexEmbedContentConfig holds per-request embedding configuration for Vertex AI.
type vertexEmbedContentConfig struct {
	TaskType             string `json:"taskType,omitempty"`
	Title                string `json:"title,omitempty"`
	OutputDimensionality *int   `json:"outputDimensionality,omitempty"`
}

// vertexBatchEmbedContentsRequest is Vertex AI's batchEmbedContents payload.
type vertexBatchEmbedContentsRequest struct {
	Requests []vertexEmbedContentRequest `json:"requests"`
}

// vertexContentEmbeddingStats holds per-embedding statistics returned by Vertex AI.
type vertexContentEmbeddingStats struct {
	Truncated     bool                            `json:"truncated,omitempty"`
	TokenCount    *float64                        `json:"token_count,omitempty"`
	TokensDetails []dto.GeminiPromptTokensDetails `json:"tokensDetails,omitempty"`
}

// vertexContentEmbedding represents a single embedding vector and optional stats.
type vertexContentEmbedding struct {
	Values     []float64                    `json:"values"`
	Statistics *vertexContentEmbeddingStats `json:"statistics,omitempty"`
}

// vertexEmbedContentResponse parses both embedContent ("embedding") and
// batchEmbedContents ("embeddings") responses from Vertex AI.
type vertexEmbedContentResponse struct {
	Embedding     *vertexContentEmbedding   `json:"embedding"`
	Embeddings    []*vertexContentEmbedding `json:"embeddings"`
	UsageMetadata *dto.GeminiUsageMetadata  `json:"usageMetadata"`
}

// invalidEmbeddingRequest builds a non-retryable 400 error for invalid embedding inputs.
func invalidEmbeddingRequest(message string) error {
	return types.NewErrorWithStatusCode(errors.New(message), types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
}

// isMultimodalEmbeddingModel reports whether a Vertex Gemini embedding model
// accepts multimodal inputs, matching googleapis/python-genai.
func isMultimodalEmbeddingModel(model string) bool {
	return strings.Contains(model, "gemini") &&
		!strings.HasPrefix(model, "gemini-embedding-001") &&
		!strings.HasPrefix(model, "gemini-embedding-exp")
}

// convertVertexEmbeddingRequest maps an OpenAI embeddings request to Vertex AI
// embedContent (single text or multimodal content) or batchEmbedContents
// (multiple texts for text-only Gemini embedding models).
func convertVertexEmbeddingRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.EmbeddingRequest) (any, error) {
	model := info.UpstreamModelName
	if !strings.Contains(model, "gemini") {
		return nil, invalidEmbeddingRequest(fmt.Sprintf("model %s is not supported for embeddings on the Vertex AI channel; only Gemini embedding models are supported", model))
	}
	if request.EncodingFormat != "" && request.EncodingFormat != "float" {
		return nil, invalidEmbeddingRequest(fmt.Sprintf("encoding_format %q is not supported on the Vertex AI channel; only \"float\" is supported", request.EncodingFormat))
	}
	if request.Dimensions != nil && *request.Dimensions <= 0 {
		return nil, invalidEmbeddingRequest("dimensions must be a positive integer")
	}

	multimodal := isMultimodalEmbeddingModel(model)

	var contents []dto.GeminiChatContent
	switch input := request.Input.(type) {
	case string:
		contents = append(contents, dto.GeminiChatContent{Parts: []dto.GeminiPart{{Text: input}}})
	case []any:
		hasParts := false
		for _, item := range input {
			if _, ok := item.(map[string]any); ok {
				hasParts = true
				break
			}
		}
		if hasParts {
			if !multimodal {
				return nil, invalidEmbeddingRequest(fmt.Sprintf("model %s accepts only plain text input; images, videos and other content parts are not supported", model))
			}
			content := dto.GeminiChatContent{}
			for _, item := range input {
				if text, ok := item.(string); ok {
					content.Parts = append(content.Parts, dto.GeminiPart{Text: text})
					continue
				}
				part, err := common.Any2Type[dto.MediaContent](item)
				if err != nil {
					return nil, invalidEmbeddingRequest(fmt.Sprintf("invalid embedding input part: %s", err.Error()))
				}
				switch part.Type {
				case dto.ContentTypeText:
					content.Parts = append(content.Parts, dto.GeminiPart{Text: part.Text})
				case dto.ContentTypeImageURL, dto.ContentTypeVideoUrl:
					source := part.ToFileSource()
					if source == nil {
						return nil, invalidEmbeddingRequest(fmt.Sprintf("embedding input part %s has no url", part.Type))
					}
					data, mimeType, err := service.GetBase64Data(c, source, "formatting embedding input for Vertex AI")
					if err != nil {
						return nil, invalidEmbeddingRequest(fmt.Sprintf("get file data from '%s' failed: %s", source.GetIdentifier(), err.Error()))
					}
					content.Parts = append(content.Parts, dto.GeminiPart{InlineData: &dto.GeminiInlineData{MimeType: mimeType, Data: data}})
				default:
					return nil, invalidEmbeddingRequest(fmt.Sprintf("embedding input part type %q is not supported; use text, image_url or video_url", part.Type))
				}
			}
			contents = append(contents, content)
		} else {
			for _, item := range input {
				text, ok := item.(string)
				if !ok {
					return nil, invalidEmbeddingRequest("embedding input must be a string, an array of strings, or an array of content parts; token arrays are not supported")
				}
				contents = append(contents, dto.GeminiChatContent{Parts: []dto.GeminiPart{{Text: text}}})
			}
		}
	default:
		return nil, invalidEmbeddingRequest("embedding input must be a string, an array of strings, or an array of content parts")
	}
	if len(contents) == 0 {
		return nil, invalidEmbeddingRequest("embedding input is empty")
	}
	// Multimodal models merge multiple contents into one embedding, which breaks
	// the OpenAI one-embedding-per-input contract.
	if multimodal && len(contents) > 1 {
		return nil, invalidEmbeddingRequest(fmt.Sprintf("model %s accepts one input per request on the Vertex AI channel; send each text as a separate request", model))
	}

	var config *vertexEmbedContentConfig
	if request.Dimensions != nil {
		config = &vertexEmbedContentConfig{OutputDimensionality: request.Dimensions}
	}
	info.IsGeminiBatchEmbedding = len(contents) > 1
	if !info.IsGeminiBatchEmbedding {
		return vertexEmbedContentRequest{Content: contents[0], EmbedContentConfig: config}, nil
	}
	batch := vertexBatchEmbedContentsRequest{Requests: make([]vertexEmbedContentRequest, 0, len(contents))}
	for _, content := range contents {
		batch.Requests = append(batch.Requests, vertexEmbedContentRequest{Content: content, EmbedContentConfig: config})
	}
	return batch, nil
}

// vertexEmbeddingHandler converts Vertex AI embedContent or batchEmbedContents
// responses into OpenAI's embeddings list format and bills input tokens.
func vertexEmbeddingHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	var vertexResponse vertexEmbedContentResponse
	if err := common.Unmarshal(responseBody, &vertexResponse); err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	embeddings := vertexResponse.Embeddings
	if !info.IsGeminiBatchEmbedding && vertexResponse.Embedding != nil {
		embeddings = []*vertexContentEmbedding{vertexResponse.Embedding}
	}
	expected := 1
	if info.IsGeminiBatchEmbedding {
		if request, ok := info.Request.(*dto.EmbeddingRequest); ok {
			expected = len(request.ParseInput())
		}
	}
	if len(embeddings) != expected {
		return nil, types.NewOpenAIError(fmt.Errorf("vertex embedding response has %d embeddings for %d inputs", len(embeddings), expected), types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	openAIResponse := dto.OpenAIEmbeddingResponse{
		Object: "list",
		Data:   make([]dto.OpenAIEmbeddingResponseItem, 0, len(embeddings)),
		Model:  info.UpstreamModelName,
	}
	for i, embedding := range embeddings {
		if embedding == nil {
			return nil, types.NewOpenAIError(fmt.Errorf("vertex embedding response has an empty embedding at index %d", i), types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
		openAIResponse.Data = append(openAIResponse.Data, dto.OpenAIEmbeddingResponseItem{Object: "embedding", Embedding: embedding.Values, Index: i})
	}

	usage := vertexEmbeddingUsage(c, info, &vertexResponse)
	openAIResponse.Usage = *usage

	jsonResponse, err := common.Marshal(openAIResponse)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	service.IOCopyBytesGracefully(c, resp, jsonResponse)
	return usage, nil
}

// vertexEmbeddingUsage derives input-only billing usage from Vertex AI's
// usageMetadata, falling back to saturated per-embedding statistics or local
// prompt estimation when usageMetadata is absent.
func vertexEmbeddingUsage(c *gin.Context, info *relaycommon.RelayInfo, resp *vertexEmbedContentResponse) *dto.Usage {
	if resp != nil && resp.UsageMetadata != nil && resp.UsageMetadata.PromptTokenCount > 0 {
		return usageFromVertexEmbeddingMetadata(&dto.GeminiUsageMetadata{
			PromptTokenCount:    resp.UsageMetadata.PromptTokenCount,
			TotalTokenCount:     resp.UsageMetadata.PromptTokenCount,
			PromptTokensDetails: resp.UsageMetadata.PromptTokensDetails,
		}, info.GetEstimatePromptTokens())
	}
	if resp != nil {
		var items []*vertexContentEmbedding
		if resp.Embedding != nil {
			items = append(items, resp.Embedding)
		}
		items = append(items, resp.Embeddings...)

		var sum float64
		modalityTotals := make(map[string]float64)
		var modalityOrder []string
		for _, item := range items {
			if item == nil || item.Statistics == nil {
				continue
			}
			if tc := item.Statistics.TokenCount; tc != nil && !math.IsNaN(*tc) && !math.IsInf(*tc, 0) && *tc > 0 {
				sum += *tc
			}
			for _, d := range item.Statistics.TokensDetails {
				if d.Modality != "" && d.TokenCount > 0 {
					if _, exists := modalityTotals[d.Modality]; !exists {
						modalityOrder = append(modalityOrder, d.Modality)
					}
					modalityTotals[d.Modality] += float64(d.TokenCount)
				}
			}
		}
		if sum > 0 {
			promptTokens, clamp := common.QuotaRoundChecked(sum)
			if clamp != nil && info.QuotaClamp == nil {
				info.QuotaClamp = clamp
			}
			if promptTokens > 0 {
				var details []dto.GeminiPromptTokensDetails
				for _, modality := range modalityOrder {
					count, detailClamp := common.QuotaRoundChecked(modalityTotals[modality])
					if detailClamp != nil && info.QuotaClamp == nil {
						info.QuotaClamp = detailClamp
					}
					if count > 0 {
						details = append(details, dto.GeminiPromptTokensDetails{
							Modality:   modality,
							TokenCount: count,
						})
					}
				}
				return usageFromVertexEmbeddingMetadata(&dto.GeminiUsageMetadata{
					PromptTokenCount:    promptTokens,
					TotalTokenCount:     promptTokens,
					PromptTokensDetails: details,
				}, info.GetEstimatePromptTokens())
			}
		}
	}
	return service.ResponseText2Usage(c, "", info.UpstreamModelName, info.GetEstimatePromptTokens())
}

// usageFromVertexEmbeddingMetadata wraps relayconvert.UsageFromGeminiMetadata
// and clears the default TextTokens fallback when Vertex reported an explicit
// non-text modality breakdown (for example image-only or video-only inputs).
func usageFromVertexEmbeddingMetadata(metadata *dto.GeminiUsageMetadata, fallbackPromptTokens int) *dto.Usage {
	usage := relayconvert.UsageFromGeminiMetadata(metadata, fallbackPromptTokens)
	if usage == nil || metadata == nil || len(metadata.PromptTokensDetails) == 0 {
		return usage
	}
	hasText := false
	hasNonText := false
	for _, detail := range metadata.PromptTokensDetails {
		if detail.TokenCount <= 0 {
			continue
		}
		if detail.Modality == "TEXT" {
			hasText = true
		} else if detail.Modality != "" {
			hasNonText = true
		}
	}
	if !hasText && hasNonText {
		usage.PromptTokensDetails.TextTokens = 0
	}
	return usage
}

// isVertexNativeEmbedding reports whether the request targets Gemini native
// embedContent or batchEmbedContents actions.
func isVertexNativeEmbedding(info *relaycommon.RelayInfo) bool {
	if info.RelayMode != constant.RelayModeGemini {
		return false
	}
	path, _, _ := strings.Cut(info.RequestURLPath, "?")
	return strings.HasSuffix(path, ":embedContent") || strings.HasSuffix(path, ":batchEmbedContents")
}

// ConvertGeminiEmbeddingRequest translates Gemini Developer API embedding
// requests into Vertex AI's schema by removing top-level "model" and nesting
// options under embedContentConfig.
func (a *Adaptor) ConvertGeminiEmbeddingRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.Request) (any, error) {
	switch req := request.(type) {
	case *dto.GeminiEmbeddingRequest:
		if req == nil {
			return nil, invalidEmbeddingRequest("embedding request is empty")
		}
		return geminiToVertexEmbedContent(req)
	case *dto.GeminiBatchEmbeddingRequest:
		if req == nil || len(req.Requests) == 0 {
			return nil, invalidEmbeddingRequest("batch embedding requests are empty")
		}
		batch := vertexBatchEmbedContentsRequest{
			Requests: make([]vertexEmbedContentRequest, 0, len(req.Requests)),
		}
		for _, item := range req.Requests {
			if item == nil {
				return nil, invalidEmbeddingRequest("batch embedding request contains empty item")
			}
			converted, err := geminiToVertexEmbedContent(item)
			if err != nil {
				return nil, err
			}
			batch.Requests = append(batch.Requests, converted)
		}
		return batch, nil
	default:
		return nil, invalidEmbeddingRequest(fmt.Sprintf("unsupported Gemini embedding request type: %T", request))
	}
}

// geminiToVertexEmbedContent maps one Gemini Developer API embedding request
// onto Vertex AI's embedContent schema.
func geminiToVertexEmbedContent(req *dto.GeminiEmbeddingRequest) (vertexEmbedContentRequest, error) {
	if req.OutputDimensionality < 0 {
		return vertexEmbedContentRequest{}, invalidEmbeddingRequest("outputDimensionality must be a positive integer")
	}
	var cfg *vertexEmbedContentConfig
	if req.TaskType != "" || req.Title != "" || req.OutputDimensionality > 0 {
		cfg = &vertexEmbedContentConfig{
			TaskType: req.TaskType,
			Title:    req.Title,
		}
		if req.OutputDimensionality > 0 {
			dims := req.OutputDimensionality
			cfg.OutputDimensionality = &dims
		}
	}
	return vertexEmbedContentRequest{
		Content:            req.Content,
		EmbedContentConfig: cfg,
	}, nil
}

// vertexNativeEmbeddingHandler forwards Vertex AI's embedding response body
// unchanged and bills prompt tokens from its usage metadata.
func vertexNativeEmbeddingHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	var vertexResponse vertexEmbedContentResponse
	if err := common.Unmarshal(responseBody, &vertexResponse); err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	usage := vertexEmbeddingUsage(c, info, &vertexResponse)
	service.IOCopyBytesGracefully(c, resp, responseBody)
	return usage, nil
}
