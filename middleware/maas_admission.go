package middleware

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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
	// MaaSReservedAudioCharsContextKey stores the reserved audio input character count (int64) on the Gin context.
	MaaSReservedAudioCharsContextKey = "maas_reserved_audio_chars"
	// MaaSReservedAudioDurationContextKey stores the reserved audio duration in seconds (int64) on the Gin context.
	MaaSReservedAudioDurationContextKey = "maas_reserved_audio_duration_seconds"

	maxMaaSAdmissionInspectBytes = 64 * 1024
	maxMaaSAudioHeaderInspect    = 4096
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

type maasAudioSynthesizePayload struct {
	Model          string `json:"model"`
	Input          string `json:"input"`
	Voice          string `json:"voice"`
	ResponseFormat string `json:"response_format"`
}

// MaaSLanguageAdmissionByPath maps supported P2 language, P3 image, and P5 audio inference paths
// to their MaaS operation type and delegates to MaaSLanguageAdmission / MaaSImageAdmission / MaaSAudioAdmission.
// Non-MaaS requests bypass immediately with zero overhead.
func MaaSLanguageAdmissionByPath() gin.HandlerFunc {
	chatHandler := MaaSLanguageAdmission(maas.OperationChat)
	responsesHandler := MaaSLanguageAdmission(maas.OperationResponses)
	imageGenerateHandler := MaaSImageAdmission(maas.OperationImageGenerate)
	imageEditHandler := MaaSImageAdmission(maas.OperationImageEdit)
	audioSynthesizeHandler := MaaSAudioAdmission(maas.OperationAudioSynthesize)
	audioTranscribeHandler := MaaSAudioAdmission(maas.OperationAudioTranscribe)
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
		case "/v1/audio/speech":
			audioSynthesizeHandler(c)
		case "/v1/audio/transcriptions":
			audioTranscribeHandler(c)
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

type maasVideoAdmissionPayload struct {
	Model           string          `json:"model"`
	Seconds         json.RawMessage `json:"seconds"`
	DurationSeconds json.RawMessage `json:"duration_seconds"`
	InputAssetIDs   []string        `json:"input_asset_ids"`
}

func parseVideoDurationRaw(raw json.RawMessage) (int, bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return 0, false, nil
	}
	var intVal int
	if err := common.Unmarshal(trimmed, &intVal); err == nil {
		return intVal, true, nil
	}
	var strVal string
	if err := common.Unmarshal(trimmed, &strVal); err == nil {
		strVal = strings.TrimSpace(strVal)
		if strVal == "" {
			return 0, false, nil
		}
		v, err := strconv.Atoi(strVal)
		if err != nil {
			return 0, false, err
		}
		return v, true, nil
	}
	return 0, false, fmt.Errorf("invalid duration value")
}

func maasETagMatches(ifNoneMatch, etag string) bool {
	ifNoneMatch = strings.TrimSpace(ifNoneMatch)
	if ifNoneMatch == "" || etag == "" {
		return false
	}
	target := strings.TrimPrefix(etag, "W/")
	for candidate := range strings.SplitSeq(ifNoneMatch, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" {
			return true
		}
		if strings.TrimPrefix(candidate, "W/") == target {
			return true
		}
	}
	return false
}

