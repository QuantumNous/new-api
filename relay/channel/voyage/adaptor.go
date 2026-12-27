package voyage

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
)

type Adaptor struct {
	// bodyModel is the model of the request body that DoRequest sends, so
	// X-Voyage-Model always equals it, whatever a param override did to the body.
	bodyModel string
}

var errEmbeddingsAndRerankOnly = errors.New("Voyage AI channels serve embeddings and rerank only")

func (a *Adaptor) ConvertGeminiRequest(*gin.Context, *relaycommon.RelayInfo, *dto.GeminiChatRequest) (any, error) {
	return nil, errEmbeddingsAndRerankOnly
}

func (a *Adaptor) ConvertClaudeRequest(*gin.Context, *relaycommon.RelayInfo, *dto.ClaudeRequest) (any, error) {
	return nil, errEmbeddingsAndRerankOnly
}

func (a *Adaptor) ConvertAudioRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (io.Reader, error) {
	return nil, errEmbeddingsAndRerankOnly
}

func (a *Adaptor) ConvertImageRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (any, error) {
	return nil, errEmbeddingsAndRerankOnly
}

func (a *Adaptor) ConvertOpenAIRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) (any, error) {
	return nil, errEmbeddingsAndRerankOnly
}

func (a *Adaptor) ConvertOpenAIResponsesRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.OpenAIResponsesRequest) (any, error) {
	return nil, errEmbeddingsAndRerankOnly
}

func (a *Adaptor) Init(info *relaycommon.RelayInfo) {
}

func (a *Adaptor) GetRequestURL(info *relaycommon.RelayInfo) (string, error) {
	kind, err := modelKind(info.UpstreamModelName)
	if err != nil {
		return "", err
	}
	switch {
	case info.RelayMode == constant.RelayModeRerank && kind == KindRerank:
		return fmt.Sprintf("%s/v1/rerank", info.ChannelBaseUrl), nil
	case info.RelayMode == constant.RelayModeEmbeddings && kind == KindEmbedding:
		return fmt.Sprintf("%s/v1/embeddings", info.ChannelBaseUrl), nil
	case info.RelayMode == constant.RelayModeEmbeddings && kind == KindContextualizedEmbedding:
		return fmt.Sprintf("%s/v1/contextualizedembeddings", info.ChannelBaseUrl), nil
	case info.RelayMode == constant.RelayModeEmbeddings && kind == KindMultimodalEmbedding:
		return fmt.Sprintf("%s/v1/multimodalembeddings", info.ChannelBaseUrl), nil
	}
	return "", fmt.Errorf("Voyage model %s cannot be used for relay mode %d", info.UpstreamModelName, info.RelayMode)
}

func (a *Adaptor) SetupRequestHeader(c *gin.Context, req *http.Header, info *relaycommon.RelayInfo) error {
	channel.SetupApiRequestHeader(info, c, req)
	req.Set("Authorization", fmt.Sprintf("Bearer %s", info.ApiKey))
	return nil
}

// SignUpstreamRequest sets the Voyage headers after the header overrides, so a
// channel override or a client passthrough rule cannot make X-Voyage-Model
// differ from the body's model.
func (a *Adaptor) SignUpstreamRequest(c *gin.Context, info *relaycommon.RelayInfo, method string, target *url.URL, header http.Header) error {
	if a.bodyModel == "" {
		return errors.New("Voyage request body has no model for the X-Voyage-Model header")
	}
	header.Set("X-Voyage-Model", a.bodyModel)
	header.Set("X-Voyage-Wrapper", wrapperName+"/"+common.Version)
	return nil
}

func (a *Adaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (any, error) {
	model, err := requestBodyModel(requestBody)
	if err != nil {
		return nil, err
	}
	routeKind, err := modelKind(info.UpstreamModelName)
	if err != nil {
		return nil, err
	}
	bodyKind, err := modelKind(model)
	if err != nil {
		return nil, err
	}
	if bodyKind != routeKind {
		return nil, fmt.Errorf("Voyage request body model %s does not belong on the endpoint of %s", model, info.UpstreamModelName)
	}
	a.bodyModel = model
	return channel.DoApiRequest(a, c, info, requestBody)
}

// requestBodyModel reads the top-level "model" of an outbound JSON body without
// consuming it. Voyage requires the X-Voyage-Model header to equal it.
func requestBodyModel(body io.Reader) (string, error) {
	var values []ojson.Result
	switch b := body.(type) {
	case common.ReplayableBody:
		reader, err := b.NewReader()
		if err != nil {
			return "", err
		}
		defer reader.Close()
		if readerAt, ok := reader.(io.ReaderAt); ok {
			values, err = ojson.GetManyReaderAt(readerAt, b.Size(), "model")
			if err != nil {
				return "", err
			}
			break
		}
		data, err := io.ReadAll(reader)
		if err != nil {
			return "", err
		}
		values = ojson.GetManyBytes(data, "model")
	case interface{ Bytes() []byte }:
		values = ojson.GetManyBytes(b.Bytes(), "model")
	default:
		return "", fmt.Errorf("Voyage request body of type %T cannot be inspected for its model", body)
	}
	if values[0].Type != ojson.String || values[0].String() == "" {
		return "", errors.New("Voyage request body has no model for the X-Voyage-Model header")
	}
	return values[0].String(), nil
}

func (a *Adaptor) ConvertRerankRequest(c *gin.Context, relayMode int, request dto.RerankRequest) (any, error) {
	converted, err := convertRerankRequest(request)
	if err != nil {
		return nil, types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	return converted, nil
}

func (a *Adaptor) ConvertEmbeddingRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.EmbeddingRequest) (any, error) {
	converted, err := convertEmbeddingRequest(request)
	if err != nil {
		return nil, types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	return converted, nil
}

func (a *Adaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (usage any, err *types.NewAPIError) {
	kind, kindErr := modelKind(info.UpstreamModelName)
	if kindErr != nil {
		return nil, types.NewError(kindErr, types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}
	switch kind {
	case KindRerank:
		return rerankHandler(c, resp)
	case KindEmbedding:
		return embeddingHandler(c, resp)
	case KindContextualizedEmbedding:
		return contextualizedEmbeddingHandler(c, resp)
	case KindMultimodalEmbedding:
		return multimodalEmbeddingHandler(c, resp)
	}
	return nil, types.NewError(fmt.Errorf("unsupported Voyage model kind %d", kind), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
}

func (a *Adaptor) GetModelList() []string {
	return ModelList
}

func (a *Adaptor) GetChannelName() string {
	return ChannelName
}
