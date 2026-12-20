package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/go-redis/redis/v8"
)

// 挑战签名（attestation）：官方发行包在编译期带着一把 HMAC 密钥。客户端先
// 用桌面会话取一次性 nonce，再用密钥对「nonce + 会话 + 用户 + 时间 + 用途」
// 签名放进请求头。服务端验签通过才把密钥建 Key / 领奖动作记为官方客户端
// 所为。社区构建没有密钥：require_attestation 关闭时它们照常工作，只是
// 记录的 attested 为 false。
const (
	DesktopRewardAttestationHeader     = "X-Desktop-Attestation"
	DesktopRewardAttestationTTLSeconds = 600
	desktopRewardAttestationContext    = "desktop-reward-attest-v1"
	desktopRewardAttestationMaxSkew    = 300
)

const (
	DesktopRewardAttestationPurposeCreateKey = "create_key"
	// 领奖用途按档位拼接，例如 claim:first_connect。
	desktopRewardAttestationPurposeClaimPrefix = "claim:"
)

const (
	DesktopRewardStatusClaimable = "claimable"
	DesktopRewardStatusLocked    = "locked"
	DesktopRewardStatusClaimed   = "claimed"
	DesktopRewardStatusExpired   = "expired"
)

const (
	desktopRewardLockedReasonIdentity   = "identity_binding"
	desktopRewardLockedReasonKeyMissing = "desktop_key_missing"
	desktopRewardLockedReasonCall       = "qualifying_call_missing"
)

type DesktopRewardError struct {
	Code  string
	Cause error
}

func (err *DesktopRewardError) Error() string {
	if err.Cause != nil {
		return fmt.Sprintf("%s: %v", err.Code, err.Cause)
	}
	return err.Code
}

func (err *DesktopRewardError) Unwrap() error {
	return err.Cause
}

func desktopRewardError(code string, cause error) *DesktopRewardError {
	return &DesktopRewardError{Code: code, Cause: cause}
}

// DesktopRewardHTTPStatus 把奖励接口的错误码映射到 HTTP 状态。
func DesktopRewardHTTPStatus(code string) int {
	switch code {
	case "desktop_session_required":
		return 403
	case "reward_unknown":
		return 404
	case "reward_identity_required":
		return 403
	case "reward_campaign_ended":
		return 410
	case "reward_not_claimable", "reward_identity_taken":
		return 409
	case "reward_attestation_missing", "reward_attestation_invalid", "reward_attestation_not_configured":
		return 400
	case "temporarily_unavailable":
		return 503
	default:
		return 400
	}
}

// DesktopRewardClaimPurpose 返回某档位领取动作的挑战签名用途。
func DesktopRewardClaimPurpose(stage string) string {
	return desktopRewardAttestationPurposeClaimPrefix + stage
}

type DesktopRewardAttestationView struct {
	Nonce            string `json:"nonce"`
	KeyId            int    `json:"keyId"`
	ExpiresAtEpochMs int64  `json:"expiresAtEpochMs"`
	TTLSeconds       int    `json:"ttlSeconds"`
}

type desktopRewardAttestationRecord struct {
	SessionId string `json:"session_id"`
	UserId    int    `json:"user_id"`
	CreatedAt int64  `json:"created_at"`
	ExpiresAt int64  `json:"expires_at"`
}

