package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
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

const maxMaaSImageResponseBytes = 64 * 1024 * 1024

// ExecuteMaaSImageJob dispatches an admitted async MaaS P3 image generation or edit job
// to the bound upstream channel using an OpenAI-compatible HTTP request and parses the
// actual image payloads (URLs and b64_json counts) without relying on data.#.
func ExecuteMaaSImageJob(ctx context.Context, req maas.ImageJobExecutionRequest) (*maas.ImageJobExecutionResult, error) {
	if req.ChannelID <= 0 {
		return nil, fmt.Errorf("%w: channel_id must be positive", maas.ErrInvalidInput)
	}
	if model.DB == nil {
		return nil, fmt.Errorf("%w: channel database is unavailable", maas.ErrMaaSUnavailable)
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

	endpointPath := "/images/generations"
	if req.Operation == maas.OperationImageEdit {
		endpointPath = "/images/edits"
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
		"image_count",
		"input_asset_ids",
		"idempotency_key",
		"parent_request_id",
	} {
		delete(payload, envelopeKey)
	}
	if upstreamModel := strings.TrimSpace(req.UpstreamModel); upstreamModel != "" {
		payload["model"] = upstreamModel
	}
	imageCount := min(max(req.ImageCount, 1), maas.MaxImageCount)
	payload["n"] = imageCount

	bodyBytes, err := common.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("%w: marshal upstream image request: %v", maas.ErrInvalidInput, err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: build upstream image request: %v", maas.ErrInvalidInput, err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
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
		return nil, fmt.Errorf("%w: upstream image request failed: %v", maas.ErrMaaSUnavailable, err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxMaaSImageResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read upstream image response: %v", maas.ErrMaaSUnavailable, err)
	}
	if len(respBody) > maxMaaSImageResponseBytes {
		return nil, fmt.Errorf("%w: upstream image response exceeds %d bytes", maas.ErrMaaSUnavailable, maxMaaSImageResponseBytes)
	}

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return nil, fmt.Errorf("%w: upstream image endpoint returned status %d", maas.ErrMaaSUnavailable, resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%w: upstream image endpoint returned status %d", maas.ErrInvalidInput, resp.StatusCode)
	}

	providerReqID := strings.TrimSpace(resp.Header.Get("X-Request-Id"))
	if providerReqID == "" {
		providerReqID = strings.TrimSpace(resp.Header.Get("Request-Id"))
	}

	actualCount, outputURLs, b64OnlyCount := parseMaaSOpenAIImagePayloads(respBody)
	return &maas.ImageJobExecutionResult{
		ProviderRequestID: providerReqID,
		HTTPStatus:        resp.StatusCode,
		LatencyMs:         latencyMs,
		ActualImageCount:  actualCount,
		OutputURLs:        outputURLs,
		OutputBase64Count: b64OnlyCount,
	}, nil
}

// parseMaaSOpenAIImagePayloads counts billable image payloads in an OpenAI-format response
// following the billing rule: an object-shaped data counts as 1 when it has a non-empty url
// or b64_json, and an array-shaped data counts max(non-empty url entries, non-empty b64_json
// entries). Entries carrying only revised_prompt or empty strings bill nothing.
func parseMaaSOpenAIImagePayloads(respBody []byte) (int, []string, int) {
	data := ojson.GetBytesNoCopy(respBody, "data")
	if data.IsObject() {
		urlVal, hasURL := nonEmptyOJSONString(data, "url")
		_, hasB64 := nonEmptyOJSONString(data, "b64_json")
		var urls []string
		if hasURL {
			urls = []string{urlVal}
		}
		if hasURL || hasB64 {
			b64Only := 0
			if hasB64 && !hasURL {
				b64Only = 1
			}
			return 1, urls, b64Only
		}
		return 0, nil, 0
	}
	if !data.IsArray() {
		return 0, nil, 0
	}

	var (
		urlCount int
		b64Count int
		b64Only  int
		urls     []string
	)
	data.ForEach(func(_, item ojson.Result) bool {
		urlVal, hasURL := nonEmptyOJSONString(item, "url")
		_, hasB64 := nonEmptyOJSONString(item, "b64_json")
		if hasURL {
			urlCount++
			urls = append(urls, urlVal)
		}
		if hasB64 {
			b64Count++
			if !hasURL {
				b64Only++
			}
		}
		return true
	})
	return max(urlCount, b64Count), urls, b64Only
}

func nonEmptyOJSONString(item ojson.Result, field string) (string, bool) {
	val := item.Get(field)
	if val.Type != ojson.String {
		return "", false
	}
	trimmed := strings.TrimSpace(val.Str)
	if trimmed == "" {
		return "", false
	}
	return trimmed, true
}
