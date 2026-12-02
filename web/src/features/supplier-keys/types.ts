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
import type { PoolStatus, VendorKey } from '@/features/vendor-keys/types'

/** One supplier key as GET /api/pool/keys lists it. Never the key itself. */
export type SupplierKey = VendorKey & {
  supplier_id: number
  supplier_code: string
  supplier_name: string
}

export type PoolStatusCounts = Partial<Record<PoolStatus, number>>

export type SupplierKeysSupplierSummary = {
  supplier_id: number
  supplier_code: string
  supplier_name: string
  keys_total: number
  usd_total: number
  pool_status_counts: PoolStatusCounts
}

/** Covers every key matching the filters, not only the current page. */
export type SupplierKeysSummary = {
  keys_total: number
  usd_total: number
  pool_status_counts: PoolStatusCounts
  suppliers: SupplierKeysSupplierSummary[]
}

export type SupplierKeysPage = {
  items: SupplierKey[]
  total: number
  page: number
  page_size: number
  summary: SupplierKeysSummary
}

export type SupplierKeysFilters = {
  supplierId?: number
  poolStatus?: PoolStatus
  includeRemoved: boolean
  keyword: string
}

export type Supplier = {
  id: number
  code: string
  name: string
  status: number
}
