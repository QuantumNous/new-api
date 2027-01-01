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
  animate,
  type AnimationPlaybackControls,
  type ValueAnimationTransition,
} from 'motion'
import { useReducedMotion } from 'motion/react'
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type PointerEvent,
} from 'react'

import {
  createPriorityGrid,
  priorityZoneAt,
  type PriorityLine,
  type PriorityZone,
} from '../lib/channel-priority-grid'
import {
  previewPriorityDrop,
  type PriorityDrop,
  type PriorityPosition,
} from '../lib/channel-priority-order'
import type { Channel } from '../types'

function scrollParent(element: HTMLElement): HTMLElement {
  let parent = element.parentElement
  while (parent) {
    if (/(auto|scroll)/.test(getComputedStyle(parent).overflowY)) return parent
    parent = parent.parentElement
  }
  return document.documentElement
}

function animateDragTransform(
  element: HTMLElement,
  transform: string,
  transition: ValueAnimationTransition<string>
): AnimationPlaybackControls {
  // Animate the value directly so Motion cannot reapply a DOM transform after
  // cleanup and React's final reorder have restored the row's natural position.
  return animate(
    element.style.transform || 'translate3d(0px, 0px, 0px)',
    transform,
    {
      ...transition,
      onUpdate: (value) => {
        element.style.transform = value
      },
    }
  )
}

type DragOptions = {
  items: Channel[]
  desc: boolean
  enabled: boolean
  scope: string
  begin: () => void
  select: (drop: PriorityDrop | null) => void
  commit: () => Promise<void>
  cancel: () => void
}

export type PriorityFeedback = {
  container: HTMLElement
  id: number
  name: string
  card: boolean
}

type DragSlot = {
  id: number
  element: HTMLElement
  rect: DOMRect
  transform: string
  minHeight: string
  willChange: string
  boxShadow: string
  backgroundColor: string
  x: number
  y: number
}

type DragPoint = {
  pointerId: number
  id: number
  startX: number
  startY: number
  x: number
  y: number
  moved: boolean
  ghost: HTMLElement | null
  overlay: HTMLElement | null
  insertion: HTMLElement | null
  line: PriorityLine | null
  drop: PriorityDrop | null
  source: HTMLElement
  opacity: string
  outline: string
  scroller: HTMLElement
  scrollBounds: DOMRect
  rootBounds: DOMRect
  target: string
  slots: DragSlot[]
  slotsByID: Map<number, DragSlot>
  items: Channel[]
  ordered: Channel[]
  grid: ReturnType<typeof createPriorityGrid> | null
  zone: PriorityZone | null
  hitTarget: number | null
  scrollTop: number
  scrollLeft: number
  lastFrame: number
  commit: boolean
}

function cardDrop(
  current: DragPoint,
  zone: PriorityZone | null,
  desc: boolean
): PriorityDrop | null {
  const previous = current.zone
  current.zone = zone
  if (!zone) {
    current.hitTarget = null
    return null
  }
  let { index, edge } = zone
  if (current.grid?.singleRow) {
    // A sliding card can occupy the original source slot in a single row.
    if (index !== previous?.index) {
      const occupant = current.ordered[index]
      if (occupant && occupant.id !== current.id) {
        current.hitTarget = occupant.id
      }
    }
  } else {
    // The source itself is excluded. Only its left gutter can still hit
    // this index, and that gutter touches the preceding card.
    if (current.slots[index].id === current.id && edge === 'start') {
      index--
      edge = 'end'
    }
    current.hitTarget = current.slots[index]?.id ?? null
  }
  if (current.hitTarget === null || current.hitTarget === current.id) {
    return null
  }
  let position: PriorityPosition = 'same'
  if (edge !== 'center') {
    position = (edge === 'start') === desc ? 'before' : 'after'
  }
  return { id: current.id, target_id: current.hitTarget, position }
}

