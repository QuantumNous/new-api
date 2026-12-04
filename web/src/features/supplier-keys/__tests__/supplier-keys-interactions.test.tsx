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
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

import { vendorKey } from '@/features/vendor-keys/__tests__/fixtures'
import { POOL_STATUS_CONFIG } from '@/features/vendor-keys/constants'
import type { PoolStatus } from '@/features/vendor-keys/types'
import { api } from '@/lib/api'

import { SupplierKeys } from '../index'
import type {
  SupplierKey,
  SupplierKeysPage,
  SupplierKeysSupplierSummary,
} from '../types'

// The whole page against a fake GET /api/pool/keys that filters and pages a
// key list the way the backend does, so every interaction changes what the
// page shows, not only what it sends.

const SUPPLIERS = [
  { id: 2, code: 'supplier-a', name: 'A', status: 1 },
  { id: 3, code: 'supplier-b', name: 'B', status: 1 },
]

function key(
  id: number,
  name: string,
  supplierId: number,
  overrides: Partial<SupplierKey> = {}
): SupplierKey {
  const supplier = SUPPLIERS.find((item) => item.id === supplierId)
  return {
    ...vendorKey({ id, name }),
    supplier_id: supplierId,
    supplier_code: supplier?.code ?? '',
    supplier_name: supplier?.name ?? '',
    ...overrides,
  }
}

function defaultKeys(): SupplierKey[] {
  return [
    key(11, 'aws-a1', 2, { pool_status: 'active', usd_total: 1.5 }),
    key(12, 'aws-a2', 2, { pool_status: 'cooling', usd_total: 0.25 }),
    key(13, 'gcp-b1', 3, { pool_status: 'active', usd_total: 2 }),
    key(14, 'gone-b2', 3, { pool_status: 'removed', status: 2 }),
  ]
}

function countByStatus(keys: SupplierKey[]) {
  const counts = Object.fromEntries(
    (Object.keys(POOL_STATUS_CONFIG) as PoolStatus[]).map((s) => [s, 0])
  ) as Record<PoolStatus, number>
  for (const item of keys) counts[item.pool_status || 'pending'] += 1
  return counts
}

function fakeKeysResponse(
  dataset: SupplierKey[],
  params: URLSearchParams
): SupplierKeysPage {
  const supplierId = Number(params.get('supplier_id') ?? 0)
  const poolStatus = params.get('pool_status') ?? ''
  const includeRemoved =
    params.get('include_removed') === 'true' || poolStatus === 'removed'
  const keyword = params.get('keyword') ?? ''
  const matching = dataset.filter(
    (item) =>
      (!supplierId || item.supplier_id === supplierId) &&
      (!poolStatus || item.pool_status === poolStatus) &&
      (includeRemoved || item.pool_status !== 'removed') &&
      (!keyword || item.name.includes(keyword) || String(item.id) === keyword)
  )
  const page = Number(params.get('p') ?? 1)
  const pageSize = Number(params.get('page_size') ?? 50)
  const suppliers: SupplierKeysSupplierSummary[] = SUPPLIERS.map((s) => {
    const own = matching.filter((item) => item.supplier_id === s.id)
    return {
      supplier_id: s.id,
      supplier_code: s.code,
      supplier_name: s.name,
      keys_total: own.length,
      usd_total: own.reduce((sum, item) => sum + item.usd_total, 0),
      pool_status_counts: countByStatus(own),
    }
  }).filter((s) => s.keys_total > 0)
  return {
    items: matching.slice((page - 1) * pageSize, page * pageSize),
    total: matching.length,
    page,
    page_size: pageSize,
    summary: {
      keys_total: matching.length,
      usd_total: matching.reduce((sum, item) => sum + item.usd_total, 0),
      pool_status_counts: countByStatus(matching),
      suppliers,
    },
  }
}

type KeysRequest = { params: URLSearchParams; at: number }

function setup(initialKeys: SupplierKey[] = defaultKeys()) {
  const server = { keys: initialKeys }
  const requests: KeysRequest[] = []
  vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url === '/api/pool/suppliers') {
      return { data: { success: true, data: SUPPLIERS } }
    }
    if (url.startsWith('/api/pool/keys?')) {
      const params = new URLSearchParams(url.split('?')[1])
      requests.push({ params, at: Date.now() })
      return {
        data: { success: true, data: fakeKeysResponse(server.keys, params) },
      }
    }
    throw new Error(`unexpected GET ${url}`)
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <SupplierKeys />
    </QueryClientProvider>
  )
  return {
    server,
    requests,
    lastRequest: () => requests.at(-1)?.params ?? new URLSearchParams(),
    user: userEvent.setup(),
  }
}

