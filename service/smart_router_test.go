package service

import (
	"errors"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupSmartRouterTest(t *testing.T, cfg operation_setting.SmartRoutingSetting) *time.Time {
	t.Helper()
	ResetSmartRouterForTest()

	origSetting := *operation_setting.GetSmartRoutingSetting()
	*operation_setting.GetSmartRoutingSetting() = cfg

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	origNow := smartRouterNow
	origIntN := smartRouterRandIntN
	origFloat64 := smartRouterRandFloat64

	rng := rand.New(rand.NewPCG(42, 1024))
	smartRouterNow = func() time.Time { return now }
	smartRouterRandIntN = rng.IntN
	smartRouterRandFloat64 = rng.Float64

	t.Cleanup(func() {
		*operation_setting.GetSmartRoutingSetting() = origSetting
		smartRouterNow = origNow
		smartRouterRandIntN = origIntN
		smartRouterRandFloat64 = origFloat64
		ResetSmartRouterForTest()
	})
	return &now
}

func makeTestChannel(id int, weight uint) *model.Channel {
	w := weight
	return &model.Channel{
		Id:     id,
		Weight: &w,
	}
}

func TestSmartRouterClientErrorsDoNotPenalize(t *testing.T) {
	setupSmartRouterTest(t, operation_setting.SmartRoutingSetting{
		Strategy:              operation_setting.SmartRoutingStrategyAdaptiveEWMA,
		CircuitBreakerEnabled: true,
		FailureThreshold:      2,
		BaseCooldownSeconds:   15,
		MaxCooldownSeconds:    300,
		EwmaAlpha:             0.2,
		MinExploreFloor:       0.05,
		DegradedSuccessRate:   0.5,
	})

	cases := []struct {
		name      string
		err       *types.NewAPIError
		penalized bool
	}{
		{name: "nil error", err: nil, penalized: false},
		{name: "400 bad request", err: &types.NewAPIError{StatusCode: 400}, penalized: false},
		{name: "404 not found", err: &types.NewAPIError{StatusCode: 404}, penalized: false},
		{name: "413 payload too large", err: &types.NewAPIError{StatusCode: 413}, penalized: false},
		{name: "422 unprocessable entity", err: &types.NewAPIError{StatusCode: 422}, penalized: false},
		{name: "429 rate limit", err: &types.NewAPIError{StatusCode: 429}, penalized: true},
		{name: "500 internal error", err: &types.NewAPIError{StatusCode: 500}, penalized: true},
		{name: "502 bad gateway", err: &types.NewAPIError{StatusCode: 502}, penalized: true},
		{name: "503 service unavailable", err: &types.NewAPIError{StatusCode: 503}, penalized: true},
		{name: "504 gateway timeout", err: &types.NewAPIError{StatusCode: 504}, penalized: true},
		{name: "status 0 network error", err: &types.NewAPIError{StatusCode: 0}, penalized: true},
		{
			name:      "channel error with 400 status",
			err:       types.NewErrorWithStatusCode(errors.New("channel broken"), types.ErrorCode("channel:bad_response"), 400),
			penalized: true,
		},
	}

	for idx, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chID := 100 + idx
			for range 5 {
				RecordRouteFailure(chID, "gpt-4o", tc.err)
			}
			healthy := IsChannelHealthyForAffinity(chID, "gpt-4o")
			if tc.penalized {
				assert.False(t, healthy, "expected error %s to open circuit / degrade health", tc.name)
			} else {
				assert.True(t, healthy, "expected client error %s not to penalize channel", tc.name)
			}
		})
	}
}

