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
import { Gauge, HeartPulse, Timer, Zap } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { ErrorState } from '@/components/error-state'
import { IconBadge, type IconBadgeTone } from '@/components/ui/icon-badge'
import { Skeleton } from '@/components/ui/skeleton'
import { useDashboardPerformance } from '@/features/dashboard/hooks/use-dashboard-config'
import { PerformanceRefreshNotice } from '@/features/performance-metrics/components/performance-refresh-notice'
import {
  formatLatency,
  formatSummaryTtft,
  formatThroughput,
  formatUptimePct,
  getSuccessRateTextClass,
} from '@/features/performance-metrics/lib/format'
import { cn } from '@/lib/utils'

export function PerformanceHealthPanel() {
  const { t } = useTranslation()
  const { query: metricsQuery, summary, topModels } = useDashboardPerformance()
  const loading = metricsQuery.isLoading
  const hasData = topModels.length > 0
  if (metricsQuery.isLoadingError) {
    return (
      <ErrorState
        className='min-h-36'
        title={t('Failed to query statistics')}
        onRetry={() => void metricsQuery.refetch()}
      />
    )
  }

  return (
    <section className='bg-card h-full overflow-hidden rounded-[min(1.5rem,var(--radius)*2.5)] border shadow-xs'>
      {metricsQuery.isRefetchError && (
        <PerformanceRefreshNotice onRetry={() => void metricsQuery.refetch()} />
      )}
      <div className='flex items-center gap-2 border-b px-4 py-3 sm:px-5'>
        <IconBadge tone='success' size='sm'>
          <HeartPulse />
        </IconBadge>
        <h3 className='text-sm font-semibold'>{t('Performance health')}</h3>
        <span className='text-muted-foreground ml-auto text-right text-xs'>
          {t('Site-wide · last 24 hours')}
        </span>
      </div>

      <div className='space-y-3 p-4 sm:p-5'>
        <div className='grid grid-cols-2 gap-2 lg:grid-cols-4'>
          <MetricCell
            icon={HeartPulse}
            label={t('Success rate')}
            value={formatUptimePct(summary?.success_rate ?? Number.NaN)}
            loading={loading}
            valueClassName={getSuccessRateTextClass(
              summary?.success_rate ?? Number.NaN
            )}
            tone='success'
          />
          <MetricCell
            icon={Timer}
            label={t('Average latency')}
            value={formatLatency(summary?.avg_latency_ms ?? 0)}
            loading={loading}
            tone='warning'
          />
          <MetricCell
            icon={Zap}
            label={t('Average TTFT')}
            value={formatSummaryTtft(summary?.avg_ttft_ms)}
            loading={loading}
            tone='chart-4'
          />
          <MetricCell
            icon={Gauge}
            label={t('Throughput')}
            value={formatThroughput(summary?.avg_tps ?? 0)}
            loading={loading}
            tone='info'
          />
        </div>

        {loading ? (
          <div className='space-y-1'>
            {['success', 'latency', 'ttft', 'throughput'].map((key) => (
              <Skeleton key={key} className='h-5 w-full rounded' />
            ))}
          </div>
        ) : (
          hasData && (
            <div>
              <span className='text-muted-foreground mb-1 block text-[11px] font-medium'>
                {t('Top models by traffic')}
              </span>
              <StaticDataTable
                tableProps={{ 'aria-label': t('Top models by traffic') }}
                className='rounded-lg'
                tableClassName='[&_tbody_tr]:h-10 [&_td]:text-xs [&_th]:text-xs'
                data={topModels}
                getRowKey={(model) => model.model_name}
                columns={[
                  {
                    id: 'model',
                    header: t('Model'),
                    cell: (model) => (
                      <span
                        className='block max-w-40 truncate md:max-w-60'
                        title={model.model_name}
                      >
                        {model.model_name}
                      </span>
                    ),
                  },
                  {
                    id: 'success',
                    header: t('Success rate'),
                    className: 'text-right',
                    cellClassName: 'text-right',
                    cell: (model) => (
                      <span
                        className={getSuccessRateTextClass(model.success_rate)}
                      >
                        {formatUptimePct(model.success_rate)}
                      </span>
                    ),
                  },
                  {
                    id: 'ttft',
                    header: t('Average TTFT'),
                    className: 'text-right',
                    cellClassName: 'text-right',
                    cell: (model) => formatSummaryTtft(model.avg_ttft_ms),
                  },
                  {
                    id: 'latency',
                    header: t('Average latency'),
                    className: 'text-right',
                    cellClassName: 'text-right',
                    cell: (model) => formatLatency(model.avg_latency_ms),
                  },
                  {
                    id: 'throughput',
                    header: t('Throughput'),
                    className: 'text-right',
                    cellClassName: 'text-right',
                    cell: (model) => formatThroughput(model.avg_tps),
                  },
                ]}
              />
            </div>
          )
        )}
      </div>
    </section>
  )
}

function MetricCell(props: {
  icon: React.ComponentType<{ className?: string }>
  label: string
  value: string
  loading: boolean
  valueClassName?: string
  tone: IconBadgeTone
}) {
  const Icon = props.icon
  return (
    <div className='bg-muted/40 rounded-xl px-3 py-2.5'>
      <div className='text-muted-foreground flex items-center gap-1.5 text-[11px] font-medium'>
        <IconBadge tone={props.tone} size='xs'>
          <Icon />
        </IconBadge>
        <span className='break-words'>{props.label}</span>
      </div>
      {props.loading ? (
        <Skeleton className='mt-1.5 h-5 w-16' />
      ) : (
        <div
          className={cn(
            'mt-1.5 font-mono text-sm font-semibold tabular-nums',
            props.valueClassName
          )}
        >
          {props.value}
        </div>
      )}
    </div>
  )
}
