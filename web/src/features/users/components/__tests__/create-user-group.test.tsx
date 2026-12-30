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
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import type { User } from '../../types'
import { UsersMutateDrawer } from '../users-mutate-drawer'
import { UsersProvider } from '../users-provider'

type GroupsResponse = { data: unknown }
type GroupsSource = string[] | (() => Promise<GroupsResponse>)

function renderCreateDrawer(
  availableGroups: GroupsSource = ['default', 'vip', 'internal']
) {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role: 100 })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/group/') {
      if (typeof availableGroups === 'function') {
        return await availableGroups()
      }
      return { data: { success: true, data: availableGroups } }
    }
    if (url === '/api/authz/catalog') {
      return { data: { success: true, data: { resources: [], roles: [] } } }
    }
    return { data: { success: true, data: null } }
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <UsersProvider>
        <UsersMutateDrawer open onOpenChange={() => undefined} />
      </UsersProvider>
    </QueryClientProvider>
  )
  return { client }
}

async function fillRequiredFields() {
  const user = userEvent.setup()
  await user.type(await screen.findByLabelText('Username'), 'new-user')
  await user.type(screen.getByLabelText('Password'), 'new-user-password')
  return user
}

function submittedPayload(post: ReturnType<typeof vi.spyOn>) {
  return post.mock.calls[0][1] as Record<string, unknown>
}

afterEach(async () => {
  cleanup()
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
  await i18next.changeLanguage('en')
})

it('creates a user with the selected group and keeps quota adjustments update-only', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true } })
  renderCreateDrawer()
  const user = await fillRequiredFields()

  const group = await screen.findByRole('combobox', { name: 'Group' })
  await waitFor(() => expect(group).toHaveValue('default'))
  expect(
    screen.queryByRole('button', { name: 'Adjust Quota' })
  ).not.toBeInTheDocument()

  await user.click(group)
  await user.click(await screen.findByRole('option', { name: /^vip/ }))
  await user.click(screen.getByRole('button', { name: 'Save changes' }))

  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/user/',
      expect.objectContaining({
        username: 'new-user',
        password: 'new-user-password',
        role: 1,
        group: 'vip',
      }),
      {}
    )
  )
})

it('creates a user in the default group when the selector is left unchanged', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true } })
  renderCreateDrawer()
  const user = await fillRequiredFields()

  const group = await screen.findByRole('combobox', { name: 'Group' })
  await waitFor(() => expect(group).toHaveValue('default'))
  await user.click(screen.getByRole('button', { name: 'Save changes' }))

  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/user/',
      expect.objectContaining({ username: 'new-user', group: 'default' }),
      {}
    )
  )
})

it('omits the group when the deployment does not configure the default group', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true } })
  renderCreateDrawer(['vip', 'internal'])
  const user = await fillRequiredFields()

  const group = await screen.findByRole('combobox', { name: 'Group' })
  await user.click(group)
  await screen.findByRole('option', { name: /^vip/ })
  await user.keyboard('{Escape}')
  expect(group).toHaveValue('')
  await user.click(screen.getByRole('button', { name: 'Save changes' }))

  await waitFor(() => expect(post).toHaveBeenCalled())
  expect(submittedPayload(post)).toMatchObject({
    username: 'new-user',
    role: 1,
  })
  expect(submittedPayload(post).group).toBeUndefined()
})

const unavailableGroupRequests: [string, () => Promise<GroupsResponse>][] = [
  ['loading', () => new Promise<GroupsResponse>(() => {})],
  ['failed', () => Promise.reject(new Error('group list failed'))],
]

it.each(unavailableGroupRequests)(
  'omits the group while the group list request is %s',
  async (_state, loadGroups) => {
    const post = vi
      .spyOn(api, 'post')
      .mockResolvedValue({ data: { success: true } })
    renderCreateDrawer(loadGroups)
    const user = await fillRequiredFields()

    const group = await screen.findByRole('combobox', { name: 'Group' })
    expect(group).toHaveValue('')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))

    await waitFor(() => expect(post).toHaveBeenCalled())
    expect(submittedPayload(post)).toMatchObject({
      username: 'new-user',
      role: 1,
    })
    expect(submittedPayload(post).group).toBeUndefined()
  }
)

it('keeps an explicit group selection when a refreshed group list drops it', async () => {
  let groupRequests = 0
  const loadGroups = () => {
    groupRequests += 1
    return Promise.resolve({
      data: {
        success: true,
        data: groupRequests === 1 ? ['default', 'vip'] : ['default'],
      },
    })
  }
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true } })
  const { client } = renderCreateDrawer(loadGroups)
  const user = await fillRequiredFields()

  const group = await screen.findByRole('combobox', { name: 'Group' })
  await waitFor(() => expect(group).toHaveValue('default'))
  await user.click(group)
  await user.click(await screen.findByRole('option', { name: /^vip/ }))
  expect(group).toHaveValue('vip')

  await client.invalidateQueries({ queryKey: ['groups'] })
  await waitFor(() => expect(groupRequests).toBe(2))
  expect(group).toHaveValue('vip')

  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(post).toHaveBeenCalled())
  expect(submittedPayload(post).group).toBe('vip')
})

