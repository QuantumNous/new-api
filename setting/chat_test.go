package setting

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Bookmarks use /chat/<index>. Changing an existing index can send a key
// to a different provider when the user opens an old bookmark.
func TestBuiltInChatRouteDestinations(t *testing.T) {
	names := []string{
		"Cherry Studio", "AionUI", "流畅阅读", "CC Switch", "DeepChat",
		"AQBot", "Lobe Chat 官方示例", "AI as Workspace", "AMA 问天", "OpenCat",
	}
	require.GreaterOrEqual(t, len(Chats), len(names))
	for i, name := range names {
		assert.Contains(t, Chats[i], name, "/chat/%d", i)
	}
}
