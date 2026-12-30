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
  extractMappingSourceModels,
  extractModelMappingCandidates,
  extractRedirectModels,
  findExposedTargetModels,
  findMissingModelsInMapping,
  isModelMappingValue,
  parseModelMapping,
  summarizeModelMappingCandidates,
  validateModelMappingJson,
} from '../model-mapping-validation'

test('isModelMappingValue accepts strings and arrays of strings only', () => {
  expect(isModelMappingValue('upstream')).toBe(true)
  expect(isModelMappingValue([])).toBe(true)
  expect(isModelMappingValue(['a', 'b'])).toBe(true)
  expect(isModelMappingValue('')).toBe(true)

  expect(isModelMappingValue(1)).toBe(false)
  expect(isModelMappingValue(null)).toBe(false)
  expect(isModelMappingValue(undefined)).toBe(false)
  expect(isModelMappingValue({})).toBe(false)
  expect(isModelMappingValue(true)).toBe(false)
  expect(isModelMappingValue(['a', null])).toBe(false)
  expect(isModelMappingValue(['a', 1])).toBe(false)
  expect(isModelMappingValue([['a']])).toBe(false)
})

test('parseModelMapping returns null for non-object or invalid values', () => {
  expect(parseModelMapping('')).toEqual({})
  expect(parseModelMapping('   ')).toEqual({})
  expect(parseModelMapping('{"a":"b","c":["d","e"]}')).toEqual({
    a: 'b',
    c: ['d', 'e'],
  })

  expect(parseModelMapping('not json')).toBeNull()
  expect(parseModelMapping('null')).toBeNull()
  expect(parseModelMapping('[]')).toBeNull()
  expect(parseModelMapping('"text"')).toBeNull()
  expect(parseModelMapping('{"a":1}')).toBeNull()
  expect(parseModelMapping('{"a":null}')).toBeNull()
  expect(parseModelMapping('{"a":["b",null]}')).toBeNull()
  expect(parseModelMapping('{"a":{}}')).toBeNull()
})

test('parseModelMapping keeps __proto__ as an ordinary key', () => {
  const parsed = parseModelMapping('{"__proto__":["up-a","up-b"]}')
  expect(parsed).not.toBeNull()
  expect(Object.keys(parsed as object)).toEqual(['__proto__'])
  expect(Object.entries(parsed as object)).toEqual([
    ['__proto__', ['up-a', 'up-b']],
  ])
})

test('string candidates are trimmed and array candidates keep their raw names', () => {
  expect(extractModelMappingCandidates(' up ')).toEqual(['up'])
  expect(extractModelMappingCandidates('   ')).toEqual([])
  expect(extractModelMappingCandidates('')).toEqual([])
  expect(extractModelMappingCandidates([' b ', 'a', '', '  ', 'b'])).toEqual([
    ' b ',
    'a',
    '  ',
    'b',
  ])
  expect(extractModelMappingCandidates([])).toEqual([])
  expect(extractModelMappingCandidates([''])).toEqual([])
})

test('summary shows the first candidate plus the remaining count', () => {
  expect(summarizeModelMappingCandidates([])).toBe('')
  expect(summarizeModelMappingCandidates(['a'])).toBe('a')
  expect(summarizeModelMappingCandidates(['a', 'b'])).toBe('a +1')
  expect(summarizeModelMappingCandidates(['a', 'b', 'c'])).toBe('a +2')
})

test('source models only count keys with at least one effective candidate', () => {
  const mapping = JSON.stringify({
    alias: ['a', 'b'],
    plain: 'c',
    empty: [],
    blankStrings: ['', ''],
    ' padded ': [' d '],
    spaces: ['   '],
  })
  expect(extractMappingSourceModels(mapping)).toEqual([
    'alias',
    'plain',
    'padded',
    'spaces',
  ])
  expect(extractMappingSourceModels('{"empty":[]}')).toEqual([])
  expect(extractMappingSourceModels('invalid')).toEqual([])
})

test('redirect models flatten and deduplicate every candidate', () => {
  const mapping = JSON.stringify({
    one: ['a', 'b'],
    two: ['b', 'c', ''],
    three: 'd',
    empty: [],
  })
  expect(extractRedirectModels(mapping)).toEqual(['a', 'b', 'c', 'd'])
  expect(extractRedirectModels('{"empty":[],"blanks":[""]}')).toEqual([])
})

test('missing source models skip empty candidate lists', () => {
  const mapping = JSON.stringify({
    present: ['a', 'b'],
    missing: ['x'],
    empty: [],
  })
  expect(findMissingModelsInMapping(mapping, ['present'])).toEqual(['missing'])
  expect(findMissingModelsInMapping('{"empty":[]}', [])).toEqual([])
  expect(findMissingModelsInMapping('{"bad":[null]}', [])).toEqual([])
})

test('validateModelMappingJson accepts string and string-array values', () => {
  expect(validateModelMappingJson('')).toEqual({ valid: true })
  expect(validateModelMappingJson('{"a":"b"}')).toEqual({ valid: true })
  expect(validateModelMappingJson('{"a":["b","c"]}')).toEqual({ valid: true })
  expect(validateModelMappingJson('{"a":[]}')).toEqual({ valid: true })

  for (const invalid of [
    '{"a":1}',
    '{"a":null}',
    '{"a":{}}',
    '{"a":[null]}',
    '{"a":["b",1]}',
    '{"a":[["b"]]}',
  ]) {
    expect(validateModelMappingJson(invalid)).toEqual({
      valid: false,
      error: 'Model mapping values must be strings or arrays of strings',
    })
  }

  expect(validateModelMappingJson('[]')).toEqual({
    valid: false,
    error: 'Model mapping must be a valid JSON object',
  })
  expect(validateModelMappingJson('{')).toEqual({
    valid: false,
    error: 'Model mapping must be valid JSON format',
  })
})

test('exposed target models include all candidates but nothing for empty arrays', () => {
  const mapping = JSON.stringify({
    alias: ['a', 'b'],
    single: 'c',
    empty: [],
  })
  expect(findExposedTargetModels(mapping, ['a', 'c', 'd'])).toEqual(['a', 'c'])
  expect(findExposedTargetModels('{"empty":[]}', ['a'])).toEqual([])
})
