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
  supplier_is_internal?: boolean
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
  /** Our own accounts: no vendor acts for it. */
  is_internal?: boolean
}

/** The fields the Edit limits dialog sends with PUT /api/channel/. */
export type SupplierKeyLimitsUpdate = {
  id: number
  tpm_limit: number
  tpm_start: number
  rpm_limit: number
  daily_usd_limit: number
  quota_group_id: number
  /** A new egress proxy URL, or '' to remove it; left out, it stays. */
  egress?: string
}

export type QuotaGroupCloudType =
  | 'aws'
  | 'azure'
  | 'gcp'
  | 'anthropic'
  | 'vercel'
  | 'openrouter'

export type QuotaGroupLimit = {
  model: string
  declared_tpm: number
  declared_rpm: number
}

/** One group_stats row: model "*" is the whole group; times are unix seconds. */
export type QuotaGroupStat = {
  model: string
  ep: string
  state: string
  state_reason: string
  state_since: number | null
  cooldown_until: number | null
  cooldown_count: number
  ramp_pct: number
  effective_tpm: number
  last_min_tokens: number
  last_min_requests: number
  last_min_rate_limited: number
  last_min_errors: number
  day_tokens: number
  day_usd: number
  updated_at: number | null
}

export type QuotaGroupUsage = {
  requests_total: number
  rate_limited_total: number
  errors_total: number
  input_tokens_total: number
  output_tokens_total: number
  cache_read_tokens_total: number
  cache_write_tokens_total: number
  usd_total: number
}

/** A quota group as /api/pool/quota_groups answers it (quotaGroupView). */
export type QuotaGroup = {
  id: number
  supplier_id: number
  name: string
  cloud_type: string
  region: string
  aws_api_type: string
  account_label: string
  declared_tpm: number
  declared_tpm_start: number
  declared_rpm: number
  declared_tpd: number
  daily_usd_limit: number
  status: number
  created_at: number
  updated_at: number
  limits: QuotaGroupLimit[]
  /** Keys in the group that are not removed. */
  key_count: number
  key_declared_tpm_sum: number
  stats: QuotaGroupStat[]
  usage: QuotaGroupUsage
}

/** The body of POST and PUT /api/pool/quota_groups; unset fields stay as they are. */
export type QuotaGroupInput = {
  supplier_id?: number
  name: string
  cloud_type?: string
  region?: string
  aws_api_type?: string
  account_label: string
  declared_tpm: number
  declared_tpm_start: number
  declared_rpm: number
  declared_tpd: number
  daily_usd_limit: number
  status: number
  limits: QuotaGroupLimit[]
}

export type QuotaGroupKeysChange = {
  add: number[]
  remove: number[]
}
