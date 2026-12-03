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
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { useSupplierOptions } from '@/features/pool-request-logs/lib/use-supplier-options'

import { exportPoolUsage, getPoolUsage, listUsageKeys } from '../api'
import {
  formatPeriod,
  resolveUsageRange,
  type ResolvedUsageRange,
} from '../lib/beijing-time'
import { defaultUsageDraft, type UsageDraft } from '../lib/draft'
import type {
  UsageDetailJump,
  UsageQuery,
  UsageRow,
  UsageScope,
} from '../types'
import { UsageStatsFilters } from './usage-stats-filters'
import { UsageStatsSummary } from './usage-stats-summary'
import { UsageStatsTable } from './usage-stats-table'

const USAGE_STATS_QUERY_KEY = 'pool-usage-stats'

function nowSeconds(): number {
  return Math.floor(Date.now() / 1000)
}

function toQuery(draft: UsageDraft, range: ResolvedUsageRange): UsageQuery {
  return {
    start: range.start,
    end: range.end,
    granularity: draft.granularity,
    channelIds: draft.channelIds,
    supplierId: draft.supplierId,
  }
}

function fallbackFileName(query: UsageQuery): string {
  return `usage_${query.granularity}_${query.start}-${query.end}_UTC+8.csv`
}

function useKeyOptions(scope: UsageScope, supplierId: string) {
  const { data } = useQuery({
    queryKey: ['pool-usage-stats-keys', scope, supplierId],
    queryFn: () => listUsageKeys(scope, supplierId),
    meta: { errorToast: false },
  })
  return data ?? []
}

/**
 * The Usage stats tab: filters, the figures of the range and the table by
 * key. Filters apply as soon as they change; a range the API would refuse is
 * flagged in red and not sent (the last answer stays on screen).
 */
export function UsageStatsView(props: {
  scope: UsageScope
  onOpenDetails: (jump: UsageDetailJump) => void
}) {
  const { t } = useTranslation()
  const scope = props.scope
  const now = nowSeconds()
  const [draft, setDraft] = useState<UsageDraft>(defaultUsageDraft)
  const [applied, setApplied] = useState<UsageQuery>(() => {
    const initial = defaultUsageDraft()
    return toQuery(
      initial,
      resolveUsageRange(initial.time, initial.granularity, nowSeconds())
    )
  })
  const [page, setPage] = useState(1)
  const [exporting, setExporting] = useState(false)
  const range = resolveUsageRange(draft.time, draft.granularity, now)

  const keys = useKeyOptions(scope, draft.supplierId)
  const suppliers = useSupplierOptions(scope)

  const query = useQuery({
    queryKey: [USAGE_STATS_QUERY_KEY, scope, applied, page],
    queryFn: () => getPoolUsage(scope, applied, { page }),
    placeholderData: (previous) => previous,
    // The error is shown in the table instead.
    meta: { errorToast: false },
  })

  const update = (next: UsageDraft) => {
    setDraft(next)
    const nextRange = resolveUsageRange(
      next.time,
      next.granularity,
      nowSeconds()
    )
    if (nextRange.error) return
    setApplied(toQuery(next, nextRange))
    setPage(1)
  }

  const handleExport = async () => {
    if (range.error) return
    setExporting(true)
    try {
      await exportPoolUsage(scope, applied, fallbackFileName(applied))
      toast.success(t('Exported'))
    } catch (error) {
      toast.error(error instanceof Error ? error.message : t('Export failed'))
    } finally {
      setExporting(false)
    }
  }

  const openRow = (row: UsageRow) => {
    props.onOpenDetails({
      channelId: row.channel_id,
      channelName: row.channel_name,
      start: row.period_start,
      end: row.period_end,
      periodLabel: formatPeriod(row.period_start, row.period_end, now),
      source: row.source,
    })
  }

  const data = query.isError ? undefined : query.data

  return (
    <div
      className='flex h-full min-h-0 flex-col gap-3 overflow-auto pb-2'
      data-testid='usage-stats-view'
    >
      <UsageStatsFilters
        scope={scope}
        draft={draft}
        range={range}
        nowSeconds={now}
        keys={keys}
        suppliers={suppliers}
        exporting={exporting}
        onChange={(patch) => update({ ...draft, ...patch })}
        onReset={() => update(defaultUsageDraft())}
        onExport={() => void handleExport()}
      />
      <UsageStatsSummary
        scope={scope}
        totals={data?.totals}
        updatedAt={data?.updated_at}
        nowSeconds={now}
        health={data?.health}
      />
      <UsageStatsTable
        data={data}
        loading={query.isFetching}
        error={query.isError ? query.error : null}
        page={page}
        nowSeconds={now}
        onPageChange={setPage}
        onOpenRow={openRow}
      />
    </div>
  )
}
