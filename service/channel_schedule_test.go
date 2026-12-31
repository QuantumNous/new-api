package service

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
