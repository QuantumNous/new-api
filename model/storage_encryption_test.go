package model

import (
	"bytes"
	"encoding/hex"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Only the fixture implements StorageMigration. No production model opts in.
type storageFixture struct {
	ID      int64 `gorm:"primaryKey;autoIncrement:false"`
	Version int
	Value   string
}

func (storageFixture) Page(tx *gorm.DB, after int64, limit int) ([]StorageRecord, error) {
	var rows []StorageRecord
	err := lockForUpdate(tx).Model(&storageFixture{}).Where("id > ?", after).Order("id").Limit(limit).Find(&rows).Error
	return rows, err
}

func (storageFixture) Replace(tx *gorm.DB, before StorageRecord, after StorageValue) (bool, error) {
	result := tx.Model(&storageFixture{}).Where(map[string]any{
		"id": before.ID, "version": before.Version, "value": before.Value,
	}).Updates(map[string]any{"version": after.Version, "value": after.Value})
	return result.RowsAffected == 1, result.Error
}

func openStorageTestDB(t *testing.T, dialect common.DatabaseType, path string) *gorm.DB {
	t.Helper()
	var driver gorm.Dialector
	switch dialect {
	case common.DatabaseTypeSQLite:
		driver = sqlite.Open(path + "?_pragma=busy_timeout(30000)&_pragma=journal_mode(WAL)&_txlock=immediate")
	case common.DatabaseTypeMySQL:
		driver = mysql.Open(path)
	case common.DatabaseTypePostgreSQL:
		driver = postgres.New(postgres.Config{DSN: path, PreferSimpleProtocol: true})
	}
	db, err := gorm.Open(driver, &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, conn.Close()) })
	return db
}

