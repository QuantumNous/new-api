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
  VendorKeyPage,
  VendorKeyUpdate,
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

export async function listVendorKeys(
  page = 1,
  pageSize = 100
): Promise<VendorKeyPage> {
  const res = await api.get<ApiEnvelope<VendorKeyPage>>(
    `/api/channel/?p=${page}&page_size=${pageSize}`
  )
  const data = unwrap(res.data)
  return { ...data, items: data.items ?? [] }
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
