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
import { useTranslation } from 'react-i18next'

import { Skeleton } from '@/components/ui/skeleton'
import { StatBadge } from '@/features/usage-logs/components/stat-badge'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { getPoolRequestLogStat } from '../api'
import { formatListCostUSD } from '../lib/format'
import type { PoolLogFilters, PoolLogScope } from '../types'

export const POOL_LOG_STAT_QUERY_KEY = 'pool-request-logs-stat'

/** Usage, RPM and TPM of the applied filters, as on the classic log page. */
export function PoolLogsStats(props: {
  scope: PoolLogScope
  filters: PoolLogFilters
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const { data: stat, isLoading } = useQuery({
    queryKey: [POOL_LOG_STAT_QUERY_KEY, props.scope, props.filters],
    queryFn: () => getPoolRequestLogStat(props.scope, props.filters),
    placeholderData: (previous) => previous,
    // The figures are secondary; a failure shows zeros, not a second toast.
    meta: { errorToast: false },
  })

  if (isLoading) {
    return (
      <div className='flex items-center gap-2'>
        <Skeleton className='h-7 w-[150px] rounded-md' />
        <Skeleton className='h-7 w-[100px] rounded-md' />
        <Skeleton className='h-7 w-[120px] rounded-md' />
      </div>
    )
  }

  return (
    <div
      className='flex flex-wrap items-center gap-2'
      data-testid='pool-logs-stats'
    >
      <StatBadge
        label={
          <>
            {t('Quota used')}
            <span className='text-muted-foreground/70 ms-1'>
              ({t('At list price')})
            </span>
          </>
        }
        value={formatListCostUSD(stat?.list_cost_usd ?? 0, locale)}
        accent='bg-sky-500/70'
      />
      <StatBadge
        label={t('RPM')}
        value={formatNumber(stat?.rpm ?? 0, locale)}
        accent='bg-rose-500/65'
      />
      <StatBadge
        label={t('TPM')}
        value={formatNumber(stat?.tpm ?? 0, locale)}
        accent='bg-slate-400/70'
      />
    </div>
  )
}
