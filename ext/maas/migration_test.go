package maas

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	engine := strings.ToLower(strings.TrimSpace(os.Getenv("MAAS_TEST_DATABASE_ENGINE")))
	dsn := strings.TrimSpace(os.Getenv("SQL_DSN"))

	var (
		db  *gorm.DB
		err error
	)
	switch engine {
	case "postgres", "postgresql":
		require.NotEmpty(t, dsn, "SQL_DSN is required when MAAS_TEST_DATABASE_ENGINE=%s", engine)
		db, err = gorm.Open(postgres.New(postgres.Config{
			DSN:                  dsn,
			PreferSimpleProtocol: true,
		}), &gorm.Config{})
	case "mysql":
		require.NotEmpty(t, dsn, "SQL_DSN is required when MAAS_TEST_DATABASE_ENGINE=mysql")
		if !strings.Contains(dsn, "parseTime") {
			if strings.Contains(dsn, "?") {
				dsn += "&parseTime=true"
			} else {
				dsn += "?parseTime=true"
			}
		}
		db, err = gorm.Open(mysql.Open(dsn), &gorm.Config{})
	case "", "sqlite":
		sqliteFile := filepath.Join(t.TempDir(), "maas_test.db")
		db, err = gorm.Open(sqlite.Open(sqliteFile), &gorm.Config{})
	default:
		t.Fatalf("unsupported MAAS_TEST_DATABASE_ENGINE %q", engine)
	}
	require.NoError(t, err)

	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() {
		if engine == "postgres" || engine == "postgresql" || engine == "mysql" {
			_ = db.Migrator().DropTable(AllModels()...)
		}
		_ = sqlDB.Close()
	})

	if engine == "postgres" || engine == "postgresql" || engine == "mysql" {
		require.NoError(t, db.Migrator().DropTable(AllModels()...))
	}

	return db
}

