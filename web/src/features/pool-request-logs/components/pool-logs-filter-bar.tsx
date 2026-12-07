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
import type { Table } from '@tanstack/react-table'
import { useId, useMemo, type KeyboardEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { CompactDateTimeRangePicker } from '@/features/usage-logs/components/compact-date-time-range-picker'
import {
  LogsFilterField,
  LogsFilterInput,
  LogsFilterToolbar,
} from '@/features/usage-logs/components/logs-filter-toolbar'

import {
  POOL_LOG_KIND_OPTIONS,
  POOL_LOG_NO_QUOTA_GROUP,
  POOL_LOG_TYPE_OPTIONS,
} from '../constants'
import { usePoolLogsView } from '../lib/view-state'
import type {
  PoolLogFilters,
  PoolLogOption,
  PoolLogScope,
  PoolLogTypeFilter,
} from '../types'

/** Select value standing for "no filter" (Base UI selects need a value). */
const ANY = 'any'

type PoolLogsFilterBarProps<TData> = {
  scope: PoolLogScope
  table: Table<TData>
  draft: PoolLogFilters
  onDraftChange: (patch: Partial<PoolLogFilters>) => void
  quotaGroups: PoolLogOption[]
  suppliers: PoolLogOption[]
  stats: ReactNode
  searchLoading: boolean
  onSearch: () => void
  onReset: () => void
}

/** A labelled single-choice select of the log filter card. */
export function FilterSelect(props: {
  label: string
  value: string
  items: PoolLogOption[]
  onValueChange: (value: string) => void
  className?: string
}) {
  const selected = props.items.find((item) => item.value === props.value)
  return (
    <LogsFilterField className={props.className}>
      <Select
        items={props.items}
        value={props.value}
        onValueChange={(value) => props.onValueChange(value ?? ANY)}
      >
        <SelectTrigger aria-label={props.label}>
          <SelectValue className='min-w-0'>
            <span className='truncate'>{selected?.label ?? props.label}</span>
          </SelectValue>
        </SelectTrigger>
        <SelectContent
          alignItemWithTrigger={false}
          className='max-w-[calc(100vw-2rem)] min-w-52'
        >
          <SelectGroup>
            {props.items.map((item) => (
              <SelectItem key={item.value} value={item.value}>
                {item.label}
              </SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>
    </LogsFilterField>
  )
}

/**
 * Filter card of the pool request log pages, built from the classic usage
 * log toolbar: time range, model, quota group and type up front, channel and
 * request ID under Expand, then the stats, Reset / Search and column options.
 */
export function PoolLogsFilterBar<TData>(props: PoolLogsFilterBarProps<TData>) {
  const { t } = useTranslation()
  const compactId = useId()
  const { compact, setCompact } = usePoolLogsView()
  const draft = props.draft

  const typeItems = useMemo(
    () =>
      POOL_LOG_TYPE_OPTIONS.map((option) => ({
        value: option.value,
        label: t(option.labelKey),
      })),
    [t]
  )
  const kindItems = useMemo(
    () =>
      POOL_LOG_KIND_OPTIONS.map((option) => ({
        value: option.value || ANY,
        label: t(option.labelKey),
      })),
    [t]
  )
  const quotaGroupItems = useMemo(
    () => [
      { value: ANY, label: t('All quota groups') },
      { value: POOL_LOG_NO_QUOTA_GROUP, label: t('Not in a quota group') },
      ...props.quotaGroups,
    ],
    [t, props.quotaGroups]
  )
  const supplierItems = useMemo(
    () => [
      { value: ANY, label: t('All suppliers', { context: 'poolLogs' }) },
      ...props.suppliers,
    ],
    [t, props.suppliers]
  )

  const handleKeyDown = (event: KeyboardEvent) => {
    if (event.key === 'Enter') props.onSearch()
  }

  const advancedCount = [draft.channelId, draft.requestId].filter((value) =>
    value.trim()
  ).length
  const hasActiveFilters =
    advancedCount > 0 ||
    !!draft.modelName.trim() ||
    draft.quotaGroupId !== '' ||
    draft.type !== 'all' ||
    draft.kind !== '' ||
    (props.scope === 'admin' && draft.supplierId !== '')

  const dateRangeFilter = (
    <LogsFilterField wide>
      <CompactDateTimeRangePicker
        start={draft.startTime}
        end={draft.endTime}
        onChange={({ start, end }) =>
          props.onDraftChange({ startTime: start, endTime: end })
        }
      />
    </LogsFilterField>
  )
  const supplierFilter =
    props.scope === 'admin' ? (
      <FilterSelect
        label={t('Supplier', { context: 'poolLogs' })}
        value={draft.supplierId || ANY}
        items={supplierItems}
        onValueChange={(value) =>
          props.onDraftChange({
            supplierId: value === ANY ? '' : value,
            // Groups belong to one supplier; drop a group of another one.
            quotaGroupId: '',
          })
        }
      />
    ) : null
  const modelFilter = (
    <LogsFilterField>
      <LogsFilterInput
        placeholder={t('Model Name')}
        aria-label={t('Model Name')}
        value={draft.modelName}
        onChange={(event) =>
          props.onDraftChange({ modelName: event.target.value })
        }
        onKeyDown={handleKeyDown}
      />
    </LogsFilterField>
  )
  const quotaGroupFilter = (
    <FilterSelect
      label={t('Quota Group')}
      value={draft.quotaGroupId || ANY}
      items={quotaGroupItems}
      onValueChange={(value) =>
        props.onDraftChange({ quotaGroupId: value === ANY ? '' : value })
      }
    />
  )
  const typeFilter = (
    <FilterSelect
      label={t('Type')}
      value={draft.type}
      items={typeItems}
      onValueChange={(value) =>
        props.onDraftChange({ type: value as PoolLogTypeFilter })
      }
    />
  )
  const kindFilter = (
    <FilterSelect
      label={t('Requests or admission tests')}
      value={draft.kind || ANY}
      items={kindItems}
      onValueChange={(value) =>
        props.onDraftChange({
          kind: value === ANY ? '' : (value as PoolLogFilters['kind']),
        })
      }
    />
  )
  const advancedFilters = (
    <>
      <LogsFilterField>
        <LogsFilterInput
          placeholder={t('Channel ID')}
          aria-label={t('Channel ID')}
          inputMode='numeric'
          value={draft.channelId}
          onChange={(event) =>
            // Channel IDs are numbers; the backend refuses anything else.
            props.onDraftChange({
              channelId: event.target.value.replaceAll(/\D/g, ''),
            })
          }
          onKeyDown={handleKeyDown}
        />
      </LogsFilterField>
      <LogsFilterField>
        <LogsFilterInput
          placeholder={t('Request ID')}
          aria-label={t('Request ID')}
          value={draft.requestId}
          onChange={(event) =>
            props.onDraftChange({ requestId: event.target.value })
          }
          onKeyDown={handleKeyDown}
        />
      </LogsFilterField>
    </>
  )
  const compactToggle = (
    <div className='flex items-center gap-1.5 px-1'>
      <Switch
        id={compactId}
        size='sm'
        checked={compact}
        onCheckedChange={(checked) => setCompact(checked)}
      />
      <Label
        htmlFor={compactId}
        className='text-muted-foreground text-xs font-normal'
      >
        {t('Compact list')}
      </Label>
    </div>
  )

  return (
    <LogsFilterToolbar
      table={props.table}
      compactMobile
      stats={props.stats}
      actionStart={compactToggle}
      primaryFilters={
        <>
          {dateRangeFilter}
          {supplierFilter}
          {modelFilter}
          {quotaGroupFilter}
          {typeFilter}
          {kindFilter}
        </>
      }
      advancedFilters={advancedFilters}
      mobilePinnedFilters={dateRangeFilter}
      mobileFilters={
        <>
          {supplierFilter}
          {modelFilter}
          {quotaGroupFilter}
          {typeFilter}
          {kindFilter}
          {advancedFilters}
        </>
      }
      mobileFilterCount={
        [
          draft.modelName.trim(),
          draft.quotaGroupId,
          draft.type !== 'all',
          draft.kind,
          props.scope === 'admin' && draft.supplierId,
        ].filter(Boolean).length + advancedCount
      }
      hasAdvancedActiveFilters={advancedCount > 0}
      advancedFilterCount={advancedCount}
      hasActiveFilters={hasActiveFilters}
      onSearch={props.onSearch}
      searchLoading={props.searchLoading}
      onReset={props.onReset}
    />
  )
}
