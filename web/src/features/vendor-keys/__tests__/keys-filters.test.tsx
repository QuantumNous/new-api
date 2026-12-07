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
// The filters of the My Keys list: each one is set as a user would, and the
// test checks the request that goes out and what the list shows.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { VendorKeys } from '..'
import { vendorKeysPath } from '../api'
import { vendorKey } from './fixtures'

const KEYS = [
  vendorKey({ id: 1, name: 'fus01-live', pool_status: 'active' }),
  vendorKey({ id: 2, name: 'fus01-gone', pool_status: 'dead' }),
  vendorKey({ id: 3, name: 'eu-off', pool_status: 'active', status: 2 }),
]

/** Answers the list the way the backend filters it. */
function mockApi() {
  const listUrls: string[] = []
  vi.spyOn(api, 'get').mockImplementation((url: string) => {
    if (!url.startsWith('/api/channel/')) {
      return Promise.resolve({ data: { success: true, data: [] } })
    }
    listUrls.push(url)
    const [path, query] = url.split('?')
    const params = new URLSearchParams(query)
    const poolStatus = params.get('pool_status')
    const status = params.get('status')
    const keyword = path.endsWith('/search') ? params.get('keyword') : null
    const items = KEYS.filter(
      (key) =>
        (!poolStatus || key.pool_status === poolStatus) &&
        (!status || (key.status === 1) === (status === 'enabled')) &&
        (!keyword || key.name.includes(keyword) || String(key.id) === keyword)
    )
    return Promise.resolve({
      data: {
        success: true,
        data: { items, total: items.length, page: 1, page_size: 100 },
      },
    })
  })
  return listUrls
}

function renderPage() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <VendorKeys />
    </QueryClientProvider>
  )
}

function lastUrl(urls: string[]): string {
  return urls.at(-1) ?? ''
}

function lastParams(urls: string[]): URLSearchParams {
  return new URLSearchParams(lastUrl(urls).split('?')[1])
}

describe('vendor keys filters', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  it('builds the list path from the filters', () => {
    expect(vendorKeysPath(2, 100)).toBe('/api/channel/?p=2&page_size=100')
    expect(
      vendorKeysPath(1, 100, { poolStatus: 'active', enabled: false })
    ).toBe('/api/channel/?p=1&page_size=100&pool_status=active&status=disabled')
    expect(vendorKeysPath(1, 100, { keyword: ' fus01 ' })).toBe(
      '/api/channel/search?p=1&page_size=100&keyword=fus01'
    )
    expect(vendorKeysPath(1, 100, { keyword: '   ' })).toBe(
      '/api/channel/?p=1&page_size=100'
    )
  })

  it('lists only the keys of the chosen pool status', async () => {
    const urls = mockApi()
    renderPage()
    const user = userEvent.setup()
    await screen.findByText('fus01-gone')

    await user.selectOptions(
      screen.getByRole('combobox', { name: 'Pool Status' }),
      'active'
    )

    await waitFor(() =>
      expect(screen.queryByText('fus01-gone')).not.toBeInTheDocument()
    )
    expect(screen.getByText('fus01-live')).toBeInTheDocument()
    expect(screen.getByText('eu-off')).toBeInTheDocument()
    expect(lastParams(urls).get('pool_status')).toBe('active')
    expect(lastParams(urls).get('p')).toBe('1')
  })

  it('combines the pool status with the enabled switch', async () => {
    const urls = mockApi()
    renderPage()
    const user = userEvent.setup()
    await screen.findByText('eu-off')

    await user.selectOptions(
      screen.getByRole('combobox', { name: 'Pool Status' }),
      'active'
    )
    await user.selectOptions(
      screen.getByRole('combobox', { name: 'Enabled' }),
      'enabled'
    )

    await waitFor(() =>
      expect(screen.queryByText('eu-off')).not.toBeInTheDocument()
    )
    expect(screen.getByText('fus01-live')).toBeInTheDocument()
    expect(lastParams(urls).get('pool_status')).toBe('active')
    expect(lastParams(urls).get('status')).toBe('enabled')
  })

  it('searches by name through the search route', async () => {
    const urls = mockApi()
    renderPage()
    const user = userEvent.setup()
    await screen.findByText('eu-off')

    await user.type(
      screen.getByRole('textbox', { name: 'Search by name or ID' }),
      'fus01'
    )

    await waitFor(() =>
      expect(screen.queryByText('eu-off')).not.toBeInTheDocument()
    )
    expect(screen.getByText('fus01-live')).toBeInTheDocument()
    expect(lastUrl(urls)).toMatch(/^\/api\/channel\/search\?/)
    expect(lastParams(urls).get('keyword')).toBe('fus01')
  })

  it('says so when no key matches, and drops the selection', async () => {
    mockApi()
    renderPage()
    const user = userEvent.setup()
    await user.click(
      await screen.findByRole('checkbox', { name: 'Select fus01-live' })
    )
    expect(
      screen.getByRole('button', { name: 'Enable selected' })
    ).toBeInTheDocument()

    await user.selectOptions(
      screen.getByRole('combobox', { name: 'Pool Status' }),
      'cooling'
    )

    expect(
      await screen.findByText('No keys match the filters')
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Enable selected' })
    ).not.toBeInTheDocument()
  })
})
