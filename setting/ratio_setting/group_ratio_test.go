package ratio_setting

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateGroupGroupRatioByJSONString(t *testing.T) {
	original := GroupGroupRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, UpdateGroupGroupRatioByJSONString(original))
	})

	require.NoError(t, UpdateGroupGroupRatioByJSONString(`{"vip":{"default":0.75}}`))
	require.Error(t, UpdateGroupGroupRatioByJSONString(`{"vip":`))
	ratio, ok := GetGroupGroupRatio("vip", "default")
	require.True(t, ok)
	assert.Equal(t, 0.75, ratio)

	require.NoError(t, UpdateGroupGroupRatioByJSONString(""))
	assert.Equal(t, "{}", GroupGroupRatio2JSONString())
}
