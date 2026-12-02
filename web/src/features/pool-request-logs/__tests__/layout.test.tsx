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
// Layout of the log table: compact rows are one line, the default columns
// fit a 1920px screen, numbers are right aligned, and an expanded row keeps
// its details in view without moving the table sideways.
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it } from 'vitest'

import type { PoolLogScope } from '../types'
import { poolLog, setupPage } from './fixtures'

/**
 * Width the table gets at 1920px: the window minus the sidebar (about 210px),
 * the page padding and the table border, as measured on dev (1670px).
 */
const TABLE_VIEW_AT_1920 = 1670

function row(channelName: string): HTMLElement {
  return screen.getByText(channelName).closest('tr') as HTMLElement
}

function cell(tr: HTMLElement, columnId: string): HTMLElement {
  return tr.querySelector(`td[data-column-id="${columnId}"]`) as HTMLElement
}

function scroller(): HTMLElement {
  const table = screen.getAllByRole('table').at(-1) as HTMLElement
  return table.closest('.overflow-auto, .overflow-x-auto') as HTMLElement
}

describe.each<PoolLogScope>(['vendor', 'admin'])(
  '%s log table layout',
  (scope) => {
    beforeEach(() => {
      window.localStorage.clear()
    })

    it('compact rows put timing, model and stream on one line with small padding', async () => {
      setupPage(scope, [
        poolLog(1, {
          channel_name: 'streamed',
          latency_ms: 3200,
          ttft_ms: 800,
        }),
        poolLog(2, { channel_name: 'plain', stream: false, ttft_ms: 0 }),
      ])
      await screen.findByText('streamed')
      // Full rows: two-line timing (first token above duration).
      expect(
        cell(row('streamed'), 'latency_ms').querySelector(
          '[data-compact-timing]'
        )
      ).toBeNull()
      expect(cell(row('streamed'), 'latency_ms')).toHaveClass('py-2')

      await userEvent
        .setup()
        .click(screen.getByRole('switch', { name: 'Compact list' }))
      await waitFor(() => expect(screen.queryByText('streamed')).toBeNull())

      const [first, second] = screen
        .getAllByRole('row')
        .filter((tr) => tr.querySelector('td[data-column-id="latency_ms"]'))
      for (const tr of [first, second]) {
        for (const td of tr.querySelectorAll('td')) {
          expect(td).toHaveClass('py-1', 'whitespace-nowrap')
          expect(td).not.toHaveClass('py-2')
        }
      }
      const timing = cell(first, 'latency_ms').querySelector(
        '[data-compact-timing]'
      )
      expect(timing).toHaveClass('whitespace-nowrap')
      expect(timing).toHaveTextContent('First token 0.8s / Duration 3.2s')
      expect(within(cell(first, 'latency_ms')).getByText('0.8s')).toHaveClass(
        'text-success'
      )
      // Non-streaming attempts have no first token.
      expect(
        cell(second, 'latency_ms').querySelector('[data-compact-timing]')
      ).toHaveTextContent(/^Duration 3\.2s$/)
      // The model badge and its mapped-model mark stay on one line.
      expect(cell(first, 'model').firstElementChild).toHaveClass(
        'whitespace-nowrap'
      )
    })

    it('default columns fit the table view of a 1920px screen', async () => {
      setupPage(scope)
      await screen.findByText('aws-a1')
      const table = screen.getAllByRole('table').at(-1) as HTMLElement
      const minWidth = /max\(100%, (\d+)px\)/.exec(table.style.minWidth)
      expect(minWidth).not.toBeNull()
      expect(Number(minWidth?.[1])).toBeLessThanOrEqual(TABLE_VIEW_AT_1920)
    })

    it('right aligns the token and cost columns, header and cells', async () => {
      setupPage(scope)
      await screen.findByText('aws-a1')
      for (const id of [
        'input_tokens',
        'output_tokens',
        'cache_read_tokens',
        'cache_write_tokens',
        'list_cost_usd',
      ]) {
        expect(
          document.querySelector(`th[data-column-id="${id}"]`)
        ).toHaveClass('text-right')
        expect(cell(row('aws-a1'), id)).toHaveClass('text-right')
      }
      expect(cell(row('aws-a1'), 'pool')).not.toHaveClass('text-right')
    })

    it('expanding a row keeps scrollLeft and pins the details to the visible area', async () => {
      setupPage(scope, [
        poolLog(1, { channel_name: 'wide', request_id: 'req-wide' }),
      ])
      await screen.findByText('wide')
      const area = scroller()
      Object.defineProperty(area, 'clientWidth', {
        configurable: true,
        value: 1200,
      })
      area.scrollLeft = 640
      expect(area.scrollLeft).toBe(640)

      await userEvent
        .setup()
        .click(screen.getByRole('button', { name: 'Expand details' }))
      const details = await screen.findByTestId('pool-log-details-1')
      expect(within(details).getByText('req-wide')).toBeInTheDocument()
      // Pinned to the left edge of the scroll area, as wide as what is visible.
      expect(details).toHaveClass('sticky', 'left-0')
      await waitFor(() => expect(details).toHaveStyle({ width: '1200px' }))
      // The detail row spans every column so it never adds width of its own.
      const detailCell = details.closest('td') as HTMLTableCellElement
      expect(detailCell.colSpan).toBe(row('wide').querySelectorAll('td').length)
      await new Promise((resolve) => requestAnimationFrame(resolve))
      expect(area.scrollLeft).toBe(640)
    })
  }
)
