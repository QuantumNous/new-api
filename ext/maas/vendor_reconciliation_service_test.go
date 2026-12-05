package maas

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVendorReconciliation_ImportMatchApproveAndZeroCustomerMutation(t *testing.T) {
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	ctx := context.Background()
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	// Set up an organization with an active billing account, a settled customer sale, and two attempts with cost charges.
	orgPubID, err := NewPublicID(PrefixOrganization)
	require.NoError(t, err)
	org := Organization{
		PublicID:    orgPubID,
		Name:        "Customer Org",
		OwnerUserID: 300,
		CreatedAt:   now.Unix(),
		UpdatedAt:   now.Unix(),
	}
	require.NoError(t, db.Create(&org).Error)

	ledgerSvc := NewLedgerService(db, clock)
	_, err = ledgerSvc.Deposit(ctx, DepositInput{
		BusinessKey:    "dep:vrec:1",
		OrganizationID: org.ID,
		AmountQuota:    50000,
		Currency:       "USD",
	})
	require.NoError(t, err)

	opPubID, err := NewPublicID(opPublicIDPrefix)
	require.NoError(t, err)
	op := Operation{
		PublicID:       opPubID,
		RootRequestID:  "req_root_vrec",
		RequestID:      "req_vrec",
		OrganizationID: org.ID,
		ProjectID:      77,
		OperationType:  OperationChat,
		Scenario:       DefaultScenario,
		RequestedModel: "gpt-4o",
		PayloadHash:    SHA256Hex("payload"),
		CreatedAt:      now.Unix(),
		UpdatedAt:      now.Unix(),
	}
	require.NoError(t, db.Create(&op).Error)

	_, _, err = ledgerSvc.ReserveFunds(ctx, ReserveFundsInput{
		BusinessKey:    "res:vrec:op1",
		OrganizationID: org.ID,
		OperationID:    op.ID,
		AmountQuota:    3000,
	})
	require.NoError(t, err)
	_, _, saleCharge, err := ledgerSvc.SettleReservation(ctx, SettleReservationInput{
		BusinessKey:    "settle:vrec:op1",
		OrganizationID: org.ID,
		ProjectID:      77,
		OperationID:    op.ID,
		CaptureQuota:   2500,
	})
	require.NoError(t, err)

	att1 := OperationAttempt{
		OperationID:       op.ID,
		AttemptNo:         1,
		BindingID:         1,
		ChannelID:         1,
		ProviderRequestID: "prov_req_exact_001",
		SubmitState:       AttemptSubmitSucceeded,
		ActualCostQuota:   1000,
		CreatedAt:         now.Unix(),
		UpdatedAt:         now.Unix(),
	}
	require.NoError(t, db.Create(&att1).Error)

	att2 := OperationAttempt{
		OperationID:     op.ID,
		AttemptNo:       2,
		BindingID:       1,
		ChannelID:       1,
		ProviderTaskID:  "prov_task_var_002",
		SubmitState:     AttemptSubmitSucceeded,
		ActualCostQuota: 1200,
		CreatedAt:       now.Unix(),
		UpdatedAt:       now.Unix(),
	}
	require.NoError(t, db.Create(&att2).Error)

	cost1PubID, err := NewPublicID(ledgerPrefixCharge)
	require.NoError(t, err)
	cost1 := ChargeRecord{
		PublicID:       cost1PubID,
		BusinessKey:    "cost:vrec:att1",
		RecordType:     ChargeTypeCost,
		OrganizationID: org.ID,
		ProjectID:      77,
		OperationID:    op.ID,
		AttemptID:      att1.ID,
		AmountQuota:    1000,
		Currency:       "USD",
		CreatedAt:      now.Unix(),
	}
	require.NoError(t, db.Create(&cost1).Error)

	cost2PubID, err := NewPublicID(ledgerPrefixCharge)
	require.NoError(t, err)
	cost2 := ChargeRecord{
		PublicID:       cost2PubID,
		BusinessKey:    "cost:vrec:att2",
		RecordType:     ChargeTypeCost,
		OrganizationID: org.ID,
		ProjectID:      77,
		OperationID:    op.ID,
		AttemptID:      att2.ID,
		AmountQuota:    1200,
		Currency:       "USD",
		CreatedAt:      now.Unix(),
	}
	require.NoError(t, db.Create(&cost2).Error)

	// Snapshot customer financial state before any vendor reconciliation actions.
	var acctBefore BillingAccount
	require.NoError(t, db.Where("organization_id = ?", org.ID).First(&acctBefore).Error)
	var ledgerCountBefore int64
	require.NoError(t, db.Model(&LedgerEntry{}).Where("organization_id = ?", org.ID).Count(&ledgerCountBefore).Error)
	var billingOpCountBefore int64
	require.NoError(t, db.Model(&BillingOperation{}).Where("organization_id = ?", org.ID).Count(&billingOpCountBefore).Error)
	var saleCountBefore int64
	require.NoError(t, db.Model(&ChargeRecord{}).Where("record_type = ?", ChargeTypeSale).Count(&saleCountBefore).Error)

	vrecSvc := NewVendorReconciliationService(db, clock)

	importInput := ImportVendorBillInput{
		VendorAccount:    "openai-enterprise-1",
		PeriodKey:        "2026-11",
		ImportBatchKey:   "inv-2026-11-001",
		Currency:         "USD",
		SourceCurrency:   "USD",
		EvidenceRef:      "oss://finance/bills/2026-11/openai.csv",
		ImportedByUserID: 8001,
		Items: []VendorBillLineInput{
			{
				LineKey:           "line-exact",
				MatchMode:         VendorMatchModeAttempt,
				ProviderRequestID: "prov_req_exact_001",
				ModelName:         "gpt-4o",
				VendorCurrency:    "USD",
				VendorAmountStr:   "0.0020",
				VendorCostQuota:   1000,
			},
			{
				LineKey:         "line-variance",
				MatchMode:       VendorMatchModeAttempt,
				ProviderTaskID:  "prov_task_var_002",
				ModelName:       "gpt-4o",
				VendorCurrency:  "USD",
				VendorAmountStr: "0.0031",
				VendorCostQuota: 1550, // variance = +350
			},
			{
				LineKey:           "line-unmatched",
				MatchMode:         VendorMatchModeAttempt,
				ProviderRequestID: "prov_req_unknown_999",
				ModelName:         "gpt-4o",
				VendorCurrency:    "USD",
				VendorAmountStr:   "0.0010",
				VendorCostQuota:   500, // variance = +500
			},
			{
				LineKey:         "line-summary",
				MatchMode:       VendorMatchModeSummary,
				ModelName:       "gpt-4o",
				VendorCurrency:  "USD",
				VendorAmountStr: "0.0044",
				VendorCostQuota: 2200, // matches cost1 (1000) + cost2 (1200) = 2200
			},
		},
	}

	batch1, err := vrecSvc.ImportVendorBillBatch(ctx, importInput)
	require.NoError(t, err)
	assert.False(t, batch1.Replayed)
	assert.Equal(t, 4, batch1.TotalItems)
	assert.Equal(t, 2, batch1.MatchedItems)     // line-exact + line-summary
	assert.Equal(t, 1, batch1.UnmatchedItems)   // line-unmatched
	assert.Equal(t, 1, batch1.DiscrepancyItems) // line-variance
	assert.Equal(t, int64(5250), batch1.TotalVendorAmount)
	assert.Equal(t, int64(4400), batch1.TotalInternalCostQuota)
	assert.Equal(t, int64(850), batch1.TotalVarianceQuota)

	// Section 3.7 Idempotent Re-Import: same (vendor_account, period_key, import_batch_key) returns Replayed=true, zero duplicate items.
	batchReplay, err := vrecSvc.ImportVendorBillBatch(ctx, importInput)
	require.NoError(t, err)
	assert.True(t, batchReplay.Replayed)
	assert.Equal(t, batch1.PublicID, batchReplay.PublicID)

	var totalItemsInDB int64
	require.NoError(t, db.Model(&VendorReconciliationItem{}).Where("batch_id = ?", batch1.ID).Count(&totalItemsInDB).Error)
	assert.Equal(t, int64(4), totalItemsInDB, "re-import must not create duplicate items")

	// List batches, get batch, and list items.
	batchList, err := vrecSvc.ListVendorBatches(ctx, ListVendorBatchesInput{
		VendorAccount: "openai-enterprise-1",
		PeriodKey:     "2026-11",
		Page:          PageRequest{Page: 1, Size: 10},
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), batchList.Total)

	gotBatch, err := vrecSvc.GetVendorBatch(ctx, batch1.PublicID)
	require.NoError(t, err)
	assert.Equal(t, batch1.PublicID, gotBatch.PublicID)

	itemPage, err := vrecSvc.ListVendorBatchItems(ctx, ListVendorBatchItemsInput{
		BatchPublicID: batch1.PublicID,
		Page:          PageRequest{Page: 1, Size: 10},
	})
	require.NoError(t, err)
	require.Len(t, itemPage.Items, 4)

	var varianceItem, unmatchedItem VendorReconciliationItemView
	for _, it := range itemPage.Items {
		switch it.LineKey {
		case "line-variance":
			varianceItem = it
		case "line-unmatched":
			unmatchedItem = it
		}
	}
	require.NotEmpty(t, varianceItem.PublicID)
	assert.Equal(t, VendorMatchStatusVariance, varianceItem.MatchStatus)
	assert.Equal(t, int64(350), varianceItem.VarianceQuota)
	assert.Equal(t, op.ID, varianceItem.OperationID)
	assert.Equal(t, att2.ID, varianceItem.AttemptID)

	// Stale ExpectedVersion must fail with ErrVersionConflict.
	_, err = vrecSvc.ApproveVendorReconciliationItem(ctx, ApproveVendorItemInput{
		ItemPublicID:    varianceItem.PublicID,
		Decision:        VendorApprovalDecisionApprove,
		ExpectedVersion: 99,
		ActorUserID:     8002,
	})
	assert.ErrorIs(t, err, ErrVersionConflict)

	// Approve variance item -> appends ONLY ONE procurement adjustment ChargeRecord.
	approved1, err := vrecSvc.ApproveVendorReconciliationItem(ctx, ApproveVendorItemInput{
		ItemPublicID:    varianceItem.PublicID,
		Decision:        VendorApprovalDecisionApprove,
		EvidenceNote:    "Vendor tier surcharge verified against invoice PDF",
		ExpectedVersion: varianceItem.Version,
		ActorUserID:     8002,
	})
	require.NoError(t, err)
	assert.False(t, approved1.Replayed)
	assert.Equal(t, VendorApprovalStatusApproved, approved1.ApprovalStatus)
	assert.Greater(t, approved1.AdjustmentChargeRecordID, int64(0))
	assert.Equal(t, varianceItem.Version+1, approved1.Version)

	// Re-approve the same item -> strictly idempotent (Replayed=true, same AdjustmentChargeRecordID, zero duplicate ChargeRecords).
	approvedReplay, err := vrecSvc.ApproveVendorReconciliationItem(ctx, ApproveVendorItemInput{
		ItemPublicID:    varianceItem.PublicID,
		Decision:        VendorApprovalDecisionApprove,
		EvidenceNote:    "duplicate click",
		ExpectedVersion: varianceItem.Version,
		ActorUserID:     8002,
	})
	require.NoError(t, err)
	assert.True(t, approvedReplay.Replayed)
	assert.Equal(t, approved1.AdjustmentChargeRecordID, approvedReplay.AdjustmentChargeRecordID)

	// Rejecting an already approved item returns ErrConflict.
	_, err = vrecSvc.ApproveVendorReconciliationItem(ctx, ApproveVendorItemInput{
		ItemPublicID: varianceItem.PublicID,
		Decision:     VendorApprovalDecisionReject,
		ActorUserID:  8002,
	})
	assert.ErrorIs(t, err, ErrConflict)

	// Verify the procurement adjustment ChargeRecord details.
	var adjRecords []ChargeRecord
	require.NoError(t, db.Where("record_type = ?", ChargeRecordTypeAdjustment).Find(&adjRecords).Error)
	require.Len(t, adjRecords, 1, "repeated approval must produce exactly one procurement adjustment ChargeRecord")
	adj := adjRecords[0]
	assert.Equal(t, approved1.AdjustmentChargeRecordID, adj.ID)
	assert.Equal(t, "vrec:adj:"+varianceItem.PublicID, adj.BusinessKey)
	assert.Equal(t, int64(350), adj.AmountQuota)
	assert.Equal(t, cost2.ID, adj.CorrectionOfID)

	var usageMeta map[string]any
	require.NoError(t, common.UnmarshalJsonStr(adj.UsageSnapshot, &usageMeta))
	assert.Equal(t, "procurement_adjustment", usageMeta["direction"])
	assert.Equal(t, "vendor_reconciliation", usageMeta["scope"])

	// Reject unmatched item -> no adjustment ChargeRecord created, and re-reject is idempotent.
	rejected1, err := vrecSvc.ApproveVendorReconciliationItem(ctx, ApproveVendorItemInput{
		ItemPublicID:    unmatchedItem.PublicID,
		Decision:        VendorApprovalDecisionReject,
		EvidenceNote:    "Duplicate vendor line disputed with supplier",
		ExpectedVersion: unmatchedItem.Version,
		ActorUserID:     8002,
	})
	require.NoError(t, err)
	assert.False(t, rejected1.Replayed)
	assert.Equal(t, VendorApprovalStatusRejected, rejected1.ApprovalStatus)
	assert.Equal(t, int64(0), rejected1.AdjustmentChargeRecordID)

	rejectedReplay, err := vrecSvc.ApproveVendorReconciliationItem(ctx, ApproveVendorItemInput{
		ItemPublicID: unmatchedItem.PublicID,
		Decision:     VendorApprovalDecisionReject,
		ActorUserID:  8002,
	})
	require.NoError(t, err)
	assert.True(t, rejectedReplay.Replayed)

	// CRITICAL SECTION 3.7 INVARIANT: ZERO mutation to customer BillingAccount, LedgerEntry, BillingOperation, or sale ChargeRecord!
	var acctAfter BillingAccount
	require.NoError(t, db.Where("organization_id = ?", org.ID).First(&acctAfter).Error)
	assert.Equal(t, acctBefore.AvailableQuota, acctAfter.AvailableQuota)
	assert.Equal(t, acctBefore.ReservedQuota, acctAfter.ReservedQuota)
	assert.Equal(t, acctBefore.Version, acctAfter.Version)
	assert.Equal(t, acctBefore.NextEntrySeq, acctAfter.NextEntrySeq)

	var ledgerCountAfter int64
	require.NoError(t, db.Model(&LedgerEntry{}).Where("organization_id = ?", org.ID).Count(&ledgerCountAfter).Error)
	assert.Equal(t, ledgerCountBefore, ledgerCountAfter)

	var billingOpCountAfter int64
	require.NoError(t, db.Model(&BillingOperation{}).Where("organization_id = ?", org.ID).Count(&billingOpCountAfter).Error)
	assert.Equal(t, billingOpCountBefore, billingOpCountAfter)

	var saleCountAfter int64
	require.NoError(t, db.Model(&ChargeRecord{}).Where("record_type = ?", ChargeTypeSale).Count(&saleCountAfter).Error)
	assert.Equal(t, saleCountBefore, saleCountAfter)

	var reloadedSale ChargeRecord
	require.NoError(t, db.First(&reloadedSale, saleCharge.ID).Error)
	assert.Equal(t, saleCharge.AmountQuota, reloadedSale.AmountQuota)
}

