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

import { buildAstrLinkImportUrl, getAstrLinkModelGroups } from '../astrlink'

function parseImportLink(raw: string | null) {
  expect(raw).not.toBeNull()
  if (raw === null) {
    throw new Error('Expected AstrLink import URL')
  }
  expect(raw.startsWith('astrlink://v1/providers/import?')).toBe(true)
  expect(raw).not.toContain('#')
  const query = raw.slice('astrlink://v1/providers/import?'.length)
  return new URLSearchParams(query)
}

describe('getAstrLinkModelGroups', () => {
  it.each([
    {
      label: 'specific token group',
      input: { tokenGroup: 'gpt-ultrafast', userGroup: 'default' },
      expected: ['gpt-ultrafast'],
    },
    {
      label: 'auto group with custom auto_groups',
      input: {
        tokenGroup: 'auto',
        autoGroups: ['vip', 'default', 'vip', ' '],
        userGroup: 'default',
      },
      expected: ['vip', 'default'],
    },
    {
      label: 'auto group inheriting global order',
      input: { tokenGroup: 'auto', autoGroups: [], userGroup: 'default' },
      expected: ['auto'],
    },
    {
      label: 'empty token group falling back to user group',
      input: { tokenGroup: '', userGroup: 'default' },
      expected: ['default'],
    },
    {
      label: 'both token and user group empty',
      input: { tokenGroup: '', userGroup: '' },
      expected: null,
    },
  ])('resolves query targets for $label', ({ input, expected }) => {
    expect(getAstrLinkModelGroups(input)).toEqual(expected)
  })
})

describe('buildAstrLinkImportUrl', () => {
  it('builds a newapi provider import link with normalized base_url, key, and combined name', () => {
    const params = parseImportLink(
      buildAstrLinkImportUrl({
        serverAddress: '  https://gateway.example.com/proxy/  ',
        apiKey: 'demo-key-1234',
        systemName: 'New API',
        tokenName: '测试gpt',
      })
    )

    expect(params.get('kind')).toBe('newapi')
    expect(params.get('name')).toBe('New API - 测试gpt')
    expect(params.get('base_url')).toBe('https://gateway.example.com/proxy')
    expect(params.get('api_key')).toBe('sk-demo-key-1234')
    expect(params.has('models')).toBe(false)
    expect([...params.keys()]).toEqual(['kind', 'name', 'base_url', 'api_key'])
  })

  it('keeps an existing sk- prefix and preserves custom ports and IPv6 hosts', () => {
    const params = parseImportLink(
      buildAstrLinkImportUrl({
        serverAddress: 'http://[::1]:3000/',
        apiKey: 'sk-already-prefixed',
      })
    )

    expect(params.get('base_url')).toBe('http://[::1]:3000')
    expect(params.get('api_key')).toBe('sk-already-prefixed')
    expect(params.has('name')).toBe(false)
  })

  it.each([
    { systemName: 'New API', tokenName: 'New API', expected: 'New API' },
    { systemName: '', tokenName: 'Team Key', expected: 'Team Key' },
    { systemName: 'Relay Hub', tokenName: '', expected: 'Relay Hub' },
    { systemName: '   ', tokenName: '  ', expected: null },
  ])(
    'formats provider name for systemName=$systemName and tokenName=$tokenName',
    ({ systemName, tokenName, expected }) => {
      const params = parseImportLink(
        buildAstrLinkImportUrl({
          serverAddress: 'https://relay.example.com',
          apiKey: 'sk-test-token-value',
          systemName,
          tokenName,
        })
      )

      expect(params.get('name')).toBe(expected)
    }
  )

  it('sanitizes control characters and truncates name to 128 Unicode characters', () => {
    const longName = '测'.repeat(140)
    const params = parseImportLink(
      buildAstrLinkImportUrl({
        serverAddress: 'https://relay.example.com',
        apiKey: 'sk-test-token-value',
        systemName: 'Line1\nLine2\u0000',
        tokenName: longName,
      })
    )

    const name = params.get('name') ?? ''
    expect(name).not.toMatch(/[\p{Cc}\uFFFD]/u)
    expect([...name]).toHaveLength(128)
    expect(name.startsWith('Line1 Line2 - 测')).toBe(true)
  })

  it('prefers explicit modelLimits when enabled and otherwise uses fetched models', () => {
    const limited = parseImportLink(
      buildAstrLinkImportUrl({
        serverAddress: 'https://relay.example.com',
        apiKey: 'sk-test-token-value',
        models: ['fallback-a', 'fallback-b'],
        modelLimitsEnabled: true,
        modelLimits: ' gpt-5.4 , claude-sonnet-4-6, gpt-5.4 , , ',
      })
    )
    expect(limited.get('models')).toBe('gpt-5.4,claude-sonnet-4-6')

    const unlimited = parseImportLink(
      buildAstrLinkImportUrl({
        serverAddress: 'https://relay.example.com',
        apiKey: 'sk-test-token-value',
        models: [' gpt-5.4 ', 'bad,model', 'bad\nmodel', 'gpt-5.4', 'o3'],
        modelLimitsEnabled: false,
        modelLimits: 'ignored-limit',
      })
    )
    expect(unlimited.get('models')).toBe('gpt-5.4,o3')
  })

  it('falls back to fallbackOrigin when serverAddress is missing or invalid', () => {
    for (const invalidAddress of [
      '',
      '   ',
      'ftp://relay.example.com',
      'https://user:pass@relay.example.com',
      'https://relay.example.com/v1?key=1',
      'https://relay.example.com/v1#frag',
      'not-a-url',
    ]) {
      const params = parseImportLink(
        buildAstrLinkImportUrl({
          serverAddress: invalidAddress,
          fallbackOrigin: 'https://fallback.example.com/',
          apiKey: 'sk-test-token-value',
        })
      )
      expect(params.get('base_url')).toBe('https://fallback.example.com')
    }
  })

  it('returns null when no valid base URL or API key can be built', () => {
    expect(
      buildAstrLinkImportUrl({
        serverAddress: 'ftp://invalid.example.com',
        apiKey: 'sk-test-token-value',
      })
    ).toBeNull()
    expect(
      buildAstrLinkImportUrl({
        serverAddress: 'https://relay.example.com',
        apiKey: '   ',
      })
    ).toBeNull()
    expect(
      buildAstrLinkImportUrl({
        serverAddress: 'https://relay.example.com',
        apiKey: 'sk-line\nbreak',
      })
    ).toBeNull()
    expect(
      buildAstrLinkImportUrl({
        serverAddress: 'https://relay.example.com',
        apiKey: `sk-${'a'.repeat(16_384)}`,
      })
    ).toBeNull()
  })

  it('omits models instead of failing when the model list would exceed AstrLink link limits', () => {
    const hugeModels = Array.from(
      { length: 1_800 },
      (_, index) => `organization/very-long-model-identifier-${index}`
    )

    const raw = buildAstrLinkImportUrl({
      serverAddress: 'https://relay.example.com',
      apiKey: 'sk-test-token-value',
      models: hugeModels,
    })

    const params = parseImportLink(raw)
    expect(params.has('models')).toBe(false)
    expect(new TextEncoder().encode(raw ?? '').length).toBeLessThanOrEqual(
      32 * 1024
    )
  })
})