it('omits the automatic group when a refreshed group list fails', async () => {
  let groupRequests = 0
  const loadGroups = () => {
    groupRequests += 1
    if (groupRequests === 1) {
      return Promise.resolve({
        data: { success: true, data: ['default', 'vip'] },
      })
    }
    return Promise.reject(new Error('group list failed'))
  }
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true } })
  const { client } = renderCreateDrawer(loadGroups)
  const user = await fillRequiredFields()

  const group = await screen.findByRole('combobox', { name: 'Group' })
  await waitFor(() => expect(group).toHaveValue('default'))

  await client.invalidateQueries({ queryKey: ['groups'] })
  await waitFor(() => expect(groupRequests).toBe(2))
  await waitFor(() => expect(group).toHaveValue(''))

  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(post).toHaveBeenCalled())
  expect(submittedPayload(post).group).toBeUndefined()
})

it('ignores a late update load after switching to create mode', async () => {
  const staleUser: User = {
    id: 2,
    username: 'stale-user',
    display_name: 'Stale user',
    role: 1,
    status: 1,
    quota: 0,
    used_quota: 0,
    request_count: 0,
    group: 'vip',
  }
  useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role: 100 })
  let resolveUser: (value: { data: unknown }) => void = () => undefined
  const pendingUser = new Promise<{ data: unknown }>((resolve) => {
    resolveUser = resolve
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/group/') {
      return { data: { success: true, data: ['default', 'vip'] } }
    }
    if (url === '/api/authz/catalog') {
      return { data: { success: true, data: { resources: [], roles: [] } } }
    }
    if (url === `/api/user/${staleUser.id}`) {
      return await pendingUser
    }
    return { data: { success: true, data: null } }
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const renderDrawer = (currentRow?: User) => (
    <QueryClientProvider client={client}>
      <UsersProvider>
        <UsersMutateDrawer
          open
          onOpenChange={() => undefined}
          currentRow={currentRow}
        />
      </UsersProvider>
    </QueryClientProvider>
  )
  const { rerender } = render(renderDrawer(staleUser))
  rerender(renderDrawer())

  await act(async () => {
    resolveUser({ data: { success: true, data: staleUser } })
    await pendingUser
  })

  expect(screen.getByLabelText('Username')).toHaveValue('')
  expect(screen.getByLabelText('Password')).toHaveValue('')
})

it('keeps an explicit group selection when the language changes', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true } })
  renderCreateDrawer()
  const user = await fillRequiredFields()

  const group = await screen.findByRole('combobox', { name: 'Group' })
  await waitFor(() => expect(group).toHaveValue('default'))
  await user.click(group)
  await user.click(await screen.findByRole('option', { name: /^vip/ }))
  expect(group).toHaveValue('vip')

  await act(async () => {
    await i18next.changeLanguage('zh')
  })
  expect(group).toHaveValue('vip')

  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(post).toHaveBeenCalled())
  expect(submittedPayload(post).group).toBe('vip')
})

it('ignores a late post-quota refresh after switching to create mode', async () => {
  const staleUser: User = {
    id: 2,
    username: 'stale-user',
    display_name: 'Stale user',
    role: 1,
    status: 1,
    quota: 0,
    used_quota: 0,
    request_count: 0,
    group: 'vip',
  }
  useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role: 100 })
  let userRequests = 0
  let resolveRefresh: (value: { data: unknown }) => void = () => undefined
  const pendingRefresh = new Promise<{ data: unknown }>((resolve) => {
    resolveRefresh = resolve
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/group/') {
      return { data: { success: true, data: ['default', 'vip'] } }
    }
    if (url === '/api/authz/catalog') {
      return { data: { success: true, data: { resources: [], roles: [] } } }
    }
    if (url === `/api/user/${staleUser.id}`) {
      userRequests += 1
      if (userRequests === 1) {
        return { data: { success: true, data: staleUser } }
      }
      return await pendingRefresh
    }
    return { data: { success: true, data: null } }
  })
  vi.spyOn(api, 'post').mockResolvedValue({ data: { success: true } })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const renderDrawer = (currentRow?: User) => (
    <QueryClientProvider client={client}>
      <UsersProvider>
        <UsersMutateDrawer
          open
          onOpenChange={() => undefined}
          currentRow={currentRow}
        />
      </UsersProvider>
    </QueryClientProvider>
  )
  const { rerender } = render(renderDrawer(staleUser))
  await waitFor(() =>
    expect(screen.getByLabelText('Username')).toHaveValue('stale-user')
  )

  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Adjust Quota' }))
  await user.type(await screen.findByRole('spinbutton'), '1')
  await user.click(screen.getByRole('button', { name: 'Confirm' }))
  await waitFor(() => expect(userRequests).toBe(2))

  rerender(renderDrawer())
  await waitFor(() => expect(screen.getByLabelText('Username')).toHaveValue(''))
  await act(async () => {
    resolveRefresh({ data: { success: true, data: staleUser } })
    await pendingRefresh
  })

  expect(screen.getByLabelText('Username')).toHaveValue('')
  expect(screen.getByLabelText('Password')).toHaveValue('')
  await waitFor(() =>
    expect(screen.getByRole('combobox', { name: 'Group' })).toHaveValue(
      'default'
    )
  )
})
