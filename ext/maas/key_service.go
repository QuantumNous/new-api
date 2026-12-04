package maas

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

// ProjectKeyView exposes masked project key metadata without KeyHash or plaintext RawKey.
type ProjectKeyView struct {
	PublicID       string          `json:"public_id"`
	OrganizationID int64           `json:"organization_id"`
	ProjectID      int64           `json:"project_id"`
	Name           string          `json:"name"`
	KeyPrefix      string          `json:"key_prefix"`
	Scopes         []KeyModelScope `json:"scopes"`
	Status         string          `json:"status"`
	ExpiresAt      int64           `json:"expires_at"`
	Version        int64           `json:"version"`
	CreatedBy      int             `json:"created_by"`
	CreatedAt      int64           `json:"created_at"`
	UpdatedAt      int64           `json:"updated_at"`
}

// CreateProjectKeyResult returns the newly created key's masked metadata and its one-time plaintext RawKey.
type CreateProjectKeyResult struct {
	Key    ProjectKeyView `json:"key"`
	RawKey string         `json:"raw_key"`
}

// CreateProjectKeyInput is the input for K02 CreateProjectKey.
// ExpiresAt nil defaults to 90 days; *ExpiresAt == 0 means never expires.
type CreateProjectKeyInput struct {
	Name      string          `json:"name"`
	ExpiresAt *int64          `json:"expires_at,omitempty"`
	Scopes    []KeyModelScope `json:"scopes"`
}

// UpdateProjectKeyInput is the input for K04 UpdateProjectKey.
type UpdateProjectKeyInput struct {
	Name            *string          `json:"name,omitempty"`
	ExpiresAt       *int64           `json:"expires_at,omitempty"`
	Scopes          *[]KeyModelScope `json:"scopes,omitempty"`
	ExpectedVersion int64            `json:"expected_version"`
}

// KeyService implements MaaS project key lifecycle (K01–K05) and authoritative primary-DB authentication.
type KeyService struct {
	db  *gorm.DB
	now func() int64
}

// NewKeyService creates a KeyService backed by the authoritative primary DB.
func NewKeyService(db *gorm.DB) *KeyService {
	return &KeyService{
		db:  db,
		now: func() int64 { return time.Now().Unix() },
	}
}

func (s *KeyService) currentUnix() int64 {
	if s.now != nil {
		return s.now()
	}
	return time.Now().Unix()
}

func (s *KeyService) requireDB(ctx context.Context) (*gorm.DB, error) {
	if s == nil || s.db == nil {
		return nil, ErrMaaSUnavailable
	}
	return s.db.WithContext(ctx), nil
}

func toProjectKeyView(key ProjectKey) (*ProjectKeyView, error) {
	scopes, err := key.ParseScopes()
	if err != nil {
		return nil, fmt.Errorf("%w: parse key scopes: %v", ErrMaaSUnavailable, err)
	}
	return &ProjectKeyView{
		PublicID:       key.PublicID,
		OrganizationID: key.OrganizationID,
		ProjectID:      key.ProjectID,
		Name:           key.Name,
		KeyPrefix:      key.KeyPrefix,
		Scopes:         scopes,
		Status:         key.Status,
		ExpiresAt:      key.ExpiresAt,
		Version:        key.Version,
		CreatedBy:      key.CreatedBy,
		CreatedAt:      key.CreatedAt,
		UpdatedAt:      key.UpdatedAt,
	}, nil
}

func resolveKeyExpiry(requested *int64, now int64, defaultIfNil bool) (int64, error) {
	if requested == nil {
		if defaultIfNil {
			return DefaultProjectKeyExpiresAt(now), nil
		}
		return 0, nil
	}
	val := *requested
	if val < 0 {
		return 0, fmt.Errorf("%w: expires_at must be 0 (never) or a future unix timestamp", ErrInvalidInput)
	}
	if val > 0 && val <= now {
		return 0, fmt.Errorf("%w: expires_at must be in the future", ErrInvalidInput)
	}
	return val, nil
}

