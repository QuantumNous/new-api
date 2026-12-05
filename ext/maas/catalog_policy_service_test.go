package maas

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const (
	testClockNow int64 = 1_800_000_000

	videoDualScenarioSchema = `{
		"modalities": ["video", "text", "image"],
		"operations": [
			{
				"operation": "video.generate",
				"scenario": "text_to_video",
				"input_modalities": ["text"],
				"output_modalities": ["video"],
				"parameters": {
					"duration_seconds": {"type": "integer", "min": 1, "max": 10, "default": 5}
				}
			},
			{
				"operation": "video.generate",
				"scenario": "image_to_video",
				"input_modalities": ["image", "text"],
				"output_modalities": ["video"],
				"parameters": {
					"duration_seconds": {"type": "integer", "min": 1, "max": 10, "default": 5}
				}
			}
		]
	}`

	videoSingleScenarioSchema = `{
		"modalities": ["text", "video"],
		"operations": [
			{
				"operation": "video.generate",
				"scenario": "text_to_video",
				"input_modalities": ["text"],
				"output_modalities": ["video"]
			}
		]
	}`
)

type testTenantFixture struct {
	org        Organization
	projectA   Project
	projectB   Project
	ownerUser  int
	viewerUser int
	otherUser  int
}

func setupCatalogPolicyTestEnv(t *testing.T) (*gorm.DB, *CatalogService, *PolicyService, testTenantFixture) {
	t.Helper()

	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	catalogSvc := NewCatalogService(db)
	catalogSvc.now = func() int64 { return testClockNow }

	policySvc := NewPolicyService(db)
	policySvc.now = func() int64 { return testClockNow }

	orgPubID, err := NewPublicID(PrefixOrganization)
	require.NoError(t, err)
	org := Organization{
		PublicID:    orgPubID,
		Name:        "Test Org",
		OwnerUserID: 101,
		Status:      StatusActive,
		Version:     1,
		CreatedAt:   testClockNow,
		UpdatedAt:   testClockNow,
	}
	require.NoError(t, db.Create(&org).Error)

	require.NoError(t, db.Create(&OrganizationMember{
		OrganizationID: org.ID,
		UserID:         101,
		Role:           OrgRoleOwner,
		Status:         StatusActive,
		Version:        1,
		CreatedAt:      testClockNow,
		UpdatedAt:      testClockNow,
	}).Error)
	require.NoError(t, db.Create(&OrganizationMember{
		OrganizationID: org.ID,
		UserID:         102,
		Role:           OrgRoleMember,
		Status:         StatusActive,
		Version:        1,
		CreatedAt:      testClockNow,
		UpdatedAt:      testClockNow,
	}).Error)

	projAPubID, err := NewPublicID(PrefixProject)
	require.NoError(t, err)
	projA := Project{
		PublicID:       projAPubID,
		OrganizationID: org.ID,
		Name:           "Project Alpha",
		Status:         StatusActive,
		PolicyVersion:  0,
		Version:        1,
		CreatedAt:      testClockNow,
		UpdatedAt:      testClockNow,
	}
	require.NoError(t, db.Create(&projA).Error)

	projBPubID, err := NewPublicID(PrefixProject)
	require.NoError(t, err)
	projB := Project{
		PublicID:       projBPubID,
		OrganizationID: org.ID,
		Name:           "Project Beta",
		Status:         StatusActive,
		PolicyVersion:  0,
		Version:        1,
		CreatedAt:      testClockNow,
		UpdatedAt:      testClockNow,
	}
	require.NoError(t, db.Create(&projB).Error)

	require.NoError(t, db.Create(&ProjectMember{
		OrganizationID: org.ID,
		ProjectID:      projA.ID,
		UserID:         102,
		Role:           ProjectRoleViewer,
		Status:         StatusActive,
		Version:        1,
		CreatedAt:      testClockNow,
		UpdatedAt:      testClockNow,
	}).Error)

	return db, catalogSvc, policySvc, testTenantFixture{
		org:        org,
		projectA:   projA,
		projectB:   projB,
		ownerUser:  101,
		viewerUser: 102,
		otherUser:  999,
	}
}

// insertSyntheticContractTestEvidence is a test-only fixture helper that writes a synthetic
// contract_test verification row directly to the isolated test DB. Production A05 paths never allow this.
func insertSyntheticContractTestEvidence(
	t *testing.T,
	db *gorm.DB,
	binding EndpointBinding,
	rev ModelRevision,
	sc OperationScenario,
	verifiedAt int64,
	expiresAt int64,
) CapabilityVerification {
	t.Helper()
	verif := CapabilityVerification{
		BindingID:         binding.ID,
		Operation:         sc.Operation,
		Scenario:          sc.Scenario,
		ContractHash:      rev.SchemaHash,
		ConfigFingerprint: binding.ConfigFingerprint,
		EvidenceKind:      EvidenceKindContractTest,
		EvidenceRef:       "synthetic://contract-test/fixture",
		Result:            VerificationResultPassed,
		VerifiedAt:        verifiedAt,
		ExpiresAt:         expiresAt,
		ActorUserID:       0,
		CreatedAt:         verifiedAt,
	}
	require.NoError(t, db.Create(&verif).Error)
	return verif
}

func TestValidateCapabilitySchemaDeterminismAndRejection(t *testing.T) {
	schemaOrderA := `{
		"modalities": ["text"],
		"operations": [{
			"operation": "chat",
			"scenario": "default",
			"parameters": {
				"temperature": {"type": "number", "min": 0, "max": 2, "default": 0},
				"stream": {"type": "boolean", "default": false}
			}
		}]
	}`
	schemaOrderB := `{
		"operations": [{
			"parameters": {
				"stream": {"default": false, "type": "boolean"},
				"temperature": {"default": 0, "max": 2, "min": 0, "type": "number"}
			},
			"scenario": "default",
			"operation": "chat"
		}],
		"modalities": ["text"]
	}`
	schemaWithoutExplicitZeros := `{
		"modalities": ["text"],
		"operations": [{
			"operation": "chat",
			"scenario": "default",
			"parameters": {
				"temperature": {"type": "number", "min": 0, "max": 2},
				"stream": {"type": "boolean"}
			}
		}]
	}`

	resA, err := ValidateCapabilitySchema(1, schemaOrderA)
	require.NoError(t, err)
	resB, err := ValidateCapabilitySchema(1, schemaOrderB)
	require.NoError(t, err)
	assert.Equal(t, resA.SchemaHash, resB.SchemaHash, "field order must not change canonical schema hash")
	assert.Equal(t, resA.CanonicalJSON, resB.CanonicalJSON)

	resNoZeros, err := ValidateCapabilitySchema(1, schemaWithoutExplicitZeros)
	require.NoError(t, err)
	assert.NotEqual(t, resA.SchemaHash, resNoZeros.SchemaHash, "explicit 0/false must produce a different hash from absent fields")

	resV2, err := ValidateCapabilitySchema(2, schemaOrderA)
	require.NoError(t, err)
	assert.NotEqual(t, resA.SchemaHash, resV2.SchemaHash, "schema_version must participate in schema hash")

	// Modality order in input_modalities / output_modalities must not affect SchemaHash.
	modOrderA := `{
		"modalities": ["text", "image"],
		"operations": [{
			"operation": "video.generate",
			"scenario": "image_to_video",
			"input_modalities": ["text", "image"],
			"output_modalities": ["video", "audio"]
		}]
	}`
	modOrderB := `{
		"modalities": ["image", "text"],
		"operations": [{
			"operation": "video.generate",
			"scenario": "image_to_video",
			"input_modalities": ["image", "text"],
			"output_modalities": ["audio", "video"]
		}]
	}`
	modResA, err := ValidateCapabilitySchema(1, modOrderA)
	require.NoError(t, err)
	modResB, err := ValidateCapabilitySchema(1, modOrderB)
	require.NoError(t, err)
	assert.Equal(t, modResA.SchemaHash, modResB.SchemaHash, "modality order must not change schema hash")
	assert.Equal(t, modResA.CanonicalJSON, modResB.CanonicalJSON)

	invalidCases := []struct {
		name   string
		schema string
	}{
		{
			name:   "remote $ref rejected",
			schema: `{"operations":[{"operation":"chat","scenario":"default","parameters":{"x":{"$ref":"https://example.com/schema.json"}}}]}`,
		},
		{
			name:   "unsupported keyword rejected",
			schema: `{"operations":[{"operation":"chat","scenario":"default"}],"unknown_key":true}`,
		},
		{
			name:   "invalid modality rejected",
			schema: `{"modalities":["hologram"],"operations":[{"operation":"chat","scenario":"default"}]}`,
		},
		{
			name:   "wildcard scenario rejected",
			schema: `{"operations":[{"operation":"chat","scenario":"*"}]}`,
		},
		{
			name:   "duplicate operation_scenario rejected",
			schema: `{"operations":[{"operation":"chat","scenario":"default"},{"operation":"chat","scenario":"default"}]}`,
		},
		{
			name:   "empty operations rejected",
			schema: `{"operations":[]}`,
		},
		{
			name:   "min greater than max rejected",
			schema: `{"operations":[{"operation":"chat","scenario":"default","parameters":{"temperature":{"type":"number","min":5,"max":2}}}]}`,
		},
		{
			name:   "min/max on string rejected",
			schema: `{"operations":[{"operation":"chat","scenario":"default","parameters":{"prompt":{"type":"string","min":1}}}]}`,
		},
		{
			name:   "negative min_length rejected",
			schema: `{"operations":[{"operation":"chat","scenario":"default","parameters":{"prompt":{"type":"string","min_length":-1}}}]}`,
		},
		{
			name:   "non-integer max_length rejected",
			schema: `{"operations":[{"operation":"chat","scenario":"default","parameters":{"prompt":{"type":"string","max_length":3.5}}}]}`,
		},
		{
			name:   "min_length greater than max_length rejected",
			schema: `{"operations":[{"operation":"chat","scenario":"default","parameters":{"prompt":{"type":"string","min_length":10,"max_length":5}}}]}`,
		},
		{
			name:   "empty enum rejected",
			schema: `{"operations":[{"operation":"chat","scenario":"default","parameters":{"mode":{"type":"string","enum":[]}}}]}`,
		},
		{
			name:   "empty depends_on rejected",
			schema: `{"operations":[{"operation":"chat","scenario":"default","parameters":{"mode":{"type":"string","depends_on":[]}}}]}`,
		},
		{
			name:   "non-string mutually_exclusive_with rejected",
			schema: `{"operations":[{"operation":"chat","scenario":"default","parameters":{"mode":{"type":"string","mutually_exclusive_with":[123]}}}]}`,
		},
		{
			name:   "non-string description rejected",
			schema: `{"operations":[{"operation":"chat","scenario":"default","parameters":{"mode":{"type":"string","description":42}}}]}`,
		},
		{
			name:   "non-object top-level constraints rejected",
			schema: `{"constraints":[],"operations":[{"operation":"chat","scenario":"default"}]}`,
		},
		{
			name:   "non-object top-level media_limits rejected",
			schema: `{"media_limits":"bad","operations":[{"operation":"chat","scenario":"default"}]}`,
		},
		{
			name:   "non-object operation media_limits rejected",
			schema: `{"operations":[{"operation":"chat","scenario":"default","media_limits":[]}]}`,
		},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ValidateCapabilitySchema(1, tc.schema)
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrCatalogInvalidInput)
		})
	}
}

