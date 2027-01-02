package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGenerationInfoResponseId(t *testing.T) {
	gin.SetMode(gin.TestMode)
	bigText := strings.Repeat("x", responseIdScanLimit)
	tests := []struct {
		name   string
		status int
		writes []string
		want   string
	}{
		{"chat completion body", 200, []string{`{"id":"chatcmpl-1","object":"chat.completion","choices":[]}`}, "chatcmpl-1"},
		{"body split inside the id", 200, []string{`{"id":"msg_`, `abc","type":"message"}`}, "msg_abc"},
		{"top-level id wins over an earlier nested one", 200, []string{`{"object":"x","message":{"id":"nested"},`, `"id":"top"}`}, "top"},
		{"gemini responseId", 200, []string{`{"candidates":[],"responseId":"gem-1"}`}, "gem-1"},
		{"openai stream", 200, []string{"data: {\"id\":\"chatcmpl-2\",\"choices\":[]}\n\n", "data: [DONE]\n\n"}, "chatcmpl-2"},
		{"claude stream, event split across writes", 200, []string{"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_", "s1\"}}\n\n"}, "msg_s1"},
		{"responses stream", 200, []string{"event: response.created\r\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\"}}\r\n\r\n"}, "resp_1"},
		{"error status is ignored", 400, []string{`{"id":"err-1","error":{"message":"bad"}}`}, ""},
		{"error body without id", 200, []string{`{"error":{"type":"invalid_request_error","message":"bad"}}`}, ""},
		{"id past the scan limit is not searched", 200, []string{`{"text":"` + bigText + `","id":"late"}`}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			GenerationInfo()(c)
			c.Status(tt.status)
			for _, w := range tt.writes {
				_, err := c.Writer.WriteString(w)
				require.NoError(t, err)
			}
			assert.Equal(t, tt.want, c.GetString(common.ResponseIdKey))
			assert.Equal(t, strings.Join(tt.writes, ""), rec.Body.String(), "the body reaches the client unchanged")
		})
	}
}

