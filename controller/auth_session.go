package controller

import (
	"errors"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func RefreshAuth(c *gin.Context) {
	setAuthNoStore(c)
	// Browsers may hold several same-named refresh cookies (e.g. a stale
	// host-only console cookie next to the current domain-wide one set by
	// the login service) and order them oldest-first, so reject only when
	// none verifies instead of trusting the first one.
	bundle, user, err := refreshWithAnyCookie(c)
	if err != nil {
		if errors.Is(err, service.ErrRefreshTokenInvalid) || errors.Is(err, service.ErrLoginSessionRevoked) {
			service.ClearRefreshCookie(c)
		}
		writeAuthSessionError(c, err)
		return
	}
	service.WriteRefreshCookie(c, bundle.RefreshToken)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"access_token":      bundle.AccessToken,
			"token_type":        bundle.TokenType,
			"access_expires_at": bundle.AccessExpiresAt,
			"user":              buildSelfUserData(user),
			"session":           bundle.Session,
		},
	})
}

// refreshWithAnyCookie tries every refresh cookie the browser sent until one
// verifies, newest first. Browsers order same-path cookies oldest-first, and
// a stale same-named cookie from a previous deployment or a different host
// scope can sit ahead of the current one. Trying the oldest first is not just
// wasteful: RotateUserSessionRefresh treats a previous chain value replayed
// outside its 30-second grace window as theft and revokes the whole session,
// so presenting a stale cookie while a newer one is present would kill a
// healthy session. Reversing the wire order means the current value wins and
// the stale cookie is never presented.
func refreshWithAnyCookie(c *gin.Context) (*service.AuthBundle, *model.User, error) {
	cookies := refreshCookies(c)
	var lastErr error
	for i := len(cookies) - 1; i >= 0; i-- {
		bundle, user, err := service.RefreshLoginSession(cookies[i].Value, c.GetHeader("X-Auth-Session"), c.ClientIP(), c.Request.UserAgent())
		if err == nil {
			return bundle, user, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		return nil, nil, service.ErrRefreshTokenInvalid
	}
	return nil, nil, lastErr
}

// refreshCookies returns every refresh cookie the browser sent, in the order
// the browser transmitted them (oldest first for same-path cookies). Refresh
// and logout must consider them all: a stale same-named cookie from an
// earlier login or a different host scope can shadow the current one, and
// trusting only the first turns that shadow into a spurious mismatch error.
// refreshWithAnyCookie iterates this list newest first, so callers needing
// the current value must reverse it themselves.
func refreshCookies(c *gin.Context) []*http.Cookie {
	var cookies []*http.Cookie
	for _, cookie := range c.Request.Cookies() {
		if cookie.Name != service.RefreshCookieName || cookie.Value == "" {
			continue
		}
		cookies = append(cookies, cookie)
	}
	return cookies
}

func AuthLogout(c *gin.Context) {
	setAuthNoStore(c)
	expectedSID := strings.TrimSpace(c.GetHeader("X-Auth-Session"))
	cookies := refreshCookies(c)

	if rawAccessToken, ok := dashboardBearer(c.GetHeader("Authorization")); ok {
		if identity, err := service.ParseAccessToken(rawAccessToken); err == nil {
			if expectedSID != "" && expectedSID != identity.SessionID {
				writeAuthSessionError(c, service.ErrLoginSessionMismatch)
				return
			}
			if _, err := model.RevokeUserSession(identity.UserID, identity.SessionID, "logout"); err != nil {
				writeAuthSessionError(c, err)
				return
			}
			// Revoke and clear the refresh cookie wherever the browser
			// holds one for this session; stale cookies for other
			// sessions are left alone.
			cookieCleared := false
			for _, cookie := range cookies {
				cookieSID, ok := service.RefreshTokenSID(cookie.Value)
				if !ok || cookieSID != identity.SessionID {
					continue
				}
				if err := service.RevokeByRefreshToken(cookie.Value, identity.SessionID, "logout"); err != nil {
					writeAuthSessionError(c, err)
					return
				}
				cookieCleared = true
			}
			if cookieCleared {
				service.ClearRefreshCookie(c)
			}
			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"message": "",
				"data":    gin.H{"revoked_sid": identity.SessionID, "cookie_cleared": cookieCleared},
			})
			return
		}
	}

	if len(cookies) == 0 {
		service.ClearRefreshCookie(c)
		c.JSON(http.StatusOK, gin.H{"success": true, "message": ""})
		return
	}
	// Without a usable access token, each refresh cookie is the only proof of
	// its own session, so revoke every cookie whose session matches the one
	// the client declared — all of them when the client declared none. A
	// cookie can never revoke a session other than its own.
	matched := false
	for _, cookie := range cookies {
		cookieSID, ok := service.RefreshTokenSID(cookie.Value)
		if !ok {
			continue
		}
		if expectedSID != "" && cookieSID != expectedSID {
			continue
		}
		matched = true
		if err := service.RevokeByRefreshToken(cookie.Value, expectedSID, "logout"); err != nil {
			writeAuthSessionError(c, err)
			return
		}
	}
	if expectedSID != "" && !matched {
		writeAuthSessionError(c, service.ErrLoginSessionMismatch)
		return
	}
	service.ClearRefreshCookie(c)
	c.JSON(http.StatusOK, gin.H{"success": true, "message": ""})
}

