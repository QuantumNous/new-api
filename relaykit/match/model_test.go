package match_test

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/match"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelRules(t *testing.T) {
	rules := []string{"gpt-4.1", "gpt-*", "re:^(claude|gemini)-", "re:(?i)^vendor/[a-z]{2,4}$"}
	for _, rule := range rules {
		require.NoError(t, match.ValidateModelRule(rule))
	}
	for _, model := range []string{"gpt-4.1", "gpt-*", "claude-sonnet", "gemini-next", "Vendor/ABC"} {
		assert.True(t, match.ModelRule.Any(model, rules), model)
	}
	for _, model := range []string{"gpt-4x1", "gpt-4.1-mini", "gpt-5", "vendor/claude-sonnet", "GEMINI-next"} {
		assert.False(t, match.ModelRule.Any(model, rules), model)
	}

	require.ErrorIs(t, match.ValidateModelRule("re:"), match.ErrEmptyRegex)
	require.Error(t, match.ValidateModelRule("re:("))
	assert.False(t, match.ModelRule.Any("re:(", []string{"re:", "re:("}))
	assert.True(t, match.ModelRule.Any("ok", []string{"re:(", "ok"}))
	assert.False(t, match.ModelRule.Any("gpt-4o", nil))
	assert.False(t, match.ModelRule.Any("", []string{"re:.*"}))
}

func TestExplicitModesKeepTheirOwnSyntax(t *testing.T) {
	// Metadata rules keep a literal re: prefix, while raw policies already
	// contain regexes and do not strip it.
	assert.True(t, match.Exact.Match("re:^gpt-", "re:^gpt-"))
	assert.False(t, match.Exact.Match("gpt-4o", "re:^gpt-"))
	assert.True(t, match.Prefix.Match("re:gpt-4o", "re:gpt-"))
	assert.False(t, match.Prefix.Match("vendor/gpt-4o", "gpt-"))
	assert.True(t, match.Contains.Match("vendor/gpt-4o", "gpt-"))
	assert.True(t, match.Suffix.Match("vendor/gpt-4o", "-4o"))
	assert.False(t, match.Suffix.Match("gpt-4o-mini", "-4o"))
	assert.True(t, match.Regex.Any("gpt-4o", []string{"(", "^gpt-"}))
	assert.False(t, match.Regex.Any("gpt-4o", []string{"", "re:^gpt-"}))
}
