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
const ASTRLINK_IMPORT_BASE = 'astrlink://v1/providers/import'
const ASTRLINK_KIND_NEWAPI = 'newapi'

// Limits enforced by AstrLink's astrlink://v1/providers/import link parser.
const MAX_LINK_BYTES = 32 * 1024
const MAX_BASE_URL_BYTES = 2_048
const MAX_NAME_CHARS = 128
const MAX_MODELS = 2_000
const MAX_MODEL_CHARS = 256
const MAX_SECRET_BYTES = 16_384

const DISALLOWED_TEXT_RE = /[\p{Cc}\uFFFD]/u
const DISALLOWED_TEXT_GLOBAL_RE = /[\p{Cc}\uFFFD]+/gu

const utf8Encoder = new TextEncoder()

export type AstrLinkImportParams = {
  serverAddress: string
  apiKey: string
  systemName?: string
  tokenName?: string
  models?: readonly string[]
  modelLimitsEnabled?: boolean
  modelLimits?: string | null
  fallbackOrigin?: string
}

export type AstrLinkModelGroupsParams = {
  tokenGroup?: string | null
  autoGroups?: readonly string[] | null
  userGroup?: string | null
}

function utf8ByteLength(value: string): number {
  return utf8Encoder.encode(value).length
}

function normalizeBaseUrl(raw: string | undefined): string | null {
  if (!raw) return null
  const trimmed = raw.trim()
  if (!trimmed || trimmed.includes('?') || trimmed.includes('#')) {
    return null
  }

  let parsed: URL
  try {
    parsed = new URL(trimmed)
  } catch {
    return null
  }

  if (
    (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') ||
    !parsed.hostname ||
    parsed.username ||
    parsed.password ||
    parsed.search ||
    parsed.hash
  ) {
    return null
  }

  const pathname = parsed.pathname.replace(/\/+$/, '')
  const normalized = `${parsed.origin}${pathname}`
  if (utf8ByteLength(normalized) > MAX_BASE_URL_BYTES) {
    return null
  }
  return normalized
}

function sanitizePlainName(raw: string | undefined): string {
  if (!raw) return ''
  return raw
    .replaceAll(DISALLOWED_TEXT_GLOBAL_RE, ' ')
    .replaceAll(/\s+/g, ' ')
    .trim()
}

function buildProviderName(
  systemName: string | undefined,
  tokenName: string | undefined
): string {
  const cleanSystem = sanitizePlainName(systemName)
  const cleanToken = sanitizePlainName(tokenName)

  let combined = ''
  if (cleanSystem && cleanToken && cleanSystem !== cleanToken) {
    combined = `${cleanSystem} - ${cleanToken}`
  } else {
    combined = cleanToken || cleanSystem
  }

  if (!combined) return ''
  const chars = [...combined]
  if (chars.length <= MAX_NAME_CHARS) return combined
  return chars.slice(0, MAX_NAME_CHARS).join('').trim()
}

function normalizeApiKey(raw: string): string | null {
  const trimmed = raw.trim()
  if (!trimmed) return null
  const key = trimmed.startsWith('sk-') ? trimmed : `sk-${trimmed}`
  if (DISALLOWED_TEXT_RE.test(key) || utf8ByteLength(key) > MAX_SECRET_BYTES) {
    return null
  }
  return key
}

function normalizeModels(items: readonly string[] | undefined): string[] {
  if (!items || items.length === 0) return []

  const seen = new Set<string>()
  const models: string[] = []
  for (const part of items) {
    const model = part.trim()
    if (!model || seen.has(model)) continue
    if (
      model.includes(',') ||
      DISALLOWED_TEXT_RE.test(model) ||
      [...model].length > MAX_MODEL_CHARS
    ) {
      continue
    }
    seen.add(model)
    models.push(model)
    if (models.length > MAX_MODELS) {
      return []
    }
  }
  return models
}

function resolveImportModels(params: AstrLinkImportParams): string[] {
  if (params.modelLimitsEnabled && params.modelLimits) {
    const limited = normalizeModels(params.modelLimits.split(','))
    if (limited.length > 0) {
      return limited
    }
  }
  return normalizeModels(params.models)
}

/**
 * Resolves the `/api/user/models` group query targets for an API key without
 * explicit model limits. Returns `null` when no specific group is known.
 */
export function getAstrLinkModelGroups(
  params: AstrLinkModelGroupsParams
): string[] | null {
  const tokenGroup = params.tokenGroup?.trim() ?? ''
  if (tokenGroup === 'auto') {
    const customGroups = (params.autoGroups ?? [])
      .map((group) => group.trim())
      .filter(Boolean)
    if (customGroups.length > 0) {
      return [...new Set(customGroups)]
    }
    return ['auto']
  }
  if (tokenGroup) {
    return [tokenGroup]
  }
  const userGroup = params.userGroup?.trim() ?? ''
  return userGroup ? [userGroup] : null
}

/**
 * Builds an `astrlink://v1/providers/import` deep link for one-click provider
 * setup in AstrLink using the built-in `newapi` preset.
 */
export function buildAstrLinkImportUrl(
  params: AstrLinkImportParams
): string | null {
  const baseUrl =
    normalizeBaseUrl(params.serverAddress) ??
    normalizeBaseUrl(params.fallbackOrigin)
  if (!baseUrl) return null

  const apiKey = normalizeApiKey(params.apiKey)
  if (!apiKey) return null

  const search = new URLSearchParams()
  search.set('kind', ASTRLINK_KIND_NEWAPI)

  const name = buildProviderName(params.systemName, params.tokenName)
  if (name) {
    search.set('name', name)
  }

  search.set('base_url', baseUrl)
  search.set('api_key', apiKey)

  const models = resolveImportModels(params)
  if (models.length > 0) {
    const withModels = new URLSearchParams(search)
    withModels.set('models', models.join(','))
    const urlWithModels = `${ASTRLINK_IMPORT_BASE}?${withModels.toString()}`
    if (utf8ByteLength(urlWithModels) <= MAX_LINK_BYTES) {
      return urlWithModels
    }
  }

  const url = `${ASTRLINK_IMPORT_BASE}?${search.toString()}`
  if (utf8ByteLength(url) > MAX_LINK_BYTES) {
    return null
  }
  return url
}
