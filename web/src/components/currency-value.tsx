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
import {
  formatBillingCurrencyFromUSD,
  formatCurrencyFromUSD,
  formatLocalCurrencyAmount,
  formatQuotaWithCurrency,
  getCurrencyDisplay,
  isBillingGTCDisplay,
  type CurrencyFormatOptions,
} from '@/lib/currency'

type CurrencyValueProps =
  | {
      /** Quota amount in raw quota units, converted to the display currency. */
      quota: number
      options?: CurrencyFormatOptions
    }
  | {
      /** Amount stored in system USD units, converted to the display currency. */
      amountUSD: number
      options?: CurrencyFormatOptions
    }
  | {
      /** Amount already in the local display currency. */
      displayAmount: number
      options?: CurrencyFormatOptions
    }
  | {
      /**
       * Billing/pricing amount in system USD units. Never renders as tokens:
       * token display mode keeps the GTC pricing display.
       */
      billingAmountUSD: number
      options?: CurrencyFormatOptions
    }
  | {
      /**
       * Already-formatted symbol-less amount from a pricing helper (e.g. the
       * `formatted` field of dynamic pricing entries built with
       * `showCurrencySymbol: false`). The icon is shown whenever the billing
       * display unit is GTC.
       */
      formatted: string
    }

/**
 * The guantou currency icon used in place of the '$' symbol. Sized relative
 * to the surrounding text via `em` units; override with `className`.
 */
export function CurrencyIcon({ className }: { className?: string }) {
  return (
    <img
      src='/guantou-coin.svg'
      alt=''
      aria-hidden='true'
      className={className ?? 'h-[0.9em] w-[0.9em] shrink-0 object-contain'}
      loading='lazy'
      decoding='async'
    />
  )
}

function IconizedAmount({ formatted }: { formatted: string }) {
  const negative = formatted.startsWith('-')
  const body = negative ? formatted.slice(1) : formatted

  return (
    <span className='inline-flex items-center gap-1'>
      {negative && '-'}
      <CurrencyIcon />
      {body}
    </span>
  )
}

/**
 * Render a currency amount with the guantou icon in place of the '$' currency
 * symbol. In GTC display mode the value renders as icon + number; other
 * display modes keep their regular currency formatting.
 */
export function CurrencyValue(props: CurrencyValueProps) {
  const { config, meta } = getCurrencyDisplay()
  const showIcon =
    meta.kind === 'currency' && config.quotaDisplayType === 'GTC'

  if ('formatted' in props) {
    return isBillingGTCDisplay() ? (
      <IconizedAmount formatted={props.formatted} />
    ) : (
      props.formatted
    )
  }

  let value: number
  let formatted: string
  if ('quota' in props) {
    value = props.quota
    const options = showIcon
      ? { ...props.options, showSymbol: false }
      : props.options
    formatted = formatQuotaWithCurrency(value, options)
  } else if ('amountUSD' in props) {
    value = props.amountUSD
    const options = showIcon
      ? { ...props.options, showSymbol: false }
      : props.options
    formatted = formatCurrencyFromUSD(value, options)
  } else if ('billingAmountUSD' in props) {
    value = props.billingAmountUSD
    const options = isBillingGTCDisplay()
      ? { ...props.options, showSymbol: false }
      : props.options
    formatted = formatBillingCurrencyFromUSD(value, options)
  } else {
    value = props.displayAmount
    const options = showIcon
      ? { ...props.options, showSymbol: false }
      : props.options
    formatted = formatLocalCurrencyAmount(value, options)
  }

  const renderIcon =
    'billingAmountUSD' in props ? isBillingGTCDisplay() : showIcon

  if (!renderIcon || !Number.isFinite(value)) {
    return formatted
  }

  return <IconizedAmount formatted={formatted} />
}
