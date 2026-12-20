package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// setupDesktopRewardsTest 建内存库并迁移桌面奖励所需全部表；返回库和基础用户。
func setupDesktopRewardsTest(t *testing.T) (*gorm.DB, *model.User) {
	t.Helper()
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousRedis := common.RedisEnabled
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(
		&model.User{}, &model.UserSession{}, &model.AuthFlow{}, &model.UserAccessToken{},
		&model.Token{}, &model.Log{}, &model.WalletRefundCreditEvent{}, &model.Option{},
		&model.DesktopIssuedKey{}, &model.DesktopRewardClaim{}, &model.DesktopRewardIdentityUse{},
	))
	model.DB = db
	model.LOG_DB = db
	common.RedisEnabled = false
	t.Cleanup(func() {
		model.DB = previousDB
		model.LOG_DB = previousLogDB
		common.RedisEnabled = previousRedis
		_ = sqlDB.Close()
	})
	user := &model.User{
		Username: "desktop-rewards-user", Password: "unused", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, Email: "user@example.com",
	}
	require.NoError(t, db.Create(user).Error)
	return db, user
}

// useDesktopRewardsSetting 快照并改写桌面奖励配置，测试结束恢复。
func useDesktopRewardsSetting(t *testing.T, values map[string]string) {
	t.Helper()
	saved := config.GlobalConfig.ExportAllConfigs()
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(saved))
	})
	require.NoError(t, config.GlobalConfig.UpdateFromMap("desktop_rewards_setting", values))
}

func useDesktopRewardsPrice(t *testing.T, price float64) {
	t.Helper()
	previous := operation_setting.Price
	operation_setting.Price = price
	t.Cleanup(func() { operation_setting.Price = previous })
}

func desktopRewardsErrorCode(t *testing.T, err error) string {
	t.Helper()
	var flowErr *DesktopRewardError
	require.ErrorAs(t, err, &flowErr)
	return flowErr.Code
}

func desktopRewardIdentity(userID int, sessionID string) AuthIdentity {
	return AuthIdentity{UserID: userID, SessionID: sessionID}
}

// clientDesktopRewardAttestationHeader 在测试里扮演官方客户端：按约定的消息
// 格式对 nonce 签名，拼出请求头。
func clientDesktopRewardAttestationHeader(secretHex string, keyId int, nonce string, identity AuthIdentity, timestamp int64, purpose string) string {
	secret, _ := hex.DecodeString(secretHex)
	message := strings.Join([]string{
		"desktop-reward-attest-v1",
		nonce,
		identity.SessionID,
		strconv.Itoa(identity.UserID),
		strconv.FormatInt(timestamp, 10),
		purpose,
	}, "\n")
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(message))
	return fmt.Sprintf("v1 k=%d t=%d n=%s s=%s", keyId, timestamp, nonce, hex.EncodeToString(mac.Sum(nil)))
}

func enableDesktopRewardsCampaign(t *testing.T) {
	useDesktopRewardsSetting(t, map[string]string{
		"enabled":                  "true",
		"first_connect_amount_cny": "1",
		"first_call_amount_cny":    "2",
		"call_threshold_tokens":    "2000",
		"call_window_hours":        "72",
	})
}

