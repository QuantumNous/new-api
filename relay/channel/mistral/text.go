package mistral

import (
	"crypto/sha256"
	"encoding/binary"
	"math"

	"github.com/MoeForge/moego/regexp"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

var mistralToolCallIdRegexp = regexp.MustCompile("^[a-zA-Z0-9]{9}$")

const mistralToolCallIDAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// MistralChatRequest represents a Mistral chat completions request payload.
type MistralChatRequest struct {
	Model             string                `json:"model,omitempty"`
	Messages          []dto.Message         `json:"messages,omitempty"`
	Stream            *bool                 `json:"stream,omitempty"`
	MaxTokens         *uint                 `json:"max_tokens,omitempty"`
	ReasoningEffort   string                `json:"reasoning_effort,omitempty"`
	Temperature       *float64              `json:"temperature,omitempty"`
	TopP              *float64              `json:"top_p,omitempty"`
	TopK              *int                  `json:"top_k,omitempty"`
	Stop              any                   `json:"stop,omitempty"`
	N                 *int                  `json:"n,omitempty"`
	PresencePenalty   *float64              `json:"presence_penalty,omitempty"`
	FrequencyPenalty  *float64              `json:"frequency_penalty,omitempty"`
	ResponseFormat    *dto.ResponseFormat   `json:"response_format,omitempty"`
	RandomSeed        *int64                `json:"random_seed,omitempty"`
	Tools             []dto.ToolCallRequest `json:"tools,omitempty"`
	ToolChoice        any                   `json:"tool_choice,omitempty"`
	ParallelToolCalls *bool                 `json:"parallel_tool_calls,omitempty"`
	PromptCacheKey    string                `json:"prompt_cache_key,omitempty"`
}

// normalizeMistralToolCallID deterministically maps non-conforming tool call
// IDs into Mistral's required 9-character alphanumeric format to preserve prompt caching.
func normalizeMistralToolCallID(id string) string {
	if mistralToolCallIdRegexp.MatchString(id) {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	v := binary.BigEndian.Uint64(sum[:8])
	var buf [9]byte
	for i := range 9 {
		buf[i] = mistralToolCallIDAlphabet[v%62]
		v /= 62
	}
	return string(buf[:])
}

func requestOpenAI2Mistral(request *dto.GeneralOpenAIRequest) *MistralChatRequest {
	messages := make([]dto.Message, 0, len(request.Messages))
	for _, message := range request.Messages {
		// 1. tool_calls.id
		toolCalls := message.ParseToolCalls()
		if toolCalls != nil {
			for i := range toolCalls {
				toolCalls[i].ID = normalizeMistralToolCallID(toolCalls[i].ID)
			}
			message.SetToolCalls(toolCalls)
		}

		// 2. tool_call_id
		if message.ToolCallId != "" {
			message.ToolCallId = normalizeMistralToolCallID(message.ToolCallId)
		}

		role := message.Role
		if role == "developer" {
			role = "system"
		}
		if role == "user" && len(messages) > 0 && messages[len(messages)-1].Role == "tool" {
			messages = append(messages, dto.Message{
				Role: "assistant",
				Content: []dto.MediaContent{{
					Type: dto.ContentTypeText,
					Text: "Done.",
				}},
			})
		}

		mediaMessages := message.ParseContent()
		if role == "assistant" && message.ToolCalls != nil && message.Content == "" {
			mediaMessages = []dto.MediaContent{}
		}
		for j := range mediaMessages {
			if mediaMessages[j].Type == dto.ContentTypeImageURL {
				if imageUrl := mediaMessages[j].GetImageMedia(); imageUrl != nil {
					mediaMessages[j].ImageUrl = imageUrl.Url
				}
			}
		}
		message.SetMediaContent(mediaMessages)
		messages = append(messages, dto.Message{
			Role:       role,
			Content:    message.Content,
			ToolCalls:  message.ToolCalls,
			ToolCallId: message.ToolCallId,
		})
	}
	out := &MistralChatRequest{
		Model:             request.Model,
		Messages:          messages,
		Stream:            request.Stream,
		ReasoningEffort:   request.ReasoningEffort,
		Temperature:       request.Temperature,
		TopP:              request.TopP,
		TopK:              request.TopK,
		Stop:              request.Stop,
		N:                 request.N,
		PresencePenalty:   request.PresencePenalty,
		FrequencyPenalty:  request.FrequencyPenalty,
		ResponseFormat:    request.ResponseFormat,
		Tools:             request.Tools,
		ToolChoice:        request.ToolChoice,
		ParallelToolCalls: request.ParallelTooCalls,
		PromptCacheKey:    request.PromptCacheKey,
	}
	if request.MaxTokens != nil || request.MaxCompletionTokens != nil {
		maxTokens := request.GetMaxTokens()
		out.MaxTokens = &maxTokens
	}
	if request.Seed != nil && !math.IsNaN(*request.Seed) && !math.IsInf(*request.Seed, 0) {
		seed := int64(*request.Seed)
		out.RandomSeed = &seed
	}
	return out
}
