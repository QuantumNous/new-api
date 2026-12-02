package model

import (
	"errors"
	"strconv"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Quota groups. Keys of one cloud account share its quota (Bedrock: TPM and
// RPM per account × region × model, tokens per account × region per day), so
// a supplier puts them in a quota group and the gateway limits the group as
// well as each key. New API owns quota_groups, quota_group_limits and
// channels.quota_group_id; the gateway reads them and writes group_stats,
// which deploy SQL 02b creates (docs/vendor-pool-pg-contract.md). A key with
// quota_group_id 0 is in no group and behaves as before.

const (
	QuotaGroupStatusEnabled  = 1
	QuotaGroupStatusDisabled = 2
)

// QuotaGroupAnyRegion is the region of a group that admits keys of any region.
const QuotaGroupAnyRegion = "*"

// QuotaGroup is one cloud account (in one region, or any) of a supplier.
// The declared limits mean what the channels columns of the same names mean,
// for the group as a whole; 0 means not declared.
type QuotaGroup struct {
	Id         int    `json:"id"`
	SupplierId int    `json:"supplier_id" gorm:"type:bigint;not null;uniqueIndex:uq_quota_groups_supplier_name,priority:1;index"`
	Name       string `json:"name" gorm:"type:varchar(64);not null;uniqueIndex:uq_quota_groups_supplier_name,priority:2"`
	// CloudType is aws, azure, gcp or anthropic, as pool_model_map names it.
	CloudType string `json:"cloud_type" gorm:"type:varchar(16);not null"`
	// Region is the region every key of the group is in; "*" admits any.
	Region string `json:"region" gorm:"type:varchar(64);not null;default:'*'"`
	// AwsApiType is invoke_model or mantle for an AWS group, '' otherwise.
	AwsApiType string `json:"aws_api_type" gorm:"type:varchar(16);not null;default:''"`
	// AccountFingerprint is reserved for a keyed hash of the account; nothing
	// writes it yet and no response carries it.
	AccountFingerprint string `json:"-" gorm:"type:varchar(64);not null;default:'';index"`
	AccountLabel       string `json:"account_label" gorm:"type:varchar(128);not null;default:''"`
	// DeclaredTPM is the default tokens-per-minute ceiling of each model;
	// quota_group_limits overrides it per model.
	DeclaredTPM      int64 `json:"declared_tpm" gorm:"type:bigint;not null;default:0"`
	DeclaredTPMStart int64 `json:"declared_tpm_start" gorm:"type:bigint;not null;default:0"`
	DeclaredRPM      int64 `json:"declared_rpm" gorm:"type:bigint;not null;default:0"`
	// DeclaredTPD is the tokens per day of the group across models, weighted
	// by output_burndown.
	DeclaredTPD   int64   `json:"declared_tpd" gorm:"type:bigint;not null;default:0"`
	DailyUSDLimit float64 `json:"daily_usd_limit" gorm:"type:numeric(18,6);not null;default:0"`
	// Status 2 stops every key of the group at the gateway.
	Status    int   `json:"status" gorm:"type:int;not null;default:1"`
	CreatedAt int64 `json:"created_at" gorm:"type:bigint;autoCreateTime"`
	UpdatedAt int64 `json:"updated_at" gorm:"type:bigint;autoUpdateTime"`
}

func (QuotaGroup) TableName() string {
	return "quota_groups"
}

// QuotaGroupLimit overrides the per-minute limits of a group for one model.
type QuotaGroupLimit struct {
	GroupId     int    `json:"-" gorm:"primaryKey;autoIncrement:false"`
	Model       string `json:"model" gorm:"primaryKey;type:varchar(255)"`
	DeclaredTPM int64  `json:"declared_tpm" gorm:"type:bigint;not null;default:0"`
	DeclaredRPM int64  `json:"declared_rpm" gorm:"type:bigint;not null;default:0"`
}

func (QuotaGroupLimit) TableName() string {
	return "quota_group_limits"
}

var (
	// ErrQuotaGroupNotEmpty refuses to delete a group that still has a key.
	ErrQuotaGroupNotEmpty = errors.New("quota_group_not_empty: the group still has keys that are not removed; move them out or remove them first")
	// ErrQuotaGroupNameTaken refuses a second group of one name in a supplier.
	ErrQuotaGroupNameTaken = errors.New("quota group name already exists for this supplier")
)

// quotaGroupScope is the groups of a supplier; supplierID 0 means any (admins).
func quotaGroupScope(db *gorm.DB, supplierID int) *gorm.DB {
	query := db.Model(&QuotaGroup{})
	if supplierID > 0 {
		query = query.Where("supplier_id = ?", supplierID)
	}
	return query
}

// GetQuotaGroup returns the group of the supplier (any when supplierID is 0);
// gorm.ErrRecordNotFound when there is none.
func GetQuotaGroup(id, supplierID int) (*QuotaGroup, error) {
	var group QuotaGroup
	if err := quotaGroupScope(DB, supplierID).First(&group, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &group, nil
}

// ListQuotaGroups returns the groups of the supplier (every group when 0) by id.
func ListQuotaGroups(supplierID int) ([]QuotaGroup, error) {
	groups := make([]QuotaGroup, 0)
	err := quotaGroupScope(DB, supplierID).Order("id").Find(&groups).Error
	return groups, err
}

// GetQuotaGroupsByIDs returns the groups among ids, by id.
func GetQuotaGroupsByIDs(ids []int) (map[int]QuotaGroup, error) {
	groups := make(map[int]QuotaGroup, len(ids))
	if len(ids) == 0 {
		return groups, nil
	}
	var rows []QuotaGroup
	if err := DB.Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		groups[row.Id] = row
	}
	return groups, nil
}

// GetQuotaGroupLimits returns the per-model limits of the groups, by group id,
// ordered by model.
func GetQuotaGroupLimits(ids []int) (map[int][]QuotaGroupLimit, error) {
	limits := make(map[int][]QuotaGroupLimit, len(ids))
	if len(ids) == 0 {
		return limits, nil
	}
	var rows []QuotaGroupLimit
	if err := DB.Where("group_id IN ?", ids).Order("group_id, model").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		limits[row.GroupId] = append(limits[row.GroupId], row)
	}
	return limits, nil
}

// QuotaGroupKeyTotals is what the listed keys of a group add up to.
type QuotaGroupKeyTotals struct {
	GroupId     int
	KeyCount    int64
	DeclaredTPM int64
}

// GetQuotaGroupKeyTotals counts the listed keys (pool_removed_at = 0, standby
// included) of the groups and sums their declared_tpm, by group id.
func GetQuotaGroupKeyTotals(ids []int) (map[int]QuotaGroupKeyTotals, error) {
	totals := make(map[int]QuotaGroupKeyTotals, len(ids))
	if len(ids) == 0 {
		return totals, nil
	}
	var rows []QuotaGroupKeyTotals
	if err := DB.Model(&Channel{}).
		Select("quota_group_id AS group_id, COUNT(*) AS key_count, COALESCE(SUM(declared_tpm), 0) AS declared_tpm").
		Where("quota_group_id IN ? AND supplier_id > 0 AND pool_removed_at = 0", ids).
		Group("quota_group_id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		totals[row.GroupId] = row
	}
	return totals, nil
}

// QuotaGroupUsage is key_stats summed over every key of a group, removed
// keys included: the cumulative counters the gateway writes per key.
type QuotaGroupUsage struct {
	GroupId          int     `json:"-"`
	Requests         int64   `json:"requests_total"`
	RateLimited      int64   `json:"rate_limited_total"`
	ErrorsTotal      int64   `json:"errors_total"`
	InputTokens      int64   `json:"input_tokens_total"`
	OutputTokens     int64   `json:"output_tokens_total"`
	CacheReadTokens  int64   `json:"cache_read_tokens_total"`
	CacheWriteTokens int64   `json:"cache_write_tokens_total"`
	ListCostUsd      float64 `json:"usd_total"`
}

// GetQuotaGroupUsage sums key_stats by group id; empty before the gateway
// creates key_stats.
func GetQuotaGroupUsage(ids []int) (map[int]QuotaGroupUsage, error) {
	usage := make(map[int]QuotaGroupUsage, len(ids))
	if len(ids) == 0 || !KeyStatsTableExists() {
		return usage, nil
	}
	var rows []QuotaGroupUsage
	if err := DB.Table(keyStatsTable+" AS k").
		Select(`c.quota_group_id AS group_id,
			COALESCE(SUM(k.requests), 0) AS requests, COALESCE(SUM(k.rate_limited), 0) AS rate_limited,
			COALESCE(SUM(k.errors_total), 0) AS errors_total, COALESCE(SUM(k.input_tokens), 0) AS input_tokens,
			COALESCE(SUM(k.output_tokens), 0) AS output_tokens, COALESCE(SUM(k.cache_read_tokens), 0) AS cache_read_tokens,
			COALESCE(SUM(k.cache_write_tokens), 0) AS cache_write_tokens, COALESCE(SUM(k.list_cost_usd), 0) AS list_cost_usd`).
		Joins("JOIN channels c ON c.id = k.channel_id").
		Where("c.quota_group_id IN ? AND c.supplier_id > 0", ids).
		Group("c.quota_group_id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		usage[row.GroupId] = row
	}
	return usage, nil
}

// groupStatsTable is written by the gateway; New API only reads it (and
// deletes the rows of a deleted group) and never migrates it.
const groupStatsTable = "group_stats"

// GroupStatAllModels is the model of a group_stats row about the whole group
// (the daily quota, the group state).
const GroupStatAllModels = "*"

// GroupStat is one group_stats row: what the gateway reports of a group,
// for one model ("*" = the whole group) and one endpoint (rt or mantle).
type GroupStat struct {
	GroupId            int        `gorm:"column:group_id"`
	Model              string     `gorm:"column:model"`
	Ep                 string     `gorm:"column:ep"`
	State              *string    `gorm:"column:state"`
	StateReason        *string    `gorm:"column:state_reason"`
	StateSince         *time.Time `gorm:"column:state_since"`
	CooldownUntil      *time.Time `gorm:"column:cooldown_until"`
	CooldownCount      *int64     `gorm:"column:cooldown_count"`
	RampPct            *int64     `gorm:"column:ramp_pct"`
	EffectiveTPM       *int64     `gorm:"column:effective_tpm"`
	LastMinTokens      *int64     `gorm:"column:last_min_tokens"`
	LastMinRequests    *int64     `gorm:"column:last_min_requests"`
	LastMinRateLimited *int64     `gorm:"column:last_min_rate_limited"`
	LastMinErrors      *int64     `gorm:"column:last_min_errors"`
	DayTokens          *int64     `gorm:"column:day_tokens"`
	DayUsd             *float64   `gorm:"column:day_usd"`
	AtMs               *int64     `gorm:"column:at_ms"`
	UpdatedAt          *time.Time `gorm:"column:updated_at"`
}

// GroupStatsTableExists reports whether deploy SQL 02b has created group_stats.
func GroupStatsTableExists() bool {
	return DB.Migrator().HasTable(groupStatsTable)
}

// GetGroupStats returns the group_stats rows of the groups, by group id,
// ordered by model and ep; empty before group_stats exists.
func GetGroupStats(ids []int) (map[int][]GroupStat, error) {
	stats := make(map[int][]GroupStat, len(ids))
	if len(ids) == 0 || !GroupStatsTableExists() {
		return stats, nil
	}
	var rows []GroupStat
	if err := DB.Table(groupStatsTable).Where("group_id IN ?", ids).Order("group_id, model, ep").Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		stats[row.GroupId] = append(stats[row.GroupId], row)
	}
	return stats, nil
}

