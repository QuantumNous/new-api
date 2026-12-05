package middleware

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/ext/maas"
	"github.com/QuantumNous/new-api/model"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

const (
	// MaaSPrincipalContextKey stores the authenticated *maas.MaaSPrincipal on the Gin context.
	MaaSPrincipalContextKey = "maas_principal"
	// MaaSAdmittedOperationKey stores the admitted *maas.AdmittedLanguageOperation on the Gin context.
	MaaSAdmittedOperationKey = "maas_admitted_operation"
	// MaaSOperationFinalizedKey marks whether a downstream handler has settled or released the admitted operation.
	MaaSOperationFinalizedKey = "maas_operation_finalized"
	// MaaSOperationStartedAtKey records when an admitted MaaS operation began downstream execution.
	MaaSOperationStartedAtKey = "maas_operation_started_at"
	// MaaSUpstreamModelContextKey stores the authoritative binding upstream model on the Gin context.
	MaaSUpstreamModelContextKey = "maas_upstream_model"
	// MaaSRequestHeadersContextKey stores sanitized request headers for settlement rule evaluation.
	MaaSRequestHeadersContextKey = "maas_request_headers"
	// MaaSRequestBodyContextKey stores the inspected request body for settlement rule evaluation.
	MaaSRequestBodyContextKey = "maas_request_body"
	// MaaSEstimatedPromptTokensKey stores the estimated prompt tokens (int64) on the Gin context.
	MaaSEstimatedPromptTokensKey = "maas_estimated_prompt_tokens"
	// MaaSReservedImageCountContextKey stores the reserved image count (int) on the Gin context.
	MaaSReservedImageCountContextKey = "maas_reserved_image_count"

	maxMaaSAdmissionInspectBytes = 64 * 1024
)

// MarkMaaSOperationFinalized marks the current request's admitted MaaS operation as
// settled or released so the post-handler cleanup guard will not release it again.
func MarkMaaSOperationFinalized(c *gin.Context) {
	if c != nil {
		c.Set(MaaSOperationFinalizedKey, true)
	}
}

// MaaSPrincipalFromContext returns the authenticated MaaS principal stored on the Gin context, if any.
func MaaSPrincipalFromContext(c *gin.Context) (*maas.MaaSPrincipal, bool) {
	if c == nil {
		return nil, false
	}
	val, exists := c.Get(MaaSPrincipalContextKey)
	if !exists || val == nil {
		return nil, false
	}
	switch p := val.(type) {
	case *maas.MaaSPrincipal:
		if p == nil {
			return nil, false
		}
		return p, true
	case maas.MaaSPrincipal:
		cp := p
		return &cp, true
	default:
		return nil, false
	}
}

// MaaSAdmittedOperationFromContext returns the admitted P2 language operation stored on the Gin context, if any.
func MaaSAdmittedOperationFromContext(c *gin.Context) (*maas.AdmittedLanguageOperation, bool) {
	if c == nil {
		return nil, false
	}
	val, exists := c.Get(MaaSAdmittedOperationKey)
	if !exists || val == nil {
		return nil, false
	}
	admitted, ok := val.(*maas.AdmittedLanguageOperation)
	if !ok || admitted == nil {
		return nil, false
	}
	return admitted, true
}

type maasLanguageAdmissionPayload struct {
	Model               string `json:"model"`
	MaxCompletionTokens *int64 `json:"max_completion_tokens"`
	MaxOutputTokens     *int64 `json:"max_output_tokens"`
	MaxTokens           *int64 `json:"max_tokens"`
}

type maasImageAdmissionPayload struct {
	Model      string `json:"model"`
	N          *int   `json:"n"`
	Parameters *struct {
		N *int `json:"n"`
	} `json:"parameters"`
}

// MaaSLanguageAdmissionByPath maps supported P2 language and P3 image inference paths
// to their MaaS operation type and delegates to MaaSLanguageAdmission / MaaSImageAdmission.
// Non-MaaS requests bypass immediately with zero overhead.
func MaaSLanguageAdmissionByPath() gin.HandlerFunc {
	chatHandler := MaaSLanguageAdmission(maas.OperationChat)
	responsesHandler := MaaSLanguageAdmission(maas.OperationResponses)
	imageGenerateHandler := MaaSImageAdmission(maas.OperationImageGenerate)
	imageEditHandler := MaaSImageAdmission(maas.OperationImageEdit)
	return func(c *gin.Context) {
		if _, ok := MaaSPrincipalFromContext(c); !ok {
			c.Next()
			return
		}
		path := ""
		if c.Request != nil && c.Request.URL != nil {
			path = c.Request.URL.Path
		}
		if path != "/" {
			path = strings.TrimRight(path, "/")
		}
		switch path {
		case "/v1/chat/completions", "/v1/messages":
			chatHandler(c)
		case "/v1/responses":
			responsesHandler(c)
		case "/v1/images/generations":
			imageGenerateHandler(c)
		case "/v1/images/edits":
			imageEditHandler(c)
		default:
			c.Next()
		}
	}
}

