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
import { api } from '@/lib/api'

import { supplierKeysSearchParams } from '../api'
import { SupplierKeys } from '../index'
import type { SupplierKey, SupplierKeysPage } from '../types'

function supplierKey(overrides: Partial<SupplierKey> = {}): SupplierKey {
  return {
    ...vendorKey(),
    supplier_id: 2,
    supplier_code: 'supplier-a',
    supplier_name: 'A',
    ...overrides,
  }
}

const counts = {
  pending: 0,
  active: 1,
  cooling: 1,
  dead: 0,
  removed: 0,
  standby: 0,
}

const keysPage: SupplierKeysPage = {
  items: [
    supplierKey({ id: 11, name: 'aws-1', pool_status: 'active' }),
    supplierKey({
      id: 12,
      name: 'gcp-1',
      pool_status: 'cooling',
      supplier_id: 3,
      supplier_code: 'supplier-b',
      supplier_name: 'B',
    }),
  ],
  total: 2,
  page: 1,
  page_size: 50,
  summary: {
    keys_total: 2,
    usd_total: 3.75,
    pool_status_counts: counts,
    suppliers: [
      {
        supplier_id: 2,
        supplier_code: 'supplier-a',
        supplier_name: 'A',
        keys_total: 1,
        usd_total: 1.75,
        pool_status_counts: { ...counts, cooling: 0 },
      },
      {
        supplier_id: 3,
        supplier_code: 'supplier-b',
        supplier_name: 'B',
        keys_total: 1,
        usd_total: 2,
        pool_status_counts: { ...counts, active: 0 },
      },
    ],
  },
}

const suppliers = [
  { id: 2, code: 'supplier-a', name: 'A', status: 1 },
  { id: 3, code: 'supplier-b', name: 'B', status: 1 },
]

function mockApi() {
  return vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url.startsWith('/api/pool/suppliers')) {
      return { data: { success: true, data: suppliers } }
    }
    if (url.startsWith('/api/pool/keys')) {
      return { data: { success: true, data: keysPage } }
    }
    throw new Error(`unexpected GET ${url}`)
  })
}

function renderPage() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <SupplierKeys />
    </QueryClientProvider>
  )
}

function keysTable(): HTMLElement {
  const table = screen.getByText('aws-1').closest('table')
  if (!table) throw new Error('no keys table')
  return table
}

function rowOf(name: string): HTMLElement {
  const row = screen.getByText(name).closest('tr')
  if (!row) throw new Error(`no row for ${name}`)
  return row
}

function keysRequests(get: ReturnType<typeof mockApi>): URLSearchParams[] {
  return get.mock.calls
    .map(([url]) => String(url))
    .filter((url) => url.startsWith('/api/pool/keys?'))
    .map((url) => new URLSearchParams(url.split('?')[1]))
}

describe('admin supplier keys page', () => {
  it('lists keys with their supplier and pool status', async () => {
    mockApi()
    renderPage()
    await screen.findByText('aws-1')

    const table = keysTable()
    expect(
      within(table).getByRole('columnheader', { name: 'Supplier' })
    ).toBeInTheDocument()
    expect(within(rowOf('aws-1')).getByText('supplier-a · A')).toBeVisible()
    expect(within(rowOf('gcp-1')).getByText('supplier-b · B')).toBeVisible()
    expect(rowOf('aws-1').querySelector('[data-pool-status]')).toHaveAttribute(
      'data-pool-status',
      'active'
    )
    expect(rowOf('gcp-1').querySelector('[data-pool-status]')).toHaveAttribute(
      'data-pool-status',
      'cooling'
    )
  })

  it('offers only Edit limits per key: no enable switch, select, edit or remove', async () => {
    mockApi()
    renderPage()
    await screen.findByText('aws-1')

    const table = keysTable()
    expect(within(table).queryByRole('switch')).toBeNull()
    expect(within(table).queryByRole('checkbox')).toBeNull()
    expect(
      screen.queryByRole('button', { name: /^Edit (?!limits of )/ })
    ).toBeNull()
    expect(screen.queryByRole('button', { name: /^Remove / })).toBeNull()
    // Adding keys is a page action, not a row one.
    expect(within(table).queryByRole('button', { name: 'Add Key' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Add Key' })).toBeEnabled()
    // The Actions column holds Edit limits and nothing else.
    expect(
      within(table).getByRole('columnheader', { name: 'Actions' })
    ).toBeInTheDocument()
    expect(
      within(rowOf('aws-1')).getByRole('button', {
        name: 'Edit limits of aws-1',
      })
    ).toBeInTheDocument()
    expect(within(rowOf('aws-1')).getByText('Enabled')).toBeInTheDocument()
  })

  it('shows the totals and one summary row per supplier', async () => {
    mockApi()
    renderPage()
    await screen.findByText('aws-1')

    const summary = screen.getByTestId('supplier-keys-summary')
    expect(within(summary).getByTestId('summary-keys-total')).toHaveTextContent(
      '2'
    )
    expect(within(summary).getByTestId('summary-usd-total')).toHaveTextContent(
      '$3.75'
    )
    expect(
      within(summary).getByRole('button', { name: 'supplier-a · A' })
    ).toBeInTheDocument()
    expect(
      within(summary).getByRole('button', { name: 'supplier-b · B' })
    ).toBeInTheDocument()
  })

  it('sends supplier_id when a supplier is picked', async () => {
    const get = mockApi()
    renderPage()
    await screen.findByText('aws-1')
    expect(keysRequests(get)[0].has('supplier_id')).toBe(false)

    await screen.findByRole('option', { name: 'supplier-b · B' })
    await userEvent.selectOptions(
      screen.getByRole('combobox', { name: 'Supplier' }),
      '3'
    )

    await waitFor(() =>
      expect(keysRequests(get).at(-1)?.get('supplier_id')).toBe('3')
    )
    expect(keysRequests(get).at(-1)?.get('p')).toBe('1')
  })
})

describe('supplier keys query', () => {
  it('leaves unset filters out and sends the set ones', () => {
    const none = supplierKeysSearchParams(
      { includeRemoved: false, keyword: ' ' },
      1,
      50
    )
    expect(none.toString()).toBe('p=1&page_size=50')

    const all = supplierKeysSearchParams(
      {
        supplierId: 4,
        poolStatus: 'dead',
        includeRemoved: true,
        keyword: ' aws ',
      },
      2,
      50
    )
    expect(Object.fromEntries(all)).toEqual({
      p: '2',
      page_size: '50',
      supplier_id: '4',
      pool_status: 'dead',
      include_removed: 'true',
      keyword: 'aws',
    })
  })
})
