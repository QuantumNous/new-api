package model

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// DesktopIssuedKey 记录「由桌面客户端登录会话创建的站点密钥」。只有出现在
// 这张表里的 token 才参与试用奖励的资格判断；token 被删除时记录保留（主键
// 是 token id，历史事实不随之消失），所以不做任何级联删除。
type DesktopIssuedKey struct {
	TokenId   int    `gorm:"primaryKey"`
	UserId    int    `gorm:"not null;index"`
	SessionId string `gorm:"type:varchar(64);not null"`
	Attested  bool   `gorm:"not null"`
	CreatedAt int64  `gorm:"type:bigint;not null"`
}

// DesktopRewardClaim 是一次成功领取。同一活动同一档位同一用户最多一行，由
// 唯一索引兜底，先到先得。
type DesktopRewardClaim struct {
	Id        int    `gorm:"primaryKey;autoIncrement"`
	Campaign  string `gorm:"type:varchar(32);not null;uniqueIndex:ux_desktop_reward_claim_user,priority:1"`
	Stage     string `gorm:"type:varchar(32);not null;uniqueIndex:ux_desktop_reward_claim_user,priority:2"`
	UserId    int    `gorm:"not null;uniqueIndex:ux_desktop_reward_claim_user,priority:3"`
	Quota     int    `gorm:"not null"`
	CreatedAt int64  `gorm:"type:bigint;not null"`
}

// DesktopRewardIdentityUse 是「同一身份在同一档位只能被使用一次」的占位记
// 录，IdentityHash 是 provider:identifier 的 sha256，避免在去重表里保存原
// 始身份值。
type DesktopRewardIdentityUse struct {
	Id           int    `gorm:"primaryKey;autoIncrement"`
	Campaign     string `gorm:"type:varchar(32);not null;uniqueIndex:ux_desktop_reward_identity_use,priority:1"`
	Stage        string `gorm:"type:varchar(32);not null;uniqueIndex:ux_desktop_reward_identity_use,priority:2"`
	IdentityHash string `gorm:"type:varchar(128);not null;uniqueIndex:ux_desktop_reward_identity_use,priority:3"`
	ClaimId      int    `gorm:"not null"`
	CreatedAt    int64  `gorm:"type:bigint;not null"`
}

var (
	ErrDesktopRewardAlreadyClaimed = errors.New("desktop reward already claimed")
	ErrDesktopRewardIdentityUsed   = errors.New("desktop reward identity already used")
	ErrDesktopRewardQuotaOverflow  = errors.New("desktop reward quota exceeds wallet limit")
)

// RegisterDesktopIssuedKey 幂等登记一枚桌面客户端创建的密钥。重复登记（同
// 一 token 重试）保留首行；登记失败只影响奖励资格，不影响密钥本身。
func RegisterDesktopIssuedKey(tokenId int, userId int, sessionId string, attested bool, now int64) error {
	if tokenId <= 0 || userId <= 0 {
		return errors.New("invalid desktop issued key")
	}
	record := DesktopIssuedKey{
		TokenId:   tokenId,
		UserId:    userId,
		SessionId: sessionId,
		Attested:  attested,
		CreatedAt: now,
	}
	return DB.Where(DesktopIssuedKey{TokenId: tokenId}).FirstOrCreate(&record).Error
}

// HasDesktopIssuedKey 判断用户是否至少有一枚桌面客户端创建的密钥。
func HasDesktopIssuedKey(userId int) (bool, error) {
	if userId <= 0 {
		return false, nil
	}
	var count int64
	err := DB.Model(&DesktopIssuedKey{}).Where("user_id = ?", userId).Count(&count).Error
	return count > 0, err
}

// DesktopIssuedKeyTokenIds 返回用户全部桌面密钥的 token id，用于跨库查消
// 费日志（日志可能在独立 LOG_DB，不能与主库 JOIN）。
func DesktopIssuedKeyTokenIds(userId int) ([]int, error) {
	if userId <= 0 {
		return nil, nil
	}
	var keys []DesktopIssuedKey
	if err := DB.Select("token_id").Where("user_id = ?", userId).Find(&keys).Error; err != nil {
		return nil, err
	}
	ids := make([]int, 0, len(keys))
	for _, key := range keys {
		ids = append(ids, key.TokenId)
	}
	return ids, nil
}

// UserHasClaimedDesktopReward 判断用户在某活动某档位是否已领取。
func UserHasClaimedDesktopReward(campaign string, stage string, userId int) (bool, error) {
	if userId <= 0 {
		return false, nil
	}
	var count int64
	err := DB.Model(&DesktopRewardClaim{}).
		Where("campaign = ? AND stage = ? AND user_id = ?", campaign, stage, userId).
		Count(&count).Error
	return count > 0, err
}

