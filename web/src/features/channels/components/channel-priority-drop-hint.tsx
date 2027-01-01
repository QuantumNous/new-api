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
import { ArrowDownToLine, Layers } from 'lucide-react'
import { useSyncExternalStore } from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import type { PriorityFeedback } from '../hooks/use-channel-priority-drag'
import type { useChannelPriorityOrder } from '../hooks/use-channel-priority-order'
import type { Channel } from '../types'

export function ChannelPriorityDropHint(props: {
  feedback: PriorityFeedback | null
  order: ReturnType<typeof useChannelPriorityOrder>
  channels: Channel[]
  desc: boolean
}) {
  const { t, i18n } = useTranslation()
  const hover = useSyncExternalStore(
    props.order.previewStore.subscribe,
    props.order.previewStore.getSnapshot
  )
  if (!props.feedback) return null
  const { id, name, card, container } = props.feedback
  const { drop, preview } = hover
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const joining = drop?.position === 'same'
  const sourcePriority =
    props.channels.find((item) => item.id === id)?.priority ?? 0
  const targetPriority =
    props.channels.find((item) => item.id === drop?.target_id)?.priority ?? 0
  const priority =
    preview?.items.find((item) => item.id === id)?.priority ??
    (joining ? targetPriority : sourcePriority)
  let action = t('Release to insert a new priority tier')
  if (joining) {
    action = t('Release to join priority {{priority}}', {
      priority: formatNumber(priority, locale),
    })
  } else if (
    card &&
    drop &&
    props.channels.some(
      (channel) =>
        channel.id !== drop.id &&
        channel.id !== drop.target_id &&
        (channel.priority ?? 0) === targetPriority
    )
  ) {
    const values = { priority: formatNumber(targetPriority, locale) }
    action =
      (drop.position === 'before') === props.desc
        ? t('Insert before all channels with priority {{priority}}', values)
        : t('Insert after all channels with priority {{priority}}', values)
  }
  let detail = t('Use the same priority as the highlighted channels')
  if (!joining) {
    detail = preview
      ? t('New priority: {{priority}}', {
          priority: formatNumber(priority, locale),
        })
      : t('Calculating priority...')
  }
  return createPortal(
    <>
      <div
        className={cn(
          'flex min-w-0 items-center gap-2 px-3 pt-3 text-sm',
          card && 'pt-2',
          !drop && 'pb-2'
        )}
      >
        <span className='min-w-0 flex-1 truncate font-medium'>{name}</span>
        <span
          data-column-id='priority'
          className={cn(
            'text-muted-foreground shrink-0 text-xs',
            card ? 'tabular-nums' : 'font-mono'
          )}
        >
          {card && joining && <>{formatNumber(sourcePriority, locale)} → </>}
          <span data-slot='numeric-spinner-value'>
            {card && drop && !joining ? detail : formatNumber(priority, locale)}
          </span>
        </span>
      </div>
      {drop && (
        <div
          data-priority-hint
          className={cn('text-popover-foreground p-3', card && 'pt-1.5 pb-2')}
        >
          <Badge
            variant={joining ? 'default' : 'warning'}
            className={cn(
              'h-auto min-h-7 w-full justify-start gap-2 rounded-lg px-2.5 py-1.5 text-sm leading-snug whitespace-normal',
              card && 'py-1 text-xs'
            )}
          >
            {joining ? (
              <Layers aria-hidden className='shrink-0' />
            ) : (
              <ArrowDownToLine aria-hidden className='shrink-0' />
            )}
            <span>{action}</span>
          </Badge>
          {!card && (
            <p className='text-muted-foreground mt-2 text-xs leading-relaxed'>
              {detail}
            </p>
          )}
        </div>
      )}
    </>,
    container
  )
}
