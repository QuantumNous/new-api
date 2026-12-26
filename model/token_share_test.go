package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createShareTestUser(t *testing.T, status int) User {
	t.Helper()
	user := User{
		Username:    "share-user-" + common.GetRandomString(6),
		Password:    "unused-password-hash",
		Role:        common.RoleCommonUser,
		Status:      status,
		Group:       "default",
		AuthVersion: 1,
		AffCode:     "share-aff-" + common.GetRandomString(8),
	}
	require.NoError(t, DB.Create(&user).Error)
	return user
}

func createShareTestToken(t *testing.T, ownerId int) Token {
	t.Helper()
	token := Token{
		UserId:      ownerId,
		Key:         "share-token-" + common.GetRandomString(8),
		Name:        "share-test",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
	}
	require.NoError(t, token.Insert())
	return token
}

func TestSetTokenShareAssignReplaceAndClear(t *testing.T) {
	truncateTables(t)
	owner := createShareTestUser(t, common.UserStatusEnabled)
	consumerA := createShareTestUser(t, common.UserStatusEnabled)
	consumerB := createShareTestUser(t, common.UserStatusEnabled)
	token := createShareTestToken(t, owner.Id)

	require.NoError(t, SetTokenShare(token.Id, consumerA.Id))
	share, err := GetTokenShare(token.Id)
	require.NoError(t, err)
	assert.Equal(t, consumerA.Id, share.UserId)

	// One consumer per token: assigning a new consumer replaces the old one.
	require.NoError(t, SetTokenShare(token.Id, consumerB.Id))
	share, err = GetTokenShare(token.Id)
	require.NoError(t, err)
	assert.Equal(t, consumerB.Id, share.UserId)

	var count int64
	require.NoError(t, DB.Model(&TokenShare{}).Where("token_id = ?", token.Id).Count(&count).Error)
	assert.Equal(t, int64(1), count)

	require.NoError(t, SetTokenShare(token.Id, 0))
	_, err = GetTokenShare(token.Id)
	assert.Error(t, err)
}

func TestGetSharedTokensOnlyReturnsTokensSharedWithUser(t *testing.T) {
	truncateTables(t)
	owner := createShareTestUser(t, common.UserStatusEnabled)
	consumer := createShareTestUser(t, common.UserStatusEnabled)
	other := createShareTestUser(t, common.UserStatusEnabled)
	shared := createShareTestToken(t, owner.Id)
	unshared := createShareTestToken(t, owner.Id)

	require.NoError(t, SetTokenShare(shared.Id, consumer.Id))

	tokens, err := GetSharedTokens(consumer.Id, 0, 10)
	require.NoError(t, err)
	require.Len(t, tokens, 1)
	assert.Equal(t, shared.Id, tokens[0].Id)

	total, err := CountSharedTokens(consumer.Id)
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)

	tokens, err = GetSharedTokens(other.Id, 0, 10)
	require.NoError(t, err)
	assert.Empty(t, tokens)

	token, err := GetSharedToken(shared.Id, consumer.Id)
	require.NoError(t, err)
	assert.Equal(t, shared.Key, token.Key)

	_, err = GetSharedToken(unshared.Id, consumer.Id)
	assert.Error(t, err)
	_, err = GetSharedToken(shared.Id, other.Id)
	assert.Error(t, err)
}

func TestDeleteTokenRemovesShare(t *testing.T) {
	truncateTables(t)
	owner := createShareTestUser(t, common.UserStatusEnabled)
	consumer := createShareTestUser(t, common.UserStatusEnabled)
	token := createShareTestToken(t, owner.Id)
	require.NoError(t, SetTokenShare(token.Id, consumer.Id))

	require.NoError(t, token.Delete())
	var count int64
	require.NoError(t, DB.Model(&TokenShare{}).Where("token_id = ?", token.Id).Count(&count).Error)
	assert.Zero(t, count)
}

func TestBatchDeleteTokensRemovesShares(t *testing.T) {
	truncateTables(t)
	owner := createShareTestUser(t, common.UserStatusEnabled)
	consumer := createShareTestUser(t, common.UserStatusEnabled)
	token := createShareTestToken(t, owner.Id)
	require.NoError(t, SetTokenShare(token.Id, consumer.Id))

	deleted, err := BatchDeleteTokens([]int{token.Id}, owner.Id)
	require.NoError(t, err)
	assert.Equal(t, 1, deleted)
	var count int64
	require.NoError(t, DB.Model(&TokenShare{}).Where("token_id = ?", token.Id).Count(&count).Error)
	assert.Zero(t, count)
}

func TestGetTokenShareUsersByTokenIds(t *testing.T) {
	truncateTables(t)
	owner := createShareTestUser(t, common.UserStatusEnabled)
	consumer := createShareTestUser(t, common.UserStatusEnabled)
	token := createShareTestToken(t, owner.Id)
	unshared := createShareTestToken(t, owner.Id)
	require.NoError(t, SetTokenShare(token.Id, consumer.Id))

	users, err := GetTokenShareUsersByTokenIds([]int{token.Id, unshared.Id})
	require.NoError(t, err)
	require.Contains(t, users, token.Id)
	assert.Equal(t, consumer.Username, users[token.Id].Username)
	assert.NotContains(t, users, unshared.Id)
}

func TestSearchShareableUsersExcludesDisabled(t *testing.T) {
	truncateTables(t)
	enabled := createShareTestUser(t, common.UserStatusEnabled)
	disabled := createShareTestUser(t, common.UserStatusDisabled)

	users, err := SearchShareableUsers(enabled.Username)
	require.NoError(t, err)
	ids := make([]int, 0, len(users))
	for _, u := range users {
		ids = append(ids, u.Id)
	}
	assert.Contains(t, ids, enabled.Id)
	assert.NotContains(t, ids, disabled.Id)

	// Disabled users also cannot be resolved as share targets.
	_, err = GetShareableUserById(disabled.Id)
	assert.Error(t, err)
}

func TestSearchShareableUsersTreatsWildcardsLiterally(t *testing.T) {
	truncateTables(t)
	user := createShareTestUser(t, common.UserStatusEnabled)
	for _, keyword := range []string{"%%", "__", "!%"} {
		users, err := SearchShareableUsers(keyword)
		require.NoError(t, err)
		assert.Empty(t, users, "keyword %q should not match %q", keyword, user.Username)
	}
}
