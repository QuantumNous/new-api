package relayconvert

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGeminiImageCacheUsage(t *testing.T) {
	var frame dto.GeminiUsageMetadata
	require.NoError(t, kitutil.Unmarshal([]byte(`{
		"promptTokenCount":1000,"cachedContentTokenCount":600,
		"promptTokensDetails":[{"modality":"IMAGE","tokenCount":500}],
		"cacheTokensDetails":[{"modality":"IMAGE","tokenCount":300},{"modality":"TEXT","tokenCount":300}]
	}`), &frame))
	merged := dto.MergeGeminiUsageMetadataNonZero(&frame, &frame)
	merged = dto.MergeGeminiUsageMetadataNonZero(merged, &dto.GeminiUsageMetadata{CandidatesTokenCount: 100})
	chat := UsageFromGeminiMetadata(merged, 0)
	billed, ok := chat.BillingUsage.CanonicalUsage()
	require.True(t, ok)
	for _, usage := range []*dto.Usage{chat, billed} {
		details := usage.PromptTokensDetails
		assert.Equal(t, 1000, usage.PromptTokens)
		assert.Equal(t, 500, details.ImageTokens)
		assert.Zero(t, details.TextTokens, "missing text detail must not count all input as text")
		assert.Equal(t, 600, details.CachedTokens)
		require.NotNil(t, details.CachedTokensDetails)
		assert.Equal(t, kitutil.GetPointer(300), details.CachedTokensDetails.ImageTokens)
		assert.Equal(t, kitutil.GetPointer(300), details.CachedTokensDetails.TextTokens)
		assert.Nil(t, details.CachedTokensDetails.AudioTokens)
	}

	// A bridge may drop the private billing snapshot. The public usage must still round-trip.
	chat.BillingUsage = nil
	response := ResponseOpenAI2Gemini(&dto.OpenAITextResponse{Usage: *chat}, nil)
	response.UsageMetadata.BillingUsage = nil
	back := UsageFromGeminiMetadata(&response.UsageMetadata, 0)
	assert.Equal(t, chat.PromptTokensDetails, back.PromptTokensDetails)
}

