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
import { beforeEach, expect, test } from 'vitest'

import { INTERFACE_LANGUAGE_OPTIONS, toIntlLocale } from '@/i18n/languages'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { formatQuotaWithCurrency } from '../currency'

beforeEach(() => {
  const previous = useSystemConfigStore.getState().config
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG, quotaDisplayType: 'TOKENS' },
  })
  return () => useSystemConfigStore.getState().setConfig(previous)
})

test.each([
  ...INTERFACE_LANGUAGE_OPTIONS.map(({ code }) => code),
  'not a language',
])('keeps raw token balances exact and ungrouped in %s', (language) => {
  const options = { abbreviate: false, locale: toIntlLocale(language) }
  expect(formatQuotaWithCurrency(Number.MAX_SAFE_INTEGER, options)).toBe(
    '9007199254740991'
  )
  expect(formatQuotaWithCurrency(0, options)).toBe('0')
})

test('preserves abbreviated and compact token displays', () => {
  expect(formatQuotaWithCurrency(1234000)).toBe('1234k')
  expect(
    formatQuotaWithCurrency(1234000, { compact: true, locale: 'en' })
  ).toBe('1.2M')
})
