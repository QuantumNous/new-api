package maas

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func strPtr(s string) *string { return &s }
func int64Ptr(v int64) *int64 { return &v }

func setupMaaSServiceTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))
	return db
}

func TestMaaSErrorMappings(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantCode   string
		wantStatus int
	}{
		{name: "nil", err: nil, wantCode: "", wantStatus: http.StatusOK},
		{name: "not_found", err: ErrNotFound, wantCode: "not_found", wantStatus: http.StatusNotFound},
		{name: "wrapped_not_found", err: fmt.Errorf("wrap: %w", ErrNotFound), wantCode: "not_found", wantStatus: http.StatusNotFound},
		{name: "forbidden", err: ErrForbidden, wantCode: "forbidden", wantStatus: http.StatusForbidden},
		{name: "conflict", err: ErrConflict, wantCode: "conflict", wantStatus: http.StatusConflict},
		{name: "version_conflict", err: ErrVersionConflict, wantCode: "version_conflict", wantStatus: http.StatusConflict},
		{name: "invalid_input", err: ErrInvalidInput, wantCode: "invalid_input", wantStatus: http.StatusBadRequest},
		{name: "unauthorized", err: ErrUnauthorized, wantCode: "unauthorized", wantStatus: http.StatusUnauthorized},
		{name: "key_revoked", err: ErrKeyRevoked, wantCode: "key_revoked", wantStatus: http.StatusUnauthorized},
		{name: "key_expired", err: ErrKeyExpired, wantCode: "key_expired", wantStatus: http.StatusUnauthorized},
		{name: "pricing_not_ready", err: ErrPricingNotReady, wantCode: "pricing_not_ready", wantStatus: http.StatusConflict},
		{name: "preview_not_ready", err: ErrPreviewNotReady, wantCode: "preview_revision_not_ready", wantStatus: http.StatusConflict},
		{name: "invocation_not_ready", err: ErrInvocationNotReady, wantCode: "invocation_not_ready", wantStatus: http.StatusServiceUnavailable},
		{name: "maas_unavailable", err: ErrMaaSUnavailable, wantCode: "maas_unavailable", wantStatus: http.StatusServiceUnavailable},
		{name: "catalog_not_found", err: ErrCatalogNotFound, wantCode: "not_found", wantStatus: http.StatusNotFound},
		{name: "catalog_conflict", err: ErrCatalogConflict, wantCode: "conflict", wantStatus: http.StatusConflict},
		{name: "catalog_invalid_input", err: ErrCatalogInvalidInput, wantCode: "invalid_input", wantStatus: http.StatusBadRequest},
		{name: "catalog_version_conflict", err: ErrCatalogVersionConflict, wantCode: "version_conflict", wantStatus: http.StatusConflict},
		{name: "catalog_forbidden", err: ErrCatalogForbidden, wantCode: "forbidden", wantStatus: http.StatusForbidden},
		{name: "preview_revision_not_ready", err: ErrPreviewRevisionNotReady, wantCode: "preview_revision_not_ready", wantStatus: http.StatusConflict},
		{name: "publish_pricing_not_ready", err: ErrPublishPricingNotReady, wantCode: "pricing_not_ready", wantStatus: http.StatusConflict},
		{name: "revision_immutable", err: ErrRevisionImmutable, wantCode: "conflict", wantStatus: http.StatusConflict},
		{name: "policy_not_found", err: ErrPolicyNotFound, wantCode: "not_found", wantStatus: http.StatusNotFound},
		{name: "policy_invalid_input", err: ErrPolicyInvalidInput, wantCode: "invalid_input", wantStatus: http.StatusBadRequest},
		{name: "policy_version_conflict", err: ErrPolicyVersionConflict, wantCode: "version_conflict", wantStatus: http.StatusConflict},
		{name: "unknown", err: errors.New("boom"), wantCode: "internal_error", wantStatus: http.StatusInternalServerError},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.wantCode, ErrorCode(tc.err))
			assert.Equal(t, tc.wantStatus, HTTPStatus(tc.err))
		})
	}
}

