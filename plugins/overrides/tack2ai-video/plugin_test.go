package tack2aivideo_test

import (
	"context"
	"os"
	"testing"

	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTack2AIVideoPluginFixture(t *testing.T) {
	source, err := os.ReadFile("plugin.js")
	require.NoError(t, err)
	fixture, err := os.ReadFile("fixture.json")
	require.NoError(t, err)
	report, err := jsplugin.ReplayFixture(context.Background(), string(source), fixture)
	require.NoError(t, err)
	assert.Equal(t, report.Total, report.Passed)
}
