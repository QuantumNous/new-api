package middleware

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
)

// VendorSupplierContextKey holds the supplier id a vendor request acts for.
const VendorSupplierContextKey = "vendor_supplier_id"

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

// bindVendorSupplier records the supplier the vendor acts for. A vendor not
// bound to a supplier, or bound to the internal one, is refused: every vendor
// read and write is confined to supplier_id = this value.
func bindVendorSupplier(c *gin.Context, userID int) bool {
	supplierID, err := model.GetUserSupplierID(userID)
	if err != nil {
		common.SysError(common.LogText("load vendor supplier failed: user_id=%d, error=%v", userID, err))
		abortWithWebMessage(c, http.StatusInternalServerError, "VENDOR_SUPPLIER_LOOKUP_FAILED", common.NewMessage("Database error, please contact the administrator"))
		return false
	}
	var supplier *model.Supplier
	if supplierID > 0 {
		supplier, err = model.GetSupplierByID(supplierID)
	}
	if supplierID <= 0 || err != nil || supplier.Code == model.InternalSupplierCode {
		abortWithWebMessage(c, http.StatusForbidden, "VENDOR_SUPPLIER_NOT_BOUND", common.NewMessage("The account is not bound to a supplier"))
		return false
	}
	c.Set(VendorSupplierContextKey, supplierID)
	return true
}

// RequireVendorSupplier admits only a vendor bound to a supplier. It follows
// UserAuth and RequirePermission(authz.VendorChannelManage).
func RequireVendorSupplier() func(c *gin.Context) {
	return func(c *gin.Context) {
		if !authz.IsVendor(c.GetInt("id"), c.GetInt("role")) {
			abortWithWebMessage(c, http.StatusForbidden, "AUTH_INSUFFICIENT_PRIVILEGE", common.NewMessage("Unauthorized, insufficient privileges"))
			return
		}
		if bindVendorSupplier(c, c.GetInt("id")) {
			c.Next()
		}
	}
}
