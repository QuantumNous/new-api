package model

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseModelMappingTargets(t *testing.T) {
	targets, err := ParseModelMappingTargets(
		`{"single":" up ","array":["a","b",""],"empty":[],"blank":"","empty-items":[""]}`,
	)
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{
		"single": {" up "},
		"array":  {"a", "b"},
	}, targets)

	for _, invalid := range []string{
		`not json`,
		`[]`,
		`{"a":1}`,
		`{"a":null}`,
		`{"a":{}}`,
		`{"a":["b",null]}`,
		`{"a":[["b"]]}`,
	} {
		_, err := ParseModelMappingTargets(invalid)
		require.Error(t, err, invalid)
	}
}

func TestResolveModelMappingUpstreamsFollowsEveryCandidate(t *testing.T) {
	targets, err := ParseModelMappingTargets(
		`{"alias":["hop-a","hop-b"],"hop-a":"tail-a","hop-b":["tail-b","tail-c"]}`,
	)
	require.NoError(t, err)

	upstreams, cycle := resolveModelMappingUpstreams(targets, "alias")
	require.False(t, cycle)
	assert.Equal(t, []string{"tail-a", "tail-b", "tail-c"}, upstreams)
}

func TestResolveModelMappingUpstreamsAppliesBaseModelFallback(t *testing.T) {
	targets, err := ParseModelMappingTargets(`{"qwen3-max":"upstream-a"}`)
	require.NoError(t, err)

	upstreams, cycle := resolveModelMappingUpstreams(targets, "qwen3-max@thinking:on@temperature:0.2")
	require.False(t, cycle)
	assert.Equal(t, []string{"upstream-a"}, upstreams)
}

func TestResolveModelMappingUpstreamsHandlesConvergingCandidates(t *testing.T) {
	var builder strings.Builder
	builder.WriteString("{")
	for i := 0; i < 30; i++ {
		if i > 0 {
			builder.WriteString(",")
		}
		fmt.Fprintf(&builder, `"m%d":["m%d","m%d"]`, i, i+1, i+1)
	}
	builder.WriteString(`,"m30":"tail"}`)
	targets, err := ParseModelMappingTargets(builder.String())
	require.NoError(t, err)

	upstreams, cycle := resolveModelMappingUpstreams(targets, "m0")
	require.False(t, cycle)
	assert.Equal(t, []string{"tail"}, upstreams)
}

func TestResolveModelMappingUpstreamsHandlesSelfMapAndCycles(t *testing.T) {
	targets, err := ParseModelMappingTargets(`{"self":"self"}`)
	require.NoError(t, err)
	upstreams, cycle := resolveModelMappingUpstreams(targets, "self")
	require.False(t, cycle)
	assert.Empty(t, upstreams)

	targets, err = ParseModelMappingTargets(`{"a":["b","c"],"b":"a"}`)
	require.NoError(t, err)
	_, cycle = resolveModelMappingUpstreams(targets, "a")
	require.True(t, cycle)
}
