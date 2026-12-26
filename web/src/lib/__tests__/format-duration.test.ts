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

import { formatDurationSeconds } from '../format'

const t = (key: string) => key

test.each([
  ['undefined', undefined],
  ['null', null],
  ['zero', 0],
  ['negative', -1],
  ['not a number', Number.NaN],
])('formatDurationSeconds writes %s seconds as -', (_, seconds) => {
  expect(formatDurationSeconds(seconds, t)).toBe('-')
})

test('formatDurationSeconds drops the leading unit once it is zero and floors the rest', () => {
  expect(formatDurationSeconds(3600, t)).toBe('1h 0m')
  expect(formatDurationSeconds(3661, t)).toBe('1h 1m')
  expect(formatDurationSeconds(65, t)).toBe('1m 5s')
  expect(formatDurationSeconds(59, t)).toBe('59s')
  expect(formatDurationSeconds(59.9, t)).toBe('59s')
})

test('formatDurationSeconds takes the unit labels from the translator', () => {
  const labels: Record<string, string> = { h: '小时', m: '分钟', s: '秒' }
  expect(formatDurationSeconds(3665, (key) => labels[key])).toBe('1小时 1分钟')
})
