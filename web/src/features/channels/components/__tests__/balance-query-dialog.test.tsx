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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import { useEffect } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import {
  channelSchema,
  type Channel,
  type ChannelBalanceDetail,
} from '../../types'
import { ChannelsProvider, useChannels } from '../channels-provider'
import { BalanceQueryDialog } from '../dialogs/balance-query-dialog'

const windows: ChannelBalanceDetail['windows'] = [
  { name: '5-hour', used: 45, limit: 50, unit: 'requests' },
  { name: 'Weekly', used: 3, limit: 100 },
]

function channelWith(balanceDetail: ChannelBalanceDetail): Channel {
  return channelSchema.parse({
    id: 5,
    name: 'Plugin channel',
    type: 61,
    key: '',
    status: 1,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance: 3,
    balance_updated_time: 1_762_000_000,
    balance_detail: balanceDetail,
  })
}

function OpenDialog(props: { channel: Channel; open: boolean }) {
  const { setCurrentRow } = useChannels()
  useEffect(() => {
    setCurrentRow(props.channel)
  }, [props.channel, setCurrentRow])
  return <BalanceQueryDialog open={props.open} onOpenChange={() => {}} />
}

function Tree(props: { channel: Channel; open: boolean }) {
  return (
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <OpenDialog channel={props.channel} open={props.open} />
      </ChannelsProvider>
    </QueryClientProvider>
  )
}

beforeEach(() => {
  vi.useFakeTimers()
})

afterEach(() => {
  vi.useRealTimers()
})

test('renders one card per window instead of the one-line list', () => {
  render(<Tree channel={channelWith({ windows })} open />)

  expect(screen.getByText('5-hour')).toBeInTheDocument()
  expect(screen.getByText('Weekly')).toBeInTheDocument()
  expect(screen.getAllByRole('progressbar')).toHaveLength(2)
  expect(screen.queryByText(/^5-hour:/)).not.toBeInTheDocument()
  expect(screen.queryByRole('list')).not.toBeInTheDocument()
})

test('keeps the summary and the one-line list for a channel without windows', () => {
  render(
    <Tree
      channel={channelWith({
        amount: 12.5,
        currency: 'USD',
        windows: [],
        error: 'boom',
      })}
      open
    />
  )

  expect(screen.getByText('Current Balance')).toBeInTheDocument()
  expect(screen.getByText(/^Last updated:/)).toBeInTheDocument()
  expect(screen.getByText(/Last error:/)).toHaveTextContent('boom')
  expect(screen.queryByRole('progressbar')).not.toBeInTheDocument()
})

test('shows the last query error beside the cards', () => {
  render(
    <Tree channel={channelWith({ windows, error: 'upstream timeout' })} open />
  )

  expect(screen.getAllByRole('progressbar')).toHaveLength(2)
  expect(screen.getByText(/Last error:/)).toHaveTextContent('upstream timeout')
})

test('runs one countdown interval only while the dialog is open with windows', () => {
  const withWindows = channelWith({ windows })
  const withoutWindows = channelWith({ windows: [] })
  const { rerender } = render(<Tree channel={withoutWindows} open />)
  const withoutCountdown = vi.getTimerCount()

  rerender(<Tree channel={withWindows} open />)
  expect(vi.getTimerCount()).toBe(withoutCountdown + 1)

  rerender(<Tree channel={withWindows} open={false} />)
  expect(vi.getTimerCount()).toBe(withoutCountdown)
})
