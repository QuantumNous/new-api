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
import { render, screen } from '@testing-library/react'
import { beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { LogStatCards } from '../log-stat-cards'

const QUOTA_ITEMS = [
  {
    created_at: Math.floor(Date.now() / 1000),
    quota: 1250000, // 2.5 USD at 500000 quota units per USD
    count: 2,
    token_used: 100,
  },
]

function getGuantouIcons(container: HTMLElement): Element[] {
  return [...container.querySelectorAll('img[src="/guantou-coin.svg"]')]
}

beforeEach(() => {
  window.localStorage.clear()
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'models-user',
    role: 1,
    quota: 0,
    used_quota: 0,
    request_count: 0,
  })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: QUOTA_ITEMS },
  })
})

it('replaces the $ symbol with the guantou icon on the quota card in GTC display mode', async () => {
  const { container } = render(<LogStatCards />)
  expect(await screen.findByText('2.5')).toBeVisible()
  expect(screen.getByText('2')).toBeVisible()
  expect(screen.queryByText(/\$/)).not.toBeInTheDocument()
  expect(getGuantouIcons(container)).toHaveLength(1)

  // The native tooltip keeps the plain currency string.
  const quotaValue = screen.getByText('2.5').closest('div')
  expect(quotaValue).toHaveAttribute('title', '$2.5')
})

it('keeps the CNY symbol on the quota card when the display currency is not USD', async () => {
  useSystemConfigStore.getState().setConfig({
    currency: {
      ...DEFAULT_CURRENCY_CONFIG,
      quotaDisplayType: 'CNY',
      usdExchangeRate: 7,
    },
  })
  const { container } = render(<LogStatCards />)
  expect(await screen.findByText(/17\.5/)).toBeVisible()
  expect(getGuantouIcons(container)).toHaveLength(0)
})
