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
import type { UsageNumbers } from '../types'

/**
 * A list price in US dollars with two decimals, never converted to the site
 * currency (the figures are sums; per request prices use six decimals).
 */
export function formatUsageUSD(
  value: number,
  locale: Intl.LocalesArgument
): string {
  return new Intl.NumberFormat(locale, {
    style: 'currency',
    currency: 'USD',
    // "$", not "US$" in Chinese and other locales.
    currencyDisplay: 'narrowSymbol',
    minimumFractionDigits: 2,
    maximumFractionDigits: 2,
  }).format(value || 0)
}

/** Input, output, cache read and cache write tokens together. */
export function totalTokens(numbers: UsageNumbers): number {
  return (
    numbers.input_tokens +
    numbers.output_tokens +
    numbers.cache_read_tokens +
    numbers.cache_write_tokens
  )
}
