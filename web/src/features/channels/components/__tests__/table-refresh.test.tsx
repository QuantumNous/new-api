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
import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { toIntlLocale } from '@/i18n/languages'
import { api } from '@/lib/api'
import { formatNumber } from '@/lib/format'

import type { Channel } from '../../types'
import { ChannelsPrimaryButtons } from '../channels-primary-buttons'
import { ChannelsProvider } from '../channels-provider'
import { ChannelsTable } from '../channels-table'

const i18n = createInstance()
await i18n.init({
  lng: 'en',
  resources: { en: { translation: {} } },
  initAsync: false,
})
const clients: QueryClient[] = []

function channel(name: string): Channel {
  return {
    id: 3,
    type: 1,
    key: '',
    status: 1,
    name,
    created_time: 0,
    test_time: 0,
    response_time: 0,
    other: '',
    balance: 0,
    balance_updated_time: 0,
    models: 'gpt-4o',
    group: 'vip',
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
}

beforeEach(() => {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  localStorage.clear()
})

afterEach(() => {
  cleanup()
  localStorage.clear()
  clients.splice(0).forEach((client) => client.clear())
  vi.restoreAllMocks()
})

async function renderChannelsPage(
  searchGate: () => Promise<void> = async () => {},
  items: Channel[] = [channel('prod')]
) {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/channel/search') {
      await searchGate()
      return {
        data: {
          success: true,
          data: { items, total: items.length, type_counts: {} },
        },
      }
    }
    return { data: { success: true, data: ['vip'] } }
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
        <ChannelsPrimaryButtons />
        <ChannelsTable />
      </ChannelsProvider>
    ),
  })
  const initialEntry =
    '/channels/?filter=prod&group=%5B%22vip%22%5D&status=%5B%22enabled%22%5D&model=gpt-4o'
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([channelsRoute])]),
    history: createMemoryHistory({ initialEntries: [initialEntry] }),
  })
  await router.load()
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </I18nextProvider>
  )
  await screen.findAllByText(items[0].tag || items[0].name)
  return get
}

it('refetches the channel list with the current filters and marks Refresh busy while it runs', async () => {
  let gate = Promise.resolve()
  const get = await renderChannelsPage(() => gate)
  const searchCalls = () =>
    get.mock.calls.filter(([url]) => url === '/api/channel/search')
  const refresh = screen.getByRole('button', { name: 'Refresh' })
  expect(searchCalls()).toHaveLength(1)
  expect(refresh).toHaveAttribute('aria-busy', 'false')

  let release!: () => void
  gate = new Promise((resolve) => {
    release = resolve
  })
  refresh.focus()
  await userEvent.setup().keyboard('{Enter}')

  await waitFor(() => expect(searchCalls()).toHaveLength(2))
  expect(searchCalls()[1][1]?.params).toEqual(searchCalls()[0][1]?.params)
  expect(refresh).toHaveAttribute('aria-busy', 'true')
  release()
  await waitFor(() => expect(refresh).toHaveAttribute('aria-busy', 'false'))
})

it('keeps the disabled reason and available key count visible on the card while the table retains its own controls', async () => {
  const item = channel('prod')
  item.status = 3
  item.other_info = JSON.stringify({ status_reason: 'rate limit reached' })
  item.channel_info = {
    ...item.channel_info,
    is_multi_key: true,
    multi_key_size: 4,
    multi_key_status_list: { '1': 2 },
  }
  const user = userEvent.setup()
  await renderChannelsPage(undefined, [item])
  const card = within(screen.getByRole('article'))
  expect(card.getByRole('button', { name: 'Manage Keys 3/4' })).toBeVisible()
  await user.click(card.getByRole('button', { name: 'Auto Disabled' }))
  expect(await screen.findByText(/rate limit reached/)).toBeVisible()
  await user.keyboard('{Escape}')
  const update = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true } })
  await user.click(card.getByRole('button', { name: 'Enable' }))
  expect(update).toHaveBeenCalledWith(
    '/api/channel/3/status',
    { status: 1 },
    expect.anything()
  )
  await user.click(screen.getByRole('button', { name: 'Table view' }))
  const table = within(await screen.findByRole('table'))
  expect(table.getByText('Auto Disabled (3/4)')).toBeVisible()
  expect(table.getByRole('button', { name: 'Enable' })).toBeEnabled()
  expect(table.getByRole('button', { name: 'Edit' })).toBeEnabled()
  expect(screen.queryByRole('article')).not.toBeInTheDocument()
})

it('shows enabled keys, lets users inspect all groups and models and masks the card through the toolbar', async () => {
  const item = channel('prod')
  item.group = 'default,vip,work'
  item.models = 'gpt-4o, gpt-4.1'
  item.channel_info = {
    ...item.channel_info,
    is_multi_key: true,
    multi_key_size: 2,
  }
  const user = userEvent.setup()
  await renderChannelsPage(undefined, [item])
  const card = within(screen.getByRole('article'))
  expect(card.getByText('2/2')).toBeVisible()
  expect(
    card.getByText('default').closest('[data-slot="status-badge"]')
  ).toBeVisible()
  expect(
    card.getByText('Enabled').closest('[data-slot="status-badge"]')
  ).toBeVisible()
  expect(card.getByRole('button', { name: 'Edit' })).toBeVisible()
  expect(card.getByRole('button', { name: 'Test Connection' })).toBeVisible()
  expect(
    card.getByRole('button', { name: 'Test Channel Connection' })
  ).toBeEnabled()
  expect(card.getByRole('button', { name: 'Disable' })).toBeEnabled()
  expect(card.getByText('Used')).toBeVisible()
  expect(card.getByText('Remaining')).toBeVisible()
  expect(card.queryByText('work')).not.toBeInTheDocument()
  await user.click(card.getByRole('button', { name: 'Show all groups' }))
  expect(await screen.findByText('work')).toBeVisible()
  await user.keyboard('{Escape}')
  await user.click(card.getByRole('button', { name: '2 models' }))
  expect(await screen.findByText('gpt-4.1')).toBeVisible()
  await user.keyboard('{Escape}')
  await user.click(screen.getByRole('button', { name: 'Hide' }))
  expect(card.queryByText('prod')).not.toBeInTheDocument()
  expect(card.queryByText('default')).not.toBeInTheDocument()
  expect(card.queryByText('3')).not.toBeInTheDocument()
  expect(card.getAllByText('••••').length).toBeGreaterThan(1)
})

