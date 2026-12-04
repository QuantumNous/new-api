package httpapi

import (
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/ext/maas"
	"github.com/gin-gonic/gin"
)

type catalogHandler struct {
	svc *maas.CatalogService
}

func newCatalogHandler(svc *maas.CatalogService) *catalogHandler {
	return &catalogHandler{svc: svc}
}

func queryDeveloperKey(c *gin.Context) string {
	if dev := strings.TrimSpace(c.Query("developer")); dev != "" {
		return dev
	}
	return strings.TrimSpace(c.Query("developer_key"))
}

// C01: GET /maas/v1/catalog/products
func (h *catalogHandler) listProducts(c *gin.Context) {
	pageReq, err := parsePageQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	principal := catalogPrincipalFromContext(c)
	if principal != nil {
		setPrivateNoStore(c)
	}
	res, err := h.svc.ListPublicProducts(c.Request.Context(), maas.PublicProductFilter{
		DeveloperKey: queryDeveloperKey(c),
		Page:         pageReq.Page,
		Size:         pageReq.Size,
	}, principal)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, res)
}

// C02: GET /maas/v1/catalog/models
func (h *catalogHandler) listModels(c *gin.Context) {
	pageReq, err := parsePageQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	principal := catalogPrincipalFromContext(c)
	if principal != nil {
		setPrivateNoStore(c)
	}
	res, err := h.svc.ListPublicModels(c.Request.Context(), maas.PublicModelFilter{
		Operation:       strings.TrimSpace(c.Query("operation")),
		Modality:        strings.TrimSpace(c.Query("modality")),
		DeveloperKey:    queryDeveloperKey(c),
		ProductPublicID: strings.TrimSpace(c.Query("product_id")),
		Page:            pageReq.Page,
		Size:            pageReq.Size,
	}, principal)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, res)
}

// C03: GET /maas/v1/catalog/models/:id
func (h *catalogHandler) getModel(c *gin.Context) {
	principal := catalogPrincipalFromContext(c)
	if principal != nil {
		setPrivateNoStore(c)
	}
	detail, err := h.svc.GetCatalogModelDetail(c.Request.Context(), c.Param("id"), principal)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, detail)
}

// C04: GET /maas/v1/catalog/models/:id/capabilities
func (h *catalogHandler) getModelCapabilities(c *gin.Context) {
	principal := catalogPrincipalFromContext(c)
	if principal != nil {
		setPrivateNoStore(c)
	}
	view, err := h.svc.GetModelCapabilities(c.Request.Context(), c.Param("id"), principal, 0)
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, view)
}
