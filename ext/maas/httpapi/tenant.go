package httpapi

import (
	"fmt"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/maas"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

type tenantHandler struct {
	svc *maas.TenantService
}

func newTenantHandler(svc *maas.TenantService) *tenantHandler {
	return &tenantHandler{svc: svc}
}

// orgSummary flattens OrganizationDetail to match the frontend MaaSOrganization contract
// for list/create/update/transfer responses while preserving role and permissions.
type orgSummary struct {
	maas.Organization
	Role        string              `json:"role"`
	Permissions maas.OrgPermissions `json:"permissions"`
}

func toOrgSummary(detail maas.OrganizationDetail) orgSummary {
	return orgSummary{
		Organization: detail.Organization,
		Role:         detail.Role,
		Permissions:  detail.Permissions,
	}
}

// projectSummary flattens ProjectDetail to match the frontend MaaSProject contract
// for list/create/update responses while preserving org public ID, role, and permissions.
type projectSummary struct {
	maas.Project
	OrganizationPublicID string                  `json:"organization_public_id,omitempty"`
	OrgRole              string                  `json:"org_role,omitempty"`
	Role                 string                  `json:"role,omitempty"`
	Permissions          maas.ProjectPermissions `json:"permissions"`
}

func toProjectSummary(detail maas.ProjectDetail) projectSummary {
	return projectSummary{
		Project:              detail.Project,
		OrganizationPublicID: detail.Organization.PublicID,
		OrgRole:              detail.OrgRole,
		Role:                 detail.ProjectRole,
		Permissions:          detail.Permissions,
	}
}

// T01: GET /api/maas/v1/organizations
func (h *tenantHandler) listOrganizations(c *gin.Context) {
	pageReq, err := parsePageQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	page, size, _ := maas.NormalizePage(pageReq)
	items, total, err := h.svc.ListOrganizations(c.Request.Context(), actorUserIDFromContext(c), pageReq)
	if err != nil {
		writeError(c, err)
		return
	}
	out := make([]orgSummary, len(items))
	for i, item := range items {
		out[i] = toOrgSummary(item)
	}
	writeSuccess(c, http.StatusOK, PageResponse[orgSummary]{
		Items: out,
		Total: total,
		Page:  page,
		Size:  size,
	})
}

// T02: POST /api/maas/v1/organizations
func (h *tenantHandler) createOrganization(c *gin.Context) {
	var input maas.CreateOrganizationInput
	if err := decodeJSONBody(c, &input); err != nil {
		writeError(c, err)
		return
	}
	detail, err := h.svc.CreateOrganization(c.Request.Context(), actorUserIDFromContext(c), input)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusCreated, toOrgSummary(*detail))
}

// T03: GET /api/maas/v1/organizations/:org
func (h *tenantHandler) getOrganization(c *gin.Context) {
	detail, err := h.svc.GetOrganization(c.Request.Context(), actorUserIDFromContext(c), c.Param("org"))
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, detail)
}

// T04: PATCH /api/maas/v1/organizations/:org
func (h *tenantHandler) updateOrganization(c *gin.Context) {
	var input maas.UpdateOrganizationInput
	if err := decodeJSONBody(c, &input); err != nil {
		writeError(c, err)
		return
	}
	detail, err := h.svc.UpdateOrganization(c.Request.Context(), actorUserIDFromContext(c), c.Param("org"), input)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, toOrgSummary(*detail))
}

// T05: GET /api/maas/v1/organizations/:org/members
func (h *tenantHandler) listOrganizationMembers(c *gin.Context) {
	pageReq, err := parsePageQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	page, size, _ := maas.NormalizePage(pageReq)
	items, total, err := h.svc.ListOrganizationMembers(c.Request.Context(), actorUserIDFromContext(c), c.Param("org"), pageReq)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, PageResponse[maas.OrganizationMember]{
		Items: items,
		Total: total,
		Page:  page,
		Size:  size,
	})
}

// T06: POST /api/maas/v1/organizations/:org/members
func (h *tenantHandler) addOrganizationMember(c *gin.Context) {
	var input maas.AddOrganizationMemberInput
	if err := decodeJSONBody(c, &input); err != nil {
		writeError(c, err)
		return
	}
	member, err := h.svc.AddOrganizationMember(c.Request.Context(), actorUserIDFromContext(c), c.Param("org"), input)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusCreated, member)
}

// T07: PATCH /api/maas/v1/organizations/:org/members/:user
func (h *tenantHandler) updateOrganizationMember(c *gin.Context) {
	targetUserID, err := parsePositiveIntParam(c, "user")
	if err != nil {
		writeError(c, err)
		return
	}
	var input maas.UpdateOrganizationMemberInput
	if err := decodeJSONBody(c, &input); err != nil {
		writeError(c, err)
		return
	}
	member, err := h.svc.UpdateOrganizationMember(c.Request.Context(), actorUserIDFromContext(c), c.Param("org"), targetUserID, input)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, member)
}

// T08: DELETE /api/maas/v1/organizations/:org/members/:user
func (h *tenantHandler) removeOrganizationMember(c *gin.Context) {
	targetUserID, err := parsePositiveIntParam(c, "user")
	if err != nil {
		writeError(c, err)
		return
	}
	member, err := h.svc.RemoveOrganizationMember(c.Request.Context(), actorUserIDFromContext(c), c.Param("org"), targetUserID)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, member)
}

