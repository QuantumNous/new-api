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
import { fireEvent, render, screen } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { beforeEach, expect, it, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'

import { TopupGroupCard } from '../components/topup-group-card'

const i18n = createInstance()

beforeEach(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'zh',
    fallbackLng: false,
    nsSeparator: false,
    resources: { en, zh },
    interpolation: { escapeValue: false },
  })
})

it('renders the QQ group entry with the exact text and link', () => {
  render(
    <I18nextProvider i18n={i18n}>
      <TopupGroupCard />
    </I18nextProvider>
  )
  expect(screen.getByText('添加资金')).toBeVisible()
  expect(screen.getByText('点击链接加入群聊【大学生Ai交流群】')).toBeVisible()
  expect(
    screen.getByText('在线充值未开启，请加入 QQ 群联系管理员充值。')
  ).toBeVisible()
  const anchors = [...document.querySelectorAll('a')]
  for (const link of anchors) {
    expect(link.getAttribute('href')).toBe('https://qm.qq.com/q/d0DlYLNfGK')
    expect(link.getAttribute('target')).toBe('_blank')
    expect(link.getAttribute('rel')).toContain('noopener')
  }
  expect(anchors.length).toBeGreaterThan(0)
})

it('opens billing history from the header action', () => {
  const onOpenBilling = vi.fn()
  render(
    <I18nextProvider i18n={i18n}>
      <TopupGroupCard onOpenBilling={onOpenBilling} />
    </I18nextProvider>
  )
  fireEvent.click(screen.getByRole('button', { name: '订单历史' }))
  expect(onOpenBilling).toHaveBeenCalledTimes(1)
})
