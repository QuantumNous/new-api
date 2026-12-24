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

import { chatLinkRequiresApiKey, resolveChatUrl } from '../chat-links'

const template = 'hermes://provider/import?v=1#{hermesConfig}'

describe('Hermes Desktop provider import', () => {
  it.each(['', '/', '/v1', '/v1/'])(
    'preserves a reverse proxy prefix with %s',
    (suffix) => {
      const serverAddress = `https://example.org/proxy${suffix}`
      expect(chatLinkRequiresApiKey(template)).toBe(true)
      const url = resolveChatUrl({
        template,
        serverAddress,
        apiKey: 'demo-123',
      })
      expect(url).toBe(
        resolveChatUrl({ template, serverAddress, apiKey: 'sk-demo-123' })
      )
      expect(url).toMatch(/^hermes:\/\/provider\/import\?v=1#[a-zA-Z0-9_-]+$/)
      const draft = new URL(url).hash.slice(1)
      expect(
        JSON.parse(atob(draft.replaceAll('-', '+').replaceAll('_', '/')))
      ).toEqual({
        baseUrl: 'https://example.org/proxy',
        apiKey: 'sk-demo-123',
        protocols: [
          'openai-chat',
          'openai-responses',
          'anthropic-messages',
          'gemini-generate-content',
        ],
      })
    }
  )

  it('rejects unsafe destinations and missing credentials', () => {
    const params = {
      template,
      serverAddress: 'https://example.org',
      apiKey: 'demo',
    }
    for (const serverAddress of [
      '',
      'http://example.org',
      'https://a:b@example.org',
      'https://example.org?q=3',
      'https://example.org/#anchor',
      'https://example.org/%2F',
      'javascript:void(0)',
    ]) {
      expect(resolveChatUrl({ ...params, serverAddress })).toBe('')
    }
    for (const apiKey of ['', 'sk-', 'sk-a b', 'a'.repeat(513)]) {
      expect(resolveChatUrl({ ...params, apiKey })).toBe('')
    }
    for (const bad of [
      'https://example.org/{hermesConfig}',
      `${template}&forward=true`,
    ]) {
      expect(chatLinkRequiresApiKey(bad)).toBe(false)
      expect(resolveChatUrl({ ...params, template: bad })).toBe('')
    }
  })
})

it('keeps the host v1 when normalizing the Hermes API path', () => {
  const url = resolveChatUrl({
    template,
    serverAddress: 'https://v1',
    apiKey: 'demo',
  })
  const draft = new URL(url).hash.slice(1)
  expect(
    JSON.parse(atob(draft.replaceAll('-', '+').replaceAll('_', '/'))).baseUrl
  ).toBe('https://v1')
})