func TestDesktopTokenLooksClientMintedShape(t *testing.T) {
	emptyIps := ""
	allowIps := "1.2.3.4"
	clientToken := func(mutate func(token *model.Token)) *model.Token {
		token := &model.Token{
			Name:               "野菜API Codex-e8039bc0-1a2b3c4d5e6f7a8b",
			UnlimitedQuota:     true,
			ExpiredTime:        -1,
			ModelLimitsEnabled: true,
			CrossGroupRetry:    false,
			Group:              "default",
			AllowIps:           &emptyIps,
		}
		if mutate != nil {
			mutate(token)
		}
		return token
	}
	assert.True(t, DesktopTokenLooksClientMinted("YesChoyDesktop/0.5.16", clientToken(nil)), "current client shape must pass")
	assert.True(t, DesktopTokenLooksClientMinted("YesChoyDesktop/0.4.20", clientToken(func(token *model.Token) {
		token.Name = "野菜API cx-e8039bc07a1b2c3d"
	})), "legacy client name must pass")
	assert.False(t, DesktopTokenLooksClientMinted("Mozilla/5.0", clientToken(nil)), "browser user agent must be rejected")
	assert.False(t, DesktopTokenLooksClientMinted("YesChoyDesktop/0.5.16", clientToken(func(token *model.Token) {
		token.Name = "my own key"
	})), "non client name must be rejected")
	assert.False(t, DesktopTokenLooksClientMinted("YesChoyDesktop/0.5.16", clientToken(func(token *model.Token) {
		token.UnlimitedQuota = false
	})), "non unlimited quota must be rejected")
	assert.False(t, DesktopTokenLooksClientMinted("YesChoyDesktop/0.5.16", clientToken(func(token *model.Token) {
		token.ModelLimitsEnabled = false
	})), "model limits must stay enabled")
	assert.False(t, DesktopTokenLooksClientMinted("YesChoyDesktop/0.5.16", clientToken(func(token *model.Token) {
		token.CrossGroupRetry = true
	})), "cross group retry must stay disabled")
	assert.False(t, DesktopTokenLooksClientMinted("YesChoyDesktop/0.5.16", clientToken(func(token *model.Token) {
		token.AllowIps = &allowIps
	})), "ip allow list must be empty")
	assert.False(t, DesktopTokenLooksClientMinted("YesChoyDesktop/0.5.16", clientToken(func(token *model.Token) {
		token.Group = "auto"
	})), "auto group is not the client shape")
}

func TestRegisterDesktopIssuedKeyFromTokenRequiresShapeAndAttestation(t *testing.T) {
	db, user := setupDesktopRewardsTest(t)
	identity := desktopRewardIdentity(user.Id, "desktop-session")
	clientToken := &model.Token{
		Id: 0, Name: "野菜API Codex-e8039bc0-1a2b3c4d5e6f7a8b",
		UnlimitedQuota: true, ExpiredTime: -1, ModelLimitsEnabled: true,
		Group: "default",
	}

	// 没有形状（UA 不对）不登记。
	require.NoError(t, RegisterDesktopIssuedKeyFromToken(identity, "curl/8.0", clientToken, "", time.Now().Unix()))
	count := int64(0)
	require.NoError(t, db.Model(&model.DesktopIssuedKey{}).Count(&count).Error)
	assert.Zero(t, count)

	// 形状通过且未开启挑战签名：登记为未验证。
	enableDesktopRewardsCampaign(t)
	require.NoError(t, db.Create(&model.Token{Id: 11, UserId: user.Id, Name: clientToken.Name, Key: "sk-test-1", Group: "default"}).Error)
	minted := *clientToken
	minted.Id = 11
	require.NoError(t, RegisterDesktopIssuedKeyFromToken(identity, "YesChoyDesktop/0.5.16", &minted, "", time.Now().Unix()))
	var issued model.DesktopIssuedKey
	require.NoError(t, db.Where("token_id = ?", 11).First(&issued).Error)
	assert.Equal(t, user.Id, issued.UserId)
	assert.Equal(t, "desktop-session", issued.SessionId)
	assert.False(t, issued.Attested)

	// 同一枚密钥重复登记幂等，保留首行。
	require.NoError(t, RegisterDesktopIssuedKeyFromToken(identity, "YesChoyDesktop/0.5.16", &minted, "", time.Now().Unix()))
	require.NoError(t, db.Model(&model.DesktopIssuedKey{}).Count(&count).Error)
	assert.Equal(t, int64(1), count)

	// 开启挑战签名后，无签名头的建 Key 不登记。
	useDesktopRewardsSetting(t, map[string]string{
		"enabled": "true", "require_attestation": "true",
		"attestation_keys": `[{"id":7,"secret":"0123456789abcdef0123456789abcdef"}]`,
	})
	require.NoError(t, db.Create(&model.Token{Id: 12, UserId: user.Id, Name: clientToken.Name, Key: "sk-test-2", Group: "default"}).Error)
	minted2 := *clientToken
	minted2.Id = 12
	require.Error(t, RegisterDesktopIssuedKeyFromToken(identity, "YesChoyDesktop/0.5.16", &minted2, "", time.Now().Unix()))
	var missing int64
	require.NoError(t, db.Model(&model.DesktopIssuedKey{}).Where("token_id = ?", 12).Count(&missing).Error)
	assert.Zero(t, missing)
}

