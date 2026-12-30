package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearchUserOptionsExcludesDeletedUsersAndTokens(t *testing.T) {
	truncateTables(t)

	active := &User{Username: "active-user", Password: "placeholder", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AffCode: "active"}
	empty := &User{Username: "empty-user", Password: "placeholder", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AffCode: "empty"}
	deleted := &User{Username: "deleted-user", Password: "placeholder", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AffCode: "deleted"}
	require.NoError(t, DB.Create(active).Error)
	require.NoError(t, DB.Create(empty).Error)
	require.NoError(t, DB.Create(deleted).Error)

	live := &Token{UserId: active.Id, Name: "live-token", Key: "user-option-live-key"}
	removed := &Token{UserId: active.Id, Name: "removed-token", Key: "user-option-removed-key"}
	ownerDeleted := &Token{UserId: deleted.Id, Name: "orphan-token", Key: "user-option-orphan-key"}
	require.NoError(t, DB.Create(live).Error)
	require.NoError(t, DB.Create(removed).Error)
	require.NoError(t, DB.Create(ownerDeleted).Error)
	require.NoError(t, DB.Delete(removed).Error)
	require.NoError(t, DB.Delete(deleted).Error)

	options, total, err := SearchUserOptions(true)
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	assert.Equal(t, []UserOption{
		{UserId: active.Id, Username: "active-user", Count: 1},
		{UserId: empty.Id, Username: "empty-user"},
	}, options)

	options, total, err = SearchUserOptions(false)
	require.NoError(t, err)
	assert.Zero(t, total)
	assert.Equal(t, []UserOption{
		{UserId: active.Id, Username: "active-user"},
		{UserId: empty.Id, Username: "empty-user"},
	}, options)
}
