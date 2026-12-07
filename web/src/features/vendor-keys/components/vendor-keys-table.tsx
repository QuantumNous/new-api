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
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Switch } from '@/components/ui/switch'
import { toIntlLocale } from '@/i18n/languages'
import { formatCompactNumber, formatNumber } from '@/lib/format'

import { CHANNEL_STATUS, channelTypeLabelKey, poolStatusOf } from '../constants'
import { formatUSD, formatUnixTime } from '../lib/format'
import type { VendorKey } from '../types'
import { EgressHost } from './egress-host'
import { KeyLastError, KeyModelBlocks } from './key-error-details'
import { PoolStatusBadge } from './pool-status-badge'

type EditableTableProps = {
  readOnly?: false
  selectedIds: Set<number>
  onSelectedIdsChange: (ids: Set<number>) => void
  onToggleStatus: (key: VendorKey, enabled: boolean) => void
  onEdit: (key: VendorKey) => void
  onRemove: (key: VendorKey) => void
  statusPendingIds?: Set<number>
}

/** View only: no selection, no enable switch, no edit or remove. */
type ReadOnlyTableProps = {
  readOnly: true
}

type VendorKeysTableProps<K extends VendorKey> = {
  keys: K[]
  isLoading?: boolean
  /** Shown right after the selection column, e.g. the supplier. */
  leadingColumns?: StaticDataTableColumn<K>[]
  emptyText?: string
} & (EditableTableProps | ReadOnlyTableProps)

/** Columns that change a key; a read-only table leaves them out. */
const EDITING_COLUMN_IDS = new Set(['select', 'actions'])

const NO_SELECTION = new Set<number>()

function noop() {}

const READ_ONLY_HANDLERS: EditableTableProps = {
  selectedIds: NO_SELECTION,
  onSelectedIdsChange: noop,
  onToggleStatus: noop,
  onEdit: noop,
  onRemove: noop,
}

/** A removed key is gone from the pool: it can be neither edited nor toggled. */
function isRemovedKey(key: VendorKey): boolean {
  return poolStatusOf(key.pool_status) === 'removed'
}

export function VendorKeysTable<K extends VendorKey>(
  props: VendorKeysTableProps<K>
) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const readOnly = props.readOnly === true
  // The editing cells are dropped below when read only; these keep them typed.
  const handlers: EditableTableProps = props.readOnly
    ? READ_ONLY_HANDLERS
    : props
  const selectable = props.keys.filter((key) => !isRemovedKey(key))
  const allSelected =
    selectable.length > 0 &&
    selectable.every((key) => handlers.selectedIds.has(key.id))

  const columns = useMemo<StaticDataTableColumn<K>[]>(() => {
    const toggleOne = (id: number, checked: boolean) => {
      const next = new Set(handlers.selectedIds)
      if (checked) next.add(id)
      else next.delete(id)
      handlers.onSelectedIdsChange(next)
    }
    const all: StaticDataTableColumn<K>[] = [
      {
        id: 'select',
        className: 'w-8',
        header: (
          <Checkbox
            aria-label={t('Select all')}
            checked={allSelected}
            disabled={selectable.length === 0}
            onCheckedChange={(checked) =>
              handlers.onSelectedIdsChange(
                checked ? new Set(selectable.map((key) => key.id)) : new Set()
              )
            }
          />
        ),
        cell: (key) => (
          <Checkbox
            aria-label={t('Select {{name}}', { name: key.name || key.id })}
            checked={handlers.selectedIds.has(key.id)}
            disabled={isRemovedKey(key)}
            onCheckedChange={(checked) => toggleOne(key.id, checked === true)}
          />
        ),
      },
      ...(props.leadingColumns ?? []),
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
        cell: (key) =>
          readOnly ? (
            <StatusBadge
              label={t(
                key.status === CHANNEL_STATUS.ENABLED ? 'Enabled' : 'Disabled'
              )}
              variant={
                key.status === CHANNEL_STATUS.ENABLED ? 'success' : 'neutral'
              }
              copyable={false}
            />
          ) : (
            <Switch
              aria-label={t('Enable {{name}}', { name: key.name || key.id })}
              checked={key.status === CHANNEL_STATUS.ENABLED}
              disabled={
                isRemovedKey(key) || handlers.statusPendingIds?.has(key.id)
              }
              onCheckedChange={(checked) =>
                handlers.onToggleStatus(key, checked)
              }
            />
          ),
      },
      {
        id: 'pool_status',
        header: t('Pool Status'),
        cell: (key) => (
          <div className='flex flex-col gap-1'>
            <PoolStatusBadge
              poolStatus={key.pool_status}
              poolReason={key.pool_reason}
              coolingUntil={key.cooling_until}
              disabled={key.status !== CHANNEL_STATUS.ENABLED}
              stateDetail={key.state_detail}
            />
            <KeyModelBlocks blocks={key.model_blocks} />
          </div>
        ),
      },
      {
        id: 'last_error',
        header: t('Last error'),
        cell: (key) => <KeyLastError keyItem={key} />,
      },
      {
        id: 'quota_group',
        header: t('Quota Group'),
        cell: (key) => <span>{key.quota_group_name || '-'}</span>,
      },
      {
        id: 'egress',
        header: t('Egress'),
        cell: (key) => <EgressHost vendorKey={key} />,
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
              onClick={() => handlers.onEdit(key)}
            >
              <Pencil className='size-4' />
            </Button>
            <Button
              variant='ghost'
              size='icon'
              className='text-destructive size-8'
              aria-label={t('Remove {{name}}', { name: key.name || key.id })}
              disabled={isRemovedKey(key)}
              onClick={() => handlers.onRemove(key)}
            >
              <Trash2 className='size-4' />
            </Button>
          </div>
        ),
      },
    ]
    return readOnly
      ? all.filter((column) => !EDITING_COLUMN_IDS.has(column.id))
      : all
  }, [props, handlers, readOnly, t, locale, allSelected, selectable])

  return (
    <StaticDataTable
      columns={columns}
      data={props.keys}
      getRowKey={(key) => key.id}
      emptyContent={
        props.isLoading
          ? t('Loading...')
          : (props.emptyText ?? t('No keys yet. Add your first key.'))
      }
    />
  )
}