func TestMaaSAuthorizationMatrix(t *testing.T) {
	db := setupMaaSServiceTestDB(t)
	ctx := context.Background()
	tenantSvc := NewTenantService(db)

	const (
		ownerID   = 101
		adminID   = 102
		billingID = 103
		memberID  = 104
		viewerID  = 105
		devID     = 106
		projAdmID = 107
		otherUser = 201
	)

	orgA, err := tenantSvc.CreateOrganization(ctx, ownerID, CreateOrganizationInput{Name: "Org A"})
	require.NoError(t, err)
	orgB, err := tenantSvc.CreateOrganization(ctx, otherUser, CreateOrganizationInput{Name: "Org B"})
	require.NoError(t, err)

	_, err = tenantSvc.AddOrganizationMember(ctx, ownerID, orgA.Organization.PublicID, AddOrganizationMemberInput{UserID: adminID, Role: OrgRoleAdmin})
	require.NoError(t, err)
	_, err = tenantSvc.AddOrganizationMember(ctx, ownerID, orgA.Organization.PublicID, AddOrganizationMemberInput{UserID: billingID, Role: OrgRoleBilling})
	require.NoError(t, err)
	_, err = tenantSvc.AddOrganizationMember(ctx, ownerID, orgA.Organization.PublicID, AddOrganizationMemberInput{UserID: memberID, Role: OrgRoleMember})
	require.NoError(t, err)
	_, err = tenantSvc.AddOrganizationMember(ctx, ownerID, orgA.Organization.PublicID, AddOrganizationMemberInput{UserID: viewerID, Role: OrgRoleMember})
	require.NoError(t, err)
	_, err = tenantSvc.AddOrganizationMember(ctx, ownerID, orgA.Organization.PublicID, AddOrganizationMemberInput{UserID: devID, Role: OrgRoleMember})
	require.NoError(t, err)
	_, err = tenantSvc.AddOrganizationMember(ctx, ownerID, orgA.Organization.PublicID, AddOrganizationMemberInput{UserID: projAdmID, Role: OrgRoleMember})
	require.NoError(t, err)

	projA, err := tenantSvc.CreateProject(ctx, ownerID, orgA.Organization.PublicID, CreateProjectInput{Name: "Proj A"})
	require.NoError(t, err)
	projB, err := tenantSvc.CreateProject(ctx, otherUser, orgB.Organization.PublicID, CreateProjectInput{Name: "Proj B"})
	require.NoError(t, err)

	_, err = tenantSvc.AddProjectMember(ctx, ownerID, projA.Project.PublicID, AddProjectMemberInput{UserID: viewerID, Role: ProjectRoleViewer})
	require.NoError(t, err)
	_, err = tenantSvc.AddProjectMember(ctx, ownerID, projA.Project.PublicID, AddProjectMemberInput{UserID: devID, Role: ProjectRoleDeveloper})
	require.NoError(t, err)
	_, err = tenantSvc.AddProjectMember(ctx, ownerID, projA.Project.PublicID, AddProjectMemberInput{UserID: projAdmID, Role: ProjectRoleAdmin})
	require.NoError(t, err)

	// Org role checks.
	role, err := ResolveOrgRole(db, orgA.Organization.ID, ownerID)
	require.NoError(t, err)
	assert.Equal(t, OrgRoleOwner, role)
	assert.True(t, CanManageOrg(role))
	assert.True(t, CanViewOrg(role))
	assert.True(t, CanTransferOwnership(role))

	role, err = ResolveOrgRole(db, orgA.Organization.ID, adminID)
	require.NoError(t, err)
	assert.Equal(t, OrgRoleAdmin, role)
	assert.True(t, CanManageOrg(role))
	assert.False(t, CanTransferOwnership(role))

	// Cross-tenant org/project resolution must return ErrNotFound (404).
	_, err = ResolveOrgRole(db, orgB.Organization.ID, ownerID)
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = ResolveProjectRole(db, orgA.Organization.ID, projB.Project.ID, ownerID)
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = ResolveProjectRole(db, orgB.Organization.ID, projB.Project.ID, ownerID)
	assert.ErrorIs(t, err, ErrNotFound)

	// Org admin without explicit ProjectMember row still resolves and can manage project & keys.
	projRole, err := ResolveProjectRole(db, orgA.Organization.ID, projA.Project.ID, adminID)
	require.NoError(t, err)
	assert.Equal(t, "", projRole)
	assert.True(t, CanViewProject(OrgRoleAdmin, projRole))
	assert.True(t, CanManageProject(OrgRoleAdmin, projRole))
	assert.True(t, CanManageProjectKeys(OrgRoleAdmin, projRole))
	assert.True(t, CanInvokeProject(OrgRoleAdmin, projRole))

	// Billing and unassigned member have NO default project access -> ErrNotFound.
	_, err = ResolveProjectRole(db, orgA.Organization.ID, projA.Project.ID, billingID)
	assert.ErrorIs(t, err, ErrNotFound)
	assert.False(t, CanViewProject(OrgRoleBilling, ""))

	_, err = ResolveProjectRole(db, orgA.Organization.ID, projA.Project.ID, memberID)
	assert.ErrorIs(t, err, ErrNotFound)
	assert.False(t, CanViewProject(OrgRoleMember, ""))

	// Viewer is read-only and cannot invoke or manage.
	projRole, err = ResolveProjectRole(db, orgA.Organization.ID, projA.Project.ID, viewerID)
	require.NoError(t, err)
	assert.Equal(t, ProjectRoleViewer, projRole)
	assert.True(t, CanViewProject(OrgRoleMember, projRole))
	assert.False(t, CanManageProject(OrgRoleMember, projRole))
	assert.False(t, CanManageProjectKeys(OrgRoleMember, projRole))
	assert.False(t, CanInvokeProject(OrgRoleMember, projRole))

	// Developer can view and invoke, cannot manage project/keys.
	projRole, err = ResolveProjectRole(db, orgA.Organization.ID, projA.Project.ID, devID)
	require.NoError(t, err)
	assert.Equal(t, ProjectRoleDeveloper, projRole)
	assert.True(t, CanViewProject(OrgRoleMember, projRole))
	assert.True(t, CanInvokeProject(OrgRoleMember, projRole))
	assert.False(t, CanManageProject(OrgRoleMember, projRole))
	assert.False(t, CanManageProjectKeys(OrgRoleMember, projRole))

	// Project admin can manage project and keys, but not org.
	projRole, err = ResolveProjectRole(db, orgA.Organization.ID, projA.Project.ID, projAdmID)
	require.NoError(t, err)
	assert.Equal(t, ProjectRoleAdmin, projRole)
	assert.True(t, CanManageProject(OrgRoleMember, projRole))
	assert.True(t, CanManageProjectKeys(OrgRoleMember, projRole))
	assert.False(t, CanManageOrg(OrgRoleMember))
}

