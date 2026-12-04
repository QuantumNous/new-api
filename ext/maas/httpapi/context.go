package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/maas"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	contextKeyCatalogPrincipal = "maas_catalog_principal"
	contextKeyActorUserID      = "maas_actor_user_id"
	contextKeyActorRole        = "maas_actor_role"
)

// RejectProjectKeyBearer rejects MaaS project keys (sk-maas_...) on control-plane routes
// with HTTP 401 before dashboard authentication runs.
func RejectProjectKeyBearer() gin.HandlerFunc {
	return func(c *gin.Context) {
		if raw, ok := extractBearerToken(c.GetHeader("Authorization")); ok && strings.HasPrefix(raw, maas.ProjectKeyPrefix) {
			writeErrorWithStatus(c, http.StatusUnauthorized, "unauthorized", "dashboard login session required")
			return
		}
		c.Next()
	}
}

// EnsureDashboardUserAuth delegates to middleware.UserAuth when no session identity has been
// pre-injected on the context. middleware.UserAuth advances the chain with a single c.Next().
func EnsureDashboardUserAuth() gin.HandlerFunc {
	userAuth := middleware.UserAuth()
	return func(c *gin.Context) {
		if _, hasSession := middleware.GetSessionAuthIdentity(c); hasSession {
			c.Next()
			return
		}
		userAuth(c)
	}
}

// RequireDashboardSessionOnly runs after EnsureDashboardUserAuth to reject personal access tokens
// with HTTP 403, enforce a valid dashboard session (HTTP 401 otherwise), and populate actor context.
func RequireDashboardSessionOnly() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.GetBool("use_access_token") {
			writeErrorWithStatus(c, http.StatusForbidden, "forbidden", "personal access tokens are not permitted on MaaS control routes")
			return
		}

		identity, ok := middleware.GetSessionAuthIdentity(c)
		if !ok {
			writeErrorWithStatus(c, http.StatusUnauthorized, "unauthorized", "dashboard login session required")
			return
		}

		c.Set(contextKeyActorUserID, identity.UserID)
		c.Set(contextKeyActorRole, c.GetInt("role"))
		c.Next()
	}
}

// RequirePlatformPermission checks platform-level Casbin permissions for /admin catalog routes.
func RequirePlatformPermission(perm authz.Permission) gin.HandlerFunc {
	return func(c *gin.Context) {
		identity, ok := middleware.GetSessionAuthIdentity(c)
		if !ok {
			writeErrorWithStatus(c, http.StatusUnauthorized, "unauthorized", "dashboard login session required")
			return
		}
		role := c.GetInt("role")
		if !authz.Can(identity.UserID, role, perm) {
			writeErrorWithStatus(c, http.StatusForbidden, "forbidden", maas.ErrForbidden.Error())
			return
		}
		c.Next()
	}
}

