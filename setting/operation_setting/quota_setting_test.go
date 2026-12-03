package operation_setting

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQuotaSettingDefaultsDisableTrustBypass(t *testing.T) {
	cfg := GetQuotaSetting()
	require.NotNil(t, cfg)
	assert.Equal(t, float64(0), cfg.TrustQuotaUSD)
	assert.Equal(t, float64(1), cfg.PreConsumeMultiplier)
	assert.True(t, cfg.EnableFreeModelPreConsume)
}

func TestValidateQuotaOption(t *testing.T) {
	cases := []struct {
		name    string
		key     string
		value   string
		wantErr bool
	}{
		{name: "trust quota zero disables bypass", key: "quota_setting.trust_quota_usd", value: "0", wantErr: false},
		{name: "trust quota positive", key: "quota_setting.trust_quota_usd", value: "10.5", wantErr: false},
		{name: "trust quota negative rejected", key: "quota_setting.trust_quota_usd", value: "-1", wantErr: true},
		{name: "trust quota nan rejected", key: "quota_setting.trust_quota_usd", value: "NaN", wantErr: true},
		{name: "trust quota inf rejected", key: "quota_setting.trust_quota_usd", value: "+Inf", wantErr: true},
		{name: "multiplier zero rejected", key: "quota_setting.pre_consume_multiplier", value: "0", wantErr: true},
		{name: "multiplier positive", key: "quota_setting.pre_consume_multiplier", value: "1.5", wantErr: false},
		{name: "unrelated key ignored", key: "other.key", value: "not-a-number", wantErr: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateQuotaOption(tc.key, tc.value)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}
