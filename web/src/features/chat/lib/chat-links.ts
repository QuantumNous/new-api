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
import { API_KEY_STATUS } from '@/features/keys/constants'

export type ChatLinkType = 'web' | 'custom-protocol' | 'fluent'

export type ChatPreset = {
  id: string
  name: string
  url: string
  type: ChatLinkType
}

export type RawChatConfig =
  | string
  | Record<string, unknown>
  | Array<Record<string, unknown>>
  | null
  | undefined

export type ResolveChatUrlParams = {
  template: string
  apiKey?: string
  serverAddress: string
}

export type ActiveApiKey = {
  key: string
  status: number
}

const HTTP_REGEX = /^https?:\/\//i

function toBase64(value: string) {
  if (typeof window !== 'undefined' && typeof window.btoa === 'function') {
    return window.btoa(value)
  }

  type BufferConstructorLike = {
    from(data: string, encoding: string): { toString(encoding: string): string }
  }

  const globalObj =
    typeof globalThis !== 'undefined'
      ? (globalThis as Record<string, unknown>)
      : undefined
  const bufferCtor = globalObj?.Buffer

  if (
    typeof bufferCtor === 'function' &&
    typeof (bufferCtor as unknown as BufferConstructorLike).from === 'function'
  ) {
    return (bufferCtor as unknown as BufferConstructorLike)
      .from(value, 'utf-8')
      .toString('base64')
  }

  return ''
}

export function detectChatLinkType(url: string): ChatLinkType {
  if (HTTP_REGEX.test(url)) {
    return 'web'
  }
  if (url.toLowerCase().startsWith('fluent')) {
    return 'fluent'
  }
  return 'custom-protocol'
}

const CINDY_IMPORT_TEMPLATE = 'cindy://provider/import?v=1&data={cindyConfig}'
const HERMES_IMPORT_TEMPLATE = 'hermes://provider/import?v=1#{hermesConfig}'

// The preset's display name is administrator-controlled, not a verified recipient.
export function desktopImportClient(template: string) {
  if (template === CINDY_IMPORT_TEMPLATE) return 'Cindy'
  if (template === HERMES_IMPORT_TEMPLATE) return 'Hermes'
  return undefined
}

export function chatLinkRequiresApiKey(url: string): boolean {
  if (url.includes('{cindyConfig}')) return url === CINDY_IMPORT_TEMPLATE
  if (url.includes('{hermesConfig}')) return url === HERMES_IMPORT_TEMPLATE
  return (
    url.includes('{key}') ||
    url.includes('{cherryConfig}') ||
    url.includes('{aionuiConfig}') ||
    url.includes('{deepchatConfig}') ||
    url.includes('{aqbotConfig}')
  )
}

export function parseChatConfig(raw: RawChatConfig): ChatPreset[] {
  let parsed: unknown = raw

  if (typeof raw === 'string') {
    try {
      parsed = JSON.parse(raw)
    } catch {
      return []
    }
  }

  if (!Array.isArray(parsed)) {
    return []
  }

  return parsed
    .map((entry, index) => {
      if (
        !entry ||
        typeof entry !== 'object' ||
        Array.isArray(entry) ||
        Object.keys(entry).length !== 1
      ) {
        return null
      }

      const [name, value] = Object.entries(entry)[0]
      if (typeof value !== 'string' || typeof name !== 'string') {
        return null
      }

      const url = value.trim()
      if (!url) {
        return null
      }

      return {
        id: String(index),
        name,
        url,
        type: detectChatLinkType(url),
      } satisfies ChatPreset
    })
    .filter((item): item is ChatPreset => item !== null)
}

function replaceToken(source: string, token: string, value: string) {
  return source.split(token).join(value)
}

function normalizeApiKey(apiKey: string): string {
  const trimmed = apiKey.trim()
  if (!trimmed) return ''
  return trimmed.startsWith('sk-') ? trimmed : `sk-${trimmed}`
}

function encodeDraft(bytes: Uint8Array) {
  return btoa(String.fromCharCode(...bytes))
    .replaceAll('+', '-')
    .replaceAll('/', '_')
    .replace(/=+$/, '')
}