// IssueDesktopRewardAttestation 为一次官方客户端签名发放一次性 nonce。nonce
// 绑定当前桌面会话，短 TTL，未验证前可反复取新的。
func IssueDesktopRewardAttestation(identity AuthIdentity) (*DesktopRewardAttestationView, error) {
	if !DesktopDeviceAuthorizationAvailable() {
		return nil, desktopRewardError("temporarily_unavailable", nil)
	}
	if identity.UserID <= 0 || identity.SessionID == "" {
		return nil, desktopRewardError("desktop_session_required", nil)
	}
	snapshot := setting.SanitizedDesktopRewardsSetting()
	if len(snapshot.AttestationKeys) == 0 {
		return nil, desktopRewardError("reward_attestation_not_configured", nil)
	}
	now := time.Now().Unix()
	record := desktopRewardAttestationRecord{
		SessionId: identity.SessionID,
		UserId:    identity.UserID,
		CreatedAt: now,
		ExpiresAt: now + DesktopRewardAttestationTTLSeconds,
	}
	payload, err := common.Marshal(record)
	if err != nil {
		return nil, desktopRewardError("temporarily_unavailable", err)
	}
	for range 4 {
		nonce, genErr := common.GenerateRandomCharsKey(32)
		if genErr != nil || len(nonce) < 24 {
			continue
		}
		key := desktopRewardAttestationKey(desktopAuthorizationDigest(nonce))
		if err := common.RDB.Set(context.Background(), key, string(payload), time.Duration(DesktopRewardAttestationTTLSeconds)*time.Second).Err(); err != nil {
			return nil, desktopRewardError("temporarily_unavailable", err)
		}
		keyId := 0
		for _, candidate := range snapshot.AttestationKeys {
			if candidate.Id > keyId {
				keyId = candidate.Id
			}
		}
		return &DesktopRewardAttestationView{
			Nonce:            nonce,
			KeyId:            keyId,
			ExpiresAtEpochMs: record.ExpiresAt * 1000,
			TTLSeconds:       DesktopRewardAttestationTTLSeconds,
		}, nil
	}
	return nil, desktopRewardError("temporarily_unavailable", errors.New("could not allocate an attestation nonce"))
}

func desktopRewardAttestationKey(digest string) string {
	return "desktop:v2:reward-attest:" + digest
}

// ConsumeDesktopRewardAttestation 校验并原子消费一次挑战签名头。校验顺序
// 故意先验签再消费：签名错误不烧掉 nonce，官方客户端重试无需重新取数。
func ConsumeDesktopRewardAttestation(headerValue string, identity AuthIdentity, purpose string) error {
	if !DesktopDeviceAuthorizationAvailable() {
		return desktopRewardError("temporarily_unavailable", nil)
	}
	if identity.UserID <= 0 || identity.SessionID == "" {
		return desktopRewardError("desktop_session_required", nil)
	}
	keyId, timestamp, nonce, signature, ok := parseDesktopRewardAttestationHeader(headerValue)
	if !ok {
		return desktopRewardError("reward_attestation_invalid", nil)
	}
	now := time.Now().Unix()
	if math.Abs(float64(now-timestamp)) > desktopRewardAttestationMaxSkew {
		return desktopRewardError("reward_attestation_invalid", nil)
	}
	snapshot := setting.SanitizedDesktopRewardsSetting()
	secretHex := setting.DesktopRewardAttestationSecretHex(snapshot, keyId)
	if secretHex == "" {
		return desktopRewardError("reward_attestation_invalid", nil)
	}
	secret, err := hex.DecodeString(secretHex)
	if err != nil {
		return desktopRewardError("reward_attestation_invalid", nil)
	}
	message := strings.Join([]string{
		desktopRewardAttestationContext,
		nonce,
		identity.SessionID,
		strconv.Itoa(identity.UserID),
		strconv.FormatInt(timestamp, 10),
		purpose,
	}, "\n")
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(message))
	expected := mac.Sum(nil)
	got, err := hex.DecodeString(signature)
	if err != nil || len(got) != len(expected) || !hmac.Equal(got, expected) {
		return desktopRewardError("reward_attestation_invalid", nil)
	}

	ctx := context.Background()
	key := desktopRewardAttestationKey(desktopAuthorizationDigest(nonce))
	raw, err := common.RDB.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return desktopRewardError("reward_attestation_invalid", nil)
	}
	if err != nil {
		return desktopRewardError("temporarily_unavailable", err)
	}
	var record desktopRewardAttestationRecord
	if err := common.UnmarshalJsonStr(raw, &record); err != nil {
		return desktopRewardError("reward_attestation_invalid", nil)
	}
	if record.SessionId != identity.SessionID || record.UserId != identity.UserID || record.ExpiresAt <= now {
		return desktopRewardError("reward_attestation_invalid", nil)
	}
	// 原子消费：只有值仍与读到的一致时才删除，两个并发请求复用同一 nonce
	// 时只有一个能成功。
	const consumeScript = `
if redis.call('GET', KEYS[1]) == ARGV[1] then
  redis.call('DEL', KEYS[1])
  return 1
end
return 0
`
	consumed, err := common.RDB.Eval(ctx, consumeScript, []string{key}, raw).Int()
	if err != nil {
		return desktopRewardError("temporarily_unavailable", err)
	}
	if consumed != 1 {
		return desktopRewardError("reward_attestation_invalid", nil)
	}
	return nil
}

