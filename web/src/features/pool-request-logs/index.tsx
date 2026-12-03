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
import { useNavigate, useSearch } from '@tanstack/react-router'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import {
  type UsageDetailFilter,
  UsageDetailJumpBar,
} from '@/features/pool-usage-stats/components/usage-detail-jump-bar'
import { UsageStatsView } from '@/features/pool-usage-stats/components/usage-stats-view'
import { cn } from '@/lib/utils'

import { PoolLogsTable } from './components/pool-logs-table'
import { PoolLogsViewProvider } from './components/pool-logs-view-context'
import type { PoolLogsTab } from './lib/tabs'
import type { PoolLogFilters, PoolLogScope } from './types'

const PAGE_TITLE: Record<PoolLogScope, string> = {
  vendor: 'Usage Logs',
  admin: 'Supplier Usage Logs',
}

/** The open tab, kept in the `tab` search parameter so a reload keeps it. */
function usePoolLogsTab(): [PoolLogsTab, (tab: PoolLogsTab) => void] {
  const search = useSearch({ strict: false }) as { tab?: unknown }
  const navigate = useNavigate()
  const tab: PoolLogsTab = search.tab === 'stats' ? 'stats' : 'detail'
  const setTab = (next: PoolLogsTab) => {
    void navigate({
      to: '.',
      search: ((previous: Record<string, unknown>) => ({
        ...previous,
        tab: next === 'detail' ? undefined : next,
      })) as never,
    })
  }
  return [tab, setTab]
}

function detailFilters(
  filter: UsageDetailFilter | null
): Partial<PoolLogFilters> | undefined {
  if (!filter) return undefined
  const filters: Partial<PoolLogFilters> = {}
  if (filter.channelId !== undefined) {
    filters.channelId = String(filter.channelId)
  }
  if (filter.start !== undefined && filter.end !== undefined) {
    filters.startTime = new Date(filter.start * 1000)
    filters.endTime = new Date(filter.end * 1000)
  }
  return filters
}

function PoolRequestLogsPage(props: { scope: PoolLogScope }) {
  const { t } = useTranslation()
  const [tab, setTab] = usePoolLogsTab()
  // A stats row opened in Details; the table remounts with its filters.
  const [jump, setJump] = useState<{
    filter: UsageDetailFilter | null
    version: number
  }>({ filter: null, version: 0 })

  const [visited, setVisited] = useState(() => new Set<PoolLogsTab>([tab]))
  if (!visited.has(tab)) setVisited(new Set([...visited, tab]))

  const changeJump = (filter: UsageDetailFilter | null) =>
    setJump((current) => ({ filter, version: current.version + 1 }))

  return (
    <PoolLogsViewProvider
      compactStorageKey={`pool-request-logs:${props.scope}:compact`}
    >
      <SectionPageLayout fixedContent>
        <SectionPageLayout.Title>
          {t(PAGE_TITLE[props.scope])}
        </SectionPageLayout.Title>
        <SectionPageLayout.Content>
          <div className='flex h-full min-h-0 flex-col gap-3'>
            <Tabs
              value={tab}
              onValueChange={(value) => setTab(value as PoolLogsTab)}
            >
              <TabsList variant='line'>
                <TabsTrigger value='detail'>
                  {t('Details', { context: 'poolUsage' })}
                </TabsTrigger>
                <TabsTrigger value='stats'>{t('Usage stats')}</TabsTrigger>
              </TabsList>
            </Tabs>
            {/* A tab stays mounted once opened, so switching back keeps its
                filters and page. */}
            {visited.has('detail') && (
              <div
                className={cn(
                  'flex min-h-0 flex-1 flex-col',
                  tab !== 'detail' && 'hidden'
                )}
              >
                {jump.filter && (
                  <UsageDetailJumpBar
                    filter={jump.filter}
                    onChange={changeJump}
                    onBack={() => setTab('stats')}
                  />
                )}
                <div className='min-h-0 flex-1'>
                  <PoolLogsTable
                    key={jump.version}
                    scope={props.scope}
                    active={tab === 'detail'}
                    initialFilters={detailFilters(jump.filter)}
                    onReset={() => {
                      if (jump.filter) changeJump(null)
                    }}
                  />
                </div>
              </div>
            )}
            {visited.has('stats') && (
              <div
                className={cn(
                  'flex min-h-0 flex-1 flex-col',
                  tab !== 'stats' && 'hidden'
                )}
              >
                <UsageStatsView
                  scope={props.scope}
                  onOpenDetails={(next) => {
                    changeJump(next)
                    setTab('detail')
                  }}
                />
              </div>
            )}
          </div>
        </SectionPageLayout.Content>
      </SectionPageLayout>
    </PoolLogsViewProvider>
  )
}

/** Vendor page (/my-usage-logs): every attempt made with the vendor's keys. */
export function VendorUsageLogs() {
  return <PoolRequestLogsPage scope='vendor' />
}

/** Admin page (/supplier-logs): attempts on every supplier's keys. */
export function SupplierUsageLogs() {
  return <PoolRequestLogsPage scope='admin' />
}
