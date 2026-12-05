package httpapi

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ext/maas"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type assetHandler struct {
	db       *gorm.DB
	assetSvc *maas.AssetService
}

func newAssetHandler(db *gorm.DB) *assetHandler {
	return &assetHandler{
		db:       db,
		assetSvc: maas.NewAssetService(db, nil, nil),
	}
}

func (h *assetHandler) requireAssetWritePrincipal(c *gin.Context) (*maas.MaaSPrincipal, bool) {
	principal, ok := requireProjectScopedPrincipal(c)
	if !ok {
		return nil, false
	}
	if !principal.IsProjectKey() && !principal.IsSession() {
		writeError(c, maas.ErrForbidden)
		return nil, false
	}
	if principal.IsSession() {
		if h.db == nil {
			writeError(c, maas.ErrMaaSUnavailable)
			return nil, false
		}
		ctxDB := h.db.WithContext(c.Request.Context())
		orgRole, err := maas.ResolveOrgRole(ctxDB, principal.OrganizationID, principal.ActorUserID)
		if err != nil {
			writeError(c, err)
			return nil, false
		}
		projectRole, err := maas.ResolveProjectRole(ctxDB, principal.OrganizationID, principal.ProjectID, principal.ActorUserID)
		if err != nil {
			writeError(c, err)
			return nil, false
		}
		if !maas.CanInvokeProject(orgRole, projectRole) {
			writeError(c, maas.ErrForbidden)
			return nil, false
		}
	}
	return principal, true
}

func scopedAssetProjectKeyID(principal *maas.MaaSPrincipal) int64 {
	if principal != nil && principal.IsProjectKey() {
		return principal.ProjectKeyID
	}
	return 0
}

