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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import type { PaginationState, VisibilityState } from '@tanstack/react-table'
import { Fragment, useCallback, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  DataTablePage,
  DataTableRow,
  useDataTable,
} from '@/components/data-table'
import { TableCell, TableRow } from '@/components/ui/table'
import { listQuotaGroups } from '@/features/supplier-keys/api'
import { getDefaultTimeRange } from '@/features/usage-logs/lib/utils'
import { listVendorQuotaGroups } from '@/features/vendor-keys/api'
import { useMediaQuery } from '@/hooks'
import { cn } from '@/lib/utils'

import { listPoolRequestLogs } from '../api'
import {
  emptyPoolLogFilters,
  POOL_LOG_MAX_PAGE_SIZE,
  POOL_LOG_OUTCOME_OK,
} from '../constants'
import { useSupplierOptions } from '../lib/use-supplier-options'
import { usePoolLogsView } from '../lib/view-state'
import type {
  PoolLogFilters,
  PoolLogOption,
  PoolLogScope,
  PoolRequestLog,
} from '../types'
import { PoolLogDetails } from './pool-log-details'
import { usePoolLogsColumns } from './pool-logs-columns'
import { PoolLogsFilterBar } from './pool-logs-filter-bar'
import { POOL_LOG_STAT_QUERY_KEY, PoolLogsStats } from './pool-logs-stats'

export const POOL_LOG_QUERY_KEY = 'pool-request-logs'

/** Outranks the shared `[&>tr]:h-15` of TableBody (one more attribute). */
const COMPACT_ROW_HEIGHT = '[&_[data-slot=table-body]>tr]:h-auto'

/** Token and cost columns, right aligned like numbers in a ledger. */
const NUMERIC_COLUMNS = new Set([
  'input_tokens',
  'output_tokens',
  'cache_read_tokens',
  'cache_write_tokens',
  'list_cost_usd',
])

/**
 * Columns hidden until the user shows them (View). The admin page has the
 * supplier column, so its error summary starts hidden to keep the default
 * columns within a 1920px screen; the message is still in each row's details.
 */
const HIDDEN_BY_DEFAULT: Record<PoolLogScope, VisibilityState> = {
  vendor: {},
  admin: { error_message: false },
}

// Same tint as failed rows on the classic usage log page.
const failedRowTint = 'bg-rose-50/40 dark:bg-rose-950/20'

function defaultFilters(): PoolLogFilters {
  return emptyPoolLogFilters(getDefaultTimeRange())
}

function useQuotaGroupOptions(
  scope: PoolLogScope,
  supplierId: string
): PoolLogOption[] {
  const { data } = useQuery({
    queryKey: ['pool-request-logs-quota-groups', scope, supplierId],
    queryFn: async () => {
      if (scope === 'vendor') {
        const groups = await listVendorQuotaGroups()
        return groups.map((group) => ({
          value: String(group.id),
          label: group.name,
        }))
      }
      const groups = await listQuotaGroups(Number(supplierId) || undefined)
      return groups.map((group) => ({
        value: String(group.id),
        label: `${group.name} #${group.id}`,
      }))
    },
    meta: { errorToast: false },
  })
  return data ?? []
}

