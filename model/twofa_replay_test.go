package model

import (
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateTOTPAndUpdateUsageRejectsReplay(t *testing.T) {
	truncateTables(t)

	const secret = "JBSWY3DPEHPK3PXP"
	twoFA := &TwoFA{UserId: 9911, Secret: secret, IsEnabled: true}
	require.NoError(t, DB.Create(twoFA).Error)

	now := time.Unix(1800000000, 0)
	code, err := totp.GenerateCode(secret, now)
	require.NoError(t, err)
	ok, err := twoFA.validateTOTPAndUpdateUsageAt(code, now)
	require.NoError(t, err)
	require.True(t, ok)
	require.Positive(t, twoFA.LastUsedStep)

	stale := TwoFA{Id: twoFA.Id, UserId: twoFA.UserId, IsEnabled: true, Secret: secret}
	hash, err := common.HashBackupCode("ABCD-1234")
	require.NoError(t, err)
	require.NoError(t, DB.Create(&TwoFABackupCode{UserId: twoFA.UserId, CodeHash: hash}).Error)
	ok, err = stale.ValidateBackupCodeAndUpdateUsage("ABCD-1234")
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, stale.ResetFailedAttempts())

	fresh, err := GetTwoFAByUserId(twoFA.UserId)
	require.NoError(t, err)
	require.NotNil(t, fresh)
	assert.Equal(t, twoFA.LastUsedStep, fresh.LastUsedStep)

	ok, err = fresh.validateTOTPAndUpdateUsageAt(code, now)
	require.NoError(t, err)
	assert.False(t, ok, "a TOTP code already accepted in the same time step must not be accepted again")
	assert.Equal(t, 1, fresh.FailedAttempts)

	reloaded, err := GetTwoFAByUserId(twoFA.UserId)
	require.NoError(t, err)
	assert.Equal(t, twoFA.LastUsedStep, reloaded.LastUsedStep)
}

func TestTOTPConcurrentVerification(t *testing.T) {
	truncateTables(t)
	factor := TwoFA{UserId: 9912, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}
	require.NoError(t, DB.Create(&factor).Error)
	// Both verifiers already loaded the same unused factor.
	copies := [2]TwoFA{factor, factor}
	var results [2]bool
	var errs [2]error
	var wg sync.WaitGroup
	now := time.Unix(1800000000, 0)
	code, err := totp.GenerateCode(factor.Secret, now)
	require.NoError(t, err)
	for i := range copies {
		wg.Go(func() { results[i], errs[i] = copies[i].validateTOTPAndUpdateUsageAt(code, now) })
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	assert.ElementsMatch(t, []bool{true, false}, results[:])
	stored, err := GetTwoFAByUserId(factor.UserId)
	require.NoError(t, err)
	require.NotNil(t, stored)
	assert.Equal(t, 1, stored.FailedAttempts)
}

func TestTOTPRequiresCurrentStep(t *testing.T) {
	const secret = "JBSWY3DPEHPK3PXP"
	start := time.Unix(1800000000, 0)
	code, err := totp.GenerateCode(secret, start)
	require.NoError(t, err)
	_, ok := common.ValidateTOTPCodeWithStep(secret, code, start.Add(-time.Second))
	assert.False(t, ok)
	_, ok = common.ValidateTOTPCodeWithStep(secret, code, start.Add(29*time.Second))
	assert.True(t, ok)
	_, ok = common.ValidateTOTPCodeWithStep(secret, code, start.Add(30*time.Second))
	assert.False(t, ok)
}
