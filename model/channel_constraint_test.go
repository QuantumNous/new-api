package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFilterCandidateIDs(t *testing.T) {
	alphaSetting := `{"task_plugin_key":"alpha"}`
	betaSetting := `{"task_plugin_key":"beta"}`
	alpha := &Channel{Id: 900001, Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusEnabled, Setting: &alphaSetting}
	beta := &Channel{Id: 900002, Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusEnabled, Setting: &betaSetting}
	ordinary := &Channel{Id: 900003, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled}
	kling := &Channel{Id: 900004, Type: constant.ChannelTypeKling, Status: common.ChannelStatusEnabled}
	jimeng := &Channel{Id: 900005, Type: constant.ChannelTypeJimeng, Status: common.ChannelStatusEnabled}
	matchingCustom := &Channel{Id: 900010, Type: constant.ChannelTypeAdvancedCustom, Status: common.ChannelStatusEnabled}
	matchingCustom.SetOtherSettings(kitdto.ChannelOtherSettings{
		AdvancedCustom: &kitdto.AdvancedCustomConfig{
			Routes: []kitdto.AdvancedCustomRoute{{
				IncomingPath: "/v1/chat/completions",
				Models:       []string{"gpt-4"},
			}},
		},
	})
	otherCustom := &Channel{Id: 900011, Type: constant.ChannelTypeAdvancedCustom, Status: common.ChannelStatusEnabled}
	otherCustom.SetOtherSettings(kitdto.ChannelOtherSettings{
		AdvancedCustom: &kitdto.AdvancedCustomConfig{
			Routes: []kitdto.AdvancedCustomRoute{{
				IncomingPath: "/v1/responses",
				Models:       []string{"gpt-4"},
			}},
		},
	})

	pathFilter := dto.ChannelFilter{Kind: dto.FilterRequestPath, RequestPath: "/v1/chat/completions"}
	emptyPathFilter := dto.ChannelFilter{Kind: dto.FilterRequestPath, RequestPath: ""}

	tests := []struct {
		name      string
		ids       []int
		modelName string
		filters   []dto.ChannelFilter
		wantKept  []int
		wantEmpty dto.ChannelFilterKind
	}{
		{
			name:      "identity keeps matching type-59 key",
			ids:       []int{900001, 900002},
			modelName: "shared",
			filters:   identityFilters("alpha", nil),
			wantKept:  []int{900001},
		},
		{
			name:      "identity empty key drops all type-59",
			ids:       []int{900001, 900002},
			modelName: "shared",
			filters:   identityFilters("", nil),
			wantKept:  []int{},
			wantEmpty: dto.FilterTaskPluginIdentity,
		},
		{
			name:      "identity empty key keeps ordinary channel",
			ids:       []int{900003},
			modelName: "ordinary",
			filters:   identityFilters("", nil),
			wantKept:  []int{900003},
		},
		{
			name:      "identity keeps matching legacy type",
			ids:       []int{900004, 900005},
			modelName: "legacy",
			filters:   identityFilters("legacy-alpha", []int{constant.ChannelTypeKling}),
			wantKept:  []int{900004},
		},
		{
			name:      "identity keeps all listed legacy types",
			ids:       []int{900004, 900005},
			modelName: "legacy",
			filters:   identityFilters("legacy-alpha", []int{constant.ChannelTypeKling, constant.ChannelTypeJimeng}),
			wantKept:  []int{900004, 900005},
		},
		{
			name:      "identity keyed with no types drops legacy",
			ids:       []int{900004, 900005},
			modelName: "legacy",
			filters:   identityFilters("legacy-alpha", nil),
			wantKept:  []int{},
			wantEmpty: dto.FilterTaskPluginIdentity,
		},
		{
			name:      "identity drops missing cache entry",
			ids:       []int{900004, 999999},
			modelName: "legacy",
			filters:   identityFilters("legacy-alpha", []int{constant.ChannelTypeKling}),
			wantKept:  []int{900004},
		},
		{
			name:      "empty request path is a passthrough including missing ids",
			ids:       []int{900003, 900010, 999999},
			modelName: "gpt-4",
			filters:   []dto.ChannelFilter{emptyPathFilter},
			wantKept:  []int{900003, 900010, 999999},
		},
		{
			name:      "request path keeps missing cache entry for consistency",
			ids:       []int{900003, 999999},
			modelName: "gpt-4",
			filters:   []dto.ChannelFilter{pathFilter},
			wantKept:  []int{900003, 999999},
		},
		{
			name:      "request path keeps matching type-58 and ordinary",
			ids:       []int{900003, 900010, 900011},
			modelName: "gpt-4",
			filters:   []dto.ChannelFilter{pathFilter},
			wantKept:  []int{900003, 900010},
		},
		{
			name:      "request path empties when only unmatched type-58 remains",
			ids:       []int{900011},
			modelName: "gpt-4",
			filters:   []dto.ChannelFilter{pathFilter},
			wantKept:  []int{},
			wantEmpty: dto.FilterRequestPath,
		},
		{
			name:      "intersection attributes empty set to identity after path keeps candidates",
			ids:       []int{900001, 900010},
			modelName: "gpt-4",
			filters:   []dto.ChannelFilter{pathFilter, identityFilters("missing", nil)[0]},
			wantKept:  []int{},
			wantEmpty: dto.FilterTaskPluginIdentity,
		},
		{
			name:      "intersection attributes empty set to path when path runs first",
			ids:       []int{900011},
			modelName: "gpt-4",
			filters:   []dto.ChannelFilter{identityFilters("", nil)[0], pathFilter},
			wantKept:  []int{},
			wantEmpty: dto.FilterRequestPath,
		},
	}

	channelSyncLock.Lock()
	previous := channelsIDM
	channelsIDM = map[int]*Channel{
		900001: alpha,
		900002: beta,
		900003: ordinary,
		900004: kling,
		900005: jimeng,
		900010: matchingCustom,
		900011: otherCustom,
	}
	t.Cleanup(func() {
		channelsIDM = previous
		channelSyncLock.Unlock()
	})

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			kept, emptiedBy := filterCandidateIDs(testCase.ids, testCase.modelName, testCase.filters)
			if testCase.wantKept == nil {
				assert.Nil(t, kept)
			} else {
				assert.Equal(t, testCase.wantKept, kept)
			}
			assert.Equal(t, testCase.wantEmpty, emptiedBy)
		})
	}
}

