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
import { act, render, screen } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { beforeEach, expect, it, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'

import { BillingHistoryDialog } from '../billing-history-dialog'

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

it('translates billing history statuses and updates them when the language changes', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        total: 3,
        items: ['success', 'pending', 'expired'].map((status, id) => ({
          id,
          status,
          amount: 10,
          money: 10,
          trade_no: `order-${id}`,
          payment_method: 'alipay',
          create_time: 1,
        })),
      },
    },
  })
  render(
    <I18nextProvider i18n={i18n}>
      <BillingHistoryDialog open onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  await screen.findByText('order-0')
  for (const label of ['成功', '待确认', '已过期']) {
    expect(screen.getByText(label)).toBeVisible()
  }
  await act(() => i18n.changeLanguage('en'))
  for (const label of ['Success', 'Pending', 'Expired']) {
    expect(screen.getByText(label)).toBeVisible()
  }
})

it('renders WeChat Pay records under the WeChat brand name in both languages', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        total: 1,
        items: [
          {
            id: 0,
            status: 'success',
            amount: 10,
            money: 10,
            trade_no: 'order-wechat',
            payment_method: 'wechatpay',
            create_time: 1,
          },
        ],
      },
    },
  })
  render(
    <I18nextProvider i18n={i18n}>
      <BillingHistoryDialog open onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  await screen.findByText('order-wechat')
  expect(screen.getByText('微信')).toBeVisible()
  await act(() => i18n.changeLanguage('en'))
  expect(screen.getByText('WeChat')).toBeVisible()
  expect(screen.queryByText('WeChat Pay')).not.toBeInTheDocument()
})

it('shows the paid money as the payment amount and the credited coins after the group ratio', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        total: 1,
        items: [
          {
            id: 0,
            status: 'success',
            amount: 1000,
            money: 10,
            trade_no: 'order-ratio',
            payment_method: 'wechatpay',
            create_time: 1,
          },
        ],
      },
    },
  })
  render(
    <I18nextProvider i18n={i18n}>
      <BillingHistoryDialog open onOpenChange={vi.fn()} groupRatio={2} />
    </I18nextProvider>
  )
  await screen.findByText('order-ratio')
  expect(screen.getByText('支付金额')).toBeVisible()
  expect(screen.getByText('充值数量')).toBeVisible()
  expect(screen.getByText('¥10')).toBeVisible()
  expect(screen.getByText('20')).toBeVisible()
})

it('defaults the recharge quantity to the paid money when no group ratio is provided', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        total: 1,
        items: [
          {
            id: 0,
            status: 'success',
            amount: 1000,
            money: 10,
            trade_no: 'order-default-ratio',
            payment_method: 'wechatpay',
            create_time: 1,
          },
        ],
      },
    },
  })
  render(
    <I18nextProvider i18n={i18n}>
      <BillingHistoryDialog open onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  await screen.findByText('order-default-ratio')
  expect(screen.getByText('¥10')).toBeVisible()
  expect(screen.getByText('10')).toBeVisible()
})

it('prefers the credited quota stored by the backend at settlement time', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        total: 1,
        items: [
          {
            id: 0,
            status: 'success',
            amount: 1000,
            money: 10,
            credited_quota: 25,
            trade_no: 'order-credited',
            payment_method: 'wechatpay',
            create_time: 1,
          },
        ],
      },
    },
  })
  render(
    <I18nextProvider i18n={i18n}>
      <BillingHistoryDialog open onOpenChange={vi.fn()} groupRatio={2} />
    </I18nextProvider>
  )
  await screen.findByText('order-credited')
  // The stored 25 wins over the fallback estimate 10 × 2 = 20.
  expect(screen.getByText('25')).toBeVisible()
  expect(screen.queryByText('20')).not.toBeInTheDocument()
})
