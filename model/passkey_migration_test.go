package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// passkeyCredentialSingleUser is the schema from before an account could hold
// several Passkeys: user_id carries a unique index.
type passkeyCredentialSingleUser struct {
	ID           int            `gorm:"primaryKey"`
	UserID       int            `gorm:"uniqueIndex;not null"`
	CredentialID string         `gorm:"type:varchar(512);uniqueIndex;not null"`
	PublicKey    string         `gorm:"type:text;not null"`
	DeletedAt    gorm.DeletedAt `gorm:"index"`
}

func (passkeyCredentialSingleUser) TableName() string { return "passkey_credentials" }

func TestMigratePasskeyUserIDIndexAllowsSeveralCredentialsPerUser(t *testing.T) {
	require.NoError(t, DB.Migrator().DropTable(&PasskeyCredential{}))
	require.NoError(t, DB.AutoMigrate(&passkeyCredentialSingleUser{}))
	require.NoError(t, DB.Create(&passkeyCredentialSingleUser{UserID: 7, CredentialID: "first", PublicKey: "key"}).Error)

	for range 2 {
		require.NoError(t, DB.AutoMigrate(&PasskeyCredential{}))
		require.NoError(t, MigratePasskeyUserIDIndex())
	}

	assert.False(t, DB.Migrator().HasIndex(&PasskeyCredential{}, legacyPasskeyUserIDIndex))
	require.NoError(t, DB.Create(&PasskeyCredential{UserID: 7, CredentialID: "second", PublicKey: "key"}).Error)
	assert.Error(t, DB.Create(&PasskeyCredential{UserID: 8, CredentialID: "second", PublicKey: "key"}).Error)
	credentials, err := ListPasskeysByUserID(7)
	require.NoError(t, err)
	assert.Len(t, credentials, 2)
}