func TestRetrySelectionSkipsMissingCachedChannels(t *testing.T) {
	channelSyncLock.Lock()
	previousChannels, previousGroups := channelsIDM, group2model2channels
	previousMemory := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	channelsIDM = map[int]*Channel{
		1: {Id: 1, Type: constant.ChannelTypeOpenAI},
		2: {Id: 2, Type: constant.ChannelTypeOpenAI},
	}
	group2model2channels = map[string]map[string][]int{"default": {"retry-test": {1, 999999, 2}}}
	channelSyncLock.Unlock()
	t.Cleanup(func() {
		channelSyncLock.Lock()
		channelsIDM, group2model2channels = previousChannels, previousGroups
		common.MemoryCacheEnabled = previousMemory
		channelSyncLock.Unlock()
	})

	pathFilter := dto.ChannelFilter{Kind: dto.FilterRequestPath, RequestPath: "/v1/images/generations"}
	for _, tc := range []struct {
		name      string
		filters   []dto.ChannelFilter
		wantError bool
	}{
		{"missing_untried", []dto.ChannelFilter{{Kind: dto.FilterExcludeChannels, ExcludedChannelIDs: []int{1}}}, false},
		{"missing_already_tried", []dto.ChannelFilter{{Kind: dto.FilterExcludeChannels, ExcludedChannelIDs: []int{1, 999999}}}, false},
		{"with_request_path", []dto.ChannelFilter{pathFilter, {Kind: dto.FilterExcludeChannels, ExcludedChannelIDs: []int{1}}}, false},
		{"without_exclusion", []dto.ChannelFilter{pathFilter}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			channel, err := GetRandomSatisfiedChannel("default", "retry-test", 0, tc.filters)
			if tc.wantError {
				require.ErrorContains(t, err, "database consistency error")
				assert.Nil(t, channel)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, channel)
			assert.Equal(t, 2, channel.Id, "a missing cache entry must not block the untried backup")
		})
	}
}

