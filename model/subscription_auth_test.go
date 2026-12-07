package model

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSubscriptionGroupTransitionsPreserveAuthVersionAndSessions(t *testing.T) {
	truncateTables(t)
	useUserCacheMiniRedis(t)
	now := time.Now().Unix()
	user := User{
		Username:    "subscription-auth-user",
		Password:    "unused-password-hash",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AuthVersion: 1,
	}
	require.NoError(t, DB.Create(&user).Error)
	require.NoError(t, CreateUserSession(&UserSession{
		SID:             "subscription-auth-session",
		UserID:          user.Id,
		Version:         1,
		UserAuthVersion: 1,
		Status:          UserSessionStatusActive,
		RefreshHash:     "refresh-hash",
		LoginMethod:     "password",
		LastActiveAt:    now,
		ExpiresAt:       now + 3600,
	}))
	require.NoError(t, populateUserCache(user))
	plan := &SubscriptionPlan{
		Title:         "Upgraded",
		DurationUnit:  SubscriptionDurationMonth,
		DurationValue: 1,
		TotalAmount:   100,
		UpgradeGroup:  "pro",
		Enabled:       true,
	}
	require.NoError(t, DB.Create(plan).Error)

	subscription, err := CreateUserSubscriptionFromPlanTx(DB, user.Id, plan, "test")
	require.NoError(t, err)
	require.Equal(t, "default", subscription.PrevUserGroup)
	require.NoError(t, RefreshUserGroupCache(user.Id))

	var updated User
	require.NoError(t, DB.First(&updated, user.Id).Error)
	assert.Equal(t, "pro", updated.Group)
	assert.EqualValues(t, 1, updated.AuthVersion)
	var session UserSession
	require.NoError(t, DB.First(&session, "sid = ?", "subscription-auth-session").Error)
	assert.Equal(t, UserSessionStatusActive, session.Status)
	cached, err := GetUserCache(user.Id)
	require.NoError(t, err)
	assert.Equal(t, "pro", cached.Group)
	assert.EqualValues(t, 1, cached.AuthVersion)

	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		target, err := downgradeUserGroupForSubscriptionTx(tx, subscription, now+1)
		assert.Equal(t, "default", target)
		return err
	}))
	require.NoError(t, RefreshUserGroupCache(user.Id))
	require.NoError(t, DB.First(&updated, user.Id).Error)
	assert.Equal(t, "default", updated.Group)
	assert.EqualValues(t, 1, updated.AuthVersion)
	require.NoError(t, DB.First(&session, "sid = ?", "subscription-auth-session").Error)
	assert.Equal(t, UserSessionStatusActive, session.Status)
	cached, err = GetUserCache(user.Id)
	require.NoError(t, err)
	assert.Equal(t, "default", cached.Group)
}

func TestSubscriptionGroupCacheRefreshFailureDoesNotChangeCommittedResult(t *testing.T) {
	previousDB, previousLogDB := DB, LOG_DB
	previousMainDatabaseType, previousLogDatabaseType := common.MainDatabaseType(), common.LogDatabaseType()
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	DB, LOG_DB = db, db
	require.NoError(t, db.AutoMigrate(&User{}, &SubscriptionPlan{}, &UserSubscription{}))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() {
		DB, LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMainDatabaseType, previousLogDatabaseType)
		_ = sqlDB.Close()
	})

	user := User{
		Username:    "subscription-cache-failure",
		Password:    "unused-password-hash",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AuthVersion: 1,
	}
	require.NoError(t, DB.Create(&user).Error)
	plan := &SubscriptionPlan{
		Title:         "Cache failure plan",
		DurationUnit:  SubscriptionDurationMonth,
		DurationValue: 1,
		TotalAmount:   100,
		UpgradeGroup:  "pro",
		Enabled:       true,
	}
	require.NoError(t, DB.Create(plan).Error)
	InvalidateSubscriptionPlanCache(plan.Id)

	oldRedisEnabled, oldRDB := common.RedisEnabled, common.RDB
	common.RedisEnabled = true
	common.RDB = redis.NewClient(&redis.Options{
		Dialer: func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("forced redis failure")
		},
		MaxRetries: -1,
	})
	t.Cleanup(func() {
		_ = common.RDB.Close()
		common.RedisEnabled, common.RDB = oldRedisEnabled, oldRDB
	})

	message, err := AdminBindSubscription(user.Id, plan.Id, "test")
	require.NoError(t, err)
	require.NotNil(t, message)
	assert.Equal(t, "pro", message.Params["group"])

	var updated User
	require.NoError(t, DB.First(&updated, user.Id).Error)
	assert.Equal(t, "pro", updated.Group)
	assert.EqualValues(t, 1, updated.AuthVersion)
	var subscription UserSubscription
	require.NoError(t, DB.Where("user_id = ?", user.Id).First(&subscription).Error)
	assert.Equal(t, "active", subscription.Status)
}

