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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore, type AuthUser } from '@/stores/auth-store'

import { CommonLogsFilterBar } from '../common-logs-filter-bar'
import { UsageLogsProvider } from '../usage-logs-provider'

const USER_MODELS = ['claude-sonnet', 'gpt-4o']
const ADMIN_MODELS = ['admin-only-model', 'gpt-4o']
const OWN_TOKENS = [{ name: 'dev-key' }, { name: 'prod-key' }]

function FilterFixture() {
  const table = useReactTable({
    data: [],
    columns: [],
    getCoreRowModel: getCoreRowModel(),
  })
  return (
    <UsageLogsProvider>
      <CommonLogsFilterBar table={table} />
    </UsageLogsProvider>
  )
}

interface RenderFilterOptions {
  user?: AuthUser
}

async function renderFilter(
  initialEntry = '/usage-logs/common',
  options: RenderFilterOptions = {}
) {
  if (options.user) useAuthStore.getState().auth.setUser(options.user)
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/user/self/groups' || url === '/api/group/') {
      return {
        data: {
          success: true,
          data:
            url === '/api/group/'
              ? ['default']
              : {
                  default: { desc: '', ratio: 1 },
                },
        },
      }
    }
    if (url === '/api/user/models') {
      return { data: { success: true, data: USER_MODELS } }
    }
    if (url === '/api/channel/models_enabled') {
      return { data: { success: true, data: ADMIN_MODELS } }
    }
    if (url === '/api/token/?p=1&size=100') {
      return {
        data: {
          success: true,
          data: {
            items: OWN_TOKENS,
            total: OWN_TOKENS.length,
            page: 1,
            page_size: 100,
          },
        },
      }
    }
    return { data: { success: true, data: { quota: 0, rpm: 0, tpm: 0 } } }
  })
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const logs = createRoute({
    getParentRoute: () => auth,
    path: '/usage-logs/$section',
    component: FilterFixture,
    validateSearch: (search: Record<string, unknown>) => search,
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([logs])]),
    history: createMemoryHistory({ initialEntries: [initialEntry] }),
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  await screen.findByRole('combobox', { name: 'Model' })
  return router
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  useAuthStore.getState().auth.setUser(null)
})

it('suggests current user models and submits a selected model', async () => {
  const router = await renderFilter('/usage-logs/common', {
    user: { id: 2, username: 'alice', role: ROLE.USER },
  })
  const input = screen.getByRole('combobox', { name: 'Model' })
  await userEvent.click(input)
  expect(
    await screen.findByRole('option', { name: 'claude-sonnet' })
  ).toBeVisible()
  expect(screen.getByRole('option', { name: 'gpt-4o' })).toBeVisible()
  await userEvent.type(input, 'gpt')
  expect(
    screen.queryByRole('option', { name: 'claude-sonnet' })
  ).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('option', { name: 'gpt-4o' }))
  expect(input).toHaveValue('gpt-4o')
  expect(router.state.location.search).not.toHaveProperty('model')
  await userEvent.click(screen.getByRole('button', { name: 'Search' }))
  await waitFor(() =>
    expect(router.state.location.search).toMatchObject({
      model: 'gpt-4o',
      page: 1,
    })
  )
  expect(api.get).toHaveBeenCalledWith('/api/user/models')
  expect(api.get).not.toHaveBeenCalledWith('/api/channel/models_enabled')
})

it('suggests enabled channel models in the administrator view and keeps token names as text', async () => {
  const router = await renderFilter('/usage-logs/common', {
    user: {
      id: 1,
      username: 'admin',
      role: ROLE.ADMIN,
      permissions: { admin_permissions: { channel: { read: true } } },
    },
  })
  const input = screen.getByRole('combobox', { name: 'Model' })
  await userEvent.click(input)
  expect(
    await screen.findByRole('option', { name: 'admin-only-model' })
  ).toBeVisible()
  expect(
    screen.queryByRole('option', { name: 'claude-sonnet' })
  ).not.toBeInTheDocument()
  await userEvent.keyboard('{Escape}')
  await userEvent.click(screen.getByRole('button', { name: 'Expand' }))
  expect(
    screen.queryByRole('combobox', { name: 'Token Name' })
  ).not.toBeInTheDocument()
  const tokenInput = screen.getByPlaceholderText('Token Name')
  expect(tokenInput).toBeVisible()
  await userEvent.type(tokenInput, 'team-key')
  await userEvent.click(screen.getByRole('button', { name: 'Search' }))
  await waitFor(() =>
    expect(router.state.location.search).toMatchObject({ token: 'team-key' })
  )
  expect(api.get).toHaveBeenCalledWith('/api/channel/models_enabled')
  expect(api.get).not.toHaveBeenCalledWith('/api/user/models')
  expect(api.get).not.toHaveBeenCalledWith('/api/token/?p=1&size=100')
})

