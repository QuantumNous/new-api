package operation_setting

import (
	"fmt"
	"os"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

type MonitorSetting struct {
	AutoTestChannelEnabled bool    `json:"auto_test_channel_enabled"`
	AutoTestChannelMinutes float64 `json:"auto_test_channel_minutes"`
	// Zero keeps both checks on the legacy interval, including its environment override.
	ChannelRecoveryMinutes float64 `json:"channel_recovery_minutes"`
	ChannelTestMode        string  `json:"channel_test_mode"`
	ChannelTestConcurrency int     `json:"channel_test_concurrency"`
}

const (
	ChannelTestModeScheduledAll    = "scheduled_all"
	ChannelTestModeAutoBanOnly     = "auto_ban_only"
	ChannelTestModePassiveRecovery = "passive_recovery"

	ChannelTestConcurrencyOptionKey = "monitor_setting.channel_test_concurrency"
	DefaultChannelTestMinutes       = 10
	DefaultChannelTestConcurrency   = 1
	MaxChannelTestConcurrency       = 32
)

// 默认配置
var monitorSetting = MonitorSetting{
	AutoTestChannelEnabled: false,
	AutoTestChannelMinutes: DefaultChannelTestMinutes,
	ChannelTestMode:        ChannelTestModeScheduledAll,
	ChannelTestConcurrency: DefaultChannelTestConcurrency,
}

func init() {
	// 注册到全局配置管理器
	config.GlobalConfig.Register("monitor_setting", &monitorSetting)
}

// StoredMonitorSetting never applies node-local defaults to persisted options.
func StoredMonitorSetting() MonitorSetting {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return monitorSetting
}

type EffectiveMonitorSetting struct {
	MonitorSetting
	NodeName   string `json:"node_name,omitempty"`
	EnabledBy  string `json:"enabled_by,omitempty"`
	IntervalBy string `json:"interval_by,omitempty"`
}

func ResolveMonitorSetting() EffectiveMonitorSetting {
	effective := EffectiveMonitorSetting{MonitorSetting: StoredMonitorSetting(), NodeName: common.NodeName}
	// Legacy deployments set only the frequency to turn on testing. The
	// explicit switch wins, and neither variable changes the channel scope.
	if frequency, err := strconv.Atoi(os.Getenv("CHANNEL_TEST_FREQUENCY")); err == nil && frequency > 0 {
		effective.AutoTestChannelEnabled = true
		effective.AutoTestChannelMinutes = float64(frequency)
		effective.EnabledBy = "CHANNEL_TEST_FREQUENCY"
		effective.IntervalBy = "CHANNEL_TEST_FREQUENCY"
	}
	if enabled, err := strconv.ParseBool(os.Getenv("CHANNEL_TEST_ENABLED")); err == nil {
		effective.AutoTestChannelEnabled = enabled
		effective.EnabledBy = "CHANNEL_TEST_ENABLED"
	}
	if effective.AutoTestChannelMinutes <= 0 {
		effective.AutoTestChannelMinutes = DefaultChannelTestMinutes
	}
	if effective.ChannelRecoveryMinutes <= 0 {
		effective.ChannelRecoveryMinutes = effective.AutoTestChannelMinutes
	}
	switch effective.ChannelTestMode {
	case ChannelTestModeAutoBanOnly, ChannelTestModePassiveRecovery:
	default:
		effective.ChannelTestMode = ChannelTestModeScheduledAll
	}
	effective.ChannelTestConcurrency = NormalizeChannelTestConcurrency(effective.ChannelTestConcurrency)
	return effective
}

func GetMonitorSetting() *MonitorSetting {
	effective := ResolveMonitorSetting()
	return &effective.MonitorSetting
}

func NormalizeChannelTestConcurrency(concurrency int) int {
	if concurrency < 1 {
		return DefaultChannelTestConcurrency
	}
	if concurrency > MaxChannelTestConcurrency {
		return MaxChannelTestConcurrency
	}
	return concurrency
}

func ValidateChannelTestConcurrency(value string) error {
	concurrency, err := strconv.Atoi(value)
	if err != nil || concurrency < 1 || concurrency > MaxChannelTestConcurrency {
		return fmt.Errorf("channel test concurrency must be between 1 and %d", MaxChannelTestConcurrency)
	}
	return nil
}
