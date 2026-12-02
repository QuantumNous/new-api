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
import { KeyRound, Pencil, Trash2 } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { StatusBadge, type StatusVariant } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { formatUnixTime, formatUSD } from '@/features/vendor-keys/lib/format'
import { toIntlLocale } from '@/i18n/languages'
import { formatCompactNumber, formatNumber } from '@/lib/format'

import { QUOTA_GROUP_STATUS } from '../constants'
import { supplierLabel } from '../lib/supplier-label'
import type { QuotaGroup, QuotaGroupStat, Supplier } from '../types'

/** group_stats.state: active / cooling / disabled. */
const STATE_VARIANTS: Record<string, StatusVariant> = {
  active: 'success',
  cooling: 'warning',
  disabled: 'neutral',
}

const STATE_LABEL_KEYS: Record<string, string> = {
  active: 'Active',
  cooling: 'Cooling',
  disabled: 'Disabled',
}

/** The model "*" rows are the whole group, one per endpoint. */
function wholeGroupStats(stats: QuotaGroupStat[]): QuotaGroupStat[] {
  return stats.filter((stat) => stat.model === '*')
}

function sumOf(
  stats: QuotaGroupStat[],
  field: keyof Pick<
    QuotaGroupStat,
    | 'last_min_tokens'
    | 'last_min_requests'
    | 'last_min_rate_limited'
    | 'last_min_errors'
    | 'day_tokens'
    | 'day_usd'
  >
): number {
  return stats.reduce((sum, stat) => sum + (stat[field] || 0), 0)
}

type QuotaGroupsTableProps = {
  groups: QuotaGroup[]
  suppliers: Supplier[]
  /** Without a supplier filter every group shows its supplier. */
  showSupplier: boolean
  isLoading?: boolean
  onEdit: (group: QuotaGroup) => void
  onManageKeys: (group: QuotaGroup) => void
  onDelete: (group: QuotaGroup) => void
}

