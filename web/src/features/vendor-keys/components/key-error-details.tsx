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
import dayjs from 'dayjs'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  Popover,
  PopoverContent,
  PopoverTitle,
  PopoverTrigger,
} from '@/components/ui/popover'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { DetailRow } from '@/features/usage-logs/components/dialogs/log-detail-layout'

import { formatUnixTime } from '../lib/format'
import { errorSourceLabelKey } from '../lib/upstream-error'
import type { KeyModelBlock, VendorKey } from '../types'
import { UpstreamErrorText } from './upstream-error-text'

/** The label of an error source; one we do not know is shown as written. */
export function ErrorSourceLabel(props: { source: string }) {
  const { t } = useTranslation()
  const key = errorSourceLabelKey(props.source)
  return key ? t(key) : props.source
}

/**
 * The latest failure of a key (key_stats.last_error_*): its time, source and
 * status in the cell, everything with the upstream's words in a popover.
 */
export function KeyLastError(props: { keyItem: VendorKey }) {
  const { t } = useTranslation()
  const key = props.keyItem
  const message = key.last_error_message ?? ''
  const requestId = key.last_error_request_id ?? ''
  const source = key.last_error_source ?? ''
  const status = key.last_error_status ?? 0
  if (!key.last_error_at && !message) {
    return <span className='text-muted-foreground'>-</span>
  }
  const dash = <span className='text-muted-foreground/60'>-</span>
  return (
    <Popover>
      <PopoverTrigger
        render={
          <Button
            variant='ghost'
            size='sm'
            className='h-auto min-w-0 flex-col items-start gap-0 px-1 py-0.5 text-left text-xs font-normal'
            aria-label={t('Last error of {{name}}', {
              name: key.name || key.id,
            })}
          />
        }
      >
        <span className='underline decoration-dotted underline-offset-2'>
          {formatUnixTime(key.last_error_at)}
        </span>
        <span className='text-muted-foreground'>
          {source && <ErrorSourceLabel source={source} />}
          {source && status ? ' · ' : ''}
          {status ? status : ''}
        </span>
      </PopoverTrigger>
      <PopoverContent
        role='dialog'
        className='w-[min(36rem,calc(100vw-2rem))] gap-2'
        collisionPadding={16}
      >
        <PopoverTitle>{t('Last error')}</PopoverTitle>
        <div className='grid gap-1.5'>
          <DetailRow
            label={t('Time')}
            mono
            value={formatUnixTime(key.last_error_at)}
          />
          <DetailRow
            label={t('Error source')}
            value={source ? <ErrorSourceLabel source={source} /> : dash}
          />
          <DetailRow label={t('Upstream status')} mono value={status || dash} />
          <DetailRow
            label={t('Upstream request ID')}
            mono
            value={
              requestId ? (
                <span className='inline-flex items-center gap-1'>
                  {requestId}
                  <CopyButton
                    value={requestId}
                    className='size-5'
                    iconClassName='size-3'
                    aria-label={t('Copy upstream request ID')}
                  />
                </span>
              ) : (
                dash
              )
            }
          />
          <DetailRow
            label={t('Error message')}
            value={message ? <UpstreamErrorText message={message} /> : dash}
          />
        </div>
      </PopoverContent>
    </Popover>
  )
}

/**
 * Models the gateway paused on a key (key_stats.model_blocks, only the ones
 * still in force), as "<model> paused until <local time>" with the upstream's
 * words on hover.
 */
export function KeyModelBlocks(props: { blocks?: KeyModelBlock[] }) {
  const { t } = useTranslation()
  const blocks = props.blocks ?? []
  if (blocks.length === 0) return null
  return (
    <div className='flex flex-wrap gap-1' data-testid='key-model-blocks'>
      {blocks.map((block) => {
        const label = t('{{model}} paused until {{time}}', {
          model: block.model,
          time: dayjs.unix(block.until).format('MM-DD HH:mm'),
        })
        return (
          <Tooltip key={block.model}>
            <TooltipTrigger render={<span className='w-fit cursor-help' />}>
              <StatusBadge
                label={label}
                variant='purple'
                size='sm'
                copyable={false}
                showDot={false}
              />
            </TooltipTrigger>
            <TooltipContent className='max-w-md'>
              <p className='font-mono text-xs break-all whitespace-pre-wrap'>
                {block.message || block.reason}
              </p>
            </TooltipContent>
          </Tooltip>
        )
      })}
    </div>
  )
}
