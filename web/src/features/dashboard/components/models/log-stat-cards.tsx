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
import { CalendarDays } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { IconBadge } from '@/components/ui/icon-badge'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import {
  TIME_GRANULARITY_OPTIONS,
  USAGE_METRICS,
} from '@/features/dashboard/constants'
import { useUsageMetrics } from '@/features/dashboard/hooks/use-dashboard-config'
import {
  cacheRate,
  formatCacheRate,
  formatUsageCount,
} from '@/features/dashboard/lib/stats'
import type {
  AnalyticsMetric,
  UsageMetric,
  UsageRange,
  UsageTotals,
} from '@/features/dashboard/types'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import { formatLogQuota, formatNumber, formatQuota } from '@/lib/format'
import type { TimeGranularity } from '@/lib/time'
import { cn } from '@/lib/utils'

const ANALYTICS_METRICS = [...USAGE_METRICS, 'cacheRate'] as const

type LogStatCardsProps = {
  totals: UsageTotals
  range: UsageRange
  scope: string
} & (
  | {
      granularity: TimeGranularity
      metric: AnalyticsMetric
      onMetricChange: (metric: AnalyticsMetric) => void
    }
  | {
      granularity?: never
      metric: UsageMetric
      onMetricChange: (metric: UsageMetric) => void
    }
)

export function LogStatCards(props: LogStatCardsProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const metrics = useUsageMetrics()
  const totals = props.totals
  const rate = formatCacheRate(cacheRate(totals), locale)
  const keys = props.granularity ? ANALYTICS_METRICS : USAGE_METRICS
  const minutes = (props.range.end_timestamp - props.range.start_timestamp) / 60
  const granularity = TIME_GRANULARITY_OPTIONS.find(
    (option) => option.value === props.granularity
  )
  const start = dayjs.unix(props.range.start_timestamp)
  const end = dayjs.unix(props.range.end_timestamp)
  const caption = (key: AnalyticsMetric) => {
    if (key === 'cacheRate') return t('Based on input tokens')
    if (key === 'cacheRead' && !props.granularity) {
      return `${metrics.cacheRate.title} ${rate}`
    }
    if (key === 'requests' || key === 'tokens') {
      if (minutes <= 0) return '—'
      const rate = totals[key] / minutes
      const average =
        rate > 0 && rate < 0.01
          ? `<${formatNumber(0.01, locale)}`
          : formatNumber(rate, locale)
      return `${key === 'requests' ? t('Average RPM') : t('Average TPM')} ${average}`
    }
    if (!totals.requests) return '—'
    const average = totals[key] / totals.requests
    const value =
      key === 'quota' ? formatLogQuota(average) : formatNumber(average, locale)
    return `${t('Per request')} ${value}`
  }

  return (
    <div className='@container space-y-2'>
      <div className='text-muted-foreground flex flex-wrap items-center gap-x-2 gap-y-1 text-xs'>
        <span
          className='text-foreground max-w-full truncate font-medium'
          title={props.scope}
        >
          {props.scope}
        </span>
        <CalendarDays aria-hidden className='size-3.5' />
        <span className='tabular-nums'>
          {start.format('YYYY-MM-DD HH:mm')} – {end.format('YYYY-MM-DD HH:mm')}
        </span>
        {granularity && <span>· {t(granularity.label)}</span>}
        <span className='sm:ml-auto'>{t('Hourly totals may be delayed.')}</span>
      </div>
      <Tabs
        value={props.metric}
        onValueChange={(key) => {
          if (key === 'cacheRate') {
            if (props.granularity) props.onMetricChange(key)
            return
          }
          props.onMetricChange(key as UsageMetric)
        }}
      >
        <TabsList
          aria-label={granularity ? t('Usage metric') : t('Flow width metric')}
          className={cn(
            'grid w-full grid-cols-2 gap-2 bg-transparent p-0 group-data-horizontal/tabs:h-auto',
            props.granularity
              ? '@lg:grid-cols-3 @4xl:grid-cols-6'
              : '@3xl:grid-cols-5'
          )}
        >
          {keys.map((key) => {
            const { title, icon: Icon, tone } = metrics[key]
            let full = rate
            let display = rate
            if (key === 'quota') {
              full = formatLogQuota(totals.quota)
              display = formatQuota(totals.quota)
            } else if (key !== 'cacheRate') {
              full = formatNumber(totals[key], locale)
              display = formatUsageCount(totals[key], locale)
            }
            const description = caption(key)
            return (
              <TabsTrigger
                key={key}
                value={key}
                aria-label={title}
                aria-description={`${full} · ${description}`}
                title={`${title} · ${full}`}
                className={cn(
                  'bg-card text-foreground border-border hover:bg-muted/40 data-active:border-primary/65 data-active:bg-primary/5 dark:data-active:border-primary/65 dark:data-active:bg-primary/10 h-full min-w-0 flex-col items-start justify-start gap-1 rounded-[min(1.25rem,var(--radius)*2.25)] px-3 py-2.5 text-left whitespace-normal @3xl:py-3 @6xl:px-4',
                  !props.granularity &&
                    key === 'quota' &&
                    'col-span-2 flex-row flex-wrap items-center justify-between gap-x-2 @3xl:col-span-1 @3xl:flex-col @3xl:flex-nowrap @3xl:items-start @3xl:justify-start'
                )}
              >
                <span className='text-muted-foreground flex items-center gap-1.5 text-xs leading-4 font-medium tracking-wide @5xl:gap-2 @5xl:tracking-wider'>
                  <IconBadge tone={tone} size='stat' className='rounded-full'>
                    <Icon aria-hidden />
                  </IconBadge>
                  {title}
                  {(key === 'cacheRead' || key === 'cacheWrite') &&
                    ` · ${t('Tokens')}`}
                </span>
                <span className='text-foreground max-w-full truncate font-mono text-lg leading-tight font-bold tracking-tight tabular-nums @lg:text-xl @5xl:text-2xl @5xl:leading-normal'>
                  {display}
                </span>
                <span className='text-muted-foreground/85 text-xs font-normal break-words tabular-nums'>
                  {description}
                </span>
              </TabsTrigger>
            )
          })}
        </TabsList>
      </Tabs>
    </div>
  )
}