// MaaSVideoAdmission handles POST /v1/videos for MaaS project keys via maas.JobService.CreateJob,
// returning standardized OpenAI-compatible video task JSON without touching legacy wallet or
// blocking on upstream providers. Non-MaaS requests bypass immediately with zero overhead.
func MaaSVideoAdmission() gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := MaaSPrincipalFromContext(c)
		if !ok {
			c.Next()
			return
		}

		var (
			body            []byte
			payloadHash     string
			modelID         string
			durationSeconds int
			inputAssetIDs   []string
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

				if len(form.File) > 0 {
					_, _ = storage.Seek(0, io.SeekStart)
					c.Request.Body = io.NopCloser(storage)
					abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "multipart file uploads are not supported on /v1/videos; upload media via /maas/v1/assets and pass input_asset_ids")
					return
				}

				if vals := form.Value["model"]; len(vals) > 0 {
					modelID = strings.TrimSpace(vals[0])
				}
				hasDur := false
				if vals := form.Value["duration_seconds"]; len(vals) > 0 && strings.TrimSpace(vals[0]) != "" {
					v, parseErr := strconv.Atoi(strings.TrimSpace(vals[0]))
					if parseErr != nil || v < -1 || v == 0 || v > maas.MaxVideoDurationSeconds {
						abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", fmt.Sprintf("duration_seconds must be -1 or an integer between 1 and %d", maas.MaxVideoDurationSeconds))
						return
					}
					durationSeconds = v
					hasDur = true
				}
				if vals := form.Value["seconds"]; len(vals) > 0 && strings.TrimSpace(vals[0]) != "" {
					v, parseErr := strconv.Atoi(strings.TrimSpace(vals[0]))
					if parseErr != nil || v < -1 || v == 0 || v > maas.MaxVideoDurationSeconds {
						abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", fmt.Sprintf("seconds must be -1 or an integer between 1 and %d", maas.MaxVideoDurationSeconds))
						return
					}
					if !hasDur {
						durationSeconds = v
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
				if len(bytes.TrimSpace(body)) > 0 {
					var payload maasVideoAdmissionPayload
					if err := common.Unmarshal(body, &payload); err != nil {
						abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "invalid JSON request body")
						return
					}
					modelID = strings.TrimSpace(payload.Model)
					inputAssetIDs = payload.InputAssetIDs
					durVal, hasDur, durErr := parseVideoDurationRaw(payload.DurationSeconds)
					if durErr != nil {
						abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "invalid duration_seconds field")
						return
					}
					secVal, hasSec, secErr := parseVideoDurationRaw(payload.Seconds)
					if secErr != nil {
						abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "invalid seconds field")
						return
					}
					if hasDur {
						if durVal < -1 || durVal == 0 || durVal > maas.MaxVideoDurationSeconds {
							abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", fmt.Sprintf("duration_seconds must be -1 or an integer between 1 and %d", maas.MaxVideoDurationSeconds))
							return
						}
						durationSeconds = durVal
					}
					if hasSec {
						if secVal < -1 || secVal == 0 || secVal > maas.MaxVideoDurationSeconds {
							abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", fmt.Sprintf("seconds must be -1 or an integer between 1 and %d", maas.MaxVideoDurationSeconds))
							return
						}
						if !hasDur {
							durationSeconds = secVal
						}
					}
				}
			}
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

		job, err := maas.NewJobService(model.DB, nil).CreateJob(
			c.Request.Context(),
			maas.CreateJobInput{
				Principal:       *principal,
				ModelID:         modelID,
				Operation:       maas.OperationVideoGenerate,
				Scenario:        scenario,
				RequestID:       requestID,
				RootRequestID:   rootRequestID,
				ParentRequestID: parentRequestID,
				IdempotencyKey:  idempotencyKey,
				PayloadHash:     payloadHash,
				DurationSeconds: durationSeconds,
				InputAssetIDs:   inputAssetIDs,
				Headers:         headers,
				Body:            body,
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

		if job.ID != "" {
			c.Header("X-MaaS-Operation-ID", job.ID)
		}
		c.Header("X-MaaS-Poll-After", strconv.Itoa(job.PollAfterSeconds))
		statusCode := http.StatusCreated
		if job.Replayed {
			statusCode = http.StatusOK
		}
		c.AbortWithStatusJSON(statusCode, gin.H{
			"id":         job.ID,
			"object":     "video",
			"status":     job.ExecutionState,
			"model":      job.RequestedModel,
			"created_at": job.CreatedAt,
		})
	}
}

// MaaSVideoRetrieve handles GET /v1/videos/:task_id for MaaS project keys strictly via the
// short-TTL singleflight JobStatusCache with zero upstream provider calls. Non-MaaS requests
// bypass immediately with zero overhead.
func MaaSVideoRetrieve() gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := MaaSPrincipalFromContext(c)
		if !ok {
			c.Next()
			return
		}

		taskID := strings.TrimSpace(c.Param("task_id"))
		if taskID == "" {
			abortMaaSJSON(c, http.StatusNotFound, "not_found", "video job not found")
			return
		}

		job, err := maas.DefaultJobStatusCache().GetOrLoad(
			c.Request.Context(),
			principal.OrganizationID,
			principal.ProjectID,
			taskID,
			func(ctx context.Context) (*maas.JobView, error) {
				return maas.NewJobService(model.DB, nil).GetJob(ctx, principal.OrganizationID, principal.ProjectID, 0, taskID)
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
		if principal.IsProjectKey() && job.ProjectKeyID != principal.ProjectKeyID {
			abortMaaSJSON(c, http.StatusNotFound, "not_found", "video job not found")
			return
		}
		if job.OperationType != maas.OperationVideoGenerate {
			abortMaaSJSON(c, http.StatusNotFound, "not_found", "video job not found")
			return
		}

		etag := fmt.Sprintf(`W/"%s-v%d"`, job.ID, job.Version)
		c.Header("ETag", etag)
		c.Header("X-MaaS-Poll-After", strconv.Itoa(job.PollAfterSeconds))
		if maasETagMatches(c.GetHeader("If-None-Match"), etag) {
			c.AbortWithStatus(http.StatusNotModified)
			return
		}

		resp := gin.H{
			"id":             job.ID,
			"object":         "video",
			"status":         job.ExecutionState,
			"model":          job.RequestedModel,
			"created_at":     job.CreatedAt,
			"updated_at":     job.UpdatedAt,
			"delivery_state": job.DeliveryState,
		}
		if job.ErrorCode != "" {
			resp["error_code"] = job.ErrorCode
		}
		if len(job.Assets) > 0 {
			resp["assets"] = job.Assets
		}
		c.AbortWithStatusJSON(http.StatusOK, resp)
	}
}

