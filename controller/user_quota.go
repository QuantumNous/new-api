package controller

import (
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func parseIdempotencyKeyHeader(values []string) (string, error) {
	if len(values) == 0 {
		return "", nil
	}
	if len(values) > 1 {
		return "", common.NewMessage("Multiple Idempotency-Key headers are not allowed")
	}
	raw := values[0]
	if !utf8.ValidString(raw) {
		return "", common.NewMessage("Idempotency-Key must be valid UTF-8")
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", common.NewMessage("Idempotency-Key must not contain control characters")
		}
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > model.MaxIdempotencyKeyLength {
		return "", common.NewMessage("Idempotency-Key must not exceed 128 bytes")
	}
	return trimmed, nil
}

func manageUserQuota(c *gin.Context, req ManageRequest) {
	action := "generic"
	params := model.AuditFields{
		"target_user_id":  req.Id,
		"mode":            req.Mode,
		"requested_quota": req.Value,
	}
	switch req.Mode {
	case "add":
		action = "user.quota_add"
	case "subtract":
		action = "user.quota_subtract"
	case "override":
		action = "user.quota_override"
	default:
		params["action"] = "add_quota"
		params["method"] = c.Request.Method
		params["route"] = c.FullPath()
	}
	success := false
	defer func() {
		content := auditContentEN(action, params)
		if !success {
			// Failed requests have no committed balance changes to render.
			content = "Failed user quota adjustment"
		}
		model.RecordOperationAuditLog(c.GetInt("id"), c.GetInt("role"), content, c.ClientIP(), action, params,
			auditOperatorInfo(c), &model.AuditRequestInfo{
				Method: c.Request.Method, Route: c.FullPath(), Status: c.Writer.Status(), Success: success,
			}, c)
		markAuditLogged(c)
	}()

	idempotencyKey, err := parseIdempotencyKeyHeader(c.Request.Header.Values("Idempotency-Key"))
	if err != nil {
		params["failure_reason"] = "invalid_idempotency_key"
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}

	adjustment, err := model.AdjustUserQuotaWithIdempotency(req.Id, c.GetInt("role"), req.Mode, req.Value, idempotencyKey)
	if err != nil {
		switch {
		case errors.Is(err, model.ErrIdempotencyKeyConflict):
			params["failure_reason"] = "idempotency_key_conflict"
			common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("Idempotency-Key has already been used with different parameters"))
		case errors.Is(err, model.ErrInvalidUserQuotaAdjustment):
			params["failure_reason"] = "invalid_parameters"
			if (req.Mode == "add" || req.Mode == "subtract") && req.Value <= 0 {
				common.ApiErrorT(c, "Quota change amount cannot be zero")
			} else {
				common.ApiErrorT(c, "Invalid parameters")
			}
		case errors.Is(err, model.ErrUserQuotaPermission):
			params["failure_reason"] = "permission_denied"
			common.ApiErrorT(c, "No permission to update users of same or higher permission level")
		case errors.Is(err, gorm.ErrRecordNotFound):
			params["failure_reason"] = "target_not_found"
			common.ApiErrorT(c, "User does not exist")
		case errors.Is(err, model.ErrWalletQuotaLimitExceeded):
			params["failure_reason"] = "quota_limit_exceeded"
			common.ApiError(c, err)
		default:
			params["failure_reason"] = "database_error"
			common.ApiError(c, err)
		}
		return
	}

	params["target_username"] = adjustment.Username
	params["from"] = adjustment.Before
	params["to"] = adjustment.After
	if req.Mode != "override" {
		params["quota"] = req.Value
	}
	success = true
	if adjustment.Replayed {
		params["replayed"] = true
		c.Header("Idempotent-Replayed", "true")
		c.JSON(http.StatusOK, gin.H{"success": true, "message": ""})
		return
	}
	operation := model.AuditOperation{Action: action, Params: params}
	model.RecordLogWithAdminInfo(adjustment.UserID, model.LogTypeTopup,
		auditContentEN(action, params), auditOperatorInfo(c), &operation, c)
	c.JSON(http.StatusOK, gin.H{"success": true, "message": ""})
}
