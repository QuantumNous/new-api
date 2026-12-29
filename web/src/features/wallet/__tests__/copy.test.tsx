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

import { BillingHistoryDialog } from '@/features/wallet/components/dialogs/billing-history-dialog'
import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { RechargeFormCard } from '../components/recharge-form-card'
import { formatTimestamp } from '../lib/billing'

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

it('shows only settled balances using the saved quota unit, preserving zero and fractional credits', async () => {
  const order = {
    status: 'success',
    amount: 1,
    money: 1,
    payment_method: 'alipay',
    create_time: 1,
    complete_time: 5,
    quota_per_unit: 1000000,
    quota_before: 0,
    quota_after: 1000000,
  }
  const items = [
    order,
    { ...order, quota_before: 999996, quota_after: 1999996 },
    { ...order, quota_before: null, quota_after: null },
    { ...order, status: 'pending' },
    { ...order, status: 'expired' },
    { ...order, amount: 0 },
  ].map((entry, id) => ({ ...entry, id, trade_no: `topup-${id}` }))
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: { total: items.length, items } },
  })
  render(
    <I18nextProvider i18n={i18n}>
      <BillingHistoryDialog open onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  await screen.findByText('topup-0')
  for (const label of ['充值前余额', '充值后余额', '到账时间']) {
    expect(screen.getAllByText(label)).toHaveLength(3)
  }
  expect(screen.getAllByText('未记录')).toHaveLength(2)
  const values = screen.getAllByRole('definition')
  expect(values[0]).toHaveTextContent(/^[$]0$/)
  expect(values[1]).toHaveTextContent(/^[$]1$/)
  expect(values[2]).toHaveTextContent(formatTimestamp(order.complete_time))
  expect(values[3]).toHaveTextContent(/^[$]0\.999996$/)
  expect(values[4]).toHaveTextContent(/^[$]1\.999996$/)
  await act(() => i18n.changeLanguage('en'))
  expect(screen.getAllByText('Balance before top-up')).toHaveLength(3)
  expect(screen.getAllByText('Balance after top-up')).toHaveLength(3)
})

it('loads the posted balance when a pending order settles between visits', async () => {
  const order = {
    id: 1,
    amount: 5,
    money: 5,
    trade_no: 'wallet-pending',
    payment_method: 'alipay',
    create_time: 1,
  }
  const get = vi.spyOn(api, 'get')
  get.mockResolvedValueOnce({
    data: {
      success: true,
      data: { total: 1, items: [{ ...order, status: 'pending' }] },
    },
  })
  const dialog = (open: boolean) => (
    <I18nextProvider i18n={i18n}>
      <BillingHistoryDialog open={open} onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  const { rerender } = render(dialog(true))
  await screen.findByText('待确认')
  expect(screen.queryByText('充值后余额')).not.toBeInTheDocument()
  rerender(dialog(false))
  get.mockResolvedValueOnce({
    data: {
      success: true,
      data: {
        total: 1,
        items: [
          {
            ...order,
            status: 'success',
            quota_before: 500000,
            quota_after: 3000000,
            quota_per_unit: 500000,
          },
        ],
      },
    },
  })
  rerender(dialog(true))
  expect(await screen.findByText('$6')).toBeVisible()
  expect(screen.getByText('充值后余额')).toBeVisible()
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
          payment_method: 'stripe',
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

it('shows the credited token quantity after the conversion rate changes', async ({
  onTestFinished,
}) => {
  const previous = useSystemConfigStore.getState().config
  onTestFinished(() => useSystemConfigStore.getState().setConfig(previous))
  useSystemConfigStore.getState().setConfig({
    currency: {
      ...DEFAULT_CURRENCY_CONFIG,
      quotaDisplayType: 'TOKENS',
      quotaPerUnit: 1000000,
    },
  })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        total: 2,
        items: [
          {
            id: 1,
            status: 'success',
            amount: 1.5,
            credit_quota: 750000,
            quota_before: 10,
            quota_after: 750010,
            quota_per_unit: 500000,
            money: 1.5,
            trade_no: 'fractional-order',
            payment_method: 'alipay',
            create_time: 1,
          },
          {
            id: 2,
            status: 'success',
            amount: 1,
            credit_quota: 500000,
            quota_before: Number.MAX_SAFE_INTEGER - 500000,
            quota_after: Number.MAX_SAFE_INTEGER,
            quota_per_unit: 500000,
            money: 1,
            trade_no: 'wallet-limit',
            payment_method: 'alipay',
            create_time: 2,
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
  await screen.findByText('fractional-order')
  expect(screen.getByText('750000')).toBeVisible()
  expect(screen.getByText('750010')).toBeVisible()
  expect(screen.getByText('9007199254240991')).toBeVisible()
  expect(screen.getByText('9007199254740991')).toBeVisible()
})

it.each([
  { priceRatio: 7.3, paid: '584', saved: '146', full: '146' },
  { priceRatio: 0.000123, paid: '0.0098', saved: '0.0025', full: '0.0025' },
])(
  'translates recharge presets and minimum amount without changing precision at price ratio $priceRatio',
  async ({ priceRatio, paid, saved, full }) => {
    render(
      <I18nextProvider i18n={i18n}>
        <RechargeFormCard
          topupInfo={{
            enable_online_topup: true,
            enable_stripe_topup: false,
            pay_methods: [],
            min_topup: 1,
            stripe_min_topup: 1,
            amount_options: [100, 20],
            discount: {},
          }}
          presetAmounts={[{ value: 100, discount: 0.8 }, { value: 20 }]}
          selectedPreset={null}
          topupAmount={1}
          paymentAmount={priceRatio}
          priceRatio={priceRatio}
          calculating={false}
          paymentLoading={null}
          redemptionCode=''
          redeeming={false}
          onSelectPreset={vi.fn()}
          onTopupAmountChange={vi.fn()}
          onPaymentMethodSelect={vi.fn()}
          onRedemptionCodeChange={vi.fn()}
          onRedeem={vi.fn()}
        />
      </I18nextProvider>
    )
    expect(screen.getByRole('button', { name: /^100 / })).toHaveTextContent(
      `优惠 20%支付 ${paid} • 节省 ${saved}`
    )
    expect(screen.getByRole('button', { name: /^20 / })).toHaveTextContent(
      `支付 ${full}`
    )
    expect(screen.getByPlaceholderText('最低 1')).toBeVisible()
    await act(() => i18n.changeLanguage('en'))
    expect(screen.getByRole('button', { name: /^100 / })).toHaveTextContent(
      `20% OFFPay ${paid} • Save ${saved}`
    )
    expect(screen.getByRole('button', { name: /^20 / })).toHaveTextContent(
      `Pay ${full}`
    )
    expect(screen.getByPlaceholderText('Minimum 1')).toBeVisible()
  }
)
