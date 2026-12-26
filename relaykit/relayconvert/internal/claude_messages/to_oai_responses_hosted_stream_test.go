package claudemessages

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	oaichat "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/oai_chat"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func convertHostedFrame(t *testing.T, bridge *ClaudeHostedStreamBridge, state *oaichat.ChatToResponsesStreamState, response dto.ClaudeResponse) []oaichat.ChatToResponsesStreamEvent {
	t.Helper()
	events, consumed, err := bridge.Convert(&response, state)
	require.NoError(t, err)
	require.True(t, consumed)
	return events
}

func TestClaudeHostedStreamBridgeSynthesizesMissingCallID(t *testing.T) {
	state := oaichat.NewChatToResponsesStreamState("resp_1", "claude-opus-4-8")
	bridge := NewClaudeHostedStreamBridge()
	index := func(value int) *int { return &value }

	require.Empty(t, convertHostedFrame(t, bridge, state, dto.ClaudeResponse{
		Type:         "content_block_start",
		Index:        index(0),
		ContentBlock: &dto.ClaudeMediaMessage{Type: "server_tool_use", Name: "web_search"},
	}))
	require.NotEmpty(t, convertHostedFrame(t, bridge, state, dto.ClaudeResponse{
		Type:  "content_block_stop",
		Index: index(0),
	}))
	events := convertHostedFrame(t, bridge, state, dto.ClaudeResponse{
		Type:         "content_block_start",
		Index:        index(1),
		ContentBlock: &dto.ClaudeMediaMessage{Type: "web_search_tool_result", Content: []any{}},
	})
	require.NotEmpty(t, events)
	assert.Equal(t, "response.web_search_call.completed", events[0].Type)
	assert.Equal(t, "srvtoolu_resp_1_0", events[0].Payload.ItemID)
	_, _, err := bridge.Convert(&dto.ClaudeResponse{
		Type:  "content_block_stop",
		Index: index(1),
	}, state)
	require.NoError(t, err)
}

func TestClaudeHostedStreamBridgePairsResultsByStreamOrder(t *testing.T) {
	state := oaichat.NewChatToResponsesStreamState("resp_1", "claude-opus-4-8")
	bridge := NewClaudeHostedStreamBridge()
	index := func(value int) *int { return &value }
	call := func(contentBlock *dto.ClaudeMediaMessage, blockIndex int) []oaichat.ChatToResponsesStreamEvent {
		require.Empty(t, convertHostedFrame(t, bridge, state, dto.ClaudeResponse{
			Type: "content_block_start", Index: index(blockIndex), ContentBlock: contentBlock,
		}))
		return convertHostedFrame(t, bridge, state, dto.ClaudeResponse{
			Type: "content_block_stop", Index: index(blockIndex),
		})
	}
	result := func(toolUseID string, blockIndex int) []oaichat.ChatToResponsesStreamEvent {
		events := convertHostedFrame(t, bridge, state, dto.ClaudeResponse{
			Type: "content_block_start", Index: index(blockIndex),
			ContentBlock: &dto.ClaudeMediaMessage{Type: "web_search_tool_result", ToolUseId: toolUseID, Content: []any{}},
		})
		_, _, err := bridge.Convert(&dto.ClaudeResponse{
			Type: "content_block_stop", Index: index(blockIndex),
		}, state)
		require.NoError(t, err)
		return events
	}

	require.NotEmpty(t, call(&dto.ClaudeMediaMessage{Type: "server_tool_use", Name: "web_search"}, 0))
	require.NotEmpty(t, call(&dto.ClaudeMediaMessage{Type: "server_tool_use", Id: "srv_explicit", Name: "web_search"}, 1))
	events := result("", 2)
	require.NotEmpty(t, events)
	assert.Equal(t, "srvtoolu_resp_1_0", events[0].Payload.ItemID)
	events = result("srv_explicit", 3)
	require.NotEmpty(t, events)
	assert.Equal(t, "srv_explicit", events[0].Payload.ItemID)
}

func TestClaudeHostedStreamBridgeRequiresPairingForMissingResultID(t *testing.T) {
	state := oaichat.NewChatToResponsesStreamState("resp_1", "claude-opus-4-8")
	bridge := NewClaudeHostedStreamBridge()
	index := 1
	_, consumed, err := bridge.Convert(&dto.ClaudeResponse{
		Type:         "content_block_start",
		Index:        &index,
		ContentBlock: &dto.ClaudeMediaMessage{Type: "web_search_tool_result", Content: []any{}},
	}, state)
	require.True(t, consumed)
	require.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "no tool_use_id"))
}

func TestClaudeHostedStreamBridgeTreatsWhitespaceEmptyWebSearchInputAsEmpty(t *testing.T) {
	state := oaichat.NewChatToResponsesStreamState("resp_1", "claude-opus-4-8")
	bridge := NewClaudeHostedStreamBridge()
	index := func(value int) *int { return &value }
	partial := "{\n }"

	require.Empty(t, convertHostedFrame(t, bridge, state, dto.ClaudeResponse{
		Type:         "content_block_start",
		Index:        index(0),
		ContentBlock: &dto.ClaudeMediaMessage{Type: "server_tool_use", Name: "web_search"},
	}))
	require.Empty(t, convertHostedFrame(t, bridge, state, dto.ClaudeResponse{
		Type:  "content_block_delta",
		Index: index(0),
		Delta: &dto.ClaudeMediaMessage{Type: "input_json_delta", PartialJson: &partial},
	}))
	events := convertHostedFrame(t, bridge, state, dto.ClaudeResponse{
		Type:  "content_block_stop",
		Index: index(0),
	})
	require.NotEmpty(t, events)
	found := false
	for _, event := range events {
		if event.Type == "response.output_item.added" {
			found = true
			require.NotNil(t, event.Payload.Item)
			assert.Empty(t, event.Payload.Item.Action)
		}
	}
	assert.True(t, found)
}