func TestVendorReconciliation_MigrateLegacyBalanceIdempotency(t *testing.T) {
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	ctx := context.Background()
	now := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	orgPubID, err := NewPublicID(PrefixOrganization)
	require.NoError(t, err)
	org := Organization{
		PublicID:    orgPubID,
		Name:        "Migrating Legacy Tenant",
		OwnerUserID: 400,
		CreatedAt:   now.Unix(),
		UpdatedAt:   now.Unix(),
	}
	require.NoError(t, db.Create(&org).Error)

	vrecSvc := NewVendorReconciliationService(db, clock)
	ledgerSvc := NewLedgerService(db, clock)

	// Validation checks.
	_, err = vrecSvc.MigrateLegacyBalance(ctx, MigrateLegacyBalanceInput{
		OrganizationID:   org.ID,
		LegacyUserID:     42,
		AmountQuota:      0,
		FundingSource:    LegacyFundingSourcePaid,
		ResponsibleParty: "finance-ops",
	})
	assert.ErrorIs(t, err, ErrInvalidInput)

	_, err = vrecSvc.MigrateLegacyBalance(ctx, MigrateLegacyBalanceInput{
		OrganizationID:   org.ID,
		LegacyUserID:     42,
		AmountQuota:      1000,
		FundingSource:    "invalid_source",
		ResponsibleParty: "finance-ops",
	})
	assert.ErrorIs(t, err, ErrInvalidInput)

	_, err = vrecSvc.MigrateLegacyBalance(ctx, MigrateLegacyBalanceInput{
		OrganizationID:   org.ID,
		LegacyUserID:     42,
		AmountQuota:      1000,
		FundingSource:    LegacyFundingSourcePaid,
		ResponsibleParty: "   ",
	})
	assert.ErrorIs(t, err, ErrInvalidInput)

	// 1. Migrate legacy_paid balance.
	paidInput := MigrateLegacyBalanceInput{
		OrganizationID:   org.ID,
		LegacyUserID:     42,
		AmountQuota:      125000,
		Currency:         "USD",
		FundingSource:    LegacyFundingSourcePaid,
		ResponsibleParty: "finance-migration-owner",
		ReferenceNote:    "Cutover batch #1 from legacy user 42",
		ActorUserID:      9001,
	}
	res1, err := vrecSvc.MigrateLegacyBalance(ctx, paidInput)
	require.NoError(t, err)
	assert.False(t, res1.Replayed)
	assert.Equal(t, "migrate:legacy:org:1:user:42:legacy_paid", res1.BusinessKey)
	assert.Equal(t, int64(125000), res1.AmountQuota)
	assert.Equal(t, int64(125000), res1.AvailableAfter)

	// 2. Repeat exact same migration -> strictly idempotent, zero double credit.
	resReplay, err := vrecSvc.MigrateLegacyBalance(ctx, paidInput)
	require.NoError(t, err)
	assert.True(t, resReplay.Replayed)
	assert.Equal(t, res1.BillingOperationID, resReplay.BillingOperationID)
	assert.Equal(t, res1.BillingOpPublicID, resReplay.BillingOpPublicID)
	assert.Equal(t, int64(125000), resReplay.AvailableAfter)

	// 3. Repeat same (org, legacy_user, funding_source) with DIFFERENT amount -> ErrBillingIntentMismatch.
	badInput := paidInput
	badInput.AmountQuota = 999999
	_, err = vrecSvc.MigrateLegacyBalance(ctx, badInput)
	assert.ErrorIs(t, err, ErrBillingIntentMismatch)

	// 4. Separate legacy_grant migration for the same legacy user succeeds with distinct BusinessKey.
	grantRes, err := vrecSvc.MigrateLegacyBalance(ctx, MigrateLegacyBalanceInput{
		OrganizationID:   org.ID,
		LegacyUserID:     42,
		AmountQuota:      25000,
		Currency:         "USD",
		FundingSource:    LegacyFundingSourceGrant,
		ResponsibleParty: "growth-ops",
		ReferenceNote:    "Promo grant carryover",
		ActorUserID:      9001,
	})
	require.NoError(t, err)
	assert.False(t, grantRes.Replayed)
	assert.Equal(t, "migrate:legacy:org:1:user:42:legacy_grant", grantRes.BusinessKey)
	assert.Equal(t, int64(150000), grantRes.AvailableAfter)

	// Verify account balance and ledger reconciliation.
	summary, err := ledgerSvc.GetAccountSummary(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(150000), summary.Account.AvailableQuota)
	recon, err := ledgerSvc.ReconcileAccount(ctx, summary.Account.ID)
	require.NoError(t, err)
	assert.False(t, recon.Drifted)
	assert.Equal(t, int64(150000), recon.ActualAvailable)
}

