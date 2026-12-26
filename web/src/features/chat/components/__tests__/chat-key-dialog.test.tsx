import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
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
import type { Row } from '@tanstack/react-table'
import {
  act,
  render,
  renderHook,
  screen,
  waitFor,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import * as React from 'react'
import { beforeEach, expect, it, vi } from 'vitest'

import { ChatPresetsItem } from '@/components/layout/components/chat-presets-item'
import { SidebarProvider, SidebarMenu } from '@/components/ui/sidebar'
import { fetchTokenKey, getApiKey, getApiKeys } from '@/features/keys/api'
import { DataTableRowActions } from '@/features/keys/components/data-table-row-actions'
import { apiKeySchema, type ApiKey } from '@/features/keys/types'

import {
  fetchChatKeyOptions,
  useActiveChatKey,
} from '../../hooks/use-active-chat-key'

vi.mock('react', async (importOriginal) => {
  const react = await importOriginal<typeof React>()
  return { ...react }
})
const resolveRealKey = vi.hoisted(() => vi.fn())
vi.mock('@/features/keys/components/api-keys-provider', () => ({
  useApiKeys: () => ({ loadingKeys: {}, resolveRealKey }),
}))
vi.mock('@/hooks/use-status', () => ({ useStatus: () => ({ status: {} }) }))
vi.mock('@/features/keys/api', () => ({
  getApiKeys: vi.fn(),
  getApiKey: vi.fn(),
  fetchTokenKey: vi.fn(),
}))
const launch = vi.hoisted(() => ({ server: 'https://example.org', userId: 1 }))
vi.mock('@/stores/auth-store', () => ({ useAuthStore: () => launch.userId }))
vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  useLocation: () => '/chat/0',
}))
vi.mock('../../hooks/use-chat-presets', () => ({
  useChatPresets: () => ({
    chatPresets: [
      {
        id: '0',
        type: 'custom-protocol',
        name: 'Cindy',
        url: 'cindy://provider/import?v=1&data={cindyConfig}',
      },
      {
        id: '1',
        type: 'custom-protocol',
        name: 'AMA',
        url: 'ama://set-api-key?key={key}',
      },
      {
        id: '3',
        type: 'custom-protocol',
        name: 'Custom name',
        url: 'hermes://provider/import?v=1#{hermesConfig}',
      },
      { id: '2', type: 'custom-protocol', name: 'Help', url: 'demo://help' },
    ],
    serverAddress: launch.server,
  }),
}))

const key = apiKeySchema.parse({
  id: 7,
  name: 'Work',
  group: 'Team',
  key: 'masked-value',
  status: 1,
  remain_quota: 100,
  used_quota: 0,
  unlimited_quota: false,
  expired_time: -1,
  created_time: 0,
  accessed_time: 0,
  model_limits_enabled: false,
})

function page(items: ApiKey[], p = 1, total = items.length) {
  return {
    success: true,
    data: { items, page: p, page_size: items.length || 100, total },
  }
}

beforeEach(() => {
  launch.server = 'https://example.org'
  launch.userId = 1
  vi.mocked(getApiKeys).mockReset()
  vi.mocked(getApiKey)
    .mockReset()
    .mockImplementation(async (id) => ({
      success: true,
      data: { ...key, id },
    }))
  vi.mocked(fetchTokenKey)
    .mockReset()
    .mockResolvedValue({ success: true, data: { key: 'demo-choice' } })
})

function setup() {
  const open = vi.spyOn(window, 'open').mockReturnValue(null)
  const client = new QueryClient()
  const view = () => (
    <QueryClientProvider client={client}>
      <SidebarProvider>
        <SidebarMenu>
          <ChatPresetsItem item={{ type: 'chat-presets', title: 'Chat' }} />
        </SidebarMenu>
      </SidebarProvider>
    </QueryClientProvider>
  )
  const { rerender } = render(view())
  return {
    open,
    user: userEvent.setup(),
    client,
    refresh: () => rerender(view()),
  }
}

