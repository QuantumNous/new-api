package maas

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	// DefaultPageSize is the default pagination size for MaaS list APIs.
	DefaultPageSize = 20
	// MaxPageSize is the maximum allowed pagination size for MaaS list APIs.
	MaxPageSize = 100

	maxTenantNameLen = 128
)

// PageRequest specifies 1-based pagination parameters.
type PageRequest struct {
	Page int `json:"page"`
	Size int `json:"size"`
}

// NormalizePage normalizes a PageRequest into (page, size, offset) with safe defaults and upper bounds.
func NormalizePage(req PageRequest) (page, size, offset int) {
	page = max(req.Page, 1)
	size = req.Size
	if size <= 0 {
		size = DefaultPageSize
	}
	size = min(size, MaxPageSize)
	offset = (page - 1) * size
	return page, size, offset
}

// OrgPermissions exposes the caller's server-computed effective permissions on an organization.
type OrgPermissions struct {
	CanView              bool `json:"can_view"`
	CanManage            bool `json:"can_manage"`
	CanTransferOwnership bool `json:"can_transfer_ownership"`
}

// ProjectPermissions exposes the caller's server-computed effective permissions on a project.
type ProjectPermissions struct {
	CanView       bool `json:"can_view"`
	CanManage     bool `json:"can_manage"`
	CanManageKeys bool `json:"can_manage_keys"`
	CanInvoke     bool `json:"can_invoke"`
}

// OrganizationDetail returns organization metadata along with the caller's effective role and permissions.
type OrganizationDetail struct {
	Organization Organization   `json:"organization"`
	Role         string         `json:"role"`
	Permissions  OrgPermissions `json:"permissions"`
}

// ProjectDetail returns project metadata, its parent organization summary, and caller permissions.
type ProjectDetail struct {
	Organization Organization       `json:"organization"`
	Project      Project            `json:"project"`
	OrgRole      string             `json:"org_role"`
	ProjectRole  string             `json:"project_role"`
	Permissions  ProjectPermissions `json:"permissions"`
}

// CreateOrganizationInput is the input for T02 CreateOrganization.
type CreateOrganizationInput struct {
	Name string `json:"name"`
}

// UpdateOrganizationInput is the input for T04 UpdateOrganization.
type UpdateOrganizationInput struct {
	Name            *string `json:"name,omitempty"`
	Status          *string `json:"status,omitempty"`
	ExpectedVersion int64   `json:"expected_version"`
}

// AddOrganizationMemberInput is the input for T06 AddOrganizationMember.
type AddOrganizationMemberInput struct {
	UserID int    `json:"user_id"`
	Role   string `json:"role"`
}

// UpdateOrganizationMemberInput is the input for T07 UpdateOrganizationMember.
type UpdateOrganizationMemberInput struct {
	Role            *string `json:"role,omitempty"`
	Status          *string `json:"status,omitempty"`
	ExpectedVersion int64   `json:"expected_version"`
}

// TransferOwnershipInput is the input for T09 TransferOwnership.
type TransferOwnershipInput struct {
	TargetUserID    int   `json:"target_user_id"`
	ExpectedVersion int64 `json:"expected_version"`
}

// CreateProjectInput is the input for T11 CreateProject.
type CreateProjectInput struct {
	Name         string `json:"name"`
	BudgetConfig string `json:"budget_config,omitempty"`
}

// UpdateProjectInput is the input for T13 UpdateProject.
type UpdateProjectInput struct {
	Name            *string `json:"name,omitempty"`
	Status          *string `json:"status,omitempty"`
	BudgetConfig    *string `json:"budget_config,omitempty"`
	ExpectedVersion int64   `json:"expected_version"`
}

// AddProjectMemberInput is the input for T15 AddProjectMember.
type AddProjectMemberInput struct {
	UserID int    `json:"user_id"`
	Role   string `json:"role"`
}

// UpdateProjectMemberInput is the input for T16 UpdateProjectMember.
type UpdateProjectMemberInput struct {
	Role            *string `json:"role,omitempty"`
	Status          *string `json:"status,omitempty"`
	ExpectedVersion int64   `json:"expected_version"`
}

// TenantService implements MaaS organization and project tenant operations (T01–T17).
type TenantService struct {
	db  *gorm.DB
	now func() int64
}

// NewTenantService creates a TenantService backed by db.
func NewTenantService(db *gorm.DB) *TenantService {
	return &TenantService{
		db:  db,
		now: func() int64 { return time.Now().Unix() },
	}
}

func (s *TenantService) currentUnix() int64 {
	if s.now != nil {
		return s.now()
	}
	return time.Now().Unix()
}

func (s *TenantService) requireDB(ctx context.Context) (*gorm.DB, error) {
	if s == nil || s.db == nil {
		return nil, ErrMaaSUnavailable
	}
	return s.db.WithContext(ctx), nil
}

func buildOrgPermissions(orgRole string) OrgPermissions {
	return OrgPermissions{
		CanView:              CanViewOrg(orgRole),
		CanManage:            CanManageOrg(orgRole),
		CanTransferOwnership: CanTransferOwnership(orgRole),
	}
}

func buildProjectPermissions(orgRole, projectRole string) ProjectPermissions {
	return ProjectPermissions{
		CanView:       CanViewProject(orgRole, projectRole),
		CanManage:     CanManageProject(orgRole, projectRole),
		CanManageKeys: CanManageProjectKeys(orgRole, projectRole),
		CanInvoke:     CanInvokeProject(orgRole, projectRole),
	}
}

func validateTenantName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || len(name) > maxTenantNameLen {
		return "", fmt.Errorf("%w: name must be between 1 and %d characters", ErrInvalidInput, maxTenantNameLen)
	}
	return name, nil
}

func validateBudgetConfig(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	var obj map[string]any
	if err := common.UnmarshalJsonStr(trimmed, &obj); err != nil || obj == nil {
		return "", fmt.Errorf("%w: budget_config must be a valid JSON object", ErrInvalidInput)
	}
	encoded, err := common.Marshal(obj)
	if err != nil {
		return "", fmt.Errorf("%w: encode budget_config: %v", ErrInvalidInput, err)
	}
	return string(encoded), nil
}

func loadOrganizationByPublicID(db *gorm.DB, orgPublicID string) (*Organization, error) {
	id := strings.TrimSpace(orgPublicID)
	if id == "" {
		return nil, ErrNotFound
	}
	var org Organization
	if err := db.Where("public_id = ?", id).First(&org).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: load organization: %v", ErrMaaSUnavailable, err)
	}
	return &org, nil
}

