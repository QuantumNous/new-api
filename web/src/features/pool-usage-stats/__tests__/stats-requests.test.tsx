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
// What the Usage stats tab asks the API for: every filter change sends a
// request at once with Beijing-time (UTC+8) bounds, whatever the browser's
// time zone; the Key picker sends once when it closes; ranges the API would
// refuse are flagged and not sent.
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import type { UsageScope } from '../types'
import { bj, NOW_MS, rangeOf, setupUsagePage, waitForTable } from './fixtures'

function preset(name: string): HTMLElement {
  return within(screen.getByRole('group', { name: 'Time range' })).getByRole(
    'button',
    { name }
  )
}

async function choosePreset(name: string) {
  await userEvent.setup().click(preset(name))
}

function setDate(label: string, value: string) {
  // jsdom has no date picker UI; a date input only takes whole values.
  fireEvent.change(screen.getByLabelText(label), { target: { value } })
}

function rangeText(): string {
  return screen.getByTestId('usage-range-text').textContent ?? ''
}

describe.each<UsageScope>(['vendor', 'admin'])(
  '%s usage stats requests',
  (scope) => {
    beforeEach(() => {
      vi.useFakeTimers({ toFake: ['Date'] })
      vi.setSystemTime(NOW_MS)
      window.localStorage.clear()
    })

    afterEach(() => {
      vi.useRealTimers()
    })

    it('first load asks for yesterday by day on whole Beijing hours', async () => {
      const page = setupUsagePage(scope)
      await waitForTable()

      expect(page.usageRequests()).toHaveLength(1)
      const params = page.lastUsage()
      // 12-02 00:00 to 12-03 00:00 at +08:00, i.e. 16:00 UTC the day before.
      expect(rangeOf(params)).toEqual([bj(2026, 12, 2), bj(2026, 12, 3)])
      expect(rangeOf(params)).toEqual([1796140800, 1796227200])
      expect(params.get('granularity')).toBe('day')
      expect(params.get('tz')).toBe('+08:00')
      expect(params.get('p')).toBe('1')
      expect(params.get('page_size')).toBe('50')
      for (const name of ['channel_ids', 'supplier_id', 'order', 'dim']) {
        expect(params.has(name)).toBe(false)
      }
      expect(preset('Yesterday')).toHaveAttribute('aria-pressed', 'true')
      expect(
        within(screen.getByRole('group', { name: 'Granularity' })).getByRole(
          'button',
          { name: 'By day' }
        )
      ).toHaveAttribute('aria-pressed', 'true')
      expect(rangeText()).toBe('12-02 00:00 ~ 12-02 24:00(Total days: 1)')
      expect(screen.getByText('Beijing time UTC+8')).toBeInTheDocument()
    })

    it.each([
      [
        'Today',
        bj(2026, 12, 3),
        bj(2026, 12, 4),
        '12-03 00:00 ~ 12-03 24:00(Total days: 1)',
      ],
      [
        'Last 7 days',
        bj(2026, 11, 27),
        bj(2026, 12, 4),
        '11-27 00:00 ~ 12-03 24:00(Total days: 7)',
      ],
      [
        'This month',
        bj(2026, 12, 1),
        bj(2026, 12, 4),
        '12-01 00:00 ~ 12-03 24:00(Total days: 3)',
      ],
      [
        'Last month',
        bj(2026, 11, 1),
        bj(2026, 12, 1),
        '11-01 00:00 ~ 11-30 24:00(Total days: 30)',
      ],
    ])(
      'clicking %s asks at once for its Beijing-time days',
      async (name, start, end, text) => {
        const page = setupUsagePage(scope)
        await waitForTable()

        await choosePreset(name)

        await waitFor(() => expect(page.usageRequests()).toHaveLength(2))
        expect(rangeOf(page.lastUsage())).toEqual([start, end])
        expect(page.lastUsage().get('granularity')).toBe('day')
        expect(preset(name)).toHaveAttribute('aria-pressed', 'true')
        expect(rangeText()).toBe(text)

        // Back to Yesterday asks again.
        await choosePreset('Yesterday')
        await waitFor(() =>
          expect(rangeOf(page.lastUsage())).toEqual([
            bj(2026, 12, 2),
            bj(2026, 12, 3),
          ])
        )
      }
    )

    it('a browser outside UTC+8 still sends Beijing-time bounds', async () => {
      const previousTz = process.env.TZ
      process.env.TZ = 'America/Los_Angeles'
      try {
        // 2026-12-02 22:35 in Los Angeles is already 12-03 in Beijing.
        expect(new Date().getTimezoneOffset()).toBe(480)
        const page = setupUsagePage(scope)
        await waitForTable()
        expect(rangeOf(page.lastUsage())).toEqual([
          bj(2026, 12, 2),
          bj(2026, 12, 3),
        ])

        await choosePreset('Today')
        await waitFor(() =>
          expect(rangeOf(page.lastUsage())).toEqual([
            bj(2026, 12, 3),
            bj(2026, 12, 4),
          ])
        )
        await choosePreset('This month')
        await waitFor(() =>
          expect(rangeOf(page.lastUsage())).toEqual([
            bj(2026, 12, 1),
            bj(2026, 12, 4),
          ])
        )
      } finally {
        // Assigning undefined would set the string "undefined" (UTC).
        if (previousTz === undefined) delete process.env.TZ
        else process.env.TZ = previousTz
      }
    })

    it('on New Year in Beijing (still Dec 31 in UTC) this and last month follow UTC+8', async () => {
      // 2027-01-01 04:00 Beijing = 2026-12-31 20:00 UTC.
      vi.setSystemTime(bj(2027, 1, 1, 4) * 1000)
      const page = setupUsagePage(scope)
      await waitForTable()
      expect(rangeOf(page.lastUsage())).toEqual([
        bj(2026, 12, 31),
        bj(2027, 1, 1),
      ])

      await choosePreset('This month')
      await waitFor(() =>
        expect(rangeOf(page.lastUsage())).toEqual([
          bj(2027, 1, 1),
          bj(2027, 1, 2),
        ])
      )

      await choosePreset('Last month')
      await waitFor(() =>
        expect(rangeOf(page.lastUsage())).toEqual([
          bj(2026, 12, 1),
          bj(2027, 1, 1),
        ])
      )
      // Dates outside the current year carry it.
      expect(rangeText()).toBe(
        '2026-12-01 00:00 ~ 2026-12-31 24:00(Total days: 31)'
      )
    })

    it('custom dates count the end day, and exact hours count the end hour', async () => {
      const user = userEvent.setup()
      const page = setupUsagePage(scope)
      await waitForTable()

      await choosePreset('Custom')
      // Custom starts from the range on screen; nothing new to ask.
      expect(screen.getByLabelText('Start date')).toHaveValue('2026-12-02')
      expect(screen.getByLabelText('End date (inclusive)')).toHaveValue(
        '2026-12-02'
      )
      expect(page.usageRequests()).toHaveLength(1)

      setDate('Start date', '2026-12-01')
      await waitFor(() =>
        expect(rangeOf(page.lastUsage())).toEqual([
          bj(2026, 12, 1),
          bj(2026, 12, 3),
        ])
      )
      setDate('End date (inclusive)', '2026-12-03')
      await waitFor(() =>
        expect(rangeOf(page.lastUsage())).toEqual([
          bj(2026, 12, 1),
          bj(2026, 12, 4),
        ])
      )

      await user.click(
        within(screen.getByRole('group', { name: 'Granularity' })).getByRole(
          'button',
          { name: 'By hour' }
        )
      )
      await waitFor(() =>
        expect(page.lastUsage().get('granularity')).toBe('hour')
      )
      await user.click(screen.getByRole('checkbox', { name: 'Exact hours' }))
      await user.selectOptions(screen.getByLabelText('Start hour'), '1')
      await user.selectOptions(
        screen.getByLabelText('End hour (inclusive)'),
        '3'
      )

      // 12-01 01:00 to 12-03 04:00: 03:00–04:00 is the last hour counted.
      await waitFor(() =>
        expect(rangeOf(page.lastUsage())).toEqual([
          bj(2026, 12, 1, 1),
          bj(2026, 12, 3, 4),
        ])
      )
      expect(page.lastUsage().get('granularity')).toBe('hour')
      expect(rangeText()).toBe('12-01 01:00 ~ 12-03 04:00(Total hours: 51)')
    })

    it('switching granularity asks at once for hourly, then daily rows', async () => {
      const user = userEvent.setup()
      const page = setupUsagePage(scope)
      await waitForTable()
      const group = screen.getByRole('group', { name: 'Granularity' })

      await user.click(within(group).getByRole('button', { name: 'By hour' }))
      await waitFor(() => expect(page.usageRequests()).toHaveLength(2))
      expect(page.lastUsage().get('granularity')).toBe('hour')
      expect(rangeOf(page.lastUsage())).toEqual([
        bj(2026, 12, 2),
        bj(2026, 12, 3),
      ])

      await user.click(within(group).getByRole('button', { name: 'By day' }))
      await waitFor(() =>
        expect(page.lastUsage().get('granularity')).toBe('day')
      )
    })

    it('the Key picker asks once, when it closes, with the keys ticked', async () => {
      const user = userEvent.setup()
      const page = setupUsagePage(scope)
      await waitForTable()
      const picker = screen.getByRole('button', { name: 'Key' })
      expect(picker).toHaveTextContent('All keys')

      await user.click(picker)
      const list = await screen.findByRole('group', { name: 'Keys' })
      await user.click(
        within(list).getByRole('checkbox', { name: /#2 cw-bedrock-use1-a/ })
      )
      // Searching by name keeps the ticks; ID search works too.
      await user.type(
        screen.getByRole('textbox', { name: 'Search key ID or name' }),
        'use1-b'
      )
      expect(within(list).queryByText('cw-bedrock-use1-a')).toBeNull()
      await user.click(
        within(list).getByRole('checkbox', { name: /#3 cw-bedrock-use1-b/ })
      )
      expect(page.usageRequests()).toHaveLength(1)

      await user.click(screen.getByRole('button', { name: 'Done' }))

      await waitFor(() => expect(page.usageRequests()).toHaveLength(2))
      expect(page.lastUsage().get('channel_ids')).toBe('2,3')
      expect(page.lastUsage().get('p')).toBe('1')
      expect(picker).toHaveTextContent('2 selected: #2, #3')

      // Closing with Escape commits too; unticking back to one key.
      await user.click(picker)
      const again = await screen.findByRole('group', { name: 'Keys' })
      await user.click(
        within(again).getByRole('checkbox', { name: /#3 cw-bedrock-use1-b/ })
      )
      expect(page.usageRequests()).toHaveLength(2)
      await user.keyboard('{Escape}')
      await waitFor(() => expect(page.usageRequests()).toHaveLength(3))
      expect(page.lastUsage().get('channel_ids')).toBe('2')
      expect(picker).toHaveTextContent('#2 cw-bedrock-use1-a')

      // Opening and closing without a change sends nothing.
      await user.click(picker)
      await screen.findByRole('group', { name: 'Keys' })
      await user.keyboard('{Escape}')
      await waitFor(() =>
        expect(screen.queryByRole('group', { name: 'Keys' })).toBeNull()
      )
      expect(page.usageRequests()).toHaveLength(3)
    })

    it('a range longer than the API allows is flagged in red, not sent, and blocks export', async () => {
      const user = userEvent.setup()
      const page = setupUsagePage(scope)
      await waitForTable()
      const exportButton = screen.getByRole('button', { name: 'Export CSV' })
      expect(exportButton).toBeEnabled()

      // Hourly: 31 days at most. Last month (30 days) is fine.
      await user.click(screen.getByRole('button', { name: 'By hour' }))
      await choosePreset('Last month')
      await waitFor(() =>
        expect(rangeOf(page.lastUsage())).toEqual([
          bj(2026, 11, 1),
          bj(2026, 12, 1),
        ])
      )
      const sent = page.usageRequests().length

      await choosePreset('Custom')
      setDate('Start date', '2026-10-20')
      const alert = await screen.findByRole('alert')
      expect(alert).toHaveTextContent(
        'Hourly stats cover at most 31 days; 42 days are selected. Shorten the range or switch to daily.'
      )
      expect(alert).toHaveClass('text-destructive')
      expect(exportButton).toBeDisabled()
      expect(page.usageRequests()).toHaveLength(sent)

      // Daily: 366 days at most.
      await user.click(screen.getByRole('button', { name: 'By day' }))
      await waitFor(() => expect(screen.queryByRole('alert')).toBeNull())
      await waitFor(() =>
        expect(rangeOf(page.lastUsage())).toEqual([
          bj(2026, 10, 20),
          bj(2026, 12, 1),
        ])
      )
      const sentDaily = page.usageRequests().length
      setDate('Start date', '2025-11-29')
      expect(await screen.findByRole('alert')).toHaveTextContent(
        'Daily stats cover at most 366 days; 367 days are selected. Shorten the range.'
      )
      expect(exportButton).toBeDisabled()
      expect(page.usageRequests()).toHaveLength(sentDaily)

      // A future end date is refused as well.
      setDate('Start date', '2026-12-01')
      setDate('End date (inclusive)', '2026-12-05')
      expect(await screen.findByRole('alert')).toHaveTextContent(
        'The end date cannot be later than today (12-03)'
      )
    })

    it('daily stats with exact hours that cut a day are flagged, not sent', async () => {
      const user = userEvent.setup()
      const page = setupUsagePage(scope)
      await waitForTable()
      await choosePreset('Custom')
      await user.click(screen.getByRole('checkbox', { name: 'Exact hours' }))
      // 00 to 23 is still whole days.
      expect(screen.queryByRole('alert')).toBeNull()
      const sent = page.usageRequests().length

      await user.selectOptions(screen.getByLabelText('Start hour'), '1')
      expect(await screen.findByRole('alert')).toHaveTextContent(
        'Daily stats run from 00:00 to 24:00. Switch to hourly or turn off exact hours.'
      )
      expect(page.usageRequests()).toHaveLength(sent)

      await user.click(screen.getByRole('button', { name: 'By hour' }))
      await waitFor(() =>
        expect(rangeOf(page.lastUsage())).toEqual([
          bj(2026, 12, 2, 1),
          bj(2026, 12, 3),
        ])
      )
      expect(screen.queryByRole('alert')).toBeNull()
    })

    it('Reset goes back to yesterday by day with every key', async () => {
      const user = userEvent.setup()
      const page = setupUsagePage(scope)
      await waitForTable()
      await choosePreset('Last 7 days')
      await user.click(screen.getByRole('button', { name: 'By hour' }))
      await user.click(screen.getByRole('button', { name: 'Key' }))
      await user.click(
        await screen.findByRole('checkbox', { name: /#2 cw-bedrock-use1-a/ })
      )
      await user.click(screen.getByRole('button', { name: 'Done' }))
      await waitFor(() => expect(page.lastUsage().get('channel_ids')).toBe('2'))

      await user.click(screen.getByRole('button', { name: 'Reset' }))

      await waitFor(() =>
        expect(page.lastUsage().has('channel_ids')).toBe(false)
      )
      expect(rangeOf(page.lastUsage())).toEqual([
        bj(2026, 12, 2),
        bj(2026, 12, 3),
      ])
      expect(page.lastUsage().get('granularity')).toBe('day')
      expect(preset('Yesterday')).toHaveAttribute('aria-pressed', 'true')
      expect(screen.getByRole('button', { name: 'Key' })).toHaveTextContent(
        'All keys'
      )
    })
  }
)