func TestLookupBuiltinResponseConverters(t *testing.T) {
	tests := []struct {
		lookupID       string
		id             string
		from           types.RelayFormat
		to             types.RelayFormat
		quality        ResponseConverterQuality
		stepConverters []string
	}{
		{lookupID: ResponseConverterOAIChatToOAIResponses, id: ConverterOpenAIChatToOpenAIResponses, from: types.RelayFormatOpenAI, to: types.RelayFormatOpenAIResponses, quality: ResponseConverterQualityGood},
		{lookupID: ResponseConverterOAIResponsesToOAIChat, id: ConverterOpenAIResponsesToOpenAIChat, from: types.RelayFormatOpenAIResponses, to: types.RelayFormatOpenAI, quality: ResponseConverterQualityGood},
		{lookupID: ResponseConverterOAIChatToClaudeMessages, id: ConverterOpenAIChatToClaudeMessages, from: types.RelayFormatOpenAI, to: types.RelayFormatClaude, quality: ResponseConverterQualityFair},
		{lookupID: ResponseConverterOAIChatToGeminiChat, id: ConverterOpenAIChatToGeminiContent, from: types.RelayFormatOpenAI, to: types.RelayFormatGemini, quality: ResponseConverterQualityFair},
		{lookupID: ResponseConverterClaudeMessagesToOAIChat, id: ConverterClaudeMessagesToOpenAIChat, from: types.RelayFormatClaude, to: types.RelayFormatOpenAI, quality: ResponseConverterQualityFair},
		{lookupID: ResponseConverterGeminiChatToOAIChat, id: ConverterGeminiContentToOpenAIChat, from: types.RelayFormatGemini, to: types.RelayFormatOpenAI, quality: ResponseConverterQualityFair},
		{
			lookupID: responseConverterClaudeToGemini,
			id:       requestConverterClaudeToGemini,
			from:     types.RelayFormatClaude,
			to:       types.RelayFormatGemini,
			quality:  ResponseConverterQualityDiscouraged,
			stepConverters: []string{
				ConverterClaudeMessagesToOpenAIChat,
				ConverterOpenAIChatToGeminiContent,
			},
		},
		{
			lookupID: responseConverterClaudeToResponses,
			id:       requestConverterClaudeToResponses,
			from:     types.RelayFormatClaude,
			to:       types.RelayFormatOpenAIResponses,
			quality:  ResponseConverterQualityFair,
			stepConverters: []string{
				ConverterClaudeMessagesToOpenAIChat,
				ConverterOpenAIChatToOpenAIResponses,
			},
		},
		{
			lookupID: responseConverterGeminiToClaude,
			id:       requestConverterGeminiToClaude,
			from:     types.RelayFormatGemini,
			to:       types.RelayFormatClaude,
			quality:  ResponseConverterQualityDiscouraged,
			stepConverters: []string{
				ConverterGeminiContentToOpenAIChat,
				ConverterOpenAIChatToClaudeMessages,
			},
		},
		{
			lookupID: responseConverterGeminiToResponses,
			id:       requestConverterGeminiToResponses,
			from:     types.RelayFormatGemini,
			to:       types.RelayFormatOpenAIResponses,
			quality:  ResponseConverterQualityFair,
			stepConverters: []string{
				ConverterGeminiContentToOpenAIChat,
				ConverterOpenAIChatToOpenAIResponses,
			},
		},
		{
			lookupID: responseConverterResponsesToClaude,
			id:       requestConverterResponsesToClaude,
			from:     types.RelayFormatOpenAIResponses,
			to:       types.RelayFormatClaude,
			quality:  ResponseConverterQualityFair,
		},
		{
			lookupID: responseConverterResponsesToGemini,
			id:       ConverterOpenAIResponsesToGemini,
			from:     types.RelayFormatOpenAIResponses,
			to:       types.RelayFormatGemini,
			quality:  ResponseConverterQualityFair,
			stepConverters: []string{
				ConverterOpenAIResponsesToOpenAIChat,
				ConverterOpenAIChatToGeminiContent,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.lookupID, func(t *testing.T) {
			spec, ok := LookupResponseConverter(tt.lookupID)
			require.True(t, ok)
			assert.Equal(t, tt.id, spec.ID)
			assert.Equal(t, tt.from, spec.From)
			assert.Equal(t, tt.to, spec.To)
			assert.Equal(t, tt.quality, spec.Quality)
			assert.Equal(t, tt.stepConverters, spec.StepConverters)
			if len(tt.stepConverters) == 0 {
				assert.NotNil(t, spec.Convert)
			} else {
				assert.Nil(t, spec.Convert)
			}
		})
	}

	_, ok := LookupResponseConverter("missing")
	assert.False(t, ok)
}

func TestConvertResponseRejectsNilAndUnsupportedRoute(t *testing.T) {
	_, err := ConvertResponse(nil, nil, types.RelayFormatOpenAI, (*dto.OpenAITextResponse)(nil))
	require.Error(t, err)

	_, err = ConvertResponse(nil, nil, types.RelayFormatEmbedding, &dto.OpenAITextResponse{})
	require.Error(t, err)
}

func TestConvertResponseDirectConverters(t *testing.T) {
	chat := textRegistryChatResponse()
	info := &convmeta.Values{ChannelMetaAttached: true, UpstreamModelName: "gemini-test"}

	toResponses, err := ConvertResponse(nil, info, types.RelayFormatOpenAIResponses, chat)
	require.NoError(t, err)
	assert.Equal(t, ConverterOpenAIChatToOpenAIResponses, toResponses.Converter)
	assert.Equal(t, ResponseConverterQualityGood, toResponses.Quality)
	assert.Equal(t, types.RelayFormatOpenAI, toResponses.From)
	assert.Equal(t, types.RelayFormat(types.RelayFormatOpenAIResponses), toResponses.To)
	assert.Equal(t, []ResponseStep{{Converter: ConverterOpenAIChatToOpenAIResponses, From: types.RelayFormatOpenAI, To: types.RelayFormatOpenAIResponses}}, toResponses.Steps)
	require.IsType(t, &dto.OpenAIResponsesResponse{}, toResponses.Value)
	assert.Equal(t, 9, toResponses.Usage.TotalTokens)
	require.NotNil(t, toResponses.Usage.BillingUsage)
	require.NotNil(t, toResponses.Usage.BillingUsage.OpenAIUsage)
	assert.Equal(t, dto.BillingUsageSourceOAIChat, toResponses.Usage.BillingUsage.Source)
	assert.Equal(t, 4, toResponses.Usage.BillingUsage.OpenAIUsage.PromptTokens)

	responses := &dto.OpenAIResponsesResponse{
		ID:        "resp_1",
		CreatedAt: 123,
		Model:     "gpt-test",
		Status:    []byte(`"completed"`),
		Output: []dto.ResponsesOutput{
			{
				Type: "message",
				Role: "assistant",
				Content: []dto.ResponsesOutputContent{
					{Type: "output_text", Text: "hello"},
				},
			},
		},
		Usage: &dto.Usage{InputTokens: 4, OutputTokens: 6, TotalTokens: 10},
	}
	toChat, err := ConvertResponse(nil, info, types.RelayFormatOpenAI, responses)
	require.NoError(t, err)
	assert.Equal(t, ConverterOpenAIResponsesToOpenAIChat, toChat.Converter)
	assert.Equal(t, ResponseConverterQualityGood, toChat.Quality)
	require.IsType(t, &dto.OpenAITextResponse{}, toChat.Value)
	assert.Equal(t, 10, toChat.Usage.TotalTokens)
	require.NotNil(t, toChat.Usage.BillingUsage)
	require.NotNil(t, toChat.Usage.BillingUsage.OpenAIUsage)
	assert.Equal(t, dto.BillingUsageSourceOAIResponses, toChat.Usage.BillingUsage.Source)
	assert.Equal(t, 4, toChat.Usage.BillingUsage.OpenAIUsage.InputTokens)

	toClaude, err := ConvertResponse(nil, info, types.RelayFormatClaude, chat)
	require.NoError(t, err)
	assert.Equal(t, ConverterOpenAIChatToClaudeMessages, toClaude.Converter)
	assert.Equal(t, ResponseConverterQualityFair, toClaude.Quality)
	require.IsType(t, &dto.ClaudeResponse{}, toClaude.Value)
	assert.Equal(t, 9, toClaude.Usage.TotalTokens)
	require.NotNil(t, toClaude.Usage.BillingUsage)
	require.NotNil(t, toClaude.Usage.BillingUsage.OpenAIUsage)
	claudeValue := toClaude.Value.(*dto.ClaudeResponse)
	require.NotNil(t, claudeValue.Usage)
	require.NotNil(t, claudeValue.Usage.BillingUsage)
	require.NotNil(t, claudeValue.Usage.BillingUsage.OpenAIUsage)

	toGemini, err := ConvertResponse(nil, info, types.RelayFormatGemini, chat)
	require.NoError(t, err)
	assert.Equal(t, ConverterOpenAIChatToGeminiContent, toGemini.Converter)
	assert.Equal(t, ResponseConverterQualityFair, toGemini.Quality)
	require.IsType(t, &dto.GeminiChatResponse{}, toGemini.Value)
	assert.Equal(t, 9, toGemini.Usage.TotalTokens)
	require.NotNil(t, toGemini.Usage.BillingUsage)
	require.NotNil(t, toGemini.Usage.BillingUsage.OpenAIUsage)
	geminiValue := toGemini.Value.(*dto.GeminiChatResponse)
	require.NotNil(t, geminiValue.UsageMetadata.BillingUsage)
	require.NotNil(t, geminiValue.UsageMetadata.BillingUsage.OpenAIUsage)
}

func TestConvertResponseDirectAndMultiHopConverters(t *testing.T) {
	responses := textRegistryResponsesResponse()

	toClaude, err := ConvertResponse(nil, &convmeta.Values{}, types.RelayFormatClaude, responses)
	require.NoError(t, err)
	assert.Equal(t, requestConverterResponsesToClaude, toClaude.Converter)
	assert.Equal(t, ResponseConverterQualityFair, toClaude.Quality)
	assert.Equal(t, []ResponseStep{
		{Converter: ConverterOpenAIResponsesToClaudeMessages, From: types.RelayFormatOpenAIResponses, To: types.RelayFormatClaude},
	}, toClaude.Steps)
	require.IsType(t, &dto.ClaudeResponse{}, toClaude.Value)
	claudeValue := toClaude.Value.(*dto.ClaudeResponse)
	require.Len(t, claudeValue.Content, 2)
	assert.Equal(t, "text", claudeValue.Content[0].Type)
	assert.Equal(t, "tool_use", claudeValue.Content[1].Type)
	assert.Equal(t, "lookup", claudeValue.Content[1].Name)
	assert.Equal(t, map[string]any{"q": "x"}, claudeValue.Content[1].Input)
	assert.Equal(t, 11, toClaude.Usage.TotalTokens)

	toGemini, err := ConvertResponse(nil, &convmeta.Values{ChannelMetaAttached: true, UpstreamModelName: "gemini-test"}, types.RelayFormatGemini, responses)
	require.NoError(t, err)
	assert.Equal(t, ConverterOpenAIResponsesToGemini, toGemini.Converter)
	assert.Equal(t, ResponseConverterQualityFair, toGemini.Quality)
	assert.Equal(t, []ResponseStep{
		{Converter: ConverterOpenAIResponsesToOpenAIChat, From: types.RelayFormatOpenAIResponses, To: types.RelayFormatOpenAI},
		{Converter: ConverterOpenAIChatToGeminiContent, From: types.RelayFormatOpenAI, To: types.RelayFormatGemini},
	}, toGemini.Steps)
	require.IsType(t, &dto.GeminiChatResponse{}, toGemini.Value)
	geminiValue := toGemini.Value.(*dto.GeminiChatResponse)
	require.Len(t, geminiValue.Candidates, 1)
	require.Len(t, geminiValue.Candidates[0].Content.Parts, 2)
	assert.Equal(t, "hello", geminiValue.Candidates[0].Content.Parts[0].Text)
	require.NotNil(t, geminiValue.Candidates[0].Content.Parts[1].FunctionCall)
	assert.Equal(t, "lookup", geminiValue.Candidates[0].Content.Parts[1].FunctionCall.FunctionName)
	assert.Equal(t, map[string]any{"q": "x"}, geminiValue.Candidates[0].Content.Parts[1].FunctionCall.Arguments)
	assert.Equal(t, 11, toGemini.Usage.TotalTokens)
}

func TestConvertResponsePreservesClaudeToolInputNumbers(t *testing.T) {
	const arguments = `{"ids":[9007199254740993,-9007199254740993,0.1234567890123456789]}`
	encoded, err := kitutil.Marshal(arguments)
	require.NoError(t, err)
	result, err := ConvertResponse(nil, nil, types.RelayFormatClaude, &dto.OpenAIResponsesResponse{
		Model: "gpt-test", Status: []byte(`"completed"`),
		Output: []dto.ResponsesOutput{{
			Type: "function_call", ID: "fc_1", CallId: "call_1", Name: "lookup",
			Status: "completed", Arguments: encoded,
		}},
	})
	require.NoError(t, err)
	response := result.Value.(*dto.ClaudeResponse)
	require.Len(t, response.Content, 1)
	input, err := kitutil.Marshal(response.Content[0].Input)
	require.NoError(t, err)
	assert.Equal(t, arguments, string(input))
}

func TestConvertResponsePreservesInterleavedResponsesBlocksForClaude(t *testing.T) {
	responses := &dto.OpenAIResponsesResponse{
		ID:     "resp_1",
		Model:  "gpt-test",
		Status: []byte(`"completed"`),
		Output: []dto.ResponsesOutput{
			{Type: "reasoning", Summary: []dto.ResponsesReasoningSummaryPart{{Type: "summary_text", Text: "**Planning file inspection**"}}},
			{Type: "message", Role: "assistant", Content: []dto.ResponsesOutputContent{{Type: "output_text", Text: "I’ll inspect the starter repository."}}},
			{Type: "reasoning", Summary: []dto.ResponsesReasoningSummaryPart{{Type: "summary_text", Text: "**Clarifying environment task requirements**"}}},
			{Type: "message", Role: "assistant", Content: []dto.ResponsesOutputContent{{Type: "output_text", Text: "What would you like me to build?"}}},
		},
	}

	result, err := ConvertResponse(nil, nil, types.RelayFormatClaude, responses)
	require.NoError(t, err)
	assert.Equal(t, []ResponseStep{
		{Converter: ConverterOpenAIResponsesToClaudeMessages, From: types.RelayFormatOpenAIResponses, To: types.RelayFormatClaude},
	}, result.Steps)
	claudeResponse := result.Value.(*dto.ClaudeResponse)
	require.Len(t, claudeResponse.Content, 4)
	assert.Equal(t, []string{"thinking", "text", "thinking", "text"}, []string{
		claudeResponse.Content[0].Type,
		claudeResponse.Content[1].Type,
		claudeResponse.Content[2].Type,
		claudeResponse.Content[3].Type,
	})
	require.NotNil(t, claudeResponse.Content[0].Thinking)
	require.NotNil(t, claudeResponse.Content[2].Thinking)
	assert.Equal(t, "**Planning file inspection**", *claudeResponse.Content[0].Thinking)
	assert.Equal(t, "I’ll inspect the starter repository.", claudeResponse.Content[1].GetText())
	assert.Equal(t, "**Clarifying environment task requirements**", *claudeResponse.Content[2].Thinking)
	assert.Equal(t, "What would you like me to build?", claudeResponse.Content[3].GetText())
}

func TestConvertResponseByIDExecutesMultiHopAndChecksSource(t *testing.T) {
	responses := textRegistryResponsesResponse()

	result, err := ConvertResponseByID(nil, nil, responseConverterResponsesToGemini, responses)
	require.NoError(t, err)
	assert.Equal(t, ConverterOpenAIResponsesToGemini, result.Converter)
	assert.Equal(t, []ResponseStep{
		{Converter: ConverterOpenAIResponsesToOpenAIChat, From: types.RelayFormatOpenAIResponses, To: types.RelayFormatOpenAI},
		{Converter: ConverterOpenAIChatToGeminiContent, From: types.RelayFormatOpenAI, To: types.RelayFormatGemini},
	}, result.Steps)

	_, err = ConvertResponseByID(nil, nil, responseConverterResponsesToGemini, textRegistryChatResponse())
	require.Error(t, err)
}

func TestConvertResponseProviderToOAIChatUsage(t *testing.T) {
	claude := &dto.ClaudeResponse{
		Id:         "msg_1",
		Type:       "message",
		Role:       "assistant",
		Model:      "claude-test",
		StopReason: "end_turn",
		Content: []dto.ClaudeMediaMessage{
			{Type: "tool_use", Id: "toolu_1", Name: "lookup", Input: map[string]any{"q": "x"}},
		},
		Usage: &dto.ClaudeUsage{
			InputTokens:              10,
			CacheReadInputTokens:     3,
			CacheCreationInputTokens: 4,
			OutputTokens:             5,
			CacheCreation: &dto.ClaudeCacheCreationUsage{
				Ephemeral5mInputTokens: 1,
				Ephemeral1hInputTokens: 3,
			},
		},
	}
	toChat, err := ConvertResponse(nil, nil, types.RelayFormatOpenAI, claude)
	require.NoError(t, err)
	assert.Equal(t, ConverterClaudeMessagesToOpenAIChat, toChat.Converter)
	require.IsType(t, &dto.OpenAITextResponse{}, toChat.Value)
	assert.Equal(t, 17, toChat.Usage.PromptTokens)
	assert.Equal(t, 5, toChat.Usage.CompletionTokens)
	assert.Equal(t, 22, toChat.Usage.TotalTokens)
	assert.Equal(t, 3, toChat.Usage.PromptTokensDetails.CachedTokens)
	assert.Equal(t, 4, toChat.Usage.PromptTokensDetails.CachedCreationTokens)
	assert.Equal(t, 4, toChat.Usage.PromptTokensDetails.CacheWriteTokens)
	require.NotNil(t, toChat.Usage.BillingUsage)
	require.NotNil(t, toChat.Usage.BillingUsage.ClaudeUsage)
	assert.Equal(t, dto.BillingUsageSourceClaudeMessages, toChat.Usage.BillingUsage.Source)
	assert.Equal(t, dto.BillingUsageSemanticAnthropic, toChat.Usage.BillingUsage.Semantic)
	assert.Equal(t, 10, toChat.Usage.BillingUsage.ClaudeUsage.InputTokens)
	assert.Equal(t, 3, toChat.Usage.BillingUsage.ClaudeUsage.CacheReadInputTokens)
	assert.Equal(t, 4, toChat.Usage.BillingUsage.ClaudeUsage.CacheCreationInputTokens)
	assert.Equal(t, 5, toChat.Usage.BillingUsage.ClaudeUsage.OutputTokens)
	chatValue := toChat.Value.(*dto.OpenAITextResponse)
	require.Len(t, chatValue.Choices, 1)
	require.Len(t, chatValue.Choices[0].Message.ParseToolCalls(), 1)
	assert.JSONEq(t, `{"q":"x"}`, chatValue.Choices[0].Message.ParseToolCalls()[0].Function.Arguments)

	gemini := &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{
			{
				Content: dto.GeminiChatContent{
					Parts: []dto.GeminiPart{
						{Text: "hello"},
						{FunctionCall: &dto.FunctionCall{FunctionName: "lookup", Arguments: map[string]any{"q": "x"}}},
					},
				},
			},
		},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount:        7,
			ToolUsePromptTokenCount: 2,
			CandidatesTokenCount:    5,
			ThoughtsTokenCount:      3,
			TotalTokenCount:         17,
			CachedContentTokenCount: 4,
			PromptTokensDetails: []dto.GeminiPromptTokensDetails{
				{Modality: "TEXT", TokenCount: 5},
				{Modality: "IMAGE", TokenCount: 1},
			},
			ToolUsePromptTokensDetails: []dto.GeminiPromptTokensDetails{
				{Modality: "AUDIO", TokenCount: 3},
			},
			CandidatesTokensDetails: []dto.GeminiPromptTokensDetails{
				{Modality: "TEXT", TokenCount: 4},
				{Modality: "IMAGE", TokenCount: 1},
			},
		},
	}
	toChat, err = ConvertResponse(nil, &convmeta.Values{ChannelMetaAttached: true, UpstreamModelName: "gemini-test"}, types.RelayFormatOpenAI, gemini)
	require.NoError(t, err)
	assert.Equal(t, ConverterGeminiContentToOpenAIChat, toChat.Converter)
	require.IsType(t, &dto.OpenAITextResponse{}, toChat.Value)
	assert.Equal(t, 9, toChat.Usage.PromptTokens)
	assert.Equal(t, 8, toChat.Usage.CompletionTokens)
	assert.Equal(t, 17, toChat.Usage.TotalTokens)
	assert.Equal(t, 3, toChat.Usage.CompletionTokenDetails.ReasoningTokens)
	assert.Equal(t, 4, toChat.Usage.PromptTokensDetails.CachedTokens)
	assert.Equal(t, 5, toChat.Usage.PromptTokensDetails.TextTokens)
	assert.Equal(t, 3, toChat.Usage.PromptTokensDetails.AudioTokens)
	assert.Equal(t, 1, toChat.Usage.PromptTokensDetails.ImageTokens)
	assert.Equal(t, 4, toChat.Usage.CompletionTokenDetails.TextTokens)
	assert.Equal(t, 1, toChat.Usage.CompletionTokenDetails.ImageTokens)
	require.NotNil(t, toChat.Usage.BillingUsage)
	require.NotNil(t, toChat.Usage.BillingUsage.GeminiUsageMetadata)
	assert.Equal(t, dto.BillingUsageSourceGeminiChat, toChat.Usage.BillingUsage.Source)
	assert.Equal(t, dto.BillingUsageSemanticGemini, toChat.Usage.BillingUsage.Semantic)
	assert.Equal(t, 7, toChat.Usage.BillingUsage.GeminiUsageMetadata.PromptTokenCount)
	assert.Equal(t, 2, toChat.Usage.BillingUsage.GeminiUsageMetadata.ToolUsePromptTokenCount)
	assert.Equal(t, 17, toChat.Usage.BillingUsage.GeminiUsageMetadata.TotalTokenCount)
}