func loadProjectByPublicID(db *gorm.DB, projectPublicID string) (*Project, error) {
	id := strings.TrimSpace(projectPublicID)
	if id == "" {
		return nil, ErrNotFound
	}
	var proj Project
	if err := db.Where("public_id = ?", id).First(&proj).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: load project: %v", ErrMaaSUnavailable, err)
	}
	return &proj, nil
}

func resolveProjectAccess(db *gorm.DB, projectPublicID string, actorUserID int) (*Organization, *Project, string, string, error) {
	proj, err := loadProjectByPublicID(db, projectPublicID)
	if err != nil {
		return nil, nil, "", "", err
	}
	var org Organization
	if err := db.Where("id = ?", proj.OrganizationID).First(&org).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, "", "", ErrNotFound
		}
		return nil, nil, "", "", fmt.Errorf("%w: load organization: %v", ErrMaaSUnavailable, err)
	}
	orgRole, err := ResolveOrgRole(db, org.ID, actorUserID)
	if err != nil {
		return nil, nil, "", "", err
	}
	projectRole, err := ResolveProjectRole(db, org.ID, proj.ID, actorUserID)
	if err != nil {
		return nil, nil, "", "", err
	}
	if !CanViewProject(orgRole, projectRole) {
		return nil, nil, "", "", ErrNotFound
	}
	return &org, proj, orgRole, projectRole, nil
}

// ListOrganizations (T01) lists organizations where actorUserID holds an active membership.
func (s *TenantService) ListOrganizations(ctx context.Context, actorUserID int, page PageRequest) ([]OrganizationDetail, int64, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, 0, err
	}
	if actorUserID <= 0 {
		return nil, 0, ErrUnauthorized
	}

	_, size, offset := NormalizePage(page)

	base := db.Model(&OrganizationMember{}).
		Where("user_id = ? AND status = ?", actorUserID, StatusActive)

	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: count organizations: %v", ErrMaaSUnavailable, err)
	}
	if total == 0 {
		return []OrganizationDetail{}, 0, nil
	}

	var memberships []OrganizationMember
	if err := base.Order("organization_id ASC").Limit(size).Offset(offset).Find(&memberships).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: list organization memberships: %v", ErrMaaSUnavailable, err)
	}
	if len(memberships) == 0 {
		return []OrganizationDetail{}, total, nil
	}

	orgIDs := make([]int64, 0, len(memberships))
	roleByOrgID := make(map[int64]string, len(memberships))
	for _, m := range memberships {
		orgIDs = append(orgIDs, m.OrganizationID)
		roleByOrgID[m.OrganizationID] = m.Role
	}

	var orgs []Organization
	if err := db.Where("id IN ?", orgIDs).Order("id ASC").Find(&orgs).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: load organizations: %v", ErrMaaSUnavailable, err)
	}

	items := make([]OrganizationDetail, 0, len(orgs))
	for _, org := range orgs {
		role := roleByOrgID[org.ID]
		if org.OwnerUserID == actorUserID {
			role = OrgRoleOwner
		} else if role == OrgRoleOwner {
			role = OrgRoleMember
		}
		items = append(items, OrganizationDetail{
			Organization: org,
			Role:         role,
			Permissions:  buildOrgPermissions(role),
		})
	}
	return items, total, nil
}

