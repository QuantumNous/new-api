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
import { act, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { useNow } from '../use-now'

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-12-21T12:00:00Z'))
})

afterEach(() => {
  vi.useRealTimers()
})

test('useNow re-renders with the wall clock on every interval', () => {
  const { result } = renderHook(() => useNow({ intervalMs: 1000 }))
  const start = result.current

  act(() => vi.advanceTimersByTime(3000))

  expect(result.current).toBe(start + 3000)
})

test('useNow keeps a single interval and clears it on unmount', () => {
  const { unmount } = renderHook(() => useNow({ intervalMs: 1000 }))
  expect(vi.getTimerCount()).toBe(1)

  act(() => vi.advanceTimersByTime(5000))
  expect(vi.getTimerCount()).toBe(1)

  unmount()
  expect(vi.getTimerCount()).toBe(0)
})

test('useNow starts no interval and stays at the mount time while disabled', () => {
  const { result } = renderHook(() => useNow({ enabled: false }))
  const start = result.current

  act(() => vi.advanceTimersByTime(5000))

  expect(vi.getTimerCount()).toBe(0)
  expect(result.current).toBe(start)
})

test('useNow reads the clock again as soon as it is enabled, then ticks', () => {
  const { result, rerender } = renderHook(
    ({ enabled }: { enabled: boolean }) => useNow({ enabled }),
    { initialProps: { enabled: false } }
  )
  const mountedAt = result.current
  act(() => vi.advanceTimersByTime(5000))
  expect(result.current).toBe(mountedAt)

  rerender({ enabled: true })
  expect(result.current).toBe(mountedAt + 5000)

  act(() => vi.advanceTimersByTime(1000))
  expect(result.current).toBe(mountedAt + 6000)
  expect(vi.getTimerCount()).toBe(1)
})
