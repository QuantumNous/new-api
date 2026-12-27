package gemini

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MoeForge/moego/base64"
	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relaymode "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func buildUsageFromGeminiMetadata(metadata *dto.GeminiUsageMetadata, fallbackPromptTokens int) dto.Usage {
	usage := relayconvert.UsageFromGeminiMetadata(metadata, fallbackPromptTokens)
	if usage == nil {
		return dto.Usage{}
	}
	return *usage
}

func attachEstimatedGeminiBillingUsage(usage *dto.Usage) *dto.Usage {
	if usage != nil && usage.BillingUsage == nil {
		usage.BillingUsage = dto.NewEstimatedGeminiChatBillingUsage(usage)
	}
	return usage
}

// patchGeminiZeroCompletionUsage estimates completion tokens locally when upstream
// usageMetadata was billable but reported zero completion tokens even though output
// content was actually received. Typical case: the client aborts a stream before the
// final chunk that carries candidatesTokenCount, leaving prompt-only metadata; without
// this patch the output side would settle at zero quota.
func patchGeminiZeroCompletionUsage(c *gin.Context, info *relaycommon.RelayInfo, usage *dto.Usage, responseText string, inlineOutput geminiInlineOutput) {
	if usage == nil || usage.CompletionTokens > 0 {
		return
	}
	inlineTokens, _ := inlineOutput.estimate()
	if responseText == "" && inlineTokens == 0 {
		return
	}
	estimated := service.ResponseText2Usage(c, responseText, info.UpstreamModelName, usage.PromptTokens)
	usage.CompletionTokens = estimated.CompletionTokens
	usedInline := inlineOutput.fillZeroCompletion(usage)
	usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	// Settlement prefers BillingUsage, so fill the missing completion in the
	// original upstream dialect without discarding cache or modality details.
	if usage.BillingUsage != nil {
		// 回包仍按原逻辑补候选数。计费要保留已含推理或可从总量推导输出的快照，
		// 也不能把全零快照补成仅含输出的有效用量，从而丢掉外层输入。
		if native, ok := usage.BillingUsage.CanonicalUsage(); !ok || native.CompletionTokens > 0 {
			billed := *usage
			info.Generation.Usage = &billed
		}
		usage.BillingUsage = dto.CloneBillingUsageWithEstimatedCompletion(usage.BillingUsage, usage.CompletionTokens)
		if usedInline && usage.BillingUsage.GeminiUsageMetadata != nil {
			// Settlement sums every AUDIO entry, so the inline estimate replaces
			// any upstream AUDIO entry (or clears it when only images were estimated).
			metadata := usage.BillingUsage.GeminiUsageMetadata
			metadata.CandidatesTokensDetails = slices.DeleteFunc(metadata.CandidatesTokensDetails, func(detail dto.GeminiPromptTokensDetails) bool {
				return strings.EqualFold(strings.TrimSpace(detail.Modality), "AUDIO")
			})
			if audioTokens := usage.CompletionTokenDetails.AudioTokens; audioTokens > 0 {
				metadata.CandidatesTokensDetails = append(metadata.CandidatesTokensDetails, dto.GeminiPromptTokensDetails{Modality: "AUDIO", TokenCount: audioTokens})
			}
		}
	} else {
		usage.BillingUsage = dto.NewEstimatedGeminiChatBillingUsage(usage)
	}
}

func geminiResponseUsageText(response *dto.GeminiChatResponse) string {
	if response == nil {
		return ""
	}
	var text strings.Builder
	for _, candidate := range response.Candidates {
		for _, part := range candidate.Content.Parts {
			if part.Text != "" {
				text.WriteString(part.Text)
			}
			// Function calls are most of an agent turn's output.
			if part.FunctionCall != nil {
				text.WriteString(part.FunctionCall.FunctionName)
				args, _ := common.Marshal(part.FunctionCall.Arguments)
				text.Write(args)
			}
		}
	}
	return text.String()
}

