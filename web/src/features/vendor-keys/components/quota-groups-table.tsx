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
import { useTranslation } from 'react-i18next'

import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { formatCompactNumber, formatNumber } from '@/lib/format'

import { GROUP_STATE_CONFIG, QUOTA_GROUP_CLOUD_LABEL_KEYS } from '../constants'
import { formatUSD, formatUnixTime } from '../lib/format'
import {
  groupUsageNow,
  QUOTA_GROUP_ANY_REGION,
  QUOTA_GROUP_STATUS,
} from '../lib/quota-groups'
import type { QuotaGroupStat, VendorQuotaGroup } from '../types'

type QuotaGroupsTableProps = {
  groups: VendorQuotaGroup[]
  isLoading?: boolean
  onEdit: (group: VendorQuotaGroup) => void
  onDelete: (group: VendorQuotaGroup) => void
  onManageKeys: (group: VendorQuotaGroup) => void
}

/** One group_stats row: the model, its state and when a cooldown ends. */
function GroupStatLine(props: { stat: QuotaGroupStat }) {
  const { t } = useTranslation()
  const { stat } = props
  const config = GROUP_STATE_CONFIG[stat.state]
  const model = stat.model === '*' ? t('All models') : stat.model
  return (
    <div
      className='flex flex-wrap items-center gap-1 text-xs'
      data-group-stat={`${stat.model}|${stat.ep}`}
    >
      <span className='font-medium'>
        {model}
        {stat.ep === 'mantle' ? ' (mantle)' : ''}
      </span>
      <StatusBadge
        label={config ? t(config.labelKey) : stat.state || '-'}
        variant={config?.variant ?? 'neutral'}
        copyable={false}
        data-group-state={stat.state}
      />
      {stat.state_reason && (
        <span className='text-muted-foreground'>{stat.state_reason}</span>
      )}
      {stat.state === 'cooling' && stat.cooldown_until && (
        <span className='text-muted-foreground'>
          {t('Until {{time}}', { time: formatUnixTime(stat.cooldown_until) })}
        </span>
      )}
    </div>
  )
}

export function QuotaGroupsTable(props: QuotaGroupsTableProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const limitText = (value: number | undefined) =>
    value ? formatNumber(value, locale) : '∞'

  const columns: StaticDataTableColumn<VendorQuotaGroup>[] = [
    {
      id: 'name',
      header: t('Name'),
      cell: (group) => {
        const enabled = group.status !== QUOTA_GROUP_STATUS.DISABLED
        return (
          <div className='flex min-w-0 flex-col gap-1'>
            <div className='truncate font-medium'>{group.name}</div>
            <div className='text-muted-foreground truncate text-xs'>
              #{group.id}
              {group.account_label ? ` · ${group.account_label}` : ''}
            </div>
            <StatusBadge
              label={t(enabled ? 'Enabled' : 'Disabled')}
              variant={enabled ? 'success' : 'neutral'}
              copyable={false}
            />
          </div>
        )
      },
    },
    {
      id: 'shape',
      header: t('Cloud / Region'),
      cell: (group) => (
        <div className='min-w-0 text-xs leading-5'>
          <div>
            {t(
              QUOTA_GROUP_CLOUD_LABEL_KEYS[group.cloud_type] ?? group.cloud_type
            )}
            {group.aws_api_type ? ` · ${group.aws_api_type}` : ''}
          </div>
          <div className='text-muted-foreground'>
            {group.region === QUOTA_GROUP_ANY_REGION
              ? t('Any region')
              : group.region}
          </div>
        </div>
      ),
    },
    {
      id: 'declared',
      header: t('Declared limits'),
      cell: (group) => (
        <div className='text-xs leading-5 whitespace-nowrap'>
          <div>
            TPM {limitText(group.declared_tpm)}
            {group.declared_tpm_start
              ? ` (${t('start {{value}}', {
                  value: formatNumber(group.declared_tpm_start, locale),
                })})`
              : ''}
          </div>
          <div>RPM {limitText(group.declared_rpm)}</div>
          <div>
            {t('Tokens per day')} {limitText(group.declared_tpd)}
          </div>
          <div>
            {t('USD per day')}{' '}
            {group.daily_usd_limit
              ? formatUSD(group.daily_usd_limit, locale)
              : '∞'}
          </div>
        </div>
      ),
    },
    {
      id: 'limits',
      header: t('Per-model limits'),
      cell: (group) =>
        group.limits?.length ? (
          <div className='text-xs leading-5'>
            {group.limits.map((limit) => (
              <div key={limit.model} className='whitespace-nowrap'>
                <span className='font-medium'>{limit.model}</span>: TPM{' '}
                {limitText(limit.declared_tpm)} · RPM{' '}
                {limitText(limit.declared_rpm)}
              </div>
            ))}
          </div>
        ) : (
          <span className='text-muted-foreground'>-</span>
        ),
    },
    {
      id: 'keys',
      header: t('Keys'),
      cell: (group) => (
        <div className='text-xs leading-5'>
          <div>{formatNumber(group.key_count ?? 0, locale)}</div>
          {(group.key_declared_tpm_sum ?? 0) > 0 && (
            <div className='text-muted-foreground whitespace-nowrap'>
              {t('Key TPM sum {{value}}', {
                value: formatCompactNumber(
                  group.key_declared_tpm_sum ?? 0,
                  locale
                ),
              })}
            </div>
          )}
        </div>
      ),
    },
    {
      id: 'state',
      header: t('State'),
      cell: (group) =>
        group.stats?.length ? (
          <div className='flex flex-col gap-1'>
            {group.stats.map((stat) => (
              <GroupStatLine key={`${stat.model}|${stat.ep}`} stat={stat} />
            ))}
          </div>
        ) : (
          <span className='text-muted-foreground text-xs'>
            {t('No data yet')}
          </span>
        ),
    },
    {
      id: 'last_minute',
      header: t('Last minute'),
      cell: (group) => {
        const usage = groupUsageNow(group)
        return (
          <div className='text-xs leading-5 whitespace-nowrap'>
            <div>
              {t('{{value}} tokens', {
                value: formatCompactNumber(usage.lastMinTokens, locale),
              })}
            </div>
            <div className='text-muted-foreground'>
              {t('{{value}} requests', {
                value: formatNumber(usage.lastMinRequests, locale),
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
        const usage = groupUsageNow(group)
        return (
          <div className='text-xs leading-5 whitespace-nowrap'>
            <div>
              {t('{{value}} tokens', {
                value: formatCompactNumber(usage.dayTokens, locale),
              })}
            </div>
            <div className='text-muted-foreground'>
              {formatUSD(usage.dayUsd, locale)}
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
            aria-label={t('Manage keys of {{name}}', { name: group.name })}
            onClick={() => props.onManageKeys(group)}
          >
            <KeyRound className='size-4' />
          </Button>
          <Button
            variant='ghost'
            size='icon'
            className='size-8'
            aria-label={t('Edit {{name}}', { name: group.name })}
            onClick={() => props.onEdit(group)}
          >
            <Pencil className='size-4' />
          </Button>
          <Button
            variant='ghost'
            size='icon'
            className='text-destructive size-8'
            aria-label={t('Delete {{name}}', { name: group.name })}
            onClick={() => props.onDelete(group)}
          >
            <Trash2 className='size-4' />
          </Button>
        </div>
      ),
    },
  ]

  return (
    <StaticDataTable
      columns={columns}
      data={props.groups}
      getRowKey={(group) => group.id}
      emptyContent={
        props.isLoading
          ? t('Loading...')
          : t('No quota groups yet. Create one to share a quota across keys.')
      }
    />
  )
}
