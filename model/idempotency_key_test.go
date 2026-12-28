package model

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func setupIdempotencyModelTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	prevDB := DB
	prevMainType := common.MainDatabaseType()
	prevRedis := common.RedisEnabled

	dsn := filepath.Join(t.TempDir(), "idempotency.db") + "?_pragma=busy_timeout(30000)&_pragma=journal_mode(WAL)&_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&User{}, &IdempotencyKey{}))

	DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.RedisEnabled = false

	t.Cleanup(func() {
		DB = prevDB
		common.SetMainDatabaseType(prevMainType)
		common.RedisEnabled = prevRedis
		_ = sqlDB.Close()
	})
	return db
}

func TestAdjustUserQuotaIdempotencyNoKeySkipsTable(t *testing.T) {
	db := setupIdempotencyModelTestDB(t)
	user := User{Username: "nokey", Role: common.RoleCommonUser, Quota: 100, AffCode: "nokey"}
	require.NoError(t, db.Create(&user).Error)

	adj, err := AdjustUserQuota(user.Id, common.RoleRootUser, "add", 50)
	require.NoError(t, err)
	assert.False(t, adj.Replayed)
	assert.Equal(t, 100, adj.Before)
	assert.Equal(t, 150, adj.After)

	var count int64
	require.NoError(t, db.Model(&IdempotencyKey{}).Count(&count).Error)
	assert.Equal(t, int64(0), count)
}

func TestAdjustUserQuotaIdempotencyConcurrent50MultiConn(t *testing.T) {
	db := setupIdempotencyModelTestDB(t)
	user := User{Username: "conc50", Role: common.RoleCommonUser, Quota: 0, AffCode: "conc50"}
	require.NoError(t, db.Create(&user).Error)

	const n = 50
	var wg sync.WaitGroup
	var fresh, replayed, errs atomic.Int64
	start := make(chan struct{})
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			adj, err := AdjustUserQuotaWithIdempotency(user.Id, common.RoleRootUser, "add", 100, "conc-key-50")
			if err != nil {
				errs.Add(1)
				return
			}
			if adj.Replayed {
				replayed.Add(1)
			} else {
				fresh.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()

	assert.Equal(t, int64(0), errs.Load())
	assert.Equal(t, int64(1), fresh.Load())
	assert.Equal(t, int64(n-1), replayed.Load())

	var got User
	require.NoError(t, db.First(&got, user.Id).Error)
	assert.Equal(t, 100, got.Quota)
}

func TestAdjustUserQuotaIdempotencyCrossUserConcurrentSameAbsentKey(t *testing.T) {
	db := setupIdempotencyModelTestDB(t)
	u1 := User{Username: "cross-u1", Role: common.RoleCommonUser, Quota: 0, AffCode: "cross-u1"}
	u2 := User{Username: "cross-u2", Role: common.RoleCommonUser, Quota: 0, AffCode: "cross-u2"}
	require.NoError(t, db.Create(&u1).Error)
	require.NoError(t, db.Create(&u2).Error)

	var wg sync.WaitGroup
	var okCount, conflictCount, otherErrCount atomic.Int64
	start := make(chan struct{})
	for _, targetID := range []int{u1.Id, u2.Id} {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-start
			_, err := AdjustUserQuotaWithIdempotency(id, common.RoleRootUser, "add", 100, "shared-absent-key")
			switch {
			case err == nil:
				okCount.Add(1)
			case errors.Is(err, ErrIdempotencyKeyConflict):
				conflictCount.Add(1)
			default:
				otherErrCount.Add(1)
			}
		}(targetID)
	}
	close(start)
	wg.Wait()

	assert.Equal(t, int64(1), okCount.Load())
	assert.Equal(t, int64(1), conflictCount.Load())
	assert.Equal(t, int64(0), otherErrCount.Load())

	var got1, got2 User
	require.NoError(t, db.First(&got1, u1.Id).Error)
	require.NoError(t, db.First(&got2, u2.Id).Error)
	assert.Equal(t, 100, got1.Quota+got2.Quota)
}

