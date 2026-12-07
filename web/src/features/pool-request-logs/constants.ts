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
import type { StatusVariant } from '@/components/status-badge'

import type { PoolLogFilters, PoolLogScope, PoolLogTypeFilter } from './types'

/** Route prefix of each scope (controller of the pool request logs API). */
export const POOL_LOG_API_PREFIX: Record<PoolLogScope, string> = {
  vendor: '/api/supplier/logs',
  admin: '/api/pool/logs',
}

/** The backend caps page_size at 100. */
export const POOL_LOG_MAX_PAGE_SIZE = 100

export const POOL_LOG_OUTCOME_OK = 'ok'

type OutcomeConfig = { labelKey: string; variant: StatusVariant }

/**
 * Outcomes the gateway writes (pool.Outcome). An outcome missing here is
 * shown as written, in neutral.
 */
export const POOL_LOG_OUTCOMES: Record<string, OutcomeConfig> = {
  ok: { labelKey: 'Consumption', variant: 'green' },
  rate_limited: { labelKey: 'Rate limited', variant: 'orange' },
  auth_failed: { labelKey: 'Auth failed', variant: 'red' },
  billing: { labelKey: 'Unpaid', variant: 'red' },
  upstream: { labelKey: 'Upstream error', variant: 'red' },
  client_error: { labelKey: 'Request error', variant: 'amber' },
  banned: { labelKey: 'Banned', variant: 'red' },
  model_unavailable: { labelKey: 'Model unavailable', variant: 'purple' },
  daily_limit: { labelKey: 'Daily limit used up', variant: 'orange' },
  model_legacy: { labelKey: 'Model retired', variant: 'purple' },
}

export function getOutcomeConfig(outcome: string): {
  labelKey: string | null
  variant: StatusVariant
} {
  const config = POOL_LOG_OUTCOMES[outcome]
  if (config) return config
  return { labelKey: null, variant: 'neutral' }
}

/** Options of the type filter, in menu order (labels are i18n keys). */
export const POOL_LOG_TYPE_OPTIONS: {
  value: PoolLogTypeFilter
  labelKey: string
}[] = [
  { value: 'all', labelKey: 'All Types' },
  { value: 'success', labelKey: 'Success' },
  { value: 'error', labelKey: 'Error' },
  ...Object.entries(POOL_LOG_OUTCOMES)
    .filter(([outcome]) => outcome !== POOL_LOG_OUTCOME_OK)
    .map(([outcome, config]) => ({
      value: `outcome:${outcome}` as PoolLogTypeFilter,
      labelKey: config.labelKey,
    })),
]

export const POOL_LOG_KIND_ADMIT = 'admit'

/** Options of the kind filter, in menu order (labels are i18n keys). */
export const POOL_LOG_KIND_OPTIONS: {
  value: PoolLogFilters['kind']
  labelKey: string
}[] = [
  { value: '', labelKey: 'Requests and admission tests' },
  { value: 'request', labelKey: 'Requests only' },
  { value: 'admit', labelKey: 'Admission tests only' },
]

/** Quota group filter value of keys that were in no group. */
export const POOL_LOG_NO_QUOTA_GROUP = '0'

export function emptyPoolLogFilters(range: {
  start: Date
  end: Date
}): PoolLogFilters {
  return {
    startTime: range.start,
    endTime: range.end,
    channelId: '',
    modelName: '',
    quotaGroupId: '',
    type: 'all',
    kind: '',
    requestId: '',
    supplierId: '',
  }
}
