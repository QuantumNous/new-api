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
import { dataScheme as vchartDefaultDataScheme } from '@visactor/vchart/esm/theme/color-scheme/builtin/default'

import dayjs from '@/lib/dayjs'
import { formatLogQuota, formatNumber, formatQuota } from '@/lib/format'
import { formatChartTime, type TimeGranularity } from '@/lib/time'

import { MAX_CHART_TREND_POINTS } from '../constants'
import type {
  AnalyticsMetric,
  ProcessedChartData,
  ProcessedUserChartData,
  QuotaDataItem,
  UsageAggregation,
  UsageMetric,
  UsageRange,
  UsageRow,
  UsageTotals,
} from '../types'
import {
  addUsage,
  cacheRate,
  emptyUsage,
  formatUsageCount,
  usageValues,
} from './stats'

type TFunction = (key: string) => string
type ChartOptions = {
  cornerRadius?: number
  labelColor?: string
  range?: UsageRange
  metric?: UsageMetric
  locale?: Intl.LocalesArgument
}
type TooltipLine = { key: string; value: string | number }
type Datum = Record<string, unknown>

export function getDashboardChartColors(domainLength: number): string[] {
  const scheme =
    vchartDefaultDataScheme.find(
      (item) => !item.maxDomainLength || domainLength <= item.maxDomainLength
    ) ?? vchartDefaultDataScheme.at(-1)
  return (scheme?.scheme ?? []).filter(
    (color): color is string => typeof color === 'string'
  )
}

export function aggregateUsage(
  data: QuotaDataItem[],
  dimension: 'model_name' | 'username',
  granularity: TimeGranularity,
  metric: AnalyticsMetric,
  t: TFunction,
  range?: UsageRange
): UsageAggregation {
  const totals = emptyUsage()
  const byName = new Map<string, UsageRow>()
  const buckets = new Map<number, Map<string, UsageTotals>>()
  const timeKeys = new Map<number, number>()
  const first =
    range?.start_timestamp ??
    data.reduce(
      (min, row) =>
        Number.isFinite(row.created_at) ? Math.min(min, row.created_at) : min,
      Infinity
    )
  const anchor = dayjs.unix(first).startOf('day')
  const anchorDate = Date.UTC(anchor.year(), anchor.month(), anchor.date())
  const bucketStart = (ts: number): number => {
    if (granularity === 'hour') return ts - (ts % 3600)
    const date = dayjs.unix(ts).startOf('day')
    if (granularity === 'day') return date.unix()
    // Compare calendar dates, since a local day can start at 01:00.
    const localDate = Date.UTC(date.year(), date.month(), date.date())
    const weeks = Math.floor((localDate - anchorDate) / (7 * 86_400_000))
    return anchor.add(weeks, 'week').startOf('day').unix()
  }

  for (const row of data) {
    const ts = row.created_at
    if (!Number.isFinite(ts)) continue
    let time = timeKeys.get(ts)
    if (time === undefined) {
      time = bucketStart(ts)
      timeKeys.set(ts, time)
    }
    const name = row[dimension] || t('Unknown')
    const values = usageValues(row)
    const summary = byName.get(name) ?? { name, ...emptyUsage() }
    const bucket = buckets.get(time) ?? new Map<string, UsageTotals>()
    const point = bucket.get(name)
    if (point) addUsage(point, values)
    else bucket.set(name, values)
    addUsage(summary, values)
    addUsage(totals, values)
    byName.set(name, summary)
    buckets.set(time, bucket)
  }

  const rows = [...byName.values()].sort((a, b) => {
    const delta =
      metric === 'cacheRate'
        ? (cacheRate(b) ?? -1) - (cacheRate(a) ?? -1)
        : b[metric] - a[metric]
    return delta || a.name.localeCompare(b.name)
  })
  if (buckets.size === 0) return { rows, totals, timeline: [] }
  let start = bucketStart(first)
  let end = range ? bucketStart(range.end_timestamp) : start
  if (!range) {
    for (const ts of buckets.keys()) end = Math.max(end, ts)
  }
  if (!range && dimension === 'model_name') {
    start = Math.min(
      start,
      bucketStart(
        dayjs
          .unix(end)
          .subtract(MAX_CHART_TREND_POINTS - 1, granularity)
          .unix()
      )
    )
  }
  // Bound padding on very long custom ranges. Always retain all observed buckets.
  const span = dayjs.unix(end).diff(dayjs.unix(start), granularity)
  if (span <= 1500) {
    for (let time = start; time <= end;) {
      if (!buckets.has(time)) buckets.set(time, new Map())
      const next = dayjs.unix(time).add(1, granularity)
      time = granularity === 'hour' ? next.unix() : next.startOf('day').unix()
    }
  }
  const includeYear = end - start >= 365 * 86400
  const labels = new Set<string>()
  const timeline = [...buckets]
    .sort(([a], [b]) => a - b)
    .map(([ts, bucket]) => {
      const date = dayjs.unix(ts)
      let label = formatChartTime(ts, granularity)
      if (granularity === 'hour') label = date.format('MM-DD HH:mm')
      if (granularity === 'week' && range && ts === end) {
        label = `${date.format('MM-DD')} - ${dayjs.unix(range.end_timestamp).format('MM-DD')}`
      }
      if (includeYear) label = date.format('YYYY-') + label
      // A repeated local hour during a daylight-saving transition is a distinct sample.
      if (labels.has(label)) label += ` ${date.format('Z')}`
      labels.add(label)
      return { label, bucket }
    })
  return { rows, totals, timeline }
}

