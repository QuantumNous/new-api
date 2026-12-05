package maas

import (
	"slices"

	"gorm.io/gorm"
)

// Fixed organization member roles.
const (
	OrgRoleOwner   = "owner"
	OrgRoleAdmin   = "admin"
	OrgRoleBilling = "billing"
	OrgRoleMember  = "member"
)

// Fixed project member roles.
const (
	ProjectRoleAdmin     = "admin"
	ProjectRoleDeveloper = "developer"
	ProjectRoleViewer    = "viewer"
)

// Shared tenant and membership status values.
const (
	StatusActive    = "active"
	StatusSuspended = "suspended"
	StatusDisabled  = "disabled"
	StatusRevoked   = "revoked"
)

var (
	validOrgRoles       = []string{OrgRoleOwner, OrgRoleAdmin, OrgRoleBilling, OrgRoleMember}
	validProjectRoles   = []string{ProjectRoleAdmin, ProjectRoleDeveloper, ProjectRoleViewer}
	validOrgStatuses    = []string{StatusActive, StatusSuspended, StatusDisabled}
	validMemberStatuses = []string{StatusActive, StatusRevoked}
	validProjectStatus  = []string{StatusActive, StatusSuspended, StatusDisabled}
)

// IsValidOrgRole reports whether role is an allowed organization role.
func IsValidOrgRole(role string) bool {
	return slices.Contains(validOrgRoles, role)
}

// IsValidProjectRole reports whether role is an allowed project role.
func IsValidProjectRole(role string) bool {
	return slices.Contains(validProjectRoles, role)
}

// IsValidOrgStatus reports whether status is an allowed organization status.
func IsValidOrgStatus(status string) bool {
	return slices.Contains(validOrgStatuses, status)
}

// IsValidMemberStatus reports whether status is an allowed membership status.
func IsValidMemberStatus(status string) bool {
	return slices.Contains(validMemberStatuses, status)
}

// IsValidProjectStatus reports whether status is an allowed project status.
func IsValidProjectStatus(status string) bool {
	return slices.Contains(validProjectStatus, status)
}

// Organization represents a MaaS tenant organization (table: maas_organizations).
type Organization struct {
	ID               int64  `json:"id" gorm:"primaryKey"`
	PublicID         string `json:"public_id" gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_org_public_id"`
	Name             string `json:"name" gorm:"type:varchar(128);not null"`
	OwnerUserID      int    `json:"owner_user_id" gorm:"not null;index:idx_maas_org_owner"`
	BillingAccountID int64  `json:"billing_account_id" gorm:"not null;default:0"`
	Status           string `json:"status" gorm:"type:varchar(24);not null;index:idx_maas_org_status"`
	Version          int64  `json:"version" gorm:"not null"`
	CreatedAt        int64  `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt        int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (Organization) TableName() string {
	return "maas_organizations"
}

func (o *Organization) BeforeCreate(_ *gorm.DB) error {
	if o.Version == 0 {
		o.Version = 1
	}
	if o.Status == "" {
		o.Status = StatusActive
	}
	return nil
}

// OrganizationMember represents a user's membership and role in an organization (table: maas_organization_members).
type OrganizationMember struct {
	ID             int64  `json:"id" gorm:"primaryKey"`
	OrganizationID int64  `json:"organization_id" gorm:"not null;uniqueIndex:idx_maas_org_member_org_user,priority:1"`
	UserID         int    `json:"user_id" gorm:"not null;uniqueIndex:idx_maas_org_member_org_user,priority:2;index:idx_maas_org_member_user_status,priority:1"`
	Role           string `json:"role" gorm:"type:varchar(24);not null"`
	Status         string `json:"status" gorm:"type:varchar(24);not null;index:idx_maas_org_member_user_status,priority:2"`
	Version        int64  `json:"version" gorm:"not null"`
	CreatedAt      int64  `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt      int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (OrganizationMember) TableName() string {
	return "maas_organization_members"
}

func (m *OrganizationMember) BeforeCreate(_ *gorm.DB) error {
	if m.Version == 0 {
		m.Version = 1
	}
	if m.Status == "" {
		m.Status = StatusActive
	}
	return nil
}

// Project represents a project within a MaaS organization (table: maas_projects).
type Project struct {
	ID             int64  `json:"id" gorm:"primaryKey"`
	PublicID       string `json:"public_id" gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_project_public_id"`
	OrganizationID int64  `json:"organization_id" gorm:"not null;index:idx_maas_project_org_status,priority:1"`
	Name           string `json:"name" gorm:"type:varchar(128);not null"`
	Status         string `json:"status" gorm:"type:varchar(24);not null;index:idx_maas_project_org_status,priority:2"`
	BudgetConfig   string `json:"budget_config" gorm:"type:text"`
	PolicyVersion  int64  `json:"policy_version" gorm:"not null"`
	Version        int64  `json:"version" gorm:"not null"`
	CreatedAt      int64  `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt      int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (Project) TableName() string {
	return "maas_projects"
}

func (p *Project) BeforeCreate(_ *gorm.DB) error {
	if p.Version == 0 {
		p.Version = 1
	}
	if p.Status == "" {
		p.Status = StatusActive
	}
	return nil
}

// ProjectMember represents a user's membership and role in a project (table: maas_project_members).
type ProjectMember struct {
	ID             int64  `json:"id" gorm:"primaryKey"`
	OrganizationID int64  `json:"organization_id" gorm:"not null;index:idx_maas_proj_member_org_user_status,priority:1"`
	ProjectID      int64  `json:"project_id" gorm:"not null;uniqueIndex:idx_maas_proj_member_proj_user,priority:1"`
	UserID         int    `json:"user_id" gorm:"not null;uniqueIndex:idx_maas_proj_member_proj_user,priority:2;index:idx_maas_proj_member_org_user_status,priority:2"`
	Role           string `json:"role" gorm:"type:varchar(24);not null"`
	Status         string `json:"status" gorm:"type:varchar(24);not null;index:idx_maas_proj_member_org_user_status,priority:3"`
	Version        int64  `json:"version" gorm:"not null"`
	CreatedAt      int64  `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt      int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (ProjectMember) TableName() string {
	return "maas_project_members"
}

func (m *ProjectMember) BeforeCreate(_ *gorm.DB) error {
	if m.Version == 0 {
		m.Version = 1
	}
	if m.Status == "" {
		m.Status = StatusActive
	}
	return nil
}
