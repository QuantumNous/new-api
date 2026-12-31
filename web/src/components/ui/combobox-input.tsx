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
import { Check, ChevronsUpDown } from 'lucide-react'
import * as React from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'

import { Input } from '@/components/ui/input'
import { cn } from '@/lib/utils'

export type ComboboxInputOption = {
  value: string
  label: string
  icon?: React.ReactNode
  disabled?: boolean
  description?: string
}

interface ComboboxInputProps {
  options: readonly ComboboxInputOption[]
  value?: string
  onValueChange: (value: string) => void
  placeholder?: string
  emptyText?: string
  className?: string
  popupClassName?: string
  id?: string
  allowCustomValue?: boolean
  openOnFocus?: boolean
  disabled?: boolean
  onKeyDown?: React.KeyboardEventHandler<HTMLInputElement>
  'aria-label'?: string
  'aria-labelledby'?: string
  'aria-describedby'?: string
  'aria-invalid'?: React.AriaAttributes['aria-invalid']
}

const DROPDOWN_GAP = 4
const VIEWPORT_PADDING = 8
const MAX_LIST_HEIGHT = 200
const MIN_LIST_HEIGHT = 48

type DropdownLayout = {
  container: HTMLElement
  side: 'top' | 'bottom'
  top?: number
  bottom?: number
  left: number
  width: number
  maxHeight: number
}

function getFixedContainingBlock(container: HTMLElement): HTMLElement | null {
  let node: HTMLElement | null = container
  while (node && node !== document.body && node !== document.documentElement) {
    const style = window.getComputedStyle(node)
    if (
      (style.transform && style.transform !== 'none') ||
      (style.perspective && style.perspective !== 'none') ||
      (style.filter && style.filter !== 'none') ||
      (style.backdropFilter && style.backdropFilter !== 'none') ||
      style.contain.includes('layout') ||
      style.contain.includes('paint') ||
      style.willChange.includes('transform') ||
      style.willChange.includes('filter')
    ) {
      return node
    }
    node = node.parentElement
  }
  return null
}

function computeDropdownLayout(
  input: HTMLInputElement,
  container: HTMLElement
): DropdownLayout | null {
  const rect = input.getBoundingClientRect()
  const visualViewport = window.visualViewport
  const viewportTop = visualViewport?.offsetTop ?? 0
  const viewportLeft = visualViewport?.offsetLeft ?? 0
  const viewportWidth = visualViewport?.width ?? window.innerWidth
  const viewportHeight = visualViewport?.height ?? window.innerHeight
  const viewportBottom = viewportTop + viewportHeight

  // Keep a fallback when layout metrics are zeroed in synthetic test DOMs
  // (jsdom returns 0x0 rects by default) so existing tests stay interactive.
  const hasMeasuredViewport =
    viewportHeight > 0 &&
    (rect.width > 0 || rect.height > 0 || rect.top !== 0 || rect.bottom !== 0)

  const containingBlock = getFixedContainingBlock(container)
  const blockRect = containingBlock?.getBoundingClientRect()
  const originLeft = blockRect?.left ?? 0
  const originTop = blockRect?.top ?? 0
  const originBottom = blockRect
    ? blockRect.bottom
    : document.documentElement.clientHeight || window.innerHeight

  if (!hasMeasuredViewport) {
    return {
      container,
      side: 'bottom',
      top: rect.bottom + DROPDOWN_GAP - originTop,
      left: rect.left - originLeft,
      width: rect.width,
      maxHeight: MAX_LIST_HEIGHT,
    }
  }

  // If the input itself has scrolled completely outside the visual viewport,
  // omit the dropdown instead of floating it over unrelated content.
  if (rect.bottom <= viewportTop || rect.top >= viewportBottom) {
    return null
  }

  const spaceBelow =
    viewportBottom - rect.bottom - DROPDOWN_GAP - VIEWPORT_PADDING
  const spaceAbove = rect.top - viewportTop - DROPDOWN_GAP - VIEWPORT_PADDING

  const useTop = spaceBelow < MAX_LIST_HEIGHT && spaceAbove > spaceBelow
  const availableSpace = Math.floor(useTop ? spaceAbove : spaceBelow)

  // If neither side has enough room for even a single option row, omit the
  // popup rather than rendering it on top of the focused input.
  if (availableSpace < MIN_LIST_HEIGHT) {
    return null
  }

  const maxHeight = Math.min(MAX_LIST_HEIGHT, availableSpace)
  const clampedWidth =
    viewportWidth > VIEWPORT_PADDING * 2
      ? Math.min(rect.width, viewportWidth - VIEWPORT_PADDING * 2)
      : rect.width
  const maxLeft = Math.max(
    viewportLeft + VIEWPORT_PADDING,
    viewportLeft + viewportWidth - VIEWPORT_PADDING - clampedWidth
  )
  const clampedLeft = Math.min(
    Math.max(rect.left, viewportLeft + VIEWPORT_PADDING),
    maxLeft
  )

  if (useTop) {
    return {
      container,
      side: 'top',
      bottom: originBottom - (rect.top - DROPDOWN_GAP),
      left: clampedLeft - originLeft,
      width: clampedWidth,
      maxHeight,
    }
  }

  return {
    container,
    side: 'bottom',
    top: rect.bottom + DROPDOWN_GAP - originTop,
    left: clampedLeft - originLeft,
    width: clampedWidth,
    maxHeight,
  }
}