// DesktopRewardIdentityHashes 把用户已绑定的身份折算成去重哈希。只收配置
// 允许的 provider；一个身份值只会产生一个哈希（不同 provider 出现相同哈希
// 时按一次处理）。
func DesktopRewardIdentityHashes(user *User, providers []string) []string {
	if user == nil {
		return nil
	}
	hashes := make([]string, 0, len(providers))
	seen := make(map[string]bool, len(providers))
	for _, provider := range providers {
		identity := desktopRewardIdentityValue(user, provider)
		if identity == "" {
			continue
		}
		digest := sha256.Sum256([]byte("desktop_reward:" + provider + ":" + identity))
		value := hex.EncodeToString(digest[:])
		if seen[value] {
			continue
		}
		seen[value] = true
		hashes = append(hashes, value)
	}
	return hashes
}

func desktopRewardIdentityValue(user *User, provider string) string {
	switch provider {
	case "email":
		return strings.ToLower(strings.TrimSpace(user.Email))
	case "wechat":
		return strings.TrimSpace(user.WeChatId)
	case "github":
		return strings.TrimSpace(user.GitHubId)
	case "linuxdo":
		return strings.TrimSpace(user.LinuxDOId)
	case "telegram":
		return strings.TrimSpace(user.TelegramId)
	case "oidc":
		return strings.TrimSpace(user.OidcId)
	default:
		return ""
	}
}

// DesktopRewardQuotaForCny 把配置的人民币金额按站点充值换算折成钱包额度：
// quota = cny / Price * QuotaPerUnit，与用户充值同样的口径。Price 无效或
// 换算失败时返回错误，调用方不得入账。
func DesktopRewardQuotaForCny(amountCny float64) (int, error) {
	if amountCny <= 0 || math.IsNaN(amountCny) || math.IsInf(amountCny, 0) {
		return 0, errors.New("desktop reward amount must be positive")
	}
	price := operation_setting.Price
	if price <= 0 || math.IsNaN(price) || math.IsInf(price, 0) {
		return 0, errors.New("desktop reward conversion needs a positive price")
	}
	cny := decimal.NewFromFloat(amountCny)
	dPrice := decimal.NewFromFloat(price)
	quotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
	return common.WalletQuotaFromDecimalStrict(cny.Div(dPrice).Mul(quotaPerUnit))
}

// ClaimDesktopReward 在一个事务里完成「占位 + 身份去重 + 不可退额度入账 +
// 余额更新」，与 UserCheckin 同一范式。并发双击由两个唯一索引兜底：同一
// 用户撞 ux_desktop_reward_claim_user，同一身份撞 ux_desktop_reward_identity_use。
// 返回领取记录和入账后的新余额。
func ClaimDesktopReward(campaign string, stage string, userId int, identityHashes []string, quota int, now int64) (*DesktopRewardClaim, int, error) {
	if quota <= 0 || quota > common.MaxWalletQuota {
		return nil, 0, ErrDesktopRewardQuotaOverflow
	}
	fences, err := acquireUserQuotaMutationFences(userId)
	if err != nil {
		return nil, 0, err
	}
	committed := false
	defer func() { finalizeUserQuotaMutationFences(fences, committed) }()
	claim := &DesktopRewardClaim{}
	newQuota := 0
	err = DB.Transaction(func(tx *gorm.DB) error {
		claim = &DesktopRewardClaim{}
		newQuota = 0
		var claimedCount int64
		if err := tx.Model(&DesktopRewardClaim{}).
			Where("campaign = ? AND stage = ? AND user_id = ?", campaign, stage, userId).
			Count(&claimedCount).Error; err != nil {
			return err
		}
		if claimedCount > 0 {
			return ErrDesktopRewardAlreadyClaimed
		}
		if len(identityHashes) > 0 {
			var usedCount int64
			if err := tx.Model(&DesktopRewardIdentityUse{}).
				Where("campaign = ? AND stage = ? AND identity_hash IN ?", campaign, stage, identityHashes).
				Count(&usedCount).Error; err != nil {
				return err
			}
			if usedCount > 0 {
				return ErrDesktopRewardIdentityUsed
			}
		}
		claim = &DesktopRewardClaim{
			Campaign:  campaign,
			Stage:     stage,
			UserId:    userId,
			Quota:     quota,
			CreatedAt: now,
		}
		if err := tx.Create(claim).Error; err != nil {
			if isDesktopRewardUniqueViolation(err) {
				return ErrDesktopRewardAlreadyClaimed
			}
			return err
		}
		for _, identityHash := range identityHashes {
			use := &DesktopRewardIdentityUse{
				Campaign:     campaign,
				Stage:        stage,
				IdentityHash: identityHash,
				ClaimId:      claim.Id,
				CreatedAt:    now,
			}
			if err := tx.Create(use).Error; err != nil {
				if isDesktopRewardUniqueViolation(err) {
					return ErrDesktopRewardIdentityUsed
				}
				return err
			}
		}
		var user User
		if err := lockForUpdate(tx).Select("id", "quota").Where("id = ?", userId).First(&user).Error; err != nil {
			return err
		}
		if user.Quota < 0 || user.Quota > common.MaxWalletQuota-quota {
			return ErrDesktopRewardQuotaOverflow
		}
		if err := recordWalletRefundCreditTx(tx, user, walletRefundNonrefundable, "desktop_reward", int64(claim.Id), int64(quota), stage); err != nil {
			return err
		}
		result := tx.Model(&User{}).Where("id = ?", userId).
			Update("quota", gorm.Expr("quota + ?", quota))
		if result.Error != nil || result.RowsAffected != 1 {
			return errors.New("desktop reward failed to update quota")
		}
		newQuota = user.Quota + quota
		return fences.verify()
	})
	if err != nil {
		return nil, 0, err
	}
	committed = true
	syncCreditUserQuotaCache(fences, userId, quota, "desktop_reward")
	return claim, newQuota, nil
}

func isDesktopRewardUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "unique constraint") ||
		strings.Contains(message, "duplicate entry") ||
		strings.Contains(message, "duplicate key")
}

// UserHasQualifyingDesktopCall 判断窗口期内是否有一条桌面密钥产生的成功
// 计费请求，其总 token 数（prompt + completion + 缓存读写）超过门槛。缓存
// token 记在日志 other 扁平 JSON 的 cache_tokens / cache_write_tokens 里，
// 无法跨库 SQL 化，只能取回逐条解析。
//
// 扫描按 id 倒序分页，最多看 desktopRewardMaxScannedRows 条：真实用户满足
// 条件的调用几乎必然出现在最近几千条里；这条上限只影响极端调用量下的判定
// 及时性，不影响正确性之外的行为。
func UserHasQualifyingDesktopCall(tokenIds []int, sinceUnix int64, thresholdTokens int) (bool, error) {
	if len(tokenIds) == 0 || thresholdTokens < 1 || sinceUnix <= 0 {
		return false, nil
	}
	const pageSize = 200
	scanned := 0
	order := "id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("")
	}
	query := LOG_DB.Model(&Log{}).
		Select("id", "prompt_tokens", "completion_tokens", "other").
		Where("type = ? AND token_id IN ? AND created_at >= ?", LogTypeConsume, tokenIds, sinceUnix).
		Order(order)
	for scanned < desktopRewardMaxScannedRows {
		var rows []Log
		if err := query.Limit(pageSize).Offset(scanned).Find(&rows).Error; err != nil {
			return false, err
		}
		for _, row := range rows {
			if desktopCallTotalTokens(row.PromptTokens, row.CompletionTokens, row.Other) > thresholdTokens {
				return true, nil
			}
		}
		scanned += len(rows)
		if len(rows) < pageSize {
			break
		}
	}
	return false, nil
}

const desktopRewardMaxScannedRows = 2000

// desktopCallTotalTokens 计算单条消费日志的总 token。缓存值可能被不同引擎
// 往返序列化成浮点写法，用原始文本解析并只接受安全范围的整数，坏值按 0 处
// 理（宁可漏判门槛也不放大）。
func desktopCallTotalTokens(promptTokens int, completionTokens int, other string) int {
	total := promptTokens + completionTokens
	if total < 0 {
		return 0
	}
	if other == "" {
		return total
	}
	var fields map[string]common.RawMessage
	if err := common.UnmarshalJsonStr(other, &fields); err != nil {
		return total
	}
	for _, key := range []string{"cache_tokens", "cache_write_tokens"} {
		raw, ok := fields[key]
		if !ok {
			continue
		}
		value, err := strconv.Atoi(strings.TrimSpace(string(raw)))
		if err != nil || value <= 0 || value > 1_000_000_000 {
			continue
		}
		if total+value < 0 {
			return 0
		}
		total += value
	}
	return total
}

// DesktopRewardEligibility 汇总一次资格判断所需的查询结果，供服务层组装
// 面向客户端的档位状态。
type DesktopRewardEligibility struct {
	HasIssuedKey      bool
	HasQualifyingCall bool
}

// LoadDesktopRewardEligibility 一次读出两档资格所需的数据。first_connect
// 只看 HasIssuedKey；first_call 还要 HasQualifyingCall。
func LoadDesktopRewardEligibility(userId int, windowStart int64, thresholdTokens int) (DesktopRewardEligibility, error) {
	eligibility := DesktopRewardEligibility{}
	hasKey, err := HasDesktopIssuedKey(userId)
	if err != nil {
		return eligibility, err
	}
	eligibility.HasIssuedKey = hasKey
	if !hasKey {
		return eligibility, nil
	}
	tokenIds, err := DesktopIssuedKeyTokenIds(userId)
	if err != nil {
		return eligibility, err
	}
	eligibility.HasQualifyingCall, err = UserHasQualifyingDesktopCall(tokenIds, windowStart, thresholdTokens)
	return eligibility, err
}
