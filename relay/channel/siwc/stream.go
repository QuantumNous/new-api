package siwc

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

type StreamError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *StreamError) Error() string { return e.Message }

func (e *StreamError) Status() int {
	switch e.Code {
	case "subscription_sharing_usage_limit_exceeded":
		return http.StatusTooManyRequests
	case "subscription_sharing_user_unavailable", "subscription_sharing_usage_unavailable":
		return http.StatusServiceUnavailable
	case "subscription_sharing_invalid_user":
		return http.StatusUnauthorized
	case "subscription_sharing_unsupported_capability":
		return http.StatusBadRequest
	case "subscription_sharing_user_not_eligible", "subscription_sharing_route_not_supported", "chatpass_v2_scope_not_authorized", "chatpass_v2_invalid_authorization_context":
		return http.StatusForbidden
	default:
		return http.StatusBadGateway
	}
}

// AggregateResponses reconstructs a non-streaming Responses result from the
// mandatory SIWC SSE stream. Missing terminal events fail closed.
func AggregateResponses(src io.Reader) ([]byte, error) {
	scanner := bufio.NewScanner(src)
	scanner.Buffer(make([]byte, 4096), 16<<20)
	items := map[int]any{}
	var data []string
	process := func() ([]byte, error) {
		if len(data) == 0 {
			return nil, nil
		}
		raw := strings.Join(data, "\n")
		data = nil
		if raw == "[DONE]" {
			return nil, nil
		}
		var event struct {
			Type        string         `json:"type"`
			OutputIndex *int           `json:"output_index"`
			Item        map[string]any `json:"item"`
			Response    map[string]any `json:"response"`
			Code        string         `json:"code"`
			Message     string         `json:"message"`
			Error       *StreamError   `json:"error"`
		}
		if err := common.Unmarshal([]byte(raw), &event); err != nil || event.Type == "" {
			return nil, errors.New("invalid SIWC stream event")
		}
		switch event.Type {
		case "response.output_item.done":
			if event.OutputIndex != nil && event.Item != nil {
				items[*event.OutputIndex] = event.Item
			}
		case "response.failed", "response.error", "error":
			failure := event.Error
			if rawError, ok := event.Response["error"].(map[string]any); ok {
				code, _ := rawError["code"].(string)
				message, _ := rawError["message"].(string)
				failure = &StreamError{Code: code, Message: message}
			}
			if failure == nil {
				failure = &StreamError{Code: event.Code, Message: event.Message}
			}
			if failure.Message == "" {
				failure.Message = "SIWC upstream returned a stream error"
			}
			return nil, failure
		case "response.completed", "response.incomplete":
			if event.Response == nil {
				return nil, errors.New("SIWC terminal event has no response")
			}
			output, ok := event.Response["output"].([]any)
			if (!ok || len(output) == 0) && len(items) > 0 {
				keys := make([]int, 0, len(items))
				for k := range items {
					keys = append(keys, k)
				}
				sort.Ints(keys)
				output = make([]any, 0, len(keys))
				for _, k := range keys {
					output = append(output, items[k])
				}
				event.Response["output"] = output
			}
			return common.Marshal(event.Response)
		}
		return nil, nil
	}
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			out, err := process()
			if err != nil || out != nil {
				return out, err
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read SIWC stream: %w", err)
	}
	if len(data) > 0 {
		out, err := process()
		if err != nil || out != nil {
			return out, err
		}
	}
	return nil, errors.New("SIWC stream ended without a terminal response")
}