func TestConvertResponsePreservesBillingUsageAcrossChatResponsesBridge(t *testing.T) {
	chat := textRegistryChatResponse()
	chat.Usage.BillingUsage = dto.NewClaudeMessagesBillingUsage(&dto.ClaudeUsage{
		InputTokens:              10,
		CacheReadInputTokens:     3,
		CacheCreationInputTokens: 4,
		OutputTokens:             5,
	})

	toResponses, err := ConvertResponse(nil, nil, types.RelayFormatOpenAIResponses, chat)
	require.NoError(t, err)
	require.NotNil(t, toResponses.Usage.BillingUsage)
	require.NotNil(t, toResponses.Usage.BillingUsage.ClaudeUsage)
	assert.Equal(t, 10, toResponses.Usage.BillingUsage.ClaudeUsage.InputTokens)

	responsesValue := toResponses.Value.(*dto.OpenAIResponsesResponse)
	toChat, err := ConvertResponse(nil, nil, types.RelayFormatOpenAI, responsesValue)
	require.NoError(t, err)
	require.NotNil(t, toChat.Usage.BillingUsage)
	require.NotNil(t, toChat.Usage.BillingUsage.ClaudeUsage)
	assert.Equal(t, 4, toChat.Usage.BillingUsage.ClaudeUsage.CacheCreationInputTokens)
}

