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
import { VChart } from '@visactor/react-vchart'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { Button } from '@/components/ui/button'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Progress } from '@/components/ui/progress'
import { Skeleton } from '@/components/ui/skeleton'
import { cacheRateTrend } from '@/features/dashboard/lib/charts'
import { cacheRate, formatCacheRate } from '@/features/dashboard/lib/stats'
import type { UsageAggregation } from '@/features/dashboard/types'
import { toIntlLocale } from '@/i18n/languages'
import { useThemeColor } from '@/lib/theme-color'
import { useChartTheme } from '@/lib/use-chart-theme'
import { VCHART_OPTION } from '@/lib/vchart'

import { PanelWrapper } from './panel-wrapper'
import { UsageCount } from './usage-count'

interface CacheRateChartsProps {
  data: UsageAggregation
  dimension: 'model' | 'user'
  limit: number
}

export function CacheRateCharts(props: CacheRateChartsProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const { themeReady, resolvedTheme } = useChartTheme()
  const color = useThemeColor('--primary')
  const [selection, setSelection] = useState('')
  const rows = useMemo(
    () => props.data.rows.filter((row) => row.inputTokens > 0),
    [props.data.rows]
  )
  const selected = rows.find((row) => row.name === selection)
  const name = selected?.name ?? ''
  const totals = selected ?? props.data.totals
  const rate = cacheRate(totals)
  const all = props.dimension === 'model' ? t('All models') : t('All users')
  const points = useMemo(
    () => cacheRateTrend(props.data.timeline, name),
    [props.data.timeline, name]
  )
  if (rate == null) {
    return (
      <EmptyState
        bordered
        className='min-h-32 rounded-[min(1.5rem,var(--radius)*2.5)] p-4'
        title={t('No data available')}
        description={t('Cache rate requires recorded input tokens.')}
      />
    )
  }

  const title = t('Cache rate trend')
  const percent = formatCacheRate(rate, locale)
  let peak = 0
  let samples = 0
  for (const point of points) {
    if (point.rate == null) continue
    peak = Math.max(peak, point.rate)
    samples++
  }
  const ceiling = Math.min(100, (Math.floor(peak / 10) + 1) * 10)
  const formatPoint = (point: { rate: number | null }) =>
    formatCacheRate(point.rate, locale)
  const tooltip = [{ key: t('Cache rate'), value: formatPoint }]
  return (
    <div className='grid min-w-0 gap-3 lg:grid-cols-[minmax(0,1.15fr)_minmax(0,1fr)]'>
      <PanelWrapper
        title={<span className='flex min-h-7 items-center'>{title}</span>}
        className='min-w-0 rounded-[min(1.5rem,var(--radius)*2.5)]'
        contentClassName='p-0 sm:p-0'
        headerActions={
          <NativeSelect
            aria-label={title}
            size='sm'
            value={name}
            className='max-w-[55%] min-w-0 [&_select]:w-full [&_select]:truncate [&_select]:rounded-3xl'
            onChange={(e) => setSelection(e.target.value)}
          >
            <NativeSelectOption value=''>{all}</NativeSelectOption>
            {rows.map((row) => (
              <NativeSelectOption value={row.name} key={row.name}>
                {row.name}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        }
      >
        <div className='text-muted-foreground flex items-center gap-2 px-4 pt-2 text-xs'>
          <span
            className='bg-primary size-2 shrink-0 rounded-full'
            aria-hidden
          />
          <span className='truncate' title={name || all}>
            {name || all}
          </span>
          <span className='text-foreground font-mono font-semibold tabular-nums'>
            {percent}
          </span>
        </div>
        <div
          role='img'
          aria-label={`${title} · ${name || all} · ${percent}`}
          className='h-48 min-w-0 px-1'
        >
          {themeReady ? (
            <VChart
              key={resolvedTheme + name}
              spec={{
                type: 'area',
                theme: resolvedTheme,
                background: 'transparent',
                data: [{ id: 'cache-rate', values: points }],
                xField: 'time',
                yField: 'rate',
                invalidType: 'break',
                color: color ? [color] : undefined,
                area: { style: { fillOpacity: 0.09 } },
                line: { style: { lineWidth: 2 } },
                point: { visible: samples <= 8 },
                axes: [
                  { orient: 'bottom', type: 'band', label: { autoHide: true } },
                  {
                    orient: 'left',
                    type: 'linear',
                    min: 0,
                    max: ceiling,
                    label: {
                      formatMethod: (value: string | number) =>
                        formatCacheRate(Number(value), locale),
                    },
                  },
                ],
                markLine: {
                  y: rate,
                  label: { visible: false },
                  endSymbol: { visible: false },
                  line: {
                    style: {
                      stroke: color,
                      lineDash: [4, 4],
                      strokeOpacity: 0.5,
                    },
                  },
                },
                tooltip: {
                  mark: { content: tooltip },
                  dimension: { content: tooltip },
                },
              }}
              option={VCHART_OPTION}
            />
          ) : (
            <Skeleton className='size-full' />
          )}
        </div>
        <div className='text-muted-foreground flex flex-wrap justify-between gap-1 border-t px-4 py-2 text-xs tabular-nums'>
          <span>
            {t('Measured cache reads')}{' '}
            <b className='text-foreground font-mono font-semibold'>
              <UsageCount value={totals.rateReadTokens} />
            </b>
          </span>
          <span>
            {t('Input Tokens')}{' '}
            <b className='text-foreground font-mono font-semibold'>
              <UsageCount value={totals.inputTokens} />
            </b>
          </span>
        </div>
      </PanelWrapper>
      <PanelWrapper
        title={
          props.dimension === 'model'
            ? t('Model cache rate ranking')
            : t('User cache rate ranking')
        }
        className='min-w-0 rounded-[min(1.5rem,var(--radius)*2.5)]'
        contentClassName='p-1.5 sm:p-1.5'
        headerActions={
          <span className='text-muted-foreground flex min-h-7 shrink-0 items-center text-xs'>
            {t('Top {{count}}', { count: Math.min(rows.length, props.limit) })}
          </span>
        }
      >
        <div className='max-h-64 overflow-y-auto'>
          {rows.slice(0, props.limit).map((row) => {
            const value = cacheRate(row)
            return (
              <Button
                key={row.name}
                variant='ghost'
                type='button'
                title={row.name}
                aria-pressed={name === row.name}
                onClick={() => setSelection(name === row.name ? '' : row.name)}
                className='aria-pressed:bg-primary/10 grid h-9 w-full grid-cols-[minmax(0,1.3fr)_minmax(0,1fr)_4rem] gap-2 rounded-2xl px-2.5 text-left text-xs focus-visible:ring-inset aria-pressed:font-semibold'
              >
                <span className='truncate'>{row.name}</span>
                <Progress
                  aria-hidden
                  value={value}
                  className='[&_[data-slot=progress-indicator]]:rounded-full [&_[data-slot=progress-track]]:h-1.5'
                />
                <span className='text-right font-mono font-semibold tabular-nums'>
                  {formatCacheRate(value, locale)}
                </span>
              </Button>
            )
          })}
        </div>
      </PanelWrapper>
    </div>
  )
}
