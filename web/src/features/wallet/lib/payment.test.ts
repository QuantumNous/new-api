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
import { afterEach, describe, expect, test, vi } from 'vitest'

import { PAYMENT_TYPES } from '../constants'
import {
  dispatchSelectedPayment,
  isStripePayment,
  isWaffoPayment,
  isWaffoPancakePayment,
  submitPaymentForm,
} from './payment'

describe('payment type classification', () => {
  test('keeps Waffo and Waffo Pancake on their dedicated flows', () => {
    expect(isWaffoPayment(PAYMENT_TYPES.WAFFO)).toBe(true)
    expect(isWaffoPayment(PAYMENT_TYPES.WAFFO_PANCAKE)).toBe(false)
    expect(isWaffoPancakePayment(PAYMENT_TYPES.WAFFO_PANCAKE)).toBe(true)
    expect(isWaffoPancakePayment(PAYMENT_TYPES.WAFFO)).toBe(false)
    expect(isStripePayment(PAYMENT_TYPES.STRIPE)).toBe(true)
  })
})

describe('payment dispatch', () => {
  test('keeps the selected Waffo method index through confirmation', async () => {
    const calls: string[] = []
    const success = await dispatchSelectedPayment(
      { name: 'Waffo Card', type: PAYMENT_TYPES.WAFFO },
      120,
      3,
      {
        regular: async () => {
          calls.push('regular')
          return false
        },
        waffo: async (amount, index) => {
          calls.push(`waffo:${amount}:${index}`)
          return true
        },
        waffoPancake: async () => {
          calls.push('pancake')
          return false
        },
      }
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
      }
    )

    expect(success).toBe(false)
    expect(called).toBe(false)
  })
})

describe('submitPaymentForm', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  test('navigates directly when params are empty', () => {
    const navigate = vi.fn()
    const open = vi.spyOn(window, 'open').mockReturnValue(null)
    const submit = vi
      .spyOn(HTMLFormElement.prototype, 'submit')
      .mockImplementation(() => {})

    const ok = submitPaymentForm(
      'https://pay.example.com/pay/submit/202612310001/',
      {},
      navigate
    )

    expect(ok).toBe(true)
    expect(navigate).toHaveBeenCalledWith(
      'https://pay.example.com/pay/submit/202612310001/'
    )
    expect(open).not.toHaveBeenCalled()
    expect(submit).not.toHaveBeenCalled()
  })

  test('submits a hidden POST form when params are non-empty', () => {
    const navigate = vi.fn()
    const submit = vi
      .spyOn(HTMLFormElement.prototype, 'submit')
      .mockImplementation(() => {})
    const ok = submitPaymentForm(
      'https://pay.example.com/submit.php',
      {
        pid: '1001',
        sign: 'md5sig',
      },
      navigate
    )

    expect(ok).toBe(true)
    expect(submit).toHaveBeenCalledTimes(1)
    expect(navigate).not.toHaveBeenCalled()
  })

  test('rejects unsafe redirect protocols without navigating or submitting', () => {
    const navigate = vi.fn()
    const submit = vi
      .spyOn(HTMLFormElement.prototype, 'submit')
      .mockImplementation(() => {})

    expect(submitPaymentForm('javascript:alert(1)', {}, navigate)).toBe(false)
    expect(
      submitPaymentForm('javascript:alert(1)', { pid: '1001' }, navigate)
    ).toBe(false)
    expect(navigate).not.toHaveBeenCalled()
    expect(submit).not.toHaveBeenCalled()
  })
})
