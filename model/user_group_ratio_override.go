package model

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// UserGroupRatioOverride stores a per-user override for a billing group.
// The composite primary key deliberately keeps the override scoped to both
// the user and the billing group rather than creating a global user ratio.
type UserGroupRatioOverride struct {
	UserID       int     `json:"user_id" gorm:"column:user_id;primaryKey"`
	BillingGroup string  `json:"billing_group" gorm:"column:billing_group;primaryKey;size:64;index:idx_user_group_ratio_override_billing_group"`
	Ratio        float64 `json:"ratio" gorm:"type:decimal(10,4);not null"`
	CreatedAt    int64   `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt    int64   `json:"updated_at" gorm:"autoUpdateTime"`
}

type userGroupRatioOverrideCacheEntry struct {
	ratio     float64
	exists    bool
	expiresAt time.Time
}

var userGroupRatioOverrideCache = struct {
	sync.RWMutex
	entries map[string]userGroupRatioOverrideCacheEntry
}{entries: make(map[string]userGroupRatioOverrideCacheEntry)}

const userGroupRatioOverrideCacheTTL = 30 * time.Second

func userGroupRatioOverrideCacheKey(userID int, billingGroup string) string {
	return strings.TrimSpace(billingGroup) + ":" + strconv.Itoa(userID)
}

func invalidateUserGroupRatioOverrideCache(userID int, billingGroup string) {
	key := userGroupRatioOverrideCacheKey(userID, billingGroup)
	userGroupRatioOverrideCache.Lock()
	delete(userGroupRatioOverrideCache.entries, key)
	userGroupRatioOverrideCache.Unlock()
}

func invalidateUserGroupRatioOverrideGroupCache(billingGroup string) {
	billingGroup = strings.TrimSpace(billingGroup)
	userGroupRatioOverrideCache.Lock()
	for key := range userGroupRatioOverrideCache.entries {
		if strings.HasPrefix(key, billingGroup+":") {
			delete(userGroupRatioOverrideCache.entries, key)
		}
	}
	userGroupRatioOverrideCache.Unlock()
}

// GetUserGroupRatioOverride returns the override and whether it exists. A
// negative cache entry is retained briefly so users without an override do
// not cause a database query on every request.
func GetUserGroupRatioOverride(userID int, billingGroup string) (float64, bool, error) {
	billingGroup = strings.TrimSpace(billingGroup)
	if userID <= 0 || billingGroup == "" {
		return 0, false, nil
	}
	if DB == nil {
		return 0, false, nil
	}
	key := userGroupRatioOverrideCacheKey(userID, billingGroup)
	now := time.Now()
	userGroupRatioOverrideCache.RLock()
	entry, ok := userGroupRatioOverrideCache.entries[key]
	userGroupRatioOverrideCache.RUnlock()
	if ok && now.Before(entry.expiresAt) {
		return entry.ratio, entry.exists, nil
	}

	var override UserGroupRatioOverride
	err := DB.Where("user_id = ? AND billing_group = ?", userID, billingGroup).First(&override).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			userGroupRatioOverrideCache.Lock()
			userGroupRatioOverrideCache.entries[key] = userGroupRatioOverrideCacheEntry{expiresAt: now.Add(userGroupRatioOverrideCacheTTL)}
			userGroupRatioOverrideCache.Unlock()
			return 0, false, nil
		}
		return 0, false, err
	}

	userGroupRatioOverrideCache.Lock()
	userGroupRatioOverrideCache.entries[key] = userGroupRatioOverrideCacheEntry{
		ratio:     override.Ratio,
		exists:    true,
		expiresAt: now.Add(userGroupRatioOverrideCacheTTL),
	}
	userGroupRatioOverrideCache.Unlock()
	return override.Ratio, true, nil
}

func ListUserGroupRatioOverrides(billingGroup string) ([]UserGroupRatioOverride, error) {
	var overrides []UserGroupRatioOverride
	err := DB.Where("billing_group = ?", strings.TrimSpace(billingGroup)).Order("user_id ASC").Find(&overrides).Error
	return overrides, err
}

func ReplaceUserGroupRatioOverrides(billingGroup string, overrides []UserGroupRatioOverride) error {
	billingGroup = strings.TrimSpace(billingGroup)
	if billingGroup == "" {
		return errors.New("billing group is required")
	}
	tx := DB.Begin()
	if tx.Error != nil {
		return tx.Error
	}
	if err := tx.Where("billing_group = ?", billingGroup).Delete(&UserGroupRatioOverride{}).Error; err != nil {
		tx.Rollback()
		return err
	}
	if len(overrides) > 0 {
		for i := range overrides {
			overrides[i].BillingGroup = billingGroup
		}
		if err := tx.Create(&overrides).Error; err != nil {
			tx.Rollback()
			return err
		}
	}
	if err := tx.Commit().Error; err != nil {
		return err
	}
	invalidateUserGroupRatioOverrideGroupCache(billingGroup)
	return nil
}

// migrateUserGroupRatioOverrides moves per-user ratios from one billing group
// name to another. Rows already stored under the destination are leftovers
// from an earlier deletion of that name, so they are removed before the move.
func migrateUserGroupRatioOverrides(tx *gorm.DB, from, to string) error {
	from = strings.TrimSpace(from)
	to = strings.TrimSpace(to)
	if from == "" || to == "" || from == to || tx == nil {
		return nil
	}
	var moving []UserGroupRatioOverride
	if err := tx.Where("billing_group = ?", from).Find(&moving).Error; err != nil {
		return err
	}
	if err := tx.Where("billing_group = ?", to).Delete(&UserGroupRatioOverride{}).Error; err != nil {
		return err
	}
	if len(moving) == 0 {
		return nil
	}
	userIDs := make([]int, len(moving))
	moved := make([]UserGroupRatioOverride, len(moving))
	for i, row := range moving {
		userIDs[i] = row.UserID
		moved[i] = UserGroupRatioOverride{UserID: row.UserID, BillingGroup: to, Ratio: row.Ratio}
	}
	if err := tx.Where("billing_group = ? AND user_id IN ?", from, userIDs).Delete(&UserGroupRatioOverride{}).Error; err != nil {
		return err
	}
	return tx.Create(&moved).Error
}

func DeleteUserGroupRatioOverride(userID int, billingGroup string) error {
	err := DB.Where("user_id = ? AND billing_group = ?", userID, strings.TrimSpace(billingGroup)).Delete(&UserGroupRatioOverride{}).Error
	if err == nil {
		invalidateUserGroupRatioOverrideCache(userID, billingGroup)
	}
	return err
}

// DeleteUserGroupRatioOverridesForGroups removes all per-user overrides that
// belong to billing groups which were deleted from the group pricing map.
// Overrides are intentionally scoped to the group name, so retaining them
// would make a future group with the same name inherit stale pricing rules.
func DeleteUserGroupRatioOverridesForGroups(tx *gorm.DB, billingGroups []string) error {
	groups := uniqueBillingGroups(billingGroups)
	if len(groups) == 0 || tx == nil {
		return nil
	}
	return tx.Where("billing_group IN ?", groups).Delete(&UserGroupRatioOverride{}).Error
}

func invalidateUserGroupRatioOverrideGroups(groups []string) {
	for _, group := range uniqueBillingGroups(groups) {
		invalidateUserGroupRatioOverrideGroupCache(group)
	}
}

func uniqueBillingGroups(billingGroups []string) []string {
	groups := make([]string, 0, len(billingGroups))
	seen := make(map[string]struct{}, len(billingGroups))
	for _, group := range billingGroups {
		group = strings.TrimSpace(group)
		if group == "" {
			continue
		}
		if _, ok := seen[group]; ok {
			continue
		}
		seen[group] = struct{}{}
		groups = append(groups, group)
	}
	return groups
}

// ensureUserGroupRatioOverrideTableSQLite creates or patches the override
// table without AutoMigrate. The composite primary key plus decimal(10,4)
// makes glebarez/sqlite's DDL parser fail while rebuilding the table.
func ensureUserGroupRatioOverrideTableSQLite() error {
	if !common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		return nil
	}
	tableName := "user_group_ratio_overrides"
	if !DB.Migrator().HasTable(tableName) {
		createSQL := "CREATE TABLE `" + tableName + "` (" +
			"`user_id` integer NOT NULL," +
			"`billing_group` varchar(64) NOT NULL," +
			"`ratio` decimal(10,4) NOT NULL," +
			"`created_at` integer," +
			"`updated_at` integer," +
			"PRIMARY KEY (`user_id`, `billing_group`)" +
			")"
		if err := DB.Exec(createSQL).Error; err != nil {
			return err
		}
	} else {
		var cols []struct {
			Name string `gorm:"column:name"`
		}
		if err := DB.Raw("PRAGMA table_info(`" + tableName + "`)").Scan(&cols).Error; err != nil {
			return err
		}
		existing := make(map[string]struct{}, len(cols))
		for _, c := range cols {
			existing[c.Name] = struct{}{}
		}
		required := []sqliteColumnDef{
			{Name: "user_id", DDL: "`user_id` integer NOT NULL DEFAULT 0"},
			{Name: "billing_group", DDL: "`billing_group` varchar(64) NOT NULL DEFAULT ''"},
			{Name: "ratio", DDL: "`ratio` decimal(10,4) NOT NULL DEFAULT 0"},
			{Name: "created_at", DDL: "`created_at` integer"},
			{Name: "updated_at", DDL: "`updated_at` integer"},
		}
		for _, col := range required {
			if _, ok := existing[col.Name]; ok {
				continue
			}
			if err := DB.Exec("ALTER TABLE `" + tableName + "` ADD COLUMN " + col.DDL).Error; err != nil {
				return err
			}
		}
	}
	indexSQL := "CREATE INDEX IF NOT EXISTS `idx_user_group_ratio_override_billing_group` ON `" + tableName + "` (`billing_group`)"
	return DB.Exec(indexSQL).Error
}