// extractAudioDurationSeconds derives a bounded ASR audio duration (in seconds) from
// WAV/RIFF header metadata (fmt ByteRate and data chunk size) with a deterministic
// fileSize/16000 fallback, clamped strictly to 1..maas.MaxASRAudioDurationSeconds.
func extractAudioDurationSeconds(header []byte, fileSize int64) int64 {
	if len(header) >= 44 && bytes.Equal(header[0:4], []byte("RIFF")) && bytes.Equal(header[8:12], []byte("WAVE")) {
		var byteRate uint64
		var dataSize uint64
		offset := 12
		for offset+8 <= len(header) {
			chunkID := header[offset : offset+4]
			chunkSize := uint64(binary.LittleEndian.Uint32(header[offset+4 : offset+8]))
			dataStart := offset + 8
			if bytes.Equal(chunkID, []byte("fmt ")) && chunkSize >= 16 && dataStart+16 <= len(header) {
				byteRate = uint64(binary.LittleEndian.Uint32(header[dataStart+8 : dataStart+12]))
			} else if bytes.Equal(chunkID, []byte("data")) {
				dataSize = chunkSize
				if byteRate > 0 {
					break
				}
			}
			padded := chunkSize + (chunkSize & 1)
			if padded > uint64(len(header)-dataStart) {
				break
			}
			offset = dataStart + int(padded)
		}
		if byteRate > 0 && dataSize > 0 {
			sec := dataSize / byteRate
			if dataSize%byteRate != 0 {
				sec++
			}
			if sec >= uint64(maas.MaxASRAudioDurationSeconds) {
				return maas.MaxASRAudioDurationSeconds
			}
			return max(int64(sec), int64(1))
		}
	}
	if fileSize <= 0 {
		return 1
	}
	estimated := max(fileSize/16000, int64(1))
	return min(estimated, maas.MaxASRAudioDurationSeconds)
}

