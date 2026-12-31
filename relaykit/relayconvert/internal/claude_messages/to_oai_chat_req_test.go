package claudemessages

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/internal/convdiag"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaudeChatCacheControlByUpstream(t *testing.T) {
	const marker = `{"type":"ephemeral","ttl":"5m"}`
	req := dto.ClaudeRequest{
		Model:    "claude-test",
		Metadata: []byte(`{"user_id":"user-123"}`),
		System:   []dto.ClaudeMediaMessage{{Type: "text", Text: lo.ToPtr("rules"), CacheControl: []byte(marker)}},
		Messages: []dto.ClaudeMessage{{Role: "user", Content: []dto.ClaudeMediaMessage{
			{Type: "text", Text: lo.ToPtr("hello"), CacheControl: []byte(marker)},
			{Type: "text", Text: lo.ToPtr("world")},
		}}},
	}
	for _, tc := range []struct {
		name, model  string
		router, keep bool
	}{
		{"plain Chat", "gpt-4o", false, false},
		{"Claude name alone", "anthropic/claude-sonnet-4", false, false},
		{"OpenRouter Qwen", "qwen/qwen3-coder-plus", true, true},
		{"OpenRouter Gemini", "google/gemini-2.5-pro", true, true},
		{"OpenRouter GPT", "openai/gpt-5.6", true, true},
		{"strict Chat", "glm-5.2", false, false},
		{"OpenRouter Claude", "anthropic/claude-sonnet-4", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta := &convmeta.Values{ChannelMetaAttached: true, UpstreamModelName: tc.model, Options: &convmeta.Options{OpenRouterDialect: tc.router}}
			got, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), req, meta)
			require.NoError(t, err)
			require.Len(t, got.Messages, 2)
			assert.Empty(t, got.PromptCacheKey)
			for i, text := range []string{"rules", "hello"} {
				parts := got.Messages[i].ParseContent()
				require.NotEmpty(t, parts)
				assert.Equal(t, text, parts[0].Text)
				if tc.keep {
					assert.JSONEq(t, marker, string(parts[0].CacheControl))
				} else {
					assert.Empty(t, parts[0].CacheControl)
				}
			}
			parts := got.Messages[1].ParseContent()
			require.Len(t, parts, 2)
			assert.Equal(t, "world", parts[1].Text)
			assert.Empty(t, parts[1].CacheControl)
		})
	}
}

func TestOpenRouterUnmarkedSystemKeepsString(t *testing.T) {
	meta := &convmeta.Values{ChannelMetaAttached: true, UpstreamModelName: "qwen/qwen3-coder-plus", Options: &convmeta.Options{OpenRouterDialect: true}}
	req := dto.ClaudeRequest{Model: "qwen/qwen3-coder-plus", System: []dto.ClaudeMediaMessage{
		{Type: "text", Text: lo.ToPtr("one")}, {Type: "text", Text: lo.ToPtr(" two")},
	}}
	got, err := ClaudeMessagesRequestToOpenAIChat(t.Context(), req, meta)
	require.NoError(t, err)
	require.Len(t, got.Messages, 1)
	assert.Equal(t, "one two", got.Messages[0].Content)
}

