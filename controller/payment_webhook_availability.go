package controller

import (
	"strings"

	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

func isPaymentComplianceConfirmed() bool {
	return operation_setting.IsPaymentComplianceConfirmed()
}

// A subscription supplies its own product. Removing the wallet product must
// not disable the webhook for an existing checkout or a plan purchase.
func isStripeTopUpEnabled() bool {
	return isStripeCheckoutEnabled() && strings.TrimSpace(setting.StripePriceId) != ""
}

func isStripeCheckoutEnabled() bool {
	key := setting.StripeApiSecret
	return isStripeWebhookEnabled() && (strings.HasPrefix(key, "sk_") || strings.HasPrefix(key, "rk_"))
}

func isStripeWebhookEnabled() bool {
	return isPaymentComplianceConfirmed() && strings.TrimSpace(setting.StripeWebhookSecret) != ""
}

func isCreemTopUpEnabled() bool {
	products := strings.TrimSpace(setting.CreemProducts)
	return isCreemCheckoutEnabled() && products != "" && products != "[]"
}

func isCreemCheckoutEnabled() bool {
	return isCreemWebhookEnabled() && strings.TrimSpace(setting.CreemApiKey) != ""
}

func isCreemWebhookEnabled() bool {
	return isPaymentComplianceConfirmed() && strings.TrimSpace(setting.CreemWebhookSecret) != ""
}

func isWaffoTopUpEnabled() bool {
	if !isPaymentComplianceConfirmed() {
		return false
	}
	if !setting.WaffoEnabled {
		return false
	}

	return isWaffoWebhookConfigured()
}

func isWaffoWebhookConfigured() bool {
	if setting.WaffoSandbox {
		return strings.TrimSpace(setting.WaffoSandboxApiKey) != "" &&
			strings.TrimSpace(setting.WaffoSandboxPrivateKey) != "" &&
			strings.TrimSpace(setting.WaffoSandboxPublicCert) != ""
	}

	return strings.TrimSpace(setting.WaffoApiKey) != "" &&
		strings.TrimSpace(setting.WaffoPrivateKey) != "" &&
		strings.TrimSpace(setting.WaffoPublicCert) != ""
}

func isWaffoWebhookEnabled() bool {
	return isWaffoTopUpEnabled()
}

func isWaffoPancakeTopUpEnabled() bool {
	return isWaffoPancakeCheckoutEnabled() && strings.TrimSpace(setting.WaffoPancakeProductID) != ""
}

func isWaffoPancakeCheckoutEnabled() bool {
	return isWaffoPancakeWebhookEnabled() &&
		strings.TrimSpace(setting.WaffoPancakeMerchantID) != "" &&
		strings.TrimSpace(setting.WaffoPancakePrivateKey) != ""
}

func isWaffoPancakeWebhookEnabled() bool {
	// The SDK verifies Pancake signatures. The store identifies our orders.
	return isPaymentComplianceConfirmed() && strings.TrimSpace(setting.WaffoPancakeStoreID) != ""
}

func isEpayTopUpEnabled() bool {
	if !isPaymentComplianceConfirmed() {
		return false
	}
	return isEpayWebhookConfigured() && len(operation_setting.PayMethods) > 0
}

func isEpayWebhookConfigured() bool {
	if strings.TrimSpace(operation_setting.PayAddress) == "" || strings.TrimSpace(operation_setting.EpayId) == "" {
		return false
	}
	if paymentSetting := operation_setting.GetPaymentSetting(); paymentSetting.EpaySignType == operation_setting.EpaySignTypeRSA {
		return strings.TrimSpace(paymentSetting.EpayMerchantPrivateKey) != "" &&
			strings.TrimSpace(paymentSetting.EpayPlatformPublicKey) != ""
	}
	return strings.TrimSpace(operation_setting.EpayKey) != ""
}

func isEpayWebhookEnabled() bool {
	return isEpayTopUpEnabled()
}
