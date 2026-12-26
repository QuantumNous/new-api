package model

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func requireTokenConstraintExists(t *testing.T, db *gorm.DB, constraintName string) {
	t.Helper()
	var count int64
	require.NoError(t, db.Raw(`
SELECT count(*)
FROM pg_catalog.pg_constraint
WHERE conrelid = to_regclass(?)
  AND conname = ?`, "tokens", constraintName).Scan(&count).Error)
	require.EqualValues(t, 1, count)
}

func requireTokenIndexExists(t *testing.T, db *gorm.DB, indexName string) {
	t.Helper()
	var count int64
	require.NoError(t, db.Raw(`
SELECT count(*)
FROM pg_catalog.pg_index AS index_meta
JOIN pg_catalog.pg_class AS index_class
  ON index_class.oid = index_meta.indexrelid
WHERE index_meta.indrelid = to_regclass(?)
  AND index_class.relname = ?`, "tokens", indexName).Scan(&count).Error)
	require.EqualValues(t, 1, count)
}

func testTokenKeyMigrationNonPostgreSQL(t *testing.T, db *gorm.DB) {
	t.Helper()
	tableName := fmt.Sprintf("token_migration_%d", time.Now().UnixNano())
	t.Cleanup(func() { _ = db.Migrator().DropTable(tableName) })

	tableDB := db.Table(tableName)
	require.NoError(t, tableDB.AutoMigrate(&Token{}))
	require.NoError(t, tableDB.Create(&Token{UserId: 1, Key: "preserved-key"}).Error)

	for range 2 {
		require.NoError(t, migrateTokenKeyUniqueness(db))
		require.NoError(t, tableDB.AutoMigrate(&Token{}))
	}

	var preserved Token
	require.NoError(t, tableDB.Where(&Token{Key: "preserved-key"}).First(&preserved).Error)
	assert.Equal(t, 1, preserved.UserId)
	expectedIndex := db.NamingStrategy.IndexName(tableName, "key")
	assert.True(t, db.Migrator().HasIndex(tableName, expectedIndex))
}

func TestMigrateTokenKeyUniquenessSQLite(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	testTokenKeyMigrationNonPostgreSQL(t, db)
}

func TestMigrateTokenKeyUniquenessMySQL(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TEST_MYSQL_DSN"))
	if dsn == "" {
		t.Skip("TEST_MYSQL_DSN is not configured")
	}

	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	testTokenKeyMigrationNonPostgreSQL(t, db)
}

