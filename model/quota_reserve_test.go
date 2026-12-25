package model

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"math"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func createReserveTestUser(t *testing.T, quota int) User {
	t.Helper()
	user := User{
		Username:    "reserve-user-" + common.GetRandomString(6),
		Password:    "unused-password-hash",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AuthVersion: 1,
		Quota:       quota,
		AffCode:     "reserve-aff-" + common.GetRandomString(8),
	}
	require.NoError(t, DB.Create(&user).Error)
	return user
}

func createReserveTestToken(t *testing.T, remainQuota int) Token {
	t.Helper()
	token := Token{
		UserId:      1,
		Key:         "reserve-token-" + common.GetRandomString(8),
		Name:        "reserve-test",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: remainQuota,
	}
	require.NoError(t, token.Insert())
	return token
}

func getUserQuotaFromDB(t *testing.T, id int) int {
	t.Helper()
	var user User
	require.NoError(t, DB.Select("quota").First(&user, id).Error)
	return user.Quota
}

func getTokenFromDB(t *testing.T, id int) Token {
	t.Helper()
	var token Token
	require.NoError(t, DB.First(&token, id).Error)
	return token
}

func batchUpdate() error { return errors.Join(flushBatch(context.Background())) }

func resetBatchUpdateTestState(t *testing.T) {
	t.Helper()
	enabled := common.BatchUpdateEnabled
	reset := func(batch bool) {
		batchUpdateMu.Lock()
		defer batchUpdateMu.Unlock()
		common.BatchUpdateEnabled = batch
		batchUpdateStores = make(map[batchRow]batchDelta)
		writingBatch = nil
	}
	reset(false)
	t.Cleanup(func() { reset(enabled) })
}

func TestTryReserveQuotaWithoutRedis(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)

	user := createReserveTestUser(t, 100)
	reserved, err := TryReserveUserQuota(user.Id, 60)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.Equal(t, 40, getUserQuotaFromDB(t, user.Id))

	reserved, err = TryReserveUserQuota(user.Id, 41)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 40, getUserQuotaFromDB(t, user.Id))

	token := createReserveTestToken(t, 80)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 25, false)
	require.NoError(t, err)
	assert.True(t, reserved)
	reloaded := getTokenFromDB(t, token.Id)
	assert.Equal(t, 55, reloaded.RemainQuota)
	assert.Equal(t, 25, reloaded.UsedQuota)

	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 56, false)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 55, getTokenFromDB(t, token.Id).RemainQuota)
}

func TestRedisBatchReserveNeverFallsBackToStaleDatabaseBalance(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)
	common.BatchUpdateEnabled = true

	user := createReserveTestUser(t, 10)
	reserved, err := TryReserveUserQuota(user.Id, 8)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.Equal(t, 10, getUserQuotaFromDB(t, user.Id), "batch delta is not flushed yet")

	reserved, err = TryReserveUserQuota(user.Id, 3)
	require.NoError(t, err)
	assert.False(t, reserved, "stale DB balance must not authorize a second spend")
	cachedUser, err := GetUserCache(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 2, cachedUser.Quota)

	token := createReserveTestToken(t, 9)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 7, false)
	require.NoError(t, err)
	assert.True(t, reserved)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 3, false)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 9, getTokenFromDB(t, token.Id).RemainQuota)

	require.NoError(t, batchUpdate())
	assert.Equal(t, 2, getUserQuotaFromDB(t, user.Id))
	reloadedToken := getTokenFromDB(t, token.Id)
	assert.Equal(t, 2, reloadedToken.RemainQuota)
	assert.Equal(t, 7, reloadedToken.UsedQuota)
}

