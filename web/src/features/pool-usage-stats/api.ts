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

import { listSupplierKeys } from '@/features/supplier-keys/api'
import { MAX_PAGE_SIZE } from '@/features/supplier-keys/constants'
import { listVendorKeys } from '@/features/vendor-keys/api'
import type { ApiEnvelope } from '@/features/vendor-keys/types'
import { api } from '@/lib/api'
import { createServerError } from '@/lib/server-error-message'

import { USAGE_TZ } from './lib/beijing-time'
import type { UsageKeyOption, UsagePage, UsageQuery, UsageScope } from './types'

/** GET /api/supplier/usage(/export) for vendors, /api/pool/usage for admins. */
export const USAGE_API_PREFIX: Record<UsageScope, string> = {
  vendor: '/api/supplier/usage',
  admin: '/api/pool/usage',
}

export const USAGE_PAGE_SIZE = 50

/**
 * Refusals the backend words as `<code>: detail`, shown as a sentence the
 * user can act on; other failures keep the server message.
 */
const KNOWN_REFUSALS: [prefix: string, messageKey: string][] = [
  [
    'invalid_time_range',
    'The time range is out of bounds: hourly stats cover at most 31 days and daily stats at most 366 days.',
  ],
  ['invalid_parameter', 'A filter value is not valid.'],
]

function refusalError(response: { message?: string }, fallback: string) {
  const message = response.message ?? ''
  const known = KNOWN_REFUSALS.find(([prefix]) => message.startsWith(prefix))
  if (known) return new Error(t(known[1]), { cause: response })
  return createServerError(response, fallback)
}

/** Query string shared by the list and export routes. */
export function usageSearchParams(
  scope: UsageScope,
  query: UsageQuery
): URLSearchParams {
  const params = new URLSearchParams({
    start_timestamp: String(query.start),
    end_timestamp: String(query.end),
    granularity: query.granularity,
    tz: USAGE_TZ,
  })
  if (query.channelIds.length > 0) {
    params.set('channel_ids', query.channelIds.join(','))
  }
  if (scope === 'admin' && query.supplierId) {
    params.set('supplier_id', query.supplierId)
  }
  return params
}

const EMPTY_NUMBERS = {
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

export async function getPoolUsage(
  scope: UsageScope,
  query: UsageQuery,
  options: { page: number }
): Promise<UsagePage> {
  const params = usageSearchParams(scope, query)
  params.set('p', String(options.page))
  params.set('page_size', String(USAGE_PAGE_SIZE))
  const res = await api.get<ApiEnvelope<UsagePage>>(
    `${USAGE_API_PREFIX[scope]}?${params.toString()}`
  )
  if (!res.data.success) {
    throw refusalError(res.data, t('Failed to load usage stats'))
  }
  const data = res.data.data
  return {
    items: data?.items ?? [],
    total: data?.total ?? 0,
    page: data?.page ?? options.page,
    page_size: data?.page_size ?? USAGE_PAGE_SIZE,
    group_totals: data?.group_totals ?? [],
    totals: { ...EMPTY_NUMBERS, ...data?.totals },
    updated_at: data?.updated_at ?? null,
    supplier_name: data?.supplier_name,
    health: data?.health,
  }
}

/**
 * File name of a download: RFC 5987 `filename*=UTF-8''…` first (Chinese
 * names), then a plain `filename="…"`.
 */
export function attachmentFileName(header: string | undefined): string | null {
  if (!header) return null
  const extended = /filename\*\s*=\s*([^']*)'[^']*'([^;]+)/i.exec(header)
  if (extended) {
    try {
      return decodeURIComponent(extended[2].trim().replaceAll(/^"|"$/g, ''))
    } catch {
      // Fall through to the plain name.
    }
  }
  const plain = /filename\s*=\s*"?([^";]+)"?/i.exec(header)
  return plain ? plain[1].trim() : null
}

async function blobText(blob: Blob): Promise<string> {
  if (typeof blob.text === 'function') return blob.text()
  return new Response(blob).text()
}

/**
 * Downloads the CSV of the query (all rows, no paging) under the server's
 * file name. Resolves with that name.
 */
export async function exportPoolUsage(
  scope: UsageScope,
  query: UsageQuery,
  fallbackName: string
): Promise<string> {
  const params = usageSearchParams(scope, query)
  const res = await api.get<Blob>(
    `${USAGE_API_PREFIX[scope]}/export?${params.toString()}`,
    { responseType: 'blob', disableDuplicate: true }
  )
  const blob = res.data
  const headers = (res.headers ?? {}) as Record<string, string | undefined>
  const contentType = String(headers['content-type'] ?? blob.type ?? '')
  if (contentType.includes('application/json')) {
    // A refusal comes back as the usual JSON envelope.
    let body: { success?: boolean; message?: string } = {}
    try {
      body = JSON.parse(await blobText(blob))
    } catch {
      // Not JSON after all; report the generic failure below.
    }
    throw refusalError(body, t('Export failed'))
  }
  const name =
    attachmentFileName(headers['content-disposition']) ?? fallbackName
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = name
  document.body.appendChild(link)
  link.click()
  link.remove()
  setTimeout(() => URL.revokeObjectURL(url), 5000)
  return name
}

/** Every key the vendor owns, retired ones included (they have history). */
async function listAllVendorKeys(): Promise<UsageKeyOption[]> {
  const keys: UsageKeyOption[] = []
  for (let page = 1; ; page++) {
    const data = await listVendorKeys(page, MAX_PAGE_SIZE)
    keys.push(...data.items.map((key) => ({ id: key.id, name: key.name })))
    if (data.items.length < MAX_PAGE_SIZE || keys.length >= data.total) break
  }
  return keys
}

/** Every key of one supplier (or all suppliers), retired ones included. */
async function listAllPoolKeys(supplierId: string): Promise<UsageKeyOption[]> {
  const keys: UsageKeyOption[] = []
  const filters = {
    supplierId: Number(supplierId) || undefined,
    includeRemoved: true,
    keyword: '',
  }
  for (let page = 1; ; page++) {
    const data = await listSupplierKeys(filters, page, MAX_PAGE_SIZE)
    keys.push(...data.items.map((key) => ({ id: key.id, name: key.name })))
    if (data.items.length < MAX_PAGE_SIZE || keys.length >= data.total) break
  }
  return keys
}

/** Keys offered by the Key picker, ordered by ID. */
export async function listUsageKeys(
  scope: UsageScope,
  supplierId: string
): Promise<UsageKeyOption[]> {
  const keys =
    scope === 'vendor'
      ? await listAllVendorKeys()
      : await listAllPoolKeys(supplierId)
  return [...keys].sort((a, b) => a.id - b.id)
}