func TestClaudeMessagesRequestToOpenAIChatToolResultContent(t *testing.T) {
	const imageData = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	const dataURL = "data:image/png;base64," + imageData
	imageBlock := dto.ClaudeMediaMessage{
		Type:   "image",
		Source: &dto.ClaudeMessageSource{Type: "base64", MediaType: "image/png", Data: imageData},
	}
	textBlock := func(text string) dto.ClaudeMediaMessage {
		return dto.ClaudeMediaMessage{Type: "text", Text: lo.ToPtr(text)}
	}

	tests := []struct {
		name        string
		content     any
		wantContent string
		wantImages  []string
	}{
		{
			name:        "string passes through",
			content:     "done",
			wantContent: "done",
		},
		{
			name:        "text and image keep text on tool message",
			content:     []dto.ClaudeMediaMessage{textBlock("screenshot taken"), imageBlock},
			wantContent: "screenshot taken",
			wantImages:  []string{dataURL},
		},
		{
			name:        "image only uses placeholder",
			content:     []dto.ClaudeMediaMessage{imageBlock},
			wantContent: "[image]",
			wantImages:  []string{dataURL},
		},
		{
			name: "url image source is forwarded as is",
			content: []dto.ClaudeMediaMessage{{
				Type:   "image",
				Source: &dto.ClaudeMessageSource{Type: "url", Url: "https://example.com/shot.png"},
			}},
			wantContent: "[image]",
			wantImages:  []string{"https://example.com/shot.png"},
		},
		{
			name:        "text blocks join with newline",
			content:     []dto.ClaudeMediaMessage{textBlock("first"), textBlock(""), textBlock("second")},
			wantContent: "first\nsecond",
		},
		{
			name:        "unknown block keeps whole array",
			content:     []dto.ClaudeMediaMessage{textBlock("see doc"), {Type: "document", Data: "opaque"}},
			wantContent: `[{"type":"text","text":"see doc"},{"type":"document","data":"opaque"}]`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), dto.ClaudeRequest{
				Model:     "claude-test",
				MaxTokens: lo.ToPtr(uint(64)),
				Messages: []dto.ClaudeMessage{
					{Role: "user", Content: "take a screenshot"},
					{Role: "assistant", Content: []dto.ClaudeMediaMessage{
						{Type: "tool_use", Id: "toolu_1", Name: "screenshot", Input: map[string]any{}},
					}},
					{Role: "user", Content: []dto.ClaudeMediaMessage{
						{Type: "tool_result", ToolUseId: "toolu_1", Content: tt.content},
						textBlock("what do you see?"),
					}},
				},
			}, &convmeta.Values{})
			require.NoError(t, err)

			require.Len(t, got.Messages, 4)
			tool := got.Messages[2]
			assert.Equal(t, "tool", tool.Role)
			assert.Equal(t, "toolu_1", tool.ToolCallId)
			if tt.wantImages == nil && tt.wantContent[0] == '[' {
				assert.JSONEq(t, tt.wantContent, tool.StringContent())
			} else {
				assert.Equal(t, tt.wantContent, tool.StringContent())
			}

			user := got.Messages[3]
			assert.Equal(t, "user", user.Role)
			parts := user.ParseContent()
			require.Len(t, parts, len(tt.wantImages)+1)
			for i, wantURL := range tt.wantImages {
				assert.Equal(t, dto.ContentTypeImageURL, parts[i].Type)
				require.NotNil(t, parts[i].GetImageMedia())
				assert.Equal(t, wantURL, parts[i].GetImageMedia().Url)
			}
			assert.Equal(t, dto.ContentTypeText, parts[len(parts)-1].Type)
			assert.Equal(t, "what do you see?", parts[len(parts)-1].Text)
		})
	}
}

func TestClaudeMessagesRequestToOpenAIChatKeepsParallelToolResultsContiguous(t *testing.T) {
	const dataURL = "data:image/png;base64,iVBORw0KGgo="
	got, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), dto.ClaudeRequest{
		Model:     "claude-test",
		MaxTokens: lo.ToPtr(uint(64)),
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: "screenshot and read the note"},
			{Role: "assistant", Content: []dto.ClaudeMediaMessage{
				{Type: "text", Text: lo.ToPtr("Let me look.")},
				{Type: "tool_use", Id: "toolu_shot", Name: "screenshot", Input: map[string]any{}},
				{Type: "tool_use", Id: "toolu_read", Name: "read_file", Input: map[string]any{"path": "note.txt"}},
			}},
			{Role: "user", Content: []dto.ClaudeMediaMessage{
				{Type: "tool_result", ToolUseId: "toolu_shot", Content: []dto.ClaudeMediaMessage{{
					Type:   "image",
					Source: &dto.ClaudeMessageSource{Type: "base64", MediaType: "image/png", Data: "iVBORw0KGgo="},
				}}},
				{Type: "tool_result", ToolUseId: "toolu_read", Content: "note contents"},
			}},
		},
	}, &convmeta.Values{})
	require.NoError(t, err)

	roles := make([]string, 0, len(got.Messages))
	for _, message := range got.Messages {
		roles = append(roles, message.Role)
	}
	assert.Equal(t, []string{"user", "assistant", "tool", "tool", "user"}, roles)
	assert.Len(t, got.Messages[1].ParseToolCalls(), 2)
	assert.Equal(t, "[image]", got.Messages[2].StringContent())
	assert.Equal(t, "toolu_shot", got.Messages[2].ToolCallId)
	assert.Equal(t, "note contents", got.Messages[3].StringContent())
	assert.NotContains(t, got.Messages[2].StringContent()+got.Messages[3].StringContent(), "base64")

	parts := got.Messages[4].ParseContent()
	require.Len(t, parts, 1)
	assert.Equal(t, dto.ContentTypeImageURL, parts[0].Type)
	require.NotNil(t, parts[0].GetImageMedia())
	assert.Equal(t, dataURL, parts[0].GetImageMedia().Url)
}