it('asks before revealing one of two identically named keys on different pages', async () => {
  vi.mocked(getApiKeys)
    .mockResolvedValueOnce(page([key], 1, 2))
    .mockResolvedValueOnce(page([{ ...key, id: 8 }], 2, 2))
  const { user, open, client } = setup()
  await user.click(screen.getByText('Cindy'))
  await user.click(await screen.findByRole('button', { name: 'Share API key' }))
  expect(await screen.findByRole('dialog')).not.toHaveTextContent(key.key)
  expect(fetchTokenKey).not.toHaveBeenCalled()
  expect(open).not.toHaveBeenCalled()
  await user.click(screen.getByRole('button', { name: /Work.*Team.*#8/ }))
  await waitFor(() => expect(open).toHaveBeenCalledTimes(1))
  expect(fetchTokenKey).toHaveBeenCalledExactlyOnceWith(8)
  expect(open.mock.calls[0][0]).toMatch(/^cindy:\/\/provider\/import/)
  expect(JSON.stringify(client.getQueriesData({}))).not.toContain('demo-choice')
  vi.mocked(getApiKeys).mockResolvedValue(page([key, { ...key, id: 8 }]))
  await user.click(screen.getByText('Cindy'))
  await user.click(await screen.findByRole('button', { name: 'Share API key' }))
  expect(await screen.findByRole('dialog')).toBeVisible()
  expect(fetchTokenKey).toHaveBeenCalledTimes(1)
})

it.each([
  ['Cindy', 'Cindy'],
  ['Custom name', 'Hermes'],
])(
  'requires explicit consent for %s before reading any key',
  async (label, app) => {
    vi.mocked(getApiKeys).mockResolvedValue(page([key]))
    const { open, user } = setup()
    await user.click(screen.getByText(label))
    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toHaveTextContent(app)
    expect(dialog).toHaveTextContent('https://example.org')
    expect(dialog).not.toHaveTextContent(key.key)
    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(getApiKeys).not.toHaveBeenCalled()
    expect(fetchTokenKey).not.toHaveBeenCalled()
    expect(open).not.toHaveBeenCalled()
    await user.click(screen.getByText(label))
    await user.click(
      await screen.findByRole('button', { name: 'Share API key' })
    )
    await waitFor(() => expect(open).toHaveBeenCalledTimes(1))
    expect(open.mock.calls[0][0]).toMatch(
      new RegExp(`^${app.toLowerCase()}://provider/import`)
    )
    expect(fetchTokenKey).toHaveBeenCalledExactlyOnceWith(7)
  }
)

it.each(['server', 'account'])(
  'cancels the sidebar click on %s change without starting another lookup',
  async (change) => {
    vi.mocked(getApiKeys).mockResolvedValue(page([key]))
    let finish!: () => void
    vi.mocked(fetchTokenKey).mockReturnValueOnce(
      new Promise((resolve) => {
        finish = () => resolve({ success: true, data: { key: 'stale' } })
      })
    )
    const { open, user, refresh } = setup()
    await user.click(screen.getByText('AMA'))
    await waitFor(() => expect(fetchTokenKey).toHaveBeenCalledTimes(1))
    if (change === 'server') launch.server = 'https://new.example.org'
    else launch.userId = 2
    refresh()
    await act(async () => finish())
    expect(getApiKeys).toHaveBeenCalledTimes(1)
    expect(open).not.toHaveBeenCalled()
    await user.click(screen.getByText('AMA'))
    await waitFor(() => expect(open).toHaveBeenCalledTimes(1))
    expect(getApiKeys).toHaveBeenCalledTimes(2)
  }
)

it('dismisses approval if the gateway changes before confirmation', async () => {
  const { user, refresh } = setup()
  await user.click(screen.getByText('Cindy'))
  expect(await screen.findByRole('alertdialog')).toBeVisible()
  launch.server = 'https://new.example.org'
  refresh()
  expect(screen.queryByRole('alertdialog')).toBeNull()
  expect(getApiKeys).not.toHaveBeenCalled()
})

it('requires approval on the key row and shares only the clicked key', async () => {
  const open = vi.spyOn(window, 'open').mockReturnValue(null)
  const user = userEvent.setup()
  const row = { original: { ...key, id: 42 } } as Row<ApiKey>
  render(<DataTableRowActions row={row} />)
  await user.click(screen.getByRole('button', { name: 'Open menu' }))
  const submenu = await screen.findByRole('menuitem', { name: 'Chat' })
  act(() => submenu.focus())
  await user.keyboard('{ArrowRight}')
  const item = await screen.findByRole('menuitem', { name: 'Cindy' })
  act(() => item.focus())
  await user.keyboard('{Enter}')
  expect(await screen.findByRole('alertdialog')).toHaveTextContent('Cindy')
  expect(resolveRealKey).not.toHaveBeenCalled()
  expect(fetchTokenKey).not.toHaveBeenCalled()
  await user.click(screen.getByRole('button', { name: 'Share API key' }))
  await waitFor(() => expect(open).toHaveBeenCalledTimes(1))
  expect(getApiKeys).not.toHaveBeenCalled()
  expect(fetchTokenKey).toHaveBeenCalledExactlyOnceWith(42)
})

it.each([1, 2])(
  'requires a choice when only page %i returned a usable key',
  async (usablePage) => {
    // A key on an earlier page can change status without changing totals or IDs.
    vi.mocked(getApiKeys)
      .mockResolvedValueOnce(
        page([{ ...key, status: usablePage === 1 ? 1 : 2 }], 1, 2)
      )
      .mockResolvedValueOnce(
        page([{ ...key, id: 8, status: usablePage === 2 ? 1 : 2 }], 2, 2)
      )
    const { open, user } = setup()
    await user.click(screen.getByText('AMA'))
    expect(await screen.findByRole('dialog')).toBeVisible()
    expect(getApiKey).not.toHaveBeenCalled()
    expect(fetchTokenKey).not.toHaveBeenCalled()
    expect(open).not.toHaveBeenCalled()
    const id = usablePage === 1 ? 7 : 8
    await user.click(
      screen.getByRole('button', { name: new RegExp(`Work.*Team.*#${id}`) })
    )
    await waitFor(() => expect(open).toHaveBeenCalledTimes(1))
    expect(fetchTokenKey).toHaveBeenCalledExactlyOnceWith(id)
  }
)

it('skips the picker for a single usable key, including other clients', async () => {
  vi.mocked(getApiKeys).mockResolvedValue(
    page([
      { ...key, id: 1, status: 2 },
      { ...key, id: 2, status: 3 },
      { ...key, id: 3, status: 4 },
      { ...key, id: 4, expired_time: 1 },
      { ...key, id: 5, remain_quota: 0 },
      key,
    ])
  )
  const { open, user } = setup()
  await user.click(screen.getByText('AMA'))
  await waitFor(() =>
    expect(open).toHaveBeenCalledWith(
      'ama://set-api-key?key=sk-demo-choice',
      '_blank',
      'noopener'
    )
  )
  expect(fetchTokenKey).toHaveBeenCalledExactlyOnceWith(7)
  expect(screen.queryByRole('dialog')).toBeNull()
})

it('cancels without revealing a secret and skips lookups for keyless links', async () => {
  vi.mocked(getApiKeys).mockResolvedValue(page([key, { ...key, id: 8 }]))
  const { open, user } = setup()
  await user.click(screen.getByText('Help'))
  expect(getApiKeys).not.toHaveBeenCalled()
  expect(open).toHaveBeenCalledExactlyOnceWith(
    'demo://help',
    '_blank',
    'noopener'
  )
  await user.click(screen.getByText('AMA'))
  await user.click(await screen.findByRole('button', { name: 'Cancel' }))
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(fetchTokenKey).not.toHaveBeenCalled()
  expect(open).toHaveBeenCalledTimes(1)
})

it('does not guess a key on an empty list or incomplete pagination', async () => {
  vi.mocked(getApiKeys)
    .mockResolvedValueOnce(page([]))
    .mockResolvedValueOnce(page([key], 1, 2))
    .mockResolvedValueOnce({ success: false })
  await expect(fetchChatKeyOptions()).rejects.toThrow()
  await expect(fetchChatKeyOptions()).rejects.toThrow()
  expect(fetchTokenKey).not.toHaveBeenCalled()
})

it('discards a late result on web preset changes and never falls back on failure', async () => {
  vi.mocked(getApiKeys).mockResolvedValue(page([key, { ...key, id: 8 }]))
  let finishFirst: () => void = () => {
    throw new Error('Missing request')
  }
  const first = new Promise<Awaited<ReturnType<typeof fetchTokenKey>>>(
    (resolve) => {
      finishFirst = () =>
        resolve({ success: true, data: { key: 'demo-stale' } })
    }
  )
  vi.mocked(fetchTokenKey)
    .mockReturnValueOnce(first)
    .mockResolvedValueOnce({ success: false })
  const { result, rerender } = renderHook(
    (id: string) =>
      useActiveChatKey(
        {
          id,
          name: id,
          type: 'web',
          url: 'https://example.org/#{key}',
        },
        'https://example.org'
      ),
    { initialProps: '1' }
  )
  await waitFor(() => expect(result.current.picker).toBeDefined())
  const picker = result.current.picker
  if (!picker) throw new Error('Expected key options')
  act(() => {
    picker.select(picker.choices[0])
    picker.select(picker.choices[1])
  })
  await waitFor(() => expect(fetchTokenKey).toHaveBeenCalledExactlyOnceWith(7))
  rerender('2')
  await act(async () => finishFirst())
  await waitFor(() => expect(result.current.picker).toBeDefined())
  expect(result.current.data).toBeUndefined()
  const next = result.current.picker
  if (!next) throw new Error('Expected key options')
  act(() => next.select(next.choices[1]))
  await waitFor(() => expect(result.current.error).toBeDefined())
  expect(result.current.data).toBeUndefined()
  expect(fetchTokenKey).toHaveBeenCalledTimes(2)
  expect(fetchTokenKey).toHaveBeenLastCalledWith(8)
})

it('ignores a late callback after changing the import server', async () => {
  vi.mocked(getApiKeys).mockResolvedValue(page([key]))
  let resolveOld!: (value: Awaited<ReturnType<typeof fetchTokenKey>>) => void
  vi.mocked(fetchTokenKey).mockReturnValueOnce(
    new Promise((resolve) => {
      resolveOld = resolve
    })
  )
  const onComplete = vi.fn()
  const { rerender } = renderHook(
    (server: string) =>
      useActiveChatKey(
        {
          id: '1',
          name: 'AMA',
          type: 'custom-protocol',
          url: 'ama://set-api-key?key={key}',
        },
        server,
        onComplete
      ),
    { initialProps: 'https://old.example.org' }
  )
  await waitFor(() => expect(fetchTokenKey).toHaveBeenCalledTimes(1))
  rerender('https://new.example.org')
  await waitFor(() => expect(onComplete).toHaveBeenCalledTimes(1))
  await act(async () =>
    resolveOld({ success: true, data: { key: 'demo-stale' } })
  )
  expect(onComplete).toHaveBeenCalledExactlyOnceWith({ data: 'sk-demo-choice' })
})

it.each([
  ['metadata', 'cancel'],
  ['metadata', 'unmount'],
  ['secret', 'cancel'],
  ['secret', 'unmount'],
] as const)(
  'rejects stale %s completion after %s but before passive cleanup',
  async (phase, transition) => {
    vi.mocked(getApiKeys).mockResolvedValue(page([key]))
    let resolveOld!: () => void
    if (phase === 'metadata') {
      vi.mocked(getApiKey).mockReturnValueOnce(
        new Promise((resolve) => {
          resolveOld = () => resolve({ success: true, data: key })
        })
      )
    } else {
      vi.mocked(fetchTokenKey).mockReturnValueOnce(
        new Promise((resolve) => {
          resolveOld = () => resolve({ success: true, data: { key: 'stale' } })
        })
      )
    }
    // Hold passive cleanup until the old request resolves after the commit.
    const registerPassive = React.useEffect
    const cleanups: Array<() => void> = []
    const passive = vi
      .spyOn(React, 'useEffect')
      .mockImplementation((effect, deps) =>
        registerPassive(() => {
          const cleanup = effect()
          if (cleanup) {
            return () => {
              cleanups.push(cleanup)
            }
          }
        }, deps)
      )
    const onComplete = vi.fn()
    try {
      const { rerender, unmount } = renderHook(
        (enabled: boolean) =>
          useActiveChatKey(
            enabled
              ? {
                  id: '1',
                  name: 'AMA',
                  type: 'custom-protocol',
                  url: 'ama://set-api-key?key={key}',
                }
              : undefined,
            'https://example.org',
            onComplete
          ),
        { initialProps: true }
      )
      const pending = phase === 'secret' ? fetchTokenKey : getApiKey
      await waitFor(() => expect(pending).toHaveBeenCalledTimes(1))
      if (transition === 'unmount') unmount()
      else rerender(false)
      expect(cleanups.length).toBeGreaterThan(0)
      await act(async () => resolveOld())
      expect(fetchTokenKey).toHaveBeenCalledTimes(phase === 'secret' ? 1 : 0)
      expect(onComplete).not.toHaveBeenCalled()
    } finally {
      passive.mockRestore()
      for (const cleanup of cleanups) cleanup()
    }
  }
)

it.each([true, false])(
  'uses fresh expiry after the picker was left open (renewed: %s)',
  async (renewed) => {
    const expiry = Math.floor(Date.now() / 1000) + 60
    vi.mocked(getApiKeys).mockResolvedValue(
      page([key, { ...key, id: 8, expired_time: expiry }])
    )
    vi.mocked(getApiKey).mockResolvedValue({
      success: true,
      data: { ...key, id: 8, expired_time: renewed ? expiry + 3600 : expiry },
    })
    const { result } = renderHook(() =>
      useActiveChatKey(
        {
          id: '1',
          name: 'Chat',
          type: 'web',
          url: 'https://example.org/#{key}',
        },
        'https://example.org'
      )
    )
    await waitFor(() => expect(result.current.picker).toBeDefined())
    const picker = result.current.picker
    if (!picker) throw new Error('Expected key options')
    vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 120000)
    act(() => picker.select(picker.choices[1]))
    await waitFor(() => expect(result.current.isPending).toBe(false))
    expect(getApiKey).toHaveBeenCalledExactlyOnceWith(8)
    if (renewed) {
      expect(fetchTokenKey).toHaveBeenCalledExactlyOnceWith(8)
      expect(result.current.data).toBe('sk-demo-choice')
    } else {
      expect(result.current.error).toBeDefined()
      expect(fetchTokenKey).not.toHaveBeenCalled()
    }
  }
)

it.each([100, 101])(
  'requests pages of 100 and returns all %i keys in order',
  async (total) => {
    const keys = Array.from({ length: total }, (_, i) => ({
      ...key,
      id: i + 1,
    }))
    vi.mocked(getApiKeys).mockResolvedValueOnce(
      page(keys.slice(0, 100), 1, total)
    )
    if (total > 100) {
      vi.mocked(getApiKeys).mockResolvedValueOnce({
        success: true,
        data: { items: keys.slice(100), page: 2, page_size: 100, total },
      })
    }
    const { choices, singlePage } = await fetchChatKeyOptions()
    expect(getApiKeys).toHaveBeenCalledTimes(total === 100 ? 1 : 2)
    expect(getApiKeys).toHaveBeenNthCalledWith(1, { p: 1, size: 100 })
    if (total > 100) {
      expect(getApiKeys).toHaveBeenNthCalledWith(2, { p: 2, size: 100 })
    }
    expect(singlePage).toBe(total === 100)
    expect(choices.map((option) => option.id)).toEqual(
      keys.map((item) => item.id)
    )
    expect(fetchTokenKey).not.toHaveBeenCalled()
  }
)

it('restarts from page one if a deletion shifts a second usable key off the last page', async () => {
  vi.mocked(getApiKeys)
    .mockResolvedValueOnce(page([key, { ...key, id: 6, status: 2 }], 1, 3))
    .mockResolvedValueOnce({
      success: true,
      data: { items: [], page: 2, page_size: 2, total: 2 },
    })
    .mockResolvedValueOnce(page([key, { ...key, id: 5 }]))
  const { choices } = await fetchChatKeyOptions()
  expect(choices.map((k) => k.id)).toEqual([7, 5])
  expect(fetchTokenKey).not.toHaveBeenCalled()
})

it('fails closed when the list keeps changing', async () => {
  vi.mocked(getApiKeys).mockImplementation(async (params) =>
    params?.p === 1 ? page([key], 1, 2) : page([{ ...key, id: 6 }], 2, 3)
  )
  await expect(fetchChatKeyOptions()).rejects.toThrow()
  expect(getApiKeys).toHaveBeenCalledTimes(4)
  expect(fetchTokenKey).not.toHaveBeenCalled()
})

it.each([
  ['disabled', { status: 2 }],
  ['exhausted', { remain_quota: 0 }],
  ['expired', { expired_time: 1 }],
  ['replaced', { id: 9 }],
] as const)(
  'does not reveal a key that was %s while choosing',
  async (_, change) => {
    vi.mocked(getApiKeys).mockResolvedValue(page([key, { ...key, id: 8 }]))
    vi.mocked(getApiKey).mockResolvedValue({
      success: true,
      data: { ...key, ...change },
    })
    const { result } = renderHook(() =>
      useActiveChatKey(
        {
          id: '1',
          name: 'Chat',
          type: 'web',
          url: 'https://example.org/#{key}',
        },
        'https://example.org'
      )
    )
    await waitFor(() => expect(result.current.picker).toBeDefined())
    const picker = result.current.picker
    if (!picker) throw new Error('Expected key options')
    act(() => picker.select(picker.choices[0]))
    await waitFor(() =>
      expect(result.current.error || result.current.data).toBeDefined()
    )
    expect(fetchTokenKey).not.toHaveBeenCalled()
    expect(result.current.error).toBeDefined()
  }
)

it('does not reveal a single key after a failed metadata refresh', async () => {
  vi.mocked(getApiKeys).mockResolvedValue(page([key]))
  vi.mocked(getApiKey).mockResolvedValue({ success: false })
  const { result } = renderHook(() =>
    useActiveChatKey(
      { id: '1', name: 'Chat', type: 'web', url: 'https://example.org/#{key}' },
      'https://example.org'
    )
  )
  await waitFor(() =>
    expect(result.current.error || result.current.data).toBeDefined()
  )
  expect(fetchTokenKey).not.toHaveBeenCalled()
  expect(result.current.error).toBeDefined()
})
