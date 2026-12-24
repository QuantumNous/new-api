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
import { describe, expect, it, vi } from 'vitest'

import { chatLinkRequiresApiKey, resolveChatUrl } from '../chat-links'

const template = 'cindy://provider/import?v=1&data={cindyConfig}'

describe('Cindy provider imports', () => {
  it.each([
    ['https://v1', 'https://v1'],
    ['https://example.org', 'https://example.org'],
    ['https://example.org/proxy/', 'https://example.org/proxy'],
    ['https://example.org/v1/', 'https://example.org'],
    ['https://example.org/proxy/v1', 'https://example.org/proxy'],
  ])(
    'routes each Cindy agent to its native protocol for %s',
    (serverAddress, root) => {
      const baseUrl = `${root}/v1`
      expect(chatLinkRequiresApiKey(template)).toBe(true)
      const url = resolveChatUrl({ template, apiKey: 'demo~?', serverAddress })
      expect(url).toMatch(
        /^cindy:\/\/provider\/import\?v=1&data=[A-Za-z0-9_-]+$/
      )
      const data = new URL(url).searchParams.get('data') ?? ''
      const decoded = atob(data.replaceAll('-', '+').replaceAll('_', '/'))
      expect(JSON.parse(decoded)).toEqual({
        kind: 'custom',
        name: `New API (${new URL(serverAddress).host})`,
        auth: { method: 'apiKey', apiKey: 'sk-demo~?' },
        endpoints: [
          { protocol: 'openai-responses', targets: ['codex'], baseUrl },
          { protocol: 'openai-chat', targets: ['pi'], baseUrl },
          {
            protocol: 'anthropic-messages',
            targets: ['claude-code'],
            baseUrl: root,
            modelsUrl: `${baseUrl}/models`,
          },
        ],
      })
    }
  )

  it('does not put a Cindy draft in a web link or accept an invalid destination', () => {
    const config = {
      template,
      serverAddress: 'https://example.org',
      apiKey: 'sk-demo',
    }
    expect(
      resolveChatUrl({
        ...config,
        template: 'https://example.org/{cindyConfig}',
      })
    ).toBe('')
    expect(resolveChatUrl({ ...config, apiKey: '' })).toBe('')
    for (const serverAddress of [
      '',
      'https://host/?',
      'https://host/#',
      'file:///tmp',
      'https://user@host',
      'https://host/?q=1',
    ]) {
      expect(resolveChatUrl({ ...config, serverAddress })).toBe('')
    }
  })
})

it('supports browsers without URL.canParse and rejects malformed server addresses', () => {
  const OriginalURL = URL
  class LegacyURL extends OriginalURL {}
  Object.defineProperty(LegacyURL, 'canParse', { value: undefined })
  vi.stubGlobal('URL', LegacyURL)
  try {
    const params = { template, apiKey: 'demo' }
    expect(
      resolveChatUrl({ ...params, serverAddress: 'https://example.org' })
    ).toMatch(/^cindy:/)
    expect(resolveChatUrl({ ...params, serverAddress: 'bad url' })).toBe('')
  } finally {
    vi.unstubAllGlobals()
  }
})

it.each([
  'https://example.org/{cindyConfig}',
  'https://example.org/{hermesConfig}/{key}',
  `${template}&x={key}`,
])('never requests a secret for invalid import template %s', (bad) => {
  expect(chatLinkRequiresApiKey(bad)).toBe(false)
  expect(
    resolveChatUrl({
      template: bad,
      serverAddress: 'https://example.org',
      apiKey: 'demo',
    })
  ).toBe('')
})

it('does not import a Cindy key into a plaintext server', () => {
  expect(
    resolveChatUrl({
      template,
      serverAddress: 'http://example.org',
      apiKey: 'demo',
    })
  ).toBe('')
})
