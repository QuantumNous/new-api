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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { SubscriptionPlansCard } from '../components/subscription-plans-card'

afterEach(() => {
  vi.restoreAllMocks()
})

it.each([
  {
    name: 'offers configured subscription products without wallet products',
    settings: {
      enable_stripe_subscription: true,
      enable_creem_subscription: true,
      enable_waffo_pancake_subscription: true,
    },
    methods: ['Stripe', 'Creem', 'Waffo Pancake'],
  },
  {
    name: 'respects an explicit subscription restriction',
    settings: {
      enable_stripe_topup: true,
      enable_stripe_subscription: false,
      enable_creem_subscription: true,
    },
    methods: ['Creem'],
  },
  {
    name: 'falls back to wallet flags on older servers',
    settings: { enable_stripe_topup: true },
    methods: ['Stripe'],
  },
])('$name', async ({ settings, methods }) => {
  const i18n = createInstance()
  await i18n.use(initReactI18next).init({
    lng: 'en',
    resources: { en: { translation: {} } },
  })
  const plan = {
    id: 12,
    title: 'Pro',
    price_amount: 20,
    duration_unit: 'day',
    duration_value: 30,
    stripe_price_id: 'price_pro',
    creem_product_id: 'prod_pro',
    waffo_pancake_product_id: 'pancake_pro',
    allow_balance_pay: false,
    enabled: true,
  }
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: url === '/api/subscription/plans' ? [{ plan }] : {},
    },
  }))
  const info = {
    enable_online_topup: false,
    enable_stripe_topup: false,
    pay_methods: [],
    min_topup: 1,
    stripe_min_topup: 1,
    amount_options: [],
    discount: {},
    ...settings,
  }
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={new QueryClient()}>
        <SubscriptionPlansCard topupInfo={info} />
      </QueryClientProvider>
    </I18nextProvider>
  )
  fireEvent.click(await screen.findByRole('button', { name: 'Subscribe Now' }))
  await screen.findByRole('dialog')
  for (const name of ['Stripe', 'Creem', 'Waffo Pancake']) {
    const option = screen.queryByRole('button', { name })
    if (methods.includes(name)) expect(option).toBeInTheDocument()
    else expect(option).not.toBeInTheDocument()
  }
})