func TestDesktopRewardAttestationIssueVerifyAndReplay(t *testing.T) {
	_, user := setupDesktopRewardsTest(t)
	identity := desktopRewardIdentity(user.Id, "desktop-session")
	secretHex := "0123456789abcdef0123456789abcdef"
	useDesktopRewardsSetting(t, map[string]string{
		"enabled":          "true",
		"attestation_keys": `[{"id":7,"secret":"` + secretHex + `"}]`,
	})
	useDesktopAuthorizationRedis(t)

	view, err := IssueDesktopRewardAttestation(identity)
	require.NoError(t, err)
	assert.Equal(t, 7, view.KeyId)
	assert.NotEmpty(t, view.Nonce)

	now := time.Now().Unix()
	header := clientDesktopRewardAttestationHeader(secretHex, 7, view.Nonce, identity, now, DesktopRewardAttestationPurposeCreateKey)
	require.NoError(t, ConsumeDesktopRewardAttestation(header, identity, DesktopRewardAttestationPurposeCreateKey))

	// nonce 已被消费：重放同一头失败。
	assert.Equal(t, "reward_attestation_invalid", desktopRewardsErrorCode(t, ConsumeDesktopRewardAttestation(header, identity, DesktopRewardAttestationPurposeCreateKey)))

	// 用途不符：HMAC 对不上（nonce 未烧掉），换正确用途仍可成功。
	view, err = IssueDesktopRewardAttestation(identity)
	require.NoError(t, err)
	wrongPurpose := clientDesktopRewardAttestationHeader(secretHex, 7, view.Nonce, identity, now, DesktopRewardClaimPurpose("first_connect"))
	assert.Equal(t, "reward_attestation_invalid", desktopRewardsErrorCode(t, ConsumeDesktopRewardAttestation(wrongPurpose, identity, DesktopRewardAttestationPurposeCreateKey)))
	rightPurpose := clientDesktopRewardAttestationHeader(secretHex, 7, view.Nonce, identity, now, DesktopRewardAttestationPurposeCreateKey)
	require.NoError(t, ConsumeDesktopRewardAttestation(rightPurpose, identity, DesktopRewardAttestationPurposeCreateKey))

	// 会话不同不能复用：nonce 绑定签发它的桌面会话。
	view, err = IssueDesktopRewardAttestation(identity)
	require.NoError(t, err)
	otherIdentity := desktopRewardIdentity(user.Id, "another-session")
	foreignHeader := clientDesktopRewardAttestationHeader(secretHex, 7, view.Nonce, otherIdentity, now, DesktopRewardAttestationPurposeCreateKey)
	assert.Equal(t, "reward_attestation_invalid", desktopRewardsErrorCode(t, ConsumeDesktopRewardAttestation(foreignHeader, identity, DesktopRewardAttestationPurposeCreateKey)))

	// 时间偏移过大拒绝。
	view, err = IssueDesktopRewardAttestation(identity)
	require.NoError(t, err)
	stale := clientDesktopRewardAttestationHeader(secretHex, 7, view.Nonce, identity, now-3600, DesktopRewardAttestationPurposeCreateKey)
	assert.Equal(t, "reward_attestation_invalid", desktopRewardsErrorCode(t, ConsumeDesktopRewardAttestation(stale, identity, DesktopRewardAttestationPurposeCreateKey)))

	// 未知密钥 id 拒绝；头部缺失拒绝。
	view, err = IssueDesktopRewardAttestation(identity)
	require.NoError(t, err)
	unknownKey := clientDesktopRewardAttestationHeader(secretHex, 8, view.Nonce, identity, now, DesktopRewardAttestationPurposeCreateKey)
	assert.Equal(t, "reward_attestation_invalid", desktopRewardsErrorCode(t, ConsumeDesktopRewardAttestation(unknownKey, identity, DesktopRewardAttestationPurposeCreateKey)))
	assert.Equal(t, "reward_attestation_invalid", desktopRewardsErrorCode(t, ConsumeDesktopRewardAttestation("", identity, DesktopRewardAttestationPurposeCreateKey)))

	// 未配置密钥时签发直接拒绝（UpdateFromMap 不会删除字段，显式置空）。
	useDesktopRewardsSetting(t, map[string]string{"enabled": "true", "attestation_keys": "[]"})
	_, err = IssueDesktopRewardAttestation(identity)
	assert.Equal(t, "reward_attestation_not_configured", desktopRewardsErrorCode(t, err))
}

