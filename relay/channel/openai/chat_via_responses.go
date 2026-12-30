package openai

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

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

func OaiResponsesToChatHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		return nil, types.NewOpenAIError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}

	defer service.CloseResponseBodyGracefully(resp)

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}

	responsesResp, apiErr := decodeResponsesResponse(info, resp.StatusCode, body)
	if responsesResp.FailureType() == dto.ResponsesEventCancelled {
		return nil, cancelledResponsesError()
	}
	if apiErr != nil {
		return nil, apiErr
	}
	responseValue, usage, err := convertResponsesResponseForClient(c, info, responsesResp)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	responseBody, err := common.Marshal(responseValue)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeJsonMarshalFailed, http.StatusInternalServerError)
	}

	service.IOCopyBytesGracefully(c, resp, responseBody)
	return usage, nil
}

func OaiResponsesToChatBufferedStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		return nil, types.NewOpenAIError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	defer service.CloseResponseBodyGracefully(resp)

	info.StreamStatus = relaycommon.NewStreamStatus()
	info.StreamStatus.RequireTerminal()
	accumulator := relayconvert.NewResponsesBufferedAccumulator()
	// Only Chat can return a custom invocation and its result as custom.
	accumulator.SkipCustomToolRecovery = info.RelayFormat != types.RelayFormatOpenAI
	billing := service.NewBufferedResponsesUsageAccumulator(info)
	defer billing.Finish()
	var finalResponse *dto.OpenAIResponsesResponse

	scanner := helper.NewStreamScanner(resp.Body)
	scanner.Split(bufio.ScanLines)
	for scanner.Scan() {
		line := scanner.Text()
		if len(line) < 6 || line[:5] != "data:" {
			continue
		}
		data := line[5:]
		data = strings.TrimSpace(data)
		if data == "" || data == "[DONE]" {
			if data == "[DONE]" {
				break
			}
			continue
		}

		streamResp, err := billing.Decode(data)
		if err != nil {
			logger.LogError(c, common.LogText("failed to unmarshal buffered responses stream event: %s", err.Error()))
			return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
		if streamResp.IsFailure() {
			return nil, responsesStreamAPIError(streamResp)
		}
		accumulator.ProcessEvent(streamResp)
		switch streamResp.Type {
		case "response.completed", "response.done", "response.incomplete":
			finalResponse = streamResp.Response
			if streamResp.Type == "response.incomplete" {
				if finalResponse == nil {
					finalResponse = &dto.OpenAIResponsesResponse{}
				}
				finalResponse.MarkIncomplete()
			}
		}
		if finalResponse != nil {
			break
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonEOF, nil)
	if finalResponse == nil {
		finalResponse = &dto.OpenAIResponsesResponse{
			ID:        helper.GetResponseID(c),
			CreatedAt: dto.IntValue(time.Now().Unix()),
			Model:     info.UpstreamModelName,
			Status:    []byte(`"completed"`),
		}
	}
	accumulator.SupplementResponseOutput(finalResponse)
	observed := billing.FinishBuffered(finalResponse)
	terminal := finalResponse.Usage
	if observed.CompletionTokens > 0 && (terminal == nil || terminal.OutputTokens == 0 && terminal.CompletionTokens == 0) {
		// The accumulator has already applied the terminal snapshot, including
		// explicit cache resets. Keep its details and project the final counters
		// into the Responses fields even when they were estimated locally.
		terminal = dto.MergeUsageNonZero(terminal, observed)
		terminal.InputTokens = observed.PromptTokens
		terminal.OutputTokens = observed.CompletionTokens
		finalResponse.Usage = terminal
		if billing.OutputEstimated {
			common.SetContextKey(c, constant.ContextKeyLocalCountTokens, true)
		}
	}

	responseValue, usage, err := convertResponsesResponseForClient(c, info, finalResponse)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	responseBody, err := common.Marshal(responseValue)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeJsonMarshalFailed, http.StatusInternalServerError)
	}

	service.IOCopyBytesGracefully(c, resp, responseBody)
	return usage, nil
}

// A cancelled generation must not be restarted on another channel.
func cancelledResponsesError() *types.NewAPIError {
	return types.NewOpenAIError(fmt.Errorf("upstream response cancelled"), types.ErrorCodeBadResponse, http.StatusBadGateway, types.ErrOptionWithSkipRetry())
}