func TestStorageEncryption(t *testing.T) {
	for _, tc := range []struct {
		dialect common.DatabaseType
		dsn     string
	}{
		{common.DatabaseTypeSQLite, filepath.Join(t.TempDir(), "storage.db")},
		{common.DatabaseTypeMySQL, os.Getenv("TEST_STORAGE_MYSQL_DSN")},
		{common.DatabaseTypePostgreSQL, os.Getenv("TEST_STORAGE_POSTGRES_DSN")},
	} {
		t.Run(string(tc.dialect), func(t *testing.T) {
			if tc.dsn == "" {
				t.Skip("requires an empty, dedicated TEST_STORAGE_MYSQL_DSN or TEST_STORAGE_POSTGRES_DSN")
			}
			previous := common.MainDatabaseType()
			common.SetMainDatabaseType(tc.dialect)
			t.Cleanup(func() { common.SetMainDatabaseType(previous) })
			db := openStorageTestDB(t, tc.dialect, tc.dsn)
			peer := openStorageTestDB(t, tc.dialect, tc.dsn)
			tables, err := db.Migrator().GetTables()
			require.NoError(t, err)
			require.Empty(t, tables, "storage tests require a disposable empty database")
			t.Cleanup(func() {
				assert.NoError(t, db.Migrator().DropTable(&storageFixture{}, &encryptionKey{}, &encryptionState{}, &SystemTask{}))
			})
			require.NoError(t, db.AutoMigrate(&SystemTask{}, &storageFixture{}))
			early, err := OpenStorageEncryption(peer, false, "")
			require.NoError(t, err)
			assert.False(t, db.Migrator().HasTable(&encryptionState{}))
			initial := []storageFixture{{1, 0, "enc:v1:literal"}, {3, 0, ""}, {7, 0, "测试:legacy"}}
			require.NoError(t, db.Create(&initial).Error)
			assert.Zero(t, early.Generation())
			_, err = early.Encrypt(StorageField{"fixture.secret", "1"}, "waiting")
			assert.ErrorIs(t, err, errStorageMetadata)
			var writers [2]*StorageEncryption
			var errs [2]error
			var wg sync.WaitGroup
			start := make(chan struct{})
			for i, conn := range []*gorm.DB{db, peer} {
				wg.Go(func() {
					<-start
					writers[i], errs[i] = OpenStorageEncryption(conn, true, "")
				})
			}
			close(start)
			wg.Wait()
			require.NoError(t, errs[0])
			require.NoError(t, errs[1])
			ctx := t.Context()
			require.NoError(t, early.Reload(ctx))
			first := writers[0].snapshot()
			require.Equal(t, first.active, writers[1].snapshot().active)
			require.Equal(t, first.active, early.snapshot().active)
			var rows []storageFixture
			require.NoError(t, db.Order("id").Find(&rows).Error)
			assert.Equal(t, initial, rows)
			adapter := storageFixture{}
			cursor, err := writers[0].ConvertBatch(ctx, adapter, "fixture.secret", 1, 0, 2)
			require.NoError(t, err)
			require.Equal(t, int64(3), cursor)
			require.NoError(t, db.Order("id").Find(&rows).Error)
			assert.NotEqual(t, initial[0].Value, rows[0].Value)
			assert.Equal(t, initial[2], rows[2])
			ciphertext := rows[0]
			for i, w := range writers {
				wg.Go(func() { errs[i] = w.Rotate(ctx, 1) })
			}
			wg.Wait()
			if errs[0] != nil {
				errs[0], errs[1] = errs[1], errs[0]
			}
			require.NoError(t, errs[0])
			require.ErrorIs(t, errs[1], errStorageChanged)
			restarted, err := OpenStorageEncryption(peer, true, "")
			require.NoError(t, err)
			require.Len(t, restarted.snapshot().keys, 2)
			var tasks int64
			require.NoError(t, db.Model(&SystemTask{}).Where("type = ?", SyncTaskType(SyncTopicStorageEncryption)).Count(&tasks).Error)
			assert.Equal(t, int64(2), tasks)
			cursor, err = restarted.ConvertBatch(ctx, adapter, "fixture.secret", 1, cursor, 2)
			require.NoError(t, err)
			assert.Equal(t, int64(7), cursor)
			_, err = restarted.ConvertBatch(ctx, adapter, "fixture.secret", 1, 0, 3)
			require.NoError(t, err)
			require.NoError(t, db.Order("id").Find(&rows).Error)
			assert.Equal(t, ciphertext, rows[0], "replaying a page must preserve existing ciphertext")
			for i, id := range []string{"1", "3", "7"} {
				require.Equal(t, 1, rows[i].Version)
				plain, err := early.Decrypt(ctx, StorageField{"fixture.secret", id}, StorageValue{rows[i].Version, rows[i].Value})
				require.NoError(t, err)
				assert.Equal(t, initial[i].Value, plain)
			}
			assert.Equal(t, restarted.snapshot().active, early.snapshot().active, "unknown keys refresh before the next sync tick")
			// A corrupt second record must roll back the first and retain the cursor.
			require.NoError(t, db.Model(&storageFixture{}).Where("id = ?", 3).Update("value", "damaged").Error)
			cursor, err = restarted.ConvertBatch(ctx, adapter, "fixture.secret", 0, 0, 3)
			require.ErrorIs(t, err, errStorageField)
			assert.Zero(t, cursor)
			var check storageFixture
			require.NoError(t, db.Take(&check, 1).Error)
			assert.Equal(t, ciphertext, check)
			require.NoError(t, db.Model(&storageFixture{}).Where("id = ?", 3).Update("value", rows[1].Value).Error)
			_, err = restarted.ConvertBatch(ctx, adapter, "fixture.secret", 0, 0, 3)
			require.NoError(t, err)
			require.NoError(t, db.Order("id").Find(&rows).Error)
			assert.Equal(t, initial, rows)
			require.NoError(t, db.Model(&encryptionState{}).Where("id = ?", 1).Update("generation", 1).Error)
			_, err = OpenStorageEncryption(db, true, "")
			assert.ErrorIs(t, err, errStorageMetadata, "unreferenced newer keys must not be ignored")
			require.NoError(t, db.Model(&encryptionState{}).Where("id = ?", 1).Update("generation", 2).Error)
			require.NoError(t, db.Delete(&encryptionKey{}, 1).Error)
			assert.ErrorIs(t, restarted.Rotate(ctx, 2), errStorageMetadata)
			assert.Equal(t, int64(2), restarted.Generation())
			_, err = OpenStorageEncryption(db, true, "")
			assert.ErrorIs(t, err, errStorageMetadata, "missing historical keys must not be regenerated")
			require.NoError(t, db.Delete(&encryptionState{}, 1).Error)
			_, err = OpenStorageEncryption(db, true, "")
			assert.ErrorIs(t, err, errStorageMetadata, "orphan keys must not be replaced")
			require.NoError(t, db.Delete(&encryptionKey{}, 2).Error)
			_, err = OpenStorageEncryption(db, true, "")
			assert.ErrorIs(t, err, errStorageMetadata, "an existing sync watermark rules out a fresh installation")
		})
	}
}