func TestDesktopRewardQualifyingCallThreshold(t *testing.T) {
	db, user := setupDesktopRewardsTest(t)
	now := time.Now().Unix()
	require.NoError(t, model.RegisterDesktopIssuedKey(101, user.Id, "s1", false, now))
	require.NoError(t, db.Create(&model.Token{Id: 101, UserId: user.Id, Key: "k1", Name: "t1", Group: "default"}).Error)

	insertLog := func(id int, tokenId int, createdAt int64, prompt int, completion int, other string) {
		require.NoError(t, db.Create(&model.Log{
			Id: id, UserId: user.Id, CreatedAt: createdAt, Type: model.LogTypeConsume,
			TokenName: "t", TokenId: tokenId, PromptTokens: prompt, CompletionTokens: completion, Other: other,
		}).Error)
	}

	// 窗口外的大请求不算。
	insertLog(1, 101, now-73*3600, 9000, 100, "")
	// 同用户其他密钥的请求不算。
	require.NoError(t, db.Create(&model.Token{Id: 102, UserId: user.Id, Key: "k2", Name: "t2", Group: "default"}).Error)
	insertLog(2, 102, now-60, 9000, 100, "")
	// 错误日志不算。
	require.NoError(t, db.Create(&model.Log{Id: 3, UserId: user.Id, CreatedAt: now - 60, Type: model.LogTypeError, TokenId: 101, PromptTokens: 9000, CompletionTokens: 100}).Error)
	// 窗口内不足门槛的小请求不算。
	insertLog(4, 101, now-60, 100, 100, `{"cache_tokens":50}`)
	// probe 级别的请求也不算。
	insertLog(5, 101, now-50, 64, 16, "")

	ids, err := model.DesktopIssuedKeyTokenIds(user.Id)
	require.NoError(t, err)
	qualified, err := model.UserHasQualifyingDesktopCall(ids, now-72*3600, 2000)
	require.NoError(t, err)
	assert.False(t, qualified, "no qualifying call exists yet")

	// 缓存 token 计入：prompt+completion 不足但加回缓存后过线。
	insertLog(6, 101, now-40, 300, 200, `{"cache_tokens":1200,"cache_write_tokens":400}`)
	qualified, err = model.UserHasQualifyingDesktopCall(ids, now-72*3600, 2000)
	require.NoError(t, err)
	assert.True(t, qualified, "cache tokens must push the total over the threshold")
}

