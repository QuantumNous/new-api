package minimax

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	channelconstant "github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/claude"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
)

type Adaptor struct {
}

func (a *Adaptor) ConvertGeminiRequest(*gin.Context, *relaycommon.RelayInfo, *dto.GeminiChatRequest) (any, error) {
	return nil, errors.New("not implemented")
}

func (a *Adaptor) ConvertClaudeRequest(c *gin.Context, info *relaycommon.RelayInfo, req *dto.ClaudeRequest) (any, error) {
	adaptor := claude.Adaptor{}
	return adaptor.ConvertClaudeRequest(c, info, req)
}

func (a *Adaptor) ConvertAudioRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (io.Reader, error) {
	if info.RelayMode != constant.RelayModeAudioSpeech {
		return nil, errors.New("unsupported audio relay mode")
	}

	voiceID := request.Voice
	speed := lo.FromPtrOr(request.Speed, 0.0)
	outputFormat := request.ResponseFormat

	minimaxRequest := MiniMaxTTSRequest{
		Model: info.OriginModelName,
		Text:  request.Input,
		VoiceSetting: VoiceSetting{
			VoiceID: voiceID,
			Speed:   speed,
		},
		AudioSetting: &AudioSetting{
			Format: outputFormat,
		},
		OutputFormat: outputFormat,
	}

	// 同步扩展字段的厂商自定义metadata
	if len(request.Metadata) > 0 {
		if err := json.Unmarshal(request.Metadata, &minimaxRequest); err != nil {
			return nil, fmt.Errorf("error unmarshalling metadata to minimax request: %w", err)
		}
	}

	jsonData, err := json.Marshal(minimaxRequest)
	if err != nil {
		return nil, fmt.Errorf("error marshalling minimax request: %w", err)
	}
	if outputFormat != "hex" {
		outputFormat = "url"
	}

	c.Set("response_format", outputFormat)

	// Debug: log the request structure
	// fmt.Printf("MiniMax TTS Request: %s\n", string(jsonData))

	return bytes.NewReader(jsonData), nil
}

func (a *Adaptor) ConvertImageRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (any, error) {
	if info.RelayMode != constant.RelayModeImagesGenerations {
		return nil, fmt.Errorf("unsupported image relay mode: %d", info.RelayMode)
	}
	return oaiImage2MiniMaxImageRequest(request), nil
}

func (a *Adaptor) Init(info *relaycommon.RelayInfo) {
}

func (a *Adaptor) GetRequestURL(info *relaycommon.RelayInfo) (string, error) {
	return GetRequestURL(info)
}

func (a *Adaptor) SetupRequestHeader(c *gin.Context, req *http.Header, info *relaycommon.RelayInfo) error {
	channel.SetupApiRequestHeader(info, c, req)
	req.Set("Authorization", "Bearer "+info.ApiKey)
	return nil
}

func (a *Adaptor) ConvertOpenAIRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) (any, error) {
	if request == nil {
		return nil, errors.New("request is nil")
	}
	return request, nil
}

func (a *Adaptor) ConvertRerankRequest(c *gin.Context, relayMode int, request dto.RerankRequest) (any, error) {
	return nil, nil
}

func (a *Adaptor) ConvertEmbeddingRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.EmbeddingRequest) (any, error) {
	return request, nil
}

func (a *Adaptor) ConvertOpenAIResponsesRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.OpenAIResponsesRequest) (any, error) {
	return nil, errors.New("not implemented")
}

