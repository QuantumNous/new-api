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
import type {
  CatalogStatus,
  CatalogVisibility,
} from '@/features/maas-catalog/types'
import type {
  MaaSApiEnvelope,
  MaaSPageParams,
  MaaSPageResult,
  OperationScenario,
} from '@/features/maas-tenant/types'
import { api } from '@/lib/api'
import { authRequestOptions } from '@/lib/secure-verification'
import { requireServerSuccess } from '@/lib/server-error-message'

const MAAS_ADMIN_BASE = '/api/maas/v1/admin'

export type RevisionLifecycle =
  | 'draft'
  | 'validated'
  | 'published'
  | 'deprecated'

export type BindingStatus = 'active' | 'disabled'
export type VerificationEvidenceKind = 'manual_attestation' | 'contract_test'
export type VerificationResult = 'passed' | 'failed'

export interface AdminModelProduct {
  id: number
  public_id: string
  product_key: string
  name: string
  developer_key: string
  description?: string
  recommended_model_id: number
  status: CatalogStatus
  version: number
  created_at: number
  updated_at: number
}

export interface AdminCatalogModel {
  id: number
  public_id: string
  public_model_id: string
  product_id: number
  preview_revision_id: number
  active_revision_id: number
  visibility: CatalogVisibility
  status: CatalogStatus
  version: number
  created_at: number
  updated_at: number
}

export interface AdminModelRevision {
  id: number
  public_id: string
  catalog_model_id: number
  revision: string
  capability_schema: string
  schema_version: number
  schema_hash: string
  sale_price_revision_id?: number
  lifecycle: RevisionLifecycle
  version: number
  created_at: number
  updated_at: number
}

export interface AdminEndpointBinding {
  id: number
  public_id: string
  revision_id: number
  operation_scenarios: OperationScenario[] | string
  channel_id: number
  upstream_model: string
  protocol: string
  plugin_version_id: number
  config_fingerprint: string
  cost_price_revision_id?: number
  subsidy_approved?: number
  max_cost_per_operation?: number
  status: BindingStatus
  version: number
  created_at: number
  updated_at: number
}

export function parseOperationScenarios(
  raw: OperationScenario[] | string | null | undefined
): OperationScenario[] {
  let candidate: unknown = raw
  if (typeof raw === 'string') {
    const trimmed = raw.trim()
    if (!trimmed) return []
    try {
      candidate = JSON.parse(trimmed)
    } catch {
      return []
    }
  }
  if (!Array.isArray(candidate)) return []
  return candidate.filter(
    (item): item is OperationScenario =>
      Boolean(item) &&
      typeof item === 'object' &&
      typeof (item as Record<string, unknown>).operation === 'string' &&
      typeof (item as Record<string, unknown>).scenario === 'string'
  )
}

export interface AdminCapabilityVerification {
  id: number
  binding_id: number
  operation: string
  scenario: string
  contract_hash: string
  config_fingerprint: string
  evidence_kind: VerificationEvidenceKind
  evidence_ref?: string
  result: VerificationResult
  verified_at: number
  expires_at: number
  actor_user_id: number
  created_at: number
}

export interface ReadinessCheckItem {
  status: 'ready' | 'not_ready'
  reasons: string[]
}

export interface ScenarioReadinessCheck {
  operation: string
  scenario: string
  route_ready: boolean
  evidence_ready: boolean
  not_ready_reasons?: string[]
}

export interface AdminRevisionReadiness {
  revision_id: string
  lifecycle?: RevisionLifecycle
  checks: Record<string, ReadinessCheckItem>
  scenarios?: ScenarioReadinessCheck[]
  callable: boolean
  not_ready_reasons: string[]
}

export interface AdminChannelPickerItem {
  id: number
  name: string
  type: number
  status: number
  models: string[]
}

export interface AdminChannelListResponse {
  items: AdminChannelPickerItem[]
  total: number
}

function unwrapEnvelope<T>(payload: MaaSApiEnvelope<T>): T {
  const checked = requireServerSuccess(payload)
  return checked.data as T
}

// ============================================================================
// A01: Model Products
// ============================================================================

export async function listAdminModelProducts(
  params?: MaaSPageParams,
  signal?: AbortSignal
): Promise<MaaSPageResult<AdminModelProduct>> {
  const res = await api.get<MaaSApiEnvelope<MaaSPageResult<AdminModelProduct>>>(
    `${MAAS_ADMIN_BASE}/model-products`,
    { params, signal }
  )
  return unwrapEnvelope(res.data)
}

