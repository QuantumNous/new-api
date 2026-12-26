package model

import (
	"encoding/base64"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"gorm.io/gorm"
)

var (
	ErrPasskeyNotFound          = errors.New("passkey credential not found")
	ErrPasskeyAlreadyRegistered = errors.New("This Passkey is already registered.")
	ErrPasskeyNameInvalid       = errors.New("Passkey name must be at most 64 characters and cannot contain control characters.")
	ErrFriendlyPasskeyNotFound  = errors.New("Passkey verification failed. Please try again or contact the administrator.")
)

type PasskeyCredential struct {
	ID              int            `json:"id" gorm:"primaryKey"`
	UserID          int            `json:"user_id" gorm:"index:idx_passkey_user;not null"`
	Name            string         `json:"name" gorm:"type:varchar(64)"`
	RPID            *string        `json:"rp_id,omitempty" gorm:"column:rp_id;type:varchar(253)"`
	CredentialID    string         `json:"credential_id" gorm:"type:varchar(512);uniqueIndex;not null"` // base64 encoded
	PublicKey       string         `json:"public_key" gorm:"type:text;not null"`                        // base64 encoded
	AttestationType string         `json:"attestation_type" gorm:"type:varchar(255)"`
	AAGUID          string         `json:"aaguid" gorm:"type:varchar(512)"` // base64 encoded
	SignCount       uint32         `json:"sign_count" gorm:"default:0"`
	CloneWarning    bool           `json:"clone_warning"`
	UserPresent     bool           `json:"user_present"`
	UserVerified    bool           `json:"user_verified"`
	BackupEligible  bool           `json:"backup_eligible"`
	BackupState     bool           `json:"backup_state"`
	Transports      string         `json:"transports" gorm:"type:text"`
	Attachment      string         `json:"attachment" gorm:"type:varchar(32)"`
	LastUsedAt      *time.Time     `json:"last_used_at"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
	DeletedAt       gorm.DeletedAt `json:"-" gorm:"index"`
}

func (p *PasskeyCredential) TransportList() []protocol.AuthenticatorTransport {
	if p == nil || strings.TrimSpace(p.Transports) == "" {
		return nil
	}
	var transports []string
	if err := common.Unmarshal([]byte(p.Transports), &transports); err != nil {
		return nil
	}
	result := make([]protocol.AuthenticatorTransport, 0, len(transports))
	for _, transport := range transports {
		result = append(result, protocol.AuthenticatorTransport(transport))
	}
	return result
}

func (p *PasskeyCredential) SetTransports(list []protocol.AuthenticatorTransport) {
	if len(list) == 0 {
		p.Transports = ""
		return
	}
	stringList := make([]string, len(list))
	for i, transport := range list {
		stringList[i] = string(transport)
	}
	encoded, err := common.Marshal(stringList)
	if err != nil {
		return
	}
	p.Transports = string(encoded)
}

func (p *PasskeyCredential) ToWebAuthnCredential() webauthn.Credential {
	flags := webauthn.CredentialFlags{
		UserPresent:    p.UserPresent,
		UserVerified:   p.UserVerified,
		BackupEligible: p.BackupEligible,
		BackupState:    p.BackupState,
	}

	credID, _ := base64.StdEncoding.DecodeString(p.CredentialID)
	pubKey, _ := base64.StdEncoding.DecodeString(p.PublicKey)
	aaguid, _ := base64.StdEncoding.DecodeString(p.AAGUID)

	return webauthn.Credential{
		ID:              credID,
		PublicKey:       pubKey,
		AttestationType: p.AttestationType,
		Transport:       p.TransportList(),
		Flags:           flags,
		Authenticator: webauthn.Authenticator{
			AAGUID:       aaguid,
			SignCount:    p.SignCount,
			CloneWarning: p.CloneWarning,
			Attachment:   protocol.AuthenticatorAttachment(p.Attachment),
		},
	}
}

func NewPasskeyCredentialFromWebAuthn(userID int, credential *webauthn.Credential) *PasskeyCredential {
	if credential == nil {
		return nil
	}
	passkey := &PasskeyCredential{
		UserID:          userID,
		CredentialID:    base64.StdEncoding.EncodeToString(credential.ID),
		PublicKey:       base64.StdEncoding.EncodeToString(credential.PublicKey),
		AttestationType: credential.AttestationType,
		AAGUID:          base64.StdEncoding.EncodeToString(credential.Authenticator.AAGUID),
		SignCount:       credential.Authenticator.SignCount,
		CloneWarning:    credential.Authenticator.CloneWarning,
		UserPresent:     credential.Flags.UserPresent,
		UserVerified:    credential.Flags.UserVerified,
		BackupEligible:  credential.Flags.BackupEligible,
		BackupState:     credential.Flags.BackupState,
		Attachment:      string(credential.Authenticator.Attachment),
	}
	passkey.SetTransports(credential.Transport)
	return passkey
}

// ListPasskeysByUserID returns every credential bound to the account, oldest
// first. An account without credentials yields an empty slice.
func ListPasskeysByUserID(userID int) ([]PasskeyCredential, error) {
	if userID == 0 {
		common.SysLog(common.LogText("ListPasskeysByUserID: empty user ID"))
		return nil, ErrFriendlyPasskeyNotFound
	}
	var credentials []PasskeyCredential
	if err := DB.Where("user_id = ?", userID).Order("created_at ASC, id ASC").Find(&credentials).Error; err != nil {
		common.SysLog(common.LogText("ListPasskeysByUserID: database error for user %d: %v", userID, err))
		return nil, ErrFriendlyPasskeyNotFound
	}
	return credentials, nil
}

// NormalizePasskeyName trims the display name and rejects values that cannot
// be shown safely in a list. An empty name is allowed and shown with a fallback.
func NormalizePasskeyName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) > 64 {
		return "", ErrPasskeyNameInvalid
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", ErrPasskeyNameInvalid
		}
	}
	return name, nil
}

func GetPasskeyByCredentialID(credentialID []byte) (*PasskeyCredential, error) {
	if len(credentialID) == 0 {
		common.SysLog(common.LogText("GetPasskeyByCredentialID: empty credential ID"))
		return nil, ErrFriendlyPasskeyNotFound
	}

	credIDStr := base64.StdEncoding.EncodeToString(credentialID)
	var credential PasskeyCredential
	if err := DB.Where("credential_id = ?", credIDStr).First(&credential).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.SysLog(common.LogText("GetPasskeyByCredentialID: passkey not found for credential ID length %d", len(credentialID)))
			return nil, ErrFriendlyPasskeyNotFound
		}
		common.SysLog(common.LogText("GetPasskeyByCredentialID: database error for credential ID: %v", err))
		return nil, ErrFriendlyPasskeyNotFound
	}

	return &credential, nil
}

// UpdatePasskeyAssertionState persists only fields produced by a successful
// assertion. Registration identity (credential ID, public key, AAGUID,
// transports and attestation metadata) is immutable on this path.
func UpdatePasskeyAssertionState(userID int, credential *webauthn.Credential, lastUsedAt time.Time, rpID string) error {
	if userID <= 0 || credential == nil || len(credential.ID) == 0 || lastUsedAt.IsZero() || rpID == "" {
		return errors.New("failed to save the Passkey, please try again")
	}
	credentialID := base64.StdEncoding.EncodeToString(credential.ID)
	passkeyOptionMutex.Lock()
	defer passkeyOptionMutex.Unlock()
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := validatePasskeyRPIDWithTx(tx, rpID); err != nil {
			return err
		}
		var stored PasskeyCredential
		if err := lockForUpdate(tx).Where("user_id = ? AND credential_id = ?", userID, credentialID).First(&stored).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrPasskeyNotFound
			}
			return err
		}
		// Compare in Go: the database collation may fold historical case.
		if stored.RPID != nil && *stored.RPID != "" && *stored.RPID != rpID {
			return system_setting.ErrPasskeyRPIDUnavailable
		}
		result := tx.Model(&PasskeyCredential{}).
			Where("user_id = ? AND credential_id = ?", userID, credentialID).
			Where("rp_id IS NULL OR rp_id = ? OR rp_id = ?", "", rpID).
			Updates(map[string]any{
				"rp_id":           rpID,
				"sign_count":      credential.Authenticator.SignCount,
				"clone_warning":   credential.Authenticator.CloneWarning,
				"user_present":    credential.Flags.UserPresent,
				"user_verified":   credential.Flags.UserVerified,
				"backup_eligible": credential.Flags.BackupEligible,
				"backup_state":    credential.Flags.BackupState,
				"last_used_at":    lastUsedAt,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrPasskeyNotFound
		}
		return nil
	})
}

// lockPasskeyOwner serializes credential changes for one account. Enrollment
// and deletion both take this lock before they touch credential rows, so a
// deletion cannot miss a credential that a concurrent enrollment commits.
func lockPasskeyOwner(tx *gorm.DB, userID int) error {
	return lockForUpdate(tx.Unscoped()).Select("id").Where("id = ?", userID).First(&User{}).Error
}

func createPasskeyCredentialWithTx(tx *gorm.DB, credential *PasskeyCredential) error {
	var existing int64
	if err := tx.Unscoped().Model(&PasskeyCredential{}).Where("credential_id = ?", credential.CredentialID).Count(&existing).Error; err != nil {
		common.SysLog(common.LogText("CreatePasskeyCredential: failed to check credential for user %d: %v", credential.UserID, err))
		return errors.New("failed to save the Passkey, please try again")
	}
	if existing > 0 {
		return ErrPasskeyAlreadyRegistered
	}
	if err := tx.Create(credential).Error; err != nil {
		common.SysLog(common.LogText("CreatePasskeyCredential: failed to create credential for user %d: %v", credential.UserID, err))
		return errors.New("failed to save the Passkey, please try again")
	}
	return nil
}

// CreatePasskeyCredentialWithAuthVersion is reserved for enrollment changes;
// assertion sign-count updates must use UpdatePasskeyAssertionState.
func CreatePasskeyCredentialWithAuthVersion(credential *PasskeyCredential) error {
	return createPasskeyCredentialWithAuthVersion(credential, nil)
}

func RegisterPasskeyForSession(identity AuthSessionIdentity, credential *PasskeyCredential) error {
	return createPasskeyCredentialWithAuthVersion(credential, &identity)
}

func createPasskeyCredentialWithAuthVersion(credential *PasskeyCredential, identity *AuthSessionIdentity) error {
	if credential == nil || credential.UserID <= 0 {
		return errors.New("failed to save the Passkey, please try again")
	}
	passkeyOptionMutex.Lock()
	defer passkeyOptionMutex.Unlock()
	if err := DB.Transaction(func(tx *gorm.DB) error {
		if identity != nil && (credential.RPID == nil || *credential.RPID == "") {
			return system_setting.ErrPasskeyRPIDUnavailable
		}
		if credential.RPID != nil && *credential.RPID != "" {
			if err := validatePasskeyRPIDWithTx(tx, *credential.RPID); err != nil {
				return err
			}
		}
		if identity != nil {
			if identity.UserID != credential.UserID {
				return ErrUserSessionInactive
			}
			if err := ValidateAuthSessionWithTx(tx, *identity); err != nil {
				return err
			}
		}
		if err := lockPasskeyOwner(tx, credential.UserID); err != nil {
			return err
		}
		// Insert before the auth version is incremented: the increment publishes
		// a pending Redis fence that a rejected duplicate enrollment would leave
		// behind after the rollback, blocking every request of the user until the
		// fence expires. A rolled back insert publishes nothing.
		if err := createPasskeyCredentialWithTx(tx, credential); err != nil {
			return err
		}
		if _, err := IncrementUserAuthVersionWithTx(tx, credential.UserID); err != nil {
			return err
		}
		return nil
	}); err != nil {
		return err
	}
	return PublishUserAuthCache(credential.UserID)
}

// DeletePasskeyByUserIDWithAuthVersion removes every credential of the account.
func DeletePasskeyByUserIDWithAuthVersion(userID int) error {
	return deletePasskeysWithAuthVersion(userID, 0, nil)
}

// DeletePasskeyForSession removes one credential owned by the session's user.
func DeletePasskeyForSession(identity AuthSessionIdentity, passkeyID int) error {
	if passkeyID <= 0 {
		return ErrPasskeyNotFound
	}
	return deletePasskeysWithAuthVersion(identity.UserID, passkeyID, &identity)
}

// deletePasskeysWithAuthVersion deletes the credential with passkeyID, or all
// credentials of the user when passkeyID is 0. A credential owned by another
// user is reported as not found.
func deletePasskeysWithAuthVersion(userID int, passkeyID int, identity *AuthSessionIdentity) error {
	if userID == 0 {
		return errors.New("failed to delete the Passkey, please try again")
	}
	if err := DB.Transaction(func(tx *gorm.DB) error {
		if identity != nil {
			if err := ValidateAuthSessionWithTx(tx, *identity); err != nil {
				return err
			}
		}
		if err := lockPasskeyOwner(tx, userID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrPasskeyNotFound
			}
			return err
		}
		query := lockForUpdate(tx).Where("user_id = ?", userID)
		if passkeyID > 0 {
			query = query.Where("id = ?", passkeyID)
		}
		var credentials []PasskeyCredential
		if err := query.Find(&credentials).Error; err != nil {
			return err
		}
		if len(credentials) == 0 || (passkeyID > 0 && len(credentials) != 1) {
			return ErrPasskeyNotFound
		}
		if _, err := IncrementUserAuthVersionWithTx(tx, userID); err != nil {
			return err
		}
		ids := make([]int, len(credentials))
		for i := range credentials {
			ids[i] = credentials[i].ID
		}
		result := tx.Unscoped().Where("user_id = ? AND id IN ?", userID, ids).Delete(&PasskeyCredential{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != int64(len(ids)) {
			return ErrPasskeyNotFound
		}
		return nil
	}); err != nil {
		return err
	}
	return PublishUserAuthCache(userID)
}