export function ComboboxInput({
  options,
  value = '',
  onValueChange,
  placeholder = 'Select or type...',
  emptyText = 'No option found.',
  className,
  popupClassName,
  id,
  allowCustomValue = false,
  openOnFocus = true,
  disabled = false,
  onKeyDown,
  'aria-label': ariaLabel,
  'aria-labelledby': ariaLabelledBy,
  'aria-describedby': ariaDescribedBy,
  'aria-invalid': ariaInvalid,
}: ComboboxInputProps) {
  const { t } = useTranslation()
  const listId = React.useId()
  const [open, setOpen] = React.useState(false)
  const [searchValue, setSearchValue] = React.useState('')
  const [searchChanged, setSearchChanged] = React.useState(false)
  const [highlightedIndex, setHighlightedIndex] = React.useState(-1)
  const containerRef = React.useRef<HTMLDivElement>(null)
  const inputRef = React.useRef<HTMLInputElement>(null)
  const listRef = React.useRef<HTMLUListElement>(null)
  const dropdownRef = React.useRef<HTMLDivElement>(null)
  // The dropdown is portaled so scrolling ancestors cannot clip it. It goes
  // into the enclosing dialog when there is one, which keeps a modal parent
  // from treating option clicks as outside presses.
  const [dropdown, setDropdown] = React.useState<DropdownLayout | null>(null)
  const pointerFocusRef = React.useRef(false)
  const selectedOption = React.useMemo(
    () => options.find((option) => option.value === value),
    [options, value]
  )
  const displayValue = open ? searchValue : (selectedOption?.label ?? value)

  const filteredOptions = React.useMemo(() => {
    if (!searchChanged || !searchValue.trim()) return options
    const search = searchValue.toLowerCase().trim()
    return options.filter(
      (option) =>
        option.label.toLowerCase().includes(search) ||
        option.value.toLowerCase().includes(search)
    )
  }, [options, searchValue, searchChanged])

  // Reset highlight when filtered options change
  React.useEffect(() => {
    setHighlightedIndex(-1)
  }, [filteredOptions])

  // Handle pointer/touch outside to close
  React.useEffect(() => {
    if (!open) return

    const handleClickOutside = (e: MouseEvent | TouchEvent) => {
      const target = e.target as Node
      if (
        containerRef.current &&
        !containerRef.current.contains(target) &&
        !dropdownRef.current?.contains(target)
      ) {
        setOpen(false)
        setSearchValue('')
      }
    }

    document.addEventListener('mousedown', handleClickOutside)
    document.addEventListener('touchstart', handleClickOutside)
    return () => {
      document.removeEventListener('mousedown', handleClickOutside)
      document.removeEventListener('touchstart', handleClickOutside)
    }
  }, [open])

  // Position the portaled dropdown clear of the input and track scroll, resize,
  // and mobile visualViewport changes (e.g. iOS soft keyboard).
  React.useLayoutEffect(() => {
    if (!open) {
      setDropdown(null)
      return
    }
    const input = inputRef.current
    if (!input) return
    const container =
      input.closest<HTMLElement>('[role="dialog"]') ?? document.body
    const measure = () => {
      setDropdown(computeDropdownLayout(input, container))
    }
    measure()
    window.addEventListener('scroll', measure, true)
    window.addEventListener('resize', measure)
    const visualViewport = window.visualViewport
    visualViewport?.addEventListener('resize', measure)
    visualViewport?.addEventListener('scroll', measure)
    return () => {
      window.removeEventListener('scroll', measure, true)
      window.removeEventListener('resize', measure)
      visualViewport?.removeEventListener('resize', measure)
      visualViewport?.removeEventListener('scroll', measure)
    }
  }, [open])

  const handleSelect = (selectedValue: string) => {
    onValueChange(selectedValue)
    setOpen(false)
    setSearchValue('')
    inputRef.current?.focus()
  }

  const handleKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (!open && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
      e.preventDefault()
      setSearchValue(allowCustomValue ? value : '')
      setSearchChanged(false)
      setOpen(true)
      return
    }

    if (!open) return

    switch (e.key) {
      case 'ArrowDown':
        e.preventDefault()
        setHighlightedIndex((prev) =>
          prev < filteredOptions.length - 1 ? prev + 1 : 0
        )
        break
      case 'ArrowUp':
        e.preventDefault()
        setHighlightedIndex((prev) =>
          prev > 0 ? prev - 1 : filteredOptions.length - 1
        )
        break
      case 'Enter':
        if (highlightedIndex >= 0 && filteredOptions[highlightedIndex]) {
          e.preventDefault()
          handleSelect(filteredOptions[highlightedIndex].value)
        } else if (allowCustomValue && searchValue.trim()) {
          e.preventDefault()
          handleSelect(searchValue.trim())
        } else {
          if (!onKeyDown) e.preventDefault()
          // No highlighted option, just close the dropdown and keep current value
          setOpen(false)
          setSearchValue('')
        }
        break
      case 'Escape':
        e.preventDefault()
        e.stopPropagation()
        setOpen(false)
        setSearchValue('')
        break
    }
  }

  // Scroll highlighted item into view
  React.useEffect(() => {
    if (highlightedIndex < 0 || !listRef.current) return
    const item = listRef.current.children[highlightedIndex] as HTMLElement
    item?.scrollIntoView({ block: 'nearest' })
  }, [highlightedIndex])

  const showDropdown =
    open &&
    !disabled &&
    (filteredOptions.length > 0 ||
      Boolean(allowCustomValue && searchValue.trim()))

  const isDropdownVisible = showDropdown && dropdown !== null
  const isListboxVisible = isDropdownVisible && filteredOptions.length > 0

  return (
    <div ref={containerRef} className='relative'>
      <Input
        ref={inputRef}
        id={id}
        type='text'
        role='combobox'
        disabled={disabled}
        aria-label={ariaLabel}
        aria-labelledby={ariaLabelledBy}
        aria-describedby={ariaDescribedBy}
        aria-invalid={ariaInvalid}
        aria-expanded={isDropdownVisible}
        aria-controls={isListboxVisible ? listId : undefined}
        aria-activedescendant={
          isListboxVisible && highlightedIndex >= 0
            ? `${listId}-${highlightedIndex}`
            : undefined
        }
        aria-haspopup='listbox'
        aria-autocomplete='list'
        autoComplete='off'
        placeholder={placeholder}
        value={displayValue}
        onChange={(e) => {
          const nextValue = e.target.value
          setSearchValue(nextValue)
          setSearchChanged(true)
          if (allowCustomValue) {
            onValueChange(nextValue)
          }
          if (!open) setOpen(true)
        }}
        onPointerDown={() => {
          pointerFocusRef.current = true
          if (document.activeElement === inputRef.current && !open) {
            setSearchValue(allowCustomValue ? value : '')
            setSearchChanged(false)
            setOpen(true)
          }
        }}
        onFocus={() => {
          setSearchValue(allowCustomValue ? value : '')
          setSearchChanged(false)
          if (openOnFocus || pointerFocusRef.current) {
            setOpen(true)
          }
          pointerFocusRef.current = false
        }}
        onBlur={() => {
          setOpen(false)
          setSearchValue('')
        }}
        onKeyDown={(event) => {
          handleKeyDown(event)
          if (!event.defaultPrevented) onKeyDown?.(event)
        }}
        className={cn('pr-9', className)}
      />
      <ChevronsUpDown className='pointer-events-none absolute top-1/2 right-3 size-4 shrink-0 -translate-y-1/2 opacity-50' />

      {isDropdownVisible &&
        dropdown &&
        createPortal(
          <div
            ref={dropdownRef}
            data-side={dropdown.side}
            style={{
              position: 'fixed',
              top: dropdown.top,
              bottom: dropdown.bottom,
              left: dropdown.left,
              width: dropdown.width,
            }}
            className={cn(
              'bg-popover text-popover-foreground z-100 rounded-md border shadow-md',
              popupClassName
            )}
          >
            {filteredOptions.length > 0 ? (
              <ul
                ref={listRef}
                id={listId}
                role='listbox'
                style={{ maxHeight: dropdown.maxHeight }}
                className='overflow-y-auto p-1'
              >
                {filteredOptions.map((option, index) => (
                  <li
                    key={option.value}
                    id={`${listId}-${index}`}
                    role='option'
                    aria-selected={value === option.value}
                    data-highlighted={index === highlightedIndex}
                    className={cn(
                      'relative flex cursor-pointer items-center gap-2 rounded-sm px-2 py-1.5 text-sm select-none',
                      index === highlightedIndex &&
                        'bg-accent text-accent-foreground',
                      value === option.value && 'font-medium'
                    )}
                    onMouseEnter={() => setHighlightedIndex(index)}
                    onMouseDown={(e) => {
                      e.preventDefault() // Prevent blur
                      handleSelect(option.value)
                    }}
                  >
                    <Check
                      className={cn(
                        'size-4 shrink-0',
                        value === option.value ? 'opacity-100' : 'opacity-0'
                      )}
                    />
                    {option.icon && <span aria-hidden>{option.icon}</span>}
                    <span className='truncate'>{option.label}</span>
                  </li>
                ))}
              </ul>
            ) : (
              <div
                style={{ maxHeight: dropdown.maxHeight }}
                className='overflow-y-auto px-2 py-4 text-center text-sm'
              >
                {t(emptyText)}
                {allowCustomValue && searchValue.trim() && (
                  <div className='text-muted-foreground mt-1 text-xs'>
                    {t('Press Enter to use "{{value}}"', {
                      value: searchValue.trim(),
                    })}
                  </div>
                )}
              </div>
            )}
          </div>,
          dropdown.container
        )}
    </div>
  )
}
