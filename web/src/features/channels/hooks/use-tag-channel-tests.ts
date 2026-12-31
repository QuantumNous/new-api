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
import { useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  UNSUPPORTED_CHANNEL_TEST,
  channelsQueryKeys,
  handleTestChannel,
  parseModelsList,
} from '../lib'
import type { Channel } from '../types'

const BATCH_TEST_CONCURRENCY = 5
const BATCH_TEST_DELAY_MS = 100

export type ChannelTestResult =
  | { status: 'testing' }
  | { status: 'success'; responseTime?: number }
  | { status: 'skipped'; error?: string; errorCode?: string }
  | { status: 'error'; error?: string; errorCode?: string }

type Batch = {
  total: number
  completed: number
  success: number
  failed: number
  skipped: number
  stopping: boolean
  toastId?: ReturnType<typeof toast.loading>
}

export function defaultTestModel(channel: Channel) {
  return channel.test_model?.trim() || parseModelsList(channel.models)[0] || ''
}

export function useTagChannelTests(
  endpointType: string,
  effectiveStreamTest: boolean
) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [models, setModels] = useState<Record<number, string>>({})
  const [results, setResults] = useState<Record<number, ChannelTestResult>>({})
  const [batchState, setBatchState] = useState<'idle' | 'running' | 'stopping'>(
    'idle'
  )
  const activeBatch = useRef<Batch | null>(null)

  const close = useCallback(() => {
    const batch = activeBatch.current
    activeBatch.current = null
    if (batch?.toastId != null) toast.dismiss(batch.toastId)
  }, [])
  useEffect(() => close, [close])

  const selectModel = useCallback((id: number, model: string) => {
    setModels((current) => ({ ...current, [id]: model }))
    setResults((current) => {
      const next = { ...current }
      delete next[id]
      return next
    })
  }, [])

  const clearResults = useCallback(() => {
    setResults({})
  }, [])

  const testChannel = useCallback(
    async (channel: Channel): Promise<ChannelTestResult> => {
      const id = channel.id
      setResults((current) => ({ ...current, [id]: { status: 'testing' } }))
      let result: ChannelTestResult = { status: 'error' }
      try {
        await handleTestChannel(
          id,
          {
            channelName: channel.name,
            testModel: models[id] ?? defaultTestModel(channel),
            endpointType: endpointType === 'auto' ? undefined : endpointType,
            stream: effectiveStreamTest || undefined,
            silent: true,
          },
          (success, responseTime, error, errorCode) => {
            if (success) {
              result = { status: 'success', responseTime }
            } else if (errorCode === UNSUPPORTED_CHANNEL_TEST) {
              result = { status: 'skipped', error, errorCode }
            } else {
              result = { status: 'error', error, errorCode }
            }
          }
        )
      } catch (error) {
        result = {
          status: 'error',
          error: error instanceof Error ? error.message : undefined,
        }
      }
      setResults((current) => ({ ...current, [id]: result }))
      return result
    },
    [models, endpointType, effectiveStreamTest]
  )

  const testSingle = useCallback(
    async (channel: Channel) => {
      await testChannel(channel)
      void queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.lists(),
      })
    },
    [queryClient, testChannel]
  )

  const showProgress = (batch: Batch) => {
    const title = batch.stopping
      ? t('Stopping batch test...')
      : t('Batch testing channels...')
    const completed = t('{{completed}}/{{total}} completed', {
      completed: batch.completed,
      total: batch.total,
    })
    const counts = t('{{success}} succeeded, {{failed}} failed', {
      success: batch.success,
      failed: batch.failed,
    })
    batch.toastId = toast.loading(title, {
      id: batch.toastId,
      description: batch.skipped
        ? `${completed} · ${counts} · ${t('Skipped ({{total}})', { total: batch.skipped })}`
        : `${completed} · ${counts}`,
    })
  }

  const stop = () => {
    const batch = activeBatch.current
    if (!batch || batch.stopping) return
    batch.stopping = true
    setBatchState('stopping')
    showProgress(batch)
  }

  const runBatch = async (targets: Channel[]) => {
    if (activeBatch.current || !targets.length) return
    const batch: Batch = {
      total: targets.length,
      completed: 0,
      success: 0,
      failed: 0,
      skipped: 0,
      stopping: false,
    }
    activeBatch.current = batch
    setBatchState('running')
    showProgress(batch)
    try {
      // Keep the selection and test parameters fixed for this run. Closing
      // detaches the toast; in-flight requests still finish and refresh the list.
      for (let i = 0; i < targets.length; i += BATCH_TEST_CONCURRENCY) {
        if (i > 0) {
          await new Promise((resolve) =>
            window.setTimeout(resolve, BATCH_TEST_DELAY_MS)
          )
        }
        if (activeBatch.current !== batch || batch.stopping) break
        const group = targets.slice(i, i + BATCH_TEST_CONCURRENCY)
        await Promise.allSettled(
          group.map(async (channel) => {
            const result = await testChannel(channel)
            batch.completed++
            if (result.status === 'success') batch.success++
            else if (result.status === 'skipped') batch.skipped++
            else batch.failed++
            if (activeBatch.current === batch) showProgress(batch)
          })
        )
        if (activeBatch.current !== batch || batch.stopping) break
      }
      if (activeBatch.current !== batch) return
      close()
      if (batch.stopping && batch.completed < batch.total) {
        toast.info(
          t(
            'Batch test stopped: {{completed}}/{{total}} completed, {{success}} succeeded, {{failed}} failed',
            {
              completed: batch.completed,
              total: batch.total,
              success: batch.success,
              failed: batch.failed,
            }
          )
        )
      } else if (batch.skipped > 0) {
        const notify = batch.failed ? toast.error : toast.info
        notify(
          t('{{success}} succeeded, {{failed}} failed, {{skipped}} skipped', {
            success: batch.success,
            failed: batch.failed,
            skipped: batch.skipped,
          })
        )
      } else if (batch.failed) {
        toast.error(
          t('Batch test completed: {{success}} succeeded, {{failed}} failed', {
            success: batch.success,
            failed: batch.failed,
          })
        )
      } else {
        toast.success(
          t('Batch test completed: {{count}} succeeded', {
            count: batch.success,
          })
        )
      }
    } finally {
      if (activeBatch.current === batch) close()
      setBatchState('idle')
      void queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.lists(),
      })
    }
  }

  return {
    models,
    selectModel,
    clearResults,
    results,
    testSingle,
    batchState,
    runBatch,
    stop,
    close,
  }
}
