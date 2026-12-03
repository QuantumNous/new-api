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
// Pool usage stats: hourly sums of pool_request_logs (table
// pool_usage_hourly), read through GET /api/supplier/usage for vendors and
// GET /api/pool/usage for admins. Amounts are list prices, not charges.

import type { PoolLogScope } from '@/features/pool-request-logs/types'

export type UsageScope = PoolLogScope

export type UsageGranularity = 'day' | 'hour'

/** Where a row's figures come from. */
export type UsageSource = 'log' | 'backfill' | 'mixed' | 'none'

export type UsageNumbers = {
  requests: number
  success: number
  rate_limited: number
  errors: number
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  cache_write_tokens: number
  list_cost_usd: number
}

/** One key and one period (dim=key, the only dimension the page shows). */
export type UsageRow = UsageNumbers & {
  /** Unix seconds; the period is [period_start, period_end). */
  period_start: number
  period_end: number
  channel_id: number
  channel_name: string
  quota_group_id: number
  quota_group_name: string
  cloud_type: string
  region: string
  source: UsageSource
  /** The period has not ended yet; its figures still grow. */
  in_progress: boolean
}

/** Figures of one key over the whole range. */
export type UsageGroupTotal = UsageNumbers & { channel_id: number }

export type UsageTotals = UsageNumbers & { success_rate?: number }

export type UsageHealth = {
  /** Seconds since the hourly job last finished; null before its first run. */
  lag_seconds: number | null
  /** (hour, key) pairs in range with tokens but a zero amount. */
  zero_cost_hours: number
}

export type UsagePage = {
  items: UsageRow[]
  total: number
  page: number
  page_size: number
  group_totals: UsageGroupTotal[]
  totals: UsageTotals
  /** Unix seconds the hourly job last finished, null before its first run. */
  updated_at: number | null
  /** Admin routes only. */
  supplier_name?: string
  health?: UsageHealth
}

/** The query the page sends (filters that are applied). */
export type UsageQuery = {
  /** Unix seconds on the hour, [start, end). */
  start: number
  end: number
  granularity: UsageGranularity
  /** Empty for every key. */
  channelIds: number[]
  /** Admin only; '' for every supplier. */
  supplierId: string
}

export type UsageKeyOption = { id: number; name: string }

/**
 * A row of the stats table opened in the Details tab: the key and period to
 * filter by, and whether the row came from backfilled metrics.
 */
export type UsageDetailJump = {
  channelId: number
  channelName: string
  start: number
  end: number
  periodLabel: string
  source: UsageSource
}
