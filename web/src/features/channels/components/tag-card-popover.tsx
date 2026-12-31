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
import { Check, Copy } from 'lucide-react'
import { useEffect, useRef, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'
import { cn } from '@/lib/utils'

/**
 * Prevents wheel scrolling inside a hover popover from chaining out to the
 * underlying page when the scroll area hits top/bottom or doesn't overflow.
 */
export function TagPopoverWheelGuard(props: {
  children: ReactNode
  className?: string
}) {
  const rootRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    const root = rootRef.current
    if (!root) return
    const onWheel = (event: WheelEvent) => {
      if (event.ctrlKey || event.metaKey) return
      const target = event.target instanceof Element ? event.target : null
      const scroller = target?.closest<HTMLElement>('[data-popover-scroll]')
      if (!scroller) {
        event.preventDefault()
        return
      }
      const { scrollTop, scrollHeight, clientHeight } = scroller
      if (scrollHeight <= clientHeight + 1) {
        event.preventDefault()
        return
      }
      const atTop = scrollTop <= 0 && event.deltaY < 0
      const atBottom =
        scrollTop + clientHeight >= scrollHeight - 1 && event.deltaY > 0
      if (atTop || atBottom) {
        event.preventDefault()
      }
    }
    root.addEventListener('wheel', onWheel, { passive: false })
    return () => root.removeEventListener('wheel', onWheel)
  }, [])

  return (
    <div ref={rootRef} className={cn('flex flex-col gap-2', props.className)}>
      {props.children}
    </div>
  )
}

/**
 * Click-to-copy channel or model name inside tag-card popovers.
 * Reserves space for the copy icon so hovering or clicking a long name never
 * resizes a `w-max` popover or shifts truncated text.
 */
export function TagPopoverCopyName(props: {
  text: string
  /** Value written to the clipboard; defaults to `text`. */
  copyValue?: string
  copyable?: boolean
  className?: string
}) {
  const { t } = useTranslation()
  const { copiedText, copyToClipboard } = useCopyToClipboard({
    resetAfterMs: 1200,
  })
  const value = props.copyValue ?? props.text
  const canCopy = props.copyable !== false && value.length > 0
  const copied = canCopy && copiedText === value

  if (!canCopy) {
    return (
      <span className={cn('truncate', props.className)} title={props.text}>
        {props.text}
      </span>
    )
  }

  return (
    <button
      type='button'
      onClick={(event) => {
        event.stopPropagation()
        void copyToClipboard(value)
      }}
      title={copied ? t('Copied') : `${props.text} · ${t('Click to copy')}`}
      className={cn(
        'group/copy hover:text-primary focus-visible:ring-ring/50 inline-flex max-w-full min-w-0 cursor-pointer items-center rounded text-left transition-colors outline-none focus-visible:ring-2',
        props.className
      )}
    >
      <span className='truncate'>{props.text}</span>
      {copied ? (
        <Check
          className='text-success ml-1 size-3 shrink-0'
          aria-hidden='true'
        />
      ) : (
        <Copy
          className='text-muted-foreground/75 group-hover/copy:text-primary ml-1 size-3 shrink-0 opacity-0 transition-opacity group-hover/copy:opacity-100 group-focus-visible/copy:opacity-100'
          aria-hidden='true'
        />
      )}
    </button>
  )
}
