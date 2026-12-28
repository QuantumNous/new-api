package model

import (
	"github.com/QuantumNous/new-api/common"
)

// legacyPasskeyUserIDIndex is the unique index created when an account could
// hold only one Passkey. AutoMigrate never drops an index, so it must be
// removed explicitly before a second credential can be inserted.
const legacyPasskeyUserIDIndex = "idx_passkey_credentials_user_id"

// MigratePasskeyUserIDIndex drops the one-credential-per-account unique index.
// It is a no-op on databases created after the index was replaced by the
// non-unique idx_passkey_user index, so repeated startups are idempotent.
func MigratePasskeyUserIDIndex() error {
	migrator := DB.Migrator()
	if !migrator.HasIndex(&PasskeyCredential{}, legacyPasskeyUserIDIndex) {
		return nil
	}
	if err := migrator.DropIndex(&PasskeyCredential{}, legacyPasskeyUserIDIndex); err != nil {
		return err
	}
	common.SysLog(common.LogText("dropped legacy unique index %s on passkey_credentials", legacyPasskeyUserIDIndex))
	return nil
}
