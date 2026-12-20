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
import { describe, expect, test } from 'vitest'

import {
  deriveModelMappingPairs,
  mergeModelMappingPairs,
  mergeModelMappingPairsDetailed,
} from '../model-mapping-rules'

describe('deriveModelMappingPairs', () => {
  test('stripping one of several suffixes from upstream names yields request-to-upstream pairs and skips unchanged models', () => {
    expect(
      deriveModelMappingPairs(
        [' gpt-4o-all ', 'claude-sonnet-latest', 'o3', 'gpt-4o-all'],
        'upstream',
        { type: 'strip-suffix', values: '-all, -latest' }
      )
    ).toEqual({
      pairs: [
        { from: 'gpt-4o', to: 'gpt-4o-all' },
        { from: 'claude-sonnet', to: 'claude-sonnet-latest' },
      ],
      unchanged: ['o3'],
      conflicts: [],
    })
  })

  test('stripping a vendor prefix reports models that collapse onto the same request name', () => {
    expect(
      deriveModelMappingPairs(
        ['openai/gpt-4o', 'azure/gpt-4o', 'anthropic/claude'],
        'upstream',
        { type: 'strip-prefix', values: 'openai/,azure/, anthropic/' }
      )
    ).toEqual({
      pairs: [
        { from: 'gpt-4o', to: 'openai/gpt-4o' },
        { from: 'claude', to: 'anthropic/claude' },
      ],
      unchanged: [],
      conflicts: ['azure/gpt-4o'],
    })
  })

  test('request names derive upstream names by adding an affix or replacing text', () => {
    expect(
      deriveModelMappingPairs(['gemini-2.5-flash'], 'request', {
        type: 'add-suffix',
        value: '-all',
      }).pairs
    ).toEqual([{ from: 'gemini-2.5-flash', to: 'gemini-2.5-flash-all' }])
    expect(
      deriveModelMappingPairs(['gpt-4o'], 'request', {
        type: 'add-prefix',
        value: 'openai/',
      }).pairs
    ).toEqual([{ from: 'gpt-4o', to: 'openai/gpt-4o' }])
    expect(
      deriveModelMappingPairs(['claude-3.5-sonnet'], 'upstream', {
        type: 'replace',
        find: '.',
        replaceWith: '-',
      }).pairs
    ).toEqual([{ from: 'claude-3-5-sonnet', to: 'claude-3.5-sonnet' }])
  })

  test('an empty replace search or an affix that strips the whole name produces no pair', () => {
    expect(
      deriveModelMappingPairs(['gpt-4o'], 'request', {
        type: 'replace',
        find: '',
        replaceWith: 'x',
      })
    ).toEqual({ pairs: [], unchanged: ['gpt-4o'], conflicts: [] })
    expect(
      deriveModelMappingPairs(['-all'], 'upstream', {
        type: 'strip-suffix',
        values: '-all',
      })
    ).toEqual({ pairs: [], unchanged: ['-all'], conflicts: [] })
  })
})

describe('mergeModelMappingPairs', () => {
  test('appends new request names and updates existing ones in place', () => {
    expect(
      mergeModelMappingPairs('{"gpt-4o":"old","o3":"o3-all"}', [
        { from: 'gpt-4o', to: 'gpt-4o-all' },
        { from: 'claude', to: 'claude-all' },
      ])
    ).toBe(
      '{\n  "gpt-4o": "gpt-4o-all",\n  "o3": "o3-all",\n  "claude": "claude-all"\n}'
    )
  })

  test('starts from an empty document and returns an empty string when nothing remains', () => {
    expect(mergeModelMappingPairs('  ', [{ from: 'a', to: 'b' }])).toBe(
      '{\n  "a": "b"\n}'
    )
    expect(mergeModelMappingPairs('', [])).toBe('')
  })

  test('refuses to merge into invalid or non-object documents', () => {
    expect(mergeModelMappingPairs('{not json', [{ from: 'a', to: 'b' }])).toBe(
      null
    )
    expect(mergeModelMappingPairs('["a"]', [{ from: 'a', to: 'b' }])).toBe(null)
    expect(mergeModelMappingPairs('{"a":1}', [{ from: 'a', to: 'b' }])).toBe(
      null
    )
  })
})

describe('mergeModelMappingPairsDetailed', () => {
  test('keeps candidate arrays and reports colliding pairs as conflicts', () => {
    const result = mergeModelMappingPairsDetailed(
      '{"alias":["a","b"],"plain":"old"}',
      [
        { from: 'alias', to: 'replacement' },
        { from: 'plain', to: 'new' },
        { from: 'added', to: 'target' },
      ]
    )
    expect(result.conflicts).toEqual([{ from: 'alias', to: 'replacement' }])
    expect(result.value).toBe(
      '{\n  "alias": [\n    "a",\n    "b"\n  ],\n  "plain": "new",\n  "added": "target"\n}'
    )
    expect(JSON.parse(result.value as string).alias).toEqual(['a', 'b'])
  })

  test('an empty candidate array also blocks overwriting and is reported', () => {
    const result = mergeModelMappingPairsDetailed('{"empty":[]}', [
      { from: 'empty', to: 'target' },
    ])
    expect(result.conflicts).toEqual([{ from: 'empty', to: 'target' }])
    expect(JSON.parse(result.value as string)).toEqual({ empty: [] })
  })

  test('reports no conflicts for string-only documents', () => {
    expect(
      mergeModelMappingPairsDetailed('{"gpt-4o":"old"}', [
        { from: 'gpt-4o', to: 'new' },
      ])
    ).toEqual({
      value: '{\n  "gpt-4o": "new"\n}',
      conflicts: [],
    })
  })

  test('rejects documents with unsupported values', () => {
    expect(
      mergeModelMappingPairsDetailed('{"a":["b",null]}', [
        { from: 'a', to: 'c' },
      ])
    ).toEqual({ value: null, conflicts: [] })
  })

  test('keeps __proto__ candidate arrays as ordinary keys when merging', () => {
    const result = mergeModelMappingPairsDetailed(
      '{"__proto__":["up-a","up-b"]}',
      [{ from: 'other', to: 'target' }]
    )
    expect(result.conflicts).toEqual([])
    const parsed = JSON.parse(result.value as string) as Record<string, unknown>
    expect(Object.keys(parsed)).toEqual(['__proto__', 'other'])
    expect(parsed['__proto__']).toEqual(['up-a', 'up-b'])
    expect(parsed.other).toBe('target')
  })

  test('adds a __proto__ request name as an ordinary key', () => {
    const value = mergeModelMappingPairs('{"plain":"old"}', [
      { from: '__proto__', to: 'target' },
    ])
    const parsed = JSON.parse(value as string) as Record<string, unknown>
    expect(Object.keys(parsed)).toEqual(['plain', '__proto__'])
    expect(parsed['__proto__']).toBe('target')
  })
})
