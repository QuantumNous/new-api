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
  isWechatPayPayment,
} from './payment'

describe('payment type classification', () => {
  test('keeps WeChat Pay on its dedicated QR flow', () => {
    expect(isWechatPayPayment(PAYMENT_TYPES.WECHATPAY)).toBe(true)
    expect(isWechatPayPayment(PAYMENT_TYPES.ALIPAY)).toBe(false)
  })
})

const makeProcessors = (calls: string[]) => ({
  regular: async (amount: number, type: string) => {
    calls.push(`regular:${amount}:${type}`)
    return false
  },
  wechatpay: async (amount: number) => {
    calls.push(`wechatpay:${amount}`)
    return true
  },
})

describe('payment dispatch', () => {
  test('routes WeChat Pay to its QR order processor', async () => {
    const calls: string[] = []
    const success = await dispatchSelectedPayment(
      { name: 'WeChat Pay', type: PAYMENT_TYPES.WECHATPAY },
      50,
      makeProcessors(calls)
    )

    expect(success).toBe(true)
    expect(calls).toEqual(['wechatpay:50'])
  })

  test('routes every other method through the Epay flow with its type', async () => {
    const calls: string[] = []
    const success = await dispatchSelectedPayment(
      { name: 'Alipay', type: PAYMENT_TYPES.ALIPAY },
      120,
      makeProcessors(calls)
    )

    expect(success).toBe(false)
    expect(calls).toEqual(['regular:120:alipay'])
  })
})

const makeTopupInfo = (overrides: Partial<TopupInfo>): TopupInfo => ({
  enable_online_topup: false,
  pay_methods: [],
  min_topup: 1,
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

  test('uses the online topup minimum when the Epay gateway is enabled', () => {
    expect(
      getMinTopupAmount(makeTopupInfo({ enable_online_topup: true, min_topup: 5 }))
    ).toBe(5)
  })
})
