package claudemessages

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMessageStartZeroOutputSidecarRemainsRefreshable(t *testing.T) {
	t.Parallel()

	info := &ClaudeResponseInfo{Usage: &dto.Usage{}}
	ok := FormatClaudeResponseInfo(&dto.ClaudeResponse{
		Type: "message_start",
		Message: &dto.ClaudeMediaMessage{
			Id:    "msg_1",
			Model: "claude-test",
			Usage: &dto.ClaudeUsage{
				InputTokens:  10,
				OutputTokens: 0,
				BillingUsage: dto.NewClaudeMessagesBillingUsage(&dto.ClaudeUsage{
					InputTokens:  10,
					OutputTokens: 0,
				}),
			},
		},
	}, nil, info)
	require.True(t, ok)

	ok = FormatClaudeResponseInfo(&dto.ClaudeResponse{
		Type: "message_delta",
		Usage: &dto.ClaudeUsage{
			OutputTokens: 42,
		},
	}, nil, info)
	require.True(t, ok)
	require.NotNil(t, info.Usage.BillingUsage)
	require.NotNil(t, info.Usage.BillingUsage.ClaudeUsage)
	assert.Equal(t, 42, info.Usage.BillingUsage.ClaudeUsage.OutputTokens)
}

func TestTerminalSidecarRemainsAuthoritativeAgainstFinalize(t *testing.T) {
	t.Parallel()

	info := &ClaudeResponseInfo{Usage: &dto.Usage{}}
	ok := FormatClaudeResponseInfo(&dto.ClaudeResponse{
		Type: "message_delta",
		Usage: &dto.ClaudeUsage{
			InputTokens:  10,
			OutputTokens: 7,
			BillingUsage: dto.NewClaudeMessagesBillingUsage(&dto.ClaudeUsage{
				InputTokens:  10,
				OutputTokens: 7,
			}),
		},
	}, nil, info)
	require.True(t, ok)
	require.NotNil(t, info.Usage.BillingUsage)
	require.NotNil(t, info.Usage.BillingUsage.ClaudeUsage)

	info.Usage.CompletionTokens = 99
	FinalizeClaudeStreamBillingUsage(info)
	assert.Equal(t, 7, info.Usage.BillingUsage.ClaudeUsage.OutputTokens)
}

// The start frame of a text block can carry its first text. That text reaches
// the client, so a stream that dies before any delta still delivered output —
// the failure paths must not read the empty delta text as "nothing delivered".
func TestContentBlockStartTextCountsAsDeliveredOutput(t *testing.T) {
	t.Parallel()

	startText := "hello"
	info := &ClaudeResponseInfo{Usage: &dto.Usage{}}
	ok := FormatClaudeResponseInfo(&dto.ClaudeResponse{
		Type: "content_block_start",
		ContentBlock: &dto.ClaudeMediaMessage{
			Type: "text",
			Text: &startText,
		},
	}, nil, info)
	require.True(t, ok)
	assert.Equal(t, "hello", info.ResponseText.String())

	// A tool_use start block contributes its name, not its (absent) text.
	ok = FormatClaudeResponseInfo(&dto.ClaudeResponse{
		Type: "content_block_start",
		ContentBlock: &dto.ClaudeMediaMessage{
			Type: "tool_use",
			Name: "read_file",
		},
	}, nil, info)
	require.True(t, ok)
	assert.Equal(t, "helloread_file", info.ResponseText.String())
	assert.Equal(t, 1, info.ToolUseCount)
}
