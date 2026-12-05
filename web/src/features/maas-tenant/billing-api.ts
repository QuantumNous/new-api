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
import type { CatalogScopeParams } from '@/features/maas-catalog/types'
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import type { MaaSTenantScopeKey } from './query-keys'
import type { MaaSApiEnvelope, MaaSPageParams, MaaSPageResult } from './types'

const MAAS_CONTROL_BASE = '/api/maas/v1'
const MAAS_PUBLIC_BASE = '/maas/v1'

export interface MaaSBillingAccount {
  id: number
  public_id: string
  organization_id: number
  currency: string
  available_quota: number
  reserved_quota: number
  low_balance_threshold_quota: number
  next_entry_seq: number
  status: string
  freeze_reason: string
  version: number
  created_at: number
  updated_at: number
}

export interface MaaSBillingAccountSummary {
  account: MaaSBillingAccount
  low_balance_warning: boolean
}

export interface UpdateOrgBillingAccountPayload {
  low_balance_threshold_quota: number
  expected_version: number
}

export interface MaaSBillingOperation {
  id: number
  public_id: string
  business_key: string
  organization_id: number
  account_id: number
  operation_id: number
  type: string
  intent_hash: string
  charge_ref: string
  requested_quota: number
  applied_quota: number
  uncovered_quota: number
  currency: string
  source_amount: string
  metadata: string
  state: string
  error_message: string
  created_at: number
  updated_at: number
}

export interface MaaSLedgerEntry {
  id: number
  billing_operation_id: number
  organization_id: number
  account_id: number
  entry_seq: number
  available_delta: number
  reserved_delta: number
  available_after: number
  reserved_after: number
  business_ref: string
  created_at: number
}

export interface MaaSProjectOperation {
  id: number
  public_id: string
  root_request_id: string
  request_id: string
  parent_request_id: string
  parent_operation_id: number
  organization_id: number
  project_id: number
  project_key_id: number
  actor_user_id: number
  operation_type: string
  scenario: string
  requested_model: string
  catalog_model_id: number
  resolved_revision_id: number
  sale_price_rev_id: number
  payload_hash: string
  max_charge_quota: number
  admission_snapshot: string
  execution_state: string
  delivery_state: string
  funding_state: string
  latency_ms: number
  ttft_ms: number
  error_code: string
  version: number
  created_at: number
  updated_at: number
}

export interface ListProjectOperationsParams extends MaaSPageParams {
  catalog_model_id?: number
  execution_state?: string
  funding_state?: string
}

export interface EstimateMaaSOperationPayload {
  model_id: string
  revision_id?: string
  use_preview?: boolean
  operation?: string
  scenario?: string
  estimated_prompt_tokens: number
  expected_completion_tokens?: number
  max_tokens?: number
  cache_read_tokens?: number
  image_count?: number
  headers?: Record<string, string>
  task_usage?: Record<string, unknown>
}

export interface MaaSOperationEstimate {
  model_id: string
  revision_id: string
  sale_price_revision_id: number
  sale_price_revision_public_id: string
  expression_version: string
  currency: string
  quota_per_unit: number
  estimated_quota: number
  max_charge_quota: number
  estimated_tier: string
  max_charge_tier: string
  bounded_prompt_tokens: number
  bounded_expected_output_tokens: number
  bounded_max_output_tokens: number
  clamped: boolean
  assumptions: string[]
}

export interface MaaSModelQoSTelemetry {
  catalog_model_id: number
  window_seconds: number
  total_requests: number
  succeeded_count: number
  failed_count: number
  availability_rate: number
  error_rate: number
  ttft_p50_ms: number
  ttft_p95_ms: number
  latency_p50_ms: number
  latency_p95_ms: number
}

