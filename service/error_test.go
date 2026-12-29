package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestResetStatusCode(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name             string
		statusCode       int
		statusCodeConfig string
		expectedCode     int
	}{
		{
			name:             "map string value",
			statusCode:       429,
			statusCodeConfig: `{"429":"503"}`,
			expectedCode:     503,
		},
		{
			name:             "map int value",
			statusCode:       429,
			statusCodeConfig: `{"429":503}`,
			expectedCode:     503,
		},
		{
			name:             "skip invalid string value",
			statusCode:       429,
			statusCodeConfig: `{"429":"bad-code"}`,
			expectedCode:     429,
		},
		{
			name:             "skip status code 200",
			statusCode:       200,
			statusCodeConfig: `{"200":503}`,
			expectedCode:     200,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			newAPIError := &types.NewAPIError{
				StatusCode: tc.statusCode,
			}
			ResetStatusCode(newAPIError, tc.statusCodeConfig)
			require.Equal(t, tc.expectedCode, newAPIError.StatusCode)
		})
	}
}

func TestRelayErrorHandlerTruncatesInvalidJSONBodyInLog(t *testing.T) {
	withDebugEnabled(t, false)

	body := strings.Repeat("b", common.LocalLogContentLimit+256)
	var logBuffer bytes.Buffer

	common.LogWriterMu.Lock()
	oldWriter := gin.DefaultErrorWriter
	gin.DefaultErrorWriter = &logBuffer
	common.LogWriterMu.Unlock()
	t.Cleanup(func() {
		common.LogWriterMu.Lock()
		gin.DefaultErrorWriter = oldWriter
		common.LogWriterMu.Unlock()
	})

	resp := &http.Response{
		StatusCode: http.StatusInternalServerError,
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	newAPIError := RelayErrorHandler(context.Background(), resp, false)

	require.NotNil(t, newAPIError)
	require.Equal(t, "bad response status code 500", newAPIError.Error())
	require.Contains(t, logBuffer.String(), "[truncated")
	require.Contains(t, logBuffer.String(), fmt.Sprintf("original_length=%d", len(body)))
	require.NotContains(t, logBuffer.String(), strings.Repeat("b", common.LocalLogContentLimit+1))
}

func TestRelayErrorHandlerKeepsStructuredErrorMessage(t *testing.T) {
	message := strings.Repeat("c", common.LocalLogContentLimit+256)
	body := `{"message":"` + message + `"}`
	resp := &http.Response{
		StatusCode: http.StatusInternalServerError,
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	newAPIError := RelayErrorHandler(context.Background(), resp, false)

	require.NotNil(t, newAPIError)
	require.Equal(t, message, newAPIError.Error())
}

func TestRelayErrorHandlerKeepsOpenAIErrorMessage(t *testing.T) {
	message := strings.Repeat("d", common.LocalLogContentLimit+256)
	body := `{"error":{"message":"` + message + `","type":"server_error","code":"server_error"}}`
	resp := &http.Response{
		StatusCode: http.StatusInternalServerError,
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	newAPIError := RelayErrorHandler(context.Background(), resp, false)

	require.NotNil(t, newAPIError)
	require.Equal(t, message, newAPIError.Error())
}

func TestRelayErrorHandlerPreservesOpenAIErrorDetailsWithEmptyMessage(t *testing.T) {
	testCases := []struct {
		name             string
		body             string
		wantErrorCode    string
		wantResponseCode any
		wantType         string
		wantMessage      string
	}{
		{
			name:             "keeps code and type",
			body:             `{"error":{"message":"","type":"invalid_request_error","param":null,"code":"demo_rejected"}}`,
			wantErrorCode:    "demo_rejected",
			wantResponseCode: "demo_rejected",
			wantType:         "invalid_request_error",
			wantMessage:      "openai_error",
		},
		{
			name:             "keeps type without code",
			body:             `{"error":{"message":"","type":"invalid_request_error"}}`,
			wantErrorCode:    "unknown_error",
			wantResponseCode: nil,
			wantType:         "invalid_request_error",
			wantMessage:      "openai_error",
		},
		{
			name:             "keeps code without type",
			body:             `{"error":{"message":"","code":"demo_rejected"}}`,
			wantErrorCode:    "demo_rejected",
			wantResponseCode: "demo_rejected",
			wantType:         "upstream_error",
			wantMessage:      "openai_error",
		},
		{
			name:             "keeps numeric code",
			body:             `{"error":{"message":"","type":"invalid_request_error","code":429}}`,
			wantErrorCode:    "429",
			wantResponseCode: float64(429),
			wantType:         "invalid_request_error",
			wantMessage:      "openai_error",
		},
		{
			name:             "falls back for empty string code",
			body:             `{"error":{"message":"","type":"","code":""}}`,
			wantErrorCode:    "bad_response_status_code",
			wantResponseCode: types.ErrorCode("bad_response_status_code"),
			wantType:         "bad_response_status_code",
			wantMessage:      "openai_error",
		},
		{
			name:             "falls back for composite code",
			body:             `{"error":{"message":"","type":"","code":{}}}`,
			wantErrorCode:    "bad_response_status_code",
			wantResponseCode: types.ErrorCode("bad_response_status_code"),
			wantType:         "bad_response_status_code",
			wantMessage:      "openai_error",
		},
		{
			name:             "falls back to generic error without details",
			body:             `{"error":{"message":"","type":""},"type":"error"}`,
			wantErrorCode:    "bad_response_status_code",
			wantResponseCode: types.ErrorCode("bad_response_status_code"),
			wantType:         "bad_response_status_code",
			wantMessage:      "openai_error",
		},
		{
			name:             "keeps non-empty message",
			body:             `{"error":{"message":"fixture message","type":"invalid_request_error","code":"demo_rejected"}}`,
			wantErrorCode:    "demo_rejected",
			wantResponseCode: "demo_rejected",
			wantType:         "invalid_request_error",
			wantMessage:      "fixture message",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var logBuffer bytes.Buffer
			common.LogWriterMu.Lock()
			oldWriter := gin.DefaultErrorWriter
			gin.DefaultErrorWriter = &logBuffer
			common.LogWriterMu.Unlock()
			t.Cleanup(func() {
				common.LogWriterMu.Lock()
				gin.DefaultErrorWriter = oldWriter
				common.LogWriterMu.Unlock()
			})

			resp := &http.Response{
				StatusCode: http.StatusBadRequest,
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			}

			newAPIError := RelayErrorHandler(context.Background(), resp, false)

			require.NotNil(t, newAPIError)
			require.Equal(t, http.StatusBadRequest, newAPIError.StatusCode)
			require.Equal(t, tc.wantErrorCode, string(newAPIError.GetErrorCode()))
			responseError := newAPIError.ToOpenAIError()
			require.Equal(t, tc.wantType, responseError.Type)
			require.Equal(t, tc.wantResponseCode, responseError.Code)
			require.Equal(t, tc.wantMessage, responseError.Message)

			if tc.wantMessage == "openai_error" {
				require.Contains(t, logBuffer.String(), tc.body)
			} else {
				require.NotContains(t, logBuffer.String(), "with empty error message")
			}
		})
	}
}

func TestRelayErrorHandlerKeepsInvalidJSONBodyInDebugLog(t *testing.T) {
	withDebugEnabled(t, true)

	body := strings.Repeat("e", common.LocalLogContentLimit+256)
	var logBuffer bytes.Buffer

	common.LogWriterMu.Lock()
	oldWriter := gin.DefaultErrorWriter
	gin.DefaultErrorWriter = &logBuffer
	common.LogWriterMu.Unlock()
	t.Cleanup(func() {
		common.LogWriterMu.Lock()
		gin.DefaultErrorWriter = oldWriter
		common.LogWriterMu.Unlock()
	})

	resp := &http.Response{
		StatusCode: http.StatusInternalServerError,
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	newAPIError := RelayErrorHandler(context.Background(), resp, false)

	require.NotNil(t, newAPIError)
	require.NotContains(t, logBuffer.String(), "[truncated")
	require.Contains(t, logBuffer.String(), body)
}

func withDebugEnabled(t *testing.T, enabled bool) {
	t.Helper()

	oldDebug := common.DebugEnabled
	common.DebugEnabled = enabled
	t.Cleanup(func() {
		common.DebugEnabled = oldDebug
	})
}
