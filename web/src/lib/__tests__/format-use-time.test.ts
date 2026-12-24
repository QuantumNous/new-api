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
import { describe, expect, it } from 'vitest'

import { formatUseTime } from '../format'

describe('formatUseTime', () => {
  it('keeps sub-minute decimal formatting', () => {
    expect(formatUseTime(59.9)).toBe('59.9s')
  })

  it('rounds total seconds before splitting minutes and seconds', () => {
    expect(formatUseTime(119.999)).toBe('2m 0s')
    expect(formatUseTime(125.4)).toBe('2m 5s')
    expect(formatUseTime(61.2)).toBe('1m 1s')
  })
})