// observeGeminiResponse 在客户端转换之前读取每个原生响应或流帧。finishReason
// 既可能表示正常结束，也可能是拒绝或生成失败。后续帧不能抹掉已经生成的内容。
func observeGeminiResponse(c *gin.Context, info *relaycommon.RelayInfo, response *dto.GeminiChatResponse, raw []byte, grounding *geminiGroundingCounter) {
	info.ObserveResponseModel(ojson.GetBytes(raw, "modelVersion").Str)
	if len(response.Candidates) == 0 {
		if feedback := response.PromptFeedback; feedback != nil && feedback.BlockReason != nil {
			info.PerformanceBusinessRejection = true
			common.SetContextKey(c, constant.ContextKeyAdminRejectReason, fmt.Sprintf("gemini_block_reason=%s", *feedback.BlockReason))
		}
		if failure := ojson.GetBytes(raw, "error"); failure.IsObject() {
			info.StreamStatus.MarkFailed(failure.Get("status").Str, "", int(failure.Get("code").Int()))
		}
	}
	finished := false
	for _, candidate := range response.Candidates {
		info.Generation.HasOutput = info.Generation.HasOutput || slices.ContainsFunc(candidate.Content.Parts, geminiPartHasOutput)
		if candidate.FinishReason == nil {
			continue
		}
		switch reason := *candidate.FinishReason; reason {
		case "", "FINISH_REASON_UNSPECIFIED":
			continue
		case "MALFORMED_FUNCTION_CALL", "MALFORMED_RESPONSE", "NO_IMAGE", "IMAGE_OTHER", "UNEXPECTED_TOOL_CALL":
			info.StreamStatus.MarkFailed(reason, "", 0)
			continue
		case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "IMAGE_SAFETY", "IMAGE_PROHIBITED_CONTENT", "IMAGE_RECITATION":
			info.PerformanceBusinessRejection = true
		}
		finished = true
		info.StreamStatus.MarkCompleted()
	}
	if info.StreamStatus == nil {
		info.Generation.JSONUnfinished = !finished
	}
	// Commit on every frame so a client abort keeps the queries seen so far.
	grounding.observe(response)
	grounding.commit(info)
	countGeminiBillableFunctionCalls(info, response)
}

// Some delivered parts, such as executable code or non-PCM audio, don't
// contribute to the local token estimate. An empty part is just metadata.
func geminiPartHasOutput(part dto.GeminiPart) bool {
	return part.Text != "" || part.FunctionCall != nil || part.FunctionResponse != nil ||
		part.InlineData != nil && strings.TrimSpace(part.InlineData.Data) != "" ||
		part.FileData != nil && part.FileData.FileUri != "" ||
		part.ExecutableCode != nil && part.ExecutableCode.Code != "" ||
		part.CodeExecutionResult != nil && (part.CodeExecutionResult.Output != "" || part.CodeExecutionResult.Outcome != "")
}

// geminiGroundingCounter accumulates Google Search grounding across one
// upstream response (every stream frame and candidate). Gemini 3 bills each
// unique non-empty search query ("we ignore the empty web search queries when
// counting unique queries", ai.google.dev/gemini-api/docs/google-search);
// Gemini 2.5 and older bill once per grounded prompt, counted here when the
// response carries any search query. Both quantities are recorded and the
// tool price table decides which one costs money for a model. Image-search
// queries count like web-search queries; Google documents no separate rule.
// Google documents no response field holding the billed count, so the unique
// query set is the best available evidence, not a guaranteed match.
type geminiGroundingCounter struct {
	queries map[string]struct{}
}

func (g *geminiGroundingCounter) observe(response *dto.GeminiChatResponse) {
	for _, candidate := range response.Candidates {
		metadata := candidate.GroundingMetadata
		if metadata == nil {
			continue
		}
		for _, query := range slices.Concat(metadata.WebSearchQueries, metadata.ImageSearchQueries) {
			query = strings.TrimSpace(query)
			if query == "" {
				continue
			}
			if g.queries == nil {
				g.queries = make(map[string]struct{})
			}
			g.queries[query] = struct{}{}
		}
	}
}

func (g *geminiGroundingCounter) commit(info *relaycommon.RelayInfo) {
	if len(g.queries) == 0 {
		return
	}
	info.SetBillableToolCount(dto.BuildInToolGoogleSearch, len(g.queries))
	info.SetBillableToolCount(relaycommon.GoogleSearchGroundedPromptTool, 1)
}

func countGeminiBillableFunctionCalls(info *relaycommon.RelayInfo, response *dto.GeminiChatResponse) {
	if info == nil || response == nil {
		return
	}
	for _, candidate := range response.Candidates {
		for _, part := range candidate.Content.Parts {
			if part.FunctionCall == nil {
				continue
			}
			if part.FunctionCall.WillContinue != nil && *part.FunctionCall.WillContinue {
				continue
			}
			info.CountBillableToolCallOnce(dto.BuildInCallFunctionCall, part.FunctionCall.FunctionName, part.FunctionCall.ID)
		}
	}
}

