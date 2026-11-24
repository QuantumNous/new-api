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
import { beforeEach, expect, it } from 'vitest'

import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { WalletStatsCard } from '../components/wallet-stats-card'
import type { UserWalletData } from '../types'

const USER: UserWalletData = {
  id: 1,
  username: 'tester',
  quota: 6250000, // 12.5 USD at 500000 quota units per USD
  used_quota: 2500000, // 5 USD
  request_count: 42,
  aff_quota: 0,
  aff_history_quota: 0,
  aff_count: 0,
  group: 'default',
}

function renderCard(user: UserWalletData = USER) {
  return render(<WalletStatsCard user={user} />)
}

function getGuantouIcons(container: HTMLElement): Element[] {
  return [...container.querySelectorAll('img[src="/guantou-coin.svg"]')]
}

beforeEach(() => {
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG },
  })
})

it('replaces the $ symbol with the guantou icon on balance and usage in GTC display mode', () => {
  const { container } = renderCard()
  expect(screen.getByText('12.5')).toBeVisible()
  expect(screen.getByText('5')).toBeVisible()
  expect(screen.queryByText(/\$/)).not.toBeInTheDocument()

  const icons = getGuantouIcons(container)
  expect(icons).toHaveLength(2)
  const balanceIcon = screen
    .getByText('12.5')
    .closest('span')
    ?.querySelector('img')
  expect(balanceIcon).toHaveAttribute('src', '/guantou-coin.svg')
})

it('keeps the minus sign in front of the icon for a negative balance', () => {
  const { container } = renderCard({ ...USER, quota: -500000 })
  expect(screen.getByText('-1')).toBeVisible()
  const balanceIcon = screen
    .getByText('-1')
    .closest('span')
    ?.querySelector('img')
  expect(balanceIcon).toHaveAttribute('src', '/guantou-coin.svg')
  expect(getGuantouIcons(container)).toHaveLength(2)
})

it('keeps the CNY symbol when the display currency is not USD', () => {
  useSystemConfigStore.getState().setConfig({
    currency: {
      ...DEFAULT_CURRENCY_CONFIG,
      quotaDisplayType: 'CNY',
      usdExchangeRate: 7,
    },
  })
  const { container } = renderCard()
  expect(screen.getByText(/87\.5/)).toBeVisible()
  expect(getGuantouIcons(container)).toHaveLength(0)
})

it('shows plain token counts without the icon in TOKENS display mode', () => {
  useSystemConfigStore.getState().setConfig({
    currency: {
      ...DEFAULT_CURRENCY_CONFIG,
      quotaDisplayType: 'TOKENS',
    },
  })
  const { container } = renderCard()
  expect(screen.getByText('6250k')).toBeVisible()
  expect(screen.getByText('2500k')).toBeVisible()
  expect(getGuantouIcons(container)).toHaveLength(0)
})
