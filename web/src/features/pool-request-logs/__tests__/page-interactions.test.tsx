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
// Whole-page UI interactions on both pool request log pages (vendor
// /my-usage-logs and admin /supplier-logs): each control is used as a user
// would, and each test checks what the page shows and what request goes out.
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import dayjs from 'dayjs'
import { beforeEach, describe, expect, it } from 'vitest'

import type { PoolLogScope } from '../types'
import { defaultLogs, poolLog, setupPage } from './fixtures'

/** Channel names in the table body, in order. */
function listedChannels(): string[] {
  return screen
    .queryAllByRole('row')
    .map((row) =>
      row.querySelector('td[data-column-id="channel"] [title]:not([data-slot])')
    )
    .filter((cell): cell is Element => cell !== null)
    .map((cell) => cell.textContent ?? '')
}

async function expectListed(names: string[]) {
  await waitFor(() => expect(listedChannels()).toEqual(names))
}

function stats() {
  return within(screen.getByTestId('pool-logs-stats'))
}

async function pickOption(label: string, option: string) {
  const user = userEvent.setup()
  await user.click(screen.getByRole('combobox', { name: label }))
  await user.click(await screen.findByRole('option', { name: option }))
}

async function search() {
  await userEvent.setup().click(screen.getByRole('button', { name: 'Search' }))
}

async function openAdvanced() {
  await userEvent.setup().click(screen.getByRole('button', { name: 'Expand' }))
}

/** Rows each scope sees with no filter, newest first. */
const LISTED: Record<PoolLogScope, string[]> = {
  vendor: ['aws-a1', 'aws-a2'],
  admin: ['aws-a1', 'aws-a2', 'gcp-b1'],
}

const PREFIX: Record<PoolLogScope, string> = {
  vendor: '/api/supplier/logs',
  admin: '/api/pool/logs',
}

