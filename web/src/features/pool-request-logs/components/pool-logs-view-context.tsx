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
import { useCallback, useMemo, useState, type ReactNode } from 'react'

import { PoolLogsViewContext, type PoolLogsViewState } from '../lib/view-state'

function readCompact(storageKey: string): boolean {
  try {
    return window.localStorage.getItem(storageKey) === 'true'
  } catch {
    return false
  }
}

export function PoolLogsViewProvider(props: {
  compactStorageKey: string
  children: ReactNode
}) {
  const storageKey = props.compactStorageKey
  const [compact, setCompactState] = useState(() => readCompact(storageKey))
  const [expanded, setExpanded] = useState<ReadonlySet<number>>(new Set())

  const setCompact = useCallback(
    (next: boolean) => {
      setCompactState(next)
      try {
        window.localStorage.setItem(storageKey, String(next))
      } catch {
        // Storage can be unavailable in private mode; the switch still works.
      }
    },
    [storageKey]
  )

  const toggleExpanded = useCallback((id: number) => {
    setExpanded((current) => {
      const next = new Set(current)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }, [])

  const value = useMemo<PoolLogsViewState>(
    () => ({
      compact,
      setCompact,
      isExpanded: (id) => expanded.has(id),
      toggleExpanded,
    }),
    [compact, setCompact, expanded, toggleExpanded]
  )

  return (
    <PoolLogsViewContext.Provider value={value}>
      {props.children}
    </PoolLogsViewContext.Provider>
  )
}
