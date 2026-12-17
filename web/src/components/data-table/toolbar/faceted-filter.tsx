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
import type { Column } from '@tanstack/react-table'
import { defaultFilter } from 'cmdk'
import { Check as CheckIcon, PlusCircle as PlusCircledIcon } from 'lucide-react'
import * as React from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
  CommandSeparator,
} from '@/components/ui/command'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import { Separator } from '@/components/ui/separator'
import { cn } from '@/lib/utils'

type FacetedFilterOption = {
  label: string
  value: string
  icon?: React.ComponentType<{ className?: string }>
  iconNode?: React.ReactNode
  count?: number
}

type DataTableFacetedFilterProps<TData, TValue> = {
  column?: Column<TData, TValue>
  title?: string
  options: FacetedFilterOption[]
  /** Enable single select mode (only one option can be selected at a time) */
  singleSelect?: boolean
  /**
   * Translate option labels as i18n keys. Defaults to `true`. Set `false`
   * when labels are user-defined values (for example group names) that must
   * render verbatim; translate any fixed labels before passing them in.
   */
  translateOptionLabels?: boolean
}

export function DataTableFacetedFilter<TData, TValue>(
  props: DataTableFacetedFilterProps<TData, TValue>
) {
  const { t } = useTranslation()
  const facets = props.column?.getFacetedUniqueValues()
  const filterValue = props.column?.getFilterValue() as string[] | undefined
  const selectedValues = new Set(filterValue)
  const clearLabel = t('Clear filters')
  const getOptionLabel = (label: string) =>
    props.translateOptionLabels === false ? label : t(label)

  const handleOptionSelect = (optionValue: string) => {
    const nextSelectedValues = getNextSelectedValues(
      selectedValues,
      optionValue,
      props.singleSelect ?? false
    )

    props.column?.setFilterValue(
      nextSelectedValues.length ? nextSelectedValues : undefined
    )
  }

  return (
    <Popover>
      <PopoverTrigger
        render={
          <Button variant='outline' size='sm' className='h-8 border-dashed' />
        }
      >
        <PlusCircledIcon className='size-4' />
        {props.title}
        {selectedValues?.size > 0 && (
          <>
            <Separator orientation='vertical' className='mx-2 h-4' />
            <Badge
              variant='secondary'
              className='rounded-sm px-1 font-normal lg:hidden'
            >
              {selectedValues.size}
            </Badge>
            <div className='hidden space-x-1 lg:flex'>
              {selectedValues.size > 2 ? (
                <Badge
                  variant='secondary'
                  className='rounded-sm px-1 font-normal'
                >
                  {selectedValues.size} {t('selected')}
                </Badge>
              ) : (
                props.options
                  .filter((option) => selectedValues.has(option.value))
                  .map((option) => (
                    <Badge
                      variant='secondary'
                      key={option.value}
                      className='rounded-sm px-1 font-normal'
                    >
                      {getOptionLabel(option.label)}
                    </Badge>
                  ))
              )}
            </div>
          </>
        )}
      </PopoverTrigger>
      <PopoverContent className='max-w-[360px] min-w-[200px] p-0' align='start'>
        <Command filter={filterByVisibleLabel}>
          <CommandInput placeholder={props.title} />
          <CommandList>
            <CommandEmpty>{t('No results found.')}</CommandEmpty>
            <CommandGroup>
              {props.options.map((option) => (
                <FacetedFilterOptionItem
                  key={option.value}
                  option={option}
                  label={getOptionLabel(option.label)}
                  isSelected={selectedValues.has(option.value)}
                  facetCount={facets?.get(option.value)}
                  onSelect={handleOptionSelect}
                />
              ))}
            </CommandGroup>
            {selectedValues.size > 0 && (
              <div
                data-slot='faceted-filter-clear'
                className='bg-popover sticky bottom-0'
              >
                <CommandSeparator />
                <CommandGroup>
                  <CommandItem
                    value={`clear-filters|${clearLabel}`}
                    keywords={[clearLabel]}
                    onSelect={() => props.column?.setFilterValue(undefined)}
                    className='justify-center text-center'
                  >
                    {clearLabel}
                  </CommandItem>
                </CommandGroup>
              </div>
            )}
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}

type FacetedFilterOptionItemProps = {
  option: FacetedFilterOption
  label: string
  isSelected: boolean
  facetCount?: number
  onSelect: (optionValue: string) => void
}

function FacetedFilterOptionItem(props: FacetedFilterOptionItemProps) {
  // cmdk keys items by their trimmed value and refreshes stored keywords only
  // when that value changes. A per-instance id keeps options distinct (even
  // when labels match or are masked) and stable across reorders without
  // exposing the raw option value; the label suffix refreshes keywords when
  // the visible label changes.
  const itemId = React.useId()
  const OptionIcon = props.option.icon

  let iconElement: React.ReactNode = null
  if (props.option.iconNode) {
    iconElement = (
      <span className='text-muted-foreground flex size-4 items-center justify-center'>
        {props.option.iconNode}
      </span>
    )
  } else if (OptionIcon) {
    iconElement = <OptionIcon className='text-muted-foreground size-4' />
  }

  let countElement: React.ReactNode = null
  if (typeof props.option.count === 'number') {
    countElement = (
      <span className='text-muted-foreground ms-auto flex h-4 min-w-4 items-center justify-center font-mono text-xs'>
        {props.option.count}
      </span>
    )
  } else if (props.facetCount) {
    countElement = (
      <span className='ms-auto flex h-4 w-4 items-center justify-center font-mono text-xs'>
        {props.facetCount}
      </span>
    )
  }

  return (
    <CommandItem
      value={`${itemId}|${props.label}`}
      keywords={[props.label]}
      onSelect={() => props.onSelect(props.option.value)}
    >
      <div
        className={cn(
          'border-primary flex size-4 items-center justify-center rounded-sm border',
          props.isSelected
            ? 'bg-primary text-primary-foreground'
            : 'opacity-50 [&_svg]:invisible'
        )}
      >
        <CheckIcon className={cn('text-background h-4 w-4')} />
      </div>
      {iconElement}
      <span className='min-w-0 flex-1 truncate' title={props.label}>
        {props.label}
      </span>
      {countElement}
    </CommandItem>
  )
}

// Item values carry an opaque id; search must match the visible label only.
const filterByVisibleLabel: NonNullable<
  React.ComponentProps<typeof Command>['filter']
> = (_value, search, keywords) =>
  defaultFilter(keywords?.join(' ') ?? '', search, [])

function getNextSelectedValues(
  selectedValues: Set<string>,
  optionValue: string,
  singleSelect: boolean
): string[] {
  if (singleSelect) {
    return selectedValues.has(optionValue) ? [] : [optionValue]
  }

  const nextSelectedValues = new Set(selectedValues)
  if (nextSelectedValues.has(optionValue)) {
    nextSelectedValues.delete(optionValue)
  } else {
    nextSelectedValues.add(optionValue)
  }

  return [...nextSelectedValues]
}
