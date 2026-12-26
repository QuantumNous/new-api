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

export interface UseNowOptions {
  /** How often the clock re-renders, in milliseconds. Default 1000. */
  intervalMs?: number
  /** When false no timer runs and the time is read once on mount. Default true. */
  enabled?: boolean
}

/** Current wall-clock time in unix milliseconds, re-rendered every intervalMs. */
export function useNow(options: UseNowOptions = {}): number {
  const intervalMs = options.intervalMs ?? 1000
  const enabled = options.enabled ?? true
  const [now, setNow] = useState(() => Date.now())

  useEffect(() => {
    if (!enabled) return
    setNow(Date.now())
    const timer = window.setInterval(() => setNow(Date.now()), intervalMs)
    return () => window.clearInterval(timer)
  }, [enabled, intervalMs])

  return now
}