// ResolveCatalogPrincipal resolves optional dual credentials for public catalog endpoints (C01–C04).
// - No Authorization header -> anonymous view (principal = nil).
// - Authorization: Bearer sk-maas_... -> real-time primary-DB project key authentication.
// - Authorization: Bearer <dashboard_session_jwt> -> live session validation; when project_id is
//   specified in query parameters, server-verifies org/project membership and returns a session principal.
// - Any malformed, expired, revoked, or unsupported explicit credential (including PATs) -> 401.
// Refresh cookies and new_api_has_session never participate in catalog authentication.
func ResolveCatalogPrincipal(db *gorm.DB) gin.HandlerFunc {
	keySvc := maas.NewKeyService(db)
	return func(c *gin.Context) {
		rawHeader := strings.TrimSpace(c.GetHeader("Authorization"))
		if rawHeader == "" {
			c.Set(contextKeyCatalogPrincipal, (*maas.MaaSPrincipal)(nil))
			c.Next()
			return
		}

		token, ok := extractStrictBearerToken(rawHeader)
		if !ok {
			setPrivateNoStore(c)
			writeErrorWithStatus(c, http.StatusUnauthorized, "unauthorized", "invalid authorization header")
			return
		}

		setPrivateNoStore(c)

		if strings.HasPrefix(token, maas.ProjectKeyPrefix) {
			principal, err := keySvc.AuthenticateProjectKey(c.Request.Context(), token)
			if err != nil {
				writeError(c, err)
				return
			}
			c.Set(contextKeyCatalogPrincipal, principal)
			c.Next()
			return
		}

		identity, internal, err := service.ParseDashboardAccessToken(token)
		if !internal || err != nil {
			writeErrorWithStatus(c, http.StatusUnauthorized, "unauthorized", "invalid or unsupported catalog credential")
			return
		}
		_, user, err := service.ValidateLoginSession(identity)
		if err != nil || user == nil || user.Status != common.UserStatusEnabled {
			writeErrorWithStatus(c, http.StatusUnauthorized, "unauthorized", "dashboard session is invalid or expired")
			return
		}

		orgPubID := strings.TrimSpace(c.Query("organization_id"))
		projPubID := strings.TrimSpace(c.Query("project_id"))
		if orgPubID == "" && projPubID == "" {
			c.Set(contextKeyCatalogPrincipal, (*maas.MaaSPrincipal)(nil))
			c.Next()
			return
		}
		if projPubID == "" {
			writeErrorWithStatus(c, http.StatusBadRequest, "invalid_input", "project_id is required when organization_id is provided")
			return
		}

		if db == nil {
			writeError(c, maas.ErrMaaSUnavailable)
			return
		}
		ctxDB := db.WithContext(c.Request.Context())

		var proj maas.Project
		if err := ctxDB.Where("public_id = ?", projPubID).First(&proj).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				writeError(c, maas.ErrNotFound)
				return
			}
			writeError(c, maas.ErrMaaSUnavailable)
			return
		}

		var org maas.Organization
		if err := ctxDB.Where("id = ?", proj.OrganizationID).First(&org).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				writeError(c, maas.ErrNotFound)
				return
			}
			writeError(c, maas.ErrMaaSUnavailable)
			return
		}
		if orgPubID != "" && org.PublicID != orgPubID {
			writeError(c, maas.ErrNotFound)
			return
		}

		orgRole, err := maas.ResolveOrgRole(ctxDB, org.ID, identity.UserID)
		if err != nil {
			writeError(c, err)
			return
		}
		projectRole, err := maas.ResolveProjectRole(ctxDB, org.ID, proj.ID, identity.UserID)
		if err != nil {
			writeError(c, err)
			return
		}
		if !maas.CanViewProject(orgRole, projectRole) {
			writeError(c, maas.ErrNotFound)
			return
		}
		if org.Status != maas.StatusActive || proj.Status != maas.StatusActive {
			writeError(c, maas.ErrForbidden)
			return
		}

		principal := &maas.MaaSPrincipal{
			Kind:           maas.PrincipalKindSession,
			ActorUserID:    identity.UserID,
			OrganizationID: org.ID,
			ProjectID:      proj.ID,
		}
		c.Set(contextKeyCatalogPrincipal, principal)
		c.Next()
	}
}

func actorUserIDFromContext(c *gin.Context) int {
	if id := c.GetInt(contextKeyActorUserID); id > 0 {
		return id
	}
	if identity, ok := middleware.GetSessionAuthIdentity(c); ok {
		return identity.UserID
	}
	return 0
}

func catalogPrincipalFromContext(c *gin.Context) *maas.MaaSPrincipal {
	val, exists := c.Get(contextKeyCatalogPrincipal)
	if !exists || val == nil {
		return nil
	}
	p, _ := val.(*maas.MaaSPrincipal)
	return p
}

func extractStrictBearerToken(header string) (string, bool) {
	parts := strings.Fields(strings.TrimSpace(header))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		return "", false
	}
	return parts[1], true
}

func extractBearerToken(header string) (string, bool) {
	parts := strings.Fields(strings.TrimSpace(header))
	if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") && parts[1] != "" {
		return parts[1], true
	}
	if len(parts) == 1 && parts[0] != "" {
		return parts[0], true
	}
	return "", false
}