func TestVendorReconciliation_BoundsSummaryCurrencyAndAutoClose(t *testing.T) {
	db := openTestDB(t)
	require.NoError(t, MigrateMaaS(db))

	ctx := context.Background()
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	vrecSvc := NewVendorReconciliationService(db, clock)

	// 1. 500-item batch cap: 501 items must be rejected with ErrInvalidInput.
	tooManyItems := make([]VendorBillLineInput, maxVendorBatchItems+1)
	for i := range tooManyItems {
		tooManyItems[i] = VendorBillLineInput{
			LineKey:         "line-" + string(rune('a'+i%26)) + "-" + time.Duration(i).String(),
			VendorCostQuota: 10,
		}
	}
	_, err := vrecSvc.ImportVendorBillBatch(ctx, ImportVendorBillInput{
		VendorAccount:  "vendor-cap",
		PeriodKey:      "2026-11",
		ImportBatchKey: "batch-too-many",
		Items:          tooManyItems,
	})
	assert.ErrorIs(t, err, ErrInvalidInput)

	// 2. Single-item VendorCostQuota > MaxWalletQuota rejected.
	_, err = vrecSvc.ImportVendorBillBatch(ctx, ImportVendorBillInput{
		VendorAccount:  "vendor-cap",
		PeriodKey:      "2026-11",
		ImportBatchKey: "batch-single-overflow",
		Items: []VendorBillLineInput{
			{LineKey: "line-1", VendorCostQuota: int64(common.MaxWalletQuota) + 1},
		},
	})
	assert.ErrorIs(t, err, ErrInvalidInput)

	// 3. Cumulative VendorCostQuota overflow across items rejected.
	_, err = vrecSvc.ImportVendorBillBatch(ctx, ImportVendorBillInput{
		VendorAccount:  "vendor-cap",
		PeriodKey:      "2026-11",
		ImportBatchKey: "batch-sum-overflow",
		Items: []VendorBillLineInput{
			{LineKey: "line-1", VendorCostQuota: int64(common.MaxWalletQuota)},
			{LineKey: "line-2", VendorCostQuota: 1},
		},
	})
	assert.ErrorIs(t, err, ErrInvalidInput)

	// 4. Summary mode currency filter: only cost charges matching batch.Currency are summed.
	opPubID, err := NewPublicID(opPublicIDPrefix)
	require.NoError(t, err)
	op := Operation{
		PublicID:       opPubID,
		RootRequestID:  "req_curr_root",
		RequestID:      "req_curr",
		OrganizationID: 1,
		ProjectID:      1,
		OperationType:  OperationChat,
		Scenario:       DefaultScenario,
		RequestedModel: "gpt-curr-test",
		PayloadHash:    SHA256Hex("curr"),
		CreatedAt:      now.Unix(),
		UpdatedAt:      now.Unix(),
	}
	require.NoError(t, db.Create(&op).Error)

	usdPub, err := NewPublicID(ledgerPrefixCharge)
	require.NoError(t, err)
	require.NoError(t, db.Create(&ChargeRecord{
		PublicID:       usdPub,
		BusinessKey:    "cost:curr:usd",
		RecordType:     ChargeTypeCost,
		OrganizationID: 1,
		ProjectID:      1,
		OperationID:    op.ID,
		AmountQuota:    1000,
		Currency:       "USD",
		CreatedAt:      now.Unix(),
	}).Error)

	eurPub, err := NewPublicID(ledgerPrefixCharge)
	require.NoError(t, err)
	require.NoError(t, db.Create(&ChargeRecord{
		PublicID:       eurPub,
		BusinessKey:    "cost:curr:eur",
		RecordType:     ChargeTypeCost,
		OrganizationID: 1,
		ProjectID:      1,
		OperationID:    op.ID,
		AmountQuota:    5000,
		Currency:       "EUR",
		CreatedAt:      now.Unix(),
	}).Error)

	batch, err := vrecSvc.ImportVendorBillBatch(ctx, ImportVendorBillInput{
		VendorAccount:    "vendor-close",
		PeriodKey:        "2026-11",
		ImportBatchKey:   "batch-curr-close",
		Currency:         "USD",
		ImportedByUserID: 9001,
		Items: []VendorBillLineInput{
			{
				LineKey:         "line-summary-usd",
				MatchMode:       VendorMatchModeSummary,
				ModelName:       "gpt-curr-test",
				VendorCostQuota: 1000,
			},
			{
				LineKey:           "line-unmatched-2",
				MatchMode:         VendorMatchModeAttempt,
				ProviderRequestID: "req_does_not_exist",
				VendorCostQuota:   250,
			},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, VendorBatchStatusImported, batch.Status)
	assert.Equal(t, 1, batch.Version)
	assert.Equal(t, 1, batch.MatchedItems, "USD summary line must exclude EUR cost record and match exactly 1000")
	assert.Equal(t, int64(1000), batch.TotalInternalCostQuota)

	itemsPage, err := vrecSvc.ListVendorBatchItems(ctx, ListVendorBatchItemsInput{
		BatchPublicID: batch.PublicID,
		Page:          PageRequest{Page: 1, Size: 10},
	})
	require.NoError(t, err)
	require.Len(t, itemsPage.Items, 2)

	// 5. Auto-close batch when last pending item is resolved.
	now = now.Add(5 * time.Minute)
	_, err = vrecSvc.ApproveVendorReconciliationItem(ctx, ApproveVendorItemInput{
		ItemPublicID:    itemsPage.Items[0].PublicID,
		Decision:        VendorApprovalDecisionApprove,
		ExpectedVersion: itemsPage.Items[0].Version,
		ActorUserID:     9002,
	})
	require.NoError(t, err)

	midBatch, err := vrecSvc.GetVendorBatch(ctx, batch.PublicID)
	require.NoError(t, err)
	assert.Equal(t, VendorBatchStatusImported, midBatch.Status, "batch must remain open while pending items remain")
	assert.Equal(t, 1, midBatch.Version)

	now = now.Add(5 * time.Minute)
	_, err = vrecSvc.ApproveVendorReconciliationItem(ctx, ApproveVendorItemInput{
		ItemPublicID:    itemsPage.Items[1].PublicID,
		Decision:        VendorApprovalDecisionReject,
		ExpectedVersion: itemsPage.Items[1].Version,
		ActorUserID:     9002,
	})
	require.NoError(t, err)

	closedBatch, err := vrecSvc.GetVendorBatch(ctx, batch.PublicID)
	require.NoError(t, err)
	assert.Equal(t, VendorBatchStatusClosed, closedBatch.Status, "batch must auto-close when 0 pending items remain")
	assert.Equal(t, 2, closedBatch.Version)
	assert.Equal(t, now.Unix(), closedBatch.UpdatedAt)
}
