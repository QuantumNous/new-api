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
import type { ColumnDef } from '@tanstack/react-table'
import { useTranslation } from 'react-i18next'

import {
  DataTablePagination,
  DataTableView,
  useDataTable,
} from '@/components/data-table'
import { Progress } from '@/components/ui/progress'
import { USAGE_METRICS } from '@/features/dashboard/constants'
import { useUsageMetrics } from '@/features/dashboard/hooks/use-dashboard-config'
import { cacheRate, formatCacheRate } from '@/features/dashboard/lib/stats'
import type {
  AnalyticsMetric,
  UsageMetric,
  UsageRow,
  UsageTotals,
} from '@/features/dashboard/types'
import { toIntlLocale } from '@/i18n/languages'
import { formatLogQuota, formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

interface UsageBreakdownProps {
  dimension: 'model' | 'user'
  rows: UsageRow[]
  totals: UsageTotals
  metric: AnalyticsMetric
}

export function UsageBreakdown(props: UsageBreakdownProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const metrics = useUsageMetrics()
  const metric = props.metric
  const metricColumn = (key: UsageMetric): ColumnDef<UsageRow> => ({
    accessorKey: key,
    header:
      key === 'cacheRead' || key === 'cacheWrite'
        ? `${metrics[key].title} · ${t('Tokens')}`
        : metrics[key].title,
    cell: ({ row }) => {
      const value = row.original[key]
      return key === 'quota'
        ? formatLogQuota(value)
        : formatNumber(value, locale)
    },
  })
  const rateColumn: ColumnDef<UsageRow> = {
    id: 'cacheRate',
    header: metrics.cacheRate.title,
    cell: ({ row }) => {
      const rate = cacheRate(row.original)
      if (rate == null) return '—'
      return (
        <div className='flex items-center justify-end gap-2 tabular-nums'>
          {metric === 'cacheRate' && (
            <Progress
              value={rate}
              aria-hidden
              className='hidden w-16 md:flex'
            />
          )}
          <span className='min-w-14'>{formatCacheRate(rate, locale)}</span>
        </div>
      )
    },
  }
  const columns: ColumnDef<UsageRow>[] = [
    {
      accessorKey: 'name',
      header: props.dimension === 'model' ? t('Model') : t('User'),
      cell: ({ row }) => (
        <span
          className='block max-w-36 truncate sm:max-w-64'
          title={row.original.name}
        >
          {row.original.name}
        </span>
      ),
    },
  ]
  if (metric === 'cacheRate') {
    columns.push(
      rateColumn,
      {
        accessorKey: 'rateReadTokens',
        header: t('Measured cache reads'),
        cell: ({ row }) =>
          row.original.inputTokens
            ? formatNumber(row.original.rateReadTokens, locale)
            : '—',
      },
      {
        accessorKey: 'inputTokens',
        header: t('Input Tokens'),
        cell: ({ row }) =>
          row.original.inputTokens
            ? formatNumber(row.original.inputTokens, locale)
            : '—',
      },
      metricColumn('cacheWrite'),
      metricColumn('requests')
    )
  } else {
    columns.push(
      metricColumn(metric),
      {
        id: 'share',
        header: t('Share'),
        cell: ({ row }) => {
          if (props.totals[metric] <= 0) return '—'
          const percent = (row.original[metric] / props.totals[metric]) * 100
          return (
            <div className='flex items-center justify-end gap-2 tabular-nums'>
              <Progress
                value={percent}
                aria-hidden
                className='hidden w-14 md:flex'
              />
              <span className='min-w-14'>{formatNumber(percent, locale)}%</span>
            </div>
          )
        },
      },
      ...USAGE_METRICS.filter((key) => key !== metric).map(metricColumn),
      rateColumn
    )
  }
  const { table } = useDataTable({
    data: props.rows,
    columns,
    initialPagination: { pageIndex: 0, pageSize: 10 },
    manualPagination: false,
    enableSorting: false,
    autoResetPageIndex: true,
    withFilteredRowModel: false,
    withSortedRowModel: false,
    withFacetedRowModel: false,
    getRowId: (row) => row.name,
  })
  return (
    <section className='bg-card min-w-0 overflow-hidden rounded-[min(1.5rem,var(--radius)*2.5)] border'>
      <div className='flex flex-wrap items-center justify-between gap-2 border-b px-4 py-3'>
        <h3 className='text-sm font-semibold'>
          {props.dimension === 'model'
            ? t('Model breakdown')
            : t('User breakdown')}
          <span className='text-muted-foreground ml-2 font-normal tabular-nums'>
            {formatNumber(props.rows.length, locale)}
          </span>
        </h3>
        <span className='text-muted-foreground text-xs'>
          {t('Ranked by {{metric}}', { metric: metrics[metric].title })}
        </span>
      </div>
      <DataTableView
        table={table}
        containerClassName='rounded-none border-0'
        tableBodyClassName='[&_tr]:h-11'
        pinnedColumns={[{ columnId: 'name', side: 'left' }]}
        getColumnClassName={(id) =>
          cn(
            'px-4 py-2',
            id !== 'name' && 'text-right tabular-nums',
            id === metric && 'text-foreground bg-primary/5'
          )
        }
      />
      {table.getPageCount() > 1 && (
        <div className='border-t px-3 py-2'>
          <DataTablePagination table={table} compact />
        </div>
      )}
    </section>
  )
}