func TestClaimDesktopRewardFullFlow(t *testing.T) {
	db, user := setupDesktopRewardsTest(t)
	useDesktopRewardsPrice(t, 7)
	enableDesktopRewardsCampaign(t)
	now := time.Now()

	// 活动未配置密钥使用、用户没有已绑身份：first_connect 锁定。
	bareUser := &model.User{Username: "bare", Password: "x", AffCode: "bare", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1}
	require.NoError(t, db.Create(bareUser).Error)
	view, err := DesktopRewardOverview(bareUser.Id, now)
	require.NoError(t, err)
	require.Len(t, view.Rewards, 2)
	assert.Equal(t, DesktopRewardStatusLocked, view.Rewards[0].Status)
	assert.Contains(t, view.Rewards[0].LockedReasons, desktopRewardLockedReasonIdentity)

	_, err = ClaimDesktopRewardForStage(setting.DesktopRewardStageFirstConnect, desktopRewardIdentity(bareUser.Id, "s"), now)
	assert.Equal(t, "reward_identity_required", desktopRewardsErrorCode(t, err))

	// 未知档位。
	_, err = ClaimDesktopRewardForStage("third_call", desktopRewardIdentity(user.Id, "s"), now)
	assert.Equal(t, "reward_unknown", desktopRewardsErrorCode(t, err))

	// 没有桌面密钥：不可领取。
	_, err = ClaimDesktopRewardForStage(setting.DesktopRewardStageFirstConnect, desktopRewardIdentity(user.Id, "s"), now)
	assert.Equal(t, "reward_not_claimable", desktopRewardsErrorCode(t, err))

	// 登记密钥后 first_connect 可领取，入账金额正确。
	require.NoError(t, model.RegisterDesktopIssuedKey(201, user.Id, "s1", true, now.Unix()))
	before := user.Quota
	view, err = DesktopRewardOverview(user.Id, now)
	require.NoError(t, err)
	assert.Equal(t, DesktopRewardStatusClaimable, view.Rewards[0].Status)
	assert.Equal(t, DesktopRewardStatusLocked, view.Rewards[1].Status)
	assert.Contains(t, view.Rewards[1].LockedReasons, desktopRewardLockedReasonCall)

	claim, err := ClaimDesktopRewardForStage(setting.DesktopRewardStageFirstConnect, desktopRewardIdentity(user.Id, "s"), now)
	require.NoError(t, err)
	assert.Equal(t, setting.DesktopRewardStageFirstConnect, claim.Id)
	assert.Equal(t, DesktopRewardStatusClaimed, claim.Status)
	assert.InDelta(t, 1.0, claim.AmountCny, 0.001)
	expectedQuota, err := model.DesktopRewardQuotaForCny(1)
	require.NoError(t, err)
	assert.Equal(t, expectedQuota, claim.QuotaCredited)

	var stored model.User
	require.NoError(t, db.Select("id", "quota").Where("id = ?", user.Id).First(&stored).Error)
	assert.Equal(t, before+expectedQuota, stored.Quota)
	assert.Equal(t, stored.Quota, claim.Quota)
	var events int64
	require.NoError(t, db.Model(&model.WalletRefundCreditEvent{}).Where("user_id = ? AND source_type = ?", user.Id, "desktop_reward").Count(&events).Error)
	assert.Equal(t, int64(1), events)

	// 同一用户重复领取被拒。
	_, err = ClaimDesktopRewardForStage(setting.DesktopRewardStageFirstConnect, desktopRewardIdentity(user.Id, "s"), now)
	assert.Equal(t, "reward_not_claimable", desktopRewardsErrorCode(t, err))

	// 同一身份换账号领取被拒（user 的 email 已被本档位占用）。
	twin := &model.User{Username: "twin", Password: "x", AffCode: "twin", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, Email: "USER@example.com"}
	require.NoError(t, db.Create(twin).Error)
	require.NoError(t, model.RegisterDesktopIssuedKey(202, twin.Id, "s2", true, now.Unix()))
	_, err = ClaimDesktopRewardForStage(setting.DesktopRewardStageFirstConnect, desktopRewardIdentity(twin.Id, "s"), now)
	assert.Equal(t, "reward_identity_taken", desktopRewardsErrorCode(t, err))

	// first_call：门槛内产生一条过线请求后可领取。
	require.NoError(t, db.Create(&model.Log{
		UserId: user.Id, CreatedAt: now.Unix(), Type: model.LogTypeConsume,
		TokenName: "t", TokenId: 201, PromptTokens: 2500, CompletionTokens: 10,
	}).Error)
	claim, err = ClaimDesktopRewardForStage(setting.DesktopRewardStageFirstCall, desktopRewardIdentity(user.Id, "s"), now)
	require.NoError(t, err)
	expectedCallQuota, err := model.DesktopRewardQuotaForCny(2)
	require.NoError(t, err)
	assert.Equal(t, expectedCallQuota, claim.QuotaCredited)

	// 全部领完后概览显示 claimed。
	view, err = DesktopRewardOverview(user.Id, now)
	require.NoError(t, err)
	require.Len(t, view.Rewards, 2)
	assert.Equal(t, DesktopRewardStatusClaimed, view.Rewards[0].Status)
	assert.Equal(t, DesktopRewardStatusClaimed, view.Rewards[1].Status)

	// 活动关闭后概览返回空列表，领取按已结束拒绝。
	useDesktopRewardsSetting(t, map[string]string{"enabled": "false"})
	view, err = DesktopRewardOverview(user.Id, now)
	require.NoError(t, err)
	assert.Empty(t, view.Rewards)
	_, err = ClaimDesktopRewardForStage(setting.DesktopRewardStageFirstCall, desktopRewardIdentity(user.Id, "s"), now)
	assert.Equal(t, "reward_campaign_ended", desktopRewardsErrorCode(t, err))
}