export function cacheRateTrend(
  timeline: UsageAggregation['timeline'],
  selected: string
) {
  return timeline.map(({ label, bucket }) => {
    const totals = emptyUsage()
    if (selected) {
      const point = bucket.get(selected)
      if (point) addUsage(totals, point)
    } else {
      for (const point of bucket.values()) addUsage(totals, point)
    }
    return { time: label, rate: cacheRate(totals) }
  })
}

function trendSpec(
  type: 'bar' | 'area' | 'line',
  values: Datum[],
  category: 'Model' | 'User',
  field: 'rawQuota' | 'Count' | 'value',
  names: string[],
  metric: UsageMetric,
  t: TFunction,
  locale?: Intl.LocalesArgument
) {
  const format = (value: number) =>
    metric === 'quota' ? formatLogQuota(value) : formatNumber(value, locale)
  return {
    type,
    animation: false,
    data: [{ id: 'usage', values }],
    xField: 'Time',
    yField: field,
    seriesField: category,
    stack: type === 'bar',
    color: {
      type: 'ordinal',
      domain: names,
      range: getDashboardChartColors(names.length),
    },
    legends: { visible: true, orient: 'bottom', item: { maxWidth: 180 } },
    axes: [
      { orient: 'bottom', type: 'band', label: { autoHide: true } },
      {
        orient: 'left',
        type: 'linear',
        label: {
          formatMethod: (v: number) => {
            if (metric === 'quota') return formatQuota(Number(v))
            return formatUsageCount(Number(v), locale)
          },
        },
      },
    ],
    area: { style: { fillOpacity: 0.08 } },
    line: { style: { lineWidth: 2 } },
    point: { visible: values.length <= names.length * 7 },
    tooltip: {
      mark: {
        content: [
          {
            key: (d: Datum) => d[category],
            value: (d: Datum) => format(Number(d[field])),
          },
        ],
      },
      dimension: {
        content: [
          { key: (d: Datum) => d[category], value: (d: Datum) => d[field] },
        ],
        updateContent: (lines: TooltipLine[]) => {
          const total = lines.reduce((sum, line) => sum + Number(line.value), 0)
          const sorted = lines
            .filter((line) => Number(line.value) !== 0)
            .sort((a, b) => Number(b.value) - Number(a.value))
          const visible = sorted
            .slice(0, 12)
            .map((line) => ({ ...line, value: format(Number(line.value)) }))
          if (sorted.length > 12) {
            const remainder = sorted
              .slice(12)
              .reduce((sum, line) => sum + Number(line.value), 0)
            visible.push({ key: t('Other'), value: format(remainder) })
          }
          return [{ key: t('Total:'), value: format(total) }, ...visible]
        },
      },
    },
  }
}

function rankingSpec(
  rows: Datum[],
  category: 'Model' | 'User',
  field: 'Count' | 'value',
  names: string[],
  metric: UsageMetric,
  options: ChartOptions
) {
  const { locale } = options
  const largest = rows.reduce(
    (max, row) => Math.max(max, Number(row[field])),
    0
  )
  return {
    type: 'bar',
    // Animated updates can misalign bars and parse localized labels as bare numbers.
    animation: false,
    data: [{ id: 'rank', values: rows }],
    xField: field,
    yField: category,
    seriesField: category,
    direction: 'horizontal',
    barMaxWidth: 24,
    bar: { style: { cornerRadius: options.cornerRadius ?? 0 } },
    color: {
      type: 'ordinal',
      domain: names,
      range: getDashboardChartColors(names.length),
    },
    legends: { visible: false },
    axes: [
      { orient: 'left', type: 'band', label: { maxLineWidth: 130 } },
      { orient: 'bottom', type: 'linear', visible: false, max: largest * 1.45 },
    ],
    label: {
      visible: true,
      position: 'outside',
      style: { fill: options.labelColor },
      formatMethod: (v: string) => {
        const value = Number(v)
        if (metric === 'quota') return formatQuota(value)
        return formatUsageCount(value, locale)
      },
    },
    tooltip: {
      mark: {
        content: [
          {
            key: (d: Datum) => d[category],
            value: (d: Datum) =>
              metric === 'quota'
                ? formatLogQuota(Number(d[field]))
                : formatNumber(Number(d[field]), locale),
          },
        ],
      },
    },
  }
}