// Only native generation forwards every candidate. Other protocols can discard
// parts during conversion, and a flat request price must not become a unit price.
func billsGeminiImages(info *relaycommon.RelayInfo) bool {
	return info.RelayMode == relaymode.RelayModeGemini &&
		info.TieredBillingSnapshot != nil && info.TieredBillingSnapshot.EstimatedImageCount != nil
}

// decodeGeminiResponse 统一处理原生、Chat、Claude 和 Responses 使用的非流式回包。
func decodeGeminiResponse(c *gin.Context, info *relaycommon.RelayInfo, body []byte, response *dto.GeminiChatResponse) (*dto.Usage, *types.NewAPIError) {
	return decodeGeminiResponseWithStreamMeta(c, info, body, response, nil)
}

func decodeGeminiResponseWithStreamMeta(c *gin.Context, info *relaycommon.RelayInfo, body []byte, response *dto.GeminiChatResponse, streamMeta map[geminiPartKey]geminiInlineDataMeta) (*dto.Usage, *types.NewAPIError) {
	if err := common.Unmarshal(body, response); err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	var grounding geminiGroundingCounter
	observeGeminiResponse(c, info, response, body, &grounding)
	usage := buildUsageFromGeminiResponseWithStreamMeta(c, info, response, streamMeta)
	return &usage, nil
}

func buildUsageFromGeminiResponse(c *gin.Context, info *relaycommon.RelayInfo, response *dto.GeminiChatResponse) dto.Usage {
	return buildUsageFromGeminiResponseWithStreamMeta(c, info, response, nil)
}

func buildUsageFromGeminiResponseWithStreamMeta(c *gin.Context, info *relaycommon.RelayInfo, response *dto.GeminiChatResponse, streamMeta map[geminiPartKey]geminiInlineDataMeta) dto.Usage {
	var usage *dto.Usage
	if metadata := response.GetUsageMetadata(); dto.HasGeminiUsageMetadataTokens(metadata) {
		mapped := buildUsageFromGeminiMetadata(metadata, info.GetEstimatePromptTokens())
		usage = &mapped
	}
	perImage := billsGeminiImages(info)
	var inlineOutput geminiInlineOutput
	if perImage || usage == nil || usage.CompletionTokens == 0 {
		inlineOutput.observeWithStreamMeta(response, streamMeta)
	}
	if perImage {
		info.UpdateImageCount(inlineOutput.rendered)
	}
	if usage != nil {
		if usage.CompletionTokens == 0 {
			patchGeminiZeroCompletionUsage(c, info, usage, geminiResponseUsageText(response), inlineOutput)
		}
		return *usage
	}
	usage = service.ResponseText2Usage(c, geminiResponseUsageText(response), info.UpstreamModelName, info.GetEstimatePromptTokens())
	if inlineOutput.fillZeroCompletion(usage) {
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	}
	attachEstimatedGeminiBillingUsage(usage)
	return *usage
}

const (
	// geminiInlineImageCompletionTokens is the completion estimate for one
	// inline image when upstream reports no completion tokens.
	geminiInlineImageCompletionTokens = 1400
	// geminiAudioTokensPerSecond is Gemini's audio token rate: "Audio tokens
	// correspond to 25 tokens per second of audio"
	// (ai.google.dev/gemini-api/docs/pricing).
	geminiAudioTokensPerSecond = 25
)

// geminiInlineOutput estimates the completion tokens of inline media when
// upstream usageMetadata does not report them. Each non-empty image/* part
// counts geminiInlineImageCompletionTokens. PCM audio (audio/l16 or audio/pcm
// with a rate, as Gemini TTS returns) counts geminiAudioTokensPerSecond, with
// its length taken from the 16-bit sample count. Other audio has no measurable
// length here and other media is not image output, so both add nothing.
type geminiInlineOutput struct {
	rendered int64 // Excludes thought images even when they contribute to the token estimate.
	images   int
	audio    time.Duration
}

func (o *geminiInlineOutput) observe(response *dto.GeminiChatResponse) {
	o.observeWithStreamMeta(response, nil)
}

