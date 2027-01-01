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
import type { Row } from '@tanstack/react-table'
import { ChevronDown, ChevronRight, Clock3, Tag } from 'lucide-react'
import { memo } from 'react'
import { useTranslation } from 'react-i18next'

import { renderCellContent } from '@/components/data-table'
import { TruncatedText } from '@/components/truncated-text'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { CHANNEL_TYPE_TASK_PLUGIN } from '../constants'
import {
  isChannelEnabled,
  isTagAggregateRow,
  parseChannelSettings,
} from '../lib'
import type { Channel } from '../types'
import { ChannelRowActionsLayoutContext } from './channel-row-actions-context'
import { ChannelTypeLogo, TaskPluginChannelBadge } from './channel-type-badge'
import { useChannels } from './channels-provider'

type ChannelCardProps = {
  row: Row<Channel>
  isSelected: boolean
  isExpanded: boolean
  reorderEnabled: boolean
}

// Selection and expansion are captured by the grid. Both can change while
// TanStack keeps the row itself stable.
export const ChannelCard = memo(function ChannelCard(props: ChannelCardProps) {
  const { t, i18n } = useTranslation()
  const { sensitiveVisible, batchMode } = useChannels()
  const row = props.row
  const channel = row.original
  // Card fields are independent of the user's table column visibility.
  const cells = new Map(row.getAllCells().map((cell) => [cell.column.id, cell]))
  const render = (id: string) => {
    const cell = cells.get(id)
    return cell ? renderCellContent(cell) : null
  }
  const controls = (
    <div className='flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5 text-xs'>
      <div data-column-id='priority' className='flex items-center gap-2'>
        {t('Priority')}
        {render('priority')}
      </div>
      <div className='flex items-center gap-2'>
        {t('Weight')}
        {render('weight')}
      </div>
    </div>
  )

  if (isTagAggregateRow(channel)) {
    const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
    const name = sensitiveVisible ? channel.tag || t('Untagged') : '••••'
    return (
      <ChannelRowActionsLayoutContext.Provider value='card'>
        <div className='grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-1.5 @min-[950px]/channels:grid-cols-[minmax(0,1fr)_auto_auto]'>
          <div className='flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1'>
            <Button
              variant='ghost'
              size='sm'
              className='max-w-full min-w-0 shrink gap-2 px-1 font-semibold'
              aria-expanded={props.isExpanded}
              aria-label={name}
              onClick={row.getToggleExpandedHandler()}
            >
              {props.isExpanded ? (
                <ChevronDown aria-hidden />
              ) : (
                <ChevronRight aria-hidden />
              )}
              <Tag aria-hidden />
              <TruncatedText text={name} maxWidth='max-w-full' />
            </Button>
            <span className='text-muted-foreground text-xs tabular-nums'>
              {t('{{enabled}} / {{total}} channels enabled', {
                enabled: formatNumber(
                  channel.children.filter(isChannelEnabled).length,
                  locale
                ),
                total: formatNumber(channel.children.length, locale),
              })}
            </span>
          </div>
          <div
            role='group'
            aria-label={t('Routing details')}
            className='col-span-full flex min-w-0 flex-wrap items-center gap-x-4 gap-y-1.5 @min-[950px]/channels:col-span-1'
          >
            <div className='min-w-0 @min-[950px]/channels:w-40'>
              {render('group')}
            </div>
            {controls}
            <div className='text-muted-foreground flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-xs @min-[950px]/channels:min-w-52 @min-[950px]/channels:justify-between'>
              {render('balance')}
              <div className='flex items-center gap-1'>
                {t('Response')} {render('response_time')}
              </div>
            </div>
          </div>
          <div className='col-start-2 row-start-1 @min-[950px]/channels:col-start-3'>
            {render('actions')}
          </div>
        </div>
      </ChannelRowActionsLayoutContext.Provider>
    )
  }

  const plugin = channel.type === CHANNEL_TYPE_TASK_PLUGIN
  return (
    <ChannelRowActionsLayoutContext.Provider value='card'>
      <article
        data-state={props.isSelected ? 'selected' : undefined}
        className='flex min-w-0 flex-1 flex-col gap-2.5'
      >
        <div className='flex min-w-0 items-center gap-2 @min-[300px]/tile:gap-2.5'>
          {props.reorderEnabled && render('reorder')}
          {batchMode && render('select')}
          {!batchMode && !props.reorderEnabled && (
            <div className='bg-muted/70 ring-foreground/5 flex size-8 shrink-0 items-center justify-center rounded-lg ring-1 ring-inset @min-[300px]/tile:size-9'>
              {plugin ? (
                <TaskPluginChannelBadge
                  display='logo'
                  pluginKey={
                    parseChannelSettings(channel.setting)?.task_plugin_key
                  }
                />
              ) : (
                <ChannelTypeLogo type={channel.type} size={21} />
              )}
            </div>
          )}
          <div className='min-w-0 flex-1'>
            <div data-column-id='name'>{render('name')}</div>
            <div className='text-muted-foreground mt-0.5 flex min-w-0 flex-wrap items-center gap-x-1 text-[11px] leading-4'>
              {render('type')}
              <span className='inline-flex items-center'>
                <span aria-hidden className='me-1'>
                  ·
                </span>
                #{render('id')}
              </span>
            </div>
          </div>
          <div className='flex max-w-[45%] shrink-0 items-center'>
            {render('status')}
          </div>
        </div>
        <div className='flex min-w-0 items-center justify-between gap-2'>
          <div className='min-w-0'>{render('group')}</div>
          <div className='max-w-[52%] shrink-0'>{render('models')}</div>
        </div>
        <div className='mt-auto grid min-w-0 grid-cols-3 gap-2'>
          {render('balance')}
          <div className='flex min-w-0 flex-col gap-0.5'>
            <span className='text-muted-foreground text-xs'>
              {t('Response')}
            </span>
            {render('response_time')}
          </div>
        </div>
        {controls}
        <div className='-mb-1 flex min-w-0 items-center justify-between gap-1 border-t pt-1.5'>
          <div
            className='text-muted-foreground flex min-w-0 items-center gap-1.5'
            aria-label={t('Last Tested')}
          >
            <Clock3 aria-hidden className='size-3.5 shrink-0' />
            {render('test_time')}
          </div>
          {render('actions')}
        </div>
      </article>
    </ChannelRowActionsLayoutContext.Provider>
  )
})
