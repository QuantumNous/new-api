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
import { useTranslation } from 'react-i18next'

import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { toIntlLocale } from '@/i18n/languages'
import { formatCompactNumber, formatNumber } from '@/lib/format'

import type { VendorSummary } from '../types'

type SummaryCardProps = {
  title: string
  value: string
  detail?: string
  highlight?: boolean
}

function SummaryCard(props: SummaryCardProps) {
  return (
    <Card size='sm'>
      <CardHeader>
        <CardTitle className='text-muted-foreground text-xs font-normal'>
          {props.title}
        </CardTitle>
      </CardHeader>
      <CardContent>
        <div
          className={
            props.highlight
              ? 'text-warning text-xl font-semibold'
              : 'text-xl font-semibold'
          }
        >
          {props.value}
        </div>
        {props.detail && (
          <div className='text-muted-foreground mt-1 text-xs'>
            {props.detail}
          </div>
        )}
      </CardContent>
    </Card>
  )
}

/** The vendor's supplier as a whole, from /api/supplier/summary. */
export function VendorSummaryCards(props: {
  summary: VendorSummary | undefined
  isLoading: boolean
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  if (props.isLoading) {
    return (
      <div className='grid gap-3 sm:grid-cols-2 lg:grid-cols-4'>
        {['a', 'b', 'c', 'd'].map((id) => (
          <Skeleton key={id} className='h-24 rounded-xl' />
        ))}
      </div>
    )
  }
  const summary = props.summary
  if (!summary) return null
  const keys = summary.keys ?? {}
  const count = (value: number | undefined) => formatNumber(value ?? 0, locale)
  const tpm = (value: number) => formatCompactNumber(value, locale)

  return (
    <div className='grid gap-3 sm:grid-cols-2 lg:grid-cols-4'>
      <SummaryCard
        title={t('Active keys')}
        value={count(keys.active)}
        detail={t(
          'Pending {{pending}} · Cooling {{cooling}} · Dead {{dead}} · Removed {{removed}}',
          {
            pending: count(keys.pending),
            cooling: count(keys.cooling),
            dead: count(keys.dead),
            removed: count(keys.removed),
          }
        )}
      />
      <SummaryCard
        title={t('Capacity TPM (current / declared)')}
        value={`${tpm(summary.capacity_tpm_current)} / ${tpm(summary.capacity_tpm_declared)}`}
        detail={
          summary.keys_without_limit > 0
            ? t('{{count}} active keys have no TPM limit', {
                count: summary.keys_without_limit,
              })
            : undefined
        }
      />
      <SummaryCard
        title={t('TPM used (last minute)')}
        value={tpm(summary.tpm_used_last_minute)}
        detail={t('Utilization {{value}}%', {
          value: formatNumber((summary.utilization || 0) * 100, locale),
        })}
      />
      <SummaryCard
        title={t('Target TPM gap')}
        value={tpm(summary.gap_tpm)}
        highlight={summary.need_more_keys}
        detail={t('Target {{target}} · Last 24h +{{added}} / -{{died}}', {
          target: tpm(summary.target_tpm),
          added: count(summary.last_24h?.added),
          died: count(summary.last_24h?.died),
        })}
      />
    </div>
  )
}