/** Names of the keys in the key table, in order. */
function listedKeyNames(): string[] {
  const table = screen
    .getAllByRole('table')
    .find((item) =>
      within(item).queryByRole('columnheader', { name: 'Pool Status' })
        ? within(item).queryByRole('columnheader', {
            name: 'Tokens (in / out)',
          })
        : false
    )
  if (!table) throw new Error('no key table')
  return within(table)
    .getAllByRole('row')
    .slice(1)
    .map((row) => row.querySelector('td:nth-child(2) .font-medium'))
    .filter((cell): cell is Element => cell !== null)
    .map((cell) => cell.textContent ?? '')
}

function summary() {
  return within(screen.getByTestId('supplier-keys-summary'))
}

async function expectListed(names: string[]) {
  await waitFor(() => expect(listedKeyNames()).toEqual(names))
}

const ALL_LISTED = ['aws-a1', 'aws-a2', 'gcp-b1']

describe('admin supplier keys page interactions', () => {
  it('filters by the picked supplier', async () => {
    const { user, lastRequest } = setup()
    await expectListed(ALL_LISTED)
    expect(lastRequest().has('supplier_id')).toBe(false)

    const select = screen.getByRole('combobox', { name: 'Supplier' })
    await screen.findByRole('option', { name: 'supplier-b · B' })
    await user.selectOptions(select, '3')

    await expectListed(['gcp-b1'])
    expect(lastRequest().get('supplier_id')).toBe('3')
    expect(select).toHaveValue('3')
    expect(summary().getByTestId('summary-keys-total')).toHaveTextContent('1')
    // One supplier picked: no per-supplier rows.
    expect(summary().queryByRole('button', { name: /^supplier-/ })).toBeNull()

    await user.selectOptions(select, '')
    await expectListed(ALL_LISTED)
    expect(lastRequest().has('supplier_id')).toBe(false)
  })

  it('filters by pool status', async () => {
    const { user, lastRequest } = setup()
    await expectListed(ALL_LISTED)

    const select = screen.getByRole('combobox', { name: 'Pool Status' })
    await user.selectOptions(select, 'cooling')

    await expectListed(['aws-a2'])
    expect(lastRequest().get('pool_status')).toBe('cooling')
    expect(select).toHaveValue('cooling')
    expect(summary().getByTestId('summary-keys-total')).toHaveTextContent('1')
  })

  it('searches by keyword only after the 300ms debounce', async () => {
    const { user, requests, lastRequest } = setup()
    await expectListed(ALL_LISTED)
    const before = requests.length

    const input = screen.getByRole('textbox', { name: 'Search by name or ID' })
    await user.type(input, 'gcp')
    const typedAt = Date.now()
    expect(input).toHaveValue('gcp')
    // Nothing is sent with a keyword while typing; the list stays as it was.
    expect(requests.some((r) => r.params.has('keyword'))).toBe(false)
    expect(listedKeyNames()).toEqual(ALL_LISTED)

    await expectListed(['gcp-b1'])
    const searches = requests
      .slice(before)
      .filter((r) => r.params.has('keyword'))
    expect(searches).toHaveLength(1)
    expect(searches[0].params.get('keyword')).toBe('gcp')
    expect(searches[0].at - typedAt).toBeGreaterThanOrEqual(250)
    expect(lastRequest().get('p')).toBe('1')
  })

  it('lists removed keys once Include removed is on', async () => {
    const { user, lastRequest } = setup()
    await expectListed(ALL_LISTED)
    expect(screen.queryByText('gone-b2')).toBeNull()
    expect(lastRequest().has('include_removed')).toBe(false)

    const toggle = screen.getByRole('switch', { name: 'Include removed' })
    await user.click(toggle)

    await expectListed([...ALL_LISTED, 'gone-b2'])
    expect(lastRequest().get('include_removed')).toBe('true')
    expect(toggle).toHaveAttribute('aria-checked', 'true')
    expect(
      screen
        .getByText('gone-b2')
        .closest('tr')
        ?.querySelector('[data-pool-status]')
    ).toHaveAttribute('data-pool-status', 'removed')
  })

  it('fetches again and shows new keys on Refresh', async () => {
    const { user, server, requests } = setup()
    await expectListed(ALL_LISTED)
    const before = requests.length

    server.keys = [...server.keys, key(15, 'aws-a3', 2)]
    await user.click(screen.getByRole('button', { name: 'Refresh' }))

    await expectListed([...ALL_LISTED, 'aws-a3'])
    expect(requests.length).toBeGreaterThan(before)
    expect(summary().getByTestId('summary-keys-total')).toHaveTextContent('4')
  })

  it('switches to a supplier from its summary row', async () => {
    const { user, lastRequest } = setup()
    await expectListed(ALL_LISTED)

    await user.click(summary().getByRole('button', { name: 'supplier-a · A' }))

    await expectListed(['aws-a1', 'aws-a2'])
    expect(lastRequest().get('supplier_id')).toBe('2')
    expect(screen.getByRole('combobox', { name: 'Supplier' })).toHaveValue('2')
    expect(summary().getByTestId('summary-usd-total')).toHaveTextContent(
      '$1.75'
    )
  })

  it('pages with Previous and Next', async () => {
    const many = Array.from({ length: 120 }, (_, i) =>
      key(1000 - i, `bulk-${String(i + 1).padStart(3, '0')}`, 2)
    )
    const { user, lastRequest } = setup(many)
    await screen.findByText('Page 1 of 3 · 120 keys')
    expect(listedKeyNames()[0]).toBe('bulk-001')
    const previous = screen.getByRole('button', { name: 'Previous page' })
    const next = screen.getByRole('button', { name: 'Next page' })
    expect(previous).toBeDisabled()

    await user.click(next)
    await screen.findByText('Page 2 of 3 · 120 keys')
    expect(lastRequest().get('p')).toBe('2')
    await waitFor(() => expect(listedKeyNames()[0]).toBe('bulk-051'))

    await user.click(next)
    await screen.findByText('Page 3 of 3 · 120 keys')
    expect(lastRequest().get('p')).toBe('3')
    await waitFor(() => expect(listedKeyNames()).toHaveLength(20))
    expect(next).toBeDisabled()

    await user.click(previous)
    await screen.findByText('Page 2 of 3 · 120 keys')
    expect(lastRequest().get('p')).toBe('2')
    await waitFor(() => expect(listedKeyNames()[0]).toBe('bulk-051'))
  })

  it('goes back to page 1 when a filter changes', async () => {
    const many = Array.from({ length: 60 }, (_, i) =>
      key(1000 - i, `bulk-${i + 1}`, i < 55 ? 2 : 3)
    )
    const { user, lastRequest } = setup(many)
    await screen.findByText('Page 1 of 2 · 60 keys')
    await user.click(screen.getByRole('button', { name: 'Next page' }))
    await screen.findByText('Page 2 of 2 · 60 keys')

    await user.selectOptions(
      screen.getByRole('combobox', { name: 'Supplier' }),
      '3'
    )
    await screen.findByText('Page 1 of 1 · 5 keys')
    expect(lastRequest().get('p')).toBe('1')
    expect(lastRequest().get('supplier_id')).toBe('3')
  })

  it('has no switch or remove control for a key, only Edit limits and Add Key', async () => {
    setup()
    await expectListed(ALL_LISTED)

    // The only switch on the page is the Include removed filter.
    expect(screen.getAllByRole('switch')).toHaveLength(1)
    expect(screen.queryByRole('switch', { name: /^Enable / })).toBeNull()
    expect(screen.queryByRole('checkbox')).toBeNull()
    // No full key edit; each listed key has Edit limits instead.
    expect(
      screen.queryByRole('button', { name: /^Edit (?!limits of )/ })
    ).toBeNull()
    for (const name of ALL_LISTED) {
      expect(
        screen.getByRole('button', { name: `Edit limits of ${name}` })
      ).toBeEnabled()
    }
    expect(screen.queryByRole('button', { name: /^Remove / })).toBeNull()
    expect(screen.getByRole('button', { name: 'Add Key' })).toBeEnabled()
    expect(
      within(screen.getByText('aws-a1').closest('tr') as HTMLElement).getByText(
        'Enabled'
      )
    ).toBeInTheDocument()
  })
})
