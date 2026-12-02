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

import { CopyButton } from '@/components/copy-button'
import { DetailRow } from '@/features/usage-logs/components/dialogs/log-detail-layout'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { formatListCostUSD } from '../lib/format'
import type { PoolRequestLog } from '../types'

/** The expanded part of a row: identifiers and fields too wide for columns. */
export function PoolLogDetails(props: { log: PoolRequestLog }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const log = props.log
  const dash = <span className='text-muted-foreground/60'>-</span>
  const tokens = (value: number) => formatNumber(value || 0, locale)
  const breakdown = [
    `${t('Input')} ${tokens(log.input_tokens)}`,
    `${t('Output')} ${tokens(log.output_tokens)}`,
    `${t('Cache Read')} ${tokens(log.cache_read_tokens)}`,
    `${t('Cache Write')} ${tokens(log.cache_write_tokens)}`,
  ].join(' · ')

  return (
    <div
      className='grid gap-x-8 gap-y-1.5 py-1 sm:grid-cols-2'
      data-testid={`pool-log-details-${log.id}`}
    >
      <DetailRow
        label={t('Request ID')}
        mono
        value={
          log.request_id ? (
            <span className='inline-flex items-center gap-1'>
              {log.request_id}
              <CopyButton
                value={log.request_id}
                className='size-5'
                iconClassName='size-3'
                aria-label={t('Copy')}
              />
            </span>
          ) : (
            dash
          )
        }
      />
      <DetailRow label={t('Attempt number')} mono value={log.attempt} />
      <DetailRow
        label={t('Upstream Model')}
        mono
        value={log.upstream_model || dash}
      />
      <DetailRow
        label={t('Upstream status')}
        mono
        value={log.upstream_status || dash}
      />
      <DetailRow label={t('Error type')} mono value={log.error_type || dash} />
      <DetailRow
        label={t('Finish reason')}
        mono
        value={log.finish_reason || dash}
      />
      <DetailRow
        label={t('Price breakdown')}
        value={
          <>
            {breakdown}
            {' → '}
            <span className='font-mono font-medium'>
              {formatListCostUSD(log.list_cost_usd, locale)}
            </span>{' '}
            <span className='text-muted-foreground'>
              ({t('At list price')})
            </span>
          </>
        }
      />
    </div>
  )
}
