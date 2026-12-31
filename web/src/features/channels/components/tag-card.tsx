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
import { ChevronDown, Tags } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { GroupBadge } from '@/components/group-badge'
import { dotColorMap, textColorMap } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  Popover,
  PopoverContent,
  PopoverDescription,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
} from '@/components/ui/popover'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { getLobeIcon } from '@/lib/lobe-icon'
import { cn } from '@/lib/utils'

import { CHANNEL_STATUS, CHANNEL_STATUS_CONFIG } from '../constants'
import { getChannelTypeIcon, getChannelTypeLabel } from '../lib'
import {
  statusSortRank,
  summarizeTagChannels,
  type CountedValue,
  type TagChannelSummary,
} from '../lib/tag-summary'
import type { Channel } from '../types'
import { useChannels } from './channels-provider'
import { DataTableTagRowActions } from './data-table-tag-row-actions'
import { TagCardUsedField } from './tag-card-money'
import { TagPopoverCopyName, TagPopoverWheelGuard } from './tag-card-popover'

const SENSITIVE_MASK = '••••'
const TOOLTIP_DELAY_MS = 100
const VISIBLE_TYPE_ICONS = 4
const FIELD_LABEL_CLASS =
  'text-muted-foreground text-[11px] font-medium select-none'
const V2_POPOVER_SURFACE_CLASS =
  'gap-2 p-3 text-[13px] leading-[1.45] shadow-[0_4px_14px_rgba(33,37,44,0.10)] dark:shadow-[0_4px_14px_rgba(0,0,0,0.4)]'

function formatNumericRange(items: CountedValue<number>[]): string {
  const max = items.at(0)?.value
  const min = items.at(-1)?.value
  if (max === undefined || min === undefined) return '-'
  return min === max ? String(min) : `${min}–${max}`
}

/** Inline channel type icons with a V2 breakdown popover on hover. */
function TagTypePopover(props: { types: CountedValue<number>[] }) {
  const { t } = useTranslation()
  if (props.types.length === 0) return null

  const items = props.types.map((item) => ({
    ...item,
    label: t(getChannelTypeLabel(item.value)),
    iconKey: `${getChannelTypeIcon(item.value)}.Color`,
  }))
  const visible = items.slice(0, VISIBLE_TYPE_ICONS)
  const hiddenCount = items.length - visible.length
  const single = items.length === 1
  const ariaLabel = `${t('Channel type')}: ${items.map((item) => item.label).join(', ')}`

  return (
    <Popover>
      <PopoverTrigger
        openOnHover
        delay={TOOLTIP_DELAY_MS}
        render={
          <Button
            variant='ghost'
            size='xs'
            aria-label={ariaLabel}
            className='h-6 max-w-full gap-1 px-1.5 font-normal'
          />
        }
      >
        <span className='flex shrink-0 items-center gap-1' aria-hidden='true'>
          {visible.map((item) => (
            <span
              key={item.value}
              className='flex size-4 items-center justify-center'
            >
              {getLobeIcon(item.iconKey, 14)}
            </span>
          ))}
        </span>
        {single && (
          <span className='text-muted-foreground truncate text-xs'>
            {items[0].label}
          </span>
        )}
        {hiddenCount > 0 && (
          <span className='text-muted-foreground text-xs tabular-nums'>
            +{hiddenCount}
          </span>
        )}
      </PopoverTrigger>
      <PopoverContent
        align='start'
        className={cn('w-max max-w-68 min-w-44', V2_POPOVER_SURFACE_CLASS)}
      >
        <TagPopoverWheelGuard className='gap-2'>
          <PopoverHeader className='flex-row items-baseline justify-between gap-6'>
            <PopoverTitle className='text-[13px] font-bold'>
              {t('Channel types')}
            </PopoverTitle>
            <PopoverDescription className='text-[11px]'>
              {t('Quantity')}
            </PopoverDescription>
          </PopoverHeader>
          <dl
            data-popover-scroll
            className='-mr-3 grid max-h-60 grid-cols-[minmax(0,1fr)_auto] gap-x-6 gap-y-1.5 overflow-y-auto overscroll-contain pr-3.5 tabular-nums'
          >
            {items.map((item) => (
              <div key={item.value} className='contents'>
                <dt className='text-muted-foreground flex min-w-0 items-center gap-1.5 text-[13px] font-normal'>
                  <span
                    className='flex shrink-0 items-center'
                    aria-hidden='true'
                  >
                    {getLobeIcon(item.iconKey, 15)}
                  </span>
                  <span className='truncate' title={item.label}>
                    {item.label}
                  </span>
                </dt>
                <dd className='text-foreground text-right text-[13px] font-semibold'>
                  {item.count}
                </dd>
              </div>
            ))}
          </dl>
        </TagPopoverWheelGuard>
      </PopoverContent>
    </Popover>
  )
}

