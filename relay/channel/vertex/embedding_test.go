package vertex

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newEmbeddingInfo(model string, request *dto.EmbeddingRequest) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		RelayMode:       constant.RelayModeEmbeddings,
		OriginModelName: model,
		Request:         request,
		ChannelMeta: &relaycommon.ChannelMeta{
			ApiVersion:        `{"default":"us-central1"}`,
			ApiKey:            "test-key",
			UpstreamModelName: model,
			ChannelOtherSettings: dto.ChannelOtherSettings{
				VertexKeyType:   dto.VertexKeyTypeAPIKey,
				VertexProjectID: "my-project",
			},
		},
	}
}

func TestVertexEmbeddingRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dims := 768
	zeroDims := 0
	tests := []struct {
		name    string
		model   string
		request dto.EmbeddingRequest
		wantURL string
		want    string
		wantErr string
	}{
		{
			name:    "single text uses embedContent with nested config and no model field",
			model:   "gemini-embedding-2",
			request: dto.EmbeddingRequest{Input: "hello", Dimensions: &dims, EncodingFormat: "float"},
			wantURL: "https://us-central1-aiplatform.googleapis.com/v1/projects/my-project/locations/us-central1/publishers/google/models/gemini-embedding-2:embedContent?key=test-key",
			want:    `{"content":{"parts":[{"text":"hello"}]},"embedContentConfig":{"outputDimensionality":768}}`,
		},
		{
			name:    "text and image parts form one content for a multimodal model",
			model:   "gemini-embedding-2",
			request: dto.EmbeddingRequest{Input: []any{"a cat", map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,iVBORw0KGgo="}}}},
			wantURL: "https://us-central1-aiplatform.googleapis.com/v1/projects/my-project/locations/us-central1/publishers/google/models/gemini-embedding-2:embedContent?key=test-key",
			want:    `{"content":{"parts":[{"text":"a cat"},{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]}}`,
		},
		{
			name:    "several texts on gemini-embedding-001 use batchEmbedContents",
			model:   "gemini-embedding-001",
			request: dto.EmbeddingRequest{Input: []any{"a", "b"}},
			wantURL: "https://us-central1-aiplatform.googleapis.com/v1/projects/my-project/locations/us-central1/publishers/google/models/gemini-embedding-001:batchEmbedContents?key=test-key",
			want:    `{"requests":[{"content":{"parts":[{"text":"a"}]}},{"content":{"parts":[{"text":"b"}]}}]}`,
		},
		{
			name:    "non-float encoding_format is rejected",
			model:   "gemini-embedding-2",
			request: dto.EmbeddingRequest{Input: "hello", EncodingFormat: "base64"},
			wantErr: `encoding_format "base64" is not supported`,
		},
		{
			name:    "non-positive dimensions are rejected",
			model:   "gemini-embedding-2",
			request: dto.EmbeddingRequest{Input: "hello", Dimensions: &zeroDims},
			wantErr: "dimensions must be a positive integer",
		},
		{
			name:    "several texts on a multimodal model are rejected instead of merged into one embedding",
			model:   "gemini-embedding-2",
			request: dto.EmbeddingRequest{Input: []any{"a", "b"}},
			wantErr: "one input per request",
		},
		{
			name:    "content parts on a text-only model are rejected",
			model:   "gemini-embedding-001",
			request: dto.EmbeddingRequest{Input: []any{map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,iVBORw0KGgo="}}}},
			wantErr: "accepts only plain text input",
		},
		{
			name:    "unsupported part types are rejected instead of dropped",
			model:   "gemini-embedding-2",
			request: dto.EmbeddingRequest{Input: []any{map[string]any{"type": "input_audio", "input_audio": map[string]any{"data": "AAAA", "format": "wav"}}}},
			wantErr: `"input_audio" is not supported`,
		},
		{
			name:    "token arrays are rejected",
			model:   "gemini-embedding-001",
			request: dto.EmbeddingRequest{Input: []any{float64(1), float64(2)}},
			wantErr: "token arrays are not supported",
		},
		{
			name:    "non-Gemini models are rejected",
			model:   "text-embedding-005",
			request: dto.EmbeddingRequest{Input: "hello"},
			wantErr: "only Gemini embedding models are supported",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/embeddings", nil)
			request := tt.request
			info := newEmbeddingInfo(tt.model, &request)
			adaptor := &Adaptor{}
			adaptor.Init(info)

			converted, err := adaptor.ConvertEmbeddingRequest(c, info, request)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				var apiErr *types.NewAPIError
				require.ErrorAs(t, err, &apiErr)
				assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
				return
			}
			require.NoError(t, err)
			body, err := common.Marshal(converted)
			require.NoError(t, err)
			assert.JSONEq(t, tt.want, string(body))

			url, err := adaptor.GetRequestURL(info)
			require.NoError(t, err)
			assert.Equal(t, tt.wantURL, url)
		})
	}
}

func TestVertexEmbeddingResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name       string
		batch      bool
		request    *dto.EmbeddingRequest
		body       string
		wantVecs   int
		wantPrompt int
		wantText   int
		wantImage  int
		wantErr    bool
	}{
		{
			name:       "embedContent maps embedding and modality usage",
			request:    &dto.EmbeddingRequest{Input: "a cat"},
			body:       `{"embedding":{"values":[0.1,0.2]},"usageMetadata":{"promptTokenCount":260,"promptTokensDetails":[{"modality":"TEXT","tokenCount":2},{"modality":"IMAGE","tokenCount":258}]},"truncated":false}`,
			wantVecs:   1,
			wantPrompt: 260,
			wantText:   2,
			wantImage:  258,
		},
		{
			name:       "image-only embedContent does not duplicate image tokens into text tokens",
			request:    &dto.EmbeddingRequest{Input: []any{map[string]any{"type": "image_url"}}},
			body:       `{"embedding":{"values":[0.1,0.2]},"usageMetadata":{"promptTokenCount":258,"promptTokensDetails":[{"modality":"IMAGE","tokenCount":258}]}}`,
			wantVecs:   1,
			wantPrompt: 258,
			wantText:   0,
			wantImage:  258,
		},
		{
			name:       "batchEmbedContents keeps input order",
			batch:      true,
			request:    &dto.EmbeddingRequest{Input: []any{"a", "b"}},
			body:       `{"embeddings":[{"values":[0.1]},{"values":[0.2]}],"usageMetadata":{"promptTokenCount":4}}`,
			wantVecs:   2,
			wantPrompt: 4,
			wantText:   4,
		},
		{
			name:       "batchEmbedContents falls back to per-embedding statistics when usageMetadata is absent",
			batch:      true,
			request:    &dto.EmbeddingRequest{Input: []any{"a", "b"}},
			body:       `{"embeddings":[{"values":[0.1],"statistics":{"token_count":3,"tokensDetails":[{"modality":"TEXT","tokenCount":3}]}},{"values":[0.2],"statistics":{"token_count":5,"tokensDetails":[{"modality":"IMAGE","tokenCount":5}]}}]}`,
			wantVecs:   2,
			wantPrompt: 8,
			wantText:   3,
			wantImage:  5,
		},
		{
			name:    "an embedding count that does not match the inputs fails",
			batch:   true,
			request: &dto.EmbeddingRequest{Input: []any{"a", "b"}},
			body:    `{"embeddings":[{"values":[0.1]}]}`,
			wantErr: true,
		},
		{
			name:    "a response without an embedding fails",
			request: &dto.EmbeddingRequest{Input: "a"},
			body:    `{}`,
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/embeddings", nil)
			info := newEmbeddingInfo("gemini-embedding-2", tt.request)
			info.IsGeminiBatchEmbedding = tt.batch
			adaptor := &Adaptor{}
			adaptor.Init(info)
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(bytes.NewBufferString(tt.body))}

			usage, apiErr := adaptor.DoResponse(c, resp, info)
			if tt.wantErr {
				require.NotNil(t, apiErr)
				return
			}
			require.Nil(t, apiErr)
			got, ok := usage.(*dto.Usage)
			require.True(t, ok)
			assert.Equal(t, tt.wantPrompt, got.PromptTokens)
			assert.Equal(t, 0, got.CompletionTokens)
			assert.Equal(t, tt.wantText, got.PromptTokensDetails.TextTokens)
			assert.Equal(t, tt.wantImage, got.PromptTokensDetails.ImageTokens)

			var out dto.OpenAIEmbeddingResponse
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &out))
			require.Len(t, out.Data, tt.wantVecs)
			for i, item := range out.Data {
				assert.Equal(t, i, item.Index)
			}
		})
	}
}