func TestSmartRouterCircuitBreakerLifecycle(t *testing.T) {
	now := setupSmartRouterTest(t, operation_setting.SmartRoutingSetting{
		Strategy:              operation_setting.SmartRoutingStrategyWeightedRandom,
		CircuitBreakerEnabled: true,
		FailureThreshold:      3,
		BaseCooldownSeconds:   10,
		MaxCooldownSeconds:    35,
		EwmaAlpha:             0.2,
		MinExploreFloor:       0.05,
		DegradedSuccessRate:   0.5,
	})

	ch1 := makeTestChannel(1, 100)
	ch2 := makeTestChannel(2, 100)
	candidates := []*model.Channel{ch1, ch2}
	err429 := &types.NewAPIError{StatusCode: 429}
	err503 := &types.NewAPIError{StatusCode: 503}

	// 2 failures < threshold 3: circuit stays closed.
	RecordRouteFailure(1, "gpt-4o", err429)
	RecordRouteFailure(1, "gpt-4o", err503)
	require.True(t, IsChannelHealthyForAffinity(1, "gpt-4o"))

	// 3rd consecutive failure opens circuit with base cooldown 10s (backoffLevel 0 -> 1).
	RecordRouteFailure(1, "gpt-4o", err503)
	require.False(t, IsChannelHealthyForAffinity(1, "gpt-4o"))

	// While ch1 is open, all selections must route to ch2.
	for range 10 {
		selected, tag := SelectSmartChannel(candidates, "gpt-4o")
		require.NotNil(t, selected)
		assert.Equal(t, 2, selected.Id)
		assert.Equal(t, operation_setting.SmartRoutingStrategyWeightedRandom, tag)
	}

	// Advance 9s: still open.
	*now = now.Add(9 * time.Second)
	selected, _ := SelectSmartChannel(candidates, "gpt-4o")
	require.NotNil(t, selected)
	assert.Equal(t, 2, selected.Id)

	// Advance past 10s cooldown: admit exactly 1 half-open probe for ch1.
	*now = now.Add(1 * time.Second)
	selected, tag := SelectSmartChannel(candidates, "gpt-4o")
	require.NotNil(t, selected)
	assert.Equal(t, 1, selected.Id)
	assert.Equal(t, smartRouteTagHalfOpenProbe, tag)

	// While probe is in flight, subsequent calls must NOT send another probe to ch1.
	for range 5 {
		selected, tag = SelectSmartChannel(candidates, "gpt-4o")
		require.NotNil(t, selected)
		assert.Equal(t, 2, selected.Id)
		assert.Equal(t, operation_setting.SmartRoutingStrategyWeightedRandom, tag)
	}

	// Probe fails: immediately re-opens with exponential backoff 10 * 2^1 = 20s (backoffLevel 1 -> 2).
	RecordRouteFailure(1, "gpt-4o", err503)
	*now = now.Add(19 * time.Second)
	selected, _ = SelectSmartChannel(candidates, "gpt-4o")
	require.NotNil(t, selected)
	assert.Equal(t, 2, selected.Id)

	// At 20s: admit next half-open probe.
	*now = now.Add(1 * time.Second)
	selected, tag = SelectSmartChannel(candidates, "gpt-4o")
	require.NotNil(t, selected)
	assert.Equal(t, 1, selected.Id)
	assert.Equal(t, smartRouteTagHalfOpenProbe, tag)

	// Second probe fails: backoff 10 * 2^2 = 40s, capped to MaxCooldownSeconds = 35s.
	RecordRouteFailure(1, "gpt-4o", err429)
	*now = now.Add(34 * time.Second)
	selected, _ = SelectSmartChannel(candidates, "gpt-4o")
	require.NotNil(t, selected)
	assert.Equal(t, 2, selected.Id)

	*now = now.Add(1 * time.Second)
	selected, tag = SelectSmartChannel(candidates, "gpt-4o")
	require.NotNil(t, selected)
	assert.Equal(t, 1, selected.Id)
	assert.Equal(t, smartRouteTagHalfOpenProbe, tag)

	// Probe succeeds: closes circuit and resets consecutiveFailures & backoffLevel.
	RecordRouteSuccess(1, "gpt-4o", 120, 40)
	assert.True(t, IsChannelHealthyForAffinity(1, "gpt-4o"))

	// Single failure after recovery does NOT re-open circuit (threshold is 3 again).
	RecordRouteFailure(1, "gpt-4o", err503)
	assert.True(t, IsChannelHealthyForAffinity(1, "gpt-4o"))
}