// T09: POST /api/maas/v1/organizations/:org/transfer-ownership
func (h *tenantHandler) transferOwnership(c *gin.Context) {
	orgPublicID := c.Param("org")
	var input maas.TransferOwnershipInput
	if err := decodeJSONBody(c, &input); err != nil {
		writeError(c, err)
		return
	}
	if input.TargetUserID <= 0 || input.ExpectedVersion <= 0 {
		writeError(c, maas.ErrInvalidInput)
		return
	}

	actorUserID := actorUserIDFromContext(c)
	orgDetail, err := h.svc.GetOrganization(c.Request.Context(), actorUserID, orgPublicID)
	if err != nil {
		writeError(c, err)
		return
	}
	if !maas.CanTransferOwnership(orgDetail.Role) || orgDetail.Organization.OwnerUserID != actorUserID {
		writeError(c, maas.ErrForbidden)
		return
	}
	if orgDetail.Organization.Status != maas.StatusActive {
		writeError(c, fmt.Errorf("%w: organization must be active to transfer ownership", maas.ErrConflict))
		return
	}
	if input.TargetUserID == actorUserID {
		writeError(c, fmt.Errorf("%w: cannot transfer ownership to yourself", maas.ErrInvalidInput))
		return
	}
	if orgDetail.Organization.Version != input.ExpectedVersion {
		writeError(c, maas.ErrVersionConflict)
		return
	}
	if err := h.svc.VerifyActiveOrganizationMember(c.Request.Context(), orgDetail.Organization.ID, input.TargetUserID); err != nil {
		writeError(c, err)
		return
	}

	proofCtx, err := common.Marshal(service.MaaSOrgTransferOwnershipContext{
		OrganizationID: orgPublicID,
		TargetUserID:   input.TargetUserID,
	})
	if err != nil {
		writeError(c, maas.ErrInvalidInput)
		return
	}
	if middleware.RequireSecurityProof(c, service.VerificationOperation{
		Scope:   service.VerificationScopeMaaSOrgTransferOwnership,
		Context: proofCtx,
	}) == nil {
		return
	}

	detail, err := h.svc.TransferOwnership(c.Request.Context(), actorUserID, orgPublicID, input)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, toOrgSummary(*detail))
}

// T10: GET /api/maas/v1/organizations/:org/projects
func (h *tenantHandler) listProjects(c *gin.Context) {
	pageReq, err := parsePageQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	page, size, _ := maas.NormalizePage(pageReq)
	items, total, err := h.svc.ListProjects(c.Request.Context(), actorUserIDFromContext(c), c.Param("org"), pageReq)
	if err != nil {
		writeError(c, err)
		return
	}
	out := make([]projectSummary, len(items))
	for i, item := range items {
		out[i] = toProjectSummary(item)
	}
	writeSuccess(c, http.StatusOK, PageResponse[projectSummary]{
		Items: out,
		Total: total,
		Page:  page,
		Size:  size,
	})
}

// T11: POST /api/maas/v1/organizations/:org/projects
func (h *tenantHandler) createProject(c *gin.Context) {
	var input maas.CreateProjectInput
	if err := decodeJSONBody(c, &input); err != nil {
		writeError(c, err)
		return
	}
	detail, err := h.svc.CreateProject(c.Request.Context(), actorUserIDFromContext(c), c.Param("org"), input)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusCreated, toProjectSummary(*detail))
}

// T12: GET /api/maas/v1/projects/:project
func (h *tenantHandler) getProject(c *gin.Context) {
	detail, err := h.svc.GetProject(c.Request.Context(), actorUserIDFromContext(c), c.Param("project"))
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, detail)
}

// T13: PATCH /api/maas/v1/projects/:project
func (h *tenantHandler) updateProject(c *gin.Context) {
	var input maas.UpdateProjectInput
	if err := decodeJSONBody(c, &input); err != nil {
		writeError(c, err)
		return
	}
	detail, err := h.svc.UpdateProject(c.Request.Context(), actorUserIDFromContext(c), c.Param("project"), input)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, toProjectSummary(*detail))
}

// T14: GET /api/maas/v1/projects/:project/members
func (h *tenantHandler) listProjectMembers(c *gin.Context) {
	pageReq, err := parsePageQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	page, size, _ := maas.NormalizePage(pageReq)
	items, total, err := h.svc.ListProjectMembers(c.Request.Context(), actorUserIDFromContext(c), c.Param("project"), pageReq)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, PageResponse[maas.ProjectMember]{
		Items: items,
		Total: total,
		Page:  page,
		Size:  size,
	})
}

// T15: POST /api/maas/v1/projects/:project/members
func (h *tenantHandler) addProjectMember(c *gin.Context) {
	var input maas.AddProjectMemberInput
	if err := decodeJSONBody(c, &input); err != nil {
		writeError(c, err)
		return
	}
	member, err := h.svc.AddProjectMember(c.Request.Context(), actorUserIDFromContext(c), c.Param("project"), input)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusCreated, member)
}

// T16: PATCH /api/maas/v1/projects/:project/members/:user
func (h *tenantHandler) updateProjectMember(c *gin.Context) {
	targetUserID, err := parsePositiveIntParam(c, "user")
	if err != nil {
		writeError(c, err)
		return
	}
	var input maas.UpdateProjectMemberInput
	if err := decodeJSONBody(c, &input); err != nil {
		writeError(c, err)
		return
	}
	member, err := h.svc.UpdateProjectMember(c.Request.Context(), actorUserIDFromContext(c), c.Param("project"), targetUserID, input)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, member)
}

// T17: DELETE /api/maas/v1/projects/:project/members/:user
func (h *tenantHandler) removeProjectMember(c *gin.Context) {
	targetUserID, err := parsePositiveIntParam(c, "user")
	if err != nil {
		writeError(c, err)
		return
	}
	member, err := h.svc.RemoveProjectMember(c.Request.Context(), actorUserIDFromContext(c), c.Param("project"), targetUserID)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, member)
}