// parseDesktopRewardAttestationHeader 解析
// "v1 k=<id> t=<unix> n=<nonce> s=<hex>"。多余字段与乱序都拒绝。
func parseDesktopRewardAttestationHeader(value string) (keyId int, timestamp int64, nonce string, signature string, ok bool) {
	parts := strings.Fields(strings.TrimSpace(value))
	if len(parts) != 5 || parts[0] != "v1" {
		return 0, 0, "", "", false
	}
	keyIdString, hasKey := strings.CutPrefix(parts[1], "k=")
	timestampString, hasTimestamp := strings.CutPrefix(parts[2], "t=")
	nonce, hasNonce := strings.CutPrefix(parts[3], "n=")
	signature, hasSignature := strings.CutPrefix(parts[4], "s=")
	if !hasKey || !hasTimestamp || !hasNonce || !hasSignature {
		return 0, 0, "", "", false
	}
	keyId, err := strconv.Atoi(keyIdString)
	if err != nil || keyId <= 0 {
		return 0, 0, "", "", false
	}
	timestamp, err = strconv.ParseInt(timestampString, 10, 64)
	if err != nil || timestamp <= 0 {
		return 0, 0, "", "", false
	}
	if len(nonce) < 24 || len(nonce) > 128 || len(signature) != 64 {
		return 0, 0, "", "", false
	}
	return keyId, timestamp, nonce, signature, true
}

// 桌面客户端建 Key 的固定形状：UA 前缀、密钥名（现行与 0.4.22 前的旧名）
// 以及请求体的固定参数。缺任何一项都不登记为桌面密钥。
var (
	desktopRewardTokenNamePattern = regexp.MustCompile(`^野菜API [A-Za-z0-9]{1,24}-[0-9a-f]{8}-[0-9a-f]{16}$`)
	desktopRewardLegacyTokenName  = regexp.MustCompile(`^野菜API [A-Za-z0-9]{1,12}-[0-9a-f]{16}$`)
)

// DesktopTokenLooksClientMinted 判断一次 AddToken 是否符合桌面客户端的固定
// 形状。token 传入的是请求绑定后（可能经过 auto 分组归一）的值，客户端从
// 不使用 auto 分组，所以归一不会影响判定。
func DesktopTokenLooksClientMinted(userAgent string, token *model.Token) bool {
	if !strings.HasPrefix(userAgent, "YesChoyDesktop/") {
		return false
	}
	if token == nil {
		return false
	}
	name := strings.TrimSpace(token.Name)
	if !desktopRewardTokenNamePattern.MatchString(name) && !desktopRewardLegacyTokenName.MatchString(name) {
		return false
	}
	return token.UnlimitedQuota &&
		token.ExpiredTime == -1 &&
		token.ModelLimitsEnabled &&
		!token.CrossGroupRetry &&
		token.Group != "auto" &&
		(token.AllowIps == nil || strings.TrimSpace(*token.AllowIps) == "")
}

// RegisterDesktopIssuedKeyFromToken 在 AddToken 成功后登记桌面密钥。登记失
// 败只影响奖励资格，永远不让密钥创建本身失败。返回的错误只用于日志。
func RegisterDesktopIssuedKeyFromToken(identity AuthIdentity, userAgent string, token *model.Token, attestationHeader string, now int64) error {
	if identity.UserID <= 0 || identity.SessionID == "" || token == nil || token.Id <= 0 {
		return nil
	}
	if !DesktopTokenLooksClientMinted(userAgent, token) {
		return nil
	}
	attested := false
	snapshot := setting.SanitizedDesktopRewardsSetting()
	if snapshot.RequireAttestation {
		if err := ConsumeDesktopRewardAttestation(attestationHeader, identity, DesktopRewardAttestationPurposeCreateKey); err != nil {
			return err
		}
		attested = true
	}
	return model.RegisterDesktopIssuedKey(token.Id, identity.UserID, identity.SessionID, attested, now)
}

// DesktopRewardStageView 是面向客户端的一档奖励的状态快照。
type DesktopRewardStageView struct {
	Id               string   `json:"id"`
	AmountCny        float64  `json:"amount"`
	Quota            int      `json:"quota"`
	Status           string   `json:"status"`
	LockedReasons    []string `json:"lockedReasons,omitempty"`
	ExpiresAtEpochMs int64    `json:"expiresAtEpochMs"`
}