func (o *geminiInlineOutput) observeWithStreamMeta(response *dto.GeminiChatResponse, streamMeta map[geminiPartKey]geminiInlineDataMeta) {
	if response == nil {
		return
	}
	for candidateIdx, candidate := range response.Candidates {
		for partIdx, part := range candidate.Content.Parts {
			if part.InlineData == nil {
				continue
			}
			mediaType, params, err := mime.ParseMediaType(part.InlineData.MimeType)
			if err != nil {
				continue
			}
			meta, hasMeta := streamMeta[geminiPartKey{candidate: candidateIdx, part: partIdx, snake: true}]
			if !hasMeta {
				meta, hasMeta = streamMeta[geminiPartKey{candidate: candidateIdx, part: partIdx}]
			}
			useMeta := hasMeta && meta.compacted
			if strings.HasPrefix(mediaType, "image/") {
				nonEmpty := strings.TrimSpace(part.InlineData.Data) != ""
				if useMeta {
					nonEmpty = meta.nonEmpty
				}
				if nonEmpty {
					o.images++
					if !part.Thought && mediaType != "image/*" {
						o.rendered++
					}
				}
				continue
			}
			if useMeta {
				if meta.pcmValid && meta.pcmDecodedLen > 0 {
					o.audio += geminiPCMDurationFromLen(mediaType, params, meta.pcmDecodedLen)
				}
				continue
			}
			o.audio += geminiPCMDuration(mediaType, params, part.InlineData.Data)
		}
	}
}

func (o geminiInlineOutput) audioTokens() int {
	if o.audio <= 0 {
		return 0
	}
	secs := int64(o.audio / time.Second)
	rem := int64(o.audio % time.Second)
	remTokens := (rem*geminiAudioTokensPerSecond + int64(time.Second) - 1) / int64(time.Second)
	return common.QuotaFromFloat(float64(secs)*geminiAudioTokensPerSecond + float64(remTokens))
}

func (o geminiInlineOutput) estimate() (completionTokens int, audioTokens int) {
	audioTokens = o.audioTokens()
	completionTokens = common.QuotaFromFloat(float64(o.images)*geminiInlineImageCompletionTokens + float64(audioTokens))
	audioTokens = min(audioTokens, completionTokens)
	return completionTokens, audioTokens
}

// fillZeroCompletion uses the inline estimate when usage has no completion
// tokens, recording the audio part as audio output so tiered expressions price
// it with ao. It reports whether the estimate was applied.
func (o geminiInlineOutput) fillZeroCompletion(usage *dto.Usage) bool {
	completionTokens, audioTokens := o.estimate()
	if completionTokens == 0 || usage.CompletionTokens != 0 {
		return false
	}
	usage.CompletionTokens = completionTokens
	usage.CompletionTokenDetails.AudioTokens = audioTokens
	return true
}

// geminiPCMDuration returns the length of base64 16-bit PCM audio, or 0 when
// the mediaType is not PCM, its rate or channel count is implausible, or the
// data is not valid base64 holding whole 16-bit samples.
func geminiPCMDuration(mediaType string, params map[string]string, data string) time.Duration {
	if mediaType != "audio/l16" && mediaType != "audio/pcm" {
		return 0
	}
	decodedLen, err := base64.StdEncoding.ValidateString(data)
	if err != nil || decodedLen == 0 {
		return 0
	}
	return geminiPCMDurationFromLen(mediaType, params, int64(decodedLen))
}

func geminiPCMDurationFromLen(mediaType string, params map[string]string, pcmBytes int64) time.Duration {
	if mediaType != "audio/l16" && mediaType != "audio/pcm" {
		return 0
	}
	rate, err := strconv.Atoi(params["rate"])
	if err != nil || rate < 8000 || rate > 192000 {
		return 0
	}
	channels := 1
	if value, ok := params["channels"]; ok {
		channels, err = strconv.Atoi(value)
		if err != nil || channels < 1 || channels > 8 {
			return 0
		}
	}
	if pcmBytes <= 0 || pcmBytes%int64(channels*2) != 0 {
		return 0
	}
	bytesPerSecond := int64(rate * channels * 2)
	return time.Duration(pcmBytes/bytesPerSecond)*time.Second +
		time.Duration(pcmBytes%bytesPerSecond)*time.Second/time.Duration(bytesPerSecond)
}

func responseGeminiChat2OpenAI(c *gin.Context, response *dto.GeminiChatResponse) *dto.OpenAITextResponse {
	return relayconvert.ResponseGeminiChat2OpenAI(helper.GetResponseID(c), common.GetTimestamp(), response)
}

func streamResponseGeminiChat2OpenAI(geminiResponse *dto.GeminiChatResponse) (*dto.ChatCompletionsStreamResponse, bool) {
	return relayconvert.StreamResponseGeminiChat2OpenAI(geminiResponse)
}

