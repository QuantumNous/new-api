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
  convertDetectedLanguage,
  normalizeInterfaceLanguage,
  toIntlLocale,
} from './languages'

describe('convertDetectedLanguage', () => {
  test('maps browser BCP-47 Chinese tags onto the zhCN interface code', () => {
    expect(convertDetectedLanguage('zh')).toBe('zhCN')
    expect(convertDetectedLanguage('zh-CN')).toBe('zhCN')
    expect(convertDetectedLanguage('zh-Hans')).toBe('zhCN')
    expect(convertDetectedLanguage('zh-TW')).toBe('zhCN')
    expect(convertDetectedLanguage('zh-Hant-TW')).toBe('zhCN')
  })

  test('keeps the already-normalized interface codes stable (localStorage round-trip)', () => {
    // i18next caches `zhCN` (the supportedLngs code) to localStorage, and the
    // detector runs this converter on the cached value at every page load.
    expect(convertDetectedLanguage('zhCN')).toBe('zhCN')
    expect(convertDetectedLanguage('en')).toBe('en')
  })

  test('passes non-Chinese values through unchanged', () => {
    expect(convertDetectedLanguage('fr-FR')).toBe('fr-FR')
    expect(convertDetectedLanguage('ja')).toBe('ja')
  })
})

describe('normalizeInterfaceLanguage', () => {
  test('accepts only the supported interface languages', () => {
    expect(normalizeInterfaceLanguage('zhCN')).toBe('zhCN')
    expect(normalizeInterfaceLanguage('en')).toBe('en')
  })

  test('falls back to English for removed languages and junk', () => {
    expect(normalizeInterfaceLanguage('zhTW')).toBe('en')
    expect(normalizeInterfaceLanguage('fr')).toBe('en')
    expect(normalizeInterfaceLanguage('not-a-language')).toBe('en')
    expect(normalizeInterfaceLanguage(undefined)).toBe('en')
  })
})

describe('toIntlLocale', () => {
  test('maps the zhCN interface code to a valid BCP-47 tag', () => {
    expect(toIntlLocale('zhCN')).toBe('zh-CN')
  })

  test('keeps standard tags and degrades junk to undefined', () => {
    expect(toIntlLocale('en-US')).toBe('en-US')
    expect(toIntlLocale('12345')).toBeUndefined()
  })
})
