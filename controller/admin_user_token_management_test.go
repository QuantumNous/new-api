package controller

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupAdminUserTokenTest(t *testing.T) *model.User {
	t.Helper()
	operator, _ := setupSecurityEnrollmentTest(t)
	require.NoError(t, i18n.Init())
	require.NoError(t, model.DB.AutoMigrate(&model.ExternalIdentityClaim{}, &model.Token{}))
	return operator
}

func decodeAdminManagementData(t *testing.T, response *httptest.ResponseRecorder, target any) securityEnrollmentResponse {
	t.Helper()
	body := decodeSecurityEnrollmentResponse(t, response)
	require.True(t, body.Success, body.Message)
	if target != nil {
		require.NoError(t, common.Unmarshal(body.Data, target), string(body.Data))
	}
	return body
}

func ensureAdminUserRequest(body string) *httptest.ResponseRecorder {
	return adminUserRequest(http.MethodPost, "/api/admin/users/ensure", body, "", service.AuthIdentity{}, common.RoleRootUser, nil, EnsureAdminUser)
}

func TestEnsureAdminUserClaimsAndProtectsExternalIdentities(t *testing.T) {
	t.Run("telegram identity is claimed and soft-deleted owner is rejected", func(t *testing.T) {
		setupAdminUserTokenTest(t)

		response := ensureAdminUserRequest(`{"identity_provider":"telegram","identity_id":"telegram-42"}`)
		var created struct {
			UserID  int  `json:"user_id"`
			Created bool `json:"created"`
		}
		decodeAdminManagementData(t, response, &created)
		require.True(t, created.Created)

		var stored model.User
		require.NoError(t, model.DB.First(&stored, created.UserID).Error)
		assert.Equal(t, "telegram-42", stored.TelegramId)
		var claim model.ExternalIdentityClaim
		require.NoError(t, model.DB.Where("provider = ? AND subject = ?", model.ExternalIdentityProviderTelegram, "telegram-42").First(&claim).Error)
		assert.Equal(t, stored.Id, claim.UserId)
		require.NoError(t, model.InitializeExternalIdentityClaims())

		response = ensureAdminUserRequest(`{"identity_provider":"telegram","identity_id":"telegram-42"}`)
		var existing struct {
			UserID  int  `json:"user_id"`
			Created bool `json:"created"`
		}
		decodeAdminManagementData(t, response, &existing)
		assert.False(t, existing.Created)
		assert.Equal(t, stored.Id, existing.UserID)

		require.NoError(t, model.DB.Delete(&stored).Error)
		response = ensureAdminUserRequest(`{"identity_provider":"telegram","identity_id":"telegram-42"}`)
		body := decodeSecurityEnrollmentResponse(t, response)
		assert.False(t, body.Success)
		assert.Equal(t, "External identity is linked to a deleted user", body.MessageKey)
		var count int64
		require.NoError(t, model.DB.Unscoped().Model(&model.User{}).Where("telegram_id = ?", "telegram-42").Count(&count).Error)
		assert.EqualValues(t, 1, count)
	})

	t.Run("concurrent requests for one identity return one owner", func(t *testing.T) {
		setupAdminUserTokenTest(t)

		bodies := []string{
			`{"identity_provider":"github","identity_id":"github-concurrent","username":"concurrent-one"}`,
			`{"identity_provider":"github","identity_id":"github-concurrent","username":"concurrent-two"}`,
		}
		responses := make([]*httptest.ResponseRecorder, len(bodies))
		start := make(chan struct{})
		var wait sync.WaitGroup
		for index, body := range bodies {
			wait.Add(1)
			go func() {
				defer wait.Done()
				<-start
				responses[index] = ensureAdminUserRequest(body)
			}()
		}
		close(start)
		wait.Wait()

		type ensureResult struct {
			UserID  int  `json:"user_id"`
			Created bool `json:"created"`
		}
		var results []ensureResult
		createdCount := 0
		for _, response := range responses {
			var result ensureResult
			decodeAdminManagementData(t, response, &result)
			results = append(results, result)
			if result.Created {
				createdCount++
			}
		}
		require.Len(t, results, 2)
		assert.Equal(t, results[0].UserID, results[1].UserID)
		assert.Equal(t, 1, createdCount)

		var count int64
		require.NoError(t, model.DB.Model(&model.User{}).Where("github_id = ?", "github-concurrent").Count(&count).Error)
		assert.EqualValues(t, 1, count)
		require.NoError(t, model.DB.Model(&model.ExternalIdentityClaim{}).Where("provider = ? AND subject = ?", "github", "github-concurrent").Count(&count).Error)
		assert.EqualValues(t, 1, count)
	})

	t.Run("clear binding releases any provider claim", func(t *testing.T) {
		setupAdminUserTokenTest(t)
		response := ensureAdminUserRequest(`{"identity_provider":"discord","identity_id":"discord-7"}`)
		var created struct {
			UserID int `json:"user_id"`
		}
		decodeAdminManagementData(t, response, &created)

		var stored model.User
		require.NoError(t, model.DB.First(&stored, created.UserID).Error)
		require.NoError(t, stored.ClearBinding("discord"))
		var count int64
		require.NoError(t, model.DB.Model(&model.ExternalIdentityClaim{}).Where("provider = ? AND user_id = ?", "discord", stored.Id).Count(&count).Error)
		assert.Zero(t, count)
	})
}

