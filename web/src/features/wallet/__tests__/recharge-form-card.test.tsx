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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'

import { RechargeFormCard } from '../components/recharge-form-card'
import type { TopupInfo } from '../types'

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

const baseTopupInfo: TopupInfo = {
  enable_online_topup: true,
  enable_stripe_topup: false,
  pay_methods: [],
  min_topup: 1,
  stripe_min_topup: 1,
  amount_options: [10, 20],
  discount: {},
}

function renderCard(
  topupInfo: TopupInfo,
  options?: {
    topupAmount?: number
    customSelected?: boolean
    onTopupAmountChange?: (amount: number) => void
    onCustomSelectedChange?: (selected: boolean) => void
  }
) {
  return render(
    <I18nextProvider i18n={i18n}>
      <RechargeFormCard
        topupInfo={topupInfo}
        topupAmount={options?.topupAmount ?? 200}
        onTopupAmountChange={options?.onTopupAmountChange ?? vi.fn()}
        customSelected={options?.customSelected ?? true}
        onCustomSelectedChange={options?.onCustomSelectedChange ?? vi.fn()}
        onPaymentMethodSelect={vi.fn()}
      />
    </I18nextProvider>
  )
}

describe('RechargeFormCard amount selector', () => {
  it('lists only the administrator-configured RMB amounts plus the custom option', async () => {
    renderCard(baseTopupInfo)
    const user = userEvent.setup()

    const trigger = screen.getByRole('combobox', { name: 'Amount (RMB)' })
    await user.click(trigger)

    expect(await screen.findByRole('option', { name: '¥10' })).toBeVisible()
    expect(screen.getByRole('option', { name: '¥20' })).toBeVisible()
    expect(screen.getByRole('option', { name: 'Custom' })).toBeVisible()
    expect(
      screen.queryByRole('option', { name: '¥30' })
    ).not.toBeInTheDocument()
  })

  it('selecting a dropdown amount applies it as the topup amount and exits custom mode', async () => {
    const onTopupAmountChange = vi.fn()
    const onCustomSelectedChange = vi.fn()
    renderCard(baseTopupInfo, {
      onTopupAmountChange,
      onCustomSelectedChange,
    })
    const user = userEvent.setup()

    await user.click(screen.getByRole('combobox', { name: 'Amount (RMB)' }))
    await user.click(await screen.findByRole('option', { name: '¥10' }))

    expect(onTopupAmountChange).toHaveBeenCalledWith(10)
    expect(onCustomSelectedChange).toHaveBeenCalledWith(false)
  })

  it('shows the matching dropdown option when the current amount is configured and custom is not selected', () => {
    renderCard(baseTopupInfo, { topupAmount: 20, customSelected: false })

    expect(
      screen.getByRole('combobox', { name: 'Amount (RMB)' })
    ).toHaveTextContent('¥20')
  })

  it('defaults the dropdown to the first configured amount when no amount matches', () => {
    const onTopupAmountChange = vi.fn()
    renderCard(baseTopupInfo, {
      topupAmount: 200,
      customSelected: false,
      onTopupAmountChange,
    })

    expect(
      screen.getByRole('combobox', { name: 'Amount (RMB)' })
    ).toHaveTextContent('¥10')
  })

  it('shows the custom option as selected while in custom amount mode', () => {
    renderCard(baseTopupInfo, { topupAmount: 200, customSelected: true })

    expect(
      screen.getByRole('combobox', { name: 'Amount (RMB)' })
    ).toHaveTextContent('Custom')
  })

  it('selecting the custom option enters custom mode and resets the amount to the default 200', async () => {
    const onTopupAmountChange = vi.fn()
    const onCustomSelectedChange = vi.fn()
    renderCard(baseTopupInfo, {
      topupAmount: 20,
      customSelected: false,
      onTopupAmountChange,
      onCustomSelectedChange,
    })
    const user = userEvent.setup()

    await user.click(screen.getByRole('combobox', { name: 'Amount (RMB)' }))
    await user.click(await screen.findByRole('option', { name: 'Custom' }))

    expect(onCustomSelectedChange).toHaveBeenCalledWith(true)
    expect(onTopupAmountChange).toHaveBeenCalledWith(200)
  })

  it('hides the custom amount input when a dropdown amount is selected', () => {
    renderCard(baseTopupInfo, { topupAmount: 20, customSelected: false })

    expect(screen.queryByLabelText('Custom Amount')).not.toBeInTheDocument()
  })

  it('keeps the amount to pay visible when a dropdown amount is selected', () => {
    renderCard(baseTopupInfo, { topupAmount: 20, customSelected: false })

    const row = screen.getByText('Amount to pay:').closest('div')
    expect(row).toHaveTextContent('¥20')
    expect(
      document.querySelector('img[src="/guantou-coin.svg"]')?.closest('div')
    ).toBe(row)
  })

  it('shows the custom amount input next to the amount selector when custom is selected', () => {
    renderCard(baseTopupInfo, { topupAmount: 200, customSelected: true })

    const input = screen.getByLabelText('Custom Amount')
    expect(input).toBeVisible()
    const grid = input.parentElement?.parentElement
    expect(grid).toHaveClass('grid', 'grid-cols-2')
    expect(
      screen.getByRole('combobox', { name: 'Amount (RMB)' }).parentElement
    ).toBe(grid)
  })

  it('keeps the custom amount input when no amounts are configured', () => {
    renderCard(
      { ...baseTopupInfo, amount_options: [] },
      { topupAmount: 200, customSelected: false }
    )

    expect(screen.getByLabelText('Custom Amount')).toBeVisible()
    expect(
      screen.queryByRole('combobox', { name: 'Amount (RMB)' })
    ).not.toBeInTheDocument()
  })

  it('fills the custom amount input with the current amount and updates on change', async () => {
    const onTopupAmountChange = vi.fn()
    renderCard(baseTopupInfo, { topupAmount: 200, onTopupAmountChange })
    const user = userEvent.setup()

    const input = screen.getByLabelText('Custom Amount')
    expect(input).toHaveValue(200)

    await user.clear(input)
    await user.type(input, '150')
    await waitFor(() =>
      expect(onTopupAmountChange).toHaveBeenLastCalledWith(150)
    )
  })

  it('shows a ¥ prefix inside the custom amount input', () => {
    renderCard(baseTopupInfo, { topupAmount: 200, customSelected: true })

    const input = screen.getByLabelText('Custom Amount')
    const prefix = screen.getByText('¥')
    expect(prefix).toBeVisible()
    expect(prefix.parentElement).toBe(input.parentElement)
  })

  it('multiplies the credited Guantou coins by the topup group ratio while the amount to pay stays in yuan', () => {
    renderCard(
      { ...baseTopupInfo, topup_group_ratio: 2 },
      { topupAmount: 200, customSelected: true }
    )

    const row = screen.getByText('Amount to pay:').closest('div')
    expect(row).toHaveTextContent('¥200')
    expect(row).toHaveTextContent('Your VIP ratio 2')
    const coinAmount = screen.getByText('400')
    expect(coinAmount).toBeVisible()
    expect(coinAmount.closest('div')).toBe(row)
  })

  it('shows the amount-to-pay formula with the VIP ratio applied', () => {
    renderCard(
      { ...baseTopupInfo, topup_group_ratio: 1.2 },
      { topupAmount: 200, customSelected: true }
    )

    const row = screen.getByText('Amount to pay:').closest('div')
    expect(row).toHaveTextContent('¥200')
    expect(row).toHaveTextContent('×')
    expect(row).toHaveTextContent('Your VIP ratio 1.2')
    expect(row).toHaveTextContent('=')
    expect(row).toHaveTextContent('240')
  })

  it('shows a VIP ratio of 1 when no group ratio is configured', () => {
    renderCard(baseTopupInfo, { topupAmount: 200, customSelected: true })

    const row = screen.getByText('Amount to pay:').closest('div')
    expect(row).toHaveTextContent('¥200')
    expect(row).toHaveTextContent('Your VIP ratio 1')
    expect(row).toHaveTextContent('200')
  })

  it('translates the VIP ratio label into Chinese', async () => {
    renderCard(
      { ...baseTopupInfo, topup_group_ratio: 1.2 },
      { topupAmount: 200, customSelected: true }
    )
    await i18n.changeLanguage('zh')

    const row = screen.getByText('待支付金额：').closest('div')
    expect(row).toHaveTextContent('您的VIP倍率 1.2')
    expect(row).toHaveTextContent('¥200')
    expect(row).toHaveTextContent('240')
  })

  it('shows the amount to pay with a ¥ symbol and no exchange rate applied', () => {
    renderCard(baseTopupInfo, { topupAmount: 200, customSelected: true })

    const row = screen.getByText('Amount to pay:').closest('div')
    expect(row).toHaveTextContent('¥200')
    expect(row).not.toHaveTextContent('1460')
  })

  it('shows the credited Guantou coin amount with the coin icon next to the amount to pay', () => {
    renderCard(baseTopupInfo, { topupAmount: 200, customSelected: true })

    const row = screen.getByText('Amount to pay:').closest('div')
    const coinIcon = document.querySelector('img[src="/guantou-coin.svg"]')
    expect(coinIcon).toBeVisible()
    expect(coinIcon?.closest('div')).toBe(row)
    expect(row).toHaveTextContent('200')
  })

  it('does not render the redemption code section', () => {
    renderCard(baseTopupInfo)

    expect(screen.queryByText('Have a Code?')).not.toBeInTheDocument()
    expect(
      screen.queryByPlaceholderText('Enter your redemption code')
    ).not.toBeInTheDocument()
  })
})

