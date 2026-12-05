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
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import type { MaaSApiEnvelope, MaaSPageParams, MaaSPageResult } from './types'

const MAAS_CONTROL_BASE = '/api/maas/v1'
const MAAS_PUBLIC_BASE = '/maas/v1'

export interface MaaSProjectScope {
  organization_id?: string | null
  project_id: string
}

export type MaaSAssetKind =
  | 'input'
  | 'reference'
  | 'mask'
  | 'first_frame'
  | 'last_frame'
  | 'output'
  | 'thumbnail'
  | 'audio'

export interface MaaSAsset {
  id: number
  public_id: string
  organization_id: number
  project_id: number
  owner_user_id: number
  project_key_id: number
  kind: MaaSAssetKind | string
  source: string
  storage_backend: string
  mime_type: string
  size_bytes: number
  sha256: string
  width: number
  height: number
  duration_ms: number
  validation_state: string
  delivery_state: string
  expires_at: number
  deleted_at: number
  version: number
  created_at: number
  updated_at: number
}

export interface CreateAssetUploadIntentPayload {
  kind?: MaaSAssetKind
  mime_type: string
  size_bytes?: number
  max_bytes?: number
  ttl_seconds?: number
}

export interface MaaSAssetUploadIntent {
  asset: MaaSAsset
  upload_token: string
  upload_url: string
  expires_at: number
  max_bytes: number
}

export interface CompleteAssetUploadPayload {
  mime_type?: string
  sha256?: string
  width?: number
  height?: number
  duration_ms?: number
}

export interface ListAssetsParams extends MaaSPageParams {
  kind?: string
  delivery_state?: string
  validation_state?: string
}

export interface CreateAssetDownloadUrlPayload {
  audience?: 'user' | 'supplier'
}

export interface MaaSAssetDownloadUrl {
  asset_public_id: string
  audience: string
  token: string
  url: string
  expires_at: number
}

export interface DeleteAssetResult {
  deleted: boolean
  public_id: string
}

export interface MaaSOperationAsset {
  id: number
  operation_id: number
  asset_id: number
  asset_public_id: string
  role: string
  position: number
  attempt_id: number
  kind: string
  mime_type: string
  size_bytes: number
  delivery_state: string
  created_at: number
}

export type MaaSJobOperation =
  | 'image.generate'
  | 'image.edit'
  | 'video.generate'
  | 'audio.synthesize'
  | 'audio.transcribe'

export type MaaSImageJobOperation = MaaSJobOperation

export type MaaSVideoJobScenario =
  | 'text_to_video'
  | 'image_to_video'
  | 'default'

export interface CreateJobPayload {
  model_id: string
  operation: MaaSJobOperation
  scenario?: string
  image_count?: number
  duration_seconds?: number
  input_characters?: number
  audio_duration_seconds?: number
  audio_bytes?: number
  voice?: string
  format?: string
  input_asset_ids?: string[]
  prompt?: string
  idempotency_key?: string
}

export type CreateImageJobPayload = CreateJobPayload

export interface CancelJobPayload {
  reason?: string
}

export interface ListJobsParams extends MaaSPageParams {
  operation_type?: string
  execution_state?: string
  delivery_state?: string
}

export interface MaaSJob {
  id: string
  operation_id: number
  parent_operation_id?: number
  retry_no?: number
  poll_after_seconds?: number
  organization_id: number
  project_id: number
  project_key_id: number
  operation_type: string
  scenario: string
  requested_model: string
  execution_state: string
  delivery_state: string
  funding_state: string
  max_charge_quota: number
  latency_ms: number
  error_code?: string
  version: number
  replayed?: boolean
  assets?: MaaSOperationAsset[]
  created_at: number
  updated_at: number
}

export type JobView = MaaSJob

export interface CreateOrgStripeCheckoutPayload {
  amount_usd: number
  success_url?: string
  cancel_url?: string
}

export interface MaaSStripeCheckoutResult {
  checkout_url: string
  session_id: string
}

export const maasP3QueryKeys = {
  assetsRoot: (organizationId: string | null, projectId: string) =>
    [
      'maas',
      'org',
      organizationId ?? 'unknown',
      'project',
      projectId,
      'assets',
    ] as const,

  assets: (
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
      'assets',
      params ?? {},
    ] as const,

  jobsRoot: (organizationId: string | null, projectId: string) =>
    [
      'maas',
      'org',
      organizationId ?? 'unknown',
      'project',
      projectId,
      'jobs',
    ] as const,

  jobs: (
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
      'jobs',
      params ?? {},
    ] as const,

  job: (organizationId: string | null, projectId: string, jobId: string) =>
    [
      'maas',
      'org',
      organizationId ?? 'unknown',
      'project',
      projectId,
      'jobs',
      'detail',
      jobId,
    ] as const,
} as const

