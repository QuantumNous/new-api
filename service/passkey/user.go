package passkey

import (
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/model"

	webauthn "github.com/go-webauthn/webauthn/webauthn"
)

type WebAuthnUser struct {
	user        *model.User
	credentials []model.PasskeyCredential
}

func NewWebAuthnUser(user *model.User, credentials []model.PasskeyCredential) *WebAuthnUser {
	return &WebAuthnUser{user: user, credentials: credentials}
}

func (u *WebAuthnUser) WebAuthnID() []byte {
	if u == nil || u.user == nil {
		return nil
	}
	return []byte(strconv.Itoa(u.user.Id))
}

func (u *WebAuthnUser) WebAuthnName() string {
	if u == nil || u.user == nil {
		return ""
	}
	name := strings.TrimSpace(u.user.Username)
	if name == "" {
		return fmt.Sprintf("user-%d", u.user.Id)
	}
	return name
}

func (u *WebAuthnUser) WebAuthnDisplayName() string {
	if u == nil || u.user == nil {
		return ""
	}
	display := strings.TrimSpace(u.user.DisplayName)
	if display != "" {
		return display
	}
	return u.WebAuthnName()
}

func (u *WebAuthnUser) WebAuthnCredentials() []webauthn.Credential {
	if u == nil {
		return nil
	}
	result := make([]webauthn.Credential, len(u.credentials))
	for i := range u.credentials {
		result[i] = u.credentials[i].ToWebAuthnCredential()
	}
	return result
}

func (u *WebAuthnUser) ModelUser() *model.User {
	if u == nil {
		return nil
	}
	return u.user
}

// FindCredentialByRawID returns the stored credential that a WebAuthn response
// identifies, or nil when the account does not own it.
func FindCredentialByRawID(credentials []model.PasskeyCredential, rawID []byte) *model.PasskeyCredential {
	encoded := base64.StdEncoding.EncodeToString(rawID)
	for i := range credentials {
		if credentials[i].CredentialID == encoded {
			return &credentials[i]
		}
	}
	return nil
}

// CredentialsForRPID keeps the credentials usable under rpID. A credential with
// no recorded RP ID predates domain binding and is usable under any RP ID.
func CredentialsForRPID(credentials []model.PasskeyCredential, rpID string) []model.PasskeyCredential {
	usable := make([]model.PasskeyCredential, 0, len(credentials))
	for _, credential := range credentials {
		if credential.RPID == nil || *credential.RPID == "" || *credential.RPID == rpID {
			usable = append(usable, credential)
		}
	}
	return usable
}
