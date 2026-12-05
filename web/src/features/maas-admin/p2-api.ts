/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import type { MaaSBillingOperation } from '@/features/maas-tenant/billing-api'
import type { MaaSJob } from '@/features/maas-tenant/p3-api'
import type {
  MaaSApiEnvelope,
  MaaSPageParams,
  MaaSPageResult,
} from '@/features/maas-tenant/types'
import { api } from '@/lib/api'
import { authRequestOptions } from '@/lib/secure-verification'
import { requireServerSuccess } from '@/lib/server-error-message'

const MAAS_ADMIN_BASE = '/api/maas/v1/admin'

export type PriceRevisionKind = 'sale' | 'cost'
export type PriceRevisionTargetType = 'model_revision' | 'endpoint_binding'
export type PriceRevisionStatus = 'draft' | 'published' | 'deprecated'
export type PriceRoundingMode = 'half_up' | 'ceil'

export interface AdminPriceRevision {
  id: number
  public_id: string
  kind: PriceRevisionKind
  target_type: PriceRevisionTargetType
  target_id: number
  revision: string
  expression: string
  expression_version: string
  unit: string
  currency: string
  quota_per_unit: number
  rounding_mode: PriceRoundingMode | string
  min_charge_quota: number
  max_cost_per_operation: number
  source: string
  evidence_ref: string
  effective_from: number
  status: PriceRevisionStatus
  version: number
  created_at: number
  updated_at: number
}

export interface ListAdminPriceRevisionsParams extends MaaSPageParams {
  kind?: PriceRevisionKind
  target_type?: PriceRevisionTargetType
  target_id?: number
  status?: PriceRevisionStatus
}

export interface CreateAdminPriceRevisionPayload {
  kind: PriceRevisionKind
  target_type: PriceRevisionTargetType
  target_id: number
  revision: string
  expression: string
  expression_version?: string
  unit?: string
  currency?: string
  quota_per_unit?: number
  rounding_mode?: PriceRoundingMode
  min_charge_quota?: number
  max_cost_per_operation?: number
  source?: string
  evidence_ref?: string
  effective_from?: number
}

export interface AntiInversionCheckPayload {
  sale_price_revision_id: string
  cost_price_revision_id: string
  binding_id?: string
  subsidy_approved?: boolean
}

export interface AntiInversionScenarioResult {
  name: string
  prompt_tokens: number
  completion_tokens: number
  cache_read_tokens?: number
  sale_quota: number
  cost_quota: number
  margin_quota: number
  sale_tier: string
  cost_tier: string
  inverted: boolean
}

export interface AntiInversionReport {
  passed: boolean
  subsidy_bypassed: boolean
  sale_revision_id: string
  cost_revision_id: string
  scenarios: AntiInversionScenarioResult[]
  inversions?: AntiInversionScenarioResult[]
  warnings?: string[]
}

export interface MarginSummaryItem {
  organization_id: number
  catalog_model_id: number
  requested_model?: string
  binding_ids?: number[]
  sale_quota: number
  cost_quota: number
  adjustment_quota: number
  gross_margin_quota: number
  margin_rate: number
  negative_margin: boolean
  record_count: number
}

export interface MarginSummaryReport {
  from_unix: number
  to_unix: number
  total_sale_quota: number
  total_cost_quota: number
  total_adjustment_quota: number
  total_margin_quota: number
  items: MarginSummaryItem[]
  negative_margin_items: MarginSummaryItem[]
}

export interface ReconciliationResult {
  account_id: number
  organization_id: number
  expected_available: number
  actual_available: number
  expected_reserved: number
  actual_reserved: number
  available_drift: number
  reserved_drift: number
  drifted: boolean
  account_frozen: boolean
  freeze_reason?: string
  ledger_entry_count: number
}

export interface ReconciliationWatchdogResponse {
  results: ReconciliationResult[]
}

export interface AdminPaymentEvent {
  id: number
  provider: string
  provider_event_id: string
  provider_order_id: string
  organization_id: number
  event_type: string
  amount_quota: number
  currency: string
  source_amount: string
  payload: string
  state: string
  billing_operation_id: number
  error_message: string
  created_at: number
  updated_at: number
}

