package openai

import (
	"fmt"
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
)

// Only a fully decoded response can establish a terminal status. A response
// may carry both a cancellation status and a typed upstream error.
func decodeResponsesResponse(info *relaycommon.RelayInfo, statusCode int, body []byte) (*dto.OpenAIResponsesResponse, *types.NewAPIError) {
	var response dto.OpenAIResponsesResponse
	if err := common.Unmarshal(body, &response); err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	if upstream := response.GetOpenAIError(); upstream != nil && upstream.Type != "" {
		return &response, types.WithOpenAIError(*upstream, statusCode)
	}
	service.ObserveResponsesJSON(info, &response, body)
	return &response, nil
}

func OaiResponsesHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	// read response body
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}
	responsesResponse, apiErr := decodeResponsesResponse(info, resp.StatusCode, responseBody)
	if apiErr != nil {
		return nil, apiErr
	}
	responseBody = rewriteSGLangResponsesCreatedAt(info, responseBody, "created_at", responsesResponse.CreatedAt)

	// 写入新的 response body
	service.IOCopyBytesGracefully(c, resp, responseBody)

	return info.Generation.Usage, nil
}

// OaiResponsesStreamHandler forwards native Responses SSE events and retains
// observed usage when the stream stops before a protocol terminal event.
func OaiResponsesStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		logger.LogError(c, common.LogText("invalid response or response body"))
		return nil, types.NewError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse)
	}

	defer service.CloseResponseBodyGracefully(resp)

	accumulator := service.NewResponsesUsageAccumulator(info)
	nextSequenceNumber := 0

	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {

		// 检查当前数据是否包含 completed 状态和 usage 信息
		streamResponse, err := accumulator.Decode(data)
		if err != nil {
			logger.LogError(c, common.LogText("failed to unmarshal stream response: %s", err.Error()))
			sr.Error(err)
			return
		}
		if streamResponse.SequenceNumber != nil && *streamResponse.SequenceNumber >= nextSequenceNumber {
			nextSequenceNumber = *streamResponse.SequenceNumber + 1
		}
		if streamResponse.Response != nil {
			data = string(rewriteSGLangResponsesCreatedAt(info, []byte(data), "response.created_at", streamResponse.Response.CreatedAt))
		}
		if err := helper.ResponseChunkData(c, *streamResponse, data); err != nil {
			sr.Stop(err)
			return
		}
		if (streamResponse.Type == "response.completed" || streamResponse.Type == "response.done") &&
			streamResponse.Response != nil && info.StreamStatus.ResponseOutcome() == string(relaycommon.ResponseOutcomeCompleted) {
			sr.Done()
		}
	})

	common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, info.StreamStatus)
	info.StreamStatus.RequireTerminal()
	if info.StreamStatus.ResponseOutcome() == string(relaycommon.ResponseOutcomeUnknown) {
		// A missing terminal is a transport error, not response.failed: the
		// latter would suppress the prompt usage estimate. Only an upstream
		// read end can be attributed to upstream; local and downstream stops
		// need a cause-neutral message.
		missingTerminalMessage := "stream stopped before a terminal response event"
		if c.Request.Context().Err() == nil {
			switch info.StreamStatus.EndReason {
			case relaycommon.StreamEndReasonEOF, relaycommon.StreamEndReasonScannerErr, relaycommon.StreamEndReasonDone:
				missingTerminalMessage = "upstream stream ended without a terminal response event"
			}
		}
		info.StreamStatus.RecordError(missingTerminalMessage)
		canWriteTerminal := c.Request.Context().Err() == nil &&
			(info.StreamStatus.EndReason == relaycommon.StreamEndReasonEOF ||
				info.StreamStatus.EndReason == relaycommon.StreamEndReasonScannerErr ||
				info.StreamStatus.EndReason == relaycommon.StreamEndReasonTimeout ||
				info.StreamStatus.EndReason == relaycommon.StreamEndReasonDone)
		if canWriteTerminal {
			payload := fmt.Sprintf(`{"type":"error","code":"upstream_stream_interrupted","message":"The upstream stream ended before a terminal response event. Please retry.","param":null,"sequence_number":%d}`, nextSequenceNumber)
			if err := helper.ResponseChunkData(c, dto.ResponsesStreamResponse{Type: "error"}, payload); err != nil {
				info.StreamStatus.RecordError("failed to deliver stream interruption event")
			}
		}
	}
	return accumulator.Finish(), nil
}

func rewriteSGLangResponsesCreatedAt(info *relaycommon.RelayInfo, payload []byte, path string, createdAt dto.IntValue) []byte {
	if info.GetChannelType() != constant.ChannelTypeSGLang {
		return payload
	}
	if !ojson.GetBytes(payload, path).Exists() {
		return payload
	}
	patched, err := ojson.SetBytes(payload, path, int(createdAt))
	if err != nil {
		return payload
	}
	return patched
}