func TestGenerationInfoCost(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const quota = 1500 // 0.003 USD at the default QuotaPerUnit
	tests := []struct {
		name     string
		withCost bool
		settled  bool
		writes   []string
		check    func(t *testing.T, body string)
	}{
		{"json body gets usage.cost", true, true, []string{`{"id":"chatcmpl-1","choices":[],`, `"usage":{"prompt_tokens":1}}`}, func(t *testing.T, body string) {
			assert.Equal(t, 0.003, gjson.Get(body, "usage.cost").Float())
			assert.Equal(t, "chatcmpl-1", gjson.Get(body, "id").String())
		}},
		{"claude stream: cost in message_delta", true, true, []string{
			"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"usage\":{\"input_tokens\":3}}}\n\n",
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":5}}\n\n",
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
		}, func(t *testing.T, body string) {
			assert.Contains(t, body, `"usage":{"output_tokens":5,"cost":0.003}`)
			assert.Contains(t, body, `"usage":{"input_tokens":3}}`, "message_start is not changed")
			assert.True(t, strings.HasSuffix(body, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"))
		}},
		{"openai stream: cost in the final usage chunk only", true, true, []string{
			"data: {\"id\":\"c1\",\"choices\":[{\"delta\":{\"content\":\"hi\"},\"finish_reason\":null}],\"usage\":{\"total_tokens\":1}}\n\n",
			"data: {\"id\":\"c1\",\"choices\":[],\"usage\":{\"total_tokens\":9}}\n\ndata: [DONE]\n\n",
		}, func(t *testing.T, body string) {
			assert.Contains(t, body, `"usage":{"total_tokens":1}}`)
			assert.Contains(t, body, `"usage":{"total_tokens":9,"cost":0.003}`)
		}},
		{"responses stream: cost in response.completed", true, true, []string{
			"event: response.completed\r\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"usage\":{\"total_tokens\":4}}}\r\n\r\n",
		}, func(t *testing.T, body string) {
			assert.Contains(t, body, `"usage":{"total_tokens":4,"cost":0.003}`)
		}},
		{"no header: body unchanged", false, true, []string{`{"id":"x","usage":{"total_tokens":1}}`}, func(t *testing.T, body string) {
			assert.Equal(t, `{"id":"x","usage":{"total_tokens":1}}`, body)
		}},
		{"not settled: body unchanged", true, false, []string{`{"id":"x","usage":{"total_tokens":1}}`}, func(t *testing.T, body string) {
			assert.Equal(t, `{"id":"x","usage":{"total_tokens":1}}`, body)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := gin.New()
			r.Use(GenerationInfo())
			r.POST("/v1/x", func(c *gin.Context) {
				for _, w := range tt.writes {
					_, err := c.Writer.WriteString(w)
					require.NoError(t, err)
					c.Writer.Flush()
				}
				if tt.settled {
					common.SetContextKey(c, constant.ContextKeyConsumeLog, &model.RecordConsumeLogParams{Quota: quota})
				}
			})
			req := httptest.NewRequest(http.MethodPost, "/v1/x", nil)
			if tt.withCost {
				req.Header.Set(IncludeCostHeader, "true")
			}
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			tt.check(t, rec.Body.String())
		})
	}
}

// Text after a finished choice must keep streaming while another choice is still running.
func TestGenerationInfoCostStreamHoldsOnlyFinalUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	r := gin.New()
	r.Use(GenerationInfo())
	r.POST("/v1/x", func(c *gin.Context) {
		chunks := []string{
			`{"choices":[{"index":0,"delta":{"content":"a"},"finish_reason":null},{"index":1,"delta":{"content":"b"},"finish_reason":null}],"usage":{"total_tokens":1}}`,
			`{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"total_tokens":2}}`,
			`{"choices":[{"index":1,"delta":{"content":"still-streaming"},"finish_reason":null}],"usage":{"total_tokens":3}}`,
		}
		for _, chunk := range chunks {
			_, err := c.Writer.WriteString("data: " + chunk + "\n\n")
			require.NoError(t, err)
			c.Writer.Flush()
		}
		assert.Contains(t, rec.Body.String(), "still-streaming", "choice 1 text is not held after choice 0 finished")
		_, err := c.Writer.WriteString("data: {\"choices\":[{\"index\":1,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"total_tokens\":4}}\n\ndata: [DONE]\n\n")
		require.NoError(t, err)
		common.SetContextKey(c, constant.ContextKeyConsumeLog, &model.RecordConsumeLogParams{Quota: 1500})
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/x", nil)
	req.Header.Set(IncludeCostHeader, "true")
	r.ServeHTTP(rec, req)
	assert.Contains(t, rec.Body.String(), `"usage":{"total_tokens":4,"cost":0.003}`)
	assert.Contains(t, rec.Body.String(), `"usage":{"total_tokens":3}}`)
}

// A task plugin is charged again when the task completes, so the submission quota is not reported as the cost.
func TestGenerationInfoCostDeferredForTasks(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(GenerationInfo())
	r.POST("/v1/responses", func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyCostDeferred, true)
		_, err := c.Writer.WriteString(`{"id":"resp_1","usage":{"total_tokens":1}}`)
		require.NoError(t, err)
		common.SetContextKey(c, constant.ContextKeyConsumeLog, &model.RecordConsumeLogParams{Quota: 1500})
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	req.Header.Set(IncludeCostHeader, "true")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	assert.Equal(t, `{"id":"resp_1","usage":{"total_tokens":1}}`, rec.Body.String())
}

func TestGenerationInfoCostNativeGeminiBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(GenerationInfo())
	r.POST("/v1beta/models/m", func(c *gin.Context) {
		c.Data(http.StatusOK, "application/json", []byte(`{"responseId":"g1","usageMetadata":{"totalTokenCount":3}}`))
		common.SetContextKey(c, constant.ContextKeyConsumeLog, &model.RecordConsumeLogParams{Quota: 1500})
	})
	req := httptest.NewRequest(http.MethodPost, "/v1beta/models/m", nil)
	req.Header.Set(IncludeCostHeader, "true")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	assert.InDelta(t, 1500/common.QuotaPerUnit, gjson.Get(rec.Body.String(), "usageMetadata.cost").Float(), 1e-12)
}

// Binary audio has no usage to wait for: each chunk reaches the client at once.
func TestGenerationInfoCostPassesBinaryThrough(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, chunk := range [][]byte{{0, 0, 0, 0}, []byte("{audio")} {
		rec := httptest.NewRecorder()
		r := gin.New()
		r.Use(GenerationInfo())
		r.POST("/v1/audio/speech", func(c *gin.Context) {
			c.Header("Content-Type", "audio/pcm")
			_, err := c.Writer.Write(chunk)
			require.NoError(t, err)
			c.Writer.Flush()
			assert.Equal(t, chunk, rec.Body.Bytes())
			common.SetContextKey(c, constant.ContextKeyConsumeLog, &model.RecordConsumeLogParams{Quota: 1500})
		})
		req := httptest.NewRequest(http.MethodPost, "/v1/audio/speech", nil)
		req.Header.Set(IncludeCostHeader, "true")
		r.ServeHTTP(rec, req)
		assert.Equal(t, chunk, rec.Body.Bytes())
	}
}
