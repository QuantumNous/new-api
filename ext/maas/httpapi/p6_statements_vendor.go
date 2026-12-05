package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/maas"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const maxP6NoteBytes = 4096

type p6StatementsVendorHandler struct {
	db           *gorm.DB
	billingH     *billingHandler
	statementSvc *maas.StatementService
	vendorSvc    *maas.VendorReconciliationService
}

func newP6StatementsVendorHandler(db *gorm.DB, billingH *billingHandler) *p6StatementsVendorHandler {
	return &p6StatementsVendorHandler{
		db:           db,
		billingH:     billingH,
		statementSvc: maas.NewStatementService(db, nil),
		vendorSvc:    maas.NewVendorReconciliationService(db, nil),
	}
}

type sealMonthlyStatementRequest struct {
	PeriodKey         string `json:"period_key"`
	Currency          string `json:"currency,omitempty"`
	BusinessTimezone  string `json:"business_timezone,omitempty"`
	CutoffWatermarkAt int64  `json:"cutoff_watermark_at,omitempty"`
}

type importVendorBillRequest struct {
	VendorAccount  string                     `json:"vendor_account"`
	PeriodKey      string                     `json:"period_key"`
	ImportBatchKey string                     `json:"import_batch_key"`
	Currency       string                     `json:"currency,omitempty"`
	SourceCurrency string                     `json:"source_currency,omitempty"`
	EvidenceRef    string                     `json:"evidence_ref,omitempty"`
	Items          []maas.VendorBillLineInput `json:"items"`
}

type vendorBatchDetailResponse struct {
	Batch *maas.VendorReconciliationBatchView `json:"batch"`
	Items []maas.VendorReconciliationItemView `json:"items"`
	Total int64                               `json:"total"`
	Page  int                                 `json:"page"`
	Size  int                                 `json:"size"`
}

type approveVendorItemRequest struct {
	Decision        string `json:"decision"`
	EvidenceNote    string `json:"evidence_note,omitempty"`
	ExpectedVersion int    `json:"expected_version"`
}

type migrateLegacyBalanceRequest struct {
	LegacyUserID     int64  `json:"legacy_user_id"`
	AmountQuota      int64  `json:"amount_quota"`
	Currency         string `json:"currency,omitempty"`
	FundingSource    string `json:"funding_source"`
	ResponsibleParty string `json:"responsible_party"`
	ReferenceNote    string `json:"reference_note,omitempty"`
}

// --- Tenant Console /api/maas/v1/organizations/:org/billing/statements Endpoints ---

// GET /api/maas/v1/organizations/:org/billing/statements
func (h *p6StatementsVendorHandler) listOrgMonthlyStatements(c *gin.Context) {
	org, _, err := h.billingH.resolveOrgForBilling(c.Request.Context(), actorUserIDFromContext(c), c.Param("org"))
	if err != nil {
		writeError(c, err)
		return
	}
	pageReq, err := parsePageQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	res, err := h.statementSvc.ListMonthlyStatements(c.Request.Context(), maas.ListMonthlyStatementsInput{
		OrganizationID: org.ID,
		PeriodKey:      strings.TrimSpace(c.Query("period_key")),
		Currency:       strings.TrimSpace(c.Query("currency")),
		Status:         strings.TrimSpace(c.Query("status")),
		Page:           pageReq,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, res)
}

// GET /api/maas/v1/organizations/:org/billing/statements/:statement
func (h *p6StatementsVendorHandler) getOrgMonthlyStatement(c *gin.Context) {
	org, _, err := h.billingH.resolveOrgForBilling(c.Request.Context(), actorUserIDFromContext(c), c.Param("org"))
	if err != nil {
		writeError(c, err)
		return
	}
	stmt, err := h.statementSvc.GetMonthlyStatement(c.Request.Context(), org.ID, strings.TrimSpace(c.Param("statement")))
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, stmt)
}

