package model

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

// VendorChannelGroup is the only group a supplier channel can be in. No token
// or user is expected to use it; it keeps supplier channels apart from every
// platform group even before the supplier checks in routing apply.
const VendorChannelGroup = "vendor-isolated"

// keyStatsTable is written by the gateway; New API only reads it and never
// migrates it (docs/vendor-pool-pg-contract.md).
const keyStatsTable = "key_stats"

// Pool statuses of a supplier key, named as the gateway writes them to
// key_stats.state (pending/active/cooling/dead/removed); standby is New
// API's own. A key taken off the pool reads as removed, and a listed standby
// key as standby, whatever key_stats says.
const (
	PoolStatusPending = "pending"
	PoolStatusActive  = "active"
	PoolStatusCooling = "cooling"
	PoolStatusDead    = "dead"
	PoolStatusRemoved = "removed"
	PoolStatusStandby = "standby"
)

// PoolStatuses lists every pool status in display order.
var PoolStatuses = []string{PoolStatusPending, PoolStatusActive, PoolStatusCooling, PoolStatusDead, PoolStatusRemoved, PoolStatusStandby}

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
	// LastMinRequests and EffectiveTPM came with the 12-01 alignment; a
	// key_stats table created before reads them as missing.
	LastMinRequests *int64 `gorm:"column:last_min_requests"`
	EffectiveTPM    *int64 `gorm:"column:effective_tpm"`
	// The upstream's own words (deploy SQL 02e): the failure that caused the
	// current state, the latest failure, and the models paused on the key
	// (jsonb, read as its text). A table without them reads them as missing.
	StateDetail        *string    `gorm:"column:state_detail"`
	LastErrorAt        *time.Time `gorm:"column:last_error_at"`
	LastErrorSource    *string    `gorm:"column:last_error_source"`
	LastErrorStatus    *int64     `gorm:"column:last_error_status"`
	LastErrorMessage   *string    `gorm:"column:last_error_message"`
	LastErrorRequestId *string    `gorm:"column:last_error_request_id"`
	ModelBlocks        *string    `gorm:"column:model_blocks"`
}

// KeyModelBlock is one model the gateway paused on a key
// (key_stats.model_blocks, contract section 5).
type KeyModelBlock struct {
	Model   string    `json:"model"`
	Since   time.Time `json:"since"`
	Until   time.Time `json:"until"`
	Reason  string    `json:"reason"`
	Status  int       `json:"status"`
	Message string    `json:"message"`
}

// ActiveKeyModelBlocks parses key_stats.model_blocks ({model: {since, until,
// reason, status, message}}) and keeps the entries whose until is after now,
// ordered by model. The gateway deletes an entry when the model next succeeds
// on the key but never one that ran out, so the expired ones are dropped
// here. Text that is not such an object reads as no blocks.
func ActiveKeyModelBlocks(raw string, now time.Time) []KeyModelBlock {
	blocks := make([]KeyModelBlock, 0)
	var entries map[string]KeyModelBlock
	if strings.TrimSpace(raw) == "" || common.UnmarshalJsonStr(raw, &entries) != nil {
		return blocks
	}
	for model, entry := range entries {
		if !entry.Until.After(now) {
			continue
		}
		entry.Model = model
		blocks = append(blocks, entry)
	}
	slices.SortFunc(blocks, func(a, b KeyModelBlock) int { return strings.Compare(a.Model, b.Model) })
	return blocks
}

var keyStatColumns = []string{"channel_id", "state", "state_reason", "active_at", "ended_at", "cooldown_until", "cooldown_count",
	"ramp_pct", "last_min_tokens", "requests", "rate_limited", "errors_total", "input_tokens", "output_tokens",
	"cache_read_tokens", "cache_write_tokens", "list_cost_usd", "last_used_at"}

// keyStatAlignedColumns are read only when the table has them (deploy SQL 02
// adds the first two to an older table, 02e the rest).
var keyStatAlignedColumns = []string{"last_min_requests", "effective_tpm",
	"state_detail", "last_error_at", "last_error_source", "last_error_status", "last_error_message",
	"last_error_request_id", "model_blocks"}

// KeyStatsTableExists reports whether the gateway has created key_stats.
func KeyStatsTableExists() bool {
	return DB.Migrator().HasTable(keyStatsTable)
}

// keyStatSelectColumns is keyStatColumns plus the aligned columns the table has.
func keyStatSelectColumns() ([]string, error) {
	columnTypes, err := DB.Migrator().ColumnTypes(keyStatsTable)
	if err != nil {
		return nil, err
	}
	present := make(map[string]bool, len(columnTypes))
	for _, columnType := range columnTypes {
		present[columnType.Name()] = true
	}
	columns := append([]string(nil), keyStatColumns...)
	for _, column := range keyStatAlignedColumns {
		if present[column] {
			columns = append(columns, column)
		}
	}
	return columns, nil
}

