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
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen } from '@testing-library/react'
import { beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { SummaryCards } from '../summary-cards'

let client: QueryClient

async function renderSummary() {
  const router = createRouter({
    routeTree: createRootRoute({ component: SummaryCards }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  return render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
}

function getGuantouIcons(container: HTMLElement): Element[] {
  return [...container.querySelectorAll('img[src="/guantou-coin.svg"]')]
}

beforeEach(() => {
  window.localStorage.clear()
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'overview-user',
    role: 1,
    quota: 6250000, // 12.5 USD at 500000 quota units per USD
    used_quota: 2500000, // 5 USD
    request_count: 42,
  })
  client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    switch (url) {
      case '/api/status':
        return { data: { success: true, data: {} } }
      case '/api/data/self':
        return { data: { success: true, data: [] } }
      default:
        throw new Error(`Unexpected request: ${url}`)
    }
  })
})

it('replaces the $ symbol with the guantou icon on every quota value in GTC display mode', async () => {
  const { container } = await renderSummary()
  expect(await screen.findByText('12.5')).toBeVisible()
  expect(await screen.findByText('5')).toBeVisible()
  expect(screen.queryByText(/\$/)).not.toBeInTheDocument()

  // Credit remaining, Last 24h usage (stat card + detail), Historical Usage
  expect(getGuantouIcons(container)).toHaveLength(4)
  const balanceIcon = screen
    .getByText('12.5')
    .closest('span')
    ?.querySelector('img')
  expect(balanceIcon).toHaveAttribute('src', '/guantou-coin.svg')
})

it('keeps the CNY symbol on the overview quota values when the display currency is not USD', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    switch (url) {
      case '/api/status':
        return {
          data: {
            success: true,
            data: { quota_display_type: 'CNY', usd_exchange_rate: 7 },
          },
        }
      case '/api/data/self':
        return { data: { success: true, data: [] } }
      default:
        throw new Error(`Unexpected request: ${url}`)
    }
  })
  const { container } = await renderSummary()
  expect(await screen.findByText(/87\.5/)).toBeVisible()
  expect(getGuantouIcons(container)).toHaveLength(0)
})