function TagChannelsPopover(props: {
  channels: Channel[]
  total: number
  sensitiveVisible: boolean
}) {
  const { t } = useTranslation()

  const sorted = useMemo(
    () =>
      [...props.channels].sort(
        (a, b) =>
          statusSortRank(a.status) - statusSortRank(b.status) || a.id - b.id
      ),
    [props.channels]
  )

  return (
    <Popover>
      <PopoverTrigger
        openOnHover
        delay={TOOLTIP_DELAY_MS}
        render={
          <Button
            variant='ghost'
            size='xs'
            className='text-muted-foreground hover:text-foreground h-6 px-1.5 font-medium tabular-nums'
          />
        }
      >
        {t('{{count}} channels', { count: props.total })}
      </PopoverTrigger>
      <PopoverContent
        align='start'
        className={cn('w-max max-w-80 min-w-48', V2_POPOVER_SURFACE_CLASS)}
      >
        <TagPopoverWheelGuard className='gap-2'>
          <PopoverHeader className='flex-row items-baseline justify-between gap-6'>
            <PopoverTitle className='text-[13px] font-bold'>
              {t('Channels')}
            </PopoverTitle>
            <PopoverDescription className='text-[11px]'>
              {t('ID')}
            </PopoverDescription>
          </PopoverHeader>
          <dl
            data-popover-scroll
            className='-mr-3 grid max-h-60 grid-cols-[minmax(0,1fr)_auto] gap-x-3 gap-y-1.5 overflow-y-auto overscroll-contain pr-3.5'
          >
            {sorted.map((channel) => {
              const cfg =
                CHANNEL_STATUS_CONFIG[
                  channel.status as keyof typeof CHANNEL_STATUS_CONFIG
                ] ?? CHANNEL_STATUS_CONFIG[CHANNEL_STATUS.UNKNOWN]
              const displayName = props.sensitiveVisible
                ? channel.name
                : SENSITIVE_MASK
              const displayId = props.sensitiveVisible
                ? String(channel.id)
                : SENSITIVE_MASK
              return (
                <div key={channel.id} className='contents'>
                  <dt className='flex min-w-0 items-center gap-1.5'>
                    <span
                      className={cn(
                        'size-2 shrink-0 rounded-full',
                        dotColorMap[cfg.variant]
                      )}
                      title={t(cfg.label)}
                    />
                    <span
                      className='shrink-0'
                      title={t(getChannelTypeLabel(channel.type))}
                    >
                      {getLobeIcon(
                        `${getChannelTypeIcon(channel.type)}.Color`,
                        14
                      )}
                    </span>
                    <TagPopoverCopyName
                      text={displayName}
                      copyValue={channel.name}
                      copyable={props.sensitiveVisible}
                      className='text-muted-foreground text-[13px] font-normal'
                    />
                  </dt>
                  <dd className='text-foreground shrink-0 text-right text-[13px] font-semibold tabular-nums'>
                    #{displayId}
                  </dd>
                </div>
              )
            })}
          </dl>
        </TagPopoverWheelGuard>
      </PopoverContent>
    </Popover>
  )
}

