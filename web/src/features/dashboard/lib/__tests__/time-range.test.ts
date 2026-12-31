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

import { dashboardTimeRange } from '../stats'

test('a rolling day includes the current partial hour and 23 previous hours', () => {
  const end = new Date('2026-01-02T14:37:00Z')
  const start = new Date('2026-01-01T15:00:00Z')
  expect(dashboardTimeRange(1, { end_timestamp: end })).toEqual({
    start_timestamp: start.getTime() / 1000,
    end_timestamp: end.getTime() / 1000,
  })
})

test('a custom start exactly on an hour retains its first bucket even for 24-hour spans', () => {
  const start = new Date('2026-01-01T14:00:00Z')
  const end = new Date('2026-01-02T14:00:00Z')
  expect(
    dashboardTimeRange(1, { start_timestamp: start, end_timestamp: end })
      .start_timestamp
  ).toBe(start.getTime() / 1000)
})
