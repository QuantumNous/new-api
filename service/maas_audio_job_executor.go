package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/ext/maas"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

const maxMaaSAudioResponseBytes = 64 * 1024 * 1024

// ExecuteMaaSAudioJob dispatches an admitted async MaaS P5 audio synthesis (TTS) or
// transcription (ASR) job to the bound upstream channel via an OpenAI-compatible HTTP
// endpoint and returns a bounded AudioJobExecutionResult for deterministic settlement.
func ExecuteMaaSAudioJob(ctx context.Context, req maas.AudioJobExecutionRequest) (*maas.AudioJobExecutionResult, error) {
	if req.ChannelID <= 0 {
		return nil, fmt.Errorf("%w: channel_id must be positive", maas.ErrInvalidInput)
	}
	if model.DB == nil {
		return nil, fmt.Errorf("%w: channel database is unavailable", maas.ErrMaaSUnavailable)
	}

	var endpointPath string
	switch strings.TrimSpace(req.Operation) {
	case maas.OperationAudioSynthesize:
		endpointPath = "/audio/speech"
	case maas.OperationAudioTranscribe:
		endpointPath = "/audio/transcriptions"
	default:
		return nil, fmt.Errorf("%w: unsupported audio operation %q", maas.ErrInvalidInput, req.Operation)
	}

	ch, err := model.GetChannelById(req.ChannelID, true)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: channel %d not found", maas.ErrNotFound, req.ChannelID)
		}
		return nil, fmt.Errorf("%w: load channel %d: %v", maas.ErrMaaSUnavailable, req.ChannelID, err)
	}
	if ch.Status != common.ChannelStatusEnabled {
		return nil, fmt.Errorf("%w: channel %d is disabled", maas.ErrMaaSUnavailable, req.ChannelID)
	}

	baseURL := strings.TrimSpace(ch.GetBaseURL())
	if baseURL == "" {
		baseURL = strings.TrimSpace(constant.GetChannelBaseURL(ch.Type))
	}
	baseURL = strings.TrimRight(baseURL, "/")
	if baseURL == "" {
		return nil, fmt.Errorf("%w: channel %d has no base URL configured", maas.ErrInvalidInput, req.ChannelID)
	}

	apiKey := strings.TrimSpace(ch.Key)
	if ch.ChannelInfo.IsMultiKey {
		nextKey, _, keyErr := ch.GetNextEnabledKey()
		if keyErr != nil {
			return nil, fmt.Errorf("%w: channel %d has no enabled key", maas.ErrMaaSUnavailable, req.ChannelID)
		}
		apiKey = strings.TrimSpace(nextKey)
	}

	if !strings.HasSuffix(baseURL, "/v1") {
		endpointPath = "/v1" + endpointPath
	}
	targetURL := baseURL + endpointPath

	payload := make(map[string]any)
	if raw := strings.TrimSpace(req.RequestBody); raw != "" {
		_ = common.UnmarshalJsonStr(raw, &payload)
	}
	for _, envelopeKey := range []string{
		"model_id",
		"operation",
		"scenario",
		"input_characters",
		"audio_duration_seconds",
		"duration_seconds",
		"seconds",
		"audio_bytes",
		"input_asset_ids",
		"idempotency_key",
		"parent_request_id",
	} {
		delete(payload, envelopeKey)
	}
	if upstreamModel := strings.TrimSpace(req.UpstreamModel); upstreamModel != "" {
		payload["model"] = upstreamModel
	}
	if req.Operation == maas.OperationAudioSynthesize {
		if voice := strings.TrimSpace(req.Voice); voice != "" {
			if _, exists := payload["voice"]; !exists {
				payload["voice"] = voice
			}
		}
		if format := strings.TrimSpace(req.Format); format != "" {
			if _, exists := payload["response_format"]; !exists {
				payload["response_format"] = format
			}
		}
	}

	bodyBytes, err := common.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("%w: marshal upstream audio request: %v", maas.ErrInvalidInput, err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: build upstream audio request: %v", maas.ErrInvalidInput, err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if req.Operation == maas.OperationAudioTranscribe {
		httpReq.Header.Set("Accept", "application/json")
	}
	if apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	}

	client := GetHttpClient()
	if client == nil {
		client = http.DefaultClient
	}

	start := time.Now()
	resp, err := client.Do(httpReq)
	latencyMs := time.Since(start).Milliseconds()
	if err != nil {
		return nil, fmt.Errorf("%w: upstream audio request failed: %v", maas.ErrMaaSUnavailable, err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxMaaSAudioResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read upstream audio response: %v", maas.ErrMaaSUnavailable, err)
	}
	if len(respBody) > maxMaaSAudioResponseBytes {
		return nil, fmt.Errorf("%w: upstream audio response exceeds %d bytes", maas.ErrMaaSUnavailable, maxMaaSAudioResponseBytes)
	}

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return nil, fmt.Errorf("%w: upstream audio endpoint returned status %d", maas.ErrMaaSUnavailable, resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%w: upstream audio endpoint returned status %d", maas.ErrInvalidInput, resp.StatusCode)
	}

	providerReqID := strings.TrimSpace(resp.Header.Get("X-Request-Id"))
	if providerReqID == "" {
		providerReqID = strings.TrimSpace(resp.Header.Get("Request-Id"))
	}

	result := &maas.AudioJobExecutionResult{
		ProviderRequestID: providerReqID,
		HTTPStatus:        resp.StatusCode,
		LatencyMs:         latencyMs,
	}

	switch req.Operation {
	case maas.OperationAudioSynthesize:
		result.OutputAudioBytes = int64(len(respBody))
		if req.InputCharacters > 0 {
			result.ActualCharacters = min(req.InputCharacters, maas.MaxTTSInputCharacters)
		}
		if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "application/json") {
			parseMaaSAudioUsageTokens(respBody, result)
		}
	case maas.OperationAudioTranscribe:
		result.ActualDurationSeconds = parseMaaSAudioDurationSeconds(respBody)
		parseMaaSAudioUsageTokens(respBody, result)
	}

	return result, nil
}

