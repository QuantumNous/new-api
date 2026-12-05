package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const updateOptionErrorTestKey = "TestUpdateOptionWriteError"

// setupUpdateOptionErrorTest points DB at a fresh in-memory database, writes
// one value through UpdateOption, and restores the globals afterwards.
func setupUpdateOptionErrorTest(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	previousDB := DB
	DB = db
	t.Cleanup(func() {
		DB = previousDB
		assert.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(&Option{}, &SystemTask{}))

	common.OptionMapRWMutex.Lock()
	if common.OptionMap == nil {
		common.OptionMap = map[string]string{}
	}
	previous, existed := common.OptionMap[updateOptionErrorTestKey]
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		defer common.OptionMapRWMutex.Unlock()
		if existed {
			common.OptionMap[updateOptionErrorTestKey] = previous
		} else {
			delete(common.OptionMap, updateOptionErrorTestKey)
		}
	})

	require.NoError(t, UpdateOption(updateOptionErrorTestKey, "saved"))
	return db
}

// assertUpdateOptionLeftNoTrace checks what a failed write must not do:
// change the in-memory value of this node, or tell the other nodes to reload.
func assertUpdateOptionLeftNoTrace(t *testing.T, db *gorm.DB) {
	t.Helper()
	common.OptionMapRWMutex.RLock()
	value := common.OptionMap[updateOptionErrorTestKey]
	common.OptionMapRWMutex.RUnlock()
	assert.Equal(t, "saved", value, "a failed write leaves the in-memory value unchanged")

	var syncTasks int64
	require.NoError(t, db.Model(&SystemTask{}).Where("type = ?", SyncTaskType(SyncTopicOptions)).Count(&syncTasks).Error)
	assert.EqualValues(t, 1, syncTasks, "a failed write adds no sync task")
}

// A failed write to the options table must reach the caller. It must not
// change the in-memory value of this node, and it must not tell the other
// nodes to reload. Here the table is gone, so the read before the write fails.
func TestUpdateOptionReturnsDatabaseWriteError(t *testing.T) {
	db := setupUpdateOptionErrorTest(t)

	// Every later statement on the options table fails.
	require.NoError(t, db.Migrator().DropTable(&Option{}))

	assert.Error(t, UpdateOption(updateOptionErrorTestKey, "lost"), "UpdateOption returns the database error")
	assertUpdateOptionLeftNoTrace(t, db)
}

// The same when only the write itself fails: the row is found, and the update
// is rejected. Dropping the table cannot tell this case apart, because the
// read fails first.
func TestUpdateOptionReturnsSaveError(t *testing.T) {
	db := setupUpdateOptionErrorTest(t)

	require.NoError(t, db.Exec(`CREATE TRIGGER options_reject_update BEFORE UPDATE ON options BEGIN SELECT RAISE(ABORT, 'update rejected'); END`).Error)

	assert.Error(t, UpdateOption(updateOptionErrorTestKey, "lost"), "UpdateOption returns the error of the update")
	assertUpdateOptionLeftNoTrace(t, db)

	var stored Option
	require.NoError(t, db.First(&stored, "key = ?", updateOptionErrorTestKey).Error)
	assert.Equal(t, "saved", stored.Value, "the stored value is unchanged")
}
