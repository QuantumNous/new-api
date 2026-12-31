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
import { ChevronsUp, Tags, X } from 'lucide-react'
import { useMemo, useRef } from 'react'
import { useTranslation } from 'react-i18next'

import {
  DataTableCardGrid,
  type DataTableCardGridProps,
} from '@/components/data-table'
import { textColorMap } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { useMediaQuery } from '@/hooks'
import { cn } from '@/lib/utils'

import { isTagAggregateRow } from '../lib'
import { summarizeTagChannels } from '../lib/tag-summary'
import type { Channel } from '../types'

const CARD_SHELL_CLASS =
  'rounded-lg border bg-(--data-table-card-bg,var(--table-row)) px-3 py-2.5 transition-[background-color,border-color] duration-150 data-[state=selected]:[--data-table-card-bg:color-mix(in_oklch,var(--primary)_7%,var(--table-row))] data-[state=selected]:border-primary/40'

const ARROW_POSITION_CLASS = [
  'lg:left-[16.67%]',
  'lg:left-[50%]',
  'lg:left-[83.33%]',
] as const

type TagStatusDotsProps = {
  channels: Channel[]
}

function TagStatusDots(props: TagStatusDotsProps) {
  const { t } = useTranslation()
  const summary = useMemo(
    () => summarizeTagChannels(props.channels),
    [props.channels]
  )
  const items = [
    {
      count: summary.enabled,
      label: t('Enabled'),
      dot: 'bg-success',
      text: textColorMap.success,
    },
    {
      count: summary.autoDisabled,
      label: t('Auto Disabled'),
      dot: 'bg-warning',
      text: textColorMap.warning,
    },
    {
      count: summary.manualDisabled,
      label: t('Disabled'),
      dot: 'bg-destructive',
      text: textColorMap.danger,
    },
  ].filter((item) => item.count > 0)

  if (items.length === 0) return null

  return (
    <span className='inline-flex items-center gap-2 text-xs tabular-nums'>
      {items.map((item) => (
        <span
          key={item.label}
          className={cn('inline-flex items-center gap-1', item.text)}
          title={`${item.label} ${item.count}`}
        >
          <span className={cn('size-1.5 rounded-full', item.dot)} />
          <span>{item.count}</span>
        </span>
      ))}
    </span>
  )
}

export type TagChannelsCardGridProps = DataTableCardGridProps<Channel> & {
  singleExpand: boolean
  onSingleExpandChange: (single: boolean) => void
  onCollapseAll: () => void
}

/**
 * Tag-mode card view: keeps tag cards in clean rows, opens each expanded
 * tag's channels in a full-width drawer directly below its row, and pins a
 * sticky quick-jump bar above the grid so other tags stay one click away.
 */