export function QuotaGroupsTable(props: QuotaGroupsTableProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const { onEdit, onManageKeys, onDelete, suppliers, showSupplier } = props

  const columns = useMemo<StaticDataTableColumn<QuotaGroup>[]>(() => {
    const limitText = (value: number) =>
      value ? formatNumber(value, locale) : '∞'
    const all: StaticDataTableColumn<QuotaGroup>[] = [
      {
        id: 'name',
        header: t('Name'),
        cell: (group) => (
          <div className='min-w-0'>
            <div className='truncate font-medium'>{group.name}</div>
            <div className='text-muted-foreground flex items-center gap-1 text-xs'>
              #{group.id}
              <StatusBadge
                label={t(
                  group.status === QUOTA_GROUP_STATUS.DISABLED
                    ? 'Disabled'
                    : 'Enabled'
                )}
                variant={
                  group.status === QUOTA_GROUP_STATUS.DISABLED
                    ? 'neutral'
                    : 'success'
                }
                copyable={false}
              />
            </div>
          </div>
        ),
      },
      {
        id: 'supplier',
        header: t('Supplier'),
        cell: (group) => {
          const supplier = suppliers.find((s) => s.id === group.supplier_id)
          return (
            <div className='min-w-0'>
              <div className='truncate'>
                {supplier ? supplierLabel(supplier.code, supplier.name) : '-'}
              </div>
              <div className='text-muted-foreground truncate text-xs'>
                #{group.supplier_id}
              </div>
            </div>
          )
        },
      },
      {
        id: 'shape',
        header: t('Cloud / Region / API'),
        cell: (group) => (
          <span className='text-xs'>
            {[group.cloud_type, group.region, group.aws_api_type]
              .filter(Boolean)
              .join(' · ')}
          </span>
        ),
      },
      {
        id: 'account_label',
        header: t('Account label'),
        cell: (group) => <span>{group.account_label || '-'}</span>,
      },
      {
        id: 'declared',
        header: t('Declared limits'),
        cell: (group) => (
          <div
            className='text-xs leading-5'
            data-testid={`declared-${group.id}`}
          >
            <div>
              TPM {limitText(group.declared_tpm)}
              {group.declared_tpm_start
                ? ` · ${t('Starting TPM')} ${formatNumber(group.declared_tpm_start, locale)}`
                : ''}
            </div>
            <div>RPM {limitText(group.declared_rpm)}</div>
            <div className='text-muted-foreground'>
              {t('Tokens a day')} {limitText(group.declared_tpd)}
              {' · '}
              {group.daily_usd_limit
                ? t('{{amount}} a day', {
                    amount: formatUSD(group.daily_usd_limit, locale),
                  })
                : t('No daily USD limit')}
            </div>
          </div>
        ),
      },
      {
        id: 'model_limits',
        header: t('Per-model limits'),
        cell: (group) =>
          group.limits.length === 0 ? (
            <span className='text-muted-foreground'>-</span>
          ) : (
            <div className='text-xs leading-5'>
              {group.limits.map((limit) => (
                <div key={limit.model}>
                  {limit.model}: TPM {limitText(limit.declared_tpm)} · RPM{' '}
                  {limitText(limit.declared_rpm)}
                </div>
              ))}
            </div>
          ),
      },
      {
        id: 'key_count',
        header: t('Keys'),
        cell: (group) => (
          <span data-testid={`key-count-${group.id}`}>
            {formatNumber(group.key_count, locale)}
          </span>
        ),
      },
      {
        id: 'state',
        header: t('Gateway state'),
        cell: (group) =>
          group.stats.length === 0 ? (
            <span className='text-muted-foreground text-xs'>
              {t('No stats yet')}
            </span>
          ) : (
            <div className='flex flex-col gap-1 text-xs'>
              {group.stats.map((stat) => (
                <div
                  key={`${stat.model}/${stat.ep}`}
                  data-group-state={stat.state}
                >
                  <StatusBadge
                    label={`${stat.model === '*' ? t('All models') : stat.model} · ${t(
                      STATE_LABEL_KEYS[stat.state] ?? stat.state
                    )}`}
                    variant={STATE_VARIANTS[stat.state] ?? 'neutral'}
                    copyable={false}
                  />
                  {stat.cooldown_until ? (
                    <div className='text-muted-foreground'>
                      {t('Cooling until {{time}}', {
                        time: formatUnixTime(stat.cooldown_until),
                      })}
                    </div>
                  ) : null}
                </div>
              ))}
            </div>
          ),
      },
      {
        id: 'last_minute',
        header: t('Last minute'),
        cell: (group) => {
          const whole = wholeGroupStats(group.stats)
          if (whole.length === 0) return <span>-</span>
          return (
            <div className='text-xs leading-5'>
              <div>
                {formatCompactNumber(sumOf(whole, 'last_min_tokens'), locale)}{' '}
                {t('tokens')}
              </div>
              <div className='text-muted-foreground'>
                {t('{{requests}} requests · {{limited}} rate limited', {
                  requests: formatNumber(
                    sumOf(whole, 'last_min_requests'),
                    locale
                  ),
                  limited: formatNumber(
                    sumOf(whole, 'last_min_rate_limited'),
                    locale
                  ),
                })}
              </div>
            </div>
          )
        },
      },
      {
        id: 'today',
        header: t('Today'),
        cell: (group) => {
          const whole = wholeGroupStats(group.stats)
          if (whole.length === 0) return <span>-</span>
          return (
            <div className='text-xs leading-5'>
              <div>
                {formatCompactNumber(sumOf(whole, 'day_tokens'), locale)}{' '}
                {t('tokens')}
              </div>
              <div className='text-muted-foreground'>
                {formatUSD(sumOf(whole, 'day_usd'), locale)}
              </div>
            </div>
          )
        },
      },
      {
        id: 'actions',
        header: t('Actions'),
        cell: (group) => (
          <div className='flex items-center gap-1'>
            <Button
              variant='ghost'
              size='icon'
              className='size-8'
              aria-label={t('Edit quota group {{name}}', { name: group.name })}
              onClick={() => onEdit(group)}
            >
              <Pencil className='size-4' />
            </Button>
            <Button
              variant='ghost'
              size='icon'
              className='size-8'
              aria-label={t('Manage keys of {{name}}', { name: group.name })}
              onClick={() => onManageKeys(group)}
            >
              <KeyRound className='size-4' />
            </Button>
            <Button
              variant='ghost'
              size='icon'
              className='text-destructive size-8'
              aria-label={t('Delete quota group {{name}}', {
                name: group.name,
              })}
              onClick={() => onDelete(group)}
            >
              <Trash2 className='size-4' />
            </Button>
          </div>
        ),
      },
    ]
    return showSupplier ? all : all.filter((column) => column.id !== 'supplier')
  }, [t, locale, suppliers, showSupplier, onEdit, onManageKeys, onDelete])

  return (
    <StaticDataTable
      columns={columns}
      data={props.groups}
      getRowKey={(group) => group.id}
      emptyContent={
        props.isLoading ? t('Loading...') : t('No quota groups found')
      }
    />
  )
}
