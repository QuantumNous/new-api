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
import { getServerMessage } from '@/lib/server-error-message'

import {
  PAYMENT_TYPES,
  DEFAULT_PRESET_MULTIPLIERS,
  DEFAULT_PAYMENT_TYPE,
  DEFAULT_MIN_TOPUP,
} from '../constants'
import type { PaymentMethod, PresetAmount, TopupInfo } from '../types'

// ============================================================================
// Payment Processing Functions
// ============================================================================

/**
 * Payment endpoints answer errors as {"message": "error", "data": text}. When
 * the response also carries a message_key, this is its translation; callers
 * fall back to the text they already read.
 */
export function getPaymentErrorTranslation(
  response: unknown
): string | undefined {
  if (!response || typeof response !== 'object') return undefined
  const body = response as Record<string, unknown>
  if (typeof body.message_key !== 'string' || !body.message_key) {
    return undefined
  }
  return getServerMessage(body)
}

/**
 * Check if browser is Safari
 */
function isSafariBrowser(): boolean {
  return (
    navigator.userAgent.includes('Safari') &&
    !navigator.userAgent.includes('Chrome')
  )
}

/**
 * Submit payment form (for non-Stripe payments)
 */
export function submitPaymentForm(
  url: string,
  params: Record<string, unknown>
): void {
  const form = document.createElement('form')
  form.action = url
  form.method = 'POST'

  // Don't open in new tab for Safari
  if (!isSafariBrowser()) {
    form.target = '_blank'
  }

  // Add form parameters
  Object.entries(params).forEach(([key, value]) => {
    const input = document.createElement('input')
    input.type = 'hidden'
    input.name = key
    input.value = String(value)
    form.appendChild(input)
  })

  document.body.appendChild(form)
  form.submit()
  document.body.removeChild(form)
}

/**
 * Check if payment method is Stripe
 */
export function isStripePayment(paymentType: string): boolean {
  return paymentType === PAYMENT_TYPES.STRIPE
}

/**
 * Check if payment method is Waffo
 */
export function isWaffoPayment(paymentType: string): boolean {
  return paymentType === PAYMENT_TYPES.WAFFO
}

/**
 * Check if payment method is Waffo Pancake
 *
 * Pancake is a metered-style payment that goes through a dedicated checkout
 * URL flow rather than the generic epay form submission, so it must be
 * special-cased in payment dispatch logic.
 */
export function isWaffoPancakePayment(paymentType: string): boolean {
  return paymentType === PAYMENT_TYPES.WAFFO_PANCAKE
}

export interface PaymentProcessors {
  regular: (topupAmount: number, paymentType: string) => Promise<boolean>
  waffo: (topupAmount: number, payMethodIndex: number) => Promise<boolean>
  waffoPancake: (topupAmount: number) => Promise<boolean>
}

export async function dispatchSelectedPayment(
  paymentMethod: PaymentMethod,
  topupAmount: number,
  waffoMethodIndex: number | null,
  processors: PaymentProcessors
): Promise<boolean> {
  if (isWaffoPayment(paymentMethod.type)) {
    if (waffoMethodIndex === null) {
      return false
    }
    return processors.waffo(topupAmount, waffoMethodIndex)
  }

  if (isWaffoPancakePayment(paymentMethod.type)) {
    return processors.waffoPancake(topupAmount)
  }

  return processors.regular(topupAmount, paymentMethod.type)
}

/** A method-specific minimum can raise its own provider's minimum only. */
export function getPaymentMinimum(
  info: TopupInfo | null,
  method: Pick<PaymentMethod, 'type' | 'min_topup'>
): number {
  let minimum = info?.min_topup ?? DEFAULT_MIN_TOPUP
  if (isStripePayment(method.type)) {
    minimum = info?.stripe_min_topup ?? DEFAULT_MIN_TOPUP
  } else if (isWaffoPancakePayment(method.type)) {
    minimum = info?.waffo_pancake_min_topup ?? DEFAULT_MIN_TOPUP
  } else if (isWaffoPayment(method.type)) {
    minimum = info?.waffo_min_topup ?? DEFAULT_MIN_TOPUP
  }
  return Math.max(minimum, method.min_topup ?? 0)
}

/** Seed the default quote and generated presets from the same provider. */
export function getMinTopupAmount(info: TopupInfo | null): number {
  return getPaymentMinimum(
    info,
    info?.pay_methods[0] ?? { type: getDefaultPaymentType(info) }
  )
}

/** The amount input is shared by all available payment methods. */
export function getLowestTopupAmount(info: TopupInfo | null): number {
  if (!info) return DEFAULT_MIN_TOPUP
  const minima = info.pay_methods.map((method) =>
    getPaymentMinimum(info, method)
  )
  if (info.enable_waffo_topup && info.waffo_pay_methods?.length) {
    minima.push(getPaymentMinimum(info, { type: PAYMENT_TYPES.WAFFO }))
  }
  if (minima.length) return Math.min(...minima)
  return getMinTopupAmount(info)
}

export function getDefaultPaymentType(
  info: TopupInfo | null,
  amount?: number
): string {
  if (!info) return DEFAULT_PAYMENT_TYPE
  const available = info.pay_methods.find(
    (method) =>
      amount === undefined || amount >= getPaymentMinimum(info, method)
  )
  if (available) return available.type
  if (
    info.enable_waffo_topup &&
    info.waffo_pay_methods?.length &&
    (amount === undefined ||
      amount >= (info.waffo_min_topup ?? DEFAULT_MIN_TOPUP))
  ) {
    return PAYMENT_TYPES.WAFFO
  }
  if (info.pay_methods.length) return info.pay_methods[0].type
  if (info.enable_stripe_topup) return PAYMENT_TYPES.STRIPE
  if (info.enable_waffo_topup) return PAYMENT_TYPES.WAFFO
  if (info.enable_waffo_pancake_topup) return PAYMENT_TYPES.WAFFO_PANCAKE
  return DEFAULT_PAYMENT_TYPE
}

/**
 * Generate preset amounts based on minimum topup
 */
export function generatePresetAmounts(minAmount: number): PresetAmount[] {
  return DEFAULT_PRESET_MULTIPLIERS.map((multiplier) => ({
    value: minAmount * multiplier,
  }))
}

/**
 * Merge custom preset amounts with discounts
 */
export function mergePresetAmounts(
  amountOptions: number[],
  discounts: Record<number, number>
): PresetAmount[] {
  if (!amountOptions || amountOptions.length === 0) {
    return []
  }

  return amountOptions.map((amount) => ({
    value: amount,
    discount: discounts[amount] || 1.0,
  }))
}