func TestDesktopRewardClaimDoubleSubmitKeepsSingleRow(t *testing.T) {
	db, user := setupDesktopRewardsTest(t)
	enableDesktopRewardsCampaign(t)
	now := time.Now().Unix()
	hashes := model.DesktopRewardIdentityHashes(&model.User{Email: "race@example.com"}, []string{"email"})
	require.Len(t, hashes, 1)

	claim, newQuota, err := model.ClaimDesktopReward(setting.DesktopRewardCampaign, setting.DesktopRewardStageFirstConnect, user.Id, hashes, 5000, now)
	require.NoError(t, err)
	assert.Positive(t, claim.Id)
	assert.Equal(t, 5000, newQuota)

	_, _, err = model.ClaimDesktopReward(setting.DesktopRewardCampaign, setting.DesktopRewardStageFirstConnect, user.Id, hashes, 5000, now)
	assert.ErrorIs(t, err, model.ErrDesktopRewardAlreadyClaimed)

	var claims int64
	require.NoError(t, db.Model(&model.DesktopRewardClaim{}).Where("user_id = ?", user.Id).Count(&claims).Error)
	assert.Equal(t, int64(1), claims)
	var uses int64
	require.NoError(t, db.Model(&model.DesktopRewardIdentityUse{}).Count(&uses).Error)
	assert.Equal(t, int64(1), uses)
}

func TestDesktopRewardSettingValidationAndSanitization(t *testing.T) {
	// 保存校验：坏值拒绝，好值放行。
	invalid := []struct{ key, value string }{
		{"desktop_rewards_setting.enabled", "yes"},
		{"desktop_rewards_setting.first_connect_amount_cny", "-1"},
		{"desktop_rewards_setting.first_call_amount_cny", "101"},
		{"desktop_rewards_setting.identity_providers", `["email","phone"]`},
		{"desktop_rewards_setting.attestation_keys", `[{"id":0,"secret":"0123456789abcdef"}]`},
		{"desktop_rewards_setting.attestation_keys", `[{"id":1,"secret":"zz"}]`},
		{"desktop_rewards_setting.attestation_keys", `[{"id":1,"secret":"0123456789abcdef"}]`},
		{"desktop_rewards_setting.campaign_ends_at", "-5"},
		{"desktop_rewards_setting.call_threshold_tokens", "0"},
		{"desktop_rewards_setting.call_window_hours", "1000"},
		{"desktop_rewards_setting.nope", "1"},
	}
	for _, item := range invalid {
		assert.Error(t, setting.ValidateDesktopRewardsOption(item.key, item.value), "key %s with %q must be rejected", item.key, item.value)
	}
	valid := []struct{ key, value string }{
		{"desktop_rewards_setting.enabled", "true"},
		{"desktop_rewards_setting.first_connect_amount_cny", "1.5"},
		{"desktop_rewards_setting.identity_providers", `["email","github"]`},
		{"desktop_rewards_setting.attestation_keys", `[{"id":1,"secret":"0123456789abcdef0123456789abcdef"}]`},
		{"desktop_rewards_setting.campaign_ends_at", "0"},
		{"desktop_rewards_setting.call_threshold_tokens", "2000"},
		{"desktop_rewards_setting.call_window_hours", "72"},
		{"something_else", "1"},
	}
	for _, item := range valid {
		assert.NoError(t, setting.ValidateDesktopRewardsOption(item.key, item.value), "key %s with %q must pass", item.key, item.value)
	}

	// 使用端兜底：坏配置归位。
	useDesktopRewardsSetting(t, map[string]string{
		"first_connect_amount_cny": "-3",
		"call_threshold_tokens":    "-2",
		"call_window_hours":        "0",
		"identity_providers":       `["email","email","phone"]`,
		"attestation_keys":         `[{"id":1,"secret":"short"},{"id":2,"secret":"0123456789abcdef0123456789abcdef"}]`,
	})
	snapshot := setting.SanitizedDesktopRewardsSetting()
	assert.Zero(t, snapshot.FirstConnectAmountCny, "negative amount disables the stage")
	assert.Equal(t, 1, snapshot.CallThresholdTokens)
	assert.Equal(t, 1, snapshot.CallWindowHours)
	assert.Equal(t, []string{"email"}, snapshot.IdentityProviders)
	require.Len(t, snapshot.AttestationKeys, 1)
	assert.Equal(t, 2, snapshot.AttestationKeys[0].Id)
	assert.Equal(t, "0123456789abcdef0123456789abcdef", setting.DesktopRewardAttestationSecretHex(snapshot, 2))
	assert.Empty(t, setting.DesktopRewardAttestationSecretHex(snapshot, 1))
}