function TagModelsPopover(props: { models: CountedValue<string>[] }) {
  const { t } = useTranslation()

  return (
    <Popover>
      <PopoverTrigger
        openOnHover
        delay={TOOLTIP_DELAY_MS}
        render={
          <Button
            variant='ghost'
            size='xs'
            className='text-muted-foreground hover:text-foreground h-6 px-1.5 font-medium tabular-nums'
          />
        }
      >
        {t('{{count}} models', { count: props.models.length })}
      </PopoverTrigger>
      <PopoverContent
        align='start'
        className={cn('w-max max-w-80 min-w-48', V2_POPOVER_SURFACE_CLASS)}
      >
        <TagPopoverWheelGuard className='gap-2'>
          <PopoverHeader className='flex-row items-baseline justify-between gap-6'>
            <PopoverTitle className='text-[13px] font-bold'>
              {t('Models')}
            </PopoverTitle>
            <PopoverDescription className='text-[11px]'>
              {t('Supported channels')}
            </PopoverDescription>
          </PopoverHeader>
          <dl
            data-popover-scroll
            className='-mr-3 grid max-h-60 grid-cols-[minmax(0,1fr)_auto] gap-x-3 gap-y-1.5 overflow-y-auto overscroll-contain pr-3.5 tabular-nums'
          >
            {props.models.map((item) => (
              <div key={item.value} className='contents'>
                <dt className='min-w-0'>
                  <TagPopoverCopyName
                    text={item.value}
                    className='text-muted-foreground text-[13px] font-normal'
                  />
                </dt>
                <dd className='text-foreground shrink-0 text-right text-[13px] font-semibold'>
                  {item.count}
                </dd>
              </div>
            ))}
          </dl>
        </TagPopoverWheelGuard>
      </PopoverContent>
    </Popover>
  )
}

function TagPriorityWeightField(props: {
  kind: 'priority' | 'weight'
  channels: Channel[]
  tiers: CountedValue<number>[]
  sensitiveVisible: boolean
}) {
  const { t } = useTranslation()
  const isPriority = props.kind === 'priority'
  const title = isPriority ? t('Priority') : t('Weight')
  const rangeText = formatNumericRange(props.tiers)

  const sorted = useMemo(
    () =>
      [...props.channels].sort((a, b) => {
        const va = isPriority ? (a.priority ?? 0) : (a.weight ?? 0)
        const vb = isPriority ? (b.priority ?? 0) : (b.weight ?? 0)
        return vb - va || a.id - b.id
      }),
    [props.channels, isPriority]
  )

  return (
    <div className='flex min-w-0 flex-col gap-0.5'>
      <dt className={FIELD_LABEL_CLASS}>{title}</dt>
      <dd className='-ml-1.5 min-w-0'>
        <Popover>
          <PopoverTrigger
            openOnHover
            delay={TOOLTIP_DELAY_MS}
            render={
              <Button
                variant='ghost'
                size='xs'
                aria-label={`${title}: ${rangeText}`}
                className='h-6 max-w-full min-w-6 justify-start px-1.5 text-sm font-semibold tabular-nums'
              />
            }
          >
            <span className='truncate'>{rangeText}</span>
          </PopoverTrigger>
          <PopoverContent
            align='start'
            className={cn('w-max max-w-80 min-w-48', V2_POPOVER_SURFACE_CLASS)}
          >
            <TagPopoverWheelGuard className='gap-2'>
              <PopoverHeader>
                <PopoverTitle className='text-[13px] font-bold'>
                  {title}
                </PopoverTitle>
              </PopoverHeader>
              {!props.sensitiveVisible ? (
                <dl className='grid grid-cols-[minmax(0,1fr)_auto] gap-x-6 gap-y-1.5 text-[13px] tabular-nums'>
                  {props.tiers.map((tier) => (
                    <div key={tier.value} className='contents'>
                      <dt className='text-muted-foreground font-normal'>
                        {title} {tier.value}
                      </dt>
                      <dd className='text-foreground text-right font-semibold'>
                        {t('{{count}} channels', { count: tier.count })}
                      </dd>
                    </div>
                  ))}
                </dl>
              ) : (
                <dl
                  data-popover-scroll
                  className='-mr-3 grid max-h-56 grid-cols-[minmax(0,1fr)_auto] gap-x-3 gap-y-1.5 overflow-y-auto overscroll-contain pr-3.5 tabular-nums'
                >
                  {sorted.map((channel) => {
                    const cfg =
                      CHANNEL_STATUS_CONFIG[
                        channel.status as keyof typeof CHANNEL_STATUS_CONFIG
                      ] ?? CHANNEL_STATUS_CONFIG[CHANNEL_STATUS.UNKNOWN]
                    const val = isPriority
                      ? (channel.priority ?? 0)
                      : (channel.weight ?? 0)
                    return (
                      <div key={channel.id} className='contents'>
                        <dt className='flex min-w-0 items-center gap-1.5'>
                          <span
                            className={cn(
                              'size-2 shrink-0 rounded-full',
                              dotColorMap[cfg.variant]
                            )}
                            title={t(cfg.label)}
                          />
                          <TagPopoverCopyName
                            text={channel.name}
                            className='text-muted-foreground text-[13px] font-normal'
                          />
                        </dt>
                        <dd className='text-foreground text-right text-[13px] font-semibold'>
                          {val}
                        </dd>
                      </div>
                    )
                  })}
                </dl>
              )}
            </TagPopoverWheelGuard>
          </PopoverContent>
        </Popover>
      </dd>
    </div>
  )
}

