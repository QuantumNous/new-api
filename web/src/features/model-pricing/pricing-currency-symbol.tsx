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
import { CurrencyIcon } from '@/components/currency-value'
import { isBillingGTCDisplay } from '@/lib/currency'

import { formatPricingAmount, type PricingCurrency } from './currency'

/**
 * The currency symbol for the model pricing editor. The editor has its own
 * currency context (USD or the site display currency): when the site displays
 * GTC the '$' symbol is replaced with the guantou icon, other currencies keep
 * their regular symbol.
 */
export function PricingCurrencySymbol({
  currency,
}: {
  currency: PricingCurrency
}) {
  if (currency.symbol === '$' && isBillingGTCDisplay()) {
    return <CurrencyIcon />
  }
  return currency.symbol
}

/**
 * A pricing-editor amount rendered through `formatPricingAmount`. In the GTC
 * editor currency the '$' is replaced with the guantou icon; other currencies
 * keep their symbol inside the formatted string.
 */
export function PricingAmount({
  value,
  currency,
}: {
  value: string | number
  currency: PricingCurrency
}) {
  if (currency.symbol === '$' && isBillingGTCDisplay()) {
    return (
      <>
        <CurrencyIcon />
        {formatPricingAmount(value, currency, false)}
      </>
    )
  }
  return formatPricingAmount(value, currency)
}

const PRICE_VALUE_PATTERN = /^[\d,]+(\.\d+)?$/

/**
 * A preview value produced by `buildPreviewRows` (symbol-less when the editor
 * currency is USD). Amount strings get the guantou icon prefix when the site
 * displays GTC, fall back to the plain '$' symbol otherwise; labels such as
 * 'Empty' or '× 2' are rendered unchanged.
 */
export function PricingPreviewValue({
  value,
  currency,
}: {
  value: string
  currency: PricingCurrency
}) {
  if (currency.symbol !== '$' || !PRICE_VALUE_PATTERN.test(value)) {
    return value
  }
  if (isBillingGTCDisplay()) {
    return (
      <>
        <CurrencyIcon /> {value}
      </>
    )
  }
  return `$${value}`
}
