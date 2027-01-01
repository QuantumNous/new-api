package system_setting

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

type OAuthRegistrationSettings struct {
	DefaultGroup              string `json:"default_group"`
	DefaultSubscriptionPlanId int    `json:"default_subscription_plan_id"`
}

var (
	defaultGitHubRegistrationSettings  = OAuthRegistrationSettings{}
	defaultLinuxDORegistrationSettings = OAuthRegistrationSettings{}
	defaultWeChatRegistrationSettings  = OAuthRegistrationSettings{}
)

func init() {
	config.GlobalConfig.Register("github", &defaultGitHubRegistrationSettings)
	config.GlobalConfig.Register("linuxdo", &defaultLinuxDORegistrationSettings)
	config.GlobalConfig.Register("wechat", &defaultWeChatRegistrationSettings)
}

func isBuiltInRegistrationOAuthProvider(provider string) bool {
	switch provider {
	case "github", "discord", "oidc", "linuxdo", "wechat":
		return true
	default:
		return false
	}
}

func IsOAuthRegistrationGroupOption(key string) bool {
	provider, field, ok := strings.Cut(key, ".")
	return ok && field == "default_group" && isBuiltInRegistrationOAuthProvider(provider)
}

func IsOAuthRegistrationPlanOption(key string) bool {
	provider, field, ok := strings.Cut(key, ".")
	return ok && field == "default_subscription_plan_id" && isBuiltInRegistrationOAuthProvider(provider)
}

func GetOAuthRegistrationSettings(provider string) OAuthRegistrationSettings {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	switch provider {
	case "github":
		return defaultGitHubRegistrationSettings
	case "discord":
		return OAuthRegistrationSettings{
			DefaultGroup:              defaultDiscordSettings.DefaultGroup,
			DefaultSubscriptionPlanId: defaultDiscordSettings.DefaultSubscriptionPlanId,
		}
	case "oidc":
		return OAuthRegistrationSettings{
			DefaultGroup:              defaultOIDCSettings.DefaultGroup,
			DefaultSubscriptionPlanId: defaultOIDCSettings.DefaultSubscriptionPlanId,
		}
	case "linuxdo":
		return defaultLinuxDORegistrationSettings
	case "wechat":
		return defaultWeChatRegistrationSettings
	default:
		return OAuthRegistrationSettings{}
	}
}