func TestWalletSettlementPreservesRedisReservations(t *testing.T) {
	for _, batch := range []bool{false, true} {
		name := "direct"
		if batch {
			name = "batch"
		}
		t.Run(name, func(t *testing.T) {
			truncateTables(t)
			resetBatchUpdateTestState(t)
			useUserCacheMiniRedis(t)
			common.BatchUpdateEnabled = batch
			user := createReserveTestUser(t, 100)
			token := createReserveTestToken(t, 100)
			require.NoError(t, populateUserCache(user))
			_, err := cacheInitToken(token)
			require.NoError(t, err)
			// A reservation that has not reached this instance's queue or SQL.
			result, _, err := cacheTryReserveUserQuota(user.Id, 20)
			require.NoError(t, err)
			require.Equal(t, cacheQuotaOK, result)
			result, _, err = cacheTryReserveTokenQuota(token.Id, token.Key, 20)
			require.NoError(t, err)
			require.Equal(t, cacheQuotaOK, result)
			require.NoError(t, SettleWalletQuota(user.Id, 30, &SettlementToken{ID: token.Id, Key: token.Key}))
			if batch {
				assert.Equal(t, 100, getUserQuotaFromDB(t, user.Id))
				require.NoError(t, batchUpdate())
			}
			assert.Equal(t, 70, getUserQuotaFromDB(t, user.Id))
			assert.Equal(t, 70, getTokenFromDB(t, token.Id).RemainQuota)
			cachedUser, err := cacheGetUserBase(user.Id)
			require.NoError(t, err)
			cachedToken, err := cacheGetTokenByKey(token.Key)
			require.NoError(t, err)
			assert.Equal(t, 50, cachedUser.Quota)
			assert.Equal(t, 50, cachedToken.RemainQuota)
			assert.Equal(t, 50, cachedToken.UsedQuota)
		})
	}
}

func TestSettlementAfterTokenDeletion(t *testing.T) {
	truncateTables(t)
	user := createReserveTestUser(t, 100)
	token := Token{UserId: user.Id, Key: "deleted-in-flight", RemainQuota: 100}
	require.NoError(t, DB.Create(&token).Error)
	require.NoError(t, DB.Delete(&token).Error)
	require.NoError(t, SettleWalletQuota(user.Id, 40, &SettlementToken{ID: token.Id, Key: token.Key}))
	assert.Equal(t, 60, getUserQuotaFromDB(t, user.Id))
	var stored Token
	require.NoError(t, DB.Unscoped().First(&stored, token.Id).Error)
	assert.True(t, stored.DeletedAt.Valid)
	assert.Equal(t, 40, stored.UsedQuota)
}

func TestBatchUpdateAccumulatesTwoMaximumRequestCharges(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	common.BatchUpdateEnabled = true

	user := createReserveTestUser(t, common.MaxQuota*2+100)
	require.NoError(t, DecreaseUserQuota(user.Id, common.MaxQuota, false))
	require.NoError(t, DecreaseUserQuota(user.Id, common.MaxQuota, false))

	require.NoError(t, batchUpdate())
	assert.Equal(t, 100, getUserQuotaFromDB(t, user.Id))
}

func TestBatchUpdateAccumulatorSaturatesOverflow(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	common.BatchUpdateEnabled = true
	for _, tc := range []struct{ limit, delta int }{{math.MaxInt, 1}, {math.MinInt, -1}} {
		user := createReserveTestUser(t, 0)
		addNewRecord(BatchUpdateTypeUserQuota, user.Id, tc.limit)
		addNewRecord(BatchUpdateTypeUserQuota, user.Id, tc.delta)
		quota, err := GetSettledUserQuota(user.Id)
		require.NoError(t, err)
		assert.Equal(t, tc.limit, quota)
	}
}

func TestReserveFallsBackToDatabaseWhenRedisIsUnavailable(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	server := useUserCacheMiniRedis(t)

	user := createReserveTestUser(t, 20)
	require.NoError(t, populateUserCache(user))
	server.Close()

	// Redis 故障时降级为数据库条件更新：服务保持可用且不会超扣。
	reserved, err := TryReserveUserQuota(user.Id, 5)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.Equal(t, 15, getUserQuotaFromDB(t, user.Id))

	reserved, err = TryReserveUserQuota(user.Id, 16)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 15, getUserQuotaFromDB(t, user.Id))
}

func TestSynchronousReserveCompensatesCacheWhenPersistenceFails(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)

	user := createReserveTestUser(t, 10)
	require.NoError(t, populateUserCache(user))
	require.NoError(t, DB.Delete(&user).Error)

	reserved, err := TryReserveUserQuota(user.Id, 6)
	assert.False(t, reserved)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	cached, cacheErr := cacheGetUserBase(user.Id)
	require.NoError(t, cacheErr)
	assert.Equal(t, 10, cached.Quota)

	token := createReserveTestToken(t, 12)
	_, err = GetTokenByKey(token.Key, true)
	require.NoError(t, err)
	require.NoError(t, DB.Delete(&token).Error)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 7, false)
	assert.False(t, reserved)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	cachedToken, cacheErr := cacheGetTokenByKey(token.Key)
	require.NoError(t, cacheErr)
	assert.Equal(t, 12, cachedToken.RemainQuota)
	assert.Zero(t, cachedToken.UsedQuota)
}