// lockQuotaGroup reads the group of the supplier (any when 0) inside tx,
// locked against a concurrent delete or key assignment on PostgreSQL
// (SQLite serializes writers anyway).
func lockQuotaGroup(tx *gorm.DB, id, supplierID int) (*QuotaGroup, error) {
	var group QuotaGroup
	if err := quotaGroupScope(tx, supplierID).Clauses(clause.Locking{Strength: "UPDATE"}).First(&group, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &group, nil
}

// isQuotaGroupNameTaken reports whether another group of the supplier has the name.
func isQuotaGroupNameTaken(tx *gorm.DB, supplierID int, name string, exceptID int) (bool, error) {
	var count int64
	err := tx.Model(&QuotaGroup{}).Where("supplier_id = ? AND name = ? AND id <> ?", supplierID, name, exceptID).Count(&count).Error
	return count > 0, err
}

func replaceQuotaGroupLimits(tx *gorm.DB, groupID int, limits []QuotaGroupLimit) error {
	if err := tx.Where("group_id = ?", groupID).Delete(&QuotaGroupLimit{}).Error; err != nil {
		return err
	}
	if len(limits) == 0 {
		return nil
	}
	rows := make([]QuotaGroupLimit, len(limits))
	for i, limit := range limits {
		limit.GroupId = groupID
		rows[i] = limit
	}
	return tx.Create(&rows).Error
}

// CreateQuotaGroup inserts the group with its per-model limits.
func CreateQuotaGroup(group *QuotaGroup, limits []QuotaGroupLimit) error {
	err := DB.Transaction(func(tx *gorm.DB) error {
		taken, err := isQuotaGroupNameTaken(tx, group.SupplierId, group.Name, 0)
		if err != nil {
			return err
		}
		if taken {
			return ErrQuotaGroupNameTaken
		}
		group.Id = 0
		if err := tx.Create(group).Error; err != nil {
			return err
		}
		return replaceQuotaGroupLimits(tx, group.Id, limits)
	})
	if isUniqueViolation(err) {
		return ErrQuotaGroupNameTaken
	}
	return err
}

// QuotaGroupUpdate is one edit of a group. Updates are columns to write; a
// non-nil Limits replaces every per-model limit. Check runs on the locked
// group with the count of its listed keys before anything is written.
type QuotaGroupUpdate struct {
	Updates map[string]any
	Limits  *[]QuotaGroupLimit
	Check   func(group *QuotaGroup, listedKeys int64) error
}

// UpdateQuotaGroup edits the group of the supplier (any when 0);
// gorm.ErrRecordNotFound when there is none.
func UpdateQuotaGroup(id, supplierID int, update QuotaGroupUpdate) error {
	err := DB.Transaction(func(tx *gorm.DB) error {
		group, err := lockQuotaGroup(tx, id, supplierID)
		if err != nil {
			return err
		}
		if update.Check != nil {
			listed, err := countListedGroupKeys(tx, id)
			if err != nil {
				return err
			}
			if err := update.Check(group, listed); err != nil {
				return err
			}
		}
		if name, ok := update.Updates["name"].(string); ok {
			taken, err := isQuotaGroupNameTaken(tx, group.SupplierId, name, id)
			if err != nil {
				return err
			}
			if taken {
				return ErrQuotaGroupNameTaken
			}
		}
		if len(update.Updates) > 0 {
			if err := tx.Model(&QuotaGroup{}).Where("id = ?", id).Updates(update.Updates).Error; err != nil {
				return err
			}
		}
		if update.Limits != nil {
			return replaceQuotaGroupLimits(tx, id, *update.Limits)
		}
		return nil
	})
	if isUniqueViolation(err) {
		return ErrQuotaGroupNameTaken
	}
	return err
}

// countListedGroupKeys counts the keys of the group still in the pool.
func countListedGroupKeys(tx *gorm.DB, groupID int) (int64, error) {
	var count int64
	err := tx.Model(&Channel{}).Where("quota_group_id = ? AND supplier_id > 0 AND pool_removed_at = 0", groupID).Count(&count).Error
	return count, err
}

// DeleteQuotaGroup deletes the group of the supplier (any when 0) with its
// limits and group_stats rows. A group with a listed key is refused
// (ErrQuotaGroupNotEmpty); removed keys keep their quota_group_id as history.
func DeleteQuotaGroup(id, supplierID int) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		if _, err := lockQuotaGroup(tx, id, supplierID); err != nil {
			return err
		}
		listed, err := countListedGroupKeys(tx, id)
		if err != nil {
			return err
		}
		if listed > 0 {
			return ErrQuotaGroupNotEmpty
		}
		if err := tx.Where("group_id = ?", id).Delete(&QuotaGroupLimit{}).Error; err != nil {
			return err
		}
		if err := tx.Delete(&QuotaGroup{}, "id = ?", id).Error; err != nil {
			return err
		}
		if tx.Migrator().HasTable(groupStatsTable) {
			return tx.Exec("DELETE FROM "+groupStatsTable+" WHERE group_id = ?", id).Error
		}
		return nil
	})
}

