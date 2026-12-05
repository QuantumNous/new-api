package middleware

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/maas"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

const (
	// MaaSPrincipalContextKey stores the authenticated *maas.MaaSPrincipal on the Gin context.
	MaaSPrincipalContextKey = "maas_principal"
	// MaaSAdmittedOperationKey stores the admitted *maas.AdmittedLanguageOperation on the Gin context.
	MaaSAdmittedOperationKey = "maas_admitted_operation"
	// MaaSOperationFinalizedKey marks whether a downstream handler has settled or released the admitted operation.
	MaaSOperationFinalizedKey = "maas_operation_finalized"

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
				PayloadHash:           maas.SHA256Hex(string(body)),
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
		c.Set(MaaSAdmittedOperationKey, admitted)
		c.Next()

		if !c.GetBool(MaaSOperationFinalizedKey) && !admitted.Replayed {
			status := c.Writer.Status()
			if c.IsAborted() || status >= http.StatusInternalServerError {
				cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 5*time.Second)
				defer cancel()
				_ = admissionSvc.FailAndReleaseLanguageOperation(cleanupCtx, maas.FailLanguageInput{
					OrganizationID: admitted.Operation.OrganizationID,
					OperationID:    admitted.Operation.ID,
					AttemptID:      admitted.Attempt.ID,
					HTTPStatus:     status,
					ErrorCode:      "handler_aborted",
					ErrorMessage:   "downstream handler aborted or failed before operation settlement",
					ReleaseReason:  "middleware_cleanup_guard",
				})
			}
		}
	}
}
