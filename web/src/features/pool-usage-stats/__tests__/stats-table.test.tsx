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
// The stats table: rows grouped by key with the API's subtotals and total,
// in-progress and backfill tags, the fixed Key ID order, paging, the badges, and the
// empty and failed states.
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import zh from '@/i18n/locales/zh.json'

import type { UsageScope } from '../types'
import { bj, NOW_MS, setupUsagePage, usageRow, waitForTable } from './fixtures'

const hour = (h: number) =>
  [bj(2026, 12, 2, h), bj(2026, 12, 2, h + 1)] as const

/** Key #2 for 01:00–03:00, key #3 for 01:00, as hourly rows of 12-02. */
function hourlyRows() {
  return [
    usageRow(2, ...hour(1), { requests: 10, list_cost_usd: 0.5 }),
    usageRow(2, ...hour(2), { requests: 20, list_cost_usd: 0.75 }),
    usageRow(3, ...hour(1), { requests: 5, list_cost_usd: 0.25 }),
  ]
}

function dataRows(): HTMLElement[] {
  return screen.getAllByTestId('usage-data-row')
}

function cellOf(row: HTMLElement, column: string): HTMLElement {
  return row.querySelector(`td[data-column-id="${column}"]`) as HTMLElement
}

async function byHour() {
  await waitForTable()
  await userEvent.setup().click(screen.getByRole('button', { name: 'By hour' }))
}

