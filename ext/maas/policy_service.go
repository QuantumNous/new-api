package maas

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// Canonical sentinel error aliases for the MaaS project model policy service.
var (
	ErrPolicyNotFound        = ErrNotFound
	ErrPolicyInvalidInput    = ErrInvalidInput
	ErrPolicyVersionConflict = ErrVersionConflict
)

// PolicyService implements MaaS M01-M03 project model policy management and dynamic access queries.
type PolicyService struct {
	db  *gorm.DB
	now func() int64
}

// NewPolicyService constructs a PolicyService backed by db.
func NewPolicyService(db *gorm.DB) *PolicyService {
	return &PolicyService{
		db:  db,
		now: func() int64 { return time.Now().Unix() },
	}
}

func (s *PolicyService) currentTime() int64 {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now().Unix()
}

func (s *PolicyService) requireDB(ctx context.Context) (*gorm.DB, error) {
	if s == nil || s.db == nil {
		return nil, ErrMaaSUnavailable
	}
	return s.db.WithContext(ctx), nil
}

// ProjectModelPolicyView is the M01 response representation for a project model policy.
type ProjectModelPolicyView struct {
	ModelID            string              `json:"model_id"`
	PublicModelID      string              `json:"public_model_id"`
	OperationScenarios []OperationScenario `json:"operation_scenarios"`
	Limits             string              `json:"limits"`
	Status             string              `json:"status"`
	Version            int64               `json:"version"`
	CreatedAt          int64               `json:"created_at"`
	UpdatedAt          int64               `json:"updated_at"`
}

// UpsertProjectModelPolicyInput defines inputs for M02 policy upsert.
// Policies are bound strictly to (project_id, catalog_model_id), never to revision_id or preview_generation.
type UpsertProjectModelPolicyInput struct {
	OrganizationID     int64
	ProjectID          int64
	ModelPublicID      string
	OperationScenarios []OperationScenario
	Limits             string
	Status             string
	ExpectedVersion    int64
}

// ProjectModelAccessView is the M03 response shape for project model access and dynamic effective scenarios.
type ProjectModelAccessView = ModelCapabilitiesView

// ListProjectModelPolicies lists all model policies scoped to (orgID, projectID) (M01).
func (s *PolicyService) ListProjectModelPolicies(ctx context.Context, actorUserID int, orgID, projectID int64) ([]ProjectModelPolicyView, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if actorUserID <= 0 {
		return nil, ErrUnauthorized
	}
	if orgID <= 0 || projectID <= 0 {
		return nil, ErrPolicyNotFound
	}
	if err := verifyActiveOrgAndProject(ctx, db, orgID, projectID); err != nil {
		return nil, err
	}
	orgRole, err := ResolveOrgRole(db, orgID, actorUserID)
	if err != nil {
		return nil, err
	}
	projectRole, err := ResolveProjectRole(db, orgID, projectID, actorUserID)
	if err != nil {
		return nil, err
	}
	if !CanViewProject(orgRole, projectRole) {
		return nil, ErrPolicyNotFound
	}

	var policies []ProjectModelPolicy
	if err := db.
		Where("organization_id = ? AND project_id = ?", orgID, projectID).
		Order("id ASC").
		Find(&policies).Error; err != nil {
		return nil, fmt.Errorf("%w: list project model policies: %v", ErrMaaSUnavailable, err)
	}
	if len(policies) == 0 {
		return []ProjectModelPolicyView{}, nil
	}

	modelIDs := make([]int64, len(policies))
	for i, pol := range policies {
		modelIDs[i] = pol.CatalogModelID
	}
	var models []CatalogModel
	if err := db.Where("id IN ?", modelIDs).Find(&models).Error; err != nil {
		return nil, fmt.Errorf("%w: load policy catalog models: %v", ErrMaaSUnavailable, err)
	}
	modelByID := make(map[int64]CatalogModel, len(models))
	for _, m := range models {
		modelByID[m.ID] = m
	}

	views := make([]ProjectModelPolicyView, 0, len(policies))
	for _, pol := range policies {
		scenarios, err := pol.ParseOperationScenarios()
		if err != nil {
			return nil, fmt.Errorf("%w: parse policy scenarios: %v", ErrMaaSUnavailable, err)
		}
		m := modelByID[pol.CatalogModelID]
		views = append(views, ProjectModelPolicyView{
			ModelID:            m.PublicID,
			PublicModelID:      m.PublicModelID,
			OperationScenarios: scenarios,
			Limits:             pol.Limits,
			Status:             pol.Status,
			Version:            pol.Version,
			CreatedAt:          pol.CreatedAt,
			UpdatedAt:          pol.UpdatedAt,
		})
	}
	return views, nil
}