function TagStatusDots(props: { summary: TagChannelSummary }) {
  const { t } = useTranslation()
  const items = [
    {
      key: 'enabled',
      count: props.summary.enabled,
      label: t('Enabled'),
      dot: dotColorMap.success,
      text: textColorMap.success,
    },
    {
      key: 'auto',
      count: props.summary.autoDisabled,
      label: t('Auto Disabled'),
      dot: dotColorMap.warning,
      text: textColorMap.warning,
    },
    {
      key: 'manual',
      count: props.summary.manualDisabled,
      label: t('Disabled'),
      dot: dotColorMap.danger,
      text: textColorMap.danger,
    },
  ].filter((item) => item.count > 0)

  if (items.length === 0) return null

  const summaryText = items
    .map((item) => `${item.label} ${item.count}`)
    .join(' · ')

  return (
    <>
      <span className='sr-only'>{summaryText}</span>
      <span
        aria-hidden='true'
        className='inline-flex shrink-0 items-center gap-2 text-xs font-medium tabular-nums'
      >
        {items.map((item) => (
          <Tooltip key={item.key}>
            <TooltipTrigger
              delay={TOOLTIP_DELAY_MS}
              render={
                <span
                  className={cn(
                    'inline-flex cursor-default items-center gap-1',
                    item.text
                  )}
                />
              }
            >
              <span
                className={cn('size-1.5 shrink-0 rounded-full', item.dot)}
              />
              <span>{item.count}</span>
            </TooltipTrigger>
            <TooltipContent>
              {item.label} {item.count}
            </TooltipContent>
          </Tooltip>
        ))}
      </span>
    </>
  )
}

/**
 * Native tag group card for Tag Mode (U7):
 * - Header: plain Tags icon and tag name on the left; status dots+counts and actions on the right
 * - Metadata row: channel type icons · N channels · M models (all V2 hover popovers)
 * - Metric row: single-row 4-column `<dl>` (Priority | Weight | Used | Balance + refresh)
 * - Footer: divider with inline wrapping group badges and expand/collapse toggle
 */
