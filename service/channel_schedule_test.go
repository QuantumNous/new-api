package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestChannelScheduleActive(t *testing.T) {
	utcTime := func(hour, minute int) time.Time {
		return time.Date(2026, 5, 1, hour, minute, 0, 0, time.UTC)
	}

	tests := []struct {
		name     string
		now      time.Time
		schedule dto.ChannelSchedule
		want     bool
		wantErr  string
	}{
		{
			name:     "same day window start is inclusive",
			now:      utcTime(8, 0),
			schedule: dto.ChannelSchedule{EnableAt: "08:00", DisableAt: "20:00"},
			want:     true,
		},
		{
			name:     "same day window middle is active",
			now:      utcTime(14, 30),
			schedule: dto.ChannelSchedule{EnableAt: "08:00", DisableAt: "20:00", TimeZone: "UTC"},
			want:     true,
		},
		{
			name:     "same day window before start is inactive",
			now:      utcTime(7, 59),
			schedule: dto.ChannelSchedule{EnableAt: "08:00", DisableAt: "20:00"},
			want:     false,
		},
		{
			name:     "same day window end is exclusive",
			now:      utcTime(20, 0),
			schedule: dto.ChannelSchedule{EnableAt: "08:00", DisableAt: "20:00"},
			want:     false,
		},
		{
			name:     "overnight window evening is active",
			now:      utcTime(22, 0),
			schedule: dto.ChannelSchedule{EnableAt: "22:00", DisableAt: "06:00"},
			want:     true,
		},
		{
			name:     "overnight window after midnight is active",
			now:      utcTime(2, 15),
			schedule: dto.ChannelSchedule{EnableAt: "22:00", DisableAt: "06:00"},
			want:     true,
		},
		{
			name:     "overnight window end is exclusive",
			now:      utcTime(6, 0),
			schedule: dto.ChannelSchedule{EnableAt: "22:00", DisableAt: "06:00"},
			want:     false,
		},
		{
			name:     "overnight window daytime is inactive",
			now:      utcTime(12, 0),
			schedule: dto.ChannelSchedule{EnableAt: "22:00", DisableAt: "06:00"},
			want:     false,
		},
		{
			name:     "positive offset shifts UTC instant into window",
			now:      utcTime(0, 30), // 08:30 in +08:00
			schedule: dto.ChannelSchedule{EnableAt: "08:00", DisableAt: "20:00", TimeZone: "+08:00"},
			want:     true,
		},
		{
			name:     "positive offset shifts UTC instant out of window",
			now:      utcTime(12, 30), // 20:30 in +08:00
			schedule: dto.ChannelSchedule{EnableAt: "08:00", DisableAt: "20:00", TimeZone: "+08:00"},
			want:     false,
		},
		{
			name:     "negative half-hour offset shifts UTC instant into window",
			now:      utcTime(14, 0), // 08:30 in -05:30
			schedule: dto.ChannelSchedule{EnableAt: "08:00", DisableAt: "10:00", TimeZone: "-05:30"},
			want:     true,
		},
		{
			name:     "equal enable_at and disable_at fails",
			now:      utcTime(8, 0),
			schedule: dto.ChannelSchedule{EnableAt: "08:00", DisableAt: "08:00"},
			wantErr:  "invalid channel schedule:",
		},
		{
			name:     "invalid enable_at format fails",
			now:      utcTime(8, 0),
			schedule: dto.ChannelSchedule{EnableAt: "8:00", DisableAt: "20:00"},
			wantErr:  "invalid channel schedule:",
		},
		{
			name:     "invalid disable_at out of range fails",
			now:      utcTime(8, 0),
			schedule: dto.ChannelSchedule{EnableAt: "08:00", DisableAt: "24:00"},
			wantErr:  "invalid channel schedule:",
		},
		{
			name:     "invalid timezone fails",
			now:      utcTime(8, 0),
			schedule: dto.ChannelSchedule{EnableAt: "08:00", DisableAt: "20:00", TimeZone: "Asia/Shanghai"},
			wantErr:  "invalid channel schedule:",
		},
		{
			name:     "timezone offset hour 24 fails",
			now:      utcTime(8, 0),
			schedule: dto.ChannelSchedule{EnableAt: "08:00", DisableAt: "20:00", TimeZone: "+24:00"},
			wantErr:  "invalid channel schedule:",
		},
		{
			name:     "timezone offset minute 60 fails",
			now:      utcTime(8, 0),
			schedule: dto.ChannelSchedule{EnableAt: "08:00", DisableAt: "20:00", TimeZone: "+08:60"},
			wantErr:  "invalid channel schedule:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			active, err := ChannelScheduleActive(tt.now, tt.schedule)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				assert.False(t, active)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, active)
		})
	}
}