func TestSmartRouterAllOpenFailOpenFallback(t *testing.T) {
	now := setupSmartRouterTest(t, operation_setting.SmartRoutingSetting{
		Strategy:              operation_setting.SmartRoutingStrategyAdaptiveEWMA,
		CircuitBreakerEnabled: true,
		FailureThreshold:      1,
		BaseCooldownSeconds:   20,
		MaxCooldownSeconds:    300,
		EwmaAlpha:             0.2,
		MinExploreFloor:       0.05,
		DegradedSuccessRate:   0.5,
	})

	ch1 := makeTestChannel(1, 100)
	ch2 := makeTestChannel(2, 100)
	ch3 := makeTestChannel(3, 100)
	err503 := &types.NewAPIError{StatusCode: 503}

	// Open ch2 first (openUntil = t+20s), then ch3 at t+5s (openUntil = t+25s), then ch1 at t+10s (openUntil = t+30s).
	RecordRouteFailure(2, "claude-3-7", err503)
	*now = now.Add(5 * time.Second)
	RecordRouteFailure(3, "claude-3-7", err503)
	*now = now.Add(5 * time.Second)
	RecordRouteFailure(1, "claude-3-7", err503)

	selected, tag := SelectSmartChannel([]*model.Channel{ch1, ch2, ch3}, "claude-3-7")
	require.NotNil(t, selected)
	assert.Equal(t, 2, selected.Id, "fail-open should pick the earliest-expiring channel")
	assert.Equal(t, smartRouteTagFailOpen, tag)

	// Single candidate: open returns fail_open; expired open admits half_open_probe.
	selected, tag = SelectSmartChannel([]*model.Channel{ch2}, "claude-3-7")
	require.NotNil(t, selected)
	assert.Equal(t, 2, selected.Id)
	assert.Equal(t, smartRouteTagFailOpen, tag)

	*now = now.Add(15 * time.Second) // t+25s >= ch2's openUntil (t+20s)
	selected, tag = SelectSmartChannel([]*model.Channel{ch2}, "claude-3-7")
	require.NotNil(t, selected)
	assert.Equal(t, 2, selected.Id)
	assert.Equal(t, smartRouteTagHalfOpenProbe, tag)
}

func TestSmartRouterAdaptiveEWMAWeightingAndExploreFloor(t *testing.T) {
	now := setupSmartRouterTest(t, operation_setting.SmartRoutingSetting{
		Strategy:              operation_setting.SmartRoutingStrategyAdaptiveEWMA,
		CircuitBreakerEnabled: false,
		EwmaAlpha:             0.2,
		MinExploreFloor:       0.1,
		DegradedSuccessRate:   0.5,
	})

	fast := makeTestChannel(1, 0)
	slowDegraded := makeTestChannel(2, 0)
	cold := makeTestChannel(3, 0)

	// Warm up fast channel: 10 successes at 100ms TTFT.
	for range 10 {
		RecordRouteSuccess(1, "gpt-4o", 100, 80)
	}
	// Warm up slowDegraded channel: 1000ms TTFT with heavy failures.
	RecordRouteSuccess(2, "gpt-4o", 1000, 10)
	for range 9 {
		RecordRouteFailure(2, "gpt-4o", &types.NewAPIError{StatusCode: 503})
	}
	// Cold channel has only 2 samples (< 5), so it stays neutral (F_health=1, F_latency=1).
	RecordRouteSuccess(3, "gpt-4o", 2000, 5)
	RecordRouteFailure(3, "gpt-4o", &types.NewAPIError{StatusCode: 503})

	counts := map[int]int{}
	const trials = 2000
	for range trials {
		ch, tag := SelectSmartChannel([]*model.Channel{fast, slowDegraded, cold}, "gpt-4o")
		require.NotNil(t, ch)
		assert.Equal(t, operation_setting.SmartRoutingStrategyAdaptiveEWMA, tag)
		counts[ch.Id]++
	}

	assert.Greater(t, counts[1], counts[3], "fast healthy channel should beat cold-start neutral channel")
	assert.Greater(t, counts[3], counts[2], "cold-start neutral channel should beat degraded slow channel")
	assert.Greater(t, counts[2], 60, "MinExploreFloor should preserve non-zero exploration traffic for degraded channel")

	// After 10 minutes, stats become stale and all equal-weight channels revert to neutral (~1/3 each).
	*now = now.Add(11 * time.Minute)
	staleCounts := map[int]int{}
	for range 1500 {
		ch, _ := SelectSmartChannel([]*model.Channel{fast, slowDegraded, cold}, "gpt-4o")
		require.NotNil(t, ch)
		staleCounts[ch.Id]++
	}
	assert.InDelta(t, 500, staleCounts[1], 100)
	assert.InDelta(t, 500, staleCounts[2], 100)
	assert.InDelta(t, 500, staleCounts[3], 100)
}

