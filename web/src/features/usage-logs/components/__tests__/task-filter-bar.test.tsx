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
import { getCoreRowModel, useReactTable } from '@tanstack/react-table'
import {
  cleanup,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { TaskLogsFilterBar } from '../task-logs-filter-bar'
import { UsageLogsProvider } from '../usage-logs-provider'

const captureDescriptor = Object.getOwnPropertyDescriptor(
  HTMLElement.prototype,
  'setPointerCapture'
)
beforeEach(() => {
  Object.defineProperty(HTMLElement.prototype, 'setPointerCapture', {
    configurable: true,
    value: vi.fn(),
  })
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
})
afterEach(async () => {
  if (captureDescriptor) {
    Object.defineProperty(
      HTMLElement.prototype,
      'setPointerCapture',
      captureDescriptor
    )
  } else Reflect.deleteProperty(HTMLElement.prototype, 'setPointerCapture')
  useAuthStore.getState().auth.setUser(null)
  cleanup()
  vi.restoreAllMocks()
})

function FilterFixture(props: { logCategory: 'drawing' | 'task' }) {
  const table = useReactTable({
    data: [],
    columns: [],
    getCoreRowModel: getCoreRowModel(),
  })
  return (
    <UsageLogsProvider>
      <TaskLogsFilterBar table={table} logCategory={props.logCategory} />
    </UsageLogsProvider>
  )
}

async function renderFilterBar(section: 'drawing' | 'task', role: number) {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'admin', role })
  vi.spyOn(api, 'get').mockImplementation(async () => ({
    data: { success: true, data: { quota: 0, rpm: 0, tpm: 0 } },
  }))
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const logs = createRoute({
    getParentRoute: () => auth,
    path: '/usage-logs/$section',
    component: () => <FilterFixture logCategory={section} />,
    validateSearch: (search: Record<string, unknown>) => search,
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([logs])]),
    history: createMemoryHistory({
      initialEntries: [`/usage-logs/${section}`],
    }),
  })
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  await screen.findByPlaceholderText(
    section === 'task' ? 'Filter by task ID' : 'Filter by MjProxy task ID'
  )
  return router
}

describe('task logs user id filter', () => {
  test('admins see the user id filter on the task page', async () => {
    await renderFilterBar('task', 10)

    expect(screen.getByPlaceholderText('User ID')).toBeVisible()
  })

  test('regular users do not see the user id filter', async () => {
    await renderFilterBar('task', 1)

    expect(screen.queryByPlaceholderText('User ID')).not.toBeInTheDocument()
  })

  test('admins do not see the user id filter on the drawing page', async () => {
    await renderFilterBar('drawing', 10)

    expect(screen.queryByPlaceholderText('User ID')).not.toBeInTheDocument()
  })

  test('entering a user id and pressing Enter applies the filter and resets the page', async () => {
    const router = await renderFilterBar('task', 10)
    const user = userEvent.setup()

    await user.type(screen.getByPlaceholderText('User ID'), '42')
    await user.keyboard('{Enter}')

    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({
        page: 1,
        userId: '42',
      })
    )
  })
})
