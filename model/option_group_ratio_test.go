package model

import (
	"errors"
	"maps"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func useRatioOptionTestDB(t *testing.T, dialect string) *gorm.DB {
	t.Helper()
	db := useSystemTaskMatrixDB(t, dialect)
	previousSnapshot := CurrentRequestPolicy()
	previousType := common.MainDatabaseType()
	previousGroupRatio := ratio_setting.GroupRatio2JSONString()
	previousGroupGroupRatio := ratio_setting.GroupGroupRatio2JSONString()
	common.OptionMapRWMutex.RLock()
	previousOptionMap := maps.Clone(common.OptionMap)
	common.OptionMapRWMutex.RUnlock()

	common.SetMainDatabaseType(common.DatabaseType(dialect))
	initCol()
	require.NoError(t, db.AutoMigrate(&Option{}))
	common.OptionMapRWMutex.Lock()
	common.OptionMap = map[string]string{
		groupRatioOptionKey:           previousGroupRatio,
		groupRatioAliasOptionKey:      previousGroupRatio,
		groupGroupRatioOptionKey:      previousGroupGroupRatio,
		groupGroupRatioAliasOptionKey: previousGroupGroupRatio,
	}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		requestPolicySnapshot.Store(previousSnapshot)
		common.SetMainDatabaseType(previousType)
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousGroupRatio))
		require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(previousGroupGroupRatio))
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptionMap
		common.OptionMapRWMutex.Unlock()
		initCol()
		require.NoError(t, db.Migrator().DropTable(&Option{}))
	})
	return db
}

func requireOptionRowValue(t *testing.T, db *gorm.DB, key string) string {
	t.Helper()
	var option Option
	require.NoError(t, db.Where(&Option{Key: key}).First(&option).Error)
	return option.Value
}

func requireOptionMapValue(t *testing.T, key string) string {
	t.Helper()
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return common.OptionMap[key]
}

func failRatioAliasUpdate(t *testing.T, db *gorm.DB) error {
	t.Helper()
	failure := errors.New("alias update failed")
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register("test:fail_alias", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(map[string]any); ok {
			tx.AddError(failure)
		}
	}))
	return failure
}

func TestGroupRatioLoadPrefersPrimaryAndKeepsAliasInSync(t *testing.T) {
	updated := `{"default":1,"vip":0.8,"补偿分组":0.15,"其他分组":1.25,"免费分组":0}`
	stale := `{"default":1,"vip":0.8,"补偿分组":0,"其他分组":1.25,"免费分组":0}`
	expected := map[string]float64{
		"default": 1,
		"vip":     0.8,
		"补偿分组":    0.15,
		"其他分组":    1.25,
		"免费分组":    0,
	}

	for _, tc := range []struct {
		name  string
		order []Option
	}{
		{
			name: "alias after primary",
			order: []Option{
				{Key: groupRatioOptionKey, Value: updated},
				{Key: groupRatioAliasOptionKey, Value: stale},
			},
		},
		{
			name: "alias before primary",
			order: []Option{
				{Key: groupRatioAliasOptionKey, Value: stale},
				{Key: groupRatioOptionKey, Value: updated},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := useRatioOptionTestDB(t, "sqlite")
			for i := range tc.order {
				require.NoError(t, db.Create(&tc.order[i]).Error)
			}

			require.NoError(t, LoadOptionsFromDatabase())
			assert.Equal(t, expected, ratio_setting.GetGroupRatioCopy())
			assert.Equal(t, updated, requireOptionMapValue(t, groupRatioOptionKey))
			assert.Equal(t, updated, requireOptionMapValue(t, groupRatioAliasOptionKey))

			next := `{"default":1,"vip":0.8,"补偿分组":0.1,"其他分组":1.25,"免费分组":0}`
			require.NoError(t, UpdateOption(groupRatioOptionKey, next))
			assert.Equal(t, next, requireOptionRowValue(t, db, groupRatioOptionKey))
			assert.Equal(t, next, requireOptionRowValue(t, db, groupRatioAliasOptionKey))
			assert.Equal(t, next, requireOptionMapValue(t, groupRatioOptionKey))
			assert.Equal(t, next, requireOptionMapValue(t, groupRatioAliasOptionKey))

			expectedNext := maps.Clone(expected)
			expectedNext["补偿分组"] = 0.1
			assert.Equal(t, expectedNext, ratio_setting.GetGroupRatioCopy())

			require.NoError(t, LoadOptionsFromDatabase())
			require.NoError(t, LoadOptionsFromDatabase())
			assert.Equal(t, expectedNext, ratio_setting.GetGroupRatioCopy())

			// A stale legacy row from another instance must not override the
			// authoritative option on reload or periodic sync.
			require.NoError(t, db.Model(&Option{}).
				Where(&Option{Key: groupRatioAliasOptionKey}).
				Update("value", stale).Error)
			require.NoError(t, LoadOptionsFromDatabase())
			assert.Equal(t, expectedNext, ratio_setting.GetGroupRatioCopy())
			assert.Equal(t, next, requireOptionMapValue(t, groupRatioOptionKey))
			assert.Equal(t, next, requireOptionMapValue(t, groupRatioAliasOptionKey))
		})
	}
}