func TestChannelScheduleWindowStart(t *testing.T) {
	utcDate := func(day, hour, minute int) time.Time {
		return time.Date(2026, 5, day, hour, minute, 0, 0, time.UTC)
	}
	plusEight := time.FixedZone("+08:00", 8*3600)

	tests := []struct {
		name     string
		now      time.Time
		schedule dto.ChannelSchedule
		want     time.Time
		wantErr  string
	}{
		{
			name:     "daytime window inside returns today start",
			now:      utcDate(2, 14, 30),
			schedule: dto.ChannelSchedule{EnableAt: "08:00", DisableAt: "20:00"},
			want:     utcDate(2, 8, 0),
		},
		{
			name:     "daytime window before start returns yesterday start",
			now:      utcDate(2, 7, 0),
			schedule: dto.ChannelSchedule{EnableAt: "08:00", DisableAt: "20:00"},
			want:     utcDate(1, 8, 0),
		},
		{
			name:     "overnight window after midnight returns yesterday start",
			now:      utcDate(2, 2, 0),
			schedule: dto.ChannelSchedule{EnableAt: "22:00", DisableAt: "06:00"},
			want:     utcDate(1, 22, 0),
		},
		{
			name:     "overnight window evening returns today start",
			now:      utcDate(2, 23, 0),
			schedule: dto.ChannelSchedule{EnableAt: "22:00", DisableAt: "06:00"},
			want:     utcDate(2, 22, 0),
		},
		{
			name:     "positive offset uses local date for window start",
			now:      utcDate(2, 0, 30), // 08:30 in +08:00
			schedule: dto.ChannelSchedule{EnableAt: "08:00", DisableAt: "20:00", TimeZone: "+08:00"},
			want:     time.Date(2026, 5, 2, 8, 0, 0, 0, plusEight),
		},
		{
			name:     "equal enable_at and disable_at fails",
			now:      utcDate(2, 8, 0),
			schedule: dto.ChannelSchedule{EnableAt: "08:00", DisableAt: "08:00"},
			wantErr:  "invalid channel schedule:",
		},
		{
			name:     "invalid enable_at format fails",
			now:      utcDate(2, 8, 0),
			schedule: dto.ChannelSchedule{EnableAt: "8:00", DisableAt: "20:00"},
			wantErr:  "invalid channel schedule:",
		},
		{
			name:     "invalid timezone fails",
			now:      utcDate(2, 8, 0),
			schedule: dto.ChannelSchedule{EnableAt: "08:00", DisableAt: "20:00", TimeZone: "Asia/Shanghai"},
			wantErr:  "invalid channel schedule:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ChannelScheduleWindowStart(tt.now, tt.schedule)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				assert.True(t, got.IsZero())
				return
			}
			require.NoError(t, err)
			assert.True(t, tt.want.Equal(got), "expected %s, got %s", tt.want, got)
		})
	}
}

func TestOtherInfoTimestamp(t *testing.T) {
	tests := []struct {
		name string
		info map[string]any
		want int64
	}{
		{
			name: "float64",
			info: map[string]any{"status_time": float64(1777680000)},
			want: 1777680000,
		},
		{
			name: "int",
			info: map[string]any{"status_time": int(1777680001)},
			want: 1777680001,
		},
		{
			name: "int64",
			info: map[string]any{"status_time": int64(1777680002)},
			want: 1777680002,
		},
		{
			name: "json.Number",
			info: map[string]any{"status_time": json.Number("1777680003")},
			want: 1777680003,
		},
		{
			name: "missing key",
			info: map[string]any{"other": 123},
			want: 0,
		},
		{
			name: "nil map",
			info: nil,
			want: 0,
		},
		{
			name: "string garbage",
			info: map[string]any{"status_time": "not-a-timestamp"},
			want: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, otherInfoTimestamp(tt.info))
		})
	}
}

