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
import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { DEFAULT_DASHBOARD_CHART_PREFERENCES } from '@/features/dashboard/constants'
import { toIntlLocale } from '@/i18n/languages'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { ModelCharts } from '../model-charts'

vi.mock('@visactor/react-vchart', () => ({ VChart: () => null }))
vi.mock('@visactor/vchart', () => ({
  ThemeManager: { setCurrentTheme: vi.fn() },
}))

let client: QueryClient
const rows = [
  {
    model_name: 'large',
    created_at: 3600,
    quota: 500000,
    count: 6,
    token_used: 123456,
    cache_read_tokens: 10,
  },
  {
    model_name: 'small',
    created_at: 3600,
    quota: 100000,
    count: 2,
    token_used: 500,
    cache_read_tokens: 90,
  },
]
beforeEach(() => {
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  useAuthStore.getState().auth.setUser({ id: 9, username: 'viewer', role: 1 })
})
afterEach(async () => {
  client.clear()
  useAuthStore.setState(useAuthStore.getInitialState(), true)
  await i18next.changeLanguage('en')
})

function renderAnalytics() {
  return render(
    <QueryClientProvider client={client}>
      <ModelCharts
        filters={{
          start_timestamp: new Date(3600_000),
          end_timestamp: new Date(7200_000),
          time_granularity: 'hour',
        }}
        preferences={DEFAULT_DASHBOARD_CHART_PREFERENCES}
      />
    </QueryClientProvider>
  )
}

test('cache rate weights by input and selecting a ranked model narrows only the trend', async () => {
  const user = userEvent.setup()
  const get = vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: [
        {
          ...rows[0],
          input_tokens: 90000,
          cache_rate_read_tokens: 1000,
          cache_read_tokens: 1000,
        },
        {
          ...rows[1],
          token_used: 12000,
          input_tokens: 10000,
          cache_rate_read_tokens: 9000,
          cache_read_tokens: 9000,
        },
        {
          created_at: 7200,
          model_name: 'legacy',
          cache_read_tokens: 900,
          token_used: 1000,
        },
      ],
    },
  })
  renderAnalytics()
  const rate = await screen.findByRole('tab', { name: 'Cache rate' })
  expect(rate).toHaveTextContent('10%')
  await user.click(rate)
  expect(rate).toHaveAttribute('aria-selected', 'true')
  expect(screen.getByTitle('10,000')).toHaveTextContent('10K')
  expect(screen.getByTitle('100,000')).toHaveTextContent('100K')
  expect(screen.queryByRole('tab', { name: 'Share' })).toBeNull()
  const table = screen.getByRole('table')
  const details = within(table).getAllByRole('row')
  expect(details[1]).toHaveTextContent('small')
  expect(details[1]).toHaveTextContent('90%')
  expect(details[2]).toHaveTextContent('1.11%')
  expect(details[3]).toHaveTextContent('—')
  const rank = screen.getByRole('button', { name: /small.*90%/ })
  await user.click(rank)
  expect(rank).toHaveAttribute('aria-pressed', 'true')
  expect(
    screen.getByRole('combobox', { name: 'Cache rate trend' })
  ).toHaveValue('small')
  expect(screen.getByRole('img', { name: /small.*90%/ })).toBeVisible()
  expect(rate).toHaveTextContent('10%')
  await user.click(rank)
  expect(
    screen.getByRole('combobox', { name: 'Cache rate trend' })
  ).toHaveValue('')
  expect(get).toHaveBeenCalledTimes(1)
})

test('the six metrics fit one wide row and reflow in pairs on narrow screens', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data: [] } })
  renderAnalytics()
  const list = await screen.findByRole('tablist', { name: 'Usage metric' })
  expect(within(list).getAllByRole('tab')).toHaveLength(6)
  expect(list).toHaveClass('grid-cols-2', '@lg:grid-cols-3', '@4xl:grid-cols-6')
  const tokens = within(list).getByRole('tab', { name: 'Tokens' })
  expect(within(tokens).getByText('0')).toHaveClass(
    'font-mono',
    'font-bold',
    'tabular-nums'
  )
  expect(within(tokens).getByText('Tokens')).toHaveClass(
    'font-medium',
    'tracking-wide'
  )
  expect(
    screen.getByText('No data available').closest('[data-slot="empty"]')
  ).toHaveClass('min-h-32')
})

test('historical cache reads without input totals show a missing rate, not a zero hit rate', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: rows },
  })
  renderAnalytics()
  const rate = await screen.findByRole('tab', { name: 'Cache rate' })
  expect(rate).toHaveTextContent('—')
  await userEvent.click(rate)
  expect(screen.getByText('No data available')).toBeVisible()
  expect(screen.queryByRole('img', { name: /Cache rate/ })).toBeNull()
})