func TestResolveUserWalletBaselineGroup(t *testing.T) {
	now := GetDBTimestamp()

	tests := []struct {
		name         string
		currentGroup string
		subs         []UserSubscription
		wantBaseline string
		wantUsable   bool
	}{
		{
			name:         "no subscriptions",
			currentGroup: "default",
			wantBaseline: "",
			wantUsable:   false,
		},
		{
			name:         "single active upgraded subscription reverts to prev_user_group",
			currentGroup: "sub_high",
			subs: []UserSubscription{
				{PlanId: 1, Status: "active", StartTime: now - 100, EndTime: now + 3600, UpgradeGroup: "sub_high", PrevUserGroup: "default"},
			},
			wantBaseline: "default",
			wantUsable:   true,
		},
		{
			name:         "renewed active subscription with empty prev_user_group traces back to baseline",
			currentGroup: "sub_high",
			subs: []UserSubscription{
				{PlanId: 1, Status: "expired", StartTime: now - 7200, EndTime: now - 100, UpgradeGroup: "sub_high", PrevUserGroup: "default"},
				{PlanId: 1, Status: "active", StartTime: now - 100, EndTime: now + 3600, UpgradeGroup: "sub_high", PrevUserGroup: ""},
			},
			wantBaseline: "default",
			wantUsable:   true,
		},
		{
			name:         "renewal created before expiry sweep links unswept active predecessor",
			currentGroup: "pro",
			subs: []UserSubscription{
				{PlanId: 1, Status: "active", StartTime: now - 7200, EndTime: now - 10, UpgradeGroup: "pro", PrevUserGroup: "default"},
				{PlanId: 1, Status: "active", StartTime: now - 5, EndTime: now + 3600, UpgradeGroup: "pro", PrevUserGroup: ""},
			},
			wantBaseline: "default",
			wantUsable:   true,
		},
		{
			name:         "same-second transitions pro->enterprise->pro->enterprise preserve pro baseline using ID order",
			currentGroup: "enterprise",
			subs: []UserSubscription{
				{PlanId: 2, Status: "active", StartTime: now - 50, EndTime: now + 3600, UpgradeGroup: "enterprise", PrevUserGroup: "pro"},
				{PlanId: 1, Status: "active", StartTime: now - 50, EndTime: now + 3600, UpgradeGroup: "pro", PrevUserGroup: "enterprise"},
				{PlanId: 2, Status: "active", StartTime: now - 50, EndTime: now + 3600, UpgradeGroup: "enterprise", PrevUserGroup: "pro"},
			},
			wantBaseline: "pro",
			wantUsable:   true,
		},
		{
			name:         "shorter expired upgrade kept active by longer overlapping subscription still reverts to baseline",
			currentGroup: "enterprise",
			subs: []UserSubscription{
				{PlanId: 1, Status: "active", StartTime: now - 7200, EndTime: now + 3600, UpgradeGroup: "pro", PrevUserGroup: "default"},
				{PlanId: 2, Status: "expired", StartTime: now - 3600, EndTime: now - 60, UpgradeGroup: "enterprise", PrevUserGroup: "pro"},
			},
			wantBaseline: "default",
			wantUsable:   true,
		},
		{
			name:         "non-overlapping older expired enterprise row does not override manual group while pro is active",
			currentGroup: "enterprise",
			subs: []UserSubscription{
				{PlanId: 2, Status: "expired", StartTime: now - 20000, EndTime: now - 10000, UpgradeGroup: "enterprise", PrevUserGroup: "default"},
				{PlanId: 1, Status: "active", StartTime: now - 3600, EndTime: now + 3600, UpgradeGroup: "pro", PrevUserGroup: "default"},
			},
			wantBaseline: "",
			wantUsable:   true,
		},
		{
			name:         "chained multi-tier active upgrade traces across overlapping tiers",
			currentGroup: "enterprise",
			subs: []UserSubscription{
				{PlanId: 1, Status: "active", StartTime: now - 200, EndTime: now + 1800, UpgradeGroup: "pro", PrevUserGroup: "vip_custom"},
				{PlanId: 2, Status: "active", StartTime: now - 100, EndTime: now + 3600, UpgradeGroup: "enterprise", PrevUserGroup: "pro"},
			},
			wantBaseline: "vip_custom",
			wantUsable:   true,
		},
		{
			name:         "re-entry cycle A->B->C->B across active subscriptions recovers special baseline A",
			currentGroup: "pro",
			subs: []UserSubscription{
				{PlanId: 1, Status: "active", StartTime: now - 300, EndTime: now + 1800, UpgradeGroup: "pro", PrevUserGroup: "vip_custom"},
				{PlanId: 2, Status: "active", StartTime: now - 200, EndTime: now + 2400, UpgradeGroup: "enterprise", PrevUserGroup: "pro"},
				{PlanId: 1, Status: "active", StartTime: now - 100, EndTime: now + 3600, UpgradeGroup: "pro", PrevUserGroup: "enterprise"},
			},
			wantBaseline: "vip_custom",
			wantUsable:   true,
		},
		{
			name:         "active subscription awaiting expiry sweep still reverts wallet group",
			currentGroup: "sub_high",
			subs: []UserSubscription{
				{PlanId: 1, Status: "active", StartTime: now - 7200, EndTime: now - 15, UpgradeGroup: "sub_high", PrevUserGroup: "default"},
			},
			wantBaseline: "default",
			wantUsable:   false,
		},
		{
			name:         "admin manually assigned group differing from active upgrade_group is untouched",
			currentGroup: "partner",
			subs: []UserSubscription{
				{PlanId: 1, Status: "active", StartTime: now - 100, EndTime: now + 3600, UpgradeGroup: "sub_high", PrevUserGroup: "default"},
			},
			wantBaseline: "",
			wantUsable:   true,
		},
		{
			name:         "native group user with empty prev_user_group is not downgraded by plan downgrade_group",
			currentGroup: "sub_high",
			subs: []UserSubscription{
				{PlanId: 1, Status: "active", StartTime: now - 100, EndTime: now + 3600, UpgradeGroup: "sub_high", PrevUserGroup: "", DowngradeGroup: "default"},
			},
			wantBaseline: "",
			wantUsable:   true,
		},
		{
			name:         "stale expired same-group history does not pollute manual group on new subscription",
			currentGroup: "sub_high",
			subs: []UserSubscription{
				{PlanId: 1, Status: "expired", StartTime: now - 10000, EndTime: now - 5000, UpgradeGroup: "sub_high", PrevUserGroup: "default"},
				{PlanId: 1, Status: "active", StartTime: now - 100, EndTime: now + 3600, UpgradeGroup: "sub_high", PrevUserGroup: ""},
			},
			wantBaseline: "",
			wantUsable:   true,
		},
		{
			name:         "native default user buying default plan then overlapping vip plan reverts to default",
			currentGroup: "vip",
			subs: []UserSubscription{
				{PlanId: 1, Status: "active", StartTime: now - 200, EndTime: now + 1800, UpgradeGroup: "default", PrevUserGroup: ""},
				{PlanId: 2, Status: "active", StartTime: now - 100, EndTime: now + 3600, UpgradeGroup: "vip", PrevUserGroup: "default"},
			},
			wantBaseline: "default",
			wantUsable:   true,
		},
		{
			name:         "corrupt pure 2-cycle returns empty baseline without looping",
			currentGroup: "pro",
			subs: []UserSubscription{
				{PlanId: 1, Status: "active", StartTime: now - 100, EndTime: now + 1800, UpgradeGroup: "basic", PrevUserGroup: "pro"},
				{PlanId: 2, Status: "active", StartTime: now - 80, EndTime: now + 3600, UpgradeGroup: "pro", PrevUserGroup: "basic"},
			},
			wantBaseline: "",
			wantUsable:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			truncateTables(t)
			user := User{Username: "wallet-baseline-user", Password: "unused-password-hash", Status: common.UserStatusEnabled, Group: tc.currentGroup, AuthVersion: 1}
			require.NoError(t, DB.Create(&user).Error)
			for _, sub := range tc.subs {
				sub.UserId = user.Id
				require.NoError(t, DB.Create(&sub).Error)
			}

			got, err := ResolveUserWalletBaselineGroup(user.Id, tc.currentGroup)
			require.NoError(t, err)
			assert.Equal(t, tc.wantBaseline, got)

			hasUsable, stateBaseline, err := GetActiveSubscriptionBillingState(user.Id, tc.currentGroup)
			require.NoError(t, err)
			assert.Equal(t, tc.wantUsable, hasUsable)
			assert.Equal(t, tc.wantBaseline, stateBaseline)
		})
	}
}