function tableDrop(
  current: DragPoint,
  x: number,
  y: number,
  desc: boolean
): PriorityDrop | null {
  let closest: DragSlot | undefined
  let distance = Infinity
  for (const slot of current.slots) {
    const dx = x - slot.rect.left - slot.rect.width / 2
    const dy = y - slot.rect.top - slot.rect.height / 2
    const squared = dx * dx + dy * dy
    if (squared < distance) {
      closest = slot
      distance = squared
    }
  }
  if (!closest || closest.id === current.id) return null
  const { rect, id } = closest
  if (
    x < rect.left - 8 ||
    x > rect.right + 8 ||
    y < rect.top - 8 ||
    y > rect.bottom + 8
  ) {
    return null
  }
  const edge = Math.min(10, rect.height * 0.18)
  const leading = desc ? 'before' : 'after'
  const trailing = desc ? 'after' : 'before'
  let start = rect.top + edge
  let end = rect.bottom - edge
  if (current.drop?.target_id === id) {
    start += current.drop.position === leading ? 3 : -3
    end += current.drop.position === trailing ? -3 : 3
  }
  let position: PriorityPosition = 'same'
  if (y < start) position = leading
  else if (y > end) position = trailing
  return { id: current.id, target_id: id, position }
}

/** The gesture keeps React rows and DOM order fixed. Only transforms change. */
export function useChannelPriorityDrag(options: DragOptions) {
  const root = useRef<HTMLDivElement>(null)
  const point = useRef<DragPoint | null>(null)
  const [feedback, setFeedback] = useState<PriorityFeedback | null>(null)
  const frame = useRef<number | undefined>(undefined)
  const released = useRef<DragPoint | null>(null)
  const landing = useRef<AnimationPlaybackControls | null>(null)
  const animations = useRef(new Map<HTMLElement, AnimationPlaybackControls>())
  const latest = useRef(options)
  latest.current = options
  const reduced = useReducedMotion()
  const transition = useMemo(
    () =>
      reduced
        ? { duration: 0 }
        : { type: 'spring' as const, stiffness: 450, damping: 38 },
    [reduced]
  )

  const clearVisuals = useCallback((current: DragPoint) => {
    current.overlay?.remove()
    setFeedback(null)
    current.source.style.opacity = current.opacity
    current.source.style.outline = current.outline
    for (const slot of current.slots) {
      animations.current.get(slot.element)?.stop()
      Object.assign(slot.element.style, {
        transform: slot.transform,
        minHeight: slot.minHeight,
        willChange: slot.willChange,
        boxShadow: slot.boxShadow,
        backgroundColor: slot.backgroundColor,
      })
      delete slot.element.dataset.priorityDrop
    }
    animations.current.clear()
    if (root.current) delete root.current.dataset.priorityDragging
    released.current = null
  }, [])

  const preview = useCallback(
    (current: DragPoint, drop: PriorityDrop | null, settling = false) => {
      const ordered = drop
        ? previewPriorityDrop(current.items, drop, latest.current.desc)
        : current.items
      current.ordered = ordered
      current.drop = drop
      if (current.ghost) {
        current.ghost.style.outline =
          drop && drop.position !== 'same'
            ? '1px solid var(--warning)'
            : '1px solid var(--primary)'
      }
      const targetPriority =
        current.items.find((item) => item.id === drop?.target_id)?.priority ?? 0
      current.line = null
      if (drop && drop.position !== 'same') {
        // A tier can straddle a row break. Show the real outer boundary,
        // since a new priority can never split equal-priority channels.
        const before = (drop.position === 'before') === latest.current.desc
        const inTier = (item: Channel) =>
          item.id !== current.id && (item.priority ?? 0) === targetPriority
        let index = current.items.findIndex(inTier)
        if (!before) {
          for (let i = index + 1; i < current.items.length; i++) {
            if (inTier(current.items[i])) index = i
          }
        }
        if (current.grid?.singleRow) {
          index = ordered.findIndex((item) => item.id === current.id)
        }
        const rect = current.slots[index]?.rect
        if (rect && current.grid) {
          const edge = current.grid.edges[index]
          current.line = {
            left: before ? edge.start : edge.end,
            top: rect.top,
            width: 4,
            height: rect.height,
          }
        } else if (rect) {
          current.line = {
            left: rect.left,
            top: (before ? rect.top : rect.bottom) - 2,
            width: rect.width,
            height: 4,
          }
        }
      }
      for (const [index, item] of ordered.entries()) {
        const slot = current.slotsByID.get(item.id)
        const destination = current.slots[index]?.rect
        if (!slot || !destination) continue
        const joining =
          drop?.position === 'same' &&
          item.id !== current.id &&
          (item.priority ?? 0) === targetPriority
        if (joining) slot.element.dataset.priorityDrop = 'same'
        else delete slot.element.dataset.priorityDrop
        slot.element.style.boxShadow = joining
          ? 'inset 0 0 0 2px var(--primary)'
          : slot.boxShadow
        slot.element.style.backgroundColor = joining
          ? 'color-mix(in srgb, var(--primary) 8%, var(--card))'
          : slot.backgroundColor
        const x = destination.left - slot.rect.left
        const y = destination.top - slot.rect.top
        // Keep rows fixed under the pointer until release. A single strip
        // of cards can still slide sideways without crossing a row break.
        if (!current.grid?.singleRow && !settling) continue
        if (slot.x === x && slot.y === y) continue
        slot.x = x
        slot.y = y
        const transform = `translate3d(${x}px, ${y}px, 0)`
        animations.current.get(slot.element)?.stop()
        if (item.id === current.id) {
          if (current.grid?.singleRow) slot.element.style.transform = transform
        } else if (transition.duration === 0) {
          slot.element.style.transform = transform
        } else {
          animations.current.set(
            slot.element,
            animateDragTransform(slot.element, transform, transition)
          )
        }
      }
    },
    [transition]
  )

  const stop = useCallback(
    (commit = false) => {
      const current = point.current
      if (!current) {
        if (released.current && !commit) {
          released.current.commit = false
          landing.current?.complete()
        }
        return
      }
      point.current = null
      if (frame.current !== undefined) cancelAnimationFrame(frame.current)
      frame.current = undefined
      if (root.current?.hasPointerCapture(current.pointerId)) {
        root.current.releasePointerCapture(current.pointerId)
      }
      if (!current.moved || !current.ghost) return
      current.commit = commit && !!current.target
      released.current = current
      if (transition.duration === 0 || !current.commit) {
        clearVisuals(current)
        if (current.commit) void latest.current.commit()
        else latest.current.cancel()
        return
      }
      if (current.overlay) current.overlay.hidden = true
      current.source.style.opacity = current.opacity
      current.source.style.outline = current.outline
      preview(current, current.drop, true)
      const source = current.slotsByID.get(current.id)
      if (!source) {
        clearVisuals(current)
        latest.current.cancel()
        return
      }
      landing.current = animateDragTransform(
        current.source,
        `translate3d(${source.x}px, ${source.y}px, 0)`,
        {
          ...transition,
          onComplete: () => {
            clearVisuals(current)
            // Commit changes React's order exactly once, after the visual landing.
            if (current.commit) void latest.current.commit()
            else latest.current.cancel()
          },
        }
      )
    },
    [clearVisuals, preview, transition]
  )

  const tick = useCallback(
    (time: number) => {
      frame.current = undefined
      const current = point.current
      if (!current || !root.current) return
      if (!current.moved) {
        if (
          Math.hypot(current.x - current.startX, current.y - current.startY) <=
          4
        ) {
          return
        }
        // Batch every layout read before adding the ghost or writing styles.
        const elements = [
          ...root.current.querySelectorAll<HTMLElement>(
            '[data-sortable-id^="channel:"]'
          ),
        ]
        current.slots = elements.map((element) => ({
          id: Number(element.dataset.sortableId?.split(':')[1]),
          element,
          rect: element.getBoundingClientRect(),
          transform: element.style.transform,
          minHeight: element.style.minHeight,
          willChange: element.style.willChange,
          boxShadow: element.style.boxShadow,
          backgroundColor: element.style.backgroundColor,
          x: 0,
          y: 0,
        }))
        current.slotsByID = new Map(
          current.slots.map((slot) => [slot.id, slot])
        )
        const origin = current.slotsByID.get(current.id)?.rect
        if (!origin) return
        if (current.source.tagName !== 'TR') {
          current.grid = createPriorityGrid(current.slots)
        }
        current.scrollBounds = current.scroller.getBoundingClientRect()
        current.rootBounds = root.current.getBoundingClientRect()
        current.scrollTop = current.scroller.scrollTop
        current.scrollLeft = current.scroller.scrollLeft
        current.moved = true
        latest.current.begin()

        const ghost = document.createElement('div')
        ghost.dataset.originX = String(origin.left)
        ghost.dataset.originY = String(origin.top)
        Object.assign(ghost.style, {
          position: 'absolute',
          left: '0',
          top: '0',
          margin: '0',
          width: '300px',
          maxWidth: 'calc(100vw - 16px)',
          pointerEvents: 'none',
          background: 'var(--card)',
          borderRadius: 'var(--radius)',
          boxShadow: '0 12px 28px #0003',
          outline: '1px solid var(--primary)',
          overflow: 'hidden',
          willChange: 'transform',
        })
        const overlay = document.createElement('div')
        Object.assign(overlay.style, {
          position: 'fixed',
          inset: '0',
          overflow: 'hidden',
          pointerEvents: 'none',
          zIndex: '1000',
        })
        overlay.setAttribute('aria-hidden', 'true')
        overlay.inert = true
        const insertion = document.createElement('div')
        insertion.dataset.priorityInsertion = ''
        insertion.hidden = true
        Object.assign(insertion.style, {
          position: 'absolute',
          left: '0',
          top: '0',
          background: 'var(--warning)',
          borderRadius: 'var(--radius-xs)',
          boxShadow: '0 0 0 2px var(--background)',
          pointerEvents: 'none',
        })
        overlay.append(insertion, ghost)
        document.body.append(overlay)
        current.insertion = insertion
        setFeedback({
          container: ghost,
          card: !!current.grid,
          id: current.id,
          // Use the displayed name so a masked channel stays masked.
          name:
            current.source.querySelector('[data-column-id="name"]')
              ?.textContent ?? '',
        })
        current.overlay = overlay
        current.ghost = ghost
        for (const slot of current.slots) {
          slot.element.style.willChange = 'transform'
          if (slot.element.tagName !== 'TR') {
            slot.element.style.minHeight = `${slot.rect.height}px`
          }
        }
        current.source.style.opacity = '0.2'
        if (!current.grid) {
          current.source.style.outline = '2px dashed var(--primary)'
        }
        root.current.dataset.priorityDragging = 'true'
      }
      // No geometry reads, sorting or React table updates in the pointer frame.
      const scrollBefore = current.scroller.scrollTop
      const bounds = current.scrollBounds
      const elapsed = current.lastFrame
        ? Math.min(32, time - current.lastFrame)
        : 16
      current.lastFrame = time
      const withinX = current.x >= bounds.left && current.x <= bounds.right
      const withinY = current.y >= bounds.top && current.y <= bounds.bottom
      if (current.grid && withinX && withinY) {
        const margin = Math.min(56, bounds.height / 4)
        const top = Math.max(0, bounds.top + margin - current.y)
        const bottom = Math.max(0, current.y - bounds.bottom + margin)
        if (margin && (top || bottom)) {
          current.scroller.scrollTop +=
            ((bottom - top) / margin) * elapsed * 0.6
        }
      } else if (!current.grid && withinX) {
        if (current.y < bounds.top + 32) {
          current.scroller.scrollTop -= elapsed * 0.45
        } else if (current.y > bounds.bottom - 32) {
          current.scroller.scrollTop += elapsed * 0.45
        }
      }
      const scrollX = current.scroller.scrollLeft - current.scrollLeft
      const scrollY = current.scroller.scrollTop - current.scrollTop
      const pointerX = current.x + scrollX
      const pointerY = current.y + scrollY
      const inside =
        current.x >= current.rootBounds.left &&
        current.x <= current.rootBounds.right &&
        current.y >= current.rootBounds.top &&
        current.y <= current.rootBounds.bottom
      let next: PriorityDrop | null = null
      if (current.grid) {
        const source = current.slotsByID.get(current.id)?.rect
        const onSource =
          !current.grid.singleRow &&
          source &&
          pointerX >= source.left &&
          pointerX <= source.right &&
          pointerY >= source.top &&
          pointerY <= source.bottom
        const zone =
          inside && withinX && withinY && !onSource
            ? priorityZoneAt(
                current.grid.zones,
                pointerX,
                pointerY,
                current.zone
              )
            : null
        next = cardDrop(current, zone, latest.current.desc)
      } else if (inside) {
        next = tableDrop(current, pointerX, pointerY, latest.current.desc)
      }
      const key = next ? `${next.target_id}:${next.position}` : ''
      if (key !== current.target) {
        current.target = key
        preview(current, next)
        latest.current.select(next)
      }
      if (current.ghost) {
        let left = current.x + 16
        let top = current.y - 132
        let above = false
        if (current.grid) {
          const target = current.zone && current.slots[current.zone.index].rect
          // Anchor outside the card without measuring the translated text
          // on each frame. Keep the target name and insertion mark visible.
          if (target && target.top - scrollY >= 144) {
            left = current.x - 150
            top = target.top - scrollY - 12
            above = true
          } else if (
            target &&
            target.bottom - scrollY <= window.innerHeight - 144
          ) {
            left = current.x - 150
            top = target.bottom - scrollY + 12
          } else {
            if (current.x > window.innerWidth - 316 && current.x > 316) {
              left = current.x - 316
            }
            if (top < 8) top = current.y + 20
          }
        }
        left = Math.max(8, Math.min(left, window.innerWidth - 308))
        if (!above) top = Math.max(8, Math.min(top, window.innerHeight - 148))
        current.ghost.style.transform = `translate3d(${left}px, ${top}px, 0)${above ? ' translateY(-100%)' : ''}`
      }
      if (current.insertion) {
        const line = current.line
        current.insertion.hidden = !line
        if (line) {
          const left = Math.max(line.left - scrollX, bounds.left)
          const right = Math.min(line.left + line.width - scrollX, bounds.right)
          const top = current.grid
            ? Math.max(line.top - scrollY, bounds.top)
            : line.top - scrollY
          const bottom = current.grid
            ? Math.min(line.top + line.height - scrollY, bounds.bottom)
            : top + line.height
          current.insertion.hidden = right <= left || bottom <= top
          Object.assign(current.insertion.style, {
            transform: `translate3d(${left}px, ${top}px, 0)`,
            width: `${right - left}px`,
            height: `${bottom - top}px`,
          })
        }
      }
      // Idle pointers do not run a perpetual frame loop. Continue only to scroll.
      if (current.scroller.scrollTop !== scrollBefore) {
        frame.current = requestAnimationFrame(tick)
      }
    },
    [preview]
  )

  const start = useCallback(
    (event: PointerEvent<HTMLButtonElement>, id: number) => {
      if (
        !latest.current.enabled ||
        point.current ||
        released.current ||
        event.button !== 0
      ) {
        return
      }
      const source = root.current?.querySelector<HTMLElement>(
        `[data-sortable-id="channel:${id}"]`
      )
      if (!source || !root.current) return
      event.preventDefault()
      event.currentTarget.focus({ preventScroll: true })
      point.current = {
        pointerId: event.pointerId,
        id,
        startX: event.clientX,
        startY: event.clientY,
        x: event.clientX,
        y: event.clientY,
        moved: false,
        ghost: null,
        overlay: null,
        insertion: null,
        line: null,
        drop: null,
        source,
        opacity: source.style.opacity,
        outline: source.style.outline,
        scroller: scrollParent(source),
        scrollBounds: new DOMRect(),
        rootBounds: new DOMRect(),
        target: '',
        slots: [],
        slotsByID: new Map(),
        items: latest.current.items,
        ordered: latest.current.items,
        grid: null,
        zone: null,
        hitTarget: null,
        scrollTop: 0,
        scrollLeft: 0,
        lastFrame: 0,
        commit: false,
      }
      root.current.setPointerCapture(event.pointerId)
    },
    []
  )

  const keyDown = useCallback(
    (event: KeyboardEvent<HTMLButtonElement>, id: number) => {
      if (event.key === 'Escape') {
        stop()
        latest.current.cancel()
        return
      }
      if (!latest.current.enabled || point.current || released.current) return
      const index = latest.current.items.findIndex((item) => item.id === id)
      let delta = 0
      if (event.key === 'ArrowLeft' || event.key === 'ArrowUp') delta = -1
      if (event.key === 'ArrowRight' || event.key === 'ArrowDown') delta = 1
      if (!delta) return
      event.preventDefault()
      const target = latest.current.items[index + delta]
      if (!target) return
      latest.current.begin()
      latest.current.select({
        id,
        target_id: target.id,
        position: delta < 0 === latest.current.desc ? 'before' : 'after',
      })
      void latest.current.commit()
    },
    [stop]
  )

  useEffect(() => {
    stop()
  }, [options.scope, options.enabled, stop])
  useEffect(() => {
    const cancel = () => stop()
    const key = (event: globalThis.KeyboardEvent) => {
      if (event.key === 'Escape') cancel()
    }
    window.addEventListener('blur', cancel)
    window.addEventListener('resize', cancel)
    window.addEventListener('keydown', key)
    return () => {
      window.removeEventListener('blur', cancel)
      window.removeEventListener('resize', cancel)
      window.removeEventListener('keydown', key)
      if (frame.current !== undefined) cancelAnimationFrame(frame.current)
      if (released.current) released.current.commit = false
      landing.current?.stop()
      if (point.current) clearVisuals(point.current)
      if (released.current) clearVisuals(released.current)
      point.current = null
    }
  }, [clearVisuals, stop])

  return {
    root,
    feedback,
    start,
    keyDown,
    rootEvents: {
      onScrollCapture: () => {
        if (point.current?.grid && frame.current === undefined) {
          frame.current = requestAnimationFrame(tick)
        }
      },
      onPointerMove: (event: PointerEvent<HTMLDivElement>) => {
        if (point.current?.pointerId !== event.pointerId) return
        point.current.x = event.clientX
        point.current.y = event.clientY
        if (frame.current === undefined) {
          frame.current = requestAnimationFrame(tick)
        }
      },
      onPointerUp: (event: PointerEvent<HTMLDivElement>) => {
        if (point.current?.pointerId !== event.pointerId) return
        point.current.x = event.clientX
        point.current.y = event.clientY
        if (frame.current !== undefined) cancelAnimationFrame(frame.current)
        tick(performance.now())
        stop(true)
      },
      onPointerCancel: () => {
        if (point.current) stop()
      },
      onLostPointerCapture: () => {
        if (point.current) stop()
      },
    },
  }
}