// GET /api/maas/v1/organizations/:org/billing/statements/:statement/download
func (h *p6StatementsVendorHandler) downloadOrgMonthlyStatement(c *gin.Context) {
	org, _, err := h.billingH.resolveOrgForBilling(c.Request.Context(), actorUserIDFromContext(c), c.Param("org"))
	if err != nil {
		writeError(c, err)
		return
	}
	stmtPublicID := strings.TrimSpace(c.Param("statement"))
	payload, sha256Hex, err := h.statementSvc.DownloadMonthlyStatement(c.Request.Context(), org.ID, stmtPublicID)
	if err != nil {
		writeError(c, err)
		return
	}
	setPrivateNoStore(c)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "sandbox; default-src 'none'")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.json"`, sanitizeAttachmentToken(stmtPublicID)))
	c.Header("ETag", fmt.Sprintf(`"%s"`, sha256Hex))
	c.Data(http.StatusOK, "application/json; charset=utf-8", payload)
}

func sanitizeAttachmentToken(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for i := range len(raw) {
		ch := raw[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-' {
			b.WriteByte(ch)
		}
	}
	if b.Len() == 0 {
		return "statement"
	}
	return b.String()
}

// --- Admin Console /api/maas/v1/admin P6 Statements, Vendor Reconciliation & Legacy Migration Endpoints ---

// POST /api/maas/v1/admin/organizations/:org/billing/statements/seal
func (h *p6StatementsVendorHandler) sealOrgMonthlyStatement(c *gin.Context) {
	if h.db == nil {
		writeError(c, maas.ErrMaaSUnavailable)
		return
	}
	orgPublicID := strings.TrimSpace(c.Param("org"))
	if orgPublicID == "" {
		writeError(c, maas.ErrNotFound)
		return
	}
	var org maas.Organization
	if err := h.db.WithContext(c.Request.Context()).Where("public_id = ?", orgPublicID).First(&org).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			writeError(c, maas.ErrNotFound)
			return
		}
		writeError(c, maas.ErrMaaSUnavailable)
		return
	}
	var req sealMonthlyStatementRequest
	if err := decodeJSONBody(c, &req); err != nil {
		writeError(c, err)
		return
	}
	stmt, err := h.statementSvc.SealMonthlyStatement(c.Request.Context(), maas.SealMonthlyStatementInput{
		OrganizationID:    org.ID,
		PeriodKey:         req.PeriodKey,
		Currency:          req.Currency,
		BusinessTimezone:  req.BusinessTimezone,
		CutoffWatermarkAt: req.CutoffWatermarkAt,
		ActorUserID:       int64(actorUserIDFromContext(c)),
	})
	if err != nil {
		writeError(c, err)
		return
	}
	status := http.StatusCreated
	if stmt.Replayed {
		status = http.StatusOK
	}
	writeSuccess(c, status, stmt)
}