func sanitizeDownloadFilename(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for i := range len(raw) {
		ch := raw[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '.' || ch == '_' || ch == '-' {
			b.WriteByte(ch)
		}
	}
	if b.Len() == 0 {
		return "asset"
	}
	return b.String()
}

type createAssetUploadIntentRequest struct {
	Kind       string `json:"kind,omitempty"`
	MimeType   string `json:"mime_type"`
	SizeBytes  int64  `json:"size_bytes,omitempty"`
	MaxBytes   int64  `json:"max_bytes,omitempty"`
	TTLSeconds int64  `json:"ttl_seconds,omitempty"`
}

type completeAssetUploadRequest struct {
	MimeType   string `json:"mime_type,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	DurationMs int64  `json:"duration_ms,omitempty"`
}

type createAssetDownloadURLRequest struct {
	Audience string `json:"audience,omitempty"`
}

// POST /maas/v1/assets/upload-intents
func (h *assetHandler) createUploadIntent(c *gin.Context) {
	principal, ok := h.requireAssetWritePrincipal(c)
	if !ok {
		return
	}
	var req createAssetUploadIntentRequest
	if err := decodeJSONBody(c, &req); err != nil {
		writeError(c, err)
		return
	}
	if req.TTLSeconds < 0 {
		writeError(c, maas.ErrInvalidInput)
		return
	}

	view, err := h.assetSvc.CreateUploadIntent(c.Request.Context(), maas.CreateUploadIntentInput{
		OrganizationID: principal.OrganizationID,
		ProjectID:      principal.ProjectID,
		OwnerUserID:    principal.ActorUserID,
		ProjectKeyID:   principal.ProjectKeyID,
		Kind:           strings.TrimSpace(req.Kind),
		MimeType:       strings.TrimSpace(req.MimeType),
		SizeBytes:      req.SizeBytes,
		MaxBytes:       req.MaxBytes,
		TTL:            time.Duration(req.TTLSeconds) * time.Second,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	view.UploadURL = fmt.Sprintf("/maas/v1/assets/%s/upload?token=%s", view.Asset.PublicID, url.QueryEscape(view.UploadToken))
	writeSuccess(c, http.StatusCreated, view)
}

// PUT /maas/v1/assets/:asset/upload
func (h *assetHandler) putSignedUpload(c *gin.Context) {
	setPrivateNoStore(c)
	assetID := strings.TrimSpace(c.Param("asset"))
	token := strings.TrimSpace(c.Query("token"))
	if token == "" {
		token = strings.TrimSpace(c.GetHeader("X-Asset-Token"))
	}
	if assetID == "" || token == "" {
		writeErrorWithStatus(c, http.StatusUnauthorized, "unauthorized", "signed asset upload token required")
		return
	}

	view, err := h.assetSvc.PutSignedUpload(c.Request.Context(), assetID, token, c.Request.Body, c.GetHeader("Content-Type"))
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, view)
}

// POST /maas/v1/assets/:asset/complete
func (h *assetHandler) completeUpload(c *gin.Context) {
	principal, ok := h.requireAssetWritePrincipal(c)
	if !ok {
		return
	}
	var req completeAssetUploadRequest
	if err := decodeOptionalJSONBody(c, &req); err != nil {
		writeError(c, err)
		return
	}
	view, err := h.assetSvc.CompleteUpload(c.Request.Context(), maas.CompleteUploadInput{
		OrganizationID: principal.OrganizationID,
		ProjectID:      principal.ProjectID,
		ProjectKeyID:   scopedAssetProjectKeyID(principal),
		AssetPublicID:  strings.TrimSpace(c.Param("asset")),
		MimeType:       strings.TrimSpace(req.MimeType),
		SHA256:         strings.TrimSpace(req.SHA256),
		Width:          req.Width,
		Height:         req.Height,
		DurationMs:     req.DurationMs,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, view)
}

// GET /maas/v1/assets
func (h *assetHandler) listAssets(c *gin.Context) {
	principal, ok := requireProjectScopedPrincipal(c)
	if !ok {
		return
	}
	pageReq, err := parsePageQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	res, err := h.assetSvc.ListAssets(c.Request.Context(), maas.ListAssetsInput{
		OrganizationID:  principal.OrganizationID,
		ProjectID:       principal.ProjectID,
		ProjectKeyID:    scopedAssetProjectKeyID(principal),
		Kind:            strings.TrimSpace(c.Query("kind")),
		DeliveryState:   strings.TrimSpace(c.Query("delivery_state")),
		ValidationState: strings.TrimSpace(c.Query("validation_state")),
		Page:            pageReq,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, res)
}

// GET /maas/v1/assets/:asset
func (h *assetHandler) getAsset(c *gin.Context) {
	principal, ok := requireProjectScopedPrincipal(c)
	if !ok {
		return
	}
	view, err := h.assetSvc.GetAsset(c.Request.Context(), principal.OrganizationID, principal.ProjectID, strings.TrimSpace(c.Param("asset")), scopedAssetProjectKeyID(principal))
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, view)
}

// POST /maas/v1/assets/:asset/download-url
func (h *assetHandler) createDownloadURL(c *gin.Context) {
	principal, ok := requireProjectScopedPrincipal(c)
	if !ok {
		return
	}
	var req createAssetDownloadURLRequest
	if err := decodeOptionalJSONBody(c, &req); err != nil {
		writeError(c, err)
		return
	}
	audience := strings.TrimSpace(req.Audience)
	if audience == "" {
		audience = maas.AssetDownloadAudienceUser
	}
	if audience != maas.AssetDownloadAudienceUser {
		writeError(c, fmt.Errorf("%w: only audience %q is allowed", maas.ErrInvalidInput, maas.AssetDownloadAudienceUser))
		return
	}
	dl, err := h.assetSvc.CreateDownloadURL(c.Request.Context(), maas.CreateDownloadURLInput{
		OrganizationID: principal.OrganizationID,
		ProjectID:      principal.ProjectID,
		ProjectKeyID:   scopedAssetProjectKeyID(principal),
		AssetPublicID:  strings.TrimSpace(c.Param("asset")),
		Audience:       audience,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	dl.URL = fmt.Sprintf("/maas/v1/assets/%s/download?token=%s", dl.AssetPublicID, url.QueryEscape(dl.Token))
	writeSuccess(c, http.StatusOK, dl)
}

// GET /maas/v1/assets/:asset/download
func (h *assetHandler) getSignedDownload(c *gin.Context) {
	setPrivateNoStore(c)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "sandbox; default-src 'none'")

	assetID := strings.TrimSpace(c.Param("asset"))
	token := strings.TrimSpace(c.Query("token"))
	if token == "" {
		token = strings.TrimSpace(c.GetHeader("X-Asset-Token"))
	}
	if assetID == "" || token == "" {
		writeErrorWithStatus(c, http.StatusUnauthorized, "unauthorized", "signed asset download token required")
		return
	}

	rc, asset, err := h.assetSvc.OpenSignedDownload(c.Request.Context(), assetID, token)
	if err != nil {
		writeError(c, err)
		return
	}
	defer rc.Close()

	contentType := strings.TrimSpace(asset.MimeType)
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	contentLength := int64(-1)
	if asset.SizeBytes >= 0 {
		contentLength = asset.SizeBytes
	}
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, sanitizeDownloadFilename(asset.PublicID)))
	c.DataFromReader(http.StatusOK, contentLength, contentType, rc, nil)
}

// DELETE /maas/v1/assets/:asset
func (h *assetHandler) deleteAsset(c *gin.Context) {
	principal, ok := h.requireAssetWritePrincipal(c)
	if !ok {
		return
	}
	assetID := strings.TrimSpace(c.Param("asset"))
	if err := h.assetSvc.DeleteAsset(c.Request.Context(), principal.OrganizationID, principal.ProjectID, assetID, scopedAssetProjectKeyID(principal)); err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, map[string]any{
		"deleted":   true,
		"public_id": assetID,
	})
}
