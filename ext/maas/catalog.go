package maas

import (
	"slices"

	"gorm.io/gorm"
)

// Catalog visibility values.
const (
	VisibilityPublic   = "public"
	VisibilityPrivate  = "private"
	VisibilityUnlisted = "unlisted"
)

// Catalog object status values.
const (
	CatalogStatusActive   = "active"
	CatalogStatusDisabled = "disabled"
	CatalogStatusArchived = "archived"
)

// ModelRevision lifecycle values.
const (
	RevisionLifecycleDraft      = "draft"
	RevisionLifecycleValidated  = "validated"
	RevisionLifecyclePublished  = "published"
	RevisionLifecycleDeprecated = "deprecated"
)

// EndpointBinding status values.
const (
	BindingStatusActive   = "active"
	BindingStatusDisabled = "disabled"
)

// CapabilityVerification evidence kinds and results.
const (
	EvidenceKindManualAttestation = "manual_attestation"
	EvidenceKindContractTest      = "contract_test"

	VerificationResultPassed = "passed"
	VerificationResultFailed = "failed"
)

var (
	validVisibilities        = []string{VisibilityPublic, VisibilityPrivate, VisibilityUnlisted}
	validCatalogStatuses     = []string{CatalogStatusActive, CatalogStatusDisabled, CatalogStatusArchived}
	validRevisionLifecycles  = []string{RevisionLifecycleDraft, RevisionLifecycleValidated, RevisionLifecyclePublished, RevisionLifecycleDeprecated}
	validBindingStatuses     = []string{BindingStatusActive, BindingStatusDisabled}
	validEvidenceKinds       = []string{EvidenceKindManualAttestation, EvidenceKindContractTest}
	validVerificationResults = []string{VerificationResultPassed, VerificationResultFailed}
)

// IsValidVisibility reports whether visibility is an allowed catalog visibility.
func IsValidVisibility(visibility string) bool {
	return slices.Contains(validVisibilities, visibility)
}

// IsValidCatalogStatus reports whether status is an allowed catalog status.
func IsValidCatalogStatus(status string) bool {
	return slices.Contains(validCatalogStatuses, status)
}

// IsValidRevisionLifecycle reports whether lifecycle is an allowed revision lifecycle.
func IsValidRevisionLifecycle(lifecycle string) bool {
	return slices.Contains(validRevisionLifecycles, lifecycle)
}

// IsValidBindingStatus reports whether status is an allowed endpoint binding status.
func IsValidBindingStatus(status string) bool {
	return slices.Contains(validBindingStatuses, status)
}

// IsValidEvidenceKind reports whether kind is an allowed verification evidence kind.
func IsValidEvidenceKind(kind string) bool {
	return slices.Contains(validEvidenceKinds, kind)
}

// IsValidVerificationResult reports whether result is an allowed verification result.
func IsValidVerificationResult(result string) bool {
	return slices.Contains(validVerificationResults, result)
}

