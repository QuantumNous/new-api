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

import type {
  Supplier,
  SupplierKeysFilters,
  SupplierKeysPage,
  SupplierKeysSummary,
} from './types'

// Admin routes, read only (controller/pool_keys.go, pool_admin.go).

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

export async function listPoolSuppliers(): Promise<Supplier[]> {
  const res = await api.get<ApiEnvelope<Supplier[]>>('/api/pool/suppliers')
  return unwrap(res.data) ?? []
}
