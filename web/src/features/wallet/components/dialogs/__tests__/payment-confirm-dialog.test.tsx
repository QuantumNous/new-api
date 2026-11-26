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
import zh from '@/i18n/locales/zh.json'

import type { PaymentMethod } from '../../../types'
import { PaymentConfirmDialog } from '../payment-confirm-dialog'

const i18n = createInstance()

beforeEach(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'en',
    fallbackLng: false,
    nsSeparator: false,
    resources: { en, zh },
    interpolation: { escapeValue: false },
  })
})

function renderDialog(options?: {
  topupAmount?: number
  discountRate?: number
  paymentMethod?: PaymentMethod
}) {
  return render(
    <I18nextProvider i18n={i18n}>
      <PaymentConfirmDialog
        open
        onOpenChange={vi.fn()}
        onConfirm={vi.fn()}
        topupAmount={options?.topupAmount ?? 200}
        paymentMethod={
          options?.paymentMethod ?? { name: 'Alipay', type: 'alipay' }
        }
        processing={false}
        discountRate={options?.discountRate}
      />
    </I18nextProvider>
  )
}

describe('PaymentConfirmDialog amounts', () => {
  it('does not show a separate Guantou coin row since the coin amount lives on the recharge form', () => {
    renderDialog({ topupAmount: 200 })

    expect(screen.queryByText('Recharge Guantou Coin')).not.toBeInTheDocument()
    expect(
      document.querySelector('img[src="/guantou-coin.svg"]')
    ).not.toBeInTheDocument()
    expect(screen.queryByText('1460')).not.toBeInTheDocument()
  })

  it('shows the You Pay amount with a ¥ symbol', () => {
    renderDialog({ topupAmount: 200 })

    expect(screen.getByText('¥200')).toBeVisible()
  })

  it('applies the preset discount to the amount you pay', () => {
    renderDialog({ topupAmount: 100, discountRate: 0.8 })

    expect(screen.getByText('¥80')).toBeVisible()
    expect(screen.getByText('¥100')).toBeVisible()
    expect(screen.getByText('You save')).toBeVisible()
    expect(screen.getByText('¥20')).toBeVisible()
  })

  it('renders the WeChat Pay method under its brand name', () => {
    renderDialog({
      paymentMethod: { name: 'WeChat Pay', type: 'wechatpay' },
    })

    expect(screen.getByText('WeChat', { selector: 'span' })).toBeVisible()
    expect(screen.queryByText('WeChat Pay')).not.toBeInTheDocument()
  })

  it('renders the payment label and method name in Chinese', async () => {
    renderDialog({
      paymentMethod: { name: 'WeChat Pay', type: 'wechatpay' },
    })
    await i18n.changeLanguage('zh')

    expect(screen.getByText('您支付')).toBeVisible()
    expect(screen.getByText('微信', { selector: 'span' })).toBeVisible()
  })
})
