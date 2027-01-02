package model

import (
	"fmt"
	"os"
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
)

type legacyExternalIdentityClaim struct {
	Id        int64  `gorm:"primaryKey"`
	Provider  string `gorm:"type:varchar(32);not null;uniqueIndex:idx_external_identity_subject,priority:1;uniqueIndex:idx_external_identity_user,priority:1"`
	Subject   string `gorm:"type:varchar(128);not null;uniqueIndex:idx_external_identity_subject,priority:2"`
	UserId    int    `gorm:"not null;index;uniqueIndex:idx_external_identity_user,priority:2"`
	CreatedAt time.Time
}

func TestExternalIdentityClaimSubjectWidthMigration(t *testing.T) {
	tests := []struct {
		name      string
		env       string
		dialector func(string) gorm.Dialector
	}{
		{name: "sqlite", dialector: func(string) gorm.Dialector { return sqlite.Open(":memory:") }},
		{name: "mysql", env: "TEST_MYSQL_DSN", dialector: func(dsn string) gorm.Dialector { return mysql.Open(dsn) }},
		{name: "postgres", env: "TEST_POSTGRES_DSN", dialector: func(dsn string) gorm.Dialector {
			return postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dsn := strings.TrimSpace(os.Getenv(test.env))
			if test.env != "" && dsn == "" {
				t.Skip(test.env + " is not configured")
			}
			recorder := &migrationSQLRecorder{}
			db, err := gorm.Open(test.dialector(dsn), &gorm.Config{Logger: recorder})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = sqlDB.Close() })

			table := fmt.Sprintf("external_identity_claim_migration_%d", time.Now().UnixNano())
			tableDB := db.Table(table)
			t.Cleanup(func() { _ = db.Migrator().DropTable(table) })

			require.NoError(t, tableDB.Session(&gorm.Session{Logger: recorder}).AutoMigrate(&legacyExternalIdentityClaim{}))
			require.NoError(t, tableDB.Create(&legacyExternalIdentityClaim{
				Provider: "telegram", Subject: "legacy-subject", UserId: 1,
			}).Error)

			require.NoError(t, tableDB.Session(&gorm.Session{Logger: recorder}).AutoMigrate(&ExternalIdentityClaim{}))
			columnTypes, err := tableDB.Migrator().ColumnTypes(&ExternalIdentityClaim{})
			require.NoError(t, err)
			var subjectLength int64
			for _, columnType := range columnTypes {
				if columnType.Name() != "subject" {
					continue
				}
				length, ok := columnType.Length()
				require.True(t, ok)
				subjectLength = length
			}
			assert.EqualValues(t, 255, subjectLength)

			var legacy legacyExternalIdentityClaim
			require.NoError(t, tableDB.Where("provider = ?", "telegram").First(&legacy).Error)
			assert.Equal(t, "legacy-subject", legacy.Subject)
			assert.Equal(t, 1, legacy.UserId)

			subject := strings.Repeat("s", 255)
			require.NoError(t, tableDB.Create(&ExternalIdentityClaim{
				Provider: "oidc", Subject: subject, UserId: 2,
			}).Error)
			require.Error(t, tableDB.Create(&ExternalIdentityClaim{
				Provider: "oidc", Subject: subject, UserId: 3,
			}).Error)

			recorder.reset()
			require.NoError(t, db.Table(table).Session(&gorm.Session{Logger: recorder}).AutoMigrate(&ExternalIdentityClaim{}))
			assert.Empty(t, recorder.schemaMutations(), "a second migration must not repeat schema changes")
		})
	}
}

func TestExternalIdentityClaimEnforcesSingleOwnerAtomically(t *testing.T) {
	truncateTables(t)

	first := User{Username: "telegram-owner-one", Password: "password", AffCode: "telegram-owner-one"}
	second := User{Username: "telegram-owner-two", Password: "password", AffCode: "telegram-owner-two"}
	require.NoError(t, DB.Create(&first).Error)
	require.NoError(t, DB.Create(&second).Error)

	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		return ClaimExternalIdentityWithTx(tx, ExternalIdentityProviderTelegram, "telegram-123", first.Id)
	}))
	err := DB.Transaction(func(tx *gorm.DB) error {
		return ClaimExternalIdentityWithTx(tx, ExternalIdentityProviderTelegram, "telegram-123", second.Id)
	})
	assert.ErrorIs(t, err, ErrExternalIdentityAlreadyClaimed)

	err = DB.Transaction(func(tx *gorm.DB) error {
		return ClaimExternalIdentityWithTx(tx, ExternalIdentityProviderTelegram, "telegram-456", first.Id)
	})
	assert.ErrorIs(t, err, ErrExternalIdentityAlreadyClaimed)

	var claims []ExternalIdentityClaim
	require.NoError(t, DB.Find(&claims).Error)
	require.Len(t, claims, 1)
	assert.Equal(t, first.Id, claims[0].UserId)
	assert.Equal(t, "telegram-123", claims[0].Subject)

	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		return ReleaseExternalIdentityWithTx(tx, ExternalIdentityProviderTelegram, first.Id)
	}))
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		return ClaimExternalIdentityWithTx(tx, ExternalIdentityProviderTelegram, "telegram-123", second.Id)
	}))
}

