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
import { Pencil, Trash2 } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Switch } from '@/components/ui/switch'
import { toIntlLocale } from '@/i18n/languages'
import { formatCompactNumber, formatNumber } from '@/lib/format'

import { CHANNEL_STATUS, channelTypeLabelKey, poolStatusOf } from '../constants'
import { formatUSD, formatUnixTime } from '../lib/format'
import type { VendorKey } from '../types'
import { PoolStatusBadge } from './pool-status-badge'

type VendorKeysTableProps = {
  keys: VendorKey[]
  selectedIds: Set<number>
  onSelectedIdsChange: (ids: Set<number>) => void
  onToggleStatus: (key: VendorKey, enabled: boolean) => void
  onEdit: (key: VendorKey) => void
  onRemove: (key: VendorKey) => void
  statusPendingIds?: Set<number>
  isLoading?: boolean
}

/** A removed key is gone from the pool: it can be neither edited nor toggled. */
function isRemovedKey(key: VendorKey): boolean {
  return poolStatusOf(key.pool_status) === 'removed'
}

export function VendorKeysTable(props: VendorKeysTableProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const selectable = props.keys.filter((key) => !isRemovedKey(key))
  const allSelected =
    selectable.length > 0 &&
    selectable.every((key) => props.selectedIds.has(key.id))

  const columns = useMemo<StaticDataTableColumn<VendorKey>[]>(() => {
    const toggleOne = (id: number, checked: boolean) => {
      const next = new Set(props.selectedIds)
      if (checked) next.add(id)
      else next.delete(id)
      props.onSelectedIdsChange(next)
    }
    return [
      {
        id: 'select',
        className: 'w-8',
        header: (
          <Checkbox
            aria-label={t('Select all')}
            checked={allSelected}
            disabled={selectable.length === 0}
            onCheckedChange={(checked) =>
              props.onSelectedIdsChange(
                checked ? new Set(selectable.map((key) => key.id)) : new Set()
              )
            }
          />
        ),
        cell: (key) => (
          <Checkbox
            aria-label={t('Select {{name}}', { name: key.name || key.id })}
            checked={props.selectedIds.has(key.id)}
            disabled={isRemovedKey(key)}
            onCheckedChange={(checked) => toggleOne(key.id, checked === true)}
          />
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
          <Switch
            aria-label={t('Enable {{name}}', { name: key.name || key.id })}
            checked={key.status === CHANNEL_STATUS.ENABLED}
            disabled={isRemovedKey(key) || props.statusPendingIds?.has(key.id)}
            onCheckedChange={(checked) => props.onToggleStatus(key, checked)}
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
          />
        ),
      },
      {
        id: 'quota_group',
        header: t('Quota Group'),
        cell: (key) => <span>{key.quota_group_name || '-'}</span>,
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
          <div className='flex items-center gap-1'>
            <Button
              variant='ghost'
              size='icon'
              className='size-8'
              aria-label={t('Edit {{name}}', { name: key.name || key.id })}
              disabled={isRemovedKey(key)}
              onClick={() => props.onEdit(key)}
            >
              <Pencil className='size-4' />
            </Button>
            <Button
              variant='ghost'
              size='icon'
              className='text-destructive size-8'
              aria-label={t('Remove {{name}}', { name: key.name || key.id })}
              disabled={isRemovedKey(key)}
              onClick={() => props.onRemove(key)}
            >
              <Trash2 className='size-4' />
            </Button>
          </div>
        ),
      },
    ]
  }, [props, t, locale, allSelected, selectable])

  return (
    <StaticDataTable
      columns={columns}
      data={props.keys}
      getRowKey={(key) => key.id}
      emptyContent={
        props.isLoading
          ? t('Loading...')
          : t('No keys yet. Add your first key.')
      }
    />
  )
}
