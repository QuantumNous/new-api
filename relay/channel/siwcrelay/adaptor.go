package siwcrelay

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	"github.com/QuantumNous/new-api/relay/channel/siwc"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

type Adaptor struct{}

var _ channel.Adaptor = (*Adaptor)(nil)
var _ channel.ResponsesRequestFinalizer = (*Adaptor)(nil)

var errUnsupportedEndpoint = errors.New("SIWC supports only Responses inference")

func (*Adaptor) Init(*relaycommon.RelayInfo) {}

func (*Adaptor) ConvertOpenAIRequest(*gin.Context, *relaycommon.RelayInfo, *dto.GeneralOpenAIRequest) (any, error) {
	return nil, errUnsupportedEndpoint
}

func (*Adaptor) ConvertClaudeRequest(*gin.Context, *relaycommon.RelayInfo, *dto.ClaudeRequest) (any, error) {
	return nil, errUnsupportedEndpoint
}

func (*Adaptor) ConvertGeminiRequest(*gin.Context, *relaycommon.RelayInfo, *dto.GeminiChatRequest) (any, error) {
	return nil, errUnsupportedEndpoint
}

func (*Adaptor) ConvertAudioRequest(*gin.Context, *relaycommon.RelayInfo, dto.AudioRequest) (io.Reader, error) {
	return nil, errUnsupportedEndpoint
}

func (*Adaptor) ConvertImageRequest(*gin.Context, *relaycommon.RelayInfo, dto.ImageRequest) (any, error) {
	return nil, errUnsupportedEndpoint
}

func (*Adaptor) ConvertEmbeddingRequest(*gin.Context, *relaycommon.RelayInfo, dto.EmbeddingRequest) (any, error) {
	return nil, errUnsupportedEndpoint
}

func (*Adaptor) ConvertRerankRequest(*gin.Context, int, dto.RerankRequest) (any, error) {
	return nil, errUnsupportedEndpoint
}

func (*Adaptor) GetModelList() []string { return nil }
func (*Adaptor) GetChannelName() string { return "SIWC" }

func (*Adaptor) GetRequestURL(info *relaycommon.RelayInfo) (string, error) {
	if info.RelayMode != relayconstant.RelayModeResponses {
		return "", errUnsupportedEndpoint
	}
	return siwc.Resource + "/responses", nil
}

func (*Adaptor) ConvertOpenAIResponsesRequest(_ *gin.Context, _ *relaycommon.RelayInfo, req dto.OpenAIResponsesRequest) (any, error) {
	return req, nil
}

func (*Adaptor) FinalizeResponsesRequest(_ *relaycommon.RelayInfo, body []byte) ([]byte, error) {
	normalized, _, err := siwc.NormalizeResponses(body)
	return normalized, err
}

// Use only provider-owned headers at the fixed upstream; channel header
// overrides must not expose the stored OAuth record via {api_key}.
func (*Adaptor) SetupRequestHeader(_ *gin.Context, _ *http.Header, _ *relaycommon.RelayInfo) error {
	return errors.New("SIWC uses provider-owned request headers")
}

func (a *Adaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, body io.Reader) (any, error) {
	endpoint, err := a.GetRequestURL(info)
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}
	ctx := c.Request.Context()
	token, err := service.SIWCChannelToken(ctx, info.ChannelId, "")
	if err != nil {
		return nil, err
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		resp, err := channel.DoRequest(c, req, info)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusUnauthorized || attempt != 0 {
			if resp.StatusCode == http.StatusOK {
				normalizeEventStream(resp)
			}
			if resp.StatusCode == http.StatusOK && !info.IsStream {
				return bufferResponse(resp)
			}
			return resp, nil
		}
		resp.Body.Close()
		token, err = service.SIWCChannelToken(ctx, info.ChannelId, token)
		if err != nil {
			return nil, err
		}
	}
}

// SIWC sometimes omits Content-Type on successful Responses streams.
// Check the SSE prefix without consuming any bytes or losing the original Close.
func normalizeEventStream(resp *http.Response) {
	if resp.Header.Get("Content-Type") != "" {
		return
	}
	reader := bufio.NewReader(resp.Body)
	resp.Body = struct {
		io.Reader
		io.Closer
	}{reader, resp.Body}
	prefix, _ := reader.Peek(6)
	if bytes.HasPrefix(prefix, []byte("event:")) || bytes.HasPrefix(prefix, []byte("data:")) || bytes.HasPrefix(prefix, []byte(":")) {
		resp.Header.Set("Content-Type", "text/event-stream")
	}
}

func bufferResponse(resp *http.Response) (*http.Response, error) {
	defer resp.Body.Close()
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mediaType != "text/event-stream" {
		return nil, errors.New("SIWC expected a Responses event stream")
	}
	payload, err := siwc.AggregateResponses(io.LimitReader(resp.Body, 64<<20))
	status := resp.StatusCode
	if err != nil {
		var failure *siwc.StreamError
		if !errors.As(err, &failure) {
			failure = &siwc.StreamError{Message: err.Error()}
		}
		status = failure.Status()
		payload, err = common.Marshal(map[string]any{"error": map[string]string{
			"type": "upstream_error", "code": failure.Code, "message": failure.Message,
		}})
		if err != nil {
			return nil, err
		}
	}
	out := *resp
	out.StatusCode = status
	out.Status = strconv.Itoa(status) + " " + http.StatusText(status)
	out.Header = resp.Header.Clone()
	out.Header.Del("Content-Encoding")
	out.Header.Set("Content-Type", "application/json")
	out.Header.Set("Content-Length", strconv.Itoa(len(payload)))
	out.ContentLength = int64(len(payload))
	out.Body = io.NopCloser(bytes.NewReader(payload))
	return &out, nil
}

func (*Adaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (any, *types.NewAPIError) {
	if info.IsStream {
		mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if mediaType != "text/event-stream" {
			resp.Body.Close()
			return nil, types.NewOpenAIError(errors.New("SIWC expected a Responses event stream"), types.ErrorCodeBadResponseBody, http.StatusBadGateway)
		}
		return openai.OaiResponsesStreamHandler(c, info, resp)
	}
	return openai.OaiResponsesHandler(c, info, resp)
}
