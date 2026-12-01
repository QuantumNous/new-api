package model

import (
	"time"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
)

// VendorChannelGroup is the only group a supplier channel can be in. No token
// or user is expected to use it; it keeps supplier channels apart from every
// platform group even before the supplier checks in routing apply.
const VendorChannelGroup = "vendor-isolated"

// keyStatsTable is written by the gateway; New API only reads it and never
// migrates it (docs/vendor-pool-pg-contract.md).
const keyStatsTable = "key_stats"

// Pool statuses of a supplier key. The gateway writes all but retired to
// key_stats; a key taken off the pool reads as retired whatever key_stats says.
const (
	PoolStatusPending = "pending"
	PoolStatusActive  = "active"
	PoolStatusCooling = "cooling"
	PoolStatusDead    = "dead"
	PoolStatusRetired = "retired"
)

// PoolStatuses lists every pool status in display order.
var PoolStatuses = []string{PoolStatusPending, PoolStatusActive, PoolStatusCooling, PoolStatusDead, PoolStatusRetired}

// IsSupplierChannel reports whether a supplier owns the channel. New API
// never relays through, tests, or queries the upstream of such a channel.
func (channel *Channel) IsSupplierChannel() bool {
	return channel != nil && channel.SupplierId > 0
}

// KeyStat is one key_stats row. Every column is a pointer so a missing row
// and a missing table read the same.
type KeyStat struct {
	ChannelId        int        `gorm:"column:channel_id"`
	State            *string    `gorm:"column:state"`
	StateReason      *string    `gorm:"column:state_reason"`
	ActiveAt         *time.Time `gorm:"column:active_at"`
	EndedAt          *time.Time `gorm:"column:ended_at"`
	CooldownUntil    *time.Time `gorm:"column:cooldown_until"`
	CooldownCount    *int64     `gorm:"column:cooldown_count"`
	RampPct          *int64     `gorm:"column:ramp_pct"`
	LastMinTokens    *int64     `gorm:"column:last_min_tokens"`
	Requests         *int64     `gorm:"column:requests"`
	RateLimited      *int64     `gorm:"column:rate_limited"`
	ErrorsTotal      *int64     `gorm:"column:errors_total"`
	InputTokens      *int64     `gorm:"column:input_tokens"`
	OutputTokens     *int64     `gorm:"column:output_tokens"`
	CacheReadTokens  *int64     `gorm:"column:cache_read_tokens"`
	CacheWriteTokens *int64     `gorm:"column:cache_write_tokens"`
	ListCostUsd      *float64   `gorm:"column:list_cost_usd"`
	LastUsedAt       *time.Time `gorm:"column:last_used_at"`
}

const keyStatColumns = `channel_id, state, state_reason, active_at, ended_at, cooldown_until, cooldown_count,
	ramp_pct, last_min_tokens, requests, rate_limited, errors_total, input_tokens, output_tokens,
	cache_read_tokens, cache_write_tokens, list_cost_usd, last_used_at`

// KeyStatsTableExists reports whether the gateway has created key_stats.
func KeyStatsTableExists() bool {
	return DB.Migrator().HasTable(keyStatsTable)
}

// GetKeyStats returns the key_stats rows of the channels, by channel id.
// Channels without a row, or every channel before the gateway creates the
// table, are simply absent.
func GetKeyStats(channelIDs []int) (map[int]KeyStat, error) {
	stats := make(map[int]KeyStat, len(channelIDs))
	if len(channelIDs) == 0 || !KeyStatsTableExists() {
		return stats, nil
	}
	var rows []KeyStat
	for start := 0; start < len(channelIDs); start += 500 {
		end := min(start+500, len(channelIDs))
		var chunk []KeyStat
		if err := DB.Table(keyStatsTable).Select(keyStatColumns).Where("channel_id IN ?", channelIDs[start:end]).Scan(&chunk).Error; err != nil {
			return nil, err
		}
		rows = append(rows, chunk...)
	}
	for _, row := range rows {
		stats[row.ChannelId] = row
	}
	return stats, nil
}