func TestRejectedWalletReservationPreservesConcurrentBatchDebit(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)
	user := createReserveTestUser(t, 100)
	require.NoError(t, populateUserCache(user))
	// Another deployment has committed a charge outside this Redis.
	require.NoError(t, decreaseUserQuota(user.Id, 10))

	// The batch writer shares the same live counter. Its debit lands
	// between our Redis reservation and the failed conditional UPDATE.
	const callback = "test:batch_settlement_during_reservation"
	updates := DB.Callback().Update()
	require.NoError(t, updates.Before("gorm:update").Register(callback, func(tx *gorm.DB) {
		common.BatchUpdateEnabled = true
		defer func() { common.BatchUpdateEnabled = false }()
		require.NoError(t, SettleWalletQuota(user.Id, 60, nil))
	}))
	ok, err := TryReserveUserQuota(user.Id, 100)
	require.NoError(t, updates.Remove(callback))
	require.NoError(t, err)
	require.False(t, ok)
	common.BatchUpdateEnabled = true
	ok, err = TryReserveUserQuota(user.Id, 60)
	require.NoError(t, err)
	assert.False(t, ok)
	require.NoError(t, batchUpdate())
	assert.Equal(t, 30, getUserQuotaFromDB(t, user.Id))
}

func TestFailedWalletReservationDoesNotCreditReloadedBalance(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	server := useUserCacheMiniRedis(t)
	user := createReserveTestUser(t, 100)
	require.NoError(t, populateUserCache(user))

	// The replacement hash never saw the debit. Adding the reservation
	// back to it would create spendable credit after an SQL failure.
	const callback = "test:reload_wallet_before_failed_update"
	updates := DB.Callback().Update()
	require.NoError(t, updates.Before("gorm:update").Register(callback, func(tx *gorm.DB) {
		server.FlushAll()
		require.NoError(t, populateUserCache(user))
		tx.AddError(gorm.ErrInvalidTransaction)
	}))
	t.Cleanup(func() { require.NoError(t, updates.Remove(callback)) })
	ok, err := TryReserveUserQuota(user.Id, 60)
	require.ErrorIs(t, err, gorm.ErrInvalidTransaction)
	assert.False(t, ok)
	balance, err := GetUserQuota(user.Id, false)
	require.NoError(t, err)
	assert.Equal(t, 100, balance)
	assert.Equal(t, 100, getUserQuotaFromDB(t, user.Id))
}

func TestRejectedTokenReservationOnStaleRedisRejectsOverdraft(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)

	token := createReserveTestToken(t, 100)
	_, err := cacheInitToken(token)
	require.NoError(t, err)
	// Another deployment debited the token directly in SQL outside this Redis.
	require.NoError(t, decreaseTokenQuota(token.Id, 60))

	ok, err := TryReserveTokenQuota(token.Id, token.Key, 80, false)
	require.NoError(t, err)
	assert.False(t, ok)
	reloaded := getTokenFromDB(t, token.Id)
	assert.Equal(t, 40, reloaded.RemainQuota)
	assert.Equal(t, 60, reloaded.UsedQuota)
	_, cacheErr := cacheGetTokenByKey(token.Key)
	assert.Error(t, cacheErr, "stale direct-only token hash should be evicted")
	fresh, err := GetTokenByKey(token.Key, false)
	require.NoError(t, err)
	assert.Equal(t, 40, fresh.RemainQuota)
}