func TestAdjustUserQuotaIdempotencyCaseSensitiveKeys(t *testing.T) {
	db := setupIdempotencyModelTestDB(t)
	user := User{Username: "case-user", Role: common.RoleCommonUser, Quota: 0, AffCode: "case-user"}
	require.NoError(t, db.Create(&user).Error)

	adj1, err := AdjustUserQuotaWithIdempotency(user.Id, common.RoleRootUser, "add", 100, "Payment-A")
	require.NoError(t, err)
	assert.False(t, adj1.Replayed)

	adj2, err := AdjustUserQuotaWithIdempotency(user.Id, common.RoleRootUser, "add", 100, "payment-a")
	require.NoError(t, err)
	assert.False(t, adj2.Replayed)

	var got User
	require.NoError(t, db.First(&got, user.Id).Error)
	assert.Equal(t, 200, got.Quota)

	var keys []IdempotencyKey
	require.NoError(t, db.Find(&keys).Error)
	require.Len(t, keys, 2)
	assert.Len(t, keys[0].IdempotencyKey, 64)
	assert.NotEqual(t, keys[0].IdempotencyKey, keys[1].IdempotencyKey)
}

func TestAdjustUserQuotaIdempotencyConflictExpiredAndCleanup(t *testing.T) {
	db := setupIdempotencyModelTestDB(t)
	user := User{Username: "conflict-user", Role: common.RoleCommonUser, Quota: 0, AffCode: "conflict-user"}
	require.NoError(t, db.Create(&user).Error)

	adj, err := AdjustUserQuotaWithIdempotency(user.Id, common.RoleRootUser, "add", 100, "key-1")
	require.NoError(t, err)
	assert.False(t, adj.Replayed)

	_, err = AdjustUserQuotaWithIdempotency(user.Id, common.RoleRootUser, "add", 200, "key-1")
	require.ErrorIs(t, err, ErrIdempotencyKeyConflict)
	_, err = AdjustUserQuotaWithIdempotency(user.Id, common.RoleRootUser, "subtract", 100, "key-1")
	require.ErrorIs(t, err, ErrIdempotencyKeyConflict)

	var got User
	require.NoError(t, db.First(&got, user.Id).Error)
	assert.Equal(t, 100, got.Quota)

	now := time.Now().Unix()
	keyDigest := idempotencyKeyDigest("key-1")
	require.NoError(t, db.Model(&IdempotencyKey{}).Where("idempotency_key = ?", keyDigest).Update("expires_at", now-10).Error)

	adj, err = AdjustUserQuotaWithIdempotency(user.Id, common.RoleRootUser, "add", 200, "key-1")
	require.NoError(t, err)
	assert.False(t, adj.Replayed)
	assert.Equal(t, 100, adj.Before)
	assert.Equal(t, 300, adj.After)

	expired := IdempotencyKey{
		Scope:          IdempotencyScopeUserManageQuota,
		IdempotencyKey: idempotencyKeyDigest("expired-key"),
		OperatorRole:   common.RoleRootUser,
		RequestHash:    "hash",
		ClaimToken:     "tok",
		BeforeQuota:    0,
		AfterQuota:     1,
		ExpiresAt:      now - 1,
		CreatedAt:      now - 100,
	}
	require.NoError(t, db.Create(&expired).Error)

	deleted, err := CleanupExpiredIdempotencyKeys(now)
	require.NoError(t, err)
	assert.Equal(t, int64(1), deleted)

	var remaining []IdempotencyKey
	require.NoError(t, db.Find(&remaining).Error)
	require.Len(t, remaining, 1)
	assert.Equal(t, keyDigest, remaining[0].IdempotencyKey)
}

