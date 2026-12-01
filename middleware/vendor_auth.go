package middleware

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
)

// vendorRequestContextKey marks a request admitted because the caller is a
// vendor. Only authHelperWithVendor sets it.
const vendorRequestContextKey = "vendor_request"

// AdminOrVendorAuth is AdminAuth that also admits a vendor (a common user with
// the vendor grant) on the routes vendorRoutes lists by "METHOD /full/path".
// Admins and root are handled exactly as by AdminAuth.
func AdminOrVendorAuth(vendorRoutes map[string]bool) func(c *gin.Context) {
	return func(c *gin.Context) {
		authHelperWithVendor(c, common.RoleAdminUser, vendorRoutes)
	}
}

// IsVendorRequest reports whether the request was admitted for a vendor; the
// handler must then confine every read and write to the vendor's channels.
func IsVendorRequest(c *gin.Context) bool {
	return c.GetBool(vendorRequestContextKey)
}

// RequirePermissionOrVendor is RequirePermission for a route a vendor may also
// call: a vendor request was already checked for the vendor grant.
func RequirePermissionOrVendor(permission authz.Permission) func(c *gin.Context) {
	requirePermission := RequirePermission(permission)
	return func(c *gin.Context) {
		if IsVendorRequest(c) {
			c.Next()
			return
		}
		requirePermission(c)
	}
}

// enforceVendorAccessToken is enforceAccessTokenRoute for a vendor request: a
// scoped token must carry the vendor scope whatever admin scope the route
// declares. Legacy tokens carry no scopes and pass, as on every other route.
func enforceVendorAccessToken(c *gin.Context, lookup *accessTokenLookup) bool {
	if lookup.legacy {
		return true
	}
	scope := service.AccessTokenScopeOf(authz.VendorChannelManage)
	if service.AccessTokenScopeGranted(lookup.token.GetScopes(), scope) {
		return true
	}
	setAccessTokenAuditParam(c, "required_scope", scope)
	setAccessTokenAuditParam(c, "failure_reason", "scope_denied")
	abortWithWebMessage(c, http.StatusForbidden, "ACCESS_TOKEN_SCOPE_DENIED", common.NewMessage("The access token lacks the required permission: {{scope}}", map[string]any{"scope": scope}))
	return false
}
