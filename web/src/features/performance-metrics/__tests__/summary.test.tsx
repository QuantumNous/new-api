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
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { PerformanceOverview } from '@/features/dashboard/components/models/performance-overview'
import { PerformanceHealthPanel } from '@/features/dashboard/components/overview/performance-health-panel'
import { ModelDetailsPerformance } from '@/features/pricing/components/model-details-performance'
import { UptimeSparkline } from '@/features/pricing/components/model-details-uptime-sparkline'
import { api } from '@/lib/api'

const chart = vi.hoisted(() =>
  vi.fn(
    (_props: {
      spec: { data: { id: string; values: Record<string, unknown>[] }[] }
    }) => null
  )
)
vi.mock('@visactor/react-vchart', () => ({ VChart: chart }))
vi.mock('@visactor/vchart', () => ({
  ThemeManager: { setCurrentTheme: vi.fn() },
}))

let client: QueryClient
beforeEach(() => {
  chart.mockClear()
  client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
})
afterEach(() => client.clear())

const summary = {
  avg_ttft_ms: 180,
  success_rate: 99.01,
  avg_latency_ms: 1009,
  avg_tps: 5,
}
const windowStart = 1789387200
const windowEnd = windowStart + 23 * 3600 + 1800
const groups = [
  {
    group: 'a',
    success_rate: 100,
    avg_latency_ms: 1000,
    avg_ttft_ms: 100,
    avg_tps: 5,
    series: [
      {
        ts: windowStart,
        avg_ttft_ms: 100,
        avg_latency_ms: 1000,
        success_rate: 100,
        avg_tps: 5,
      },
    ],
  },
  {
    group: 'b',
    success_rate: 0,
    avg_latency_ms: 2000,
    avg_ttft_ms: 0,
    avg_tps: 0,
    series: [
      {
        ts: windowStart,
        avg_ttft_ms: 0,
        avg_latency_ms: 2000,
        success_rate: 0,
        avg_tps: 0,
      },
    ],
  },
]

const report = {
  success: true,
  data: {
    model_name: 'test-model',
    summary,
    series: [
      {
        ts: windowStart,
        avg_ttft_ms: 100,
        avg_latency_ms: 1009,
        success_rate: 99.01,
        avg_tps: 5,
      },
    ],
    window_start: windowStart,
    window_end: windowEnd,
    groups,
  },
}

function renderModelDetails(withData = true) {
  if (withData) client.setQueryData(['perf-metrics', 'test-model'], report)
  return render(
    <QueryClientProvider client={client}>
      <ModelDetailsPerformance
        model={{
          id: 1,
          model_name: 'test-model',
          quota_type: 0,
          model_ratio: 1,
          completion_ratio: 1,
          enable_groups: ['a', 'b'],
        }}
      />
    </QueryClientProvider>
  )
}

