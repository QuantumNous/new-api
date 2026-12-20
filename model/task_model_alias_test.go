package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDecodeTaskAliasModelMappingKeepsStringValues(t *testing.T) {
	mapping, err := decodeTaskAliasModelMapping(
		`{"task-alias":"declared-task","text-alias":["up-a","up-b"],"empty":"","spaces":["   "]}`,
	)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"task-alias": "declared-task",
		"empty":      "",
	}, mapping)
}

func TestDecodeTaskAliasModelMappingIgnoresNonStringValues(t *testing.T) {
	mapping, err := decodeTaskAliasModelMapping(
		`{"array":["a"],"null":null,"number":1,"bool":true,"object":{"a":"b"},"nested":[["a"]]}`,
	)
	require.NoError(t, err)
	assert.Empty(t, mapping)
}

func TestDecodeTaskAliasModelMappingRejectsNonObjectDocuments(t *testing.T) {
	_, err := decodeTaskAliasModelMapping(`["a"]`)
	require.Error(t, err)
	_, err = decodeTaskAliasModelMapping(`{not json`)
	require.Error(t, err)
}
