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
import { act, renderHook, waitFor } from '@testing-library/react'
import { toast } from 'sonner'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import * as userApi from '@/lib/api'
import * as serverErrors from '@/lib/handle-server-error'

import * as walletApi from '../api'
import { useAffiliate } from './use-affiliate'

async function renderAffiliate() {
  vi.spyOn(walletApi, 'getAffiliateCode').mockResolvedValue({
    success: true,
    data: 'invite-code',
  })
  const { result } = renderHook(useAffiliate)
  await waitFor(() => expect(result.current.loading).toBe(false))
  return result
}

describe('transferQuota', () => {
  beforeEach(() => {
    vi.spyOn(toast, 'success').mockReturnValue('success')
    vi.spyOn(toast, 'error').mockReturnValue('error')
    vi.spyOn(serverErrors, 'handleServerError')
  })

  test('returns true after transfer without fetching the user again', async () => {
    vi.spyOn(walletApi, 'transferAffiliateQuota').mockResolvedValue({
      success: true,
    })
    const getSelf = vi
      .spyOn(userApi, 'getSelf')
      .mockRejectedValue(new Error('Refresh failed'))
    const result = await renderAffiliate()

    const success = await act(() => result.current.transferQuota(500000))

    expect(toast.success).toHaveBeenCalledOnce()
    expect(success).toBe(true)
    expect(getSelf).not.toHaveBeenCalled()
    expect(serverErrors.handleServerError).not.toHaveBeenCalled()
  })

  test('reports a rejected transfer and returns false', async () => {
    const response = { success: false, message: 'Insufficient quota' }
    vi.spyOn(walletApi, 'transferAffiliateQuota').mockResolvedValue(response)
    const result = await renderAffiliate()

    const success = await act(() => result.current.transferQuota(500000))

    expect(success).toBe(false)
    expect(serverErrors.handleServerError).toHaveBeenCalledWith(
      response,
      'Transfer failed'
    )
    expect(toast.success).not.toHaveBeenCalled()
  })

  test('reports a network error and returns false', async () => {
    const error = new Error('Network error')
    vi.spyOn(walletApi, 'transferAffiliateQuota').mockRejectedValue(error)
    const result = await renderAffiliate()

    const success = await act(() => result.current.transferQuota(500000))

    expect(success).toBe(false)
    expect(serverErrors.handleServerError).toHaveBeenCalledWith(
      error,
      'Transfer failed'
    )
    expect(toast.success).not.toHaveBeenCalled()
  })
})