func TestConvertResponseUsesBillingUsageWhenRestoringNativeTargets(t *testing.T) {
	chat := textRegistryChatResponse()
	chat.Usage.BillingUsage = dto.NewClaudeMessagesBillingUsage(&dto.ClaudeUsage{
		InputTokens:              10,
		CacheReadInputTokens:     3,
		CacheCreationInputTokens: 4,
		OutputTokens:             5,
	})

	toClaude, err := ConvertResponse(nil, nil, types.RelayFormatClaude, chat)
	require.NoError(t, err)
	claudeValue := toClaude.Value.(*dto.ClaudeResponse)
	require.NotNil(t, claudeValue.Usage)
	assert.Equal(t, 10, claudeValue.Usage.InputTokens)
	assert.Equal(t, 3, claudeValue.Usage.CacheReadInputTokens)
	assert.Equal(t, 4, claudeValue.Usage.CacheCreationInputTokens)
	assert.Equal(t, 5, claudeValue.Usage.OutputTokens)

	chat.Usage.BillingUsage = dto.NewGeminiChatBillingUsage(&dto.GeminiUsageMetadata{
		PromptTokenCount:        7,
		ToolUsePromptTokenCount: 2,
		CandidatesTokenCount:    5,
		ThoughtsTokenCount:      3,
		TotalTokenCount:         17,
	})

	toGemini, err := ConvertResponse(nil, nil, types.RelayFormatGemini, chat)
	require.NoError(t, err)
	geminiValue := toGemini.Value.(*dto.GeminiChatResponse)
	assert.Equal(t, 7, geminiValue.UsageMetadata.PromptTokenCount)
	assert.Equal(t, 2, geminiValue.UsageMetadata.ToolUsePromptTokenCount)
	assert.Equal(t, 5, geminiValue.UsageMetadata.CandidatesTokenCount)
	assert.Equal(t, 3, geminiValue.UsageMetadata.ThoughtsTokenCount)
	assert.Equal(t, 17, geminiValue.UsageMetadata.TotalTokenCount)
}

func TestConvertStreamResponseDirectConverters(t *testing.T) {
	info := &convmeta.Values{
		ClaudeConvertInfo: &convmeta.ClaudeConvertInfo{
			LastMessagesType: convmeta.LastMessageTypeNone,
		},
	}
	info.SendResponseCount = 1
	finishReason := "stop"
	result, err := ConvertStreamResponse(nil, info, types.RelayFormatClaude, &dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl_1",
		Model: "gpt-test",
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{
				FinishReason: &finishReason,
				Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
					Content: respPtr("hello"),
				},
			},
		},
		Usage: &dto.Usage{PromptTokens: 2, CompletionTokens: 3, TotalTokens: 5},
	})
	require.NoError(t, err)
	assert.True(t, result.Stream)
	assert.Equal(t, ConverterOpenAIChatToClaudeMessages, result.Converter)
	require.IsType(t, []*dto.ClaudeResponse{}, result.Value)
	assert.Equal(t, 5, result.Usage.TotalTokens)

	result, err = ConvertStreamResponse(nil, &convmeta.Values{ChannelMetaAttached: true, UpstreamModelName: "gemini-test"}, types.RelayFormatOpenAI, &dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{Content: dto.GeminiChatContent{Parts: []dto.GeminiPart{{Text: "hello"}}}}},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount:     1,
			CandidatesTokenCount: 2,
			TotalTokenCount:      3,
		},
	})
	require.NoError(t, err)
	assert.True(t, result.Stream)
	assert.Equal(t, ConverterGeminiContentToOpenAIChat, result.Converter)
	require.IsType(t, &dto.ChatCompletionsStreamResponse{}, result.Value)
	assert.Equal(t, 3, result.Usage.TotalTokens)
}

