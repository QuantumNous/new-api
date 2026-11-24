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
import { render, screen } from '@testing-library/react'
import { beforeEach, describe, expect, it } from 'vitest'

import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { CurrencyValue } from '../currency-value'

function setDisplayType(
  quotaDisplayType: (typeof DEFAULT_CURRENCY_CONFIG)['quotaDisplayType']
) {
  useSystemConfigStore.getState().setConfig({
    currency: {
      ...DEFAULT_CURRENCY_CONFIG,
      quotaDisplayType,
    },
  })
}

function getGuantouIcons(container: HTMLElement): Element[] {
  return [...container.querySelectorAll('img[src="/guantou-coin.svg"]')]
}

beforeEach(() => {
  window.localStorage.clear()
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
  setDisplayType('GTC')
})

describe('CurrencyValue', () => {
  it('renders the guantou icon instead of $ for a quota amount in GTC display mode', () => {
    const { container } = render(<CurrencyValue quota={500000} />)
    expect(screen.getByText('1')).toBeVisible()
    expect(getGuantouIcons(container)).toHaveLength(1)
    expect(screen.queryByText(/\$/)).not.toBeInTheDocument()
  })

  it('renders the guantou icon instead of $ for a USD amount', () => {
    const { container } = render(<CurrencyValue amountUSD={10} />)
    expect(screen.getByText('10')).toBeVisible()
    expect(getGuantouIcons(container)).toHaveLength(1)
    expect(screen.queryByText(/\$/)).not.toBeInTheDocument()
  })

  it('renders the guantou icon for a billing amount in GTC display mode', () => {
    const { container } = render(<CurrencyValue billingAmountUSD={10} />)
    expect(screen.getByText('10')).toBeVisible()
    expect(getGuantouIcons(container)).toHaveLength(1)
    expect(screen.queryByText(/\$/)).not.toBeInTheDocument()
  })

  it('renders a quota amount with the $ symbol and no icon in USD display mode', () => {
    setDisplayType('USD')
    const { container } = render(<CurrencyValue amountUSD={10} />)
    expect(getGuantouIcons(container)).toHaveLength(0)
    expect(screen.getByText(/\$/)).toBeVisible()
  })

  it('renders a billing amount with the $ symbol and no icon in USD display mode', () => {
    setDisplayType('USD')
    const { container } = render(<CurrencyValue billingAmountUSD={10} />)
    expect(getGuantouIcons(container)).toHaveLength(0)
    expect(screen.getByText(/\$/)).toBeVisible()
  })

  it('keeps the GTC billing display with the icon when quotas show as tokens', () => {
    setDisplayType('TOKENS')
    const { container } = render(<CurrencyValue billingAmountUSD={10} />)
    expect(screen.getByText('10')).toBeVisible()
    expect(getGuantouIcons(container)).toHaveLength(1)
  })

  it('renders quota as plain tokens without an icon in token display mode', () => {
    setDisplayType('TOKENS')
    const { container } = render(<CurrencyValue quota={500000} />)
    expect(screen.getByText('500k')).toBeVisible()
    expect(getGuantouIcons(container)).toHaveLength(0)
  })

  it('keeps the ¥ symbol and no icon in CNY display mode', () => {
    useSystemConfigStore.getState().setConfig({
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaDisplayType: 'CNY',
        usdExchangeRate: 7,
      },
    })
    const { container } = render(<CurrencyValue amountUSD={10} />)
    expect(screen.getByText(/¥/)).toBeVisible()
    expect(getGuantouIcons(container)).toHaveLength(0)
  })

  it('places the minus sign before the icon for negative amounts', () => {
    const { container } = render(<CurrencyValue amountUSD={-10} />)
    expect(container.textContent?.replaceAll(/\s/g, '')).toBe('-10')
    expect(getGuantouIcons(container)).toHaveLength(1)
  })

  it('prefixes a pre-formatted billing string with the icon in GTC display', () => {
    const { container } = render(<CurrencyValue formatted='0.003' />)
    expect(screen.getByText('0.003')).toBeVisible()
    expect(getGuantouIcons(container)).toHaveLength(1)
    expect(screen.queryByText(/\$/)).not.toBeInTheDocument()
  })

  it('renders a pre-formatted billing string unchanged in CNY display mode', () => {
    setDisplayType('CNY')
    const { container } = render(<CurrencyValue formatted='21' />)
    expect(screen.getByText('21')).toBeVisible()
    expect(getGuantouIcons(container)).toHaveLength(0)
  })
})
