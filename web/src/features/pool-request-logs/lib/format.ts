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
/**
 * A list price in US dollars, never converted to the site currency. Per
 * request prices are often below a cent, so up to six decimals are kept
 * (the shared USD formatter stops at four).
 */
export function formatListCostUSD(
  value: number,
  locale: string | undefined
): string {
  return new Intl.NumberFormat(locale, {
    style: 'currency',
    currency: 'USD',
    // "$", not "US$" in Chinese and other locales.
    currencyDisplay: 'narrowSymbol',
    minimumFractionDigits: 2,
    maximumFractionDigits: 6,
  }).format(value || 0)
}
