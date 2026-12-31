package service

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// channelScheduleLocation returns the fixed zone for the schedule, defaulting to UTC.
func channelScheduleLocation(schedule dto.ChannelSchedule) (*time.Location, error) {
	if schedule.TimeZone == "" || schedule.TimeZone == "UTC" {
		return time.UTC, nil
	}
	parsed, err := time.Parse("-07:00", schedule.TimeZone)
	if err != nil {
		return nil, fmt.Errorf("invalid channel schedule: timezone must be UTC or a fixed offset like +08:00: %w", err)
	}
	if schedule.TimeZone[1:3] > "23" || schedule.TimeZone[4:6] > "59" {
		return nil, fmt.Errorf("invalid channel schedule: timezone must be UTC or a fixed offset like +08:00")
	}
	_, offset := parsed.Zone()
	return time.FixedZone(schedule.TimeZone, offset), nil
}

// parseChannelSchedule validates and parses the schedule's start/end minutes and timezone.
func parseChannelSchedule(schedule dto.ChannelSchedule) (startMin, endMin int, loc *time.Location, err error) {
	enableAt, err := time.Parse("15:04", schedule.EnableAt)
	if err != nil || enableAt.Format("15:04") != schedule.EnableAt {
		return 0, 0, nil, fmt.Errorf("invalid channel schedule: enable_at must be in HH:MM format")
	}
	disableAt, err := time.Parse("15:04", schedule.DisableAt)
	if err != nil || disableAt.Format("15:04") != schedule.DisableAt {
		return 0, 0, nil, fmt.Errorf("invalid channel schedule: disable_at must be in HH:MM format")
	}
	startMin = enableAt.Hour()*60 + enableAt.Minute()
	endMin = disableAt.Hour()*60 + disableAt.Minute()
	if startMin == endMin {
		return 0, 0, nil, fmt.Errorf("invalid channel schedule: enable_at and disable_at must differ")
	}
	loc, err = channelScheduleLocation(schedule)
	if err != nil {
		return 0, 0, nil, err
	}
	return startMin, endMin, loc, nil
}

// ChannelScheduleActive reports whether now falls inside the daily window.
func ChannelScheduleActive(now time.Time, schedule dto.ChannelSchedule) (bool, error) {
	startMin, endMin, loc, err := parseChannelSchedule(schedule)
	if err != nil {
		return false, err
	}
	localNow := now.In(loc)
	currentMin := localNow.Hour()*60 + localNow.Minute()
	if startMin < endMin {
		return currentMin >= startMin && currentMin < endMin, nil
	}
	return currentMin >= startMin || currentMin < endMin, nil
}

// ChannelScheduleWindowStart returns the instant at which the current window
// (or the most recent one, when the channel is outside the window) opened.
func ChannelScheduleWindowStart(now time.Time, schedule dto.ChannelSchedule) (time.Time, error) {
	startMin, _, loc, err := parseChannelSchedule(schedule)
	if err != nil {
		return time.Time{}, err
	}
	localNow := now.In(loc)
	y, m, d := localNow.Date()
	dayStart := time.Date(y, m, d, 0, 0, 0, 0, loc)
	currentMin := localNow.Hour()*60 + localNow.Minute()
	start := dayStart.Add(time.Duration(startMin) * time.Minute)
	if currentMin >= startMin {
		return start, nil
	}
	return start.Add(-24 * time.Hour), nil
}

func otherInfoTimestamp(info map[string]any) int64 {
	raw, ok := info["status_time"]
	if !ok {
		return 0
	}
	switch v := raw.(type) {
	case float64:
		return int64(v)
	case int:
		return int64(v)
	case int64:
		return v
	case json.Number:
		n, err := v.Int64()
		if err != nil {
			return 0
		}
		return n
	default:
		return 0
	}
}

