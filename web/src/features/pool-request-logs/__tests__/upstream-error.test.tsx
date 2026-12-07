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
// The upstream's own words on the pool request log pages (12-07, contract
// section 5.4): the error summary column, the admission test tag and kind
// filter, and the error source, upstream request ID and message in a row's
// details.
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it } from 'vitest'

import { poolLogSearchParams } from '../api'
import { emptyPoolLogFilters } from '../constants'
import type { PoolLogScope } from '../types'
import { poolLog, setupPage } from './fixtures'

const LONG_MESSAGE = `{"type":"error","error":{"type":"invalid_request_error","message":"model: claude-opus-5 is suspended for this organization until 2026-12-09T09:34:14Z. The suspension is temporary."},"request_id":"req_011CX"}`

function logs() {
  return [
    poolLog(1, {
      channel_name: 'aws-a1',
      outcome: 'model_legacy',
      error_type: 'model_legacy',
      upstream_status: 400,
      error_source: 'upstream',
      error_message: LONG_MESSAGE,
      upstream_request_id: 'req_011CX',
    }),
    poolLog(2, {
      channel_id: 12,
      channel_name: 'aws-a2',
      kind: 'admit',
      outcome: 'upstream',
      upstream_status: 0,
      error_source: 'timeout',
      error_message: '业务层超时断开：发出请求后 15000 ms 内未收到首个 token',
    }),
    poolLog(3, { channel_id: 13, channel_name: 'aws-a3' }),
  ]
}

function rowOf(channelName: string): HTMLElement {
  const row = screen.getByTitle(channelName).closest('tr')
  if (!row) throw new Error(`no row for ${channelName}`)
  return row
}

function errorCell(channelName: string): HTMLElement {
  const cell = rowOf(channelName).querySelector(
    'td[data-column-id="error_message"]'
  )
  if (!cell) throw new Error(`no error cell for ${channelName}`)
  return cell as HTMLElement
}

describe('kind query parameter', () => {
  const range = { start: new Date(0), end: new Date(1000) }

  it('sends kind only when one kind is picked', () => {
    const both = emptyPoolLogFilters(range)
    expect(poolLogSearchParams('vendor', both, 1, 20).has('kind')).toBe(false)
    expect(
      poolLogSearchParams('vendor', { ...both, kind: 'admit' }, 1, 20).get(
        'kind'
      )
    ).toBe('admit')
  })
})

describe.each<PoolLogScope>(['vendor', 'admin'])(
  '%s pool log upstream error',
  (scope) => {
    beforeEach(() => {
      window.localStorage.clear()
    })

    it('shows the first 80 characters of the error message, the whole of it on hover', async () => {
      setupPage(scope, logs())
      await screen.findByTitle('aws-a1')
      if (scope === 'admin') {
        // The admin page has the supplier column; the summary starts hidden.
        expect(
          screen.queryByRole('columnheader', { name: 'Error summary' })
        ).toBeNull()
        const user = userEvent.setup()
        await user.click(screen.getByRole('button', { name: 'View' }))
        await user.click(
          await screen.findByRole('menuitemcheckbox', { name: 'Error summary' })
        )
        await user.keyboard('{Escape}')
      }
      expect(
        screen.getByRole('columnheader', { name: 'Error summary' })
      ).toBeInTheDocument()

      const summary = within(errorCell('aws-a1')).getByText(/^\{"type"/)
      expect(summary.textContent).toBe(`${LONG_MESSAGE.slice(0, 80)}…`)
      expect(
        within(errorCell('aws-a2')).getByText(/业务层超时断开/).textContent
      ).toBe('业务层超时断开：发出请求后 15000 ms 内未收到首个 token')
      expect(errorCell('aws-a3')).toHaveTextContent('-')

      await userEvent.setup().hover(summary)
      const tooltip = await waitFor(() => {
        const content = document.querySelector('[data-slot="tooltip-content"]')
        expect(content).not.toBeNull()
        return content as HTMLElement
      })
      expect(tooltip).toHaveTextContent(LONG_MESSAGE)
    })

    it('tags admission tests and filters by kind', async () => {
      const page = setupPage(scope, logs())
      await screen.findByTitle('aws-a1')
      expect(
        within(rowOf('aws-a2')).getByTestId('pool-log-admit-tag')
      ).toHaveTextContent('Admission test')
      expect(
        within(rowOf('aws-a1')).queryByTestId('pool-log-admit-tag')
      ).toBeNull()

      const user = userEvent.setup()
      await user.click(
        screen.getByRole('combobox', { name: 'Requests or admission tests' })
      )
      await user.click(
        await screen.findByRole('option', { name: 'Admission tests only' })
      )
      await user.click(screen.getByRole('button', { name: 'Search' }))

      await waitFor(() => expect(page.lastList().get('kind')).toBe('admit'))
      expect(page.lastStat().get('kind')).toBe('admit')
      await waitFor(() => expect(screen.queryByTitle('aws-a1')).toBeNull())
      expect(screen.getByTitle('aws-a2')).toBeInTheDocument()
    })

    it('opens the error source, upstream request ID and the message as JSON in the details', async () => {
      setupPage(scope, logs())
      await screen.findByTitle('aws-a1')
      const user = userEvent.setup()
      await user.click(
        within(rowOf('aws-a1')).getByRole('button', { name: 'Expand details' })
      )
      const details = within(await screen.findByTestId('pool-log-details-1'))
      expect(details.getByText('Error source').nextSibling).toHaveTextContent(
        'Upstream returned an error'
      )
      expect(
        details.getByText('Upstream request ID').nextSibling
      ).toHaveTextContent('req_011CX')
      expect(
        details.getByRole('button', { name: 'Copy upstream request ID' })
      ).toBeInTheDocument()
      const message = details.getByTestId('upstream-error-text')
      expect(message.textContent).toBe(
        JSON.stringify(JSON.parse(LONG_MESSAGE), null, 2)
      )

      await user.click(
        within(rowOf('aws-a2')).getByRole('button', { name: 'Expand details' })
      )
      const timeout = within(await screen.findByTestId('pool-log-details-2'))
      expect(timeout.getByText('Error source').nextSibling).toHaveTextContent(
        'Timed out by the service layer'
      )
      expect(
        timeout.getByText('Upstream request ID').nextSibling
      ).toHaveTextContent('-')
      expect(timeout.getByTestId('upstream-error-text').textContent).toBe(
        '业务层超时断开：发出请求后 15000 ms 内未收到首个 token'
      )
    })

    it('leaves the error rows out of the details of a success', async () => {
      setupPage(scope, logs())
      await screen.findByTitle('aws-a3')
      await userEvent.setup().click(
        within(rowOf('aws-a3')).getByRole('button', {
          name: 'Expand details',
        })
      )
      const details = within(await screen.findByTestId('pool-log-details-3'))
      expect(details.queryByTestId('upstream-error-text')).toBeNull()
      expect(details.getByText('Error source').nextSibling).toHaveTextContent(
        '-'
      )
    })
  }
)
