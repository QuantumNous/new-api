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
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { formatTimestampToDate } from '@/lib/format'

import type { PoolLogScope, PoolRequestLog } from '../types'
import {
  ChannelCell,
  CostCell,
  DetailsToggleCell,
  ErrorSummaryCell,
  ModelCell,
  OutcomeCell,
  StreamCell,
  TimingCell,
  TokensCell,
} from './pool-logs-cells'

const muted = <span className='text-muted-foreground/60 text-xs'>-</span>

/** Columns of the pool request log table, the order of the classic log page. */
export function usePoolLogsColumns(
  scope: PoolLogScope
): ColumnDef<PoolRequestLog>[] {
  const { t } = useTranslation()

  return useMemo(() => {
    const columns: ColumnDef<PoolRequestLog>[] = [
      {
        accessorKey: 'created_at',
        header: t('Time'),
        cell: ({ row }) => (
          <span className='truncate font-mono text-xs tabular-nums'>
            {formatTimestampToDate(row.original.created_at)}
          </span>
        ),
        enableHiding: false,
        size: 150,
        meta: { label: t('Time') },
      },
    ]

    if (scope === 'admin') {
      columns.push({
        id: 'supplier',
        accessorFn: (row) => row.supplier_name,
        header: t('Supplier', { context: 'poolLogs' }),
        cell: ({ row }) => {
          const log = row.original
          return (
            <span className='text-xs'>
              {log.supplier_name || `#${log.supplier_id}`}
            </span>
          )
        },
        size: 110,
        meta: { label: t('Supplier', { context: 'poolLogs' }) },
      })
    }

    columns.push(
      {
        id: 'channel',
        accessorFn: (row) => row.channel_id,
        header: t('Channel'),
        cell: ({ row }) => <ChannelCell log={row.original} />,
        size: 100,
        meta: { label: t('Channel') },
      },
      {
        accessorKey: 'pool',
        header: t('Proxy pool'),
        cell: ({ row }) =>
          row.original.pool ? (
            <span className='font-mono text-xs'>{row.original.pool}</span>
          ) : (
            muted
          ),
        size: 90,
        meta: { label: t('Proxy pool') },
      },
      {
        id: 'quota_group',
        accessorFn: (row) => row.quota_group_name,
        header: t('Quota Group'),
        cell: ({ row }) => {
          const log = row.original
          if (!log.quota_group_id) return muted
          return (
            <span className='text-xs'>
              {log.quota_group_name || `#${log.quota_group_id}`}
            </span>
          )
        },
        size: 110,
        meta: { label: t('Quota Group') },
      },
      {
        accessorKey: 'outcome',
        header: t('Type'),
        cell: ({ row }) => <OutcomeCell log={row.original} />,
        size: 90,
        meta: { label: t('Type') },
      },
      {
        accessorKey: 'error_message',
        header: t('Error summary'),
        cell: ({ row }) => <ErrorSummaryCell log={row.original} />,
        size: 160,
        meta: { label: t('Error summary') },
      },
      {
        accessorKey: 'model',
        header: t('Model'),
        cell: ({ row }) =>
          row.original.model ? <ModelCell log={row.original} /> : muted,
        size: 200,
        meta: { label: t('Model'), mobileTitle: true },
      },
      {
        accessorKey: 'latency_ms',
        header: t('Timing'),
        cell: ({ row }) => <TimingCell log={row.original} />,
        size: 140,
        meta: { label: t('Timing') },
      },
      {
        accessorKey: 'stream',
        header: t('Stream'),
        cell: ({ row }) => <StreamCell log={row.original} />,
        size: 105,
        meta: { label: t('Stream') },
      },
      {
        accessorKey: 'input_tokens',
        header: t('Input'),
        cell: ({ row }) => <TokensCell value={row.original.input_tokens} />,
        size: 70,
        meta: { label: t('Input') },
      },
      {
        accessorKey: 'output_tokens',
        header: t('Output'),
        cell: ({ row }) => <TokensCell value={row.original.output_tokens} />,
        size: 70,
        meta: { label: t('Output') },
      },
      {
        accessorKey: 'cache_read_tokens',
        header: t('Cache Read'),
        cell: ({ row }) => (
          <TokensCell value={row.original.cache_read_tokens} />
        ),
        size: 80,
        meta: { label: t('Cache Read') },
      },
      {
        accessorKey: 'cache_write_tokens',
        header: t('Cache Write'),
        cell: ({ row }) => (
          <TokensCell value={row.original.cache_write_tokens} />
        ),
        size: 80,
        meta: { label: t('Cache Write') },
      },
      {
        accessorKey: 'list_cost_usd',
        header: t('Cost'),
        cell: ({ row }) => <CostCell value={row.original.list_cost_usd} />,
        size: 90,
        meta: { label: t('Cost') },
      },
      {
        id: 'details',
        header: t('Details'),
        cell: ({ row }) => <DetailsToggleCell log={row.original} />,
        enableHiding: false,
        size: 135,
        maxSize: 200,
      }
    )

    return columns
  }, [t, scope])
}
