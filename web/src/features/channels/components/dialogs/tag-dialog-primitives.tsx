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
import {
  useEffect,
  useRef,
  useState,
  type ReactElement,
  type ReactNode,
} from 'react'

import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'

const TOOLTIP_DELAY_MS = 100

function findScrollableAncestor(
  target: EventTarget | null,
  boundary: HTMLElement
): HTMLElement | null {
  let node = target instanceof HTMLElement ? target : null
  while (node && node !== boundary) {
    const style = getComputedStyle(node)
    if (
      (style.overflowY === 'auto' || style.overflowY === 'scroll') &&
      node.scrollHeight > node.clientHeight + 1
    ) {
      return node
    }
    node = node.parentElement
  }
  if (boundary.scrollHeight > boundary.clientHeight + 1) return boundary
  return null
}

/**
 * Prevents wheel scrolling inside a bounded list/table container from chaining
 * out to the outer dialog or underlying page when reaching top/bottom or when
 * the container does not overflow.
 */
export function WheelScrollGuard(props: {
  children: ReactNode
  className?: string
  scrollSelector?: string
}) {
  const rootRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    const root = rootRef.current
    if (!root) return

    const onWheel = (event: WheelEvent) => {
      if (event.ctrlKey || event.metaKey) return
      const scroller = props.scrollSelector
        ? root.querySelector<HTMLElement>(props.scrollSelector)
        : findScrollableAncestor(event.target, root)
      if (!scroller) {
        event.preventDefault()
        return
      }
      const maxScrollTop = scroller.scrollHeight - scroller.clientHeight
      if (maxScrollTop <= 1) {
        event.preventDefault()
        return
      }

      let deltaY = event.deltaY
      if (event.deltaMode === WheelEvent.DOM_DELTA_LINE) {
        deltaY *= 16
      } else if (event.deltaMode === WheelEvent.DOM_DELTA_PAGE) {
        deltaY *= scroller.clientHeight
      }

      if (deltaY === 0) {
        if (scroller.scrollWidth <= scroller.clientWidth + 1) {
          event.preventDefault()
        }
        return
      }

      const { scrollTop } = scroller
      if (deltaY < 0 && scrollTop <= 0) {
        event.preventDefault()
        return
      }
      if (deltaY > 0 && scrollTop >= maxScrollTop - 1) {
        if (scrollTop < maxScrollTop) scroller.scrollTop = maxScrollTop
        event.preventDefault()
      }
    }

    root.addEventListener('wheel', onWheel, { passive: false })
    return () => root.removeEventListener('wheel', onWheel)
  }, [props.scrollSelector])

  return (
    <div ref={rootRef} className={props.className}>
      {props.children}
    </div>
  )
}

/**
 * Tooltip that dismisses on capture-phase scroll/wheel so floating bubbles do
 * not drift outside scrollable dialog lists.
 */
export function ScrollSafeTooltip(props: {
  trigger: ReactElement
  triggerChildren?: ReactNode
  content: ReactNode
  contentClassName?: string
  side?: 'top' | 'bottom' | 'left' | 'right'
  sideOffset?: number
}) {
  const [open, setOpen] = useState(false)

  useEffect(() => {
    if (!open) return
    const close = () => setOpen(false)
    window.addEventListener('scroll', close, { capture: true, passive: true })
    window.addEventListener('wheel', close, { capture: true, passive: true })
    return () => {
      window.removeEventListener('scroll', close, { capture: true })
      window.removeEventListener('wheel', close, { capture: true })
    }
  }, [open])

  return (
    <Tooltip open={open} onOpenChange={setOpen}>
      <TooltipTrigger delay={TOOLTIP_DELAY_MS} render={props.trigger}>
        {props.triggerChildren}
      </TooltipTrigger>
      <TooltipContent
        side={props.side ?? 'top'}
        sideOffset={props.sideOffset}
        className={props.contentClassName}
      >
        {props.content}
      </TooltipContent>
    </Tooltip>
  )
}

/**
 * Single-line truncated text that reveals its full text (or custom tooltip) on
 * hover when overflowing (or unconditionally when `alwaysOpen` is true), and
 * closes cleanly on scroll/wheel.
 */
export function TruncatedText(props: {
  text: string
  tooltipText?: string
  className?: string
  side?: 'top' | 'bottom' | 'left' | 'right'
  sideOffset?: number
  alwaysOpen?: boolean
}) {
  const ref = useRef<HTMLSpanElement>(null)
  const [open, setOpen] = useState(false)

  useEffect(() => {
    if (!open) return
    const close = () => setOpen(false)
    window.addEventListener('scroll', close, { capture: true, passive: true })
    window.addEventListener('wheel', close, { capture: true, passive: true })
    return () => {
      window.removeEventListener('scroll', close, { capture: true })
      window.removeEventListener('wheel', close, { capture: true })
    }
  }, [open])

  return (
    <Tooltip
      open={open}
      onOpenChange={(next) => {
        if (next && !props.alwaysOpen) {
          const el = ref.current
          if (!el || el.scrollWidth <= el.clientWidth + 1) return
        }
        setOpen(next)
      }}
    >
      <TooltipTrigger
        delay={TOOLTIP_DELAY_MS}
        render={
          <span
            ref={ref}
            className={cn(
              'inline-block max-w-full min-w-0 truncate align-middle',
              props.className
            )}
          />
        }
      >
        {props.text}
      </TooltipTrigger>
      <TooltipContent
        side={props.side ?? 'top'}
        sideOffset={props.sideOffset}
        className='max-w-xs break-all'
      >
        {props.tooltipText ?? props.text}
      </TooltipContent>
    </Tooltip>
  )
}
