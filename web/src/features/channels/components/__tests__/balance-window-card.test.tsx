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
import i18next from 'i18next'
import { afterEach, expect, test } from 'vitest'

import type { ChannelBalanceWindow } from '../../types'
import { BalanceWindowCard } from '../balance-window-card'

const NOW = 1_761_997_648
const RESET_AT = NOW + 39 * 60 + 12

const quota: ChannelBalanceWindow = {
  name: '5-hour quota',
  used: 4_987,
  limit: 12_000,
  unit: 'credits',
  resetAt: RESET_AT,
}

afterEach(async () => {
  await i18next.changeLanguage('en')
})

test('shows the title, rounded percent, progress, amounts and unit of a window', () => {
  render(<BalanceWindowCard window={quota} now={NOW} />)

  expect(screen.getByText('5-hour quota')).toBeInTheDocument()
  expect(screen.getByText('42%')).toBeInTheDocument()
  expect(screen.getByText('Used')).toBeInTheDocument()
  expect(
    screen.getByRole('progressbar', { name: '5-hour quota: 42%' })
  ).toHaveAttribute('aria-valuenow', '42')
  expect(screen.getByText('4,987 / 12,000 credits')).toBeInTheDocument()
})

test('counts down to resetAt from now and follows now', () => {
  const { rerender } = render(<BalanceWindowCard window={quota} now={NOW} />)
  expect(screen.getByText('Resets in:')).toBeInTheDocument()
  expect(screen.getByText('39m 12s')).toBeInTheDocument()

  rerender(<BalanceWindowCard window={quota} now={NOW + 60} />)

  expect(screen.getByText('38m 12s')).toBeInTheDocument()
})

test('shows - as the countdown once resetAt has passed and keeps the reset time', () => {
  render(<BalanceWindowCard window={quota} now={RESET_AT + 1} />)

  expect(screen.getByText('-')).toBeInTheDocument()
  expect(screen.getByText('Reset at:')).toBeInTheDocument()
})

test('omits the reset rows when the window has no resetAt', () => {
  render(
    <BalanceWindowCard
      window={{ name: 'Monthly', used: 1, limit: 2 }}
      now={NOW}
    />
  )

  expect(screen.queryByText('Reset at:')).not.toBeInTheDocument()
  expect(screen.queryByText('Resets in:')).not.toBeInTheDocument()
})

test('shows - and an empty bar but still the amounts when the limit is not positive', () => {
  render(
    <BalanceWindowCard
      window={{ name: 'Monthly', used: 3, limit: 0 }}
      now={NOW}
    />
  )

  expect(screen.getByText('-')).toBeInTheDocument()
  expect(
    screen.getByRole('progressbar', { name: 'Monthly: -' })
  ).toHaveAttribute('aria-valuenow', '0')
  expect(screen.getByText('3 / 0')).toBeInTheDocument()
})

test('shows the real percent over a full bar when the window is past its limit', () => {
  render(
    <BalanceWindowCard
      window={{ name: 'Weekly', used: 105, limit: 100 }}
      now={NOW}
    />
  )

  expect(screen.getByText('105%')).toHaveClass('text-destructive')
  expect(
    screen.getByRole('progressbar', { name: 'Weekly: 105%' })
  ).toHaveAttribute('aria-valuenow', '100')
})

test('resolves a localized name in the interface language', async () => {
  render(
    <BalanceWindowCard
      window={{
        name: { en: 'Weekly quota', zh: '每周额度' },
        used: 1,
        limit: 2,
      }}
      now={NOW}
    />
  )
  expect(screen.getByText('Weekly quota')).toBeInTheDocument()

  await i18next.changeLanguage('zhCN')

  expect(await screen.findByText('每周额度')).toBeInTheDocument()
})

test('falls back to Limit when the window has no name', () => {
  render(
    <BalanceWindowCard window={{ name: '', used: 1, limit: 2 }} now={NOW} />
  )

  expect(screen.getByText('Limit')).toBeInTheDocument()
})

test.each([
  [79, 'text-info'],
  [80, 'text-warning'],
  [95, 'text-destructive'],
])('colors %s%% used with %s', (percent, toneClass) => {
  render(
    <BalanceWindowCard
      window={{ name: 'Weekly', used: percent, limit: 100 }}
      now={NOW}
    />
  )

  expect(screen.getByText(`${percent}%`)).toHaveClass(toneClass)
})
