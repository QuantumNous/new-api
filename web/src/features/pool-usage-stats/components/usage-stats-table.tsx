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
import type { KeyboardEvent, ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import {
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import { USAGE_PAGE_SIZE } from '../api'
import { formatPeriod } from '../lib/beijing-time'
import { formatUsageUSD } from '../lib/format'
import { buildUsageTableRows } from '../lib/table-rows'
import type { UsageNumbers, UsagePage, UsageRow } from '../types'
import { UsagePager } from './usage-pager'

type Column = {
  id: string
  header: string
  width: number
  numeric?: keyof UsageNumbers
}

/**
 * Column widths, summing to 1596px so the table fits the 1670px a 1920px
 * screen leaves it (as on the request log table).
 */
function useColumns(): Column[] {
  const { t } = useTranslation()
  return [
    { id: 'channel_id', header: t('Key ID'), width: 76 },
    { id: 'channel_name', header: t('Key name'), width: 200 },
    { id: 'quota_group', header: t('Quota Group'), width: 130 },
    { id: 'cloud_region', header: t('Cloud / region'), width: 160 },
    { id: 'period', header: t('Period', { context: 'poolUsage' }), width: 210 },
    { id: 'requests', header: t('Requests'), width: 80, numeric: 'requests' },
    { id: 'success', header: t('Succeeded'), width: 80, numeric: 'success' },
    {
      id: 'rate_limited',
      header: t('Rate limited'),
      width: 64,
      numeric: 'rate_limited',
    },
    { id: 'errors', header: t('Failed'), width: 64, numeric: 'errors' },
    {
      id: 'input_tokens',
      header: t('Input', { context: 'poolUsage' }),
      width: 104,
      numeric: 'input_tokens',
    },
    {
      id: 'output_tokens',
      header: t('Output', { context: 'poolUsage' }),
      width: 104,
      numeric: 'output_tokens',
    },
    {
      id: 'cache_read_tokens',
      header: t('Cache read', { context: 'poolUsage' }),
      width: 112,
      numeric: 'cache_read_tokens',
    },
    {
      id: 'cache_write_tokens',
      header: t('Cache write', { context: 'poolUsage' }),
      width: 112,
      numeric: 'cache_write_tokens',
    },
    {
      id: 'list_cost_usd',
      header: t('Amount', { context: 'poolUsage' }),
      width: 100,
      numeric: 'list_cost_usd',
    },
  ]
}

/** Number of leading (non-figure) columns, spanned by subtotal labels. */
const LEAD_COLUMNS = 5

function FigureCells(props: {
  columns: Column[]
  numbers: UsageNumbers
  locale: string | undefined
}) {
  return props.columns.slice(LEAD_COLUMNS).map((column) => {
    const field = column.numeric as keyof UsageNumbers
    const value = props.numbers[field]
    return (
      <TableCell
        key={column.id}
        data-column-id={column.id}
        className='text-right font-mono tabular-nums'
      >
        {field === 'list_cost_usd'
          ? formatUsageUSD(value, props.locale)
          : formatNumber(value, props.locale)}
      </TableCell>
    )
  })
}

function SourceTag(props: { children: ReactNode; tip?: string }) {
  const tag = (
    <span
      className={cn(
        'ms-1.5 inline-block rounded px-1.5 text-[11px] leading-4 font-medium',
        props.tip
          ? 'cursor-help bg-amber-100 text-amber-800 dark:bg-amber-950/50 dark:text-amber-200'
          : 'bg-sky-100 text-sky-800 dark:bg-sky-950/50 dark:text-sky-200'
      )}
    >
      {props.children}
    </span>
  )
  if (!props.tip) return tag
  return (
    <Tooltip>
      <TooltipTrigger render={<span />}>{tag}</TooltipTrigger>
      <TooltipContent>{props.tip}</TooltipContent>
    </Tooltip>
  )
}

function PeriodCell(props: { row: UsageRow; nowSeconds: number }) {
  const { t } = useTranslation()
  const row = props.row
  const tip = t('Split by hour from monitoring metrics; no per-request details')
  return (
    <span className='whitespace-nowrap'>
      <span className='font-mono text-xs tabular-nums'>
        {formatPeriod(row.period_start, row.period_end, props.nowSeconds)}
      </span>
      {row.in_progress && <SourceTag>{t('In progress')}</SourceTag>}
      {row.source === 'backfill' && (
        <SourceTag tip={tip}>
          {t('Backfilled', { context: 'poolUsage' })}
        </SourceTag>
      )}
      {row.source === 'mixed' && (
        <SourceTag tip={tip}>{t('Partly backfilled')}</SourceTag>
      )}
    </span>
  )
}

function DataRow(props: {
  row: UsageRow
  columns: Column[]
  locale: string | undefined
  nowSeconds: number
  onOpen: (row: UsageRow) => void
}) {
  const { t } = useTranslation()
  const row = props.row
  const open = () => props.onOpen(row)
  const handleKeyDown = (event: KeyboardEvent) => {
    if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault()
      open()
    }
  }
  const muted = <span className='text-muted-foreground'>{t('None')}</span>
  return (
    <TableRow
      className='hover:bg-primary/5 cursor-pointer'
      title={t('Click to see the requests of this row')}
      data-testid='usage-data-row'
      tabIndex={0}
      onClick={open}
      onKeyDown={handleKeyDown}
    >
      <TableCell data-column-id='channel_id'>
        <span className='text-primary font-mono font-semibold'>
          #{row.channel_id}
        </span>
      </TableCell>
      <TableCell data-column-id='channel_name' className='truncate'>
        {row.channel_name}
      </TableCell>
      <TableCell data-column-id='quota_group' className='truncate'>
        {row.quota_group_id > 0 ? row.quota_group_name : muted}
      </TableCell>
      <TableCell data-column-id='cloud_region' className='truncate'>
        {row.cloud_type || '-'}
        <span className='text-muted-foreground'>/</span>
        {row.region || '-'}
      </TableCell>
      <TableCell data-column-id='period'>
        <PeriodCell row={row} nowSeconds={props.nowSeconds} />
      </TableCell>
      <FigureCells
        columns={props.columns}
        numbers={row}
        locale={props.locale}
      />
    </TableRow>
  )
}

/** Rows are always by key ID ascending (as the API and the CSV order them). */
function KeyIdHeader(props: { label: string }) {
  return (
    <span className='inline-flex items-center gap-1'>
      {props.label}
      <span className='text-primary' aria-hidden='true'>
        ↑
      </span>
    </span>
  )
}

function MessageRow(props: { children: ReactNode; tone?: 'error' }) {
  return (
    <TableRow className='hover:bg-transparent'>
      <TableCell
        colSpan={14}
        className={cn(
          'py-10 text-center',
          props.tone === 'error' ? 'text-destructive' : 'text-muted-foreground'
        )}
      >
        {props.children}
      </TableCell>
    </TableRow>
  )
}

type UsageStatsTableProps = {
  data: UsagePage | undefined
  loading: boolean
  error: Error | null
  page: number
  nowSeconds: number
  onPageChange: (page: number) => void
  onOpenRow: (row: UsageRow) => void
}

/**
 * Rows grouped by key, each group closed by its subtotal (the API's
 * group_totals) and every page closed by the total of the whole range.
 */
export function UsageStatsTable(props: UsageStatsTableProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const columns = useColumns()
  const data = props.data
  const total = data?.total ?? 0
  const pageCount = Math.max(
    1,
    Math.ceil(total / (data?.page_size || USAGE_PAGE_SIZE))
  )
  const rows = data
    ? buildUsageTableRows(data, { lastPage: props.page >= pageCount })
    : []
  const tableWidth = columns.reduce((sum, column) => sum + column.width, 0)

  let body: ReactNode
  if (props.error) {
    body = <MessageRow tone='error'>{props.error.message}</MessageRow>
  } else if (props.loading && !data) {
    body = <MessageRow>{t('Loading...')}</MessageRow>
  } else if (total === 0 || rows.length === 0) {
    body = (
      <MessageRow>{t('No usage for the selected time and filters')}</MessageRow>
    )
  } else {
    body = (
      <>
        {rows.map((item) =>
          item.kind === 'data' ? (
            <DataRow
              key={`${item.row.channel_id}-${item.row.period_start}`}
              row={item.row}
              columns={columns}
              locale={locale}
              nowSeconds={props.nowSeconds}
              onOpen={props.onOpenRow}
            />
          ) : (
            <TableRow
              key={`subtotal-${item.channelId}`}
              className='bg-muted/50 hover:bg-muted/50 font-semibold'
              data-testid='usage-subtotal-row'
            >
              <TableCell colSpan={LEAD_COLUMNS}>
                {t('Key #{{id}} subtotal', { id: item.channelId })}
                {item.rowCount !== null && (
                  <span className='text-muted-foreground ms-1.5 font-normal'>
                    {t('{{n}} rows', { n: item.rowCount })}
                  </span>
                )}
              </TableCell>
              <FigureCells
                columns={columns}
                numbers={item.numbers}
                locale={locale}
              />
            </TableRow>
          )
        )}
        <TableRow
          className='bg-muted hover:bg-muted border-t font-bold'
          data-testid='usage-total-row'
        >
          <TableCell colSpan={LEAD_COLUMNS}>
            {t('Total', { context: 'poolUsage' })}
            <span className='text-muted-foreground ms-1.5 font-normal'>
              {pageCount > 1
                ? t('All {{n}} rows (every page)', { n: total })
                : t('All {{n}} rows', { n: total })}
            </span>
          </TableCell>
          <FigureCells
            columns={columns}
            numbers={data?.totals as UsageNumbers}
            locale={locale}
          />
        </TableRow>
      </>
    )
  }

  return (
    <div className='flex flex-col gap-2'>
      <StaticDataTable
        // The shared body fixes rows at 60px; these rows are one line.
        className='overflow-x-auto rounded-lg [&_[data-slot=table-body]>tr]:h-auto'
        tableClassName='table-fixed text-[13px] [&_td]:text-[13px] [&_th]:text-[13px] [&_td]:py-2 [&_td]:whitespace-nowrap'
        tableProps={{
          style: { minWidth: `max(100%, ${tableWidth}px)` },
          withContainer: false,
        }}
      >
        <colgroup>
          {columns.map((column) => (
            <col key={column.id} style={{ width: `${column.width}px` }} />
          ))}
        </colgroup>
        <TableHeader>
          <TableRow className='hover:bg-transparent'>
            {columns.map((column) => (
              <TableHead
                key={column.id}
                data-column-id={column.id}
                aria-sort={column.id === 'channel_id' ? 'ascending' : undefined}
                className={cn(column.numeric && 'text-right')}
              >
                {column.id === 'channel_id' ? (
                  <KeyIdHeader label={column.header} />
                ) : (
                  column.header
                )}
              </TableHead>
            ))}
          </TableRow>
        </TableHeader>
        <TableBody>{body}</TableBody>
      </StaticDataTable>
      {total > 0 && !props.error && (
        <UsagePager
          page={props.page}
          pageCount={pageCount}
          total={total}
          pageSize={data?.page_size || USAGE_PAGE_SIZE}
          onPageChange={props.onPageChange}
        />
      )}
    </div>
  )
}