export function PoolLogsTable(props: {
  scope: PoolLogScope
  /** Filters to open with (a row of the usage stats tab), over the defaults. */
  initialFilters?: Partial<PoolLogFilters>
  /** Called after Reset, which drops the initial filters too. */
  onReset?: () => void
  /**
   * False while another tab of the page is open. The pager lives in the
   * page footer, outside the hidden tab, so it is left out until the table
   * shows again; the page stays in the table state.
   */
  active?: boolean
}) {
  const { t } = useTranslation()
  const scope = props.scope
  const queryClient = useQueryClient()
  const isMobile = useMediaQuery('(max-width: 640px)')
  const { compact, isExpanded } = usePoolLogsView()

  const [applied, setApplied] = useState<PoolLogFilters>(() => ({
    ...defaultFilters(),
    ...props.initialFilters,
  }))
  const [draft, setDraft] = useState<PoolLogFilters>(applied)
  const [pagination, setPagination] = useState<PaginationState>(() => ({
    pageIndex: 0,
    pageSize: isMobile ? 20 : POOL_LOG_MAX_PAGE_SIZE,
  }))

  const quotaGroups = useQuotaGroupOptions(scope, draft.supplierId)
  const suppliers = useSupplierOptions(scope)

  const page = pagination.pageIndex + 1
  const query = useQuery({
    queryKey: [POOL_LOG_QUERY_KEY, scope, applied, page, pagination.pageSize],
    queryFn: () =>
      listPoolRequestLogs(
        scope,
        applied,
        page,
        pagination.pageSize,
        t('Failed to load logs')
      ),
    placeholderData: (previous) => previous,
  })

  const refetchAll = useCallback(() => {
    void queryClient.invalidateQueries({
      queryKey: [POOL_LOG_QUERY_KEY, scope],
    })
    void queryClient.invalidateQueries({
      queryKey: [POOL_LOG_STAT_QUERY_KEY, scope],
    })
  }, [queryClient, scope])

  const apply = useCallback(
    (next: PoolLogFilters) => {
      setApplied(next)
      setPagination((current) => ({ ...current, pageIndex: 0 }))
      refetchAll()
    },
    [refetchAll]
  )

  const onReset = props.onReset
  const handleReset = useCallback(() => {
    const next = defaultFilters()
    setDraft(next)
    apply(next)
    onReset?.()
  }, [apply, onReset])

  const columns = usePoolLogsColumns(scope)
  // A failed request shows its error in place of the rows; rows of an
  // earlier answer would look like the result of the new filters.
  const shown = query.isError ? undefined : query.data
  const logs = useMemo(() => shown?.items ?? [], [shown])
  const isLoadingData = query.isLoading || (query.isFetching && !query.data)

  const { table } = useDataTable<PoolRequestLog>({
    data: logs,
    columns,
    columnVisibilityStorageKey: `pool-request-logs:${scope}:column-visibility`,
    initialColumnVisibility: HIDDEN_BY_DEFAULT[scope],
    pagination,
    onPaginationChange: setPagination,
    enableRowSelection: false,
    manualPagination: true,
    manualFiltering: true,
    totalCount: shown?.total ?? 0,
    getRowId: (row) => String(row.id),
  })

  // Compact rows are one line tall; number columns are right aligned.
  const getColumnClassName = useCallback(
    (columnId: string, kind: 'header' | 'cell') =>
      cn(
        kind === 'cell' && (compact ? 'py-1 whitespace-nowrap' : 'py-2'),
        NUMERIC_COLUMNS.has(columnId) && 'text-right'
      ),
    [compact]
  )

  let emptyTitle = t('No Logs Found')
  let emptyDescription = t('No pool requests match these filters.')
  if (query.isError) {
    emptyTitle = t('Failed to load logs')
    emptyDescription = query.error.message
  }

  return (
    <DataTablePage
      table={table}
      columns={columns}
      isLoading={isLoadingData && !query.isError}
      isFetching={query.isFetching}
      emptyTitle={emptyTitle}
      emptyDescription={emptyDescription}
      skeletonKeyPrefix='pool-request-log-skeleton'
      applyHeaderSize
      getColumnClassName={getColumnClassName}
      compactPagination={isMobile}
      showPagination={props.active !== false}
      tableClassName={cn(
        '[&_[data-slot=table]]:text-[13px] [&_[data-slot=table]_td]:text-[13px] [&_[data-slot=table]_td_*]:text-[13px] [&_[data-slot=table]_th]:text-[13px] [&_[data-slot=table]_th_*]:text-[13px]',
        // The shared TableBody fixes every row at h-15 (60px); compact rows
        // take the height of their one-line content instead. Scoped to this
        // table so other pages keep the shared height.
        compact && COMPACT_ROW_HEIGHT
      )}
      toolbar={
        <PoolLogsFilterBar
          scope={scope}
          table={table}
          draft={draft}
          onDraftChange={(patch) =>
            setDraft((current) => ({ ...current, ...patch }))
          }
          quotaGroups={quotaGroups}
          suppliers={suppliers}
          stats={<PoolLogsStats scope={scope} filters={applied} />}
          searchLoading={query.isFetching}
          onSearch={() => apply(draft)}
          onReset={handleReset}
        />
      }
      renderRow={(row) => {
        const log = row.original
        const failed = log.outcome !== POOL_LOG_OUTCOME_OK
        return (
          <Fragment key={row.id}>
            <DataTableRow
              row={row}
              className={cn('transition-colors', failed && failedRowTint)}
              getColumnClassName={getColumnClassName}
              cellRenderColumns={table.options.columns}
            />
            {isExpanded(log.id) && (
              <TableRow className='bg-muted/20 hover:bg-muted/20'>
                <TableCell
                  colSpan={row.getVisibleCells().length}
                  className='p-0'
                >
                  <PoolLogDetails log={log} />
                </TableCell>
              </TableRow>
            )}
          </Fragment>
        )
      }}
    />
  )
}
