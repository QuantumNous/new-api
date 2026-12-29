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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
		require.NotNil(t, apiErr, "code %d: expected error", tt.code)
		assert.Equal(t, tt.want, apiErr.StatusCode, "code %d", tt.code)
		assert.Equal(t, fmt.Sprint(tt.code), string(apiErr.GetErrorCode()), "code %d", tt.code)
	}
}

func TestCheckMiniMaxBaseRespNonStream(t *testing.T) {
	t.Parallel()

	const errorPayload = `{"choices":null,"base_resp":{"status_code":2056,"status_msg":"已达到 Token Plan 用量上限"}}`
	resp := jsonResponse(errorPayload)
	_, apiErr := checkMiniMaxBaseResp(nil, resp, &relaycommon.RelayInfo{})
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)
	assert.Contains(t, apiErr.Error(), "已达到 Token Plan 用量上限")

	const successPayload = `{"id":"1","choices":[{"message":{"content":"正常"}}],"base_resp":{"status_code":0,"status_msg":"success"}}`
	resp = jsonResponse(successPayload)
	_, apiErr = checkMiniMaxBaseResp(nil, resp, &relaycommon.RelayInfo{})
	require.Nil(t, apiErr)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, successPayload, string(body))

	resp = &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(iotest.ErrReader(errors.New("connection reset"))),
	}
	_, apiErr = checkMiniMaxBaseResp(nil, resp, &relaycommon.RelayInfo{})
	require.NotNil(t, apiErr)
	assert.Equal(t, types.ErrorCodeReadResponseBodyFailed, apiErr.GetErrorCode())
}

func TestCheckMiniMaxBaseRespSkipsUnusableResponses(t *testing.T) {
	t.Parallel()

	const payload = `{"base_resp":{"status_code":2056,"status_msg":"已达到 Token Plan 用量上限"}}`

	_, apiErr := checkMiniMaxBaseResp(nil, nil, &relaycommon.RelayInfo{})
	require.Nil(t, apiErr)
	_, apiErr = checkMiniMaxBaseResp(nil, &http.Response{StatusCode: http.StatusOK, Header: make(http.Header)}, &relaycommon.RelayInfo{})
	require.Nil(t, apiErr)

	resp := &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       ioNopCloser(payload),
	}
	_, apiErr = checkMiniMaxBaseResp(nil, resp, &relaycommon.RelayInfo{})
	require.Nil(t, apiErr)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, payload, string(body))
}