func TestConvertStreamResponseStatefulDirectConverters(t *testing.T) {
	chatState, err := NewResponseStreamState(types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses, ResponseStreamOptions{
		ID:    "resp_1",
		Model: "gpt-test",
	})
	require.NoError(t, err)
	chatResults, err := ConvertStreamResponseChunk(nil, nil, chatState, &dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl_1",
		Model: "gpt-test",
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{Delta: dto.ChatCompletionsStreamResponseChoiceDelta{Content: respPtr("hello")}},
		},
		Usage: &dto.Usage{PromptTokens: 2, CompletionTokens: 3, TotalTokens: 5},
	})
	require.NoError(t, err)
	require.NotEmpty(t, chatResults)
	assert.Equal(t, ConverterOpenAIChatToOpenAIResponses, chatResults[0].Converter)
	assert.Equal(t, []ResponseStep{{Converter: ConverterOpenAIChatToOpenAIResponses, From: types.RelayFormatOpenAI, To: types.RelayFormatOpenAIResponses}}, chatResults[0].Steps)
	assert.Equal(t, 5, chatState.Usage().TotalTokens)

	finalResults, err := FinalizeStreamResponse(nil, nil, chatState)
	require.NoError(t, err)
	require.NotEmpty(t, finalResults)
	lastEvent, ok := finalResults[len(finalResults)-1].Value.(ChatToResponsesStreamEvent)
	require.True(t, ok)
	assert.Equal(t, "response.completed", lastEvent.Type)

	responsesState, err := NewResponseStreamState(types.RelayFormatOpenAIResponses, types.RelayFormatOpenAI, ResponseStreamOptions{
		ID:    "chatcmpl_1",
		Model: "gpt-test",
	})
	require.NoError(t, err)
	responsesResults, err := ConvertStreamResponseChunk(nil, nil, responsesState, &dto.ResponsesStreamResponse{
		Type:  "response.output_text.delta",
		Delta: "hello",
	})
	require.NoError(t, err)
	require.NotEmpty(t, responsesResults)
	assert.Equal(t, ConverterOpenAIResponsesToOpenAIChat, responsesResults[0].Converter)
	assert.Equal(t, []ResponseStep{{Converter: ConverterOpenAIResponsesToOpenAIChat, From: types.RelayFormatOpenAIResponses, To: types.RelayFormatOpenAI}}, responsesResults[0].Steps)
	require.IsType(t, dto.ChatCompletionsStreamResponse{}, responsesResults[len(responsesResults)-1].Value)
}

func TestConvertStreamResponseStatefulDirectResponsesToClaude(t *testing.T) {
	info := &convmeta.Values{
		ClaudeConvertInfo: &convmeta.ClaudeConvertInfo{
			LastMessagesType: convmeta.LastMessageTypeNone,
		},
	}
	state, err := NewResponseStreamState(types.RelayFormatOpenAIResponses, types.RelayFormatClaude, ResponseStreamOptions{
		ID:    "chatcmpl_1",
		Model: "gpt-test",
	})
	require.NoError(t, err)

	results, err := ConvertStreamResponseChunk(nil, info, state, &dto.ResponsesStreamResponse{
		Type:  "response.output_text.delta",
		Delta: "hello",
	})
	require.NoError(t, err)
	require.NotEmpty(t, results)
	assert.Equal(t, requestConverterResponsesToClaude, results[0].Converter)
	assert.Equal(t, []ResponseStep{
		{Converter: ConverterOpenAIResponsesToClaudeMessages, From: types.RelayFormatOpenAIResponses, To: types.RelayFormatClaude},
	}, results[0].Steps)

	var sawTextDelta bool
	for _, result := range results {
		claudeResponse, ok := result.Value.(*dto.ClaudeResponse)
		if !ok || claudeResponse == nil {
			continue
		}
		if claudeResponse.Type == "content_block_delta" && claudeResponse.Delta != nil && claudeResponse.Delta.Text != nil && *claudeResponse.Delta.Text == "hello" {
			sawTextDelta = true
		}
	}
	assert.True(t, sawTextDelta)

	state.SetUsage(&dto.Usage{PromptTokens: 2, CompletionTokens: 3, TotalTokens: 5})
	_, err = FinalizeStreamResponse(nil, info, state)
	require.NoError(t, err)
	assert.Equal(t, 5, state.Usage().TotalTokens)
}

func TestConvertResponsesStreamErrorEvents(t *testing.T) {
	for _, target := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatClaude, types.RelayFormatGemini} {
		for _, eventType := range []string{"error", "response.error", "response.failed", "response.cancelled", "response.canceled"} {
			t.Run(string(target)+"/"+eventType, func(t *testing.T) {
				state, err := NewResponseStreamState(types.RelayFormatOpenAIResponses, target, ResponseStreamOptions{Model: "gpt-test"})
				require.NoError(t, err)
				results, err := ConvertStreamResponseChunk(nil, &convmeta.Values{}, state, &dto.ResponsesStreamResponse{
					Type:    eventType,
					Message: "upstream overloaded",
				})
				require.Error(t, err)
				assert.Empty(t, results)
				results, err = FinalizeStreamResponse(nil, &convmeta.Values{}, state)
				require.NoError(t, err)
				assert.Empty(t, results)
			})
		}
	}
}

func TestResponsesFailedTerminalKeepsReportedUsage(t *testing.T) {
	for _, target := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatClaude, types.RelayFormatGemini} {
		t.Run(string(target), func(t *testing.T) {
			state, err := NewResponseStreamState(types.RelayFormatOpenAIResponses, target, ResponseStreamOptions{Model: "gpt-test"})
			require.NoError(t, err)
			info := &convmeta.Values{}
			_, err = ConvertStreamResponseChunk(t.Context(), info, state, &dto.ResponsesStreamResponse{
				Type: "response.created", Response: &dto.OpenAIResponsesResponse{Usage: &dto.Usage{InputTokens: 10}},
			})
			require.NoError(t, err)
			_, err = ConvertStreamResponseChunk(t.Context(), info, state, &dto.ResponsesStreamResponse{
				Type: "response.output_text.delta", Delta: "partial",
			})
			require.NoError(t, err)
			results, err := ConvertStreamResponseChunk(t.Context(), info, state, &dto.ResponsesStreamResponse{
				Type: "response.completed", Response: &dto.OpenAIResponsesResponse{
					Status: []byte(`"failed"`), Usage: &dto.Usage{InputTokens: 10, OutputTokens: 2, TotalTokens: 12},
				},
			})
			require.Error(t, err)
			assert.Empty(t, results)
			require.NotNil(t, state.Usage())
			assert.Equal(t, 10, state.Usage().PromptTokens)
			assert.Equal(t, 2, state.Usage().CompletionTokens)
			assert.Equal(t, 12, state.Usage().TotalTokens)
			results, err = FinalizeStreamResponse(t.Context(), info, state)
			require.NoError(t, err)
			assert.Empty(t, results)
		})
	}
}