// MaaSAudioAdmission returns a thin host admission middleware for P5 audio operations
// (audio.synthesize / audio.transcribe). Supports JSON (/v1/audio/speech) and
// multipart/form-data (/v1/audio/transcriptions) without destructively consuming
// BodyStorage. Non-MaaS requests bypass immediately with zero overhead.
func MaaSAudioAdmission(operationType string) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := MaaSPrincipalFromContext(c)
		if !ok {
			c.Next()
			return
		}

		if operationType != maas.OperationAudioSynthesize && operationType != maas.OperationAudioTranscribe {
			abortMaaSJSON(c, http.StatusServiceUnavailable, "invocation_not_ready", "unsupported audio operation")
			return
		}

		var (
			body                 []byte
			payloadHash          string
			modelID              string
			inputCharacters      int64
			audioDurationSeconds int64
			audioBytes           int64
			voice                string
			format               string
		)

		if c.Request == nil || c.Request.Body == nil {
			abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "request body is required")
			return
		}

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

		switch operationType {
		case maas.OperationAudioSynthesize:
			body, err = io.ReadAll(io.LimitReader(storage, maxMaaSAdmissionInspectBytes))
			_, _ = storage.Seek(0, io.SeekStart)
			c.Request.Body = io.NopCloser(storage)
			if err != nil {
				abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "failed to read request body")
				return
			}
			bodySize := storage.Size()
			if bodySize <= maxMaaSAdmissionInspectBytes {
				if len(bytes.TrimSpace(body)) == 0 {
					abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "invalid JSON request body")
					return
				}
				var payload maasAudioSynthesizePayload
				if err := common.Unmarshal(body, &payload); err != nil {
					abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "invalid JSON request body")
					return
				}
				modelID = strings.TrimSpace(payload.Model)
				voice = strings.TrimSpace(payload.Voice)
				format = strings.TrimSpace(payload.ResponseFormat)
				inputCharacters = int64(utf8.RuneCountInString(payload.Input))
			} else {
				fields, fieldErr := common.ReadBodyJSONFields(storage, "model", "input", "voice", "response_format", "speed")
				_, _ = storage.Seek(0, io.SeekStart)
				c.Request.Body = io.NopCloser(storage)
				if fieldErr != nil || len(fields) != 5 {
					abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "invalid JSON request body")
					return
				}
				modelID = strings.TrimSpace(fields[0].String())
				inputCharacters = int64(utf8.RuneCountInString(fields[1].String()))
				voice = strings.TrimSpace(fields[2].String())
				format = strings.TrimSpace(fields[3].String())

				meta := make(map[string]any, 4)
				if modelID != "" {
					meta["model"] = modelID
				}
				if voice != "" {
					meta["voice"] = voice
				}
				if format != "" {
					meta["response_format"] = format
				}
				if fields[4].Exists() {
					if speedVal := fields[4].Value(); speedVal != nil {
						meta["speed"] = speedVal
					}
				}
				if compact, encErr := common.Marshal(meta); encErr == nil {
					body = compact
				} else {
					body = nil
				}
			}
			if inputCharacters < 1 || inputCharacters > maas.MaxTTSInputCharacters {
				abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", fmt.Sprintf("input must contain between 1 and %d characters", maas.MaxTTSInputCharacters))
				return
			}

		case maas.OperationAudioTranscribe:
			contentType := strings.ToLower(c.Request.Header.Get("Content-Type"))
			if !strings.Contains(contentType, "multipart/form-data") {
				abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "multipart/form-data request body is required")
				return
			}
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
			if vals := form.Value["response_format"]; len(vals) > 0 {
				format = strings.TrimSpace(vals[0])
			}

			files := form.File["file"]
			if len(files) == 0 {
				_, _ = storage.Seek(0, io.SeekStart)
				c.Request.Body = io.NopCloser(storage)
				abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "audio file is required")
				return
			}
			fh := files[0]
			if fh.Size <= 0 || fh.Size > maas.MaxASRAudioBytes {
				_, _ = storage.Seek(0, io.SeekStart)
				c.Request.Body = io.NopCloser(storage)
				abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", fmt.Sprintf("audio file size must be between 1 and %d bytes", maas.MaxASRAudioBytes))
				return
			}
			f, openErr := fh.Open()
			if openErr != nil {
				_, _ = storage.Seek(0, io.SeekStart)
				c.Request.Body = io.NopCloser(storage)
				abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "failed to open uploaded audio file")
				return
			}
			var headerBuf [maxMaaSAudioHeaderInspect]byte
			n, readErr := io.ReadFull(f, headerBuf[:])
			_ = f.Close()
			if readErr != nil && !errors.Is(readErr, io.ErrUnexpectedEOF) && !errors.Is(readErr, io.EOF) {
				_, _ = storage.Seek(0, io.SeekStart)
				c.Request.Body = io.NopCloser(storage)
				abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", "failed to read uploaded audio file")
				return
			}
			mimeType := strings.TrimSpace(fh.Header.Get("Content-Type"))
			if sanityErr := maas.ValidateAudioHeaderSanity(mimeType, headerBuf[:min(n, 64)]); sanityErr != nil {
				_, _ = storage.Seek(0, io.SeekStart)
				c.Request.Body = io.NopCloser(storage)
				abortMaaSJSON(c, http.StatusBadRequest, "invalid_input", sanityErr.Error())
				return
			}
			audioBytes = fh.Size
			audioDurationSeconds = extractAudioDurationSeconds(headerBuf[:n], fh.Size)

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
		admitted, err := jobSvc.AdmitAudioOperation(
			c.Request.Context(),
			maas.AdmitAudioInput{
				Principal:            *principal,
				ModelID:              modelID,
				Operation:            operationType,
				Scenario:             scenario,
				RequestID:            requestID,
				RootRequestID:        rootRequestID,
				ParentRequestID:      parentRequestID,
				PayloadHash:          payloadHash,
				IdempotencyKey:       idempotencyKey,
				InputCharacters:      inputCharacters,
				AudioDurationSeconds: audioDurationSeconds,
				AudioBytes:           audioBytes,
				Voice:                voice,
				Format:               format,
				Headers:              headers,
				Body:                 body,
				Async:                false,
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
		c.Set(MaaSReservedAudioCharsContextKey, inputCharacters)
		c.Set(MaaSReservedAudioDurationContextKey, audioDurationSeconds)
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