// GetKeyStats returns the key_stats rows of the channels, by channel id.
// Channels without a row, or every channel before the gateway creates the
// table, are simply absent.
func GetKeyStats(channelIDs []int) (map[int]KeyStat, error) {
	stats := make(map[int]KeyStat, len(channelIDs))
	if len(channelIDs) == 0 || !KeyStatsTableExists() {
		return stats, nil
	}
	columns, err := keyStatSelectColumns()
	if err != nil {
		return nil, err
	}
	var rows []KeyStat
	for start := 0; start < len(channelIDs); start += 500 {
		end := min(start+500, len(channelIDs))
		var chunk []KeyStat
		if err := DB.Table(keyStatsTable).Select(columns).Where("channel_id IN ?", channelIDs[start:end]).Scan(&chunk).Error; err != nil {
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
		return PoolStatusRemoved
	}
	if channel.PoolStandby {
		return PoolStatusStandby
	}
	if stat == nil || stat.State == nil {
		return PoolStatusPending
	}
	switch *stat.State {
	case PoolStatusActive, PoolStatusCooling, PoolStatusDead, PoolStatusRemoved:
		return *stat.State
	default:
		return PoolStatusPending
	}
}

// keyStatsTrackedStates are the key_stats states that are not pending.
var keyStatsTrackedStates = []string{PoolStatusActive, PoolStatusCooling, PoolStatusDead, PoolStatusRemoved}

// FilterChannelsByPoolStatus confines a channels query to one pool status the
// way PoolStatusOf decides it.
func FilterChannelsByPoolStatus(query *gorm.DB, status string) *gorm.DB {
	if status == PoolStatusRemoved {
		return query.Where("channels.pool_removed_at > 0")
	}
	query = query.Where("channels.pool_removed_at = 0")
	if status == PoolStatusStandby {
		return query.Where("channels.pool_standby = ?", true)
	}
	query = query.Where("channels.pool_standby = ?", false)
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
// sees them as removed. Keys already removed are left as they are. A
// supplierID of 0 removes supplier channels of any supplier (admins). In the
// same transaction, every fingerprint a removed key held passes to its
// earliest standby key.
func RemoveSupplierChannels(supplierID int, ids []int) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var removed int64
	err := DB.Transaction(func(tx *gorm.DB) error {
		listed := func() *gorm.DB {
			query := tx.Model(&Channel{}).Where("id IN ? AND supplier_id > 0 AND pool_removed_at = 0", ids)
			if supplierID > 0 {
				query = query.Where("supplier_id = ?", supplierID)
			}
			return query
		}
		var held []string
		if err := listed().Where("pool_standby = ? AND key_fingerprint <> ''", false).Pluck("key_fingerprint", &held).Error; err != nil {
			return err
		}
		result := listed().Updates(map[string]any{
			"pool_removed_at": common.GetTimestamp(),
			"status":          common.ChannelStatusManuallyDisabled,
		})
		if result.Error != nil {
			return result.Error
		}
		removed = result.RowsAffected
		for _, fingerprint := range held {
			if err := promoteSupplierStandby(tx, fingerprint); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if removed > 0 {
		refreshCachedSupplierStatus(ids)
		BumpSyncTopic(SyncTopicChannels)
	}
	return removed, nil
}

// The first-come rule of supplier keys. Among listed keys
// (pool_removed_at = 0) a fingerprint has at most one holder
// (pool_standby = false), the first to upload it; a later upload by another
// supplier is kept as standby, which the gateway cannot see, and the earliest
// standby takes over when the holder is removed. A supplier never lists the
// same key twice. The partial unique indexes of installKeyFingerprintIndexes
// back both rules under concurrent writes.

// ErrSupplierKeyUnavailable refuses a key the rule does not admit. Its text
// is the rejection reason vendors see; it never says who holds the key.
var ErrSupplierKeyUnavailable = errors.New("credential_unavailable")

// supplierKeyAttempts bounds the retries after a unique index refused a
// write that a concurrent write made stale.
const supplierKeyAttempts = 3

// placeSupplierKey decides how a supplier may list a fingerprint: refused
// when the supplier already lists it, standby when another supplier holds
// it.
func placeSupplierKey(tx *gorm.DB, supplierID int, fingerprint string) (standby bool, err error) {
	listed := func() *gorm.DB {
		return tx.Model(&Channel{}).Where("key_fingerprint = ? AND supplier_id > 0 AND pool_removed_at = 0", fingerprint)
	}
	var own int64
	if err := listed().Where("supplier_id = ?", supplierID).Count(&own).Error; err != nil {
		return false, err
	}
	if own > 0 {
		return false, ErrSupplierKeyUnavailable
	}
	var holders int64
	if err := listed().Where("pool_standby = ?", false).Count(&holders).Error; err != nil {
		return false, err
	}
	return holders > 0, nil
}

// ListedSupplierKey returns the id and the name of the key the supplier
// lists under the fingerprint; ok is false when it lists none. It tells a
// supplier which of its own keys made an upload a duplicate, so it never
// reads a key of another supplier.
func ListedSupplierKey(supplierID int, fingerprint string) (id int, name string, ok bool, err error) {
	var rows []struct {
		Id   int
		Name string
	}
	err = DB.Model(&Channel{}).Select("id, name").
		Where("key_fingerprint = ? AND supplier_id = ? AND pool_removed_at = 0", fingerprint, supplierID).
		Order("id").Limit(1).Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return 0, "", false, err
	}
	return rows[0].Id, rows[0].Name, true, nil
}

// promoteSupplierStandby makes the earliest standby key of a fingerprint its
// holder when no listed key holds it. The update stamps a new pool_rev, so
// the gateway picks the key up as a new one.
func promoteSupplierStandby(tx *gorm.DB, fingerprint string) error {
	var holders int64
	if err := tx.Model(&Channel{}).Where("key_fingerprint = ? AND supplier_id > 0 AND pool_removed_at = 0 AND pool_standby = ?", fingerprint, false).
		Count(&holders).Error; err != nil {
		return err
	}
	if holders > 0 {
		return nil
	}
	var next []int
	if err := tx.Model(&Channel{}).Where("key_fingerprint = ? AND supplier_id > 0 AND pool_removed_at = 0 AND pool_standby = ?", fingerprint, true).
		Order("id").Limit(1).Pluck("id", &next).Error; err != nil {
		return err
	}
	if len(next) == 0 {
		return nil
	}
	return tx.Model(&Channel{}).Where("id = ? AND pool_standby = ?", next[0], true).Update("pool_standby", false).Error
}

// isUniqueViolation reports whether a write was refused by a unique index.
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505"
	}
	return strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// InsertSupplierChannel inserts one supplier channel under the first-come
// rule and sets its PoolStandby; ErrSupplierKeyUnavailable means the rule
// refused it. The caller bumps the channel sync topic.
func InsertSupplierChannel(channel *Channel) error {
	if channel.SupplierId <= 0 || channel.KeyFingerprint == "" {
		return errors.New("a supplier channel needs a supplier and a key fingerprint")
	}
	var err error
	for range supplierKeyAttempts {
		err = DB.Transaction(func(tx *gorm.DB) error {
			standby, err := placeSupplierKey(tx, channel.SupplierId, channel.KeyFingerprint)
			if err != nil {
				return err
			}
			channel.Id = 0
			channel.PoolStandby = standby
			if err := tx.Create(channel).Error; err != nil {
				return err
			}
			return channel.AddAbilities(tx)
		})
		if !isUniqueViolation(err) {
			break
		}
	}
	if isUniqueViolation(err) {
		channel.Id = 0
		return ErrSupplierKeyUnavailable
	}
	return err
}

// UpdateSupplierChannel writes updates to a listed supplier channel of the
// supplier; gorm.ErrRecordNotFound means it is gone or removed. The key and
// its fingerprint are never in updates: a supplier key cannot be changed in
// place (a new credential is removed and uploaded again), so the first-come
// placement of the channel never changes here.
func UpdateSupplierChannel(id, supplierID int, updates map[string]any) error {
	for _, column := range []string{"key", "key_fingerprint", "pool_standby", "supplier_id", "pool_removed_at"} {
		if _, ok := updates[column]; ok {
			return errors.New("a supplier channel update cannot write " + column)
		}
	}
	result := DB.Model(&Channel{}).Where("id = ? AND supplier_id = ? AND pool_removed_at = 0", id, supplierID).Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// CountSupplierChannelsByPoolStatus counts the channels of scope (a fresh
// channels query each call) by pool status, every status present.
func CountSupplierChannelsByPoolStatus(scope func() *gorm.DB) (map[string]int64, error) {
	counts := make(map[string]int64, len(PoolStatuses))
	for _, status := range PoolStatuses {
		var count int64
		if err := FilterChannelsByPoolStatus(scope(), status).Count(&count).Error; err != nil {
			return nil, err
		}
		counts[status] = count
	}
	return counts, nil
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