// DesktopRewardOverviewView 是 GET /api/desktop/v2/rewards 的载荷。
type DesktopRewardOverviewView struct {
	Campaign         string                   `json:"campaign"`
	Currency         string                   `json:"currency"`
	ExpiresAtEpochMs int64                    `json:"expiresAtEpochMs"`
	Rewards          []DesktopRewardStageView `json:"rewards"`
}

// DesktopRewardOverview 汇总两档奖励的当前状态。活动未启用时返回空档位列
// 表，客户端据此隐藏入口。
func DesktopRewardOverview(userId int, now time.Time) (*DesktopRewardOverviewView, error) {
	view := &DesktopRewardOverviewView{
		Campaign:         setting.DesktopRewardCampaign,
		Currency:         "CNY",
		Rewards:          []DesktopRewardStageView{},
		ExpiresAtEpochMs: 0,
	}
	if userId <= 0 {
		return nil, desktopRewardError("desktop_session_required", nil)
	}
	snapshot := setting.SanitizedDesktopRewardsSetting()
	if !setting.DesktopRewardCampaignActive(now.Unix()) {
		return view, nil
	}
	view.ExpiresAtEpochMs = snapshot.CampaignEndsAt * 1000

	user, err := model.GetUserById(userId, false)
	if err != nil {
		return nil, desktopRewardError("temporarily_unavailable", err)
	}
	identityHashes := model.DesktopRewardIdentityHashes(user, snapshot.IdentityProviders)
	windowStart := now.Unix() - int64(snapshot.CallWindowHours)*3600
	eligibility, err := model.LoadDesktopRewardEligibility(userId, windowStart, snapshot.CallThresholdTokens)
	if err != nil {
		return nil, desktopRewardError("temporarily_unavailable", err)
	}

	stages := []struct {
		id      string
		amount  float64
		missing string
	}{
		{setting.DesktopRewardStageFirstConnect, snapshot.FirstConnectAmountCny, desktopRewardLockedReasonKeyMissing},
		{setting.DesktopRewardStageFirstCall, snapshot.FirstCallAmountCny, desktopRewardLockedReasonCall},
	}
	for _, stage := range stages {
		if stage.amount <= 0 {
			continue
		}
		stageView := DesktopRewardStageView{
			Id:               stage.id,
			AmountCny:        stage.amount,
			Quota:            desktopRewardQuotaForDisplay(stage.amount),
			Status:           DesktopRewardStatusClaimable,
			ExpiresAtEpochMs: view.ExpiresAtEpochMs,
		}
		claimed, err := model.UserHasClaimedDesktopReward(setting.DesktopRewardCampaign, stage.id, userId)
		if err != nil {
			return nil, desktopRewardError("temporarily_unavailable", err)
		}
		switch {
		case claimed:
			stageView.Status = DesktopRewardStatusClaimed
		case snapshot.CampaignEndsAt > 0 && now.Unix() >= snapshot.CampaignEndsAt:
			stageView.Status = DesktopRewardStatusExpired
		default:
			var reasons []string
			if stage.id == setting.DesktopRewardStageFirstConnect && !eligibility.HasIssuedKey {
				reasons = append(reasons, desktopRewardLockedReasonKeyMissing)
			}
			if stage.id == setting.DesktopRewardStageFirstCall && !eligibility.HasQualifyingCall {
				reasons = append(reasons, desktopRewardLockedReasonCall)
			}
			if len(identityHashes) == 0 {
				reasons = append(reasons, desktopRewardLockedReasonIdentity)
			}
			if len(reasons) > 0 {
				stageView.Status = DesktopRewardStatusLocked
				stageView.LockedReasons = reasons
			}
		}
		view.Rewards = append(view.Rewards, stageView)
	}
	return view, nil
}

func desktopRewardQuotaForDisplay(amountCny float64) int {
	quota, err := model.DesktopRewardQuotaForCny(amountCny)
	if err != nil {
		return 0
	}
	return quota
}

