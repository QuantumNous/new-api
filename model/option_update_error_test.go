package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// A failed write to the options table must reach the caller. It must not
// change the in-memory value of this node, and it must not tell the other
// nodes to reload.
func TestUpdateOptionReturnsDatabaseWriteError(t *testing.T) {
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

	const key = "TestUpdateOptionWriteError"
	common.OptionMapRWMutex.Lock()
	if common.OptionMap == nil {
		common.OptionMap = map[string]string{}
	}
	previous, existed := common.OptionMap[key]
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		defer common.OptionMapRWMutex.Unlock()
		if existed {
			common.OptionMap[key] = previous
		} else {
			delete(common.OptionMap, key)
		}
	})

	require.NoError(t, UpdateOption(key, "saved"))

	// Every later write to the options table fails.
	require.NoError(t, db.Migrator().DropTable(&Option{}))

	assert.Error(t, UpdateOption(key, "lost"), "UpdateOption returns the database error")

	common.OptionMapRWMutex.RLock()
	value := common.OptionMap[key]
	common.OptionMapRWMutex.RUnlock()
	assert.Equal(t, "saved", value, "a failed write leaves the in-memory value unchanged")

	var syncTasks int64
	require.NoError(t, db.Model(&SystemTask{}).Where("type = ?", SyncTaskType(SyncTopicOptions)).Count(&syncTasks).Error)
	assert.EqualValues(t, 1, syncTasks, "a failed write adds no sync task")
}