func TestEnsureAdminUserCountsEmailRunes(t *testing.T) {
	setupAdminUserTokenTest(t)
	email := strings.Repeat("é", 50)
	payload, err := common.Marshal(map[string]any{
		"identity_provider": "oidc",
		"identity_id":       "oidc-email-runes",
		"email":             email,
	})
	require.NoError(t, err)
	response := ensureAdminUserRequest(string(payload))
	var created struct {
		UserID int `json:"user_id"`
	}
	decodeAdminManagementData(t, response, &created)

	var stored model.User
	require.NoError(t, model.DB.First(&stored, created.UserID).Error)
	assert.Equal(t, model.NormalizeEmail(email), stored.Email)
}

func TestFallbackExternalUsernameReturnsDatabaseError(t *testing.T) {
	previousDB := model.DB
	db, err := gorm.Open(sqlite.Open("file:"+strings.ReplaceAll(t.Name(), "/", "_")+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	t.Cleanup(func() {
		model.DB = previousDB
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})

	username, err := fallbackExternalUsername("telegram")
	require.Error(t, err)
	assert.Empty(t, username)
}

func TestCreateAdminUserTokenValidatesNameAndEnforcesLimit(t *testing.T) {
	user := setupAdminUserTokenTest(t)
	params := gin.Params{{Key: "id", Value: strconv.Itoa(user.Id)}}
	createToken := func(body string) securityEnrollmentResponse {
		response := adminUserRequest(http.MethodPost, "/api/admin/users/:id/tokens", body, "", service.AuthIdentity{}, common.RoleRootUser, params, CreateAdminUserToken)
		return decodeSecurityEnrollmentResponse(t, response)
	}

	body := createToken(`{"name":"   ","unlimited_quota":true}`)
	assert.False(t, body.Success)
	assert.Equal(t, "Token name is required", body.MessageKey)

	previousMaxTokens := operation_setting.GetTokenSetting().MaxUserTokens
	operation_setting.GetTokenSetting().MaxUserTokens = 1
	t.Cleanup(func() {
		operation_setting.GetTokenSetting().MaxUserTokens = previousMaxTokens
	})

	body = createToken(`{"name":"first","unlimited_quota":true}`)
	require.True(t, body.Success, body.Message)
	body = createToken(`{"name":"second","unlimited_quota":true}`)
	assert.False(t, body.Success)
	assert.Equal(t, "Maximum number of tokens reached ({{max}})", body.MessageKey)

	var tokens []model.Token
	require.NoError(t, model.DB.Where("user_id = ?", user.Id).Find(&tokens).Error)
	require.Len(t, tokens, 1)
	assert.Equal(t, "first", tokens[0].Name)

	// The regular token endpoint shares the same atomic limit check.
	tokenUser := &model.User{Username: "regular-token-user", Password: "password", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AffCode: "regular-token-aff", AuthVersion: 1}
	require.NoError(t, model.DB.Create(tokenUser).Error)
	ctx, recorder := newAuthenticatedContext(t, http.MethodPost, "/api/token/", strings.NewReader(`{"name":"regular","unlimited_quota":true}`), tokenUser.Id)
	ctx.Request.Header.Set("Content-Type", "application/json")
	AddToken(ctx)
	require.True(t, decodeAPIResponse(t, recorder).Success)
	ctx, recorder = newAuthenticatedContext(t, http.MethodPost, "/api/token/", strings.NewReader(`{"name":"over-limit","unlimited_quota":true}`), tokenUser.Id)
	ctx.Request.Header.Set("Content-Type", "application/json")
	AddToken(ctx)
	response := decodeAPIResponse(t, recorder)
	assert.False(t, response.Success)
	assert.Equal(t, "Maximum number of tokens reached (1)", response.Message)
	var tokenUserCount int64
	require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", tokenUser.Id).Count(&tokenUserCount).Error)
	assert.EqualValues(t, 1, tokenUserCount)
}

func TestRegisterCreatesDefaultTokenAtomicallyWithinLimit(t *testing.T) {
	db := setupManageUserTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Token{}))
	previousGenerateDefaultToken := constant.GenerateDefaultToken
	previousMaxTokens := operation_setting.GetTokenSetting().MaxUserTokens
	previousRegister, previousPasswordRegister := common.RegisterEnabled, common.PasswordRegisterEnabled
	previousEmailVerification := common.EmailVerificationEnabled
	constant.GenerateDefaultToken = true
	operation_setting.GetTokenSetting().MaxUserTokens = 1
	common.RegisterEnabled, common.PasswordRegisterEnabled = true, true
	common.EmailVerificationEnabled = false
	t.Cleanup(func() {
		constant.GenerateDefaultToken = previousGenerateDefaultToken
		operation_setting.GetTokenSetting().MaxUserTokens = previousMaxTokens
		common.RegisterEnabled, common.PasswordRegisterEnabled = previousRegister, previousPasswordRegister
		common.EmailVerificationEnabled = previousEmailVerification
	})

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.POST("/api/user/register", Register)
	register := func(body string) securityEnrollmentResponse {
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/user/register", strings.NewReader(body)))
		return decodeSecurityEnrollmentResponse(t, response)
	}

	body := register(`{"username":"register-token-user","password":"registration-pass-123"}`)
	require.True(t, body.Success, body.Message)
	var stored model.User
	require.NoError(t, model.DB.Where("username = ?", "register-token-user").First(&stored).Error)
	var tokens []model.Token
	require.NoError(t, model.DB.Where("user_id = ?", stored.Id).Find(&tokens).Error)
	require.Len(t, tokens, 1)
	assert.NotEmpty(t, tokens[0].Name)
	assert.True(t, tokens[0].UnlimitedQuota)
	assert.True(t, tokens[0].AllowUserQuotaQuery)

	operation_setting.GetTokenSetting().MaxUserTokens = 0
	body = register(`{"username":"register-cap-user","password":"registration-pass-123"}`)
	assert.False(t, body.Success)
	assert.Equal(t, "Maximum number of tokens reached ({{max}})", body.MessageKey)
	var userCount, tokenCount int64
	require.NoError(t, model.DB.Model(&model.User{}).Where("username = ?", "register-cap-user").Count(&userCount).Error)
	assert.Zero(t, userCount)
	require.NoError(t, model.DB.Model(&model.Token{}).Count(&tokenCount).Error)
	assert.EqualValues(t, 1, tokenCount)
}