func responsesStreamAPIError(event *dto.ResponsesStreamResponse) *types.NewAPIError {
	kind := event.FailureType()
	if kind == dto.ResponsesEventCancelled {
		return cancelledResponsesError()
	}
	detail := types.OpenAIError{Code: event.Code, Message: event.Message, Param: event.Param}
	if topErr := event.GetOpenAIError(); topErr != nil {
		if topErr.Type != "" {
			detail.Type = topErr.Type
		}
		if topErr.Code != nil && topErr.Code != "" {
			detail.Code = topErr.Code
		} else if (detail.Code == nil || detail.Code == "") && topErr.Type != "" {
			detail.Code = topErr.Type
		}
		if topErr.Message != "" {
			detail.Message = topErr.Message
		}
		if topErr.Param != "" {
			detail.Param = topErr.Param
		}
	}
	if event.Response != nil {
		if nested := event.Response.GetOpenAIError(); nested != nil && (nested.Type != "" || nested.Message != "") {
			// Keep the existing policy for recognized legacy failure payloads.
			if nested.Type != "" && kind != "error" {
				return types.WithOpenAIError(*nested, http.StatusInternalServerError)
			}
			detail = *nested
			if (detail.Code == nil || detail.Code == "") && detail.Type != "" {
				detail.Code = detail.Type
			}
		}
	}
	// New provider diagnostics are for the client. Never use their arbitrary
	// code or text as evidence for a fee, channel disable or retry exclusion.
	failure := fmt.Errorf("responses stream error: %s", kind)
	if detail.Code == nil || detail.Code == "" {
		detail.Code = string(types.ErrorCodeBadResponse)
	}
	if detail.Message == "" {
		detail.Message = failure.Error()
	}
	return types.NewOpenAIError(failure, types.ErrorCodeBadResponse, http.StatusInternalServerError, types.ErrOptionWithClientDetail(detail))
}

func convertResponsesResponseForClient(c *gin.Context, info *relaycommon.RelayInfo, response *dto.OpenAIResponsesResponse) (any, *dto.Usage, error) {
	if responseID := helper.GetResponseID(c); responseID != "" {
		response.ID = responseID
	}

	usage := relayconvert.UsageFromResponsesUsage(response.Usage)
	if usage == nil || usage.TotalTokens == 0 {
		text := service.ExtractOutputTextFromResponses(response)
		usage = service.ResponseText2Usage(c, text, info.UpstreamModelName, info.GetEstimatePromptTokens())
		response.Usage = relayconvert.UsageFromChatUsage(usage)
	}

	result, err := service.ConvertResponse(c, info, info.RelayFormat, response)
	if err != nil {
		return nil, nil, err
	}
	if result.Usage != nil && result.Usage.TotalTokens != 0 {
		usage = result.Usage
	}
	return result.Value, usage, nil
}

func OaiResponsesToChatStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		return nil, types.NewOpenAIError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}

	defer service.CloseResponseBodyGracefully(resp)

	responseId := helper.GetResponseID(c)
	createAt := time.Now().Unix()
	state, err := relayconvert.NewResponseStreamState(types.RelayFormatOpenAIResponses, info.RelayFormat, relayconvert.ResponseStreamOptions{
		ID:      responseId,
		Model:   info.UpstreamModelName,
		Created: createAt,
	})
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	streamErr := (*types.NewAPIError)(nil)
	// upstreamFailed records an error / response.failed / response.error event and
	// failedUsage the usage it reported, if any.
	upstreamFailed := false
	var failedUsage *dto.Usage
	sentClientOutput := false
	billing := service.NewResponsesUsageAccumulator(info)
	defer billing.Finish()

	if info.RelayFormat == types.RelayFormatClaude && info.ClaudeConvertInfo == nil {
		info.ClaudeConvertInfo = &relaycommon.ClaudeConvertInfo{LastMessagesType: relaycommon.LastMessageTypeNone}
	}

	// writeFailed stops the stream after a failed client write. When the client
	// went away the upstream already produced output, so the request settles
	// normally instead of failing; any other write error stays a server error.
	writeFailed := func(err error) bool {
		if c.Request.Context().Err() != nil {
			info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonClientGone, err)
			return false
		}
		streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
		return false
	}

	sendStreamResult := func(result relayconvert.ResponseResult) bool {
		var writeErr error
		switch value := result.Value.(type) {
		case dto.ChatCompletionsStreamResponse:
			if len(value.Choices) == 0 && value.Usage == nil {
				return true
			}
			writeErr = helper.ObjectData(c, &value)
		case *dto.ChatCompletionsStreamResponse:
			if value == nil || (len(value.Choices) == 0 && value.Usage == nil) {
				return true
			}
			writeErr = helper.ObjectData(c, value)
		case dto.ClaudeResponse:
			writeErr = helper.ClaudeData(c, value)
		case *dto.ClaudeResponse:
			if value == nil {
				return true
			}
			writeErr = helper.ClaudeData(c, *value)
		case dto.GeminiChatResponse:
			writeErr = helper.ObjectData(c, &value)
		case *dto.GeminiChatResponse:
			if value == nil {
				return true
			}
			writeErr = helper.ObjectData(c, value)
		default:
			streamErr = types.NewOpenAIError(fmt.Errorf("unsupported converted stream response type %T", result.Value), types.ErrorCodeBadResponse, http.StatusInternalServerError)
			return false
		}
		if writeErr != nil {
			return writeFailed(writeErr)
		}
		sentClientOutput = true
		return true
	}

	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		if streamErr != nil {
			stopStream(sr, streamErr)
			return
		}

		streamResp, err := billing.Decode(data)
		if err != nil {
			logger.LogError(c, common.LogText("failed to unmarshal responses stream event: %s", err.Error()))
			upstreamFailed = true
			streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			stopStream(sr, streamErr)
			return
		}

		if streamResp.IsFailure() {
			upstreamFailed = true
			if streamResp.Response != nil {
				failedUsage = streamResp.Response.Usage
			}
			streamErr = responsesStreamAPIError(streamResp)
			// The accumulator already recorded this terminal. Stop(err) would
			// overwrite cancellation with a transport failure.
			if info.StreamStatus.ResponseOutcome() == string(relaycommon.ResponseOutcomeCancelled) {
				sr.Done()
				return
			}
			stopStream(sr, streamErr)
			return
		}

		results, err := service.ConvertStreamResponseChunk(c, info, state, streamResp)
		if err != nil {
			streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
			stopStream(sr, streamErr)
			return
		}
		for _, result := range results {
			if !sendStreamResult(result) {
				stopStream(sr, streamErr)
				return
			}
		}
	})
	info.StreamStatus.RequireTerminal()
	common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, info.StreamStatus)
	if streamErr == nil && info.StreamStatus != nil && info.StreamStatus.ResponseOutcome() == "" {
		switch reason := info.StreamStatus.EndReason; reason {
		case relaycommon.StreamEndReasonScannerErr, relaycommon.StreamEndReasonTimeout, relaycommon.StreamEndReasonPanic:
			upstreamFailed = true
			err := info.StreamStatus.EndError
			if err == nil {
				err = fmt.Errorf("responses stream interrupted: %s", reason)
			}
			streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusBadGateway)
		}
	}

	if streamErr != nil {
		// UsageText may be populated by an intermediate Chat step while the
		// final protocol (e.g. Gemini) has not emitted a single candidate.
		if !upstreamFailed || !sentClientOutput || state.UsageText() == "" {
			if sentClientOutput {
				// A role-only event commits the stream but is not billable output.
				// Keep the failure/refund path without retrying a started response.
				streamErr = types.NewError(streamErr, types.ErrorCodeBadResponse, types.ErrOptionWithSkipRetry())
			}
			return nil, streamErr
		}
		// The upstream failed after output reached the client: bill the
		// delivered output (upstream usage when reported, otherwise the
		// estimate) and send the client the same error the failed request
		// path writes. stream_status already records the failure.
		usage := relayconvert.UsageFromResponsesUsage(failedUsage)
		if usage.TotalTokens == 0 {
			usage = state.Usage()
		}
		if usage == nil || usage.TotalTokens == 0 {
			usage = service.ResponseText2Usage(c, state.UsageText(), info.UpstreamModelName, info.GetEstimatePromptTokens())
		} else if usage.CompletionTokens == 0 || usage.PromptTokens == 0 {
			// As in the native Responses accumulator, reported usage that
			// omits the output or the prompt is completed from the estimate of
			// the delivered output and the prompt.
			estimate := service.ResponseText2Usage(c, state.UsageText(), info.UpstreamModelName, info.GetEstimatePromptTokens())
			if usage.CompletionTokens == 0 {
				usage.CompletionTokens = estimate.CompletionTokens
			}
			if usage.PromptTokens == 0 {
				usage.PromptTokens = estimate.PromptTokens
			}
			usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
			if usage.BillingUsage != nil {
				usage.BillingUsage = dto.CloneBillingUsageWithEstimatedCompletion(usage.BillingUsage, usage.CompletionTokens)
			}
		}
		logger.LogError(c, common.LogText("responses stream failed after output was delivered, billing the delivered output: %s", streamErr.Error()))
		if info.StreamStatus != nil && !info.StreamStatus.ResponseFailed() {
			info.StreamStatus.MarkFailed(string(streamErr.GetErrorCode()), string(streamErr.GetErrorType()), streamErr.StatusCode)
		}
		streamErr = streamErr.ForClient()
		streamErr.SetMessage(common.MessageWithRequestId(streamErr.Error(), c.GetString(common.RequestIdKey)))
		helper.StreamErrorEvent(c, info.RelayFormat, streamErr)
		return usage, nil
	}

	usage := state.Usage()
	if usage == nil || usage.TotalTokens == 0 {
		usage = service.ResponseText2Usage(c, state.UsageText(), info.UpstreamModelName, info.GetEstimatePromptTokens())
		state.SetUsage(usage)
	}
	if info.StreamStatus.EndReason == relaycommon.StreamEndReasonClientGone {
		return usage, nil
	}

	if info.RelayFormat == types.RelayFormatClaude && info.ClaudeConvertInfo != nil {
		info.ClaudeConvertInfo.Usage = usage
	}
	finalResults, err := service.FinalizeStreamResponse(c, info, state)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	for _, result := range finalResults {
		if !sendStreamResult(result) {
			if streamErr != nil {
				return nil, streamErr
			}
			return usage, nil
		}
	}
	if info.RelayFormat == types.RelayFormatOpenAI && info.ShouldIncludeUsage && usage != nil {
		if err := helper.ObjectData(c, helper.GenerateFinalUsageResponse(responseId, createAt, info.UpstreamModelName, *usage)); err != nil {
			writeFailed(err)
			if streamErr != nil {
				return nil, streamErr
			}
			return usage, nil
		}
	}

	if info.RelayFormat == types.RelayFormatOpenAI {
		helper.Done(c)
	}
	return usage, nil
}
