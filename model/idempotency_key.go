package model

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	IdempotencyScopeUserManageQuota = "user_manage_add_quota"
	IdempotencyKeyDefaultTTL        = 24 * time.Hour
	MaxIdempotencyKeyLength         = 128
	maxIdempotencyTxAttempts        = 3
)

var ErrIdempotencyKeyConflict = errors.New("idempotency key reused with different parameters")

// IdempotencyKey stores a lowercase SHA-256 hex digest in idempotency_key so
// key equality is byte-sensitive even on case-insensitive MySQL collations.
type IdempotencyKey struct {
	Id             int64  `gorm:"primaryKey"`
	Scope          string `gorm:"type:varchar(64);not null;uniqueIndex:idx_idempotency_scope_key,priority:1"`
	IdempotencyKey string `gorm:"column:idempotency_key;type:varchar(64);not null;uniqueIndex:idx_idempotency_scope_key,priority:2"`
	OperatorRole   int    `gorm:"not null;default:0"`
	RequestHash    string `gorm:"type:varchar(64);not null"`
	ClaimToken     string `gorm:"type:varchar(64);not null"`
	BeforeQuota    int    `gorm:"not null"`
	AfterQuota     int    `gorm:"not null"`
	ExpiresAt      int64  `gorm:"not null;index"`
	CreatedAt      int64  `gorm:"not null"`
}

func (IdempotencyKey) TableName() string {
	return "idempotency_keys"
}

func idempotencyKeyDigest(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func quotaAdjustmentRequestHash(scope string, targetUserID int, mode string, value int) string {
	raw := fmt.Sprintf("%s|%d|%s|%d", scope, targetUserID, mode, value)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func isTransientIdempotencyTxError(err error) bool {
	if err == nil {
		return false
	}
	if unwrapped, ok := err.(interface{ Unwrap() []error }); ok {
		for _, inner := range unwrapped.Unwrap() {
			if isTransientIdempotencyTxError(inner) {
				return true
			}
		}
		return false
	}
	if unwrapped, ok := err.(interface{ Unwrap() error }); ok {
		if inner := unwrapped.Unwrap(); inner != nil {
			return isTransientIdempotencyTxError(inner)
		}
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "deadlock") ||
		strings.Contains(msg, "error 1213") ||
		strings.Contains(msg, "sqlstate 40p01") ||
		strings.Contains(msg, "sqlstate 40001")
}

func CleanupExpiredIdempotencyKeys(nowUnix int64) (int64, error) {
	if DB == nil {
		return 0, errors.New("database not initialized")
	}
	res := DB.Where("expires_at <= ?", nowUnix).Delete(&IdempotencyKey{})
	return res.RowsAffected, res.Error
}