func TestChannelSatisfiesFilters(t *testing.T) {
	alphaSetting := `{"task_plugin_key":"alpha"}`
	alpha := &Channel{Id: 1, Type: constant.ChannelTypeTaskPlugin, Setting: &alphaSetting}
	ordinary := &Channel{Id: 2, Type: constant.ChannelTypeOpenAI}
	custom := &Channel{Id: 3, Type: constant.ChannelTypeAdvancedCustom}
	custom.SetOtherSettings(kitdto.ChannelOtherSettings{
		AdvancedCustom: &kitdto.AdvancedCustomConfig{
			Routes: []kitdto.AdvancedCustomRoute{{
				IncomingPath: "/v1/chat/completions",
				Models:       []string{"gpt-4"},
			}},
		},
	})

	ok, kind := ChannelSatisfiesFilters(nil, "gpt-4", nil)
	assert.False(t, ok)
	assert.Equal(t, dto.ChannelFilterKind(""), kind)

	ok, kind = ChannelSatisfiesFilters(alpha, "shared", identityFilters("alpha", nil))
	require.True(t, ok)
	assert.Equal(t, dto.ChannelFilterKind(""), kind)

	ok, kind = ChannelSatisfiesFilters(alpha, "shared", identityFilters("beta", nil))
	assert.False(t, ok)
	assert.Equal(t, dto.FilterTaskPluginIdentity, kind)

	ok, kind = ChannelSatisfiesFilters(ordinary, "gpt-4", []dto.ChannelFilter{{
		Kind:        dto.FilterRequestPath,
		RequestPath: "/v1/chat/completions",
	}})
	require.True(t, ok)
	assert.Equal(t, dto.ChannelFilterKind(""), kind)

	ok, kind = ChannelSatisfiesFilters(custom, "gpt-4", []dto.ChannelFilter{{
		Kind:        dto.FilterRequestPath,
		RequestPath: "/v1/responses",
	}})
	assert.False(t, ok)
	assert.Equal(t, dto.FilterRequestPath, kind)
}

// A task plugin channel takes a Responses WebSocket session when the switch
// is on and its plugin's /v1/responses route for the model has no converter,
// the rule an Advanced Custom channel follows.
func TestTaskPluginChannelResponsesWebSocket(t *testing.T) {
	for key, relay := range map[string]string{
		"ws-native":    `[{incoming_path: "/v1/responses", upstream_path: "/responses", models: ["m1"]}]`,
		"ws-converted": `[{incoming_path: "/v1/responses", upstream_path: "/responses", converter: "plugin"}]`,
	} {
		source := `export const meta = {apiVersion: 1, key: "` + key + `", name: "WS", version: "1.0.0", author: {name: "Test"}, relay: ` + relay + `};`
		if key == "ws-converted" {
			source += `export function convertRequest(ctx, req) { return {body: req.body}; } export function convertResponse(ctx, res) { return {body: res.body}; } export function convertStreamEvent() { return {}; }`
		}
		_, err := jsplugin.DefaultRegistry.Register(source, jsplugin.Options{})
		require.NoError(t, err)
		t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(key) })
	}
	channel := func(key string, enabled bool) *Channel {
		ch := &Channel{Id: 1, Type: constant.ChannelTypeTaskPlugin}
		ch.SetSetting(kitdto.ChannelSettings{TaskPluginKey: key, ResponsesWebSocketEnabled: enabled})
		return ch
	}
	filters := []dto.ChannelFilter{{Kind: dto.FilterResponsesWebSocket}}

	ok, _ := ChannelSatisfiesFilters(channel("ws-native", true), "m1", filters)
	assert.True(t, ok)
	ok, kind := ChannelSatisfiesFilters(channel("ws-native", false), "m1", filters)
	assert.False(t, ok, "the channel switch is off")
	assert.Equal(t, dto.FilterResponsesWebSocket, kind)
	ok, _ = ChannelSatisfiesFilters(channel("ws-native", true), "m2", filters)
	assert.False(t, ok, "the route does not serve the model")
	ok, _ = ChannelSatisfiesFilters(channel("ws-converted", true), "m1", filters)
	assert.False(t, ok, "a converted route cannot forward native events")
	ok, _ = ChannelSatisfiesFilters(channel("ws-missing", true), "m1", filters)
	assert.False(t, ok)
}