func TestSmartRouterLatencyP2C(t *testing.T) {
	setupSmartRouterTest(t, operation_setting.SmartRoutingSetting{
		Strategy:              operation_setting.SmartRoutingStrategyLatencyP2C,
		CircuitBreakerEnabled: false,
		EwmaAlpha:             0.2,
		MinExploreFloor:       0.05,
		DegradedSuccessRate:   0.5,
	})

	fast := makeTestChannel(1, 100)
	slow := makeTestChannel(2, 100)

	for range 6 {
		RecordRouteSuccess(1, "gpt-4o", 120, 60)
		RecordRouteSuccess(2, "gpt-4o", 900, 15)
	}

	// With 2 candidates, P2C always inspects both and must pick the lower-TTFT healthy channel.
	for range 20 {
		ch, tag := SelectSmartChannel([]*model.Channel{fast, slow}, "gpt-4o")
		require.NotNil(t, ch)
		assert.Equal(t, 1, ch.Id)
		assert.Equal(t, operation_setting.SmartRoutingStrategyLatencyP2C, tag)
	}
}

func TestSmartRouterIsChannelHealthyForAffinity(t *testing.T) {
	now := setupSmartRouterTest(t, operation_setting.SmartRoutingSetting{
		Strategy:              operation_setting.SmartRoutingStrategyWeightedRandom,
		CircuitBreakerEnabled: false,
		FailureThreshold:      3,
		BaseCooldownSeconds:   15,
		MaxCooldownSeconds:    300,
		EwmaAlpha:             0.2,
		DegradedSuccessRate:   0.6,
	})

	// When CircuitBreakerEnabled is false and strategy is weighted_random, affinity always stays healthy.
	for range 8 {
		RecordRouteFailure(1, "gpt-4o", &types.NewAPIError{StatusCode: 503})
	}
	assert.True(t, IsChannelHealthyForAffinity(1, "gpt-4o"))

	// Enabling adaptive_ewma checks DegradedSuccessRate when sampleCount >= 5 and fresh.
	operation_setting.GetSmartRoutingSetting().Strategy = operation_setting.SmartRoutingStrategyAdaptiveEWMA
	assert.False(t, IsChannelHealthyForAffinity(1, "gpt-4o"))

	// Stale metrics (>= 10m) no longer break affinity.
	*now = now.Add(10 * time.Minute)
	assert.True(t, IsChannelHealthyForAffinity(1, "gpt-4o"))

	// Model name normalization shares telemetry across normalized aliases.
	operation_setting.GetSmartRoutingSetting().CircuitBreakerEnabled = true
	for range 3 {
		RecordRouteFailure(2, "gpt-4o-gizmo-abc", &types.NewAPIError{StatusCode: 503})
	}
	assert.False(t, IsChannelHealthyForAffinity(2, "gpt-4o-gizmo-xyz"))
}

