package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/maas"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
)

type adminHandler struct {
	svc           *maas.CatalogService
	channelLister ChannelLister
}

func newAdminHandler(svc *maas.CatalogService, channelLister ChannelLister) *adminHandler {
	return &adminHandler{
		svc:           svc,
		channelLister: channelLister,
	}
}

// --- A01: Model Products ---

type createAdminProductRequest struct {
	ProductKey   string `json:"product_key"`
	Name         string `json:"name"`
	DeveloperKey string `json:"developer_key"`
	Description  string `json:"description"`
	Status       string `json:"status"`
}

type updateAdminProductRequest struct {
	Name                     *string `json:"name,omitempty"`
	DeveloperKey             *string `json:"developer_key,omitempty"`
	Description              *string `json:"description,omitempty"`
	RecommendedModelID       *int64  `json:"recommended_model_id,omitempty"`
	RecommendedModelPublicID *string `json:"recommended_model_public_id,omitempty"`
	Status                   *string `json:"status,omitempty"`
	ExpectedVersion          int64   `json:"expected_version"`
}

// A01: GET /api/maas/v1/admin/model-products
func (h *adminHandler) listProducts(c *gin.Context) {
	pageReq, err := parsePageQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	res, err := h.svc.ListProducts(c.Request.Context(), maas.ListProductsFilter{
		DeveloperKey: queryDeveloperKey(c),
		Status:       strings.TrimSpace(c.Query("status")),
		Page:         pageReq.Page,
		Size:         pageReq.Size,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, res)
}

// A01: POST /api/maas/v1/admin/model-products
func (h *adminHandler) createProduct(c *gin.Context) {
	var req createAdminProductRequest
	if err := decodeJSONBody(c, &req); err != nil {
		writeError(c, err)
		return
	}
	product, err := h.svc.CreateProduct(c.Request.Context(), maas.CreateProductInput{
		ProductKey:   req.ProductKey,
		Name:         req.Name,
		DeveloperKey: req.DeveloperKey,
		Description:  req.Description,
		Status:       req.Status,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusCreated, product)
}

// A01: PATCH /api/maas/v1/admin/model-products/:id
func (h *adminHandler) updateProduct(c *gin.Context) {
	var req updateAdminProductRequest
	if err := decodeJSONBody(c, &req); err != nil {
		writeError(c, err)
		return
	}
	product, err := h.svc.UpdateProduct(c.Request.Context(), c.Param("id"), maas.UpdateProductInput{
		Name:                     req.Name,
		DeveloperKey:             req.DeveloperKey,
		Description:              req.Description,
		RecommendedModelID:       req.RecommendedModelID,
		RecommendedModelPublicID: req.RecommendedModelPublicID,
		Status:                   req.Status,
		ExpectedVersion:          req.ExpectedVersion,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, product)
}

// --- A02: Catalog Models ---

type createAdminCatalogModelRequest struct {
	PublicModelID    string `json:"public_model_id"`
	ProductID        int64  `json:"product_id"`
	ProductPublicID  string `json:"product_public_id"`
	Visibility       string `json:"visibility"`
	Status           string `json:"status"`
	LegacyMetadataID int64  `json:"legacy_metadata_id"`
}

type updateAdminCatalogModelRequest struct {
	Visibility              *string `json:"visibility,omitempty"`
	Status                  *string `json:"status,omitempty"`
	LegacyMetadataID        *int64  `json:"legacy_metadata_id,omitempty"`
	PreviewRevisionID       *int64  `json:"preview_revision_id,omitempty"`
	PreviewRevisionPublicID *string `json:"preview_revision_public_id,omitempty"`
	ExpectedVersion         int64   `json:"expected_version"`
}

// A02: GET /api/maas/v1/admin/catalog-models
func (h *adminHandler) listCatalogModels(c *gin.Context) {
	pageReq, err := parsePageQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	filter := maas.ListCatalogModelsFilter{
		ProductPublicID: strings.TrimSpace(c.Query("product_public_id")),
		Visibility:      strings.TrimSpace(c.Query("visibility")),
		Status:          strings.TrimSpace(c.Query("status")),
		Page:            pageReq.Page,
		Size:            pageReq.Size,
	}
	if rawProdID := strings.TrimSpace(c.Query("product_id")); rawProdID != "" {
		if id, err := strconv.ParseInt(rawProdID, 10, 64); err == nil && id > 0 {
			filter.ProductID = id
		} else {
			filter.ProductPublicID = rawProdID
		}
	}
	res, err := h.svc.ListCatalogModels(c.Request.Context(), filter)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, res)
}

// A02: GET /api/maas/v1/admin/catalog-models/:id
func (h *adminHandler) getCatalogModel(c *gin.Context) {
	model, err := h.svc.GetCatalogModel(c.Request.Context(), c.Param("id"))
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, model)
}

// A02: POST /api/maas/v1/admin/catalog-models
func (h *adminHandler) createCatalogModel(c *gin.Context) {
	var req createAdminCatalogModelRequest
	if err := decodeJSONBody(c, &req); err != nil {
		writeError(c, err)
		return
	}
	model, err := h.svc.CreateCatalogModel(c.Request.Context(), maas.CreateCatalogModelInput{
		PublicModelID:    req.PublicModelID,
		ProductID:        req.ProductID,
		ProductPublicID:  req.ProductPublicID,
		Visibility:       req.Visibility,
		Status:           req.Status,
		LegacyMetadataID: req.LegacyMetadataID,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusCreated, model)
}

// A02: PATCH /api/maas/v1/admin/catalog-models/:id
func (h *adminHandler) updateCatalogModel(c *gin.Context) {
	var req updateAdminCatalogModelRequest
	if err := decodeJSONBody(c, &req); err != nil {
		writeError(c, err)
		return
	}
	model, err := h.svc.UpdateCatalogModel(c.Request.Context(), c.Param("id"), maas.UpdateCatalogModelInput{
		Visibility:              req.Visibility,
		Status:                  req.Status,
		LegacyMetadataID:        req.LegacyMetadataID,
		PreviewRevisionID:       req.PreviewRevisionID,
		PreviewRevisionPublicID: req.PreviewRevisionPublicID,
		ExpectedVersion:         req.ExpectedVersion,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, model)
}

// --- A03: Model Revisions ---

type createAdminRevisionRequest struct {
	Revision         string `json:"revision"`
	CapabilitySchema string `json:"capability_schema"`
	SchemaVersion    int    `json:"schema_version"`
}

type updateAdminRevisionRequest struct {
	CapabilitySchema    *string `json:"capability_schema,omitempty"`
	SchemaVersion       *int    `json:"schema_version,omitempty"`
	SalePriceRevisionID *int64  `json:"sale_price_revision_id,omitempty"`
	Validate            bool    `json:"validate"`
	ExpectedVersion     int64   `json:"expected_version"`
}

// A03: GET /api/maas/v1/admin/catalog-models/:id/revisions
func (h *adminHandler) listRevisions(c *gin.Context) {
	pageReq, err := parsePageQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	revs, err := h.svc.ListRevisions(c.Request.Context(), c.Param("id"))
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, paginateSlice(revs, pageReq))
}

// A03: POST /api/maas/v1/admin/catalog-models/:id/revisions
func (h *adminHandler) createRevision(c *gin.Context) {
	var req createAdminRevisionRequest
	if err := decodeJSONBody(c, &req); err != nil {
		writeError(c, err)
		return
	}
	rev, err := h.svc.CreateRevision(c.Request.Context(), c.Param("id"), maas.CreateRevisionInput{
		Revision:         req.Revision,
		CapabilitySchema: req.CapabilitySchema,
		SchemaVersion:    req.SchemaVersion,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusCreated, rev)
}

// A03: GET /api/maas/v1/admin/model-revisions/:revision
func (h *adminHandler) getRevision(c *gin.Context) {
	rev, err := h.svc.GetRevision(c.Request.Context(), c.Param("revision"))
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, rev)
}

// A03: PATCH /api/maas/v1/admin/model-revisions/:revision
func (h *adminHandler) updateRevision(c *gin.Context) {
	var req updateAdminRevisionRequest
	if err := decodeJSONBody(c, &req); err != nil {
		writeError(c, err)
		return
	}
	rev, err := h.svc.UpdateOrValidateRevision(c.Request.Context(), c.Param("revision"), maas.UpdateRevisionInput{
		CapabilitySchema:    req.CapabilitySchema,
		SchemaVersion:       req.SchemaVersion,
		SalePriceRevisionID: req.SalePriceRevisionID,
		Validate:            req.Validate,
		ExpectedVersion:     req.ExpectedVersion,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, rev)
}

// --- A04: Endpoint Bindings ---

type createAdminBindingRequest struct {
	OperationScenarios    []maas.OperationScenario `json:"operation_scenarios"`
	ChannelID             int                      `json:"channel_id"`
	UpstreamModel         string                   `json:"upstream_model"`
	Protocol              string                   `json:"protocol"`
	PluginVersionID       int64                    `json:"plugin_version_id"`
	ProviderNamespaceHash string                   `json:"provider_namespace_hash"`
	ExecutionConfig       map[string]any           `json:"execution_config"`
	CostPriceRevisionID   *int64                   `json:"cost_price_revision_id,omitempty"`
	SubsidyApproved       *int                     `json:"subsidy_approved,omitempty"`
	MaxCostPerOperation   *int64                   `json:"max_cost_per_operation,omitempty"`
	Status                string                   `json:"status"`
}

type updateAdminBindingRequest struct {
	OperationScenarios    *[]maas.OperationScenario `json:"operation_scenarios,omitempty"`
	ChannelID             *int                      `json:"channel_id,omitempty"`
	UpstreamModel         *string                   `json:"upstream_model,omitempty"`
	Protocol              *string                   `json:"protocol,omitempty"`
	PluginVersionID       *int64                    `json:"plugin_version_id,omitempty"`
	ProviderNamespaceHash *string                   `json:"provider_namespace_hash,omitempty"`
	ExecutionConfig       map[string]any            `json:"execution_config,omitempty"`
	CostPriceRevisionID   *int64                    `json:"cost_price_revision_id,omitempty"`
	SubsidyApproved       *int                      `json:"subsidy_approved,omitempty"`
	MaxCostPerOperation   *int64                    `json:"max_cost_per_operation,omitempty"`
	Status                *string                   `json:"status,omitempty"`
	ExpectedVersion       int64                     `json:"expected_version"`
}

// A04: GET /api/maas/v1/admin/model-revisions/:revision/bindings
func (h *adminHandler) listBindings(c *gin.Context) {
	pageReq, err := parsePageQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	bindings, err := h.svc.ListBindings(c.Request.Context(), c.Param("revision"))
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, paginateSlice(bindings, pageReq))
}

// A04: POST /api/maas/v1/admin/model-revisions/:revision/bindings
func (h *adminHandler) createBinding(c *gin.Context) {
	var req createAdminBindingRequest
	if err := decodeJSONBody(c, &req); err != nil {
		writeError(c, err)
		return
	}
	if req.SubsidyApproved != nil && *req.SubsidyApproved == 1 {
		identity, ok := middleware.GetSessionAuthIdentity(c)
		if !ok || !authz.Can(identity.UserID, c.GetInt("role"), authz.MaaSCatalogPublish) {
			writeError(c, maas.ErrForbidden)
			return
		}
	}
	input := maas.CreateBindingInput{
		OperationScenarios:    req.OperationScenarios,
		ChannelID:             req.ChannelID,
		UpstreamModel:         req.UpstreamModel,
		Protocol:              req.Protocol,
		PluginVersionID:       req.PluginVersionID,
		ProviderNamespaceHash: req.ProviderNamespaceHash,
		ExecutionConfig:       req.ExecutionConfig,
		Status:                req.Status,
	}
	if req.CostPriceRevisionID != nil {
		input.CostPriceRevisionID = *req.CostPriceRevisionID
	}
	if req.SubsidyApproved != nil {
		input.SubsidyApproved = *req.SubsidyApproved
	}
	if req.MaxCostPerOperation != nil {
		input.MaxCostPerOperation = *req.MaxCostPerOperation
	}
	binding, err := h.svc.CreateBinding(c.Request.Context(), c.Param("revision"), input)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusCreated, binding)
}

// A04: PATCH /api/maas/v1/admin/endpoint-bindings/:binding
func (h *adminHandler) updateBinding(c *gin.Context) {
	var req updateAdminBindingRequest
	if err := decodeJSONBody(c, &req); err != nil {
		writeError(c, err)
		return
	}
	if req.SubsidyApproved != nil && *req.SubsidyApproved == 1 {
		identity, ok := middleware.GetSessionAuthIdentity(c)
		if !ok || !authz.Can(identity.UserID, c.GetInt("role"), authz.MaaSCatalogPublish) {
			writeError(c, maas.ErrForbidden)
			return
		}
	}
	binding, err := h.svc.UpdateBinding(c.Request.Context(), c.Param("binding"), maas.UpdateBindingInput{
		OperationScenarios:    req.OperationScenarios,
		ChannelID:             req.ChannelID,
		UpstreamModel:         req.UpstreamModel,
		Protocol:              req.Protocol,
		PluginVersionID:       req.PluginVersionID,
		ProviderNamespaceHash: req.ProviderNamespaceHash,
		ExecutionConfig:       req.ExecutionConfig,
		CostPriceRevisionID:   req.CostPriceRevisionID,
		SubsidyApproved:       req.SubsidyApproved,
		MaxCostPerOperation:   req.MaxCostPerOperation,
		Status:                req.Status,
		ExpectedVersion:       req.ExpectedVersion,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, binding)
}

// --- A05: Capability Verifications ---

type createManualAttestationRequest struct {
	Operation    string `json:"operation"`
	Scenario     string `json:"scenario"`
	EvidenceKind string `json:"evidence_kind"`
	EvidenceRef  string `json:"evidence_ref"`
	Result       string `json:"result"`
	ExpiresAt    int64  `json:"expires_at"`
}

// A05: GET /api/maas/v1/admin/endpoint-bindings/:binding/verifications
func (h *adminHandler) listVerifications(c *gin.Context) {
	pageReq, err := parsePageQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	items, err := h.svc.ListVerifications(c.Request.Context(), c.Param("binding"))
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, paginateSlice(items, pageReq))
}

// A05: POST /api/maas/v1/admin/endpoint-bindings/:binding/verifications
func (h *adminHandler) createManualAttestation(c *gin.Context) {
	var req createManualAttestationRequest
	if err := decodeJSONBody(c, &req); err != nil {
		writeError(c, err)
		return
	}
	verif, err := h.svc.AppendManualAttestation(c.Request.Context(), c.Param("binding"), maas.AppendManualAttestationInput{
		Operation:    req.Operation,
		Scenario:     req.Scenario,
		EvidenceKind: req.EvidenceKind,
		EvidenceRef:  req.EvidenceRef,
		Result:       req.Result,
		ExpiresAt:    req.ExpiresAt,
		ActorUserID:  actorUserIDFromContext(c),
	})
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusCreated, verif)
}

