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
import { useId, useMemo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { FilterSelect } from '@/features/pool-request-logs/components/pool-logs-filter-bar'
import type { PoolLogOption } from '@/features/pool-request-logs/types'

import {
  formatDateInput,
  formatRangePoint,
  beijingDay,
  USAGE_PRESETS,
  type ResolvedUsageRange,
  type UsagePreset,
  type UsageTimeSelection,
} from '../lib/beijing-time'
import type { UsageDraft } from '../lib/draft'
import type { UsageGranularity, UsageKeyOption, UsageScope } from '../types'
import { UsageKeyPicker } from './usage-key-picker'

const PRESET_LABELS: Record<UsagePreset, string> = {
  today: 'Today',
  yesterday: 'Yesterday',
  last7: 'Last 7 days',
  thisMonth: 'This month',
  lastMonth: 'Last month',
  custom: 'Custom',
}

const GRANULARITY_LABELS: Record<UsageGranularity, string> = {
  day: 'By day',
  hour: 'By hour',
}

const HOURS = Array.from({ length: 24 }, (_, hour) => hour)

/** Select value standing for every supplier (Base UI selects need a value). */
const ANY_SUPPLIER = 'any'

type UsageStatsFiltersProps = {
  scope: UsageScope
  draft: UsageDraft
  range: ResolvedUsageRange
  nowSeconds: number
  keys: UsageKeyOption[]
  suppliers: PoolLogOption[]
  exporting: boolean
  onChange: (patch: Partial<UsageDraft>) => void
  onReset: () => void
  onExport: () => void
}

function FilterRow(props: { label?: string; children: ReactNode }) {
  return (
    <div className='flex min-h-8 flex-wrap items-center gap-2'>
      <span className='text-muted-foreground w-12 shrink-0 text-xs'>
        {props.label}
      </span>
      {props.children}
    </div>
  )
}

function RangeText(props: { range: ResolvedUsageRange; nowSeconds: number }) {
  const { t } = useTranslation()
  const range = props.range
  if (Number.isNaN(range.start) || Number.isNaN(range.end)) return null
  const start = formatRangePoint(range.start, {
    isEnd: false,
    nowSeconds: props.nowSeconds,
  })
  const end = formatRangePoint(range.end, {
    isEnd: true,
    nowSeconds: props.nowSeconds,
  })
  const span =
    range.hours % 24 === 0
      ? t('Total days: {{n}}', { n: range.days })
      : t('Total hours: {{n}}', { n: range.hours })
  return (
    <span
      className='bg-muted/40 rounded-md border px-2.5 py-1 font-mono text-xs whitespace-nowrap tabular-nums'
      data-testid='usage-range-text'
    >
      {`${start} ~ ${end}`}
      <span className='text-muted-foreground ms-1.5 font-sans'>({span})</span>
    </span>
  )
}

/**
 * Filter card of the usage stats tab. Every change asks for new figures at
 * once (no Search button); the Key picker does so when it closes.
 */
export function UsageStatsFilters(props: UsageStatsFiltersProps) {
  const { t } = useTranslation()
  const hourPreciseId = useId()
  const draft = props.draft
  const time = draft.time
  const today = formatDateInput(beijingDay(props.nowSeconds))

  const supplierItems = useMemo(
    () => [
      {
        value: ANY_SUPPLIER,
        label: t('All suppliers', { context: 'poolLogs' }),
      },
      ...props.suppliers,
    ],
    [t, props.suppliers]
  )

  const setTime = (patch: Partial<UsageTimeSelection>) =>
    props.onChange({ time: { ...time, ...patch } })

  const choosePreset = (preset: UsagePreset) => {
    if (preset !== 'custom' || time.preset === 'custom') {
      setTime({ preset })
      return
    }
    // Custom starts from the range on screen, ready to be edited.
    const valid = !Number.isNaN(props.range.start)
    setTime({
      preset,
      customStart: valid
        ? formatDateInput(beijingDay(props.range.start))
        : time.customStart,
      customEnd: valid
        ? formatDateInput(beijingDay(props.range.end - 1))
        : time.customEnd,
    })
  }

  return (
    <div
      className='flex flex-col gap-1.5 rounded-lg border p-3'
      data-testid='usage-stats-filters'
    >
      <FilterRow label={t('Time')}>
        <ToggleGroup
          value={[time.preset]}
          onValueChange={(values) => {
            const next = values.find((value) => value !== time.preset)
            if (next) choosePreset(next as UsagePreset)
          }}
          aria-label={t('Time range')}
          variant='outline'
          size='sm'
        >
          {USAGE_PRESETS.map((preset) => (
            <ToggleGroupItem key={preset} value={preset}>
              {t(PRESET_LABELS[preset], { context: 'poolUsage' })}
            </ToggleGroupItem>
          ))}
        </ToggleGroup>
        <RangeText range={props.range} nowSeconds={props.nowSeconds} />
        <span className='bg-muted text-muted-foreground rounded-md px-2 py-0.5 text-xs whitespace-nowrap'>
          {t('Beijing time UTC+8')}
        </span>
      </FilterRow>

      {time.preset === 'custom' && (
        <FilterRow>
          <Label className='text-muted-foreground text-xs font-normal'>
            {t('Start date')}
            <Input
              type='date'
              className='h-8 w-36'
              max={today}
              value={time.customStart}
              onChange={(event) => setTime({ customStart: event.target.value })}
            />
          </Label>
          <Label className='text-muted-foreground text-xs font-normal'>
            {t('End date (inclusive)')}
            <Input
              type='date'
              className='h-8 w-36'
              max={today}
              value={time.customEnd}
              onChange={(event) => setTime({ customEnd: event.target.value })}
            />
          </Label>
          <div className='flex items-center gap-1.5'>
            <Checkbox
              id={hourPreciseId}
              checked={time.hourPrecise}
              onCheckedChange={(checked) =>
                setTime({ hourPrecise: checked === true })
              }
            />
            <Label htmlFor={hourPreciseId} className='text-xs font-normal'>
              {t('Exact hours')}
            </Label>
          </div>
          {time.hourPrecise && (
            <>
              <Label className='text-muted-foreground text-xs font-normal'>
                {t('Start hour')}
                <NativeSelect
                  size='sm'
                  value={String(time.startHour)}
                  onChange={(event) =>
                    setTime({ startHour: Number(event.target.value) })
                  }
                >
                  {HOURS.map((hour) => (
                    <NativeSelectOption key={hour} value={hour}>
                      {`${String(hour).padStart(2, '0')}:00`}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              </Label>
              <Label className='text-muted-foreground text-xs font-normal'>
                {t('End hour (inclusive)')}
                <NativeSelect
                  size='sm'
                  value={String(time.endHour)}
                  onChange={(event) =>
                    setTime({ endHour: Number(event.target.value) })
                  }
                >
                  {HOURS.map((hour) => (
                    <NativeSelectOption key={hour} value={hour}>
                      {`${String(hour).padStart(2, '0')}:00`}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              </Label>
            </>
          )}
        </FilterRow>
      )}

      <FilterRow label={t('Granularity')}>
        <ToggleGroup
          value={[draft.granularity]}
          onValueChange={(values) => {
            const next = values.find((value) => value !== draft.granularity)
            if (next) props.onChange({ granularity: next as UsageGranularity })
          }}
          aria-label={t('Granularity')}
          variant='outline'
          size='sm'
        >
          {(['day', 'hour'] as const).map((value) => (
            <ToggleGroupItem key={value} value={value}>
              {t(GRANULARITY_LABELS[value])}
            </ToggleGroupItem>
          ))}
        </ToggleGroup>
      </FilterRow>

      <FilterRow label={t('Key', { context: 'poolUsage' })}>
        {props.scope === 'admin' && (
          <FilterSelect
            label={t('Supplier', { context: 'poolLogs' })}
            value={draft.supplierId || ANY_SUPPLIER}
            items={supplierItems}
            className='w-48'
            onValueChange={(value) =>
              props.onChange({
                supplierId: value === ANY_SUPPLIER ? '' : value,
                // Keys belong to one supplier; drop keys of another one.
                channelIds: [],
              })
            }
          />
        )}
        <UsageKeyPicker
          // A new supplier brings a new key list.
          key={draft.supplierId}
          keys={props.keys}
          value={draft.channelIds}
          onCommit={(ids) => {
            if (ids.join(',') !== draft.channelIds.join(',')) {
              props.onChange({ channelIds: ids })
            }
          }}
        />
        <span className='flex-1' />
        <Button variant='outline' size='sm' onClick={props.onReset}>
          {t('Reset')}
        </Button>
        <Button
          variant='outline'
          size='sm'
          className='font-semibold'
          disabled={!!props.range.error || props.exporting}
          onClick={props.onExport}
        >
          {t('Export CSV')}
        </Button>
      </FilterRow>

      {props.range.error && (
        <FilterRow>
          <span className='text-destructive text-xs' role='alert'>
            {t(props.range.error.key, props.range.error.values)}
          </span>
        </FilterRow>
      )}
    </div>
  )
}
