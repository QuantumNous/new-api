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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { StatBadge } from '@/features/usage-logs/components/stat-badge'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { formatBeijingMinute } from '../lib/beijing-time'
import { formatUsageUSD, totalTokens } from '../lib/format'
import type { UsageHealth, UsageScope, UsageTotals } from '../types'

/** The hourly job runs every 5 minutes; 15 minutes behind is worth a look. */
export const USAGE_LAG_WARNING_SECONDS = 900

function HealthWarning(props: { health: UsageHealth | undefined }) {
  const { t } = useTranslation()
  const health = props.health
  if (!health) return null
  const notes: string[] = []
  if (health.zero_cost_hours > 0) {
    notes.push(
      t('{{n}} key-hours used tokens at a $0 amount; a price may be missing', {
        n: health.zero_cost_hours,
      })
    )
  }
  const lag = health.lag_seconds
  if (lag != null && lag > USAGE_LAG_WARNING_SECONDS) {
    notes.push(
      t('The figures were last summed {{n}} minutes ago', {
        n: Math.floor(lag / 60),
      })
    )
  }
  if (notes.length === 0) return null
  return (
    <span
      className='ms-auto inline-flex h-7 items-center rounded-full border border-amber-300 bg-amber-50 px-3 text-xs text-amber-800 dark:border-amber-700 dark:bg-amber-950/40 dark:text-amber-200'
      data-testid='usage-health-warning'
      role='status'
    >
      {notes.join('; ')}
    </span>
  )
}

function CaliberNotes() {
  const { t } = useTranslation()
  const rows: [string, string][] = [
    [
      t('Amount', { context: 'poolUsage' }),
      t(
        'Official list price, before any discount: tokens times the official unit price of each model.'
      ),
    ],
    [
      t('Time'),
      t(
        'Beijing time (UTC+8); periods include their start and exclude their end; a day runs from 00:00 to 24:00.'
      ),
    ],
    [
      t('Updates'),
      t(
        'The figures are summed every 5 minutes; an hour or day marked in progress still grows.'
      ),
    ],
    [
      t('Backfilled', { context: 'poolUsage' }),
      t(
        'Split by hour from monitoring metrics; there are no per-request details, so its Details tab is empty.'
      ),
    ],
  ]
  return (
    <div
      className='bg-muted/30 rounded-lg border px-3 py-2 text-xs'
      data-testid='usage-caliber'
    >
      <table>
        <tbody>
          {rows.map(([label, text]) => (
            <tr key={label}>
              <td className='text-muted-foreground py-0.5 pe-4 align-top whitespace-nowrap'>
                {label}
              </td>
              <td className='py-0.5'>{text}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

/**
 * Figures of the whole range (from the API's totals), the data time, the
 * definitions behind them and, for admins, a warning when the hourly sums
 * look stale or unpriced.
 */
export function UsageStatsSummary(props: {
  scope: UsageScope
  totals: UsageTotals | undefined
  updatedAt: number | null | undefined
  nowSeconds: number
  health: UsageHealth | undefined
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [caliberOpen, setCaliberOpen] = useState(false)
  const totals = props.totals
  const requests = totals?.requests ?? 0
  const successRate =
    requests > 0
      ? `${(((totals?.success ?? 0) / requests) * 100).toFixed(2)}%`
      : '-'
  const updatedAt =
    props.updatedAt == null
      ? '-'
      : formatBeijingMinute(props.updatedAt, props.nowSeconds)

  return (
    <div className='flex flex-col gap-2'>
      <div
        className='flex flex-wrap items-center gap-2'
        data-testid='usage-stats-badges'
      >
        <StatBadge
          label={t('Amount (list price)')}
          value={formatUsageUSD(totals?.list_cost_usd ?? 0, locale)}
          accent='bg-sky-500/70'
        />
        <StatBadge
          label={t('Requests')}
          value={formatNumber(requests, locale)}
          accent='bg-rose-500/65'
        />
        <StatBadge
          label={t('Success rate')}
          value={successRate}
          accent='bg-emerald-500/70'
        />
        <StatBadge
          label={t('Total tokens')}
          value={formatNumber(totals ? totalTokens(totals) : 0, locale)}
          accent='bg-slate-400/70'
        />
        <StatBadge
          label={t('Data up to')}
          value={updatedAt}
          accent='bg-slate-300/70'
        />
        <Button
          variant='outline'
          size='sm'
          className='h-7 border-dashed text-xs'
          aria-expanded={caliberOpen}
          onClick={() => setCaliberOpen((open) => !open)}
        >
          {t('Definitions')} {caliberOpen ? '▴' : '▾'}
        </Button>
        {props.scope === 'admin' && <HealthWarning health={props.health} />}
      </div>
      {caliberOpen && <CaliberNotes />}
    </div>
  )
}
