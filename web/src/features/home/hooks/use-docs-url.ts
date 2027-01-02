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
import { useStatus } from '@/hooks/use-status'

export const DEFAULT_DOCS_URL = 'https://docs.newapi.pro'

function hasUnsafeCharacters(value: string): boolean {
  if (/\s/.test(value)) return true
  for (const char of value) {
    const code = char.codePointAt(0) ?? 0
    if (code <= 0x1f || code === 0x7f) return true
  }
  return false
}

/**
 * Only absolute `http://` / `https://` URLs are treated as external links.
 * Everything else (`javascript:`, protocol-relative `//host`, values with
 * whitespace, ...) must never render as `<a target="_blank">`.
 */
export function isExternalDocsUrl(raw: string): boolean {
  const value = raw.trim()
  if (value === '' || hasUnsafeCharacters(value)) return false
  return /^https?:\/\/\S+$/i.test(value)
}

/**
 * Normalize the configured docs link into a safe external URL or an internal
 * rooted route. Invalid or empty values fall back to the built-in docs site.
 */
export function normalizeDocsUrl(raw: unknown): string {
  if (typeof raw !== 'string') return DEFAULT_DOCS_URL
  const value = raw.trim()
  if (value === '' || hasUnsafeCharacters(value)) {
    return DEFAULT_DOCS_URL
  }
  if (isExternalDocsUrl(value)) return value
  if (value.startsWith('/') && !value.startsWith('//')) return value
  return DEFAULT_DOCS_URL
}

export function useDocsUrl(): string {
  const { status } = useStatus()
  return normalizeDocsUrl(status?.docs_link)
}
