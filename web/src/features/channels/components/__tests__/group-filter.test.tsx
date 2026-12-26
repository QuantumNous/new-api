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
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import type { Channel } from '../../types'
import { ChannelsProvider } from '../channels-provider'
import { ChannelsTable } from '../channels-table'

// "image" doubles as a pricing unit key ("$/张"); a group with that name must
// still render as its raw name.
const i18n = createInstance()
await i18n.init({
  lng: 'zh',
  resources: {
    zh: { translation: { image: '张', 'All Groups': '全部分组' } },
  },
  initAsync: false,
})
const clients: QueryClient[] = []

const imageChannel: Channel = {
  id: 3,
  type: 1,
  key: '',
  status: 1,
  name: 'prod',
  created_time: 0,
  test_time: 0,
  response_time: 0,
  other: '',
  balance: 0,
  balance_updated_time: 0,
  models: 'gpt-4o',
  group: 'image',
  used_quota: 0,
  other_info: '',
  remark: '',
  max_input_tokens: 0,
  channel_info: {
    is_multi_key: false,
    multi_key_size: 0,
    multi_key_polling_index: 0,
    multi_key_mode: 'random',
  },
  settings: '{}',
}

beforeEach(() => {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  localStorage.clear()
})

afterEach(() => {
  localStorage.clear()
  clients.splice(0).forEach((client) => client.clear())
  vi.restoreAllMocks()
})

async function renderChannels() {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/group/') {
      return { data: { success: true, data: ['default', 'image'] } }
    }
    return {
      data: {
        success: true,
        data: { items: [imageChannel], total: 1, type_counts: {} },
      },
    }
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const channelsRoute = createRoute({
    getParentRoute: () => auth,
    path: 'channels/',
    component: () => (
      <ChannelsProvider>
        <ChannelsTable />
      </ChannelsProvider>
    ),
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([channelsRoute])]),
    history: createMemoryHistory({ initialEntries: ['/channels/'] }),
  })
  await router.load()
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </I18nextProvider>
  )
  expect((await screen.findAllByText('prod')).length).toBeGreaterThan(0)
  return { get, router }
}

// The Group column header is a sort menu with the same name; the filter chip
// is the one that opens a dialog.
function getGroupFilterTrigger() {
  const trigger = screen
    .getAllByRole('button', { name: /^Group/ })
    .find((button) => button.getAttribute('aria-haspopup') === 'dialog')
  expect(trigger).toBeDefined()
  return trigger as HTMLElement
}

function lastGroupParam(get: ReturnType<typeof vi.spyOn>) {
  const params = get.mock.lastCall?.[1] as
    | { params?: { group?: string } }
    | undefined
  return params?.params?.group
}

it('shows a channel group named "image" verbatim in the filter and searches that group', async () => {
  const user = userEvent.setup()
  const { get, router } = await renderChannels()

  await user.click(getGroupFilterTrigger())
  expect(
    await screen.findByRole('option', { name: '全部分组' })
  ).toBeInTheDocument()
  const option = screen.getByRole('option', { name: 'image' })
  expect(within(option).getByTitle('image')).toHaveTextContent('image')
  expect(screen.queryByRole('option', { name: '张' })).not.toBeInTheDocument()
  await user.click(option)

  await waitFor(() =>
    expect(router.state.location.search).toMatchObject({ group: ['image'] })
  )
  await waitFor(() => expect(lastGroupParam(get)).toBe('image'))
  expect(getGroupFilterTrigger()).toHaveTextContent('image')
  expect(getGroupFilterTrigger()).not.toHaveTextContent('张')
})

it('keeps masked channel groups distinct and out of item identity and search while hidden', async () => {
  const user = userEvent.setup()
  const { router } = await renderChannels()

  await user.click(screen.getByRole('button', { name: 'Hide' }))
  await user.click(getGroupFilterTrigger())
  const masked = await screen.findAllByRole('option', { name: '••••' })
  expect(masked).toHaveLength(2)
  for (const option of masked) {
    expect(option.getAttribute('data-value')).not.toMatch(/default|image/)
  }
  expect(masked[0]).toHaveAttribute('aria-selected', 'false')
  expect(masked[1]).toHaveAttribute('aria-selected', 'false')

  await user.keyboard('{ArrowDown}{ArrowDown}')
  expect(masked[0]).toHaveAttribute('aria-selected', 'false')
  expect(masked[1]).toHaveAttribute('aria-selected', 'true')
  await user.keyboard('{Enter}')
  await waitFor(() =>
    expect(router.state.location.search).toMatchObject({ group: ['image'] })
  )

  await user.type(screen.getByPlaceholderText('Group'), 'image')
  expect(screen.queryByRole('option', { name: '••••' })).not.toBeInTheDocument()
})