func TestClaudeToChatKeepsSingleStopSequenceAsArray(t *testing.T) {
	request := dto.ClaudeRequest{Model: "gpt-test", StopSequences: []string{"END"}}
	result, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), request, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"END"}, result.Stop)
}

func TestClaudeMessagesRequestToOpenAIChatSkipsEmptyTextBlocks(t *testing.T) {
	got, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), dto.ClaudeRequest{
		Model:     "claude-test",
		MaxTokens: lo.ToPtr(uint(64)),
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: "hi"},
			{Role: "assistant", Content: []dto.ClaudeMediaMessage{
				{Type: "text", Text: lo.ToPtr("")},
				{Type: "text"},
				{Type: "input_text", Text: lo.ToPtr("")},
				{Type: "text", Text: lo.ToPtr("answer")},
			}},
			{Role: "user", Content: []dto.ClaudeMediaMessage{
				{Type: "text"},
				{Type: "text", Text: lo.ToPtr("")},
			}},
			{Role: "assistant", Content: []dto.ClaudeMediaMessage{
				{Type: "text", Text: lo.ToPtr("")},
				{Type: "tool_use", Id: "toolu_1", Name: "lookup", Input: map[string]any{"q": "x"}},
			}},
		},
	}, &convmeta.Values{})
	require.NoError(t, err)

	require.Len(t, got.Messages, 3)
	assert.Equal(t, "user", got.Messages[0].Role)
	assert.Equal(t, "hi", got.Messages[0].StringContent())
	parts := got.Messages[1].ParseContent()
	require.Len(t, parts, 1)
	assert.Equal(t, "answer", parts[0].Text)
	assert.Equal(t, "assistant", got.Messages[2].Role)
	assert.Empty(t, got.Messages[2].ParseContent())
	toolCalls := got.Messages[2].ParseToolCalls()
	require.Len(t, toolCalls, 1)
	assert.Equal(t, "toolu_1", toolCalls[0].ID)

	raw, err := kitutil.Marshal(got)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `{"type":"text"}`)
}

func TestClaudeMessagesRequestToOpenAIChatSkipsEmptyDocumentAndSystemText(t *testing.T) {
	info := &convmeta.Values{
		UpstreamModelName:   "anthropic/claude-sonnet-5",
		ChannelMetaAttached: true,
		Options:             &convmeta.Options{OpenRouterDialect: true},
	}
	cacheControl := json.RawMessage(`{"type":"ephemeral"}`)
	got, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), dto.ClaudeRequest{
		Model:     "claude-test",
		MaxTokens: lo.ToPtr(uint(64)),
		System: []dto.ClaudeMediaMessage{
			{Type: "text", Text: lo.ToPtr("")},
			{Type: "text", Text: lo.ToPtr("system prompt"), CacheControl: cacheControl},
		},
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: []dto.ClaudeMediaMessage{
				{Type: "document", Source: &dto.ClaudeMessageSource{Type: "text", Data: ""}},
				{Type: "document", Source: &dto.ClaudeMessageSource{Type: "text", Data: "document text"}},
			}},
		},
	}, info)
	require.NoError(t, err)

	require.Len(t, got.Messages, 2)
	assert.Equal(t, "system", got.Messages[0].Role)
	systemParts := got.Messages[0].ParseContent()
	require.Len(t, systemParts, 1)
	assert.Equal(t, "system prompt", systemParts[0].Text)
	assert.JSONEq(t, string(cacheControl), string(systemParts[0].CacheControl))

	assert.Equal(t, "user", got.Messages[1].Role)
	userParts := got.Messages[1].ParseContent()
	require.Len(t, userParts, 1)
	assert.Equal(t, "document text", userParts[0].Text)

	raw, err := kitutil.Marshal(got)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `{"type":"text"}`)

	// All-empty OpenRouter system blocks do not emit an empty system message.
	got, err = ClaudeMessagesRequestToOpenAIChat(context.Background(), dto.ClaudeRequest{
		Model:     "claude-test",
		MaxTokens: lo.ToPtr(uint(64)),
		System:    []dto.ClaudeMediaMessage{{Type: "text", Text: lo.ToPtr("")}},
		Messages:  []dto.ClaudeMessage{{Role: "user", Content: "hi"}},
	}, info)
	require.NoError(t, err)
	require.Len(t, got.Messages, 1)
	assert.Equal(t, "user", got.Messages[0].Role)
}

