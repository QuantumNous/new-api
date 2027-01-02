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
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { RedeemCodeCard } from '../components/redeem-code-card'
import type { TopupInfo } from '../types'

const { redeemCodeMock } = vi.hoisted(() => ({ redeemCodeMock: vi.fn() }))

vi.mock('../hooks', () => ({
  useRedemption: () => ({ redeeming: false, redeemCode: redeemCodeMock }),
}))

const baseTopupInfo: TopupInfo = {
  enable_online_topup: false,
  enable_stripe_topup: false,
  pay_methods: [],
  min_topup: 0,
  stripe_min_topup: 0,
  amount_options: [],
  discount: {},
}

afterEach(() => {
  cleanup()
  redeemCodeMock.mockReset()
})

describe('RedeemCodeCard', () => {
  it('shows the disabled alert when redemption is disabled', () => {
    render(
      <RedeemCodeCard
        topupInfo={{ ...baseTopupInfo, enable_redemption: false }}
      />
    )
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Redemption codes are disabled until the administrator confirms compliance terms.'
    )
    expect(screen.queryByRole('button', { name: 'Redeem' })).toBeNull()
    expect(redeemCodeMock).not.toHaveBeenCalled()
  })

  it('does not allow submitting while topup info is still null', () => {
    render(<RedeemCodeCard topupInfo={null} />)
    const input = screen.getByLabelText('Redemption Code')
    const button = screen.getByRole('button', { name: 'Redeem' })
    expect(input).toBeDisabled()
    expect(button).toBeDisabled()
    fireEvent.change(input, { target: { value: 'CODE' } })
    fireEvent.keyDown(input, { key: 'Enter' })
    expect(redeemCodeMock).not.toHaveBeenCalled()
  })

  it('clears the input and runs onRedeemed after a successful redemption', async () => {
    redeemCodeMock.mockResolvedValue(true)
    const onRedeemed = vi.fn()
    render(
      <RedeemCodeCard
        topupInfo={{ ...baseTopupInfo, enable_redemption: true }}
        onRedeemed={onRedeemed}
      />
    )
    const input = screen.getByLabelText('Redemption Code')
    fireEvent.change(input, { target: { value: 'GIFT-CODE' } })
    fireEvent.click(screen.getByRole('button', { name: 'Redeem' }))
    await waitFor(() => expect(onRedeemed).toHaveBeenCalledTimes(1))
    expect(redeemCodeMock).toHaveBeenCalledWith('GIFT-CODE')
    expect(input).toHaveValue('')
  })

  it('keeps the input when redemption fails', async () => {
    redeemCodeMock.mockResolvedValue(false)
    const onRedeemed = vi.fn()
    render(
      <RedeemCodeCard
        topupInfo={{ ...baseTopupInfo, enable_redemption: true }}
        onRedeemed={onRedeemed}
      />
    )
    const input = screen.getByLabelText('Redemption Code')
    fireEvent.change(input, { target: { value: 'BAD-CODE' } })
    fireEvent.keyDown(input, { key: 'Enter' })
    await waitFor(() => expect(redeemCodeMock).toHaveBeenCalledTimes(1))
    expect(input).toHaveValue('BAD-CODE')
    expect(onRedeemed).not.toHaveBeenCalled()
  })

  it('submits only once when Enter is pressed repeatedly', async () => {
    let resolveRequest: (value: boolean) => void = () => {}
    redeemCodeMock.mockImplementation(
      () =>
        new Promise<boolean>((resolve) => {
          resolveRequest = resolve
        })
    )
    render(
      <RedeemCodeCard
        topupInfo={{ ...baseTopupInfo, enable_redemption: true }}
      />
    )
    const input = screen.getByLabelText('Redemption Code')
    fireEvent.change(input, { target: { value: 'GIFT-CODE' } })
    fireEvent.keyDown(input, { key: 'Enter' })
    fireEvent.keyDown(input, { key: 'Enter' })
    fireEvent.click(screen.getByRole('button', { name: 'Redeem' }))
    expect(redeemCodeMock).toHaveBeenCalledTimes(1)
    resolveRequest(true)
    await waitFor(() => expect(input).toHaveValue(''))
    expect(redeemCodeMock).toHaveBeenCalledTimes(1)
  })
})
