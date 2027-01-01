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

/** All coordinates are measured once, in the viewport at the start of the drag. */
export type PriorityLine = {
  left: number
  top: number
  width: number
  height: number
}

export type PriorityZone = {
  index: number
  edge: 'start' | 'end' | 'center'
  left: number
  right: number
  top: number
  bottom: number
}

export function createPriorityGrid(slots: { rect: DOMRect }[]) {
  const zones: PriorityZone[] = []
  let singleRow = true
  const edges = slots.map(({ rect }, index) => {
    const previous = slots[index - 1]?.rect
    const next = slots[index + 1]?.rect
    const hasLeft = previous && Math.abs(previous.top - rect.top) < 4
    const hasRight = next && Math.abs(next.top - rect.top) < 4
    if (index > 0 && !hasLeft) singleRow = false

    // The entire column gutter belongs to the card on its right. A row
    // gap has no target, so crossing it can't select a different column.
    const { top, bottom } = rect
    const inset = Math.min(48, rect.width * 0.16)
    const left = hasLeft ? previous.right : rect.left
    zones.push(
      { index, edge: 'start', left, right: rect.left + inset, top, bottom },
      {
        index,
        edge: 'center',
        left: rect.left + inset,
        right: rect.right - inset,
        top,
        bottom,
      },
      {
        index,
        edge: 'end',
        left: rect.right - inset,
        right: rect.right,
        top,
        bottom,
      }
    )

    // A row's last right edge and the next row's first left edge are
    // distinct visual targets, even when their ordering is equivalent.
    const start = hasLeft ? (previous.right + rect.left) / 2 - 2 : rect.left
    const end = hasRight ? (rect.right + next.left) / 2 - 2 : rect.right - 4
    return { start, end }
  })
  return { zones, edges, singleRow }
}

export function priorityZoneAt(
  zones: PriorityZone[],
  x: number,
  y: number,
  previous: PriorityZone | null
) {
  // Ignore tiny reversals when the pointer rides the edge of a join area.
  const next = zones.find(
    (zone) =>
      x >= zone.left && x < zone.right && y >= zone.top && y < zone.bottom
  )
  if (
    next &&
    previous &&
    next.index === previous.index &&
    next.edge !== previous.edge &&
    (next.edge === 'center' || previous.edge === 'center') &&
    x >= previous.left - 4 &&
    x <= previous.right + 4 &&
    y >= previous.top - 4 &&
    y <= previous.bottom + 4
  ) {
    return previous
  }
  return next ?? null
}
