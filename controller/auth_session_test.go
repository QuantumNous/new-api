package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestAuthLogoutRevokesDeclaredSessionDespiteStaleShadowCookie(t *testing.T) {
	previousDB := model.DB
	previousRedis := common.RedisEnabled
	previousSecret := common.SessionSecret
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}))
	model.DB = db
	common.RedisEnabled = false
	common.SessionSecret = "auth-logout-mismatch-test-secret"
	t.Cleanup(func() {
		model.DB = previousDB
		common.RedisEnabled = previousRedis
		common.SessionSecret = previousSecret
	})

	user := &model.User{
		Username: "logout-mismatch-user", Password: "unused", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1,
	}
	require.NoError(t, db.Create(user).Error)
	sessionA, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "agent-a")
	require.NoError(t, err)
	sessionB, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "agent-b")
	require.NoError(t, err)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/user/auth/logout", nil)
	c.Request.Header.Set("Authorization", "Bearer "+sessionA.AccessToken)
	c.Request.Header.Set("X-Auth-Session", sessionA.Session.SID)
	// A stale same-named cookie from an older login shadows the current one;
	// browsers send the oldest first, so logout must look past it.
	c.Request.AddCookie(&http.Cookie{Name: service.RefreshCookieName, Value: sessionB.RefreshToken})
	c.Request.AddCookie(&http.Cookie{Name: service.RefreshCookieName, Value: sessionA.RefreshToken})

	AuthLogout(c)

	assert.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool `json:"success"`
		Data    struct {
			RevokedSID    string `json:"revoked_sid"`
			CookieCleared bool   `json:"cookie_cleared"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.True(t, response.Success)
	assert.Equal(t, sessionA.Session.SID, response.Data.RevokedSID)
	assert.True(t, response.Data.CookieCleared)
	storedA, err := model.GetUserSessionBySID(sessionA.Session.SID)
	require.NoError(t, err)
	assert.Equal(t, model.UserSessionStatusRevoked, storedA.Status)
	storedB, err := model.GetUserSessionBySID(sessionB.Session.SID)
	require.NoError(t, err)
	assert.Equal(t, model.UserSessionStatusActive, storedB.Status)
}

func TestAuthLogoutRevokesTokenSessionWhenNoCookieMatches(t *testing.T) {
	previousDB := model.DB
	previousRedis := common.RedisEnabled
	previousSecret := common.SessionSecret
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}))
	model.DB = db
	common.RedisEnabled = false
	common.SessionSecret = "auth-logout-no-cookie-test-secret"
	t.Cleanup(func() {
		model.DB = previousDB
		common.RedisEnabled = previousRedis
		common.SessionSecret = previousSecret
	})

	user := &model.User{
		Username: "logout-no-cookie-user", Password: "unused", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1,
	}
	require.NoError(t, db.Create(user).Error)
	sessionA, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "agent-a")
	require.NoError(t, err)
	sessionB, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "agent-b")
	require.NoError(t, err)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/user/auth/logout", nil)
	c.Request.Header.Set("Authorization", "Bearer "+sessionA.AccessToken)
	c.Request.Header.Set("X-Auth-Session", sessionA.Session.SID)
	// Only the stale cookie for a different session is present.
	c.Request.AddCookie(&http.Cookie{Name: service.RefreshCookieName, Value: sessionB.RefreshToken})

	AuthLogout(c)

	assert.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool `json:"success"`
		Data    struct {
			RevokedSID    string `json:"revoked_sid"`
			CookieCleared bool   `json:"cookie_cleared"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.True(t, response.Success)
	assert.Equal(t, sessionA.Session.SID, response.Data.RevokedSID)
	assert.False(t, response.Data.CookieCleared)
	storedA, err := model.GetUserSessionBySID(sessionA.Session.SID)
	require.NoError(t, err)
	assert.Equal(t, model.UserSessionStatusRevoked, storedA.Status)
	storedB, err := model.GetUserSessionBySID(sessionB.Session.SID)
	require.NoError(t, err)
	assert.Equal(t, model.UserSessionStatusActive, storedB.Status)
}

