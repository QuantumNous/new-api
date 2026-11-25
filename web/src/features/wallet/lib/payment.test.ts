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
import { describe, expect, test } from 'vitest'

import { DEFAULT_MIN_TOPUP, PAYMENT_TYPES } from '../constants'
import type { TopupInfo } from '../types'
import {
  dispatchSelectedPayment,
  getMinTopupAmount,
  isStripePayment,
  isWaffoPayment,
  isWaffoPancakePayment,
  isWechatPayPayment,
} from './payment'

describe('payment type classification', () => {
  test('keeps Waffo and Waffo Pancake on their dedicated flows', () => {
    expect(isWaffoPayment(PAYMENT_TYPES.WAFFO)).toBe(true)
    expect(isWaffoPayment(PAYMENT_TYPES.WAFFO_PANCAKE)).toBe(false)
    expect(isWaffoPancakePayment(PAYMENT_TYPES.WAFFO_PANCAKE)).toBe(true)
    expect(isWaffoPancakePayment(PAYMENT_TYPES.WAFFO)).toBe(false)
    expect(isStripePayment(PAYMENT_TYPES.STRIPE)).toBe(true)
  })

  test('keeps WeChat Pay on its dedicated QR flow', () => {
    expect(isWechatPayPayment(PAYMENT_TYPES.WECHATPAY)).toBe(true)
    expect(isWechatPayPayment(PAYMENT_TYPES.ALIPAY)).toBe(false)
    expect(isWechatPayPayment(PAYMENT_TYPES.STRIPE)).toBe(false)
  })
})

const makeProcessors = (calls: string[]) => ({
  regular: async (amount: number, type: string) => {
    calls.push(`regular:${amount}:${type}`)
    return false
  },
  waffo: async (amount: number, index: number) => {
    calls.push(`waffo:${amount}:${index}`)
    return true
  },
  waffoPancake: async () => {
    calls.push('pancake')
    return false
  },
  wechatpay: async (amount: number) => {
    calls.push(`wechatpay:${amount}`)
    return true
  },
})

describe('payment dispatch', () => {
  test('keeps the selected Waffo method index through confirmation', async () => {
    const calls: string[] = []
    const success = await dispatchSelectedPayment(
      { name: 'Waffo Card', type: PAYMENT_TYPES.WAFFO },
      120,
      3,
      makeProcessors(calls)
    )

    expect(success).toBe(true)
    expect(calls).toEqual(['waffo:120:3'])
  })

  test('does not create a Waffo order without a selected method index', async () => {
    let called = false
    const success = await dispatchSelectedPayment(
      { name: 'Waffo Card', type: PAYMENT_TYPES.WAFFO },
      120,
      null,
      {
        regular: async () => false,
        waffo: async () => {
          called = true
          return true
        },
        waffoPancake: async () => false,
        wechatpay: async () => false,
      }
    )

    expect(success).toBe(false)
    expect(called).toBe(false)
  })

  test('routes WeChat Pay to its QR order processor', async () => {
    const calls: string[] = []
    const success = await dispatchSelectedPayment(
      { name: 'WeChat Pay', type: PAYMENT_TYPES.WECHATPAY },
      50,
      null,
      makeProcessors(calls)
    )

    expect(success).toBe(true)
    expect(calls).toEqual(['wechatpay:50'])
  })
})

const makeTopupInfo = (overrides: Partial<TopupInfo>): TopupInfo => ({
  enable_online_topup: false,
  enable_stripe_topup: false,
  pay_methods: [],
  min_topup: 1,
  stripe_min_topup: 1,
  amount_options: [],
  discount: {},
  ...overrides,
})

describe('getMinTopupAmount', () => {
  test('uses the WeChat Pay minimum when WeChat Pay is the only enabled channel', () => {
    expect(
      getMinTopupAmount(
        makeTopupInfo({
          enable_wechatpay_topup: true,
          wechatpay_min_topup: 10,
        })
      )
    ).toBe(10)
  })

  test('falls back to the default minimum when WeChat Pay has no configured minimum', () => {
    expect(
      getMinTopupAmount(makeTopupInfo({ enable_wechatpay_topup: true }))
    ).toBe(DEFAULT_MIN_TOPUP)
  })
})
