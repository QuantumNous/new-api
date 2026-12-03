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
// Moving around the page: the Details | Usage stats tabs and the URL, a
// stats row opened in Details with its key and period, and the CSV export.
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import type { UsageScope } from '../types'
import {
  bj,
  NOW_MS,
  rangeOf,
  setupUsagePage,
  usageRow,
  waitForTable,
} from './fixtures'

function tab(name: string): HTMLElement {
  return screen.getByRole('tab', { name })
}

describe.each<UsageScope>(['vendor', 'admin'])(
  '%s usage stats navigation',
  (scope) => {
    beforeEach(() => {
      vi.useFakeTimers({ toFake: ['Date'] })
      vi.setSystemTime(NOW_MS)
      window.localStorage.clear()
    })

    afterEach(() => {
      vi.useRealTimers()
    })

    it('opens on Details; the stats tab is kept in the URL so a reload stays there', async () => {
      const user = userEvent.setup()
      const page = setupUsagePage(scope, { search: '' })
      await waitFor(() => expect(page.logRequests().length).toBeGreaterThan(0))
      expect(tab('Details')).toHaveAttribute('aria-selected', 'true')
      // The stats tab asks for nothing until it is opened.
      expect(page.usageRequests()).toHaveLength(0)

      await user.click(tab('Usage stats'))

      await waitFor(() =>
        expect(page.router.state.location.search).toEqual({ tab: 'stats' })
      )
      expect(tab('Usage stats')).toHaveAttribute('aria-selected', 'true')
      await waitForTable()
      expect(page.usageRequests()).toHaveLength(1)

      await user.click(tab('Details'))
      await waitFor(() => expect(page.router.state.location.search).toEqual({}))
    })

    it('the Details pager in the page footer shows only on the Details tab', async () => {
      const user = userEvent.setup()
      const page = setupUsagePage(scope, { search: '' })
      await waitFor(() => expect(page.logRequests().length).toBeGreaterThan(0))
      await waitFor(() =>
        expect(screen.getByText('Rows per page')).toBeInTheDocument()
      )

      await user.click(tab('Usage stats'))
      await waitForTable()
      expect(screen.queryByText('Rows per page')).not.toBeInTheDocument()

      await user.click(tab('Details'))
      await waitFor(() =>
        expect(screen.getByText('Rows per page')).toBeInTheDocument()
      )
    })

    it('a page opened with ?tab=stats has no Details pager', async () => {
      setupUsagePage(scope, { search: '?tab=stats' })
      await waitForTable()
      expect(screen.queryByText('Rows per page')).not.toBeInTheDocument()
    })

    it('a page opened with ?tab=stats shows the stats tab', async () => {
      const page = setupUsagePage(scope, { search: '?tab=stats' })
      await waitForTable()
      expect(tab('Usage stats')).toHaveAttribute('aria-selected', 'true')
      expect(page.logRequests()).toHaveLength(0)
    })

    it('clicking a row opens Details filtered to its key and period, and Back keeps the stats filters', async () => {
      const user = userEvent.setup()
      const page = setupUsagePage(scope, {
        rows: [
          usageRow(3, bj(2026, 12, 2, 5), bj(2026, 12, 2, 6), {
            requests: 7,
          }),
        ],
      })
      await waitForTable()
      await user.click(screen.getByRole('button', { name: 'By hour' }))
      const row = await screen.findByTestId('usage-data-row')

      await user.click(row)

      await waitFor(() =>
        expect(tab('Details')).toHaveAttribute('aria-selected', 'true')
      )
      await waitFor(() => expect(page.logRequests().length).toBeGreaterThan(0))
      const params = page.logRequests().at(-1)?.params as URLSearchParams
      expect(params.get('channel_id')).toBe('3')
      expect(rangeOf(params)).toEqual([bj(2026, 12, 2, 5), bj(2026, 12, 2, 6)])
      expect(page.router.state.location.search).toEqual({})

      const bar = within(screen.getByTestId('usage-detail-jump'))
      expect(bar.getByText('Key #3 cw-bedrock-use1-b')).toBeInTheDocument()
      expect(bar.getByText('Period 12-02 05:00–06:00')).toBeInTheDocument()
      expect(bar.queryByRole('status')).toBeNull()

      // Back to the stats: still hourly, no new request.
      const sent = page.usageRequests().length
      await user.click(
        bar.getByRole('button', { name: '← Back to usage stats' })
      )
      await waitFor(() =>
        expect(tab('Usage stats')).toHaveAttribute('aria-selected', 'true')
      )
      expect(screen.getByRole('button', { name: 'By hour' })).toHaveAttribute(
        'aria-pressed',
        'true'
      )
      expect(page.usageRequests()).toHaveLength(sent)
    })

    it('a backfilled row opens Details empty, saying backfill has no per-request details', async () => {
      const user = userEvent.setup()
      setupUsagePage(scope, {
        rows: [
          usageRow(2, bj(2026, 12, 2), bj(2026, 12, 3), { source: 'backfill' }),
        ],
      })
      await waitForTable()

      await user.click(await screen.findByTestId('usage-data-row'))

      const bar = await screen.findByTestId('usage-detail-jump')
      expect(within(bar).getByRole('status')).toHaveTextContent(
        'Backfilled data has no per-request details.'
      )
      expect(within(bar).getByText('Period 12-02')).toBeInTheDocument()
      expect(await screen.findByText('No Logs Found')).toBeInTheDocument()

      // Clear filters drops the bar and its notice.
      await user.click(
        within(bar).getByRole('button', { name: 'Clear filters' })
      )
      await waitFor(() =>
        expect(screen.queryByTestId('usage-detail-jump')).toBeNull()
      )
    })

    it('Export CSV downloads the current filters under the server file name', async () => {
      const user = userEvent.setup()
      const success = vi.spyOn(toast, 'success')
      const createObjectURL = vi.fn(() => 'blob:usage')
      Object.defineProperty(URL, 'createObjectURL', {
        configurable: true,
        value: createObjectURL,
      })
      Object.defineProperty(URL, 'revokeObjectURL', {
        configurable: true,
        value: vi.fn(),
      })
      const downloads: string[] = []
      vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(
        function (this: HTMLAnchorElement) {
          downloads.push(this.download)
        }
      )
      try {
        const page = setupUsagePage(scope)
        page.server.exportName = 'corewise_按小时_20261202-20261202_UTC+8.csv'
        await waitForTable()
        await user.click(screen.getByRole('button', { name: 'By hour' }))
        await user.click(screen.getByRole('button', { name: 'Key' }))
        await user.click(
          await screen.findByRole('checkbox', { name: /#2 cw-bedrock-use1-a/ })
        )
        await user.click(screen.getByRole('button', { name: 'Done' }))
        await waitFor(() =>
          expect(page.lastUsage().get('channel_ids')).toBe('2')
        )

        await user.click(screen.getByRole('button', { name: 'Export CSV' }))

        await waitFor(() => expect(downloads).toHaveLength(1))
        expect(page.exportRequests()).toHaveLength(1)
        const params = page.exportRequests()[0].params
        expect(rangeOf(params)).toEqual([bj(2026, 12, 2), bj(2026, 12, 3)])
        expect(params.get('granularity')).toBe('hour')
        expect(params.get('tz')).toBe('+08:00')
        expect(params.get('channel_ids')).toBe('2')
        // The export has every row: no paging.
        expect(params.has('p')).toBe(false)
        expect(params.has('page_size')).toBe(false)
        expect(downloads[0]).toBe('corewise_按小时_20261202-20261202_UTC+8.csv')
        expect(createObjectURL).toHaveBeenCalledWith(expect.any(Blob))
        expect(success).toHaveBeenCalledWith('Exported')
      } finally {
        Reflect.deleteProperty(URL, 'createObjectURL')
        Reflect.deleteProperty(URL, 'revokeObjectURL')
      }
    })

    it('a refused export shows the reason and downloads nothing', async () => {
      const user = userEvent.setup()
      const failure = vi.spyOn(toast, 'error')
      const click = vi
        .spyOn(HTMLAnchorElement.prototype, 'click')
        .mockImplementation(() => undefined)
      const page = setupUsagePage(scope)
      page.server.exportFailure = 'invalid_parameter: channel_ids'
      await waitForTable()

      await user.click(screen.getByRole('button', { name: 'Export CSV' }))

      await waitFor(() =>
        expect(failure).toHaveBeenCalledWith('A filter value is not valid.')
      )
      expect(click).not.toHaveBeenCalled()
    })
  }
)
