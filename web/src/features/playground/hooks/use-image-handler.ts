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
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { handleServerError } from '@/lib/handle-server-error'

import { sendImageGeneration } from '../api'
import { ERROR_MESSAGES, MESSAGE_STATUS } from '../constants'
import {
  applyImageGenerationInterrupted,
  applyImageGenerationResult,
  buildImageGenerationPayload,
  getGeneratedImages,
  getImageGenerationPrompt,
  isAssistantMessagePending,
  parseRequestErrorDetails,
  updateAssistantMessageWithError,
  updateLastAssistantMessage,
} from '../lib'
import type { Message, PlaygroundConfig } from '../types'
import { useModelImageSizes } from './use-model-capabilities'

interface UseImageHandlerOptions {
  config: PlaygroundConfig
  onMessageUpdate: (updater: (prev: Message[]) => Message[]) => void
}

const KNOWN_ERROR_MESSAGES = new Set<string>(Object.values(ERROR_MESSAGES))

/**
 * Hook for the playground image generation mode.
 * Single-shot request (no streaming): loading -> complete | error.
 */
export function useImageHandler({
  config,
  onMessageUpdate,
}: UseImageHandlerOptions) {
  const { t } = useTranslation()
  const [isRequesting, setIsRequesting] = useState(false)
  const abortControllerRef = useRef<AbortController | null>(null)
  const requestGenerationRef = useRef(0)
  // Sizes published by the active model: the size sent is resolved against
  // them so a stored size the model does not offer is never sent, even before
  // the config-normalizing effect has flushed.
  const imageSizes = useModelImageSizes(config.model)

  useEffect(
    () => () => {
      requestGenerationRef.current += 1
      abortControllerRef.current?.abort()
      abortControllerRef.current = null
    },
    []
  )

  const getDisplayError = useCallback(
    (error: string) => (KNOWN_ERROR_MESSAGES.has(error) ? t(error) : error),
    [t]
  )

  const handleImageError = useCallback(
    (generation: number, errorMessage: string, errorCode?: string) => {
      if (generation !== requestGenerationRef.current) return

      setIsRequesting(false)
      const displayError = getDisplayError(errorMessage)
      handleServerError(new Error(displayError))
      const errorTitle = t(ERROR_MESSAGES.API_REQUEST_ERROR)

      onMessageUpdate((prev) => {
        if (generation !== requestGenerationRef.current) return prev
        return updateAssistantMessageWithError(
          prev,
          displayError,
          errorCode,
          errorTitle
        )
      })
    },
    [getDisplayError, onMessageUpdate, t]
  )

  // Send an image generation request
  const sendImage = useCallback(
    (messages: Message[]) => {
      const generation = requestGenerationRef.current + 1
      requestGenerationRef.current = generation
      abortControllerRef.current?.abort()
      const abortController = new AbortController()
      abortControllerRef.current = abortController
      setIsRequesting(true)

      const prompt = getImageGenerationPrompt(messages)
      if (!prompt) {
        handleImageError(generation, ERROR_MESSAGES.API_REQUEST_ERROR)
        return
      }

      const payload = buildImageGenerationPayload(prompt, config, imageSizes)

      // Reserve the requested image slots so the pending skeletons render.
      onMessageUpdate((prev) => {
        if (generation !== requestGenerationRef.current) return prev
        return updateLastAssistantMessage(prev, (message) => ({
          ...message,
          imageCount: payload.n ?? 1,
          status: MESSAGE_STATUS.LOADING,
        }))
      })

      void (async () => {
        try {
          const response = await sendImageGeneration(
            payload,
            abortController.signal
          )
          if (
            abortController.signal.aborted ||
            requestGenerationRef.current !== generation
          ) {
            return
          }

          const images = getGeneratedImages(response)
          if (images.length === 0) {
            // A missing route (SPA fallback or gateway HTML page) still answers
            // 200, so `data` is absent instead of an empty array. Report that as
            // an unavailable endpoint rather than a generic request failure.
            const payload = response as unknown as {
              data?: unknown
              message?: string
            }
            const serverMessage =
              typeof payload?.message === 'string' ? payload.message.trim() : ''

            if (!Array.isArray(payload?.data)) {
              handleImageError(
                generation,
                serverMessage || ERROR_MESSAGES.IMAGE_ENDPOINT_UNAVAILABLE
              )
              return
            }

            handleImageError(
              generation,
              serverMessage || ERROR_MESSAGES.API_REQUEST_ERROR
            )
            return
          }

          onMessageUpdate((prev) => {
            if (generation !== requestGenerationRef.current) return prev
            return updateLastAssistantMessage(prev, (message) =>
              applyImageGenerationResult(message, images, payload.size)
            )
          })
        } catch (error: unknown) {
          if (
            abortController.signal.aborted ||
            requestGenerationRef.current !== generation
          ) {
            return
          }

          const { errorCode, errorMessage } = parseRequestErrorDetails(error)
          handleImageError(generation, errorMessage, errorCode)
        } finally {
          if (requestGenerationRef.current === generation) {
            abortControllerRef.current = null
            setIsRequesting(false)
          }
        }
      })()
    },
    [config, handleImageError, imageSizes, onMessageUpdate]
  )

  // Stop generation
  const stopGeneration = useCallback(() => {
    const idleGeneration = requestGenerationRef.current + 1
    requestGenerationRef.current = idleGeneration
    abortControllerRef.current?.abort()
    abortControllerRef.current = null
    setIsRequesting(false)

    const interruptedContent = `${t(ERROR_MESSAGES.API_REQUEST_ERROR)}: ${t(
      ERROR_MESSAGES.INTERRUPTED
    )}`

    onMessageUpdate((prev) => {
      if (requestGenerationRef.current !== idleGeneration) return prev
      return updateLastAssistantMessage(prev, (message) =>
        isAssistantMessagePending(message)
          ? applyImageGenerationInterrupted(message, interruptedContent)
          : message
      )
    })
  }, [onMessageUpdate, t])

  return {
    sendImage,
    stopGeneration,
    isGenerating: isRequesting,
  }
}