export interface StuckPaymentsResponse {
  items: AdminPaymentEvent[]
  total: number
}

export interface AdminOutboxEvent {
  id: number
  event_key: string
  aggregate_type: string
  aggregate_id: number
  event_type: string
  destination: string
  payload: string
  state: string
  attempts: number
  max_attempts: number
  next_run_at: number
  lease_version: number
  last_error: string
  created_at: number
  updated_at: number
}

export interface CreateAdminOrgDepositPayload {
  business_key: string
  amount_quota: number
  currency?: string
  source_amount?: string
  charge_ref?: string
  metadata?: string
}

export interface AdminOrganizationItem {
  public_id: string
  name: string
  status: string
  currency: string
  available_quota: number
}

export type OutcomeUnknownReconcileDecision =
  | 'confirm_failed_release'
  | 'confirm_succeeded_settle'

export interface ReconcileAdminOutcomeUnknownPayload {
  decision: OutcomeUnknownReconcileDecision
  evidence_note: string
  actual_duration_seconds?: number
  output_urls?: string[]
}

export interface SealAdminMonthlyStatementPayload {
  period_key: string
  currency?: string
  business_timezone?: string
  cutoff_watermark_at?: number
}

export interface AdminMonthlyStatement {
  id: number
  public_id: string
  organization_id: number
  period_key: string
  currency: string
  statement_version: number
  business_timezone: string
  period_start_at: number
  period_end_at: number
  cutoff_watermark_at: number
  status: string
  total_operations: number
  gross_sales_quota: number
  refunds_and_adjustments_quota: number
  net_sales_quota: number
  deposits_quota: number
  opening_balance_quota: number
  closing_balance_quota: number
  canonical_payload: string
  content_sha256: string
  sealed_by_user_id: number
  sealed_at: number
  created_at: number
  replayed: boolean
}

export interface AdminVendorBillLineInput {
  line_key: string
  match_mode?: string
  provider_request_id?: string
  provider_task_id?: string
  model_name?: string
  vendor_currency?: string
  vendor_amount_str: string
  vendor_cost_quota: number
  evidence_note?: string
}

export interface ImportAdminVendorBatchPayload {
  vendor_account: string
  period_key: string
  import_batch_key: string
  currency?: string
  source_currency?: string
  evidence_ref?: string
  items: AdminVendorBillLineInput[]
}

export interface AdminVendorReconciliationBatch {
  id: number
  public_id: string
  vendor_account: string
  period_key: string
  import_batch_key: string
  currency: string
  source_currency: string
  status: string
  total_items: number
  matched_items: number
  unmatched_items: number
  discrepancy_items: number
  total_vendor_amount: number
  total_internal_cost_quota: number
  total_variance_quota: number
  evidence_ref: string
  imported_by_user_id: number
  version: number
  created_at: number
  updated_at: number
  replayed: boolean
}

export interface AdminVendorReconciliationItem {
  id: number
  public_id: string
  batch_id: number
  line_key: string
  match_mode: string
  provider_request_id: string
  provider_task_id: string
  operation_id: number
  attempt_id: number
  model_name: string
  vendor_currency: string
  vendor_amount_str: string
  vendor_cost_quota: number
  internal_cost_quota: number
  variance_quota: number
  match_status: string
  approval_status: string
  adjustment_charge_record_id: number
  evidence_note: string
  version: number
  created_at: number
  updated_at: number
  replayed: boolean
}

export interface ListAdminVendorBatchesParams extends MaaSPageParams {
  vendor_account?: string
  period_key?: string
  status?: string
}

export interface GetAdminVendorBatchParams extends MaaSPageParams {
  match_status?: string
  approval_status?: string
}

export interface AdminVendorBatchDetailResponse {
  batch: AdminVendorReconciliationBatch
  items: AdminVendorReconciliationItem[]
  total: number
  page: number
  size: number
}

export type VendorApprovalDecision = 'approve' | 'reject'