func (a *Adaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (any, error) {
	return channel.DoApiRequest(a, c, info, requestBody)
}

func (a *Adaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (usage any, err *types.NewAPIError) {
	if info.RelayMode == constant.RelayModeAudioSpeech {
		return handleTTSResponse(c, resp, info)
	}
	if info.RelayMode == constant.RelayModeImagesGenerations {
		return miniMaxImageHandler(c, resp, info)
	}

	switch info.RelayFormat {
	case types.RelayFormatClaude:
		adaptor := claude.Adaptor{}
		return adaptor.DoResponse(c, resp, info)
	default:
		preflightUsage, apiErr := checkMiniMaxBaseResp(c, resp, info)
		if apiErr != nil {
			return nil, apiErr
		}
		if preflightUsage != nil {
			return preflightUsage, nil
		}
		adaptor := openai.Adaptor{}
		return adaptor.DoResponse(c, resp, info)
	}
}

type miniMaxBaseResp struct {
	StatusCode int64  `json:"status_code"`
	StatusMsg  string `json:"status_msg"`
}

type miniMaxBaseRespEnvelope struct {
	BaseResp *miniMaxBaseResp `json:"base_resp"`
}

type miniMaxStreamBody struct {
	io.Reader
	closer io.Closer
}

func (b *miniMaxStreamBody) Close() error {
	return b.closer.Close()
}

const (
	// miniMaxStreamPreflightLineLimit bounds one SSE line while the preflight
	// looks for the first data event. ReadSlice caps a line at the reader
	// buffer, so the preflight cannot allocate more than this for a line.
	miniMaxStreamPreflightLineLimit = 64 << 10
	// miniMaxStreamPreflightTotalLimit bounds everything read before the first
	// data event, such as comment or keep-alive lines.
	miniMaxStreamPreflightTotalLimit = 256 << 10
	// miniMaxStreamPreflightFallbackSeconds applies when STREAMING_TIMEOUT is
	// unset or not positive.
	miniMaxStreamPreflightFallbackSeconds = 300
)

// miniMaxFirstEvent is what the preflight read before the shared stream
// handler takes over.
type miniMaxFirstEvent struct {
	consumed []byte // every byte read, restored for the downstream handler
	payload  []byte // first data event payload, nil when none arrived
	oversize bool   // a line or the total limit stopped the read
	done     bool   // data: [DONE] stopped the read
}

// checkMiniMaxBaseResp detects MiniMax business errors returned with HTTP 200.
// MiniMax reports them through base_resp.status_code: as a regular JSON body
// for non-streaming requests, and as the first SSE data event for streaming
// requests. When no error is found the body is restored so downstream
// adaptors receive the original response unchanged. A usage is returned only
// when the request ends here without delegating, which a client that left
// before the first event does.
func checkMiniMaxBaseResp(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil || resp.StatusCode != http.StatusOK {
		return nil, nil
	}
	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(contentType, "text/event-stream") || (info.IsStream && !strings.Contains(contentType, "application/json")) {
		return checkMiniMaxStreamBaseResp(c, resp, info, miniMaxStreamPreflightTimeout())
	}
	if info.IsStream && strings.Contains(contentType, "application/json") {
		return checkMiniMaxStreamJSONBaseResp(c, resp, info, miniMaxStreamPreflightTimeout())
	}
	return nil, checkMiniMaxJSONBaseResp(resp)
}

func checkMiniMaxJSONBaseResp(resp *http.Response) *types.NewAPIError {
	body, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	if readErr != nil {
		return types.NewOpenAIError(readErr, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}
	return miniMaxErrorFromBaseResp(body)
}

// readMiniMaxJSONBody reads the whole body and signals activity on each read.
func readMiniMaxJSONBody(reader io.Reader, activity chan<- struct{}) ([]byte, error) {
	var body []byte
	buf := make([]byte, 32<<10)
	for {
		n, readErr := reader.Read(buf)
		if n > 0 {
			if activity != nil {
				select {
				case activity <- struct{}{}:
				default:
				}
			}
			body = append(body, buf[:n]...)
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return body, nil
			}
			return body, readErr
		}
	}
}

// checkMiniMaxStreamJSONBaseResp supervises a JSON response to a stream
// request with the client context and the streaming idle timeout, as the
// shared stream handler does for the response it would otherwise have read.
// The non-streaming path keeps its blocking read in checkMiniMaxJSONBaseResp.
func checkMiniMaxStreamJSONBaseResp(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo, timeout time.Duration) (*dto.Usage, *types.NewAPIError) {
	originalBody := resp.Body
	activity := make(chan struct{}, 1)
	type readResult struct {
		body []byte
		err  error
	}
	done := make(chan readResult, 1)
	go func() {
		body, err := readMiniMaxJSONBody(originalBody, activity)
		done <- readResult{body: body, err: err}
	}()

	result, usage, apiErr, finished := miniMaxPreflightWait(c, info, originalBody, timeout, activity, done)
	if finished {
		return usage, apiErr
	}
	_ = originalBody.Close()
	resp.Body = io.NopCloser(bytes.NewReader(result.body))
	if result.err != nil {
		return nil, types.NewOpenAIError(result.err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}
	if apiErr := miniMaxErrorFromBaseResp(result.body); apiErr != nil {
		return nil, apiErr
	}
	return nil, nil
}

// miniMaxStreamPreflightTimeout reuses the idle budget the shared stream
// handler applies to the first event, so the preflight never waits longer than
// the handler would have waited.
func miniMaxStreamPreflightTimeout() time.Duration {
	seconds := channelconstant.StreamingTimeout
	if seconds <= 0 {
		seconds = miniMaxStreamPreflightFallbackSeconds
	}
	return time.Duration(seconds) * time.Second
}

// readMiniMaxFirstEvent reads until the first SSE data event, [DONE], the end
// of the body, or a limit. ReadSlice caps a line at the reader buffer, so
// consumed stays within the total limit plus one line. Every line signals
// activity so the caller can reset its idle timeout, as the shared stream
// handler does.
func readMiniMaxFirstEvent(reader *bufio.Reader, activity chan<- struct{}) miniMaxFirstEvent {
	var consumed []byte
	for {
		line, readErr := reader.ReadSlice('\n')
		if len(line) > 0 {
			if activity != nil {
				select {
				case activity <- struct{}{}:
				default:
				}
			}
			consumed = append(consumed, line...)
			if len(consumed) > miniMaxStreamPreflightTotalLimit {
				return miniMaxFirstEvent{consumed: consumed, oversize: true}
			}
			trimmed := bytes.TrimSpace(line)
			if payload, ok := bytes.CutPrefix(trimmed, []byte("data:")); ok {
				payload = bytes.TrimSpace(payload)
				if bytes.Equal(payload, []byte("[DONE]")) {
					return miniMaxFirstEvent{consumed: consumed, done: true}
				}
				if len(payload) > 0 {
					return miniMaxFirstEvent{consumed: consumed, payload: payload}
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, bufio.ErrBufferFull) {
				return miniMaxFirstEvent{consumed: consumed, oversize: true}
			}
			return miniMaxFirstEvent{consumed: consumed}
		}
	}
}

// checkMiniMaxStreamBaseResp inspects the first SSE data event for a
// base_resp error. The shared stream handler supervises its own reads with the
// streaming timeout and the client context; this preflight runs before that
// handler starts, so it repeats the same supervision instead of blocking on
// the upstream body.
func checkMiniMaxStreamBaseResp(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo, timeout time.Duration) (*dto.Usage, *types.NewAPIError) {
	originalBody := resp.Body
	reader := bufio.NewReaderSize(originalBody, miniMaxStreamPreflightLineLimit)
	activity := make(chan struct{}, 1)
	firstEvent := make(chan miniMaxFirstEvent, 1)
	go func() {
		firstEvent <- readMiniMaxFirstEvent(reader, activity)
	}()

	first, usage, apiErr, finished := miniMaxPreflightWait(c, info, originalBody, timeout, activity, firstEvent)
	if finished {
		return usage, apiErr
	}

	if first.payload != nil {
		if apiErr := miniMaxErrorFromBaseResp(first.payload); apiErr != nil {
			_ = originalBody.Close()
			return nil, apiErr
		}
	} else if !first.oversize && !first.done {
		// A stream request can be answered with a plain JSON error body and no
		// data event at all, so check what was read before giving up.
		if apiErr := miniMaxErrorFromBaseResp(bytes.TrimSpace(first.consumed)); apiErr != nil {
			_ = originalBody.Close()
			return nil, apiErr
		}
	}

	// An oversize line or prefix is not an error: the shared stream scanner
	// accepts larger lines, so the response flows through unchanged instead of
	// failing a request that used to succeed. A read error is restored as well
	// and reaches the handler that owns it.
	resp.Body = &miniMaxStreamBody{
		Reader: io.MultiReader(bytes.NewReader(first.consumed), reader),
		closer: originalBody,
	}
	return nil, nil
}

// miniMaxPreflightWait supervises a preflight read with the client context and
// a streaming idle timeout reset by activity. It returns finished when the
// wait ended the request without a result, either because the client left or
// because the idle timeout fired.
func miniMaxPreflightWait[T any](c *gin.Context, info *relaycommon.RelayInfo, body io.Closer, timeout time.Duration, activity <-chan struct{}, result <-chan T) (T, *dto.Usage, *types.NewAPIError, bool) {
	var zero T
	ctx := context.Background()
	if c != nil && c.Request != nil {
		ctx = c.Request.Context()
	}
	var timer *time.Timer
	var timeoutCh <-chan time.Time
	if timeout > 0 {
		timer = time.NewTimer(timeout)
		defer timer.Stop()
		timeoutCh = timer.C
	}

	var value T
waitForResult:
	for {
		select {
		case value = <-result:
			break waitForResult
		case <-activity:
			if timer != nil {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(timeout)
			}
		case <-ctx.Done():
			_ = body.Close()
			return zero, miniMaxClientGone(c, info, ctx.Err()), nil, true
		case <-timeoutCh:
			_ = body.Close()
			// providerplugin's prime reports the same wait as a request failure
			// through runChain, which surfaces as ErrorCodeDoRequestFailed and 500.
			return zero, nil, types.NewOpenAIError(fmt.Errorf("upstream stream sent no data within %s", timeout), types.ErrorCodeDoRequestFailed, http.StatusInternalServerError), true
		}
	}
	return value, nil, nil, false
}

// miniMaxClientGone ends the request the way helper.StreamScannerHandler ends a
// stream whose client left before the first event: the stream status records
// client_gone and no error is returned, so nothing is retried and no channel is
// disabled for a client that cannot receive the answer.
func miniMaxClientGone(c *gin.Context, info *relaycommon.RelayInfo, err error) *dto.Usage {
	if info.StreamStatus == nil {
		info.StreamStatus = relaycommon.NewStreamStatus()
	}
	info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonClientGone, err)
	written := 0
	if c != nil && c.Writer != nil {
		written = c.Writer.Size()
	}
	info.StreamStatus.MarkNoEvent("", written)
	return service.ResponseText2Usage(c, "", info.UpstreamModelName, info.GetEstimatePromptTokens())
}

func miniMaxErrorFromBaseResp(payload []byte) *types.NewAPIError {
	var envelope miniMaxBaseRespEnvelope
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return nil
	}
	if envelope.BaseResp == nil || envelope.BaseResp.StatusCode == 0 {
		return nil
	}
	statusMsg := strings.TrimSpace(envelope.BaseResp.StatusMsg)
	if statusMsg == "" {
		statusMsg = fmt.Sprintf("MiniMax API error: code %d", envelope.BaseResp.StatusCode)
	}
	statusCode := http.StatusBadGateway
	switch envelope.BaseResp.StatusCode {
	case 1004, 2049:
		statusCode = http.StatusUnauthorized
	case 1002, 2056:
		statusCode = http.StatusTooManyRequests
	case 2013:
		statusCode = http.StatusBadRequest
	}
	return types.WithOpenAIError(types.OpenAIError{
		Message: statusMsg,
		Type:    "minimax_error",
		Code:    fmt.Sprintf("%d", envelope.BaseResp.StatusCode),
	}, statusCode)
}

func (a *Adaptor) GetModelList() []string {
	return ModelList
}

func (a *Adaptor) GetChannelName() string {
	return ChannelName
}