describe('server performance summaries', () => {
  it.each([PerformanceHealthPanel, PerformanceOverview])(
    'shows the site-wide weighted summary on the administrator dashboard',
    async (Component) => {
      const request = vi.spyOn(api, 'get').mockResolvedValue({
        data: {
          success: true,
          data: {
            summary,
            models: groups.map((group) => ({
              ...group,
              model_name: group.group,
            })),
          },
        },
      })
      render(
        <QueryClientProvider client={client}>
          <Component />
        </QueryClientProvider>
      )
      expect(await screen.findByText('99.01%')).toBeVisible()
      expect(request).toHaveBeenCalledWith('/api/data/perf-metrics/summary', {
        params: { hours: 24 },
      })
      expect(screen.queryByText('50.00%')).not.toBeInTheDocument()
      expect(screen.getByText('1.01s')).toBeVisible()
      expect(screen.getByText('180ms')).toBeVisible()
      if (Component === PerformanceHealthPanel) {
        expect(screen.getByText('180ms').closest('.grid')).toHaveClass(
          'grid-cols-2',
          'lg:grid-cols-4'
        )
        expect(
          screen.getByText('Average TTFT', { selector: 'span' })
        ).toHaveClass('break-words')
        const models = screen.getByRole('table', {
          name: 'Top models by traffic',
        })
        expect(models.closest('[data-slot="table-container"]')).toHaveClass(
          'overflow-x-auto'
        )
        expect(within(models).getByText('100ms')).toBeVisible()
        expect(within(models).getByText('2.00s')).toBeVisible()
      }
    }
  )

  it.each([PerformanceHealthPanel, PerformanceOverview])(
    'keeps the last performance report visible through a failed refresh and retry',
    async (Component) => {
      const result = {
        models: [{ ...groups[0], model_name: 'test-model' }],
        summary,
      }
      vi.spyOn(api, 'get')
        .mockResolvedValueOnce({ data: { success: true, data: result } })
        .mockRejectedValueOnce(new Error('offline'))
        .mockResolvedValueOnce({
          data: {
            success: true,
            data: { ...result, summary: { ...summary, avg_ttft_ms: 234 } },
          },
        })
      render(
        <QueryClientProvider client={client}>
          <Component />
        </QueryClientProvider>
      )
      expect(await screen.findByText('180ms')).toBeVisible()
      await act(async () => {
        await client.refetchQueries({
          queryKey: ['dashboard-perf-metrics-summary', 24],
        })
      })
      const retry = await screen.findByRole('button', { name: 'Retry' })
      expect(screen.getByText('180ms')).toBeVisible()
      await userEvent.click(retry)
      expect(await screen.findByText('234ms')).toBeVisible()
      expect(screen.queryByText('Failed to query statistics')).toBeNull()
    }
  )

  it('retries a failed model performance request after the initial loading state', async () => {
    let rejectRequest!: (error: Error) => void
    const pending = new Promise<never>((_, reject) => {
      rejectRequest = reject
    })
    vi.spyOn(api, 'get')
      .mockReturnValueOnce(pending)
      .mockResolvedValueOnce({ data: report })
    renderModelDetails(false)
    expect(screen.getByText('Loading...')).toBeVisible()
    rejectRequest(new Error('offline'))
    await userEvent.click(await screen.findByRole('button', { name: 'Retry' }))
    expect(await screen.findByText('180ms')).toBeVisible()
    expect(screen.queryByText('Failed to query statistics')).toBeNull()
  })

  it('uses the server summary and counts intervals with failures without inferring outages', () => {
    renderModelDetails()
    expect(screen.getByText('180ms').closest('.grid')).toHaveClass(
      'grid-cols-2',
      'lg:grid-cols-4'
    )
    expect(screen.getByText('180ms')).toBeVisible()
    expect(screen.getByText('99.01%')).toBeVisible()
    expect(screen.queryByText('50.00%')).not.toBeInTheDocument()
    expect(screen.getByText('Intervals with failures')).toBeVisible()
    expect(screen.getByText('1 / 1')).toBeVisible()
    expect(
      screen.queryByText('1 incidents in the last 24 hours')
    ).not.toBeInTheDocument()
  })

  it('feeds the uptime chart from the backend series rather than group averages', async () => {
    renderModelDetails()
    await waitFor(() => expect(chart).toHaveBeenCalled())
    const specs = chart.mock.calls.map(([props]) => props.spec)
    const uptime = specs.find((value) => value.data[0].id === 'uptime')
    const uptimeValues = uptime?.data[0].values.map((value) => value.uptime)
    expect(uptimeValues).toContain(99.01)
    expect(uptimeValues).not.toContain(50)
  })

  it('shows each group success rate in its own sparkline label', () => {
    renderModelDetails()
    expect(
      screen.getByRole('img', { name: 'Success rate 100.00%' })
    ).toBeVisible()
    expect(screen.getByText('100.00%')).toBeVisible()
    expect(screen.getByText('0.00%')).toBeVisible()
  })

  it('displays the supplied group summary instead of averaging hourly percentages', () => {
    render(
      <UptimeSparkline
        overallSuccessRate={99.01}
        series={[
          {
            date: '2026-09-14T11:00:00Z',
            uptime_pct: 100,
            incidents: 0,
            outage_minutes: 0,
          },
          {
            date: '2026-09-14T12:00:00Z',
            uptime_pct: 0,
            incidents: 1,
            outage_minutes: 0,
          },
        ]}
      />
    )
    expect(screen.getByText('99.01%')).toBeVisible()
    expect(screen.queryByText('50.00%')).not.toBeInTheDocument()
  })

  it('keeps an empty summary unknown instead of inventing a zero success rate', () => {
    client.setQueryData(['dashboard-perf-metrics-summary', 24], {
      success: true,
      data: { models: [], summary: null },
    })
    render(
      <QueryClientProvider client={client}>
        <PerformanceHealthPanel />
      </QueryClientProvider>
    )
    expect(screen.getAllByText('—')).toHaveLength(4)
    expect(screen.queryByText('0.00%')).not.toBeInTheDocument()
  })
})
