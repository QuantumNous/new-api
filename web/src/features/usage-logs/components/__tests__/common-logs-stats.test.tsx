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
import { render, screen, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { CommonLogsStats } from '../common-logs-stats'
import { UsageLogsProvider } from '../usage-logs-provider'

const client = new QueryClient({
  defaultOptions: { queries: { retry: false } },
})
afterEach(() => client.clear())

async function renderStats() {
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const logs = createRoute({
    getParentRoute: () => auth,
    path: '/usage-logs/$section',
    component: CommonLogsStats,
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([logs])]),
    history: createMemoryHistory({ initialEntries: ['/usage-logs/common'] }),
  })
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <UsageLogsProvider>
        <RouterProvider router={router} />
      </UsageLogsProvider>
    </QueryClientProvider>
  )
}

test('identifies the last minute for rates separately from usage in the filtered period', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: { quota: 500000, rpm: 1234, tpm: 8765 } },
  })
  await renderStats()
  const rates = within(
    await screen.findByRole('group', { name: 'Last 60 seconds' })
  )
  expect(rates.getByText('1,234')).toBeVisible()
  expect(rates.getByText('8,765')).toBeVisible()
  const period = within(screen.getByRole('group', { name: 'Selected period' }))
  expect(period.getByText('Usage')).toBeVisible()
  expect(period.queryByText('RPM')).not.toBeInTheDocument()
})

test('does not present a failed statistics request as zero traffic', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: false, message: 'Unavailable' },
  })
  await renderStats()
  expect(await screen.findByText('Failed to query statistics')).toBeVisible()
  expect(screen.queryByText('0')).not.toBeInTheDocument()
})
