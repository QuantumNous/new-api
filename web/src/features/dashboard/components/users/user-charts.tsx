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
import { VChart } from '@visactor/react-vchart'
import { Users, Loader2 } from 'lucide-react'
import { useEffect, useMemo, useState, useRef, useCallback } from 'react'
import { useTranslation } from 'react-i18next'

import { MultiSelect } from '@/components/multi-select'
import { IconBadge } from '@/components/ui/icon-badge'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useTheme } from '@/context/theme-provider'
import { getUserQuotaDataByUsers } from '@/features/dashboard/api'
import { ModelsFilter } from '@/features/dashboard/components/models/models-filter-dialog'
import {
  USAGE_METRIC_OPTIONS,
  TIME_GRANULARITY_OPTIONS,
  TIME_RANGE_PRESETS,
} from '@/features/dashboard/constants'
import {
  getDefaultDays,
  saveGranularity,
  processUserChartData,
  getSavedChartPreferences,
} from '@/features/dashboard/lib'
import {
  getUserChartIdentity,
  getUserChartOptions,
} from '@/features/dashboard/lib/charts'
import type {
  ProcessedUserChartData,
  UserChartsFilters,
  UsageMetric,
} from '@/features/dashboard/types'
import dayjs from '@/lib/dayjs'
import { requireServerSuccess } from '@/lib/server-error-message'
import { getRollingDateRange, type TimeGranularity } from '@/lib/time'
import { VCHART_OPTION } from '@/lib/vchart'

let themeManagerPromise: Promise<
  (typeof import('@visactor/vchart'))['ThemeManager']
> | null = null

const USER_CHARTS: {
  value: string
  labelKey: string
  specKey: keyof ProcessedUserChartData
}[] = [
  {
    value: 'rank',
    labelKey: 'User Usage Ranking',
    specKey: 'spec_user_rank',
  },
  {
    value: 'trend',
    labelKey: 'User Usage Trend',
    specKey: 'spec_user_trend',
  },
]

const TOP_USER_LIMIT_OPTIONS = [5, 10, 20, 50]

// quota_data stores Unix hour starts. Round partial hours outwards but
// don't include an extra hour when the selected end is already on a boundary.
function getUserUsageHours({
  start,
  end,
}: NonNullable<UserChartsFilters['customRange']>) {
  const hour = 3_600_000
  const first = Math.floor(start.getTime() / hour)
  const afterLast = Math.max(first + 1, Math.ceil(end.getTime() / hour))
  return {
    start: new Date(first * hour),
    end: new Date(afterLast * hour - 1000),
  }
}

interface UserChartsProps {
  filters: UserChartsFilters
  onFiltersChange: (filters: UserChartsFilters) => void
}