// DesktopRewardClaimView 是 POST /api/desktop/v2/rewards/:stage/claim 成功时的
// 载荷。Quota 是入账后的新余额，客户端用它刷新显示。
type DesktopRewardClaimView struct {
	Id               string  `json:"id"`
	Status           string  `json:"status"`
	AmountCny        float64 `json:"amount"`
	QuotaCredited    int     `json:"quotaCredited"`
	Quota            int     `json:"quota"`
	ClaimedAtEpochMs int64   `json:"claimedAtEpochMs"`
}

// ClaimDesktopRewardForStage 校验并领取一档奖励。资格在事务外先查一遍给
// 出可读错误，事务内的唯一索引仍是最终裁决。
func ClaimDesktopRewardForStage(stage string, identity AuthIdentity, now time.Time) (*DesktopRewardClaimView, error) {
	if !setting.DesktopRewardStageExists(stage) {
		return nil, desktopRewardError("reward_unknown", nil)
	}
	if identity.UserID <= 0 || identity.SessionID == "" {
		return nil, desktopRewardError("desktop_session_required", nil)
	}
	snapshot := setting.SanitizedDesktopRewardsSetting()
	if !setting.DesktopRewardCampaignActive(now.Unix()) {
		return nil, desktopRewardError("reward_campaign_ended", nil)
	}
	amount := 0.0
	switch stage {
	case setting.DesktopRewardStageFirstConnect:
		amount = snapshot.FirstConnectAmountCny
	case setting.DesktopRewardStageFirstCall:
		amount = snapshot.FirstCallAmountCny
	}
	if amount <= 0 {
		return nil, desktopRewardError("reward_not_claimable", nil)
	}
	user, err := model.GetUserById(identity.UserID, false)
	if err != nil {
		return nil, desktopRewardError("temporarily_unavailable", err)
	}
	identityHashes := model.DesktopRewardIdentityHashes(user, snapshot.IdentityProviders)
	if len(identityHashes) == 0 {
		return nil, desktopRewardError("reward_identity_required", nil)
	}
	quota, err := model.DesktopRewardQuotaForCny(amount)
	if err != nil || quota <= 0 {
		common.SysError(common.LogText("desktop reward quota conversion failed for stage %s: %v", stage, err))
		return nil, desktopRewardError("temporarily_unavailable", err)
	}
	if claimed, err := model.UserHasClaimedDesktopReward(setting.DesktopRewardCampaign, stage, identity.UserID); err != nil {
		return nil, desktopRewardError("temporarily_unavailable", err)
	} else if claimed {
		return nil, desktopRewardError("reward_not_claimable", nil)
	}
	switch stage {
	case setting.DesktopRewardStageFirstConnect:
		hasKey, err := model.HasDesktopIssuedKey(identity.UserID)
		if err != nil {
			return nil, desktopRewardError("temporarily_unavailable", err)
		}
		if !hasKey {
			return nil, desktopRewardError("reward_not_claimable", nil)
		}
	case setting.DesktopRewardStageFirstCall:
		windowStart := now.Unix() - int64(snapshot.CallWindowHours)*3600
		eligibility, err := model.LoadDesktopRewardEligibility(identity.UserID, windowStart, snapshot.CallThresholdTokens)
		if err != nil {
			return nil, desktopRewardError("temporarily_unavailable", err)
		}
		if !eligibility.HasQualifyingCall {
			return nil, desktopRewardError("reward_not_claimable", nil)
		}
	}
	claim, newQuota, err := model.ClaimDesktopReward(setting.DesktopRewardCampaign, stage, identity.UserID, identityHashes, quota, now.Unix())
	if err != nil {
		switch {
		case errors.Is(err, model.ErrDesktopRewardAlreadyClaimed):
			return nil, desktopRewardError("reward_not_claimable", nil)
		case errors.Is(err, model.ErrDesktopRewardIdentityUsed):
			return nil, desktopRewardError("reward_identity_taken", nil)
		case errors.Is(err, model.ErrDesktopRewardQuotaOverflow):
			common.SysError(common.LogText("desktop reward quota overflow for user %d stage %s", identity.UserID, stage))
			return nil, desktopRewardError("reward_not_claimable", nil)
		}
		return nil, desktopRewardError("temporarily_unavailable", err)
	}
	return &DesktopRewardClaimView{
		Id:               stage,
		Status:           DesktopRewardStatusClaimed,
		AmountCny:        amount,
		QuotaCredited:    quota,
		Quota:            newQuota,
		ClaimedAtEpochMs: claim.CreatedAt * 1000,
	}, nil
}