func TestStorageEncryptionKeyFileAndFieldBinding(t *testing.T) {
	dir := t.TempDir()
	db := openStorageTestDB(t, common.DatabaseTypeSQLite, filepath.Join(dir, "keys.db"))
	require.NoError(t, db.AutoMigrate(&SystemTask{}, &encryptionState{}))
	waiting, err := OpenStorageEncryption(db, false, "")
	require.NoError(t, err)
	assert.Zero(t, waiting.Generation(), "a follower can start while the master is creating tables")
	var output bytes.Buffer
	debug := db.Session(&gorm.Session{Logger: logger.New(log.New(&output, "", 0), logger.Config{LogLevel: logger.Info})})
	keyFile := filepath.Join(dir, "wrapping-key")
	key := hex.EncodeToString(bytes.Repeat([]byte{0x42}, 32))
	require.NoError(t, os.WriteFile(keyFile, []byte(key+"\n"), 0600))
	store, err := OpenStorageEncryption(debug, true, keyFile)
	require.NoError(t, err)
	var k encryptionKey
	require.NoError(t, db.Take(&k).Error)
	assert.NotContains(t, output.String(), k.Material)
	assert.NotContains(t, output.String(), key)
	ctx := t.Context()
	field := StorageField{"test:secret", "1"}
	sealed, err := store.Encrypt(field, "payload")
	require.NoError(t, err)
	legacy, err := store.Decrypt(ctx, field, StorageValue{Value: sealed.Value})
	require.NoError(t, err)
	assert.Equal(t, sealed.Value, legacy)
	for _, tc := range []struct {
		field StorageField
		value StorageValue
	}{
		{StorageField{"test:secret", "2"}, sealed},
		{StorageField{"test", "secret:1"}, sealed},
		{field, StorageValue{1, sealed.Value + "AA"}},
		{field, StorageValue{2, sealed.Value}},
		{field, StorageValue{1, "plaintext"}},
		{field, StorageValue{1, strings.Replace(sealed.Value, k.KeyID, common.GetUUID(), 1)}},
	} {
		plain, err := store.Decrypt(ctx, tc.field, tc.value)
		assert.ErrorIs(t, err, errStorageField)
		assert.Empty(t, plain)
	}
	_, err = OpenStorageEncryption(db, true, "")
	assert.ErrorIs(t, err, errStorageKey)
	for _, bad := range []string{"invalid", strings.Repeat("01", 32)} {
		require.NoError(t, os.WriteFile(keyFile, []byte(bad), 0600))
		_, err = OpenStorageEncryption(db, true, keyFile)
		require.Error(t, err)
	}
	require.NoError(t, os.WriteFile(keyFile, []byte(key), 0600))
	reopened, err := OpenStorageEncryption(db, false, keyFile)
	require.NoError(t, err)
	plain, err := reopened.Decrypt(ctx, field, sealed)
	require.NoError(t, err)
	assert.Equal(t, "payload", plain)
	for _, fields := range []map[string]any{{"phase": "active"}, {"version": 2}, {"store_id": common.GetUUID()}, {"protection": storageDatabase}} {
		err := db.Transaction(func(tx *gorm.DB) error {
			require.NoError(t, tx.Model(&encryptionState{}).Where("id = ?", 1).Updates(fields).Error)
			_, err := OpenStorageEncryption(tx, true, keyFile)
			assert.Error(t, err)
			return gorm.ErrInvalidTransaction
		})
		require.ErrorIs(t, err, gorm.ErrInvalidTransaction)
	}
	require.NoError(t, db.Model(&encryptionKey{}).Where("generation = ?", 1).Update("material", "bad").Error)
	_, err = OpenStorageEncryption(db, true, keyFile)
	assert.ErrorIs(t, err, errStorageKey)
}
