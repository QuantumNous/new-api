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
import { expect, test } from 'vitest'

import { formatTimestampToDate } from '@/lib/format'

import { CodexUsageDialog } from '../dialogs/codex-usage-dialog'

const FIVE_HOUR_RESET_AT = 1_762_000_000

function usageOf(fiveHourPercent: number, weeklyPercent: number) {
  return {
    success: true,
    data: {
      plan_type: 'plus',
      rate_limit: {
        allowed: true,
        primary_window: {
          used_percent: fiveHourPercent,
          limit_window_seconds: 5 * 60 * 60,
          reset_at: FIVE_HOUR_RESET_AT,
          reset_after_seconds: 39 * 60 + 12,
        },
        secondary_window: {
          used_percent: weeklyPercent,
          limit_window_seconds: 7 * 24 * 60 * 60,
          reset_after_seconds: 300_000,
        },
      },
    },
  }
}

function renderDialog(response: ReturnType<typeof usageOf>) {
  return render(
    <CodexUsageDialog
      open
      onOpenChange={() => {}}
      channelName='Codex'
      channelId={9}
      response={response}
    />
  )
}

test('shows each rate limit window with its length, reset time and countdown', () => {
  renderDialog(usageOf(42, 30))

  expect(
    screen.getByRole('progressbar', { name: '5-Hour Window usage: 42%' })
  ).toHaveAttribute('aria-valuenow', '42')
  expect(screen.getByText('5h 0m')).toBeInTheDocument()
  expect(screen.getByText('39m 12s')).toBeInTheDocument()

  expect(
    screen.getByRole('progressbar', { name: 'Weekly Window usage: 30%' })
  ).toHaveAttribute('aria-valuenow', '30')
  expect(screen.getByText('168h 0m')).toBeInTheDocument()
  expect(screen.getByText('83h 20m')).toBeInTheDocument()

  expect(screen.getAllByText('Reset at:')).toHaveLength(2)
  expect(screen.getAllByText('Resets in:')).toHaveLength(2)
  expect(
    screen.getByText(formatTimestampToDate(FIVE_HOUR_RESET_AT))
  ).toBeInTheDocument()
})

test('colors each window by the shared thresholds', () => {
  renderDialog(usageOf(85, 97))

  expect(screen.getByText('85%')).toHaveClass('text-warning')
  expect(screen.getByText('97%')).toHaveClass('text-destructive')
})
