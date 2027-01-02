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
import { SubscriptionPlansCard } from '../components/subscription-plans-card'

vi.mock(
  '@/features/subscriptions/components/dialogs/subscription-purchase-dialog',
  () => ({ SubscriptionPurchaseDialog: () => null })
)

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

it.each([
  [500000, 500000, 'active', '已用完', false],
  [500001, 500000, 'active', '已用完', false],
  [499999, 500000, 'active', '生效', true],
  [0, 0, 'active', '生效', false],
  [500000, 500000, 'expired', '已过期', false],
  [500000, 500000, 'cancelled', '已取消', false],
] as const)(
  'shows %s/%s (%s) as %s',
  async (used, total, status, label, showBar) => {
    const now = Math.floor(Date.now() / 1000)
    const record = {
      subscription: {
        id: 1,
        plan_id: 1,
        status,
        amount_used: used,
        amount_total: total,
        end_time: status === 'expired' ? now - 60 : now + 86400,
        next_reset_time: now + 3600,
      },
    }
    vi.spyOn(api, 'get').mockImplementation(async (url) => ({
      data: {
        success: true,
        data:
          url === '/api/subscription/self'
            ? {
                subscriptions: status === 'active' ? [record] : [],
                all_subscriptions: [record],
              }
            : [],
      },
    }))
    render(
      <I18nextProvider i18n={i18n}>
        <SubscriptionPlansCard topupInfo={null} />
      </I18nextProvider>
    )
    await screen.findByRole('combobox')
    expect(screen.getByText(label)).toBeVisible()
    expect(screen.queryAllByRole('progressbar')).toHaveLength(showBar ? 1 : 0)
    if (label === '已用完') {
      expect(screen.getByText('1 已用完')).toBeVisible()
      expect(screen.queryByText('1 活跃')).not.toBeInTheDocument()
      expect(screen.getByText(/下一次重置/)).toBeVisible()
      expect(screen.getByText(/剩余 \$0$/)).toBeVisible()
    }
  }
)

it('stops counting a used-up subscription when it expires without a refresh', async ({
  onTestFinished,
}) => {
  const endTime = Math.floor(Date.now() / 1000) + 60
  const record = {
    subscription: {
      id: 1,
      status: 'active',
      amount_used: 500000,
      amount_total: 500000,
      end_time: endTime,
    },
  }
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data:
        url === '/api/subscription/self'
          ? { subscriptions: [record], all_subscriptions: [record] }
          : [],
    },
  }))
  const card = (userQuota: number) => (
    <I18nextProvider i18n={i18n}>
      <SubscriptionPlansCard topupInfo={null} userQuota={userQuota} />
    </I18nextProvider>
  )
  const { rerender } = render(card(1))
  expect(await screen.findByText('1 已用完')).toBeVisible()

  const clock = vi.spyOn(Date, 'now').mockReturnValue((endTime + 1) * 1000)
  onTestFinished(() => clock.mockRestore())
  rerender(card(0))
  expect(screen.getByText('已过期')).toBeVisible()
  expect(screen.queryByText('1 已用完')).not.toBeInTheDocument()
  expect(screen.getByText('1 已过期')).toBeVisible()
  expect(screen.getByText('无生效')).toBeVisible()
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
        total: 1,
        items: [
          {
            id: 1,
            status: 'success',
            amount: 1.5,
            credit_quota: 750000,
            money: 1.5,
            trade_no: 'fractional-order',
            payment_method: 'alipay',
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
  await screen.findByText('fractional-order')
  expect(screen.getByText('750000')).toBeVisible()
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