func TestClearTelegramBindingReleasesIdentityClaim(t *testing.T) {
	truncateTables(t)

	user := User{Username: "telegram-unbind", Password: "password", TelegramId: "telegram-unbind-id"}
	require.NoError(t, DB.Create(&user).Error)
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		return ClaimExternalIdentityWithTx(tx, ExternalIdentityProviderTelegram, user.TelegramId, user.Id)
	}))

	require.NoError(t, user.ClearBinding(ExternalIdentityProviderTelegram))
	assert.Empty(t, user.TelegramId)

	var count int64
	require.NoError(t, DB.Model(&ExternalIdentityClaim{}).Where("user_id = ?", user.Id).Count(&count).Error)
	assert.Zero(t, count)
}

func TestProviderRebindingReplacesIdentityClaim(t *testing.T) {
	truncateTables(t)

	user := User{
		Username: "rebind-user", Password: "password", Status: common.UserStatusEnabled,
		AuthVersion: 1, AffCode: "rebind-user", GitHubId: "github-old",
	}
	require.NoError(t, DB.Create(&user).Error)
	session := UserSession{
		SID: "rebind-session", UserID: user.Id, Version: 1, UserAuthVersion: 1,
		Status: UserSessionStatusActive, ExpiresAt: time.Now().Add(time.Hour).Unix(),
	}
	require.NoError(t, DB.Create(&session).Error)
	identity := AuthSessionIdentity{
		UserID: user.Id, SessionID: session.SID, UserAuthVersion: 1, SessionVersion: 1,
	}
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		return ClaimExternalIdentityWithTx(tx, "github", "github-old", user.Id)
	}))

	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		return UpdateUserBindColumnForSessionWithTx(tx, identity, "github_id", "github-new")
	}))
	var refreshed User
	require.NoError(t, DB.First(&refreshed, user.Id).Error)
	assert.Equal(t, "github-new", refreshed.GitHubId)
	var claims []ExternalIdentityClaim
	require.NoError(t, DB.Where("provider = ?", "github").Find(&claims).Error)
	require.Len(t, claims, 1)
	assert.Equal(t, "github-new", claims[0].Subject)
	assert.Equal(t, user.Id, claims[0].UserId)

	other := User{Username: "rebind-other", Password: "password", Status: common.UserStatusEnabled, AffCode: "rebind-other"}
	require.NoError(t, DB.Create(&other).Error)
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		return ClaimExternalIdentityWithTx(tx, "github", "github-old", other.Id)
	}))

	another := User{Username: "rebind-another", Password: "password", Status: common.UserStatusEnabled, AffCode: "rebind-another"}
	require.NoError(t, DB.Create(&another).Error)
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		return ClaimExternalIdentityWithTx(tx, "github", "github-owned-by-other", another.Id)
	}))
	err := DB.Transaction(func(tx *gorm.DB) error {
		return UpdateUserBindColumnForSessionWithTx(tx, identity, "github_id", "github-owned-by-other")
	})
	assert.ErrorIs(t, err, ErrExternalIdentityAlreadyClaimed)
	require.NoError(t, DB.First(&refreshed, user.Id).Error)
	assert.Equal(t, "github-new", refreshed.GitHubId)
}

func TestLegacyGitHubMigrationReplacesIdentityClaim(t *testing.T) {
	truncateTables(t)

	user := User{
		Username: "legacy-claim-user", Password: "password", Status: common.UserStatusEnabled,
		AuthVersion: 1, AffCode: "legacy-claim-user", GitHubId: "legacy-login",
	}
	require.NoError(t, DB.Create(&user).Error)
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		return ClaimExternalIdentityWithTx(tx, "github", "legacy-login", user.Id)
	}))

	written, err := func() (bool, error) {
		var written bool
		err := DB.Transaction(func(tx *gorm.DB) error {
			var err error
			written, err = MigrateLegacyGitHubBindingWithTx(tx, user.Id, "legacy-login", "900001")
			return err
		})
		return written, err
	}()
	require.NoError(t, err)
	require.True(t, written)
	var claims []ExternalIdentityClaim
	require.NoError(t, DB.Where("provider = ?", "github").Find(&claims).Error)
	require.Len(t, claims, 1)
	assert.Equal(t, "900001", claims[0].Subject)
	assert.Equal(t, user.Id, claims[0].UserId)
}

func TestInitializeExternalIdentityClaimsIsIdempotent(t *testing.T) {
	truncateTables(t)

	user := User{Username: "telegram-legacy", Password: "password", TelegramId: "telegram-legacy-id"}
	require.NoError(t, DB.Create(&user).Error)
	require.NoError(t, InitializeExternalIdentityClaims())
	require.NoError(t, InitializeExternalIdentityClaims())

	var claim ExternalIdentityClaim
	require.NoError(t, DB.Where("provider = ? AND subject = ?", ExternalIdentityProviderTelegram, user.TelegramId).
		First(&claim).Error)
	assert.Equal(t, user.Id, claim.UserId)
}

func TestInitializeExternalIdentityClaimsRejectsAmbiguousLegacyBindings(t *testing.T) {
	truncateTables(t)

	first := User{Username: "telegram-legacy-one", Password: "password", TelegramId: "duplicate-telegram-id", AffCode: "telegram-legacy-one"}
	second := User{Username: "telegram-legacy-two", Password: "password", TelegramId: "duplicate-telegram-id", AffCode: "telegram-legacy-two"}
	require.NoError(t, DB.Create(&first).Error)
	require.NoError(t, DB.Create(&second).Error)

	err := InitializeExternalIdentityClaims()
	assert.ErrorIs(t, err, ErrExternalIdentityAlreadyClaimed)

	var count int64
	require.NoError(t, DB.Model(&ExternalIdentityClaim{}).Count(&count).Error)
	assert.Zero(t, count)
}
