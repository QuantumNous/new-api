package setting

import "github.com/QuantumNous/new-api/common"

// WeChat Pay (APIv3 Native payment) channel configuration.
//
// Values come from environment variables at startup and serve as option
// defaults; values saved in the database override them (see model/option.go).
//
//	WECHATPAY_ENABLED                  enable the WeChat Pay top-up channel
//	WECHATPAY_MCHID                    merchant ID (mchid)
//	WECHATPAY_APPID                    service account AppID bound to the merchant
//	WECHATPAY_API_V3_KEY               APIv3 key, decrypts callback notifications
//	WECHATPAY_MCH_SERIAL_NO            merchant API certificate serial number (signing)
//	WECHATPAY_MCH_PRIVATE_KEY_PATH     path to the merchant API private key PEM file
//	WECHATPAY_PLATFORM_PUBLIC_KEY_ID   WeChat Pay public key ID (response/callback verification)
//	WECHATPAY_PLATFORM_PUBLIC_KEY_PATH path to the WeChat Pay public key PEM file
//	WECHATPAY_NOTIFY_URL               public HTTPS callback URL, must not carry query params
//	WECHATPAY_MIN_TOPUP                minimum top-up amount in CNY yuan
//	WECHATPAY_QUOTA_PER_YUAN           quota credited per 1 CNY yuan
var (
	WechatPayEnabled           = false
	WechatPayMchId             = ""
	WechatPayAppId             = ""
	WechatPayApiV3Key          = ""
	WechatPayMchSerialNo       = ""
	WechatPayMchPrivateKeyPath = ""
	WechatPayPublicKeyId       = ""
	WechatPayPublicKeyPath     = ""
	WechatPayNotifyUrl         = ""
	WechatPayMinTopUp          = 10
	WechatPayQuotaPerYuan      = 1
)

func init() {
	WechatPayEnabled = common.GetEnvOrDefaultBool("WECHATPAY_ENABLED", false)
	WechatPayMchId = common.GetEnvOrDefaultString("WECHATPAY_MCHID", "")
	WechatPayAppId = common.GetEnvOrDefaultString("WECHATPAY_APPID", "")
	WechatPayApiV3Key = common.GetEnvOrDefaultString("WECHATPAY_API_V3_KEY", "")
	WechatPayMchSerialNo = common.GetEnvOrDefaultString("WECHATPAY_MCH_SERIAL_NO", "")
	WechatPayMchPrivateKeyPath = common.GetEnvOrDefaultString("WECHATPAY_MCH_PRIVATE_KEY_PATH", "")
	WechatPayPublicKeyId = common.GetEnvOrDefaultString("WECHATPAY_PLATFORM_PUBLIC_KEY_ID", "")
	WechatPayPublicKeyPath = common.GetEnvOrDefaultString("WECHATPAY_PLATFORM_PUBLIC_KEY_PATH", "")
	WechatPayNotifyUrl = common.GetEnvOrDefaultString("WECHATPAY_NOTIFY_URL", "")
	WechatPayMinTopUp = common.GetEnvOrDefault("WECHATPAY_MIN_TOPUP", 10)
	WechatPayQuotaPerYuan = common.GetEnvOrDefault("WECHATPAY_QUOTA_PER_YUAN", 1)
}