func TestAdjustUserQuotaIdempotencyConcurrentExpiryReplace(t *testing.T) {
	db := setupIdempotencyModelTestDB(t)
	user := User{Username: "exp-conc", Role: common.RoleCommonUser, Quota: 0, AffCode: "exp-conc"}
	require.NoError(t, db.Create(&user).Error)

	now := time.Now().Unix()
	require.NoError(t, db.Create(&IdempotencyKey{
		Scope:          IdempotencyScopeUserManageQuota,
		IdempotencyKey: idempotencyKeyDigest("exp-conc-key"),
		OperatorRole:   common.RoleRootUser,
		RequestHash:    quotaAdjustmentRequestHash(IdempotencyScopeUserManageQuota, user.Id, "add", 10),
		ClaimToken:     "old-tok",
		BeforeQuota:    0,
		AfterQuota:     10,
		ExpiresAt:      now - 5,
		CreatedAt:      now - 100,
	}).Error)

	const n = 20
	var wg sync.WaitGroup
	var fresh, replayed, errs atomic.Int64
	start := make(chan struct{})
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			adj, err := AdjustUserQuotaWithIdempotency(user.Id, common.RoleRootUser, "add", 50, "exp-conc-key")
			if err != nil {
				errs.Add(1)
				return
			}
			if adj.Replayed {
				replayed.Add(1)
			} else {
				fresh.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()

	assert.Equal(t, int64(0), errs.Load())
	assert.Equal(t, int64(1), fresh.Load())
	assert.Equal(t, int64(n-1), replayed.Load())

	var got User
	require.NoError(t, db.First(&got, user.Id).Error)
	assert.Equal(t, 50, got.Quota)
}

func TestAdjustUserQuotaIdempotencyRollbackRetryAndMaxLimitReplay(t *testing.T) {
	db := setupIdempotencyModelTestDB(t)
	user := User{Username: "rollback-user", Role: common.RoleCommonUser, Quota: 100, AffCode: "rollback-user"}
	require.NoError(t, db.Create(&user).Error)

	failOnce := errors.New("injected user update failure")
	cbName := "test:fail_user_quota_update_once"
	failed := false
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(cbName, func(tx *gorm.DB) {
		if tx.Statement.Table == "users" && !failed {
			failed = true
			tx.AddError(failOnce)
		}
	}))
	_, err := AdjustUserQuotaWithIdempotency(user.Id, common.RoleRootUser, "add", 50, "rb-key")
	require.ErrorIs(t, err, failOnce)
	require.NoError(t, db.Callback().Update().Remove(cbName))

	var count int64
	require.NoError(t, db.Model(&IdempotencyKey{}).Where("idempotency_key = ?", idempotencyKeyDigest("rb-key")).Count(&count).Error)
	assert.Equal(t, int64(0), count)

	adj, err := AdjustUserQuotaWithIdempotency(user.Id, common.RoleRootUser, "add", 50, "rb-key")
	require.NoError(t, err)
	assert.False(t, adj.Replayed)
	assert.Equal(t, 100, adj.Before)
	assert.Equal(t, 150, adj.After)

	require.NoError(t, db.Model(&User{}).Where("id = ?", user.Id).Update("quota", common.MaxWalletQuota).Error)
	replay, err := AdjustUserQuotaWithIdempotency(user.Id, common.RoleRootUser, "add", 50, "rb-key")
	require.NoError(t, err)
	assert.True(t, replay.Replayed)
	assert.Equal(t, 100, replay.Before)
	assert.Equal(t, 150, replay.After)
}