export function TagChannelsCardGrid(props: TagChannelsCardGridProps) {
  const { t } = useTranslation()
  const {
    singleExpand,
    onSingleExpandChange,
    onCollapseAll,
    ...cardGridProps
  } = props
  const isThreeColumn = useMediaQuery('(min-width: 1024px)')
  const cardRefs = useRef<Record<string, HTMLDivElement | null>>({})

  const topRows = props.table.getCoreRowModel().rows
  const hasTagRows =
    topRows.length > 0 &&
    topRows.every((row) => isTagAggregateRow(row.original))

  if (props.isLoading || !hasTagRows) {
    return <DataTableCardGrid {...cardGridProps} />
  }

  const columnsPerRow = isThreeColumn ? 3 : 1
  const visualRows: Row<Channel>[][] = []
  for (let i = 0; i < topRows.length; i += columnsPerRow) {
    visualRows.push(topRows.slice(i, i + columnsPerRow))
  }

  const expandedCount = topRows.filter((row) => row.getIsExpanded()).length
  const gridClassName =
    props.gridClassName ?? 'grid grid-cols-1 gap-3 sm:gap-4 lg:grid-cols-3'

  const handleQuickBarClick = (row: Row<Channel>) => {
    const wasExpanded = row.getIsExpanded()
    row.toggleExpanded()
    if (!wasExpanded) {
      requestAnimationFrame(() => {
        cardRefs.current[row.id]?.scrollIntoView({
          behavior: 'smooth',
          block: 'center',
        })
      })
    }
  }

  const renderCardSlot = (row: Row<Channel>, isExpandedParent = false) => {
    const key = props.getRowKey ? props.getRowKey(row) : row.id
    const isSelected = row.getIsSelected()
    return (
      <div
        key={key}
        ref={
          isExpandedParent
            ? (node) => {
                cardRefs.current[row.id] = node
              }
            : undefined
        }
        data-slot='data-table-card'
        data-sortable-id={row.id}
        data-state={isSelected ? 'selected' : undefined}
        className={cn(
          CARD_SHELL_CLASS,
          isExpandedParent &&
            row.getIsExpanded() &&
            'border-primary/50 ring-primary/15 ring-2',
          props.getRowClassName?.(row)
        )}
      >
        {props.renderCard?.(row, { compact: false, isSelected })}
      </div>
    )
  }

  return (
    <div className='flex flex-col gap-3'>
      <div
        data-slot='tag-quick-bar'
        className='bg-background/95 sticky top-0 z-20 flex flex-wrap items-center gap-2 rounded-lg border px-3 py-2 text-xs shadow-xs backdrop-blur'
      >
        <span className='text-muted-foreground shrink-0 font-medium'>
          {t('Tags')}
        </span>
        <div className='flex min-w-0 flex-1 flex-wrap items-center gap-1.5'>
          {topRows.map((row) => {
            const tag = row.original.tag || row.original.name
            const count = row.subRows.length
            const isOpen = row.getIsExpanded()
            return (
              <Button
                key={row.id}
                variant={isOpen ? 'default' : 'outline'}
                size='xs'
                aria-pressed={isOpen}
                className='max-w-48 gap-1'
                onClick={() => handleQuickBarClick(row)}
              >
                <Tags className='size-3 shrink-0' aria-hidden='true' />
                <span className='truncate'>{tag}</span>
                <span
                  className={cn(
                    'shrink-0 tabular-nums',
                    isOpen ? 'opacity-80' : 'text-muted-foreground'
                  )}
                >
                  ({count})
                </span>
              </Button>
            )
          })}
        </div>
        <div className='ml-auto flex shrink-0 items-center gap-1.5'>
          <Button
            variant={singleExpand ? 'secondary' : 'outline'}
            size='xs'
            aria-pressed={singleExpand}
            onClick={() => onSingleExpandChange(!singleExpand)}
          >
            {singleExpand ? t('Single expand') : t('Multi expand')}
          </Button>
          {expandedCount > 0 && (
            <Button variant='ghost' size='xs' onClick={onCollapseAll}>
              <ChevronsUp className='size-3.5' aria-hidden='true' />
              {t('Collapse all')} ({expandedCount})
            </Button>
          )}
        </div>
      </div>

      <div className='flex flex-col gap-3 sm:gap-4'>
        {visualRows.map((rowGroup) => {
          const openRows = rowGroup.filter((row) => row.getIsExpanded())
          return (
            <div key={rowGroup[0].id} className='flex flex-col gap-3'>
              <div className={cn(gridClassName, 'items-start')}>
                {rowGroup.map((row) => renderCardSlot(row, true))}
              </div>

              {openRows.map((tagRow) => {
                const tag = tagRow.original.tag || tagRow.original.name
                const colIndex = rowGroup.findIndex((r) => r.id === tagRow.id)
                const childChannels = tagRow.subRows.map((sub) => sub.original)
                return (
                  <section
                    key={`${tagRow.id}-drawer`}
                    data-slot='tag-expand-drawer'
                    aria-label={tag}
                    className='border-primary/30 bg-muted/25 relative rounded-xl border p-3 sm:p-3.5'
                  >
                    {isThreeColumn && (
                      <span
                        aria-hidden='true'
                        data-slot='tag-expand-arrow'
                        className={cn(
                          'border-b-primary pointer-events-none hidden h-0 w-0 -translate-x-1/2 border-x-[7px] border-b-[7px] border-x-transparent lg:absolute lg:-top-[7px] lg:block',
                          ARROW_POSITION_CLASS[colIndex] ??
                            ARROW_POSITION_CLASS[0]
                        )}
                      />
                    )}
                    <div className='mb-3 flex flex-wrap items-center justify-between gap-2 border-b pb-2.5'>
                      <div className='flex min-w-0 items-center gap-2 text-sm font-semibold'>
                        <span className='bg-primary/10 text-primary flex size-5 shrink-0 items-center justify-center rounded-md'>
                          <Tags className='size-3.5' aria-hidden='true' />
                        </span>
                        <span className='truncate' title={tag}>
                          {tag}
                        </span>
                        <span className='text-muted-foreground shrink-0 text-xs font-normal'>
                          {t('{{count}} channels', {
                            count: tagRow.subRows.length,
                          })}
                        </span>
                        <TagStatusDots channels={childChannels} />
                      </div>
                      <Button
                        variant='ghost'
                        size='xs'
                        onClick={() => tagRow.toggleExpanded(false)}
                      >
                        {t('Collapse')}
                        <X className='size-3.5' aria-hidden='true' />
                      </Button>
                    </div>
                    <div className={cn(gridClassName, 'items-start')}>
                      {tagRow.subRows.map((childRow) =>
                        renderCardSlot(childRow, false)
                      )}
                    </div>
                  </section>
                )
              })}
            </div>
          )
        })}
      </div>
    </div>
  )
}