it('skips channel model suggestions for an administrator without channel read permission', async () => {
  const router = await renderFilter('/usage-logs/common', {
    user: {
      id: 1,
      username: 'admin',
      role: ROLE.ADMIN,
      permissions: { admin_permissions: { channel: { read: false } } },
    },
  })
  const input = screen.getByRole('combobox', { name: 'Model' })
  await userEvent.type(input, 'custom-model')
  expect(
    screen.queryByRole('option', { name: 'admin-only-model' })
  ).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Search' }))
  await waitFor(() =>
    expect(router.state.location.search).toMatchObject({
      model: 'custom-model',
    })
  )
  expect(api.get).not.toHaveBeenCalledWith('/api/channel/models_enabled')
})

it('suggests the current user token names and submits a selected token', async () => {
  const router = await renderFilter('/usage-logs/common', {
    user: { id: 2, username: 'alice', role: ROLE.USER },
  })
  await userEvent.click(screen.getByRole('button', { name: 'Expand' }))
  const input = screen.getByRole('combobox', { name: 'Token Name' })
  await userEvent.click(input)
  expect(await screen.findByRole('option', { name: 'dev-key' })).toBeVisible()
  expect(screen.getByRole('option', { name: 'prod-key' })).toBeVisible()
  await userEvent.type(input, 'prod')
  expect(
    screen.queryByRole('option', { name: 'dev-key' })
  ).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('option', { name: 'prod-key' }))
  expect(input).toHaveValue('prod-key')
  expect(router.state.location.search).not.toHaveProperty('token')
  await userEvent.click(screen.getByRole('button', { name: 'Search' }))
  await waitFor(() =>
    expect(router.state.location.search).toMatchObject({ token: 'prod-key' })
  )
  expect(api.get).toHaveBeenCalledWith('/api/token/?p=1&size=100')
  expect(api.get).not.toHaveBeenCalledWith('/api/channel/models_enabled')
})

it('keeps historical model and token values editable and clears them', async () => {
  const router = await renderFilter(
    '/usage-logs/common?model=retired-model&token=retired-token',
    { user: { id: 2, username: 'alice', role: ROLE.USER } }
  )
  const modelInput = screen.getByRole('combobox', { name: 'Model' })
  expect(modelInput).toHaveValue('retired-model')
  await userEvent.click(screen.getByRole('button', { name: /^Expand/ }))
  const tokenInput = screen.getByRole('combobox', { name: 'Token Name' })
  expect(tokenInput).toHaveValue('retired-token')
  await userEvent.clear(modelInput)
  await userEvent.clear(tokenInput)
  await userEvent.click(screen.getByRole('button', { name: 'Search' }))
  await waitFor(() => {
    expect(router.state.location.search).not.toHaveProperty('model')
    expect(router.state.location.search).not.toHaveProperty('token')
  })
})

it('confirms a keyboard model choice before Enter submits the filter', async () => {
  const router = await renderFilter('/usage-logs/common', {
    user: { id: 2, username: 'alice', role: ROLE.USER },
  })
  const input = screen.getByRole('combobox', { name: 'Model' })
  await userEvent.click(input)
  await screen.findByRole('option', { name: 'claude-sonnet' })
  await userEvent.keyboard('{ArrowDown}{Enter}')
  expect(input).toHaveValue('claude-sonnet')
  expect(input).toHaveAttribute('aria-expanded', 'false')
  expect(router.state.location.search).not.toHaveProperty('model')
  await userEvent.keyboard('{Enter}')
  await waitFor(() =>
    expect(router.state.location.search).toMatchObject({
      model: 'claude-sonnet',
    })
  )
})

it('masks token suggestions together with other sensitive filters', async () => {
  await renderFilter('/usage-logs/common', {
    user: { id: 2, username: 'alice', role: ROLE.USER },
  })
  await userEvent.click(screen.getByRole('button', { name: /^Hide$/ }))
  await userEvent.click(screen.getByRole('button', { name: 'Expand' }))
  const input = screen.getByRole('combobox', { name: 'Token Name' })
  await userEvent.click(input)
  const option = await screen.findByRole('option', { name: 'prod-key' })
  expect(input.closest('.\\[-webkit-text-security\\:disc\\]')).not.toBeNull()
  expect(option.closest('.\\[-webkit-text-security\\:disc\\]')).not.toBeNull()
  await userEvent.keyboard('{Escape}')
  expect(input).toHaveAttribute('aria-expanded', 'false')
})