func TestSmartRouterEdgeCases(t *testing.T) {
	setupSmartRouterTest(t, operation_setting.SmartRoutingSetting{
		Strategy:              operation_setting.SmartRoutingStrategyWeightedRandom,
		CircuitBreakerEnabled: true,
	})

	ch, tag := SelectSmartChannel(nil, "gpt-4o")
	assert.Nil(t, ch)
	assert.Empty(t, tag)

	// Invalid channelID / nil error calls are safe no-ops.
	RecordRouteSuccess(0, "", -1, -1)
	RecordRouteFailure(0, "", &types.NewAPIError{StatusCode: 503})
	assert.True(t, IsChannelHealthyForAffinity(0, ""))
}

func makeTestChannelWithCost(id int, weight uint, costMultiplier float64) *model.Channel {
	ch := makeTestChannel(id, weight)
	if costMultiplier != 0 {
		ch.SetSetting(dto.ChannelSettings{CostMultiplier: costMultiplier})
	}
	return ch
}

func TestSmartRouterCostFirst(t *testing.T) {
	setupSmartRouterTest(t, operation_setting.SmartRoutingSetting{
		Strategy:              operation_setting.SmartRoutingStrategyCostFirst,
		CircuitBreakerEnabled: false,
		EwmaAlpha:             0.2,
		MinExploreFloor:       0.05,
		DegradedSuccessRate:   0.5,
	})

	cheap := makeTestChannelWithCost(1, 100, 0.25)
	normal := makeTestChannelWithCost(2, 100, 1.0)
	expensive := makeTestChannelWithCost(3, 100, 2.0)

	// Equal healthy latency: cheaper channel should receive the largest share.
	for range 6 {
		RecordRouteSuccess(1, "gpt-4o", 200, 50)
		RecordRouteSuccess(2, "gpt-4o", 200, 50)
		RecordRouteSuccess(3, "gpt-4o", 200, 50)
	}

	counts := map[int]int{}
	for range 2000 {
		ch, tag := SelectSmartChannel([]*model.Channel{cheap, normal, expensive}, "gpt-4o")
		require.NotNil(t, ch)
		assert.Equal(t, operation_setting.SmartRoutingStrategyCostFirst, tag)
		counts[ch.Id]++
	}
	assert.Greater(t, counts[1], counts[2], "cheaper healthy channel should beat normal-cost channel")
	assert.Greater(t, counts[2], counts[3], "normal-cost healthy channel should beat expensive channel")

	// Stalled cheap channel (> 2.5x median TTFT) must be penalized by F_latency_guard.
	ResetSmartRouterForTest()
	stalledCheap := makeTestChannelWithCost(10, 100, 0.5)
	fastNormal1 := makeTestChannelWithCost(11, 100, 1.0)
	fastNormal2 := makeTestChannelWithCost(12, 100, 1.0)

	for range 6 {
		RecordRouteSuccess(10, "gpt-4o", 1500, 10) // 7.5x median (200ms) -> clamped to 0.2 -> W_eff = 100 * 1 * 0.2 / 0.5 = 40
		RecordRouteSuccess(11, "gpt-4o", 200, 60)  // W_eff = 100 * 1 * 1 / 1.0 = 100
		RecordRouteSuccess(12, "gpt-4o", 200, 60)  // W_eff = 100 * 1 * 1 / 1.0 = 100
	}

	guardedCounts := map[int]int{}
	for range 2000 {
		ch, tag := SelectSmartChannel([]*model.Channel{stalledCheap, fastNormal1, fastNormal2}, "gpt-4o")
		require.NotNil(t, ch)
		assert.Equal(t, operation_setting.SmartRoutingStrategyCostFirst, tag)
		guardedCounts[ch.Id]++
	}
	assert.Greater(t, guardedCounts[11], guardedCounts[10], "stalled cheap channel should be penalized below healthy normal channel")
	assert.Greater(t, guardedCounts[12], guardedCounts[10], "stalled cheap channel should be penalized below healthy normal channel")
	assert.Greater(t, guardedCounts[10], 50, "MinExploreFloor should keep non-zero exploration traffic")
}