func TestAuthLogoutByCookieAlone(t *testing.T) {
	previousDB := model.DB
	previousRedis := common.RedisEnabled
	previousSecret := common.SessionSecret
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}))
	model.DB = db
	common.RedisEnabled = false
	common.SessionSecret = "auth-logout-cookie-alone-test-secret"
	t.Cleanup(func() {
		model.DB = previousDB
		common.RedisEnabled = previousRedis
		common.SessionSecret = previousSecret
	})

	user := &model.User{
		Username: "logout-cookie-alone-user", Password: "unused", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1,
	}
	require.NoError(t, db.Create(user).Error)

	gin.SetMode(gin.TestMode)
	tests := []struct {
		name           string
		sendHeader     bool
		cookies        []string
		expectedStatus int
		expectRevoked  string
	}{
		{
			name:           "matching cookie after a stale one revokes the declared session",
			sendHeader:     true,
			cookies:        []string{"stale", "current"},
			expectedStatus: http.StatusOK,
			expectRevoked:  "current",
		},
		{
			name:           "no cookie matches the declared session",
			sendHeader:     true,
			cookies:        []string{"stale"},
			expectedStatus: http.StatusConflict,
		},
		{
			name:           "no declared session revokes every cookie the browser holds",
			cookies:        []string{"current", "stale"},
			expectedStatus: http.StatusOK,
			expectRevoked:  "both",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			sessionA, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "agent-a")
			require.NoError(t, err)
			sessionB, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "agent-b")
			require.NoError(t, err)
			cookieFor := func(marker string) string {
				if marker == "stale" {
					return sessionB.RefreshToken
				}
				return sessionA.RefreshToken
			}

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/user/auth/logout", nil)
			if test.sendHeader {
				c.Request.Header.Set("X-Auth-Session", sessionA.Session.SID)
			}
			for _, cookie := range test.cookies {
				c.Request.AddCookie(&http.Cookie{Name: service.RefreshCookieName, Value: cookieFor(cookie)})
			}

			AuthLogout(c)

			assert.Equal(t, test.expectedStatus, recorder.Code)
			if test.expectedStatus == http.StatusConflict {
				var response struct {
					Success bool   `json:"success"`
					Code    string `json:"code"`
				}
				require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
				assert.False(t, response.Success)
				assert.Equal(t, "AUTH_SESSION_MISMATCH", response.Code)
				for _, sid := range []string{sessionA.Session.SID, sessionB.Session.SID} {
					stored, err := model.GetUserSessionBySID(sid)
					require.NoError(t, err)
					assert.Equal(t, model.UserSessionStatusActive, stored.Status)
				}
				return
			}
			var response struct {
				Success bool `json:"success"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			assert.True(t, response.Success)
			expectRevoked := sessionA.Session.SID
			if test.expectRevoked == "both" {
				expectRevoked = sessionB.Session.SID
			}
			stored, err := model.GetUserSessionBySID(expectRevoked)
			require.NoError(t, err)
			assert.Equal(t, model.UserSessionStatusRevoked, stored.Status)
			if test.expectRevoked == "both" {
				storedA, err := model.GetUserSessionBySID(sessionA.Session.SID)
				require.NoError(t, err)
				assert.Equal(t, model.UserSessionStatusRevoked, storedA.Status)
			}
		})
	}
}

func TestWriteAuthSessionErrorMapsSessionGrowthLimits(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name           string
		err            error
		expectedStatus int
		expectedCode   string
	}{
		{
			name:           "active session limit",
			err:            model.ErrUserSessionLimit,
			expectedStatus: http.StatusConflict,
			expectedCode:   "AUTH_SESSION_LIMIT",
		},
		{
			name:           "issuance limit",
			err:            model.ErrUserSessionIssuanceLimit,
			expectedStatus: http.StatusTooManyRequests,
			expectedCode:   "AUTH_SESSION_ISSUANCE_LIMIT",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			writeAuthSessionError(c, test.err)

			assert.Equal(t, test.expectedStatus, recorder.Code)
			var response struct {
				Success bool   `json:"success"`
				Code    string `json:"code"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			assert.False(t, response.Success)
			assert.Equal(t, test.expectedCode, response.Code)
		})
	}
}

func TestSessionLimitDoesNotRecordRejectedLoginAsSuccessful(t *testing.T) {
	previousDB := model.DB
	previousRedis := common.RedisEnabled
	previousActiveLimit := common.UserSessionActiveLimit
	previousIssuanceLimit := common.UserSessionIssuanceLimit
	previousIssuanceWindow := common.UserSessionIssuanceWindowSeconds
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}, &model.TwoFA{}, &model.PasskeyCredential{}))
	model.DB = db
	common.RedisEnabled = false
	common.UserSessionActiveLimit = 1
	common.UserSessionIssuanceLimit = 100
	common.UserSessionIssuanceWindowSeconds = int64(common.DefaultUserSessionIssuanceWindowSeconds)
	t.Cleanup(func() {
		model.DB = previousDB
		common.RedisEnabled = previousRedis
		common.UserSessionActiveLimit = previousActiveLimit
		common.UserSessionIssuanceLimit = previousIssuanceLimit
		common.UserSessionIssuanceWindowSeconds = previousIssuanceWindow
	})

	const previousLastLoginAt = int64(123)
	user := &model.User{
		Username: "rejected-login-audit-user", Password: "unused", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, LastLoginAt: previousLastLoginAt,
	}
	require.NoError(t, db.Create(user).Error)
	now := time.Now().Unix()
	require.NoError(t, db.Create(&model.UserSession{
		SID: "existing-active-session", UserID: user.Id, Version: 1, UserAuthVersion: user.AuthVersion,
		Status: model.UserSessionStatusActive, RefreshHash: "hash", LoginMethod: "password",
		CreatedAt: now, LastActiveAt: now, ExpiresAt: now + 3600,
	}).Error)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/user/login", nil)
	setupLogin(user, nil, c)

	assert.Equal(t, http.StatusConflict, recorder.Code)
	var stored model.User
	require.NoError(t, db.First(&stored, user.Id).Error)
	assert.Equal(t, previousLastLoginAt, stored.LastLoginAt)
}