func TestMigrateTokenKeyUniquenessPostgreSQL(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN is not configured")
	}

	db, err := gorm.Open(postgres.New(postgres.Config{
		DSN:                  dsn,
		PreferSimpleProtocol: true,
	}), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })

	tests := []struct {
		name                 string
		prepareOld           func(*testing.T, *gorm.DB)
		expectedError        string
		preservedConstraints []string
		preservedIndexes     []string
	}{
		{name: "fresh"},
		{
			name: "legacy_idx_constraint",
			prepareOld: func(t *testing.T, tx *gorm.DB) {
				t.Helper()
				require.NoError(t, tx.Migrator().DropIndex(&Token{}, tokenKeyIndex))
				require.NoError(t, tx.Exec(
					"ALTER TABLE ? ADD CONSTRAINT ? UNIQUE (?)",
					clause.Table{Name: "tokens"},
					clause.Column{Name: tokenKeyIndex},
					clause.Column{Name: "key"},
				).Error)
			},
		},
		{
			name: "gorm_generated_constraint",
			prepareOld: func(t *testing.T, tx *gorm.DB) {
				t.Helper()
				require.NoError(t, tx.Exec(
					"ALTER TABLE ? ADD CONSTRAINT ? UNIQUE (?)",
					clause.Table{Name: "tokens"},
					clause.Column{Name: gormTokenKeyConstraint},
					clause.Column{Name: "key"},
				).Error)
			},
		},
		{
			name: "postgres_default_constraint_without_target_index",
			prepareOld: func(t *testing.T, tx *gorm.DB) {
				t.Helper()
				require.NoError(t, tx.Migrator().DropIndex(&Token{}, tokenKeyIndex))
				require.NoError(t, tx.Exec(
					"ALTER TABLE ? ADD CONSTRAINT ? UNIQUE (?)",
					clause.Table{Name: "tokens"},
					clause.Column{Name: postgresTokenKeyConstraint},
					clause.Column{Name: "key"},
				).Error)
			},
		},
		{
			name: "non_conflicting_uniqueness_is_preserved",
			prepareOld: func(t *testing.T, tx *gorm.DB) {
				t.Helper()
				require.NoError(t, tx.Exec(
					"ALTER TABLE ? ADD CONSTRAINT ? UNIQUE (?)",
					clause.Table{Name: "tokens"},
					clause.Column{Name: postgresTokenKeyConstraint},
					clause.Column{Name: "key"},
				).Error)
				require.NoError(t, tx.Exec(
					"ALTER TABLE ? ADD CONSTRAINT ? UNIQUE (?, ?)",
					clause.Table{Name: "tokens"},
					clause.Column{Name: "keep_tokens_key_user_id"},
					clause.Column{Name: "key"},
					clause.Column{Name: "user_id"},
				).Error)
				require.NoError(t, tx.Exec(
					"CREATE UNIQUE INDEX ? ON ? (?) WHERE user_id > 0",
					clause.Column{Name: "keep_tokens_partial_key"},
					clause.Table{Name: "tokens"},
					clause.Column{Name: "key"},
				).Error)
			},
			preservedConstraints: []string{"keep_tokens_key_user_id"},
			preservedIndexes:     []string{"keep_tokens_partial_key"},
		},
		{
			name: "arbitrary_constraint_is_rejected",
			prepareOld: func(t *testing.T, tx *gorm.DB) {
				t.Helper()
				require.NoError(t, tx.Exec(
					"ALTER TABLE ? ADD CONSTRAINT ? UNIQUE (?)",
					clause.Table{Name: "tokens"},
					clause.Column{Name: "keep_tokens_key_unique"},
					clause.Column{Name: "key"},
				).Error)
			},
			expectedError:        "unsupported unique constraint",
			preservedConstraints: []string{"keep_tokens_key_unique"},
		},
		{
			name: "deferrable_constraint_is_rejected",
			prepareOld: func(t *testing.T, tx *gorm.DB) {
				t.Helper()
				require.NoError(t, tx.Migrator().DropIndex(&Token{}, tokenKeyIndex))
				require.NoError(t, tx.Exec(
					"ALTER TABLE ? ADD CONSTRAINT ? UNIQUE (?) DEFERRABLE INITIALLY DEFERRED",
					clause.Table{Name: "tokens"},
					clause.Column{Name: postgresTokenKeyConstraint},
					clause.Column{Name: "key"},
				).Error)
			},
			expectedError:        "unsupported definition",
			preservedConstraints: []string{postgresTokenKeyConstraint},
		},
		{
			name: "invalid_target_index_is_rejected",
			prepareOld: func(t *testing.T, tx *gorm.DB) {
				t.Helper()
				require.NoError(t, tx.Migrator().DropIndex(&Token{}, tokenKeyIndex))
				require.NoError(t, tx.Exec(
					"CREATE INDEX ? ON ? (?)",
					clause.Column{Name: tokenKeyIndex},
					clause.Table{Name: "tokens"},
					clause.Column{Name: "key"},
				).Error)
				require.NoError(t, tx.Exec(
					"ALTER TABLE ? ADD CONSTRAINT ? UNIQUE (?)",
					clause.Table{Name: "tokens"},
					clause.Column{Name: postgresTokenKeyConstraint},
					clause.Column{Name: "key"},
				).Error)
			},
			expectedError:        "unexpected definition",
			preservedConstraints: []string{postgresTokenKeyConstraint},
			preservedIndexes:     []string{tokenKeyIndex},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			tx := db.Begin()
			require.NoError(t, tx.Error)
			t.Cleanup(func() { _ = tx.Rollback().Error })

			schemaName := fmt.Sprintf("token_migration_%d", time.Now().UnixNano())
			require.NoError(t, tx.Exec(
				"CREATE SCHEMA ?",
				clause.Table{Name: schemaName},
			).Error)
			require.NoError(t, tx.Exec(
				"SET LOCAL search_path TO ?",
				clause.Table{Name: schemaName},
			).Error)

			require.NoError(t, migrateTokenKeyUniqueness(tx))
			require.NoError(t, tx.AutoMigrate(&Token{}))
			original := Token{UserId: 1, Key: "preserved-key", Name: "preserve me"}
			require.NoError(t, tx.Create(&original).Error)
			if test.prepareOld != nil {
				test.prepareOld(t, tx)
			}

			if test.expectedError != "" {
				err := migrateTokenKeyUniqueness(tx)
				require.Error(t, err)
				assert.Contains(t, err.Error(), test.expectedError)
				for _, constraintName := range test.preservedConstraints {
					requireTokenConstraintExists(t, tx, constraintName)
				}
				for _, indexName := range test.preservedIndexes {
					requireTokenIndexExists(t, tx, indexName)
				}
				return
			}

			for range 2 {
				require.NoError(t, migrateTokenKeyUniqueness(tx))
				require.NoError(t, tx.AutoMigrate(&Token{}))
			}

			var preserved Token
			require.NoError(t, tx.First(&preserved, original.Id).Error)
			assert.Equal(t, original.Key, preserved.Key)
			assert.Equal(t, original.Name, preserved.Name)

			constraints, err := inspectTokenKeyUniqueConstraints(tx, "tokens")
			require.NoError(t, err)
			assert.Empty(t, constraints)
			targetIndex, err := inspectTokenKeyIndex(tx, "tokens")
			require.NoError(t, err)
			assert.True(t, targetIndex.standaloneValid)
			for _, constraintName := range test.preservedConstraints {
				requireTokenConstraintExists(t, tx, constraintName)
			}
			for _, indexName := range test.preservedIndexes {
				requireTokenIndexExists(t, tx, indexName)
			}

			duplicateError := tx.Transaction(func(duplicateTx *gorm.DB) error {
				return duplicateTx.Create(&Token{UserId: 2, Key: original.Key}).Error
			})
			require.Error(t, duplicateError)

			var totalRows int64
			require.NoError(t, tx.Model(&Token{}).Count(&totalRows).Error)
			assert.EqualValues(t, 1, totalRows)
		})
	}
}