// CreateOrganization (T02) atomically creates an organization and its initial owner membership.
func (s *TenantService) CreateOrganization(ctx context.Context, actorUserID int, input CreateOrganizationInput) (*OrganizationDetail, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if actorUserID <= 0 {
		return nil, ErrUnauthorized
	}
	name, err := validateTenantName(input.Name)
	if err != nil {
		return nil, err
	}
	pubID, err := NewPublicID(PrefixOrganization)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMaaSUnavailable, err)
	}

	now := s.currentUnix()
	var org Organization
	err = db.Transaction(func(tx *gorm.DB) error {
		org = Organization{
			PublicID:    pubID,
			Name:        name,
			OwnerUserID: actorUserID,
			Status:      StatusActive,
			Version:     1,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		if err := tx.Create(&org).Error; err != nil {
			if isUniqueConstraintError(err) {
				return ErrConflict
			}
			return fmt.Errorf("%w: create organization: %v", ErrMaaSUnavailable, err)
		}

		member := OrganizationMember{
			OrganizationID: org.ID,
			UserID:         actorUserID,
			Role:           OrgRoleOwner,
			Status:         StatusActive,
			Version:        1,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if err := tx.Create(&member).Error; err != nil {
			if isUniqueConstraintError(err) {
				return ErrConflict
			}
			return fmt.Errorf("%w: create owner member: %v", ErrMaaSUnavailable, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return &OrganizationDetail{
		Organization: org,
		Role:         OrgRoleOwner,
		Permissions:  buildOrgPermissions(OrgRoleOwner),
	}, nil
}

// GetOrganization (T03) returns organization metadata and effective permissions for an active member.
func (s *TenantService) GetOrganization(ctx context.Context, actorUserID int, orgPublicID string) (*OrganizationDetail, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if actorUserID <= 0 {
		return nil, ErrUnauthorized
	}

	org, err := loadOrganizationByPublicID(db, orgPublicID)
	if err != nil {
		return nil, err
	}
	orgRole, err := ResolveOrgRole(db, org.ID, actorUserID)
	if err != nil {
		return nil, err
	}

	return &OrganizationDetail{
		Organization: *org,
		Role:         orgRole,
		Permissions:  buildOrgPermissions(orgRole),
	}, nil
}

// UpdateOrganization (T04) updates organization metadata/status with expected_version CAS.
func (s *TenantService) UpdateOrganization(ctx context.Context, actorUserID int, orgPublicID string, input UpdateOrganizationInput) (*OrganizationDetail, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if actorUserID <= 0 {
		return nil, ErrUnauthorized
	}
	if input.ExpectedVersion <= 0 {
		return nil, fmt.Errorf("%w: expected_version must be positive", ErrInvalidInput)
	}

	org, err := loadOrganizationByPublicID(db, orgPublicID)
	if err != nil {
		return nil, err
	}
	orgRole, err := ResolveOrgRole(db, org.ID, actorUserID)
	if err != nil {
		return nil, err
	}
	if !CanManageOrg(orgRole) {
		return nil, ErrForbidden
	}

	updates := map[string]any{}
	if input.Name != nil {
		name, err := validateTenantName(*input.Name)
		if err != nil {
			return nil, err
		}
		updates["name"] = name
	}
	if input.Status != nil {
		if orgRole != OrgRoleOwner {
			return nil, fmt.Errorf("%w: only organization owner may change organization status", ErrForbidden)
		}
		if !IsValidOrgStatus(*input.Status) {
			return nil, fmt.Errorf("%w: invalid organization status %q", ErrInvalidInput, *input.Status)
		}
		updates["status"] = *input.Status
	}
	if len(updates) == 0 {
		return nil, fmt.Errorf("%w: no updatable fields provided", ErrInvalidInput)
	}

	now := s.currentUnix()
	updates["version"] = gorm.Expr("version + 1")
	updates["updated_at"] = now

	var updated Organization
	err = db.Transaction(func(tx *gorm.DB) error {
		var currentOrg Organization
		if err := lockForUpdate(tx).Where("id = ?", org.ID).First(&currentOrg).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load organization: %v", ErrMaaSUnavailable, err)
		}
		if input.Status != nil && currentOrg.Status == CatalogStatusArchived && *input.Status == StatusActive {
			return fmt.Errorf("%w: cannot reactivate an archived organization", ErrConflict)
		}
		res := tx.Model(&Organization{}).
			Where("id = ? AND version = ?", org.ID, input.ExpectedVersion).
			Updates(updates)
		if res.Error != nil {
			return fmt.Errorf("%w: update organization: %v", ErrMaaSUnavailable, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrVersionConflict
		}
		if err := tx.Where("id = ?", org.ID).First(&updated).Error; err != nil {
			return fmt.Errorf("%w: reload organization: %v", ErrMaaSUnavailable, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return &OrganizationDetail{
		Organization: updated,
		Role:         orgRole,
		Permissions:  buildOrgPermissions(orgRole),
	}, nil
}

// ListOrganizationMembers (T05) lists paginated organization members for owner/admin.
func (s *TenantService) ListOrganizationMembers(ctx context.Context, actorUserID int, orgPublicID string, page PageRequest) ([]OrganizationMember, int64, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, 0, err
	}
	if actorUserID <= 0 {
		return nil, 0, ErrUnauthorized
	}

	org, err := loadOrganizationByPublicID(db, orgPublicID)
	if err != nil {
		return nil, 0, err
	}
	orgRole, err := ResolveOrgRole(db, org.ID, actorUserID)
	if err != nil {
		return nil, 0, err
	}
	if !CanManageOrg(orgRole) {
		return nil, 0, ErrForbidden
	}

	_, size, offset := NormalizePage(page)
	base := db.Model(&OrganizationMember{}).Where("organization_id = ?", org.ID)

	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: count organization members: %v", ErrMaaSUnavailable, err)
	}
	if total == 0 {
		return []OrganizationMember{}, 0, nil
	}

	var members []OrganizationMember
	if err := base.Order("id ASC").Limit(size).Offset(offset).Find(&members).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: list organization members: %v", ErrMaaSUnavailable, err)
	}
	return members, total, nil
}

// AddOrganizationMember (T06) adds a user to an organization. Direct owner assignment is forbidden.
func (s *TenantService) AddOrganizationMember(ctx context.Context, actorUserID int, orgPublicID string, input AddOrganizationMemberInput) (*OrganizationMember, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if actorUserID <= 0 {
		return nil, ErrUnauthorized
	}
	if input.UserID <= 0 {
		return nil, fmt.Errorf("%w: user_id must be positive", ErrInvalidInput)
	}
	if !IsValidOrgRole(input.Role) {
		return nil, fmt.Errorf("%w: invalid organization role %q", ErrInvalidInput, input.Role)
	}

	org, err := loadOrganizationByPublicID(db, orgPublicID)
	if err != nil {
		return nil, err
	}
	orgRole, err := ResolveOrgRole(db, org.ID, actorUserID)
	if err != nil {
		return nil, err
	}
	if !CanManageOrg(orgRole) {
		return nil, ErrForbidden
	}
	if input.Role == OrgRoleOwner {
		return nil, fmt.Errorf("%w: cannot assign owner role directly; use transfer ownership", ErrForbidden)
	}

	now := s.currentUnix()
	var result OrganizationMember
	err = db.Transaction(func(tx *gorm.DB) error {
		var currentOrg Organization
		if err := tx.Where("id = ?", org.ID).First(&currentOrg).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load organization: %v", ErrMaaSUnavailable, err)
		}
		if currentOrg.Status != StatusActive {
			return fmt.Errorf("%w: organization must be active to add members", ErrConflict)
		}

		var existing OrganizationMember
		err := tx.Where("organization_id = ? AND user_id = ?", org.ID, input.UserID).First(&existing).Error
		if err == nil {
			if existing.Status == StatusActive {
				return ErrConflict
			}
			res := tx.Model(&OrganizationMember{}).
				Where("id = ? AND organization_id = ? AND version = ?", existing.ID, org.ID, existing.Version).
				Updates(map[string]any{
					"role":       input.Role,
					"status":     StatusActive,
					"version":    gorm.Expr("version + 1"),
					"updated_at": now,
				})
			if res.Error != nil {
				return fmt.Errorf("%w: reactivate organization member: %v", ErrMaaSUnavailable, res.Error)
			}
			if res.RowsAffected == 0 {
				return ErrVersionConflict
			}
			return tx.Where("id = ?", existing.ID).First(&result).Error
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("%w: check organization member: %v", ErrMaaSUnavailable, err)
		}

		result = OrganizationMember{
			OrganizationID: org.ID,
			UserID:         input.UserID,
			Role:           input.Role,
			Status:         StatusActive,
			Version:        1,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if err := tx.Create(&result).Error; err != nil {
			if isUniqueConstraintError(err) {
				return ErrConflict
			}
			return fmt.Errorf("%w: create organization member: %v", ErrMaaSUnavailable, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// UpdateOrganizationMember (T07) updates an organization member with expected_version CAS.
// Modifying the organization owner, assigning owner role, or self-role escalation is forbidden.
func (s *TenantService) UpdateOrganizationMember(ctx context.Context, actorUserID int, orgPublicID string, targetUserID int, input UpdateOrganizationMemberInput) (*OrganizationMember, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if actorUserID <= 0 {
		return nil, ErrUnauthorized
	}
	if targetUserID <= 0 || input.ExpectedVersion <= 0 {
		return nil, fmt.Errorf("%w: target user_id and expected_version must be positive", ErrInvalidInput)
	}

	org, err := loadOrganizationByPublicID(db, orgPublicID)
	if err != nil {
		return nil, err
	}
	orgRole, err := ResolveOrgRole(db, org.ID, actorUserID)
	if err != nil {
		return nil, err
	}
	if !CanManageOrg(orgRole) {
		return nil, ErrForbidden
	}

	if input.Role != nil {
		if !IsValidOrgRole(*input.Role) {
			return nil, fmt.Errorf("%w: invalid organization role %q", ErrInvalidInput, *input.Role)
		}
		if *input.Role == OrgRoleOwner {
			return nil, fmt.Errorf("%w: cannot assign owner role directly; use transfer ownership", ErrForbidden)
		}
	}
	if input.Status != nil && !IsValidMemberStatus(*input.Status) {
		return nil, fmt.Errorf("%w: invalid member status %q", ErrInvalidInput, *input.Status)
	}
	if input.Role == nil && input.Status == nil {
		return nil, fmt.Errorf("%w: no updatable fields provided", ErrInvalidInput)
	}

	now := s.currentUnix()
	var updated OrganizationMember
	err = db.Transaction(func(tx *gorm.DB) error {
		var currentOrg Organization
		if err := tx.Where("id = ?", org.ID).First(&currentOrg).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load organization: %v", ErrMaaSUnavailable, err)
		}
		txOrgRole, err := ResolveOrgRole(tx, org.ID, actorUserID)
		if err != nil {
			return err
		}
		if !CanManageOrg(txOrgRole) {
			return ErrForbidden
		}
		if targetUserID == currentOrg.OwnerUserID {
			return fmt.Errorf("%w: cannot modify organization owner membership", ErrForbidden)
		}

		var target OrganizationMember
		if err := lockForUpdate(tx).Where("organization_id = ? AND user_id = ?", org.ID, targetUserID).First(&target).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load organization member: %v", ErrMaaSUnavailable, err)
		}
		if target.Role == OrgRoleOwner {
			return fmt.Errorf("%w: cannot modify organization owner membership", ErrForbidden)
		}
		if actorUserID == targetUserID && input.Role != nil && *input.Role != target.Role {
			return fmt.Errorf("%w: cannot modify own organization role", ErrForbidden)
		}
		if input.Status != nil && *input.Status == StatusActive && currentOrg.Status != StatusActive {
			return fmt.Errorf("%w: organization must be active to activate members", ErrConflict)
		}

		updates := map[string]any{
			"version":    gorm.Expr("version + 1"),
			"updated_at": now,
		}
		if input.Role != nil {
			updates["role"] = *input.Role
		}
		if input.Status != nil {
			updates["status"] = *input.Status
		}

		res := tx.Model(&OrganizationMember{}).
			Where("id = ? AND organization_id = ? AND version = ?", target.ID, org.ID, input.ExpectedVersion).
			Updates(updates)
		if res.Error != nil {
			return fmt.Errorf("%w: update organization member: %v", ErrMaaSUnavailable, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrVersionConflict
		}

		if input.Status != nil && *input.Status == StatusRevoked {
			if err := tx.Model(&ProjectMember{}).
				Where("organization_id = ? AND user_id = ? AND status = ?", org.ID, targetUserID, StatusActive).
				Updates(map[string]any{
					"status":     StatusRevoked,
					"version":    gorm.Expr("version + 1"),
					"updated_at": now,
				}).Error; err != nil {
				return fmt.Errorf("%w: cascade revoke project memberships: %v", ErrMaaSUnavailable, err)
			}
		}

		return tx.Where("id = ?", target.ID).First(&updated).Error
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

// RemoveOrganizationMember (T08) revokes an organization member and atomically revokes all of
// that user's active project memberships within the same organization. Removing the owner is forbidden.
func (s *TenantService) RemoveOrganizationMember(ctx context.Context, actorUserID int, orgPublicID string, targetUserID int) (*OrganizationMember, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if actorUserID <= 0 {
		return nil, ErrUnauthorized
	}
	if targetUserID <= 0 {
		return nil, fmt.Errorf("%w: target user_id must be positive", ErrInvalidInput)
	}

	org, err := loadOrganizationByPublicID(db, orgPublicID)
	if err != nil {
		return nil, err
	}
	orgRole, err := ResolveOrgRole(db, org.ID, actorUserID)
	if err != nil {
		return nil, err
	}
	if !CanManageOrg(orgRole) {
		return nil, ErrForbidden
	}

	now := s.currentUnix()
	var updated OrganizationMember
	err = db.Transaction(func(tx *gorm.DB) error {
		var currentOrg Organization
		if err := tx.Where("id = ?", org.ID).First(&currentOrg).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load organization: %v", ErrMaaSUnavailable, err)
		}
		if targetUserID == currentOrg.OwnerUserID {
			return fmt.Errorf("%w: cannot remove organization owner", ErrForbidden)
		}

		var target OrganizationMember
		if err := lockForUpdate(tx).Where("organization_id = ? AND user_id = ?", org.ID, targetUserID).First(&target).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load organization member: %v", ErrMaaSUnavailable, err)
		}
		if target.Role == OrgRoleOwner {
			return fmt.Errorf("%w: cannot remove organization owner", ErrForbidden)
		}
		if target.Status == StatusRevoked {
			return ErrConflict
		}

		res := tx.Model(&OrganizationMember{}).
			Where("id = ? AND organization_id = ? AND version = ?", target.ID, org.ID, target.Version).
			Updates(map[string]any{
				"status":     StatusRevoked,
				"version":    gorm.Expr("version + 1"),
				"updated_at": now,
			})
		if res.Error != nil {
			return fmt.Errorf("%w: revoke organization member: %v", ErrMaaSUnavailable, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrVersionConflict
		}

		if err := tx.Model(&ProjectMember{}).
			Where("organization_id = ? AND user_id = ? AND status = ?", org.ID, targetUserID, StatusActive).
			Updates(map[string]any{
				"status":     StatusRevoked,
				"version":    gorm.Expr("version + 1"),
				"updated_at": now,
			}).Error; err != nil {
			return fmt.Errorf("%w: cascade revoke project memberships: %v", ErrMaaSUnavailable, err)
		}

		return tx.Where("id = ?", target.ID).First(&updated).Error
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

// VerifyActiveOrganizationMember checks whether targetUserID holds an active membership in orgID.
// Returns ErrNotFound if no membership exists or ErrConflict if the membership is not active.
func (s *TenantService) VerifyActiveOrganizationMember(ctx context.Context, orgID int64, targetUserID int) error {
	db, err := s.requireDB(ctx)
	if err != nil {
		return err
	}
	if orgID <= 0 || targetUserID <= 0 {
		return fmt.Errorf("%w: organization_id and target_user_id must be positive", ErrInvalidInput)
	}
	var member OrganizationMember
	if err := db.Where("organization_id = ? AND user_id = ?", orgID, targetUserID).First(&member).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotFound
		}
		return fmt.Errorf("%w: load target member: %v", ErrMaaSUnavailable, err)
	}
	if member.Status != StatusActive {
		return fmt.Errorf("%w: target user must be an active organization member", ErrConflict)
	}
	return nil
}

// TransferOwnership (T09) atomically transfers organization ownership from the current owner to
// another active organization member using expected_version CAS.
func (s *TenantService) TransferOwnership(ctx context.Context, actorUserID int, orgPublicID string, input TransferOwnershipInput) (*OrganizationDetail, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if actorUserID <= 0 {
		return nil, ErrUnauthorized
	}
	if input.TargetUserID <= 0 || input.ExpectedVersion <= 0 {
		return nil, fmt.Errorf("%w: target_user_id and expected_version must be positive", ErrInvalidInput)
	}

	org, err := loadOrganizationByPublicID(db, orgPublicID)
	if err != nil {
		return nil, err
	}
	orgRole, err := ResolveOrgRole(db, org.ID, actorUserID)
	if err != nil {
		return nil, err
	}
	if !CanTransferOwnership(orgRole) || org.OwnerUserID != actorUserID {
		return nil, ErrForbidden
	}
	if input.TargetUserID == actorUserID {
		return nil, fmt.Errorf("%w: cannot transfer ownership to yourself", ErrInvalidInput)
	}

	now := s.currentUnix()
	var updatedOrg Organization
	err = db.Transaction(func(tx *gorm.DB) error {
		var currentOrg Organization
		if err := tx.Where("id = ?", org.ID).First(&currentOrg).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load organization: %v", ErrMaaSUnavailable, err)
		}
		if currentOrg.OwnerUserID != actorUserID {
			return ErrForbidden
		}
		if currentOrg.Status != StatusActive {
			return fmt.Errorf("%w: organization must be active to transfer ownership", ErrConflict)
		}

		var targetMember OrganizationMember
		if err := tx.Where("organization_id = ? AND user_id = ?", org.ID, input.TargetUserID).First(&targetMember).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load target member: %v", ErrMaaSUnavailable, err)
		}
		if targetMember.Status != StatusActive {
			return fmt.Errorf("%w: target user must be an active organization member", ErrConflict)
		}

		res := tx.Model(&Organization{}).
			Where("id = ? AND owner_user_id = ? AND status = ? AND version = ?", org.ID, actorUserID, StatusActive, input.ExpectedVersion).
			Updates(map[string]any{
				"owner_user_id": input.TargetUserID,
				"version":       gorm.Expr("version + 1"),
				"updated_at":    now,
			})
		if res.Error != nil {
			return fmt.Errorf("%w: update organization owner: %v", ErrMaaSUnavailable, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrVersionConflict
		}

		// Demote previous owner projection to admin.
		demoteRes := tx.Model(&OrganizationMember{}).
			Where("organization_id = ? AND user_id = ? AND status = ?", org.ID, actorUserID, StatusActive).
			Updates(map[string]any{
				"role":       OrgRoleAdmin,
				"version":    gorm.Expr("version + 1"),
				"updated_at": now,
			})
		if demoteRes.Error != nil {
			return fmt.Errorf("%w: demote previous owner: %v", ErrMaaSUnavailable, demoteRes.Error)
		}
		if demoteRes.RowsAffected != 1 {
			return ErrVersionConflict
		}

		// Promote target member projection to owner with strict active + version CAS to prevent
		// concurrent revocation from leaving the organization without an active owner member.
		promoteRes := tx.Model(&OrganizationMember{}).
			Where("id = ? AND organization_id = ? AND status = ? AND version = ?",
				targetMember.ID, org.ID, StatusActive, targetMember.Version).
			Updates(map[string]any{
				"role":       OrgRoleOwner,
				"version":    gorm.Expr("version + 1"),
				"updated_at": now,
			})
		if promoteRes.Error != nil {
			return fmt.Errorf("%w: promote new owner: %v", ErrMaaSUnavailable, promoteRes.Error)
		}
		if promoteRes.RowsAffected != 1 {
			return ErrVersionConflict
		}

		return tx.Where("id = ?", org.ID).First(&updatedOrg).Error
	})
	if err != nil {
		return nil, err
	}

	return &OrganizationDetail{
		Organization: updatedOrg,
		Role:         OrgRoleAdmin,
		Permissions:  buildOrgPermissions(OrgRoleAdmin),
	}, nil
}

// ListProjects (T10) lists projects within an organization visible to actorUserID.
// Org owner/admin see all projects in the organization; billing and member users only see projects
// where they hold an active project membership (billing without project membership receives an empty list).
func (s *TenantService) ListProjects(ctx context.Context, actorUserID int, orgPublicID string, page PageRequest) ([]ProjectDetail, int64, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, 0, err
	}
	if actorUserID <= 0 {
		return nil, 0, ErrUnauthorized
	}

	org, err := loadOrganizationByPublicID(db, orgPublicID)
	if err != nil {
		return nil, 0, err
	}
	orgRole, err := ResolveOrgRole(db, org.ID, actorUserID)
	if err != nil {
		return nil, 0, err
	}

	_, size, offset := NormalizePage(page)

	if CanManageOrg(orgRole) {
		base := db.Model(&Project{}).Where("organization_id = ?", org.ID)
		var total int64
		if err := base.Count(&total).Error; err != nil {
			return nil, 0, fmt.Errorf("%w: count projects: %v", ErrMaaSUnavailable, err)
		}
		if total == 0 || int64(offset) >= total {
			return []ProjectDetail{}, total, nil
		}

		var projects []Project
		if err := base.Order("id ASC").Limit(size).Offset(offset).Find(&projects).Error; err != nil {
			return nil, 0, fmt.Errorf("%w: list projects: %v", ErrMaaSUnavailable, err)
		}
		if len(projects) == 0 {
			return []ProjectDetail{}, total, nil
		}

		projectIDs := make([]int64, 0, len(projects))
		for _, p := range projects {
			projectIDs = append(projectIDs, p.ID)
		}
		var pms []ProjectMember
		if err := db.Where("organization_id = ? AND user_id = ? AND status = ? AND project_id IN ?",
			org.ID, actorUserID, StatusActive, projectIDs).Find(&pms).Error; err != nil {
			return nil, 0, fmt.Errorf("%w: load project memberships: %v", ErrMaaSUnavailable, err)
		}
		roleByProj := make(map[int64]string, len(pms))
		for _, pm := range pms {
			roleByProj[pm.ProjectID] = pm.Role
		}

		items := make([]ProjectDetail, 0, len(projects))
		for _, p := range projects {
			pRole := roleByProj[p.ID]
			items = append(items, ProjectDetail{
				Organization: *org,
				Project:      p,
				OrgRole:      orgRole,
				ProjectRole:  pRole,
				Permissions:  buildProjectPermissions(orgRole, pRole),
			})
		}
		return items, total, nil
	}

	// Non-admin org roles (billing, member): strictly filter by active ProjectMember rows.
	pmBase := db.Model(&ProjectMember{}).
		Where("organization_id = ? AND user_id = ? AND status = ?", org.ID, actorUserID, StatusActive)
	var total int64
	if err := pmBase.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: count member projects: %v", ErrMaaSUnavailable, err)
	}
	if total == 0 {
		return []ProjectDetail{}, 0, nil
	}

	var pms []ProjectMember
	if err := pmBase.Order("project_id ASC").Limit(size).Offset(offset).Find(&pms).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: list project memberships: %v", ErrMaaSUnavailable, err)
	}
	if len(pms) == 0 {
		return []ProjectDetail{}, total, nil
	}

	projectIDs := make([]int64, 0, len(pms))
	roleByProj := make(map[int64]string, len(pms))
	for _, pm := range pms {
		projectIDs = append(projectIDs, pm.ProjectID)
		roleByProj[pm.ProjectID] = pm.Role
	}

	var projects []Project
	if err := db.Where("organization_id = ? AND id IN ?", org.ID, projectIDs).Order("id ASC").Find(&projects).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: load member projects: %v", ErrMaaSUnavailable, err)
	}

	items := make([]ProjectDetail, 0, len(projects))
	for _, p := range projects {
		pRole := roleByProj[p.ID]
		items = append(items, ProjectDetail{
			Organization: *org,
			Project:      p,
			OrgRole:      orgRole,
			ProjectRole:  pRole,
			Permissions:  buildProjectPermissions(orgRole, pRole),
		})
	}
	return items, total, nil
}

// CreateProject (T11) creates a project in an organization and adds the creator as project admin.
func (s *TenantService) CreateProject(ctx context.Context, actorUserID int, orgPublicID string, input CreateProjectInput) (*ProjectDetail, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if actorUserID <= 0 {
		return nil, ErrUnauthorized
	}

	org, err := loadOrganizationByPublicID(db, orgPublicID)
	if err != nil {
		return nil, err
	}
	orgRole, err := ResolveOrgRole(db, org.ID, actorUserID)
	if err != nil {
		return nil, err
	}
	if !CanManageOrg(orgRole) {
		return nil, ErrForbidden
	}

	name, err := validateTenantName(input.Name)
	if err != nil {
		return nil, err
	}
	budgetConfig, err := validateBudgetConfig(input.BudgetConfig)
	if err != nil {
		return nil, err
	}
	pubID, err := NewPublicID(PrefixProject)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMaaSUnavailable, err)
	}

	now := s.currentUnix()
	var project Project
	err = db.Transaction(func(tx *gorm.DB) error {
		var currentOrg Organization
		if err := tx.Where("id = ?", org.ID).First(&currentOrg).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load organization: %v", ErrMaaSUnavailable, err)
		}
		if currentOrg.Status != StatusActive {
			return fmt.Errorf("%w: organization must be active to create projects", ErrConflict)
		}

		project = Project{
			PublicID:       pubID,
			OrganizationID: org.ID,
			Name:           name,
			Status:         StatusActive,
			BudgetConfig:   budgetConfig,
			PolicyVersion:  0,
			Version:        1,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if err := tx.Create(&project).Error; err != nil {
			if isUniqueConstraintError(err) {
				return ErrConflict
			}
			return fmt.Errorf("%w: create project: %v", ErrMaaSUnavailable, err)
		}

		creatorMember := ProjectMember{
			OrganizationID: org.ID,
			ProjectID:      project.ID,
			UserID:         actorUserID,
			Role:           ProjectRoleAdmin,
			Status:         StatusActive,
			Version:        1,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if err := tx.Create(&creatorMember).Error; err != nil {
			if isUniqueConstraintError(err) {
				return ErrConflict
			}
			return fmt.Errorf("%w: create project creator membership: %v", ErrMaaSUnavailable, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return &ProjectDetail{
		Organization: *org,
		Project:      project,
		OrgRole:      orgRole,
		ProjectRole:  ProjectRoleAdmin,
		Permissions:  buildProjectPermissions(orgRole, ProjectRoleAdmin),
	}, nil
}

// GetProject (T12) returns project metadata, parent org, and caller permissions.
func (s *TenantService) GetProject(ctx context.Context, actorUserID int, projectPublicID string) (*ProjectDetail, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if actorUserID <= 0 {
		return nil, ErrUnauthorized
	}

	org, proj, orgRole, projectRole, err := resolveProjectAccess(db, projectPublicID, actorUserID)
	if err != nil {
		return nil, err
	}

	return &ProjectDetail{
		Organization: *org,
		Project:      *proj,
		OrgRole:      orgRole,
		ProjectRole:  projectRole,
		Permissions:  buildProjectPermissions(orgRole, projectRole),
	}, nil
}

// UpdateProject (T13) updates project metadata/status/draft budget config with expected_version CAS.
func (s *TenantService) UpdateProject(ctx context.Context, actorUserID int, projectPublicID string, input UpdateProjectInput) (*ProjectDetail, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if actorUserID <= 0 {
		return nil, ErrUnauthorized
	}
	if input.ExpectedVersion <= 0 {
		return nil, fmt.Errorf("%w: expected_version must be positive", ErrInvalidInput)
	}

	org, proj, orgRole, projectRole, err := resolveProjectAccess(db, projectPublicID, actorUserID)
	if err != nil {
		return nil, err
	}
	if !CanManageProject(orgRole, projectRole) {
		return nil, ErrForbidden
	}

	updates := map[string]any{}
	if input.Name != nil {
		name, err := validateTenantName(*input.Name)
		if err != nil {
			return nil, err
		}
		updates["name"] = name
	}
	if input.Status != nil {
		if !IsValidProjectStatus(*input.Status) {
			return nil, fmt.Errorf("%w: invalid project status %q", ErrInvalidInput, *input.Status)
		}
		updates["status"] = *input.Status
	}
	if input.BudgetConfig != nil {
		budgetConfig, err := validateBudgetConfig(*input.BudgetConfig)
		if err != nil {
			return nil, err
		}
		updates["budget_config"] = budgetConfig
	}
	if len(updates) == 0 {
		return nil, fmt.Errorf("%w: no updatable fields provided", ErrInvalidInput)
	}

	now := s.currentUnix()
	updates["version"] = gorm.Expr("version + 1")
	updates["updated_at"] = now

	var updated Project
	err = db.Transaction(func(tx *gorm.DB) error {
		var currentOrg Organization
		if err := tx.Where("id = ?", org.ID).First(&currentOrg).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load organization: %v", ErrMaaSUnavailable, err)
		}
		if currentOrg.Status != StatusActive {
			return fmt.Errorf("%w: organization must be active to update projects", ErrConflict)
		}
		var currentProj Project
		if err := lockForUpdate(tx).Where("id = ? AND organization_id = ?", proj.ID, org.ID).First(&currentProj).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load project: %v", ErrMaaSUnavailable, err)
		}
		if input.Status != nil && currentProj.Status == CatalogStatusArchived && *input.Status == StatusActive {
			return fmt.Errorf("%w: cannot reactivate an archived project", ErrConflict)
		}
		res := tx.Model(&Project{}).
			Where("id = ? AND organization_id = ? AND version = ?", proj.ID, org.ID, input.ExpectedVersion).
			Updates(updates)
		if res.Error != nil {
			return fmt.Errorf("%w: update project: %v", ErrMaaSUnavailable, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrVersionConflict
		}
		return tx.Where("id = ?", proj.ID).First(&updated).Error
	})
	if err != nil {
		return nil, err
	}

	return &ProjectDetail{
		Organization: *org,
		Project:      updated,
		OrgRole:      orgRole,
		ProjectRole:  projectRole,
		Permissions:  buildProjectPermissions(orgRole, projectRole),
	}, nil
}

// ListProjectMembers (T14) lists paginated members of a single project.
func (s *TenantService) ListProjectMembers(ctx context.Context, actorUserID int, projectPublicID string, page PageRequest) ([]ProjectMember, int64, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, 0, err
	}
	if actorUserID <= 0 {
		return nil, 0, ErrUnauthorized
	}

	org, proj, orgRole, projectRole, err := resolveProjectAccess(db, projectPublicID, actorUserID)
	if err != nil {
		return nil, 0, err
	}
	if !CanManageProject(orgRole, projectRole) {
		return nil, 0, ErrForbidden
	}

	_, size, offset := NormalizePage(page)
	base := db.Model(&ProjectMember{}).Where("organization_id = ? AND project_id = ?", org.ID, proj.ID)

	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: count project members: %v", ErrMaaSUnavailable, err)
	}
	if total == 0 {
		return []ProjectMember{}, 0, nil
	}

	var members []ProjectMember
	if err := base.Order("id ASC").Limit(size).Offset(offset).Find(&members).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: list project members: %v", ErrMaaSUnavailable, err)
	}
	return members, total, nil
}

// AddProjectMember (T15) adds an active member of the parent organization to the project.
func (s *TenantService) AddProjectMember(ctx context.Context, actorUserID int, projectPublicID string, input AddProjectMemberInput) (*ProjectMember, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if actorUserID <= 0 {
		return nil, ErrUnauthorized
	}
	if input.UserID <= 0 {
		return nil, fmt.Errorf("%w: user_id must be positive", ErrInvalidInput)
	}
	if !IsValidProjectRole(input.Role) {
		return nil, fmt.Errorf("%w: invalid project role %q", ErrInvalidInput, input.Role)
	}

	org, proj, orgRole, projectRole, err := resolveProjectAccess(db, projectPublicID, actorUserID)
	if err != nil {
		return nil, err
	}
	if !CanManageProject(orgRole, projectRole) {
		return nil, ErrForbidden
	}

	now := s.currentUnix()
	var result ProjectMember
	err = db.Transaction(func(tx *gorm.DB) error {
		var currentOrg Organization
		if err := tx.Where("id = ?", org.ID).First(&currentOrg).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load organization: %v", ErrMaaSUnavailable, err)
		}
		var currentProj Project
		if err := tx.Where("id = ? AND organization_id = ?", proj.ID, org.ID).First(&currentProj).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load project: %v", ErrMaaSUnavailable, err)
		}
		if currentOrg.Status != StatusActive || currentProj.Status != StatusActive {
			return fmt.Errorf("%w: organization and project must be active to add members", ErrConflict)
		}

		var orgMember OrganizationMember
		if err := lockForUpdate(tx).Where("organization_id = ? AND user_id = ? AND status = ?",
			org.ID, input.UserID, StatusActive).First(&orgMember).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("%w: user must be an active member of the organization", ErrInvalidInput)
			}
			return fmt.Errorf("%w: verify org membership: %v", ErrMaaSUnavailable, err)
		}

		var existing ProjectMember
		err := tx.Where("organization_id = ? AND project_id = ? AND user_id = ?",
			org.ID, proj.ID, input.UserID).First(&existing).Error
		if err == nil {
			if existing.Status == StatusActive {
				return ErrConflict
			}
			res := tx.Model(&ProjectMember{}).
				Where("id = ? AND organization_id = ? AND project_id = ? AND version = ?",
					existing.ID, org.ID, proj.ID, existing.Version).
				Updates(map[string]any{
					"role":       input.Role,
					"status":     StatusActive,
					"version":    gorm.Expr("version + 1"),
					"updated_at": now,
				})
			if res.Error != nil {
				return fmt.Errorf("%w: reactivate project member: %v", ErrMaaSUnavailable, res.Error)
			}
			if res.RowsAffected == 0 {
				return ErrVersionConflict
			}
			return tx.Where("id = ?", existing.ID).First(&result).Error
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("%w: check project member: %v", ErrMaaSUnavailable, err)
		}

		result = ProjectMember{
			OrganizationID: org.ID,
			ProjectID:      proj.ID,
			UserID:         input.UserID,
			Role:           input.Role,
			Status:         StatusActive,
			Version:        1,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if err := tx.Create(&result).Error; err != nil {
			if isUniqueConstraintError(err) {
				return ErrConflict
			}
			return fmt.Errorf("%w: create project member: %v", ErrMaaSUnavailable, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// UpdateProjectMember (T16) updates a project member's role/status with expected_version CAS
// without modifying their organization role.
func (s *TenantService) UpdateProjectMember(ctx context.Context, actorUserID int, projectPublicID string, targetUserID int, input UpdateProjectMemberInput) (*ProjectMember, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if actorUserID <= 0 {
		return nil, ErrUnauthorized
	}
	if targetUserID <= 0 || input.ExpectedVersion <= 0 {
		return nil, fmt.Errorf("%w: target user_id and expected_version must be positive", ErrInvalidInput)
	}
	if input.Role != nil && !IsValidProjectRole(*input.Role) {
		return nil, fmt.Errorf("%w: invalid project role %q", ErrInvalidInput, *input.Role)
	}
	if input.Status != nil && !IsValidMemberStatus(*input.Status) {
		return nil, fmt.Errorf("%w: invalid member status %q", ErrInvalidInput, *input.Status)
	}
	if input.Role == nil && input.Status == nil {
		return nil, fmt.Errorf("%w: no updatable fields provided", ErrInvalidInput)
	}

	org, proj, orgRole, projectRole, err := resolveProjectAccess(db, projectPublicID, actorUserID)
	if err != nil {
		return nil, err
	}
	if !CanManageProject(orgRole, projectRole) {
		return nil, ErrForbidden
	}

	now := s.currentUnix()
	var updated ProjectMember
	err = db.Transaction(func(tx *gorm.DB) error {
		var currentOrg Organization
		if err := tx.Where("id = ?", org.ID).First(&currentOrg).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load organization: %v", ErrMaaSUnavailable, err)
		}
		var currentProj Project
		if err := tx.Where("id = ? AND organization_id = ?", proj.ID, org.ID).First(&currentProj).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load project: %v", ErrMaaSUnavailable, err)
		}
		txOrgRole, err := ResolveOrgRole(tx, org.ID, actorUserID)
		if err != nil {
			return err
		}
		txProjectRole, err := ResolveProjectRole(tx, org.ID, proj.ID, actorUserID)
		if err != nil {
			return err
		}
		if !CanManageProject(txOrgRole, txProjectRole) {
			return ErrForbidden
		}

		var target ProjectMember
		if err := tx.Where("organization_id = ? AND project_id = ? AND user_id = ?",
			org.ID, proj.ID, targetUserID).First(&target).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load project member: %v", ErrMaaSUnavailable, err)
		}

		if input.Status != nil && *input.Status == StatusActive {
			if currentOrg.Status != StatusActive || currentProj.Status != StatusActive {
				return fmt.Errorf("%w: organization and project must be active to activate members", ErrConflict)
			}
			var orgMember OrganizationMember
			if err := lockForUpdate(tx).Where("organization_id = ? AND user_id = ? AND status = ?",
				org.ID, targetUserID, StatusActive).First(&orgMember).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return fmt.Errorf("%w: target user is not an active organization member", ErrConflict)
				}
				return fmt.Errorf("%w: verify org membership: %v", ErrMaaSUnavailable, err)
			}
		}

		updates := map[string]any{
			"version":    gorm.Expr("version + 1"),
			"updated_at": now,
		}
		if input.Role != nil {
			updates["role"] = *input.Role
		}
		if input.Status != nil {
			updates["status"] = *input.Status
		}

		res := tx.Model(&ProjectMember{}).
			Where("id = ? AND organization_id = ? AND project_id = ? AND version = ?",
				target.ID, org.ID, proj.ID, input.ExpectedVersion).
			Updates(updates)
		if res.Error != nil {
			return fmt.Errorf("%w: update project member: %v", ErrMaaSUnavailable, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrVersionConflict
		}
		return tx.Where("id = ?", target.ID).First(&updated).Error
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

// RemoveProjectMember (T17) revokes a user's membership in a single project without affecting
// other projects or organization-level roles.
func (s *TenantService) RemoveProjectMember(ctx context.Context, actorUserID int, projectPublicID string, targetUserID int) (*ProjectMember, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if actorUserID <= 0 {
		return nil, ErrUnauthorized
	}
	if targetUserID <= 0 {
		return nil, fmt.Errorf("%w: target user_id must be positive", ErrInvalidInput)
	}

	org, proj, orgRole, projectRole, err := resolveProjectAccess(db, projectPublicID, actorUserID)
	if err != nil {
		return nil, err
	}
	if !CanManageProject(orgRole, projectRole) {
		return nil, ErrForbidden
	}

	now := s.currentUnix()
	var updated ProjectMember
	err = db.Transaction(func(tx *gorm.DB) error {
		var target ProjectMember
		if err := tx.Where("organization_id = ? AND project_id = ? AND user_id = ?",
			org.ID, proj.ID, targetUserID).First(&target).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load project member: %v", ErrMaaSUnavailable, err)
		}
		if target.Status == StatusRevoked {
			return ErrConflict
		}

		res := tx.Model(&ProjectMember{}).
			Where("id = ? AND organization_id = ? AND project_id = ? AND version = ?",
				target.ID, org.ID, proj.ID, target.Version).
			Updates(map[string]any{
				"status":     StatusRevoked,
				"version":    gorm.Expr("version + 1"),
				"updated_at": now,
			})
		if res.Error != nil {
			return fmt.Errorf("%w: revoke project member: %v", ErrMaaSUnavailable, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrVersionConflict
		}
		return tx.Where("id = ?", target.ID).First(&updated).Error
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}
