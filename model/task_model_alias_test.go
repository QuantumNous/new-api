package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDecodeTaskAliasModelMappingKeepsStringValues(t *testing.T) {
	mapping, arrayEdges, err := decodeTaskAliasModelMapping(
		`{"task-alias":"declared-task","text-alias":["up-a","up-b"],"empty":"","spaces":["   "],"empty-array":[]}`,
	)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"task-alias": "declared-task",
		"empty":      "",
	}, mapping)
	assert.Equal(t, map[string]bool{
		"text-alias": true,
		"spaces":     true,
	}, arrayEdges)
}

func TestDecodeTaskAliasModelMappingIgnoresValidStringArrays(t *testing.T) {
	mapping, arrayEdges, err := decodeTaskAliasModelMapping(
		`{"array":["a",""],"empty":[],"null":null}`,
	)
	require.Error(t, err)
	assert.Nil(t, mapping)
	assert.Nil(t, arrayEdges)

	mapping, arrayEdges, err = decodeTaskAliasModelMapping(`{"array":["a",""],"empty":[]}`)
	require.NoError(t, err)
	assert.Empty(t, mapping)
	assert.Equal(t, map[string]bool{"array": true}, arrayEdges)
}

func TestDecodeTaskAliasModelMappingRejectsInvalidValues(t *testing.T) {
	for _, doc := range []string{
		`{"null":null}`,
		`{"number":1}`,
		`{"bool":true}`,
		`{"object":{"a":"b"}}`,
		`{"array":["a",null]}`,
		`{"array":["a",1]}`,
		`{"nested":[["a"]]}`,
	} {
		_, _, err := decodeTaskAliasModelMapping(doc)
		require.Error(t, err, doc)
	}
}

func TestDecodeTaskAliasModelMappingRejectsNonObjectDocuments(t *testing.T) {
	_, _, err := decodeTaskAliasModelMapping(`["a"]`)
	require.Error(t, err)
	_, _, err = decodeTaskAliasModelMapping(`{not json`)
	require.Error(t, err)
}

func TestFollowChannelModelMappingStopsAtArrayEdges(t *testing.T) {
	modelMap := map[string]string{
		"alias": "task-a",
		"safe":  "task-c",
		"empty": "task-d",
	}
	arrayEdges := map[string]bool{
		"task-a": true,
	}
	tail, cyclic, arrayEdge := followChannelModelMapping(modelMap, arrayEdges, "alias")
	require.False(t, cyclic)
	require.True(t, arrayEdge)
	assert.Empty(t, tail)

	tail, cyclic, arrayEdge = followChannelModelMapping(modelMap, arrayEdges, "safe")
	require.False(t, cyclic)
	require.False(t, arrayEdge)
	assert.Equal(t, "task-c", tail)

	tail, cyclic, arrayEdge = followChannelModelMapping(modelMap, arrayEdges, "empty")
	require.False(t, cyclic)
	require.False(t, arrayEdge)
	assert.Equal(t, "task-d", tail)
}
