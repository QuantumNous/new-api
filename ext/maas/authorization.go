package maas

import (
	"errors"
	"fmt"

	"gorm.io/gorm"
)

// ResolveOrgRole returns the server-verified active organization role for userID in orgID.
// Missing organizations, non-members, and revoked members all return ErrNotFound to prevent
// cross-tenant enumeration. Organization.OwnerUserID is the ownership authority.
func ResolveOrgRole(db *gorm.DB, orgID int64, userID int) (string, error) {
	if db == nil {
		return "", ErrMaaSUnavailable
	}
	if orgID <= 0 || userID <= 0 {
		return "", ErrNotFound
	}

	var org Organization
	if err := db.Where("id = ?", orgID).First(&org).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("%w: load organization: %v", ErrMaaSUnavailable, err)
	}

	var member OrganizationMember
	err := db.Where("organization_id = ? AND user_id = ? AND status = ?", orgID, userID, StatusActive).
		First(&member).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("%w: load organization member: %v", ErrMaaSUnavailable, err)
	}

	if org.OwnerUserID == userID {
		return OrgRoleOwner, nil
	}
	if member.Role == OrgRoleOwner {
		// Defensive: owner_user_id is the single ownership authority.
		return OrgRoleMember, nil
	}
	if !IsValidOrgRole(member.Role) {
		return "", ErrNotFound
	}
	return member.Role, nil
}

// ResolveProjectRole returns the server-verified active project role for userID in (orgID, projectID).
// Cross-organization projects, non-existent projects, non-members of the organization, and org
// billing/member users without an active project membership all return ErrNotFound to prevent
// cross-tenant enumeration.
//
// For organization owners and admins without an explicit ProjectMember row, ResolveProjectRole
// returns ("", nil) because their organization role grants implicit project visibility and
// management via CanViewProject / CanManageProject / CanManageProjectKeys.
func ResolveProjectRole(db *gorm.DB, orgID, projectID int64, userID int) (string, error) {
	if db == nil {
		return "", ErrMaaSUnavailable
	}
	if orgID <= 0 || projectID <= 0 || userID <= 0 {
		return "", ErrNotFound
	}

	var project Project
	if err := db.Where("id = ? AND organization_id = ?", projectID, orgID).First(&project).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("%w: load project: %v", ErrMaaSUnavailable, err)
	}

	orgRole, err := ResolveOrgRole(db, orgID, userID)
	if err != nil {
		return "", err
	}

	var member ProjectMember
	err = db.Where("organization_id = ? AND project_id = ? AND user_id = ? AND status = ?",
		orgID, projectID, userID, StatusActive).First(&member).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if CanManageOrg(orgRole) {
				return "", nil
			}
			return "", ErrNotFound
		}
		return "", fmt.Errorf("%w: load project member: %v", ErrMaaSUnavailable, err)
	}

	if !IsValidProjectRole(member.Role) {
		if CanManageOrg(orgRole) {
			return "", nil
		}
		return "", ErrNotFound
	}
	return member.Role, nil
}

// CanManageOrg reports whether orgRole may manage organization settings, members, and projects.
// Note: ownership transfer is restricted strictly to OrgRoleOwner (see CanTransferOwnership).
func CanManageOrg(orgRole string) bool {
	return orgRole == OrgRoleOwner || orgRole == OrgRoleAdmin
}

// CanViewOrg reports whether orgRole grants read access to organization metadata.
func CanViewOrg(orgRole string) bool {
	return IsValidOrgRole(orgRole)
}

// CanTransferOwnership reports whether orgRole may transfer organization ownership.
func CanTransferOwnership(orgRole string) bool {
	return orgRole == OrgRoleOwner
}

// CanManageProject reports whether (orgRole, projectRole) may manage a project's metadata,
// members, and model policies.
func CanManageProject(orgRole, projectRole string) bool {
	return CanManageOrg(orgRole) || projectRole == ProjectRoleAdmin
}

// CanViewProject reports whether (orgRole, projectRole) may view a project.
// Organization billing and member roles have no default project access without an explicit
// active project membership.
func CanViewProject(orgRole, projectRole string) bool {
	return CanManageOrg(orgRole) || IsValidProjectRole(projectRole)
}

// CanManageProjectKeys reports whether (orgRole, projectRole) may list, create, update,
// or revoke project service keys.
func CanManageProjectKeys(orgRole, projectRole string) bool {
	return CanManageOrg(orgRole) || projectRole == ProjectRoleAdmin
}

// CanInvokeProject reports whether (orgRole, projectRole) has invoke capability (viewer is read-only).
func CanInvokeProject(orgRole, projectRole string) bool {
	return CanManageOrg(orgRole) || projectRole == ProjectRoleAdmin || projectRole == ProjectRoleDeveloper
}