export function processChartData(
  data: QuotaDataItem[],
  timeGranularity: TimeGranularity = 'day',
  t: TFunction = (key) => key,
  chartCornerRadius?: number,
  options: ChartOptions = {}
): ProcessedChartData {
  const metric = options.metric ?? 'requests'
  const { rows, totals, timeline } = aggregateUsage(
    data,
    'model_name',
    timeGranularity,
    metric,
    t,
    options.range
  )
  // Bound the series count, not the totals. The detail table retains every model.
  const ranked = rows.filter((row) => row[metric] > 0)
  const top = ranked.slice(0, 10)
  const topNames = new Set(top.map((row) => row.name))
  let other = t('Other')
  while (topNames.has(other)) other += ' …'
  const rankValues = top.map((row) => ({ Model: row.name, Count: row[metric] }))
  if (ranked.length > top.length) {
    rankValues.push({
      Model: other,
      Count: ranked
        .slice(top.length)
        .reduce((sum, row) => sum + row[metric], 0),
    })
  }
  const names = rankValues.map((row) => row.Model)
  const points = timeline.flatMap(({ label, bucket }) => {
    const remainder = emptyUsage()
    for (const [name, values] of bucket) {
      if (!topNames.has(name)) addUsage(remainder, values)
    }
    return names.map((name) => {
      const point = name === other ? remainder : bucket.get(name)
      return {
        Time: label,
        Model: name,
        Count: point?.[metric] ?? 0,
        rawQuota: point?.quota ?? 0,
      }
    })
  })
  const color = {
    type: 'ordinal',
    domain: names,
    range: getDashboardChartColors(names.length),
  }
  const format = (value: number) =>
    metric === 'quota'
      ? formatLogQuota(value)
      : formatNumber(value, options.locale)
  const share = (value: number) =>
    totals[metric] > 0
      ? `${formatNumber((value / totals[metric]) * 100, options.locale)}%`
      : '—'
  return {
    rows,
    totals,
    spec_line: trendSpec(
      'bar',
      points,
      'Model',
      'rawQuota',
      names,
      'quota',
      t,
      options.locale
    ),
    spec_area: trendSpec(
      'area',
      points,
      'Model',
      'rawQuota',
      names,
      'quota',
      t,
      options.locale
    ),
    spec_model_line: trendSpec(
      'line',
      points,
      'Model',
      'Count',
      names,
      metric,
      t,
      options.locale
    ),
    spec_pie: {
      type: 'pie',
      data: [
        {
          id: 'share',
          values: rankValues.map((row) => ({
            type: row.Model,
            value: row.Count,
          })),
        },
      ],
      valueField: 'value',
      categoryField: 'type',
      outerRadius: 0.7,
      innerRadius: 0.44,
      padAngle: 0.6,
      pie: {
        style:
          chartCornerRadius == null ? {} : { cornerRadius: chartCornerRadius },
      },
      legends: { visible: true, orient: 'bottom', item: { maxWidth: 180 } },
      label: {
        visible: true,
        style: { fill: options.labelColor, fontSize: 11 },
        line: { line1MinLength: 9, line2MinLength: 5 },
        spaceWidth: 3,
        formatMethod: (_label: string, datum: Datum) =>
          share(Number(datum.value)),
      },
      color,
      tooltip: {
        mark: {
          content: [
            {
              key: (d: Datum) => d.type,
              value: (d: Datum) =>
                `${format(Number(d.value))} · ${share(Number(d.value))}`,
            },
          ],
        },
      },
    },
    spec_rank_bar: rankingSpec(rankValues, 'Model', 'Count', names, metric, {
      ...options,
      cornerRadius: chartCornerRadius,
    }),
  }
}

export function processUserChartData(
  data: QuotaDataItem[],
  timeGranularity: TimeGranularity = 'day',
  t: TFunction = (key) => key,
  limit = 10,
  options: ChartOptions = {}
): ProcessedUserChartData {
  const metric = options.metric ?? 'quota'
  const { rows, totals, timeline } = aggregateUsage(
    data,
    'username',
    timeGranularity,
    metric,
    t,
    options.range
  )
  const top = rows.filter((row) => row[metric] > 0).slice(0, limit)
  const names = top.map((row) => row.name)
  const rankValues = top.map((row) => ({ User: row.name, value: row[metric] }))
  const points = timeline.flatMap(({ label, bucket }) =>
    names.map((User) => ({
      Time: label,
      User,
      value: bucket.get(User)?.[metric] ?? 0,
      rawQuota: bucket.get(User)?.quota ?? 0,
    }))
  )
  return {
    rows,
    totals,
    total: totals[metric],
    topCount: top.length,
    subtotal: top.reduce((sum, row) => sum + row[metric], 0),
    spec_user_trend: trendSpec(
      'line',
      points,
      'User',
      'value',
      names,
      metric,
      t,
      options.locale
    ),
    spec_user_rank: rankingSpec(
      rankValues,
      'User',
      'value',
      names,
      metric,
      options
    ),
  }
}
