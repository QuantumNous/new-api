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

import {
  DEFAULT_DOCS_URL,
  isExternalDocsUrl,
  normalizeDocsUrl,
} from '../use-docs-url'

describe('isExternalDocsUrl', () => {
  it('accepts only http(s) URLs', () => {
    expect(isExternalDocsUrl('https://docs.example.com')).toBe(true)
    expect(isExternalDocsUrl('  http://docs.example.com/guide ')).toBe(true)
    expect(isExternalDocsUrl('HTTP://docs.example.com')).toBe(true)
  })

  it('rejects dangerous, protocol-relative and whitespace values', () => {
    expect(isExternalDocsUrl('javascript:alert(1)')).toBe(false)
    expect(isExternalDocsUrl('//evil.example.com')).toBe(false)
    expect(isExternalDocsUrl('https://evil.example.com/a b')).toBe(false)
    expect(isExternalDocsUrl('/docs')).toBe(false)
    expect(isExternalDocsUrl('')).toBe(false)
  })
})

describe('normalizeDocsUrl', () => {
  it('trims valid external urls', () => {
    expect(normalizeDocsUrl('  https://docs.example.com/guide  ')).toBe(
      'https://docs.example.com/guide'
    )
  })

  it('keeps internal rooted routes', () => {
    expect(normalizeDocsUrl('/docs')).toBe('/docs')
  })

  it('falls back to the default for empty or unsafe values', () => {
    expect(normalizeDocsUrl('')).toBe(DEFAULT_DOCS_URL)
    expect(normalizeDocsUrl('   ')).toBe(DEFAULT_DOCS_URL)
    expect(normalizeDocsUrl(undefined)).toBe(DEFAULT_DOCS_URL)
    expect(normalizeDocsUrl('javascript:alert(1)')).toBe(DEFAULT_DOCS_URL)
    expect(normalizeDocsUrl('//evil.example.com')).toBe(DEFAULT_DOCS_URL)
    expect(normalizeDocsUrl('https://evil.example.com/a b')).toBe(
      DEFAULT_DOCS_URL
    )
  })
})
