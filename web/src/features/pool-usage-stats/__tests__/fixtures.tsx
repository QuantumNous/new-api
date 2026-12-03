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
import { screen, waitFor } from '@testing-library/react'
import { expect, vi } from 'vitest'

import {
  renderPoolLogsPage,
  SUPPLIERS,
} from '@/features/pool-request-logs/__tests__/fixtures'
import { api } from '@/lib/api'

import type {
  UsageGroupTotal,
  UsageNumbers,
  UsagePage,
  UsageRow,
  UsageScope,
} from '../types'

// A fake usage backend (contract: docs pool_usage_hourly, section 3):
// GET /api/supplier/usage(/export) for vendors, /api/pool/usage(/export) for
// admins, plus the key, supplier and request log routes the page reads.

/** Unix second of a Beijing (UTC+8) wall-clock time. */
export function bj(
  year: number,
  month: number,
  day: number,
  hour = 0,
  minute = 0
): number {
  return Date.UTC(year, month - 1, day, hour - 8, minute) / 1000
}

/** 2026-12-03 14:35 Beijing time, the "now" of most tests. */
export const NOW_MS = bj(2026, 12, 3, 14, 35) * 1000

export const KEYS = [
  { id: 2, name: 'cw-bedrock-use1-a', supplier_id: 2 },
  { id: 3, name: 'cw-bedrock-use1-b', supplier_id: 2 },
  { id: 5, name: 'cw-azure-east', supplier_id: 2 },
  { id: 9, name: 'b-vertex-1', supplier_id: 3 },
]

const ZERO: UsageNumbers = {
  requests: 0,
  success: 0,
  rate_limited: 0,
  errors: 0,
  input_tokens: 0,
  output_tokens: 0,
  cache_read_tokens: 0,
  cache_write_tokens: 0,
  list_cost_usd: 0,
}

export function usageRow(
  channelId: number,
  start: number,
  end: number,
  overrides: Partial<UsageRow> = {}
): UsageRow {
  const key = KEYS.find((item) => item.id === channelId)
  return {
    ...ZERO,
    period_start: start,
    period_end: end,
    channel_id: channelId,
    channel_name: key?.name ?? `key-${channelId}`,
    quota_group_id: channelId === 5 ? 0 : 7,
    quota_group_name: channelId === 5 ? '' : 'use1-pool-a',
    cloud_type: channelId === 5 ? 'azure' : 'aws',
    region: channelId === 5 ? 'eastus2' : 'us-east-1',
    source: 'log',
    in_progress: false,
    requests: 100,
    success: 98,
    rate_limited: 1,
    errors: 1,
    input_tokens: 1000,
    output_tokens: 500,
    cache_read_tokens: 2000,
    cache_write_tokens: 300,
    list_cost_usd: 1.5,
    ...overrides,
  }
}

function sum(rows: UsageNumbers[]): UsageNumbers {
  const total = { ...ZERO }
  for (const row of rows) {
    for (const field of Object.keys(ZERO) as (keyof UsageNumbers)[]) {
      total[field] += row[field]
    }
  }
  return total
}

/** One row per key for 12-02 (yesterday), the default answer. */
export function yesterdayRows(): UsageRow[] {
  return [
    usageRow(2, bj(2026, 12, 2), bj(2026, 12, 3), {
      requests: 1023,
      success: 995,
      list_cost_usd: 26.39,
    }),
    usageRow(3, bj(2026, 12, 2), bj(2026, 12, 3), {
      requests: 777,
      success: 767,
      list_cost_usd: 20.66,
    }),
    usageRow(9, bj(2026, 12, 2), bj(2026, 12, 3), {
      requests: 50,
      success: 50,
      list_cost_usd: 2,
    }),
  ]
}

export type UsageServer = {
  /** Every row the backend knows; filtered by key, range and supplier. */
  rows: UsageRow[]
  /** Replaces the computed answer (for figures that must come from the API). */
  answer?: (params: URLSearchParams) => Partial<UsagePage>
  /** The list route answers `{success: false, message}`. */
  failure?: string
  updatedAt: number | null
  health?: UsagePage['health']
  exportName: string
  exportFailure?: string
}

export type Request = { path: string; params: URLSearchParams }

function matching(
  server: UsageServer,
  scope: UsageScope,
  params: URLSearchParams
): UsageRow[] {
  const start = Number(params.get('start_timestamp'))
  const end = Number(params.get('end_timestamp'))
  const ids = (params.get('channel_ids') ?? '')
    .split(',')
    .filter(Boolean)
    .map(Number)
  const supplier =
    scope === 'vendor' ? 2 : Number(params.get('supplier_id') ?? 0)
  return server.rows.filter((row) => {
    const key = KEYS.find((item) => item.id === row.channel_id)
    if (supplier && key?.supplier_id !== supplier) return false
    if (ids.length > 0 && !ids.includes(row.channel_id)) return false
    return row.period_start >= start && row.period_end <= end
  })
}

