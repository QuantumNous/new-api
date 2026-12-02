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
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { VendorKeys } from '..'
import type { VendorSummary } from '../types'
import { vendorKey } from './fixtures'

const summary: VendorSummary = {
  keys: { active: 2, pending: 1, cooling: 0, dead: 0, removed: 0 },
  capacity_tpm_declared: 2_000_000,
  keys_without_limit: 0,
  capacity_tpm_current: 1_000_000,
  tpm_used_last_minute: 250_000,
  utilization: 0.25,
  target_tpm: 5_000_000,
  gap_tpm: 3_000_000,
  need_more_keys: true,
  last_24h: { added: 3, died: 0, avg_alive_seconds: 0 },
}

function mockApi() {
  vi.spyOn(api, 'get').mockImplementation((url: string) => {
    if (url.startsWith('/api/supplier/summary')) {
      return Promise.resolve({ data: { success: true, data: summary } })
    }
    if (url.startsWith('/api/channel/')) {
      return Promise.resolve({
        data: {
          success: true,
          data: {
            items: [
              vendorKey({ id: 1, name: 'one' }),
              vendorKey({ id: 2, name: 'two', status: 2 }),
            ],
            total: 2,
            page: 1,
            page_size: 100,
          },
        },
      })
    }
    return Promise.resolve({ data: { success: true, data: [] } })
  })
  return vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true, data: 2 } })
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

describe('vendor keys page', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  it('shows the supplier summary', async () => {
    mockApi()
    renderPage()
    const card = (await screen.findByText('Active keys')).closest(
      '[data-slot=card]'
    ) as HTMLElement
    expect(within(card).getByText('2')).toBeInTheDocument()
    expect(screen.getByText('Utilization 25%')).toBeInTheDocument()
  })

  it('enables every selected key in one batch request', async () => {
    const post = mockApi()
    renderPage()
    const user = userEvent.setup()

    await user.click(
      await screen.findByRole('checkbox', { name: 'Select one' })
    )
    await user.click(screen.getByRole('checkbox', { name: 'Select two' }))
    await user.click(screen.getByRole('button', { name: 'Enable selected' }))

    expect(post).toHaveBeenCalledWith('/api/channel/status/batch', {
      ids: [1, 2],
      status: 1,
    })
  })
})