// validateKeyScopesAgainstPolicies verifies that every declared KeyModelScope references an active
// CatalogModel and is a subset of an active ProjectModelPolicy for (orgID, projectID).
// Per v5.0 baseline, valid declarations are allowed even when trusted contract_test evidence is absent.
func validateKeyScopesAgainstPolicies(tx *gorm.DB, orgID, projectID int64, scopes []KeyModelScope) ([]KeyModelScope, error) {
	if len(scopes) == 0 {
		return []KeyModelScope{}, nil
	}

	seenModels := make(map[string]struct{}, len(scopes))
	normalized := make([]KeyModelScope, 0, len(scopes))

	for _, scope := range scopes {
		modelPublicID := strings.TrimSpace(scope.ModelID)
		if modelPublicID == "" {
			return nil, fmt.Errorf("%w: scope model_id must not be empty", ErrInvalidInput)
		}
		if _, dup := seenModels[modelPublicID]; dup {
			return nil, fmt.Errorf("%w: duplicate scope for model_id %q", ErrInvalidInput, modelPublicID)
		}

		scenarios, err := NormalizeOperationScenarios(scope.OperationScenarios)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid operation_scenarios for model_id %q: %v", ErrInvalidInput, modelPublicID, err)
		}

		var catalogModel CatalogModel
		if err := tx.Where("public_id = ?", modelPublicID).First(&catalogModel).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, fmt.Errorf("%w: model %q not found", ErrInvalidInput, modelPublicID)
			}
			return nil, fmt.Errorf("%w: load catalog model: %v", ErrMaaSUnavailable, err)
		}
		if catalogModel.Status != CatalogStatusActive {
			return nil, fmt.Errorf("%w: model %q is not active", ErrInvalidInput, modelPublicID)
		}

		var policy ProjectModelPolicy
		if err := tx.Where("organization_id = ? AND project_id = ? AND catalog_model_id = ? AND status = ?",
			orgID, projectID, catalogModel.ID, PolicyStatusActive).First(&policy).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, fmt.Errorf("%w: model %q is not authorized by active project policy", ErrInvalidInput, modelPublicID)
			}
			return nil, fmt.Errorf("%w: load project model policy: %v", ErrMaaSUnavailable, err)
		}

		policyScenarios, err := policy.ParseOperationScenarios()
		if err != nil {
			return nil, fmt.Errorf("%w: parse project model policy scenarios: %v", ErrMaaSUnavailable, err)
		}
		if !IsOperationScenarioSubset(scenarios, policyScenarios) {
			return nil, fmt.Errorf("%w: requested operation_scenarios for model %q exceed project policy", ErrInvalidInput, modelPublicID)
		}

		seenModels[modelPublicID] = struct{}{}
		normalized = append(normalized, KeyModelScope{
			ModelID:            modelPublicID,
			OperationScenarios: scenarios,
		})
	}

	return normalized, nil
}

// ListProjectKeys (K01) lists masked project key metadata for a project.
func (s *KeyService) ListProjectKeys(ctx context.Context, actorUserID int, projectPublicID string, page PageRequest) ([]ProjectKeyView, int64, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, 0, err
	}
	if actorUserID <= 0 {
		return nil, 0, ErrUnauthorized
	}

	org, proj, orgRole, projectRole, err := resolveProjectAccess(db, projectPublicID, actorUserID)
	if err != nil {
		return nil, 0, err
	}
	if !CanManageProjectKeys(orgRole, projectRole) {
		return nil, 0, ErrForbidden
	}

	_, size, offset := NormalizePage(page)
	base := db.Model(&ProjectKey{}).Where("organization_id = ? AND project_id = ?", org.ID, proj.ID)

	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: count project keys: %v", ErrMaaSUnavailable, err)
	}
	if total == 0 {
		return []ProjectKeyView{}, 0, nil
	}

	var keys []ProjectKey
	if err := base.Order("id ASC").Limit(size).Offset(offset).Find(&keys).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: list project keys: %v", ErrMaaSUnavailable, err)
	}

	views := make([]ProjectKeyView, 0, len(keys))
	for _, key := range keys {
		view, err := toProjectKeyView(key)
		if err != nil {
			return nil, 0, err
		}
		views = append(views, *view)
	}
	return views, total, nil
}

