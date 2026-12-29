package minimax

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
)

func TestMain(m *testing.M) {
	// SetMode writes unsynchronized package globals, so parallel tests must not
	// call it themselves.
	gin.SetMode(gin.TestMode)
	os.Exit(m.Run())
}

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

	const errorPayload = `{"choices":null,"base_resp":{"status_code":2056,"status_msg":"已达到 Token Plan 用量上限"}}`
	resp := jsonResponse(errorPayload)
	_, apiErr := checkMiniMaxBaseResp(nil, resp, &relaycommon.RelayInfo{})
	if apiErr == nil {
		t.Fatalf("expected error for base_resp.status_code != 0")
	}
	if apiErr.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want %d", apiErr.StatusCode, http.StatusTooManyRequests)
	}
	if !strings.Contains(apiErr.Error(), "已达到 Token Plan 用量上限") {
		t.Fatalf("error = %q, want status_msg included", apiErr.Error())
	}

	const successPayload = `{"id":"1","choices":[{"message":{"content":"正常"}}],"base_resp":{"status_code":0,"status_msg":"success"}}`
	resp = jsonResponse(successPayload)
	if _, apiErr := checkMiniMaxBaseResp(nil, resp, &relaycommon.RelayInfo{}); apiErr != nil {
		t.Fatalf("success response returned error: %v", apiErr)
	}
	assertRestoredBody(t, resp, successPayload)

	resp = &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(iotest.ErrReader(errors.New("connection reset"))),
	}
	_, apiErr = checkMiniMaxBaseResp(nil, resp, &relaycommon.RelayInfo{})
	if apiErr == nil || apiErr.GetErrorCode() != types.ErrorCodeReadResponseBodyFailed {
		t.Fatalf("read failure returned %v, want %s", apiErr, types.ErrorCodeReadResponseBodyFailed)
	}
}

func TestCheckMiniMaxBaseRespSkipsUnusableResponses(t *testing.T) {
	t.Parallel()

	const payload = `{"base_resp":{"status_code":2056,"status_msg":"已达到 Token Plan 用量上限"}}`

	if _, apiErr := checkMiniMaxBaseResp(nil, nil, &relaycommon.RelayInfo{}); apiErr != nil {
		t.Fatalf("nil response returned error: %v", apiErr)
	}
	if _, apiErr := checkMiniMaxBaseResp(nil, &http.Response{StatusCode: http.StatusOK, Header: make(http.Header)}, &relaycommon.RelayInfo{}); apiErr != nil {
		t.Fatalf("nil body returned error: %v", apiErr)
	}

	resp := &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       ioNopCloser(payload),
	}
	if _, apiErr := checkMiniMaxBaseResp(nil, resp, &relaycommon.RelayInfo{}); apiErr != nil {
		t.Fatalf("non-200 response returned error: %v", apiErr)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading non-200 body: %v", err)
	}
	if string(body) != payload {
		t.Fatalf("non-200 body = %q, want it untouched", body)
	}
}

func TestCheckMiniMaxBaseRespStream(t *testing.T) {
	t.Parallel()

	const errorEvent = `data: {"id":"1","choices":null,"base_resp":{"status_code":2056,"status_msg":"已达到 Token Plan 用量上限"}}`
	const successEvent = `data: {"id":"1","choices":[{"delta":{"content":"ok"}}],"base_resp":{"status_code":0,"status_msg":"success"}}`

	t.Run("first data event carries an error", func(t *testing.T) {
		resp := streamResponse(errorEvent + "\n\ndata: [DONE]\n\n")
		_, apiErr := checkMiniMaxBaseResp(nil, resp, &relaycommon.RelayInfo{IsStream: true})
		if apiErr == nil || apiErr.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("error event returned %v, want status %d", apiErr, http.StatusTooManyRequests)
		}
	})

	t.Run("sse content type is checked without IsStream", func(t *testing.T) {
		resp := streamResponse(errorEvent + "\n\ndata: [DONE]\n\n")
		_, apiErr := checkMiniMaxBaseResp(nil, resp, &relaycommon.RelayInfo{})
		if apiErr == nil || apiErr.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("error event returned %v, want status %d", apiErr, http.StatusTooManyRequests)
		}
	})

	t.Run("json body without a data event", func(t *testing.T) {
		resp := streamResponse(`{"choices":null,"base_resp":{"status_code":2056,"status_msg":"已达到 Token Plan 用量上限"}}`)
		_, apiErr := checkMiniMaxBaseResp(nil, resp, &relaycommon.RelayInfo{IsStream: true})
		if apiErr == nil || apiErr.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("json error body returned %v, want status %d", apiErr, http.StatusTooManyRequests)
		}
	})

	restored := []struct {
		name string
		body string
	}{
		{name: "success event", body: successEvent + "\n\ndata: [DONE]\n\n"},
		{name: "comment lines before the first event", body: ": keep-alive\n: ping\n" + successEvent + "\n\ndata: [DONE]\n\n"},
		{name: "done before the first event", body: "data: [DONE]\n\n" + successEvent + "\n\n"},
		{name: "oversize line", body: ":" + strings.Repeat("x", miniMaxStreamPreflightLineLimit) + "\n" + successEvent + "\n\n"},
		{name: "oversize prefix", body: strings.Repeat(":"+strings.Repeat("x", 60<<10)+"\n", 5) + successEvent + "\n\n"},
	}
	for _, tt := range restored {
		t.Run(tt.name, func(t *testing.T) {
			resp := streamResponse(tt.body)
			if _, apiErr := checkMiniMaxBaseResp(nil, resp, &relaycommon.RelayInfo{IsStream: true}); apiErr != nil {
				t.Fatalf("preflight returned error: %v", apiErr)
			}
			assertRestoredBody(t, resp, tt.body)
		})
	}

	t.Run("read error reaches the stream handler", func(t *testing.T) {
		const prefix = ": keep-alive\n"
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       io.NopCloser(io.MultiReader(strings.NewReader(prefix), iotest.ErrReader(errors.New("connection reset")))),
		}
		if _, apiErr := checkMiniMaxBaseResp(nil, resp, &relaycommon.RelayInfo{IsStream: true}); apiErr != nil {
			t.Fatalf("preflight returned error: %v", apiErr)
		}
		got := make([]byte, len(prefix))
		if _, err := resp.Body.Read(got); err != nil || string(got) != prefix {
			t.Fatalf("first read = %q, %v, want the consumed prefix", got, err)
		}
		if _, err := resp.Body.Read(make([]byte, 1)); err == nil {
			t.Fatalf("second read succeeded, want the upstream read error")
		}
	})
}