// POST /api/maas/v1/admin/vendor-reconciliation/batches
func (h *p6StatementsVendorHandler) importVendorReconciliationBatch(c *gin.Context) {
	var req importVendorBillRequest
	if err := decodeJSONBody(c, &req); err != nil {
		writeError(c, err)
		return
	}
	batch, err := h.vendorSvc.ImportVendorBillBatch(c.Request.Context(), maas.ImportVendorBillInput{
		VendorAccount:    req.VendorAccount,
		PeriodKey:        req.PeriodKey,
		ImportBatchKey:   req.ImportBatchKey,
		Currency:         req.Currency,
		SourceCurrency:   req.SourceCurrency,
		EvidenceRef:      req.EvidenceRef,
		ImportedByUserID: int64(actorUserIDFromContext(c)),
		Items:            req.Items,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	status := http.StatusCreated
	if batch.Replayed {
		status = http.StatusOK
	}
	writeSuccess(c, status, batch)
}

// GET /api/maas/v1/admin/vendor-reconciliation/batches
func (h *p6StatementsVendorHandler) listVendorReconciliationBatches(c *gin.Context) {
	pageReq, err := parsePageQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	res, err := h.vendorSvc.ListVendorBatches(c.Request.Context(), maas.ListVendorBatchesInput{
		VendorAccount: strings.TrimSpace(c.Query("vendor_account")),
		PeriodKey:     strings.TrimSpace(c.Query("period_key")),
		Status:        strings.TrimSpace(c.Query("status")),
		Page:          pageReq,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, res)
}

// GET /api/maas/v1/admin/vendor-reconciliation/batches/:batch
func (h *p6StatementsVendorHandler) getVendorReconciliationBatch(c *gin.Context) {
	batchPublicID := strings.TrimSpace(c.Param("batch"))
	if batchPublicID == "" {
		writeError(c, maas.ErrNotFound)
		return
	}
	pageReq, err := parsePageQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	batch, err := h.vendorSvc.GetVendorBatch(c.Request.Context(), batchPublicID)
	if err != nil {
		writeError(c, err)
		return
	}
	itemsPage, err := h.vendorSvc.ListVendorBatchItems(c.Request.Context(), maas.ListVendorBatchItemsInput{
		BatchPublicID:  batch.PublicID,
		MatchStatus:    strings.TrimSpace(c.Query("match_status")),
		ApprovalStatus: strings.TrimSpace(c.Query("approval_status")),
		Page:           pageReq,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, vendorBatchDetailResponse{
		Batch: batch,
		Items: itemsPage.Items,
		Total: itemsPage.Total,
		Page:  itemsPage.Page,
		Size:  itemsPage.Size,
	})
}

// POST /api/maas/v1/admin/vendor-reconciliation/items/:item/approve
func (h *p6StatementsVendorHandler) approveVendorReconciliationItem(c *gin.Context) {
	if h.db == nil {
		writeError(c, maas.ErrMaaSUnavailable)
		return
	}
	itemPublicID := strings.TrimSpace(c.Param("item"))
	if itemPublicID == "" {
		writeError(c, maas.ErrInvalidInput)
		return
	}
	var req approveVendorItemRequest
	if err := decodeJSONBody(c, &req); err != nil {
		writeError(c, err)
		return
	}
	decision := strings.ToLower(strings.TrimSpace(req.Decision))
	if decision != maas.VendorApprovalDecisionApprove && decision != maas.VendorApprovalDecisionReject {
		writeError(c, maas.ErrInvalidInput)
		return
	}
	if req.ExpectedVersion < 0 || len(req.EvidenceNote) > maxP6NoteBytes {
		writeError(c, maas.ErrInvalidInput)
		return
	}

	// Pre-check target existence, state, and optimistic version BEFORE consuming one-time Step-Up MFA proof.
	var item maas.VendorReconciliationItem
	if err := h.db.WithContext(c.Request.Context()).Where("public_id = ?", itemPublicID).First(&item).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			writeError(c, maas.ErrNotFound)
			return
		}
		writeError(c, maas.ErrMaaSUnavailable)
		return
	}
	if item.ApprovalStatus == maas.VendorApprovalStatusPending {
		if req.ExpectedVersion > 0 && item.Version != req.ExpectedVersion {
			writeError(c, maas.ErrVersionConflict)
			return
		}
	} else {
		sameDecision := (decision == maas.VendorApprovalDecisionApprove && item.ApprovalStatus == maas.VendorApprovalStatusApproved) ||
			(decision == maas.VendorApprovalDecisionReject && item.ApprovalStatus == maas.VendorApprovalStatusRejected)
		if !sameDecision {
			writeError(c, maas.ErrConflict)
			return
		}
	}

	proofCtx, err := common.Marshal(service.MaaSBillingVendorApproveContext{
		ItemID:   item.PublicID,
		Decision: decision,
	})
	if err != nil {
		writeError(c, maas.ErrInvalidInput)
		return
	}
	if middleware.RequireSecurityProof(c, service.VerificationOperation{
		Scope:   service.VerificationScopeMaaSBillingVendorApprove,
		Context: proofCtx,
	}) == nil {
		return
	}

	view, err := h.vendorSvc.ApproveVendorReconciliationItem(c.Request.Context(), maas.ApproveVendorItemInput{
		ItemPublicID:    item.PublicID,
		Decision:        decision,
		EvidenceNote:    req.EvidenceNote,
		ExpectedVersion: req.ExpectedVersion,
		ActorUserID:     int64(actorUserIDFromContext(c)),
	})
	if err != nil {
		writeError(c, err)
		return
	}
	writeSuccess(c, http.StatusOK, view)
}

// POST /api/maas/v1/admin/organizations/:org/billing/migrate-legacy-balance
func (h *p6StatementsVendorHandler) migrateOrgLegacyBalance(c *gin.Context) {
	if h.db == nil {
		writeError(c, maas.ErrMaaSUnavailable)
		return
	}
	orgPublicID := strings.TrimSpace(c.Param("org"))
	if orgPublicID == "" {
		writeError(c, maas.ErrNotFound)
		return
	}

	// Pre-check target organization existence, active status, and input validity BEFORE consuming one-time Step-Up MFA proof.
	var org maas.Organization
	if err := h.db.WithContext(c.Request.Context()).Where("public_id = ?", orgPublicID).First(&org).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			writeError(c, maas.ErrNotFound)
			return
		}
		writeError(c, maas.ErrMaaSUnavailable)
		return
	}
	if org.Status != maas.StatusActive {
		writeError(c, maas.ErrForbidden)
		return
	}
	var req migrateLegacyBalanceRequest
	if err := decodeJSONBody(c, &req); err != nil {
		writeError(c, err)
		return
	}
	fundingSource := strings.TrimSpace(req.FundingSource)
	responsibleParty := strings.TrimSpace(req.ResponsibleParty)
	currency := strings.ToUpper(strings.TrimSpace(req.Currency))
	if currency == "" {
		currency = "USD"
	}
	referenceNote := strings.TrimSpace(req.ReferenceNote)
	if req.LegacyUserID <= 0 ||
		req.AmountQuota <= 0 ||
		req.AmountQuota > int64(common.MaxWalletQuota) ||
		!maas.IsValidLegacyFundingSource(fundingSource) ||
		responsibleParty == "" ||
		len(currency) > 12 ||
		len(req.ReferenceNote) > maxP6NoteBytes {
		writeError(c, maas.ErrInvalidInput)
		return
	}

	// Pre-check currency consistency against existing BillingAccount (default "USD") and
	// existing business_key intent match BEFORE consuming one-time Step-Up MFA proof.
	expectedCurrency := "USD"
	var acct maas.BillingAccount
	if err := h.db.WithContext(c.Request.Context()).Where("organization_id = ?", org.ID).First(&acct).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			writeError(c, maas.ErrMaaSUnavailable)
			return
		}
	} else if acctCurr := strings.ToUpper(strings.TrimSpace(acct.Currency)); acctCurr != "" {
		expectedCurrency = acctCurr
	}
	if currency != expectedCurrency {
		writeError(c, maas.ErrInvalidInput)
		return
	}

	bizKey := fmt.Sprintf("migrate:legacy:org:%d:user:%d:%s", org.ID, req.LegacyUserID, fundingSource)
	chargeRef := fmt.Sprintf("legacy_user:%d:%s", req.LegacyUserID, fundingSource)
	var existingOp maas.BillingOperation
	if err := h.db.WithContext(c.Request.Context()).Where("business_key = ?", bizKey).First(&existingOp).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			writeError(c, maas.ErrMaaSUnavailable)
			return
		}
	} else {
		existingCurr := strings.ToUpper(strings.TrimSpace(existingOp.Currency))
		if existingCurr == "" {
			existingCurr = "USD"
		}
		if existingOp.Type != maas.BillingOpTypeDeposit ||
			existingOp.OrganizationID != org.ID ||
			existingOp.RequestedQuota != req.AmountQuota ||
			existingCurr != currency ||
			existingOp.ChargeRef != chargeRef ||
			existingOp.SourceAmount != "" {
			writeError(c, maas.ErrBillingIntentMismatch)
			return
		}
	}

	proofCtx, err := common.Marshal(service.MaaSBillingMigrateContext{
		OrganizationID: org.PublicID,
		AmountQuota:    req.AmountQuota,
	})
	if err != nil {
		writeError(c, maas.ErrInvalidInput)
		return
	}
	if middleware.RequireSecurityProof(c, service.VerificationOperation{
		Scope:   service.VerificationScopeMaaSBillingMigrate,
		Context: proofCtx,
	}) == nil {
		return
	}

	res, err := h.vendorSvc.MigrateLegacyBalance(c.Request.Context(), maas.MigrateLegacyBalanceInput{
		OrganizationID:   org.ID,
		LegacyUserID:     req.LegacyUserID,
		AmountQuota:      req.AmountQuota,
		Currency:         currency,
		FundingSource:    fundingSource,
		ResponsibleParty: responsibleParty,
		ReferenceNote:    referenceNote,
		ActorUserID:      int64(actorUserIDFromContext(c)),
	})
	if err != nil {
		writeError(c, err)
		return
	}
	status := http.StatusCreated
	if res.Replayed {
		status = http.StatusOK
	}
	writeSuccess(c, status, res)
}