func TestGroupRatioSaveWithoutAliasDoesNotCreateOne(t *testing.T) {
	db := useRatioOptionTestDB(t, "sqlite")
	updated := `{"default":1,"vip":0.8,"补偿分组":0.15,"其他分组":1.25}`

	require.NoError(t, UpdateOption(groupRatioOptionKey, updated))
	assert.Equal(t, updated, requireOptionRowValue(t, db, groupRatioOptionKey))
	assert.Equal(t, updated, requireOptionMapValue(t, groupRatioOptionKey))
	assert.Equal(t, updated, requireOptionMapValue(t, groupRatioAliasOptionKey))
	assert.Equal(t, map[string]float64{
		"default": 1,
		"vip":     0.8,
		"补偿分组":    0.15,
		"其他分组":    1.25,
	}, ratio_setting.GetGroupRatioCopy())

	var alias Option
	err := db.Where(&Option{Key: groupRatioAliasOptionKey}).First(&alias).Error
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)

	require.NoError(t, LoadOptionsFromDatabase())
	require.NoError(t, LoadOptionsFromDatabase())
	assert.Equal(t, 0.15, ratio_setting.GetGroupRatio("补偿分组"))
	assert.Equal(t, updated, requireOptionMapValue(t, groupRatioOptionKey))
	assert.Equal(t, updated, requireOptionMapValue(t, groupRatioAliasOptionKey))
	assert.ErrorIs(t, db.Where(&Option{Key: groupRatioAliasOptionKey}).First(&alias).Error, gorm.ErrRecordNotFound)
}

func TestGroupRatioAliasUpdateAndBulkSyncPrimary(t *testing.T) {
	db := useRatioOptionTestDB(t, "sqlite")
	viaAlias := `{"default":1,"vip":0.8,"补偿分组":0.2}`
	require.NoError(t, UpdateOption(groupRatioAliasOptionKey, viaAlias))
	assert.Equal(t, viaAlias, requireOptionRowValue(t, db, groupRatioOptionKey))
	var count int64
	require.NoError(t, db.Model(&Option{}).Count(&count).Error)
	assert.Equal(t, int64(1), count)
	require.NoError(t, db.Create(&Option{Key: groupRatioAliasOptionKey, Value: viaAlias}).Error)
	assert.Equal(t, 0.2, ratio_setting.GetGroupRatio("补偿分组"))

	viaBulk := `{"default":1,"vip":0.8,"补偿分组":0.25}`
	require.NoError(t, UpdateOptionsBulk(map[string]string{
		groupRatioOptionKey:      viaBulk,
		groupRatioAliasOptionKey: `{ "补偿分组": 0.250, "default": 1.0, "vip": 0.8 }`,
	}))
	assert.Equal(t, viaBulk, requireOptionRowValue(t, db, groupRatioOptionKey))
	assert.Equal(t, viaBulk, requireOptionRowValue(t, db, groupRatioAliasOptionKey))
	assert.Equal(t, viaBulk, requireOptionMapValue(t, groupRatioOptionKey))
	assert.Equal(t, viaBulk, requireOptionMapValue(t, groupRatioAliasOptionKey))
	assert.Equal(t, 0.25, ratio_setting.GetGroupRatio("补偿分组"))
}