func TestTenantServiceOrganizationFlowAndCascade(t *testing.T) {
	db := setupMaaSServiceTestDB(t)
	ctx := context.Background()
	svc := NewTenantService(db)

	const (
		ownerID  = 1001
		adminID  = 1002
		memberID = 1003
		outsider = 2001
	)

	// T02: CreateOrganization atomically creates org + owner member.
	orgDetail, err := svc.CreateOrganization(ctx, ownerID, CreateOrganizationInput{Name: "Acme Corp"})
	require.NoError(t, err)
	assert.Equal(t, "Acme Corp", orgDetail.Organization.Name)
	assert.Equal(t, ownerID, orgDetail.Organization.OwnerUserID)
	assert.Equal(t, int64(1), orgDetail.Organization.Version)
	assert.Equal(t, OrgRoleOwner, orgDetail.Role)
	assert.True(t, orgDetail.Permissions.CanTransferOwnership)

	// Create a second org where memberID is also a member to verify cascade does not leak across orgs.
	orgOther, err := svc.CreateOrganization(ctx, outsider, CreateOrganizationInput{Name: "Other Corp"})
	require.NoError(t, err)
	_, err = svc.AddOrganizationMember(ctx, outsider, orgOther.Organization.PublicID, AddOrganizationMemberInput{UserID: memberID, Role: OrgRoleMember})
	require.NoError(t, err)
	projOther, err := svc.CreateProject(ctx, outsider, orgOther.Organization.PublicID, CreateProjectInput{Name: "Other Proj"})
	require.NoError(t, err)
	_, err = svc.AddProjectMember(ctx, outsider, projOther.Project.PublicID, AddProjectMemberInput{UserID: memberID, Role: ProjectRoleDeveloper})
	require.NoError(t, err)

	// T01 & T03: List & Get org; outsider gets 404 (ErrNotFound).
	orgs, total, err := svc.ListOrganizations(ctx, ownerID, PageRequest{})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, orgs, 1)
	assert.Equal(t, orgDetail.Organization.PublicID, orgs[0].Organization.PublicID)

	_, err = svc.GetOrganization(ctx, outsider, orgDetail.Organization.PublicID)
	assert.ErrorIs(t, err, ErrNotFound)

	// T06: Add members; direct owner assignment forbidden; duplicate active member returns ErrConflict.
	_, err = svc.AddOrganizationMember(ctx, ownerID, orgDetail.Organization.PublicID, AddOrganizationMemberInput{UserID: adminID, Role: OrgRoleOwner})
	assert.ErrorIs(t, err, ErrForbidden)

	adminMember, err := svc.AddOrganizationMember(ctx, ownerID, orgDetail.Organization.PublicID, AddOrganizationMemberInput{UserID: adminID, Role: OrgRoleAdmin})
	require.NoError(t, err)
	assert.Equal(t, OrgRoleAdmin, adminMember.Role)

	_, err = svc.AddOrganizationMember(ctx, ownerID, orgDetail.Organization.PublicID, AddOrganizationMemberInput{UserID: adminID, Role: OrgRoleMember})
	assert.ErrorIs(t, err, ErrConflict)

	memberRec, err := svc.AddOrganizationMember(ctx, adminID, orgDetail.Organization.PublicID, AddOrganizationMemberInput{UserID: memberID, Role: OrgRoleMember})
	require.NoError(t, err)
	assert.Equal(t, int64(1), memberRec.Version)

	// T05: List org members forbidden for regular member, allowed for admin.
	_, _, err = svc.ListOrganizationMembers(ctx, memberID, orgDetail.Organization.PublicID, PageRequest{})
	assert.ErrorIs(t, err, ErrForbidden)
	members, mTotal, err := svc.ListOrganizationMembers(ctx, adminID, orgDetail.Organization.PublicID, PageRequest{})
	require.NoError(t, err)
	assert.Equal(t, int64(3), mTotal)
	assert.Len(t, members, 3)

	// T04: UpdateOrganization CAS + RBAC.
	_, err = svc.UpdateOrganization(ctx, memberID, orgDetail.Organization.PublicID, UpdateOrganizationInput{
		Name:            strPtr("Hacked"),
		ExpectedVersion: 1,
	})
	assert.ErrorIs(t, err, ErrForbidden)

	updatedOrg, err := svc.UpdateOrganization(ctx, adminID, orgDetail.Organization.PublicID, UpdateOrganizationInput{
		Name:            strPtr("Acme AI"),
		ExpectedVersion: 1,
	})
	require.NoError(t, err)
	assert.Equal(t, "Acme AI", updatedOrg.Organization.Name)
	assert.Equal(t, int64(2), updatedOrg.Organization.Version)

	_, err = svc.UpdateOrganization(ctx, adminID, orgDetail.Organization.PublicID, UpdateOrganizationInput{
		Name:            strPtr("Stale Update"),
		ExpectedVersion: 1,
	})
	assert.ErrorIs(t, err, ErrVersionConflict)

	// T07: UpdateOrganizationMember guards (cannot modify owner, cannot assign owner, cannot self-escalate, CAS).
	_, err = svc.UpdateOrganizationMember(ctx, adminID, orgDetail.Organization.PublicID, ownerID, UpdateOrganizationMemberInput{
		Role:            strPtr(OrgRoleMember),
		ExpectedVersion: 1,
	})
	assert.ErrorIs(t, err, ErrForbidden)

	_, err = svc.UpdateOrganizationMember(ctx, adminID, orgDetail.Organization.PublicID, adminID, UpdateOrganizationMemberInput{
		Role:            strPtr(OrgRoleOwner),
		ExpectedVersion: adminMember.Version,
	})
	assert.ErrorIs(t, err, ErrForbidden)

	_, err = svc.UpdateOrganizationMember(ctx, adminID, orgDetail.Organization.PublicID, adminID, UpdateOrganizationMemberInput{
		Role:            strPtr(OrgRoleMember),
		ExpectedVersion: adminMember.Version,
	})
	assert.ErrorIs(t, err, ErrForbidden)

	updatedMember, err := svc.UpdateOrganizationMember(ctx, adminID, orgDetail.Organization.PublicID, memberID, UpdateOrganizationMemberInput{
		Role:            strPtr(OrgRoleBilling),
		ExpectedVersion: memberRec.Version,
	})
	require.NoError(t, err)
	assert.Equal(t, OrgRoleBilling, updatedMember.Role)
	assert.Equal(t, int64(2), updatedMember.Version)

	_, err = svc.UpdateOrganizationMember(ctx, adminID, orgDetail.Organization.PublicID, memberID, UpdateOrganizationMemberInput{
		Role:            strPtr(OrgRoleMember),
		ExpectedVersion: 1, // stale
	})
	assert.ErrorIs(t, err, ErrVersionConflict)

	// T08: RemoveOrganizationMember forbids removing owner and cascades revocation to all project memberships in this org only.
	_, err = svc.RemoveOrganizationMember(ctx, adminID, orgDetail.Organization.PublicID, ownerID)
	assert.ErrorIs(t, err, ErrForbidden)

	proj1, err := svc.CreateProject(ctx, ownerID, orgDetail.Organization.PublicID, CreateProjectInput{Name: "Proj 1"})
	require.NoError(t, err)
	proj2, err := svc.CreateProject(ctx, ownerID, orgDetail.Organization.PublicID, CreateProjectInput{Name: "Proj 2"})
	require.NoError(t, err)
	_, err = svc.AddProjectMember(ctx, ownerID, proj1.Project.PublicID, AddProjectMemberInput{UserID: memberID, Role: ProjectRoleDeveloper})
	require.NoError(t, err)
	_, err = svc.AddProjectMember(ctx, ownerID, proj2.Project.PublicID, AddProjectMemberInput{UserID: memberID, Role: ProjectRoleViewer})
	require.NoError(t, err)

	removed, err := svc.RemoveOrganizationMember(ctx, adminID, orgDetail.Organization.PublicID, memberID)
	require.NoError(t, err)
	assert.Equal(t, StatusRevoked, removed.Status)

	// Both project memberships in orgDetail must be revoked.
	var activeInOrg int64
	require.NoError(t, db.Model(&ProjectMember{}).
		Where("organization_id = ? AND user_id = ? AND status = ?", orgDetail.Organization.ID, memberID, StatusActive).
		Count(&activeInOrg).Error)
	assert.Equal(t, int64(0), activeInOrg)

	// Project membership in orgOther must remain untouched.
	var activeInOther int64
	require.NoError(t, db.Model(&ProjectMember{}).
		Where("organization_id = ? AND user_id = ? AND status = ?", orgOther.Organization.ID, memberID, StatusActive).
		Count(&activeInOther).Error)
	assert.Equal(t, int64(1), activeInOther)

	// T09: TransferOwnership RBAC, target active check, CAS conflict, and atomic success.
	_, err = svc.TransferOwnership(ctx, adminID, orgDetail.Organization.PublicID, TransferOwnershipInput{
		TargetUserID:    adminID,
		ExpectedVersion: updatedOrg.Organization.Version,
	})
	assert.ErrorIs(t, err, ErrForbidden)

	_, err = svc.TransferOwnership(ctx, ownerID, orgDetail.Organization.PublicID, TransferOwnershipInput{
		TargetUserID:    memberID, // revoked member
		ExpectedVersion: updatedOrg.Organization.Version,
	})
	assert.ErrorIs(t, err, ErrConflict)

	_, err = svc.TransferOwnership(ctx, ownerID, orgDetail.Organization.PublicID, TransferOwnershipInput{
		TargetUserID:    adminID,
		ExpectedVersion: updatedOrg.Organization.Version - 1, // stale CAS
	})
	assert.ErrorIs(t, err, ErrVersionConflict)

	transferred, err := svc.TransferOwnership(ctx, ownerID, orgDetail.Organization.PublicID, TransferOwnershipInput{
		TargetUserID:    adminID,
		ExpectedVersion: updatedOrg.Organization.Version,
	})
	require.NoError(t, err)
	assert.Equal(t, adminID, transferred.Organization.OwnerUserID)
	assert.Equal(t, updatedOrg.Organization.Version+1, transferred.Organization.Version)
	assert.Equal(t, OrgRoleAdmin, transferred.Role)

	// Verify both member roles updated atomically.
	newOwnerRole, err := ResolveOrgRole(db, orgDetail.Organization.ID, adminID)
	require.NoError(t, err)
	assert.Equal(t, OrgRoleOwner, newOwnerRole)

	oldOwnerRole, err := ResolveOrgRole(db, orgDetail.Organization.ID, ownerID)
	require.NoError(t, err)
	assert.Equal(t, OrgRoleAdmin, oldOwnerRole)
}