func TestRejectedTokenReservationPreservesConcurrentBatchDebit(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)

	user := createReserveTestUser(t, 200)
	token := createReserveTestToken(t, 100)
	_, err := cacheInitToken(token)
	require.NoError(t, err)
	// Another deployment has committed a charge outside this Redis.
	require.NoError(t, decreaseTokenQuota(token.Id, 10))

	// The batch writer shares the same live counter. Its debit lands
	// between our Redis reservation and the failed conditional UPDATE.
	const callback = "test:batch_token_settlement_during_reservation"
	updates := DB.Callback().Update()
	require.NoError(t, updates.Before("gorm:update").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table != "tokens" {
			return
		}
		common.BatchUpdateEnabled = true
		defer func() { common.BatchUpdateEnabled = false }()
		require.NoError(t, SettleWalletQuota(user.Id, 60, &SettlementToken{ID: token.Id, Key: token.Key}))
	}))
	ok, err := TryReserveTokenQuota(token.Id, token.Key, 100, false)
	require.NoError(t, updates.Remove(callback))
	require.NoError(t, err)
	require.False(t, ok)

	common.BatchUpdateEnabled = true
	ok, err = TryReserveTokenQuota(token.Id, token.Key, 60, false)
	require.NoError(t, err)
	assert.False(t, ok)
	require.NoError(t, batchUpdate())
	reloaded := getTokenFromDB(t, token.Id)
	assert.Equal(t, 30, reloaded.RemainQuota)
	assert.Equal(t, 70, reloaded.UsedQuota)
}

func TestFailedTokenReservationDoesNotCreditReloadedBalance(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	server := useUserCacheMiniRedis(t)

	token := createReserveTestToken(t, 100)
	_, err := cacheInitToken(token)
	require.NoError(t, err)

	// The replacement hash never saw the debit. Adding the reservation
	// back to it would create spendable token credit after an SQL failure.
	const callback = "test:reload_token_before_failed_update"
	updates := DB.Callback().Update()
	require.NoError(t, updates.Before("gorm:update").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table != "tokens" {
			return
		}
		server.FlushAll()
		_, initErr := cacheInitToken(token)
		require.NoError(t, initErr)
		tx.AddError(gorm.ErrInvalidTransaction)
	}))
	t.Cleanup(func() { require.NoError(t, updates.Remove(callback)) })

	ok, err := TryReserveTokenQuota(token.Id, token.Key, 60, false)
	require.ErrorIs(t, err, gorm.ErrInvalidTransaction)
	assert.False(t, ok)
	cached, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.Equal(t, 100, cached.RemainQuota)
	assert.Zero(t, cached.UsedQuota)
	assert.Equal(t, 100, getTokenFromDB(t, token.Id).RemainQuota)
}

func TestTokenSettlementInvalidatesConcurrentCacheRefill(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)

	user := createReserveTestUser(t, 100)
	token := createReserveTestToken(t, 100)
	stale := token

	sqlDB, err := DB.DB()
	require.NoError(t, err)
	originalPool, originalStatementPool := DB.ConnPool, DB.Statement.ConnPool
	pool := &batchCommitPool{ConnPool: sqlDB}
	pool.nextCommit = func(tx *sql.Tx) error {
		_, initErr := cacheInitToken(stale)
		require.NoError(t, initErr)
		return tx.Commit()
	}
	DB.ConnPool, DB.Statement.ConnPool = pool, pool
	defer func() { DB.ConnPool, DB.Statement.ConnPool = originalPool, originalStatementPool }()

	require.NoError(t, SettleWalletQuota(user.Id, 40, &SettlementToken{ID: token.Id, Key: token.Key}))
	assert.Equal(t, 60, getTokenFromDB(t, token.Id).RemainQuota)
	_, cacheErr := cacheGetTokenByKey(token.Key)
	assert.Error(t, cacheErr, "pre-commit token snapshot filled during COMMIT must be evicted")
	fresh, err := GetTokenByKey(token.Key, false)
	require.NoError(t, err)
	assert.Equal(t, 60, fresh.RemainQuota)
}

func TestTokenCacheInitPreservesLiveQuotaAndFenceBlocksStaleSnapshot(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	server := useUserCacheMiniRedis(t)

	token := createReserveTestToken(t, 100)
	loaded, err := GetTokenByKey(token.Key, true)
	require.NoError(t, err)
	stale := *loaded

	result, err := cacheApplyTokenQuotaDelta(token.Id, token.Key, -70)
	require.NoError(t, err)
	require.Equal(t, cacheQuotaOK, result)

	// 已存在的哈希只刷新 TTL：数据库快照不得覆盖已被原子预扣的余额。
	code, err := cacheInitToken(stale)
	require.NoError(t, err)
	assert.Equal(t, 2, code)
	cached, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.Equal(t, 30, cached.RemainQuota)

	// 变更期间：fence 删除缓存并拦截并发读者手中的过期快照。
	require.NoError(t, invalidateTokenCacheForMutation(token.Key))
	code, err = cacheInitToken(stale)
	require.NoError(t, err)
	assert.Zero(t, code, "the pre-mutation snapshot must not be published while fenced")
	_, err = cacheGetTokenByKey(token.Key)
	assert.Error(t, err)

	// fence 过期后可重新从数据库水合。
	server.FastForward(time.Duration(tokenCacheFenceSeconds+1) * time.Second)
	fresh, err := GetTokenByKey(token.Key, false)
	require.NoError(t, err)
	assert.Equal(t, 100, fresh.RemainQuota)
	cached, err = cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.Equal(t, 100, cached.RemainQuota)
}

