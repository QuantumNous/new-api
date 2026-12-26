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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { fetchTokenKey, getApiKey, getApiKeys } from '@/features/keys/api'
import { apiKeySchema } from '@/features/keys/types'
import { Route } from '@/routes/_authenticated/chat2link'

const { navigate, presets } = vi.hoisted(() => ({
  navigate: vi.fn(),
  presets: [{ id: '0', type: 'web', name: 'Web', url: '' }],
}))
vi.mock('@tanstack/react-router', async (original) => ({
  ...(await original<typeof import('@tanstack/react-router')>()),
  useNavigate: () => navigate,
}))
vi.mock('@/stores/auth-store', () => ({ useAuthStore: () => 1 }))
vi.mock('../../hooks/use-chat-presets', () => ({
  useChatPresets: () => ({
    chatPresets: presets,
    serverAddress: 'https://example.org',
  }),
}))
vi.mock('@/features/keys/api', () => ({
  getApiKeys: vi.fn(),
  getApiKey: vi.fn(),
  fetchTokenKey: vi.fn(),
}))

const key = apiKeySchema.parse({
  id: 7,
  name: 'Work',
  key: 'masked',
  status: 1,
  remain_quota: 0,
  unlimited_quota: true,
  used_quota: 0,
  expired_time: -1,
  created_time: 0,
  accessed_time: 0,
  model_limits_enabled: false,
})
const Page = Route.options.component
function openPage(path: string) {
  if (!Page) throw new Error('Missing chat redirect route')
  presets[0].url = window.location.origin + path
  render(<Page />)
}
beforeEach(() => {
  vi.mocked(getApiKeys).mockResolvedValue({
    success: true,
    data: {
      items: [key, { ...key, id: 8 }],
      page: 1,
      page_size: 100,
      total: 2,
    },
  })
  vi.mocked(getApiKey).mockResolvedValue({
    success: true,
    data: { ...key, id: 8 },
  })
  vi.mocked(fetchTokenKey).mockResolvedValue({
    success: true,
    data: { key: 'demo-picked' },
  })
})
afterEach(() => {
  window.history.replaceState(null, '', '/')
})

it('waits for the selected key before redirecting', async () => {
  const user = userEvent.setup()
  openPage('/#{key}')
  await screen.findByRole('dialog')
  expect(navigate).not.toHaveBeenCalled()
  expect(window.location.hash).toBe('')
  expect(fetchTokenKey).not.toHaveBeenCalled()
  await user.click(screen.getByRole('button', { name: /#8/ }))
  await waitFor(() => expect(window.location.hash).toBe('#sk-demo-picked'))
  expect(fetchTokenKey).toHaveBeenCalledExactlyOnceWith(8)
})

it('returns to the dashboard without revealing a key on cancel', async () => {
  const user = userEvent.setup()
  openPage('/#{key}')
  await user.click(await screen.findByRole('button', { name: 'Cancel' }))
  expect(navigate).toHaveBeenCalledExactlyOnceWith({ to: '/dashboard' })
  expect(fetchTokenKey).not.toHaveBeenCalled()
})

it('redirects keyless links without reading keys', () => {
  openPage('/#help')
  expect(window.location.hash).toBe('#help')
  expect(getApiKeys).not.toHaveBeenCalled()
})

it.each(['/{hermesConfig}', '/{cindyConfig}'])(
  'reports an invalid %s web link and exits the spinner',
  (path) => {
    const show = vi.spyOn(toast, 'error')
    openPage(path)
    expect(navigate).toHaveBeenCalledWith({ to: '/keys' })
    expect(show).toHaveBeenCalled()
    expect(getApiKeys).not.toHaveBeenCalled()
  }
)