// legacyAllowIpsToken models a tokens table created before auto_groups and
// allow_user_quota_query existed. It does not embed Token on purpose, so the
// upgrade test starts without those columns.
type legacyAllowIpsToken struct {
	Id                 int            `json:"id"`
	UserId             int            `json:"user_id" gorm:"index"`
	Key                string         `json:"key" gorm:"type:varchar(128);uniqueIndex"`
	Status             int            `json:"status" gorm:"default:1"`
	Name               string         `json:"name" gorm:"index"`
	CreatedTime        int64          `json:"created_time" gorm:"bigint"`
	AccessedTime       int64          `json:"accessed_time" gorm:"bigint"`
	ExpiredTime        int64          `json:"expired_time" gorm:"bigint;default:-1"`
	RemainQuota        int            `json:"remain_quota" gorm:"default:0"`
	UnlimitedQuota     bool           `json:"unlimited_quota"`
	ModelLimitsEnabled bool           `json:"model_limits_enabled"`
	ModelLimits        string         `json:"model_limits" gorm:"type:text"`
	AllowIps           *string        `json:"allow_ips" gorm:"default:''"`
	UsedQuota          int            `json:"used_quota" gorm:"default:0"`
	Group              string         `json:"group" gorm:"default:''"`
	CrossGroupRetry    bool           `json:"cross_group_retry"`
	DeletedAt          gorm.DeletedAt `gorm:"index"`
}