// MaaSLanguageAdmission returns a thin host admission middleware for P2 language operations
// (chat / responses, matching isLanguageOperation). Requests without a MaaSPrincipal in context
// bypass immediately with zero overhead so legacy API tokens remain completely unaffected.
func MaaSLanguageAdmission(operationType string) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := MaaSPrincipalFromContext(c)
		if !ok {
			c.Next()
			return
		}

		var body []byte
		var bodySize int64
		var payloadHash string
		var payload maasLanguageAdmissionPayload
		if c.Request != nil && c.Request.Body != nil {
			storage, err := common.GetBodyStorage(c)
			if err != nil {
				abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "failed to read request body")
				return
			}
			if _, err := storage.Seek(0, io.SeekStart); err != nil {
				abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "failed to read request body")
				return
			}
			hasher := sha256.New()
			if _, err := io.Copy(hasher, storage); err != nil {
				_, _ = storage.Seek(0, io.SeekStart)
				abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "failed to read request body")
				return
			}
			payloadHash = hex.EncodeToString(hasher.Sum(nil))
			if _, err := storage.Seek(0, io.SeekStart); err != nil {
				abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "failed to read request body")
				return
			}
			body, err = io.ReadAll(io.LimitReader(storage, maxMaaSAdmissionInspectBytes))
			_, _ = storage.Seek(0, io.SeekStart)
			if err != nil {
				abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "failed to read request body")
				return
			}
			bodySize = storage.Size()

			if bodySize <= maxMaaSAdmissionInspectBytes {
				if len(bytes.TrimSpace(body)) > 0 {
					if err := common.Unmarshal(body, &payload); err != nil {
						abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "invalid JSON request body")
						return
					}
				}
			} else if fields, fieldErr := common.ReadBodyJSONFields(storage, "model", "max_completion_tokens", "max_output_tokens", "max_tokens"); fieldErr == nil && len(fields) == 4 {
				payload.Model = fields[0].String()
				if fields[1].Exists() {
					v := fields[1].Int()
					payload.MaxCompletionTokens = &v
				}
				if fields[2].Exists() {
					v := fields[2].Int()
					payload.MaxOutputTokens = &v
				}
				if fields[3].Exists() {
					v := fields[3].Int()
					payload.MaxTokens = &v
				}
			}
		}

		modelID := strings.TrimSpace(payload.Model)
		if modelID == "" {
			modelID = strings.TrimSpace(c.GetString("original_model"))
		}
		if modelID == "" {
			modelID = strings.TrimSpace(c.Param("model"))
		}

		maxTokens := payload.MaxCompletionTokens
		if maxTokens == nil {
			maxTokens = payload.MaxOutputTokens
		}
		if maxTokens == nil {
			maxTokens = payload.MaxTokens
		}

		requestID := strings.TrimSpace(c.GetHeader("X-Request-ID"))
		if requestID == "" {
			requestID = strings.TrimSpace(c.GetString(common.RequestIdKey))
		}
		rootRequestID := strings.TrimSpace(c.GetHeader("X-MaaS-Root-Request-ID"))
		if rootRequestID == "" {
			rootRequestID = requestID
		}
		parentRequestID := strings.TrimSpace(c.GetHeader("X-MaaS-Parent-Request-ID"))
		idempotencyKey := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
		scenario := strings.TrimSpace(c.GetHeader("X-MaaS-Scenario"))

		var headers map[string]string
		if c.Request != nil && len(c.Request.Header) > 0 {
			headers = make(map[string]string, len(c.Request.Header))
			for k, vals := range c.Request.Header {
				if len(vals) == 0 {
					continue
				}
				lower := strings.ToLower(k)
				if lower == "authorization" || lower == "cookie" || lower == "x-api-key" || lower == "x-goog-api-key" {
					continue
				}
				headers[k] = vals[0]
			}
		}

		effectiveSize := bodySize
		if effectiveSize <= 0 {
			effectiveSize = int64(len(body))
		}
		var estimatedPromptTokens int64
		if effectiveSize > 0 {
			estimatedPromptTokens = max(effectiveSize/4, int64(1))
		}

		if payloadHash == "" {
			payloadHash = maas.SHA256Hex("")
		}

		admissionSvc := maas.NewAdmissionService(model.DB, nil)
		admitted, err := admissionSvc.AdmitLanguageOperation(
			c.Request.Context(),
			maas.AdmitLanguageInput{
				Principal:             *principal,
				ModelID:               modelID,
				Operation:             operationType,
				Scenario:              scenario,
				RequestID:             requestID,
				RootRequestID:         rootRequestID,
				ParentRequestID:       parentRequestID,
				PayloadHash:           payloadHash,
				IdempotencyKey:        idempotencyKey,
				EstimatedPromptTokens: estimatedPromptTokens,
				MaxTokens:             maxTokens,
				Headers:               headers,
				Body:                  body,
			},
		)
		if err != nil {
			status := maas.HTTPStatus(err)
			code := maas.ErrorCode(err)
			msg := err.Error()
			if status == http.StatusServiceUnavailable {
				msg = "MaaS service is temporarily unavailable"
			} else if status >= http.StatusInternalServerError {
				msg = "internal server error"
			}
			abortMaaSJSON(c, status, code, msg)
			return
		}

		if admitted.Operation.PublicID != "" {
			c.Header("X-MaaS-Operation-ID", admitted.Operation.PublicID)
		}
		if admitted.Operation.RootRequestID != "" {
			c.Header("X-MaaS-Root-Request-ID", admitted.Operation.RootRequestID)
		}
		if admitted.Replayed {
			switch admitted.Operation.ExecutionState {
			case maas.ExecStateAdmitted, maas.ExecStateDispatching, maas.ExecStateQueued, maas.ExecStateRunning, maas.ExecStateCancelRequested, "executing":
				abortMaaSJSON(
					c,
					http.StatusConflict,
					"operation_in_progress",
					fmt.Sprintf("idempotent operation %s is still in progress (state: %s)", admitted.Operation.PublicID, admitted.Operation.ExecutionState),
				)
			default:
				abortMaaSJSON(
					c,
					http.StatusConflict,
					"idempotency_replay",
					fmt.Sprintf("idempotent operation %s has already reached state %s and will not be re-executed", admitted.Operation.PublicID, admitted.Operation.ExecutionState),
				)
			}
			return
		}

		service.GetChannelConstraints(c).AddPin(taskdto.ChannelPin{
			ChannelId: admitted.Binding.ChannelID,
			Source:    taskdto.PinSourceToken,
			Rank:      taskdto.PinRankToken,
			RetryMode: taskdto.PinRetrySingleAttempt,
		})
		if upstreamModel := strings.TrimSpace(admitted.Binding.UpstreamModel); upstreamModel != "" {
			c.Set(MaaSUpstreamModelContextKey, upstreamModel)
		}
		c.Set(MaaSRequestHeadersContextKey, headers)
		c.Set(MaaSRequestBodyContextKey, body)
		c.Set(MaaSEstimatedPromptTokensKey, estimatedPromptTokens)
		c.Set(MaaSOperationStartedAtKey, time.Now())
		c.Set(MaaSAdmittedOperationKey, admitted)

		defer func() {
			if c.GetBool(MaaSOperationFinalizedKey) {
				return
			}
			panicked := recover()
			status := 0
			if c.Writer != nil {
				status = c.Writer.Status()
			}
			clientDisconnected := c.Request != nil && c.Request.Context().Err() != nil
			if panicked != nil || c.IsAborted() || status >= http.StatusBadRequest || clientDisconnected {
				errCode := "handler_aborted"
				errMsg := "downstream handler aborted or failed before operation settlement"
				if panicked != nil {
					errCode = "handler_panic"
					errMsg = "downstream handler panicked before operation settlement"
					if status < http.StatusInternalServerError {
						status = http.StatusInternalServerError
					}
				} else if clientDisconnected && !c.IsAborted() && status < http.StatusBadRequest {
					errCode = "client_disconnected"
					errMsg = "client disconnected before operation settlement"
					if status == 0 {
						status = 499
					}
				}
				cleanupBase := context.Background()
				if c.Request != nil {
					cleanupBase = context.WithoutCancel(c.Request.Context())
				}
				cleanupCtx, cancel := context.WithTimeout(cleanupBase, 5*time.Second)
				defer cancel()
				_ = admissionSvc.FailAndReleaseLanguageOperation(cleanupCtx, maas.FailLanguageInput{
					OrganizationID: admitted.Operation.OrganizationID,
					OperationID:    admitted.Operation.ID,
					AttemptID:      admitted.Attempt.ID,
					HTTPStatus:     status,
					ErrorCode:      errCode,
					ErrorMessage:   errMsg,
					ReleaseReason:  "middleware_cleanup_guard",
				})
				c.Set(MaaSOperationFinalizedKey, true)
			}
			if panicked != nil {
				panic(panicked)
			}
		}()

		c.Next()
	}
}

