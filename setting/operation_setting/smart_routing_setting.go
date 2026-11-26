package operation_setting

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	SmartRoutingStrategyWeightedRandom = "weighted_random"
	SmartRoutingStrategyAdaptiveEWMA   = "adaptive_ewma"
	SmartRoutingStrategyLatencyP2C     = "latency_p2c"
	SmartRoutingStrategyCostFirst      = "cost_first"
)

// SmartRoutingSetting controls adaptive channel selection and circuit-breaker behavior.
type SmartRoutingSetting struct {
	Strategy              string  `json:"strategy"`
	ExcludeFailedChannels bool    `json:"exclude_failed_channels"`
	CircuitBreakerEnabled bool    `json:"circuit_breaker_enabled"`
	FailureThreshold      int     `json:"failure_threshold"`
	BaseCooldownSeconds   int     `json:"base_cooldown_seconds"`
	MaxCooldownSeconds    int     `json:"max_cooldown_seconds"`
	EwmaAlpha             float64 `json:"ewma_alpha"`
	MinExploreFloor       float64 `json:"min_explore_floor"`
	DegradedSuccessRate   float64 `json:"degraded_success_rate"`
}

var smartRoutingSetting = SmartRoutingSetting{
	Strategy:              SmartRoutingStrategyWeightedRandom,
	ExcludeFailedChannels: true,
	CircuitBreakerEnabled: true,
	FailureThreshold:      3,
	BaseCooldownSeconds:   15,
	MaxCooldownSeconds:    300,
	EwmaAlpha:             0.2,
	MinExploreFloor:       0.05,
	DegradedSuccessRate:   0.5,
}

func init() {
	config.GlobalConfig.Register("smart_routing_setting", &smartRoutingSetting)
}

func GetSmartRoutingSetting() *SmartRoutingSetting {
	return &smartRoutingSetting
}

// ValidateSmartRoutingOption rejects smart routing option values outside valid bounds.
func ValidateSmartRoutingOption(key, value string) error {
	setting, ok := strings.CutPrefix(key, "smart_routing_setting.")
	if !ok {
		return nil
	}
	valid := false
	switch setting {
	case "strategy":
		valid = slices.Contains([]string{
			SmartRoutingStrategyWeightedRandom,
			SmartRoutingStrategyAdaptiveEWMA,
			SmartRoutingStrategyLatencyP2C,
			SmartRoutingStrategyCostFirst,
		}, value)
	case "exclude_failed_channels", "circuit_breaker_enabled":
		_, err := strconv.ParseBool(value)
		valid = err == nil
	case "failure_threshold", "base_cooldown_seconds", "max_cooldown_seconds":
		n, err := strconv.Atoi(value)
		valid = err == nil && n >= 1
	case "ewma_alpha":
		f, err := strconv.ParseFloat(value, 64)
		valid = err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f > 0 && f <= 1
	case "min_explore_floor", "degraded_success_rate":
		f, err := strconv.ParseFloat(value, 64)
		valid = err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 && f <= 1
	}
	if !valid {
		return common.NewMessage("Invalid smart routing setting")
	}
	return nil
}