func TestCheckMiniMaxBaseRespStream(t *testing.T) {
	t.Parallel()

	const errorEvent = `data: {"id":"1","choices":null,"base_resp":{"status_code":2056,"status_msg":"已达到 Token Plan 用量上限"}}`
	const successEvent = `data: {"id":"1","choices":[{"delta":{"content":"ok"}}],"base_resp":{"status_code":0,"status_msg":"success"}}`

	t.Run("first data event carries an error", func(t *testing.T) {
		resp := streamResponse(errorEvent + "\n\ndata: [DONE]\n\n")
		_, apiErr := checkMiniMaxBaseResp(nil, resp, &relaycommon.RelayInfo{IsStream: true})
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)
	})

	t.Run("sse content type is checked without IsStream", func(t *testing.T) {
		resp := streamResponse(errorEvent + "\n\ndata: [DONE]\n\n")
		_, apiErr := checkMiniMaxBaseResp(nil, resp, &relaycommon.RelayInfo{})
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)
	})

	t.Run("json body without a data event", func(t *testing.T) {
		resp := streamResponse(`{"choices":null,"base_resp":{"status_code":2056,"status_msg":"已达到 Token Plan 用量上限"}}`)
		_, apiErr := checkMiniMaxBaseResp(nil, resp, &relaycommon.RelayInfo{IsStream: true})
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)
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
			_, apiErr := checkMiniMaxBaseResp(nil, resp, &relaycommon.RelayInfo{IsStream: true})
			require.Nil(t, apiErr)
			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			assert.Equal(t, tt.body, string(body))
		})
	}

	t.Run("read error reaches the stream handler", func(t *testing.T) {
		const prefix = ": keep-alive\n"
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       io.NopCloser(io.MultiReader(strings.NewReader(prefix), iotest.ErrReader(errors.New("connection reset")))),
		}
		_, apiErr := checkMiniMaxBaseResp(nil, resp, &relaycommon.RelayInfo{IsStream: true})
		require.Nil(t, apiErr)
		got := make([]byte, len(prefix))
		_, err := io.ReadFull(resp.Body, got)
		require.NoError(t, err)
		assert.Equal(t, prefix, string(got))
		_, err = resp.Body.Read(make([]byte, 1))
		require.Error(t, err)
	})

	t.Run("done stops the preflight before the stream ends", func(t *testing.T) {
		pr, pw := io.Pipe()
		t.Cleanup(func() {
			_ = pr.Close()
			_ = pw.Close()
		})
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       pr,
		}
		result := make(chan *types.NewAPIError, 1)
		go func() {
			_, apiErr := checkMiniMaxStreamBaseResp(nil, resp, &relaycommon.RelayInfo{IsStream: true}, 5*time.Second)
			result <- apiErr
		}()
		go func() {
			_, _ = pw.Write([]byte("data: [DONE]\n\n"))
		}()
		select {
		case apiErr := <-result:
			require.Nil(t, apiErr)
		case <-time.After(2 * time.Second):
			require.FailNow(t, "the preflight waited for more input after data: [DONE]")
		}
		require.NoError(t, pw.Close())
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.Equal(t, "data: [DONE]\n\n", string(body))
	})

	t.Run("line activity resets the idle timeout", func(t *testing.T) {
		pr, pw := io.Pipe()
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       pr,
		}
		const timeout = 2 * time.Second
		result := make(chan *types.NewAPIError, 1)
		go func() {
			_, apiErr := checkMiniMaxStreamBaseResp(nil, resp, &relaycommon.RelayInfo{IsStream: true}, timeout)
			result <- apiErr
		}()
		go func() {
			time.Sleep(timeout * 3 / 5)
			_, _ = pw.Write([]byte(": keep-alive\n"))
			time.Sleep(timeout * 3 / 5)
			_, _ = pw.Write([]byte(successEvent + "\n"))
			_ = pw.Close()
		}()
		select {
		case apiErr := <-result:
			require.Nil(t, apiErr)
		case <-time.After(6 * time.Second):
			require.FailNow(t, "the preflight did not finish after the idle timeout was reset")
		}
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.Equal(t, ": keep-alive\n"+successEvent+"\n", string(body))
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
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusInternalServerError, apiErr.StatusCode)
	assert.Equal(t, types.ErrorCodeDoRequestFailed, apiErr.GetErrorCode())
	assert.False(t, types.IsSkipRetryError(apiErr), "a stalled upstream must stay retryable")
	select {
	case <-body.readDone:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "the preflight read did not stop after the upstream body was closed")
	}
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
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	require.NotNil(t, info.StreamStatus)
	assert.Equal(t, relaycommon.StreamEndReasonClientGone, info.StreamStatus.EndReason)
	assert.False(t, info.StreamStatus.EndedWithoutEvent())
	select {
	case <-body.readDone:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "the preflight read did not stop after the upstream body was closed")
	}
}

func TestCheckMiniMaxBaseRespStreamJSON(t *testing.T) {
	t.Parallel()

	t.Run("base_resp error is reported", func(t *testing.T) {
		resp := jsonResponse(`{"choices":null,"base_resp":{"status_code":2056,"status_msg":"已达到 Token Plan 用量上限"}}`)
		_, apiErr := checkMiniMaxBaseResp(nil, resp, &relaycommon.RelayInfo{IsStream: true})
		require.NotNil(t, apiErr)
		assert.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)
	})

	t.Run("success body is restored", func(t *testing.T) {
		const payload = `{"id":"1","choices":[{"message":{"content":"正常"}}],"base_resp":{"status_code":0}}`
		resp := jsonResponse(payload)
		_, apiErr := checkMiniMaxBaseResp(nil, resp, &relaycommon.RelayInfo{IsStream: true})
		require.Nil(t, apiErr)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.Equal(t, payload, string(body))
	})
}

func TestCheckMiniMaxStreamJSONBaseRespSupervision(t *testing.T) {
	t.Parallel()

	t.Run("timeout closes the upstream", func(t *testing.T) {
		body := newBlockingBody()
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       body,
		}
		_, apiErr := checkMiniMaxStreamJSONBaseResp(nil, resp, &relaycommon.RelayInfo{IsStream: true}, 20*time.Millisecond)
		require.NotNil(t, apiErr)
		assert.Equal(t, types.ErrorCodeDoRequestFailed, apiErr.GetErrorCode())
		select {
		case <-body.readDone:
		case <-time.After(2 * time.Second):
			require.FailNow(t, "the preflight read did not stop after the upstream body was closed")
		}
	})

	t.Run("client cancellation ends without an error", func(t *testing.T) {
		body := newBlockingBody()
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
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
		usage, apiErr := checkMiniMaxStreamJSONBaseResp(c, resp, info, time.Minute)
		require.Nil(t, apiErr)
		require.NotNil(t, usage)
		require.NotNil(t, info.StreamStatus)
		assert.Equal(t, relaycommon.StreamEndReasonClientGone, info.StreamStatus.EndReason)
		select {
		case <-body.readDone:
		case <-time.After(2 * time.Second):
			require.FailNow(t, "the preflight read did not stop after the upstream body was closed")
		}
	})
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
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)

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
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)
}