func TestChannelScheduleAllowsAutoEnable(t *testing.T) {
	now := time.Now().UTC()
	activeJSON, err := common.Marshal(dto.ChannelOtherSettings{
		Schedule: &dto.ChannelSchedule{
			EnableAt:  now.Add(-2 * time.Hour).Format("15:04"),
			DisableAt: now.Add(2 * time.Hour).Format("15:04"),
			TimeZone:  "UTC",
		},
	})
	require.NoError(t, err)

	inactiveJSON, err := common.Marshal(dto.ChannelOtherSettings{
		Schedule: &dto.ChannelSchedule{
			EnableAt:  now.Add(2 * time.Hour).Format("15:04"),
			DisableAt: now.Add(4 * time.Hour).Format("15:04"),
			TimeZone:  "UTC",
		},
	})
	require.NoError(t, err)

	invalidScheduleJSON, err := common.Marshal(dto.ChannelOtherSettings{
		Schedule: &dto.ChannelSchedule{EnableAt: "08:00", DisableAt: "08:00"},
	})
	require.NoError(t, err)

	outsideInfo, err := common.Marshal(map[string]any{"status_reason": model.ChannelStatusReasonOutsideSchedule})
	require.NoError(t, err)

	tests := []struct {
		name    string
		channel *model.Channel
		want    bool
	}{
		{name: "nil channel rejected", channel: nil, want: false},
		{name: "no other settings allowed", channel: &model.Channel{}, want: true},
		{name: "other settings without schedule allowed", channel: &model.Channel{OtherSettings: `{}`}, want: true},
		{name: "active schedule allowed", channel: &model.Channel{OtherSettings: string(activeJSON)}, want: true},
		{name: "inactive schedule rejected", channel: &model.Channel{OtherSettings: string(inactiveJSON)}, want: false},
		{name: "invalid schedule rejected", channel: &model.Channel{OtherSettings: string(invalidScheduleJSON)}, want: false},
		{name: "unparseable settings allowed for ordinary disable", channel: &model.Channel{OtherSettings: `{bad`}, want: true},
		{name: "unparseable settings rejected when disabled outside schedule", channel: &model.Channel{OtherSettings: `{bad`, OtherInfo: string(outsideInfo)}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, ChannelScheduleAllowsAutoEnable(tt.channel, now))
		})
	}
}

func setupChannelScheduleTestDB(t *testing.T, cacheEnabled bool) {
	t.Helper()
	previousDB := model.DB
	previousType := common.MainDatabaseType()
	previousCache, previousRedis := common.MemoryCacheEnabled, common.RedisEnabled
	t.Cleanup(func() {
		model.DB = previousDB
		common.SetMainDatabaseType(previousType)
		common.MemoryCacheEnabled, common.RedisEnabled = previousCache, previousRedis
	})

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}, &model.SystemTask{}))

	model.DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.MemoryCacheEnabled, common.RedisEnabled = cacheEnabled, false
	if cacheEnabled {
		model.InitChannelCache()
	}
}

func mustMarshalScheduleSettings(t *testing.T, schedule dto.ChannelSchedule) string {
	t.Helper()
	raw, err := common.Marshal(dto.ChannelOtherSettings{Schedule: &schedule})
	require.NoError(t, err)
	return string(raw)
}

