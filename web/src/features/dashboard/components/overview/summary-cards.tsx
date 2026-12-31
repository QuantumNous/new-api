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
import { Link } from '@tanstack/react-router'
import { ArrowRight, Flame, ShieldCheck, TrendingDown } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { StaggerContainer, StaggerItem } from '@/components/page-transition'
import { Button } from '@/components/ui/button'
import { getUserQuotaDates } from '@/features/dashboard/api'
import { useUsageMetrics } from '@/features/dashboard/hooks/use-dashboard-config'
import type { QuotaDataItem } from '@/features/dashboard/types'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber, formatQuota } from '@/lib/format'
import { requireServerSuccess } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import {
  addUsage,
  cacheRate,
  dashboardTimeRange,
  emptyUsage,
  formatCacheRate,
  usageValues,
} from '../../lib/stats'
import { StatCard } from '../ui/stat-card'
import { UsageCount } from '../ui/usage-count'

function recentActivity(data: QuotaDataItem[], start: number) {
  const totals = emptyUsage()
  const hours = Array.from({ length: 24 }, emptyUsage)
  for (const row of data) {
    const bucket = hours[Math.floor((row.created_at - start) / 3600)]
    if (!bucket) continue
    const values = usageValues(row)
    addUsage(bucket, values)
    addUsage(totals, values)
  }
  return { totals, hours }
}

function getRunwayDays(
  remainQuota: number,
  recentUsage: number
): number | null {
  if (remainQuota <= 0 || recentUsage <= 0) return null
  const days = remainQuota / recentUsage
  if (!Number.isFinite(days)) return null
  return days
}

type HealthLevel = 'healthy' | 'caution' | 'critical'

function getHealthLevel(remainQuota: number, recentUsage: number): HealthLevel {
  if (remainQuota <= 0) return 'critical'
  const days = getRunwayDays(remainQuota, recentUsage)
  if (days !== null && days < 3) return 'caution'
  return 'healthy'
}

const HEALTH_CONFIG: Record<
  HealthLevel,
  { dotClass: string; labelKey: string }
> = {
  healthy: {
    dotClass: 'bg-success',
    labelKey: 'Healthy',
  },
  caution: {
    dotClass: 'bg-warning',
    labelKey: 'Low balance',
  },
  critical: {
    dotClass: 'bg-destructive',
    labelKey: 'Balance depleted',
  },
}