export function UserCharts(props: UserChartsProps) {
  const { t } = useTranslation()
  const { resolvedTheme } = useTheme()
  const [themeReady, setThemeReady] = useState(false)
  const themeManagerRef = useRef<
    (typeof import('@visactor/vchart'))['ThemeManager'] | null
  >(null)

  // The selection is owned by the dashboard parent so it persists across
  // sub-section switches; the rolling window is derived from the chosen range.
  const timeGranularity = props.filters.timeGranularity
  const selectedRange = props.filters.selectedRange
  const metric = props.filters.metric
  const topUserLimit = props.filters.topUserLimit
  const onFiltersChange = props.onFiltersChange
  const customRange = props.filters.customRange
  const usageHours = customRange && getUserUsageHours(customRange)
  const selectedUsers = props.filters.selectedUsers
  const [preferences] = useState(getSavedChartPreferences)

  const handleRangeChange = useCallback(
    (days: number) => {
      onFiltersChange({
        ...props.filters,
        selectedRange: days,
        customRange: undefined,
      })
    },
    [onFiltersChange, props.filters]
  )

  const handleGranularityChange = useCallback(
    (g: TimeGranularity) => {
      saveGranularity(g)
      onFiltersChange({
        ...props.filters,
        timeGranularity: g,
        selectedRange: customRange ? selectedRange : getDefaultDays(g),
      })
    },
    [onFiltersChange, props.filters, customRange, selectedRange]
  )

  const handleTopUserLimitChange = useCallback(
    (limit: number) => {
      onFiltersChange({ ...props.filters, topUserLimit: limit })
    },
    [onFiltersChange, props.filters]
  )

  useEffect(() => {
    const updateTheme = async () => {
      setThemeReady(false)
      if (!themeManagerPromise) {
        themeManagerPromise = import('@visactor/vchart').then(
          (m) => m.ThemeManager
        )
      }
      const ThemeManager = await themeManagerPromise
      themeManagerRef.current = ThemeManager
      ThemeManager.setCurrentTheme(resolvedTheme === 'dark' ? 'dark' : 'light')
      setThemeReady(true)
    }
    updateTheme()
  }, [resolvedTheme])

  const { data: userData, isLoading } = useQuery({
    // Cache rolling presets by duration, but resolve their dates on each fetch.
    // Polling then advances the window without accumulating a cache per minute.
    queryKey: ['dashboard', 'user-quota', usageHours ?? selectedRange],
    queryFn: async () => {
      const { start, end } = usageHours ?? getRollingDateRange(selectedRange)
      return requireServerSuccess(
        await getUserQuotaDataByUsers({
          start_timestamp: Math.floor(start.getTime() / 1000),
          end_timestamp: Math.floor(end.getTime() / 1000),
        })
      )
    },
    select: (res) => (res.success ? res.data : []),
    staleTime: 60_000,
    refetchInterval: customRange ? false : 60_000,
    refetchOnWindowFocus: !customRange,
  })

  const userOptions = useMemo(() => {
    // Keep selected labels when a new range has no usage for those accounts.
    const options = new Map(
      (selectedUsers ?? []).map((user) => [user.value, user])
    )
    for (const user of getUserChartOptions(userData ?? [])) {
      options.set(user.value, user)
    }
    return [...options.values()]
  }, [userData, selectedUsers])

  const chartData = useMemo(
    () =>
      processUserChartData(
        isLoading
          ? []
          : (userData ?? []).filter(
              (item) =>
                !selectedUsers?.length ||
                selectedUsers.some(
                  (user) => user.value === getUserChartIdentity(item)
                )
            ),
        timeGranularity,
        t,
        topUserLimit,
        metric
      ),
    [
      userData,
      isLoading,
      timeGranularity,
      t,
      topUserLimit,
      metric,
      selectedUsers,
    ]
  )

  return (
    <div className='space-y-3'>
      <div className='flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between'>
        <div className='min-w-0 space-y-1.5 sm:w-96'>
          <Label htmlFor='user-chart-users'>{t('Users')}</Label>
          <MultiSelect
            id='user-chart-users'
            options={userOptions}
            selected={(selectedUsers ?? []).map((user) => user.value)}
            onChange={(values) =>
              onFiltersChange({
                ...props.filters,
                selectedUsers: userOptions.filter((user) =>
                  values.includes(user.value)
                ),
              })
            }
            placeholder={t('Search display names or usernames')}
            emptyText={t('No users')}
            maxVisibleChips={2}
            disabled={isLoading}
          />
          <p className='text-muted-foreground text-xs'>
            {t(
              'All users when empty. Options include users with usage in this time range.'
            )}
          </p>
        </div>
        <ModelsFilter
          preferences={preferences}
          currentFilters={{
            start_timestamp: customRange?.start,
            end_timestamp: customRange?.end,
            time_granularity: timeGranularity,
          }}
          currentQuickRangeDays={customRange ? null : selectedRange}
          onFilterChange={(filters, quickRangeDays) => {
            if (!filters.start_timestamp || !filters.end_timestamp) return
            onFiltersChange({
              ...props.filters,
              selectedRange: quickRangeDays ?? selectedRange,
              customRange:
                quickRangeDays === null
                  ? {
                      start: filters.start_timestamp,
                      end: filters.end_timestamp,
                    }
                  : undefined,
              timeGranularity: filters.time_granularity ?? timeGranularity,
            })
          }}
          onReset={() =>
            onFiltersChange({
              ...props.filters,
              customRange: undefined,
              selectedUsers: [],
              selectedRange: preferences.defaultTimeRangeDays,
              timeGranularity: preferences.defaultTimeGranularity,
            })
          }
          titleKey='User Analytics Filters'
          descriptionKey='Custom ranges include whole hours.'
          showUsernameFilter={false}
          requireTimeRange
        />
      </div>
      {usageHours && (
        <p
          className='text-muted-foreground text-sm'
          role='status'
          aria-label={t('Custom Time Range')}
        >
          {t('Custom Time Range')}:{' '}
          {dayjs(usageHours.start).format('YYYY-MM-DD HH:mm:ss')} –{' '}
          {dayjs(usageHours.end).format('YYYY-MM-DD HH:mm:ss')}{' '}
          {t('Custom ranges include whole hours.')}
        </p>
      )}
      <div className='flex items-center gap-1.5 overflow-x-auto pb-1 sm:gap-2'>
        <Tabs
          value={metric}
          onValueChange={(value) =>
            onFiltersChange({ ...props.filters, metric: value as UsageMetric })
          }
          className='shrink-0'
        >
          <TabsList aria-label={t('Usage metric')}>
            {USAGE_METRIC_OPTIONS.map(({ value, labelKey, icon: Icon }) => (
              <TabsTrigger key={value} value={value} className='px-2.5 text-xs'>
                <Icon className='size-3.5' />
                {t(labelKey)}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>

        <Tabs
          value={customRange ? '' : String(selectedRange)}
          onValueChange={(value) => handleRangeChange(Number(value))}
          className='shrink-0'
        >
          <TabsList>
            {TIME_RANGE_PRESETS.map((preset) => (
              <TabsTrigger
                key={preset.days}
                value={String(preset.days)}
                className='px-2.5 text-xs'
              >
                {t(preset.label)}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>

        <Tabs
          value={timeGranularity}
          onValueChange={(value) =>
            handleGranularityChange(value as TimeGranularity)
          }
          className='shrink-0'
        >
          <TabsList>
            {TIME_GRANULARITY_OPTIONS.map((opt) => (
              <TabsTrigger
                key={opt.value}
                value={opt.value}
                className='px-2.5 text-xs'
              >
                {t(opt.label)}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>

        <Tabs
          value={String(topUserLimit)}
          onValueChange={(value) => handleTopUserLimitChange(Number(value))}
          className='shrink-0'
        >
          <TabsList>
            <span className='text-muted-foreground px-2 text-xs font-medium whitespace-nowrap'>
              {t('Top Users')}
            </span>
            {TOP_USER_LIMIT_OPTIONS.map((limit) => (
              <TabsTrigger
                key={limit}
                value={String(limit)}
                className='px-2.5 text-xs'
              >
                {t('Top {{count}}', { count: limit })}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>

        {isLoading && (
          <Loader2 className='text-muted-foreground size-4 animate-spin' />
        )}
      </div>

      <div className='grid gap-3'>
        {USER_CHARTS.map((chart) => {
          const spec = chartData[chart.specKey]

          return (
            <div
              key={chart.value}
              className='overflow-hidden rounded-lg border'
            >
              <div className='flex w-full items-center gap-2 border-b px-3 py-2 sm:px-5 sm:py-3'>
                <IconBadge tone='info' size='sm'>
                  <Users />
                </IconBadge>
                <div className='text-sm font-semibold'>{t(chart.labelKey)}</div>
              </div>

              <div className='h-[300px] p-1.5 sm:h-96 sm:p-2'>
                {isLoading ? (
                  <Skeleton className='h-full w-full' />
                ) : (
                  themeReady &&
                  spec && (
                    <VChart
                      key={`user-${chart.value}-${metric}-${topUserLimit}-${resolvedTheme}`}
                      spec={{
                        ...spec,
                        theme: resolvedTheme === 'dark' ? 'dark' : 'light',
                        background: 'transparent',
                      }}
                      option={VCHART_OPTION}
                    />
                  )
                )}
              </div>
            </div>
          )
        })}
      </div>
    </div>
  )
}