func TestMaaSMigrationFresh(t *testing.T) {
	db := openTestDB(t)

	require.NoError(t, MigrateMaaS(db))
	require.NoError(t, VerifyMaaSSchema(db))

	require.Len(t, AllModels(), 30)
	require.Len(t, AllTableNames(), 30)
	for _, table := range AllTableNames() {
		assert.True(t, strings.HasPrefix(table, "maas_"), "table %s must use maas_ prefix", table)
		assert.True(t, db.Migrator().HasTable(table), "table %s must exist", table)
	}

	// Verify v5.0 schema decoupling invariants.
	assert.False(t, db.Migrator().HasColumn(&CatalogModel{}, "preview_generation"), "preview_generation must not exist in v5.0")
	assert.True(t, db.Migrator().HasColumn(&CatalogModel{}, "preview_revision_id"))
	assert.True(t, db.Migrator().HasColumn(&CatalogModel{}, "active_revision_id"))
	assert.False(t, db.Migrator().HasColumn(&ProjectModelPolicy{}, "revision_id"), "policy must be decoupled from revision_id")
	assert.False(t, db.Migrator().HasColumn(&ProjectModelPolicy{}, "preview_generation"), "policy must be decoupled from preview_generation")

	// Verify tenant creation, defaults, and uniqueness constraints.
	orgPubID, err := NewPublicID(PrefixOrganization)
	require.NoError(t, err)
	org := Organization{
		PublicID:    orgPubID,
		Name:        "Acme AI",
		OwnerUserID: 1001,
	}
	require.NoError(t, db.Create(&org).Error)
	assert.Equal(t, int64(1), org.Version)
	assert.Equal(t, StatusActive, org.Status)

	orgMember := OrganizationMember{
		OrganizationID: org.ID,
		UserID:         1001,
		Role:           OrgRoleOwner,
	}
	require.NoError(t, db.Create(&orgMember).Error)
	dupOrgMember := OrganizationMember{
		OrganizationID: org.ID,
		UserID:         1001,
		Role:           OrgRoleAdmin,
	}
	assert.Error(t, db.Create(&dupOrgMember).Error, "duplicate (organization_id, user_id) must fail")

	projPubID, err := NewPublicID(PrefixProject)
	require.NoError(t, err)
	proj := Project{
		PublicID:       projPubID,
		OrganizationID: org.ID,
		Name:           "Core Inference",
	}
	require.NoError(t, db.Create(&proj).Error)

	var loadedOrg Organization
	require.NoError(t, db.First(&loadedOrg, org.ID).Error)
	assert.Equal(t, org.PublicID, loadedOrg.PublicID)
	var loadedOrgMember OrganizationMember
	require.NoError(t, db.First(&loadedOrgMember, orgMember.ID).Error)
	assert.Equal(t, OrgRoleOwner, loadedOrgMember.Role)
	var loadedProj Project
	require.NoError(t, db.First(&loadedProj, proj.ID).Error)
	assert.Equal(t, proj.PublicID, loadedProj.PublicID)

	// ProjectMember create, uniqueness, and read-back.
	projMember := ProjectMember{
		OrganizationID: org.ID,
		ProjectID:      proj.ID,
		UserID:         1001,
		Role:           ProjectRoleAdmin,
	}
	require.NoError(t, db.Create(&projMember).Error)
	assert.Equal(t, int64(1), projMember.Version)
	assert.Equal(t, StatusActive, projMember.Status)
	dupProjMember := ProjectMember{
		OrganizationID: org.ID,
		ProjectID:      proj.ID,
		UserID:         1001,
		Role:           ProjectRoleViewer,
	}
	assert.Error(t, db.Create(&dupProjMember).Error, "duplicate (project_id, user_id) must fail")
	var loadedProjMember ProjectMember
	require.NoError(t, db.First(&loadedProjMember, projMember.ID).Error)
	assert.Equal(t, ProjectRoleAdmin, loadedProjMember.Role)

	// Verify ProductKey normalization via BeforeCreate and case-insensitive uniqueness across engines.
	prodPubID, err := NewPublicID(PrefixModelProduct)
	require.NoError(t, err)
	prod := ModelProduct{
		PublicID:     prodPubID,
		ProductKey:   "  Acme-Video  ",
		Name:         "Acme Video",
		DeveloperKey: "acme",
	}
	require.NoError(t, db.Create(&prod).Error)
	assert.Equal(t, "acme-video", prod.ProductKey)
	var loadedProd ModelProduct
	require.NoError(t, db.First(&loadedProd, prod.ID).Error)
	assert.Equal(t, "acme-video", loadedProd.ProductKey)

	dupProdPubID, err := NewPublicID(PrefixModelProduct)
	require.NoError(t, err)
	assert.Error(t, db.Create(&ModelProduct{
		PublicID:     dupProdPubID,
		ProductKey:   "ACME-VIDEO",
		Name:         "Acme Video Dup",
		DeveloperKey: "acme",
	}).Error, "case-variant product_key must normalize and violate unique index")

	// Verify exact UTF-8 case-sensitive model_key_hash uniqueness (avoids MySQL collation ambiguity).
	mdlPubID1, err := NewPublicID(PrefixCatalogModel)
	require.NoError(t, err)
	modelLower := CatalogModel{
		PublicID:      mdlPubID1,
		PublicModelID: "acme-video-v1",
		ModelKeyHash:  SHA256Hex("acme-video-v1"),
		ProductID:     prod.ID,
		Visibility:    VisibilityPublic,
	}
	require.NoError(t, db.Create(&modelLower).Error)

	mdlPubID2, err := NewPublicID(PrefixCatalogModel)
	require.NoError(t, err)
	modelUpper := CatalogModel{
		PublicID:      mdlPubID2,
		PublicModelID: "Acme-Video-V1",
		ModelKeyHash:  SHA256Hex("Acme-Video-V1"),
		ProductID:     prod.ID,
		Visibility:    VisibilityPublic,
	}
	require.NoError(t, db.Create(&modelUpper).Error, "different case public_model_id must have distinct SHA-256 hash")
	assert.NotEqual(t, modelLower.ModelKeyHash, modelUpper.ModelKeyHash)
	var loadedModel CatalogModel
	require.NoError(t, db.First(&loadedModel, modelLower.ID).Error)
	assert.Equal(t, modelLower.ModelKeyHash, loadedModel.ModelKeyHash)

	// ModelRevision create, Revision normalization via BeforeCreate, uniqueness, and read-back.
	revPubID, err := NewPublicID(PrefixModelRevision)
	require.NoError(t, err)
	schemaHash := SHA256Hex(`{"op":"video.generate"}`)
	rev := ModelRevision{
		PublicID:         revPubID,
		CatalogModelID:   modelLower.ID,
		Revision:         "  V1-Alpha  ",
		CapabilitySchema: `{"op":"video.generate"}`,
		SchemaVersion:    1,
		SchemaHash:       schemaHash,
	}
	require.NoError(t, db.Create(&rev).Error)
	assert.Equal(t, "v1-alpha", rev.Revision)
	assert.Equal(t, RevisionLifecycleDraft, rev.Lifecycle)
	var loadedRev ModelRevision
	require.NoError(t, db.First(&loadedRev, rev.ID).Error)
	assert.Equal(t, "v1-alpha", loadedRev.Revision)
	assert.Equal(t, schemaHash, loadedRev.SchemaHash)

	dupRevPubID, err := NewPublicID(PrefixModelRevision)
	require.NoError(t, err)
	assert.Error(t, db.Create(&ModelRevision{
		PublicID:       dupRevPubID,
		CatalogModelID: modelLower.ID,
		Revision:       "v1-alpha",
		SchemaVersion:  1,
		SchemaHash:     schemaHash,
	}).Error, "duplicate (catalog_model_id, revision) must fail")

	// EndpointBinding create and read-back.
	bndPubID, err := NewPublicID(PrefixEndpointBinding)
	require.NoError(t, err)
	scenariosJSON, err := MarshalOperationScenarios([]OperationScenario{
		{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
	})
	require.NoError(t, err)
	providerNSHash := SHA256Hex("provider-acme")
	cfgFingerprint := SHA256Hex("binding-cfg-v1")
	binding := EndpointBinding{
		PublicID:              bndPubID,
		RevisionID:            rev.ID,
		OperationScenarios:    scenariosJSON,
		ChannelID:             42,
		UpstreamModel:         "acme-video-upstream",
		Protocol:              "openai",
		PluginVersionID:       0,
		ProviderNamespaceHash: providerNSHash,
		ConfigFingerprint:     cfgFingerprint,
	}
	require.NoError(t, db.Create(&binding).Error)
	assert.Equal(t, BindingStatusActive, binding.Status)
	var loadedBinding EndpointBinding
	require.NoError(t, db.First(&loadedBinding, binding.ID).Error)
	assert.Equal(t, providerNSHash, loadedBinding.ProviderNamespaceHash)
	assert.Equal(t, cfgFingerprint, loadedBinding.ConfigFingerprint)

	// CapabilityVerification create and read-back.
	verif := CapabilityVerification{
		BindingID:         binding.ID,
		Operation:         OperationVideoGenerate,
		Scenario:          "text_to_video",
		ContractHash:      schemaHash,
		ConfigFingerprint: cfgFingerprint,
		EvidenceKind:      EvidenceKindContractTest,
		EvidenceRef:       "run-1",
		Result:            VerificationResultPassed,
		VerifiedAt:        1_750_000_000,
		ExpiresAt:         1_750_003_600,
		ActorUserID:       1001,
		CreatedAt:         1_750_000_000,
	}
	require.NoError(t, db.Create(&verif).Error)
	var loadedVerif CapabilityVerification
	require.NoError(t, db.First(&loadedVerif, verif.ID).Error)
	assert.Equal(t, schemaHash, loadedVerif.ContractHash)
	assert.Equal(t, cfgFingerprint, loadedVerif.ConfigFingerprint)
	assert.Equal(t, VerificationResultPassed, loadedVerif.Result)

	// ProjectModelPolicy create, uniqueness, and read-back.
	policy := ProjectModelPolicy{
		OrganizationID: org.ID,
		ProjectID:      proj.ID,
		CatalogModelID: modelLower.ID,
		Limits:         `{"rpm":60}`,
	}
	require.NoError(t, policy.SetOperationScenarios([]OperationScenario{
		{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
	}))
	require.NoError(t, db.Create(&policy).Error)
	assert.Equal(t, PolicyStatusActive, policy.Status)
	assert.Error(t, db.Create(&ProjectModelPolicy{
		OrganizationID: org.ID,
		ProjectID:      proj.ID,
		CatalogModelID: modelLower.ID,
	}).Error, "duplicate (project_id, catalog_model_id) must fail")
	var loadedPolicy ProjectModelPolicy
	require.NoError(t, db.First(&loadedPolicy, policy.ID).Error)
	parsedPolicyScenarios, err := loadedPolicy.ParseOperationScenarios()
	require.NoError(t, err)
	assert.Equal(t, []OperationScenario{{Operation: OperationVideoGenerate, Scenario: "text_to_video"}}, parsedPolicyScenarios)

	// Verify ProjectKey generation, format, hash uniqueness, scope validation, and expiry semantics.
	rawKey, keyHash, keyPrefix, err := GenerateProjectKey()
	require.NoError(t, err)
	assert.True(t, IsWellFormedProjectKey(rawKey))
	assert.Equal(t, SHA256Hex(rawKey), keyHash)
	assert.True(t, strings.HasPrefix(keyPrefix, ProjectKeyPrefix))

	pkPubID, err := NewPublicID(PrefixProjectKey)
	require.NoError(t, err)
	pk := ProjectKey{
		PublicID:       pkPubID,
		OrganizationID: org.ID,
		ProjectID:      proj.ID,
		Name:           "prod-service",
		KeyHash:        keyHash,
		KeyPrefix:      keyPrefix,
		ExpiresAt:      0, // never expires
		CreatedBy:      1001,
	}
	// Duplicate ModelID and invalid OperationScenarios must be rejected by SetScopes.
	assert.Error(t, pk.SetScopes([]KeyModelScope{
		{ModelID: modelLower.PublicID, OperationScenarios: []OperationScenario{{Operation: OperationVideoGenerate, Scenario: "text_to_video"}}},
		{ModelID: modelLower.PublicID, OperationScenarios: []OperationScenario{{Operation: OperationVideoGenerate, Scenario: "image_to_video"}}},
	}))
	assert.Error(t, pk.SetScopes([]KeyModelScope{
		{ModelID: modelLower.PublicID, OperationScenarios: []OperationScenario{{Operation: "bad.op", Scenario: "default"}}},
	}))
	assert.Error(t, pk.SetScopes([]KeyModelScope{
		{ModelID: modelLower.PublicID, OperationScenarios: []OperationScenario{}},
	}))

	require.NoError(t, pk.SetScopes([]KeyModelScope{
		{
			ModelID: modelLower.PublicID,
			OperationScenarios: []OperationScenario{
				{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
			},
		},
	}))
	require.NoError(t, db.Create(&pk).Error)
	assert.False(t, pk.IsExpired(1_900_000_000))
	var loadedPK ProjectKey
	require.NoError(t, db.First(&loadedPK, pk.ID).Error)
	assert.Equal(t, keyHash, loadedPK.KeyHash)
	parsedScopes, err := loadedPK.ParseScopes()
	require.NoError(t, err)
	require.Len(t, parsedScopes, 1)
	assert.Equal(t, modelLower.PublicID, parsedScopes[0].ModelID)

	pkWithDefaultTTL := ProjectKey{ExpiresAt: DefaultProjectKeyExpiresAt(1_700_000_000)}
	assert.False(t, pkWithDefaultTTL.IsExpired(1_700_000_000+DefaultProjectKeyTTLSeconds-1))
	assert.True(t, pkWithDefaultTTL.IsExpired(1_700_000_000+DefaultProjectKeyTTLSeconds))
}

func TestMaaSMigrationRepeat(t *testing.T) {
	db := openTestDB(t)

	require.NoError(t, MigrateMaaS(db))

	orgPubID, err := NewPublicID(PrefixOrganization)
	require.NoError(t, err)
	org := Organization{
		PublicID:    orgPubID,
		Name:        "Repeat Org",
		OwnerUserID: 2001,
	}
	require.NoError(t, db.Create(&org).Error)

	// Second migration must be idempotent and preserve existing rows.
	require.NoError(t, MigrateMaaS(db))
	require.NoError(t, VerifyMaaSSchema(db))

	var loaded Organization
	require.NoError(t, db.First(&loaded, org.ID).Error)
	assert.Equal(t, org.PublicID, loaded.PublicID)
	assert.Equal(t, org.Name, loaded.Name)
}

type p1Organization struct {
	ID          int64  `gorm:"primaryKey"`
	PublicID    string `gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_org_public_id"`
	Name        string `gorm:"type:varchar(128);not null"`
	OwnerUserID int    `gorm:"not null;index:idx_maas_org_owner"`
	Status      string `gorm:"type:varchar(24);not null;index:idx_maas_org_status"`
	Version     int64  `gorm:"not null"`
	CreatedAt   int64  `gorm:"type:bigint;not null"`
	UpdatedAt   int64  `gorm:"type:bigint;not null"`
}

func (p1Organization) TableName() string { return "maas_organizations" }

type p1ModelRevision struct {
	ID               int64  `gorm:"primaryKey"`
	PublicID         string `gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_revision_public_id"`
	CatalogModelID   int64  `gorm:"not null;uniqueIndex:idx_maas_revision_model_rev,priority:1"`
	Revision         string `gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_revision_model_rev,priority:2"`
	CapabilitySchema string `gorm:"type:text"`
	SchemaVersion    int    `gorm:"not null"`
	SchemaHash       string `gorm:"type:varchar(64);not null"`
	Lifecycle        string `gorm:"type:varchar(24);not null;index:idx_maas_revision_lifecycle"`
	Version          int64  `gorm:"not null"`
	CreatedAt        int64  `gorm:"type:bigint;not null"`
	UpdatedAt        int64  `gorm:"type:bigint;not null"`
}

func (p1ModelRevision) TableName() string { return "maas_model_revisions" }

type p1EndpointBinding struct {
	ID                    int64  `gorm:"primaryKey"`
	PublicID              string `gorm:"type:varchar(40);not null;uniqueIndex:idx_maas_binding_public_id"`
	RevisionID            int64  `gorm:"not null;index:idx_maas_binding_rev_status,priority:1"`
	OperationScenarios    string `gorm:"type:text"`
	ChannelID             int    `gorm:"not null;index:idx_maas_binding_channel"`
	UpstreamModel         string `gorm:"type:varchar(191);not null"`
	Protocol              string `gorm:"type:varchar(48);not null"`
	PluginVersionID       int64  `gorm:"not null"`
	ProviderNamespaceHash string `gorm:"type:varchar(64);not null"`
	ExecutionConfig       string `gorm:"type:text"`
	ConfigFingerprint     string `gorm:"type:varchar(64);not null"`
	Status                string `gorm:"type:varchar(24);not null;index:idx_maas_binding_rev_status,priority:2"`
	Version               int64  `gorm:"not null"`
	CreatedAt             int64  `gorm:"type:bigint;not null"`
	UpdatedAt             int64  `gorm:"type:bigint;not null"`
}

func (p1EndpointBinding) TableName() string { return "maas_endpoint_bindings" }

func TestMaaSMigrationP1ToP2Upgrade(t *testing.T) {
	db := openTestDB(t)

	// Step 1: Provision a P1-only schema (11 tables, without the 5 new P2 NOT NULL columns).
	require.NoError(t, db.AutoMigrate(
		&p1Organization{},
		&OrganizationMember{},
		&Project{},
		&ProjectMember{},
		&ModelProduct{},
		&CatalogModel{},
		&p1ModelRevision{},
		&p1EndpointBinding{},
		&CapabilityVerification{},
		&ProjectModelPolicy{},
		&ProjectKey{},
	))

	assert.False(t, db.Migrator().HasColumn(&Organization{}, "billing_account_id"))
	assert.False(t, db.Migrator().HasColumn(&ModelRevision{}, "sale_price_revision_id"))
	assert.False(t, db.Migrator().HasColumn(&EndpointBinding{}, "cost_price_revision_id"))
	assert.False(t, db.Migrator().HasColumn(&EndpointBinding{}, "subsidy_approved"))
	assert.False(t, db.Migrator().HasColumn(&EndpointBinding{}, "max_cost_per_operation"))

	// Step 2: Populate non-empty P1 rows in the 3 tables that gain new NOT NULL columns in P2.
	const now int64 = 1_750_000_000
	orgPubID, err := NewPublicID(PrefixOrganization)
	require.NoError(t, err)
	p1Org := p1Organization{
		PublicID:    orgPubID,
		Name:        "Legacy P1 Org",
		OwnerUserID: 3001,
		Status:      StatusActive,
		Version:     1,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	require.NoError(t, db.Create(&p1Org).Error)

	prodPubID, err := NewPublicID(PrefixModelProduct)
	require.NoError(t, err)
	prod := ModelProduct{
		PublicID:     prodPubID,
		ProductKey:   "legacy-prod",
		Name:         "Legacy Product",
		DeveloperKey: "legacy",
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	require.NoError(t, db.Create(&prod).Error)

	mdlPubID, err := NewPublicID(PrefixCatalogModel)
	require.NoError(t, err)
	mdl := CatalogModel{
		PublicID:      mdlPubID,
		PublicModelID: "legacy-model-v1",
		ModelKeyHash:  SHA256Hex("legacy-model-v1"),
		ProductID:     prod.ID,
		Visibility:    VisibilityPublic,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	require.NoError(t, db.Create(&mdl).Error)

	revPubID, err := NewPublicID(PrefixModelRevision)
	require.NoError(t, err)
	p1Rev := p1ModelRevision{
		PublicID:         revPubID,
		CatalogModelID:   mdl.ID,
		Revision:         "v1",
		CapabilitySchema: `{"op":"chat"}`,
		SchemaVersion:    1,
		SchemaHash:       SHA256Hex(`{"op":"chat"}`),
		Lifecycle:        RevisionLifecyclePublished,
		Version:          1,
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	require.NoError(t, db.Create(&p1Rev).Error)

	bndPubID, err := NewPublicID(PrefixEndpointBinding)
	require.NoError(t, err)
	p1Bnd := p1EndpointBinding{
		PublicID:              bndPubID,
		RevisionID:            p1Rev.ID,
		OperationScenarios:    `[{"operation":"chat.completions","scenario":"default"}]`,
		ChannelID:             9,
		UpstreamModel:         "legacy-upstream-v1",
		Protocol:              "openai",
		PluginVersionID:       0,
		ProviderNamespaceHash: SHA256Hex("legacy-provider"),
		ConfigFingerprint:     SHA256Hex("legacy-cfg"),
		Status:                BindingStatusActive,
		Version:               1,
		CreatedAt:             now,
		UpdatedAt:             now,
	}
	require.NoError(t, db.Create(&p1Bnd).Error)

	// Step 3: Upgrade non-empty P1 database to P2 via MigrateMaaS twice (upgrade + idempotency).
	require.NoError(t, MigrateMaaS(db))
	require.NoError(t, MigrateMaaS(db))
	require.NoError(t, VerifyMaaSSchema(db))

	// Step 4: Verify existing rows are preserved and all 5 new columns default to 0.
	var upgradedOrg Organization
	require.NoError(t, db.First(&upgradedOrg, p1Org.ID).Error)
	assert.Equal(t, p1Org.PublicID, upgradedOrg.PublicID)
	assert.Equal(t, "Legacy P1 Org", upgradedOrg.Name)
	assert.Equal(t, int64(0), upgradedOrg.BillingAccountID)

	var upgradedRev ModelRevision
	require.NoError(t, db.First(&upgradedRev, p1Rev.ID).Error)
	assert.Equal(t, p1Rev.PublicID, upgradedRev.PublicID)
	assert.Equal(t, "v1", upgradedRev.Revision)
	assert.Equal(t, int64(0), upgradedRev.SalePriceRevisionID)

	var upgradedBnd EndpointBinding
	require.NoError(t, db.First(&upgradedBnd, p1Bnd.ID).Error)
	assert.Equal(t, p1Bnd.PublicID, upgradedBnd.PublicID)
	assert.Equal(t, "legacy-upstream-v1", upgradedBnd.UpstreamModel)
	assert.Equal(t, int64(0), upgradedBnd.CostPriceRevisionID)
	assert.Equal(t, 0, upgradedBnd.SubsidyApproved)
	assert.Equal(t, int64(0), upgradedBnd.MaxCostPerOperation)
}

func TestMaaSVerifySchemaBeforeAndAfter(t *testing.T) {
	db := openTestDB(t)

	// Before migration: VerifyMaaSSchema must fail and must not create any table (read-only).
	err := VerifyMaaSSchema(db)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "maas_organizations")
	for _, table := range AllTableNames() {
		assert.False(t, db.Migrator().HasTable(table), "VerifyMaaSSchema must not create table %s", table)
	}

	// After migration: VerifyMaaSSchema must succeed.
	require.NoError(t, MigrateMaaS(db))
	require.NoError(t, VerifyMaaSSchema(db))
}

func TestMaaSVerifySchemaMissingP2Columns(t *testing.T) {
	db := openTestDB(t)

	// Provision all 25 tables using P1 definitions for the 3 upgraded tables so every table exists
	// but the 5 required P2 columns are absent.
	require.NoError(t, db.AutoMigrate(
		&p1Organization{},
		&OrganizationMember{},
		&Project{},
		&ProjectMember{},
		&ModelProduct{},
		&CatalogModel{},
		&p1ModelRevision{},
		&p1EndpointBinding{},
		&CapabilityVerification{},
		&ProjectModelPolicy{},
		&ProjectKey{},
		&PriceRevision{},
		&BillingAccount{},
		&FundReservation{},
		&BudgetPeriod{},
		&BudgetHold{},
		&BillingOperation{},
		&LedgerEntry{},
		&Operation{},
		&OperationAttempt{},
		&IdempotencyKey{},
		&UsageEvent{},
		&ChargeRecord{},
		&OutboxEvent{},
		&PaymentEvent{},
		&Asset{},
		&OperationAsset{},
		&MonthlyStatement{},
		&VendorReconciliationBatch{},
		&VendorReconciliationItem{},
	))

	err := VerifyMaaSSchema(db)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "maas_organizations.billing_account_id")
	assert.Contains(t, err.Error(), "maas_model_revisions.sale_price_revision_id")
	assert.Contains(t, err.Error(), "maas_endpoint_bindings.cost_price_revision_id")
	assert.Contains(t, err.Error(), "maas_endpoint_bindings.subsidy_approved")
	assert.Contains(t, err.Error(), "maas_endpoint_bindings.max_cost_per_operation")

	// VerifyMaaSSchema must remain strictly read-only and never add columns.
	assert.False(t, db.Migrator().HasColumn(&Organization{}, "billing_account_id"))
	assert.False(t, db.Migrator().HasColumn(&ModelRevision{}, "sale_price_revision_id"))
	assert.False(t, db.Migrator().HasColumn(&EndpointBinding{}, "cost_price_revision_id"))

	// After MigrateMaaS adds the P2 columns, VerifyMaaSSchema must succeed.
	require.NoError(t, MigrateMaaS(db))
	require.NoError(t, VerifyMaaSSchema(db))
}

func TestMaaSMigrationP2ToP3Upgrade(t *testing.T) {
	db := openTestDB(t)

	// Step 1: Provision a P2-only schema (25 tables, without P3 maas_assets / maas_operation_assets).
	p2Models := []any{
		&Organization{},
		&OrganizationMember{},
		&Project{},
		&ProjectMember{},
		&ModelProduct{},
		&CatalogModel{},
		&ModelRevision{},
		&EndpointBinding{},
		&CapabilityVerification{},
		&ProjectModelPolicy{},
		&ProjectKey{},
		&PriceRevision{},
		&BillingAccount{},
		&FundReservation{},
		&BudgetPeriod{},
		&BudgetHold{},
		&BillingOperation{},
		&LedgerEntry{},
		&Operation{},
		&OperationAttempt{},
		&IdempotencyKey{},
		&UsageEvent{},
		&ChargeRecord{},
		&OutboxEvent{},
		&PaymentEvent{},
	}
	require.NoError(t, db.AutoMigrate(p2Models...))

	assert.False(t, db.Migrator().HasTable(Asset{}.TableName()))
	assert.False(t, db.Migrator().HasTable(OperationAsset{}.TableName()))

	// VerifyMaaSSchema must fail before P3 tables are migrated and must remain read-only.
	err := VerifyMaaSSchema(db)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "maas_assets")
	assert.Contains(t, err.Error(), "maas_operation_assets")
	assert.False(t, db.Migrator().HasTable(Asset{}.TableName()))
	assert.False(t, db.Migrator().HasTable(OperationAsset{}.TableName()))

	// Step 2: Populate representative P2 rows before upgrading.
	const now int64 = 1_750_000_000
	orgPubID, err := NewPublicID(PrefixOrganization)
	require.NoError(t, err)
	org := Organization{
		PublicID:    orgPubID,
		Name:        "P2 Org",
		OwnerUserID: 4001,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	require.NoError(t, db.Create(&org).Error)

	opPubID, err := NewPublicID(opPublicIDPrefix)
	require.NoError(t, err)
	op := Operation{
		PublicID:       opPubID,
		RootRequestID:  "req_root_p2",
		RequestID:      "req_p2",
		OrganizationID: org.ID,
		ProjectID:      1,
		OperationType:  OperationImageGenerate,
		Scenario:       DefaultScenario,
		RequestedModel: "acme-image-v1",
		PayloadHash:    SHA256Hex("p2-payload"),
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	require.NoError(t, db.Create(&op).Error)

	// Step 3: Upgrade P2 -> P3 via MigrateMaaS twice (upgrade + idempotency).
	require.NoError(t, MigrateMaaS(db))
	require.NoError(t, MigrateMaaS(db))
	require.NoError(t, VerifyMaaSSchema(db))

	assert.True(t, db.Migrator().HasTable(Asset{}.TableName()))
	assert.True(t, db.Migrator().HasTable(OperationAsset{}.TableName()))

	// Step 4: Verify P2 rows are preserved and P3 tables enforce defaults & composite uniqueness.
	var loadedOp Operation
	require.NoError(t, db.First(&loadedOp, op.ID).Error)
	assert.Equal(t, op.PublicID, loadedOp.PublicID)

	assetPubID, err := NewPublicID(PrefixAsset)
	require.NoError(t, err)
	asset := Asset{
		PublicID:       assetPubID,
		OrganizationID: org.ID,
		ProjectID:      1,
		OwnerUserID:    4001,
		Kind:           AssetKindInput,
		StorageBackend: AssetStorageBackendLocal,
		StorageKey:     "org_1/proj_1/" + assetPubID,
		MimeType:       "image/png",
		SizeBytes:      1024,
		SHA256:         SHA256Hex("img-bytes"),
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	require.NoError(t, db.Create(&asset).Error)
	assert.Equal(t, int64(1), asset.Version)
	assert.Equal(t, AssetSourceUpload, asset.Source)
	assert.Equal(t, AssetValidationPending, asset.ValidationState)
	assert.Equal(t, DeliveryStatePending, asset.DeliveryState)

	link := OperationAsset{
		OperationID: op.ID,
		AssetID:     asset.ID,
		Role:        OperationAssetRoleInput,
		Position:    0,
		CreatedAt:   now,
	}
	require.NoError(t, db.Create(&link).Error)

	// Duplicate (operation_id, asset_id, role, position) must fail.
	dupLink := OperationAsset{
		OperationID: op.ID,
		AssetID:     asset.ID,
		Role:        OperationAssetRoleInput,
		Position:    0,
		CreatedAt:   now,
	}
	assert.Error(t, db.Create(&dupLink).Error, "duplicate (operation_id, asset_id, role, position) must fail")

	// Different position succeeds.
	link2 := OperationAsset{
		OperationID: op.ID,
		AssetID:     asset.ID,
		Role:        OperationAssetRoleInput,
		Position:    1,
		CreatedAt:   now,
	}
	require.NoError(t, db.Create(&link2).Error)
}

func TestMaaSMigrationP5ToP6Upgrade(t *testing.T) {
	db := openTestDB(t)

	// Step 1: Provision a P5-only schema (27 tables, without the 3 P6 tables).
	p5Models := []any{
		&Organization{},
		&OrganizationMember{},
		&Project{},
		&ProjectMember{},
		&ModelProduct{},
		&CatalogModel{},
		&ModelRevision{},
		&EndpointBinding{},
		&CapabilityVerification{},
		&ProjectModelPolicy{},
		&ProjectKey{},
		&PriceRevision{},
		&BillingAccount{},
		&FundReservation{},
		&BudgetPeriod{},
		&BudgetHold{},
		&BillingOperation{},
		&LedgerEntry{},
		&Operation{},
		&OperationAttempt{},
		&IdempotencyKey{},
		&UsageEvent{},
		&ChargeRecord{},
		&OutboxEvent{},
		&PaymentEvent{},
		&Asset{},
		&OperationAsset{},
	}
	require.NoError(t, db.AutoMigrate(p5Models...))

	assert.False(t, db.Migrator().HasTable(MonthlyStatement{}.TableName()))
	assert.False(t, db.Migrator().HasTable(VendorReconciliationBatch{}.TableName()))
	assert.False(t, db.Migrator().HasTable(VendorReconciliationItem{}.TableName()))

	// VerifyMaaSSchema must fail before P6 tables are migrated and must remain strictly read-only.
	err := VerifyMaaSSchema(db)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "maas_monthly_statements")
	assert.Contains(t, err.Error(), "maas_vendor_reconciliation_batches")
	assert.Contains(t, err.Error(), "maas_vendor_reconciliation_items")
	assert.False(t, db.Migrator().HasTable(MonthlyStatement{}.TableName()))
	assert.False(t, db.Migrator().HasTable(VendorReconciliationBatch{}.TableName()))
	assert.False(t, db.Migrator().HasTable(VendorReconciliationItem{}.TableName()))

	// Step 2: Populate representative P5 rows before upgrading.
	const now int64 = 1_760_000_000
	orgPubID, err := NewPublicID(PrefixOrganization)
	require.NoError(t, err)
	org := Organization{
		PublicID:    orgPubID,
		Name:        "P5 Org",
		OwnerUserID: 5001,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	require.NoError(t, db.Create(&org).Error)

	// Step 3: Upgrade P5 -> P6 via MigrateMaaS twice (upgrade + idempotency).
	require.NoError(t, MigrateMaaS(db))
	require.NoError(t, MigrateMaaS(db))
	require.NoError(t, VerifyMaaSSchema(db))

	assert.True(t, db.Migrator().HasTable(MonthlyStatement{}.TableName()))
	assert.True(t, db.Migrator().HasTable(VendorReconciliationBatch{}.TableName()))
	assert.True(t, db.Migrator().HasTable(VendorReconciliationItem{}.TableName()))

	// Step 4: Verify P5 rows are preserved and P6 tables enforce defaults & composite uniqueness.
	var loadedOrg Organization
	require.NoError(t, db.First(&loadedOrg, org.ID).Error)
	assert.Equal(t, org.PublicID, loadedOrg.PublicID)
	assert.Equal(t, "P5 Org", loadedOrg.Name)

	stmtPubID1, err := NewPublicID(PrefixStatement)
	require.NoError(t, err)
	stmt1 := MonthlyStatement{
		PublicID:          stmtPubID1,
		OrganizationID:    org.ID,
		PeriodKey:         "2026-11",
		Currency:          "usd",
		StatementVersion:  1,
		BusinessTimezone:  "UTC",
		PeriodStartAt:     1_793_491_200,
		PeriodEndAt:       1_796_083_200,
		CutoffWatermarkAt: 1_796_083_200,
		CanonicalPayload:  `{"schema_version":"v1"}`,
		ContentSHA256:     SHA256Hex(`{"schema_version":"v1"}`),
		SealedByUserID:    5001,
		SealedAt:          now,
		CreatedAt:         now,
	}
	require.NoError(t, db.Create(&stmt1).Error)
	assert.Equal(t, "USD", stmt1.Currency)
	assert.Equal(t, StatementStatusSealed, stmt1.Status)

	stmtPubID2, err := NewPublicID(PrefixStatement)
	require.NoError(t, err)
	dupStmt := stmt1
	dupStmt.ID = 0
	dupStmt.PublicID = stmtPubID2
	assert.Error(t, db.Create(&dupStmt).Error, "duplicate (organization_id, period_key, currency, statement_version) must fail")

	batchPubID1, err := NewPublicID(PrefixVendorBatch)
	require.NoError(t, err)
	batch := VendorReconciliationBatch{
		PublicID:         batchPubID1,
		VendorAccount:    "openai-prod-1",
		PeriodKey:        "2026-11",
		ImportBatchKey:   "batch-2026-11-01",
		ImportedByUserID: 5001,
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	require.NoError(t, db.Create(&batch).Error)
	assert.Equal(t, "USD", batch.Currency)
	assert.Equal(t, "USD", batch.SourceCurrency)
	assert.Equal(t, VendorBatchStatusImported, batch.Status)
	assert.Equal(t, 1, batch.Version)

	batchPubID2, err := NewPublicID(PrefixVendorBatch)
	require.NoError(t, err)
	dupBatch := batch
	dupBatch.ID = 0
	dupBatch.PublicID = batchPubID2
	assert.Error(t, db.Create(&dupBatch).Error, "duplicate (vendor_account, period_key, import_batch_key) must fail")

	itemPubID1, err := NewPublicID(PrefixVendorItem)
	require.NoError(t, err)
	item := VendorReconciliationItem{
		PublicID:        itemPubID1,
		BatchID:         batch.ID,
		LineKey:         "line-001",
		VendorAmountStr: "12.50",
		VendorCostQuota: 6250000,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	require.NoError(t, db.Create(&item).Error)
	assert.Equal(t, VendorMatchModeAttempt, item.MatchMode)
	assert.Equal(t, VendorMatchStatusUnmatched, item.MatchStatus)
	assert.Equal(t, VendorApprovalStatusPending, item.ApprovalStatus)
	assert.Equal(t, 1, item.Version)

	itemPubID2, err := NewPublicID(PrefixVendorItem)
	require.NoError(t, err)
	dupItem := item
	dupItem.ID = 0
	dupItem.PublicID = itemPubID2
	assert.Error(t, db.Create(&dupItem).Error, "duplicate (batch_id, line_key) must fail")
}

func TestMaaSLogDBSameTargetGuard(t *testing.T) {
	tempDir := t.TempDir()
	absSQLite := filepath.Join(tempDir, "one-api.db")
	otherSQLite := filepath.Join(tempDir, "logs.db")

	realDir := filepath.Join(tempDir, "real")
	require.NoError(t, os.MkdirAll(realDir, 0o755))
	linkDir := filepath.Join(tempDir, "link")
	require.NoError(t, os.Symlink(realDir, linkDir))
	nonExistentRealSQLite := filepath.Join(realDir, "future.db")
	nonExistentLinkSQLite := filepath.Join(linkDir, "future.db")

	cwd, err := os.Getwd()
	require.NoError(t, err)
	relSQLite, err := filepath.Rel(cwd, absSQLite)
	require.NoError(t, err)
	if !strings.HasPrefix(relSQLite, ".") && !strings.HasPrefix(relSQLite, string(filepath.Separator)) {
		relSQLite = "./" + relSQLite
	}

	cases := []struct {
		name       string
		mainDSN    string
		logDSN     string
		sqlitePath string
		wantErr    bool
	}{
		{
			name:       "empty LOG_SQL_DSN allowed (shared host path)",
			mainDSN:    "postgres://user:pass@localhost:5432/newapi?sslmode=disable",
			logDSN:     "",
			sqlitePath: absSQLite,
			wantErr:    false,
		},
		{
			name:       "sqlite relative vs absolute same file rejected",
			mainDSN:    "",
			logDSN:     absSQLite,
			sqlitePath: relSQLite,
			wantErr:    true,
		},
		{
			name:       "sqlite file URI with query params same file rejected",
			mainDSN:    "local",
			logDSN:     "file:" + relSQLite + "?cache=shared&_busy_timeout=5000",
			sqlitePath: absSQLite,
			wantErr:    true,
		},
		{
			name:       "sqlite different files allowed",
			mainDSN:    "",
			logDSN:     "file:" + otherSQLite + "?cache=shared",
			sqlitePath: absSQLite,
			wantErr:    false,
		},
		{
			name:       "postgres different params same db and default schema rejected",
			mainDSN:    "postgres://u1:p1@localhost:5432/newapi?sslmode=disable",
			logDSN:     "postgresql://u2:p2@127.0.0.1/newapi?sslmode=require&search_path=public",
			sqlitePath: absSQLite,
			wantErr:    true,
		},
		{
			name:       "postgres keyword DSN vs URL DSN same db and schema rejected",
			mainDSN:    "host=127.0.0.1 port=5432 user=postgres dbname=newapi sslmode=disable",
			logDSN:     "postgres://postgres:secret@localhost:5432/newapi?options=-c%20search_path=public",
			sqlitePath: absSQLite,
			wantErr:    true,
		},
		{
			name:       "postgres same db different schema allowed",
			mainDSN:    "postgres://u1:p1@localhost:5432/newapi?search_path=public",
			logDSN:     "postgres://u1:p1@localhost:5432/newapi?search_path=maas_logs",
			sqlitePath: absSQLite,
			wantErr:    false,
		},
		{
			name:       "postgres different database allowed",
			mainDSN:    "postgres://u1:p1@localhost:5432/newapi",
			logDSN:     "postgres://u1:p1@localhost:5432/newapi_logs",
			sqlitePath: absSQLite,
			wantErr:    false,
		},
		{
			name:       "mysql different params and loopback alias same db rejected",
			mainDSN:    "root:pass@tcp(127.0.0.1:3306)/newapi?charset=utf8mb4",
			logDSN:     "logger:other@tcp(localhost:3306)/newapi?charset=utf8mb4&parseTime=True&loc=Local",
			sqlitePath: absSQLite,
			wantErr:    true,
		},
		{
			name:       "mysql different database allowed",
			mainDSN:    "root:pass@tcp(127.0.0.1:3306)/newapi?charset=utf8mb4",
			logDSN:     "root:pass@tcp(127.0.0.1:3306)/newapi_logs?charset=utf8mb4",
			sqlitePath: absSQLite,
			wantErr:    false,
		},
		{
			name:       "postgres main with clickhouse log allowed",
			mainDSN:    "postgres://u1:p1@localhost:5432/newapi",
			logDSN:     "clickhouse://default:pass@localhost:9000/logs",
			sqlitePath: absSQLite,
			wantErr:    false,
		},
		{
			name:       "mysql username file not misclassified as sqlite (same db rejected)",
			mainDSN:    "file:pass@tcp(127.0.0.1:3306)/newapi?charset=utf8mb4",
			logDSN:     "root:other@tcp(localhost:3306)/newapi",
			sqlitePath: absSQLite,
			wantErr:    true,
		},
		{
			name:       "mysql username file vs sqlite main allowed",
			mainDSN:    "",
			logDSN:     "file:pass@tcp(127.0.0.1:3306)/newapi_logs",
			sqlitePath: absSQLite,
			wantErr:    false,
		},
		{
			name:       "mysql password containing host= and dbname= not misclassified as postgres",
			mainDSN:    "root:host=pg1&dbname=pgdb@tcp(127.0.0.1:3306)/newapi",
			logDSN:     "logger:secret@tcp(localhost:3306)/newapi",
			sqlitePath: absSQLite,
			wantErr:    true,
		},
		{
			name:       "postgres URL different unix sockets via query host allowed",
			mainDSN:    "postgres://u1:p1@/newapi?host=/var/run/pg1",
			logDSN:     "postgres://u1:p1@/newapi?host=/var/run/pg2",
			sqlitePath: absSQLite,
			wantErr:    false,
		},
		{
			name:       "postgres URL query host unix socket vs keyword DSN same socket rejected",
			mainDSN:    "postgres://u1:p1@/newapi?host=/var/run/postgresql/&port=5433",
			logDSN:     "host=/var/run/postgresql port=5433 user=postgres dbname=newapi",
			sqlitePath: absSQLite,
			wantErr:    true,
		},
		{
			name:       "postgres options -csearch_path=PUBLIC normalized to public rejected",
			mainDSN:    "postgres://u1:p1@localhost:5432/newapi",
			logDSN:     "postgres://u2:p2@127.0.0.1:5432/newapi?options=-csearch_path=PUBLIC",
			sqlitePath: absSQLite,
			wantErr:    true,
		},
		{
			name:       "postgres search_path skips $user and matches public rejected",
			mainDSN:    "postgres://u1:p1@localhost:5432/newapi",
			logDSN:     `postgres://u2:p2@localhost:5432/newapi?search_path="$user",public`,
			sqlitePath: absSQLite,
			wantErr:    true,
		},
		{
			name:       "postgres search_path with only $user falls back to public rejected",
			mainDSN:    "postgres://u1:p1@localhost:5432/newapi",
			logDSN:     `postgres://u2:p2@localhost:5432/newapi?search_path="$user"`,
			sqlitePath: absSQLite,
			wantErr:    true,
		},
		{
			name:       "sqlite file://localhost URI same file rejected",
			mainDSN:    "",
			logDSN:     "file://localhost" + absSQLite + "?cache=shared",
			sqlitePath: absSQLite,
			wantErr:    true,
		},
		{
			name:       "sqlite nonexistent file under symlinked parent dir same target rejected",
			mainDSN:    nonExistentRealSQLite,
			logDSN:     nonExistentLinkSQLite,
			sqlitePath: absSQLite,
			wantErr:    true,
		},
		{
			name:       "sqlite primary sqlitePath with file: prefix matches plain logDSN rejected",
			mainDSN:    "",
			logDSN:     absSQLite,
			sqlitePath: "file:" + absSQLite + "?cache=shared&_busy_timeout=5000",
			wantErr:    true,
		},
		{
			name:       "sqlite primary sqlitePath with file:// prefix matches file: logDSN rejected",
			mainDSN:    "",
			logDSN:     "file:" + relSQLite + "?cache=shared",
			sqlitePath: "file://localhost" + absSQLite + "?mode=rwc",
			wantErr:    true,
		},
		{
			name:       "sqlite mainDSN local with file: sqlitePath matches plain logDSN rejected",
			mainDSN:    "local",
			logDSN:     absSQLite,
			sqlitePath: "file:" + relSQLite + "?cache=shared",
			wantErr:    true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateLogDBTarget(tc.mainDSN, tc.logDSN, tc.sqlitePath)
			if tc.wantErr {
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrLogDBSameTarget))
				assert.Contains(t, err.Error(), "LOG_SQL_DSN")
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestMaaSDynamicScenarioIntersection(t *testing.T) {
	// Validate normalization rejects empty, unknown, wildcard, and duplicate tuples.
	_, err := NormalizeOperationScenarios(nil)
	assert.Error(t, err)
	_, err = NormalizeOperationScenarios([]OperationScenario{{Operation: "unknown.op", Scenario: DefaultScenario}})
	assert.Error(t, err)
	_, err = NormalizeOperationScenarios([]OperationScenario{{Operation: OperationVideoGenerate, Scenario: "*"}})
	assert.Error(t, err)
	_, err = NormalizeOperationScenarios([]OperationScenario{
		{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
		{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
	})
	assert.Error(t, err)

	const now int64 = 1_750_000_000
	t2v := OperationScenario{Operation: OperationVideoGenerate, Scenario: "text_to_video"}
	i2v := OperationScenario{Operation: OperationVideoGenerate, Scenario: "image_to_video"}

	// Project policy is decoupled from revision_id and declares both video scenarios.
	policyScenarios := []OperationScenario{t2v, i2v}

	// Revision A supports both t2v and i2v with active binding and valid contract_test evidence.
	revAHash := SHA256Hex("rev-a-contract")
	bindingA := EndpointBinding{
		ID:                101,
		Status:            BindingStatusActive,
		ConfigFingerprint: SHA256Hex("binding-a-config"),
	}
	verifsA := []CapabilityVerification{
		{
			BindingID:         bindingA.ID,
			Operation:         t2v.Operation,
			Scenario:          t2v.Scenario,
			ContractHash:      revAHash,
			ConfigFingerprint: bindingA.ConfigFingerprint,
			EvidenceKind:      EvidenceKindContractTest,
			Result:            VerificationResultPassed,
			VerifiedAt:        now - 60,
			ExpiresAt:         now + 3600,
		},
		{
			BindingID:         bindingA.ID,
			Operation:         i2v.Operation,
			Scenario:          i2v.Scenario,
			ContractHash:      revAHash,
			ConfigFingerprint: bindingA.ConfigFingerprint,
			EvidenceKind:      EvidenceKindContractTest,
			Result:            VerificationResultPassed,
			VerifiedAt:        now - 60,
			ExpiresAt:         now + 3600,
		},
	}

	// Revision B supports only t2v with its own active binding and valid contract_test evidence.
	revBHash := SHA256Hex("rev-b-contract")
	bindingB := EndpointBinding{
		ID:                202,
		Status:            BindingStatusActive,
		ConfigFingerprint: SHA256Hex("binding-b-config"),
	}
	verifsB := []CapabilityVerification{
		{
			BindingID:         bindingB.ID,
			Operation:         t2v.Operation,
			Scenario:          t2v.Scenario,
			ContractHash:      revBHash,
			ConfigFingerprint: bindingB.ConfigFingerprint,
			EvidenceKind:      EvidenceKindContractTest,
			Result:            VerificationResultPassed,
			VerifiedAt:        now - 30,
			ExpiresAt:         now + 3600,
		},
	}

	// Step 1: Preview points to Revision A -> both scenarios effective.
	effectiveA1 := ComputeEffectiveScenarios(EffectiveScenariosInput{
		RevisionScenarios:  []OperationScenario{t2v, i2v},
		RevisionSchemaHash: revAHash,
		Bindings: []EffectiveBindingInput{
			{Binding: bindingA, DeclaredScenarios: []OperationScenario{t2v, i2v}, Verifications: verifsA},
		},
		PolicyScenarios: policyScenarios,
		PolicyActive:    true,
		Now:             now,
	})
	assert.Equal(t, []OperationScenario{i2v, t2v}, effectiveA1)

	// Step 2: Preview switches A -> B -> dynamically narrows to {t2v} without mutating policy.
	effectiveB := ComputeEffectiveScenarios(EffectiveScenariosInput{
		RevisionScenarios:  []OperationScenario{t2v},
		RevisionSchemaHash: revBHash,
		Bindings: []EffectiveBindingInput{
			{Binding: bindingB, DeclaredScenarios: []OperationScenario{t2v}, Verifications: verifsB},
		},
		PolicyScenarios: policyScenarios,
		PolicyActive:    true,
		Now:             now,
	})
	assert.Equal(t, []OperationScenario{t2v}, effectiveB)

	// Step 3: Preview switches B -> A -> original policy automatically restores both scenarios.
	effectiveA2 := ComputeEffectiveScenarios(EffectiveScenariosInput{
		RevisionScenarios:  []OperationScenario{t2v, i2v},
		RevisionSchemaHash: revAHash,
		Bindings: []EffectiveBindingInput{
			{Binding: bindingA, DeclaredScenarios: []OperationScenario{t2v, i2v}, Verifications: verifsA},
		},
		PolicyScenarios: policyScenarios,
		PolicyActive:    true,
		Now:             now,
	})
	assert.Equal(t, []OperationScenario{i2v, t2v}, effectiveA2)

	// Negative 1: manual_attestation alone must NOT produce effective scenarios.
	manualOnly := []CapabilityVerification{
		{
			BindingID:         bindingA.ID,
			Operation:         t2v.Operation,
			Scenario:          t2v.Scenario,
			ContractHash:      revAHash,
			ConfigFingerprint: bindingA.ConfigFingerprint,
			EvidenceKind:      EvidenceKindManualAttestation,
			Result:            VerificationResultPassed,
			VerifiedAt:        now - 10,
			ExpiresAt:         now + 3600,
		},
	}
	effectiveManual := ComputeEffectiveScenarios(EffectiveScenariosInput{
		RevisionScenarios:  []OperationScenario{t2v},
		RevisionSchemaHash: revAHash,
		Bindings: []EffectiveBindingInput{
			{Binding: bindingA, DeclaredScenarios: []OperationScenario{t2v}, Verifications: manualOnly},
		},
		PolicyScenarios: policyScenarios,
		PolicyActive:    true,
		Now:             now,
	})
	assert.Empty(t, effectiveManual)

	// Negative 2: ConfigFingerprint mismatch invalidates evidence.
	driftedBinding := bindingA
	driftedBinding.ConfigFingerprint = SHA256Hex("binding-a-config-drifted")
	effectiveDrifted := ComputeEffectiveScenarios(EffectiveScenariosInput{
		RevisionScenarios:  []OperationScenario{t2v, i2v},
		RevisionSchemaHash: revAHash,
		Bindings: []EffectiveBindingInput{
			{Binding: driftedBinding, DeclaredScenarios: []OperationScenario{t2v, i2v}, Verifications: verifsA},
		},
		PolicyScenarios: policyScenarios,
		PolicyActive:    true,
		Now:             now,
	})
	assert.Empty(t, effectiveDrifted)

	// Negative 3: Expired contract_test evidence (ExpiresAt <= Now) is not effective.
	effectiveExpired := ComputeEffectiveScenarios(EffectiveScenariosInput{
		RevisionScenarios:  []OperationScenario{t2v, i2v},
		RevisionSchemaHash: revAHash,
		Bindings: []EffectiveBindingInput{
			{Binding: bindingA, DeclaredScenarios: []OperationScenario{t2v, i2v}, Verifications: verifsA},
		},
		PolicyScenarios: policyScenarios,
		PolicyActive:    true,
		Now:             now + 3600, // equals ExpiresAt
	})
	assert.Empty(t, effectiveExpired)

	// Key scope intersection narrows effective scenarios to key's declared subset.
	effectiveKeyScoped := ComputeEffectiveScenarios(EffectiveScenariosInput{
		RevisionScenarios:  []OperationScenario{t2v, i2v},
		RevisionSchemaHash: revAHash,
		Bindings: []EffectiveBindingInput{
			{Binding: bindingA, DeclaredScenarios: []OperationScenario{t2v, i2v}, Verifications: verifsA},
		},
		PolicyScenarios: policyScenarios,
		PolicyActive:    true,
		KeyScenarios:    []OperationScenario{i2v},
		ApplyKeyScope:   true,
		Now:             now,
	})
	assert.Equal(t, []OperationScenario{i2v}, effectiveKeyScoped)

	// Negative 4: Historical passed + newer failed immediately revokes capability.
	verifsPassedThenFailed := []CapabilityVerification{
		{
			ID:                1,
			BindingID:         bindingA.ID,
			Operation:         t2v.Operation,
			Scenario:          t2v.Scenario,
			ContractHash:      revAHash,
			ConfigFingerprint: bindingA.ConfigFingerprint,
			EvidenceKind:      EvidenceKindContractTest,
			Result:            VerificationResultPassed,
			VerifiedAt:        now - 120,
			ExpiresAt:         now + 3600,
		},
		{
			ID:                2,
			BindingID:         bindingA.ID,
			Operation:         t2v.Operation,
			Scenario:          t2v.Scenario,
			ContractHash:      revAHash,
			ConfigFingerprint: bindingA.ConfigFingerprint,
			EvidenceKind:      EvidenceKindContractTest,
			Result:            VerificationResultFailed,
			VerifiedAt:        now - 10,
			ExpiresAt:         now + 3600,
		},
	}
	assert.Empty(t, ComputeEffectiveScenarios(EffectiveScenariosInput{
		RevisionScenarios:  []OperationScenario{t2v},
		RevisionSchemaHash: revAHash,
		Bindings: []EffectiveBindingInput{
			{Binding: bindingA, DeclaredScenarios: []OperationScenario{t2v}, Verifications: verifsPassedThenFailed},
		},
		PolicyScenarios: policyScenarios,
		PolicyActive:    true,
		Now:             now,
	}))

	// Same VerifiedAt tie-breaker by ID: higher ID failed revokes older passed.
	verifsSameTimestampFailed := []CapabilityVerification{
		{
			ID:                10,
			BindingID:         bindingA.ID,
			Operation:         t2v.Operation,
			Scenario:          t2v.Scenario,
			ContractHash:      revAHash,
			ConfigFingerprint: bindingA.ConfigFingerprint,
			EvidenceKind:      EvidenceKindContractTest,
			Result:            VerificationResultPassed,
			VerifiedAt:        now - 30,
			ExpiresAt:         now + 3600,
		},
		{
			ID:                11,
			BindingID:         bindingA.ID,
			Operation:         t2v.Operation,
			Scenario:          t2v.Scenario,
			ContractHash:      revAHash,
			ConfigFingerprint: bindingA.ConfigFingerprint,
			EvidenceKind:      EvidenceKindContractTest,
			Result:            VerificationResultFailed,
			VerifiedAt:        now - 30,
			ExpiresAt:         now + 3600,
		},
	}
	assert.Empty(t, ComputeEffectiveScenarios(EffectiveScenariosInput{
		RevisionScenarios:  []OperationScenario{t2v},
		RevisionSchemaHash: revAHash,
		Bindings: []EffectiveBindingInput{
			{Binding: bindingA, DeclaredScenarios: []OperationScenario{t2v}, Verifications: verifsSameTimestampFailed},
		},
		PolicyScenarios: policyScenarios,
		PolicyActive:    true,
		Now:             now,
	}))

	// Negative 5: binding.ID == 0 must be rejected even if verification also has BindingID == 0.
	zeroIDBinding := bindingA
	zeroIDBinding.ID = 0
	verifsZeroID := []CapabilityVerification{
		{
			ID:                1,
			BindingID:         0,
			Operation:         t2v.Operation,
			Scenario:          t2v.Scenario,
			ContractHash:      revAHash,
			ConfigFingerprint: zeroIDBinding.ConfigFingerprint,
			EvidenceKind:      EvidenceKindContractTest,
			Result:            VerificationResultPassed,
			VerifiedAt:        now - 30,
			ExpiresAt:         now + 3600,
		},
	}
	assert.Empty(t, ComputeEffectiveScenarios(EffectiveScenariosInput{
		RevisionScenarios:  []OperationScenario{t2v},
		RevisionSchemaHash: revAHash,
		Bindings: []EffectiveBindingInput{
			{Binding: zeroIDBinding, DeclaredScenarios: []OperationScenario{t2v}, Verifications: verifsZeroID},
		},
		PolicyScenarios: policyScenarios,
		PolicyActive:    true,
		Now:             now,
	}))

	// Negative 6: 64-space hashes must be rejected (not treated as valid SHA-256 hex).
	spaces64 := strings.Repeat(" ", 64)
	spaceBinding := bindingA
	spaceBinding.ConfigFingerprint = spaces64
	verifsSpaces := []CapabilityVerification{
		{
			ID:                1,
			BindingID:         spaceBinding.ID,
			Operation:         t2v.Operation,
			Scenario:          t2v.Scenario,
			ContractHash:      spaces64,
			ConfigFingerprint: spaces64,
			EvidenceKind:      EvidenceKindContractTest,
			Result:            VerificationResultPassed,
			VerifiedAt:        now - 30,
			ExpiresAt:         now + 3600,
		},
	}
	assert.Empty(t, ComputeEffectiveScenarios(EffectiveScenariosInput{
		RevisionScenarios:  []OperationScenario{t2v},
		RevisionSchemaHash: spaces64,
		Bindings: []EffectiveBindingInput{
			{Binding: spaceBinding, DeclaredScenarios: []OperationScenario{t2v}, Verifications: verifsSpaces},
		},
		PolicyScenarios: policyScenarios,
		PolicyActive:    true,
		Now:             now,
	}))
}
