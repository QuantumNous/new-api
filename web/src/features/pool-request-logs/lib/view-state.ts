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
import { createContext, useContext } from 'react'

// Row expansion and the compact list switch live in a context so the cells
// re-render when they change; DataTableRow is memoized on the row object,
// which stays the same.

export type PoolLogsViewState = {
  compact: boolean
  setCompact: (compact: boolean) => void
  isExpanded: (id: number) => boolean
  toggleExpanded: (id: number) => void
}

export const PoolLogsViewContext = createContext<PoolLogsViewState | null>(null)

export function usePoolLogsView(): PoolLogsViewState {
  const value = useContext(PoolLogsViewContext)
  if (!value) {
    throw new Error('usePoolLogsView must be used inside PoolLogsViewProvider')
  }
  return value
}
