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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render } from '@testing-library/react'
import { vi } from 'vitest'

import { api } from '@/lib/api'

import { SupplierUsageLogs, VendorUsageLogs } from '..'
import type { PoolLogScope, PoolRequestLog } from '../types'

// A fake pool request log backend: GET /api/supplier/logs(/stat) for vendors,
// GET /api/pool/logs(/stat) for admins. It filters and pages a dataset the way
// controller/pool_request_logs.go does, so every interaction changes what the
// page shows, not only what it sends.

export const SUPPLIERS = [
  { id: 2, code: 'supplier-a', name: 'A', status: 1 },
  { id: 3, code: 'supplier-b', name: 'B', status: 1 },
]

export const QUOTA_GROUPS = [
  { id: 7, supplier_id: 2, name: 'east-group' },
  { id: 8, supplier_id: 3, name: 'west-group' },
]

export function poolLog(
  id: number,
  overrides: Partial<PoolRequestLog> = {}
): PoolRequestLog {
  return {
    id,
    created_at: 1764720000 + id,
    request_id: `req-${id}`,
    attempt: 1,
    channel_id: 11,
    channel_name: 'aws-a1',
    supplier_id: 2,
    supplier_name: 'A',
    quota_group_id: 7,
    quota_group_name: 'east-group',
    pool: 'pool-main',
    model: 'claude-opus-5',
    upstream_model: 'us.anthropic.claude-opus-5',
    stream: true,
    outcome: 'ok',
    error_type: '',
    upstream_status: 200,
    latency_ms: 3200,
    ttft_ms: 800,
    input_tokens: 1200,
    output_tokens: 345,
    cache_read_tokens: 1000,
    cache_write_tokens: 50,
    list_cost_usd: 0.0123,
    finish_reason: 'end_turn',
    kind: 'request',
    error_source: '',
    error_message: '',
    upstream_request_id: '',
    ...overrides,
  }
}

export function defaultLogs(): PoolRequestLog[] {
  return [
    poolLog(1, { channel_name: 'aws-a1' }),
    poolLog(2, {
      channel_id: 12,
      channel_name: 'aws-a2',
      outcome: 'rate_limited',
      error_type: 'throttled',
      upstream_status: 429,
      stream: false,
      ttft_ms: 0,
      output_tokens: 0,
      list_cost_usd: 0,
      finish_reason: '',
    }),
    poolLog(3, {
      channel_id: 13,
      channel_name: 'gcp-b1',
      supplier_id: 3,
      supplier_name: 'B',
      quota_group_id: 0,
      quota_group_name: '',
      model: 'claude-sonnet-5',
      upstream_model: 'claude-sonnet-5@vertex',
      outcome: 'auth_failed',
      error_type: 'invalid_key',
      upstream_status: 401,
    }),
  ]
}

function matches(log: PoolRequestLog, params: URLSearchParams): boolean {
  const num = (name: string) => Number(params.get(name))
  if (params.has('supplier_id') && log.supplier_id !== num('supplier_id')) {
    return false
  }
  if (params.has('channel_id') && log.channel_id !== num('channel_id')) {
    return false
  }
  if (
    params.has('quota_group_id') &&
    log.quota_group_id !== num('quota_group_id')
  ) {
    return false
  }
  const model = params.get('model_name')
  if (model && log.model !== model && log.upstream_model !== model) {
    return false
  }
  const type = params.get('type')
  if (type === 'success' && log.outcome !== 'ok') return false
  if (type === 'error' && log.outcome === 'ok') return false
  const outcome = params.get('outcome')
  if (outcome && log.outcome !== outcome) return false
  const requestId = params.get('request_id')
  if (requestId && log.request_id !== requestId) return false
  const kind = params.get('kind')
  if (kind && log.kind !== kind) return false
  return true
}

type Server = {
  logs: PoolRequestLog[]
  /** When set, the list route answers this failure instead. */
  listFailure?: string
}

export type Request = { path: string; params: URLSearchParams }

export function setupPage(
  scope: PoolLogScope,
  logs: PoolRequestLog[] = defaultLogs()
) {
  const prefix = scope === 'vendor' ? '/api/supplier/logs' : '/api/pool/logs'
  const server: Server = {
    // Vendors only ever see their own supplier's rows.
    logs: scope === 'vendor' ? logs.filter((l) => l.supplier_id === 2) : logs,
  }
  const requests: Request[] = []
  const get = vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    const [path, query = ''] = url.split('?')
    const params = new URLSearchParams(query)
    requests.push({ path, params })
    if (path === prefix) {
      if (server.listFailure) {
        return { data: { success: false, message: server.listFailure } }
      }
      const matching = server.logs.filter((log) => matches(log, params))
      const page = Number(params.get('p') ?? 1)
      const pageSize = Number(params.get('page_size') ?? 20)
      return {
        data: {
          success: true,
          data: {
            items: matching.slice((page - 1) * pageSize, page * pageSize),
            total: matching.length,
            page,
            page_size: pageSize,
          },
        },
      }
    }
    if (path === `${prefix}/stat`) {
      const matching = server.logs.filter((log) => matches(log, params))
      return {
        data: {
          success: true,
          data: {
            list_cost_usd: matching.reduce((s, l) => s + l.list_cost_usd, 0),
            requests: matching.length,
            rpm: 3,
            tpm: 4567,
          },
        },
      }
    }
    if (path === '/api/supplier/quota_groups' && scope === 'vendor') {
      return {
        data: {
          success: true,
          data: QUOTA_GROUPS.filter((g) => g.supplier_id === 2),
        },
      }
    }
    if (path === '/api/pool/quota_groups' && scope === 'admin') {
      const supplierId = Number(params.get('supplier_id') ?? 0)
      return {
        data: {
          success: true,
          data: QUOTA_GROUPS.filter(
            (g) => !supplierId || g.supplier_id === supplierId
          ),
        },
      }
    }
    if (path === '/api/pool/suppliers' && scope === 'admin') {
      return { data: { success: true, data: SUPPLIERS } }
    }
    throw new Error(`unexpected GET ${url}`)
  })

  renderPoolLogsPage(scope)

  const callsTo = (path: string) =>
    requests.filter((request) => request.path === path)
  return {
    server,
    get,
    requests,
    listRequests: () => callsTo(prefix),
    statRequests: () => callsTo(`${prefix}/stat`),
    lastList: () => callsTo(prefix).at(-1)?.params ?? new URLSearchParams(),
    lastStat: () =>
      callsTo(`${prefix}/stat`).at(-1)?.params ?? new URLSearchParams(),
  }
}

/** Path of each scope's page (routes/_authenticated/*-logs). */
export const PAGE_PATH: Record<PoolLogScope, string> = {
  vendor: '/my-usage-logs',
  admin: '/supplier-logs',
}

/**
 * Renders the page of a scope at its path (the tab lives in the URL), with
 * a fresh query client. `search` is the query string to open with.
 */
export function renderPoolLogsPage(scope: PoolLogScope, search = '') {
  // The router restores scroll on navigation; jsdom has no scrolling.
  vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined)
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const root = createRootRoute()
  const page = createRoute({
    getParentRoute: () => root,
    path: PAGE_PATH[scope],
    component: scope === 'vendor' ? VendorUsageLogs : SupplierUsageLogs,
    validateSearch: (value: Record<string, unknown>) => value,
  })
  const router = createRouter({
    routeTree: root.addChildren([page]),
    history: createMemoryHistory({
      initialEntries: [`${PAGE_PATH[scope]}${search}`],
    }),
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return router
}
