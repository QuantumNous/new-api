package setting

import (
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateAutoGroupsByJsonString(t *testing.T) {
	original := AutoGroups2JsonString()
	t.Cleanup(func() {
		require.NoError(t, UpdateAutoGroupsByJsonString(original))
	})

	require.NoError(t, UpdateAutoGroupsByJsonString(`["vip","default"]`))
	groups := GetAutoGroups()
	require.Equal(t, []string{"vip", "default"}, groups)
	groups[0] = "changed"
	assert.True(t, ContainsAutoGroup("vip"))

	for _, input := range []string{`["new",`, `["new",42]`} {
		require.Error(t, UpdateAutoGroupsByJsonString(input))
		assert.Equal(t, []string{"vip", "default"}, GetAutoGroups())
	}

	for _, input := range []string{"", " \t\r\n", "null"} {
		require.NoError(t, UpdateAutoGroupsByJsonString(`["vip"]`))
		require.NoError(t, UpdateAutoGroupsByJsonString(input))
		assert.Equal(t, []string{}, GetAutoGroups())
		assert.Equal(t, "[]", AutoGroups2JsonString())
	}
}

func TestAutoGroupsConcurrentReadAndUpdate(t *testing.T) {
	original := AutoGroups2JsonString()
	t.Cleanup(func() {
		require.NoError(t, UpdateAutoGroupsByJsonString(original))
	})

	const before = `["default","vip"]`
	const after = `["default","svip"]`
	require.NoError(t, UpdateAutoGroupsByJsonString(before))

	var wg sync.WaitGroup
	wg.Go(func() {
		assert.NoError(t, UpdateAutoGroupsByJsonString(after))
	})
	assert.True(t, ContainsAutoGroup("default"))
	assert.Contains(t, [][]string{{"default", "vip"}, {"default", "svip"}}, GetAutoGroups())
	assert.Contains(t, []string{before, after}, AutoGroups2JsonString())
	wg.Wait()
	assert.Equal(t, []string{"default", "svip"}, GetAutoGroups())
}

func TestUpdateMaxTokenAutoGroupsAcceptsAnyPositiveInteger(t *testing.T) {
	original := GetMaxTokenAutoGroups()
	t.Cleanup(func() {
		require.NoError(t, UpdateMaxTokenAutoGroups(fmt.Sprintf("%d", original)))
	})

	require.NoError(t, UpdateMaxTokenAutoGroups("123456"))
	assert.Equal(t, 123456, GetMaxTokenAutoGroups())
}

func TestUpdateMaxTokenAutoGroupsRejectsInvalidValuesWithoutChangingState(t *testing.T) {
	original := GetMaxTokenAutoGroups()
	for _, value := range []string{"", "0", "-1", "1.5", "not-a-number"} {
		t.Run(value, func(t *testing.T) {
			assert.Error(t, UpdateMaxTokenAutoGroups(value))
			assert.Equal(t, original, GetMaxTokenAutoGroups())
		})
	}
}
