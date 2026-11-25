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
import { render, screen } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import en from '@/i18n/locales/en.json'

import { RechargeFormCard } from '../components/recharge-form-card'
import type { TopupInfo } from '../types'

const i18n = createInstance()

beforeEach(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'en',
    fallbackLng: false,
    nsSeparator: false,
    resources: { en },
    interpolation: { escapeValue: false },
  })
})

const baseTopupInfo: TopupInfo = {
  enable_online_topup: false,
  enable_stripe_topup: false,
  pay_methods: [],
  min_topup: 1,
  stripe_min_topup: 1,
  amount_options: [10, 20],
  discount: {},
}

function renderCard(topupInfo: TopupInfo) {
  return render(
    <I18nextProvider i18n={i18n}>
      <RechargeFormCard
        topupInfo={topupInfo}
        presetAmounts={[{ value: 10 }, { value: 20 }]}
        selectedPreset={null}
        topupAmount={10}
        paymentAmount={10}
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
}

describe('RechargeFormCard channel gating', () => {
  it('shows the WeChat Pay method instead of the disabled alert when WeChat Pay is the only enabled channel', () => {
    renderCard({
      ...baseTopupInfo,
      enable_wechatpay_topup: true,
      wechatpay_min_topup: 10,
      pay_methods: [
        { name: 'WeChat Pay', type: 'wechatpay', min_topup: 10 },
      ],
    })

    expect(screen.getByRole('button', { name: /WeChat Pay/ })).toBeVisible()
    expect(
      screen.queryByText(
        'Online topup is not enabled. Please use redemption code or contact administrator.'
      )
    ).not.toBeInTheDocument()
  })

  it('shows the disabled alert when no online channel is enabled', () => {
    renderCard(baseTopupInfo)

    expect(
      screen.getByText(
        'Online topup is not enabled. Please use redemption code or contact administrator.'
      )
    ).toBeVisible()
  })
})
