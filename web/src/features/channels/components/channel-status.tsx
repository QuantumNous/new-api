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
import { Info } from 'lucide-react'
import { useContext, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { toIntlLocale } from '@/i18n/languages'
import { formatTimestampToDate } from '@/lib/format'
import { translateServerText } from '@/lib/server-error-message'

import { CHANNEL_STATUS } from '../constants'
import { getChannelStatusBadge, getMultiKeyAvailability } from '../lib'
import type { Channel } from '../types'
import { ChannelRowActionsLayoutContext } from './channel-row-actions-context'

export function ChannelStatusCell(props: { channel: Channel }) {
  const { t, i18n } = useTranslation()
  const card = useContext(ChannelRowActionsLayoutContext) === 'card'
  const channel = props.channel
  const config = getChannelStatusBadge(channel.status)
  const label = t(config.label)
  let details: ReactNode
  if (channel.status === CHANNEL_STATUS.AUTO_DISABLED && channel.other_info) {
    try {
      const info = JSON.parse(channel.other_info)
      if (info?.status_reason || info?.status_time) {
        details = (
          <div className='space-y-1 text-xs'>
            {info.status_reason && (
              <div className='wrap-anywhere'>
                {t('Reason:')} {translateServerText(t, info.status_reason)}
              </div>
            )}
            {info.status_time && (
              <div>
                {t('Time:')} {formatTimestampToDate(info.status_time)}
              </div>
            )}
          </div>
        )
      }
    } catch {
      // Legacy channels may not have JSON metadata.
    }
  }
  if (card) {
    const badge = (
      <StatusBadge
        variant={
          channel.status === CHANNEL_STATUS.MANUAL_DISABLED
            ? 'neutral'
            : config.variant
        }
        size='sm'
        copyable={false}
        showDot
        className='h-6 gap-1.5 bg-current/10 px-2 text-xs'
      >
        <span className='truncate'>{label}</span>
        {details && <Info className='size-3' aria-hidden />}
      </StatusBadge>
    )
    if (!details) return badge
    return (
      <Popover>
        <PopoverTrigger
          openOnHover
          delay={100}
          render={
            <Button
              variant='ghost'
              size='sm'
              className='h-auto max-w-full rounded-sm p-0'
            />
          }
        >
          {badge}
        </PopoverTrigger>
        <PopoverContent
          align='end'
          className='max-h-64 max-w-[calc(100vw-2rem)] overflow-y-auto'
        >
          {details}
        </PopoverContent>
      </Popover>
    )
  }
  const availability = getMultiKeyAvailability(
    channel,
    toIntlLocale(i18n.resolvedLanguage || i18n.language)
  )
  const badge = (
    <StatusBadge
      label={availability ? `${label} (${availability})` : label}
      variant={config.variant}
      size='sm'
      copyable={false}
    />
  )
  if (!details) return badge
  return (
    <TooltipProvider delay={100}>
      <Tooltip>
        <TooltipTrigger render={<span />}>{badge}</TooltipTrigger>
        <TooltipContent side='top' className='max-w-xs'>
          {details}
        </TooltipContent>
      </Tooltip>
    </TooltipProvider>
  )
}
