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

import { PAYMENT_TYPES } from '../constants'
import { requestPaymentAmount } from './use-payment'

describe('payment amount routing', () => {
  const makeCalculators = (calls: string[]) => ({
    regular: async () => {
      calls.push('regular')
      return { success: true, data: '1' }
    },
    stripe: async () => {
      calls.push('stripe')
      return { success: true, data: '2' }
    },
    waffo: async (request: { amount: number }) => {
      calls.push(`waffo:${request.amount}`)
      return { success: true, data: '18.75' }
    },
    waffoPancake: async () => {
      calls.push('pancake')
      return { success: true, data: '4' }
    },
    wechatpay: async (request: { amount: number }) => {
      calls.push(`wechatpay:${request.amount}`)
      return { success: true, data: String(request.amount) }
    },
  })

  test('uses the dedicated Waffo amount calculator', async () => {
    const calls: string[] = []
    const amount = await requestPaymentAmount(120, PAYMENT_TYPES.WAFFO, makeCalculators(calls))

    expect(amount).toBe(18.75)
    expect(calls).toEqual(['waffo:120'])
  })

  test('uses the WeChat Pay calculator that charges 1:1 in yuan', async () => {
    const calls: string[] = []
    const amount = await requestPaymentAmount(50, PAYMENT_TYPES.WECHATPAY, makeCalculators(calls))

    expect(amount).toBe(50)
    expect(calls).toEqual(['wechatpay:50'])
  })
})