// Gemini promptTokenCount includes cache reads; cachedContentTokenCount must
// report them on every route that builds Gemini usage from chat usage.
func TestConvertResponseToGeminiReportsCachedContentTokens(t *testing.T) {
	const claudeUsage = `{"input_tokens":2054,"cache_creation_input_tokens":0,"cache_read_input_tokens":12981,"output_tokens":42}`
	const chatUsage = `{"prompt_tokens":1000,"completion_tokens":5,"total_tokens":1005,"prompt_tokens_details":{"cached_tokens":800}}`
	tests := []struct {
		name       string
		from       types.RelayFormat
		response   any
		stream     []any
		stateless  any
		wantPrompt int
		wantCached int
	}{
		{
			name:     "claude",
			from:     types.RelayFormatClaude,
			response: claudeStreamChunk(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-test","content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","usage":` + claudeUsage + `}`),
			stream: []any{
				claudeStreamChunk(`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-test","content":[],"usage":{"input_tokens":2054,"cache_creation_input_tokens":0,"cache_read_input_tokens":12981,"output_tokens":1}}}`),
				claudeStreamChunk(`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`),
				claudeStreamChunk(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`),
				claudeStreamChunk(`{"type":"content_block_stop","index":0}`),
				claudeStreamChunk(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":` + claudeUsage + `}`),
				claudeStreamChunk(`{"type":"message_stop"}`),
			},
			wantPrompt: 15035,
			wantCached: 12981,
		},
		{
			name: "chat",
			from: types.RelayFormatOpenAI,
			response: &dto.OpenAITextResponse{
				Choices: []dto.OpenAITextResponseChoice{{Message: dto.Message{Role: "assistant", Content: "hi"}, FinishReason: "stop"}},
				Usage: dto.Usage{
					PromptTokens:        1000,
					CompletionTokens:    5,
					TotalTokens:         1005,
					PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 800},
				},
			},
			stream: []any{
				chatStreamChunk(`{"id":"c1","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":"stop"}]}`),
				chatStreamChunk(`{"id":"c1","choices":[],"usage":` + chatUsage + `}`),
			},
			stateless:  chatStreamChunk(`{"id":"c1","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":"stop"}],"usage":` + chatUsage + `}`),
			wantPrompt: 1000,
			wantCached: 800,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := &convmeta.Values{}
			result, err := ConvertResponse(nil, info, types.RelayFormatGemini, tt.response)
			require.NoError(t, err)
			gemini, ok := result.Value.(*dto.GeminiChatResponse)
			require.True(t, ok)
			assert.Equal(t, tt.wantPrompt, gemini.UsageMetadata.PromptTokenCount)
			assert.Equal(t, tt.wantCached, gemini.UsageMetadata.CachedContentTokenCount)

			state, err := NewResponseStreamState(tt.from, types.RelayFormatGemini, ResponseStreamOptions{})
			require.NoError(t, err)
			var results []ResponseResult
			for _, chunk := range tt.stream {
				chunkResults, err := ConvertStreamResponseChunk(nil, info, state, chunk)
				require.NoError(t, err)
				results = append(results, chunkResults...)
			}
			finals, err := FinalizeStreamResponse(nil, info, state)
			require.NoError(t, err)
			results = append(results, finals...)
			require.NotEmpty(t, results)
			// Gemini clients read usage from the last chunk.
			last, ok := results[len(results)-1].Value.(*dto.GeminiChatResponse)
			require.True(t, ok)
			assert.Equal(t, tt.wantPrompt, last.UsageMetadata.PromptTokenCount)
			assert.Equal(t, tt.wantCached, last.UsageMetadata.CachedContentTokenCount)

			if tt.stateless == nil {
				return
			}
			result, err = ConvertStreamResponse(nil, info, types.RelayFormatGemini, tt.stateless)
			require.NoError(t, err)
			chunk, ok := result.Value.(*dto.GeminiChatResponse)
			require.True(t, ok)
			assert.Equal(t, tt.wantPrompt, chunk.UsageMetadata.PromptTokenCount)
			assert.Equal(t, tt.wantCached, chunk.UsageMetadata.CachedContentTokenCount)
		})
	}
}

func TestResponsesToGeminiStreamFinalUsage(t *testing.T) {
	for _, tc := range []struct {
		name, first, last                string
		prompt, output, thoughts, cached int
		reason                           string
	}{
		{"completed", "", `{"type":"response.completed","response":{"usage":{"input_tokens":1000,"output_tokens":5,"total_tokens":1005}}}`, 1000, 5, 0, 0, "STOP"},
		{"split", `{"type":"response.in_progress","response":{"usage":{"input_tokens":1000,"input_tokens_details":{"cached_tokens":800}}}}`, `{"type":"response.done","response":{"usage":{"output_tokens":5}}}`, 1000, 5, 0, 800, "STOP"},
		{"reasoning", "", `{"type":"response.completed","response":{"usage":{"input_tokens":1000,"output_tokens":9,"output_tokens_details":{"reasoning_tokens":4}}}}`, 1000, 5, 4, 0, "STOP"},
		{"incomplete", `{"type":"response.created","response":{"usage":{"input_tokens":1000}}}`, `{"type":"response.incomplete","response":{"incomplete_details":{"reason":"max_output_tokens"},"usage":{"output_tokens":3}}}`, 1000, 3, 0, 0, "MAX_TOKENS"},
		{"no usage", "", `{"type":"response.completed","response":{}}`, 2, 0, 0, 0, "STOP"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state, err := NewResponseStreamState(types.RelayFormatOpenAIResponses, types.RelayFormatGemini, ResponseStreamOptions{})
			require.NoError(t, err)
			info := &convmeta.Values{EstimatePromptTokens: 2}
			var chunks []*dto.GeminiChatResponse
			for _, raw := range []string{tc.first, `{"type":"response.output_text.delta","delta":"hello"}`, tc.last} {
				if raw == "" {
					continue
				}
				results, err := ConvertStreamResponseChunk(t.Context(), info, state, responsesStreamChunk(raw))
				require.NoError(t, err)
				for _, result := range results {
					chunk, ok := result.Value.(*dto.GeminiChatResponse)
					require.True(t, ok)
					chunks = append(chunks, chunk)
				}
			}
			finals, err := FinalizeStreamResponse(t.Context(), info, state)
			require.NoError(t, err)
			assert.Empty(t, finals)
			require.Len(t, chunks, 2)
			require.Len(t, chunks[0].Candidates, 1)
			require.Len(t, chunks[0].Candidates[0].Content.Parts, 1)
			assert.Equal(t, "hello", chunks[0].Candidates[0].Content.Parts[0].Text)
			assert.Equal(t, 2, chunks[0].UsageMetadata.PromptTokenCount)
			require.Len(t, chunks[1].Candidates, 1)
			assert.Equal(t, &tc.reason, chunks[1].Candidates[0].FinishReason)
			usage := chunks[1].UsageMetadata
			assert.Equal(t, tc.prompt, usage.PromptTokenCount)
			assert.Equal(t, tc.output, usage.CandidatesTokenCount)
			assert.Equal(t, tc.thoughts, usage.ThoughtsTokenCount)
			assert.Equal(t, tc.prompt+tc.output+tc.thoughts, usage.TotalTokenCount)
			assert.Equal(t, tc.cached, usage.CachedContentTokenCount)
			assert.Nil(t, usage.BillingUsage)
		})
	}
}