// TestDesktopRewardTablesMigrateOnAllDialects 在真实数据库上验证三张新表
// AutoMigrate 幂等、唯一索引生效。环境变量未配置的方言自动跳过，CI 与本
// 地默认只跑 sqlite 分支；PostgreSQL/MySQL 验收时显式提供 DSN。
func TestDesktopRewardTablesMigrateOnAllDialects(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(":memory:")
			case "mysql":
				dsn := os.Getenv("TEST_MYSQL_DSN")
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				driver = mysql.Open(dsn)
			case "postgres":
				dsn := os.Getenv("TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.Open(dsn)
			}
			db, err := gorm.Open(driver, &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			defer func() { _ = sqlDB.Close() }()

			// 全新库迁移两次，证明幂等。
			for range 2 {
				require.NoError(t, db.AutoMigrate(&model.DesktopIssuedKey{}, &model.DesktopRewardClaim{}, &model.DesktopRewardIdentityUse{}))
			}
			if dialect != "sqlite" {
				// 共享实例上不留痕迹。
				defer func() {
					require.NoError(t, db.Migrator().DropTable("desktop_reward_identity_uses", "desktop_reward_claims", "desktop_issued_keys"))
				}()
			}

			now := time.Now().Unix()
			claim := &model.DesktopRewardClaim{Campaign: "desktop_trial_v1", Stage: "first_connect", UserId: 501, Quota: 500, CreatedAt: now}
			require.NoError(t, db.Create(claim).Error)
			duplicate := &model.DesktopRewardClaim{Campaign: "desktop_trial_v1", Stage: "first_connect", UserId: 501, Quota: 500, CreatedAt: now}
			require.Error(t, db.Create(duplicate).Error, "the (campaign, stage, user) unique index must hold on "+dialect)
			use := &model.DesktopRewardIdentityUse{Campaign: "desktop_trial_v1", Stage: "first_connect", IdentityHash: strings.Repeat("a", 64), ClaimId: claim.Id, CreatedAt: now}
			require.NoError(t, db.Create(use).Error)
			duplicateUse := &model.DesktopRewardIdentityUse{Campaign: "desktop_trial_v1", Stage: "first_connect", IdentityHash: strings.Repeat("a", 64), ClaimId: claim.Id + 1, CreatedAt: now}
			require.Error(t, db.Create(duplicateUse).Error, "the (campaign, stage, identity) unique index must hold on "+dialect)
			key := &model.DesktopIssuedKey{TokenId: 601, UserId: 501, SessionId: "sess", Attested: true, CreatedAt: now}
			require.NoError(t, db.Create(key).Error)
			require.NoError(t, db.Where(model.DesktopIssuedKey{TokenId: 601}).FirstOrCreate(&key).Error)
			var keyCount int64
			require.NoError(t, db.Model(&model.DesktopIssuedKey{}).Where("token_id = ?", 601).Count(&keyCount).Error)
			assert.Equal(t, int64(1), keyCount)
		})
	}
}
