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

import { StatusBadge } from '@/components/status-badge'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'

import {
  POOL_REASON_LABEL_KEYS,
  POOL_STATUS_CONFIG,
  poolStatusOf,
} from '../constants'
import { formatUnixTime } from '../lib/format'

type PoolStatusBadgeProps = {
  poolStatus: string
  poolReason: string
  coolingUntil: number | null
  /** The key is switched off (channels.status), so the gateway no longer picks it. */
  disabled?: boolean
}

/**
 * Pool status as the gateway reports it, with its reason on hover. A switched
 * off key shows Disabled: the gateway stops picking it within a sync interval,
 * but key_stats keeps the last state it wrote, which still reads Active.
 */
export function PoolStatusBadge(props: PoolStatusBadgeProps) {
  const { t } = useTranslation()
  const status = poolStatusOf(props.poolStatus)
  const config = POOL_STATUS_CONFIG[status]
  const disabled = props.disabled === true && status !== 'removed'
  const coolingUntil =
    !disabled && status === 'cooling' && props.coolingUntil
      ? formatUnixTime(props.coolingUntil)
      : ''
  const badge = disabled ? (
    <StatusBadge
      label={t('Disabled')}
      variant='grey'
      copyable={false}
      data-pool-status='disabled'
    />
  ) : (
    <StatusBadge
      label={t(config.labelKey)}
      variant={config.variant}
      copyable={false}
      data-pool-status={status}
    />
  )
  const reasonLabelKey = POOL_REASON_LABEL_KEYS[props.poolReason]
  const details = [
    disabled
      ? t('Gateway status: {{status}}', { status: t(config.labelKey) })
      : '',
    reasonLabelKey
      ? `${t(reasonLabelKey)} (${props.poolReason})`
      : props.poolReason,
    coolingUntil ? t('Cooling until {{time}}', { time: coolingUntil }) : '',
  ].filter(Boolean)

  return (
    <div className='flex flex-col gap-0.5'>
      {details.length > 0 ? (
        <Tooltip>
          <TooltipTrigger render={<span className='w-fit cursor-help' />}>
            {badge}
          </TooltipTrigger>
          <TooltipContent>
            {details.map((line) => (
              <p key={line}>{line}</p>
            ))}
          </TooltipContent>
        </Tooltip>
      ) : (
        badge
      )}
      {details.length > 0 && (
        <span className='sr-only'>{details.join('; ')}</span>
      )}
      {coolingUntil && (
        <span className='text-muted-foreground text-xs'>
          {t('Until {{time}}', { time: coolingUntil })}
        </span>
      )}
    </div>
  )
}
