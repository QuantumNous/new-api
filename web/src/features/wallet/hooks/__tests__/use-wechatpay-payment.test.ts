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
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import {
  queryWechatPayOrderStatus,
  requestWechatPayPayment,
} from '../../api'
import { useWechatPayPayment } from '../use-wechatpay-payment'

vi.mock('../../api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../api')>()
  return {
    ...actual,
    requestWechatPayPayment: vi.fn(),
    queryWechatPayOrderStatus: vi.fn(),
  }
})

const mockedRequest = vi.mocked(requestWechatPayPayment)
const mockedQuery = vi.mocked(queryWechatPayOrderStatus)

const orderFixture = {
  trade_no: 'WP1T1700000000000Abc123',
  code_url: 'weixin://wxpay/bizpayurl/up?pr=test',
  time_expire: 1700000900,
}

describe('useWechatPayPayment', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    mockedRequest.mockReset()
    mockedQuery.mockReset()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  test('creates an order and opens the QR dialog on success', async () => {
    mockedRequest.mockResolvedValue({
      success: true,
      message: 'success',
      data: orderFixture,
    })

    const { result } = renderHook(() => useWechatPayPayment())
    let created = false
    await act(async () => {
      created = await result.current.createOrder(50)
    })

    expect(created).toBe(true)
    expect(mockedRequest).toHaveBeenCalledWith({
      amount: 50,
      payment_method: 'wechatpay',
    })
    expect(result.current.dialogOpen).toBe(true)
    expect(result.current.order?.trade_no).toBe(orderFixture.trade_no)
    expect(result.current.status).toBe('pending')
  })

  test('does not open the dialog when the backend returns no QR link', async () => {
    mockedRequest.mockResolvedValue({
      success: true,
      message: 'success',
      data: { trade_no: orderFixture.trade_no } as never,
    })

    const { result } = renderHook(() => useWechatPayPayment())
    let created = true
    await act(async () => {
      created = await result.current.createOrder(50)
    })

    expect(created).toBe(false)
    expect(result.current.dialogOpen).toBe(false)
  })

  test('polls the order status and settles as success', async () => {
    mockedRequest.mockResolvedValue({
      success: true,
      message: 'success',
      data: orderFixture,
    })
    mockedQuery
      .mockResolvedValueOnce({
        success: true,
        message: 'success',
        data: { status: 'pending', trade_no: orderFixture.trade_no },
      })
      .mockResolvedValueOnce({
        success: true,
        message: 'success',
        data: { status: 'success', trade_no: orderFixture.trade_no },
      })

    const onSuccess = vi.fn()
    const { result } = renderHook(() => useWechatPayPayment({ onSuccess }))

    await act(async () => {
      await result.current.createOrder(50)
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(6000)
    })

    expect(mockedQuery).toHaveBeenCalledTimes(2)
    expect(mockedQuery).toHaveBeenCalledWith(orderFixture.trade_no)
    expect(result.current.status).toBe('success')
    expect(onSuccess).toHaveBeenCalledTimes(1)
  })

  test('settles as expired when the order can no longer be paid', async () => {
    mockedRequest.mockResolvedValue({
      success: true,
      message: 'success',
      data: orderFixture,
    })
    mockedQuery.mockResolvedValue({
      success: true,
      message: 'success',
      data: { status: 'expired', trade_no: orderFixture.trade_no },
    })

    const { result } = renderHook(() => useWechatPayPayment())

    await act(async () => {
      await result.current.createOrder(50)
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3000)
    })

    expect(result.current.status).toBe('expired')
  })

  test('stops auto-polling after the poll window and exposes a manual refresh', async () => {
    mockedRequest.mockResolvedValue({
      success: true,
      message: 'success',
      data: orderFixture,
    })
    mockedQuery.mockResolvedValue({
      success: true,
      message: 'success',
      data: { status: 'pending', trade_no: orderFixture.trade_no },
    })

    const { result } = renderHook(() => useWechatPayPayment())

    await act(async () => {
      await result.current.createOrder(50)
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(125000)
    })

    expect(result.current.pollTimedOut).toBe(true)
    const callsBefore = mockedQuery.mock.calls.length

    // The manual refresh still queries the backend.
    mockedQuery.mockResolvedValue({
      success: true,
      message: 'success',
      data: { status: 'success', trade_no: orderFixture.trade_no },
    })
    await act(async () => {
      await result.current.refreshStatus()
    })

    expect(mockedQuery.mock.calls.length).toBe(callsBefore + 1)
    expect(result.current.status).toBe('success')
  })
})
