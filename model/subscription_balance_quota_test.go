package model

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupSubscriptionBalanceTestDB(t *testing.T) {
	t.Helper()
	previousDB, previousLogDB := DB, LOG_DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	DB, LOG_DB = db, db
	require.NoError(t, db.AutoMigrate(
		&User{},
		&SubscriptionPlan{},
		&UserSubscription{},
		&SubscriptionOrder{},
		&Log{},
	))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() {
		DB, LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMainType, previousLogType)
		_ = PurgeSubscriptionPlanCache()
		_ = sqlDB.Close()
	})
}

func seedBalanceTestUser(t *testing.T, quota int) User {
	t.Helper()
	user := User{
		Username:    "balance-user-" + common.GetRandomString(6),
		Password:    "unused-password-hash",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AuthVersion: 1,
		Quota:       quota,
		AffCode:     "balance-aff-" + common.GetRandomString(8),
	}
	require.NoError(t, DB.Create(&user).Error)
	require.NoError(t, populateUserCache(user))
	return user
}

func seedBalanceTestPlan(t *testing.T, title string, priceAmount float64, maxPurchasePerUser int) *SubscriptionPlan {
	t.Helper()
	plan := &SubscriptionPlan{
		Title:              title,
		DurationUnit:       SubscriptionDurationMonth,
		DurationValue:      1,
		TotalAmount:        100000,
		PriceAmount:        priceAmount,
		Enabled:            true,
		MaxPurchasePerUser: maxPurchasePerUser,
	}
	require.NoError(t, DB.Create(plan).Error)
	InvalidateSubscriptionPlanCache(plan.Id)
	return plan
}

func TestPurchaseSubscriptionWithBalanceUsesCacheAuthoritativeQuota(t *testing.T) {
	setupSubscriptionBalanceTestDB(t)
	useUserCacheMiniRedis(t)
	resetBatchUpdateTestState(t)
	common.BatchUpdateEnabled = true

	user := seedBalanceTestUser(t, 1000)
	// Spend 600 through the relay path: the cached quota drops to 400 while
	// the DB row stays at 1000 until the batch update flushes.
	reserved, err := TryReserveUserQuota(user.Id, 600)
	require.NoError(t, err)
	require.True(t, reserved)

	cachedQuota, err := getUserQuotaCache(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 400, cachedQuota)
	var stored User
	require.NoError(t, DB.Select("quota").First(&stored, user.Id).Error)
	assert.Equal(t, 1000, stored.Quota)

	expensivePlan := seedBalanceTestPlan(t, "Expensive", 0.0016, 0) // 800 quota
	err = PurchaseSubscriptionWithBalance(user.Id, expensivePlan.Id)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Insufficient balance")

	cachedQuota, err = getUserQuotaCache(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 400, cachedQuota)
	var subscriptionCount int64
	require.NoError(t, DB.Model(&UserSubscription{}).Where("user_id = ?", user.Id).Count(&subscriptionCount).Error)
	assert.Zero(t, subscriptionCount)
	var orderCount int64
	require.NoError(t, DB.Model(&SubscriptionOrder{}).Where("user_id = ?", user.Id).Count(&orderCount).Error)
	assert.Zero(t, orderCount)

	cheapPlan := seedBalanceTestPlan(t, "Cheap", 0.0008, 0) // 400 quota
	require.NoError(t, PurchaseSubscriptionWithBalance(user.Id, cheapPlan.Id))

	cachedQuota, err = getUserQuotaCache(user.Id)
	require.NoError(t, err)
	assert.Zero(t, cachedQuota)
	assert.Equal(t, -1000, pendingBatchUpdateDelta(BatchUpdateTypeUserQuota, user.Id))
	require.NoError(t, DB.Where("user_id = ?", user.Id).First(&UserSubscription{}).Error)
	require.NoError(t, DB.Where("user_id = ?", user.Id).First(&SubscriptionOrder{}).Error)
}

func TestPurchaseSubscriptionWithBalanceDeductsQuotaOnce(t *testing.T) {
	setupSubscriptionBalanceTestDB(t)
	useUserCacheMiniRedis(t)
	resetBatchUpdateTestState(t)

	user := seedBalanceTestUser(t, 1000)
	plan := seedBalanceTestPlan(t, "Plan", 0.0016, 0) // 800 quota
	require.NoError(t, PurchaseSubscriptionWithBalance(user.Id, plan.Id))

	cachedQuota, err := getUserQuotaCache(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 200, cachedQuota)
	var stored User
	require.NoError(t, DB.Select("quota").First(&stored, user.Id).Error)
	assert.Equal(t, 200, stored.Quota)
	assert.Zero(t, pendingBatchUpdateDelta(BatchUpdateTypeUserQuota, user.Id))
}

func TestPurchaseSubscriptionWithBalanceRefundsReservationWhenCreationFails(t *testing.T) {
	setupSubscriptionBalanceTestDB(t)
	useUserCacheMiniRedis(t)
	resetBatchUpdateTestState(t)
	common.BatchUpdateEnabled = true

	user := seedBalanceTestUser(t, 1000)
	plan := seedBalanceTestPlan(t, "Limited", 0.0016, 1) // 800 quota, one purchase only
	require.NoError(t, DB.Create(&UserSubscription{
		UserId:      user.Id,
		PlanId:      plan.Id,
		AmountTotal: 1,
		Status:      "expired",
	}).Error)

	err := PurchaseSubscriptionWithBalance(user.Id, plan.Id)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Purchase limit")

	cachedQuota, err := getUserQuotaCache(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 1000, cachedQuota)
	var stored User
	require.NoError(t, DB.Select("quota").First(&stored, user.Id).Error)
	assert.Equal(t, 1000, stored.Quota)
	assert.Zero(t, pendingBatchUpdateDelta(BatchUpdateTypeUserQuota, user.Id))
	var subscriptionCount int64
	require.NoError(t, DB.Model(&UserSubscription{}).Where("user_id = ?", user.Id).Count(&subscriptionCount).Error)
	assert.EqualValues(t, 1, subscriptionCount)
}
