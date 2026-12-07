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
import { t } from 'i18next'

import type { ApiEnvelope } from '@/features/vendor-keys/types'
import { api } from '@/lib/api'
import { createServerError } from '@/lib/server-error-message'

import { POOL_LOG_API_PREFIX } from './constants'
import type {
  PoolLogFilters,
  PoolLogScope,
  PoolRequestLogStat,
  PoolRequestLogsPage,
} from './types'

// GET /api/supplier/logs(/stat) for vendors (scoped to their supplier by the
// backend) and GET /api/pool/logs(/stat) for admins. Same query parameters.

/**
 * Refusals the backend words as `<code>: detail`, shown as a sentence the
 * user can act on; other failures keep the server message.
 */
const KNOWN_REFUSALS: [prefix: string, messageKey: string][] = [
  [
    'invalid_time_range',
    'The time range can span at most 31 days and must start before it ends.',
  ],
  ['invalid_parameter', 'A filter value is not valid.'],
]

function unwrap<T>(response: ApiEnvelope<T>, fallback: string): T {
  if (response.success) return response.data as T
  const message = response.message ?? ''
  const known = KNOWN_REFUSALS.find(([prefix]) => message.startsWith(prefix))
  if (known) throw new Error(t(known[1]), { cause: response })
  throw createServerError(response, fallback)
}

function toUnixSeconds(date: Date | undefined): number | undefined {
  if (!date) return undefined
  const time = date.getTime()
  return Number.isNaN(time) ? undefined : Math.floor(time / 1000)
}

/** Query string shared by the list and stat routes; unset filters are left out. */
export function poolLogSearchParams(
  scope: PoolLogScope,
  filters: PoolLogFilters,
  page: number,
  pageSize: number
): URLSearchParams {
  const params = new URLSearchParams({
    p: String(page),
    page_size: String(pageSize),
  })
  const start = toUnixSeconds(filters.startTime)
  const end = toUnixSeconds(filters.endTime)
  if (start !== undefined) params.set('start_timestamp', String(start))
  if (end !== undefined) params.set('end_timestamp', String(end))
  const channelId = filters.channelId.trim()
  if (channelId) params.set('channel_id', channelId)
  const modelName = filters.modelName.trim()
  if (modelName) params.set('model_name', modelName)
  if (filters.quotaGroupId !== '') {
    params.set('quota_group_id', filters.quotaGroupId)
  }
  if (filters.type.startsWith('outcome:')) {
    params.set('outcome', filters.type.slice('outcome:'.length))
  } else if (filters.type !== 'all') {
    params.set('type', filters.type)
  }
  if (filters.kind) params.set('kind', filters.kind)
  const requestId = filters.requestId.trim()
  if (requestId) params.set('request_id', requestId)
  if (scope === 'admin' && filters.supplierId) {
    params.set('supplier_id', filters.supplierId)
  }
  return params
}

export async function listPoolRequestLogs(
  scope: PoolLogScope,
  filters: PoolLogFilters,
  page: number,
  pageSize: number,
  fallbackError: string
): Promise<PoolRequestLogsPage> {
  const params = poolLogSearchParams(scope, filters, page, pageSize)
  const res = await api.get<ApiEnvelope<PoolRequestLogsPage>>(
    `${POOL_LOG_API_PREFIX[scope]}?${params.toString()}`
  )
  const data = unwrap(res.data, fallbackError)
  return {
    items: data?.items ?? [],
    total: data?.total ?? 0,
    page: data?.page ?? page,
    page_size: data?.page_size ?? pageSize,
  }
}

export async function getPoolRequestLogStat(
  scope: PoolLogScope,
  filters: PoolLogFilters
): Promise<PoolRequestLogStat> {
  const params = poolLogSearchParams(scope, filters, 1, 1)
  params.delete('p')
  params.delete('page_size')
  const res = await api.get<ApiEnvelope<PoolRequestLogStat>>(
    `${POOL_LOG_API_PREFIX[scope]}/stat?${params.toString()}`
  )
  const data = unwrap(res.data, '')
  return {
    list_cost_usd: data?.list_cost_usd ?? 0,
    requests: data?.requests ?? 0,
    rpm: data?.rpm ?? 0,
    tpm: data?.tpm ?? 0,
  }
}