// CreateProjectKey (K02) validates scopes against active project policies, generates a new sk-maas_
// credential, persists only its SHA-256 hash and display prefix, and returns RawKey exactly once.
func (s *KeyService) CreateProjectKey(ctx context.Context, actorUserID int, projectPublicID string, input CreateProjectKeyInput) (*CreateProjectKeyResult, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if actorUserID <= 0 {
		return nil, ErrUnauthorized
	}

	org, proj, orgRole, projectRole, err := resolveProjectAccess(db, projectPublicID, actorUserID)
	if err != nil {
		return nil, err
	}
	if !CanManageProjectKeys(orgRole, projectRole) {
		return nil, ErrForbidden
	}

	name, err := validateTenantName(input.Name)
	if err != nil {
		return nil, err
	}
	now := s.currentUnix()
	expiresAt, err := resolveKeyExpiry(input.ExpiresAt, now, true)
	if err != nil {
		return nil, err
	}

	pubID, err := NewPublicID(PrefixProjectKey)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMaaSUnavailable, err)
	}
	rawKey, keyHash, keyPrefix, err := GenerateProjectKey()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMaaSUnavailable, err)
	}

	var created ProjectKey
	err = db.Transaction(func(tx *gorm.DB) error {
		var currentOrg Organization
		if err := tx.Where("id = ?", org.ID).First(&currentOrg).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load organization: %v", ErrMaaSUnavailable, err)
		}
		var currentProj Project
		if err := tx.Where("id = ? AND organization_id = ?", proj.ID, org.ID).First(&currentProj).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load project: %v", ErrMaaSUnavailable, err)
		}
		if currentOrg.Status != StatusActive || currentProj.Status != StatusActive {
			return fmt.Errorf("%w: organization and project must be active to issue keys", ErrConflict)
		}

		normalizedScopes, err := validateKeyScopesAgainstPolicies(tx, org.ID, proj.ID, input.Scopes)
		if err != nil {
			return err
		}

		created = ProjectKey{
			PublicID:       pubID,
			OrganizationID: org.ID,
			ProjectID:      proj.ID,
			Name:           name,
			KeyHash:        keyHash,
			KeyPrefix:      keyPrefix,
			Status:         ProjectKeyStatusActive,
			ExpiresAt:      expiresAt,
			Version:        1,
			CreatedBy:      actorUserID,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if err := created.SetScopes(normalizedScopes); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidInput, err)
		}
		if err := tx.Create(&created).Error; err != nil {
			if isUniqueConstraintError(err) {
				return ErrConflict
			}
			return fmt.Errorf("%w: create project key: %v", ErrMaaSUnavailable, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	view, err := toProjectKeyView(created)
	if err != nil {
		return nil, err
	}
	return &CreateProjectKeyResult{
		Key:    *view,
		RawKey: rawKey,
	}, nil
}

// GetProjectKey (K03) returns masked metadata for a single project key scoped to the project.
func (s *KeyService) GetProjectKey(ctx context.Context, actorUserID int, projectPublicID, keyPublicID string) (*ProjectKeyView, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if actorUserID <= 0 {
		return nil, ErrUnauthorized
	}

	org, proj, orgRole, projectRole, err := resolveProjectAccess(db, projectPublicID, actorUserID)
	if err != nil {
		return nil, err
	}
	if !CanManageProjectKeys(orgRole, projectRole) {
		return nil, ErrForbidden
	}

	keyID := strings.TrimSpace(keyPublicID)
	if keyID == "" {
		return nil, ErrNotFound
	}
	var key ProjectKey
	if err := db.Where("public_id = ? AND organization_id = ? AND project_id = ?",
		keyID, org.ID, proj.ID).First(&key).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: load project key: %v", ErrMaaSUnavailable, err)
	}
	return toProjectKeyView(key)
}

