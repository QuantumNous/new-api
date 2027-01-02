package claudemessages

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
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

func TestFormatClaudeResponseInfo_MessageDeltaCacheCreationSplit(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		startEvent     string
		deltaEvent     string
		wantInfo5m     int
		wantInfo1h     int
		wantCanonical5 int
		wantCanonical1 int
		wantTotal      int
	}{
		{
			name:           "start split kept when delta sends 5m-only total",
			startEvent:     `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-5","content":[],"usage":{"input_tokens":12,"cache_creation_input_tokens":17383,"cache_read_input_tokens":0,"output_tokens":1,"cache_creation":{"ephemeral_5m_input_tokens":8691,"ephemeral_1h_input_tokens":8692}}}}`,
			deltaEvent:     `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":12,"cache_creation_input_tokens":17383,"cache_read_input_tokens":0,"output_tokens":5,"cache_creation":{"ephemeral_5m_input_tokens":17383}}}`,
			wantInfo5m:     8691,
			wantInfo1h:     8692,
			wantCanonical5: 8691,
			wantCanonical1: 8692,
			wantTotal:      17383,
		},
		{
			name:           "start pure 1h split kept when delta sends 5m-only total",
			startEvent:     `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-5","content":[],"usage":{"input_tokens":12,"cache_creation_input_tokens":17383,"cache_read_input_tokens":0,"output_tokens":1,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":17383}}}}`,
			deltaEvent:     `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":12,"cache_creation_input_tokens":17383,"cache_read_input_tokens":0,"output_tokens":5,"cache_creation":{"ephemeral_5m_input_tokens":17383}}}`,
			wantInfo5m:     0,
			wantInfo1h:     17383,
			wantCanonical5: 0,
			wantCanonical1: 17383,
			wantTotal:      17383,
		},
		{
			name:           "total growth attributes remainder to 5m when delta sends 5m-only total",
			startEvent:     `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-5","content":[],"usage":{"input_tokens":12,"cache_creation_input_tokens":17383,"cache_read_input_tokens":0,"output_tokens":1,"cache_creation":{"ephemeral_5m_input_tokens":8691,"ephemeral_1h_input_tokens":8692}}}}`,
			deltaEvent:     `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":12,"cache_creation_input_tokens":20000,"cache_read_input_tokens":0,"output_tokens":5,"cache_creation":{"ephemeral_5m_input_tokens":20000}}}`,
			wantInfo5m:     8691,
			wantInfo1h:     8692,
			wantCanonical5: 11308,
			wantCanonical1: 8692,
			wantTotal:      20000,
		},
		{
			name:           "total growth attributes remainder to 5m when delta omits split",
			startEvent:     `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-5","content":[],"usage":{"input_tokens":12,"cache_creation_input_tokens":17383,"cache_read_input_tokens":0,"output_tokens":1,"cache_creation":{"ephemeral_5m_input_tokens":8691,"ephemeral_1h_input_tokens":8692}}}}`,
			deltaEvent:     `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":12,"cache_creation_input_tokens":20000,"cache_read_input_tokens":0,"output_tokens":5}}`,
			wantInfo5m:     8691,
			wantInfo1h:     8692,
			wantCanonical5: 11308,
			wantCanonical1: 8692,
			wantTotal:      20000,
		},
		{
			name:           "delta split adopted wholesale when start has no split",
			startEvent:     `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-5","content":[],"usage":{"input_tokens":12,"cache_creation_input_tokens":17383,"cache_read_input_tokens":0,"output_tokens":1}}}`,
			deltaEvent:     `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":12,"cache_creation_input_tokens":17383,"cache_read_input_tokens":0,"output_tokens":5,"cache_creation":{"ephemeral_5m_input_tokens":10000,"ephemeral_1h_input_tokens":7383}}}`,
			wantInfo5m:     10000,
			wantInfo1h:     7383,
			wantCanonical5: 10000,
			wantCanonical1: 7383,
			wantTotal:      17383,
		},
		{
			name:           "delta 5m-only split adopted wholesale when start has no split",
			startEvent:     `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-5","content":[],"usage":{"input_tokens":12,"cache_creation_input_tokens":17383,"cache_read_input_tokens":0,"output_tokens":1}}}`,
			deltaEvent:     `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":12,"cache_creation_input_tokens":17383,"cache_read_input_tokens":0,"output_tokens":5,"cache_creation":{"ephemeral_5m_input_tokens":17383}}}`,
			wantInfo5m:     17383,
			wantInfo1h:     0,
			wantCanonical5: 17383,
			wantCanonical1: 0,
			wantTotal:      17383,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			info := &ClaudeResponseInfo{Usage: &dto.Usage{}}
			for _, raw := range []string{tc.startEvent, tc.deltaEvent} {
				ev := &dto.ClaudeResponse{}
				require.NoError(t, kitutil.UnmarshalJsonStr(raw, ev))
				require.True(t, FormatClaudeResponseInfo(ev, nil, info))
			}

			assert.Equal(t, tc.wantTotal, info.Usage.PromptTokensDetails.CachedCreationTokens)
			assert.Equal(t, tc.wantInfo5m, info.Usage.ClaudeCacheCreation5mTokens)
			assert.Equal(t, tc.wantInfo1h, info.Usage.ClaudeCacheCreation1hTokens)

			require.NotNil(t, info.Usage.BillingUsage)
			canonical, ok := info.Usage.BillingUsage.CanonicalUsage()
			require.True(t, ok)
			assert.Equal(t, tc.wantTotal, canonical.PromptTokensDetails.CachedCreationTokens)
			assert.Equal(t, tc.wantCanonical5, canonical.ClaudeCacheCreation5mTokens)
			assert.Equal(t, tc.wantCanonical1, canonical.ClaudeCacheCreation1hTokens)
			assert.LessOrEqual(t, canonical.ClaudeCacheCreation5mTokens+canonical.ClaudeCacheCreation1hTokens, canonical.PromptTokensDetails.CachedCreationTokens)
		})
	}
}
