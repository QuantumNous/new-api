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
// Pool request logs: one row per attempt the gateway made on a pool key
// (table pool_request_logs, written by the gateway, read only by New API).
// Not the billing `logs` table; costs are list prices, not charges.

/** Which side of the console the page serves. */
export type PoolLogScope = 'vendor' | 'admin'

export type PoolRequestLog = {
  id: number
  /** Unix seconds when the attempt started. */
  created_at: number
  request_id: string
  attempt: number
  channel_id: number
  channel_name: string
  supplier_id: number
  /** Admin routes only. */
  supplier_name?: string
  /** 0 when the key was in no quota group. */
  quota_group_id: number
  quota_group_name: string
  pool: string
  model: string
  upstream_model: string
  stream: boolean
  outcome: string
  error_type: string
  /** 0 when the gateway got no HTTP status. */
  upstream_status: number
  latency_ms: number
  /** Streaming first-token time; 0 for non-streaming. */
  ttft_ms: number
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  cache_write_tokens: number
  list_cost_usd: number
  finish_reason: string
  /** request: real traffic; admit: one admission test of the key. */
  kind: PoolLogKind
  /** Where a failure came from (upstream, stream, timeout, canceled, network); '' on success. */
  error_source: string
  /** The upstream's own words, or what the service layer did; '' on success. */
  error_message: string
  /** The upstream's request ID from its response, '' when it gave none. */
  upstream_request_id: string
}

/** The kind of an attempt; an unknown value from a newer backend is kept as is. */
export type PoolLogKind = 'request' | 'admit' | (string & {})

export type PoolRequestLogsPage = {
  items: PoolRequestLog[]
  total: number
  page: number
  page_size: number
}

export type PoolRequestLogStat = {
  list_cost_usd: number
  requests: number
  rpm: number
  tpm: number
}

/**
 * The type filter: all, success (outcome ok), error (any other outcome), or
 * one exact outcome written as `outcome:<value>`.
 */
export type PoolLogTypeFilter =
  | 'all'
  | 'success'
  | 'error'
  | `outcome:${string}`

export type PoolLogFilters = {
  startTime?: Date
  endTime?: Date
  channelId: string
  modelName: string
  /** '' for every group, '0' for keys in no group, else the group id. */
  quotaGroupId: string
  type: PoolLogTypeFilter
  /** '' for both, or only requests or only admission tests. */
  kind: '' | 'request' | 'admit'
  requestId: string
  /** Admin only; '' for every supplier. */
  supplierId: string
}

export type PoolLogOption = { value: string; label: string }