// PoolStatusOf is the status a supplier sees for a key.
func PoolStatusOf(channel *Channel, stat *KeyStat) string {
	if channel.PoolRemovedAt > 0 {
		return PoolStatusRetired
	}
	if stat == nil || stat.State == nil {
		return PoolStatusPending
	}
	switch *stat.State {
	case PoolStatusActive, PoolStatusCooling, PoolStatusDead, PoolStatusRetired:
		return *stat.State
	default:
		return PoolStatusPending
	}
}

// keyStatsTrackedStates are the key_stats states that are not pending.
var keyStatsTrackedStates = []string{PoolStatusActive, PoolStatusCooling, PoolStatusDead, PoolStatusRetired}

// FilterChannelsByPoolStatus confines a channels query to one pool status the
// way PoolStatusOf decides it.
func FilterChannelsByPoolStatus(query *gorm.DB, status string) *gorm.DB {
	if status == PoolStatusRetired {
		return query.Where("channels.pool_removed_at > 0")
	}
	query = query.Where("channels.pool_removed_at = 0")
	hasStats := KeyStatsTableExists()
	switch status {
	case PoolStatusPending:
		if !hasStats {
			return query
		}
		return query.Where("channels.id NOT IN (SELECT channel_id FROM key_stats WHERE state IN ?)", keyStatsTrackedStates)
	case PoolStatusActive, PoolStatusCooling, PoolStatusDead:
		if !hasStats {
			return query.Where("1 = 0")
		}
		return query.Where("channels.id IN (SELECT channel_id FROM key_stats WHERE state = ?)", status)
	default:
		return query.Where("1 = 0")
	}
}

// RemoveSupplierChannels takes the supplier's channels among ids off the pool:
// they stay in the table, disabled, with pool_removed_at set, so the gateway
// sees them as retired. Keys already removed are left as they are. A
// supplierID of 0 removes supplier channels of any supplier (admins).
func RemoveSupplierChannels(supplierID int, ids []int) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	query := DB.Model(&Channel{}).Where("id IN ? AND supplier_id > 0 AND pool_removed_at = 0", ids)
	if supplierID > 0 {
		query = query.Where("supplier_id = ?", supplierID)
	}
	result := query.Updates(map[string]any{
		"pool_removed_at": common.GetTimestamp(),
		"status":          common.ChannelStatusManuallyDisabled,
	})
	if result.Error != nil {
		return 0, result.Error
	}
	if result.RowsAffected > 0 {
		refreshCachedSupplierStatus(ids)
		BumpSyncTopic(SyncTopicChannels)
	}
	return result.RowsAffected, nil
}

// refreshCachedSupplierStatus copies the stored status of the channels into
// this node's channel cache; other nodes reload on the sync topic bump.
func refreshCachedSupplierStatus(ids []int) {
	if !common.MemoryCacheEnabled {
		return
	}
	var rows []struct {
		Id     int
		Status int
	}
	if err := DB.Model(&Channel{}).Select("id, status").Where("id IN ?", ids).Scan(&rows).Error; err != nil {
		common.SysError(common.LogText("refresh cached supplier channel status failed: %v", err))
		return
	}
	for _, row := range rows {
		CacheUpdateChannelStatus(row.Id, row.Status)
	}
}

// SetSupplierChannelsStatus enables or disables supplier channels that are
// still in the pool and returns how many changed. It writes the database
// directly, and the cached status after it.
func SetSupplierChannelsStatus(supplierID int, ids []int, status int) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	query := DB.Model(&Channel{}).Where("id IN ? AND supplier_id > 0 AND pool_removed_at = 0 AND status <> ?", ids, status)
	if supplierID > 0 {
		query = query.Where("supplier_id = ?", supplierID)
	}
	result := query.Update("status", status)
	if result.Error != nil {
		return 0, result.Error
	}
	if result.RowsAffected > 0 {
		refreshCachedSupplierStatus(ids)
		BumpSyncTopic(SyncTopicChannels)
	}
	return result.RowsAffected, nil
}

// SupplierChannelIDs returns which of ids are supplier channels.
func SupplierChannelIDs(ids []int) ([]int, error) {
	supplierIDs := make([]int, 0)
	if len(ids) == 0 {
		return supplierIDs, nil
	}
	err := DB.Model(&Channel{}).Where("id IN ? AND supplier_id > 0", ids).Pluck("id", &supplierIDs).Error
	return supplierIDs, err
}
