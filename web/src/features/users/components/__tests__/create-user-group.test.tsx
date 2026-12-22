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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { UsersMutateDrawer } from '../users-mutate-drawer'
import { UsersProvider } from '../users-provider'

function renderCreateDrawer(availableGroups = ['default', 'vip', 'internal']) {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role: 100 })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/group/') {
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
}

async function fillRequiredFields() {
  const user = userEvent.setup()
  await user.type(await screen.findByLabelText('Username'), 'new-user')
  await user.type(screen.getByLabelText('Password'), 'new-user-password')
  return user
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
})

it('creates a user with the selected group and keeps quota adjustments update-only', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true } })
  renderCreateDrawer()
  const user = await fillRequiredFields()

  const group = await screen.findByRole('combobox', { name: 'Group' })
  expect(group).toHaveValue('default')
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

  await screen.findByRole('combobox', { name: 'Group' })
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
  await waitFor(() => expect(group).toHaveValue(''))
  await user.click(screen.getByRole('button', { name: 'Save changes' }))

  await waitFor(() => expect(post).toHaveBeenCalled())
  const payload = post.mock.calls[0][1] as Record<string, unknown>
  expect(payload).toMatchObject({ username: 'new-user', role: 1 })
  expect(payload.group).toBeUndefined()
})