export function TagCard(props: { row: Row<Channel> }) {
  const { t } = useTranslation()
  const { sensitiveVisible } = useChannels()
  const tagRow = props.row.original as Channel & { children?: Channel[] }
  const tag = tagRow.tag ?? ''
  const channels = useMemo(() => tagRow.children ?? [], [tagRow.children])
  const summary = useMemo(() => summarizeTagChannels(channels), [channels])
  const expanded = props.row.getIsExpanded()

  return (
    <div className='flex min-w-0 flex-col gap-2.5'>
      {/* Row 1: Tag title on the left; dot+count status + actions on the right */}
      <div className='flex items-center justify-between gap-2'>
        <div className='flex min-w-0 flex-1 items-center gap-2'>
          <Tags
            className='text-muted-foreground size-4 shrink-0'
            aria-hidden='true'
          />
          <span title={tag} className='min-w-0 truncate text-sm font-semibold'>
            {tag}
          </span>
        </div>
        <div className='flex shrink-0 items-center gap-1.5'>
          <TagStatusDots summary={summary} />
          <DataTableTagRowActions
            row={props.row}
            showTestAction
            showPriorityAction
            className='-mr-1.5 ml-0 gap-0'
          />
        </div>
      </div>

      {/* Row 2: Channel type icons · N channels · M models */}
      <div className='-ml-1.5 flex flex-wrap items-center gap-0.5 text-xs'>
        {summary.types.length > 0 && (
          <>
            <TagTypePopover types={summary.types} />
            <span
              className='text-muted-foreground/70 select-none'
              aria-hidden='true'
            >
              ·
            </span>
          </>
        )}
        <TagChannelsPopover
          channels={channels}
          total={summary.total}
          sensitiveVisible={sensitiveVisible}
        />
        <span
          className='text-muted-foreground/70 select-none'
          aria-hidden='true'
        >
          ·
        </span>
        <TagModelsPopover models={summary.models} />
      </div>

      {/* Row 3: Priority | Weight | Used (keeps 4th track reserved so column positions stay unchanged) */}
      <dl className='grid grid-cols-[minmax(0,0.8fr)_minmax(0,0.8fr)_minmax(0,1.1fr)_minmax(0,1.3fr)] items-start gap-2'>
        <TagPriorityWeightField
          kind='priority'
          channels={channels}
          tiers={summary.priorities}
          sensitiveVisible={sensitiveVisible}
        />
        <TagPriorityWeightField
          kind='weight'
          channels={channels}
          tiers={summary.weights}
          sensitiveVisible={sensitiveVisible}
        />
        <TagCardUsedField
          channels={channels}
          summary={summary}
          sensitiveVisible={sensitiveVisible}
        />
      </dl>

      {/* Row 4: Full inline wrapping group badges + expand/collapse toggle */}
      <div className='flex min-h-5 min-w-0 items-start justify-between gap-2 border-t pt-2'>
        <div className='min-w-0 flex-1'>
          {summary.groups.length > 0 ? (
            <div className='-ml-1.5 flex min-w-0 flex-wrap gap-1'>
              {summary.groups.map((group) => (
                <GroupBadge
                  key={group}
                  group={group}
                  label={sensitiveVisible ? undefined : SENSITIVE_MASK}
                  size='sm'
                />
              ))}
            </div>
          ) : (
            <span className='text-muted-foreground text-sm'>-</span>
          )}
        </div>
        <Button
          variant='ghost'
          size='xs'
          className='text-muted-foreground -mr-1.5 h-5 shrink-0 gap-0.5 px-1.5'
          aria-expanded={expanded}
          aria-label={expanded ? t('Hide channels') : t('Show channels')}
          title={expanded ? t('Hide channels') : t('Show channels')}
          onClick={props.row.getToggleExpandedHandler()}
        >
          <span>{expanded ? t('Collapse') : t('Expand')}</span>
          <ChevronDown
            aria-hidden='true'
            className={cn(
              'size-3.5 transition-transform',
              !expanded && '-rotate-90'
            )}
          />
        </Button>
      </div>
    </div>
  )
}