// --- A06: Revision Readiness ---

// A06: GET /api/maas/v1/admin/model-revisions/:revision/readiness
func (h *adminHandler) getRevisionReadiness(c *gin.Context) {
	res, err := h.svc.GetRevisionReadiness(c.Request.Context(), c.Param("revision"), 0)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, res)
}

// --- A07: Publish Revision (Step-Up MFA + Publish Gate) ---

type publishRevisionRequest struct {
	ExpectedVersion int64 `json:"expected_version"`
}

// A07: POST /api/maas/v1/admin/model-revisions/:revision/publish
// Validates request body and target revision existence/version BEFORE consuming the single-use
// Step-Up security proof, then delegates to CatalogService.PublishRevision.
func (h *adminHandler) publishRevision(c *gin.Context) {
	revisionPublicID := strings.TrimSpace(c.Param("revision"))
	if revisionPublicID == "" {
		writeError(c, maas.ErrInvalidInput)
		return
	}
	var req publishRevisionRequest
	if err := decodeJSONBody(c, &req); err != nil {
		writeError(c, err)
		return
	}
	if req.ExpectedVersion <= 0 {
		writeError(c, maas.ErrInvalidInput)
		return
	}

	rev, err := h.svc.ValidateRevisionPublishPreconditions(c.Request.Context(), revisionPublicID, req.ExpectedVersion)
	if err != nil {
		writeError(c, err)
		return
	}

	proofCtx, err := common.Marshal(service.MaaSCatalogPublishContext{
		RevisionID: rev.PublicID,
	})
	if err != nil {
		writeError(c, maas.ErrInvalidInput)
		return
	}
	if middleware.RequireSecurityProof(c, service.VerificationOperation{
		Scope:   service.VerificationScopeMaaSCatalogPublish,
		Context: proofCtx,
	}) == nil {
		return
	}

	updated, err := h.svc.PublishRevisionWithCAS(c.Request.Context(), rev.PublicID, req.ExpectedVersion)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, updated)
}

// GET /api/maas/v1/admin/channels
func (h *adminHandler) listChannels(c *gin.Context) {
	limit := 100
	if rawLimit := strings.TrimSpace(c.Query("limit")); rawLimit != "" {
		v, err := strconv.Atoi(rawLimit)
		if err != nil || v <= 0 {
			writeError(c, maas.ErrInvalidInput)
			return
		}
		limit = min(v, 500)
	}
	if h.channelLister == nil {
		writeSuccess(c, http.StatusOK, map[string]any{
			"items": []ChannelPickerItem{},
			"total": int64(0),
		})
		return
	}
	items, err := h.channelLister(c.Request.Context(), strings.TrimSpace(c.Query("q")), limit)
	if err != nil {
		writeError(c, err)
		return
	}
	if items == nil {
		items = []ChannelPickerItem{}
	}
	writeSuccess(c, http.StatusOK, map[string]any{
		"items": items,
		"total": int64(len(items)),
	})
}
