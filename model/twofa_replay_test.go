package model

import (
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateTOTPAndUpdateUsageRejectsReplay(t *testing.T) {
	truncateTables(t)

	const secret = "JBSWY3DPEHPK3PXP"
	twoFA := &TwoFA{UserId: 9911, Secret: secret, IsEnabled: true}
	require.NoError(t, DB.Create(twoFA).Error)

	code, err := totp.GenerateCode(secret, time.Now())
	require.NoError(t, err)
	ok, err := twoFA.ValidateTOTPAndUpdateUsage(code)
	require.NoError(t, err)
	require.True(t, ok)
	require.Positive(t, twoFA.LastUsedStep)

	fresh, err := GetTwoFAByUserId(twoFA.UserId)
	require.NoError(t, err)
	require.NotNil(t, fresh)
	assert.Equal(t, twoFA.LastUsedStep, fresh.LastUsedStep)

	ok, err = fresh.ValidateTOTPAndUpdateUsage(code)
	require.NoError(t, err)
	assert.False(t, ok, "a TOTP code already accepted in the same time step must not be accepted again")
	assert.Equal(t, 1, fresh.FailedAttempts)

	reloaded, err := GetTwoFAByUserId(twoFA.UserId)
	require.NoError(t, err)
	assert.Equal(t, twoFA.LastUsedStep, reloaded.LastUsedStep)
}