func TestResponsesToGeminiStreamKeepsEstimatedTail(t *testing.T) {
	state, err := NewResponseStreamState(types.RelayFormatOpenAIResponses, types.RelayFormatGemini, ResponseStreamOptions{})
	require.NoError(t, err)
	for _, raw := range []string{
		`{"type":"response.in_progress","response":{"usage":{"input_tokens":1000,"input_tokens_details":{"cached_tokens":800}}}}`,
		`{"type":"response.output_text.delta","delta":"hello"}`,
	} {
		_, err := ConvertStreamResponseChunk(t.Context(), nil, state, responsesStreamChunk(raw))
		require.NoError(t, err)
	}
	// Without a terminal event the gateway supplies an estimate for the missing output.
	require.Zero(t, state.Usage().TotalTokens)
	estimate := &dto.Usage{PromptTokens: 2, CompletionTokens: 5, TotalTokens: 7}
	state.SetUsage(estimate)
	tail, err := FinalizeStreamResponse(t.Context(), nil, state)
	require.NoError(t, err)
	require.Len(t, tail, 2)
	last, ok := tail[1].Value.(*dto.GeminiChatResponse)
	require.True(t, ok)
	assert.Empty(t, last.Candidates)
	assert.Equal(t, 1000, last.UsageMetadata.PromptTokenCount)
	assert.Equal(t, 5, last.UsageMetadata.CandidatesTokenCount)
	assert.Equal(t, 1005, last.UsageMetadata.TotalTokenCount)
	assert.Equal(t, 800, last.UsageMetadata.CachedContentTokenCount)
	assert.Equal(t, 2, estimate.PromptTokens)
}

func TestResponseUsageMatrixChatAndResponsesDetails(t *testing.T) {
	chat := textRegistryChatResponse()
	chat.Usage = dto.Usage{
		PromptTokens:     10,
		CompletionTokens: 5,
		TotalTokens:      20,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens:         3,
			CachedCreationTokens: 2,
			CacheWriteTokens:     6,
			TextTokens:           4,
			AudioTokens:          1,
			ImageTokens:          5,
		},
		CompletionTokenDetails: dto.OutputTokenDetails{
			ReasoningTokens: 2,
			TextTokens:      2,
			AudioTokens:     1,
			ImageTokens:     2,
		},
	}
	result, err := ConvertResponse(nil, nil, types.RelayFormatOpenAIResponses, chat)
	require.NoError(t, err)
	assert.Equal(t, 10, result.Usage.InputTokens)
	assert.Equal(t, 5, result.Usage.OutputTokens)
	assert.Equal(t, 20, result.Usage.TotalTokens)
	require.NotNil(t, result.Usage.InputTokensDetails)
	assert.Equal(t, 3, result.Usage.InputTokensDetails.CachedTokens)
	assert.Equal(t, 2, result.Usage.InputTokensDetails.CachedCreationTokens)
	assert.Equal(t, 6, result.Usage.InputTokensDetails.CacheWriteTokens)
	assert.Equal(t, 4, result.Usage.InputTokensDetails.TextTokens)
	assert.Equal(t, 1, result.Usage.InputTokensDetails.AudioTokens)
	assert.Equal(t, 5, result.Usage.InputTokensDetails.ImageTokens)
	assert.Equal(t, 2, result.Usage.CompletionTokenDetails.ReasoningTokens)
	assert.Equal(t, 2, result.Usage.CompletionTokenDetails.TextTokens)
	assert.Equal(t, 1, result.Usage.CompletionTokenDetails.AudioTokens)
	assert.Equal(t, 2, result.Usage.CompletionTokenDetails.ImageTokens)

	responses := &dto.OpenAIResponsesResponse{
		ID:        "resp_1",
		Status:    []byte(`"completed"`),
		Model:     "gpt-test",
		Output:    []dto.ResponsesOutput{},
		CreatedAt: 123,
		Usage: &dto.Usage{
			InputTokens:  12,
			OutputTokens: 8,
			TotalTokens:  21,
			InputTokensDetails: &dto.InputTokenDetails{
				CachedTokens:         4,
				CachedCreationTokens: 1,
				CacheWriteTokens:     7,
				TextTokens:           5,
				AudioTokens:          2,
				ImageTokens:          1,
			},
			CompletionTokenDetails: dto.OutputTokenDetails{
				ReasoningTokens: 3,
				TextTokens:      4,
				AudioTokens:     1,
				ImageTokens:     3,
			},
		},
	}
	result, err = ConvertResponse(nil, nil, types.RelayFormatOpenAI, responses)
	require.NoError(t, err)
	assert.Equal(t, 12, result.Usage.PromptTokens)
	assert.Equal(t, 8, result.Usage.CompletionTokens)
	assert.Equal(t, 21, result.Usage.TotalTokens)
	assert.Equal(t, 4, result.Usage.PromptTokensDetails.CachedTokens)
	assert.Equal(t, 1, result.Usage.PromptTokensDetails.CachedCreationTokens)
	assert.Equal(t, 7, result.Usage.PromptTokensDetails.CacheWriteTokens)
	assert.Equal(t, 5, result.Usage.PromptTokensDetails.TextTokens)
	assert.Equal(t, 2, result.Usage.PromptTokensDetails.AudioTokens)
	assert.Equal(t, 1, result.Usage.PromptTokensDetails.ImageTokens)
	assert.Equal(t, 3, result.Usage.CompletionTokenDetails.ReasoningTokens)
	assert.Equal(t, 4, result.Usage.CompletionTokenDetails.TextTokens)
	assert.Equal(t, 1, result.Usage.CompletionTokenDetails.AudioTokens)
	assert.Equal(t, 3, result.Usage.CompletionTokenDetails.ImageTokens)
}

func textRegistryChatResponse() *dto.OpenAITextResponse {
	msg := dto.Message{
		Role:    "assistant",
		Content: "hello",
	}
	msg.SetToolCalls([]dto.ToolCallRequest{
		{
			ID:   "call_1",
			Type: "function",
			Function: dto.FunctionRequest{
				Name:      "lookup",
				Arguments: `{"q":"x"}`,
			},
		},
	})
	return &dto.OpenAITextResponse{
		Id:      "chatcmpl_1",
		Model:   "gpt-test",
		Created: 123,
		Choices: []dto.OpenAITextResponseChoice{
			{
				Index:        0,
				Message:      msg,
				FinishReason: "tool_calls",
			},
		},
		Usage: dto.Usage{PromptTokens: 4, CompletionTokens: 5, TotalTokens: 9},
	}
}

func textRegistryResponsesResponse() *dto.OpenAIResponsesResponse {
	return &dto.OpenAIResponsesResponse{
		ID:        "resp_1",
		CreatedAt: 123,
		Model:     "gpt-test",
		Status:    []byte(`"completed"`),
		Output: []dto.ResponsesOutput{
			{
				Type: "message",
				Role: "assistant",
				Content: []dto.ResponsesOutputContent{
					{Type: "output_text", Text: "hello"},
				},
			},
			{
				Type:      "function_call",
				ID:        "call_1",
				CallId:    "call_1",
				Name:      "lookup",
				Arguments: []byte(`{"q":"x"}`),
			},
		},
		Usage: &dto.Usage{InputTokens: 4, OutputTokens: 7, TotalTokens: 11},
	}
}

func respPtr[T any](value T) *T {
	return &value
}