it('distinguishes a sub-millisecond tag average from an untested tag', async () => {
  localStorage.setItem('enable-tag-mode', 'true')
  await renderChannelsPage(undefined, [
    { ...channel('first'), tag: 'measured', response_time: 1 },
    { ...channel('second'), id: 4, tag: 'measured' },
    { ...channel('third'), id: 5, tag: 'measured' },
    { ...channel('fourth'), id: 6, tag: 'untested' },
  ])
  expect(screen.getByText('<1ms')).toBeVisible()
  expect(screen.getByText('Not tested')).toBeVisible()
})

it('expands a tag across the grid and preserves the tag actions and child selection', async () => {
  localStorage.setItem('enable-tag-mode', 'true')
  const user = userEvent.setup()
  await renderChannelsPage(undefined, [
    { ...channel('prod'), tag: 'primary' },
    { ...channel('backup'), id: 4, tag: 'primary', status: 2 },
  ])
  const trigger = screen.getByRole('button', { name: 'primary' })
  expect(trigger).toHaveAttribute('aria-expanded', 'false')
  expect(screen.getByText('1 / 2 channels enabled')).toBeVisible()
  expect(screen.queryByText('backup')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Edit Tag' })).toBeEnabled()
  const routing = within(screen.getByRole('group', { name: 'Routing details' }))
  expect(
    routing.getByRole('button', { name: 'Increase Priority' })
  ).toBeEnabled()
  expect(routing.getByRole('button', { name: 'Increase Weight' })).toBeEnabled()
  await user.click(trigger)
  expect(trigger).toHaveAttribute('aria-expanded', 'true')
  expect(screen.getByText('backup')).toBeVisible()
  await user.click(screen.getByRole('switch', { name: 'Batch Operations' }))
  expect(screen.getAllByRole('checkbox', { name: 'Select row' })).toHaveLength(
    2
  )
  await user.click(trigger)
  expect(screen.queryByText('backup')).not.toBeInTheDocument()
})

it('shows the bulk toolbar when a phone user selects a card and lets them clear the selection', async () => {
  const original = window.matchMedia
  vi.spyOn(window, 'matchMedia').mockImplementation((query) => ({
    ...original(query),
    matches: query === '(max-width: 640px)',
  }))
  const user = userEvent.setup()
  await renderChannelsPage()
  await user.click(screen.getByRole('button', { name: 'More actions' }))
  await user.click(
    await screen.findByRole('menuitemcheckbox', { name: 'Batch Operations' })
  )
  await user.keyboard('{Escape}')
  await user.click(screen.getByRole('checkbox', { name: 'Select row' }))
  const toolbar = await screen.findByRole('toolbar', { name: /Bulk actions/ })
  expect(
    within(toolbar).getByRole('button', { name: 'Disable selected channels' })
  ).toBeVisible()
  await user.click(
    within(toolbar).getByRole('button', { name: 'Clear selection' })
  )
  expect(
    screen.queryByRole('toolbar', { name: /Bulk actions/ })
  ).not.toBeInTheDocument()
})

it('commits a typed priority once on Enter and discards a weight edit on Escape', async () => {
  const save = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const user = userEvent.setup()
  await renderChannelsPage(undefined, [
    { ...channel('prod'), priority: 42, weight: 5 },
  ])
  const card = within(screen.getByRole('article'))
  await user.click(card.getByRole('button', { name: 'Priority 42' }))
  const priority = card.getByRole('textbox', { name: 'Priority' })
  await user.clear(priority)
  await user.type(priority, '-4{Enter}')
  expect(save).toHaveBeenCalledWith(
    '/api/channel/',
    { id: 3, priority: -4 },
    expect.anything()
  )
  await user.click(card.getByRole('button', { name: 'Weight 5' }))
  const weight = card.getByRole('textbox', { name: 'Weight' })
  await user.clear(weight)
  await user.type(weight, '10{Escape}')
  expect(card.getByRole('button', { name: 'Weight 5' })).toBeVisible()
  expect(save).toHaveBeenCalledTimes(1)
})

it('updates key availability when switching interface languages and falls back for an invalid locale', async () => {
  const item = channel('prod')
  item.channel_info = {
    ...item.channel_info,
    is_multi_key: true,
    multi_key_size: 1201,
    multi_key_status_list: { '0': 2 },
  }
  await renderChannelsPage(undefined, [item])
  try {
    for (const language of [
      'zhCN',
      'zhTW',
      'en',
      'ja',
      'fr',
      'ru',
      'vi',
      'invalid_locale',
    ]) {
      await act(async () => {
        await i18n.changeLanguage(language)
      })
      const locale = toIntlLocale(language)
      const count = `${formatNumber(1200, locale)}/${formatNumber(1201, locale)}`
      expect(
        screen.getByRole('button', { name: `Manage Keys ${count}` }).textContent
      ).toBe(count)
    }
  } finally {
    await act(async () => {
      await i18n.changeLanguage('en')
    })
  }
})
