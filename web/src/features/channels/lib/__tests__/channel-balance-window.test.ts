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
import { expect, test } from 'vitest'

import {
  getBalanceWindowPercent,
  getBalanceWindowTone,
} from '../channel-balance'

test.each([
  ['a zero limit', 10, 0, null],
  ['a negative limit', 10, -5, null],
  ['a full window', 50, 50, 100],
  ['one third', 1, 3, 33],
  ['over the limit', 105, 100, 105],
])('getBalanceWindowPercent with %s is %s', (_, used, limit, expected) => {
  expect(getBalanceWindowPercent({ name: 'Weekly', used, limit })).toBe(
    expected
  )
})

test('getBalanceWindowPercent is null without a window', () => {
  expect(getBalanceWindowPercent(undefined)).toBeNull()
  expect(getBalanceWindowPercent(null)).toBeNull()
})

test.each([
  [null, 'neutral'],
  [0, 'info'],
  [79, 'info'],
  [80, 'warning'],
  [94, 'warning'],
  [95, 'danger'],
  [105, 'danger'],
])('getBalanceWindowTone of %s percent is %s', (percent, expected) => {
  expect(getBalanceWindowTone(percent)).toBe(expected)
})