func TestSmartRouterHealthSnapshotAndReset(t *testing.T) {
	now := setupSmartRouterTest(t, operation_setting.SmartRoutingSetting{
		Strategy:              operation_setting.SmartRoutingStrategyAdaptiveEWMA,
		CircuitBreakerEnabled: true,
		FailureThreshold:      2,
		BaseCooldownSeconds:   10,
		MaxCooldownSeconds:    60,
		EwmaAlpha:             0.2,
		MinExploreFloor:       0.05,
		DegradedSuccessRate:   0.5,
	})

	err503 := &types.NewAPIError{StatusCode: 503}

	// Closed channel (ch 1, gpt-4o)
	RecordRouteSuccess(1, "gpt-4o", 150, 45)

	// Open channel (ch 3, gpt-4o)
	RecordRouteFailure(3, "gpt-4o", err503)
	RecordRouteFailure(3, "gpt-4o", err503)

	// Half-open channel (ch 2, claude-3-7): open then advance past cooldown and claim probe
	RecordRouteFailure(2, "claude-3-7", err503)
	RecordRouteFailure(2, "claude-3-7", err503)
	*now = now.Add(11 * time.Second)
	ch2 := makeTestChannel(2, 100)
	ch1 := makeTestChannel(1, 100)
	selected, tag := SelectSmartChannel([]*model.Channel{ch2, ch1}, "claude-3-7")
	require.NotNil(t, selected)
	assert.Equal(t, 2, selected.Id)
	assert.Equal(t, smartRouteTagHalfOpenProbe, tag)

	// Additional model on ch 3 (closed)
	RecordRouteSuccess(3, "claude-3-7", 200, 30)

	snapshot := GetSmartRouteHealthSnapshot()
	require.Len(t, snapshot, 4)

	// Order: open (ch 3, gpt-4o) -> half_open (ch 2, claude-3-7) -> closed (ch 1, gpt-4o) -> closed (ch 3, claude-3-7)
	assert.Equal(t, 3, snapshot[0].ChannelID)
	assert.Equal(t, "gpt-4o", snapshot[0].Model)
	assert.Equal(t, "open", snapshot[0].State)
	assert.Greater(t, snapshot[0].OpenUntil, int64(0))
	assert.Equal(t, 2, snapshot[0].ConsecutiveFailures)

	assert.Equal(t, 2, snapshot[1].ChannelID)
	assert.Equal(t, "claude-3-7", snapshot[1].Model)
	assert.Equal(t, "half_open", snapshot[1].State)

	assert.Equal(t, 1, snapshot[2].ChannelID)
	assert.Equal(t, "gpt-4o", snapshot[2].Model)
	assert.Equal(t, "closed", snapshot[2].State)
	assert.Equal(t, int64(0), snapshot[2].OpenUntil)
	assert.InDelta(t, 150.0, snapshot[2].EwmaTTFTMs, 0.01)
	assert.InDelta(t, 45.0, snapshot[2].EwmaTPS, 0.01)

	assert.Equal(t, 3, snapshot[3].ChannelID)
	assert.Equal(t, "claude-3-7", snapshot[3].Model)
	assert.Equal(t, "closed", snapshot[3].State)

	// Reset single (channel, model)
	assert.Equal(t, 1, ResetSmartRouteChannelHealth(3, "gpt-4o"))
	assert.Equal(t, 0, ResetSmartRouteChannelHealth(3, "gpt-4o"))
	assert.Len(t, GetSmartRouteHealthSnapshot(), 3)

	// Reset all models for a channel
	RecordRouteSuccess(3, "gpt-4o-mini", 100, 50)
	assert.Equal(t, 2, ResetSmartRouteChannelHealth(3, ""))
	assert.Len(t, GetSmartRouteHealthSnapshot(), 2)

	// Reset all
	assert.Equal(t, 2, ResetSmartRouteChannelHealth(0, ""))
	assert.Empty(t, GetSmartRouteHealthSnapshot())
}