// UpsertProjectModelPolicy creates or updates a project model policy bound to (project_id, catalog_model_id) (M02).
// It resolves the governing revision by preferring the published active_revision_id and falling back to
// the validated preview_revision_id when active_revision_id is unset (returning ErrPreviewRevisionNotReady
// if neither is ready), checks that declared operation_scenarios are a subset of the governing revision's
// declared scenarios (without requiring trusted evidence), performs version CAS on updates, and atomically
// increments maas_projects.policy_version in the same transaction.
func (s *PolicyService) UpsertProjectModelPolicy(ctx context.Context, actorUserID int, input UpsertProjectModelPolicyInput) (*ProjectModelPolicy, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if actorUserID <= 0 {
		return nil, ErrUnauthorized
	}
	if input.OrganizationID <= 0 || input.ProjectID <= 0 {
		return nil, ErrPolicyNotFound
	}
	orgRole, err := ResolveOrgRole(db, input.OrganizationID, actorUserID)
	if err != nil {
		return nil, err
	}
	projectRole, err := ResolveProjectRole(db, input.OrganizationID, input.ProjectID, actorUserID)
	if err != nil {
		return nil, err
	}
	if !CanManageProject(orgRole, projectRole) {
		return nil, ErrForbidden
	}

	modelPublicID := strings.TrimSpace(input.ModelPublicID)
	if modelPublicID == "" {
		return nil, fmt.Errorf("%w: model_id must not be empty", ErrPolicyInvalidInput)
	}
	status := strings.TrimSpace(input.Status)
	if status == "" {
		status = PolicyStatusActive
	}
	if !IsValidPolicyStatus(status) {
		return nil, fmt.Errorf("%w: invalid policy status %q", ErrPolicyInvalidInput, status)
	}
	limits := strings.TrimSpace(input.Limits)
	if limits != "" {
		var limitsObj map[string]any
		if err := common.UnmarshalJsonStr(limits, &limitsObj); err != nil || limitsObj == nil {
			return nil, fmt.Errorf("%w: limits must be a valid JSON object", ErrPolicyInvalidInput)
		}
		canonicalLimits, err := marshalCanonicalJSON(limitsObj)
		if err != nil {
			return nil, fmt.Errorf("%w: canonicalize limits: %v", ErrPolicyInvalidInput, err)
		}
		limits = canonicalLimits
	}

	normalizedScenarios, err := NormalizeOperationScenarios(input.OperationScenarios)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrPolicyInvalidInput, err)
	}
	encodedScenarios, err := MarshalOperationScenarios(normalizedScenarios)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrPolicyInvalidInput, err)
	}

	var result ProjectModelPolicy
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := verifyActiveOrgAndProject(ctx, tx, input.OrganizationID, input.ProjectID); err != nil {
			return err
		}

		var model CatalogModel
		if err := tx.Where("public_id = ? AND status = ?", modelPublicID, CatalogStatusActive).First(&model).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrPolicyNotFound
			}
			return fmt.Errorf("%w: load catalog model: %v", ErrMaaSUnavailable, err)
		}

		var prod ModelProduct
		if err := tx.Where("id = ? AND status = ?", model.ProductID, CatalogStatusActive).First(&prod).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrPolicyNotFound
			}
			return fmt.Errorf("%w: load model product: %v", ErrMaaSUnavailable, err)
		}

		var governingRev ModelRevision
		switch {
		case model.ActiveRevisionID > 0:
			if err := tx.Where("id = ? AND catalog_model_id = ? AND lifecycle = ?",
				model.ActiveRevisionID, model.ID, RevisionLifecyclePublished).
				First(&governingRev).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrPreviewRevisionNotReady
				}
				return fmt.Errorf("%w: load active revision: %v", ErrMaaSUnavailable, err)
			}
		case model.PreviewRevisionID > 0:
			if err := tx.Where("id = ? AND catalog_model_id = ? AND lifecycle = ?",
				model.PreviewRevisionID, model.ID, RevisionLifecycleValidated).
				First(&governingRev).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrPreviewRevisionNotReady
				}
				return fmt.Errorf("%w: load preview revision: %v", ErrMaaSUnavailable, err)
			}
		default:
			return ErrPreviewRevisionNotReady
		}

		validatedSchema, err := ValidateCapabilitySchema(governingRev.SchemaVersion, governingRev.CapabilitySchema)
		if err != nil || governingRev.SchemaHash != validatedSchema.SchemaHash {
			return ErrPreviewRevisionNotReady
		}
		if !IsOperationScenarioSubset(normalizedScenarios, validatedSchema.OperationScenarios) {
			return fmt.Errorf("%w: policy operation_scenarios must be a subset of governing revision declared scenarios", ErrPolicyInvalidInput)
		}

		now := s.currentTime()
		var existing ProjectModelPolicy
		findErr := tx.Where("project_id = ? AND catalog_model_id = ?", input.ProjectID, model.ID).First(&existing).Error
		if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return fmt.Errorf("%w: load project model policy: %v", ErrMaaSUnavailable, findErr)
		}

		if errors.Is(findErr, gorm.ErrRecordNotFound) {
			if input.ExpectedVersion != 0 {
				return ErrPolicyVersionConflict
			}
			created := ProjectModelPolicy{
				OrganizationID:     input.OrganizationID,
				ProjectID:          input.ProjectID,
				CatalogModelID:     model.ID,
				OperationScenarios: encodedScenarios,
				Limits:             limits,
				Status:             status,
				Version:            1,
				CreatedAt:          now,
				UpdatedAt:          now,
			}
			if err := tx.Create(&created).Error; err != nil {
				if isUniqueConstraintError(err) {
					return ErrPolicyVersionConflict
				}
				return fmt.Errorf("%w: create project model policy: %v", ErrMaaSUnavailable, err)
			}
			result = created
		} else {
			if existing.OrganizationID != input.OrganizationID {
				return ErrPolicyNotFound
			}
			if input.ExpectedVersion <= 0 {
				return fmt.Errorf("%w: expected_version must be > 0 when updating an existing policy", ErrPolicyInvalidInput)
			}
			res := tx.Model(&ProjectModelPolicy{}).
				Where("id = ? AND organization_id = ? AND project_id = ? AND version = ?",
					existing.ID, input.OrganizationID, input.ProjectID, input.ExpectedVersion).
				Updates(map[string]any{
					"operation_scenarios": encodedScenarios,
					"limits":              limits,
					"status":              status,
					"version":             gorm.Expr("version + 1"),
					"updated_at":          now,
				})
			if res.Error != nil {
				return fmt.Errorf("%w: update project model policy: %v", ErrMaaSUnavailable, res.Error)
			}
			if res.RowsAffected == 0 {
				return ErrPolicyVersionConflict
			}
			if err := tx.Where("id = ?", existing.ID).First(&result).Error; err != nil {
				return fmt.Errorf("%w: reload project model policy: %v", ErrMaaSUnavailable, err)
			}
		}

		projRes := tx.Model(&Project{}).
			Where("id = ? AND organization_id = ?", input.ProjectID, input.OrganizationID).
			Updates(map[string]any{
				"policy_version": gorm.Expr("policy_version + 1"),
				"updated_at":     now,
			})
		if projRes.Error != nil {
			return fmt.Errorf("%w: bump project policy_version: %v", ErrMaaSUnavailable, projRes.Error)
		}
		if projRes.RowsAffected == 0 {
			return ErrPolicyNotFound
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// GetProjectModelAccess returns catalog_visible, project_allowed, current preview revision,
// dynamically intersected operation_scenarios, callable=false, and not_ready_reasons (M03).
// Session principals are authorized via ResolveOrgRole/ResolveProjectRole/CanViewProject;
// project key principals additionally intersect effective scenarios with their key scopes.
func (s *PolicyService) GetProjectModelAccess(
	ctx context.Context,
	principal MaaSPrincipal,
	modelPublicID string,
	now int64,
) (*ProjectModelAccessView, error) {
	db, err := s.requireDB(ctx)
	if err != nil {
		return nil, err
	}
	if now <= 0 {
		now = s.currentTime()
	}
	if err := verifyProjectReadPrincipal(ctx, db, principal); err != nil {
		return nil, err
	}

	var keyScopes []KeyModelScope
	applyKeyScope := false
	if principal.IsProjectKey() {
		applyKeyScope = true
		keyScopes = principal.Scopes
	}

	return evaluateProjectModelAccess(
		ctx,
		db,
		principal.OrganizationID,
		principal.ProjectID,
		modelPublicID,
		keyScopes,
		applyKeyScope,
		now,
	)
}

func verifyActiveOrgAndProject(ctx context.Context, db *gorm.DB, orgID, projectID int64) error {
	var org Organization
	if err := db.WithContext(ctx).
		Where("id = ? AND status = ?", orgID, StatusActive).
		First(&org).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrPolicyNotFound
		}
		return fmt.Errorf("%w: load organization: %v", ErrMaaSUnavailable, err)
	}
	var proj Project
	if err := db.WithContext(ctx).
		Where("id = ? AND organization_id = ? AND status = ?", projectID, orgID, StatusActive).
		First(&proj).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrPolicyNotFound
		}
		return fmt.Errorf("%w: load project: %v", ErrMaaSUnavailable, err)
	}
	return nil
}
