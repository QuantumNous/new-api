package minimax

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
)

func TestGetRequestURLForImageGeneration(t *testing.T) {
	t.Parallel()

	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeImagesGenerations,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelBaseUrl: "https://api.minimax.chat",
		},
	}

	got, err := GetRequestURL(info)
	if err != nil {
		t.Fatalf("GetRequestURL returned error: %v", err)
	}

	want := "https://api.minimax.chat/v1/image_generation"
	if got != want {
		t.Fatalf("GetRequestURL() = %q, want %q", got, want)
	}
}

func TestConvertImageRequest(t *testing.T) {
	t.Parallel()

	adaptor := &Adaptor{}
	info := &relaycommon.RelayInfo{
		RelayMode:       relayconstant.RelayModeImagesGenerations,
		OriginModelName: "image-01",
	}
	request := dto.ImageRequest{
		Model:          "image-01",
		Prompt:         "a red fox in snowfall",
		Size:           "1536x1024",
		ResponseFormat: "url",
		N:              uintPtr(2),
	}

	got, err := adaptor.ConvertImageRequest(gin.CreateTestContextOnly(httptest.NewRecorder(), gin.New()), info, request)
	if err != nil {
		t.Fatalf("ConvertImageRequest returned error: %v", err)
	}

	body, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("json.Marshal returned error: %v", err)
	}

	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("json.Unmarshal returned error: %v", err)
	}

	if payload["model"] != "image-01" {
		t.Fatalf("model = %#v, want %q", payload["model"], "image-01")
	}
	if payload["prompt"] != request.Prompt {
		t.Fatalf("prompt = %#v, want %q", payload["prompt"], request.Prompt)
	}
	if payload["n"] != float64(2) {
		t.Fatalf("n = %#v, want 2", payload["n"])
	}
	if payload["aspect_ratio"] != "3:2" {
		t.Fatalf("aspect_ratio = %#v, want %q", payload["aspect_ratio"], "3:2")
	}
	if payload["response_format"] != "url" {
		t.Fatalf("response_format = %#v, want %q", payload["response_format"], "url")
	}
}

func TestDoResponseForImageGeneration(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)

	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeImagesGenerations,
		StartTime: time.Unix(1700000000, 0),
	}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       httptest.NewRecorder().Result().Body,
	}
	resp.Body = ioNopCloser(`{"data":{"image_urls":["https://example.com/minimax.png"]}}`)

	adaptor := &Adaptor{}
	usage, err := adaptor.DoResponse(c, resp, info)
	if err != nil {
		t.Fatalf("DoResponse returned error: %v", err)
	}
	if usage == nil {
		t.Fatalf("DoResponse returned nil usage")
	}

	body := recorder.Body.String()
	if !strings.Contains(body, `"url":"https://example.com/minimax.png"`) {
		t.Fatalf("response body = %s, want OpenAI image response with image URL", body)
	}
	if strings.Contains(body, `"image_urls"`) {
		t.Fatalf("response body = %s, should not expose raw MiniMax image_urls payload", body)
	}
}

type nopReadCloser struct {
	*strings.Reader
}

func (n nopReadCloser) Close() error {
	return nil
}

func ioNopCloser(body string) nopReadCloser {
	return nopReadCloser{Reader: strings.NewReader(body)}
}

func uintPtr(v uint) *uint {
	return &v
}

func TestCheckMiniMaxBaseRespStatusMapping(t *testing.T) {
	t.Parallel()

	tests := []struct {
		code int64
		want int
	}{
		{code: 2056, want: http.StatusTooManyRequests},
		{code: 1004, want: http.StatusUnauthorized},
		{code: 2049, want: http.StatusUnauthorized},
		{code: 1002, want: http.StatusTooManyRequests},
		{code: 2013, want: http.StatusBadRequest},
		{code: 9999, want: http.StatusBadGateway},
	}
	for _, tt := range tests {
		payload := fmt.Sprintf(`{"base_resp":{"status_code":%d,"status_msg":"quota exceeded"}}`, tt.code)
		apiErr := miniMaxErrorFromBaseResp([]byte(payload))
		if apiErr == nil {
			t.Fatalf("code %d: expected error, got nil", tt.code)
		}
		if apiErr.StatusCode != tt.want {
			t.Fatalf("code %d: status = %d, want %d", tt.code, apiErr.StatusCode, tt.want)
		}
		if got := string(apiErr.GetErrorCode()); got != fmt.Sprint(tt.code) {
			t.Fatalf("code %d: error code = %q, want %d", tt.code, got, tt.code)
		}
	}
}