describe.each<PoolLogScope>(['vendor', 'admin'])(
  '%s pool request log page',
  (scope) => {
    beforeEach(() => {
      window.localStorage.clear()
    })

    it('first load lists the rows and fills the stats from the stat route', async () => {
      const { lastList, lastStat, get } = setupPage(scope)
      await expectListed(LISTED[scope])

      // Today 00:00 to one hour from now, the classic log page default.
      const params = lastList()
      expect(params.get('p')).toBe('1')
      expect(params.get('page_size')).toBe('100')
      expect(params.get('start_timestamp')).toBe(
        String(dayjs().startOf('day').unix())
      )
      const end = Number(params.get('end_timestamp'))
      expect(end).toBeGreaterThan(dayjs().add(55, 'minute').unix())
      expect(end).toBeLessThanOrEqual(dayjs().add(1, 'hour').unix())
      for (const name of [
        'channel_id',
        'model_name',
        'quota_group_id',
        'type',
        'outcome',
        'request_id',
        'supplier_id',
      ]) {
        expect(params.has(name)).toBe(false)
      }
      expect(lastStat().get('start_timestamp')).toBe(
        params.get('start_timestamp')
      )
      expect(lastStat().has('p')).toBe(false)
      expect(get).not.toHaveBeenCalledWith(
        expect.stringMatching(
          scope === 'vendor' ? /^\/api\/pool\// : /^\/api\/supplier\/logs/
        )
      )

      // Costs are list prices in dollars; RPM and TPM come from the stat route.
      const cost = scope === 'vendor' ? '$0.0123' : '$0.0246'
      await waitFor(() => expect(stats().getByText(cost)).toBeInTheDocument())
      expect(stats().getByText('Quota used')).toBeInTheDocument()
      expect(stats().getByText(/At list price/)).toBeInTheDocument()
      expect(stats().getByText('3')).toBeInTheDocument()
      expect(stats().getByText('4,567')).toBeInTheDocument()

      // Row cells: channel id and name, pool, group, tokens, cost, timing.
      const row = screen.getByText('aws-a1').closest('tr') as HTMLElement
      expect(within(row).getByText('#11')).toBeInTheDocument()
      expect(within(row).getByText('pool-main')).toBeInTheDocument()
      expect(within(row).getByText('east-group')).toBeInTheDocument()
      expect(within(row).getByText('claude-opus-5')).toBeInTheDocument()
      expect(within(row).getByText('1,200')).toBeInTheDocument()
      expect(within(row).getByText('345')).toBeInTheDocument()
      expect(within(row).getByText('1,000')).toBeInTheDocument()
      expect(within(row).getByText('50')).toBeInTheDocument()
      expect(within(row).getByText('$0.0123')).toBeInTheDocument()
      expect(within(row).getByText('3.2s')).toBeInTheDocument()
      expect(within(row).getByText('0.8s')).toBeInTheDocument()
      expect(within(row).getByText('Stream')).toBeInTheDocument()
    })

    it('shows each outcome as its type tag and the classic timing colors', async () => {
      setupPage(scope, [
        poolLog(1, { channel_name: 'ok-key', supplier_id: 2 }),
        poolLog(2, { channel_name: 'limited', outcome: 'rate_limited' }),
        poolLog(3, { channel_name: 'quota', outcome: 'daily_limit' }),
        poolLog(4, { channel_name: 'odd', outcome: 'brand_new_outcome' }),
        poolLog(5, {
          channel_name: 'slow',
          latency_ms: 25000,
          ttft_ms: 12000,
          output_tokens: 10,
        }),
      ])
      await expectListed(['ok-key', 'limited', 'quota', 'odd', 'slow'])
      const typeOf = (name: string) =>
        within(screen.getByText(name).closest('tr') as HTMLElement).getByText(
          (_, el) =>
            el?.closest('td[data-column-id="outcome"]') !== null &&
            el?.getAttribute('data-slot') === 'status-badge'
        )
      expect(typeOf('ok-key')).toHaveTextContent('Consumption')
      expect(typeOf('limited')).toHaveTextContent('Rate limited')
      expect(typeOf('quota')).toHaveTextContent('Daily limit used up')
      // An outcome the page does not know is shown as written.
      expect(typeOf('odd')).toHaveTextContent('brand_new_outcome')

      // Failed attempts get the red row tint of failed classic log rows.
      expect(screen.getByText('limited').closest('tr')).toHaveClass(
        'bg-rose-50/40'
      )
      expect(screen.getByText('ok-key').closest('tr')).not.toHaveClass(
        'bg-rose-50/40'
      )

      // Over 10s first token and a slow total are red, a fast one is green.
      const slow = screen.getByText('slow').closest('tr') as HTMLElement
      expect(within(slow).getByText('12.0s')).toHaveClass('text-destructive')
      const fast = screen.getByText('ok-key').closest('tr') as HTMLElement
      expect(within(fast).getByText('0.8s')).toHaveClass('text-success')
    })

    it('model name filter is sent as model_name on Search and narrows the list', async () => {
      const { lastList, lastStat, listRequests } = setupPage(scope, [
        poolLog(1, { channel_name: 'opus' }),
        poolLog(2, {
          channel_name: 'sonnet',
          model: 'claude-sonnet-5',
          upstream_model: 'sonnet-up',
        }),
      ])
      await expectListed(['opus', 'sonnet'])
      const user = userEvent.setup()
      await user.type(
        screen.getByRole('textbox', { name: 'Model Name' }),
        'sonnet-up'
      )
      // Typing alone sends nothing.
      const before = listRequests().length
      expect(lastList().has('model_name')).toBe(false)

      await search()
      await expectListed(['sonnet'])
      expect(listRequests().length).toBeGreaterThan(before)
      expect(lastList().get('model_name')).toBe('sonnet-up')
      expect(lastList().get('p')).toBe('1')
      expect(lastStat().get('model_name')).toBe('sonnet-up')
    })

    it('Enter in a text filter searches like the Search button', async () => {
      const { lastList } = setupPage(scope)
      await expectListed(LISTED[scope])
      await userEvent
        .setup()
        .type(
          screen.getByRole('textbox', { name: 'Model Name' }),
          'claude-sonnet-5{Enter}'
        )
      await waitFor(() =>
        expect(lastList().get('model_name')).toBe('claude-sonnet-5')
      )
    })

    it('channel ID and request ID filters under Expand are sent as channel_id and request_id', async () => {
      const { lastList } = setupPage(scope)
      await expectListed(LISTED[scope])
      await openAdvanced()
      const user = userEvent.setup()
      // Channel IDs are numbers; anything else typed is dropped.
      await user.type(
        screen.getByRole('textbox', { name: 'Channel ID' }),
        'x1-2'
      )
      expect(screen.getByRole('textbox', { name: 'Channel ID' })).toHaveValue(
        '12'
      )
      await search()
      await expectListed(['aws-a2'])
      expect(lastList().get('channel_id')).toBe('12')

      await user.clear(screen.getByRole('textbox', { name: 'Channel ID' }))
      await user.type(
        screen.getByRole('textbox', { name: 'Request ID' }),
        'req-1'
      )
      await search()
      await expectListed(['aws-a1'])
      expect(lastList().get('request_id')).toBe('req-1')
      expect(lastList().has('channel_id')).toBe(false)
    })

    it('quota group filter sends the group id, or 0 for keys in no group', async () => {
      const { lastList } = setupPage(scope, [
        poolLog(1, { channel_name: 'grouped' }),
        poolLog(2, {
          channel_name: 'loose',
          quota_group_id: 0,
          quota_group_name: '',
        }),
      ])
      await expectListed(['grouped', 'loose'])
      const groupLabel = scope === 'vendor' ? 'east-group' : 'east-group #7'
      await pickOption('Quota Group', groupLabel)
      await search()
      await expectListed(['grouped'])
      expect(lastList().get('quota_group_id')).toBe('7')

      await pickOption('Quota Group', 'Not in a quota group')
      await search()
      await expectListed(['loose'])
      expect(lastList().get('quota_group_id')).toBe('0')

      await pickOption('Quota Group', 'All quota groups')
      await search()
      await expectListed(['grouped', 'loose'])
      expect(lastList().has('quota_group_id')).toBe(false)
    })

    it('type filter sends type=success, type=error or one exact outcome', async () => {
      const { lastList } = setupPage(scope)
      await expectListed(LISTED[scope])

      await pickOption('Type', 'Success')
      await search()
      await expectListed(['aws-a1'])
      expect(lastList().get('type')).toBe('success')
      expect(lastList().has('outcome')).toBe(false)

      await pickOption('Type', 'Error')
      await search()
      await expectListed(LISTED[scope].slice(1))
      expect(lastList().get('type')).toBe('error')

      await pickOption('Type', 'Rate limited')
      await search()
      await expectListed(['aws-a2'])
      expect(lastList().get('outcome')).toBe('rate_limited')
      expect(lastList().has('type')).toBe(false)
    })

    it('time range picked in the picker is sent as unix seconds', async () => {
      const { lastList, lastStat } = setupPage(scope)
      await expectListed(LISTED[scope])
      const user = userEvent.setup()
      await user.click(screen.getByRole('button', { name: / ~ / }))
      fireEvent.change(await screen.findByLabelText('Start Time'), {
        target: { value: '2026-12-01T08:00:00' },
      })
      fireEvent.change(screen.getByLabelText('End Time'), {
        target: { value: '2026-12-02T09:30:00' },
      })
      await user.click(screen.getByRole('button', { name: 'Confirm' }))
      expect(
        screen.getByRole('button', {
          name: '2026-12-01 08:00:00 ~ 2026-12-02 09:30:00',
        })
      ).toBeInTheDocument()
      await search()

      const start = String(new Date('2026-12-01T08:00:00').getTime() / 1000)
      const end = String(new Date('2026-12-02T09:30:00').getTime() / 1000)
      await waitFor(() => expect(lastList().get('start_timestamp')).toBe(start))
      expect(lastList().get('end_timestamp')).toBe(end)
      expect(lastStat().get('start_timestamp')).toBe(start)
      expect(lastStat().get('end_timestamp')).toBe(end)
    })

    it('Reset clears every filter and requests the default range again', async () => {
      const { lastList, listRequests } = setupPage(scope)
      await expectListed(LISTED[scope])
      const reset = screen.getByRole('button', { name: 'Reset' })
      expect(reset).toBeDisabled()

      const user = userEvent.setup()
      await user.type(
        screen.getByRole('textbox', { name: 'Model Name' }),
        'nothing-here'
      )
      await pickOption('Type', 'Error')
      await openAdvanced()
      await user.type(
        screen.getByRole('textbox', { name: 'Request ID' }),
        'req-9'
      )
      await search()
      await expectListed([])
      expect(reset).toBeEnabled()
      const before = listRequests().length

      await user.click(reset)
      await expectListed(LISTED[scope])
      expect(listRequests().length).toBeGreaterThan(before)
      const params = lastList()
      expect(params.has('model_name')).toBe(false)
      expect(params.has('type')).toBe(false)
      expect(params.has('request_id')).toBe(false)
      expect(params.get('start_timestamp')).toBe(
        String(dayjs().startOf('day').unix())
      )
      expect(screen.getByRole('textbox', { name: 'Model Name' })).toHaveValue(
        ''
      )
      expect(screen.getByRole('textbox', { name: 'Request ID' })).toHaveValue(
        ''
      )
      expect(screen.getByRole('combobox', { name: 'Type' })).toHaveTextContent(
        'All Types'
      )
      expect(reset).toBeDisabled()
    })

    it('pages through the results with the footer pagination', async () => {
      const many = Array.from({ length: 130 }, (_, index) =>
        poolLog(index + 1, { channel_name: `key-${index + 1}` })
      )
      const { lastList } = setupPage(scope, many)
      await waitFor(() => expect(listedChannels()).toHaveLength(100))
      expect(listedChannels()[0]).toBe('key-1')
      expect(screen.getByText('130')).toBeInTheDocument()

      await userEvent
        .setup()
        .click(screen.getByRole('button', { name: 'Go to next page' }))
      await waitFor(() => expect(listedChannels()).toHaveLength(30))
      expect(listedChannels()[0]).toBe('key-101')
      expect(lastList().get('p')).toBe('2')
      expect(lastList().get('page_size')).toBe('100')

      // A new search starts from the first page again.
      await search()
      await waitFor(() => expect(lastList().get('p')).toBe('1'))
      await waitFor(() => expect(listedChannels()).toHaveLength(100))
    })

    it('View hides and shows a column and remembers it', async () => {
      setupPage(scope)
      await expectListed(LISTED[scope])
      const user = userEvent.setup()
      expect(
        screen.getByRole('columnheader', { name: 'Proxy pool' })
      ).toBeInTheDocument()

      await user.click(screen.getByRole('button', { name: 'View' }))
      const item = await screen.findByRole('menuitemcheckbox', {
        name: 'Proxy pool',
      })
      expect(item).toHaveAttribute('aria-checked', 'true')
      // Time and Details cannot be hidden.
      expect(
        screen.queryByRole('menuitemcheckbox', { name: 'Time' })
      ).toBeNull()
      expect(
        screen.queryByRole('menuitemcheckbox', { name: 'Details' })
      ).toBeNull()
      await user.click(item)

      await waitFor(() =>
        expect(
          screen.queryByRole('columnheader', { name: 'Proxy pool' })
        ).toBeNull()
      )
      expect(screen.queryByText('pool-main')).toBeNull()
      expect(
        JSON.parse(
          window.localStorage.getItem(
            `pool-request-logs:${scope}:column-visibility`
          ) ?? '{}'
        )
      ).toMatchObject({ pool: false })

      await user.click(
        await screen.findByRole('menuitemcheckbox', { name: 'Proxy pool' })
      )
      await waitFor(() =>
        expect(
          screen.getByRole('columnheader', { name: 'Proxy pool' })
        ).toBeInTheDocument()
      )
      expect(screen.getAllByText('pool-main').length).toBeGreaterThan(0)
    })

    it('Compact list switch drops the second line of channel cells and is remembered', async () => {
      setupPage(scope)
      await expectListed(LISTED[scope])
      const toggle = screen.getByRole('switch', { name: 'Compact list' })
      expect(toggle).toHaveAttribute('aria-checked', 'false')
      const firstCell = () =>
        screen.getByText('#11').closest('td') as HTMLElement
      expect(firstCell()).toHaveClass('py-2')

      await userEvent.setup().click(toggle)
      expect(toggle).toHaveAttribute('aria-checked', 'true')
      await waitFor(() => expect(screen.queryByText('aws-a1')).toBeNull())
      expect(firstCell()).toHaveClass('py-1')
      expect(
        window.localStorage.getItem(`pool-request-logs:${scope}:compact`)
      ).toBe('true')

      await userEvent.setup().click(toggle)
      await expectListed(LISTED[scope])
      expect(firstCell()).toHaveClass('py-2')
    })

    it('Details expands a row with request ID, attempt, upstream fields and price breakdown', async () => {
      setupPage(scope, [
        poolLog(1, { channel_name: 'ok-key' }),
        poolLog(2, {
          channel_name: 'failed-key',
          request_id: 'req-abc',
          attempt: 3,
          upstream_model: 'us.anthropic.claude-opus-5-v1',
          upstream_status: 503,
          outcome: 'upstream',
          error_type: 'overloaded',
          finish_reason: '',
          input_tokens: 1500,
          output_tokens: 20,
          cache_read_tokens: 400,
          cache_write_tokens: 10,
          list_cost_usd: 0.004321,
        }),
      ])
      await expectListed(['ok-key', 'failed-key'])
      const row = screen.getByText('failed-key').closest('tr') as HTMLElement
      const toggle = within(row).getByRole('button', { name: 'Expand details' })
      expect(toggle).toHaveAttribute('aria-expanded', 'false')
      // The collapsed cell previews the error type.
      expect(within(row).getByText('overloaded')).toBeInTheDocument()
      expect(screen.queryByTestId('pool-log-details-2')).toBeNull()

      await userEvent.setup().click(toggle)
      const details = within(await screen.findByTestId('pool-log-details-2'))
      expect(
        within(row).getByRole('button', { name: 'Collapse details' })
      ).toHaveAttribute('aria-expanded', 'true')
      expect(details.getByText('req-abc')).toBeInTheDocument()
      expect(details.getByText('Attempt number').nextSibling).toHaveTextContent(
        '3'
      )
      expect(
        details.getByText('us.anthropic.claude-opus-5-v1')
      ).toBeInTheDocument()
      expect(details.getByText('503')).toBeInTheDocument()
      expect(details.getByText('Error type').nextSibling).toHaveTextContent(
        'overloaded'
      )
      expect(details.getByText('Finish reason').nextSibling).toHaveTextContent(
        '-'
      )
      expect(
        details.getByText('Price breakdown').nextSibling
      ).toHaveTextContent(
        'Input 1,500 · Output 20 · Cache Read 400 · Cache Write 10 → $0.004321 (At list price)'
      )
      // The expanded row sits right under its own row.
      expect(row.nextElementSibling).toContainElement(
        screen.getByTestId('pool-log-details-2')
      )
      // Only that row is open.
      expect(screen.queryByTestId('pool-log-details-1')).toBeNull()

      await userEvent
        .setup()
        .click(within(row).getByRole('button', { name: 'Collapse details' }))
      await waitFor(() =>
        expect(screen.queryByTestId('pool-log-details-2')).toBeNull()
      )
    })

    it('an empty result shows the no logs state', async () => {
      setupPage(scope, [])
      expect(await screen.findByText('No Logs Found')).toBeInTheDocument()
      expect(
        screen.getByText('No pool requests match these filters.')
      ).toBeInTheDocument()
      expect(listedChannels()).toEqual([])
    })

    it('a failed list request shows the error and the server message', async () => {
      const { server } = setupPage(scope)
      await expectListed(LISTED[scope])
      server.listFailure = 'time range over 31 days'
      await search()
      expect(await screen.findByText('Failed to load logs')).toBeInTheDocument()
      expect(screen.getByText('time range over 31 days')).toBeInTheDocument()
      expect(listedChannels()).toEqual([])

      // A refusal the backend words as a code is shown as a sentence.
      server.listFailure = 'invalid_time_range: span over 31 days'
      await search()
      expect(
        await screen.findByText(
          'The time range can span at most 31 days and must start before it ends.'
        )
      ).toBeInTheDocument()

      // The next good answer replaces the error.
      server.listFailure = undefined
      await search()
      await expectListed(LISTED[scope])
      expect(screen.queryByText('Failed to load logs')).toBeNull()
    })

    it('only calls its own scope of routes', async () => {
      const { requests } = setupPage(scope)
      await expectListed(LISTED[scope])
      const logPaths = requests
        .map((request) => request.path)
        .filter((path) => path.includes('/logs'))
      expect(new Set(logPaths)).toEqual(
        new Set([PREFIX[scope], `${PREFIX[scope]}/stat`])
      )
    })
  }
)

