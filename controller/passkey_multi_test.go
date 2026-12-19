package controller

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	passkeysvc "github.com/QuantumNous/new-api/service/passkey"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stepUpWithPasskey completes a passkey.register step-up with key and returns the response.
func stepUpWithPasskey(t *testing.T, identity service.AuthIdentity, key *ecdsa.PrivateKey, userID int) securityEnrollmentResponse {
	t.Helper()
	begin := decodePasskeyDomainBegin(t, passkeyDomainRequest(t, "/api/user/passkey/verify/begin", map[string]any{"scope": service.VerificationScopePasskeyRegister}, identity, "https://example.com", PasskeyVerifyBegin))
	finish := map[string]any{"flow_token": begin.FlowToken, "credential": passkeyDomainAssertion(t, key, begin.Options.PublicKey.Challenge, "example.com", "https://example.com", userID, true)}
	response := passkeyDomainRequest(t, "/api/user/passkey/verify/finish", finish, identity, "https://example.com", PasskeyVerifyFinish)
	var result securityEnrollmentResponse
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	return result
}

func deletePasskeyRequest(t *testing.T, identity service.AuthIdentity, proof string, passkeyID int) securityEnrollmentResponse {
	t.Helper()
	response := securityEnrollmentRequest(http.MethodDelete, "/api/user/passkey/:id", "", proof, identity, func(c *gin.Context) {
		c.Params = gin.Params{{Key: "id", Value: strconv.Itoa(passkeyID)}}
		PasskeyDelete(c)
	})
	var result securityEnrollmentResponse
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	return result
}

func TestPasskeyAccountWithTwoCredentialsVerifiesWithEither(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	system_setting.GetPasskeySettings().Origins = "https://example.com"
	first := newSecurityLoginPasskey(t, user.Id)
	second := newSecurityLoginPasskey(t, user.Id)

	for name, key := range map[string]*ecdsa.PrivateKey{"first": first, "second": second} {
		t.Run(name, func(t *testing.T) {
			result := stepUpWithPasskey(t, identity, key, user.Id)
			assert.True(t, result.Success, string(result.Data))
		})
	}

	credentials, err := model.ListPasskeysByUserID(user.Id)
	require.NoError(t, err)
	require.Len(t, credentials, 2)
	for _, credential := range credentials {
		assert.NotNil(t, credential.LastUsedAt, "each credential records its own use")
	}
}

func TestPasskeyVerificationRejectsCredentialOfAnotherAccount(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	system_setting.GetPasskeySettings().Origins = "https://example.com"
	newSecurityLoginPasskey(t, user.Id)
	otherKey := newSecurityLoginPasskey(t, user.Id+1000)

	result := stepUpWithPasskey(t, identity, otherKey, user.Id)

	assert.False(t, result.Success)
}

func TestPasskeyDeleteRemovesOnlyTheNamedCredential(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	newSecurityLoginPasskey(t, user.Id)
	newSecurityLoginPasskey(t, user.Id)
	credentials, err := model.ListPasskeysByUserID(user.Id)
	require.NoError(t, err)
	require.Len(t, credentials, 2)
	target, kept := credentials[0], credentials[1]

	proof := issueSecurityEnrollmentProof(t, identity, service.VerificationOperation{
		Scope:   service.VerificationScopePasskeyDelete,
		Context: []byte(fmt.Sprintf(`{"passkey_id":%d}`, target.ID)),
	}, service.VerificationMethodPasskey)
	result := deletePasskeyRequest(t, identity, proof, target.ID)

	require.True(t, result.Success, result.Message)
	remaining, err := model.ListPasskeysByUserID(user.Id)
	require.NoError(t, err)
	require.Len(t, remaining, 1)
	assert.Equal(t, kept.ID, remaining[0].ID)
}

func TestPasskeyDeleteProofIsBoundToOneCredential(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	newSecurityLoginPasskey(t, user.Id)
	newSecurityLoginPasskey(t, user.Id)
	credentials, err := model.ListPasskeysByUserID(user.Id)
	require.NoError(t, err)
	proof := issueSecurityEnrollmentProof(t, identity, service.VerificationOperation{
		Scope:   service.VerificationScopePasskeyDelete,
		Context: []byte(fmt.Sprintf(`{"passkey_id":%d}`, credentials[0].ID)),
	}, service.VerificationMethodPasskey)

	result := deletePasskeyRequest(t, identity, proof, credentials[1].ID)

	assert.False(t, result.Success)
	remaining, err := model.ListPasskeysByUserID(user.Id)
	require.NoError(t, err)
	assert.Len(t, remaining, 2)
}

func TestPasskeyDeleteCannotRemoveAnotherAccountsCredential(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	newSecurityLoginPasskey(t, user.Id)
	newSecurityLoginPasskey(t, user.Id+1000)
	others, err := model.ListPasskeysByUserID(user.Id + 1000)
	require.NoError(t, err)
	proof := issueSecurityEnrollmentProof(t, identity, service.VerificationOperation{
		Scope:   service.VerificationScopePasskeyDelete,
		Context: []byte(fmt.Sprintf(`{"passkey_id":%d}`, others[0].ID)),
	}, service.VerificationMethodPasskey)

	result := deletePasskeyRequest(t, identity, proof, others[0].ID)

	assert.False(t, result.Success)
	remaining, err := model.ListPasskeysByUserID(user.Id + 1000)
	require.NoError(t, err)
	assert.Len(t, remaining, 1)
}

