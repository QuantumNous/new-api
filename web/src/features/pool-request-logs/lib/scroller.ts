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
import { useEffect, useState } from 'react'

/** Classes of the elements DataTablePage scrolls the table in. */
const SCROLLER_SELECTOR = '.overflow-auto, .overflow-x-auto'

/** The element that scrolls the log table sideways, if any. */
export function findHorizontalScroller(
  element: Element | null
): HTMLElement | null {
  return element?.parentElement?.closest<HTMLElement>(SCROLLER_SELECTOR) ?? null
}

/**
 * Visible width of the table's scroll area, followed as it resizes, so a
 * panel inside a full-width table row can stay inside the view.
 */
export function useScrollerWidth(
  element: HTMLElement | null
): number | undefined {
  const [width, setWidth] = useState<number>()
  useEffect(() => {
    const scroller = findHorizontalScroller(element)
    if (!scroller) return
    const update = () => setWidth(scroller.clientWidth || undefined)
    update()
    const observer = new ResizeObserver(update)
    observer.observe(scroller)
    return () => observer.disconnect()
  }, [element])
  return width
}