func TestGetRandomSatisfiedChannelPrioritySelection(t *testing.T) {
	p100, p50, p10 := int64(100), int64(50), int64(10)
	w0, w5, w10 := uint(0), uint(5), uint(10)

	prevEnabled := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	channelSyncLock.Lock()
	prevIDM := channelsIDM
	prevG2M := group2model2channels
	channelsIDM = map[int]*Channel{
		1: {Id: 1, Priority: &p100, Weight: &w10, Status: common.ChannelStatusEnabled},
		2: {Id: 2, Priority: &p100, Weight: &w0, Status: common.ChannelStatusEnabled},
		3: {Id: 3, Priority: &p50, Weight: &w5, Status: common.ChannelStatusEnabled},
		4: {Id: 4, Priority: &p10, Weight: &w0, Status: common.ChannelStatusEnabled},
	}
	group2model2channels = map[string]map[string][]int{
		"default": {
			"sorted":   {1, 2, 3, 4},
			"unsorted": {3, 4, 1, 2},
			"zero":     {2, 4},
			"missing":  {1, 999999},
		},
	}
	channelSyncLock.Unlock()
	t.Cleanup(func() {
		channelSyncLock.Lock()
		channelsIDM = prevIDM
		group2model2channels = prevG2M
		channelSyncLock.Unlock()
		common.MemoryCacheEnabled = prevEnabled
	})

	tests := []struct {
		name    string
		model   string
		retry   int
		wantID  int
		wantErr string
	}{
		{name: "sorted negative retry clamps to top tier", model: "sorted", retry: -1, wantID: 1},
		{name: "sorted retry 0 picks weighted non-zero in top tier", model: "sorted", retry: 0, wantID: 1},
		{name: "sorted retry 1 picks second tier", model: "sorted", retry: 1, wantID: 3},
		{name: "sorted retry 2 picks lowest tier", model: "sorted", retry: 2, wantID: 4},
		{name: "sorted retry past end clamps to lowest tier", model: "sorted", retry: 9, wantID: 4},
		{name: "unsorted fallback retry 0 picks highest tier", model: "unsorted", retry: 0, wantID: 1},
		{name: "unsorted fallback retry 1 picks second tier", model: "unsorted", retry: 1, wantID: 3},
		{name: "unsorted fallback retry clamps to lowest tier", model: "unsorted", retry: 5, wantID: 4},
		{name: "zero-weight tier resolves cleanly", model: "zero", retry: 1, wantID: 4},
		{name: "missing channel id returns consistency error", model: "missing", retry: 0, wantErr: "channel #999999 does not exist"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := GetRandomSatisfiedChannel("default", tc.model, tc.retry, nil)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, got)
			assert.Equal(t, tc.wantID, got.Id)
		})
	}
}

func BenchmarkGetRandomSatisfiedChannel(b *testing.B) {
	prevEnabled := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	channelSyncLock.Lock()
	prevIDM := channelsIDM
	prevG2M := group2model2channels
	channelsIDM = make(map[int]*Channel, 128)
	ids16 := make([]int, 16)
	ids128 := make([]int, 128)
	for i := range 128 {
		id := i + 1
		prio := int64((128 - i) / 4) // 32 distinct priorities, sorted descending
		w := uint(10)
		channelsIDM[id] = &Channel{Id: id, Priority: &prio, Weight: &w, Status: common.ChannelStatusEnabled}
		ids128[i] = id
		if i < 16 {
			ids16[i] = id
		}
	}
	group2model2channels = map[string]map[string][]int{
		"default": {
			"m16":  ids16,
			"m128": ids128,
		},
	}
	channelSyncLock.Unlock()
	b.Cleanup(func() {
		channelSyncLock.Lock()
		channelsIDM = prevIDM
		group2model2channels = prevG2M
		channelSyncLock.Unlock()
		common.MemoryCacheEnabled = prevEnabled
	})

	for _, tc := range []struct {
		name  string
		model string
		retry int
	}{
		{"16ch_retry0", "m16", 0},
		{"128ch_retry0", "m128", 0},
		{"128ch_retry10", "m128", 10},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				ch, err := GetRandomSatisfiedChannel("default", tc.model, tc.retry, nil)
				if err != nil || ch == nil {
					b.Fatal(err)
				}
			}
		})
	}
}
