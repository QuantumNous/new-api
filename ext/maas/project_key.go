package maas

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	// ProjectKeyPrefix identifies isolated MaaS project service keys.
	ProjectKeyPrefix = "sk-maas_"

	// ProjectKeyRandomBytes is the entropy size (32 bytes = 64 lowercase hex chars).
	ProjectKeyRandomBytes = 32

	// ProjectKeyDisplayPrefixLen is the safe display prefix length ("sk-maas_" + 8 hex chars).
	ProjectKeyDisplayPrefixLen = 16

	// DefaultProjectKeyTTL is the default 90-day validity window for newly issued keys.
	DefaultProjectKeyTTL = 90 * 24 * time.Hour

	// DefaultProjectKeyTTLSeconds is the default 90-day TTL in Unix seconds.
	DefaultProjectKeyTTLSeconds int64 = 90 * 24 * 60 * 60
)

// ProjectKey status values.
const (
	ProjectKeyStatusActive  = "active"
	ProjectKeyStatusRevoked = "revoked"
)

var validProjectKeyStatuses = []string{ProjectKeyStatusActive, ProjectKeyStatusRevoked}

// IsValidProjectKeyStatus reports whether status is an allowed project key status.
func IsValidProjectKeyStatus(status string) bool {
	return slices.Contains(validProjectKeyStatuses, status)
}

// ProjectKey represents an isolated project service credential (table: maas_project_keys).
// Plaintext keys are never stored; only SHA-256 hash and safe display prefix are persisted.
// ExpiresAt == 0 means the key never expires.
type ProjectKey struct {
	ID             int64  `json:"id" gorm:"primaryKey"`
	PublicID       string `json:"public_id" gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_key_public_id"`
	OrganizationID int64  `json:"organization_id" gorm:"not null;index:idx_maas_key_org_proj_status,priority:1"`
	ProjectID      int64  `json:"project_id" gorm:"not null;index:idx_maas_key_org_proj_status,priority:2"`
	Name           string `json:"name" gorm:"type:varchar(128);not null"`
	KeyHash        string `json:"-" gorm:"type:varchar(64);not null;uniqueIndex:idx_maas_key_hash"`
	KeyPrefix      string `json:"key_prefix" gorm:"type:varchar(24);not null"`
	Scopes         string `json:"scopes" gorm:"type:text"`
	Status         string `json:"status" gorm:"type:varchar(24);not null;index:idx_maas_key_org_proj_status,priority:3"`
	ExpiresAt      int64  `json:"expires_at" gorm:"type:bigint;not null"`
	Version        int64  `json:"version" gorm:"not null"`
	CreatedBy      int    `json:"created_by" gorm:"not null"`
	CreatedAt      int64  `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt      int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (ProjectKey) TableName() string {
	return "maas_project_keys"
}

func (k *ProjectKey) BeforeCreate(_ *gorm.DB) error {
	if k.Version == 0 {
		k.Version = 1
	}
	if k.Status == "" {
		k.Status = ProjectKeyStatusActive
	}
	return nil
}

// GenerateProjectKey creates a new sk-maas_ credential along with its SHA-256 hash and display prefix.
func GenerateProjectKey() (rawKey string, keyHash string, displayPrefix string, err error) {
	var buf [ProjectKeyRandomBytes]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", "", "", fmt.Errorf("generate project key entropy: %w", err)
	}
	rawKey = ProjectKeyPrefix + hex.EncodeToString(buf[:])
	keyHash = SHA256Hex(rawKey)
	displayPrefix = rawKey[:ProjectKeyDisplayPrefixLen]
	return rawKey, keyHash, displayPrefix, nil
}

// IsWellFormedProjectKey reports whether rawKey matches sk-maas_ followed by 64 lowercase hex chars.
func IsWellFormedProjectKey(rawKey string) bool {
	body, ok := strings.CutPrefix(rawKey, ProjectKeyPrefix)
	if !ok || len(body) != ProjectKeyRandomBytes*2 {
		return false
	}
	for i := range len(body) {
		c := body[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// DefaultProjectKeyExpiresAt returns the default 90-day expiry timestamp relative to now (Unix seconds).
func DefaultProjectKeyExpiresAt(now int64) int64 {
	return now + DefaultProjectKeyTTLSeconds
}

// IsExpired reports whether the key has expired at now (Unix seconds). ExpiresAt == 0 never expires.
func (k *ProjectKey) IsExpired(now int64) bool {
	return k.ExpiresAt > 0 && now >= k.ExpiresAt
}

// ParseScopes decodes the stored scopes JSON array using common.UnmarshalJsonStr.
func (k *ProjectKey) ParseScopes() ([]KeyModelScope, error) {
	if strings.TrimSpace(k.Scopes) == "" {
		return []KeyModelScope{}, nil
	}
	var scopes []KeyModelScope
	if err := common.UnmarshalJsonStr(k.Scopes, &scopes); err != nil {
		return nil, fmt.Errorf("decode project key scopes: %w", err)
	}
	if scopes == nil {
		return []KeyModelScope{}, nil
	}
	return scopes, nil
}

// SetScopes validates, normalizes, and encodes scopes into the JSON text column using common.Marshal.
func (k *ProjectKey) SetScopes(scopes []KeyModelScope) error {
	seenModels := make(map[string]struct{}, len(scopes))
	normalized := make([]KeyModelScope, 0, len(scopes))
	for _, scope := range scopes {
		modelID := strings.TrimSpace(scope.ModelID)
		if modelID == "" {
			return fmt.Errorf("project key scope model_id must not be empty")
		}
		if _, dup := seenModels[modelID]; dup {
			return fmt.Errorf("duplicate project key scope for model_id %q", modelID)
		}
		scenarios, err := NormalizeOperationScenarios(scope.OperationScenarios)
		if err != nil {
			return fmt.Errorf("invalid operation_scenarios for model_id %q: %w", modelID, err)
		}
		seenModels[modelID] = struct{}{}
		normalized = append(normalized, KeyModelScope{
			ModelID:            modelID,
			OperationScenarios: scenarios,
		})
	}
	encoded, err := common.Marshal(normalized)
	if err != nil {
		return fmt.Errorf("encode project key scopes: %w", err)
	}
	k.Scopes = string(encoded)
	return nil
}