func TestBatchUserWriteFailureDoesNotBlockOthers(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	common.BatchUpdateEnabled = true
	a := createReserveTestUser(t, 1000)
	b := createReserveTestUser(t, 1000)
	require.NoError(t, DB.Exec("CREATE TRIGGER reject_one BEFORE UPDATE ON users WHEN OLD.id = "+strconv.Itoa(a.Id)+" BEGIN SELECT RAISE(ABORT, 'write rejected'); END").Error)
	t.Cleanup(func() { DB.Exec("DROP TRIGGER IF EXISTS reject_one") })

	addNewRecord(BatchUpdateTypeUserQuota, a.Id, -100)
	require.Error(t, batchUpdate())
	addNewRecord(BatchUpdateTypeUserQuota, b.Id, -80)
	require.Error(t, batchUpdate())
	assert.Equal(t, 920, getUserQuotaFromDB(t, b.Id))
	quota, err := GetSettledUserQuota(a.Id)
	require.NoError(t, err)
	assert.Equal(t, 900, quota)

	require.NoError(t, DB.Exec("DROP TRIGGER reject_one").Error)
	addNewRecord(BatchUpdateTypeUserQuota, a.Id, 20)
	require.NoError(t, batchUpdate())
	assert.Equal(t, 920, getUserQuotaFromDB(t, a.Id))
	assert.Equal(t, 920, getUserQuotaFromDB(t, b.Id))
}

func TestBatchReminderAcrossFlush(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	common.BatchUpdateEnabled = true
	user := createReserveTestUser(t, 1000)
	// Start with an empty queue. Both the first read and its retry cross a flush.
	const name = "test:flush_after_wallet_read"
	flushed := 0
	require.NoError(t, DB.Callback().Query().After("gorm:query").Register(name, func(tx *gorm.DB) {
		if tx.Statement.Table == "users" && flushed < 2 {
			flushed++
			if flushed == 1 {
				addNewRecord(BatchUpdateTypeUserQuota, user.Id, -75)
			}
			tx.AddError(batchUpdate())
			if flushed == 1 {
				addNewRecord(BatchUpdateTypeUserQuota, user.Id, -25)
			}
		}
	}))
	t.Cleanup(func() { _ = DB.Callback().Query().Remove(name) })
	balance, err := GetSettledUserQuota(user.Id)
	require.NoError(t, err)
	require.Equal(t, 2, flushed)
	assert.Equal(t, 900, balance)
}

func TestBatchShutdownInterruptsPeriodicWrite(t *testing.T) {
	resetBatchUpdateTestState(t)
	// Cancelling a transaction can discard its connection and an in-memory DB.
	original, interval := DB, common.BatchUpdateInterval
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "batch.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() {
		DB, common.BatchUpdateInterval = original, interval
		_ = sqlDB.Close()
	})
	DB, common.BatchUpdateInterval = db, 1
	common.BatchUpdateEnabled = true
	require.NoError(t, db.AutoMigrate(&User{}))
	a, b := createReserveTestUser(t, 1000), createReserveTestUser(t, 1000)

	entered := make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register("test:hold_periodic_write", func(tx *gorm.DB) {
		select {
		case <-entered:
			return
		default:
			close(entered)
		}
		select {
		case <-tx.Statement.Context.Done():
			tx.AddError(tx.Statement.Context.Err())
		case <-ctx.Done():
			tx.AddError(ctx.Err())
		}
	}))
	addNewRecord(BatchUpdateTypeUserQuota, a.Id, -90)
	stop := InitBatchUpdater()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("periodic write did not start")
	}
	addNewRecord(BatchUpdateTypeUserQuota, b.Id, -80)
	require.NoError(t, stop(ctx))
	assert.Equal(t, 910, getUserQuotaFromDB(t, a.Id))
	assert.Equal(t, 920, getUserQuotaFromDB(t, b.Id))
}