// QuotaGroupKeyCheck checks, on the locked group, the keys a request adds
// to it (listed keys of the group's supplier among the ids, key column
// omitted) before anything is written.
type QuotaGroupKeyCheck func(group *QuotaGroup, adding []Channel) error

// ErrQuotaGroupKeyNotFound names a key of an assignment that is not a listed
// key of the group's supplier, or (to remove) not in the group.
type ErrQuotaGroupKeyNotFound struct {
	ChannelID int
	Removing  bool
}

func (e ErrQuotaGroupKeyNotFound) Error() string {
	if e.Removing {
		return "quota_group_mismatch: key " + strconv.Itoa(e.ChannelID) + " is not a listed key of this group"
	}
	return "quota_group_mismatch: key " + strconv.Itoa(e.ChannelID) + " is not a listed key of the group's supplier"
}

// AssignQuotaGroupKeys puts the keys of add into the group of the supplier
// (any when 0) and takes the keys of remove out of it, all or nothing. Every
// id of add must be a listed key of the group's supplier and pass check;
// every id of remove a listed key of the group. It returns how many keys
// each list changed.
func AssignQuotaGroupKeys(id, supplierID int, add, remove []int, check QuotaGroupKeyCheck) (added, removed int64, err error) {
	err = DB.Transaction(func(tx *gorm.DB) error {
		group, err := lockQuotaGroup(tx, id, supplierID)
		if err != nil {
			return err
		}
		listed := func() *gorm.DB {
			return tx.Model(&Channel{}).Where("supplier_id = ? AND pool_removed_at = 0", group.SupplierId)
		}
		var adding []Channel
		if len(add) > 0 {
			if err := listed().Omit("key").Where("id IN ?", add).Find(&adding).Error; err != nil {
				return err
			}
			if missing := missingChannelID(add, adding); missing > 0 {
				return ErrQuotaGroupKeyNotFound{ChannelID: missing}
			}
			if check != nil {
				if err := check(group, adding); err != nil {
					return err
				}
			}
		}
		var removing []Channel
		if len(remove) > 0 {
			if err := listed().Select("id").Where("id IN ? AND quota_group_id = ?", remove, id).Find(&removing).Error; err != nil {
				return err
			}
			if missing := missingChannelID(remove, removing); missing > 0 {
				return ErrQuotaGroupKeyNotFound{ChannelID: missing, Removing: true}
			}
		}
		if len(add) > 0 {
			result := listed().Where("id IN ? AND quota_group_id <> ?", add, id).Update("quota_group_id", id)
			if result.Error != nil {
				return result.Error
			}
			added = result.RowsAffected
		}
		if len(remove) > 0 {
			result := listed().Where("id IN ? AND quota_group_id = ?", remove, id).Update("quota_group_id", 0)
			if result.Error != nil {
				return result.Error
			}
			removed = result.RowsAffected
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	if added+removed > 0 {
		BumpSyncTopic(SyncTopicChannels)
	}
	return added, removed, nil
}

// missingChannelID returns the first id without a channel among found, or 0.
func missingChannelID(ids []int, found []Channel) int {
	present := make(map[int]bool, len(found))
	for _, channel := range found {
		present[channel.Id] = true
	}
	for _, id := range ids {
		if !present[id] {
			return id
		}
	}
	return 0
}