test('selecting cache reads reorders details and computes shares across the entire result without refetching', async () => {
  const user = userEvent.setup()
  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValue({ data: { success: true, data: rows } })
  renderAnalytics()
  const table = await screen.findByRole('table')
  expect(within(table).getAllByRole('row')[1]).toHaveTextContent('large')
  const reads = screen.getByRole('tab', { name: 'Cache Read' })
  await user.click(reads)
  expect(reads).toHaveAttribute('aria-selected', 'true')
  const first = within(table).getAllByRole('row')[1]
  expect(first).toHaveTextContent('small')
  expect(first).toHaveTextContent('90%')
  expect(get).toHaveBeenCalledTimes(1)
  expect(get).toHaveBeenCalledWith(
    '/api/data/self',
    expect.objectContaining({
      params: expect.objectContaining({
        start_timestamp: 3600,
        end_timestamp: 7200,
      }),
    })
  )
  await user.keyboard('{ArrowRight}{Enter}')
  expect(screen.getByRole('tab', { name: 'Cache Write' })).toHaveAttribute(
    'aria-selected',
    'true'
  )
  expect(screen.getByText('No data available')).toBeVisible()
  expect(screen.queryByText('NaN%')).not.toBeInTheDocument()
})

test('a failed response can be retried and an empty result has no fabricated zero chart', async () => {
  vi.spyOn(api, 'get')
    .mockResolvedValueOnce({ data: { success: false, message: 'Unavailable' } })
    .mockResolvedValueOnce({ data: { success: true, data: [] } })
  renderAnalytics()
  expect(screen.queryByRole('table')).toBeNull()
  await userEvent.click(await screen.findByRole('button', { name: 'Retry' }))
  expect(await screen.findByText('No data available')).toBeVisible()
  expect(screen.queryByRole('table')).toBeNull()
})

test('language switches localize summary units while the title and table keep exact counts', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: [{ ...rows[0], token_used: 16741469 }, rows[1]],
    },
  })
  renderAnalytics()
  const table = await screen.findByRole('table')
  const tokens = screen.getByRole('tab', { name: 'Tokens' })
  const requests = screen.getByRole('tab', { name: 'Requests' })
  for (const code of [
    'zhCN',
    'zhTW',
    'en',
    'fr',
    'ru',
    'ja',
    'vi',
    'invalid!',
  ]) {
    await act(async () => {
      await i18next.changeLanguage(code)
    })
    const locale = toIntlLocale(code)
    const decimal = new Intl.NumberFormat(locale)
    const compact = new Intl.NumberFormat(locale, {
      notation: 'compact',
      maximumFractionDigits: 1,
    })
    expect(tokens.textContent).toContain(compact.format(16741969))
    expect(tokens.title).toContain(decimal.format(16741969))
    expect(tokens.textContent).toContain(decimal.format(279032.82))
    expect(requests).toHaveTextContent('8')
    expect(
      within(table).getByText(decimal.format(16741469), {
        normalizer: (text) => text,
      })
    ).toBeVisible()
  }
})

test('a long model name stays in the pinned column and the detail table pages beyond the top series', async () => {
  const longName =
    'provider/very-long-model-name-that-must-not-expand-the-dashboard'
  const sample = [
    longName,
    'b',
    'c',
    'd',
    'e',
    'f',
    'g',
    'h',
    'i',
    'j',
    'k',
  ].map((name, index) => ({
    ...rows[0],
    model_name: name,
    count: 11 - index,
  }))
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: sample },
  })
  renderAnalytics()
  const table = await screen.findByRole('table')
  expect(within(table).getByText(longName)).toHaveClass('truncate')
  expect(within(table).getByRole('cell', { name: longName })).toHaveClass(
    'sticky'
  )
  expect(within(table).queryByText('k')).toBeNull()
  const next = screen.getByRole('button', { name: 'Go to next page' })
  await userEvent.click(next)
  expect(within(table).getByText('k')).toBeVisible()
  expect(next).toBeDisabled()
  await userEvent.click(screen.getByRole('tab', { name: 'Tokens' }))
  expect(within(table).getByText('b')).toBeVisible()
})

test('admin scope sends the selected username and labels the filtered report', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 15, username: 'operator', role: 10 })
  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValue({ data: { success: true, data: rows } })
  render(
    <QueryClientProvider client={client}>
      <ModelCharts
        filters={{
          username: 'alice',
          start_timestamp: new Date(3600_000),
          end_timestamp: new Date(7200_000),
        }}
        preferences={DEFAULT_DASHBOARD_CHART_PREFERENCES}
      />
    </QueryClientProvider>
  )
  expect(await screen.findByText('alice')).toBeVisible()
  expect(get).toHaveBeenCalledWith(
    '/api/data',
    expect.objectContaining({
      params: expect.objectContaining({ username: 'alice' }),
    })
  )
})