func TestConvertResponseToResponsesRestoresRecordedCustomTools(t *testing.T) {
	info := &convmeta.Values{ResponsesTools: &convmeta.ResponsesToolState{CustomToolNames: map[string]struct{}{"exec": {}}}}
	chatMessage := dto.Message{Role: "assistant"}
	chatMessage.SetToolCalls([]dto.ToolCallRequest{{ID: "call_exec", Type: "function", Function: dto.FunctionRequest{Name: "exec", Arguments: `{"input":"ls"}`}}})
	geminiExecCall := `{"candidates":[{"finishReason":"STOP","content":{"role":"model","parts":[{"functionCall":{"name":"exec","args":{"input":"ls"}}}]}}],"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":2,"totalTokenCount":6}}`
	tests := []struct {
		name     string
		from     types.RelayFormat
		response any
		stream   []any
	}{
		{
			name: "chat",
			from: types.RelayFormatOpenAI,
			response: &dto.OpenAITextResponse{
				Id:      "chatcmpl_1",
				Model:   "gpt-test",
				Choices: []dto.OpenAITextResponseChoice{{Message: chatMessage, FinishReason: "tool_calls"}},
			},
			stream: []any{
				chatStreamChunk(`{"id":"chatcmpl_1","model":"gpt-test","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_exec","type":"function","function":{"name":"exec","arguments":"{\"input\":"}}]}}]}`),
				chatStreamChunk(`{"id":"chatcmpl_1","model":"gpt-test","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"ls\"}"}}]},"finish_reason":"tool_calls"}]}`),
			},
		},
		{
			name: "claude",
			from: types.RelayFormatClaude,
			response: &dto.ClaudeResponse{
				Id:         "msg_1",
				Type:       "message",
				Role:       "assistant",
				Model:      "claude-test",
				StopReason: "tool_use",
				Content:    []dto.ClaudeMediaMessage{{Type: "tool_use", Id: "toolu_exec", Name: "exec", Input: map[string]any{"input": "ls"}}},
			},
			stream: []any{
				claudeStreamChunk(`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-test","content":[],"usage":{"input_tokens":4,"output_tokens":0}}}`),
				claudeStreamChunk(`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_exec","name":"exec","input":{}}}`),
				claudeStreamChunk(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"input\":"}}`),
				claudeStreamChunk(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"\"ls\"}"}}`),
				claudeStreamChunk(`{"type":"content_block_stop","index":0}`),
				claudeStreamChunk(`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":2}}`),
				claudeStreamChunk(`{"type":"message_stop"}`),
			},
		},
		{
			name:     "gemini",
			from:     types.RelayFormatGemini,
			response: geminiStreamChunk(geminiExecCall),
			stream:   []any{geminiStreamChunk(geminiExecCall)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ConvertResponse(nil, info, types.RelayFormatOpenAIResponses, tt.response)
			require.NoError(t, err)
			responses, ok := result.Value.(*dto.OpenAIResponsesResponse)
			require.True(t, ok)
			require.Len(t, responses.Output, 1)
			assert.Equal(t, "custom_tool_call", responses.Output[0].Type)
			assert.Equal(t, "exec", responses.Output[0].Name)
			assert.Equal(t, `"ls"`, string(responses.Output[0].Input))

			state, err := NewResponseStreamState(tt.from, types.RelayFormatOpenAIResponses, ResponseStreamOptions{ID: "resp_1", Model: "model-test"})
			require.NoError(t, err)
			var results []ResponseResult
			for _, chunk := range tt.stream {
				chunkResults, err := ConvertStreamResponseChunk(nil, info, state, chunk)
				require.NoError(t, err)
				results = append(results, chunkResults...)
			}
			finals, err := FinalizeStreamResponse(nil, info, state)
			require.NoError(t, err)
			results = append(results, finals...)

			var toolEvents []string
			for _, result := range results {
				event, ok := result.Value.(ChatToResponsesStreamEvent)
				require.True(t, ok)
				switch {
				case event.Payload.Item != nil && event.Payload.Item.Type != "message":
					toolEvents = append(toolEvents, event.Type+" "+event.Payload.Item.Type+" "+string(event.Payload.Item.Input))
				case event.Type == "response.custom_tool_call_input.delta":
					toolEvents = append(toolEvents, event.Type+" "+event.Payload.Delta)
				case event.Type == "response.custom_tool_call_input.done":
					require.NotNil(t, event.Payload.Input)
					toolEvents = append(toolEvents, event.Type+" "+*event.Payload.Input)
				case strings.Contains(event.Type, "function_call_arguments"):
					toolEvents = append(toolEvents, event.Type)
				}
			}
			assert.Equal(t, []string{
				`response.output_item.added custom_tool_call ""`,
				"response.custom_tool_call_input.delta ls",
				"response.custom_tool_call_input.done ls",
				`response.output_item.done custom_tool_call "ls"`,
			}, toolEvents)
		})
	}
}

func TestGeminiToolCallFinishReason(t *testing.T) {
	for _, tc := range []struct {
		reason, chat, messages, responses string
	}{
		{"MAX_TOKENS", "length", "max_tokens", `"incomplete"`},
		{"STOP", "tool_calls", "tool_use", `"completed"`},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			response := &dto.GeminiChatResponse{Candidates: []dto.GeminiChatCandidate{{
				FinishReason: &tc.reason,
				Content: dto.GeminiChatContent{Parts: []dto.GeminiPart{
					{FunctionCall: &dto.FunctionCall{FunctionName: "lookup", Arguments: map[string]any{"q": "x"}}},
				}},
			}}}
			info := &convmeta.Values{ChannelMetaAttached: true, UpstreamModelName: "gemini-test"}
			chat, err := ConvertResponse(nil, info, types.RelayFormatOpenAI, response)
			require.NoError(t, err)
			choices := chat.Value.(*dto.OpenAITextResponse).Choices
			require.Len(t, choices, 1)
			assert.Equal(t, tc.chat, choices[0].FinishReason)
			assert.Len(t, choices[0].Message.ParseToolCalls(), 1)

			messages, err := ConvertResponse(nil, info, types.RelayFormatClaude, chat.Value)
			require.NoError(t, err)
			message := messages.Value.(*dto.ClaudeResponse)
			assert.Equal(t, tc.messages, message.StopReason)
			require.Len(t, message.Content, 1)
			assert.Equal(t, "lookup", message.Content[0].Name)

			responses, err := ConvertResponse(nil, info, types.RelayFormatOpenAIResponses, response)
			require.NoError(t, err)
			result := responses.Value.(*dto.OpenAIResponsesResponse)
			assert.Equal(t, tc.responses, string(result.Status))
			require.Len(t, result.Output, 1)
			assert.Equal(t, "lookup", result.Output[0].Name)
		})
	}
}

func TestGeminiToolCallFinishReasonPerCandidate(t *testing.T) {
	stop, safety, empty := "STOP", "SAFETY", ""
	call := dto.GeminiChatContent{Parts: []dto.GeminiPart{{FunctionCall: &dto.FunctionCall{FunctionName: "lookup"}}}}
	response := ResponseGeminiChat2OpenAI("test", 1, &dto.GeminiChatResponse{Candidates: []dto.GeminiChatCandidate{
		{Content: call},
		{Index: 1, FinishReason: &stop, Content: dto.GeminiChatContent{Parts: []dto.GeminiPart{{Text: "hello"}}}},
		{Index: 2, FinishReason: &safety, Content: call},
		{Index: 3, FinishReason: &empty, Content: call},
	}})
	require.Len(t, response.Choices, 4)
	assert.Equal(t, "tool_calls", response.Choices[0].FinishReason)
	assert.Equal(t, "stop", response.Choices[1].FinishReason)
	assert.Equal(t, "content_filter", response.Choices[2].FinishReason)
	assert.Equal(t, "tool_calls", response.Choices[3].FinishReason)
}
