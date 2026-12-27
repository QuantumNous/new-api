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
import { describe, expect, test } from 'vitest'

import type { QuotaDataItem } from '@/features/dashboard/types'
import type { TimeGranularity } from '@/lib/time'

import { processChartData, processUserChartData } from '../charts'

const cases: Array<{
  granularity: TimeGranularity
  start: string
  interval: number
  labels: string[]
}> = [
  {
    granularity: 'hour',
    start: '2025-12-31T20:00:00',
    interval: 3600,
    labels: [
      '12-31 20:00',
      '12-31 21:00',
      '12-31 22:00',
      '12-31 23:00',
      '01-01 00:00',
      '01-01 01:00',
      '01-01 02:00',
      '01-01 03:00',
    ],
  },
  {
    granularity: 'day',
    start: '2025-12-27T12:00:00',
    interval: 86400,
    labels: [
      '12-27',
      '12-28',
      '12-29',
      '12-30',
      '12-31',
      '01-01',
      '01-02',
      '01-03',
    ],
  },
  {
    granularity: 'week',
    start: '2025-11-29T12:00:00',
    interval: 604800,
    labels: [
      '11-29 - 12-05',
      '12-06 - 12-12',
      '12-13 - 12-19',
      '12-20 - 12-26',
      '12-27 - 01-02',
      '01-03 - 01-09',
      '01-10 - 01-16',
      '01-17 - 01-23',
    ],
  },
]

function unorderedUsage(start: string, interval: number): QuotaDataItem[] {
  const first = new Date(start).getTime() / 1000
  const rows = Array.from({ length: 8 }, (_, i) => ({
    created_at: first + i * interval,
    model_name: 'model-a',
    username: 'alice',
    quota: (i + 1) * 500000,
    count: i + 1,
  }))
  // Same hour, or a second hourly record within the same day/week label.
  const duplicate = {
    ...rows[0],
    created_at: first + (interval === 3600 ? 0 : 3600),
    quota: 5000000,
    count: 10,
  }
  return [
    rows[7],
    rows[2],
    duplicate,
    rows[5],
    rows[0],
    rows[6],
    rows[1],
    rows[4],
    rows[3],
  ]
}

describe.each(cases)('dashboard $granularity chart chronology', (scenario) => {
  test('orders model buckets across New Year while aggregating repeated labels', () => {
    const data = unorderedUsage(scenario.start, scenario.interval)
    const original = structuredClone(data)
    const result = processChartData(data, scenario.granularity)

    for (const key of ['spec_line', 'spec_area', 'spec_model_line'] as const) {
      const values: Array<{ Time: string; rawQuota: number; Count: number }> =
        result[key].data[0].values
      expect(values.map((row) => row.Time)).toEqual(scenario.labels)
      expect(
        values.map((row) =>
          key === 'spec_model_line' ? row.Count : row.rawQuota / 500000
        )
      ).toEqual([11, 2, 3, 4, 5, 6, 7, 8])
    }
    expect(data).toEqual(original)
  })

  test('orders user buckets across New Year while aggregating repeated labels', () => {
    const data = unorderedUsage(scenario.start, scenario.interval)
    const original = structuredClone(data)
    const result = processUserChartData(data, scenario.granularity)
    const values: Array<{ Time: string; rawQuota: number }> =
      result.spec_user_trend.data[0].values

    expect(values.map((row) => row.Time)).toEqual(scenario.labels)
    expect(values.map((row) => row.rawQuota / 500000)).toEqual([
      11, 2, 3, 4, 5, 6, 7, 8,
    ])
    expect(data).toEqual(original)
  })

  test('fills five missing intervals between two recorded endpoints', () => {
    const first = modelUsageAt(scenario.start, 1, 500000)
    const last = {
      ...first,
      created_at: first.created_at + 6 * scenario.interval,
      count: 7,
      quota: 3500000,
    }
    const result = processChartData([last, first], scenario.granularity)

    for (const key of ['spec_line', 'spec_area', 'spec_model_line'] as const) {
      const values: Array<{ Time: string; rawQuota: number; Count: number }> =
        result[key].data[0].values
      expect(values.map((row) => row.Time)).toEqual(scenario.labels.slice(0, 7))
      expect(
        values.map((row) =>
          key === 'spec_model_line' ? row.Count : row.rawQuota / 500000
        )
      ).toEqual([1, 0, 0, 0, 0, 0, 7])
    }
    expect(result.spec_area.point.visible).toBe(false)
    expect(result.spec_model_line.point.visible).toBe(false)
  })

  test('shows one visible point when multiple records share a time label', () => {
    const first = modelUsageAt(scenario.start, 2, 2000)
    const second = {
      ...first,
      created_at:
        first.created_at + (scenario.granularity === 'hour' ? 0 : 3600),
      count: 3,
      quota: 3000,
    }
    const result = processChartData([second, first], scenario.granularity)
    const time = scenario.labels[0]

    for (const spec of [result.spec_line, result.spec_area]) {
      expect(spec.data[0].values).toMatchObject([
        { Time: time, rawQuota: 5000 },
      ])
    }
    expect(result.spec_model_line.data[0].values).toMatchObject([
      { Time: time, Count: 5 },
    ])
    expect(result.spec_line.barMaxWidth).toBe(`${100 / 7}%`)
    expect(result.spec_area.point.visible).toBe(true)
    expect(result.spec_model_line.point.visible).toBe(true)
  })
})