export function SummaryCards() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const metrics = useUsageMetrics()
  const user = useAuthStore((state) => state.auth.user)

  const summaryTimeRange = useMemo(() => dashboardTimeRange(1), [])
  const remainQuota = Number(user?.quota ?? 0)
  const usedQuota = Number(user?.used_quota ?? 0)
  const requestCount = Number(user?.request_count ?? 0)

  const usageTrendQuery = useQuery({
    queryKey: [
      'dashboard',
      'overview',
      'summary-sparklines',
      user?.id,
      summaryTimeRange.start_timestamp,
      summaryTimeRange.end_timestamp,
    ],
    queryFn: async () =>
      requireServerSuccess(
        await getUserQuotaDates({
          start_timestamp: summaryTimeRange.start_timestamp,
          end_timestamp: summaryTimeRange.end_timestamp,
          default_time: 'hour',
        })
      ),
    staleTime: 60 * 1000,
  })

  const { totals, hours } = useMemo(
    () =>
      recentActivity(
        usageTrendQuery.data?.data ?? [],
        summaryTimeRange.start_timestamp
      ),
    [usageTrendQuery.data?.data, summaryTimeRange.start_timestamp]
  )
  const recentUsage = totals.quota
  const unavailable = !usageTrendQuery.isSuccess
  const healthLevel = getHealthLevel(remainQuota, recentUsage)
  const healthCfg = HEALTH_CONFIG[healthLevel]
  const runwayDays = getRunwayDays(remainQuota, recentUsage)

  let runwayDisplay: string
  if (unavailable) {
    runwayDisplay = '—'
  } else if (runwayDays !== null) {
    if (runwayDays < 1) {
      runwayDisplay = t('Less than 1 day left')
    } else if (runwayDays > 999) {
      runwayDisplay = `999+ ${t('days')}`
    } else {
      runwayDisplay = `~${formatNumber(Math.floor(runwayDays), locale)} ${t('days')}`
    }
  } else if (remainQuota <= 0) {
    runwayDisplay = t('Balance depleted')
  } else {
    runwayDisplay = t('No recent usage')
  }

  const items = [
    { key: 'quota', tone: 'accent-1', value: formatQuota(totals.quota) },
    {
      key: 'requests',
      tone: 'accent-2',
      value: <UsageCount value={totals.requests} />,
    },
    {
      key: 'tokens',
      tone: 'accent-3',
      value: <UsageCount value={totals.tokens} />,
    },
  ] as const

  return (
    <div className='bg-card overflow-hidden rounded-[min(1.5rem,var(--radius)*2.5)] border shadow-xs'>
      <div className='grid xl:grid-cols-[minmax(0,1fr)_19rem]'>
        <div className='flex min-w-0 flex-col gap-3 p-3 sm:p-5'>
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <h3 className='text-sm font-semibold sm:text-base'>
              {t('Usage at a glance')}
            </h3>
            <span className='text-muted-foreground text-xs'>
              {t('Personal')} · {t('Last 24h usage')}
            </span>
          </div>
          <StaggerContainer className='grid grid-cols-3 gap-1.5 sm:gap-3'>
            {items.map((item) => (
              <StaggerItem
                key={item.key}
                className='bg-background/60 min-w-0 rounded-[min(1.25rem,var(--radius)*2.25)] border px-2.5 py-2 sm:p-3'
              >
                <StatCard
                  title={metrics[item.key].title}
                  value={item.value}
                  icon={metrics[item.key].icon}
                  tone={item.tone}
                  sparkline={
                    unavailable
                      ? undefined
                      : hours.map((hour) => hour[item.key])
                  }
                  sparklineVariant='line'
                  loading={usageTrendQuery.isLoading}
                  error={usageTrendQuery.isError}
                  compactMobile
                />
              </StaggerItem>
            ))}
          </StaggerContainer>
          {usageTrendQuery.isError ? (
            <Button
              size='sm'
              variant='outline'
              onClick={() => void usageTrendQuery.refetch()}
            >
              {t('Retry')}
            </Button>
          ) : (
            <dl className='text-muted-foreground flex flex-wrap gap-x-5 gap-y-1 text-xs'>
              {(['cacheRead', 'cacheWrite'] as const).map((key) => (
                <div key={key} className='flex items-center gap-1.5'>
                  <dt>{metrics[key].title}</dt>
                  <dd className='text-foreground font-medium tabular-nums'>
                    {unavailable ? '—' : <UsageCount value={totals[key]} />}
                  </dd>
                  <span>{t('Tokens')}</span>
                </div>
              ))}
              <div className='flex items-center gap-1.5'>
                <dt>{metrics.cacheRate.title}</dt>
                <dd className='text-foreground font-medium tabular-nums'>
                  {unavailable
                    ? '—'
                    : formatCacheRate(cacheRate(totals), locale)}
                </dd>
              </div>
            </dl>
          )}
        </div>

        <div className='flex flex-col justify-between gap-3 border-t bg-[linear-gradient(135deg,color-mix(in_oklch,var(--overview-accent-2)_12%,var(--background))_0%,color-mix(in_oklch,oklch(0.82_0.04_155)_8%,var(--background))_48%,color-mix(in_oklch,var(--overview-accent-1)_7%,var(--background))_100%)] p-3 sm:gap-4 sm:p-5 xl:border-t-0 xl:border-l'>
          <div className='flex flex-col gap-2 sm:gap-3'>
            <div className='flex items-center justify-between'>
              <span className='text-muted-foreground text-xs font-medium'>
                {t('Credit remaining')}
              </span>
              {!unavailable && (
                <span className='flex items-center gap-1.5'>
                  <span
                    className={cn('size-1.5 rounded-full', healthCfg.dotClass)}
                    aria-hidden='true'
                  />
                  <span className='text-muted-foreground text-[11px] font-medium'>
                    {t(healthCfg.labelKey)}
                  </span>
                </span>
              )}
            </div>

            <div className='font-mono text-xl font-semibold tracking-tight sm:text-2xl'>
              {formatQuota(remainQuota)}
            </div>

            <div className='grid grid-cols-2 gap-2'>
              <div className='bg-background/60 rounded-lg px-2.5 py-2'>
                <div className='text-muted-foreground flex items-center gap-1 text-[11px] leading-none font-medium'>
                  <Flame className='size-3 shrink-0' aria-hidden='true' />
                  <span className='truncate'>{t('Historical Usage')}</span>
                </div>
                <div className='text-foreground mt-1.5 truncate text-xs font-semibold tabular-nums'>
                  {formatQuota(usedQuota)}
                </div>
              </div>
              <div className='bg-background/60 rounded-lg px-2.5 py-2'>
                <div className='text-muted-foreground flex items-center gap-1 text-[11px] leading-none font-medium'>
                  {runwayDays !== null && runwayDays < 3 ? (
                    <TrendingDown
                      className='size-3 shrink-0'
                      aria-hidden='true'
                    />
                  ) : (
                    <ShieldCheck
                      className='size-3 shrink-0'
                      aria-hidden='true'
                    />
                  )}
                  <span className='truncate'>{t('Runway')}</span>
                </div>
                <div
                  className={cn(
                    'mt-1.5 truncate text-xs font-semibold tabular-nums',
                    healthLevel === 'critical' && 'text-destructive',
                    healthLevel === 'caution' && 'text-warning'
                  )}
                >
                  {runwayDisplay}
                </div>
              </div>
            </div>
          </div>

          <div className='flex justify-between gap-2 text-xs'>
            <span className='text-muted-foreground'>
              {t('Total requests made')}
            </span>
            <span className='font-medium tabular-nums'>
              <UsageCount value={requestCount} />
            </span>
          </div>
          <Button className='justify-between' render={<Link to='/wallet' />}>
            <span>{t('Wallet')}</span>
            <ArrowRight data-icon='inline-end' />
          </Button>
        </div>
      </div>
    </div>
  )
}
