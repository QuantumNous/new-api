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

import en from '@/i18n/locales/en.json'
import fr from '@/i18n/locales/fr.json'
import ja from '@/i18n/locales/ja.json'
import ru from '@/i18n/locales/ru.json'
import vi from '@/i18n/locales/vi.json'
import zhTW from '@/i18n/locales/zh-TW.json'
import zh from '@/i18n/locales/zh.json'

import { POOL_LOG_OUTCOMES, POOL_LOG_TYPE_OPTIONS } from '../constants'

// The Chinese type tags are part of the page contract with the vendor
// (Corewise): a successful attempt reads 消费 like a classic consume log.
const ZH_OUTCOME_LABELS: Record<string, string> = {
  ok: '消费',
  rate_limited: '限流',
  auth_failed: '鉴权失败',
  billing: '欠费',
  upstream: '上游错误',
  client_error: '请求错误',
  banned: '封号',
  model_unavailable: '模型不可用',
  daily_limit: '当日额度用完',
  model_legacy: '模型已停用',
}

const LOCALES: Record<string, Record<string, string>> = {
  en: en.translation,
  fr: fr.translation,
  ja: ja.translation,
  ru: ru.translation,
  vi: vi.translation,
  zh: zh.translation,
  'zh-TW': zhTW.translation,
}

describe('pool request log outcome labels', () => {
  it('maps every gateway outcome to its Chinese type tag', () => {
    const zhLabels = Object.fromEntries(
      Object.entries(POOL_LOG_OUTCOMES).map(([outcome, config]) => [
        outcome,
        zh.translation[config.labelKey as keyof typeof zh.translation],
      ])
    )
    expect(zhLabels).toEqual(ZH_OUTCOME_LABELS)
  })

  it('has every outcome and type filter label in all seven locales', () => {
    const keys = [
      ...Object.values(POOL_LOG_OUTCOMES).map((config) => config.labelKey),
      ...POOL_LOG_TYPE_OPTIONS.map((option) => option.labelKey),
      'Supplier Usage Logs',
      'Quota used',
      'At list price',
      'Compact list',
    ]
    for (const [locale, messages] of Object.entries(LOCALES)) {
      const missing = keys.filter((key) => !messages[key])
      expect({ locale, missing }).toEqual({ locale, missing: [] })
    }
  })

  it('names the pages and the list price note as agreed', () => {
    expect(zh.translation['Usage Logs']).toBe('使用日志')
    expect(zh.translation['Supplier Usage Logs']).toBe('供应商使用日志')
    expect(zh.translation['Quota used']).toBe('消耗额度')
    expect(zh.translation['At list price']).toBe('按官方标价')
  })
})