func TestTenantServiceProjectFlowAndR1Isolation(t *testing.T) {
	db := setupMaaSServiceTestDB(t)
	ctx := context.Background()
	svc := NewTenantService(db)

	const (
		ownerID   = 3001
		billingID = 3002
		memberID  = 3003
		projAdmID = 3004
		outsider  = 4001
	)

	org, err := svc.CreateOrganization(ctx, ownerID, CreateOrganizationInput{Name: "Tenant Org"})
	require.NoError(t, err)
	_, err = svc.AddOrganizationMember(ctx, ownerID, org.Organization.PublicID, AddOrganizationMemberInput{UserID: billingID, Role: OrgRoleBilling})
	require.NoError(t, err)
	_, err = svc.AddOrganizationMember(ctx, ownerID, org.Organization.PublicID, AddOrganizationMemberInput{UserID: memberID, Role: OrgRoleMember})
	require.NoError(t, err)
	_, err = svc.AddOrganizationMember(ctx, ownerID, org.Organization.PublicID, AddOrganizationMemberInput{UserID: projAdmID, Role: OrgRoleMember})
	require.NoError(t, err)

	// T11: Member/billing cannot create projects; owner creates 2 projects and becomes project admin.
	_, err = svc.CreateProject(ctx, memberID, org.Organization.PublicID, CreateProjectInput{Name: "Denied"})
	assert.ErrorIs(t, err, ErrForbidden)

	p1, err := svc.CreateProject(ctx, ownerID, org.Organization.PublicID, CreateProjectInput{
		Name:         "Project One",
		BudgetConfig: `{"monthly_limit_usd": 500}`,
	})
	require.NoError(t, err)
	assert.Equal(t, ProjectRoleAdmin, p1.ProjectRole)

	p2, err := svc.CreateProject(ctx, ownerID, org.Organization.PublicID, CreateProjectInput{Name: "Project Two"})
	require.NoError(t, err)

	// T10: Billing has no default project access -> empty list.
	billingProjects, bTotal, err := svc.ListProjects(ctx, billingID, org.Organization.PublicID, PageRequest{})
	require.NoError(t, err)
	assert.Equal(t, int64(0), bTotal)
	assert.Empty(t, billingProjects)

	// T15: Adding a non-org user to a project fails; adding org members succeeds.
	_, err = svc.AddProjectMember(ctx, ownerID, p1.Project.PublicID, AddProjectMemberInput{UserID: outsider, Role: ProjectRoleDeveloper})
	assert.ErrorIs(t, err, ErrInvalidInput)

	_, err = svc.AddProjectMember(ctx, ownerID, p1.Project.PublicID, AddProjectMemberInput{UserID: projAdmID, Role: ProjectRoleAdmin})
	require.NoError(t, err)
	pm1, err := svc.AddProjectMember(ctx, projAdmID, p1.Project.PublicID, AddProjectMemberInput{UserID: memberID, Role: ProjectRoleViewer})
	require.NoError(t, err)
	_, err = svc.AddProjectMember(ctx, ownerID, p2.Project.PublicID, AddProjectMemberInput{UserID: memberID, Role: ProjectRoleDeveloper})
	require.NoError(t, err)

	// T10: Member sees both assigned projects; projAdm sees only p1.
	projAdmProjects, paTotal, err := svc.ListProjects(ctx, projAdmID, org.Organization.PublicID, PageRequest{})
	require.NoError(t, err)
	assert.Equal(t, int64(1), paTotal)
	require.Len(t, projAdmProjects, 1)
	assert.Equal(t, p1.Project.PublicID, projAdmProjects[0].Project.PublicID)

	// R1 (T12/T13): Cross-tenant outsider gets 404; viewer gets 403 on write; project admin updates with CAS.
	_, err = svc.GetProject(ctx, outsider, p1.Project.PublicID)
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = svc.GetProject(ctx, billingID, p1.Project.PublicID)
	assert.ErrorIs(t, err, ErrNotFound)

	_, err = svc.UpdateProject(ctx, memberID, p1.Project.PublicID, UpdateProjectInput{
		Name:            strPtr("Viewer Attempt"),
		ExpectedVersion: p1.Project.Version,
	})
	assert.ErrorIs(t, err, ErrForbidden)

	updatedP1, err := svc.UpdateProject(ctx, projAdmID, p1.Project.PublicID, UpdateProjectInput{
		Name:            strPtr("Project One Renamed"),
		ExpectedVersion: p1.Project.Version,
	})
	require.NoError(t, err)
	assert.Equal(t, "Project One Renamed", updatedP1.Project.Name)
	assert.Equal(t, int64(2), updatedP1.Project.Version)

	_, err = svc.UpdateProject(ctx, projAdmID, p1.Project.PublicID, UpdateProjectInput{
		Name:            strPtr("Stale"),
		ExpectedVersion: 1,
	})
	assert.ErrorIs(t, err, ErrVersionConflict)

	// T14/T16: UpdateProjectMember CAS does not alter org role.
	_, _, err = svc.ListProjectMembers(ctx, memberID, p1.Project.PublicID, PageRequest{})
	assert.ErrorIs(t, err, ErrForbidden)

	pMembers, pmTotal, err := svc.ListProjectMembers(ctx, projAdmID, p1.Project.PublicID, PageRequest{})
	require.NoError(t, err)
	assert.Equal(t, int64(3), pmTotal)
	assert.Len(t, pMembers, 3)

	updatedPM, err := svc.UpdateProjectMember(ctx, projAdmID, p1.Project.PublicID, memberID, UpdateProjectMemberInput{
		Role:            strPtr(ProjectRoleDeveloper),
		ExpectedVersion: pm1.Version,
	})
	require.NoError(t, err)
	assert.Equal(t, ProjectRoleDeveloper, updatedPM.Role)
	assert.Equal(t, int64(2), updatedPM.Version)

	orgRoleAfter, err := ResolveOrgRole(db, org.Organization.ID, memberID)
	require.NoError(t, err)
	assert.Equal(t, OrgRoleMember, orgRoleAfter)

	// T17: RemoveProjectMember from p1 does not affect p2 or org owner's management capability.
	removedPM, err := svc.RemoveProjectMember(ctx, projAdmID, p1.Project.PublicID, memberID)
	require.NoError(t, err)
	assert.Equal(t, StatusRevoked, removedPM.Status)

	_, err = svc.GetProject(ctx, memberID, p1.Project.PublicID)
	assert.ErrorIs(t, err, ErrNotFound)

	stillP2, err := svc.GetProject(ctx, memberID, p2.Project.PublicID)
	require.NoError(t, err)
	assert.Equal(t, ProjectRoleDeveloper, stillP2.ProjectRole)

	// Removing owner's explicit project membership still leaves org owner able to manage p1.
	_, err = svc.RemoveProjectMember(ctx, ownerID, p1.Project.PublicID, ownerID)
	require.NoError(t, err)
	ownerStillCanView, err := svc.GetProject(ctx, ownerID, p1.Project.PublicID)
	require.NoError(t, err)
	assert.True(t, ownerStillCanView.Permissions.CanManage)
}