func GetLoginSessions(c *gin.Context) {
	identity, ok := requireBrowserSession(c)
	if !ok {
		return
	}
	sessions, err := service.ListLoginSessions(identity.UserID, identity.SessionID)
	if err != nil {
		writeAuthSessionError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": sessions})
}

func DeleteLoginSession(c *gin.Context) {
	identity, ok := requireBrowserSession(c)
	if !ok {
		return
	}
	sid := strings.TrimSpace(c.Param("sid"))
	if sid == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "AUTH_SESSION_ID_REQUIRED", "message": "session id is required"})
		return
	}
	revoked, err := model.RevokeUserSession(identity.UserID, sid, "user_revoked")
	if err != nil {
		writeAuthSessionError(c, err)
		return
	}
	if !revoked {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "code": "AUTH_SESSION_NOT_FOUND", "message": "session not found"})
		return
	}
	if rawRefreshToken, cookieErr := c.Cookie(service.RefreshCookieName); cookieErr == nil {
		cookieSID, ok := service.RefreshTokenSID(rawRefreshToken)
		if ok && cookieSID == sid {
			service.ClearRefreshCookie(c)
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": gin.H{"revoked_sid": sid, "current": sid == identity.SessionID}})
}

func RevokeOtherLoginSessions(c *gin.Context) {
	identity, ok := requireBrowserSession(c)
	if !ok {
		return
	}
	count, err := model.RevokeOtherUserSessions(identity.UserID, identity.SessionID, "user_revoked_others")
	if err != nil {
		writeAuthSessionError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": gin.H{"revoked_count": count}})
}

func requireBrowserSession(c *gin.Context) (service.AuthIdentity, bool) {
	identity, ok := middleware.GetSessionAuthIdentity(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{
			"success": false,
			"code":    "AUTH_SESSION_REQUIRED",
			"message": "a dashboard login session is required",
		})
		return service.AuthIdentity{}, false
	}
	return identity, true
}

func writeAuthSessionError(c *gin.Context, err error) {
	status, code := service.AuthSessionErrorCode(err)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		status, code = http.StatusUnauthorized, "AUTH_UNAUTHORIZED"
	}
	if status == http.StatusInternalServerError {
		// The response body only carries the generic AUTH_INTERNAL_ERROR
		// code; without this log the underlying Redis/database/session
		// failure is indistinguishable from the client side.
		logger.LogError(c.Request.Context(), common.LogText("auth session internal error (%s %s): %v", c.Request.Method, c.Request.URL.Path, err))
	}
	c.JSON(status, gin.H{"success": false, "code": code, "message": http.StatusText(status)})
}

func setAuthNoStore(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
}

// authRotationData is empty when the change came through an access token,
// which has no browser session to rotate.
func authRotationData(bundle *service.AuthBundle) gin.H {
	if bundle == nil {
		return gin.H{}
	}
	return gin.H{
		"access_token":      bundle.AccessToken,
		"token_type":        bundle.TokenType,
		"access_expires_at": bundle.AccessExpiresAt,
		"session":           bundle.Session,
	}
}

func dashboardBearer(header string) (string, bool) {
	parts := strings.Fields(header)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		return "", false
	}
	return parts[1], true
}
