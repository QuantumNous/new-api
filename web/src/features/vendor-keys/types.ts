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
export type PoolStatus =
  | 'pending'
  | 'active'
  | 'cooling'
  | 'dead'
  | 'removed'
  | 'standby'

/**
 * A model the gateway paused on a key (key_stats.model_blocks); the backend
 * returns only the ones still in force. Times are unix seconds.
 */
export type KeyModelBlock = {
  model: string
  since: number | null
  until: number
  /** model_legacy or repeated_400. */
  reason: string
  /** Upstream HTTP status. */
  status: number
  /** The upstream's own words. */
  message: string
}

/** One key of the vendor, as `supplierKeyView` returns it. Never the key. */
export type VendorKey = {
  id: number
  name: string
  remark: string
  cloud_type: string
  type: number
  status: number
  models: string
  tag: string | null
  settings: string
  aws_api_type?: string
  /** Azure APIM address; '' for other types and resource-name Azure keys. */
  base_url?: string
  pool_status: PoolStatus | ''
  pool_reason: string
  cooling_until: number | null
  created_at: number
  activated_at: number | null
  tpm_limit: number
  tpm_start: number
  rpm_limit: number
  daily_usd_limit: number
  effective_tpm: number
  tpm_used_last_minute: number
  rpm_used_last_minute: number
  requests_total: number
  rate_limited_total: number
  errors_total: number
  input_tokens_total: number
  output_tokens_total: number
  cache_read_tokens_total: number
  cache_write_tokens_total: number
  usd_total: number
  last_used_at: number | null
  quota_group_id: number
  quota_group_name: string
  pool_region: string
  /** The upstream's words behind the current cooling or dead state. */
  state_detail?: string
  /** The latest failure (key_stats.last_error_*); empty when there was none. */
  last_error_at?: number | null
  last_error_source?: string
  last_error_status?: number
  last_error_message?: string
  last_error_request_id?: string
  model_blocks?: KeyModelBlock[]
  /** The key has an egress proxy of its own. */
  has_egress?: boolean
  /** scheme://host:port of that proxy; the URL itself is never sent. */
  egress_host?: string
}

/** Filters of the key list; an unset field does not filter. */
export type VendorKeysFilters = {
  poolStatus?: PoolStatus
  /** The switch of the key (channel status), not the pool status. */
  enabled?: boolean
  /** Matched against the name and the ID. */
  keyword?: string
}

/** Model names a key may declare, by pool cloud type (aws, azure, ...). */
export type PoolModelsByCloud = Record<string, string[]>

export type VendorKeyPage = {
  items: VendorKey[]
  total: number
  page: number
  page_size: number
}

export type VendorSummary = {
  keys: Partial<Record<PoolStatus, number>>
  capacity_tpm_declared: number
  keys_without_limit: number
  capacity_tpm_current: number
  tpm_used_last_minute: number
  utilization: number
  target_tpm: number
  gap_tpm: number
  need_more_keys: boolean
  last_24h: {
    added: number
    died: number
    avg_alive_seconds: number
  }
}

/** One per-model limit of a quota group; 0 falls back to the group's value. */
export type QuotaGroupLimit = {
  model: string
  declared_tpm: number
  declared_rpm: number
}

/** One group_stats row (controller groupStatView); times are unix seconds. */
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

/** The key_stats of every key of a group, removed keys included. */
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

/** A quota group as controller quotaGroupView returns it. */
export type VendorQuotaGroup = {
  id: number
  name: string
  cloud_type: string
  region: string
  aws_api_type: string
  status?: number
  account_label?: string
  declared_tpm?: number
  declared_tpm_start?: number
  declared_rpm?: number
  declared_tpd?: number
  daily_usd_limit?: number
  limits?: QuotaGroupLimit[]
  key_count?: number
  key_declared_tpm_sum?: number
  stats?: QuotaGroupStat[]
  usage?: QuotaGroupUsage
}

/** What a request may write to a group (controller quotaGroupInput). */
export type VendorQuotaGroupInput = {
  name?: string
  cloud_type?: string
  region?: string
  aws_api_type?: string
  account_label?: string
  declared_tpm?: number
  declared_tpm_start?: number
  declared_rpm?: number
  declared_tpd?: number
  daily_usd_limit?: number
  status?: number
  limits?: QuotaGroupLimit[]
}

export type ApiEnvelope<T> = {
  success: boolean
  message?: string
  data?: T
}

export type KeyRejection = {
  input_index: number
  reason: string
  /**
   * For credential_unavailable: the uploader's own listed key that already
   * holds this credential.
   */
  existing_channel_id?: number
  existing_name?: string
}

export type AddKeysResult = {
  ids?: number[]
  results?: { input_index: number; channel_id: number }[]
  rejected?: KeyRejection[]
  id?: number
}

export type AddKeysMode = 'single' | 'batch'

export type AddKeysChannel = {
  type: number
  key: string
  name: string
  models: string
  remark?: string
  tag?: string
  quota_group_id?: number
  settings?: string
  /** Azure only; omitted for every other type and on edit. */
  base_url?: string
  /** Admin uploads only: the supplier the keys belong to. */
  supplier_id?: number
  /** The egress proxy URL of the keys, optional. */
  egress?: string
  tpm_limit?: number
  tpm_start?: number
  rpm_limit?: number
  daily_usd_limit?: number
}

/** Every field a vendor may change on a listed key; never key or type. */
export type VendorKeyUpdate = {
  id: number
  name: string
  remark: string
  models: string
  tag: string
  tpm_limit: number
  tpm_start: number
  rpm_limit: number
  daily_usd_limit: number
  quota_group_id: number
  /** Only for a key that has a Base URL, and only when it changed. */
  base_url?: string
  /** A new egress proxy URL, or '' to remove it; left out, it stays. */
  egress?: string
}
