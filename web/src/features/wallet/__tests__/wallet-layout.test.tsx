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

import { Wallet } from '../index'

const { getSelf, SubscriptionPlansCard } = vi.hoisted(() => ({
  getSelf: vi.fn(),
  SubscriptionPlansCard: vi.fn(),
}))

vi.mock('@/lib/api', () => ({
  getSelf,
}))

vi.mock('../hooks', () => ({
  useTopupInfo: () => ({ topupInfo: null, loading: false }),
  usePayment: () => ({ processing: false, processPayment: vi.fn() }),
  useCreemPayment: () => ({ processing: false, processCreemPayment: vi.fn() }),
  useWaffoPayment: () => ({ processing: false, processWaffoPayment: vi.fn() }),
  useWaffoPancakePayment: () => ({
    processing: false,
    processWaffoPancakePayment: vi.fn(),
  }),
  useWechatPayPayment: () => ({
    dialogOpen: false,
    closeDialog: vi.fn(),
    order: null,
    status: 'pending',
    creating: false,
    checking: false,
    pollTimedOut: false,
    createOrder: vi.fn(),
    refreshStatus: vi.fn(),
  }),
}))

vi.mock('../components/subscription-plans-card', () => ({
  SubscriptionPlansCard,
}))

vi.mock('../components/dialogs/billing-history-dialog', () => ({
  BillingHistoryDialog: () => null,
}))

const i18n = createInstance()

beforeEach(async () => {
  getSelf.mockReset()
  getSelf.mockResolvedValue({ success: true, data: { quota: 0 } })
  SubscriptionPlansCard.mockReset()
  await i18n.use(initReactI18next).init({
    lng: 'en',
    fallbackLng: false,
    nsSeparator: false,
    resources: { en, zh },
    interpolation: { escapeValue: false },
  })
})

function renderWallet() {
  render(
    <I18nextProvider i18n={i18n}>
      <Wallet />
    </I18nextProvider>
  )
}

describe('Wallet page layout', () => {
  it('places the Add Funds segment in a half-width column of the page grid', async () => {
    SubscriptionPlansCard.mockReturnValue(
      <div data-testid='subscription-panel' />
    )
    renderWallet()
    await screen.findByText('Current Balance')

    const addFunds = document.querySelector('#wallet-add-funds')
    expect(addFunds).not.toBeNull()
    const grid = addFunds?.parentElement
    expect(grid).toHaveClass('grid', 'lg:grid-cols-2', 'lg:items-start')
    expect(addFunds).not.toHaveClass('lg:col-span-2')

    expect(grid?.children).toHaveLength(2)
    expect(grid?.children[0]).toBe(addFunds)
    expect(grid?.children[1]).toBe(screen.getByTestId('subscription-panel'))
  })

  it('keeps the Add Funds segment at half width when no subscription panel is shown', async () => {
    SubscriptionPlansCard.mockReturnValue(null)
    renderWallet()
    await screen.findByText('Current Balance')

    const addFunds = document.querySelector('#wallet-add-funds')
    expect(addFunds).not.toBeNull()
    const grid = addFunds?.parentElement
    expect(grid).toHaveClass('lg:grid-cols-2')
    // Without a panel the segment still occupies only the first of the two
    // equal columns instead of stretching across the full page width.
    expect(grid?.children).toHaveLength(1)
    expect(grid?.children[0]).toBe(addFunds)
  })
})
