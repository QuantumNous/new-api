package model

import (
	"time"

	"gorm.io/gorm"
)

// VendorChannelGroup is the only group a vendor channel can be in. No token
// or user is expected to use it; it keeps vendor channels apart from every
// platform group even before the owner checks in routing apply.
const VendorChannelGroup = "vendor-isolated"

// keyStatsTable is written by the external gateway; New API only reads it and
// never migrates it.
const keyStatsTable = "key_stats"

// IsVendorOwned reports whether a vendor owns the channel. New API never
// relays through, tests, or queries the upstream of such a channel.
func (channel *Channel) IsVendorOwned() bool {
	return channel != nil && channel.OwnerId > 0
}

// VendorKeyStat is one vendor channel joined with its key_stats row. Every
// key_stats column is a pointer because the row may not exist yet.
type VendorKeyStat struct {
	ChannelId        int        `json:"channel_id"`
	Name             string     `json:"name"`
	Status           int        `json:"status"`
	CreatedTime      int64      `json:"created_time"`
	DeclaredTPM      int64      `json:"declared_tpm"`
	State            *string    `json:"state"`
	StateReason      *string    `json:"state_reason"`
	StateSince       *time.Time `json:"state_since"`
	ActiveAt         *time.Time `json:"active_at"`
	EndedAt          *time.Time `json:"ended_at"`
	CooldownUntil    *time.Time `json:"cooldown_until"`
	CooldownCount    *int64     `json:"cooldown_count"`
	RampPct          *int64     `json:"ramp_pct"`
	LastMinTokens    *int64     `json:"last_min_tokens"`
	Requests         *int64     `json:"requests"`
	RateLimited      *int64     `json:"rate_limited"`
	InputTokens      *int64     `json:"input_tokens"`
	OutputTokens     *int64     `json:"output_tokens"`
	CacheReadTokens  *int64     `json:"cache_read_tokens"`
	CacheWriteTokens *int64     `json:"cache_write_tokens"`
	ListCostUsd      *float64   `json:"list_cost_usd"`
	UpdatedAt        *time.Time `json:"updated_at"`
}

// GetVendorKeyStats lists the owner's channels with their gateway key stats.
// It returns an empty list when the gateway has not created key_stats.
func GetVendorKeyStats(ownerID int) ([]VendorKeyStat, error) {
	stats := make([]VendorKeyStat, 0)
	if ownerID <= 0 || !DB.Migrator().HasTable(keyStatsTable) {
		return stats, nil
	}
	err := DB.Table("channels").
		Select(`channels.id AS channel_id, channels.name AS name, channels.status AS status,
			channels.created_time AS created_time, channels.declared_tpm AS declared_tpm,
			key_stats.state AS state, key_stats.state_reason AS state_reason,
			key_stats.state_since AS state_since, key_stats.active_at AS active_at,
			key_stats.ended_at AS ended_at, key_stats.cooldown_until AS cooldown_until,
			key_stats.cooldown_count AS cooldown_count, key_stats.ramp_pct AS ramp_pct,
			key_stats.last_min_tokens AS last_min_tokens, key_stats.requests AS requests,
			key_stats.rate_limited AS rate_limited, key_stats.input_tokens AS input_tokens,
			key_stats.output_tokens AS output_tokens, key_stats.cache_read_tokens AS cache_read_tokens,
			key_stats.cache_write_tokens AS cache_write_tokens, key_stats.list_cost_usd AS list_cost_usd,
			key_stats.updated_at AS updated_at`).
		Joins("LEFT JOIN key_stats ON key_stats.channel_id = channels.id").
		Where("channels.owner_id = ?", ownerID).
		Order("channels.id").
		Scan(&stats).Error
	return stats, err
}

// VendorKeyStateUntracked counts vendor keys the gateway has no stats row for.
const VendorKeyStateUntracked = "untracked"

// VendorKeyStateActive is the key_stats state whose declared TPM is summed.
const VendorKeyStateActive = "active"

type VendorSummary struct {
	TotalKeys         int              `json:"total_keys"`
	StateCounts       map[string]int64 `json:"state_counts"`
	ActiveDeclaredTPM int64            `json:"active_declared_tpm"`
	LastMinTokens     int64            `json:"last_min_tokens"`
}

// GetVendorSummary aggregates GetVendorKeyStats for one owner.
func GetVendorSummary(ownerID int) (VendorSummary, error) {
	summary := VendorSummary{StateCounts: map[string]int64{}}
	stats, err := GetVendorKeyStats(ownerID)
	if err != nil {
		return summary, err
	}
	summary.TotalKeys = len(stats)
	for _, stat := range stats {
		state := VendorKeyStateUntracked
		if stat.State != nil && *stat.State != "" {
			state = *stat.State
		}
		summary.StateCounts[state]++
		if state == VendorKeyStateActive {
			summary.ActiveDeclaredTPM += stat.DeclaredTPM
		}
		if stat.LastMinTokens != nil {
			summary.LastMinTokens += *stat.LastMinTokens
		}
	}
	return summary, nil
}

// DeleteVendorChannels deletes the owner's channels among ids with their
// abilities; ids of other owners are left untouched.
func DeleteVendorChannels(ownerID int, ids []int) (int64, error) {
	if ownerID <= 0 || len(ids) == 0 {
		return 0, nil
	}
	var deleted int64
	err := DB.Transaction(func(tx *gorm.DB) error {
		var owned []int
		if err := tx.Model(&Channel{}).Where("id IN ? AND owner_id = ?", ids, ownerID).Pluck("id", &owned).Error; err != nil {
			return err
		}
		if len(owned) == 0 {
			return nil
		}
		result := tx.Where("id IN ? AND owner_id = ?", owned, ownerID).Delete(&Channel{})
		if result.Error != nil {
			return result.Error
		}
		deleted = result.RowsAffected
		return tx.Where("channel_id IN ?", owned).Delete(&Ability{}).Error
	})
	if err != nil {
		return 0, err
	}
	if deleted > 0 {
		BumpSyncTopic(SyncTopicChannels)
	}
	return deleted, nil
}