func TestCreateAdminUserTokenLimitIsAtomic(t *testing.T) {
	user := setupAdminUserTokenTest(t)
	previousMaxTokens := operation_setting.GetTokenSetting().MaxUserTokens
	operation_setting.GetTokenSetting().MaxUserTokens = 1
	t.Cleanup(func() {
		operation_setting.GetTokenSetting().MaxUserTokens = previousMaxTokens
	})

	params := gin.Params{{Key: "id", Value: strconv.Itoa(user.Id)}}
	bodies := []string{
		`{"name":"concurrent-one","unlimited_quota":true}`,
		`{"name":"concurrent-two","unlimited_quota":true}`,
	}
	responses := make([]*httptest.ResponseRecorder, len(bodies))
	start := make(chan struct{})
	var wait sync.WaitGroup
	for index, body := range bodies {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			responses[index] = adminUserRequest(http.MethodPost, "/api/admin/users/:id/tokens", body, "", service.AuthIdentity{}, common.RoleRootUser, params, CreateAdminUserToken)
		}()
	}
	close(start)
	wait.Wait()

	successCount := 0
	for _, response := range responses {
		body := decodeSecurityEnrollmentResponse(t, response)
		if body.Success {
			successCount++
		} else {
			assert.Equal(t, "Maximum number of tokens reached ({{max}})", body.MessageKey)
		}
	}
	assert.Equal(t, 1, successCount)

	var count int64
	require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", user.Id).Count(&count).Error)
	assert.EqualValues(t, 1, count)
}