func TestPasskeyRegistrationRejectsAlreadyBoundCredential(t *testing.T) {
	user, _ := setupSecurityEnrollmentTest(t)
	newSecurityLoginPasskey(t, user.Id)
	existing, err := model.ListPasskeysByUserID(user.Id)
	require.NoError(t, err)

	duplicate := &model.PasskeyCredential{UserID: user.Id, CredentialID: existing[0].CredentialID, PublicKey: "key"}

	assert.ErrorIs(t, model.CreatePasskeyCredentialWithAuthVersion(duplicate), model.ErrPasskeyAlreadyRegistered)
}

func TestPasskeyRegistrationExcludesEveryBoundCredential(t *testing.T) {
	user, _ := setupSecurityEnrollmentTest(t)
	newSecurityLoginPasskey(t, user.Id)
	newSecurityLoginPasskey(t, user.Id)
	credentials, err := model.ListPasskeysByUserID(user.Id)
	require.NoError(t, err)

	waUser := passkeysvc.NewWebAuthnUser(user, credentials)

	assert.Len(t, waUser.WebAuthnCredentials(), 2)
}

func TestPasskeyStatusListsEveryCredential(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	newSecurityLoginPasskey(t, user.Id)
	newSecurityLoginPasskey(t, user.Id)
	require.NoError(t, model.DB.Model(&model.PasskeyCredential{}).Where("user_id = ?", user.Id).Order("id").Limit(1).Update("name", "Laptop").Error)

	response := securityEnrollmentRequest(http.MethodGet, "/api/user/passkey", "", "", identity, PasskeyStatus)

	var result struct {
		Success bool `json:"success"`
		Data    struct {
			Enabled  bool `json:"enabled"`
			Passkeys []struct {
				ID   int    `json:"id"`
				Name string `json:"name"`
			} `json:"passkeys"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.True(t, result.Success)
	assert.True(t, result.Data.Enabled)
	require.Len(t, result.Data.Passkeys, 2)
	assert.Equal(t, "Laptop", result.Data.Passkeys[0].Name)
}

func TestNormalizePasskeyNameRejectsInvalidNames(t *testing.T) {
	for name, input := range map[string]string{"control character": "bad\x00name", "too long": string(make([]rune, 65))} {
		t.Run(name, func(t *testing.T) {
			if name == "too long" {
				input = fmt.Sprintf("%065d", 0)
			}
			_, err := model.NormalizePasskeyName(input)
			assert.ErrorIs(t, err, model.ErrPasskeyNameInvalid)
		})
	}
	trimmed, err := model.NormalizePasskeyName("  Work phone  ")
	require.NoError(t, err)
	assert.Equal(t, "Work phone", trimmed)
}

// TestPasskeyVerificationAcceptsACredentialWhenAnotherOneRebindsDuringTheFlow
// covers a sign-in on another configured domain binding a credential between
// begin and finish. The library rejects an assertion when the session's allow
// list holds a credential that is missing from the supplied set, so the finish
// step must receive every credential the account owns.
func TestPasskeyVerificationAcceptsACredentialWhenAnotherOneRebindsDuringTheFlow(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	settings := system_setting.GetPasskeySettings()
	settings.Origins = "https://example.com,https://www.example.com"
	settings.RPID = "example.com"
	settings.LegacyRPIDs = "www.example.com"

	first := newSecurityLoginPasskey(t, user.Id)
	second := newSecurityLoginPasskey(t, user.Id)
	bindCredential := func(key *ecdsa.PrivateKey, rpID string) {
		credentialID := sha256.Sum256(elliptic.Marshal(key.Curve, key.X, key.Y))
		require.NoError(t, model.DB.Model(&model.PasskeyCredential{}).
			Where("user_id = ? AND credential_id = ?", user.Id, base64.StdEncoding.EncodeToString(credentialID[:])).
			Update("rp_id", rpID).Error)
	}
	bindCredential(first, "example.com")

	begin := decodePasskeyDomainBegin(t, passkeyDomainRequest(t, "/api/user/passkey/verify/begin", map[string]any{
		"scope": service.VerificationScopePasskeyRegister,
		"rp_id": "example.com",
	}, identity, "https://example.com", PasskeyVerifyBegin))

	bindCredential(second, "www.example.com")

	finish := map[string]any{
		"flow_token": begin.FlowToken,
		"credential": passkeyDomainAssertion(t, first, begin.Options.PublicKey.Challenge, "example.com", "https://example.com", user.Id, true),
	}
	response := passkeyDomainRequest(t, "/api/user/passkey/verify/finish", finish, identity, "https://example.com", PasskeyVerifyFinish)
	var result securityEnrollmentResponse
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	assert.True(t, result.Success, string(result.Data))
}