// UpdateProjectKey (K04) updates a project key's name, scopes, or expiry with expected_version CAS,
// re-validating scopes as a subset of active project model policies.
func (s *KeyService) UpdateProjectKey(ctx context.Context, actorUserID int, projectPublicID, keyPublicID string, input UpdateProjectKeyInput) (*ProjectKeyView, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if actorUserID <= 0 {
		return nil, ErrUnauthorized
	}
	if input.ExpectedVersion <= 0 {
		return nil, fmt.Errorf("%w: expected_version must be positive", ErrInvalidInput)
	}
	if input.Name == nil && input.ExpiresAt == nil && input.Scopes == nil {
		return nil, fmt.Errorf("%w: no updatable fields provided", ErrInvalidInput)
	}

	org, proj, orgRole, projectRole, err := resolveProjectAccess(db, projectPublicID, actorUserID)
	if err != nil {
		return nil, err
	}
	if !CanManageProjectKeys(orgRole, projectRole) {
		return nil, ErrForbidden
	}

	keyID := strings.TrimSpace(keyPublicID)
	if keyID == "" {
		return nil, ErrNotFound
	}

	now := s.currentUnix()
	var updated ProjectKey
	err = db.Transaction(func(tx *gorm.DB) error {
		var currentOrg Organization
		if err := tx.Where("id = ?", org.ID).First(&currentOrg).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load organization: %v", ErrMaaSUnavailable, err)
		}
		var currentProj Project
		if err := tx.Where("id = ? AND organization_id = ?", proj.ID, org.ID).First(&currentProj).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load project: %v", ErrMaaSUnavailable, err)
		}
		if currentOrg.Status != StatusActive || currentProj.Status != StatusActive {
			return fmt.Errorf("%w: organization and project must be active to update keys", ErrConflict)
		}

		var existing ProjectKey
		if err := tx.Where("public_id = ? AND organization_id = ? AND project_id = ?",
			keyID, org.ID, proj.ID).First(&existing).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load project key: %v", ErrMaaSUnavailable, err)
		}
		if existing.Status != ProjectKeyStatusActive {
			return fmt.Errorf("%w: revoked project key cannot be updated", ErrConflict)
		}

		updates := map[string]any{
			"version":    gorm.Expr("version + 1"),
			"updated_at": now,
		}
		if input.Name != nil {
			name, err := validateTenantName(*input.Name)
			if err != nil {
				return err
			}
			updates["name"] = name
		}
		if input.ExpiresAt != nil {
			expiresAt, err := resolveKeyExpiry(input.ExpiresAt, now, false)
			if err != nil {
				return err
			}
			updates["expires_at"] = expiresAt
		}
		if input.Scopes != nil {
			normalizedScopes, err := validateKeyScopesAgainstPolicies(tx, org.ID, proj.ID, *input.Scopes)
			if err != nil {
				return err
			}
			var tmp ProjectKey
			if err := tmp.SetScopes(normalizedScopes); err != nil {
				return fmt.Errorf("%w: %v", ErrInvalidInput, err)
			}
			updates["scopes"] = tmp.Scopes
		}

		res := tx.Model(&ProjectKey{}).
			Where("id = ? AND organization_id = ? AND project_id = ? AND version = ? AND status = ?",
				existing.ID, org.ID, proj.ID, input.ExpectedVersion, ProjectKeyStatusActive).
			Updates(updates)
		if res.Error != nil {
			return fmt.Errorf("%w: update project key: %v", ErrMaaSUnavailable, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrVersionConflict
		}
		return tx.Where("id = ?", existing.ID).First(&updated).Error
	})
	if err != nil {
		return nil, err
	}
	return toProjectKeyView(updated)
}