func (legacyAllowIpsToken) TableName() string {
	return "tokens"
}

func sqliteTokenColumnInfo(t *testing.T, db *gorm.DB, columnName string) sqliteTokenColumn {
	t.Helper()

	var columns []sqliteTokenColumn
	require.NoError(t, db.Raw("PRAGMA table_info(tokens)").Scan(&columns).Error)
	for _, column := range columns {
		if column.Name == columnName {
			return column
		}
	}
	t.Fatalf("column %s not found in tokens schema", columnName)
	return sqliteTokenColumn{}
}

type sqliteTokenColumn struct {
	Cid       int
	Name      string
	Type      string
	NotNull   int
	DfltValue sql.NullString `gorm:"column:dflt_value"`
	Pk        int
}

func sqliteSchemaSQL(t *testing.T, db *gorm.DB, objectType string, name string) string {
	t.Helper()

	var schemaSQL string
	err := db.Raw("SELECT sql FROM sqlite_master WHERE type = ? AND name = ?", objectType, name).Scan(&schemaSQL).Error
	require.NoError(t, err)
	return schemaSQL
}

func sqliteTokenRootPage(t *testing.T, db *gorm.DB) int64 {
	t.Helper()

	var rootPage int64
	err := db.Raw("SELECT rootpage FROM sqlite_master WHERE type = ? AND name = ?", "table", "tokens").Scan(&rootPage).Error
	require.NoError(t, err)
	return rootPage
}

func TestTokenAllowIpsSQLiteFreshSchema(t *testing.T) {
	previousDB := DB
	previousMain := common.MainDatabaseType()
	previousLog := common.LogDatabaseType()
	t.Cleanup(func() {
		DB = previousDB
		common.SetDatabaseTypes(previousMain, previousLog)
	})

	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "fresh.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	DB = db

	require.NoError(t, DB.AutoMigrate(tokenMigrationModel()))

	column := sqliteTokenColumnInfo(t, DB, "allow_ips")
	assert.Equal(t, "text", strings.ToLower(column.Type))
	assert.False(t, column.DfltValue.Valid, "a fresh schema must not give allow_ips a default")

	allowIps := strings.Repeat("198.51.100.1\n", 27)
	require.Greater(t, len(allowIps), 191)
	token := Token{UserId: 1, Key: "fresh-long-allow-ips", Status: common.TokenStatusEnabled, AllowIps: &allowIps}
	require.NoError(t, DB.Create(&token).Error)
	var fetched Token
	require.NoError(t, DB.First(&fetched, token.Id).Error)
	require.NotNil(t, fetched.AllowIps)
	assert.Equal(t, allowIps, *fetched.AllowIps)
}

