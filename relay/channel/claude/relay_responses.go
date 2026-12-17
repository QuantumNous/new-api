package claude

import (
	"fmt"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func ClaudeResponsesStreamHandler(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (*dto.Usage, *types.NewAPIError) {
	stream := NewStream(c, info)
	state, err := relayconvert.NewResponseStreamState(types.RelayFormatClaude, types.RelayFormatOpenAIResponses, relayconvert.ResponseStreamOptions{
		ID:                 stream.ResponseId,
		Model:              stream.Model,
		Created:            stream.Created,
		EmitSequenceNumber: true,
	})
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	hostedBridge := relayconvert.NewClaudeHostedStreamBridge()
	var upstreamErr, writeErr *types.NewAPIError
	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		var claudeResponse dto.ClaudeResponse
		if err := common.UnmarshalJsonStr(data, &claudeResponse); err != nil {
			logger.LogError(c, common.LogText("failed to unmarshal Claude stream event: %s", err.Error()))
			upstreamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			sr.Stop(upstreamErr)
			return
		}
		if claudeError := claudeResponse.GetClaudeError(); claudeError != nil && claudeError.Type != "" {
			upstreamErr = types.WithClaudeError(*claudeError, http.StatusInternalServerError)
			sr.Stop(upstreamErr)
			return
		}

		if claudeResponse.StopReason != "" {
			maybeMarkClaudeRefusal(c, info, claudeResponse.StopReason)
		}
		if claudeResponse.Delta != nil && claudeResponse.Delta.StopReason != nil {
			maybeMarkClaudeRefusal(c, info, *claudeResponse.Delta.StopReason)
		}
		if claudeResponse.Type == "message_stop" {
			info.StreamStatus.MarkCompleted()
		}
		if claudeResponse.Type == "message_start" && claudeResponse.Message != nil {
			info.ObserveResponseModel(claudeResponse.Message.Model)
			info.UpstreamModelName = claudeResponse.Message.Model
		}
		FormatClaudeResponseInfo(&claudeResponse, nil, stream.ClaudeResponseInfo)
		countClaudeStreamBillableTools(info, &claudeResponse)
		hostedEvents, consumed, err := hostedBridge.Convert(&claudeResponse, state)
		if err != nil {
			upstreamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
			sr.Stop(upstreamErr)
			return
		}
		for _, event := range hostedEvents {
			if writeErr = stream.sendResponsesEvent(c, event); writeErr != nil {
				sr.Stop(writeErr)
				return
			}
		}
		if consumed {
			return
		}

		results, err := service.ConvertStreamResponseChunk(c, info, state, &claudeResponse)
		if err != nil {
			upstreamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
			sr.Stop(upstreamErr)
			return
		}
		if writeErr = stream.sendResponsesResults(c, results); writeErr != nil {
			sr.Stop(writeErr)
		}
	})
	info.StreamStatus.RequireTerminal()
	if stream.hasOutput || upstreamErr == nil && writeErr == nil {
		completeClaudeStreamUsage(c, info, stream.ClaudeResponseInfo)
	}
	if upstreamErr == nil && writeErr == nil {
		usage := buildOpenAIStyleUsageFromClaudeUsage(stream.Usage)
		state.SetUsage(&usage)
		results, err := service.FinalizeStreamResponse(c, info, state)
		if err == nil {
			writeErr = stream.sendResponsesResults(c, results)
		} else {
			upstreamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
			info.StreamStatus.MarkFailed(string(upstreamErr.GetErrorCode()), "", upstreamErr.StatusCode)
		}
	}

	if upstreamErr != nil {
		if !stream.started {
			return nil, upstreamErr
		}
		types.ErrOptionWithSkipRetry()(upstreamErr)
		results, handled := service.FailResponsesStream(c, state, upstreamErr)
		if !handled {
			return nil, upstreamErr
		}
		writeErr = stream.sendResponsesResults(c, results)
		if writeErr == nil {
			common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, info.StreamStatus)
		}
		// A zero usage object can still incur a fixed charge. Return the
		// actual failure so the relay refunds the reservation.
		if !stream.hasOutput {
			return nil, upstreamErr
		}
	}
	if writeErr != nil {
		// A failed terminal write cannot undo output delivered earlier.
		info.StreamStatus.MarkFailed(string(writeErr.GetErrorCode()), "", writeErr.StatusCode)
		if !stream.hasOutput {
			return nil, writeErr
		}
		common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, info.StreamStatus)
	}
	return stream.Usage, nil
}

func (s *Stream) sendResponsesResults(c *gin.Context, results []relayconvert.ResponseResult) *types.NewAPIError {
	for _, result := range results {
		event, ok := result.Value.(relayconvert.ChatToResponsesStreamEvent)
		if !ok {
			return types.NewOpenAIError(fmt.Errorf("expected OpenAI Responses stream event, got %T", result.Value), types.ErrorCodeBadResponse, http.StatusInternalServerError, types.ErrOptionWithSkipRetry())
		}
		if err := s.sendResponsesEvent(c, event); err != nil {
			return err
		}
	}
	return nil
}

func (s *Stream) sendResponsesEvent(c *gin.Context, event relayconvert.ChatToResponsesStreamEvent) *types.NewAPIError {
	event.Payload.Type = event.Type
	data, err := common.Marshal(event.Payload)
	if err != nil {
		return types.NewOpenAIError(err, types.ErrorCodeJsonMarshalFailed, http.StatusInternalServerError, types.ErrOptionWithSkipRetry())
	}
	if err := helper.ResponseChunkData(c, event.Payload, string(data)); err != nil {
		return types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError, types.ErrOptionWithSkipRetry())
	}
	s.started = true
	// Text and reasoning items start as empty placeholders. Tool calls
	// carry their identity on the item itself, before the first argument.
	if event.Payload.Delta != "" {
		s.hasOutput = true
	}
	if item := event.Payload.Item; event.Type == dto.ResponsesOutputTypeItemAdded && item != nil && item.Type != "message" && item.Type != "reasoning" {
		s.hasOutput = true
	}
	return nil
}
