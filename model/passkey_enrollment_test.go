package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDuplicatePasskeyEnrollmentKeepsTheUserReadable(t *testing.T) {
	truncateTables(t)
	useUserCacheMiniRedis(t)

	user := User{
		Username:    "passkey-duplicate-enrollment",
		Password:    "password",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AuthVersion: 1,
	}
	require.NoError(t, DB.Create(&user).Error)
	require.NoError(t, populateUserCache(user))
	require.NoError(t, DB.Create(&PasskeyCredential{
		UserID:       user.Id,
		CredentialID: "enrolled-credential",
		PublicKey:    "public-key",
	}).Error)

	err := CreatePasskeyCredentialWithAuthVersion(&PasskeyCredential{
		UserID:       user.Id,
		CredentialID: "enrolled-credential",
		PublicKey:    "public-key",
	})
	require.ErrorIs(t, err, ErrPasskeyAlreadyRegistered)

	var stored User
	require.NoError(t, DB.Unscoped().Select("id", "auth_version").First(&stored, user.Id).Error)
	assert.EqualValues(t, 1, stored.AuthVersion)
	_, err = cacheGetUserBase(user.Id)
	assert.NotErrorIs(t, err, ErrUserAuthCachePending)

	require.NoError(t, CreatePasskeyCredentialWithAuthVersion(&PasskeyCredential{
		UserID:       user.Id,
		CredentialID: "second-credential",
		PublicKey:    "public-key",
	}))
	require.NoError(t, DB.Unscoped().Select("id", "auth_version").First(&stored, user.Id).Error)
	assert.EqualValues(t, 2, stored.AuthVersion)
}