func handleStream(c *gin.Context, info *relaycommon.RelayInfo, resp *dto.ChatCompletionsStreamResponse) error {
	streamData, err := common.Marshal(resp)
	if err != nil {
		return fmt.Errorf("failed to marshal stream response: %w", err)
	}
	err = openai.HandleStreamFormat(c, info, string(streamData), info.ChannelSetting.ForceFormat, info.ChannelSetting.ThinkingToContent)
	if err != nil {
		return fmt.Errorf("failed to handle stream format: %w", err)
	}
	return nil
}

func handleFinalStream(c *gin.Context, info *relaycommon.RelayInfo, resp *dto.ChatCompletionsStreamResponse) error {
	streamData, err := common.Marshal(resp)
	if err != nil {
		return fmt.Errorf("failed to marshal stream response: %w", err)
	}
	openai.HandleFinalResponse(c, info, string(streamData), resp.Id, resp.Created, resp.Model, resp.GetSystemFingerprint(), resp.Usage, false)
	return nil
}

func geminiStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response, callback func(data string, geminiResponse *dto.GeminiChatResponse) bool) (*dto.Usage, *types.NewAPIError) {
	var usage = &dto.Usage{}
	var inlineOutput geminiInlineOutput
	var hasBillableUsageMetadata bool
	var downstreamStopped bool
	var streamErr error
	var accumulatedUsageMetadata *dto.GeminiUsageMetadata
	var grounding geminiGroundingCounter
	responseText := strings.Builder{}

	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		var geminiResponse dto.GeminiChatResponse
		if err := common.UnmarshalJsonStr(data, &geminiResponse); err != nil {
			streamErr = fmt.Errorf("unmarshal Gemini stream response: %w", err)
			sr.Stop(streamErr)
			return
		}

		observeGeminiResponse(c, info, &geminiResponse, common.StringToByteSlice(data), &grounding)

		// 统计图片和音频输出
		inlineOutput.observe(&geminiResponse)
		responseText.WriteString(geminiResponseUsageText(&geminiResponse))

		// 更新使用量统计
		if metadata := geminiResponse.GetUsageMetadata(); dto.HasGeminiUsageMetadataTokens(metadata) {
			accumulatedUsageMetadata = dto.MergeGeminiUsageMetadataNonZero(accumulatedUsageMetadata, metadata)
			mappedUsage := buildUsageFromGeminiMetadata(accumulatedUsageMetadata, info.GetEstimatePromptTokens())
			*usage = mappedUsage
			hasBillableUsageMetadata = true
		}

		if !callback(data, &geminiResponse) {
			if isGeminiDownstreamStop(c, info) {
				downstreamStopped = true
				sr.Stop(nil)
				return
			}
			streamErr = errors.New("Gemini stream callback stopped")
			sr.Stop(streamErr)
		}
	})
	info.StreamStatus.RequireTerminal()

	if !hasBillableUsageMetadata {
		if info.ReceivedResponseCount > 0 {
			usage = service.ResponseText2Usage(c, responseText.String(), info.UpstreamModelName, info.GetEstimatePromptTokens())
		} else {
			usage = &dto.Usage{}
		}
		if inlineOutput.fillZeroCompletion(usage) {
			usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
			common.SetContextKey(c, constant.ContextKeyLocalCountTokens, true)
		}
		attachEstimatedGeminiBillingUsage(usage)
	} else {
		patchGeminiZeroCompletionUsage(c, info, usage, responseText.String(), inlineOutput)
	}

	if streamErr != nil {
		return usage, types.NewOpenAIError(streamErr, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	if billsGeminiImages(info) {
		end := info.StreamStatus.OutcomeSnapshot()
		// EOF without a finish reason can be a truncated response.
		finished := end.EndReason == relaycommon.StreamEndReasonDone ||
			(end.EndReason == relaycommon.StreamEndReasonEOF && end.Response == relaycommon.ResponseOutcomeCompleted)
		// The scanner can reach DONE or EOF with images still queued for a disconnected client.
		canReduce := finished && !end.HasErrors && !downstreamStopped
		if canReduce || inlineOutput.rendered > int64(info.RequestedImageCount()) {
			info.UpdateImageCount(inlineOutput.rendered)
		}
	}
	if info.StreamStatus != nil && !info.StreamStatus.IsNormalEnd() {
		logger.LogWarn(c, common.LogText("Gemini stream ended unexpectedly: %s", info.StreamStatus.Summary()))
	}

	info.Generation.DownstreamStopped = downstreamStopped
	return usage, nil
}

func isGeminiDownstreamStop(c *gin.Context, info *relaycommon.RelayInfo) bool {
	if c != nil && c.Request != nil && c.Request.Context().Err() != nil {
		return true
	}
	return info != nil && info.StreamStatus != nil &&
		info.StreamStatus.EndReason == relaycommon.StreamEndReasonClientGone
}

func GeminiChatStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	id := helper.GetResponseID(c)
	createAt := common.GetTimestamp()
	finishReason := constant.FinishReasonStop
	sawToolCall := false
	finishEmitted := false
	toolCallIndexByChoice := make(map[int]map[string]int)
	nextToolCallIndexByChoice := make(map[int]int)

	usage, err := geminiStreamHandler(c, info, resp, func(data string, geminiResponse *dto.GeminiChatResponse) bool {
		response, isStop := streamResponseGeminiChat2OpenAI(geminiResponse)

		response.Id = id
		response.Created = createAt
		response.Model = info.UpstreamModelName

		hasUpstreamFinish := isStop
		upstreamNonStopReason := ""
		hasDelta := false
		for choiceIdx := range response.Choices {
			choice := &response.Choices[choiceIdx]
			if choice.FinishReason != nil && *choice.FinishReason != "" {
				hasUpstreamFinish = true
				if upstreamNonStopReason == "" {
					upstreamNonStopReason = *choice.FinishReason
				}
				choice.FinishReason = nil
			}
			choiceKey := choice.Index
			if len(choice.Delta.ToolCalls) > 0 {
				sawToolCall = true
			}
			for toolIdx := range choice.Delta.ToolCalls {
				tool := &choice.Delta.ToolCalls[toolIdx]
				if tool.ID == "" {
					continue
				}
				m := toolCallIndexByChoice[choiceKey]
				if m == nil {
					m = make(map[string]int)
					toolCallIndexByChoice[choiceKey] = m
				}
				if idx, ok := m[tool.ID]; ok {
					tool.SetIndex(idx)
					continue
				}
				idx := nextToolCallIndexByChoice[choiceKey]
				nextToolCallIndexByChoice[choiceKey] = idx + 1
				m[tool.ID] = idx
				tool.SetIndex(idx)
			}
			if choice.Delta.GetContentString() != "" ||
				choice.Delta.GetReasoningContent() != "" ||
				len(choice.Delta.ToolCalls) > 0 ||
				len(choice.Delta.Annotations) > 0 {
				hasDelta = true
			}
		}

		if upstreamNonStopReason != "" {
			finishReason = upstreamNonStopReason
		} else if sawToolCall && finishReason == constant.FinishReasonStop {
			finishReason = constant.FinishReasonToolCalls
		}

		logger.LogDebug(c, "info.SendResponseCount = %d", info.SendResponseCount)
		if info.SendResponseCount == 0 && (hasDelta || hasUpstreamFinish) {
			// send first response
			emptyResponse := helper.GenerateStartEmptyResponse(id, createAt, info.UpstreamModelName, nil)
			// Claude message_start is emitted from this first OpenAI chunk.
			// Carry upstream usage when the current Gemini frame provided it.
			emptyResponse.Usage = response.Usage
			if response.IsToolCall() {
				if len(emptyResponse.Choices) > 0 && len(response.Choices) > 0 {
					toolCalls := response.Choices[0].Delta.ToolCalls
					copiedToolCalls := make([]dto.ToolCallResponse, len(toolCalls))
					for idx := range toolCalls {
						copiedToolCalls[idx] = toolCalls[idx]
						copiedToolCalls[idx].Function.Arguments = ""
					}
					emptyResponse.Choices[0].Delta.ToolCalls = copiedToolCalls
				}
				err := handleStream(c, info, emptyResponse)
				if err != nil {
					logger.LogError(c, err.Error())
				}
				response.ClearToolCalls()
			} else {
				err := handleStream(c, info, emptyResponse)
				if err != nil {
					logger.LogError(c, err.Error())
				}
			}
		}

		if hasDelta && !finishEmitted {
			err := handleStream(c, info, response)
			if err != nil {
				logger.LogError(c, err.Error())
			}
		}
		if hasUpstreamFinish && !finishEmitted {
			if info.RelayFormat != types.RelayFormatClaude {
				_ = handleStream(c, info, helper.GenerateStopResponse(id, createAt, info.UpstreamModelName, finishReason))
				finishEmitted = true
			}
		}
		return true
	})

	if err != nil {
		return usage, err
	}

	if info.RelayFormat != types.RelayFormatClaude && info.SendResponseCount > 0 && !finishEmitted && !isGeminiDownstreamStop(c, info) {
		_ = handleStream(c, info, helper.GenerateStopResponse(id, createAt, info.UpstreamModelName, finishReason))
	}

	response := helper.GenerateFinalUsageResponse(id, createAt, info.UpstreamModelName, *usage)
	if info.RelayFormat == types.RelayFormatClaude && info.ClaudeConvertInfo != nil && !info.ClaudeConvertInfo.Done {
		response = helper.GenerateStopResponse(id, createAt, info.UpstreamModelName, finishReason)
		response.Usage = usage
	}
	handleErr := handleFinalStream(c, info, response)
	if handleErr != nil {
		common.SysLog(common.LogText("send final response failed: %s", handleErr.Error()))
	}
	return usage, nil
}

func GeminiChatHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	service.CloseResponseBodyGracefully(resp)
	logger.LogDebug(c, "Gemini response body: %s", responseBody)
	var geminiResponse dto.GeminiChatResponse
	usage, apiErr := decodeGeminiResponse(c, info, responseBody, &geminiResponse)
	if apiErr != nil {
		return nil, apiErr
	}
	if len(geminiResponse.Candidates) == 0 {
		var newAPIError *types.NewAPIError
		if geminiResponse.PromptFeedback != nil && geminiResponse.PromptFeedback.BlockReason != nil {
			newAPIError = types.NewOpenAIError(
				errors.New("request blocked by Gemini API: "+*geminiResponse.PromptFeedback.BlockReason),
				types.ErrorCodePromptBlocked,
				http.StatusBadRequest,
			)
		} else {
			common.SetContextKey(c, constant.ContextKeyAdminRejectReason, "gemini_empty_candidates")
			newAPIError = types.NewOpenAIError(
				errors.New("empty response from Gemini API"),
				types.ErrorCodeEmptyResponse,
				http.StatusInternalServerError,
			)
		}

		service.ResetStatusCode(newAPIError, c.GetString("status_code_mapping"))

		switch info.RelayFormat {
		case types.RelayFormatClaude:
			c.JSON(newAPIError.StatusCode, gin.H{
				"type":  "error",
				"error": newAPIError.ToClaudeError(common.UpstreamAddresses(c)...),
			})
		default:
			c.JSON(newAPIError.StatusCode, gin.H{
				"error": newAPIError.ToOpenAIError(common.UpstreamAddresses(c)...),
			})
		}
		return usage, nil
	}
	fullTextResponse := responseGeminiChat2OpenAI(c, &geminiResponse)
	fullTextResponse.Model = info.UpstreamModelName

	fullTextResponse.Usage = *usage

	switch info.RelayFormat {
	case types.RelayFormatOpenAI:
		responseBody, err = common.Marshal(fullTextResponse)
		if err != nil {
			return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
		}
	case types.RelayFormatClaude:
		convertResult, err := service.ConvertResponse(c, info, types.RelayFormatClaude, fullTextResponse)
		if err != nil {
			return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
		}
		claudeRespStr, err := common.Marshal(convertResult.Value)
		if err != nil {
			return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
		}
		responseBody = claudeRespStr
	case types.RelayFormatGemini:
		break
	}

	service.IOCopyBytesGracefully(c, resp, responseBody)

	return usage, nil
}

func GeminiEmbeddingHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	responseBody, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return nil, types.NewOpenAIError(readErr, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	var geminiResponse dto.GeminiBatchEmbeddingResponse
	if jsonErr := common.Unmarshal(responseBody, &geminiResponse); jsonErr != nil {
		return nil, types.NewOpenAIError(jsonErr, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	// convert to openai format response
	openAIResponse := dto.OpenAIEmbeddingResponse{
		Object: "list",
		Data:   make([]dto.OpenAIEmbeddingResponseItem, 0, len(geminiResponse.Embeddings)),
		Model:  info.UpstreamModelName,
	}

	for i, embedding := range geminiResponse.Embeddings {
		openAIResponse.Data = append(openAIResponse.Data, dto.OpenAIEmbeddingResponseItem{
			Object:    "embedding",
			Embedding: embedding.Values,
			Index:     i,
		})
	}

	// calculate usage
	// https://ai.google.dev/gemini-api/docs/pricing?hl=zh-cn#text-embedding-004
	// Google has not yet clarified how embedding models will be billed
	// refer to openai billing method to use input tokens billing
	// https://platform.openai.com/docs/guides/embeddings#what-are-embeddings
	var usage *dto.Usage
	if upstream := geminiResponse.UsageMetadata.GeminiUsageMetadata(); upstream != nil {
		upstreamUsage := buildUsageFromGeminiMetadata(upstream, info.GetEstimatePromptTokens())
		usage = &upstreamUsage
	} else {
		usage = service.ResponseText2Usage(c, "", info.UpstreamModelName, info.GetEstimatePromptTokens())
	}
	openAIResponse.Usage = *usage

	jsonResponse, jsonErr := common.Marshal(openAIResponse)
	if jsonErr != nil {
		return nil, types.NewOpenAIError(jsonErr, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	service.IOCopyBytesGracefully(c, resp, jsonResponse)
	return usage, nil
}

func GeminiImageHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	responseBody, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return nil, types.NewOpenAIError(readErr, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	_ = resp.Body.Close()

	var geminiResponse dto.GeminiImageResponse
	if jsonErr := common.Unmarshal(responseBody, &geminiResponse); jsonErr != nil {
		return nil, types.NewOpenAIError(jsonErr, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	if len(geminiResponse.Predictions) == 0 {
		return nil, types.NewOpenAIError(errors.New("no images generated"), types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	// convert to openai format response
	openAIResponse := dto.ImageResponse{
		Created: common.GetTimestamp(),
		Data:    make([]dto.ImageData, 0, len(geminiResponse.Predictions)),
	}

	generatedImages := 0
	for _, prediction := range geminiResponse.Predictions {
		if prediction.RaiFilteredReason != "" {
			continue // skip filtered image
		}
		if prediction.BytesBase64Encoded != "" {
			generatedImages++
		}
		openAIResponse.Data = append(openAIResponse.Data, dto.ImageData{
			B64Json: prediction.BytesBase64Encoded,
		})
	}

	jsonResponse, jsonErr := common.Marshal(openAIResponse)
	if jsonErr != nil {
		return nil, types.NewError(jsonErr, types.ErrorCodeBadResponseBody)
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.WriteHeader(resp.StatusCode)
	_, _ = c.Writer.Write(jsonResponse)

	// https://github.com/google-gemini/cookbook/blob/719a27d752aac33f39de18a8d3cb42a70874917e/quickstarts/Counting_Tokens.ipynb
	// each image has fixed 258 tokens
	const imageTokens = 258
	info.UpdateImageCount(int64(generatedImages))

	usage := &dto.Usage{
		PromptTokens:     imageTokens * generatedImages, // each generated image has fixed 258 tokens
		CompletionTokens: 0,                             // image generation does not calculate completion tokens
		TotalTokens:      imageTokens * generatedImages,
	}

	return usage, nil
}

type GeminiModelsResponse struct {
	Models        []dto.GeminiModel `json:"models"`
	NextPageToken string            `json:"nextPageToken"`
}

func FetchGeminiModels(baseURL, apiKey string, setting dto.ChannelSettings) ([]string, error) {
	client, err := service.GetHttpClientWithProxySettings(setting.Proxy, setting)
	if err != nil {
		return nil, fmt.Errorf("failed to create HTTP client: %v", err)
	}

	allModels := make([]string, 0)
	nextPageToken := ""
	maxPages := 100 // Safety limit to prevent infinite loops

	for range maxPages {
		url := fmt.Sprintf("%s/v1beta/models", baseURL)
		if nextPageToken != "" {
			url = fmt.Sprintf("%s?pageToken=%s", url, nextPageToken)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		request, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		if err != nil {
			cancel()
			return nil, fmt.Errorf("failed to create request: %v", err)
		}

		request.Header.Set("x-goog-api-key", apiKey)

		response, err := client.Do(request)
		if err != nil {
			cancel()
			return nil, fmt.Errorf("request failed: %v", err)
		}

		if response.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(response.Body)
			response.Body.Close()
			cancel()
			return nil, fmt.Errorf("server returned error %d: %s", response.StatusCode, string(body))
		}

		body, err := io.ReadAll(response.Body)
		response.Body.Close()
		cancel()
		if err != nil {
			return nil, fmt.Errorf("failed to read response: %v", err)
		}

		var modelsResponse GeminiModelsResponse
		if err = common.Unmarshal(body, &modelsResponse); err != nil {
			return nil, fmt.Errorf("failed to parse response: %v", err)
		}

		for _, model := range modelsResponse.Models {
			modelNameValue, ok := model.Name.(string)
			if !ok {
				continue
			}
			modelName := strings.TrimPrefix(modelNameValue, "models/")
			allModels = append(allModels, modelName)
		}

		nextPageToken = modelsResponse.NextPageToken
		if nextPageToken == "" {
			break
		}
	}

	return allModels, nil
}