function unwrapEnvelope<T>(payload: MaaSApiEnvelope<T>): T {
  const checked = requireServerSuccess(payload)
  return checked.data as T
}

function buildProjectScopeParams(
  scope: MaaSProjectScope
): Record<string, string> {
  const params: Record<string, string> = {
    project_id: scope.project_id,
  }
  if (scope.organization_id) {
    params.organization_id = scope.organization_id
  }
  return params
}

function generateIdempotencyKey(prefix = 'job'): string {
  if (
    typeof crypto !== 'undefined' &&
    typeof crypto.randomUUID === 'function'
  ) {
    return `${prefix}_${crypto.randomUUID()}`
  }
  return `${prefix}_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 12)}`
}

// ============================================================================
// P3: Private Media Assets (/maas/v1/assets*)
// ============================================================================

/** POST /maas/v1/assets/upload-intents */
export async function createAssetUploadIntent(
  scope: MaaSProjectScope,
  payload: CreateAssetUploadIntentPayload,
  signal?: AbortSignal
): Promise<MaaSAssetUploadIntent> {
  const res = await api.post<MaaSApiEnvelope<MaaSAssetUploadIntent>>(
    `${MAAS_PUBLIC_BASE}/assets/upload-intents`,
    payload,
    {
      params: buildProjectScopeParams(scope),
      signal,
    }
  )
  return unwrapEnvelope(res.data)
}

/** PUT /maas/v1/assets/:asset/upload?token=... */
export async function uploadAssetToSignedUrl(
  uploadUrl: string,
  file: Blob | File,
  contentType?: string,
  signal?: AbortSignal
): Promise<MaaSAsset | undefined> {
  const resolvedContentType =
    contentType?.trim() || file.type || 'application/octet-stream'
  const resp = await fetch(uploadUrl, {
    method: 'PUT',
    body: file,
    headers: {
      'Content-Type': resolvedContentType,
    },
    credentials: 'omit',
    signal,
  })
  if (!resp.ok) {
    let message = `Asset upload failed with status ${resp.status}`
    try {
      const payload = (await resp.json()) as {
        message?: string
        error?: { message?: string }
      }
      const serverMsg = payload?.message || payload?.error?.message
      if (typeof serverMsg === 'string' && serverMsg.trim()) {
        message = serverMsg.trim()
      }
    } catch {
      // Non-JSON error body; keep status fallback.
    }
    throw new Error(message)
  }
  const respContentType = resp.headers?.get?.('content-type') ?? ''
  if (respContentType.includes('application/json')) {
    const payload = (await resp.json()) as MaaSApiEnvelope<MaaSAsset>
    return unwrapEnvelope(payload)
  }
  return undefined
}

/** POST /maas/v1/assets/:asset/complete */
export async function completeAssetUpload(
  scope: MaaSProjectScope,
  assetId: string,
  payload?: CompleteAssetUploadPayload,
  signal?: AbortSignal
): Promise<MaaSAsset> {
  const res = await api.post<MaaSApiEnvelope<MaaSAsset>>(
    `${MAAS_PUBLIC_BASE}/assets/${encodeURIComponent(assetId)}/complete`,
    payload ?? {},
    {
      params: buildProjectScopeParams(scope),
      signal,
    }
  )
  return unwrapEnvelope(res.data)
}

/** GET /maas/v1/assets */
export async function listAssets(
  scope: MaaSProjectScope,
  params?: ListAssetsParams,
  signal?: AbortSignal
): Promise<MaaSPageResult<MaaSAsset>> {
  const res = await api.get<MaaSApiEnvelope<MaaSPageResult<MaaSAsset>>>(
    `${MAAS_PUBLIC_BASE}/assets`,
    {
      params: {
        ...buildProjectScopeParams(scope),
        ...params,
      },
      signal,
    }
  )
  return unwrapEnvelope(res.data)
}

/** POST /maas/v1/assets/:asset/download-url */
export async function createAssetDownloadUrl(
  scope: MaaSProjectScope,
  assetId: string,
  payload?: CreateAssetDownloadUrlPayload,
  signal?: AbortSignal
): Promise<MaaSAssetDownloadUrl> {
  const res = await api.post<MaaSApiEnvelope<MaaSAssetDownloadUrl>>(
    `${MAAS_PUBLIC_BASE}/assets/${encodeURIComponent(assetId)}/download-url`,
    payload ?? {},
    {
      params: buildProjectScopeParams(scope),
      signal,
    }
  )
  return unwrapEnvelope(res.data)
}