func TestBatchShutdownPersistsFinalCharge(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	common.BatchUpdateEnabled = true
	user := createReserveTestUser(t, 1000)
	token := createReserveTestToken(t, 1000)
	oldInterval := common.BatchUpdateInterval
	common.BatchUpdateInterval = 3600
	t.Cleanup(func() { common.BatchUpdateInterval = oldInterval })
	stop := InitBatchUpdater()
	require.NoError(t, SettleWalletQuota(user.Id, 100, &SettlementToken{ID: token.Id, Key: token.Key}))
	require.NoError(t, DB.Delete(&token).Error)

	// A temporary wallet failure must not lose the charge or replay the token debit.
	const hook = "test:shutdown_wallet_retry"
	failures := 2
	require.NoError(t, DB.Callback().Update().Before("gorm:update").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "users" && failures > 0 {
			failures--
			tx.AddError(errors.New("wallet temporarily unavailable"))
		}
	}))
	t.Cleanup(func() { _ = DB.Callback().Update().Remove(hook) })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	require.NoError(t, stop(ctx))
	assert.Zero(t, failures)
	assert.Equal(t, 900, getUserQuotaFromDB(t, user.Id))
	var deleted Token
	require.NoError(t, DB.Unscoped().First(&deleted, token.Id).Error)
	assert.Equal(t, 900, deleted.RemainQuota)
	assert.True(t, deleted.DeletedAt.Valid)
}

func TestBatchRetriesOnlyConfirmedFailures(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	common.BatchUpdateEnabled = true
	user := createReserveTestUser(t, 1000)
	sqlDB, err := DB.DB()
	require.NoError(t, err)
	originalPool, originalStatementPool := DB.ConnPool, DB.Statement.ConnPool
	pool := &batchCommitPool{ConnPool: sqlDB}
	pool.nextCommit = func(tx *sql.Tx) error {
		if err := tx.Commit(); err != nil {
			return err
		}
		return errors.New("COMMIT succeeded but its response was lost")
	}
	DB.ConnPool, DB.Statement.ConnPool = pool, pool
	defer func() { DB.ConnPool, DB.Statement.ConnPool = originalPool, originalStatementPool }()
	addNewRecord(BatchUpdateTypeUserQuota, user.Id, -100)
	require.ErrorIs(t, batchUpdate(), ErrSettlementCommitUnknown)
	addNewRecord(BatchUpdateTypeUserQuota, user.Id, -50)
	require.NoError(t, batchUpdate())
	assert.Equal(t, 850, getUserQuotaFromDB(t, user.Id))

	// Stop the periodic writer after the update returned but before sql.Tx.Commit.
	// The debit must either commit or remain available to the shutdown flush.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	pool.nextCommit = func(tx *sql.Tx) error {
		cancel()
		return tx.Commit()
	}
	addNewRecord(BatchUpdateTypeUserQuota, user.Id, -20)
	_, uncertain := flushBatch(ctx)
	require.NoError(t, uncertain)
	require.ErrorIs(t, ctx.Err(), context.Canceled)
	require.NoError(t, batchUpdate())
	assert.Equal(t, 830, getUserQuotaFromDB(t, user.Id))

	// A driver that could not send COMMIT reports ErrBadConn. Only this
	// confirmed failure should rejoin the queue during shutdown.
	pool.nextCommit = func(tx *sql.Tx) error {
		if err := tx.Rollback(); err != nil {
			return err
		}
		return driver.ErrBadConn
	}
	addNewRecord(BatchUpdateTypeUserQuota, user.Id, -90)
	shutdown, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	require.NoError(t, drainBatch(shutdown))
	assert.Equal(t, 740, getUserQuotaFromDB(t, user.Id))
}

type batchCommitPool struct {
	gorm.ConnPool
	nextCommit func(*sql.Tx) error
}

func (pool *batchCommitPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	tx, err := pool.ConnPool.(gorm.TxBeginner).BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	if pool.nextCommit == nil {
		return tx, nil
	}
	commit := pool.nextCommit
	pool.nextCommit = nil
	return &batchCommitTx{Tx: tx, commit: commit}, nil
}

type batchCommitTx struct {
	*sql.Tx
	commit func(*sql.Tx) error
}

func (tx *batchCommitTx) Commit() error {
	return tx.commit(tx.Tx)
}