func TestCatalogServiceAdminA01ToA07(t *testing.T) {
	ctx := context.Background()
	db, catalogSvc, _, _ := setupCatalogPolicyTestEnv(t)

	// A01: Create & list products, verify recommended_model_id ownership and CAS.
	prod1, err := catalogSvc.CreateProduct(ctx, CreateProductInput{
		ProductKey:   "  Acme-Video  ",
		Name:         "Acme Video Suite",
		DeveloperKey: "acme",
		Description:  "Video generation family",
	})
	require.NoError(t, err)
	assert.Equal(t, "acme-video", prod1.ProductKey)
	assert.Equal(t, int64(1), prod1.Version)

	prod2, err := catalogSvc.CreateProduct(ctx, CreateProductInput{
		ProductKey:   "acme-chat",
		Name:         "Acme Chat Suite",
		DeveloperKey: "acme",
	})
	require.NoError(t, err)

	// Duplicate product_key rejected.
	_, err = catalogSvc.CreateProduct(ctx, CreateProductInput{
		ProductKey:   "ACME-VIDEO",
		Name:         "Duplicate",
		DeveloperKey: "acme",
	})
	assert.ErrorIs(t, err, ErrCatalogConflict)

	prodList, err := catalogSvc.ListProducts(ctx, ListProductsFilter{DeveloperKey: "acme"})
	require.NoError(t, err)
	assert.Equal(t, int64(2), prodList.Total)

	// A02: Create models with exact-case model_key_hash.
	model1, err := catalogSvc.CreateCatalogModel(ctx, CreateCatalogModelInput{
		PublicModelID: "Acme-Video-1",
		ProductID:     prod1.ID,
		Visibility:    VisibilityPublic,
	})
	require.NoError(t, err)
	assert.Equal(t, SHA256Hex("Acme-Video-1"), model1.ModelKeyHash)

	model1Lower, err := catalogSvc.CreateCatalogModel(ctx, CreateCatalogModelInput{
		PublicModelID: "acme-video-1",
		ProductID:     prod1.ID,
		Visibility:    VisibilityPrivate,
	})
	require.NoError(t, err)
	assert.NotEqual(t, model1.ModelKeyHash, model1Lower.ModelKeyHash, "case-sensitive exact UTF-8 SHA-256 hash")

	model2, err := catalogSvc.CreateCatalogModel(ctx, CreateCatalogModelInput{
		PublicModelID: "acme-chat-1",
		ProductID:     prod2.ID,
		Visibility:    VisibilityPublic,
	})
	require.NoError(t, err)

	// A01 UpdateProduct: cross-product recommended_model_id must fail.
	_, err = catalogSvc.UpdateProduct(ctx, prod1.PublicID, UpdateProductInput{
		RecommendedModelID: &model2.ID,
		ExpectedVersion:    prod1.Version,
	})
	assert.ErrorIs(t, err, ErrCatalogInvalidInput)

	// A01 UpdateProduct: same-product recommended_model_id succeeds with CAS.
	prod1, err = catalogSvc.UpdateProduct(ctx, prod1.PublicID, UpdateProductInput{
		RecommendedModelID: &model1.ID,
		ExpectedVersion:    prod1.Version,
	})
	require.NoError(t, err)
	assert.Equal(t, model1.ID, prod1.RecommendedModelID)
	assert.Equal(t, int64(2), prod1.Version)

	// Stale expected_version fails with CAS conflict.
	_, err = catalogSvc.UpdateProduct(ctx, prod1.PublicID, UpdateProductInput{
		RecommendedModelID: &model1.ID,
		ExpectedVersion:    1,
	})
	assert.ErrorIs(t, err, ErrCatalogVersionConflict)

	// A03: Create draft revision, edit draft, validate -> immutable.
	revDraft, err := catalogSvc.CreateRevision(ctx, model1.PublicID, CreateRevisionInput{
		Revision:         "V1-Preview",
		CapabilitySchema: `{"invalid":true}`,
		SchemaVersion:    1,
	})
	require.NoError(t, err)
	assert.Equal(t, "v1-preview", revDraft.Revision)
	assert.Equal(t, RevisionLifecycleDraft, revDraft.Lifecycle)

	// A02 rejects draft revision as preview_revision_id.
	_, err = catalogSvc.UpdateCatalogModel(ctx, model1.PublicID, UpdateCatalogModelInput{
		PreviewRevisionPublicID: &revDraft.PublicID,
		ExpectedVersion:         model1.Version,
	})
	assert.ErrorIs(t, err, ErrCatalogConflict)

	// A03 validation rejects invalid schema and leaves draft untouched.
	_, err = catalogSvc.UpdateOrValidateRevision(ctx, revDraft.PublicID, UpdateRevisionInput{
		Validate:        true,
		ExpectedVersion: revDraft.Version,
	})
	assert.ErrorIs(t, err, ErrCatalogInvalidInput)

	// A03 edit draft + validate transitions to immutable validated with SchemaHash.
	validSchema := videoDualScenarioSchema
	revValidated, err := catalogSvc.UpdateOrValidateRevision(ctx, revDraft.PublicID, UpdateRevisionInput{
		CapabilitySchema: &validSchema,
		Validate:         true,
		ExpectedVersion:  revDraft.Version,
	})
	require.NoError(t, err)
	assert.Equal(t, RevisionLifecycleValidated, revValidated.Lifecycle)
	assert.Len(t, revValidated.SchemaHash, 64)
	assert.Equal(t, int64(2), revValidated.Version)

	// Validated revision rejects any further edits (immutability).
	_, err = catalogSvc.UpdateOrValidateRevision(ctx, revValidated.PublicID, UpdateRevisionInput{
		CapabilitySchema: &validSchema,
		ExpectedVersion:  revValidated.Version,
	})
	assert.ErrorIs(t, err, ErrRevisionImmutable)

	// Cross-model revision cannot be set as preview on model2.
	_, err = catalogSvc.UpdateCatalogModel(ctx, model2.PublicID, UpdateCatalogModelInput{
		PreviewRevisionPublicID: &revValidated.PublicID,
		ExpectedVersion:         model2.Version,
	})
	assert.ErrorIs(t, err, ErrCatalogInvalidInput)

	// A02 sets validated revision as preview_revision_id on model1.
	model1, err = catalogSvc.UpdateCatalogModel(ctx, model1.PublicID, UpdateCatalogModelInput{
		PreviewRevisionPublicID: &revValidated.PublicID,
		ExpectedVersion:         model1.Version,
	})
	require.NoError(t, err)
	assert.Equal(t, revValidated.ID, model1.PreviewRevisionID)
	assert.Equal(t, int64(0), model1.ActiveRevisionID)
	assert.Equal(t, int64(2), model1.Version)

	// A04: Endpoint binding rejects scenarios outside revision declaration.
	_, err = catalogSvc.CreateBinding(ctx, revValidated.PublicID, CreateBindingInput{
		OperationScenarios: []OperationScenario{{Operation: OperationChat, Scenario: DefaultScenario}},
		ChannelID:          10,
		UpstreamModel:      "upstream-video-v1",
		Protocol:           "openai-video",
	})
	assert.ErrorIs(t, err, ErrCatalogInvalidInput)

	// A04: Valid subset binding succeeds and computes ConfigFingerprint.
	binding, err := catalogSvc.CreateBinding(ctx, revValidated.PublicID, CreateBindingInput{
		OperationScenarios: []OperationScenario{
			{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
			{Operation: OperationVideoGenerate, Scenario: "image_to_video"},
		},
		ChannelID:     10,
		UpstreamModel: "upstream-video-v1",
		Protocol:      "openai-video",
	})
	require.NoError(t, err)
	assert.Len(t, binding.ConfigFingerprint, 64)

	// A05: Client cannot write contract_test evidence.
	_, err = catalogSvc.AppendManualAttestation(ctx, binding.PublicID, AppendManualAttestationInput{
		Operation:    OperationVideoGenerate,
		Scenario:     "text_to_video",
		EvidenceKind: EvidenceKindContractTest,
		EvidenceRef:  "forged://contract-test",
		Result:       VerificationResultPassed,
		ActorUserID:  101,
	})
	assert.ErrorIs(t, err, ErrCatalogInvalidInput)

	// A05: Manual attestation succeeds and is forced to EvidenceKindManualAttestation.
	manualVerif, err := catalogSvc.AppendManualAttestation(ctx, binding.PublicID, AppendManualAttestationInput{
		Operation:   OperationVideoGenerate,
		Scenario:    "text_to_video",
		EvidenceRef: "ticket://QA-101",
		Result:      VerificationResultPassed,
		ActorUserID: 101,
	})
	require.NoError(t, err)
	assert.Equal(t, EvidenceKindManualAttestation, manualVerif.EvidenceKind)

	verifs, err := catalogSvc.ListVerifications(ctx, binding.PublicID)
	require.NoError(t, err)
	assert.Len(t, verifs, 1)

	// A06: Readiness shows manual_attestation does NOT satisfy trusted evidence; pricing is not ready, while P2 funding gate is active.
	readiness, err := catalogSvc.GetRevisionReadiness(ctx, revValidated.PublicID, testClockNow)
	require.NoError(t, err)
	assert.False(t, readiness.Callable)
	assert.Equal(t, ReadinessStatusReady, readiness.Checks["schema"].Status)
	assert.Equal(t, ReadinessStatusReady, readiness.Checks["route"].Status)
	assert.Equal(t, ReadinessStatusNotReady, readiness.Checks["evidence"].Status)
	assert.Equal(t, ReadinessStatusNotReady, readiness.Checks["pricing"].Status)
	assert.Equal(t, ReadinessStatusReady, readiness.Checks["funding"].Status)
	assert.Contains(t, readiness.NotReadyReasons, ReasonEvidenceNotReady)
	assert.Contains(t, readiness.NotReadyReasons, ReasonPricingNotReady)
	assert.NotContains(t, readiness.NotReadyReasons, ReasonFundingNotReady)

	// A07: PublishRevision always returns ErrPublishPricingNotReady in P1 without mutating state.
	err = catalogSvc.PublishRevision(ctx, revValidated.PublicID)
	assert.ErrorIs(t, err, ErrPublishPricingNotReady)

	var reloadedModel CatalogModel
	require.NoError(t, db.Where("id = ?", model1.ID).First(&reloadedModel).Error)
	assert.Equal(t, int64(0), reloadedModel.ActiveRevisionID)
	var reloadedRev ModelRevision
	require.NoError(t, db.Where("id = ?", revValidated.ID).First(&reloadedRev).Error)
	assert.Equal(t, RevisionLifecycleValidated, reloadedRev.Lifecycle)
}

func TestPolicyAndCapabilitiesWithoutTrustedEvidenceAndWithSyntheticFixture(t *testing.T) {
	ctx := context.Background()
	db, catalogSvc, policySvc, env := setupCatalogPolicyTestEnv(t)

	prod, err := catalogSvc.CreateProduct(ctx, CreateProductInput{
		ProductKey:   "acme-vid",
		Name:         "Acme Video",
		DeveloperKey: "acme",
	})
	require.NoError(t, err)

	model, err := catalogSvc.CreateCatalogModel(ctx, CreateCatalogModelInput{
		PublicModelID: "acme-vid-pro",
		ProductID:     prod.ID,
		Visibility:    VisibilityPrivate,
	})
	require.NoError(t, err)

	// M02 must return ErrPreviewRevisionNotReady (409) when preview_revision_id is unset.
	_, err = policySvc.UpsertProjectModelPolicy(ctx, env.ownerUser, UpsertProjectModelPolicyInput{
		OrganizationID: env.org.ID,
		ProjectID:      env.projectA.ID,
		ModelPublicID:  model.PublicID,
		OperationScenarios: []OperationScenario{
			{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
		},
	})
	assert.ErrorIs(t, err, ErrPreviewRevisionNotReady)

	// Create and validate Revision A (text_to_video + image_to_video).
	revA, err := catalogSvc.CreateRevision(ctx, model.PublicID, CreateRevisionInput{
		Revision:         "rev-a",
		CapabilitySchema: videoDualScenarioSchema,
		SchemaVersion:    1,
	})
	require.NoError(t, err)
	revA, err = catalogSvc.UpdateOrValidateRevision(ctx, revA.PublicID, UpdateRevisionInput{
		Validate:        true,
		ExpectedVersion: revA.Version,
	})
	require.NoError(t, err)

	bindingA, err := catalogSvc.CreateBinding(ctx, revA.PublicID, CreateBindingInput{
		OperationScenarios: []OperationScenario{
			{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
			{Operation: OperationVideoGenerate, Scenario: "image_to_video"},
		},
		ChannelID:     20,
		UpstreamModel: "acme-vid-a",
		Protocol:      "acme-video-v1",
	})
	require.NoError(t, err)

	// Set preview_revision_id = revA.
	model, err = catalogSvc.UpdateCatalogModel(ctx, model.PublicID, UpdateCatalogModelInput{
		PreviewRevisionPublicID: &revA.PublicID,
		ExpectedVersion:         model.Version,
	})
	require.NoError(t, err)

	// Even with ZERO trusted evidence (only manual_attestation), M02 accepts compliant declaration
	// and increments projects.policy_version in the same transaction.
	_, err = catalogSvc.AppendManualAttestation(ctx, bindingA.PublicID, AppendManualAttestationInput{
		Operation:   OperationVideoGenerate,
		Scenario:    "text_to_video",
		EvidenceRef: "manual://check-1",
		Result:      VerificationResultPassed,
		ActorUserID: env.ownerUser,
	})
	require.NoError(t, err)

	policy, err := policySvc.UpsertProjectModelPolicy(ctx, env.ownerUser, UpsertProjectModelPolicyInput{
		OrganizationID: env.org.ID,
		ProjectID:      env.projectA.ID,
		ModelPublicID:  model.PublicID,
		OperationScenarios: []OperationScenario{
			{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
			{Operation: OperationVideoGenerate, Scenario: "image_to_video"},
		},
		Limits: `{"rpm":60}`,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), policy.Version)

	var projAfter Project
	require.NoError(t, db.Where("id = ?", env.projectA.ID).First(&projAfter).Error)
	assert.Equal(t, int64(1), projAfter.PolicyVersion)

	// M01 lists the saved policy.
	polList, err := policySvc.ListProjectModelPolicies(ctx, env.ownerUser, env.org.ID, env.projectA.ID)
	require.NoError(t, err)
	require.Len(t, polList, 1)
	assert.Equal(t, model.PublicID, polList[0].ModelID)

	// Anonymous C03/C04 cannot see private model.
	_, err = catalogSvc.GetCatalogModelDetail(ctx, model.PublicID, nil)
	assert.ErrorIs(t, err, ErrCatalogNotFound)
	_, err = catalogSvc.GetModelCapabilities(ctx, model.PublicID, nil, testClockNow)
	assert.ErrorIs(t, err, ErrCatalogNotFound)

	// Unapproved project B cannot see private model either.
	projectBSession := &MaaSPrincipal{
		Kind:           PrincipalKindSession,
		ActorUserID:    env.ownerUser,
		OrganizationID: env.org.ID,
		ProjectID:      env.projectB.ID,
	}
	_, err = catalogSvc.GetModelCapabilities(ctx, model.PublicID, projectBSession, testClockNow)
	assert.ErrorIs(t, err, ErrCatalogNotFound)

	// Approved project A (session & project_key) without trusted evidence:
	// preserves approved preview revision, returns empty operation_scenarios, evidence_not_ready, callable=false.
	projectASession := &MaaSPrincipal{
		Kind:           PrincipalKindSession,
		ActorUserID:    env.viewerUser,
		OrganizationID: env.org.ID,
		ProjectID:      env.projectA.ID,
	}
	projectAKey := &MaaSPrincipal{
		Kind:           PrincipalKindProjectKey,
		ProjectKeyID:   7001,
		OrganizationID: env.org.ID,
		ProjectID:      env.projectA.ID,
		Scopes: []KeyModelScope{
			{
				ModelID: model.PublicID,
				OperationScenarios: []OperationScenario{
					{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
				},
			},
		},
	}

	c04Session, err := catalogSvc.GetModelCapabilities(ctx, model.PublicID, projectASession, testClockNow)
	require.NoError(t, err)
	assert.Equal(t, revA.PublicID, c04Session.RevisionID)
	assert.True(t, c04Session.CatalogVisible)
	assert.True(t, c04Session.ProjectAllowed)
	assert.Empty(t, c04Session.OperationScenarios)
	assert.False(t, c04Session.Callable)
	assert.Contains(t, c04Session.NotReadyReasons, ReasonEvidenceNotReady)
	assert.Contains(t, c04Session.NotReadyReasons, ReasonPricingNotReady)
	assert.Contains(t, c04Session.NotReadyReasons, ReasonFundingNotReady)

	c04Key, err := catalogSvc.GetModelCapabilities(ctx, model.PublicID, projectAKey, testClockNow)
	require.NoError(t, err)
	assert.Equal(t, revA.PublicID, c04Key.RevisionID)
	assert.Empty(t, c04Key.OperationScenarios)
	assert.Contains(t, c04Key.NotReadyReasons, ReasonEvidenceNotReady)
	assert.False(t, c04Key.Callable)

	m03NoEvidence, err := policySvc.GetProjectModelAccess(ctx, *projectASession, model.PublicID, testClockNow)
	require.NoError(t, err)
	assert.Equal(t, revA.PublicID, m03NoEvidence.RevisionID)
	assert.Empty(t, m03NoEvidence.OperationScenarios)
	assert.Contains(t, m03NoEvidence.NotReadyReasons, ReasonEvidenceNotReady)
	assert.False(t, m03NoEvidence.Callable)

	// Inject synthetic contract_test evidence in isolated test DB -> positive intersection works.
	insertSyntheticContractTestEvidence(t, db, *bindingA, *revA,
		OperationScenario{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
		testClockNow-60, testClockNow+3600)
	insertSyntheticContractTestEvidence(t, db, *bindingA, *revA,
		OperationScenario{Operation: OperationVideoGenerate, Scenario: "image_to_video"},
		testClockNow-60, testClockNow+3600)

	// Session sees both scenarios; project_key is narrowed by its KeyModelScope to text_to_video only.
	c04SessionTrusted, err := catalogSvc.GetModelCapabilities(ctx, model.PublicID, projectASession, testClockNow)
	require.NoError(t, err)
	assert.Equal(t, []OperationScenario{
		{Operation: OperationVideoGenerate, Scenario: "image_to_video"},
		{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
	}, c04SessionTrusted.OperationScenarios)
	assert.False(t, c04SessionTrusted.Callable)
	assert.Equal(t, []string{ReasonFundingNotReady, ReasonPricingNotReady}, c04SessionTrusted.NotReadyReasons)

	c04KeyTrusted, err := catalogSvc.GetModelCapabilities(ctx, model.PublicID, projectAKey, testClockNow)
	require.NoError(t, err)
	assert.Equal(t, []OperationScenario{
		{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
	}, c04KeyTrusted.OperationScenarios)
	assert.False(t, c04KeyTrusted.Callable)

	// Expired clock invalidates evidence.
	c04Expired, err := catalogSvc.GetModelCapabilities(ctx, model.PublicID, projectASession, testClockNow+3600)
	require.NoError(t, err)
	assert.Empty(t, c04Expired.OperationScenarios)
	assert.Contains(t, c04Expired.NotReadyReasons, ReasonEvidenceNotReady)

	// Updating binding execution config changes ConfigFingerprint and invalidates old evidence.
	newUpstream := "acme-vid-a-v2"
	_, err = catalogSvc.UpdateBinding(ctx, bindingA.PublicID, UpdateBindingInput{
		UpstreamModel:   &newUpstream,
		ExpectedVersion: bindingA.Version,
	})
	require.NoError(t, err)

	c04FingerprintMismatch, err := catalogSvc.GetModelCapabilities(ctx, model.PublicID, projectASession, testClockNow)
	require.NoError(t, err)
	assert.Empty(t, c04FingerprintMismatch.OperationScenarios)
	assert.Contains(t, c04FingerprintMismatch.NotReadyReasons, ReasonEvidenceNotReady)
}

func TestPreviewSwitchAToBToAAndClearPreviewRecovery(t *testing.T) {
	ctx := context.Background()
	db, catalogSvc, policySvc, env := setupCatalogPolicyTestEnv(t)

	prod, err := catalogSvc.CreateProduct(ctx, CreateProductInput{
		ProductKey:   "switch-vid",
		Name:         "Switch Video",
		DeveloperKey: "acme",
	})
	require.NoError(t, err)

	model, err := catalogSvc.CreateCatalogModel(ctx, CreateCatalogModelInput{
		PublicModelID: "switch-vid-1",
		ProductID:     prod.ID,
		Visibility:    VisibilityPublic,
	})
	require.NoError(t, err)

	// Revision A: text_to_video + image_to_video.
	revA, err := catalogSvc.CreateRevision(ctx, model.PublicID, CreateRevisionInput{
		Revision:         "rev-a",
		CapabilitySchema: videoDualScenarioSchema,
		SchemaVersion:    1,
	})
	require.NoError(t, err)
	revA, err = catalogSvc.UpdateOrValidateRevision(ctx, revA.PublicID, UpdateRevisionInput{
		Validate:        true,
		ExpectedVersion: revA.Version,
	})
	require.NoError(t, err)
	bindingA, err := catalogSvc.CreateBinding(ctx, revA.PublicID, CreateBindingInput{
		OperationScenarios: []OperationScenario{
			{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
			{Operation: OperationVideoGenerate, Scenario: "image_to_video"},
		},
		ChannelID:     31,
		UpstreamModel: "vid-a",
		Protocol:      "video-v1",
	})
	require.NoError(t, err)
	insertSyntheticContractTestEvidence(t, db, *bindingA, *revA,
		OperationScenario{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
		testClockNow-10, testClockNow+7200)
	insertSyntheticContractTestEvidence(t, db, *bindingA, *revA,
		OperationScenario{Operation: OperationVideoGenerate, Scenario: "image_to_video"},
		testClockNow-10, testClockNow+7200)

	// Revision B: text_to_video only.
	revB, err := catalogSvc.CreateRevision(ctx, model.PublicID, CreateRevisionInput{
		Revision:         "rev-b",
		CapabilitySchema: videoSingleScenarioSchema,
		SchemaVersion:    1,
	})
	require.NoError(t, err)
	revB, err = catalogSvc.UpdateOrValidateRevision(ctx, revB.PublicID, UpdateRevisionInput{
		Validate:        true,
		ExpectedVersion: revB.Version,
	})
	require.NoError(t, err)
	bindingB, err := catalogSvc.CreateBinding(ctx, revB.PublicID, CreateBindingInput{
		OperationScenarios: []OperationScenario{
			{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
		},
		ChannelID:     32,
		UpstreamModel: "vid-b",
		Protocol:      "video-v1",
	})
	require.NoError(t, err)
	insertSyntheticContractTestEvidence(t, db, *bindingB, *revB,
		OperationScenario{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
		testClockNow-10, testClockNow+7200)

	// Step 1: Set preview = A and save project policy declaring both scenarios.
	model, err = catalogSvc.UpdateCatalogModel(ctx, model.PublicID, UpdateCatalogModelInput{
		PreviewRevisionPublicID: &revA.PublicID,
		ExpectedVersion:         model.Version,
	})
	require.NoError(t, err)

	_, err = policySvc.UpsertProjectModelPolicy(ctx, env.ownerUser, UpsertProjectModelPolicyInput{
		OrganizationID: env.org.ID,
		ProjectID:      env.projectA.ID,
		ModelPublicID:  model.PublicID,
		OperationScenarios: []OperationScenario{
			{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
			{Operation: OperationVideoGenerate, Scenario: "image_to_video"},
		},
	})
	require.NoError(t, err)

	sessionA := &MaaSPrincipal{
		Kind:           PrincipalKindSession,
		ActorUserID:    env.ownerUser,
		OrganizationID: env.org.ID,
		ProjectID:      env.projectA.ID,
	}

	// Verify A: both scenarios active.
	accessA, err := policySvc.GetProjectModelAccess(ctx, *sessionA, model.PublicID, testClockNow)
	require.NoError(t, err)
	assert.Equal(t, revA.PublicID, accessA.RevisionID)
	assert.Equal(t, []OperationScenario{
		{Operation: OperationVideoGenerate, Scenario: "image_to_video"},
		{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
	}, accessA.OperationScenarios)
	assert.False(t, accessA.Callable)

	// Step 2: Switch preview A -> B (policy is untouched; dynamic intersection narrows to text_to_video).
	model, err = catalogSvc.UpdateCatalogModel(ctx, model.PublicID, UpdateCatalogModelInput{
		PreviewRevisionPublicID: &revB.PublicID,
		ExpectedVersion:         model.Version,
	})
	require.NoError(t, err)

	accessB, err := policySvc.GetProjectModelAccess(ctx, *sessionA, model.PublicID, testClockNow)
	require.NoError(t, err)
	assert.Equal(t, revB.PublicID, accessB.RevisionID)
	assert.Equal(t, []OperationScenario{
		{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
	}, accessB.OperationScenarios)
	assert.Equal(t, []string{ReasonFundingNotReady, ReasonPricingNotReady}, accessB.NotReadyReasons)
	assert.False(t, accessB.Callable)

	capB, err := catalogSvc.GetModelCapabilities(ctx, model.PublicID, sessionA, testClockNow)
	require.NoError(t, err)
	assert.Equal(t, accessB.OperationScenarios, capB.OperationScenarios)

	// Step 3: Clear preview_revision_id -> C04 & M03 return preview_revision_not_ready.
	emptyRev := ""
	model, err = catalogSvc.UpdateCatalogModel(ctx, model.PublicID, UpdateCatalogModelInput{
		PreviewRevisionPublicID: &emptyRev,
		ExpectedVersion:         model.Version,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(0), model.PreviewRevisionID)

	accessCleared, err := policySvc.GetProjectModelAccess(ctx, *sessionA, model.PublicID, testClockNow)
	require.NoError(t, err)
	assert.Empty(t, accessCleared.RevisionID)
	assert.Empty(t, accessCleared.OperationScenarios)
	assert.Equal(t, []string{ReasonPreviewRevisionNotReady}, accessCleared.NotReadyReasons)
	assert.False(t, accessCleared.Callable)

	capCleared, err := catalogSvc.GetModelCapabilities(ctx, model.PublicID, sessionA, testClockNow)
	require.NoError(t, err)
	assert.Equal(t, []string{ReasonPreviewRevisionNotReady}, capCleared.NotReadyReasons)

	// Step 4: Switch preview back to A -> original project policy automatically recovers BOTH scenarios without re-saving.
	model, err = catalogSvc.UpdateCatalogModel(ctx, model.PublicID, UpdateCatalogModelInput{
		PreviewRevisionPublicID: &revA.PublicID,
		ExpectedVersion:         model.Version,
	})
	require.NoError(t, err)

	accessRecoveredA, err := policySvc.GetProjectModelAccess(ctx, *sessionA, model.PublicID, testClockNow)
	require.NoError(t, err)
	assert.Equal(t, revA.PublicID, accessRecoveredA.RevisionID)
	assert.Equal(t, []OperationScenario{
		{Operation: OperationVideoGenerate, Scenario: "image_to_video"},
		{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
	}, accessRecoveredA.OperationScenarios)
	assert.False(t, accessRecoveredA.Callable)

	// Public C01/C02/C03 anonymous view still sees only public metadata without preview_revision_id.
	pubProducts, err := catalogSvc.ListPublicProducts(ctx, PublicProductFilter{}, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(1), pubProducts.Total)
	assert.Equal(t, 1, pubProducts.Page)
	require.Len(t, pubProducts.Items, 1)
	assert.Equal(t, prod.PublicID, pubProducts.Items[0].ProductID)

	pubModels, err := catalogSvc.ListPublicModels(ctx, PublicModelFilter{}, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(1), pubModels.Total)
	assert.Equal(t, 1, pubModels.Page)
	require.Len(t, pubModels.Items, 1)
	assert.Equal(t, model.PublicID, pubModels.Items[0].ModelID)

	anonDetail, err := catalogSvc.GetCatalogModelDetail(ctx, model.PublicID, nil)
	require.NoError(t, err)
	assert.Empty(t, anonDetail.PreviewRevision, "anonymous detail must not expose preview_revision_id")
	assert.False(t, anonDetail.ProjectAllowed)

	anonCap, err := catalogSvc.GetModelCapabilities(ctx, model.PublicID, nil, testClockNow)
	require.NoError(t, err)
	assert.Empty(t, anonCap.RevisionID)
	assert.Empty(t, anonCap.OperationScenarios)
	assert.Equal(t, []string{ReasonPricingNotReady}, anonCap.NotReadyReasons)
}

func TestCatalogPolicyRegressionSecurityVisibilityAndPagination(t *testing.T) {
	ctx := context.Background()
	db, catalogSvc, policySvc, env := setupCatalogPolicyTestEnv(t)

	// Nil-DB services fail closed with ErrMaaSUnavailable.
	var nilCatalog *CatalogService
	_, err := nilCatalog.ListProducts(ctx, ListProductsFilter{})
	assert.ErrorIs(t, err, ErrMaaSUnavailable)
	_, err = NewCatalogService(nil).GetCatalogModel(ctx, "mdl_missing")
	assert.ErrorIs(t, err, ErrMaaSUnavailable)
	_, err = NewPolicyService(nil).ListProjectModelPolicies(ctx, env.ownerUser, env.org.ID, env.projectA.ID)
	assert.ErrorIs(t, err, ErrMaaSUnavailable)

	// DeveloperKey is normalized to lowercase on CreateProduct and UpdateProduct.
	prod1, err := catalogSvc.CreateProduct(ctx, CreateProductInput{
		ProductKey:   "dev-norm-1",
		Name:         "Dev Norm 1",
		DeveloperKey: "  OpenAI  ",
	})
	require.NoError(t, err)
	assert.Equal(t, "openai", prod1.DeveloperKey)

	newDev := "  Acme-Lab  "
	prod1, err = catalogSvc.UpdateProduct(ctx, prod1.PublicID, UpdateProductInput{
		DeveloperKey:    &newDev,
		ExpectedVersion: prod1.Version,
	})
	require.NoError(t, err)
	assert.Equal(t, "acme-lab", prod1.DeveloperKey)

	prod2, err := catalogSvc.CreateProduct(ctx, CreateProductInput{
		ProductKey:   "dev-norm-2",
		Name:         "Dev Norm 2",
		DeveloperKey: "ACME-LAB",
	})
	require.NoError(t, err)

	model1, err := catalogSvc.CreateCatalogModel(ctx, CreateCatalogModelInput{
		PublicModelID: "norm-model-1",
		ProductID:     prod1.ID,
		Visibility:    VisibilityPublic,
	})
	require.NoError(t, err)
	model2, err := catalogSvc.CreateCatalogModel(ctx, CreateCatalogModelInput{
		PublicModelID: "norm-model-2",
		ProductID:     prod2.ID,
		Visibility:    VisibilityPublic,
	})
	require.NoError(t, err)

	// GetCatalogModel single-resource read.
	gotModel, err := catalogSvc.GetCatalogModel(ctx, model1.PublicID)
	require.NoError(t, err)
	assert.Equal(t, model1.ID, gotModel.ID)
	_, err = catalogSvc.GetCatalogModel(ctx, "mdl_does_not_exist")
	assert.ErrorIs(t, err, ErrCatalogNotFound)

	// Pagination total on ListPublicProducts & ListPublicModels with case-insensitive DeveloperKey filter.
	pagedProducts, err := catalogSvc.ListPublicProducts(ctx, PublicProductFilter{DeveloperKey: "ACME-LAB", Page: 1, Size: 1}, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(2), pagedProducts.Total)
	assert.Len(t, pagedProducts.Items, 1)

	pagedModels, err := catalogSvc.ListPublicModels(ctx, PublicModelFilter{DeveloperKey: "ACME-LAB", Page: 1, Size: 1}, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(2), pagedModels.Total)
	assert.Len(t, pagedModels.Items, 1)
	_ = model2

	// Validate revision without any active binding -> C04/M03 must report route_not_ready, NOT evidence_not_ready.
	rev, err := catalogSvc.CreateRevision(ctx, model1.PublicID, CreateRevisionInput{
		Revision:         "v1",
		CapabilitySchema: videoSingleScenarioSchema,
		SchemaVersion:    1,
	})
	require.NoError(t, err)
	rev, err = catalogSvc.UpdateOrValidateRevision(ctx, rev.PublicID, UpdateRevisionInput{
		Validate:        true,
		ExpectedVersion: rev.Version,
	})
	require.NoError(t, err)
	model1, err = catalogSvc.UpdateCatalogModel(ctx, model1.PublicID, UpdateCatalogModelInput{
		PreviewRevisionPublicID: &rev.PublicID,
		ExpectedVersion:         model1.Version,
	})
	require.NoError(t, err)

	// PolicyService RBAC: outsider gets ErrNotFound, viewer gets ErrForbidden on write but can read M01/M03.
	_, err = policySvc.ListProjectModelPolicies(ctx, env.otherUser, env.org.ID, env.projectA.ID)
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = policySvc.UpsertProjectModelPolicy(ctx, env.otherUser, UpsertProjectModelPolicyInput{
		OrganizationID:     env.org.ID,
		ProjectID:          env.projectA.ID,
		ModelPublicID:      model1.PublicID,
		OperationScenarios: []OperationScenario{{Operation: OperationVideoGenerate, Scenario: "text_to_video"}},
	})
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = policySvc.UpsertProjectModelPolicy(ctx, env.viewerUser, UpsertProjectModelPolicyInput{
		OrganizationID:     env.org.ID,
		ProjectID:          env.projectA.ID,
		ModelPublicID:      model1.PublicID,
		OperationScenarios: []OperationScenario{{Operation: OperationVideoGenerate, Scenario: "text_to_video"}},
	})
	assert.ErrorIs(t, err, ErrForbidden)

	_, err = policySvc.UpsertProjectModelPolicy(ctx, env.ownerUser, UpsertProjectModelPolicyInput{
		OrganizationID:     env.org.ID,
		ProjectID:          env.projectA.ID,
		ModelPublicID:      model1.PublicID,
		OperationScenarios: []OperationScenario{{Operation: OperationVideoGenerate, Scenario: "text_to_video"}},
	})
	require.NoError(t, err)

	viewerPolicies, err := policySvc.ListProjectModelPolicies(ctx, env.viewerUser, env.org.ID, env.projectA.ID)
	require.NoError(t, err)
	assert.Len(t, viewerPolicies, 1)

	viewerSession := MaaSPrincipal{
		Kind:           PrincipalKindSession,
		ActorUserID:    env.viewerUser,
		OrganizationID: env.org.ID,
		ProjectID:      env.projectA.ID,
	}
	noRouteAccess, err := policySvc.GetProjectModelAccess(ctx, viewerSession, model1.PublicID, testClockNow)
	require.NoError(t, err)
	assert.Contains(t, noRouteAccess.NotReadyReasons, ReasonRouteNotReady)
	assert.NotContains(t, noRouteAccess.NotReadyReasons, ReasonEvidenceNotReady)

	// Dirty member.Role == OrgRoleOwner on non-owner user must NOT grant access to projectB (anti-enumeration 404).
	require.NoError(t, db.Model(&OrganizationMember{}).
		Where("organization_id = ? AND user_id = ?", env.org.ID, env.viewerUser).
		Update("role", OrgRoleOwner).Error)
	dirtyProjectBSession := MaaSPrincipal{
		Kind:           PrincipalKindSession,
		ActorUserID:    env.viewerUser,
		OrganizationID: env.org.ID,
		ProjectID:      env.projectB.ID,
	}
	_, err = catalogSvc.GetModelCapabilities(ctx, model1.PublicID, &dirtyProjectBSession, testClockNow)
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = policySvc.GetProjectModelAccess(ctx, dirtyProjectBSession, model1.PublicID, testClockNow)
	assert.ErrorIs(t, err, ErrNotFound)

	// Disabling parent ModelProduct hides model1 in C04 (anonymous & project) and M03.
	disabledStatus := CatalogStatusDisabled
	_, err = catalogSvc.UpdateProduct(ctx, prod1.PublicID, UpdateProductInput{
		Status:          &disabledStatus,
		ExpectedVersion: prod1.Version,
	})
	require.NoError(t, err)

	_, err = catalogSvc.GetModelCapabilities(ctx, model1.PublicID, nil, testClockNow)
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = catalogSvc.GetModelCapabilities(ctx, model1.PublicID, &viewerSession, testClockNow)
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = policySvc.GetProjectModelAccess(ctx, viewerSession, model1.PublicID, testClockNow)
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestCatalogAndPolicyHardeningRegressions(t *testing.T) {
	ctx := context.Background()
	db, catalogSvc, policySvc, env := setupCatalogPolicyTestEnv(t)

	// 1. Schema byte limit <= 65535 enforced on CreateRevision, draft UpdateOrValidateRevision, and ValidateCapabilitySchema.
	oversizedSchema := strings.Repeat("a", maxCapabilitySchemaBytes+1)
	_, err := ValidateCapabilitySchema(1, oversizedSchema)
	assert.ErrorIs(t, err, ErrCatalogInvalidInput)

	pubProd, err := catalogSvc.CreateProduct(ctx, CreateProductInput{
		ProductKey:   "hardening-pub-prod",
		Name:         "Hardening Public Product",
		DeveloperKey: "acme",
	})
	require.NoError(t, err)
	privProd, err := catalogSvc.CreateProduct(ctx, CreateProductInput{
		ProductKey:   "hardening-priv-prod",
		Name:         "Hardening Private Product",
		DeveloperKey: "acme",
	})
	require.NoError(t, err)

	pubModel, err := catalogSvc.CreateCatalogModel(ctx, CreateCatalogModelInput{
		PublicModelID: "acme/hardening-public",
		ProductID:     pubProd.ID,
		Visibility:    VisibilityPublic,
	})
	require.NoError(t, err)
	privModel, err := catalogSvc.CreateCatalogModel(ctx, CreateCatalogModelInput{
		PublicModelID: "acme/hardening-private",
		ProductID:     privProd.ID,
		Visibility:    VisibilityPrivate,
	})
	require.NoError(t, err)

	_, err = catalogSvc.CreateRevision(ctx, pubModel.PublicID, CreateRevisionInput{
		Revision:         "v-too-big",
		CapabilitySchema: oversizedSchema,
		SchemaVersion:    1,
	})
	assert.ErrorIs(t, err, ErrCatalogInvalidInput)

	pubRev, err := catalogSvc.CreateRevision(ctx, pubModel.PublicID, CreateRevisionInput{
		Revision:         "v1",
		CapabilitySchema: videoDualScenarioSchema,
		SchemaVersion:    1,
	})
	require.NoError(t, err)

	_, err = catalogSvc.UpdateOrValidateRevision(ctx, pubRev.PublicID, UpdateRevisionInput{
		CapabilitySchema: &oversizedSchema,
		Validate:         false,
		ExpectedVersion:  pubRev.Version,
	})
	assert.ErrorIs(t, err, ErrCatalogInvalidInput)

	pubRev, err = catalogSvc.UpdateOrValidateRevision(ctx, pubRev.PublicID, UpdateRevisionInput{
		Validate:        true,
		ExpectedVersion: pubRev.Version,
	})
	require.NoError(t, err)

	privRev, err := catalogSvc.CreateRevision(ctx, privModel.PublicID, CreateRevisionInput{
		Revision:         "v1",
		CapabilitySchema: videoSingleScenarioSchema,
		SchemaVersion:    1,
	})
	require.NoError(t, err)
	privRev, err = catalogSvc.UpdateOrValidateRevision(ctx, privRev.PublicID, UpdateRevisionInput{
		Validate:        true,
		ExpectedVersion: privRev.Version,
	})
	require.NoError(t, err)

	pubModel, err = catalogSvc.UpdateCatalogModel(ctx, pubModel.PublicID, UpdateCatalogModelInput{
		PreviewRevisionPublicID: &pubRev.PublicID,
		ExpectedVersion:         pubModel.Version,
	})
	require.NoError(t, err)
	privModel, err = catalogSvc.UpdateCatalogModel(ctx, privModel.PublicID, UpdateCatalogModelInput{
		PreviewRevisionPublicID: &privRev.PublicID,
		ExpectedVersion:         privModel.Version,
	})
	require.NoError(t, err)

	// 2. EndpointBinding: ExecutionConfig persisted & preserved on nil UpdateBinding, ProviderNamespaceHash <= 64, deprecated revision rejected.
	longHash := strings.Repeat("a", 65)
	_, err = catalogSvc.CreateBinding(ctx, pubRev.PublicID, CreateBindingInput{
		OperationScenarios:    []OperationScenario{{Operation: OperationVideoGenerate, Scenario: "text_to_video"}},
		ChannelID:             10,
		UpstreamModel:         "up-1",
		Protocol:              "openai",
		ProviderNamespaceHash: longHash,
	})
	assert.ErrorIs(t, err, ErrCatalogInvalidInput)

	binding, err := catalogSvc.CreateBinding(ctx, pubRev.PublicID, CreateBindingInput{
		OperationScenarios: []OperationScenario{{Operation: OperationVideoGenerate, Scenario: "text_to_video"}},
		ChannelID:          10,
		UpstreamModel:      "up-1",
		Protocol:           "openai",
		ExecutionConfig:    map[string]any{"timeout_sec": 30, "mode": "fast"},
	})
	require.NoError(t, err)
	assert.Equal(t, `{"mode":"fast","timeout_sec":30}`, binding.ExecutionConfig)

	_, err = catalogSvc.UpdateBinding(ctx, binding.PublicID, UpdateBindingInput{
		ProviderNamespaceHash: &longHash,
		ExpectedVersion:       binding.Version,
	})
	assert.ErrorIs(t, err, ErrCatalogInvalidInput)

	disabledStatus := BindingStatusDisabled
	updatedBinding, err := catalogSvc.UpdateBinding(ctx, binding.PublicID, UpdateBindingInput{
		Status:          &disabledStatus,
		ExpectedVersion: binding.Version,
	})
	require.NoError(t, err)
	assert.Equal(t, binding.ExecutionConfig, updatedBinding.ExecutionConfig)
	assert.Equal(t, binding.ConfigFingerprint, updatedBinding.ConfigFingerprint)

	// Deprecated revision rejects both CreateBinding and UpdateBinding.
	deprecatedRev, err := catalogSvc.CreateRevision(ctx, pubModel.PublicID, CreateRevisionInput{
		Revision:         "v-dep",
		CapabilitySchema: videoSingleScenarioSchema,
		SchemaVersion:    1,
	})
	require.NoError(t, err)
	depBinding, err := catalogSvc.CreateBinding(ctx, deprecatedRev.PublicID, CreateBindingInput{
		OperationScenarios: []OperationScenario{{Operation: OperationVideoGenerate, Scenario: "text_to_video"}},
		ChannelID:          10,
		UpstreamModel:      "up-dep",
		Protocol:           "openai",
	})
	require.NoError(t, err)
	require.NoError(t, db.Model(&ModelRevision{}).Where("id = ?", deprecatedRev.ID).Update("lifecycle", RevisionLifecycleDeprecated).Error)

	_, err = catalogSvc.CreateBinding(ctx, deprecatedRev.PublicID, CreateBindingInput{
		OperationScenarios: []OperationScenario{{Operation: OperationVideoGenerate, Scenario: "text_to_video"}},
		ChannelID:          11,
		UpstreamModel:      "up-dep-2",
		Protocol:           "openai",
	})
	assert.ErrorIs(t, err, ErrCatalogConflict)

	activeStatus := BindingStatusActive
	_, err = catalogSvc.UpdateBinding(ctx, depBinding.PublicID, UpdateBindingInput{
		Status:          &activeStatus,
		ExpectedVersion: depBinding.Version,
	})
	assert.ErrorIs(t, err, ErrCatalogConflict)

	// 3. PolicyService.UpsertProjectModelPolicy canonicalizes Limits whitespace.
	pubPol, err := policySvc.UpsertProjectModelPolicy(ctx, env.ownerUser, UpsertProjectModelPolicyInput{
		OrganizationID: env.org.ID,
		ProjectID:      env.projectA.ID,
		ModelPublicID:  pubModel.PublicID,
		OperationScenarios: []OperationScenario{
			{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
		},
		Limits: "  { \"rpm\" : 60, \"burst\": 10 }  ",
	})
	require.NoError(t, err)
	assert.Equal(t, `{"burst":10,"rpm":60}`, pubPol.Limits)

	privPol, err := policySvc.UpsertProjectModelPolicy(ctx, env.ownerUser, UpsertProjectModelPolicyInput{
		OrganizationID: env.org.ID,
		ProjectID:      env.projectA.ID,
		ModelPublicID:  privModel.PublicID,
		OperationScenarios: []OperationScenario{
			{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
		},
		Limits: "   ",
	})
	require.NoError(t, err)
	assert.Equal(t, "", privPol.Limits)

	// 4. ProjectKey least-privilege scoping on C01-C03.
	zeroScopeKey := &MaaSPrincipal{
		Kind:           PrincipalKindProjectKey,
		ProjectKeyID:   8001,
		OrganizationID: env.org.ID,
		ProjectID:      env.projectA.ID,
	}
	restrictedKey := &MaaSPrincipal{
		Kind:           PrincipalKindProjectKey,
		ProjectKeyID:   8002,
		OrganizationID: env.org.ID,
		ProjectID:      env.projectA.ID,
		Scopes: []KeyModelScope{
			{
				ModelID: pubModel.PublicID,
				OperationScenarios: []OperationScenario{
					{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
				},
			},
		},
	}

	c01Zero, err := catalogSvc.ListPublicProducts(ctx, PublicProductFilter{}, zeroScopeKey)
	require.NoError(t, err)
	require.Len(t, c01Zero.Items, 1)
	assert.Equal(t, pubProd.PublicID, c01Zero.Items[0].ProductID)

	c02Zero, err := catalogSvc.ListPublicModels(ctx, PublicModelFilter{}, zeroScopeKey)
	require.NoError(t, err)
	require.Len(t, c02Zero.Items, 1)
	assert.Equal(t, pubModel.PublicID, c02Zero.Items[0].ModelID)
	assert.Empty(t, c02Zero.Items[0].Operations)

	_, err = catalogSvc.GetCatalogModelDetail(ctx, privModel.PublicID, zeroScopeKey)
	assert.ErrorIs(t, err, ErrCatalogNotFound)
	pubDetailZero, err := catalogSvc.GetCatalogModelDetail(ctx, pubModel.PublicID, zeroScopeKey)
	require.NoError(t, err)
	assert.False(t, pubDetailZero.ProjectAllowed)
	assert.Empty(t, pubDetailZero.PreviewRevision)

	c02Restricted, err := catalogSvc.ListPublicModels(ctx, PublicModelFilter{}, restrictedKey)
	require.NoError(t, err)
	require.Len(t, c02Restricted.Items, 1)
	assert.Equal(t, pubModel.PublicID, c02Restricted.Items[0].ModelID)
	assert.Equal(t, []string{OperationVideoGenerate}, c02Restricted.Items[0].Operations)

	_, err = catalogSvc.GetCatalogModelDetail(ctx, privModel.PublicID, restrictedKey)
	assert.ErrorIs(t, err, ErrCatalogNotFound)
	pubDetailRestricted, err := catalogSvc.GetCatalogModelDetail(ctx, pubModel.PublicID, restrictedKey)
	require.NoError(t, err)
	assert.True(t, pubDetailRestricted.ProjectAllowed)
	assert.Equal(t, pubRev.PublicID, pubDetailRestricted.PreviewRevision)

	// 5. C04 anonymous path respects model.ActiveRevisionID.
	require.NoError(t, db.Model(&CatalogModel{}).Where("id = ?", pubModel.ID).Update("active_revision_id", pubRev.ID).Error)
	anonCap, err := catalogSvc.GetModelCapabilities(ctx, pubModel.PublicID, nil, testClockNow)
	require.NoError(t, err)
	assert.Equal(t, pubRev.PublicID, anonCap.RevisionID)
	assert.Equal(t, []OperationScenario{
		{Operation: OperationVideoGenerate, Scenario: "image_to_video"},
		{Operation: OperationVideoGenerate, Scenario: "text_to_video"},
	}, anonCap.OperationScenarios)

	// 6. Tampered SchemaHash fails readiness and evaluateProjectModelAccess with schema_not_validated.
	tamperedHash := strings.Repeat("0", 64)
	require.NoError(t, db.Model(&ModelRevision{}).Where("id = ?", pubRev.ID).Update("schema_hash", tamperedHash).Error)

	readiness, err := catalogSvc.GetRevisionReadiness(ctx, pubRev.PublicID, testClockNow)
	require.NoError(t, err)
	assert.Equal(t, ReadinessStatusNotReady, readiness.Checks["schema"].Status)
	assert.Contains(t, readiness.NotReadyReasons, ReasonSchemaNotValidated)

	sessionPrincipal := &MaaSPrincipal{
		Kind:           PrincipalKindSession,
		ActorUserID:    env.viewerUser,
		OrganizationID: env.org.ID,
		ProjectID:      env.projectA.ID,
	}
	tamperedCap, err := catalogSvc.GetModelCapabilities(ctx, pubModel.PublicID, sessionPrincipal, testClockNow)
	require.NoError(t, err)
	assert.Contains(t, tamperedCap.NotReadyReasons, ReasonSchemaNotValidated)
	assert.Empty(t, tamperedCap.OperationScenarios)

	// 7. Non-validated PreviewRevisionID is not exposed in C02/C03.
	require.NoError(t, db.Model(&ModelRevision{}).Where("id = ?", privRev.ID).Update("lifecycle", RevisionLifecycleDraft).Error)
	privDetailSession, err := catalogSvc.GetCatalogModelDetail(ctx, privModel.PublicID, sessionPrincipal)
	require.NoError(t, err)
	assert.Empty(t, privDetailSession.PreviewRevision)
}

func TestPublishedRevisionAllowsPolicyUpsertAndReportsCallableWhenFundedAndPriced(t *testing.T) {
	ctx := context.Background()
	db, catalogSvc, policySvc, env := setupCatalogPolicyTestEnv(t)
	pricingSvc := NewPricingService(db, func() time.Time { return time.Unix(testClockNow, 0).UTC() })
	ledgerSvc := NewLedgerService(db, func() time.Time { return time.Unix(testClockNow, 0).UTC() })

	prod, err := catalogSvc.CreateProduct(ctx, CreateProductInput{
		ProductKey:   "pub-chat",
		Name:         "Published Chat",
		DeveloperKey: "acme",
	})
	require.NoError(t, err)

	mdl, err := catalogSvc.CreateCatalogModel(ctx, CreateCatalogModelInput{
		PublicModelID: "acme/pub-chat",
		ProductID:     prod.ID,
		Visibility:    VisibilityPublic,
	})
	require.NoError(t, err)

	rev, err := catalogSvc.CreateRevision(ctx, mdl.PublicID, CreateRevisionInput{
		Revision:         "2026-01",
		CapabilitySchema: languageChatResponsesSchema,
		SchemaVersion:    1,
	})
	require.NoError(t, err)

	rev, err = catalogSvc.UpdateOrValidateRevision(ctx, rev.PublicID, UpdateRevisionInput{
		Validate:        true,
		ExpectedVersion: rev.Version,
	})
	require.NoError(t, err)

	salePrice, err := pricingSvc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:       PriceKindSale,
		TargetType: PriceTargetModelRevision,
		TargetID:   rev.ID,
		Revision:   "v1",
		Expression: "p * 2.0 + c * 6.0",
	})
	require.NoError(t, err)
	salePrice, err = pricingSvc.PublishPriceRevision(ctx, salePrice.PublicID, salePrice.Version)
	require.NoError(t, err)

	rev, err = catalogSvc.UpdateOrValidateRevision(ctx, rev.PublicID, UpdateRevisionInput{
		SalePriceRevisionID: &salePrice.ID,
		ExpectedVersion:     rev.Version,
	})
	require.NoError(t, err)

	binding, err := catalogSvc.CreateBinding(ctx, rev.PublicID, CreateBindingInput{
		OperationScenarios: []OperationScenario{
			{Operation: OperationChat, Scenario: DefaultScenario},
			{Operation: OperationResponses, Scenario: DefaultScenario},
		},
		ChannelID:     101,
		UpstreamModel: "upstream-chat",
		Protocol:      "openai-chat",
		Status:        BindingStatusActive,
	})
	require.NoError(t, err)

	costPrice, err := pricingSvc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:       PriceKindCost,
		TargetType: PriceTargetEndpointBinding,
		TargetID:   binding.ID,
		Revision:   "v1",
		Expression: "p * 1.0 + c * 3.0",
	})
	require.NoError(t, err)
	costPrice, err = pricingSvc.PublishPriceRevision(ctx, costPrice.PublicID, costPrice.Version)
	require.NoError(t, err)

	binding, err = catalogSvc.UpdateBinding(ctx, binding.PublicID, UpdateBindingInput{
		CostPriceRevisionID: &costPrice.ID,
		ExpectedVersion:     binding.Version,
	})
	require.NoError(t, err)

	insertSyntheticContractTestEvidence(t, db, *binding, *rev,
		OperationScenario{Operation: OperationChat, Scenario: DefaultScenario},
		testClockNow-60, testClockNow+3600)
	insertSyntheticContractTestEvidence(t, db, *binding, *rev,
		OperationScenario{Operation: OperationResponses, Scenario: DefaultScenario},
		testClockNow-60, testClockNow+3600)

	// Publish revision -> ActiveRevisionID is set, PreviewRevisionID remains 0.
	publishedRev, err := catalogSvc.PublishRevisionWithCAS(ctx, rev.PublicID, rev.Version)
	require.NoError(t, err)
	assert.Equal(t, RevisionLifecyclePublished, publishedRev.Lifecycle)

	// UpsertProjectModelPolicy must succeed against the published ActiveRevisionID.
	pol, err := policySvc.UpsertProjectModelPolicy(ctx, env.ownerUser, UpsertProjectModelPolicyInput{
		OrganizationID:     env.org.ID,
		ProjectID:          env.projectA.ID,
		ModelPublicID:      mdl.PublicID,
		OperationScenarios: []OperationScenario{{Operation: OperationChat, Scenario: DefaultScenario}},
		Status:             PolicyStatusActive,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), pol.Version)

	sessionPrincipal := &MaaSPrincipal{
		Kind:           PrincipalKindSession,
		ActorUserID:    env.ownerUser,
		OrganizationID: env.org.ID,
		ProjectID:      env.projectA.ID,
	}

	// Authenticated GetCatalogModelDetail populates ActiveRevisionID.
	detail, err := catalogSvc.GetCatalogModelDetail(ctx, mdl.PublicID, sessionPrincipal)
	require.NoError(t, err)
	assert.Equal(t, publishedRev.PublicID, detail.ActiveRevisionID)

	// Anonymous capabilities on published priced model reports Callable=true.
	anonCap, err := catalogSvc.GetModelCapabilities(ctx, mdl.PublicID, nil, testClockNow)
	require.NoError(t, err)
	assert.Equal(t, publishedRev.PublicID, anonCap.RevisionID)
	assert.True(t, anonCap.Callable)
	assert.Empty(t, anonCap.NotReadyReasons)

	// Before org deposit: project-scoped capabilities reports funding_not_ready and Callable=false.
	unfundedCap, err := catalogSvc.GetModelCapabilities(ctx, mdl.PublicID, sessionPrincipal, testClockNow)
	require.NoError(t, err)
	assert.Equal(t, publishedRev.PublicID, unfundedCap.RevisionID)
	assert.False(t, unfundedCap.Callable)
	assert.Equal(t, []string{ReasonFundingNotReady}, unfundedCap.NotReadyReasons)

	// Fund the org billing account -> project-scoped C04 and M03 report Callable=true with empty NotReadyReasons.
	_, err = ledgerSvc.Deposit(ctx, DepositInput{
		BusinessKey:    "dep-published-callable-001",
		OrganizationID: env.org.ID,
		AmountQuota:    500000,
		Currency:       "USD",
	})
	require.NoError(t, err)

	fundedCap, err := catalogSvc.GetModelCapabilities(ctx, mdl.PublicID, sessionPrincipal, testClockNow)
	require.NoError(t, err)
	assert.Equal(t, publishedRev.PublicID, fundedCap.RevisionID)
	assert.True(t, fundedCap.Callable)
	assert.Empty(t, fundedCap.NotReadyReasons)
	assert.Equal(t, []OperationScenario{{Operation: OperationChat, Scenario: DefaultScenario}}, fundedCap.OperationScenarios)

	fundedAccess, err := policySvc.GetProjectModelAccess(ctx, *sessionPrincipal, mdl.PublicID, testClockNow)
	require.NoError(t, err)
	assert.True(t, fundedAccess.Callable)
	assert.Empty(t, fundedAccess.NotReadyReasons)
}