export interface ApproveAdminVendorItemPayload {
  decision: VendorApprovalDecision
  evidence_note?: string
  expected_version: number
}

export type LegacyFundingSource = 'legacy_paid' | 'legacy_grant'

export interface MigrateAdminLegacyBalancePayload {
  legacy_user_id: number
  amount_quota: number
  currency?: string
  funding_source: LegacyFundingSource
  responsible_party: string
  reference_note?: string
}

export interface AdminLegacyBalanceMigrationResult {
  organization_id: number
  legacy_user_id: number
  funding_source: string
  responsible_party: string
  business_key: string
  billing_operation_id: number
  billing_op_public_id: string
  amount_quota: number
  currency: string
  available_after: number
  replayed: boolean
}

export const maasAdminP2QueryKeys = {
  priceRevisions: (params?: ListAdminPriceRevisionsParams) =>
    ['maas', 'admin', 'price-revisions', params ?? {}] as const,
  marginSummary: (params?: { from_unix?: number; to_unix?: number }) =>
    ['maas', 'admin', 'billing', 'margin-summary', params ?? {}] as const,
  stuckPayments: (params?: { older_than_seconds?: number; limit?: number }) =>
    ['maas', 'admin', 'billing', 'stuck-payments', params ?? {}] as const,
  organizations: (params?: { q?: string; page?: number; size?: number }) =>
    ['maas', 'admin', 'organizations', params ?? {}] as const,
  vendorBatches: (params?: ListAdminVendorBatchesParams) =>
    ['maas', 'admin', 'vendor-reconciliation', 'batches', params ?? {}] as const,
  vendorBatchDetail: (
    batchPublicId: string,
    params?: GetAdminVendorBatchParams
  ) =>
    [
      'maas',
      'admin',
      'vendor-reconciliation',
      'batch',
      batchPublicId,
      params ?? {},
    ] as const,
} as const

function unwrapEnvelope<T>(payload: MaaSApiEnvelope<T>): T {
  const checked = requireServerSuccess(payload)
  return checked.data as T
}

// GET /api/maas/v1/admin/price-revisions
export async function listAdminPriceRevisions(
  params?: ListAdminPriceRevisionsParams,
  signal?: AbortSignal
): Promise<MaaSPageResult<AdminPriceRevision>> {
  const res = await api.get<
    MaaSApiEnvelope<MaaSPageResult<AdminPriceRevision>>
  >(`${MAAS_ADMIN_BASE}/price-revisions`, { params, signal })
  return unwrapEnvelope(res.data)
}