describe('RechargeFormCard channel gating', () => {
  it('shows the WeChat Pay method under its brand name when WeChat Pay is the only enabled channel', () => {
    renderCard({
      ...baseTopupInfo,
      enable_online_topup: false,
      enable_wechatpay_topup: true,
      wechatpay_min_topup: 10,
      pay_methods: [{ name: 'WeChat Pay', type: 'wechatpay', min_topup: 10 }],
    })

    expect(screen.getByRole('button', { name: 'WeChat' })).toBeVisible()
    expect(
      screen.queryByRole('button', { name: /WeChat Pay/ })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByText(
        'Online topup is not enabled. Please contact administrator.'
      )
    ).not.toBeInTheDocument()
  })

  it('renders the WeChat Pay method name as 微信 in Chinese', async () => {
    renderCard({
      ...baseTopupInfo,
      enable_online_topup: false,
      enable_wechatpay_topup: true,
      wechatpay_min_topup: 10,
      pay_methods: [{ name: 'WeChat Pay', type: 'wechatpay', min_topup: 10 }],
    })
    await i18n.changeLanguage('zh')

    expect(screen.getByRole('button', { name: '微信' })).toBeVisible()
  })

  it('shows the disabled alert when no online channel is enabled', () => {
    renderCard({ ...baseTopupInfo, enable_online_topup: false })

    expect(
      screen.getByText(
        'Online topup is not enabled. Please contact administrator.'
      )
    ).toBeVisible()
  })
})

describe('RechargeFormCard payment method layout', () => {
  it('keeps two payment methods side by side in equal columns that scale with the card', () => {
    renderCard({
      ...baseTopupInfo,
      pay_methods: [
        { name: 'WeChat Pay', type: 'wechatpay', min_topup: 10 },
        { name: 'Card', type: 'stripe', min_topup: 10 },
      ],
    })

    const grid = screen.getByRole('button', { name: 'WeChat' }).parentElement
    expect(grid).toHaveClass('grid-cols-2')
    expect(grid).not.toHaveClass('lg:grid-cols-3')
    expect(screen.getByRole('button', { name: 'Card' }).parentElement).toBe(
      grid
    )
  })
})
