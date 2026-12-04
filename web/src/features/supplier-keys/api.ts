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
import type { ApiEnvelope } from '@/features/vendor-keys/types'
import { api } from '@/lib/api'
import { createServerError } from '@/lib/server-error-message'

import { MAX_PAGE_SIZE } from './constants'
import type {
  QuotaGroup,
  QuotaGroupInput,
  QuotaGroupKeysChange,
  Supplier,
  SupplierKey,
  SupplierKeyLimitsUpdate,
  SupplierKeysFilters,
  SupplierKeysPage,
  SupplierKeysSummary,
} from './types'

// Admin routes (controller/pool_keys.go, pool_admin.go, quota_group.go).

function unwrap<T>(response: ApiEnvelope<T>): T {
  if (!response.success) throw createServerError(response)
  return response.data as T
}

const EMPTY_SUMMARY: SupplierKeysSummary = {
  keys_total: 0,
  usd_total: 0,
  pool_status_counts: {},
  suppliers: [],
}

/** Query string of GET /api/pool/keys; unset filters are left out. */
export function supplierKeysSearchParams(
  filters: SupplierKeysFilters,
  page: number,
  pageSize: number
): URLSearchParams {
  const params = new URLSearchParams({
    p: String(page),
    page_size: String(pageSize),
  })
  if (filters.supplierId) params.set('supplier_id', String(filters.supplierId))
  if (filters.poolStatus) params.set('pool_status', filters.poolStatus)
  if (filters.includeRemoved) params.set('include_removed', 'true')
  const keyword = filters.keyword.trim()
  if (keyword) params.set('keyword', keyword)
  return params
}

export async function listSupplierKeys(
  filters: SupplierKeysFilters,
  page: number,
  pageSize: number
): Promise<SupplierKeysPage> {
  const params = supplierKeysSearchParams(filters, page, pageSize)
  const res = await api.get<ApiEnvelope<SupplierKeysPage>>(
    `/api/pool/keys?${params.toString()}`
  )
  const data = unwrap(res.data)
  return {
    ...data,
    items: data.items ?? [],
    summary: {
      ...EMPTY_SUMMARY,
      ...data.summary,
      suppliers: data.summary?.suppliers ?? [],
    },
  }
}

/**
 * Replaces the egress proxy list of an external supplier; an empty list
 * clears it. Root only.
 */
export async function setSupplierEgress(
  supplierId: number,
  egress: string[]
): Promise<Supplier> {
  const res = await api.put<ApiEnvelope<Supplier>>(
    `/api/pool/suppliers/${supplierId}/egress`,
    { egress }
  )
  return unwrap(res.data)
}

export async function listPoolSuppliers(): Promise<Supplier[]> {
  const res = await api.get<ApiEnvelope<Supplier[]>>('/api/pool/suppliers')
  return unwrap(res.data) ?? []
}

/**
 * Every key of a supplier that is not removed, all pages of
 * GET /api/pool/keys (at most 100 a page).
 */
export async function listAllSupplierKeys(
  supplierId: number
): Promise<SupplierKey[]> {
  const filters: SupplierKeysFilters = {
    supplierId,
    includeRemoved: false,
    keyword: '',
  }
  const keys: SupplierKey[] = []
  for (let page = 1; ; page++) {
    const data = await listSupplierKeys(filters, page, MAX_PAGE_SIZE)
    keys.push(...data.items)
    if (data.items.length < MAX_PAGE_SIZE || keys.length >= data.total) {
      return keys
    }
  }
}

/**
 * Changes the limits and quota group of a supplier key. AdminUpdateChannel
 * edits a supplier key the way its vendor does; nothing else is sent.
 */
export async function updateSupplierKeyLimits(
  update: SupplierKeyLimitsUpdate
): Promise<void> {
  const res = await api.put<ApiEnvelope<unknown>>('/api/channel/', update)
  unwrap(res.data)
}

/** Every supplier's groups, or one supplier's. */
export async function listQuotaGroups(
  supplierId?: number
): Promise<QuotaGroup[]> {
  const query = supplierId ? `?supplier_id=${supplierId}` : ''
  const res = await api.get<ApiEnvelope<QuotaGroup[]>>(
    `/api/pool/quota_groups${query}`
  )
  return unwrap(res.data) ?? []
}

export async function createQuotaGroup(
  input: QuotaGroupInput
): Promise<QuotaGroup> {
  const res = await api.post<ApiEnvelope<QuotaGroup>>(
    '/api/pool/quota_groups',
    input
  )
  return unwrap(res.data)
}

export async function updateQuotaGroup(
  id: number,
  input: QuotaGroupInput
): Promise<QuotaGroup> {
  const res = await api.put<ApiEnvelope<QuotaGroup>>(
    `/api/pool/quota_groups/${id}`,
    input
  )
  return unwrap(res.data)
}

/** The backend refuses while the group still has keys that are not removed. */
export async function deleteQuotaGroup(id: number): Promise<void> {
  const res = await api.delete<ApiEnvelope<unknown>>(
    `/api/pool/quota_groups/${id}`
  )
  unwrap(res.data)
}

/** All or nothing; a key in another group moves to this one. */
export async function assignQuotaGroupKeys(
  id: number,
  change: QuotaGroupKeysChange
): Promise<void> {
  const res = await api.post<ApiEnvelope<unknown>>(
    `/api/pool/quota_groups/${id}/keys`,
    change
  )
  unwrap(res.data)
}
