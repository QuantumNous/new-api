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
import { afterEach, expect, test, vi } from 'vitest'

import { useThemeRadiusPx } from '../theme-radius'

afterEach(() => {
  vi.restoreAllMocks()
  document.body.removeAttribute('data-theme-preset')
  document.body.removeAttribute('data-theme-radius')
})

test('charts and skeletons follow the active preset, square corners and reset without remounting', async () => {
  // jsdom does not resolve var(). Only descendants of the app theme on
  // body should see its preset or an explicit radius preference.
  vi.spyOn(window, 'getComputedStyle').mockImplementation((element) => {
    let radius = '9px'
    if (element.closest('[data-theme-preset="underground"]')) radius = '8px'
    if (element.closest('[data-theme-radius="none"]')) radius = '0px'
    return { borderTopLeftRadius: radius } as CSSStyleDeclaration
  })
  document.body.setAttribute('data-theme-preset', 'underground')
  const { result } = renderHook(() => useThemeRadiusPx())
  expect(result.current).toBe(8)
  await act(async () => {
    document.body.setAttribute('data-theme-radius', 'none')
  })
  expect(result.current).toBe(0)
  await act(async () => {
    document.body.removeAttribute('data-theme-radius')
  })
  expect(result.current).toBe(8)
  await act(async () => {
    document.body.removeAttribute('data-theme-preset')
  })
  expect(result.current).toBe(9)
})