func TestGroupRatioRejectsInvalidValuesWithoutPartialWrites(t *testing.T) {
	db := useRatioOptionTestDB(t, "sqlite")
	initial := `{"default":1,"补偿分组":0.15}`
	require.NoError(t, UpdateOption(groupRatioOptionKey, initial))

	for _, invalid := range []string{"", "null", `{"补偿分组":-0.1}`, `{"补偿分组":"bad"}`} {
		t.Run(invalid, func(t *testing.T) {
			require.Error(t, UpdateOption(groupRatioOptionKey, invalid))
			assert.Equal(t, initial, requireOptionRowValue(t, db, groupRatioOptionKey))
			assert.Equal(t, 0.15, ratio_setting.GetGroupRatio("补偿分组"))
			assert.Equal(t, initial, requireOptionMapValue(t, groupRatioOptionKey))
		})
	}

	for _, alias := range []string{`{"default":1,"补偿分组":0.3}`, `{"default":`} {
		require.Error(t, UpdateOptionsBulk(map[string]string{
			groupRatioOptionKey:      `{"default":1,"补偿分组":0.2}`,
			groupRatioAliasOptionKey: alias,
		}))
	}
	assert.Equal(t, initial, requireOptionRowValue(t, db, groupRatioOptionKey))
	assert.Equal(t, 0.15, ratio_setting.GetGroupRatio("补偿分组"))
}

func TestGroupGroupRatioLoadPrefersPrimaryAndSyncsAlias(t *testing.T) {
	db := useRatioOptionTestDB(t, "sqlite")
	primary := `{"vip":{"vip":0.9},"svip":{"vip":0.8}}`
	alias := `{"vip":{"vip":0},"svip":{"vip":0.8}}`
	require.NoError(t, db.Create(&Option{Key: groupGroupRatioOptionKey, Value: primary}).Error)
	require.NoError(t, db.Create(&Option{Key: groupGroupRatioAliasOptionKey, Value: alias}).Error)

	require.NoError(t, LoadOptionsFromDatabase())
	ratio, ok := ratio_setting.GetGroupGroupRatio("vip", "vip")
	require.True(t, ok)
	assert.Equal(t, 0.9, ratio)
	assert.Equal(t, primary, requireOptionMapValue(t, groupGroupRatioOptionKey))
	assert.Equal(t, primary, requireOptionMapValue(t, groupGroupRatioAliasOptionKey))

	next := `{"vip":{"vip":0.7},"svip":{"vip":0.8}}`
	require.NoError(t, UpdateOption(groupGroupRatioOptionKey, next))
	assert.Equal(t, next, requireOptionRowValue(t, db, groupGroupRatioOptionKey))
	assert.Equal(t, next, requireOptionRowValue(t, db, groupGroupRatioAliasOptionKey))

	require.NoError(t, LoadOptionsFromDatabase())
	ratio, ok = ratio_setting.GetGroupGroupRatio("vip", "vip")
	require.True(t, ok)
	assert.Equal(t, 0.7, ratio)
}