func TestCheckMiniMaxStreamBaseRespTimeout(t *testing.T) {
	t.Parallel()

	body := newBlockingBody()
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       body,
	}
	_, apiErr := checkMiniMaxStreamBaseResp(nil, resp, &relaycommon.RelayInfo{IsStream: true}, 20*time.Millisecond)
	if apiErr == nil {
		t.Fatalf("expected a timeout error")
	}
	if apiErr.StatusCode != http.StatusInternalServerError || apiErr.GetErrorCode() != types.ErrorCodeDoRequestFailed {
		t.Fatalf("timeout returned status %d code %s, want status %d code %s", apiErr.StatusCode, apiErr.GetErrorCode(), http.StatusInternalServerError, types.ErrorCodeDoRequestFailed)
	}
	if types.IsSkipRetryError(apiErr) {
		t.Fatalf("a stalled upstream must stay retryable")
	}
	body.assertReadReleased(t)
}

func TestCheckMiniMaxStreamBaseRespClientCanceled(t *testing.T) {
	t.Parallel()

	body := newBlockingBody()
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       body,
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil).WithContext(ctx)
	info := &relaycommon.RelayInfo{
		IsStream:    true,
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "MiniMax-M4"},
	}

	usage, apiErr := checkMiniMaxStreamBaseResp(c, resp, info, time.Minute)
	if apiErr != nil {
		t.Fatalf("a client that left must not fail the request: %v", apiErr)
	}
	if usage == nil {
		t.Fatalf("a client that left must still return a usage")
	}
	if info.StreamStatus == nil || info.StreamStatus.EndReason != relaycommon.StreamEndReasonClientGone {
		t.Fatalf("stream status = %v, want end reason %s", info.StreamStatus, relaycommon.StreamEndReasonClientGone)
	}
	if info.StreamStatus.EndedWithoutEvent() {
		t.Fatalf("a client that left must not count as an upstream without events")
	}
	body.assertReadReleased(t)
}

func jsonResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       ioNopCloser(body),
	}
}

func streamResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       ioNopCloser(body),
	}
}

func assertRestoredBody(t *testing.T, resp *http.Response, want string) {
	t.Helper()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading restored body: %v", err)
	}
	if string(got) != want {
		t.Fatalf("restored body = %q, want %q", got, want)
	}
}

// blockingBody never returns from Read until Close, which is how an upstream
// that sends response headers and then stalls looks to the preflight.
type blockingBody struct {
	closed    chan struct{}
	readDone  chan struct{}
	closeOnce sync.Once
	readOnce  sync.Once
}

func newBlockingBody() *blockingBody {
	return &blockingBody{closed: make(chan struct{}), readDone: make(chan struct{})}
}

func (b *blockingBody) Read([]byte) (int, error) {
	<-b.closed
	b.readOnce.Do(func() { close(b.readDone) })
	return 0, io.ErrClosedPipe
}

func (b *blockingBody) Close() error {
	b.closeOnce.Do(func() { close(b.closed) })
	return nil
}

func (b *blockingBody) assertReadReleased(t *testing.T) {
	t.Helper()
	select {
	case <-b.readDone:
	case <-time.After(2 * time.Second):
		t.Fatalf("the preflight read did not stop after the upstream body was closed")
	}
}

func TestDoResponseChecksMiniMaxBaseResp(t *testing.T) {
	t.Parallel()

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