func TestCheckMiniMaxBaseRespNonStream(t *testing.T) {
	t.Parallel()

	errorPayload := `{"choices":null,"base_resp":{"status_code":2056,"status_msg":"已达到 Token Plan 用量上限"}}`
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       ioNopCloser(errorPayload),
	}
	apiErr := checkMiniMaxBaseResp(resp, &relaycommon.RelayInfo{})
	if apiErr == nil {
		t.Fatalf("expected error for base_resp.status_code != 0")
	}
	if apiErr.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want %d", apiErr.StatusCode, http.StatusTooManyRequests)
	}
	if !strings.Contains(apiErr.Error(), "已达到 Token Plan 用量上限") {
		t.Fatalf("error = %q, want status_msg included", apiErr.Error())
	}

	successPayload := `{"id":"1","choices":[{"message":{"content":"正常"}}],"base_resp":{"status_code":0,"status_msg":"success"}}`
	resp = &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       ioNopCloser(successPayload),
	}
	if apiErr := checkMiniMaxBaseResp(resp, &relaycommon.RelayInfo{}); apiErr != nil {
		t.Fatalf("success response returned error: %v", apiErr)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading restored body: %v", err)
	}
	if string(body) != successPayload {
		t.Fatalf("restored body = %q, want %q", body, successPayload)
	}
}

func TestCheckMiniMaxBaseRespStream(t *testing.T) {
	t.Parallel()

	errorBody := "data: {\"id\":\"1\",\"choices\":null,\"base_resp\":{\"status_code\":2056,\"status_msg\":\"已达到 Token Plan 用量上限\"}}\n\ndata: [DONE]\n\n"
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       ioNopCloser(errorBody),
	}
	apiErr := checkMiniMaxBaseResp(resp, &relaycommon.RelayInfo{IsStream: true})
	if apiErr == nil {
		t.Fatalf("expected error for base_resp.status_code != 0 in SSE event")
	}
	if apiErr.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want %d", apiErr.StatusCode, http.StatusTooManyRequests)
	}

	resp = &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       ioNopCloser(errorBody),
	}
	if apiErr := checkMiniMaxBaseResp(resp, &relaycommon.RelayInfo{}); apiErr == nil || apiErr.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("SSE content type should be checked even when IsStream is false, got %v", apiErr)
	}

	successBody := "data: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\"ok\"}}],\"base_resp\":{\"status_code\":0,\"status_msg\":\"success\"}}\n\ndata: [DONE]\n\n"
	resp = &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       ioNopCloser(successBody),
	}
	if apiErr := checkMiniMaxBaseResp(resp, &relaycommon.RelayInfo{IsStream: true}); apiErr != nil {
		t.Fatalf("success stream returned error: %v", apiErr)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading restored stream body: %v", err)
	}
	if string(body) != successBody {
		t.Fatalf("restored stream body = %q, want %q", body, successBody)
	}
}

func TestDoResponseChecksMiniMaxBaseResp(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	info := &relaycommon.RelayInfo{
		RelayMode:   relayconstant.RelayModeChatCompletions,
		RelayFormat: types.RelayFormatOpenAI,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeMiniMax,
		},
	}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       ioNopCloser(`{"choices":null,"base_resp":{"status_code":2056,"status_msg":"已达到 Token Plan 用量上限"}}`),
	}
	_, apiErr := (&Adaptor{}).DoResponse(c, resp, info)
	if apiErr == nil {
		t.Fatalf("expected error for non-stream fake 200")
	}
	if apiErr.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want %d", apiErr.StatusCode, http.StatusTooManyRequests)
	}

	streamInfo := &relaycommon.RelayInfo{
		RelayMode:   relayconstant.RelayModeChatCompletions,
		RelayFormat: types.RelayFormatOpenAI,
		IsStream:    true,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeMiniMax,
		},
	}
	resp = &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       ioNopCloser("data: {\"choices\":null,\"base_resp\":{\"status_code\":2056,\"status_msg\":\"已达到 Token Plan 用量上限\"}}\n\ndata: [DONE]\n\n"),
	}
	_, apiErr = (&Adaptor{}).DoResponse(c, resp, streamInfo)
	if apiErr == nil {
		t.Fatalf("expected error for stream fake 200")
	}
	if apiErr.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("stream status = %d, want %d", apiErr.StatusCode, http.StatusTooManyRequests)
	}
}