export async function createAdminModelProduct(
  payload: {
    product_key: string
    name: string
    developer_key: string
    description?: string
  },
  signal?: AbortSignal
): Promise<AdminModelProduct> {
  const res = await api.post<MaaSApiEnvelope<AdminModelProduct>>(
    `${MAAS_ADMIN_BASE}/model-products`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

export async function updateAdminModelProduct(
  productId: string,
  payload: {
    name?: string
    developer_key?: string
    description?: string
    recommended_model_id?: number
    status?: CatalogStatus
    expected_version: number
  },
  signal?: AbortSignal
): Promise<AdminModelProduct> {
  const res = await api.patch<MaaSApiEnvelope<AdminModelProduct>>(
    `${MAAS_ADMIN_BASE}/model-products/${encodeURIComponent(productId)}`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

// ============================================================================
// A02: Catalog Models
// ============================================================================

export async function listAdminCatalogModels(
  params?: MaaSPageParams,
  signal?: AbortSignal
): Promise<MaaSPageResult<AdminCatalogModel>> {
  const res = await api.get<MaaSApiEnvelope<MaaSPageResult<AdminCatalogModel>>>(
    `${MAAS_ADMIN_BASE}/catalog-models`,
    { params, signal }
  )
  return unwrapEnvelope(res.data)
}

export async function createAdminCatalogModel(
  payload: {
    product_id: number
    public_model_id: string
    visibility?: CatalogVisibility
  },
  signal?: AbortSignal
): Promise<AdminCatalogModel> {
  const res = await api.post<MaaSApiEnvelope<AdminCatalogModel>>(
    `${MAAS_ADMIN_BASE}/catalog-models`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

export async function updateAdminCatalogModel(
  modelId: string,
  payload: {
    preview_revision_id?: number
    visibility?: CatalogVisibility
    status?: CatalogStatus
    expected_version: number
  },
  signal?: AbortSignal
): Promise<AdminCatalogModel> {
  const res = await api.patch<MaaSApiEnvelope<AdminCatalogModel>>(
    `${MAAS_ADMIN_BASE}/catalog-models/${encodeURIComponent(modelId)}`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

// ============================================================================
// A03: Model Revisions
// ============================================================================

export async function listAdminModelRevisions(
  modelId: string,
  params?: MaaSPageParams,
  signal?: AbortSignal
): Promise<MaaSPageResult<AdminModelRevision>> {
  const res = await api.get<
    MaaSApiEnvelope<MaaSPageResult<AdminModelRevision>>
  >(
    `${MAAS_ADMIN_BASE}/catalog-models/${encodeURIComponent(modelId)}/revisions`,
    { params, signal }
  )
  return unwrapEnvelope(res.data)
}

export async function createAdminModelRevision(
  modelId: string,
  payload: {
    revision: string
    capability_schema: string
    schema_version?: number
  },
  signal?: AbortSignal
): Promise<AdminModelRevision> {
  const res = await api.post<MaaSApiEnvelope<AdminModelRevision>>(
    `${MAAS_ADMIN_BASE}/catalog-models/${encodeURIComponent(modelId)}/revisions`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

export async function getAdminModelRevision(
  revisionId: string,
  signal?: AbortSignal
): Promise<AdminModelRevision> {
  const res = await api.get<MaaSApiEnvelope<AdminModelRevision>>(
    `${MAAS_ADMIN_BASE}/model-revisions/${encodeURIComponent(revisionId)}`,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

export async function updateAdminModelRevision(
  revisionId: string,
  payload: {
    capability_schema?: string
    schema_version?: number
    sale_price_revision_id?: number
    validate?: boolean
    expected_version: number
  },
  signal?: AbortSignal
): Promise<AdminModelRevision> {
  const res = await api.patch<MaaSApiEnvelope<AdminModelRevision>>(
    `${MAAS_ADMIN_BASE}/model-revisions/${encodeURIComponent(revisionId)}`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

// ============================================================================
// A04: Endpoint Bindings
// ============================================================================

export async function listAdminRevisionBindings(
  revisionId: string,
  signal?: AbortSignal
): Promise<MaaSPageResult<AdminEndpointBinding>> {
  const res = await api.get<
    MaaSApiEnvelope<MaaSPageResult<AdminEndpointBinding>>
  >(
    `${MAAS_ADMIN_BASE}/model-revisions/${encodeURIComponent(revisionId)}/bindings`,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

export async function createAdminRevisionBinding(
  revisionId: string,
  payload: {
    channel_id: number
    upstream_model: string
    protocol: string
    plugin_version_id?: number
    operation_scenarios: OperationScenario[]
    cost_price_revision_id?: number
    subsidy_approved?: number
    max_cost_per_operation?: number
  },
  signal?: AbortSignal
): Promise<AdminEndpointBinding> {
  const res = await api.post<MaaSApiEnvelope<AdminEndpointBinding>>(
    `${MAAS_ADMIN_BASE}/model-revisions/${encodeURIComponent(revisionId)}/bindings`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

export async function updateAdminEndpointBinding(
  bindingId: string,
  payload: {
    channel_id?: number
    upstream_model?: string
    protocol?: string
    operation_scenarios?: OperationScenario[]
    execution_config?: Record<string, unknown>
    cost_price_revision_id?: number
    subsidy_approved?: number
    max_cost_per_operation?: number
    status?: BindingStatus
    expected_version: number
  },
  signal?: AbortSignal
): Promise<AdminEndpointBinding> {
  const res = await api.patch<MaaSApiEnvelope<AdminEndpointBinding>>(
    `${MAAS_ADMIN_BASE}/endpoint-bindings/${encodeURIComponent(bindingId)}`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

// ============================================================================
// A05: Capability Verifications (Manual Attestation)
// ============================================================================

export async function listAdminBindingVerifications(
  bindingId: string,
  signal?: AbortSignal
): Promise<MaaSPageResult<AdminCapabilityVerification>> {
  const res = await api.get<
    MaaSApiEnvelope<MaaSPageResult<AdminCapabilityVerification>>
  >(
    `${MAAS_ADMIN_BASE}/endpoint-bindings/${encodeURIComponent(bindingId)}/verifications`,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

/**
 * A05: Append manual attestation evidence.
 * Clients are restricted to `manual_attestation`; trusted `contract_test`
 * evidence can only be generated by the server verification runner.
 */
export async function createAdminManualAttestation(
  bindingId: string,
  payload: {
    operation: string
    scenario: string
    result: VerificationResult
    evidence_ref?: string
  },
  signal?: AbortSignal
): Promise<AdminCapabilityVerification> {
  const res = await api.post<MaaSApiEnvelope<AdminCapabilityVerification>>(
    `${MAAS_ADMIN_BASE}/endpoint-bindings/${encodeURIComponent(bindingId)}/verifications`,
    {
      ...payload,
      evidence_kind: 'manual_attestation',
    },
    { signal }
  )
  return unwrapEnvelope(res.data)
}

// ============================================================================
// A06: Readiness & A07: Publish (Step-Up MFA via X-Security-Proof)
// ============================================================================

export async function getAdminRevisionReadiness(
  revisionId: string,
  signal?: AbortSignal
): Promise<AdminRevisionReadiness> {
  const res = await api.get<MaaSApiEnvelope<AdminRevisionReadiness>>(
    `${MAAS_ADMIN_BASE}/model-revisions/${encodeURIComponent(revisionId)}/readiness`,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

/**
 * A07: POST /api/maas/v1/admin/model-revisions/:revision/publish
 * Attaches X-Security-Proof when a Step-Up proof token is provided.
 */
export async function publishAdminModelRevision(
  revisionId: string,
  payload: { expected_version: number },
  proofToken?: string,
  signal?: AbortSignal
): Promise<AdminModelRevision> {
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
  const res = await api.post<MaaSApiEnvelope<AdminModelRevision>>(
    `${MAAS_ADMIN_BASE}/model-revisions/${encodeURIComponent(revisionId)}/publish`,
    payload,
    requestConfig
  )
  return unwrapEnvelope(res.data)
}

// ============================================================================
// Option C: Admin Channel Picker
// ============================================================================

export async function listAdminChannels(
  params?: { q?: string; limit?: number },
  signal?: AbortSignal
): Promise<AdminChannelListResponse> {
  const res = await api.get<MaaSApiEnvelope<AdminChannelListResponse>>(
    `${MAAS_ADMIN_BASE}/channels`,
    { params, signal }
  )
  return unwrapEnvelope(res.data)
}