func TestRefreshAuthTriesEveryRefreshCookie(t *testing.T) {
	previousDB := model.DB
	previousRedis := common.RedisEnabled
	previousSecret := common.SessionSecret
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}))
	model.DB = db
	common.RedisEnabled = false
	common.SessionSecret = "refresh-any-cookie-test-secret"
	t.Cleanup(func() {
		model.DB = previousDB
		common.RedisEnabled = previousRedis
		common.SessionSecret = previousSecret
	})

	user := &model.User{
		Username: "refresh-any-cookie-user", Password: "unused", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1,
	}
	require.NoError(t, db.Create(user).Error)
	bundle, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "agent")
	require.NoError(t, err)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/user/auth/refresh", nil)
	// A garbage same-named cookie newer than the current one shadows it:
	// the handler tries the newest cookie first and must fall through to
	// the older valid one instead of failing outright.
	c.Request.AddCookie(&http.Cookie{Name: service.RefreshCookieName, Value: bundle.RefreshToken})
	c.Request.AddCookie(&http.Cookie{Name: service.RefreshCookieName, Value: "stale-sid.stale-secret"})

	RefreshAuth(c)

	assert.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool `json:"success"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.True(t, response.Success)
	require.NotEmpty(t, recorder.Header().Values("Set-Cookie"))
}

func TestRefreshAuthStaleShadowCookieDoesNotRevokeSession(t *testing.T) {
	// Regression for the domain-wide / host-only cookie split: when another
	// host rotates the refresh chain and stores the rotated value host-only,
	// the browser keeps the old domain-wide value and sends both cookies
	// with the old one first. The handler must try the current value first:
	// if the stale one were presented after its 30-second grace window,
	// RotateUserSessionRefresh would treat the replay as theft and revoke
	// the whole session.
	previousDB := model.DB
	previousRedis := common.RedisEnabled
	previousSecret := common.SessionSecret
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}))
	model.DB = db
	common.RedisEnabled = false
	common.SessionSecret = "refresh-shadow-session-test-secret"
	t.Cleanup(func() {
		model.DB = previousDB
		common.RedisEnabled = previousRedis
		common.SessionSecret = previousSecret
	})

	user := &model.User{
		Username: "refresh-shadow-session-user", Password: "unused", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1,
	}
	require.NoError(t, db.Create(user).Error)
	bundle, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "agent")
	require.NoError(t, err)
	stale := bundle.RefreshToken

	// One rotation: the chain advances and the pre-rotation token becomes
	// the "previous" value with a 30-second grace window.
	rotated, _, err := service.RefreshLoginSession(stale, "", "127.0.0.1", "agent")
	require.NoError(t, err)

	// The grace window has long expired, so the stale value would read as a
	// replayed (stolen) token if it were ever presented.
	require.NoError(t, db.Model(&model.UserSession{}).
		Where("sid = ?", rotated.Session.SID).
		Update("previous_valid_until", time.Now().Unix()-1).Error)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/user/auth/refresh", nil)
	// Browsers order same-path cookies oldest first: the stale domain-wide
	// value precedes the current one on the wire.
	c.Request.AddCookie(&http.Cookie{Name: service.RefreshCookieName, Value: stale})
	c.Request.AddCookie(&http.Cookie{Name: service.RefreshCookieName, Value: rotated.RefreshToken})

	RefreshAuth(c)

	assert.Equal(t, http.StatusOK, recorder.Code)
	var session model.UserSession
	require.NoError(t, db.Where("sid = ?", rotated.Session.SID).First(&session).Error)
	assert.Equal(t, model.UserSessionStatusActive, session.Status,
		"the session must survive: presenting the stale cookie first would have revoked it as refresh_reuse")
}
