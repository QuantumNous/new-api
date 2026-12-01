package authz

import "github.com/QuantumNous/new-api/common"

const (
	ResourceVendorChannel = "vendor_channel"
	ActionManage          = "manage"
)

// VendorChannelManage makes a common user a vendor: the user may manage the
// keys of the supplier it is bound to (users.supplier_id) through the vendor
// subset of /api/channel and read the supplier summary under /api/supplier.
// No role holds it by default; root grants it to a common user through the
// per-user permission override and binds the user through /api/pool.
var VendorChannelManage = Permission{Resource: ResourceVendorChannel, Action: ActionManage}

func init() {
	RegisterResource(ResourceDefinition{
		Resource: ResourceVendorChannel,
		LabelKey: "Vendor Channels",
		Actions: []ActionDefinition{{
			Action:         ActionManage,
			LabelKey:       "Manage own vendor channels",
			DescriptionKey: "Add, edit, enable, disable, and remove the keys of the account's supplier, and view their stats.",
		}},
	})
}

// commonUserGrantable reports whether a common user can hold the permission.
// Every other permission needs an admin or root role.
func commonUserGrantable(permission Permission) bool {
	return permission == VendorChannelManage
}

// IsVendor reports whether the user acts as a vendor: a common user holding
// an explicit VendorChannelManage grant. Admins and root never act as vendors.
func IsVendor(userID int, systemRole int) bool {
	return systemRole == common.RoleCommonUser && Can(userID, systemRole, VendorChannelManage)
}