func TestClaudeMessagesRequestToOpenAIChatRecordsEmptyBlockCacheMarkerLoss(t *testing.T) {
	cacheControl := json.RawMessage(`{"type":"ephemeral"}`)
	for _, tc := range []struct {
		name     string
		meta     *convmeta.Values
		block    dto.ClaudeMediaMessage
		keepMark bool
		wantLoss bool
	}{
		{
			name: "OpenRouter empty text",
			meta: &convmeta.Values{
				UpstreamModelName:   "anthropic/claude-sonnet-5",
				ChannelMetaAttached: true,
				Options:             &convmeta.Options{OpenRouterDialect: true},
			},
			block:    dto.ClaudeMediaMessage{Type: "text", Text: lo.ToPtr(""), CacheControl: cacheControl},
			wantLoss: true,
		},
		{
			name: "OpenRouter empty text null cache_control",
			meta: &convmeta.Values{
				UpstreamModelName:   "anthropic/claude-sonnet-5",
				ChannelMetaAttached: true,
				Options:             &convmeta.Options{OpenRouterDialect: true},
			},
			block: dto.ClaudeMediaMessage{Type: "text", Text: lo.ToPtr(""), CacheControl: json.RawMessage("null")},
		},
		{
			name: "native empty text",
			meta: &convmeta.Values{
				UpstreamModelName:   "gpt-5.6",
				ChannelMetaAttached: true,
				Options:             &convmeta.Options{NativeOpenAI: true},
			},
			block:    dto.ClaudeMediaMessage{Type: "text", Text: lo.ToPtr(""), CacheControl: cacheControl},
			keepMark: true,
			wantLoss: true,
		},
		{
			name: "native empty text document",
			meta: &convmeta.Values{
				UpstreamModelName:   "gpt-5.6",
				ChannelMetaAttached: true,
				Options:             &convmeta.Options{NativeOpenAI: true},
			},
			block:    dto.ClaudeMediaMessage{Type: "document", Source: &dto.ClaudeMessageSource{Type: "text", Data: ""}, CacheControl: cacheControl},
			keepMark: true,
			wantLoss: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := dto.ClaudeRequest{
				Model:     "claude-test",
				MaxTokens: lo.ToPtr(uint(64)),
				Messages: []dto.ClaudeMessage{
					{Role: "user", Content: []dto.ClaudeMediaMessage{
						tc.block,
						{Type: "text", Text: lo.ToPtr("after"), CacheControl: cacheControl},
					}},
				},
			}
			ctx, collector := convdiag.WithCollector(context.Background())
			got, err := ClaudeMessagesRequestToOpenAIChat(ctx, req, tc.meta)
			require.NoError(t, err)

			require.Len(t, got.Messages, 1)
			parts := got.Messages[0].ParseContent()
			require.Len(t, parts, 1)
			assert.Equal(t, "after", parts[0].Text)
			if tc.keepMark {
				assert.NotEmpty(t, parts[0].PromptCacheBreakpoint)
			} else {
				assert.JSONEq(t, string(cacheControl), string(parts[0].CacheControl))
			}
			diagnostics := collector.Diagnostics()
			if !tc.wantLoss {
				assert.Empty(t, diagnostics)
				tc.meta.Options.ToolLossPolicy = types.ConversionLossPolicyStrict
				_, err = ClaudeMessagesRequestToOpenAIChat(context.Background(), req, tc.meta)
				require.NoError(t, err)
				return
			}
			require.Len(t, diagnostics, 1)
			assert.Equal(t, "cache_breakpoint_unrepresentable", diagnostics[0].Code)

			tc.meta.Options.ToolLossPolicy = types.ConversionLossPolicyStrict
			_, err = ClaudeMessagesRequestToOpenAIChat(context.Background(), req, tc.meta)
			var loss *types.ConversionLossError
			require.ErrorAs(t, err, &loss)
		})
	}
}

