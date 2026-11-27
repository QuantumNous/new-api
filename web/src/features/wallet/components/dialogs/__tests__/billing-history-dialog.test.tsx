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
import { act, render, screen, within } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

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
  // Wallet quota maps 1:1 to display units so balance fixtures stay
  // human-scale.
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG, quotaPerUnit: 1 },
  })
})

afterEach(() => {
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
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

it('shows the paid money as the payment amount and a placeholder when the historical quota was not recorded', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        total: 2,
        // Legacy rows either omit the balance snapshot or carry the Go zero
        // value for it; both must render placeholders in the quota and
        // balance columns.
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
          {
            id: 1,
            status: 'success',
            amount: 1000,
            money: 10,
            quota_before: 0,
            trade_no: 'order-ratio-zero',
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
  await screen.findByText('order-ratio')
  expect(screen.getByText('支付金额')).toBeVisible()
  expect(screen.getByText('充值数量')).toBeVisible()
  expect(screen.getAllByText('¥10')).toHaveLength(2)
  // Neither the credited quota nor the balance snapshot was recorded: both
  // columns show a placeholder instead of estimating from the paid money or
  // the current recharge multiplier.
  expect(screen.getAllByText('—')).toHaveLength(4)
  expect(screen.queryByText('10')).not.toBeInTheDocument()
  expect(screen.queryByText('20')).not.toBeInTheDocument()
})

it('renders the credited quota stored by the backend at order creation', async () => {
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
            quota_before: 25,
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
      <BillingHistoryDialog open onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  await screen.findByText('order-credited')
  const row = screen.getAllByRole('row')[1]
  const cells = within(row).getAllByRole('cell')
  // The stored 25 wins over any estimate derived from the paid money, and
  // the balance column adds it to the snapshot for the after value.
  expect(cells[4]).toHaveTextContent('25')
  expect(cells[5]).toHaveTextContent('25→50')
  expect(screen.queryByText('10')).not.toBeInTheDocument()
  expect(screen.queryByText('—')).not.toBeInTheDocument()
})

it('shows the balance before and after for orders that credit quota', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        total: 2,
        items: ['success', 'pending'].map((status, id) => ({
          id,
          status,
          amount: 1000,
          money: 10,
          credited_quota: 120,
          quota_before: 200,
          trade_no: `order-${id}`,
          payment_method: 'wechatpay',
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
  for (const row of screen.getAllByRole('row').slice(1)) {
    const balanceCell = within(row).getAllByRole('cell')[5]
    expect(balanceCell.textContent).toContain('200→320')
  }
})

it('shows the credited coins on top of a raw wallet quota snapshot', async () => {
  // The wallet quota snapshot is stored in raw quota units (coins ×
  // quotaPerUnit) while credited_quota is coins; the credit must not vanish
  // in the per-unit conversion when rendering.
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG, quotaPerUnit: 500000 },
  })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        total: 1,
        items: [
          {
            id: 0,
            status: 'pending',
            amount: 1000,
            money: 10,
            credited_quota: 120,
            quota_before: 100_000_000, // 200 coins at 500000 per coin
            trade_no: 'order-raw',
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
  await screen.findByText('order-raw')
  const row = screen.getAllByRole('row')[1]
  const balanceCell = within(row).getAllByRole('cell')[5]
  expect(balanceCell.textContent).toContain('200→320')
})

it('shows the same balance on both sides for orders that credit nothing', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        total: 2,
        items: ['expired', 'failed'].map((status, id) => ({
          id,
          status,
          amount: 1000,
          money: 10,
          credited_quota: 120,
          quota_before: 200,
          trade_no: `order-${id}`,
          payment_method: 'wechatpay',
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
  for (const row of screen.getAllByRole('row').slice(1)) {
    const balanceCell = within(row).getAllByRole('cell')[5]
    // Failed and expired orders credit nothing: both sides show the
    // creation-time snapshot.
    expect(balanceCell.textContent).toContain('200→200')
  }
  // A failed record renders the Failed badge, not the pending fallback.
  expect(screen.getByText('失败')).toBeVisible()
})
