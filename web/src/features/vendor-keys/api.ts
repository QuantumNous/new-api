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
import { createServerError } from '@/lib/server-error-message'

import type {
  AddKeysChannel,
  AddKeysMode,
  AddKeysResult,
  ApiEnvelope,
  PoolModelsByCloud,
  VendorKeyPage,
  VendorKeyUpdate,
  VendorKeysFilters,
  VendorQuotaGroup,
  VendorQuotaGroupInput,
  VendorSummary,
} from './types'

// Every call here is a vendor route: the backend scopes it to the caller's
// own supplier (router/channel-router.go vendorChannelHandlers).

function unwrap<T>(response: ApiEnvelope<T>): T {
  if (!response.success) throw createServerError(response)
  return response.data as T
}

/**
 * Path and query of the key list. A keyword goes to /search, the only route
 * that reads it; both routes take the other filters.
 */
export function vendorKeysPath(
  page: number,
  pageSize: number,
  filters: VendorKeysFilters = {}
): string {
  const params = new URLSearchParams({
    p: String(page),
    page_size: String(pageSize),
  })
  if (filters.poolStatus) params.set('pool_status', filters.poolStatus)
  if (filters.enabled !== undefined) {
    params.set('status', filters.enabled ? 'enabled' : 'disabled')
  }
  const keyword = filters.keyword?.trim()
  if (keyword) params.set('keyword', keyword)
  return `/api/channel/${keyword ? 'search' : ''}?${params.toString()}`
}

export async function listVendorKeys(
  page = 1,
  pageSize = 100,
  filters: VendorKeysFilters = {}
): Promise<VendorKeyPage> {
  const res = await api.get<ApiEnvelope<VendorKeyPage>>(
    vendorKeysPath(page, pageSize, filters)
  )
  const data = unwrap(res.data)
  return { ...data, items: data.items ?? [] }
}

/**
 * An answer that is not the map by cloud type (an older backend) counts as a
 * failed load: the caller must not read it as "no model is offered".
 */
function modelsByCloud(value: unknown): PoolModelsByCloud {
  if (!value || typeof value !== 'object' || Array.isArray(value)) {
    throw new Error('unexpected pool models response')
  }
  return value as PoolModelsByCloud
}

/** The models a key of the vendor may declare, by cloud type. */
export async function listVendorPoolModels(): Promise<PoolModelsByCloud> {
  const res = await api.get<ApiEnvelope<PoolModelsByCloud>>(
    '/api/supplier/models'
  )
  return modelsByCloud(unwrap(res.data))
}

/**
 * The same for an admin, who has no supplier of their own: the enabled rows
 * of the model map, once per model and cloud type.
 */
export async function listAdminPoolModels(): Promise<PoolModelsByCloud> {
  const res = await api.get<
    ApiEnvelope<{ model: string; cloud_type: string; enabled: boolean }[]>
  >('/api/pool/model_map')
  const rows = unwrap(res.data)
  const result: PoolModelsByCloud = {}
  for (const row of Array.isArray(rows) ? rows : []) {
    if (!row.enabled) continue
    const models = (result[row.cloud_type] ??= [])
    if (!models.includes(row.model)) models.push(row.model)
  }
  for (const models of Object.values(result)) models.sort()
  return result
}

export async function getVendorSummary(): Promise<VendorSummary> {
  const res = await api.get<ApiEnvelope<VendorSummary>>('/api/supplier/summary')
  return unwrap(res.data)
}

export async function listVendorQuotaGroups(): Promise<VendorQuotaGroup[]> {
  const res = await api.get<ApiEnvelope<VendorQuotaGroup[]>>(
    '/api/supplier/quota_groups'
  )
  return unwrap(res.data) ?? []
}

export async function createVendorQuotaGroup(
  input: VendorQuotaGroupInput
): Promise<VendorQuotaGroup> {
  const res = await api.post<ApiEnvelope<VendorQuotaGroup>>(
    '/api/supplier/quota_groups',
    input
  )
  return unwrap(res.data)
}

export async function updateVendorQuotaGroup(
  id: number,
  input: VendorQuotaGroupInput
): Promise<VendorQuotaGroup> {
  const res = await api.put<ApiEnvelope<VendorQuotaGroup>>(
    `/api/supplier/quota_groups/${id}`,
    input
  )
  return unwrap(res.data)
}

/** The backend refuses a group that still holds keys not removed. */
export async function deleteVendorQuotaGroup(id: number): Promise<void> {
  const res = await api.delete<ApiEnvelope<unknown>>(
    `/api/supplier/quota_groups/${id}`
  )
  unwrap(res.data)
}

/** Adds and removes keys of a group, all or nothing. */
export async function assignVendorQuotaGroupKeys(
  id: number,
  change: { add: number[]; remove: number[] }
): Promise<void> {
  const res = await api.post<ApiEnvelope<unknown>>(
    `/api/supplier/quota_groups/${id}/keys`,
    change
  )
  unwrap(res.data)
}

/**
 * Uploads keys. A partial failure answers success with data.rejected; when
 * every key fails the answer is success false with the same data, which is
 * returned too so each reason can be shown.
 */
export async function addVendorKeys(
  mode: AddKeysMode,
  channel: AddKeysChannel
): Promise<AddKeysResult> {
  const res = await api.post<ApiEnvelope<AddKeysResult>>('/api/channel/', {
    mode,
    channel,
  })
  if (res.data.success || res.data.data?.rejected?.length) {
    return res.data.data ?? {}
  }
  throw createServerError(res.data)
}

export async function updateVendorKey(update: VendorKeyUpdate): Promise<void> {
  const res = await api.put<ApiEnvelope<unknown>>('/api/channel/', update)
  unwrap(res.data)
}

export async function setVendorKeyStatus(
  id: number,
  status: number
): Promise<void> {
  const res = await api.post<ApiEnvelope<unknown>>(
    `/api/channel/${id}/status`,
    { status }
  )
  unwrap(res.data)
}

export async function setVendorKeysStatus(
  ids: number[],
  status: number
): Promise<void> {
  const res = await api.post<ApiEnvelope<unknown>>(
    '/api/channel/status/batch',
    { ids, status }
  )
  unwrap(res.data)
}

export async function removeVendorKey(id: number): Promise<void> {
  const res = await api.delete<ApiEnvelope<unknown>>(`/api/channel/${id}`)
  unwrap(res.data)
}
