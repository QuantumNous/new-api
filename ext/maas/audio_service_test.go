package maas

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const audioCapabilitySchema = `{
  "modalities": ["text", "audio"],
  "operations": [
    {
      "operation": "audio.synthesize",
      "scenario": "default",
      "input_modalities": ["text"],
      "output_modalities": ["audio"]
    },
    {
      "operation": "audio.transcribe",
      "scenario": "default",
      "input_modalities": ["audio"],
      "output_modalities": ["text"]
    }
  ]
}`

type audioJobTestFixture struct {
	db         *gorm.DB
	now        time.Time
	jobSvc     *JobService
	ledgerSvc  *LedgerService
	pricingSvc *PricingService
	catalogSvc *CatalogService
	org        Organization
	project    Project
	model      *CatalogModel
	revision   *ModelRevision
	binding    *EndpointBinding
	principal  MaaSPrincipal
}

func setupAudioJobTestFixture(t *testing.T, opName, saleExpr, costExpr string, initialQuota int64) audioJobTestFixture {
	t.Helper()
	ctx := context.Background()
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	now := time.Unix(1_765_100_000, 0).UTC()
	clock := func() time.Time { return now }

	catalogSvc := NewCatalogService(db)
	catalogSvc.now = func() int64 { return now.Unix() }
	pricingSvc := NewPricingService(db, clock)
	ledgerSvc := NewLedgerService(db, clock)
	jobSvc := NewJobService(db, clock)

	org := createLedgerTestOrg(t, db, "Audio Jobs Test Org", 601)
	projPubID, err := NewPublicID(PrefixProject)
	require.NoError(t, err)
	proj := Project{
		PublicID:       projPubID,
		OrganizationID: org.ID,
		Name:           "Audio Jobs Project",
		Status:         StatusActive,
		Version:        1,
		CreatedAt:      now.Unix(),
		UpdatedAt:      now.Unix(),
	}
	require.NoError(t, db.Create(&proj).Error)

	_, err = ledgerSvc.EnsureAccount(ctx, org.ID)
	require.NoError(t, err)
	if initialQuota > 0 {
		_, err = ledgerSvc.Deposit(ctx, DepositInput{
			BusinessKey:    "dep:audio-job:init",
			OrganizationID: org.ID,
			AmountQuota:    initialQuota,
			Currency:       "USD",
		})
		require.NoError(t, err)
	}

	prod, err := catalogSvc.CreateProduct(ctx, CreateProductInput{
		ProductKey:   "acme-audio",
		Name:         "Acme Audio",
		DeveloperKey: "acme",
	})
	require.NoError(t, err)
	mdl, err := catalogSvc.CreateCatalogModel(ctx, CreateCatalogModelInput{
		PublicModelID: "acme/audio-v1",
		ProductID:     prod.ID,
		Visibility:    VisibilityPublic,
	})
	require.NoError(t, err)
	rev, err := catalogSvc.CreateRevision(ctx, mdl.PublicID, CreateRevisionInput{
		Revision:         "2026-12",
		CapabilitySchema: audioCapabilitySchema,
		SchemaVersion:    1,
	})
	require.NoError(t, err)
	rev, err = catalogSvc.UpdateOrValidateRevision(ctx, rev.PublicID, UpdateRevisionInput{
		Validate:        true,
		ExpectedVersion: rev.Version,
	})
	require.NoError(t, err)

	binding, err := catalogSvc.CreateBinding(ctx, rev.PublicID, CreateBindingInput{
		OperationScenarios: []OperationScenario{
			{Operation: OperationAudioSynthesize, Scenario: DefaultScenario},
			{Operation: OperationAudioTranscribe, Scenario: DefaultScenario},
		},
		ChannelID:     91,
		UpstreamModel: "gpt-audio-v1",
		Protocol:      "openai-audio",
	})
	require.NoError(t, err)
	insertTrustedContractVerification(t, db, *binding, *rev, OperationAudioSynthesize, DefaultScenario, now.Unix())
	insertTrustedContractVerification(t, db, *binding, *rev, OperationAudioTranscribe, DefaultScenario, now.Unix())

	saleRev, err := pricingSvc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:       PriceKindSale,
		TargetType: PriceTargetModelRevision,
		TargetID:   rev.ID,
		Revision:   "sale-v1",
		Unit:       PriceUnitAudio,
		Expression: saleExpr,
	})
	require.NoError(t, err)
	saleRev, err = pricingSvc.PublishPriceRevision(ctx, saleRev.PublicID, saleRev.Version)
	require.NoError(t, err)

	costRev, err := pricingSvc.CreatePriceRevision(ctx, CreatePriceRevisionInput{
		Kind:       PriceKindCost,
		TargetType: PriceTargetEndpointBinding,
		TargetID:   binding.ID,
		Revision:   "cost-v1",
		Unit:       PriceUnitAudio,
		Expression: costExpr,
	})
	require.NoError(t, err)
	costRev, err = pricingSvc.PublishPriceRevision(ctx, costRev.PublicID, costRev.Version)
	require.NoError(t, err)

	rev, err = catalogSvc.UpdateOrValidateRevision(ctx, rev.PublicID, UpdateRevisionInput{
		SalePriceRevisionID: &saleRev.ID,
		ExpectedVersion:     rev.Version,
	})
	require.NoError(t, err)
	binding, err = catalogSvc.UpdateBinding(ctx, binding.PublicID, UpdateBindingInput{
		CostPriceRevisionID: &costRev.ID,
		ExpectedVersion:     binding.Version,
	})
	require.NoError(t, err)

	readiness, err := catalogSvc.GetRevisionReadiness(ctx, rev.PublicID, now.Unix())
	require.NoError(t, err)
	require.Equal(t, ReadinessStatusReady, readiness.Checks["delivery"].Status)
	require.Empty(t, readiness.NotReadyReasons)

	rev, err = catalogSvc.PublishRevisionWithCAS(ctx, rev.PublicID, rev.Version)
	require.NoError(t, err)

	encodedScenarios, err := MarshalOperationScenarios([]OperationScenario{
		{Operation: OperationAudioSynthesize, Scenario: DefaultScenario},
		{Operation: OperationAudioTranscribe, Scenario: DefaultScenario},
	})
	require.NoError(t, err)
	require.NoError(t, db.Create(&ProjectModelPolicy{
		OrganizationID:     org.ID,
		ProjectID:          proj.ID,
		CatalogModelID:     mdl.ID,
		OperationScenarios: encodedScenarios,
		Status:             PolicyStatusActive,
		Version:            1,
		CreatedAt:          now.Unix(),
		UpdatedAt:          now.Unix(),
	}).Error)

	principal := MaaSPrincipal{
		Kind:           PrincipalKindProjectKey,
		ProjectKeyID:   291,
		OrganizationID: org.ID,
		ProjectID:      proj.ID,
		Scopes: []KeyModelScope{
			{
				ModelID: mdl.PublicID,
				OperationScenarios: []OperationScenario{
					{Operation: opName, Scenario: DefaultScenario},
				},
			},
		},
	}

	return audioJobTestFixture{
		db:         db,
		now:        now,
		jobSvc:     jobSvc,
		ledgerSvc:  ledgerSvc,
		pricingSvc: pricingSvc,
		catalogSvc: catalogSvc,
		org:        org,
		project:    proj,
		model:      mdl,
		revision:   rev,
		binding:    binding,
		principal:  principal,
	}
}

