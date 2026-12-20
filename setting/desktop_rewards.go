package setting

import (
	"encoding/hex"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

// 桌面客户端试用奖励的活动标识与奖励档位。档位 id 同时是对外 API 的路径参数
// 和 desktop_reward_claims 的去重键，发布后不可改名。
const (
	DesktopRewardCampaign          = "desktop_trial_v1"
	DesktopRewardStageFirstConnect = "first_connect"
	DesktopRewardStageFirstCall    = "first_call"
)

// DesktopRewardsSettingKeyPrefix 是本配置组写入 Option 表的键前缀，完整的
// Option 键形如 desktop_rewards_setting.enabled。
const DesktopRewardsSettingKeyPrefix = "desktop_rewards_setting."

// DesktopRewardIdentityProviders 列出可参与「同一身份只领一次」去重的身份
// 类型。email 只能经绑定验证流程写入（UpdateSelf 不开放该字段），其余第三
// 方 id 均由对应 OAuth 回调写入，都可作为稳定身份。
var DesktopRewardIdentityProviders = []string{
	"email", "wechat", "github", "linuxdo", "telegram", "oidc",
}

// DesktopRewardAttestationKey 是官方包编译进客户端的 HMAC 密钥。id 用于版
// 本轮换：客户端在签名头里带 id，服务端按 id 找密钥验签；保留旧 id 即可平
// 滑换钥。
type DesktopRewardAttestationKey struct {
	Id     int    `json:"id"`
	Secret string `json:"secret"` // 十六进制，至少 16 字节
}

// DesktopRewardsSetting 控制桌面客户端「首次建 Key ¥1 / 首次真实调用 ¥2」
// 试用奖励。金额按人民币配置，领取时按站点充值换算（Price 是 1 美元的人民
// 币价格）折成额度入账；展示口径始终是配置的人民币金额。
//
// 上线顺序：先写入 attestation_keys，再打开 require_attestation，最后才把
// enabled 设为 true 对外发放；紧急停发只需把 enabled 设为 false。
type DesktopRewardsSetting struct {
	Enabled               bool                          `json:"enabled"`
	FirstConnectAmountCny float64                       `json:"first_connect_amount_cny"`
	FirstCallAmountCny    float64                       `json:"first_call_amount_cny"`
	IdentityProviders     []string                      `json:"identity_providers"`
	RequireAttestation    bool                          `json:"require_attestation"`
	AttestationKeys       []DesktopRewardAttestationKey `json:"attestation_keys"`
	CampaignEndsAt        int64                         `json:"campaign_ends_at"` // unix 秒，0 表示长期有效
	CallThresholdTokens   int                           `json:"call_threshold_tokens"`
	CallWindowHours       int                           `json:"call_window_hours"`
}

var desktopRewardsSetting = DesktopRewardsSetting{
	Enabled:               false,
	FirstConnectAmountCny: 1,
	FirstCallAmountCny:    2,
	IdentityProviders:     []string{"email", "wechat", "github", "linuxdo", "telegram", "oidc"},
	RequireAttestation:    false,
	AttestationKeys:       nil,
	CampaignEndsAt:        0,
	CallThresholdTokens:   2000,
	CallWindowHours:       72,
}

func init() {
	config.GlobalConfig.Register("desktop_rewards_setting", &desktopRewardsSetting)
}

// GetDesktopRewardsSetting 返回配置快照。字段均为值类型或整体替换的切片，
// 读取方按值使用，不跨调用持有内部指针。
func GetDesktopRewardsSetting() DesktopRewardsSetting {
	return desktopRewardsSetting
}

// DesktopRewardStageExists 判断档位 id 是否已定义。
func DesktopRewardStageExists(stage string) bool {
	return stage == DesktopRewardStageFirstConnect || stage == DesktopRewardStageFirstCall
}

// DesktopRewardCampaignActive 判断活动当前是否对外发放（开关打开且未过
// 期）。
func DesktopRewardCampaignActive(nowUnix int64) bool {
	if !desktopRewardsSetting.Enabled {
		return false
	}
	if desktopRewardsSetting.CampaignEndsAt <= 0 {
		return true
	}
	return nowUnix < desktopRewardsSetting.CampaignEndsAt
}

// SanitizedDesktopRewardsSetting 返回修好越界值后的配置快照。Root 经
// Option API 写入的值已过保存校验，这里在使用端再兜底一次，防止绕过保存
// 路径（批量导入、旧库直读）的坏配置把奖励放大或触发除零。
func SanitizedDesktopRewardsSetting() DesktopRewardsSetting {
	snapshot := desktopRewardsSetting
	snapshot.FirstConnectAmountCny = sanitizeDesktopRewardAmountCny(snapshot.FirstConnectAmountCny)
	snapshot.FirstCallAmountCny = sanitizeDesktopRewardAmountCny(snapshot.FirstCallAmountCny)
	if snapshot.CallThresholdTokens < 1 {
		snapshot.CallThresholdTokens = 1
	}
	if snapshot.CallWindowHours < 1 {
		snapshot.CallWindowHours = 1
	}
	if snapshot.CallWindowHours > 24*30 {
		snapshot.CallWindowHours = 24 * 30
	}
	if snapshot.CampaignEndsAt < 0 {
		snapshot.CampaignEndsAt = 0
	}
	providers := make([]string, 0, len(snapshot.IdentityProviders))
	for _, provider := range snapshot.IdentityProviders {
		provider = strings.ToLower(strings.TrimSpace(provider))
		if slices.Contains(DesktopRewardIdentityProviders, provider) && !slices.Contains(providers, provider) {
			providers = append(providers, provider)
		}
	}
	snapshot.IdentityProviders = providers
	keys := make([]DesktopRewardAttestationKey, 0, len(snapshot.AttestationKeys))
	seenKeyIds := make(map[int]bool, len(snapshot.AttestationKeys))
	for _, key := range snapshot.AttestationKeys {
		if key.Id <= 0 || seenKeyIds[key.Id] {
			continue
		}
		if secret, ok := parseDesktopRewardAttestationSecret(key.Secret); ok {
			seenKeyIds[key.Id] = true
			keys = append(keys, DesktopRewardAttestationKey{Id: key.Id, Secret: secret})
		}
	}
	snapshot.AttestationKeys = keys
	return snapshot
}

// sanitizeDesktopRewardAmountCny 把单档金额夹到 (0, 上限] 并保留两位小数；
// 非法或非正值归零，即该档位实际停发。
func sanitizeDesktopRewardAmountCny(amount float64) float64 {
	if math.IsNaN(amount) || math.IsInf(amount, 0) || amount <= 0 {
		return 0
	}
	amount = math.Round(amount*100) / 100
	return min(amount, desktopRewardMaxAmountCny)
}

// DesktopRewardAttestationSecretHex 返回密钥 id 对应的原始十六进制密钥串；
// 未配置该 id 返回空串。输入应是 SanitizedDesktopRewardsSetting 的快照。
func DesktopRewardAttestationSecretHex(snapshot DesktopRewardsSetting, keyId int) string {
	for _, key := range snapshot.AttestationKeys {
		if key.Id == keyId {
			return key.Secret
		}
	}
	return ""
}

func parseDesktopRewardAttestationSecret(value string) (string, bool) {
	value = strings.TrimSpace(value)
	raw, err := hex.DecodeString(value)
	if err != nil || len(raw) < 16 || len(raw) > 128 {
		return "", false
	}
	return strings.ToLower(value), true
}

const desktopRewardMaxAmountCny = 100

// ValidateDesktopRewardsOption 是保存入口（validateOptionValue）对
// desktop_rewards_setting.* 每个键的校验。key 是完整 Option 键。
func ValidateDesktopRewardsOption(key string, value string) error {
	field, ok := strings.CutPrefix(key, DesktopRewardsSettingKeyPrefix)
	if !ok {
		return nil
	}
	switch field {
	case "enabled", "require_attestation":
		if _, err := strconv.ParseBool(strings.TrimSpace(value)); err != nil {
			return fmt.Errorf("%s 必须是布尔值", key)
		}
	case "first_connect_amount_cny", "first_call_amount_cny":
		amount, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil || math.IsNaN(amount) || math.IsInf(amount, 0) || amount < 0 || amount > desktopRewardMaxAmountCny {
			return fmt.Errorf("%s 必须是 0 到 %d 之间的金额（人民币）", key, desktopRewardMaxAmountCny)
		}
	case "identity_providers":
		var providers []string
		if err := common.UnmarshalJsonStr(value, &providers); err != nil {
			return fmt.Errorf("%s 必须是字符串数组", key)
		}
		for _, provider := range providers {
			provider = strings.ToLower(strings.TrimSpace(provider))
			if !slices.Contains(DesktopRewardIdentityProviders, provider) {
				return fmt.Errorf("%s 含未知身份类型 %q，可选值：%s", key, provider, strings.Join(DesktopRewardIdentityProviders, ", "))
			}
		}
	case "attestation_keys":
		var keys []DesktopRewardAttestationKey
		if err := common.UnmarshalJsonStr(value, &keys); err != nil {
			return fmt.Errorf("%s 必须是 [{\"id\":1,\"secret\":\"十六进制\"}] 形式的数组", key)
		}
		seen := make(map[int]bool, len(keys))
		for _, item := range keys {
			if item.Id <= 0 {
				return fmt.Errorf("%s 中的 id 必须是正整数", key)
			}
			if seen[item.Id] {
				return fmt.Errorf("%s 中的 id %d 重复", key, item.Id)
			}
			seen[item.Id] = true
			if _, ok := parseDesktopRewardAttestationSecret(item.Secret); !ok {
				return fmt.Errorf("%s 中 id %d 的 secret 必须是至少 16 字节的十六进制", key, item.Id)
			}
		}
	case "campaign_ends_at":
		endsAt, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		if err != nil || endsAt < 0 {
			return fmt.Errorf("%s 必须是非负的 unix 秒时间戳（0 表示长期有效）", key)
		}
	case "call_threshold_tokens":
		threshold, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || threshold < 1 || threshold > 1_000_000 {
			return fmt.Errorf("%s 必须是 1 到 1000000 之间的 token 数", key)
		}
	case "call_window_hours":
		hours, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || hours < 1 || hours > 24*30 {
			return fmt.Errorf("%s 必须是 1 到 720 之间的小时数", key)
		}
	default:
		return fmt.Errorf("%s 不是桌面奖励配置的已知字段", key)
	}
	return nil
}
