package service

import (
	"context"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/maas"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

const (
	maasAdmittedOperationContextKey     = "maas_admitted_operation"
	maasOperationFinalizedKey           = "maas_operation_finalized"
	maasOperationStartedAtKey           = "maas_operation_started_at"
	maasRequestHeadersContextKey        = "maas_request_headers"
	maasRequestBodyContextKey           = "maas_request_body"
	maasReservedAudioCharsContextKey    = "maas_reserved_audio_chars"
	maasReservedAudioDurationContextKey = "maas_reserved_audio_duration_seconds"
)

func maasAdmittedOperation(c *gin.Context) (*maas.AdmittedLanguageOperation, bool) {
	if c == nil {
		return nil, false
	}
	val, exists := c.Get(maasAdmittedOperationContextKey)
	if !exists || val == nil {
		return nil, false
	}
	admitted, ok := val.(*maas.AdmittedLanguageOperation)
	if !ok || admitted == nil {
		return nil, false
	}
	return admitted, true
}

// HasMaaSAdmittedOperation reports whether the current Gin context carries an
// admitted P2 MaaS language operation.
func HasMaaSAdmittedOperation(c *gin.Context) bool {
	_, ok := maasAdmittedOperation(c)
	return ok
}

func maasOperationTimings(c *gin.Context, relayInfo *relaycommon.RelayInfo) (latencyMs int64, ttftMs int64) {
	var startedAt time.Time
	if c != nil {
		if val, exists := c.Get(maasOperationStartedAtKey); exists {
			if t, ok := val.(time.Time); ok {
				startedAt = t
			}
		}
	}
	if startedAt.IsZero() && relayInfo != nil && !relayInfo.StartTime.IsZero() {
		startedAt = relayInfo.StartTime
	}
	if !startedAt.IsZero() {
		latencyMs = max(time.Since(startedAt).Milliseconds(), int64(0))
		if relayInfo != nil && !relayInfo.FirstResponseTime.IsZero() {
			ttftMs = max(relayInfo.FirstResponseTime.Sub(startedAt).Milliseconds(), int64(0))
		}
	}
	return latencyMs, ttftMs
}

func maasOperationContext(c *gin.Context) (context.Context, context.CancelFunc) {
	base := context.Background()
	if c != nil && c.Request != nil {
		base = context.WithoutCancel(c.Request.Context())
	}
	return context.WithTimeout(base, 5*time.Second)
}

// SettleMaaSAdmittedOperation settles an admitted P2 MaaS language operation using
// upstream usage metrics without mutating legacy user/token quota tables.
func SettleMaaSAdmittedOperation(c *gin.Context, relayInfo *relaycommon.RelayInfo, usage *dto.Usage, isClaude bool) {
	admitted, ok := maasAdmittedOperation(c)
	if !ok {
		return
	}

	var (
		promptTokens        int64
		completionTokens    int64
		cacheReadTokens     int64
		cacheCreationTokens int64
		cacheCreation1h     int64
		cacheCreation12h    int64
		imageInputTokens    int64
		imageCacheTokens    int64
		imageOutputTokens   int64
		audioInputTokens    int64
		audioOutputTokens   int64
		contextLength       int64
	)
	if usage != nil {
		promptTokens = max(int64(usage.PromptTokens), int64(0))
		if promptTokens == 0 && usage.InputTokens > 0 {
			promptTokens = int64(usage.InputTokens)
		}
		completionTokens = max(int64(usage.CompletionTokens), int64(0))
		if completionTokens == 0 && usage.OutputTokens > 0 {
			completionTokens = int64(usage.OutputTokens)
		}

		cacheReadTokens = max(
			int64(usage.PromptTokensDetails.CachedTokens),
			int64(usage.PromptCacheHitTokens),
			int64(0),
		)
		if usage.InputTokensDetails != nil {
			cacheReadTokens = max(cacheReadTokens, int64(usage.InputTokensDetails.CachedTokens))
		}

		totalCacheCreation := usage.PromptTokensDetails.CacheCreationTokensTotal()
		if usage.InputTokensDetails != nil {
			totalCacheCreation = max(totalCacheCreation, usage.InputTokensDetails.CacheCreationTokensTotal())
		}
		split5m, split1h := relayconvert.NormalizeCacheCreationSplit(
			max(totalCacheCreation, 0),
			max(usage.ClaudeCacheCreation5mTokens, 0),
			max(usage.ClaudeCacheCreation1hTokens, 0),
		)
		cacheCreationTokens = int64(split5m)
		cacheCreation1h = int64(split1h)

		cacheCreation12h = max(int64(usage.PromptTokensDetails.CacheWrite12hTokens()), int64(0))
		if usage.InputTokensDetails != nil {
			cacheCreation12h = max(cacheCreation12h, int64(usage.InputTokensDetails.CacheWrite12hTokens()))
		}
		if cacheCreationTokens >= cacheCreation12h {
			cacheCreationTokens -= cacheCreation12h
		} else {
			cacheCreation12h = cacheCreationTokens
			cacheCreationTokens = 0
		}

		imageInputTokens = max(int64(usage.PromptTokensDetails.ImageTokens), int64(0))
		if usage.InputTokensDetails != nil {
			imageInputTokens = max(imageInputTokens, int64(usage.InputTokensDetails.ImageTokens))
		}
		audioInputTokens = max(int64(usage.PromptTokensDetails.AudioTokens), int64(0))
		if usage.InputTokensDetails != nil {
			audioInputTokens = max(audioInputTokens, int64(usage.InputTokensDetails.AudioTokens))
		}
		imageOutputTokens = max(int64(usage.CompletionTokenDetails.ImageTokens), int64(0))
		if usage.OutputTokensDetails != nil {
			imageOutputTokens = max(imageOutputTokens, int64(usage.OutputTokensDetails.ImageTokens))
		}
		audioOutputTokens = max(int64(usage.CompletionTokenDetails.AudioTokens), int64(0))
		if usage.OutputTokensDetails != nil {
			audioOutputTokens = max(audioOutputTokens, int64(usage.OutputTokensDetails.AudioTokens))
		}

		if !isClaude {
			details := usage.PromptTokensDetails.CachedTokensDetails
			if details == nil && usage.InputTokensDetails != nil {
				details = usage.InputTokensDetails.CachedTokensDetails
			}
			if details != nil && details.ImageTokens != nil {
				cachedImage := int64(*details.ImageTokens)
				valid := cachedImage >= 0 && cacheReadTokens >= cachedImage && imageInputTokens >= cachedImage &&
					cacheReadTokens <= promptTokens && imageInputTokens <= promptTokens-(cacheReadTokens-cachedImage)
				if valid {
					remaining := cacheReadTokens - cachedImage
					for _, count := range []*int{details.TextTokens, details.AudioTokens} {
						if count == nil {
							continue
						}
						if *count < 0 || int64(*count) > remaining {
							valid = false
							break
						}
						remaining -= int64(*count)
					}
				}
				if valid {
					imageCacheTokens = cachedImage
					cacheReadTokens -= imageCacheTokens
					imageInputTokens -= imageCacheTokens
				} else {
					common.SysError(common.LogText("invalid image cache token breakdown; using aggregate cache billing"))
				}
			}
		}

		if isClaude {
			// Claude reports prompt_tokens exclusive of cache read/creation tokens;
			// SettleLanguageOperation evaluates expressions using inclusive prompt_tokens.
			promptTokens += cacheReadTokens + cacheCreationTokens + cacheCreation1h + cacheCreation12h
		}
		contextLength = promptTokens
	}

	var (
		reqHeaders map[string]string
		reqBody    []byte
	)
	if c != nil {
		if val, exists := c.Get(maasRequestHeadersContextKey); exists {
			if h, ok := val.(map[string]string); ok {
				reqHeaders = h
			}
		}
		if val, exists := c.Get(maasRequestBodyContextKey); exists {
			if b, ok := val.([]byte); ok {
				reqBody = b
			}
		}
	}

	latencyMs, ttftMs := maasOperationTimings(c, relayInfo)
	httpStatus := http.StatusOK
	if c != nil && c.Writer != nil && c.Writer.Status() > 0 {
		httpStatus = c.Writer.Status()
	}

	ctx, cancel := maasOperationContext(c)
	defer cancel()

	if admitted.Operation.OperationType == maas.OperationAudioSynthesize || admitted.Operation.OperationType == maas.OperationAudioTranscribe {
		var actualCharacters int64
		var actualDurationSeconds int64
		if c != nil {
			if val, exists := c.Get(maasReservedAudioCharsContextKey); exists {
				if chars, ok := val.(int64); ok && chars > 0 {
					actualCharacters = min(chars, maas.MaxTTSInputCharacters)
				}
			}
			if admitted.Operation.OperationType == maas.OperationAudioTranscribe {
				if dur := c.GetInt64(maasReservedAudioDurationContextKey); dur > 0 {
					actualDurationSeconds = min(dur, maas.MaxASRAudioDurationSeconds)
				}
			}
		}
		_, err := maas.NewJobService(model.DB, nil).SettleAudioOperation(ctx, maas.SettleAudioInput{
			OrganizationID:        admitted.Operation.OrganizationID,
			OperationID:           admitted.Operation.ID,
			AttemptID:             admitted.Attempt.ID,
			HTTPStatus:            httpStatus,
			LatencyMs:             latencyMs,
			ActualCharacters:      actualCharacters,
			ActualDurationSeconds: actualDurationSeconds,
			PromptTokens:          promptTokens,
			CompletionTokens:      completionTokens,
			AudioInputTokens:      audioInputTokens,
			AudioOutputTokens:     audioOutputTokens,
			Headers:               reqHeaders,
			Body:                  reqBody,
		})
		if c != nil {
			c.Set(maasOperationFinalizedKey, true)
		}
		if err != nil {
			common.SysError(common.LogText("failed to settle MaaS audio operation %d: %v", admitted.Operation.ID, err))
		}
		return
	}

	_, err := maas.NewAdmissionService(model.DB, nil).SettleLanguageOperation(ctx, maas.SettleLanguageInput{
		OrganizationID:      admitted.Operation.OrganizationID,
		OperationID:         admitted.Operation.ID,
		AttemptID:           admitted.Attempt.ID,
		HTTPStatus:          httpStatus,
		LatencyMs:           latencyMs,
		TTFTMs:              ttftMs,
		PromptTokens:        promptTokens,
		CompletionTokens:    completionTokens,
		ContextLength:       contextLength,
		CacheReadTokens:     cacheReadTokens,
		CacheCreationTokens: cacheCreationTokens,
		CacheCreation1h:     cacheCreation1h,
		CacheCreation12h:    cacheCreation12h,
		ImageInputTokens:    imageInputTokens,
		ImageCacheTokens:    imageCacheTokens,
		ImageOutputTokens:   imageOutputTokens,
		AudioInputTokens:    audioInputTokens,
		AudioOutputTokens:   audioOutputTokens,
		Headers:             reqHeaders,
		Body:                reqBody,
	})
	if c != nil {
		c.Set(maasOperationFinalizedKey, true)
	}
	if err != nil {
		common.SysError(common.LogText("failed to settle MaaS operation %d: %v", admitted.Operation.ID, err))
	}
}

// SettleMaaSAdmittedImageOperation settles an admitted P3 MaaS image operation
// using the payload-derived actual image count without mutating legacy quota tables.
func SettleMaaSAdmittedImageOperation(c *gin.Context, relayInfo *relaycommon.RelayInfo, actualImageCount int) {
	admitted, ok := maasAdmittedOperation(c)
	if !ok {
		return
	}

	if relayInfo != nil {
		if relayInfo.BillingImageCount != nil {
			actualImageCount = *relayInfo.BillingImageCount
		} else if actualImageCount <= 0 {
			if count, hasN := relayInfo.PriceData.OtherRatios()["n"]; hasN && relayInfo.PriceData.UsePrice && count >= 1 && count <= dto.MaxImageN {
				actualImageCount = common.QuotaRound(count)
			} else {
				actualImageCount = relayInfo.RequestedImageCount()
			}
		}
	}

	var (
		reqHeaders map[string]string
		reqBody    []byte
	)
	if c != nil {
		if val, exists := c.Get(maasRequestHeadersContextKey); exists {
			if h, ok := val.(map[string]string); ok {
				reqHeaders = h
			}
		}
		if val, exists := c.Get(maasRequestBodyContextKey); exists {
			if b, ok := val.([]byte); ok {
				reqBody = b
			}
		}
	}

	latencyMs, _ := maasOperationTimings(c, relayInfo)
	httpStatus := http.StatusOK
	if c != nil && c.Writer != nil && c.Writer.Status() > 0 {
		httpStatus = c.Writer.Status()
	}

	ctx, cancel := maasOperationContext(c)
	defer cancel()

	_, err := maas.NewJobService(model.DB, nil).SettleImageOperation(ctx, maas.SettleImageInput{
		OrganizationID:   admitted.Operation.OrganizationID,
		OperationID:      admitted.Operation.ID,
		AttemptID:        admitted.Attempt.ID,
		HTTPStatus:       httpStatus,
		LatencyMs:        latencyMs,
		ActualImageCount: actualImageCount,
		Headers:          reqHeaders,
		Body:             reqBody,
	})
	if c != nil {
		c.Set(maasOperationFinalizedKey, true)
	}
	if err != nil {
		common.SysError(common.LogText("failed to settle MaaS image operation %d: %v", admitted.Operation.ID, err))
	}
}

// FailAndReleaseMaaSAdmittedOperation records a failed P2 MaaS language operation
// and releases its fund reservation without touching legacy quota tables.
func FailAndReleaseMaaSAdmittedOperation(c *gin.Context, relayInfo *relaycommon.RelayInfo, apiErr *types.NewAPIError) {
	admitted, ok := maasAdmittedOperation(c)
	if !ok {
		return
	}

	httpStatus := http.StatusBadGateway
	errCode := "upstream_error"
	errMsg := "upstream request failed"
	if apiErr != nil {
		if apiErr.StatusCode > 0 {
			httpStatus = apiErr.StatusCode
		}
		if code := string(apiErr.GetErrorCode()); code != "" {
			errCode = code
		}
		if msg := apiErr.Error(); msg != "" {
			errMsg = msg
		}
	} else if c != nil && c.Writer != nil && c.Writer.Status() > 0 {
		httpStatus = c.Writer.Status()
	}

	latencyMs, ttftMs := maasOperationTimings(c, relayInfo)
	ctx, cancel := maasOperationContext(c)
	defer cancel()

	err := maas.NewAdmissionService(model.DB, nil).FailAndReleaseLanguageOperation(ctx, maas.FailLanguageInput{
		OrganizationID: admitted.Operation.OrganizationID,
		OperationID:    admitted.Operation.ID,
		AttemptID:      admitted.Attempt.ID,
		HTTPStatus:     httpStatus,
		LatencyMs:      latencyMs,
		TTFTMs:         ttftMs,
		ErrorCode:      errCode,
		ErrorMessage:   errMsg,
		ReleaseReason:  "relay_failed",
	})
	if c != nil {
		c.Set(maasOperationFinalizedKey, true)
	}
	if err != nil {
		common.SysError(common.LogText("failed to fail/release MaaS operation %d: %v", admitted.Operation.ID, err))
	}
}