func TestAdjustUserQuotaIdempotencyRoleIsolationAndTransientRetry(t *testing.T) {
	db := setupIdempotencyModelTestDB(t)
	commonTarget := User{Username: "common-target", Role: common.RoleCommonUser, Quota: 100, AffCode: "common-target"}
	adminTarget := User{Username: "admin-target", Role: common.RoleAdminUser, Quota: 100, AffCode: "admin-target"}
	require.NoError(t, db.Create(&commonTarget).Error)
	require.NoError(t, db.Create(&adminTarget).Error)

	// Root adjusts a common user; lower-privileged admin must not replay or probe it.
	adj, err := AdjustUserQuotaWithIdempotency(commonTarget.Id, common.RoleRootUser, "add", 50, "root-common-key")
	require.NoError(t, err)
	assert.False(t, adj.Replayed)

	_, err = AdjustUserQuotaWithIdempotency(commonTarget.Id, common.RoleAdminUser, "add", 50, "root-common-key")
	require.ErrorIs(t, err, ErrUserQuotaPermission)
	_, err = AdjustUserQuotaWithIdempotency(commonTarget.Id, common.RoleAdminUser, "add", 999, "root-common-key")
	require.ErrorIs(t, err, ErrUserQuotaPermission)

	// Same-or-higher privilege still replays globally without double credit.
	adminAdj, err := AdjustUserQuotaWithIdempotency(commonTarget.Id, common.RoleAdminUser, "add", 25, "admin-common-key")
	require.NoError(t, err)
	assert.False(t, adminAdj.Replayed)

	rootReplay, err := AdjustUserQuotaWithIdempotency(commonTarget.Id, common.RoleRootUser, "add", 25, "admin-common-key")
	require.NoError(t, err)
	assert.True(t, rootReplay.Replayed)

	// Target-role check still blocks admin from managing another admin.
	adj, err = AdjustUserQuotaWithIdempotency(adminTarget.Id, common.RoleRootUser, "add", 50, "admin-key")
	require.NoError(t, err)
	assert.False(t, adj.Replayed)
	_, err = AdjustUserQuotaWithIdempotency(adminTarget.Id, common.RoleAdminUser, "add", 50, "admin-key")
	require.ErrorIs(t, err, ErrUserQuotaPermission)

	// Verify wrapped transient deadlock errors are recognized (multi and single unwrap).
	protectedDeadlock := protectDatabaseError(errors.New("Error 1213 (40001): Deadlock found"))
	assert.True(t, isTransientIdempotencyTxError(protectedDeadlock))
	assert.True(t, isTransientIdempotencyTxError(fmt.Errorf("wrap: %w", protectedDeadlock)))
	assert.True(t, isTransientIdempotencyTxError(protectDatabaseError(errors.New("SQLSTATE 40P01 deadlock detected"))))
	assert.False(t, isTransientIdempotencyTxError(errors.New("some other error")))
}

func TestAdjustUserQuotaIdempotencyDeterministicLoserAndMaxLimitRace(t *testing.T) {
	db := setupIdempotencyModelTestDB(t)
	user := User{Username: "loser-user", Role: common.RoleCommonUser, Quota: 100, AffCode: "loser-user"}
	maxUser := User{Username: "max-race-user", Role: common.RoleCommonUser, Quota: common.MaxWalletQuota, AffCode: "max-race-user"}
	require.NoError(t, db.Create(&user).Error)
	require.NoError(t, db.Create(&maxUser).Error)

	// 1. Winner row appears between non-locking lookup and OnConflict insert:
	// lower-privileged admin gets ErrUserQuotaPermission (role before hash).
	cbRole := "test:inject_winner_role_before_create"
	injected := false
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register(cbRole, func(tx *gorm.DB) {
		if tx.Statement.Table != "idempotency_keys" || injected {
			return
		}
		injected = true
		now := time.Now().Unix()
		err := tx.Exec(
			"INSERT INTO idempotency_keys (scope, idempotency_key, operator_role, request_hash, claim_token, before_quota, after_quota, expires_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
			IdempotencyScopeUserManageQuota,
			idempotencyKeyDigest("loser-role-key"),
			common.RoleRootUser,
			quotaAdjustmentRequestHash(IdempotencyScopeUserManageQuota, user.Id, "add", 50),
			"winner-token",
			100,
			150,
			now+3600,
			now,
		).Error
		require.NoError(t, err)
	}))
	_, err := AdjustUserQuotaWithIdempotency(user.Id, common.RoleAdminUser, "add", 999, "loser-role-key")
	require.NoError(t, db.Callback().Create().Remove(cbRole))
	require.ErrorIs(t, err, ErrUserQuotaPermission)

	// 2. Same-role loser with different hash returns ErrIdempotencyKeyConflict.
	cbConflict := "test:inject_winner_conflict_before_create"
	injected = false
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register(cbConflict, func(tx *gorm.DB) {
		if tx.Statement.Table != "idempotency_keys" || injected {
			return
		}
		injected = true
		now := time.Now().Unix()
		err := tx.Exec(
			"INSERT INTO idempotency_keys (scope, idempotency_key, operator_role, request_hash, claim_token, before_quota, after_quota, expires_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
			IdempotencyScopeUserManageQuota,
			idempotencyKeyDigest("loser-conflict-key"),
			common.RoleRootUser,
			quotaAdjustmentRequestHash(IdempotencyScopeUserManageQuota, user.Id, "add", 50),
			"winner-token",
			100,
			150,
			now+3600,
			now,
		).Error
		require.NoError(t, err)
	}))
	_, err = AdjustUserQuotaWithIdempotency(user.Id, common.RoleRootUser, "add", 999, "loser-conflict-key")
	require.NoError(t, db.Callback().Create().Remove(cbConflict))
	require.ErrorIs(t, err, ErrIdempotencyKeyConflict)

	// 3. Target balance hits MaxWalletQuota before loser re-reads: winner is still replayed.
	cbMax := "test:inject_winner_on_max_query"
	injected = false
	require.NoError(t, db.Callback().Query().After("gorm:query").Register(cbMax, func(tx *gorm.DB) {
		if tx.Statement.Table != "idempotency_keys" || injected {
			return
		}
		injected = true
		now := time.Now().Unix()
		err := tx.Session(&gorm.Session{NewDB: true}).Exec(
			"INSERT INTO idempotency_keys (scope, idempotency_key, operator_role, request_hash, claim_token, before_quota, after_quota, expires_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
			IdempotencyScopeUserManageQuota,
			idempotencyKeyDigest("max-race-key"),
			common.RoleRootUser,
			quotaAdjustmentRequestHash(IdempotencyScopeUserManageQuota, maxUser.Id, "add", 50),
			"winner-token",
			common.MaxWalletQuota-50,
			common.MaxWalletQuota,
			now+3600,
			now,
		).Error
		require.NoError(t, err)
	}))
	adj, err := AdjustUserQuotaWithIdempotency(maxUser.Id, common.RoleRootUser, "add", 50, "max-race-key")
	require.NoError(t, db.Callback().Query().Remove(cbMax))
	require.NoError(t, err)
	assert.True(t, adj.Replayed)
	assert.Equal(t, common.MaxWalletQuota-50, adj.Before)
	assert.Equal(t, common.MaxWalletQuota, adj.After)

	// 4. Deadlock-free validation failure does not insert junk idempotency rows.
	_, err = AdjustUserQuotaWithIdempotency(maxUser.Id, common.RoleRootUser, "add", 50, "max-fail-no-row")
	require.ErrorIs(t, err, ErrWalletQuotaLimitExceeded)
	var junk int64
	require.NoError(t, db.Model(&IdempotencyKey{}).Where("idempotency_key = ?", idempotencyKeyDigest("max-fail-no-row")).Count(&junk).Error)
	assert.Equal(t, int64(0), junk)
}

