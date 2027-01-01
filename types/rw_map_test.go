package types

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadFromJsonStringWithCallback(t *testing.T) {
	for _, tc := range []struct {
		name    string
		input   string
		want    map[string]int
		wantErr bool
	}{
		{name: "empty", input: "", want: map[string]int{}},
		{name: "whitespace", input: " \t\r\n", want: map[string]int{}},
		{name: "null", input: "null", want: map[string]int{}},
		{name: "replace", input: `{"new":2}`, want: map[string]int{"new": 2}},
		{name: "malformed", input: `{"new":`, wantErr: true},
		{name: "wrong value type", input: `{"new":2,"bad":"value"}`, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewRWMap[string, int]()
			require.NoError(t, LoadFromJsonString(m, `{"old":1}`))
			calls := 0
			err := LoadFromJsonStringWithCallback(m, tc.input, func() { calls++ })
			if tc.wantErr {
				require.Error(t, err)
				assert.Zero(t, calls)
				assert.Equal(t, map[string]int{"old": 1}, m.ReadAll())
				return
			}
			require.NoError(t, err)
			assert.Equal(t, 1, calls)
			assert.Equal(t, tc.want, m.ReadAll())
			m.Set("next", 3)
			assert.Equal(t, len(tc.want)+1, m.Len())
		})
	}
}

func TestRWMapUnmarshalJSON(t *testing.T) {
	m := NewRWMap[string, int]()
	m.Set("old", 1)
	for _, input := range []string{" ", `{"new":2,"bad":"value"}`} {
		require.Error(t, m.UnmarshalJSON([]byte(input)))
		assert.Equal(t, map[string]int{"old": 1}, m.ReadAll())
	}
	require.NoError(t, m.UnmarshalJSON([]byte("null")))
	assert.Equal(t, "{}", m.MarshalJSONString())
	m.Set("new", 2)
	assert.Equal(t, map[string]int{"new": 2}, m.ReadAll())
}