func TestValidateAudioHeaderSanity(t *testing.T) {
	tests := []struct {
		name      string
		mime      string
		header    []byte
		wantErrIs error
	}{
		{
			name:      "empty_payload_rejected",
			mime:      "audio/mpeg",
			header:    nil,
			wantErrIs: ErrInvalidInput,
		},
		{
			name:      "empty_slice_rejected",
			mime:      "",
			header:    []byte{},
			wantErrIs: ErrInvalidInput,
		},
		{
			name:   "valid_wav",
			mime:   "audio/wav",
			header: []byte{'R', 'I', 'F', 'F', 0x24, 0x00, 0x00, 0x00, 'W', 'A', 'V', 'E', 'f', 'm', 't', ' '},
		},
		{
			name:   "valid_mp3_id3",
			mime:   "audio/mpeg",
			header: []byte{'I', 'D', '3', 0x03, 0x00, 0x00, 0x00, 0x00, 0x00, 0x21},
		},
		{
			name:   "valid_mp3_sync_frame",
			mime:   "audio/mp3",
			header: []byte{0xFF, 0xFB, 0x90, 0x64, 0x00, 0x00},
		},
		{
			name:   "valid_ogg",
			mime:   "audio/ogg",
			header: []byte{'O', 'g', 'g', 'S', 0x00, 0x02, 0x00, 0x00},
		},
		{
			name:   "valid_flac",
			mime:   "audio/flac",
			header: []byte{'f', 'L', 'a', 'C', 0x00, 0x00, 0x00, 0x22},
		},
		{
			name:   "valid_webm",
			mime:   "audio/webm",
			header: []byte{0x1A, 0x45, 0xDF, 0xA3, 0x9F, 0x42, 0x86, 0x81},
		},
		{
			name:   "valid_mp4_m4a",
			mime:   "audio/mp4",
			header: []byte{0x00, 0x00, 0x00, 0x20, 'f', 't', 'y', 'p', 'M', '4', 'A', ' '},
		},
		{
			name:   "valid_wav_with_generic_mime",
			mime:   "application/octet-stream",
			header: []byte{'R', 'I', 'F', 'F', 0x24, 0x00, 0x00, 0x00, 'W', 'A', 'V', 'E'},
		},
		{
			name:      "html_disguised_as_mp3",
			mime:      "audio/mpeg",
			header:    []byte("<!DOCTYPE html><html><body>not audio</body></html>"),
			wantErrIs: ErrInvalidInput,
		},
		{
			name:      "html_tag_with_empty_mime",
			mime:      "",
			header:    []byte("  <html><body>oops</body></html>"),
			wantErrIs: ErrInvalidInput,
		},
		{
			name:      "json_disguised_as_wav",
			mime:      "audio/wav",
			header:    []byte(`{"error":"bad gateway"}`),
			wantErrIs: ErrInvalidInput,
		},
		{
			name:      "png_disguised_as_audio",
			mime:      "audio/mpeg",
			header:    []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A},
			wantErrIs: ErrInvalidInput,
		},
		{
			name:      "jpeg_disguised_as_audio",
			mime:      "",
			header:    []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10},
			wantErrIs: ErrInvalidInput,
		},
		{
			name:      "pdf_disguised_as_audio",
			mime:      "audio/ogg",
			header:    []byte("%PDF-1.7\n1 0 obj"),
			wantErrIs: ErrInvalidInput,
		},
		{
			name:      "declared_mp3_actual_wav_mismatch",
			mime:      "audio/mpeg",
			header:    []byte{'R', 'I', 'F', 'F', 0x24, 0x00, 0x00, 0x00, 'W', 'A', 'V', 'E'},
			wantErrIs: ErrInvalidInput,
		},
		{
			name:      "declared_wav_actual_ogg_mismatch",
			mime:      "audio/wav",
			header:    []byte{'O', 'g', 'g', 'S', 0x00, 0x02, 0x00, 0x00},
			wantErrIs: ErrInvalidInput,
		},
		{
			name:      "unsupported_non_audio_declared_mime",
			mime:      "text/html",
			header:    []byte{'I', 'D', '3', 0x03, 0x00, 0x00},
			wantErrIs: ErrInvalidInput,
		},
		{
			name:   "raw_pcm_starting_with_json_brace_allowed",
			mime:   "audio/pcm",
			header: []byte{'{', 0x01, 0x02, 0x03, 0x04, 0x05},
		},
		{
			name:   "raw_l16_starting_with_json_bracket_allowed",
			mime:   "audio/l16; rate=16000",
			header: []byte{'[', 0x00, 0x10, 0x20, 0x30, 0x40},
		},
		{
			name:      "raw_pcm_still_rejects_png_binary",
			mime:      "audio/pcm",
			header:    []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A},
			wantErrIs: ErrInvalidInput,
		},
		{
			name:   "valid_aac_adts_f1",
			mime:   "audio/aac",
			header: []byte{0xFF, 0xF1, 0x50, 0x80, 0x02, 0x1F, 0xFC},
		},
		{
			name:   "valid_aac_adts_f9",
			mime:   "audio/x-aac",
			header: []byte{0xFF, 0xF9, 0x50, 0x80, 0x02, 0x1F, 0xFC},
		},
		{
			name:   "valid_aac_adif",
			mime:   "audio/aac",
			header: []byte{'A', 'D', 'I', 'F', 0x00, 0x00, 0x00, 0x00},
		},
		{
			name:   "valid_aac_in_mp4_ftyp",
			mime:   "audio/aac",
			header: []byte{0x00, 0x00, 0x00, 0x20, 'f', 't', 'y', 'p', 'M', '4', 'A', ' '},
		},
		{
			name:   "valid_mp3_leading_zero_padding",
			mime:   "audio/mpeg",
			header: []byte{0x00, 0x00, 0x00, 0xFF, 0xFB, 0x90, 0x64, 0x00},
		},
		{
			name:      "invalid_mp3_reserved_ff_e0_rejected",
			mime:      "audio/mpeg",
			header:    []byte{0xFF, 0xE0, 0x00, 0x00, 0x00, 0x00},
			wantErrIs: ErrInvalidInput,
		},
		{
			name:      "invalid_mp3_reserved_version_ff_eb_rejected",
			mime:      "audio/mp3",
			header:    []byte{0xFF, 0xEB, 0x90, 0x64, 0x00, 0x00},
			wantErrIs: ErrInvalidInput,
		},
		{
			name:      "ftyp_heic_image_rejected",
			mime:      "audio/mp4",
			header:    []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'h', 'e', 'i', 'c'},
			wantErrIs: ErrInvalidInput,
		},
		{
			name:      "ftyp_heix_image_rejected",
			mime:      "audio/mp4",
			header:    []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'h', 'e', 'i', 'x'},
			wantErrIs: ErrInvalidInput,
		},
		{
			name:      "ftyp_avif_image_rejected",
			mime:      "audio/mp4",
			header:    []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'a', 'v', 'i', 'f'},
			wantErrIs: ErrInvalidInput,
		},
		{
			name:      "ftyp_avis_image_rejected_for_aac",
			mime:      "audio/aac",
			header:    []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'a', 'v', 'i', 's'},
			wantErrIs: ErrInvalidInput,
		},
		{
			name:      "ftyp_mif1_image_rejected_for_octet_stream",
			mime:      "application/octet-stream",
			header:    []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'm', 'i', 'f', '1'},
			wantErrIs: ErrInvalidInput,
		},
		{
			name:      "octet_stream_unrecognized_bytes_rejected",
			mime:      "application/octet-stream",
			header:    []byte("plain text that is not audio"),
			wantErrIs: ErrInvalidInput,
		},
		{
			name:      "empty_mime_unrecognized_bytes_rejected",
			mime:      "",
			header:    []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06},
			wantErrIs: ErrInvalidInput,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateAudioHeaderSanity(tc.mime, tc.header)
			if tc.wantErrIs != nil {
				require.ErrorIs(t, err, tc.wantErrIs)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestAudioService_TTSBoundsSettlementAndIdempotency(t *testing.T) {
	ctx := context.Background()
	// Sale: $0.00002/char ($20/1M chars = 10 quota/char); Cost: $0.00001/char (5 quota/char).
	f := setupAudioJobTestFixture(t, OperationAudioSynthesize, `u("characters") * 0.00002`, `u("characters") * 0.00001`, 2_000_000)

	// 1. Bounds: 0 and > MaxTTSInputCharacters rejected with ErrInvalidInput.
	_, err := f.jobSvc.AdmitAudioOperation(ctx, AdmitAudioInput{
		Principal:       f.principal,
		ModelID:         f.model.PublicModelID,
		Operation:       OperationAudioSynthesize,
		PayloadHash:     SHA256Hex("tts-zero"),
		InputCharacters: 0,
	})
	require.ErrorIs(t, err, ErrInvalidInput)

	_, err = f.jobSvc.AdmitAudioOperation(ctx, AdmitAudioInput{
		Principal:       f.principal,
		ModelID:         f.model.PublicModelID,
		Operation:       OperationAudioSynthesize,
		PayloadHash:     SHA256Hex("tts-over"),
		InputCharacters: MaxTTSInputCharacters + 1,
	})
	require.ErrorIs(t, err, ErrInvalidInput)

	// 2. Valid TTS admission: 1,000 chars -> 10,000 quota reserved.
	admitted, err := f.jobSvc.AdmitAudioOperation(ctx, AdmitAudioInput{
		Principal:       f.principal,
		ModelID:         f.model.PublicModelID,
		Operation:       OperationAudioSynthesize,
		PayloadHash:     SHA256Hex("tts-1000"),
		IdempotencyKey:  "idem-tts-1",
		InputCharacters: 1000,
		Voice:           "alloy",
		Format:          "mp3",
	})
	require.NoError(t, err)
	assert.False(t, admitted.Replayed)
	assert.Equal(t, int64(10_000), admitted.Operation.MaxChargeQuota)
	assert.Equal(t, int64(10_000), admitted.Reservation.ReservedQuota)

	// 3. Idempotent replay returns same operation without double-reserving.
	replayed, err := f.jobSvc.AdmitAudioOperation(ctx, AdmitAudioInput{
		Principal:       f.principal,
		ModelID:         f.model.PublicModelID,
		Operation:       OperationAudioSynthesize,
		PayloadHash:     SHA256Hex("tts-1000"),
		IdempotencyKey:  "idem-tts-1",
		InputCharacters: 1000,
		Voice:           "alloy",
		Format:          "mp3",
	})
	require.NoError(t, err)
	assert.True(t, replayed.Replayed)
	assert.Equal(t, admitted.Operation.ID, replayed.Operation.ID)
	assert.Equal(t, admitted.Attempt.ID, replayed.Attempt.ID)

	// Conflicting payload hash for same idempotency key fails with ErrIdempotencyConflict.
	_, err = f.jobSvc.AdmitAudioOperation(ctx, AdmitAudioInput{
		Principal:       f.principal,
		ModelID:         f.model.PublicModelID,
		Operation:       OperationAudioSynthesize,
		PayloadHash:     SHA256Hex("tts-different"),
		IdempotencyKey:  "idem-tts-1",
		InputCharacters: 1000,
	})
	require.ErrorIs(t, err, ErrIdempotencyConflict)

	// 4. Settle with partial output (600 actual chars < 1000 reserved): captures 6,000, releases 4,000.
	settled, err := f.jobSvc.SettleAudioOperation(ctx, SettleAudioInput{
		OrganizationID:    f.org.ID,
		OperationID:       admitted.Operation.ID,
		AttemptID:         admitted.Attempt.ID,
		ExpectedVersion:   int(admitted.Operation.Version),
		ProviderRequestID: "prov-tts-1",
		HTTPStatus:        200,
		LatencyMs:         240,
		ActualCharacters:  600,
		OutputAudioBytes:  48_000,
		PartialOutput:     true,
	})
	require.NoError(t, err)
	assert.Equal(t, ExecStateSucceeded, settled.Operation.ExecutionState)
	assert.Equal(t, DeliveryStateReady, settled.Operation.DeliveryState)
	assert.Equal(t, FundingStateSettled, settled.Operation.FundingState)
	assert.Equal(t, int64(6_000), settled.CapturedQuota)
	assert.Equal(t, int64(4_000), settled.ReleasedQuota)
	assert.Equal(t, int64(3_000), settled.ActualCostQuota)
	assert.Equal(t, UsageCompletenessPartial, settled.UsageEvent.Completeness)
	assert.Equal(t, UsageSourceUpstream, settled.UsageEvent.Source)

	var usageDoc map[string]any
	require.NoError(t, common.UnmarshalJsonStr(settled.UsageEvent.NormalizedUsage, &usageDoc))
	assert.Equal(t, true, usageDoc["partial_output"])
	assert.Equal(t, float64(600), usageDoc["characters"])
	assert.Equal(t, float64(48_000), usageDoc["output_audio_bytes"])

	acctSummary, err := f.ledgerSvc.GetAccountSummary(ctx, f.org.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(2_000_000-6_000), acctSummary.Account.AvailableQuota)
	assert.Equal(t, int64(0), acctSummary.Account.ReservedQuota)
	recon, err := f.ledgerSvc.ReconcileAccount(ctx, acctSummary.Account.ID)
	require.NoError(t, err)
	assert.False(t, recon.Drifted)
}

func TestAudioService_ASRBoundsMissingUsageFallbackAndAssetLocking(t *testing.T) {
	ctx := context.Background()
	// Sale: $0.0002/sec (100 quota/sec); Cost: $0.0001/sec (50 quota/sec).
	f := setupAudioJobTestFixture(t, OperationAudioTranscribe, `u("audio_seconds") * 0.0002`, `u("audio_seconds") * 0.0001`, 2_000_000)

	// 1. Exceeding MaxASRAudioBytes or explicit MaxASRAudioDurationSeconds rejected.
	_, err := f.jobSvc.AdmitAudioOperation(ctx, AdmitAudioInput{
		Principal:   f.principal,
		ModelID:     f.model.PublicModelID,
		Operation:   OperationAudioTranscribe,
		PayloadHash: SHA256Hex("asr-too-big"),
		AudioBytes:  MaxASRAudioBytes + 1,
	})
	require.ErrorIs(t, err, ErrInvalidInput)

	_, err = f.jobSvc.AdmitAudioOperation(ctx, AdmitAudioInput{
		Principal:            f.principal,
		ModelID:              f.model.PublicModelID,
		Operation:            OperationAudioTranscribe,
		PayloadHash:          SHA256Hex("asr-too-long"),
		AudioBytes:           32_000,
		AudioDurationSeconds: MaxASRAudioDurationSeconds + 1,
	})
	require.ErrorIs(t, err, ErrInvalidInput)

	// 2. Input asset validation: pending and expired assets are rejected.
	pendingAsset := Asset{
		PublicID:        "ast_audio_pending",
		OrganizationID:  f.org.ID,
		ProjectID:       f.project.ID,
		Kind:            AssetKindAudio,
		Source:          AssetSourceUpload,
		StorageBackend:  AssetStorageBackendLocal,
		StorageKey:      "org/prj/pending.wav",
		MimeType:        "audio/wav",
		SizeBytes:       64_000,
		SHA256:          SHA256Hex("pending"),
		ValidationState: AssetValidationPending,
		DeliveryState:   DeliveryStatePending,
		ExpiresAt:       f.now.Unix() + 3600,
		CreatedAt:       f.now.Unix(),
		UpdatedAt:       f.now.Unix(),
	}
	require.NoError(t, f.db.Create(&pendingAsset).Error)

	expiredAsset := Asset{
		PublicID:        "ast_audio_expired",
		OrganizationID:  f.org.ID,
		ProjectID:       f.project.ID,
		Kind:            AssetKindAudio,
		Source:          AssetSourceUpload,
		StorageBackend:  AssetStorageBackendLocal,
		StorageKey:      "org/prj/expired.wav",
		MimeType:        "audio/wav",
		SizeBytes:       64_000,
		SHA256:          SHA256Hex("expired"),
		ValidationState: AssetValidationValidated,
		DeliveryState:   DeliveryStateReady,
		ExpiresAt:       f.now.Unix() - 10,
		CreatedAt:       f.now.Unix() - 100,
		UpdatedAt:       f.now.Unix() - 100,
	}
	require.NoError(t, f.db.Create(&expiredAsset).Error)

	readyAsset := Asset{
		PublicID:        "ast_audio_ready",
		OrganizationID:  f.org.ID,
		ProjectID:       f.project.ID,
		Kind:            AssetKindAudio,
		Source:          AssetSourceUpload,
		StorageBackend:  AssetStorageBackendLocal,
		StorageKey:      "org/prj/ready.wav",
		MimeType:        "audio/wav",
		SizeBytes:       160_000,
		DurationMs:      999_999_999, // Absurd header-derived duration must saturate to MaxASRAudioDurationSeconds.
		SHA256:          SHA256Hex("ready"),
		ValidationState: AssetValidationValidated,
		DeliveryState:   DeliveryStateReady,
		ExpiresAt:       f.now.Unix() + 3600,
		CreatedAt:       f.now.Unix(),
		UpdatedAt:       f.now.Unix(),
	}
	require.NoError(t, f.db.Create(&readyAsset).Error)

	_, err = f.jobSvc.AdmitAudioOperation(ctx, AdmitAudioInput{
		Principal:     f.principal,
		ModelID:       f.model.PublicModelID,
		Operation:     OperationAudioTranscribe,
		PayloadHash:   SHA256Hex("asr-pending-asset"),
		InputAssetIDs: []string{pendingAsset.PublicID},
	})
	require.ErrorIs(t, err, ErrInvalidInput)

	_, err = f.jobSvc.AdmitAudioOperation(ctx, AdmitAudioInput{
		Principal:     f.principal,
		ModelID:       f.model.PublicModelID,
		Operation:     OperationAudioTranscribe,
		PayloadHash:   SHA256Hex("asr-expired-asset"),
		InputAssetIDs: []string{expiredAsset.PublicID},
	})
	require.ErrorIs(t, err, ErrInvalidInput)

	// 3. Ready asset with absurd DurationMs saturates to MaxASRAudioDurationSeconds (7200s -> 720,000 quota)
	// and attaches OperationAsset link atomically.
	admittedAssetOp, err := f.jobSvc.AdmitAudioOperation(ctx, AdmitAudioInput{
		Principal:      f.principal,
		ModelID:        f.model.PublicModelID,
		Operation:      OperationAudioTranscribe,
		PayloadHash:    SHA256Hex("asr-ready-asset"),
		IdempotencyKey: "idem-asr-asset-1",
		InputAssetIDs:  []string{readyAsset.PublicID},
	})
	require.NoError(t, err)
	assert.Equal(t, MaxASRAudioDurationSeconds*100, admittedAssetOp.Operation.MaxChargeQuota)

	var opAssets []OperationAsset
	require.NoError(t, f.db.Where("operation_id = ?", admittedAssetOp.Operation.ID).Find(&opAssets).Error)
	require.Len(t, opAssets, 1)
	assert.Equal(t, readyAsset.ID, opAssets[0].AssetID)
	assert.Equal(t, OperationAssetRoleInput, opAssets[0].Role)

	// 4. Byte-estimated ASR admission (160,000 bytes -> 10s -> 1,000 quota) + missing upstream usage fallback (<= 0).
	admittedEst, err := f.jobSvc.AdmitAudioOperation(ctx, AdmitAudioInput{
		Principal:   f.principal,
		ModelID:     f.model.PublicModelID,
		Operation:   OperationAudioTranscribe,
		PayloadHash: SHA256Hex("asr-bytes-est"),
		AudioBytes:  160_000, // 160,000 / 16,000 = 10s
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1_000), admittedEst.Operation.MaxChargeQuota)

	// Upstream omits duration (0) -> falls back to reserved 10s and marks UsageSourceEstimated.
	settledFallback, err := f.jobSvc.SettleAudioOperation(ctx, SettleAudioInput{
		OrganizationID:        f.org.ID,
		OperationID:           admittedEst.Operation.ID,
		AttemptID:             admittedEst.Attempt.ID,
		ExpectedVersion:       int(admittedEst.Operation.Version),
		ProviderRequestID:     "prov-asr-1",
		HTTPStatus:            200,
		LatencyMs:             350,
		ActualDurationSeconds: 0,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1_000), settledFallback.CapturedQuota)
	assert.Equal(t, int64(0), settledFallback.ReleasedQuota)
	assert.Equal(t, UsageSourceEstimated, settledFallback.UsageEvent.Source)
	assert.Equal(t, ChargeConfidenceEstimated, settledFallback.SaleCharge.Confidence)
}

func TestAudioService_ExpiredReservationShortfallSettlement(t *testing.T) {
	ctx := context.Background()
	// Sale: $0.0002/sec (100 quota/sec); Cost: $0.0001/sec (50 quota/sec).
	// Deposit exactly 5,000 quota so we can expire reservation and drain most of available_quota.
	f := setupAudioJobTestFixture(t, OperationAudioTranscribe, `u("audio_seconds") * 0.0002`, `u("audio_seconds") * 0.0001`, 5_000)

	admitted, err := f.jobSvc.AdmitAudioOperation(ctx, AdmitAudioInput{
		Principal:            f.principal,
		ModelID:              f.model.PublicModelID,
		Operation:            OperationAudioTranscribe,
		PayloadHash:          SHA256Hex("asr-expired-res"),
		IdempotencyKey:       "idem-asr-expired-res",
		AudioBytes:           480_000,
		AudioDurationSeconds: 30, // 3,000 quota reserved
	})
	require.NoError(t, err)
	assert.Equal(t, int64(3_000), admitted.Reservation.ReservedQuota)

	// Simulate reservation expiring while upstream was still running.
	require.NoError(t, f.db.Model(&FundReservation{}).
		Where("id = ?", admitted.Reservation.ID).
		Update("expires_at", f.now.Unix()-60).Error)
	expiredCount, err := f.ledgerSvc.ExpireStaleReservations(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, 1, expiredCount)

	// Drain 4,000 quota via another reservation so only 1,000 available_quota remains (shortfall = 2,000).
	otherAdmit, err := f.jobSvc.AdmitAudioOperation(ctx, AdmitAudioInput{
		Principal:            f.principal,
		ModelID:              f.model.PublicModelID,
		Operation:            OperationAudioTranscribe,
		PayloadHash:          SHA256Hex("asr-drain"),
		IdempotencyKey:       "idem-asr-drain",
		AudioBytes:           640_000,
		AudioDurationSeconds: 40, // 4,000 quota reserved -> leaves 1,000 available
	})
	require.NoError(t, err)
	assert.Equal(t, int64(4_000), otherAdmit.Reservation.ReservedQuota)

	// Settle the expired-reservation operation for 30s (3,000 quota needed, only 1,000 available):
	// captures 1,000 from available, records 2,000 uncovered_quota, and marks FundingStateReconciliationRequired.
	settled, err := f.jobSvc.SettleAudioOperation(ctx, SettleAudioInput{
		OrganizationID:        f.org.ID,
		OperationID:           admitted.Operation.ID,
		AttemptID:             admitted.Attempt.ID,
		ExpectedVersion:       int(admitted.Operation.Version),
		ProviderRequestID:     "prov-asr-late",
		HTTPStatus:            200,
		LatencyMs:             1200,
		ActualDurationSeconds: 30,
	})
	require.NoError(t, err)
	assert.Equal(t, ExecStateSucceeded, settled.Operation.ExecutionState)
	assert.Equal(t, FundingStateReconciliationRequired, settled.Operation.FundingState)
	assert.Equal(t, int64(1_000), settled.CapturedQuota)
	assert.Equal(t, int64(2_000), settled.BillingOp.UncoveredQuota)
	assert.Equal(t, BillingOpStateReconcile, settled.BillingOp.State)

	acctSummary, err := f.ledgerSvc.GetAccountSummary(ctx, f.org.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(0), acctSummary.Account.AvailableQuota)
	assert.Equal(t, int64(4_000), acctSummary.Account.ReservedQuota)

	recon, err := f.ledgerSvc.ReconcileAccount(ctx, acctSummary.Account.ID)
	require.NoError(t, err)
	assert.False(t, recon.Drifted)
}

func TestAudioService_TokenBilledPriceUnitAudioAdmitAndSettle(t *testing.T) {
	ctx := context.Background()
	// Token-billed PriceUnitAudio (no u(...)): must evaluate with TaskUsageBilling=false (/ 1_000_000).
	// Sale: $10/1M prompt + $40/1M audio output; Cost: $5/1M prompt + $20/1M audio output.
	f := setupAudioJobTestFixture(
		t,
		OperationAudioSynthesize,
		`tier("base", p * 10 + ao * 40)`,
		`tier("base", p * 5 + ao * 20)`,
		1_000_000,
	)

	// EstimateOperation must also use / 1_000_000: 10,000 prompt tokens * $10/1M * 500,000 = 50,000 quota.
	zeroMax := int64(0)
	est, err := f.pricingSvc.EstimateOperation(ctx, EstimateInput{
		ModelPublicID:         f.model.PublicModelID,
		EstimatedPromptTokens: 10_000,
		MaxTokens:             &zeroMax,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(50_000), est.EstimatedQuota)
	assert.Equal(t, int64(50_000), est.MaxChargeQuota)

	// AdmitAudioOperation reserves 50,000 quota for 10,000 characters (promptTokens=10,000).
	admitted, err := f.jobSvc.AdmitAudioOperation(ctx, AdmitAudioInput{
		Principal:       f.principal,
		ModelID:         f.model.PublicModelID,
		Operation:       OperationAudioSynthesize,
		PayloadHash:     SHA256Hex("tts-token-billed"),
		IdempotencyKey:  "idem-tts-token-billed",
		InputCharacters: 10_000,
		Voice:           "alloy",
		Format:          "mp3",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(50_000), admitted.Operation.MaxChargeQuota)
	assert.Equal(t, int64(50_000), admitted.Reservation.ReservedQuota)

	// Settle with 4,000 prompt tokens + 500 audio output tokens:
	// Sale = (4,000*10 + 500*40) / 1,000,000 * 500,000 = 30,000 quota; release 20,000 quota.
	// Cost = (4,000*5 + 500*20) / 1,000,000 * 500,000 = 15,000 quota.
	settled, err := f.jobSvc.SettleAudioOperation(ctx, SettleAudioInput{
		OrganizationID:    f.org.ID,
		OperationID:       admitted.Operation.ID,
		AttemptID:         admitted.Attempt.ID,
		ExpectedVersion:   int(admitted.Operation.Version),
		ProviderRequestID: "prov-tts-token-1",
		HTTPStatus:        200,
		LatencyMs:         180,
		ActualCharacters:  4_000,
		PromptTokens:      4_000,
		AudioOutputTokens: 500,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(30_000), settled.CapturedQuota)
	assert.Equal(t, int64(20_000), settled.ReleasedQuota)
	assert.Equal(t, int64(15_000), settled.ActualCostQuota)
}