// ChannelScheduleAllowsAutoEnable reports whether automatic recovery (such as
// health-check passive recovery) may re-enable channel at now. Channels without
// a schedule are always allowed; scheduled channels may only be auto-enabled
// while inside their active window.
func ChannelScheduleAllowsAutoEnable(channel *model.Channel, now time.Time) bool {
	if channel == nil {
		return false
	}
	if channel.OtherSettings == "" {
		return true
	}
	var settings dto.ChannelOtherSettings
	if err := common.UnmarshalJsonStr(channel.OtherSettings, &settings); err != nil {
		reason, _ := channel.GetOtherInfo()["status_reason"].(string)
		return reason != model.ChannelStatusReasonOutsideSchedule
	}
	if settings.Schedule == nil {
		return true
	}
	active, err := ChannelScheduleActive(now, *settings.Schedule)
	return err == nil && active
}

// ApplyChannelSchedules evaluates the daily enable window of every channel
// that has one and moves the channel status to match.
func ApplyChannelSchedules(ctx context.Context) (applied int, err error) {
	// selectAll=true bypasses LIMIT/OFFSET pagination so no channel is missed;
	// idSort=true keeps evaluation order deterministic.
	channels, err := model.GetAllChannels(0, 0, true, true)
	if err != nil {
		return 0, err
	}
	now := time.Now()
	for _, channel := range channels {
		if err := ctx.Err(); err != nil {
			return applied, err
		}
		if channel.OtherSettings == "" {
			continue
		}
		var settings dto.ChannelOtherSettings
		if err := common.UnmarshalJsonStr(channel.OtherSettings, &settings); err != nil {
			logger.LogWarn(ctx, common.LogText("failed to parse channel settings for schedule: channel_id=%d, error=%v", channel.Id, err))
			continue
		}
		if settings.Schedule == nil {
			continue
		}
		active, err := ChannelScheduleActive(now, *settings.Schedule)
		if err != nil {
			logger.LogWarn(ctx, common.LogText("invalid channel schedule skipped: channel_id=%d, error=%v", channel.Id, err))
			continue
		}
		if active {
			if channel.Status == common.ChannelStatusAutoDisabled {
				windowStart, err := ChannelScheduleWindowStart(now, *settings.Schedule)
				if err != nil {
					logger.LogWarn(ctx, common.LogText("invalid channel schedule skipped: channel_id=%d, error=%v", channel.Id, err))
					continue
				}
				statusTime := otherInfoTimestamp(channel.GetOtherInfo())
				statusReason, _ := channel.GetOtherInfo()["status_reason"].(string)
				// A schedule closure (outside the window) is not a failure: if
				// the window is now active again, e.g. because the schedule was
				// extended, the channel may reopen. Suppress only failures that
				// happened during the active window.
				if statusReason != model.ChannelStatusReasonOutsideSchedule && statusTime > 0 && statusTime >= windowStart.Unix() {
					continue
				}
				if model.EnableAutoDisabledChannel(channel.Id, func(stored *model.Channel) bool {
					var storedSettings dto.ChannelOtherSettings
					if stored.OtherSettings == "" || common.UnmarshalJsonStr(stored.OtherSettings, &storedSettings) != nil || storedSettings.Schedule == nil {
						return false
					}
					storedActive, err := ChannelScheduleActive(now, *storedSettings.Schedule)
					if err != nil || !storedActive {
						return false
					}
					storedWindowStart, err := ChannelScheduleWindowStart(now, *storedSettings.Schedule)
					if err != nil {
						return false
					}
					storedStatusTime := otherInfoTimestamp(stored.GetOtherInfo())
					storedReason, _ := stored.GetOtherInfo()["status_reason"].(string)
					if storedReason == model.ChannelStatusReasonOutsideSchedule {
						return true
					}
					return storedStatusTime <= 0 || storedStatusTime < storedWindowStart.Unix()
				}) {
					applied++
				}
			}
			continue
		}
		if channel.Status == common.ChannelStatusEnabled &&
			model.DisableChannelForSchedule(channel.Id, func(stored *model.Channel) bool {
				var storedSettings dto.ChannelOtherSettings
				if stored.OtherSettings == "" || common.UnmarshalJsonStr(stored.OtherSettings, &storedSettings) != nil || storedSettings.Schedule == nil {
					return false
				}
				storedActive, err := ChannelScheduleActive(now, *storedSettings.Schedule)
				return err == nil && !storedActive
			}) {
			CloseActiveWebSocketsForChannel(channel.Id, ChannelDisabledCloseReason)
			applied++
		}
	}
	return applied, nil
}