func parseMaaSAudioDurationSeconds(respBody []byte) int64 {
	for _, path := range []string{"duration", "usage.seconds", "usage.audio_seconds"} {
		v := ojson.GetBytesNoCopy(respBody, path)
		if v.Type != ojson.Number {
			continue
		}
		f := v.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
			continue
		}
		rounded, clamp := common.QuotaRoundChecked(math.Ceil(f))
		if clamp != nil || int64(rounded) > maas.MaxASRAudioDurationSeconds {
			return maas.MaxASRAudioDurationSeconds
		}
		if rounded > 0 {
			return int64(rounded)
		}
	}
	return 0
}

func parseMaaSAudioUsageTokens(respBody []byte, result *maas.AudioJobExecutionResult) {
	result.PromptTokens = firstBoundedAudioTokenCount(respBody, "usage.prompt_tokens", "usage.input_tokens")
	result.CompletionTokens = firstBoundedAudioTokenCount(respBody, "usage.completion_tokens", "usage.output_tokens")
	result.AudioInputTokens = firstBoundedAudioTokenCount(respBody, "usage.prompt_tokens_details.audio_tokens", "usage.input_token_details.audio_tokens")
	result.AudioOutputTokens = firstBoundedAudioTokenCount(respBody, "usage.completion_tokens_details.audio_tokens", "usage.output_token_details.audio_tokens")
}

func firstBoundedAudioTokenCount(respBody []byte, paths ...string) int64 {
	for _, path := range paths {
		v := ojson.GetBytesNoCopy(respBody, path)
		if v.Type != ojson.Number {
			continue
		}
		f := v.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
			continue
		}
		rounded, _ := common.QuotaRoundChecked(f)
		if rounded > 0 {
			return int64(rounded)
		}
	}
	return 0
}
