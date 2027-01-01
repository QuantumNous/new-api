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
import { act, renderHook } from '@testing-library/react'
import { toast } from 'sonner'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import * as userApi from '@/lib/api'
import * as serverErrors from '@/lib/handle-server-error'

import * as walletApi from '../api'
import { useRedemption } from './use-redemption'

describe('redeemCode', () => {
  beforeEach(() => {
    vi.spyOn(toast, 'success').mockReturnValue('success')
    vi.spyOn(toast, 'error').mockReturnValue('error')
    vi.spyOn(serverErrors, 'handleServerError')
  })

  test('returns true after redemption without fetching the user again', async () => {
    vi.spyOn(walletApi, 'redeemTopupCode').mockResolvedValue({
      success: true,
      data: 500000,
    })
    const getSelf = vi
      .spyOn(userApi, 'getSelf')
      .mockRejectedValue(new Error('Refresh failed'))
    const { result } = renderHook(useRedemption)

    const success = await act(() => result.current.redeemCode('valid-code'))

    expect(toast.success).toHaveBeenCalledOnce()
    expect(success).toBe(true)
    expect(getSelf).not.toHaveBeenCalled()
    expect(serverErrors.handleServerError).not.toHaveBeenCalled()
  })

  test('reports a rejected code and returns false', async () => {
    const response = { success: false, message: 'Code already used' }
    vi.spyOn(walletApi, 'redeemTopupCode').mockResolvedValue(response)
    const { result } = renderHook(useRedemption)

    const success = await act(() => result.current.redeemCode('used-code'))

    expect(success).toBe(false)
    expect(serverErrors.handleServerError).toHaveBeenCalledWith(
      response,
      'Redemption failed'
    )
    expect(toast.success).not.toHaveBeenCalled()
  })

  test('reports a network error and returns false', async () => {
    const error = new Error('Network error')
    vi.spyOn(walletApi, 'redeemTopupCode').mockRejectedValue(error)
    const { result } = renderHook(useRedemption)

    const success = await act(() => result.current.redeemCode('valid-code'))

    expect(success).toBe(false)
    expect(serverErrors.handleServerError).toHaveBeenCalledWith(
      error,
      'Redemption failed'
    )
    expect(toast.success).not.toHaveBeenCalled()
  })

  test.each(['', '   '])(
    'rejects blank code "%s" without a request',
    async (code) => {
      const redeem = vi
        .spyOn(walletApi, 'redeemTopupCode')
        .mockResolvedValue({})
      const { result } = renderHook(useRedemption)

      const success = await act(() => result.current.redeemCode(code))

      expect(success).toBe(false)
      expect(redeem).not.toHaveBeenCalled()
      expect(toast.error).toHaveBeenCalledWith('Please enter a redemption code')
    }
  )
})
