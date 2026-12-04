package maas

import (
	"errors"
	"net/http"
	"strings"

	"gorm.io/gorm"
)

// Unified MaaS business sentinel errors.
var (
	ErrNotFound           = errors.New("maas resource not found")
	ErrForbidden          = errors.New("maas operation forbidden")
	ErrConflict           = errors.New("maas resource conflict")
	ErrVersionConflict    = errors.New("maas version conflict")
	ErrInvalidInput       = errors.New("maas invalid input")
	ErrUnauthorized       = errors.New("maas unauthorized")
	ErrKeyRevoked         = errors.New("maas project key revoked")
	ErrKeyExpired         = errors.New("maas project key expired")
	ErrPricingNotReady    = errors.New("maas pricing not ready")
	ErrPreviewNotReady    = errors.New("maas preview revision not ready")
	ErrInvocationNotReady = errors.New("maas invocation not ready")
	ErrMaaSUnavailable    = errors.New("maas unavailable")
)

// ErrorCode maps a MaaS sentinel error (including wrapped errors) to its stable machine-readable code.
func ErrorCode(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, ErrNotFound):
		return "not_found"
	case errors.Is(err, ErrForbidden):
		return "forbidden"
	case errors.Is(err, ErrVersionConflict):
		return "version_conflict"
	case errors.Is(err, ErrPricingNotReady):
		return "pricing_not_ready"
	case errors.Is(err, ErrPreviewNotReady):
		return "preview_revision_not_ready"
	case errors.Is(err, ErrConflict):
		return "conflict"
	case errors.Is(err, ErrInvalidInput):
		return "invalid_input"
	case errors.Is(err, ErrKeyRevoked):
		return "key_revoked"
	case errors.Is(err, ErrKeyExpired):
		return "key_expired"
	case errors.Is(err, ErrUnauthorized):
		return "unauthorized"
	case errors.Is(err, ErrInvocationNotReady):
		return "invocation_not_ready"
	case errors.Is(err, ErrMaaSUnavailable):
		return "maas_unavailable"
	default:
		return "internal_error"
	}
}

// HTTPStatus maps a MaaS sentinel error (including wrapped errors) to its HTTP status code.
func HTTPStatus(err error) int {
	if err == nil {
		return http.StatusOK
	}
	switch {
	case errors.Is(err, ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrForbidden):
		return http.StatusForbidden
	case errors.Is(err, ErrVersionConflict),
		errors.Is(err, ErrConflict),
		errors.Is(err, ErrPricingNotReady),
		errors.Is(err, ErrPreviewNotReady):
		return http.StatusConflict
	case errors.Is(err, ErrInvalidInput):
		return http.StatusBadRequest
	case errors.Is(err, ErrUnauthorized),
		errors.Is(err, ErrKeyRevoked),
		errors.Is(err, ErrKeyExpired):
		return http.StatusUnauthorized
	case errors.Is(err, ErrInvocationNotReady),
		errors.Is(err, ErrMaaSUnavailable):
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

func isUniqueConstraintError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") ||
		strings.Contains(msg, "duplicate entry") ||
		strings.Contains(msg, "duplicate key") ||
		strings.Contains(msg, "sqlstate 23505") ||
		strings.Contains(msg, "error 1062")
}