function modelUsageAt(time: string, count: number, quota = 0): QuotaDataItem {
  return {
    created_at: new Date(time).getTime() / 1000,
    model_name: 'model-a',
    count,
    quota,
  }
}

describe('sparse model charts', () => {
  test('keeps both weekly labels and their values for two adjacent days', () => {
    const data = [
      modelUsageAt('2026-09-15T08:00:00', 3, 3000),
      modelUsageAt('2026-09-14T19:00:00', 2, 2000),
    ]
    const result = processChartData(data, 'week')

    for (const key of ['spec_line', 'spec_area', 'spec_model_line'] as const) {
      const values: Array<{ Time: string; rawQuota: number; Count: number }> =
        result[key].data[0].values
      expect(values.map((row) => row.Time)).toEqual([
        '09-14 - 09-20',
        '09-15 - 09-21',
      ])
      if (key === 'spec_model_line') {
        expect(values.map((row) => row.Count)).toEqual([2, 3])
      } else {
        expect(values.map((row) => row.rawQuota)).toEqual([2000, 3000])
      }
    }
    expect(result.totalCountDisplay).toBe('5')
  })

  test('keeps the oldest hour when filling recent gaps to seven points', () => {
    const data = [
      modelUsageAt('2026-01-01T08:00:00', 3),
      modelUsageAt('2025-12-31T19:00:00', 2),
      modelUsageAt('2026-01-01T06:00:00', 1),
    ]
    const values: Array<{ Time: string; Count: number }> = processChartData(
      data,
      'hour'
    ).spec_model_line.data[0].values

    expect(values.map((row) => [row.Time, row.Count])).toEqual([
      ['12-31 19:00', 2],
      ['01-01 03:00', 0],
      ['01-01 04:00', 0],
      ['01-01 05:00', 0],
      ['01-01 06:00', 1],
      ['01-01 07:00', 0],
      ['01-01 08:00', 3],
    ])
  })

  test('fills only the missing day between two observations', () => {
    const data = [
      modelUsageAt('2026-01-03T16:00:00', 4),
      modelUsageAt('2026-01-01T02:00:00', 3),
    ]
    const values: Array<{ Time: string; Count: number }> = processChartData(
      data,
      'day'
    ).spec_model_line.data[0].values

    expect(values.map((row) => [row.Time, row.Count])).toEqual([
      ['01-01', 3],
      ['01-02', 0],
      ['01-03', 4],
    ])
  })

  test('does not add empty weeks that overlap observed days', () => {
    const data = [
      modelUsageAt('2026-09-02T08:00:00', 1),
      modelUsageAt('2026-09-14T19:00:00', 2),
      modelUsageAt('2026-09-15T08:00:00', 3),
    ]
    const values: Array<{ Time: string }> = processChartData(data, 'week')
      .spec_model_line.data[0].values

    expect(values.map((row) => row.Time)).toEqual([
      '09-02 - 09-08',
      '09-14 - 09-20',
      '09-15 - 09-21',
    ])
  })
})