func TestClaudeMessagesRequestToOpenAIChatRecordsEmptySystemCacheMarkerLoss(t *testing.T) {
	cacheControl := json.RawMessage(`{"type":"ephemeral"}`)
	for _, tc := range []struct {
		name            string
		info            *convmeta.Values
		system          []dto.ClaudeMediaMessage
		keepMark        bool
		systemHasMarker bool
		wantLoss        bool
	}{
		{
			name: "OpenRouter marked empty system",
			info: &convmeta.Values{
				UpstreamModelName:   "anthropic/claude-sonnet-5",
				ChannelMetaAttached: true,
				Options:             &convmeta.Options{OpenRouterDialect: true},
			},
			system: []dto.ClaudeMediaMessage{
				{Type: "text", Text: lo.ToPtr("rules"), CacheControl: cacheControl},
				{Type: "text", Text: lo.ToPtr(""), CacheControl: cacheControl},
			},
			systemHasMarker: true,
			wantLoss:        true,
		},
		{
			name: "OpenRouter null cache_control on empty system",
			info: &convmeta.Values{
				UpstreamModelName:   "anthropic/claude-sonnet-5",
				ChannelMetaAttached: true,
				Options:             &convmeta.Options{OpenRouterDialect: true},
			},
			system: []dto.ClaudeMediaMessage{
				{Type: "text", Text: lo.ToPtr("rules"), CacheControl: cacheControl},
				{Type: "text", Text: lo.ToPtr(""), CacheControl: json.RawMessage("null")},
			},
			systemHasMarker: true,
		},
		{
			name: "native marked and empty system",
			info: &convmeta.Values{
				UpstreamModelName:   "gpt-5.6",
				ChannelMetaAttached: true,
				Options:             &convmeta.Options{NativeOpenAI: true},
			},
			system: []dto.ClaudeMediaMessage{
				{Type: "text", Text: lo.ToPtr("rules"), CacheControl: cacheControl},
				{Type: "text", Text: lo.ToPtr(""), CacheControl: cacheControl},
			},
			keepMark:        true,
			systemHasMarker: true,
			wantLoss:        true,
		},
		{
			name: "native unmarked and marked empty system",
			info: &convmeta.Values{
				UpstreamModelName:   "gpt-5.6",
				ChannelMetaAttached: true,
				Options:             &convmeta.Options{NativeOpenAI: true},
			},
			system: []dto.ClaudeMediaMessage{
				{Type: "text", Text: lo.ToPtr("rules")},
				{Type: "text", Text: lo.ToPtr(""), CacheControl: cacheControl},
			},
			keepMark: true,
			wantLoss: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := dto.ClaudeRequest{
				Model:     "claude-test",
				MaxTokens: lo.ToPtr(uint(64)),
				System:    tc.system,
				Messages: []dto.ClaudeMessage{
					{Role: "user", Content: []dto.ClaudeMediaMessage{
						{Type: "text", Text: lo.ToPtr("question"), CacheControl: cacheControl},
					}},
				},
			}
			ctx, collector := convdiag.WithCollector(context.Background())
			got, err := ClaudeMessagesRequestToOpenAIChat(ctx, req, tc.info)
			require.NoError(t, err)

			require.Len(t, got.Messages, 2)
			systemParts := got.Messages[0].ParseContent()
			require.Len(t, systemParts, 1)
			assert.Equal(t, "rules", systemParts[0].Text)
			if tc.systemHasMarker {
				if tc.keepMark {
					assert.NotEmpty(t, systemParts[0].PromptCacheBreakpoint)
				} else {
					assert.JSONEq(t, string(cacheControl), string(systemParts[0].CacheControl))
				}
			}
			userParts := got.Messages[1].ParseContent()
			require.Len(t, userParts, 1)
			if tc.keepMark {
				assert.NotEmpty(t, userParts[0].PromptCacheBreakpoint)
			} else {
				assert.JSONEq(t, string(cacheControl), string(userParts[0].CacheControl))
			}
			diagnostics := collector.Diagnostics()
			if !tc.wantLoss {
				assert.Empty(t, diagnostics)
				tc.info.Options.ToolLossPolicy = types.ConversionLossPolicyStrict
				_, err = ClaudeMessagesRequestToOpenAIChat(context.Background(), req, tc.info)
				require.NoError(t, err)
				return
			}
			require.Len(t, diagnostics, 1)
			assert.Equal(t, "cache_breakpoint_unrepresentable", diagnostics[0].Code)
			assert.Equal(t, "system[1].cache_control", diagnostics[0].Path)

			tc.info.Options.ToolLossPolicy = types.ConversionLossPolicyStrict
			_, err = ClaudeMessagesRequestToOpenAIChat(context.Background(), req, tc.info)
			var loss *types.ConversionLossError
			require.ErrorAs(t, err, &loss)
		})
	}
}