export function parseImportServer(address: string) {
  let server: URL
  try {
    server = new URL(address)
  } catch {
    return null
  }
  if (
    server.protocol !== 'https:' ||
    server.username ||
    server.password ||
    server.href.includes('?') ||
    server.href.includes('#')
  ) {
    return null
  }
  // Strip only a version path segment. The hostname itself may be "v1".
  const path = server.pathname.replace(/\/+$/, '').replace(/\/v1$/, '')
  return { server, root: server.origin + path }
}

// Cindy expects unpadded base64url of a UTF-8 custom provider draft.
function cindyImportUrl(address: string, apiKey: string): string {
  const target = parseImportServer(address)
  if (!apiKey || !target) return ''
  const { server, root } = target
  const baseUrl = `${root}/v1`
  const payload = {
    kind: 'custom',
    name: `New API (${server.host})`.slice(0, 60),
    auth: { method: 'apiKey', apiKey },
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
  }
  const bytes = new TextEncoder().encode(JSON.stringify(payload))
  if (bytes.length > 24 * 1024) return ''
  const data = encodeDraft(bytes)
  const link = `cindy://provider/import?v=1&data=${data}`
  return link.length <= 32 * 1024 ? link : ''
}

export function resolveChatUrl({
  template,
  apiKey,
  serverAddress,
}: ResolveChatUrlParams): string {
  let url = template
  const safeServerAddress = serverAddress || ''

  const safeApiKey = normalizeApiKey(apiKey || '')

  if (url.includes('{cindyConfig}')) {
    if (url !== CINDY_IMPORT_TEMPLATE) return ''
    return cindyImportUrl(safeServerAddress, safeApiKey)
  }

  if (url.includes('{hermesConfig}')) {
    // Keep the credential-bearing draft out of web links and arbitrary handlers.
    if (
      url !== HERMES_IMPORT_TEMPLATE ||
      !/^sk-[A-Za-z0-9._~-]{1,512}$/.test(safeApiKey)
    ) {
      return ''
    }
    const target = parseImportServer(safeServerAddress)
    if (
      !target ||
      target.server.href.length > 1024 ||
      /%2f|%5c/i.test(target.server.pathname)
    ) {
      return ''
    }
    const baseUrl = target.root
    const draft = JSON.stringify({
      baseUrl,
      apiKey: safeApiKey,
      protocols: [
        'openai-chat',
        'openai-responses',
        'anthropic-messages',
        'gemini-generate-content',
      ],
    })
    const data = encodeDraft(new TextEncoder().encode(draft))
    return replaceToken(url, '{hermesConfig}', data)
  }

  if (url.includes('{cherryConfig}')) {
    const payload = {
      id: 'new-api',
      baseUrl: safeServerAddress,
      apiKey: safeApiKey,
    }
    const encoded = encodeURIComponent(toBase64(JSON.stringify(payload)))
    return replaceToken(url, '{cherryConfig}', encoded)
  }

  if (url.includes('{aionuiConfig}')) {
    const payload = {
      platform: 'new-api',
      baseUrl: safeServerAddress,
      apiKey: safeApiKey,
    }
    const encoded = encodeURIComponent(toBase64(JSON.stringify(payload)))
    return replaceToken(url, '{aionuiConfig}', encoded)
  }

  if (url.includes('{deepchatConfig}')) {
    const payload = {
      id: 'new-api',
      baseUrl: safeServerAddress,
      apiKey: safeApiKey,
    }
    const encoded = encodeURIComponent(toBase64(JSON.stringify(payload)))
    return replaceToken(url, '{deepchatConfig}', encoded)
  }

  if (url.includes('{aqbotConfig}')) {
    const query = [
      `name=${encodeURIComponent('New API')}`,
      `baseurl=${encodeURIComponent(safeServerAddress)}`,
      `apikey=${encodeURIComponent(safeApiKey)}`,
      'type=openai',
    ].join('&')
    return replaceToken(url, '{aqbotConfig}', query)
  }

  if (safeServerAddress) {
    const encodedAddress = encodeURIComponent(safeServerAddress)
    url = replaceToken(url, '{address}', encodedAddress)
  }

  if (safeApiKey) {
    url = replaceToken(url, '{key}', safeApiKey)
  }

  return url
}

export function getFirstActiveKey(
  keys: ActiveApiKey[] | undefined
): ActiveApiKey | undefined {
  if (!Array.isArray(keys)) return undefined
  return keys.find((item) => item.status === API_KEY_STATUS.ENABLED)
}