func TestApplyChannelSchedulesSuppressionAndMultiKeyRecovery(t *testing.T) {
	now := time.Now().UTC()
	activeSchedule := dto.ChannelSchedule{
		EnableAt:  now.Add(-2 * time.Hour).Format("15:04"),
		DisableAt: now.Add(2 * time.Hour).Format("15:04"),
		TimeZone:  "UTC",
	}
	inactiveSchedule := dto.ChannelSchedule{
		EnableAt:  now.Add(2 * time.Hour).Format("15:04"),
		DisableAt: now.Add(4 * time.Hour).Format("15:04"),
		TimeZone:  "UTC",
	}
	windowStart, err := ChannelScheduleWindowStart(now, activeSchedule)
	require.NoError(t, err)

	activeSettings := mustMarshalScheduleSettings(t, activeSchedule)
	inactiveSettings := mustMarshalScheduleSettings(t, inactiveSchedule)

	makeInfo := func(statusTime int64, reason string) string {
		raw, marshalErr := common.Marshal(map[string]any{
			"status_time":   statusTime,
			"status_reason": reason,
		})
		require.NoError(t, marshalErr)
		return string(raw)
	}

	t.Run("suppresses auto-disable at exact window opening second", func(t *testing.T) {
		setupChannelScheduleTestDB(t, false)
		ch := &model.Channel{
			Name:          "disabled-at-opening-second",
			Type:          1,
			Key:           "sk-test",
			Status:        common.ChannelStatusAutoDisabled,
			Models:        "gpt-4o",
			Group:         "default",
			OtherSettings: activeSettings,
			OtherInfo:     makeInfo(windowStart.Unix(), "rate limit"),
		}
		require.NoError(t, ch.Insert())

		applied, applyErr := ApplyChannelSchedules(context.Background())
		require.NoError(t, applyErr)
		assert.Equal(t, 0, applied)

		stored, getErr := model.GetChannelById(ch.Id, true)
		require.NoError(t, getErr)
		assert.Equal(t, common.ChannelStatusAutoDisabled, stored.Status)
	})

	t.Run("re-enables auto-disable before window opened", func(t *testing.T) {
		setupChannelScheduleTestDB(t, false)
		ch := &model.Channel{
			Name:          "disabled-before-window",
			Type:          1,
			Key:           "sk-test",
			Status:        common.ChannelStatusAutoDisabled,
			Models:        "gpt-4o",
			Group:         "default",
			OtherSettings: activeSettings,
			OtherInfo:     makeInfo(windowStart.Unix()-1, model.ChannelStatusReasonOutsideSchedule),
		}
		require.NoError(t, ch.Insert())

		applied, applyErr := ApplyChannelSchedules(context.Background())
		require.NoError(t, applyErr)
		assert.Equal(t, 1, applied)

		stored, getErr := model.GetChannelById(ch.Id, true)
		require.NoError(t, getErr)
		assert.Equal(t, common.ChannelStatusEnabled, stored.Status)
	})

	t.Run("multi-key channel restores only auto-disabled keys and preserves manual disables", func(t *testing.T) {
		for _, cacheEnabled := range []bool{false, true} {
			name := "cache=false"
			if cacheEnabled {
				name = "cache=true"
			}
			t.Run(name, func(t *testing.T) {
				setupChannelScheduleTestDB(t, cacheEnabled)
				ch := &model.Channel{
					Name:          "multi-key-reopen",
					Type:          1,
					Key:           "key-0\nkey-1\nkey-2",
					Status:        common.ChannelStatusAutoDisabled,
					Models:        "gpt-4o",
					Group:         "default",
					OtherSettings: activeSettings,
					OtherInfo:     makeInfo(windowStart.Unix()-60, model.ChannelStatusReasonAllKeysDisabled),
					ChannelInfo: model.ChannelInfo{
						IsMultiKey:   true,
						MultiKeySize: 3,
						MultiKeyStatusList: map[int]int{
							0: common.ChannelStatusAutoDisabled,
							1: common.ChannelStatusManuallyDisabled,
							2: common.ChannelStatusAutoDisabled,
						},
						MultiKeyDisabledReason: map[int]string{
							0: "quota",
							1: "manual",
							2: "rate limit",
						},
						MultiKeyDisabledTime: map[int]int64{
							0: windowStart.Unix() - 120,
							1: windowStart.Unix() - 120,
							2: windowStart.Unix() - 60,
						},
					},
				}
				require.NoError(t, ch.Insert())
				if cacheEnabled {
					model.InitChannelCache()
				}

				applied, applyErr := ApplyChannelSchedules(context.Background())
				require.NoError(t, applyErr)
				assert.Equal(t, 1, applied)

				stored, getErr := model.GetChannelById(ch.Id, true)
				require.NoError(t, getErr)
				assert.Equal(t, common.ChannelStatusEnabled, stored.Status)
				assert.NotContains(t, stored.ChannelInfo.MultiKeyStatusList, 0)
				assert.Equal(t, common.ChannelStatusManuallyDisabled, stored.ChannelInfo.MultiKeyStatusList[1])
				assert.NotContains(t, stored.ChannelInfo.MultiKeyStatusList, 2)
				assert.NotContains(t, stored.ChannelInfo.MultiKeyDisabledReason, 0)
				assert.Equal(t, "manual", stored.ChannelInfo.MultiKeyDisabledReason[1])
				assert.NotContains(t, stored.ChannelInfo.MultiKeyDisabledReason, 2)
				assert.NotContains(t, stored.ChannelInfo.MultiKeyDisabledTime, 0)
				assert.Contains(t, stored.ChannelInfo.MultiKeyDisabledTime, 1)
				assert.NotContains(t, stored.ChannelInfo.MultiKeyDisabledTime, 2)

				key, keyIdx, keyErr := stored.GetNextEnabledKey()
				require.Nil(t, keyErr)
				assert.Contains(t, []string{"key-0", "key-2"}, key)
				assert.NotEqual(t, 1, keyIdx)

				if cacheEnabled {
					cached, cacheErr := model.CacheGetChannel(ch.Id)
					require.NoError(t, cacheErr)
					assert.Equal(t, common.ChannelStatusEnabled, cached.Status)
					assert.Equal(t, map[int]int{1: common.ChannelStatusManuallyDisabled}, cached.ChannelInfo.MultiKeyStatusList)
				}
			})
		}
	})

	t.Run("multi-key channel with all keys manually disabled stays disabled", func(t *testing.T) {
		setupChannelScheduleTestDB(t, false)
		ch := &model.Channel{
			Name:          "all-manual-disabled",
			Type:          1,
			Key:           "key-0\nkey-1",
			Status:        common.ChannelStatusAutoDisabled,
			Models:        "gpt-4o",
			Group:         "default",
			OtherSettings: activeSettings,
			OtherInfo:     makeInfo(windowStart.Unix()-60, model.ChannelStatusReasonAllKeysDisabled),
			ChannelInfo: model.ChannelInfo{
				IsMultiKey:   true,
				MultiKeySize: 2,
				MultiKeyStatusList: map[int]int{
					0: common.ChannelStatusManuallyDisabled,
					1: common.ChannelStatusManuallyDisabled,
				},
			},
		}
		require.NoError(t, ch.Insert())

		applied, applyErr := ApplyChannelSchedules(context.Background())
		require.NoError(t, applyErr)
		assert.Equal(t, 0, applied)

		stored, getErr := model.GetChannelById(ch.Id, true)
		require.NoError(t, getErr)
		assert.Equal(t, common.ChannelStatusAutoDisabled, stored.Status)
		assert.Equal(t, map[int]int{
			0: common.ChannelStatusManuallyDisabled,
			1: common.ChannelStatusManuallyDisabled,
		}, stored.ChannelInfo.MultiKeyStatusList)
	})

	t.Run("outside window disables enabled channel with outside schedule reason", func(t *testing.T) {
		setupChannelScheduleTestDB(t, false)
		ch := &model.Channel{
			Name:          "disable-outside-window",
			Type:          1,
			Key:           "sk-test",
			Status:        common.ChannelStatusEnabled,
			Models:        "gpt-4o",
			Group:         "default",
			OtherSettings: inactiveSettings,
		}
		require.NoError(t, ch.Insert())

		applied, applyErr := ApplyChannelSchedules(context.Background())
		require.NoError(t, applyErr)
		assert.Equal(t, 1, applied)

		stored, getErr := model.GetChannelById(ch.Id, true)
		require.NoError(t, getErr)
		assert.Equal(t, common.ChannelStatusAutoDisabled, stored.Status)
		assert.Equal(t, model.ChannelStatusReasonOutsideSchedule, stored.GetOtherInfo()["status_reason"])
		var ability model.Ability
		require.NoError(t, model.DB.Where("channel_id = ?", ch.Id).First(&ability).Error)
		assert.False(t, ability.Enabled)
	})
}