func TestKeyServiceLifecycleAndRealtimeAuth(t *testing.T) {
	db := setupMaaSServiceTestDB(t)
	ctx := context.Background()

	var fakeNow int64 = 1_750_000_000
	tenantSvc := NewTenantService(db)
	tenantSvc.now = func() int64 { return fakeNow }
	keySvc := NewKeyService(db)
	keySvc.now = func() int64 { return fakeNow }

	const (
		ownerID  = 5001
		viewerID = 5002
		outsider = 6001
	)

	org, err := tenantSvc.CreateOrganization(ctx, ownerID, CreateOrganizationInput{Name: "Key Org"})
	require.NoError(t, err)
	_, err = tenantSvc.AddOrganizationMember(ctx, ownerID, org.Organization.PublicID, AddOrganizationMemberInput{UserID: viewerID, Role: OrgRoleMember})
	require.NoError(t, err)

	projA, err := tenantSvc.CreateProject(ctx, ownerID, org.Organization.PublicID, CreateProjectInput{Name: "Key Project A"})
	require.NoError(t, err)
	projB, err := tenantSvc.CreateProject(ctx, ownerID, org.Organization.PublicID, CreateProjectInput{Name: "Key Project B"})
	require.NoError(t, err)
	_, err = tenantSvc.AddProjectMember(ctx, ownerID, projA.Project.PublicID, AddProjectMemberInput{UserID: viewerID, Role: ProjectRoleViewer})
	require.NoError(t, err)

	// Seed a catalog model and an active project policy WITHOUT any CapabilityVerification rows
	// (valid declarations must succeed even with no trusted evidence).
	prodPubID, err := NewPublicID(PrefixModelProduct)
	require.NoError(t, err)
	prod := ModelProduct{
		PublicID:     prodPubID,
		ProductKey:   "acme-chat",
		Name:         "Acme Chat",
		DeveloperKey: "acme",
		CreatedAt:    fakeNow,
		UpdatedAt:    fakeNow,
	}
	require.NoError(t, db.Create(&prod).Error)

	mdlPubID, err := NewPublicID(PrefixCatalogModel)
	require.NoError(t, err)
	model := CatalogModel{
		PublicID:      mdlPubID,
		PublicModelID: "acme-chat-v1",
		ModelKeyHash:  SHA256Hex("acme-chat-v1"),
		ProductID:     prod.ID,
		Visibility:    VisibilityPublic,
		Status:        CatalogStatusActive,
		CreatedAt:     fakeNow,
		UpdatedAt:     fakeNow,
	}
	require.NoError(t, db.Create(&model).Error)

	chatDefault := OperationScenario{Operation: OperationChat, Scenario: DefaultScenario}
	videoT2V := OperationScenario{Operation: OperationVideoGenerate, Scenario: "text_to_video"}
	videoI2V := OperationScenario{Operation: OperationVideoGenerate, Scenario: "image_to_video"}

	policy := ProjectModelPolicy{
		OrganizationID: org.Organization.ID,
		ProjectID:      projA.Project.ID,
		CatalogModelID: model.ID,
		Status:         PolicyStatusActive,
		CreatedAt:      fakeNow,
		UpdatedAt:      fakeNow,
	}
	require.NoError(t, policy.SetOperationScenarios([]OperationScenario{chatDefault, videoT2V}))
	require.NoError(t, db.Create(&policy).Error)

	// R1: Outsider gets 404, project viewer gets 403.
	_, err = keySvc.CreateProjectKey(ctx, outsider, projA.Project.PublicID, CreateProjectKeyInput{Name: "Denied"})
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = keySvc.CreateProjectKey(ctx, viewerID, projA.Project.PublicID, CreateProjectKeyInput{Name: "Denied"})
	assert.ErrorIs(t, err, ErrForbidden)

	// Out-of-policy scope must be rejected (videoI2V is not in project policy).
	_, err = keySvc.CreateProjectKey(ctx, ownerID, projA.Project.PublicID, CreateProjectKeyInput{
		Name: "Out of bounds",
		Scopes: []KeyModelScope{
			{ModelID: model.PublicID, OperationScenarios: []OperationScenario{videoI2V}},
		},
	})
	assert.ErrorIs(t, err, ErrInvalidInput)

	// K02: Create default 90-day key with valid subset scope (no trusted evidence required).
	res90d, err := keySvc.CreateProjectKey(ctx, ownerID, projA.Project.PublicID, CreateProjectKeyInput{
		Name: "default-90d",
		Scopes: []KeyModelScope{
			{ModelID: model.PublicID, OperationScenarios: []OperationScenario{chatDefault}},
		},
	})
	require.NoError(t, err)
	assert.True(t, IsWellFormedProjectKey(res90d.RawKey))
	assert.Equal(t, DefaultProjectKeyExpiresAt(fakeNow), res90d.Key.ExpiresAt)
	assert.Equal(t, ProjectKeyStatusActive, res90d.Key.Status)
	assert.Equal(t, int64(1), res90d.Key.Version)
	assert.Equal(t, res90d.RawKey[:ProjectKeyDisplayPrefixLen], res90d.Key.KeyPrefix)

	// K02: Create never-expiring key (expires_at = 0).
	resNever, err := keySvc.CreateProjectKey(ctx, ownerID, projA.Project.PublicID, CreateProjectKeyInput{
		Name:      "never-expires",
		ExpiresAt: int64Ptr(0),
		Scopes: []KeyModelScope{
			{ModelID: model.PublicID, OperationScenarios: []OperationScenario{chatDefault, videoT2V}},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, int64(0), resNever.Key.ExpiresAt)

	// K01 & K03: List & Get return masked metadata only (never raw key or key_hash); cross-project returns 404.
	views, total, err := keySvc.ListProjectKeys(ctx, ownerID, projA.Project.PublicID, PageRequest{})
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	require.Len(t, views, 2)

	encodedViews, err := common.Marshal(views)
	require.NoError(t, err)
	assert.NotContains(t, string(encodedViews), res90d.RawKey)
	assert.NotContains(t, string(encodedViews), SHA256Hex(res90d.RawKey))
	assert.NotContains(t, string(encodedViews), "key_hash")

	gotKey, err := keySvc.GetProjectKey(ctx, ownerID, projA.Project.PublicID, res90d.Key.PublicID)
	require.NoError(t, err)
	assert.Equal(t, res90d.Key.PublicID, gotKey.PublicID)

	_, err = keySvc.GetProjectKey(ctx, ownerID, projB.Project.PublicID, res90d.Key.PublicID)
	assert.ErrorIs(t, err, ErrNotFound)

	// K04: UpdateProjectKey with CAS and scope subset re-validation.
	badScopes := []KeyModelScope{{ModelID: model.PublicID, OperationScenarios: []OperationScenario{videoI2V}}}
	_, err = keySvc.UpdateProjectKey(ctx, ownerID, projA.Project.PublicID, res90d.Key.PublicID, UpdateProjectKeyInput{
		Scopes:          &badScopes,
		ExpectedVersion: 1,
	})
	assert.ErrorIs(t, err, ErrInvalidInput)

	goodScopes := []KeyModelScope{{ModelID: model.PublicID, OperationScenarios: []OperationScenario{videoT2V}}}
	updatedKey, err := keySvc.UpdateProjectKey(ctx, ownerID, projA.Project.PublicID, res90d.Key.PublicID, UpdateProjectKeyInput{
		Name:            strPtr("renamed-90d"),
		Scopes:          &goodScopes,
		ExpectedVersion: 1,
	})
	require.NoError(t, err)
	assert.Equal(t, "renamed-90d", updatedKey.Name)
	assert.Equal(t, int64(2), updatedKey.Version)
	require.Len(t, updatedKey.Scopes, 1)
	assert.Equal(t, []OperationScenario{videoT2V}, updatedKey.Scopes[0].OperationScenarios)

	_, err = keySvc.UpdateProjectKey(ctx, ownerID, projA.Project.PublicID, res90d.Key.PublicID, UpdateProjectKeyInput{
		Name:            strPtr("stale"),
		ExpectedVersion: 1,
	})
	assert.ErrorIs(t, err, ErrVersionConflict)

	// Authoritative primary-DB AuthenticateProjectKey checks.
	principal, err := keySvc.AuthenticateProjectKey(ctx, res90d.RawKey)
	require.NoError(t, err)
	assert.True(t, principal.IsProjectKey())
	assert.Equal(t, org.Organization.ID, principal.OrganizationID)
	assert.Equal(t, projA.Project.ID, principal.ProjectID)
	sc, ok := principal.ScopesForModel(model.PublicID)
	require.True(t, ok)
	assert.Equal(t, []OperationScenario{videoT2V}, sc)

	// Malformed or unknown keys rejected.
	_, err = keySvc.AuthenticateProjectKey(ctx, "sk-legacy-12345")
	assert.ErrorIs(t, err, ErrUnauthorized)
	_, err = keySvc.AuthenticateProjectKey(ctx, "sk-maas_"+stringsRepeatHex('a', 64))
	assert.ErrorIs(t, err, ErrUnauthorized)

	// Expiry check: advance clock past 90d -> res90d expires, resNever (expires_at=0) still authenticates!
	fakeNow += DefaultProjectKeyTTLSeconds
	_, err = keySvc.AuthenticateProjectKey(ctx, res90d.RawKey)
	assert.ErrorIs(t, err, ErrKeyExpired)

	neverPrincipal, err := keySvc.AuthenticateProjectKey(ctx, resNever.RawKey)
	require.NoError(t, err)
	assert.Equal(t, projA.Project.ID, neverPrincipal.ProjectID)

	// Disabling organization immediately blocks AuthenticateProjectKey.
	disabledOrg, err := tenantSvc.UpdateOrganization(ctx, ownerID, org.Organization.PublicID, UpdateOrganizationInput{
		Status:          strPtr(StatusDisabled),
		ExpectedVersion: org.Organization.Version,
	})
	require.NoError(t, err)
	_, err = keySvc.AuthenticateProjectKey(ctx, resNever.RawKey)
	assert.ErrorIs(t, err, ErrUnauthorized)

	// Re-enable organization -> key authenticates again.
	_, err = tenantSvc.UpdateOrganization(ctx, ownerID, org.Organization.PublicID, UpdateOrganizationInput{
		Status:          strPtr(StatusActive),
		ExpectedVersion: disabledOrg.Organization.Version,
	})
	require.NoError(t, err)
	_, err = keySvc.AuthenticateProjectKey(ctx, resNever.RawKey)
	require.NoError(t, err)

	// K05: Immediate revocation (no MFA barrier) with CAS; AuthenticateProjectKey immediately rejects with ErrKeyRevoked.
	_, err = keySvc.RevokeProjectKey(ctx, ownerID, projA.Project.PublicID, resNever.Key.PublicID, 999)
	assert.ErrorIs(t, err, ErrVersionConflict)

	revoked, err := keySvc.RevokeProjectKey(ctx, ownerID, projA.Project.PublicID, resNever.Key.PublicID, resNever.Key.Version)
	require.NoError(t, err)
	assert.Equal(t, ProjectKeyStatusRevoked, revoked.Status)
	assert.Equal(t, resNever.Key.Version+1, revoked.Version)

	_, err = keySvc.AuthenticateProjectKey(ctx, resNever.RawKey)
	assert.ErrorIs(t, err, ErrKeyRevoked)

	// Revoked key cannot be updated or revoked again.
	_, err = keySvc.UpdateProjectKey(ctx, ownerID, projA.Project.PublicID, resNever.Key.PublicID, UpdateProjectKeyInput{
		Name:            strPtr("post-revoke"),
		ExpectedVersion: revoked.Version,
	})
	assert.ErrorIs(t, err, ErrConflict)

	_, err = keySvc.RevokeProjectKey(ctx, ownerID, projA.Project.PublicID, resNever.Key.PublicID, revoked.Version)
	assert.ErrorIs(t, err, ErrConflict)
}

func TestTenantAndKeyWriteProtectionAndPaginationRegression(t *testing.T) {
	db := setupMaaSServiceTestDB(t)
	ctx := context.Background()
	tenantSvc := NewTenantService(db)
	keySvc := NewKeyService(db)

	const (
		ownerID  = 7001
		adminID  = 7002
		memberID = 7003
	)

	org, err := tenantSvc.CreateOrganization(ctx, ownerID, CreateOrganizationInput{Name: "Guard Org"})
	require.NoError(t, err)
	_, err = tenantSvc.AddOrganizationMember(ctx, ownerID, org.Organization.PublicID, AddOrganizationMemberInput{UserID: adminID, Role: OrgRoleAdmin})
	require.NoError(t, err)
	proj, err := tenantSvc.CreateProject(ctx, ownerID, org.Organization.PublicID, CreateProjectInput{Name: "Guard Proj"})
	require.NoError(t, err)
	createdKey, err := keySvc.CreateProjectKey(ctx, ownerID, proj.Project.PublicID, CreateProjectKeyInput{Name: "guard-key"})
	require.NoError(t, err)

	// ListProjects admin branch with offset >= total must return empty list without empty IN query error.
	emptyPage, total, err := tenantSvc.ListProjects(ctx, ownerID, org.Organization.PublicID, PageRequest{Page: 5, Size: 10})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	assert.Empty(t, emptyPage)

	// Disable project -> AddProjectMember and UpdateProjectKey must be rejected with ErrConflict.
	disabledProj, err := tenantSvc.UpdateProject(ctx, ownerID, proj.Project.PublicID, UpdateProjectInput{
		Status:          strPtr(StatusDisabled),
		ExpectedVersion: proj.Project.Version,
	})
	require.NoError(t, err)

	_, err = tenantSvc.AddProjectMember(ctx, ownerID, proj.Project.PublicID, AddProjectMemberInput{UserID: adminID, Role: ProjectRoleDeveloper})
	assert.ErrorIs(t, err, ErrConflict)

	_, err = keySvc.UpdateProjectKey(ctx, ownerID, proj.Project.PublicID, createdKey.Key.PublicID, UpdateProjectKeyInput{
		Name:            strPtr("should-fail"),
		ExpectedVersion: createdKey.Key.Version,
	})
	assert.ErrorIs(t, err, ErrConflict)

	// Re-enable project, then disable organization -> CreateProject, AddOrganizationMember, AddProjectMember, UpdateProjectKey, TransferOwnership all fail with ErrConflict.
	_, err = tenantSvc.UpdateProject(ctx, ownerID, proj.Project.PublicID, UpdateProjectInput{
		Status:          strPtr(StatusActive),
		ExpectedVersion: disabledProj.Project.Version,
	})
	require.NoError(t, err)

	disabledOrg, err := tenantSvc.UpdateOrganization(ctx, ownerID, org.Organization.PublicID, UpdateOrganizationInput{
		Status:          strPtr(StatusDisabled),
		ExpectedVersion: org.Organization.Version,
	})
	require.NoError(t, err)

	_, err = tenantSvc.CreateProject(ctx, ownerID, org.Organization.PublicID, CreateProjectInput{Name: "Blocked Proj"})
	assert.ErrorIs(t, err, ErrConflict)

	_, err = tenantSvc.AddOrganizationMember(ctx, ownerID, org.Organization.PublicID, AddOrganizationMemberInput{UserID: memberID, Role: OrgRoleMember})
	assert.ErrorIs(t, err, ErrConflict)

	_, err = tenantSvc.AddProjectMember(ctx, ownerID, proj.Project.PublicID, AddProjectMemberInput{UserID: adminID, Role: ProjectRoleDeveloper})
	assert.ErrorIs(t, err, ErrConflict)

	_, err = keySvc.UpdateProjectKey(ctx, ownerID, proj.Project.PublicID, createdKey.Key.PublicID, UpdateProjectKeyInput{
		Name:            strPtr("blocked-key-update"),
		ExpectedVersion: createdKey.Key.Version,
	})
	assert.ErrorIs(t, err, ErrConflict)

	_, err = tenantSvc.TransferOwnership(ctx, ownerID, org.Organization.PublicID, TransferOwnershipInput{
		TargetUserID:    adminID,
		ExpectedVersion: disabledOrg.Organization.Version,
	})
	assert.ErrorIs(t, err, ErrConflict)

	// Re-enable org and verify TransferOwnership succeeds and bumps both member versions.
	activeOrg, err := tenantSvc.UpdateOrganization(ctx, ownerID, org.Organization.PublicID, UpdateOrganizationInput{
		Status:          strPtr(StatusActive),
		ExpectedVersion: disabledOrg.Organization.Version,
	})
	require.NoError(t, err)

	transferred, err := tenantSvc.TransferOwnership(ctx, ownerID, org.Organization.PublicID, TransferOwnershipInput{
		TargetUserID:    adminID,
		ExpectedVersion: activeOrg.Organization.Version,
	})
	require.NoError(t, err)
	assert.Equal(t, adminID, transferred.Organization.OwnerUserID)

	var newOwnerMember OrganizationMember
	require.NoError(t, db.Where("organization_id = ? AND user_id = ?", org.Organization.ID, adminID).First(&newOwnerMember).Error)
	assert.Equal(t, OrgRoleOwner, newOwnerMember.Role)
	assert.Equal(t, int64(2), newOwnerMember.Version)
}

func stringsRepeatHex(ch byte, n int) string {
	buf := make([]byte, n)
	for i := range n {
		buf[i] = ch
	}
	return string(buf)
}

func TestLockForUpdateAndMemberReactivationGuards(t *testing.T) {
	db := setupMaaSServiceTestDB(t)
	ctx := context.Background()
	tenantSvc := NewTenantService(db)

	assert.Nil(t, lockForUpdate(nil))
	assert.NotNil(t, lockForUpdate(db))

	const (
		ownerID  = 701
		memberID = 702
	)

	org, err := tenantSvc.CreateOrganization(ctx, ownerID, CreateOrganizationInput{Name: "Lock Guard Org"})
	require.NoError(t, err)

	orgMember, err := tenantSvc.AddOrganizationMember(ctx, ownerID, org.Organization.PublicID, AddOrganizationMemberInput{
		UserID: memberID,
		Role:   OrgRoleMember,
	})
	require.NoError(t, err)

	proj, err := tenantSvc.CreateProject(ctx, ownerID, org.Organization.PublicID, CreateProjectInput{Name: "Lock Guard Proj"})
	require.NoError(t, err)

	projMember, err := tenantSvc.AddProjectMember(ctx, ownerID, proj.Project.PublicID, AddProjectMemberInput{
		UserID: memberID,
		Role:   ProjectRoleDeveloper,
	})
	require.NoError(t, err)

	// Revoke organization member (cascades to project member).
	revokedOrgMember, err := tenantSvc.RemoveOrganizationMember(ctx, ownerID, org.Organization.PublicID, memberID)
	require.NoError(t, err)
	assert.Equal(t, StatusRevoked, revokedOrgMember.Status)
	assert.Greater(t, revokedOrgMember.Version, orgMember.Version)

	var reloadedProjMember ProjectMember
	require.NoError(t, db.Where("id = ?", projMember.ID).First(&reloadedProjMember).Error)
	assert.Equal(t, StatusRevoked, reloadedProjMember.Status)

	// Disabled organization blocks reactivating an organization member via UpdateOrganizationMember.
	disabledOrg, err := tenantSvc.UpdateOrganization(ctx, ownerID, org.Organization.PublicID, UpdateOrganizationInput{
		Status:          strPtr(StatusDisabled),
		ExpectedVersion: org.Organization.Version,
	})
	require.NoError(t, err)

	_, err = tenantSvc.UpdateOrganizationMember(ctx, ownerID, org.Organization.PublicID, memberID, UpdateOrganizationMemberInput{
		Status:          strPtr(StatusActive),
		ExpectedVersion: revokedOrgMember.Version,
	})
	assert.ErrorIs(t, err, ErrConflict)

	// Re-enable organization -> reactivating organization member succeeds.
	activeOrg, err := tenantSvc.UpdateOrganization(ctx, ownerID, org.Organization.PublicID, UpdateOrganizationInput{
		Status:          strPtr(StatusActive),
		ExpectedVersion: disabledOrg.Organization.Version,
	})
	require.NoError(t, err)

	reactivatedOrgMember, err := tenantSvc.UpdateOrganizationMember(ctx, ownerID, org.Organization.PublicID, memberID, UpdateOrganizationMemberInput{
		Status:          strPtr(StatusActive),
		ExpectedVersion: revokedOrgMember.Version,
	})
	require.NoError(t, err)
	assert.Equal(t, StatusActive, reactivatedOrgMember.Status)

	// Disabled project blocks reactivating a project member via UpdateProjectMember.
	disabledProj, err := tenantSvc.UpdateProject(ctx, ownerID, proj.Project.PublicID, UpdateProjectInput{
		Status:          strPtr(StatusDisabled),
		ExpectedVersion: proj.Project.Version,
	})
	require.NoError(t, err)

	_, err = tenantSvc.UpdateProjectMember(ctx, ownerID, proj.Project.PublicID, memberID, UpdateProjectMemberInput{
		Status:          strPtr(StatusActive),
		ExpectedVersion: reloadedProjMember.Version,
	})
	assert.ErrorIs(t, err, ErrConflict)

	// Re-enable project, then disable organization -> reactivating project member is still blocked.
	_, err = tenantSvc.UpdateProject(ctx, ownerID, proj.Project.PublicID, UpdateProjectInput{
		Status:          strPtr(StatusActive),
		ExpectedVersion: disabledProj.Project.Version,
	})
	require.NoError(t, err)

	disabledOrgAgain, err := tenantSvc.UpdateOrganization(ctx, ownerID, org.Organization.PublicID, UpdateOrganizationInput{
		Status:          strPtr(StatusDisabled),
		ExpectedVersion: activeOrg.Organization.Version,
	})
	require.NoError(t, err)

	_, err = tenantSvc.UpdateProjectMember(ctx, ownerID, proj.Project.PublicID, memberID, UpdateProjectMemberInput{
		Status:          strPtr(StatusActive),
		ExpectedVersion: reloadedProjMember.Version,
	})
	assert.ErrorIs(t, err, ErrConflict)

	// Re-enable organization -> reactivating project member succeeds.
	_, err = tenantSvc.UpdateOrganization(ctx, ownerID, org.Organization.PublicID, UpdateOrganizationInput{
		Status:          strPtr(StatusActive),
		ExpectedVersion: disabledOrgAgain.Organization.Version,
	})
	require.NoError(t, err)

	reactivatedProjMember, err := tenantSvc.UpdateProjectMember(ctx, ownerID, proj.Project.PublicID, memberID, UpdateProjectMemberInput{
		Status:          strPtr(StatusActive),
		ExpectedVersion: reloadedProjMember.Version,
	})
	require.NoError(t, err)
	assert.Equal(t, StatusActive, reactivatedProjMember.Status)
}
