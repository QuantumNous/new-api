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
import { formatCompactNumber, formatNumber } from '@/lib/format'

import type {
  DashboardFilters,
  QuotaDataItem,
  UsageRange,
  UsageTotals,
} from '../types'

export function emptyUsage(): UsageTotals {
  return {
    quota: 0,
    requests: 0,
    tokens: 0,
    cacheRead: 0,
    cacheWrite: 0,
    inputTokens: 0,
    rateReadTokens: 0,
  }
}

function numeric(value: number | undefined): number {
  const n = Number(value)
  return Number.isFinite(n) ? n : 0
}

// Cache counters are reported separately and can overlap prompt tokens.
export function usageValues(
  row: Omit<QuotaDataItem, 'created_at'>
): UsageTotals {
  const input = numeric(row.input_tokens)
  const read = row.cache_rate_read_tokens
  const measured =
    input > 0 && typeof read === 'number' && read >= 0 && read <= input
  return {
    quota: numeric(row.quota),
    requests: numeric(row.count),
    tokens: numeric(row.token_used),
    cacheRead: Math.max(0, numeric(row.cache_read_tokens)),
    cacheWrite: Math.max(0, numeric(row.cache_creation_tokens)),
    inputTokens: measured ? input : 0,
    rateReadTokens: measured ? read : 0,
  }
}

export function addUsage(total: UsageTotals, values: UsageTotals): void {
  total.quota += values.quota
  total.requests += values.requests
  total.tokens += values.tokens
  total.cacheRead += values.cacheRead
  total.cacheWrite += values.cacheWrite
  total.inputTokens += values.inputTokens
  total.rateReadTokens += values.rateReadTokens
}

// Only abbreviate aggregate counts. Rates, table cells and tooltips stay precise.
export function formatUsageCount(
  value: number,
  locale?: Intl.LocalesArgument
): string {
  return value >= 10_000
    ? formatCompactNumber(value, locale)
    : formatNumber(value, locale)
}

export function cacheRate(totals: UsageTotals): number | null {
  if (totals.inputTokens <= 0) return null
  return (totals.rateReadTokens / totals.inputTokens) * 100
}

export function formatCacheRate(
  rate: number | null,
  locale?: Intl.LocalesArgument
): string {
  if (rate == null || !Number.isFinite(rate)) return '—'
  if (rate > 0 && rate < 0.01) return `<${formatNumber(0.01, locale)}%`
  if (rate > 99.99 && rate < 100) return `>${formatNumber(99.99, locale)}%`
  return `${formatNumber(rate, locale)}%`
}

// quota_data timestamps are the start of an hour, including the current
// partial hour. A rolling day contains exactly 24 such buckets.
export function dashboardTimeRange(
  days: number,
  filters?: DashboardFilters
): UsageRange {
  const end = Math.floor(
    (filters?.end_timestamp?.getTime() ?? Date.now()) / 1000
  )
  const firstHour = filters?.start_timestamp
    ? Math.floor(filters.start_timestamp.getTime() / 3600000)
    : Math.floor(end / 3600) - days * 24 + 1
  return { start_timestamp: firstHour * 3600, end_timestamp: end }
}
