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
import { Gauge } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { PoolStatusBadge } from '@/features/vendor-keys/components/pool-status-badge'
import {
  CHANNEL_STATUS,
  channelTypeLabelKey,
  poolStatusOf,
} from '@/features/vendor-keys/constants'
import { formatUnixTime, formatUSD } from '@/features/vendor-keys/lib/format'
import { toIntlLocale } from '@/i18n/languages'
import { formatCompactNumber, formatNumber } from '@/lib/format'

import { supplierLabel } from '../lib/supplier-label'
import type { SupplierKey } from '../types'

type SupplierKeysTableProps = {
  keys: SupplierKey[]
  isLoading?: boolean
  onEditLimits: (key: SupplierKey) => void
}

/**
 * Every supplier's keys with what the gateway reports of them. Limits, quota
 * group and the egress proxy of an internal key are what an admin changes
 * here; enabling and removing keys stay on the Channels page and with the
 * vendor.
 */
export function SupplierKeysTable(props: SupplierKeysTableProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const { onEditLimits } = props

  const columns = useMemo<StaticDataTableColumn<SupplierKey>[]>(
    () => [
      {
        id: 'supplier',
        header: t('Supplier'),
        cell: (key) => (
          <div className='min-w-0'>
            <div className='truncate'>
              {supplierLabel(key.supplier_code, key.supplier_name)}
            </div>
            <div className='text-muted-foreground truncate text-xs'>
              #{key.supplier_id}
            </div>
          </div>
        ),
      },
      {
        id: 'name',
        header: t('Name'),
        cell: (key) => (
          <div className='min-w-0'>
            <div className='truncate font-medium'>{key.name || '-'}</div>
            <div className='text-muted-foreground truncate text-xs'>
              #{key.id}
              {key.remark ? ` · ${key.remark}` : ''}
            </div>
          </div>
        ),
      },
      {
        id: 'type',
        header: t('Type / Cloud'),
        cell: (key) => (
          <div className='min-w-0'>
            <div className='truncate'>{t(channelTypeLabelKey(key.type))}</div>
            <div className='text-muted-foreground truncate text-xs'>
              {key.cloud_type}
              {key.aws_api_type ? ` · ${key.aws_api_type}` : ''}
            </div>
          </div>
        ),
      },
      {
        id: 'region',
        header: t('Region'),
        cell: (key) => <span>{key.pool_region || '-'}</span>,
      },
      {
        id: 'status',
        header: t('Enabled'),
        cell: (key) => (
          <StatusBadge
            label={t(
              key.status === CHANNEL_STATUS.ENABLED ? 'Enabled' : 'Disabled'
            )}
            variant={
              key.status === CHANNEL_STATUS.ENABLED ? 'success' : 'neutral'
            }
            copyable={false}
          />
        ),
      },
      {
        id: 'pool_status',
        header: t('Pool Status'),
        cell: (key) => (
          <PoolStatusBadge
            poolStatus={key.pool_status}
            poolReason={key.pool_reason}
            coolingUntil={key.cooling_until}
            disabled={key.status !== CHANNEL_STATUS.ENABLED}
          />
        ),
      },
      {
        id: 'egress',
        header: t('Egress'),
        cell: (key) => {
          if (key.egress_host) {
            return <span className='font-mono text-xs'>{key.egress_host}</span>
          }
          // Only a key of an internal supplier needs one.
          if (!key.supplier_is_internal) return <span>-</span>
          return (
            <StatusBadge
              label={t(
                key.has_egress ? 'Egress proxy unreadable' : 'No egress proxy'
              )}
              variant='warning'
              copyable={false}
            />
          )
        },
      },
      {
        id: 'quota_group',
        header: t('Quota Group'),
        cell: (key) => <span>{key.quota_group_name || '-'}</span>,
      },
      {
        id: 'limits',
        header: t('Limits'),
        cell: (key) => (
          <div className='text-xs leading-5' data-testid={`limits-${key.id}`}>
            <div>
              TPM {key.tpm_limit ? formatNumber(key.tpm_limit, locale) : '∞'}
              {key.tpm_start
                ? ` · ${t('Starting TPM')} ${formatNumber(key.tpm_start, locale)}`
                : ''}
            </div>
            <div className='text-muted-foreground'>
              RPM {key.rpm_limit ? formatNumber(key.rpm_limit, locale) : '∞'}
              {' · '}
              {key.daily_usd_limit
                ? t('{{amount}} a day', {
                    amount: formatUSD(key.daily_usd_limit, locale),
                  })
                : t('No daily USD limit')}
            </div>
          </div>
        ),
      },
      {
        id: 'last_minute',
        header: t('TPM / RPM (last minute)'),
        cell: (key) => (
          <div className='text-xs leading-5'>
            <div>
              {formatCompactNumber(key.tpm_used_last_minute, locale)}
              {' / '}
              {key.effective_tpm || key.tpm_limit
                ? formatCompactNumber(
                    key.effective_tpm || key.tpm_limit,
                    locale
                  )
                : '∞'}{' '}
              TPM
            </div>
            <div className='text-muted-foreground'>
              {formatNumber(key.rpm_used_last_minute, locale)} RPM
            </div>
          </div>
        ),
      },
      {
        id: 'requests',
        header: t('Requests'),
        cell: (key) => (
          <div className='text-xs leading-5'>
            <div>{formatNumber(key.requests_total, locale)}</div>
            {key.errors_total + key.rate_limited_total > 0 && (
              <div className='text-muted-foreground'>
                {t('{{errors}} errors · {{limited}} rate limited', {
                  errors: formatNumber(key.errors_total, locale),
                  limited: formatNumber(key.rate_limited_total, locale),
                })}
              </div>
            )}
          </div>
        ),
      },
      {
        id: 'tokens',
        header: t('Tokens (in / out)'),
        cell: (key) => (
          <span className='text-xs'>
            {formatCompactNumber(key.input_tokens_total, locale)} /{' '}
            {formatCompactNumber(key.output_tokens_total, locale)}
          </span>
        ),
      },
      {
        id: 'usd',
        header: t('Total USD'),
        cell: (key) => <span>{formatUSD(key.usd_total, locale)}</span>,
      },
      {
        id: 'last_used',
        header: t('Last Used'),
        cell: (key) => (
          <span className='text-xs'>{formatUnixTime(key.last_used_at)}</span>
        ),
      },
      {
        id: 'actions',
        header: t('Actions'),
        cell: (key) => (
          <Button
            variant='outline'
            size='sm'
            aria-label={t('Edit limits of {{name}}', {
              name: key.name || key.id,
            })}
            // A removed key is gone from the pool; the backend refuses edits.
            disabled={poolStatusOf(key.pool_status) === 'removed'}
            onClick={() => onEditLimits(key)}
          >
            <Gauge className='size-4' />
            {t('Edit limits')}
          </Button>
        ),
      },
    ],
    [t, locale, onEditLimits]
  )

  return (
    <StaticDataTable
      columns={columns}
      data={props.keys}
      getRowKey={(key) => key.id}
      emptyContent={props.isLoading ? t('Loading...') : t('No keys found')}
    />
  )
}
