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
import type { TFunction } from 'i18next'
import { describe, expect, test } from 'vitest'

import {
  getApiKeyFormDefaultValues,
  getApiKeyFormSchema,
  parseTokenCountInput,
} from '../api-key-form'

const t = ((key: string, options?: Record<string, unknown>) => {
  let result = key
  if (options) {
    for (const [name, value] of Object.entries(options)) {
      result = result.replaceAll(`{{${name}}}`, String(value))
    }
  }
  return result
}) as TFunction

describe('parseTokenCountInput', () => {
  test.each([
    ['1', 1],
    ['10', 10],
    ['100', 100],
    ['101', 101],
    ['0', 0],
    [' 42 ', 42],
  ])('parses plain safe integer string %j to %s', (input, expected) => {
    expect(parseTokenCountInput(input)).toBe(expected)
  })

  test.each([
    ['empty string', ''],
    ['whitespace only', '   '],
    ['negative integer', '-5'],
    ['explicit plus sign', '+5'],
    ['decimal', '1.5'],
    ['scientific notation', '1e5'],
    ['scientific notation within range', '1e2'],
    ['overlong digit string', '99999999999999999999999'],
    ['unsafe integer', '9007199254740992'],
    ['overflow to infinity', '9'.repeat(400)],
  ])('returns NaN for invalid raw input (%s: %j)', (_label, input) => {
    expect(Number.isNaN(parseTokenCountInput(input))).toBe(true)
  })
})

describe('API key tokenCount validation', () => {
  test.each([
    [1, 1],
    [10, 10],
    [100, 100],
    ['1', 1],
    ['100', 100],
  ])(
    'accepts valid integer tokenCount %j and normalizes to %s',
    (tokenCount, expected) => {
      const result = getApiKeyFormSchema(t).safeParse({
        ...getApiKeyFormDefaultValues(false),
        name: 'valid-key',
        tokenCount,
      })

      expect(result.success).toBe(true)
      if (!result.success) return
      expect(result.data.tokenCount).toBe(expected)
    }
  )

  test.each([
    ['zero', 0],
    ['negative', -1],
    ['decimal', 1.5],
    ['above max', 101],
    ['large number', 1000],
    ['scientific notation overflow', 1e21],
    ['unsafe integer', Number.MAX_SAFE_INTEGER + 1],
    ['overlong digit string', '99999999999999999999999'],
    ['scientific notation string', '1e5'],
    ['empty string', ''],
    ['infinity', Number.POSITIVE_INFINITY],
    ['NaN', Number.NaN],
    ['undefined', undefined],
  ])('rejects invalid tokenCount (%s)', (_label, tokenCount) => {
    const result = getApiKeyFormSchema(t).safeParse({
      ...getApiKeyFormDefaultValues(false),
      name: 'invalid-key',
      tokenCount,
    })

    expect(result.success).toBe(false)
    if (result.success) return
    expect(result.error.issues[0]?.path).toEqual(['tokenCount'])
    expect(result.error.issues[0]?.message).toBe(
      'Count must be between 1 and 100'
    )
  })
})