describe.each<UsageScope>(['vendor', 'admin'])(
  '%s usage stats table',
  (scope) => {
    beforeEach(() => {
      vi.useFakeTimers({ toFake: ['Date'] })
      vi.setSystemTime(NOW_MS)
      window.localStorage.clear()
    })

    afterEach(() => {
      vi.useRealTimers()
    })

    it('groups rows by key and shows the subtotals and total the API sent', async () => {
      const page = setupUsagePage(scope, { rows: hourlyRows() })
      // Figures only the API knows: totals that are not the sum of the rows.
      page.server.answer = () => ({
        group_totals: [
          usageRow(2, 0, 0, { requests: 31, list_cost_usd: 1.26 }),
          usageRow(3, 0, 0, { requests: 5, list_cost_usd: 0.25 }),
        ],
        totals: {
          ...usageRow(2, 0, 0, {
            requests: 36,
            success: 35,
            list_cost_usd: 1.51,
          }),
          input_tokens: 10,
          output_tokens: 20,
          cache_read_tokens: 30,
          cache_write_tokens: 40,
        },
      })
      await byHour()
      await waitFor(() => expect(dataRows()).toHaveLength(3))

      const [first, second, third] = dataRows()
      expect(cellOf(first, 'channel_id')).toHaveTextContent('#2')
      expect(cellOf(first, 'channel_name')).toHaveTextContent(
        'cw-bedrock-use1-a'
      )
      expect(cellOf(first, 'quota_group')).toHaveTextContent('use1-pool-a')
      expect(cellOf(first, 'cloud_region')).toHaveTextContent('aws/us-east-1')
      expect(cellOf(first, 'period')).toHaveTextContent('12-02 01:00–02:00')
      expect(cellOf(second, 'period')).toHaveTextContent('12-02 02:00–03:00')
      expect(cellOf(first, 'requests')).toHaveTextContent('10')
      expect(cellOf(first, 'list_cost_usd')).toHaveTextContent('$0.50')

      // Key #2 has two rows: its subtotal follows them, from group_totals.
      const subtotals = screen.getAllByTestId('usage-subtotal-row')
      expect(subtotals).toHaveLength(1)
      expect(subtotals[0]).toHaveTextContent('Key #2 subtotal')
      expect(cellOf(subtotals[0], 'requests')).toHaveTextContent('31')
      expect(cellOf(subtotals[0], 'list_cost_usd')).toHaveTextContent('$1.26')
      expect(second.nextElementSibling).toBe(subtotals[0])
      expect(subtotals[0].nextElementSibling).toBe(third)
      expect(cellOf(third, 'channel_id')).toHaveTextContent('#3')

      // The total row ends the table, from totals.
      const total = screen.getByTestId('usage-total-row')
      expect(total).toHaveTextContent('Total')
      expect(total).toHaveTextContent('All 3 rows')
      expect(cellOf(total, 'requests')).toHaveTextContent('36')
      expect(cellOf(total, 'list_cost_usd')).toHaveTextContent('$1.51')
      expect(third.nextElementSibling).toBe(total)

      // Badges read the totals too.
      const badges = within(screen.getByTestId('usage-stats-badges'))
      expect(badges.getByText('$1.51')).toBeInTheDocument()
      expect(badges.getByText('36')).toBeInTheDocument()
      expect(badges.getByText('97.22%')).toBeInTheDocument()
      expect(badges.getByText('100')).toBeInTheDocument()
      expect(badges.getByText('12-03 14:30')).toBeInTheDocument()
    })

    it('tags in-progress and backfilled periods, with the backfill explained on hover', async () => {
      const user = userEvent.setup()
      setupUsagePage(scope, {
        rows: [
          usageRow(2, ...hour(1), { source: 'backfill' }),
          usageRow(2, ...hour(2), { source: 'mixed' }),
          usageRow(3, ...hour(23), { in_progress: true }),
        ],
      })
      await byHour()
      await waitFor(() => expect(dataRows()).toHaveLength(3))
      const [backfill, mixed, live] = dataRows()

      expect(within(backfill).getByText('Backfilled')).toBeInTheDocument()
      expect(within(mixed).getByText('Partly backfilled')).toBeInTheDocument()
      expect(within(live).getByText('In progress')).toBeInTheDocument()
      expect(within(live).queryByText('Backfilled')).toBeNull()

      await user.hover(within(backfill).getByText('Backfilled'))
      const tooltip = await waitFor(() => {
        const content = document.querySelector('[data-slot="tooltip-content"]')
        expect(content).not.toBeNull()
        return content as HTMLElement
      })
      expect(tooltip).toHaveTextContent(
        'Split by hour from monitoring metrics; no per-request details'
      )
    })

    it('keeps rows by key ID ascending; the Key ID header cannot be clicked', async () => {
      const page = setupUsagePage(scope, { rows: hourlyRows() })
      await byHour()
      await waitFor(() => expect(dataRows()).toHaveLength(3))
      const header = screen.getByRole('columnheader', { name: /Key ID/ })

      expect(header).toHaveAttribute('aria-sort', 'ascending')
      expect(within(header).queryByRole('button')).toBeNull()
      const sent = page.usageRequests().length
      await userEvent.setup().click(header)
      expect(page.usageRequests()).toHaveLength(sent)
      expect(page.lastUsage().has('order')).toBe(false)
      expect(
        dataRows().map((row) => cellOf(row, 'channel_id').textContent)
      ).toEqual(['#2', '#2', '#3'])
    })

    it('pages 50 rows at a time and keeps the total of every page', async () => {
      const user = userEvent.setup()
      // Key #2 for 24 hours on 12-01 and 12-02 plus 12-03 00:00–14:00: 62 rows.
      const rows = Array.from({ length: 62 }, (_, index) =>
        usageRow(2, bj(2026, 12, 1, index), bj(2026, 12, 1, index + 1), {
          requests: 1,
        })
      )
      const page = setupUsagePage(scope, { rows })
      await waitForTable()
      await user.click(screen.getByRole('button', { name: 'By hour' }))
      await user.click(screen.getByRole('button', { name: 'Last 7 days' }))
      await waitFor(() => expect(dataRows()).toHaveLength(50))

      expect(page.lastUsage().get('page_size')).toBe('50')
      const pager = screen.getByRole('navigation', { name: 'Page' })
      expect(pager).toHaveTextContent('62 rows in total')
      expect(pager).toHaveTextContent('50 rows per page')
      expect(screen.getByTestId('usage-total-row')).toHaveTextContent(
        'All 62 rows (every page)'
      )
      // Key #2 goes on to page 2: no subtotal yet.
      expect(screen.queryByTestId('usage-subtotal-row')).toBeNull()

      await user.click(
        within(pager).getByRole('button', { name: 'Go to page 2' })
      )

      await waitFor(() => expect(page.lastUsage().get('p')).toBe('2'))
      await waitFor(() => expect(dataRows()).toHaveLength(12))
      const subtotal = screen.getByTestId('usage-subtotal-row')
      expect(subtotal).toHaveTextContent('Key #2 subtotal')
      expect(cellOf(subtotal, 'requests')).toHaveTextContent('62')
      expect(
        within(pager).getByRole('button', { name: 'Go to page 2' })
      ).toHaveAttribute('aria-current', 'page')
      expect(
        within(pager).getByRole('button', { name: 'Go to next page' })
      ).toBeDisabled()
    })

    it('a range without usage says so and shows no total row', async () => {
      setupUsagePage(scope, { rows: [] })
      expect(
        await screen.findByText('No usage for the selected time and filters')
      ).toBeInTheDocument()
      expect(screen.queryByTestId('usage-total-row')).toBeNull()
      expect(screen.queryByRole('navigation', { name: 'Page' })).toBeNull()
      const badges = within(screen.getByTestId('usage-stats-badges'))
      expect(badges.getByText('$0.00')).toBeInTheDocument()
    })

    it('fits the table view of a 1920px screen with figures right aligned', async () => {
      setupUsagePage(scope)
      await waitForTable()
      const table = screen.getByRole('table')
      const minWidth = /max\(100%, (\d+)px\)/.exec(table.style.minWidth)
      // 1670px is what a 1920px screen leaves the table (see request logs).
      expect(Number(minWidth?.[1])).toBeLessThanOrEqual(1670)
      for (const id of ['requests', 'input_tokens', 'list_cost_usd']) {
        expect(
          document.querySelector(`th[data-column-id="${id}"]`)
        ).toHaveClass('text-right')
        expect(cellOf(dataRows()[0], id)).toHaveClass('text-right')
      }
      expect(cellOf(dataRows()[0], 'channel_name')).not.toHaveClass(
        'text-right'
      )
    })
  }
)

describe.each<UsageScope>(['vendor', 'admin'])(
  '%s usage stats refusals in Chinese',
  (scope) => {
    beforeEach(async () => {
      vi.useFakeTimers({ toFake: ['Date'] })
      vi.setSystemTime(NOW_MS)
      i18next.addResourceBundle('zh', 'translation', zh.translation, true, true)
      await i18next.changeLanguage('zh')
    })

    afterEach(async () => {
      vi.useRealTimers()
      await i18next.changeLanguage('en')
    })

    it.each([
      [
        'invalid_time_range: hour granularity spans at most 31 days',
        '时间范围超出限制：按小时最多 31 天，按天最多 366 天',
      ],
      ['invalid_parameter: channel_ids', '筛选条件的值无效。'],
    ])(
      'a refusal %s shows as Chinese text in the table',
      async (message, text) => {
        const page = setupUsagePage(scope)
        page.server.failure = message
        expect(await screen.findByText(text)).toHaveClass('text-destructive')
        expect(screen.queryByTestId('usage-total-row')).toBeNull()
      }
    )
  }
)