func TestVertexGeminiNativeEmbedding(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name      string
		path      string
		batch     bool
		request   dto.Request
		wantSent  string
		wantErr   string
		response  string
		wantURL   string
		wantTotal int
		wantClamp bool
	}{
		{
			name: "embedContent strips model and nests config under embedContentConfig",
			path: "/v1beta/models/gemini-embedding-2:embedContent",
			request: &dto.GeminiEmbeddingRequest{
				Model:                "models/gemini-embedding-2",
				Content:              dto.GeminiChatContent{Parts: []dto.GeminiPart{{Text: "hello"}}},
				TaskType:             "RETRIEVAL_DOCUMENT",
				Title:                "doc",
				OutputDimensionality: 768,
			},
			wantSent:  `{"content":{"parts":[{"text":"hello"}]},"embedContentConfig":{"taskType":"RETRIEVAL_DOCUMENT","title":"doc","outputDimensionality":768}}`,
			response:  `{"embedding":{"values":[0.1,0.2]},"usageMetadata":{"promptTokenCount":10}}`,
			wantURL:   "https://us-central1-aiplatform.googleapis.com/v1/projects/my-project/locations/us-central1/publishers/google/models/gemini-embedding-2:embedContent?key=test-key",
			wantTotal: 10,
		},
		{
			name:  "batchEmbedContents strips per-item model and sums statistics",
			path:  "/v1beta/models/gemini-embedding-001:batchEmbedContents",
			batch: true,
			request: &dto.GeminiBatchEmbeddingRequest{
				Requests: []*dto.GeminiEmbeddingRequest{
					{
						Model:                "models/gemini-embedding-001",
						Content:              dto.GeminiChatContent{Parts: []dto.GeminiPart{{Text: "a"}}},
						OutputDimensionality: 256,
					},
					{
						Model:   "models/gemini-embedding-001",
						Content: dto.GeminiChatContent{Parts: []dto.GeminiPart{{Text: "b"}}},
					},
				},
			},
			wantSent:  `{"requests":[{"content":{"parts":[{"text":"a"}]},"embedContentConfig":{"outputDimensionality":256}},{"content":{"parts":[{"text":"b"}]}}]}`,
			response:  `{"embeddings":[{"values":[0.1],"statistics":{"token_count":2}},{"values":[0.2],"statistics":{"token_count":3}}]}`,
			wantURL:   "https://us-central1-aiplatform.googleapis.com/v1/projects/my-project/locations/us-central1/publishers/google/models/gemini-embedding-001:batchEmbedContents?key=test-key",
			wantTotal: 5,
		},
		{
			name: "oversized statistics token_count saturates and records QuotaClamp",
			path: "/v1beta/models/gemini-embedding-2:embedContent",
			request: &dto.GeminiEmbeddingRequest{
				Content: dto.GeminiChatContent{Parts: []dto.GeminiPart{{Text: "hi"}}},
			},
			wantSent:  `{"content":{"parts":[{"text":"hi"}]}}`,
			response:  `{"embedding":{"values":[0.1],"statistics":{"token_count":1e20}}}`,
			wantURL:   "https://us-central1-aiplatform.googleapis.com/v1/projects/my-project/locations/us-central1/publishers/google/models/gemini-embedding-2:embedContent?key=test-key",
			wantTotal: common.MaxQuota,
			wantClamp: true,
		},
		{
			name: "negative outputDimensionality on single native request is rejected",
			path: "/v1beta/models/gemini-embedding-2:embedContent",
			request: &dto.GeminiEmbeddingRequest{
				Content:              dto.GeminiChatContent{Parts: []dto.GeminiPart{{Text: "hi"}}},
				OutputDimensionality: -1,
			},
			wantErr: "outputDimensionality must be a positive integer",
		},
		{
			name:  "negative outputDimensionality on batch native item is rejected",
			path:  "/v1beta/models/gemini-embedding-001:batchEmbedContents",
			batch: true,
			request: &dto.GeminiBatchEmbeddingRequest{
				Requests: []*dto.GeminiEmbeddingRequest{
					{Content: dto.GeminiChatContent{Parts: []dto.GeminiPart{{Text: "ok"}}}},
					{Content: dto.GeminiChatContent{Parts: []dto.GeminiPart{{Text: "bad"}}}, OutputDimensionality: -8},
				},
			},
			wantErr: "outputDimensionality must be a positive integer",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, tt.path, nil)
			info := newEmbeddingInfo("", nil)
			info.RelayMode = constant.RelayModeGemini
			info.RequestURLPath = tt.path
			info.IsGeminiBatchEmbedding = tt.batch
			info.UpstreamModelName = map[bool]string{false: "gemini-embedding-2", true: "gemini-embedding-001"}[tt.batch]
			adaptor := &Adaptor{}
			adaptor.Init(info)

			converted, err := adaptor.ConvertGeminiEmbeddingRequest(c, info, tt.request)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				var apiErr *types.NewAPIError
				require.ErrorAs(t, err, &apiErr)
				assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
				return
			}
			require.NoError(t, err)
			sent, err := common.Marshal(converted)
			require.NoError(t, err)
			assert.JSONEq(t, tt.wantSent, string(sent))

			url, err := adaptor.GetRequestURL(info)
			require.NoError(t, err)
			assert.Equal(t, tt.wantURL, url)

			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(bytes.NewBufferString(tt.response))}
			usage, apiErr := adaptor.DoResponse(c, resp, info)
			require.Nil(t, apiErr)
			assert.JSONEq(t, tt.response, recorder.Body.String())
			got, ok := usage.(*dto.Usage)
			require.True(t, ok)
			assert.Equal(t, tt.wantTotal, got.PromptTokens)
			assert.Equal(t, 0, got.CompletionTokens)
			if tt.wantClamp {
				require.NotNil(t, info.QuotaClamp)
			} else {
				assert.Nil(t, info.QuotaClamp)
			}
		})
	}
	assert.False(t, isVertexNativeEmbedding(&relaycommon.RelayInfo{
		RelayMode:      constant.RelayModeGemini,
		RequestURLPath: "/v1beta/models/gemini-2.5-flash:generateContent?a=:embedContent",
	}))
}