export interface MonthlyStatementView {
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

export interface ListMonthlyStatementsParams extends MaaSPageParams {
  period_key?: string
  currency?: string
  status?: string
}

export const maasBillingQueryKeys = {
  orgBillingRoot: (organizationId: string) =>
    ['maas', 'org', organizationId, 'billing'] as const,

  orgAccount: (organizationId: string) =>
    ['maas', 'org', organizationId, 'billing', 'account'] as const,

  orgLedger: (organizationId: string, params?: Record<string, unknown>) =>
    ['maas', 'org', organizationId, 'billing', 'ledger', params ?? {}] as const,

  orgBillingOperations: (
    organizationId: string,
    params?: Record<string, unknown>
  ) =>
    [
      'maas',
      'org',
      organizationId,
      'billing',
      'operations',
      params ?? {},
    ] as const,

  statements: (organizationId: string, params?: Record<string, unknown>) =>
    [
      'maas',
      'org',
      organizationId,
      'billing',
      'statements',
      params ?? {},
    ] as const,

  projectOperations: (
    organizationId: string | null,
    projectId: string,
    params?: Record<string, unknown>
  ) =>
    [
      'maas',
      'org',
      organizationId ?? 'unknown',
      'project',
      projectId,
      'operations',
      params ?? {},
    ] as const,

  publicModelQoS: (
    scope: MaaSTenantScopeKey,
    modelId: string,
    windowMinutes: number
  ) =>
    [
      'maas',
      'catalog',
      scope.organizationId ?? 'public',
      scope.projectId ?? 'public',
      'model',
      modelId,
      'qos',
      windowMinutes,
    ] as const,
} as const

function unwrapEnvelope<T>(payload: MaaSApiEnvelope<T>): T {
  const checked = requireServerSuccess(payload)
  return checked.data as T
}

function buildScopeParams(scope?: CatalogScopeParams): Record<string, string> {
  if (!scope?.project_id) {
    return {}
  }
  const params: Record<string, string> = {
    project_id: scope.project_id,
  }
  if (scope.organization_id) {
    params.organization_id = scope.organization_id
  }
  return params
}

/** GET /api/maas/v1/organizations/:org/billing/account */
export async function getOrgBillingAccount(
  orgId: string,
  signal?: AbortSignal
): Promise<MaaSBillingAccountSummary> {
  const res = await api.get<MaaSApiEnvelope<MaaSBillingAccountSummary>>(
    `${MAAS_CONTROL_BASE}/organizations/${encodeURIComponent(orgId)}/billing/account`,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

/** PATCH /api/maas/v1/organizations/:org/billing/account */
export async function updateOrgBillingAccount(
  orgId: string,
  payload: UpdateOrgBillingAccountPayload,
  signal?: AbortSignal
): Promise<MaaSBillingAccount> {
  const res = await api.patch<MaaSApiEnvelope<MaaSBillingAccount>>(
    `${MAAS_CONTROL_BASE}/organizations/${encodeURIComponent(orgId)}/billing/account`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

/** GET /api/maas/v1/organizations/:org/billing/ledger */
export async function listOrgLedgerEntries(
  orgId: string,
  params?: MaaSPageParams,
  signal?: AbortSignal
): Promise<MaaSPageResult<MaaSLedgerEntry>> {
  const res = await api.get<MaaSApiEnvelope<MaaSPageResult<MaaSLedgerEntry>>>(
    `${MAAS_CONTROL_BASE}/organizations/${encodeURIComponent(orgId)}/billing/ledger`,
    { params, signal }
  )
  return unwrapEnvelope(res.data)
}

/** GET /api/maas/v1/organizations/:org/billing/operations */
export async function listOrgBillingOperations(
  orgId: string,
  params?: MaaSPageParams,
  signal?: AbortSignal
): Promise<MaaSPageResult<MaaSBillingOperation>> {
  const res = await api.get<
    MaaSApiEnvelope<MaaSPageResult<MaaSBillingOperation>>
  >(
    `${MAAS_CONTROL_BASE}/organizations/${encodeURIComponent(orgId)}/billing/operations`,
    { params, signal }
  )
  return unwrapEnvelope(res.data)
}

/** GET /api/maas/v1/organizations/:org/billing/statements */
export async function listOrgMonthlyStatements(
  orgPublicId: string,
  params?: ListMonthlyStatementsParams,
  signal?: AbortSignal
): Promise<MaaSPageResult<MonthlyStatementView>> {
  const res = await api.get<
    MaaSApiEnvelope<MaaSPageResult<MonthlyStatementView>>
  >(
    `${MAAS_CONTROL_BASE}/organizations/${encodeURIComponent(orgPublicId)}/billing/statements`,
    { params, signal }
  )
  return unwrapEnvelope(res.data)
}

/** GET /api/maas/v1/organizations/:org/billing/statements/:statement/download */
export async function downloadOrgMonthlyStatement(
  orgPublicId: string,
  statementPublicId: string,
  signal?: AbortSignal
): Promise<Blob> {
  const res = await api.get<Blob | string | Record<string, unknown>>(
    `${MAAS_CONTROL_BASE}/organizations/${encodeURIComponent(orgPublicId)}/billing/statements/${encodeURIComponent(statementPublicId)}/download`,
    {
      responseType: 'blob',
      signal,
    }
  )
  if (res.data instanceof Blob) {
    return res.data
  }
  const serialized =
    typeof res.data === 'string' ? res.data : JSON.stringify(res.data, null, 2)
  return new Blob([serialized], { type: 'application/json; charset=utf-8' })
}

/** GET /api/maas/v1/organizations/:org/projects/:project/operations */
export async function listProjectOperations(
  orgId: string,
  projectId: string,
  params?: ListProjectOperationsParams,
  signal?: AbortSignal
): Promise<MaaSPageResult<MaaSProjectOperation>> {
  const res = await api.get<
    MaaSApiEnvelope<MaaSPageResult<MaaSProjectOperation>>
  >(
    `${MAAS_CONTROL_BASE}/organizations/${encodeURIComponent(orgId)}/projects/${encodeURIComponent(projectId)}/operations`,
    { params, signal }
  )
  return unwrapEnvelope(res.data)
}

/** POST /maas/v1/estimates */
export async function estimateMaaSOperation(
  payload: EstimateMaaSOperationPayload,
  scope?: CatalogScopeParams,
  signal?: AbortSignal
): Promise<MaaSOperationEstimate> {
  const scopeParams = buildScopeParams(scope)
  const hasScope = Object.keys(scopeParams).length > 0
  const res = await api.post<MaaSApiEnvelope<MaaSOperationEstimate>>(
    `${MAAS_PUBLIC_BASE}/estimates`,
    payload,
    {
      ...(hasScope ? { params: scopeParams } : {}),
      signal,
    }
  )
  return unwrapEnvelope(res.data)
}

/** GET /maas/v1/catalog/models/:id/qos */
export async function getPublicModelQoS(
  modelId: string,
  windowMinutes = 60,
  scope?: CatalogScopeParams,
  signal?: AbortSignal
): Promise<MaaSModelQoSTelemetry> {
  const res = await api.get<MaaSApiEnvelope<MaaSModelQoSTelemetry>>(
    `${MAAS_PUBLIC_BASE}/catalog/models/${encodeURIComponent(modelId)}/qos`,
    {
      params: {
        ...buildScopeParams(scope),
        window_minutes: windowMinutes,
      },
      signal,
    }
  )
  return unwrapEnvelope(res.data)
}