// RevokeProjectKey (K05) immediately revokes a project key using expected_version CAS with no MFA barrier.
func (s *KeyService) RevokeProjectKey(ctx context.Context, actorUserID int, projectPublicID, keyPublicID string, expectedVersion int64) (*ProjectKeyView, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if actorUserID <= 0 {
		return nil, ErrUnauthorized
	}
	if expectedVersion <= 0 {
		return nil, fmt.Errorf("%w: expected_version must be positive", ErrInvalidInput)
	}

	org, proj, orgRole, projectRole, err := resolveProjectAccess(db, projectPublicID, actorUserID)
	if err != nil {
		return nil, err
	}
	if !CanManageProjectKeys(orgRole, projectRole) {
		return nil, ErrForbidden
	}

	keyID := strings.TrimSpace(keyPublicID)
	if keyID == "" {
		return nil, ErrNotFound
	}

	now := s.currentUnix()
	var revoked ProjectKey
	err = db.Transaction(func(tx *gorm.DB) error {
		var existing ProjectKey
		if err := tx.Where("public_id = ? AND organization_id = ? AND project_id = ?",
			keyID, org.ID, proj.ID).First(&existing).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return fmt.Errorf("%w: load project key: %v", ErrMaaSUnavailable, err)
		}
		if existing.Status == ProjectKeyStatusRevoked {
			return ErrConflict
		}

		res := tx.Model(&ProjectKey{}).
			Where("id = ? AND organization_id = ? AND project_id = ? AND version = ? AND status = ?",
				existing.ID, org.ID, proj.ID, expectedVersion, ProjectKeyStatusActive).
			Updates(map[string]any{
				"status":     ProjectKeyStatusRevoked,
				"version":    gorm.Expr("version + 1"),
				"updated_at": now,
			})
		if res.Error != nil {
			return fmt.Errorf("%w: revoke project key: %v", ErrMaaSUnavailable, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrVersionConflict
		}
		return tx.Where("id = ?", existing.ID).First(&revoked).Error
	})
	if err != nil {
		return nil, err
	}
	return toProjectKeyView(revoked)
}

// AuthenticateProjectKey performs a fail-closed, real-time authoritative primary-DB check of rawKey.
// It validates key format, SHA-256 digest, active status, non-expiry, and active project/organization state.
func (s *KeyService) AuthenticateProjectKey(ctx context.Context, rawKey string) (*MaaSPrincipal, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if !IsWellFormedProjectKey(rawKey) {
		return nil, ErrUnauthorized
	}

	keyHash := SHA256Hex(rawKey)
	var key ProjectKey
	if err := db.Where("key_hash = ?", keyHash).First(&key).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUnauthorized
		}
		return nil, fmt.Errorf("%w: authenticate project key: %v", ErrMaaSUnavailable, err)
	}

	if key.Status == ProjectKeyStatusRevoked {
		return nil, ErrKeyRevoked
	}
	if key.Status != ProjectKeyStatusActive {
		return nil, ErrUnauthorized
	}

	now := s.currentUnix()
	if key.IsExpired(now) {
		return nil, ErrKeyExpired
	}

	var proj Project
	if err := db.Where("id = ? AND organization_id = ?", key.ProjectID, key.OrganizationID).First(&proj).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUnauthorized
		}
		return nil, fmt.Errorf("%w: load key project: %v", ErrMaaSUnavailable, err)
	}
	if proj.Status != StatusActive {
		return nil, ErrUnauthorized
	}

	var org Organization
	if err := db.Where("id = ?", key.OrganizationID).First(&org).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUnauthorized
		}
		return nil, fmt.Errorf("%w: load key organization: %v", ErrMaaSUnavailable, err)
	}
	if org.Status != StatusActive {
		return nil, ErrUnauthorized
	}

	scopes, err := key.ParseScopes()
	if err != nil {
		return nil, fmt.Errorf("%w: decode key scopes: %v", ErrUnauthorized, err)
	}

	return &MaaSPrincipal{
		Kind:           PrincipalKindProjectKey,
		ProjectKeyID:   key.ID,
		OrganizationID: key.OrganizationID,
		ProjectID:      key.ProjectID,
		Scopes:         scopes,
	}, nil
}
