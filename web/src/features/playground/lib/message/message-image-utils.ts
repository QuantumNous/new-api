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
import { nanoid } from 'nanoid'

import { MESSAGE_STATUS } from '../../constants'
import type {
  GeneratedImage,
  ImageGenerationResponse,
  Message,
} from '../../types'
import { getPreviousUserMessage } from './conversation-message-utils'
import { completeAssistantTiming } from './message-timing-utils'
import { getMessageContent, updateCurrentVersionContent } from './message-utils'

const BASE64_IMAGE_PREFIX = 'data:image/png;base64,'

/**
 * Normalize the upstream image payload into renderable images.
 * `url` wins; a bare `b64_json` is wrapped into a data URL.
 */
export function getGeneratedImages(
  response: ImageGenerationResponse
): GeneratedImage[] {
  const entries = response?.data
  if (!Array.isArray(entries)) return []

  return entries.flatMap((entry) => {
    const url = entry?.url?.trim()
    const base64 = entry?.b64_json?.trim()
    const resolvedUrl = url || (base64 ? `${BASE64_IMAGE_PREFIX}${base64}` : '')

    if (!resolvedUrl) return []

    const revisedPrompt = entry?.revised_prompt?.trim()

    return [
      {
        id: nanoid(),
        url: resolvedUrl,
        ...(revisedPrompt ? { revisedPrompt } : {}),
      },
    ]
  })
}

/**
 * Complete an assistant message with generated images.
 */
export function applyImageGenerationResult(
  message: Message,
  images: GeneratedImage[]
): Message {
  return completeAssistantTiming({
    ...message,
    generatedImages: images,
    imageCount: images.length,
    status: MESSAGE_STATUS.COMPLETE,
    isReasoningStreaming: false,
  })
}

/**
 * Flag one generated image link as expired (its bytes can no longer be fetched).
 * Returns the same array when nothing changed so React can skip the update.
 */
export function markGeneratedImageExpired(
  messages: Message[],
  messageKey: string,
  imageId: string
): Message[] {
  let changed = false

  const next = messages.map((message) => {
    if (message.key !== messageKey) return message

    const images = message.generatedImages
    if (!images?.some((image) => image.id === imageId && !image.expired)) {
      return message
    }

    changed = true
    return {
      ...message,
      generatedImages: images.map((image) =>
        image.id === imageId ? { ...image, expired: true } : image
      ),
    }
  })

  return changed ? next : messages
}

/**
 * Mark an assistant message as an interrupted image generation.
 */
export function applyImageGenerationInterrupted(
  message: Message,
  content: string
): Message {
  return completeAssistantTiming({
    ...updateCurrentVersionContent(message, content),
    status: MESSAGE_STATUS.ERROR,
    isReasoningStreaming: false,
  })
}

/**
 * Prompt used for an image generation: the latest user message, trimmed.
 */
export function getImageGenerationPrompt(messages: Message[]): string {
  const userMessage = getPreviousUserMessage(messages, messages.length)
  if (!userMessage) return ''

  return getMessageContent(userMessage).trim()
}