func TestAdjustUserQuotaIdempotencyTransientDeadlockRetryCounts(t *testing.T) {
	db := setupIdempotencyModelTestDB(t)
	user := User{Username: "retry-user", Role: common.RoleCommonUser, Quota: 0, AffCode: "retry-user"}
	require.NoError(t, db.Create(&user).Error)

	deadlockErr := protectDatabaseError(errors.New("Error 1213 (40001): Deadlock found"))

	// Succeeds on 2nd attempt after 1 injected deadlock.
	cbOnce := "test:deadlock_once"
	attempts := 0
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(cbOnce, func(tx *gorm.DB) {
		if tx.Statement.Table == "users" {
			attempts++
			if attempts == 1 {
				tx.AddError(deadlockErr)
			}
		}
	}))
	adj, err := AdjustUserQuotaWithIdempotency(user.Id, common.RoleRootUser, "add", 100, "retry-once-key")
	require.NoError(t, db.Callback().Update().Remove(cbOnce))
	require.NoError(t, err)
	assert.Equal(t, 2, attempts)
	assert.False(t, adj.Replayed)
	assert.Equal(t, 100, adj.After)

	// Fails after exactly 3 attempts on persistent deadlock.
	cbAlways := "test:deadlock_always"
	attempts = 0
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(cbAlways, func(tx *gorm.DB) {
		if tx.Statement.Table == "users" {
			attempts++
			tx.AddError(deadlockErr)
		}
	}))
	_, err = AdjustUserQuotaWithIdempotency(user.Id, common.RoleRootUser, "add", 50, "retry-exhaust-key")
	require.NoError(t, db.Callback().Update().Remove(cbAlways))
	require.Error(t, err)
	assert.True(t, isTransientIdempotencyTxError(err))
	assert.Equal(t, 3, attempts)

	var got User
	require.NoError(t, db.First(&got, user.Id).Error)
	assert.Equal(t, 100, got.Quota)
}
