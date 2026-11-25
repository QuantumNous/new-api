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
import i18next from 'i18next'
import { toast } from 'sonner'
import { useCallback, useEffect, useRef, useState } from 'react'

import { handleServerError } from '@/lib/handle-server-error'

import {
  isApiSuccess,
  queryWechatPayOrderStatus,
  requestWechatPayPayment,
} from '../api'
import type { WechatPayOrder } from '../types'

// ============================================================================
// WeChat Pay Payment Hook
//
// Creates a Native payment order, opens the QR dialog and polls the order
// status. Auto-polling stops after MAX_POLL_DURATION_MS; the backend callback
// and its query sweep keep settling the order, and the dialog offers a manual
// refresh.
// ============================================================================

export type WechatPayStatus = 'pending' | 'success' | 'expired'

const POLL_INTERVAL_MS = 3000
const MAX_POLL_DURATION_MS = 120000

interface UseWechatPayPaymentOptions {
  /** Called once when the order is settled as paid */
  onSuccess?: () => void
}

export function useWechatPayPayment(options: UseWechatPayPaymentOptions = {}) {
  const [dialogOpen, setDialogOpen] = useState(false)
  const [order, setOrder] = useState<WechatPayOrder | null>(null)
  const [status, setStatus] = useState<WechatPayStatus>('pending')
  const [creating, setCreating] = useState(false)
  const [checking, setChecking] = useState(false)
  const [pollTimedOut, setPollTimedOut] = useState(false)
  const pollTimerRef = useRef<ReturnType<typeof setInterval> | null>(null)
  const onSuccessRef = useRef(options.onSuccess)

  useEffect(() => {
    onSuccessRef.current = options.onSuccess
  }, [options.onSuccess])

  const stopPolling = useCallback(() => {
    if (pollTimerRef.current !== null) {
      clearInterval(pollTimerRef.current)
      pollTimerRef.current = null
    }
  }, [])

  const settleStatus = useCallback((next: WechatPayStatus | null) => {
    if (next === null) return
    if (next === 'success') {
      toast.success(i18next.t('Payment succeeded'))
      onSuccessRef.current?.()
    } else if (next === 'expired') {
      toast.error(
        i18next.t('Payment order has expired, please create a new one')
      )
    }
    setStatus(next)
  }, [])

  const checkStatusOnce = useCallback(
    async (tradeNo: string): Promise<WechatPayStatus | null> => {
      setChecking(true)
      try {
        const response = await queryWechatPayOrderStatus(tradeNo)
        if (!isApiSuccess(response)) {
          handleServerError(response, i18next.t('Failed to query order status'))
          return null
        }
        const raw = String(response.data?.status ?? 'unknown')
        if (raw === 'success') return 'success'
        if (raw === 'expired' || raw === 'closed' || raw === 'failed') {
          return 'expired'
        }
        return 'pending'
      } catch (error) {
        handleServerError(error, i18next.t('Failed to query order status'))
        return null
      } finally {
        setChecking(false)
      }
    },
    []
  )

  const refreshStatus = useCallback(async () => {
    if (!order) return
    settleStatus(await checkStatusOnce(order.trade_no))
  }, [order, checkStatusOnce, settleStatus])

  // Poll the order while the QR dialog is open and the order is unsettled.
  useEffect(() => {
    if (!dialogOpen || !order || status !== 'pending') return
    stopPolling()
    setPollTimedOut(false)
    const startedAt = Date.now()
    pollTimerRef.current = setInterval(() => {
      void (async () => {
        const next = await checkStatusOnce(order.trade_no)
        if (next === null) return
        if (Date.now() - startedAt >= MAX_POLL_DURATION_MS) {
          stopPolling()
          setPollTimedOut(true)
        }
        settleStatus(next)
      })()
    }, POLL_INTERVAL_MS)
    return stopPolling
  }, [dialogOpen, order, status, checkStatusOnce, settleStatus, stopPolling])

  const createOrder = useCallback(
    async (topupAmount: number): Promise<boolean> => {
      setCreating(true)
      try {
        const response = await requestWechatPayPayment({
          amount: Math.floor(topupAmount),
          payment_method: 'wechatpay',
        })
        if (
          !isApiSuccess(response) ||
          !response.data?.code_url ||
          !response.data?.trade_no
        ) {
          handleServerError(response, i18next.t('Payment request failed'))
          return false
        }
        setOrder(response.data)
        setStatus('pending')
        setPollTimedOut(false)
        setDialogOpen(true)
        return true
      } catch (error) {
        handleServerError(error, i18next.t('Payment request failed'))
        return false
      } finally {
        setCreating(false)
      }
    },
    []
  )

  const closeDialog = useCallback(() => {
    stopPolling()
    setDialogOpen(false)
    setOrder(null)
    setStatus('pending')
    setPollTimedOut(false)
  }, [stopPolling])

  return {
    dialogOpen,
    closeDialog,
    order,
    status,
    creating,
    checking,
    pollTimedOut,
    createOrder,
    refreshStatus,
  }
}