// MaaSImageAdmission returns a thin host admission middleware for P3 image operations
// (image.generate / image.edit). Supports both JSON and multipart/form-data bodies
// without destructively consuming BodyStorage. Non-MaaS requests bypass immediately.
func MaaSImageAdmission(operationType string) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := MaaSPrincipalFromContext(c)
		if !ok {
			c.Next()
			return
		}

		var (
			body        []byte
			payloadHash string
			modelID     string
			imageCount  = 1
		)
		if c.Request != nil && c.Request.Body != nil {
			storage, err := common.GetBodyStorage(c)
			if err != nil {
				abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "failed to read request body")
				return
			}
			if _, err := storage.Seek(0, io.SeekStart); err != nil {
				abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "failed to read request body")
				return
			}
			hasher := sha256.New()
			if _, err := io.Copy(hasher, storage); err != nil {
				_, _ = storage.Seek(0, io.SeekStart)
				c.Request.Body = io.NopCloser(storage)
				abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "failed to read request body")
				return
			}
			payloadHash = hex.EncodeToString(hasher.Sum(nil))
			if _, err := storage.Seek(0, io.SeekStart); err != nil {
				abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "failed to read request body")
				return
			}
			c.Request.Body = io.NopCloser(storage)

			contentType := strings.ToLower(c.Request.Header.Get("Content-Type"))
			if strings.Contains(contentType, "multipart/form-data") {
				form, formErr := common.ParseMultipartFormReusable(c)
				if formErr != nil {
					_, _ = storage.Seek(0, io.SeekStart)
					c.Request.Body = io.NopCloser(storage)
					abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "invalid multipart form request body")
					return
				}
				defer form.RemoveAll()

				if vals := form.Value["model"]; len(vals) > 0 {
					modelID = strings.TrimSpace(vals[0])
				}
				if vals := form.Value["n"]; len(vals) > 0 {
					if rawN := strings.TrimSpace(vals[0]); rawN != "" {
						n, parseErr := strconv.Atoi(rawN)
						if parseErr != nil || n < 1 || n > kitdto.MaxImageN {
							abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", fmt.Sprintf("n must be an integer between 1 and %d", kitdto.MaxImageN))
							return
						}
						imageCount = max(imageCount, n)
					}
				}
				if vals := form.Value["parameters"]; len(vals) > 0 {
					if rawParams := strings.TrimSpace(vals[0]); rawParams != "" {
						var params struct {
							N *int `json:"n"`
						}
						if err := common.Unmarshal([]byte(rawParams), &params); err != nil {
							abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "invalid parameters field in multipart form")
							return
						}
						if params.N != nil {
							if *params.N < 1 || *params.N > kitdto.MaxImageN {
								abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", fmt.Sprintf("parameters.n must be an integer between 1 and %d", kitdto.MaxImageN))
								return
							}
							imageCount = max(imageCount, *params.N)
						}
					}
				}

				if len(form.Value) > 0 {
					formMap := make(map[string]any, len(form.Value))
					for k, vals := range form.Value {
						if len(vals) == 1 {
							formMap[k] = vals[0]
						} else if len(vals) > 1 {
							formMap[k] = vals
						}
					}
					if encoded, encErr := common.Marshal(formMap); encErr == nil && len(encoded) <= maxMaaSAdmissionInspectBytes {
						body = encoded
					}
				}
				_, _ = storage.Seek(0, io.SeekStart)
				c.Request.Body = io.NopCloser(storage)
			} else {
				body, err = io.ReadAll(io.LimitReader(storage, maxMaaSAdmissionInspectBytes))
				_, _ = storage.Seek(0, io.SeekStart)
				c.Request.Body = io.NopCloser(storage)
				if err != nil {
					abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "failed to read request body")
					return
				}
				bodySize := storage.Size()
				if bodySize <= maxMaaSAdmissionInspectBytes {
					if len(bytes.TrimSpace(body)) > 0 {
						var payload maasImageAdmissionPayload
						if err := common.Unmarshal(body, &payload); err != nil {
							abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "invalid JSON request body")
							return
						}
						modelID = strings.TrimSpace(payload.Model)
						if payload.N != nil {
							if *payload.N < 1 || *payload.N > kitdto.MaxImageN {
								abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", fmt.Sprintf("n must be an integer between 1 and %d", kitdto.MaxImageN))
								return
							}
							imageCount = max(imageCount, *payload.N)
						}
						if payload.Parameters != nil && payload.Parameters.N != nil {
							if *payload.Parameters.N < 1 || *payload.Parameters.N > kitdto.MaxImageN {
								abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", fmt.Sprintf("parameters.n must be an integer between 1 and %d", kitdto.MaxImageN))
								return
							}
							imageCount = max(imageCount, *payload.Parameters.N)
						}
					}
				} else if fields, fieldErr := common.ReadBodyJSONFields(storage, "model", "n", "parameters.n"); fieldErr == nil && len(fields) == 3 {
					_, _ = storage.Seek(0, io.SeekStart)
					c.Request.Body = io.NopCloser(storage)
					modelID = strings.TrimSpace(fields[0].String())
					if fields[1].Exists() {
						n, parseErr := strconv.Atoi(strings.TrimSpace(fields[1].Raw))
						if parseErr != nil || n < 1 || n > kitdto.MaxImageN {
							abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", fmt.Sprintf("n must be an integer between 1 and %d", kitdto.MaxImageN))
							return
						}
						imageCount = max(imageCount, n)
					}
					if fields[2].Exists() {
						n, parseErr := strconv.Atoi(strings.TrimSpace(fields[2].Raw))
						if parseErr != nil || n < 1 || n > kitdto.MaxImageN {
							abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", fmt.Sprintf("parameters.n must be an integer between 1 and %d", kitdto.MaxImageN))
							return
						}
						imageCount = max(imageCount, n)
					}
				} else {
					_, _ = storage.Seek(0, io.SeekStart)
					c.Request.Body = io.NopCloser(storage)
				}
			}
		}

		if modelID == "" {
			modelID = strings.TrimSpace(c.GetString("original_model"))
		}
		if modelID == "" {
			modelID = strings.TrimSpace(c.Param("model"))
		}

		requestID := strings.TrimSpace(c.GetHeader("X-Request-ID"))
		if requestID == "" {
			requestID = strings.TrimSpace(c.GetString(common.RequestIdKey))
		}
		rootRequestID := strings.TrimSpace(c.GetHeader("X-MaaS-Root-Request-ID"))
		if rootRequestID == "" {
			rootRequestID = requestID
		}
		parentRequestID := strings.TrimSpace(c.GetHeader("X-MaaS-Parent-Request-ID"))
		idempotencyKey := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
		scenario := strings.TrimSpace(c.GetHeader("X-MaaS-Scenario"))

		var headers map[string]string
		if c.Request != nil && len(c.Request.Header) > 0 {
			headers = make(map[string]string, len(c.Request.Header))
			for k, vals := range c.Request.Header {
				if len(vals) == 0 {
					continue
				}
				lower := strings.ToLower(k)
				if lower == "authorization" || lower == "cookie" || lower == "x-api-key" || lower == "x-goog-api-key" {
					continue
				}
				headers[k] = vals[0]
			}
		}

		if payloadHash == "" {
			payloadHash = maas.SHA256Hex("")
		}

		jobSvc := maas.NewJobService(model.DB, nil)
		admitted, err := jobSvc.AdmitImageOperation(
			c.Request.Context(),
			maas.AdmitImageInput{
				Principal:       *principal,
				ModelID:         modelID,
				Operation:       operationType,
				Scenario:        scenario,
				RequestID:       requestID,
				RootRequestID:   rootRequestID,
				ParentRequestID: parentRequestID,
				PayloadHash:     payloadHash,
				IdempotencyKey:  idempotencyKey,
				ImageCount:      imageCount,
				Headers:         headers,
				Body:            body,
				Async:           false,
			},
		)
		if err != nil {
			status := maas.HTTPStatus(err)
			code := maas.ErrorCode(err)
			msg := err.Error()
			if status == http.StatusServiceUnavailable {
				msg = "MaaS service is temporarily unavailable"
			} else if status >= http.StatusInternalServerError {
				msg = "internal server error"
			}
			abortMaaSJSON(c, status, code, msg)
			return
		}

		if admitted.Operation.PublicID != "" {
			c.Header("X-MaaS-Operation-ID", admitted.Operation.PublicID)
		}
		if admitted.Operation.RootRequestID != "" {
			c.Header("X-MaaS-Root-Request-ID", admitted.Operation.RootRequestID)
		}
		if admitted.Replayed {
			switch admitted.Operation.ExecutionState {
			case maas.ExecStateAdmitted, maas.ExecStateDispatching, maas.ExecStateQueued, maas.ExecStateRunning, maas.ExecStateCancelRequested, "executing":
				abortMaaSJSON(
					c,
					http.StatusConflict,
					"operation_in_progress",
					fmt.Sprintf("idempotent operation %s is still in progress (state: %s)", admitted.Operation.PublicID, admitted.Operation.ExecutionState),
				)
			default:
				abortMaaSJSON(
					c,
					http.StatusConflict,
					"idempotency_replay",
					fmt.Sprintf("idempotent operation %s has already reached state %s and will not be re-executed", admitted.Operation.PublicID, admitted.Operation.ExecutionState),
				)
			}
			return
		}

		service.GetChannelConstraints(c).AddPin(taskdto.ChannelPin{
			ChannelId: admitted.Binding.ChannelID,
			Source:    taskdto.PinSourceToken,
			Rank:      taskdto.PinRankToken,
			RetryMode: taskdto.PinRetrySingleAttempt,
		})
		if upstreamModel := strings.TrimSpace(admitted.Binding.UpstreamModel); upstreamModel != "" {
			c.Set(MaaSUpstreamModelContextKey, upstreamModel)
		}
		c.Set(MaaSRequestHeadersContextKey, headers)
		c.Set(MaaSRequestBodyContextKey, body)
		c.Set(MaaSReservedImageCountContextKey, imageCount)
		c.Set(MaaSOperationStartedAtKey, time.Now())
		c.Set(MaaSAdmittedOperationKey, admitted)

		admissionSvc := maas.NewAdmissionService(model.DB, nil)
		defer func() {
			if c.GetBool(MaaSOperationFinalizedKey) {
				return
			}
			panicked := recover()
			status := 0
			if c.Writer != nil {
				status = c.Writer.Status()
			}
			clientDisconnected := c.Request != nil && c.Request.Context().Err() != nil
			if panicked != nil || c.IsAborted() || status >= http.StatusBadRequest || clientDisconnected {
				errCode := "handler_aborted"
				errMsg := "downstream handler aborted or failed before operation settlement"
				if panicked != nil {
					errCode = "handler_panic"
					errMsg = "downstream handler panicked before operation settlement"
					if status < http.StatusInternalServerError {
						status = http.StatusInternalServerError
					}
				} else if clientDisconnected && !c.IsAborted() && status < http.StatusBadRequest {
					errCode = "client_disconnected"
					errMsg = "client disconnected before operation settlement"
					if status == 0 {
						status = 499
					}
				}
				cleanupBase := context.Background()
				if c.Request != nil {
					cleanupBase = context.WithoutCancel(c.Request.Context())
				}
				cleanupCtx, cancel := context.WithTimeout(cleanupBase, 5*time.Second)
				defer cancel()
				_ = admissionSvc.FailAndReleaseLanguageOperation(cleanupCtx, maas.FailLanguageInput{
					OrganizationID: admitted.Operation.OrganizationID,
					OperationID:    admitted.Operation.ID,
					AttemptID:      admitted.Attempt.ID,
					HTTPStatus:     status,
					ErrorCode:      errCode,
					ErrorMessage:   errMsg,
					ReleaseReason:  "middleware_cleanup_guard",
				})
				c.Set(MaaSOperationFinalizedKey, true)
			}
			if panicked != nil {
				panic(panicked)
			}
		}()

		c.Next()
	}
}