function listAnswer(
  server: UsageServer,
  scope: UsageScope,
  params: URLSearchParams
): UsagePage {
  const rows = matching(server, scope, params).sort(
    (a, b) => a.channel_id - b.channel_id || a.period_start - b.period_start
  )
  const page = Number(params.get('p') ?? 1)
  const pageSize = Number(params.get('page_size') ?? 50)
  const ids = [...new Set(rows.map((row) => row.channel_id))]
  const groupTotals: UsageGroupTotal[] = ids.map((id) => ({
    channel_id: id,
    ...sum(rows.filter((row) => row.channel_id === id)),
  }))
  return {
    items: rows.slice((page - 1) * pageSize, page * pageSize),
    total: rows.length,
    page,
    page_size: pageSize,
    group_totals: groupTotals,
    totals: sum(rows),
    updated_at: server.updatedAt,
    ...(scope === 'admin'
      ? {
          supplier_name: '',
          health: server.health ?? { lag_seconds: 60, zero_cost_hours: 0 },
        }
      : {}),
    ...server.answer?.(params),
  }
}

/**
 * Mocks every GET of the page and renders it at `search` (default: the
 * Usage stats tab). Returns the recorded requests and the fake server.
 */
export function setupUsagePage(
  scope: UsageScope,
  options: { rows?: UsageRow[]; search?: string } = {}
) {
  const prefix = scope === 'vendor' ? '/api/supplier/usage' : '/api/pool/usage'
  const logPrefix = scope === 'vendor' ? '/api/supplier/logs' : '/api/pool/logs'
  const server: UsageServer = {
    rows: options.rows ?? yesterdayRows(),
    updatedAt: bj(2026, 12, 3, 14, 30),
    exportName: '',
  }
  const requests: Request[] = []
  const get = vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    const [path, query = ''] = url.split('?')
    const params = new URLSearchParams(query)
    requests.push({ path, params })
    if (path === prefix) {
      if (server.failure) {
        return { data: { success: false, message: server.failure } }
      }
      return {
        data: { success: true, data: listAnswer(server, scope, params) },
      }
    }
    if (path === `${prefix}/export`) {
      if (server.exportFailure) {
        const body = JSON.stringify({
          success: false,
          message: server.exportFailure,
        })
        return {
          data: new Blob([body], { type: 'application/json' }),
          headers: { 'content-type': 'application/json; charset=utf-8' },
        }
      }
      return {
        data: new Blob(['\ufeff时段开始(北京时间)\r\n'], { type: 'text/csv' }),
        headers: {
          'content-type': 'text/csv; charset=utf-8',
          'content-disposition': `attachment; filename="export.csv"; filename*=UTF-8''${encodeURIComponent(server.exportName)}`,
        },
      }
    }
    if (path === '/api/channel/' && scope === 'vendor') {
      const items = KEYS.filter((key) => key.supplier_id === 2)
      return {
        data: {
          success: true,
          data: { items, total: items.length, page: 1, page_size: 100 },
        },
      }
    }
    if (path === '/api/pool/keys' && scope === 'admin') {
      const supplier = Number(params.get('supplier_id') ?? 0)
      const items = KEYS.filter(
        (key) => !supplier || key.supplier_id === supplier
      )
      return {
        data: {
          success: true,
          data: { items, total: items.length, page: 1, page_size: 100 },
        },
      }
    }
    if (path === '/api/pool/suppliers' && scope === 'admin') {
      return { data: { success: true, data: SUPPLIERS } }
    }
    if (path === logPrefix) {
      return {
        data: {
          success: true,
          data: { items: [], total: 0, page: 1, page_size: 100 },
        },
      }
    }
    if (path === `${logPrefix}/stat`) {
      return {
        data: {
          success: true,
          data: { list_cost_usd: 0, requests: 0, rpm: 0, tpm: 0 },
        },
      }
    }
    if (
      path === '/api/supplier/quota_groups' ||
      path === '/api/pool/quota_groups'
    ) {
      return { data: { success: true, data: [] } }
    }
    throw new Error(`unexpected GET ${url}`)
  })

  const router = renderPoolLogsPage(scope, options.search ?? '?tab=stats')
  const callsTo = (path: string) =>
    requests.filter((request) => request.path === path)
  return {
    server,
    get,
    router,
    requests,
    usageRequests: () => callsTo(prefix),
    lastUsage: () => callsTo(prefix).at(-1)?.params ?? new URLSearchParams(),
    exportRequests: () => callsTo(`${prefix}/export`),
    logRequests: () => callsTo(logPrefix),
    keyRequests: () =>
      callsTo(scope === 'vendor' ? '/api/channel/' : '/api/pool/keys'),
  }
}

/** Waits until the table shows the answer (a total row or the empty text). */
export async function waitForTable() {
  await waitFor(() =>
    expect(
      screen.queryByTestId('usage-total-row') ??
        screen.queryByText('No usage for the selected time and filters')
    ).not.toBeNull()
  )
}

/** start/end of a request as Beijing wall-clock pairs, for readable asserts. */
export function rangeOf(params: URLSearchParams): [number, number] {
  return [
    Number(params.get('start_timestamp')),
    Number(params.get('end_timestamp')),
  ]
}
