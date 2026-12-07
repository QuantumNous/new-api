package service

import (
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/siwc"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSIWCConcurrentRefreshPersistsRotation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "channels.db")+"?_pragma=busy_timeout(5000)"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&model.Channel{}))
	raw, err := common.Marshal(siwc.Credentials{
		ClientID: "test-client", HostID: "stable-host", Subject: "account",
		AccessToken: "old-access", RefreshToken: "old-refresh",
		Scope: "chatgpt.tokens.use.direct", ExpiresAt: time.Now().Add(time.Hour).Unix(),
	})
	require.NoError(t, err)
	ch := model.Channel{Type: constant.ChannelTypeSIWC, Key: string(raw)}
	require.NoError(t, db.Create(&ch).Error)

	var calls atomic.Int32
	refresh := func(_ context.Context, cred *siwc.Credentials, _ dto.ChannelSettings) error {
		calls.Add(1)
		assert.Equal(t, "old-refresh", cred.RefreshToken)
		cred.AccessToken, cred.RefreshToken = "new-access", "new-refresh"
		return nil
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			<-start
			token, err := siwcChannelToken(context.Background(), db, ch.Id, "old-access", refresh)
			if assert.NoError(t, err) {
				assert.Equal(t, "new-access", token)
			}
		})
	}
	close(start)
	wg.Wait()
	assert.EqualValues(t, 1, calls.Load())
	require.NoError(t, db.First(&ch, ch.Id).Error)
	cred, err := parseSIWCKey(ch.Key)
	require.NoError(t, err)
	assert.Equal(t, "new-refresh", cred.RefreshToken)

	_, err = siwcChannelToken(context.Background(), db, ch.Id, "new-access", func(context.Context, *siwc.Credentials, dto.ChannelSettings) error { return siwc.ErrSignInRequired })
	require.ErrorIs(t, err, siwc.ErrSignInRequired)
	require.NoError(t, db.First(&ch, ch.Id).Error)
	cred, err = parseSIWCKey(ch.Key)
	require.NoError(t, err)
	assert.Equal(t, "test-client", cred.ClientID)
	assert.Equal(t, "stable-host", cred.HostID)
	assert.Empty(t, cred.RefreshToken)
}