/** DELETE /maas/v1/assets/:asset */
export async function deleteAsset(
  scope: MaaSProjectScope,
  assetId: string,
  signal?: AbortSignal
): Promise<DeleteAssetResult> {
  const res = await api.delete<MaaSApiEnvelope<DeleteAssetResult>>(
    `${MAAS_PUBLIC_BASE}/assets/${encodeURIComponent(assetId)}`,
    {
      params: buildProjectScopeParams(scope),
      signal,
    }
  )
  return unwrapEnvelope(res.data)
}

// ============================================================================
// P3/P4/P5: Media Generation & Audio Jobs (/maas/v1/jobs*)
// ============================================================================

/** POST /maas/v1/jobs */
export async function createJob(
  scope: MaaSProjectScope,
  payload: CreateJobPayload,
  signal?: AbortSignal
): Promise<MaaSJob> {
  const idempotencyKey =
    payload.idempotency_key?.trim() || generateIdempotencyKey()
  const res = await api.post<MaaSApiEnvelope<MaaSJob>>(
    `${MAAS_PUBLIC_BASE}/jobs`,
    payload,
    {
      params: buildProjectScopeParams(scope),
      headers: {
        'Idempotency-Key': idempotencyKey,
      },
      signal,
    }
  )
  return unwrapEnvelope(res.data)
}

export const createImageJob = createJob

/** GET /maas/v1/jobs */
export async function listJobs(
  scope: MaaSProjectScope,
  params?: ListJobsParams,
  signal?: AbortSignal
): Promise<MaaSPageResult<MaaSJob>> {
  const res = await api.get<MaaSApiEnvelope<MaaSPageResult<MaaSJob>>>(
    `${MAAS_PUBLIC_BASE}/jobs`,
    {
      params: {
        ...buildProjectScopeParams(scope),
        ...params,
      },
      signal,
    }
  )
  return unwrapEnvelope(res.data)
}

/** GET /maas/v1/jobs/:job */
export async function getJob(
  scope: MaaSProjectScope,
  jobId: string,
  signal?: AbortSignal
): Promise<MaaSJob> {
  const res = await api.get<MaaSApiEnvelope<MaaSJob>>(
    `${MAAS_PUBLIC_BASE}/jobs/${encodeURIComponent(jobId)}`,
    {
      params: buildProjectScopeParams(scope),
      signal,
    }
  )
  return unwrapEnvelope(res.data)
}

/** POST /maas/v1/jobs/:job/cancel */
export async function cancelJob(
  scope: MaaSProjectScope,
  jobPublicId: string,
  reason?: string,
  signal?: AbortSignal
): Promise<MaaSJob> {
  const trimmedReason = reason?.trim()
  const body: CancelJobPayload = trimmedReason ? { reason: trimmedReason } : {}
  const res = await api.post<MaaSApiEnvelope<MaaSJob>>(
    `${MAAS_PUBLIC_BASE}/jobs/${encodeURIComponent(jobPublicId)}/cancel`,
    body,
    {
      params: buildProjectScopeParams(scope),
      signal,
    }
  )
  return unwrapEnvelope(res.data)
}

/** POST /maas/v1/jobs/:job/retry */
export async function retryJob(
  scope: MaaSProjectScope,
  jobPublicId: string,
  idempotencyKey?: string,
  signal?: AbortSignal
): Promise<MaaSJob> {
  const resolvedIdempotencyKey =
    idempotencyKey?.trim() || generateIdempotencyKey('retry')
  const res = await api.post<MaaSApiEnvelope<MaaSJob>>(
    `${MAAS_PUBLIC_BASE}/jobs/${encodeURIComponent(jobPublicId)}/retry`,
    {},
    {
      params: buildProjectScopeParams(scope),
      headers: {
        'Idempotency-Key': resolvedIdempotencyKey,
      },
      signal,
    }
  )
  return unwrapEnvelope(res.data)
}

// ============================================================================
// Option C: Self-Serve Organization Stripe Checkout
// ============================================================================

/** POST /api/maas/v1/organizations/:org/billing/stripe-checkout */
export async function createOrgStripeCheckout(
  orgId: string,
  payload: CreateOrgStripeCheckoutPayload,
  signal?: AbortSignal
): Promise<MaaSStripeCheckoutResult> {
  const res = await api.post<MaaSApiEnvelope<MaaSStripeCheckoutResult>>(
    `${MAAS_CONTROL_BASE}/organizations/${encodeURIComponent(orgId)}/billing/stripe-checkout`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}