// POST /api/maas/v1/admin/price-revisions
export async function createAdminPriceRevision(
  payload: CreateAdminPriceRevisionPayload,
  signal?: AbortSignal
): Promise<AdminPriceRevision> {
  const res = await api.post<MaaSApiEnvelope<AdminPriceRevision>>(
    `${MAAS_ADMIN_BASE}/price-revisions`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

// POST /api/maas/v1/admin/price-revisions/:price_rev/publish
export async function publishAdminPriceRevision(
  priceRevPublicId: string,
  payload: { expected_version: number },
  proofToken?: string,
  signal?: AbortSignal
): Promise<AdminPriceRevision> {
  const requestConfig = proofToken
    ? {
        ...authRequestOptions,
        headers: { 'X-Security-Proof': proofToken },
        singleUseAuthorization: true,
        signal,
      }
    : {
        skipErrorHandler: true,
        signal,
      }
  const res = await api.post<MaaSApiEnvelope<AdminPriceRevision>>(
    `${MAAS_ADMIN_BASE}/price-revisions/${encodeURIComponent(priceRevPublicId)}/publish`,
    payload,
    requestConfig
  )
  return unwrapEnvelope(res.data)
}

// POST /api/maas/v1/admin/price-revisions/anti-inversion-check
export async function checkAdminAntiInversion(
  payload: AntiInversionCheckPayload,
  signal?: AbortSignal
): Promise<AntiInversionReport> {
  const res = await api.post<MaaSApiEnvelope<AntiInversionReport>>(
    `${MAAS_ADMIN_BASE}/price-revisions/anti-inversion-check`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

// GET /api/maas/v1/admin/billing/margin-summary
export async function getAdminMarginSummary(
  params?: { from_unix?: number; to_unix?: number },
  signal?: AbortSignal
): Promise<MarginSummaryReport> {
  const res = await api.get<MaaSApiEnvelope<MarginSummaryReport>>(
    `${MAAS_ADMIN_BASE}/billing/margin-summary`,
    { params, signal }
  )
  return unwrapEnvelope(res.data)
}

// POST /api/maas/v1/admin/billing/reconcile
export async function runAdminReconciliationWatchdog(
  payload?: { account_id?: number },
  signal?: AbortSignal
): Promise<ReconciliationWatchdogResponse> {
  const res = await api.post<MaaSApiEnvelope<ReconciliationWatchdogResponse>>(
    `${MAAS_ADMIN_BASE}/billing/reconcile`,
    payload ?? {},
    { signal }
  )
  return unwrapEnvelope(res.data)
}

// GET /api/maas/v1/admin/billing/stuck-payments
export async function listAdminStuckPayments(
  params?: { older_than_seconds?: number; limit?: number },
  signal?: AbortSignal
): Promise<StuckPaymentsResponse> {
  const res = await api.get<MaaSApiEnvelope<StuckPaymentsResponse>>(
    `${MAAS_ADMIN_BASE}/billing/stuck-payments`,
    { params, signal }
  )
  return unwrapEnvelope(res.data)
}

// POST /api/maas/v1/admin/outbox/:event_id/replay
export async function replayAdminOutboxEvent(
  eventId: number,
  signal?: AbortSignal
): Promise<AdminOutboxEvent> {
  const res = await api.post<MaaSApiEnvelope<AdminOutboxEvent>>(
    `${MAAS_ADMIN_BASE}/outbox/${eventId}/replay`,
    {},
    { signal }
  )
  return unwrapEnvelope(res.data)
}

// POST /api/maas/v1/admin/organizations/:org/billing/deposits
export async function createAdminOrgDeposit(
  orgPublicId: string,
  payload: CreateAdminOrgDepositPayload,
  proofToken?: string,
  signal?: AbortSignal
): Promise<MaaSBillingOperation> {
  const requestConfig = proofToken
    ? {
        ...authRequestOptions,
        headers: { 'X-Security-Proof': proofToken },
        singleUseAuthorization: true,
        signal,
      }
    : {
        skipErrorHandler: true,
        signal,
      }
  const res = await api.post<MaaSApiEnvelope<MaaSBillingOperation>>(
    `${MAAS_ADMIN_BASE}/organizations/${encodeURIComponent(orgPublicId)}/billing/deposits`,
    payload,
    requestConfig
  )
  return unwrapEnvelope(res.data)
}

// GET /api/maas/v1/admin/organizations
export async function listAdminOrganizations(
  params?: { q?: string; page?: number; size?: number },
  signal?: AbortSignal
): Promise<MaaSPageResult<AdminOrganizationItem>> {
  const res = await api.get<
    MaaSApiEnvelope<MaaSPageResult<AdminOrganizationItem>>
  >(`${MAAS_ADMIN_BASE}/organizations`, { params, signal })
  return unwrapEnvelope(res.data)
}

// POST /api/maas/v1/admin/operations/:operation/reconcile-unknown
export async function reconcileAdminOutcomeUnknownOperation(
  operationPublicId: string,
  payload: ReconcileAdminOutcomeUnknownPayload,
  proofToken?: string,
  signal?: AbortSignal
): Promise<MaaSJob> {
  const requestConfig = proofToken
    ? {
        ...authRequestOptions,
        headers: { 'X-Security-Proof': proofToken },
        singleUseAuthorization: true,
        signal,
      }
    : {
        skipErrorHandler: true,
        signal,
      }
  const res = await api.post<MaaSApiEnvelope<MaaSJob>>(
    `${MAAS_ADMIN_BASE}/operations/${encodeURIComponent(operationPublicId)}/reconcile-unknown`,
    payload,
    requestConfig
  )
  return unwrapEnvelope(res.data)
}

// POST /api/maas/v1/admin/organizations/:org/billing/statements/seal
export async function sealAdminOrgStatement(
  orgPublicId: string,
  payload: SealAdminMonthlyStatementPayload,
  signal?: AbortSignal
): Promise<AdminMonthlyStatement> {
  const res = await api.post<MaaSApiEnvelope<AdminMonthlyStatement>>(
    `${MAAS_ADMIN_BASE}/organizations/${encodeURIComponent(orgPublicId)}/billing/statements/seal`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

// POST /api/maas/v1/admin/vendor-reconciliation/batches
export async function importAdminVendorBatch(
  payload: ImportAdminVendorBatchPayload,
  signal?: AbortSignal
): Promise<AdminVendorReconciliationBatch> {
  const res = await api.post<MaaSApiEnvelope<AdminVendorReconciliationBatch>>(
    `${MAAS_ADMIN_BASE}/vendor-reconciliation/batches`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

// GET /api/maas/v1/admin/vendor-reconciliation/batches
export async function listAdminVendorBatches(
  params?: ListAdminVendorBatchesParams,
  signal?: AbortSignal
): Promise<MaaSPageResult<AdminVendorReconciliationBatch>> {
  const res = await api.get<
    MaaSApiEnvelope<MaaSPageResult<AdminVendorReconciliationBatch>>
  >(`${MAAS_ADMIN_BASE}/vendor-reconciliation/batches`, { params, signal })
  return unwrapEnvelope(res.data)
}

// GET /api/maas/v1/admin/vendor-reconciliation/batches/:batch
export async function getAdminVendorBatch(
  batchPublicId: string,
  params?: GetAdminVendorBatchParams,
  signal?: AbortSignal
): Promise<AdminVendorBatchDetailResponse> {
  const res = await api.get<MaaSApiEnvelope<AdminVendorBatchDetailResponse>>(
    `${MAAS_ADMIN_BASE}/vendor-reconciliation/batches/${encodeURIComponent(batchPublicId)}`,
    { params, signal }
  )
  return unwrapEnvelope(res.data)
}

// POST /api/maas/v1/admin/vendor-reconciliation/items/:item/approve
export async function approveAdminVendorItem(
  itemPublicId: string,
  payload: ApproveAdminVendorItemPayload,
  proofToken?: string,
  signal?: AbortSignal
): Promise<AdminVendorReconciliationItem> {
  const requestConfig = proofToken
    ? {
        ...authRequestOptions,
        headers: { 'X-Security-Proof': proofToken },
        singleUseAuthorization: true,
        signal,
      }
    : {
        skipErrorHandler: true,
        signal,
      }
  const res = await api.post<MaaSApiEnvelope<AdminVendorReconciliationItem>>(
    `${MAAS_ADMIN_BASE}/vendor-reconciliation/items/${encodeURIComponent(itemPublicId)}/approve`,
    payload,
    requestConfig
  )
  return unwrapEnvelope(res.data)
}

// POST /api/maas/v1/admin/organizations/:org/billing/migrate-legacy-balance
export async function migrateAdminLegacyBalance(
  orgPublicId: string,
  payload: MigrateAdminLegacyBalancePayload,
  proofToken?: string,
  signal?: AbortSignal
): Promise<AdminLegacyBalanceMigrationResult> {
  const requestConfig = proofToken
    ? {
        ...authRequestOptions,
        headers: { 'X-Security-Proof': proofToken },
        singleUseAuthorization: true,
        signal,
      }
    : {
        skipErrorHandler: true,
        signal,
      }
  const res = await api.post<MaaSApiEnvelope<AdminLegacyBalanceMigrationResult>>(
    `${MAAS_ADMIN_BASE}/organizations/${encodeURIComponent(orgPublicId)}/billing/migrate-legacy-balance`,
    payload,
    requestConfig
  )
  return unwrapEnvelope(res.data)
}
