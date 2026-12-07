package siwc

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestAggregateResponses(t *testing.T) {
	stream := `data: {"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"one"}}

data: {"type":"response.completed","response":{"id":"resp","output":[],"usage":{"input_tokens":5}}}

`
	b, err := AggregateResponses(strings.NewReader(stream))
	require.NoError(t, err)
	var result map[string]any
	require.NoError(t, common.Unmarshal(b, &result))
	assert.Equal(t, "one", result["output"].([]any)[0].(map[string]any)["id"])
	_, err = AggregateResponses(strings.NewReader("data: {\"type\":\"response.created\"}\n\n"))
	require.Error(t, err)
	_, err = AggregateResponses(strings.NewReader("data: {\"type\":\"response.failed\"}\n\n"))
	require.Error(t, err)
}