describe('admin supplier filter', () => {
  beforeEach(() => {
    window.localStorage.clear()
  })

  it('shows the supplier column and filters by the picked supplier', async () => {
    const { lastList, lastStat, requests } = setupPage('admin', defaultLogs())
    await expectListed(['aws-a1', 'aws-a2', 'gcp-b1'])
    const row = screen.getByText('gcp-b1').closest('tr') as HTMLElement
    expect(within(row).getByText('B')).toBeInTheDocument()
    expect(
      screen.getByRole('columnheader', { name: 'Supplier' })
    ).toBeInTheDocument()

    await pickOption('Supplier', 'supplier-b · B')
    await search()
    await expectListed(['gcp-b1'])
    expect(lastList().get('supplier_id')).toBe('3')
    expect(lastStat().get('supplier_id')).toBe('3')
    // The quota group options follow the picked supplier.
    await waitFor(() =>
      expect(
        requests.some(
          (r) =>
            r.path === '/api/pool/quota_groups' &&
            r.params.get('supplier_id') === '3'
        )
      ).toBe(true)
    )
    await userEvent
      .setup()
      .click(screen.getByRole('combobox', { name: 'Quota Group' }))
    expect(
      await screen.findByRole('option', { name: 'west-group #8' })
    ).toBeInTheDocument()
    expect(screen.queryByRole('option', { name: 'east-group #7' })).toBeNull()
    await userEvent.setup().keyboard('{Escape}')

    await pickOption('Supplier', 'All suppliers')
    await search()
    await expectListed(['aws-a1', 'aws-a2', 'gcp-b1'])
    expect(lastList().has('supplier_id')).toBe(false)
  })

  it('Reset drops the supplier filter', async () => {
    const { lastList } = setupPage('admin', defaultLogs())
    await expectListed(['aws-a1', 'aws-a2', 'gcp-b1'])
    await pickOption('Supplier', 'supplier-a · A')
    await search()
    await expectListed(['aws-a1', 'aws-a2'])

    await userEvent.setup().click(screen.getByRole('button', { name: 'Reset' }))
    await expectListed(['aws-a1', 'aws-a2', 'gcp-b1'])
    expect(lastList().has('supplier_id')).toBe(false)
    expect(
      screen.getByRole('combobox', { name: 'Supplier' })
    ).toHaveTextContent('All suppliers')
  })

  it('the vendor page has no supplier filter or column', async () => {
    setupPage('vendor')
    await expectListed(['aws-a1', 'aws-a2'])
    expect(screen.queryByRole('combobox', { name: 'Supplier' })).toBeNull()
    expect(screen.queryByRole('columnheader', { name: 'Supplier' })).toBeNull()
  })
})