// ModelProduct groups catalog models under a developer product family (table: maas_model_products).
type ModelProduct struct {
	ID                 int64  `json:"id" gorm:"primaryKey"`
	PublicID           string `json:"public_id" gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_product_public_id"`
	ProductKey         string `json:"product_key" gorm:"type:varchar(64);not null;uniqueIndex:idx_maas_product_key"`
	Name               string `json:"name" gorm:"type:varchar(128);not null"`
	DeveloperKey       string `json:"developer_key" gorm:"type:varchar(64);not null;index:idx_maas_product_dev"`
	Description        string `json:"description" gorm:"type:text"`
	RecommendedModelID int64  `json:"recommended_model_id" gorm:"not null"`
	Status             string `json:"status" gorm:"type:varchar(24);not null;index:idx_maas_product_status"`
	Version            int64  `json:"version" gorm:"not null"`
	CreatedAt          int64  `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt          int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (ModelProduct) TableName() string {
	return "maas_model_products"
}

func (p *ModelProduct) BeforeCreate(_ *gorm.DB) error {
	p.ProductKey = NormalizeASCIIKey(p.ProductKey)
	if p.Version == 0 {
		p.Version = 1
	}
	if p.Status == "" {
		p.Status = CatalogStatusActive
	}
	return nil
}

// CatalogModel represents a strict public model identity (table: maas_catalog_models).
// Per v5.0 baseline, preview_generation is removed; only PreviewRevisionID and ActiveRevisionID
// pointers are maintained with Version CAS.
type CatalogModel struct {
	ID                int64  `json:"id" gorm:"primaryKey"`
	PublicID          string `json:"public_id" gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_catalog_model_public_id"`
	PublicModelID     string `json:"public_model_id" gorm:"type:varchar(128);not null"`
	ModelKeyHash      string `json:"model_key_hash" gorm:"type:varchar(64);not null;uniqueIndex:idx_maas_catalog_model_key_hash"`
	ProductID         int64  `json:"product_id" gorm:"not null;index:idx_maas_catalog_model_prod_status,priority:1"`
	PreviewRevisionID int64  `json:"preview_revision_id" gorm:"not null"`
	ActiveRevisionID  int64  `json:"active_revision_id" gorm:"not null"`
	Visibility        string `json:"visibility" gorm:"type:varchar(24);not null"`
	Status            string `json:"status" gorm:"type:varchar(24);not null;index:idx_maas_catalog_model_prod_status,priority:2"`
	LegacyMetadataID  int64  `json:"legacy_metadata_id" gorm:"not null"`
	Version           int64  `json:"version" gorm:"not null"`
	CreatedAt         int64  `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt         int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (CatalogModel) TableName() string {
	return "maas_catalog_models"
}

func (m *CatalogModel) BeforeCreate(_ *gorm.DB) error {
	if m.Version == 0 {
		m.Version = 1
	}
	if m.Visibility == "" {
		m.Visibility = VisibilityPrivate
	}
	if m.Status == "" {
		m.Status = CatalogStatusActive
	}
	if m.ModelKeyHash == "" && m.PublicModelID != "" {
		m.ModelKeyHash = SHA256Hex(m.PublicModelID)
	}
	return nil
}

// ModelRevision stores a versioned capability contract for a CatalogModel (table: maas_model_revisions).
type ModelRevision struct {
	ID                  int64  `json:"id" gorm:"primaryKey"`
	PublicID            string `json:"public_id" gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_revision_public_id"`
	CatalogModelID      int64  `json:"catalog_model_id" gorm:"not null;uniqueIndex:idx_maas_revision_model_rev,priority:1"`
	Revision            string `json:"revision" gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_revision_model_rev,priority:2"`
	CapabilitySchema    string `json:"capability_schema" gorm:"type:text"`
	SchemaVersion       int    `json:"schema_version" gorm:"not null"`
	SchemaHash          string `json:"schema_hash" gorm:"type:varchar(64);not null"`
	SalePriceRevisionID int64  `json:"sale_price_revision_id" gorm:"not null;default:0"`
	Lifecycle           string `json:"lifecycle" gorm:"type:varchar(24);not null;index:idx_maas_revision_lifecycle"`
	Version             int64  `json:"version" gorm:"not null"`
	CreatedAt           int64  `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt           int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (ModelRevision) TableName() string {
	return "maas_model_revisions"
}

func (r *ModelRevision) BeforeCreate(_ *gorm.DB) error {
	r.Revision = NormalizeASCIIKey(r.Revision)
	if r.Version == 0 {
		r.Version = 1
	}
	if r.Lifecycle == "" {
		r.Lifecycle = RevisionLifecycleDraft
	}
	return nil
}

// EndpointBinding binds a ModelRevision to an upstream channel and subset of operation scenarios
// (table: maas_endpoint_bindings).
type EndpointBinding struct {
	ID                    int64  `json:"id" gorm:"primaryKey"`
	PublicID              string `json:"public_id" gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_binding_public_id"`
	RevisionID            int64  `json:"revision_id" gorm:"not null;index:idx_maas_binding_rev_status,priority:1"`
	OperationScenarios    string `json:"operation_scenarios" gorm:"type:text"`
	ChannelID             int    `json:"channel_id" gorm:"not null;index:idx_maas_binding_channel"`
	UpstreamModel         string `json:"upstream_model" gorm:"type:varchar(191);not null"`
	Protocol              string `json:"protocol" gorm:"type:varchar(48);not null"`
	PluginVersionID       int64  `json:"plugin_version_id" gorm:"not null"`
	ProviderNamespaceHash string `json:"provider_namespace_hash" gorm:"type:varchar(64);not null"`
	ExecutionConfig       string `json:"execution_config" gorm:"type:text"`
	ConfigFingerprint     string `json:"config_fingerprint" gorm:"type:varchar(64);not null"`
	CostPriceRevisionID   int64  `json:"cost_price_revision_id" gorm:"not null;default:0"`
	SubsidyApproved       int    `json:"subsidy_approved" gorm:"not null;default:0"`
	MaxCostPerOperation   int64  `json:"max_cost_per_operation" gorm:"type:bigint;not null;default:0"`
	Status                string `json:"status" gorm:"type:varchar(24);not null;index:idx_maas_binding_rev_status,priority:2"`
	Version               int64  `json:"version" gorm:"not null"`
	CreatedAt             int64  `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt             int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (EndpointBinding) TableName() string {
	return "maas_endpoint_bindings"
}

func (b *EndpointBinding) BeforeCreate(_ *gorm.DB) error {
	if b.Version == 0 {
		b.Version = 1
	}
	if b.Status == "" {
		b.Status = BindingStatusActive
	}
	return nil
}

// CapabilityVerification records append-only evidence for an EndpointBinding scenario
// (table: maas_capability_verifications).
type CapabilityVerification struct {
	ID                int64  `json:"id" gorm:"primaryKey"`
	BindingID         int64  `json:"binding_id" gorm:"not null;index:idx_maas_verif_binding_op_sc_time,priority:1"`
	Operation         string `json:"operation" gorm:"type:varchar(48);not null;index:idx_maas_verif_binding_op_sc_time,priority:2"`
	Scenario          string `json:"scenario" gorm:"type:varchar(48);not null;index:idx_maas_verif_binding_op_sc_time,priority:3"`
	ContractHash      string `json:"contract_hash" gorm:"type:varchar(64);not null"`
	ConfigFingerprint string `json:"config_fingerprint" gorm:"type:varchar(64);not null"`
	EvidenceKind      string `json:"evidence_kind" gorm:"type:varchar(32);not null"`
	EvidenceRef       string `json:"evidence_ref" gorm:"type:text"`
	Result            string `json:"result" gorm:"type:varchar(24);not null"`
	VerifiedAt        int64  `json:"verified_at" gorm:"type:bigint;not null;index:idx_maas_verif_binding_op_sc_time,priority:4"`
	ExpiresAt         int64  `json:"expires_at" gorm:"type:bigint;not null"`
	ActorUserID       int    `json:"actor_user_id" gorm:"not null"`
	CreatedAt         int64  `json:"created_at" gorm:"type:bigint;not null"`
}

func (CapabilityVerification) TableName() string {
	return "maas_capability_verifications"
}
