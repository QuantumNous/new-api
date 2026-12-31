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
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import {
  getSavedChartPreferences,
  getSavedUserGranularity,
} from '@/features/dashboard/lib'
import type { UserChartsFilters } from '@/features/dashboard/types'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { Route as DashboardRoute } from '@/routes/_authenticated/dashboard/$section'
import { useAuthStore } from '@/stores/auth-store'

import { UserCharts } from '../user-charts'

vi.mock('@visactor/react-vchart', () => ({ VChart: () => null }))
vi.mock('@visactor/vchart', () => ({
  ThemeManager: { setCurrentTheme: vi.fn() },
}))

const client = new QueryClient({
  defaultOptions: { queries: { retry: false } },
})
beforeEach(() => {
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)
})
afterEach(() => {
  client.clear()
  useAuthStore.setState(useAuthStore.getInitialState(), true)
  localStorage.clear()
})

test.each([
  [ROLE.USER, 'overview'],
  [ROLE.ADMIN, 'users'],
] as const)(
  'direct user analytics links respect role %i',
  async (role, section) => {
    useAuthStore.getState().auth.setUser({ id: 1, username: 'viewer', role })
    const root = createRootRoute()
    const route = createRoute({
      getParentRoute: () => root,
      path: '/dashboard/$section',
      beforeLoad: DashboardRoute.options.beforeLoad as (ctx: {
        params: { section: string }
      }) => void,
      component: () => <div>Report</div>,
    })
    const router = createRouter({
      routeTree: root.addChildren([route]),
      history: createMemoryHistory({ initialEntries: ['/dashboard/users'] }),
    })
    render(<RouterProvider router={router} />)
    expect(await screen.findByText('Report')).toBeVisible()
    expect(router.state.location.pathname).toBe(`/dashboard/${section}`)
  }
)

function UserAnalytics() {
  const [filters, setFilters] = useState<UserChartsFilters>({
    selectedRange: 1,
    topUserLimit: 10,
    timeGranularity: 'hour',
  })
  return (
    <QueryClientProvider client={client}>
      <UserCharts filters={filters} onFiltersChange={setFilters} />
    </QueryClientProvider>
  )
}

test('limiting the chart to five users keeps the sixth user in the totals and details', async () => {
  const user = userEvent.setup()
  const created_at = Math.floor(Date.now() / 3600000) * 3600
  const rows = ['a', 'b', 'c', 'd', 'e', 'f'].map((username, index) => ({
    username,
    created_at,
    quota: (index + 1) * 500000,
    token_used: 100 - 10 * index,
  }))
  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValue({ data: { success: true, data: rows } })
  render(<UserAnalytics />)
  const table = await screen.findByRole('table')
  expect(within(table).getAllByRole('row')[1]).toHaveTextContent('f')
  await user.click(screen.getByRole('tab', { name: 'Top 5' }))
  await user.click(screen.getByRole('tab', { name: 'Tokens' }))
  expect(screen.getAllByText(/400 \/ 450 .*88.89%/).length).toBeGreaterThan(0)
  expect(within(table).getAllByRole('row')).toHaveLength(7)
  expect(within(table).getAllByRole('row')[1]).toHaveTextContent('a')
  expect(get).toHaveBeenCalledTimes(1)
})

test('an unavailable user report can be retried from the same range', async () => {
  vi.spyOn(api, 'get')
    .mockRejectedValueOnce(new Error('Unavailable'))
    .mockResolvedValueOnce({ data: { success: true, data: [] } })
  render(<UserAnalytics />)
  await userEvent.click(await screen.findByRole('button', { name: 'Retry' }))
  expect(await screen.findByText('No data available')).toBeVisible()
  expect(screen.queryByRole('table')).toBeNull()
})

test('a user with recorded input and no cache reads has a real zero rate in the ranking', async () => {
  const created_at = Math.floor(Date.now() / 3600000) * 3600
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: [
        {
          username: 'alice',
          created_at,
          quota: 10,
          input_tokens: 120,
          cache_rate_read_tokens: 0,
        },
        { username: 'bob', created_at, quota: 5, cache_read_tokens: 80 },
      ],
    },
  })
  render(<UserAnalytics />)
  const rate = await screen.findByRole('tab', { name: 'Cache rate' })
  expect(rate).toHaveTextContent('0%')
  await userEvent.click(rate)
  expect(screen.getByRole('button', { name: /alice.*0%/ })).toBeVisible()
  expect(screen.queryByRole('button', { name: /bob/ })).toBeNull()
  expect(screen.getByRole('img', { name: /All users.*0%/ })).toBeVisible()
})

test('selecting weekly user statistics does not overwrite model chart preferences', async () => {
  const modelPreferences = getSavedChartPreferences()
  vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data: [] } })
  render(<UserAnalytics />)
  await userEvent.click(screen.getByRole('tab', { name: 'Weekly' }))
  expect(screen.getByRole('tab', { name: '29 Days' })).toHaveAttribute(
    'aria-selected',
    'true'
  )
  expect(getSavedChartPreferences()).toEqual(modelPreferences)
  expect(getSavedUserGranularity()).toBe('week')
})

test('a one-day preset after weekly statistics returns to hourly detail', async () => {
  const user = userEvent.setup()
  vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data: [] } })
  render(<UserAnalytics />)
  await user.click(screen.getByRole('tab', { name: 'Weekly' }))
  await user.click(screen.getByRole('tab', { name: '1 Day' }))
  expect(screen.getByRole('tab', { name: 'Hour' })).toHaveAttribute(
    'aria-selected',
    'true'
  )
})