func TestGroupRatioReloadLegacyNullClearsMaps(t *testing.T) {
	db := useRatioOptionTestDB(t, "sqlite")
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"old":0.5}`))
	require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(`{"vip":{"old":0.8}}`))
	rows := []Option{
		{Key: groupRatioAliasOptionKey, Value: `null`},
		{Key: groupGroupRatioOptionKey, Value: ` null `},
		{Key: groupGroupRatioAliasOptionKey, Value: `{"vip":{"old":0.9}}`},
	}
	require.NoError(t, db.Create(&rows).Error)
	require.NoError(t, LoadOptionsFromDatabase())
	assert.Empty(t, ratio_setting.GetGroupRatioCopy())
	assert.JSONEq(t, `{}`, ratio_setting.GroupGroupRatio2JSONString())
	for _, row := range rows {
		assert.Equal(t, `{}`, requireOptionMapValue(t, row.Key))
		assert.Equal(t, row.Value, requireOptionRowValue(t, db, row.Key))
		require.Error(t, UpdateOption(row.Key, `null`))
	}
}

func TestGroupRatioReloadPreservesValidOverrides(t *testing.T) {
	db := useRatioOptionTestDB(t, "sqlite")
	rows := []Option{
		{Key: groupRatioOptionKey, Value: `{"vip":0.8,"free":0,"bad":-1,"empty":null}`},
		{Key: groupRatioAliasOptionKey, Value: `{"vip":1}`},
		{Key: groupGroupRatioOptionKey, Value: `{"vip":{"default":0.5,"free":0,"bad":-1},"old":null}`},
	}
	require.NoError(t, db.Create(&rows).Error)
	for range 2 {
		require.NoError(t, LoadOptionsFromDatabase())
		assert.JSONEq(t, `{"vip":0.8,"free":0}`, ratio_setting.GroupRatio2JSONString())
		assert.JSONEq(t, `{"vip":{"default":0.5,"free":0}}`, ratio_setting.GroupGroupRatio2JSONString())
		assert.JSONEq(t, ratio_setting.GroupRatio2JSONString(), requireOptionMapValue(t, groupRatioAliasOptionKey))
	}
	for _, row := range rows {
		assert.Equal(t, row.Value, requireOptionRowValue(t, db, row.Key))
	}
	require.Error(t, UpdateOption(groupGroupRatioOptionKey, rows[2].Value))
	require.Error(t, UpdateOption(groupRatioOptionKey, `{"vip":null}`))
	require.NoError(t, db.Model(&Option{}).Where(&Option{Key: groupRatioOptionKey}).Update("value", "{").Error)
	require.Error(t, LoadOptionsFromDatabase())
	assert.Equal(t, 0.8, ratio_setting.GetGroupRatio("vip"))
}

func TestGroupRatioDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := useRatioOptionTestDB(t, dialect)
			old := `{"free":0,"vip":0.5}`
			next := `{"free":0,"vip":0.15}`
			require.NoError(t, db.Create(&Option{Key: groupRatioAliasOptionKey, Value: old}).Error)
			require.NoError(t, LoadOptionsFromDatabase())
			assert.Equal(t, 0.5, ratio_setting.GetGroupRatio("vip"))
			assert.Equal(t, old, requireOptionMapValue(t, groupRatioOptionKey))
			previousRetries := common.RetryTimes
			t.Cleanup(func() { common.RetryTimes = previousRetries })
			require.NoError(t, UpdateOptionsBulk(map[string]string{
				"RetryTimes":             "2",
				groupRatioOptionKey:      next,
				groupRatioAliasOptionKey: `{"vip":0.150, "free":0}`,
			}))
			assert.Equal(t, 2, CurrentRequestPolicy().RetryTimes)
			require.NoError(t, db.Model(&Option{}).Where(&Option{Key: groupRatioAliasOptionKey}).Update("value", old).Error)
			require.NoError(t, LoadOptionsFromDatabase())
			assert.Equal(t, 0.15, ratio_setting.GetGroupRatio("vip"))
			require.NoError(t, UpdateOption(groupRatioOptionKey, next))
			failure := failRatioAliasUpdate(t, db)
			require.ErrorIs(t, UpdateOption(groupRatioOptionKey, old), failure)
			for _, key := range []string{groupRatioOptionKey, groupRatioAliasOptionKey} {
				assert.Equal(t, next, requireOptionRowValue(t, db, key))
				assert.Equal(t, next, requireOptionMapValue(t, key))
			}
			assert.Equal(t, 0.15, ratio_setting.GetGroupRatio("vip"))
		})
	}
}

func TestGroupRatioPasskeyBatchDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := useRatioOptionTestDB(t, dialect)
			settings := system_setting.GetPasskeySettings()
			previous, address := *settings, system_setting.ServerAddress
			t.Cleanup(func() { *settings, system_setting.ServerAddress = previous, address })
			system_setting.ServerAddress = "https://example.com"
			*settings = system_setting.PasskeySettings{RPID: "example.com", Origins: "https://example.com,https://login.example.com"}
			old, next := `{"vip":{"default":0.5}}`, `{"vip":{"default":0.1}}`
			require.NoError(t, db.Create(&Option{Key: groupGroupRatioAliasOptionKey, Value: old}).Error)
			require.NoError(t, LoadOptionsFromDatabase())
			batch := map[string]string{"passkey.rp_id": "login.example.com", groupGroupRatioAliasOptionKey: next}
			_, err := UpdatePasskeyDomainOptions(batch, true, "")
			require.NoError(t, err)
			assert.Equal(t, "example.com", settings.RPID)
			assert.Equal(t, old, requireOptionRowValue(t, db, groupGroupRatioAliasOptionKey))
			assert.Equal(t, old, requireOptionMapValue(t, groupGroupRatioOptionKey))
			require.NoError(t, UpdateOptionsBulk(batch))
			assert.Equal(t, "login.example.com", settings.RPID)
			assert.Equal(t, "example.com", settings.LegacyRPIDs)
			assert.Equal(t, next, requireOptionRowValue(t, db, groupGroupRatioAliasOptionKey))
			assert.NotContains(t, batch, groupGroupRatioOptionKey)
			require.ErrorIs(t, UpdateOptionsBulk(map[string]string{
				"passkey.rp_id": "*.example.com", groupGroupRatioOptionKey: old,
			}), system_setting.ErrPasskeyRPIDInvalid)
			require.NoError(t, db.AutoMigrate(&PasskeyCredential{}))
			t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(&PasskeyCredential{})) })
			legacy := "example.com"
			require.NoError(t, db.Create(&PasskeyCredential{UserID: 1, RPID: &legacy, CredentialID: "existing", PublicKey: "key"}).Error)
			require.ErrorIs(t, UpdateOptionsBulk(map[string]string{
				"passkey.legacy_rp_ids": "", groupGroupRatioOptionKey: old,
			}), ErrPasskeyDomainRemovalConfirmation)
			assert.Equal(t, legacy, requireOptionRowValue(t, db, "passkey.legacy_rp_ids"))
			assert.Equal(t, next, requireOptionRowValue(t, db, groupGroupRatioOptionKey))
			failure := failRatioAliasUpdate(t, db)
			require.ErrorIs(t, UpdateOptionsBulk(map[string]string{
				"passkey.rp_id": "example.com", groupGroupRatioOptionKey: old,
			}), failure)
			assert.Equal(t, "login.example.com", settings.RPID)
			assert.Equal(t, settings.RPID, requireOptionRowValue(t, db, "passkey.rp_id"))
			ratio, ok := ratio_setting.GetGroupGroupRatio("vip", "default")
			require.True(t, ok)
			assert.Equal(t, 0.1, ratio)
			for _, key := range []string{groupGroupRatioOptionKey, groupGroupRatioAliasOptionKey} {
				assert.Equal(t, next, requireOptionRowValue(t, db, key))
				assert.Equal(t, next, requireOptionMapValue(t, key))
			}
		})
	}
}
