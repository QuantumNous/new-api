package maas

import (
	"slices"

	"gorm.io/gorm"
)

// ProjectModelPolicy status values.
const (
	PolicyStatusActive   = "active"
	PolicyStatusDisabled = "disabled"
)

var validPolicyStatuses = []string{PolicyStatusActive, PolicyStatusDisabled}

// IsValidPolicyStatus reports whether status is an allowed project model policy status.
func IsValidPolicyStatus(status string) bool {
	return slices.Contains(validPolicyStatuses, status)
}

// ProjectModelPolicy binds a project's declared operation scenarios and limits to a catalog model
// (table: maas_project_model_policies). Per v5.0 baseline, it is decoupled from revision_id and
// preview_generation; effective scenarios are computed dynamically on read.
type ProjectModelPolicy struct {
	ID                 int64  `json:"id" gorm:"primaryKey"`
	OrganizationID     int64  `json:"organization_id" gorm:"not null;index:idx_maas_policy_org_proj_status,priority:1"`
	ProjectID          int64  `json:"project_id" gorm:"not null;uniqueIndex:idx_maas_policy_proj_model,priority:1;index:idx_maas_policy_org_proj_status,priority:2"`
	CatalogModelID     int64  `json:"catalog_model_id" gorm:"not null;uniqueIndex:idx_maas_policy_proj_model,priority:2"`
	OperationScenarios string `json:"operation_scenarios" gorm:"type:text"`
	Limits             string `json:"limits" gorm:"type:text"`
	Status             string `json:"status" gorm:"type:varchar(24);not null;index:idx_maas_policy_org_proj_status,priority:3"`
	Version            int64  `json:"version" gorm:"not null"`
	CreatedAt          int64  `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt          int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (ProjectModelPolicy) TableName() string {
	return "maas_project_model_policies"
}

func (p *ProjectModelPolicy) BeforeCreate(_ *gorm.DB) error {
	if p.Version == 0 {
		p.Version = 1
	}
	if p.Status == "" {
		p.Status = PolicyStatusActive
	}
	return nil
}

// ParseOperationScenarios decodes and validates the stored operation_scenarios JSON array.
func (p *ProjectModelPolicy) ParseOperationScenarios() ([]OperationScenario, error) {
	return UnmarshalOperationScenarios(p.OperationScenarios)
}

// SetOperationScenarios normalizes and encodes operation_scenarios into the JSON text column.
func (p *ProjectModelPolicy) SetOperationScenarios(scenarios []OperationScenario) error {
	encoded, err := MarshalOperationScenarios(scenarios)
	if err != nil {
		return err
	}
	p.OperationScenarios = encoded
	return nil
}