func TestTokenAllowIpsSQLiteMigrationPreservesObjects(t *testing.T) {
	previousDB := DB
	previousMain := common.MainDatabaseType()
	previousLog := common.LogDatabaseType()
	t.Cleanup(func() {
		DB = previousDB
		common.SetDatabaseTypes(previousMain, previousLog)
	})

	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "upgrade.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	DB = db

	require.NoError(t, DB.AutoMigrate(&legacyAllowIpsToken{}))
	before := sqliteTokenColumnInfo(t, DB, "allow_ips")
	assert.True(t, before.DfltValue.Valid, "legacy allow_ips column should keep its default")
	assert.False(t, DB.Migrator().HasColumn(&Token{}, "auto_groups"), "legacy schema must not have auto_groups")
	assert.False(t, DB.Migrator().HasColumn(&Token{}, "allow_user_quota_query"), "legacy schema must not have allow_user_quota_query")

	legacyRows := []legacyAllowIpsToken{
		{UserId: 1, Key: "legacy-null", Name: "legacy-null", AllowIps: nil},
		{UserId: 1, Key: "legacy-empty", Name: "legacy-empty", AllowIps: common.GetPointer("")},
		{UserId: 1, Key: "legacy-full", Name: "legacy-full", AllowIps: common.GetPointer(strings.Repeat("1", 191))},
	}
	for i := range legacyRows {
		require.NoError(t, DB.Create(&legacyRows[i]).Error)
	}
	require.NoError(t, DB.Exec("UPDATE tokens SET allow_ips = NULL WHERE key = ?", "legacy-null").Error)

	require.NoError(t, DB.Exec("CREATE TABLE token_audit (token_id integer)").Error)
	require.NoError(t, DB.Exec("CREATE INDEX tokens_allow_ips_custom_idx ON tokens(name, allow_ips)").Error)
	require.NoError(t, DB.Exec(`CREATE TRIGGER tokens_allow_ips_custom_trg
AFTER UPDATE OF allow_ips ON tokens
BEGIN
	INSERT INTO token_audit(token_id) VALUES (NEW.id);
END`).Error)

	for range 2 {
		rootPage := sqliteTokenRootPage(t, DB)
		require.NoError(t, DB.AutoMigrate(tokenMigrationModel()))
		assert.Equal(t, rootPage, sqliteTokenRootPage(t, DB), "migration must not rebuild the tokens table")
	}

	after := sqliteTokenColumnInfo(t, DB, "allow_ips")
	assert.Equal(t, before.Type, after.Type, "existing allow_ips column type must remain unchanged")
	assert.Equal(t, before.DfltValue, after.DfltValue, "existing allow_ips default must remain unchanged")
	assert.True(t, DB.Migrator().HasColumn(&Token{}, "auto_groups"), "migration must add auto_groups")
	assert.True(t, DB.Migrator().HasColumn(&Token{}, "allow_user_quota_query"), "migration must add allow_user_quota_query")
	assert.True(t, DB.Migrator().HasIndex("tokens", "tokens_allow_ips_custom_idx"))
	assert.NotEmpty(t, sqliteSchemaSQL(t, DB, "trigger", "tokens_allow_ips_custom_trg"))

	var nullToken Token
	require.NoError(t, DB.Where("key = ?", "legacy-null").First(&nullToken).Error)
	assert.Nil(t, nullToken.AllowIps)
	var emptyToken Token
	require.NoError(t, DB.Where("key = ?", "legacy-empty").First(&emptyToken).Error)
	require.NotNil(t, emptyToken.AllowIps)
	assert.Equal(t, "", *emptyToken.AllowIps)
	var fullToken Token
	require.NoError(t, DB.Where("key = ?", "legacy-full").First(&fullToken).Error)
	require.NotNil(t, fullToken.AllowIps)
	assert.Equal(t, strings.Repeat("1", 191), *fullToken.AllowIps)

	allowIps := strings.Repeat("198.51.100.1\n", 27)
	require.Greater(t, len(allowIps), 191)
	longToken := Token{UserId: 2, Key: "upgraded-long", Name: "upgraded-long", AllowIps: &allowIps}
	require.NoError(t, DB.Create(&longToken).Error)
	var fetched Token
	require.NoError(t, DB.First(&fetched, longToken.Id).Error)
	require.NotNil(t, fetched.AllowIps)
	assert.Equal(t, allowIps, *fetched.AllowIps)

	require.NoError(t, DB.Model(&fullToken).Update("allow_ips", allowIps).Error)
	var auditCount int64
	require.NoError(t, DB.Table("token_audit").Count(&auditCount).Error)
	assert.EqualValues(t, 1, auditCount, "custom trigger must still fire after migration")

	duplicate := Token{UserId: 3, Key: "legacy-full", Name: "duplicate-key"}
	assert.Error(t, DB.Create(&duplicate).Error, "token key uniqueness must remain enforced")
}
