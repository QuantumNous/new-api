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

import { getTokensPerSecond } from '../format'

describe('getTokensPerSecond', () => {
  it('excludes TTFT from streamed decode throughput', () => {
    expect(
      getTokensPerSecond(
        { completion_tokens: 377, use_time: 2, is_stream: true },
        { frt: 970 }
      )
    ).toBeCloseTo(377 / 1.03, 6)
  })

  it('falls back to total duration when frt is missing or unusable', () => {
    expect(
      getTokensPerSecond(
        { completion_tokens: 377, use_time: 2, is_stream: true },
        null
      )
    ).toBe(188.5)
    expect(
      getTokensPerSecond(
        { completion_tokens: 377, use_time: 2, is_stream: true },
        { frt: 2000 }
      )
    ).toBe(188.5)
    expect(
      getTokensPerSecond(
        { completion_tokens: 377, use_time: 2, is_stream: false },
        { frt: 500 }
      )
    ).toBe(188.5)
  })

  it('returns null without usable tokens or duration', () => {
    expect(
      getTokensPerSecond(
        { completion_tokens: 0, use_time: 2, is_stream: true },
        { frt: 500 }
      )
    ).toBeNull()
    expect(
      getTokensPerSecond(
        { completion_tokens: 377, use_time: 0, is_stream: true },
        { frt: 0 }
      )
    ).toBeNull()
  })
})
