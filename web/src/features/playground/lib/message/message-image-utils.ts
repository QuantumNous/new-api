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

// Only links the browser can actually render/download; anything else (for
// example `javascript:`) is dropped instead of being put into an `<img src>`.
const ALLOWED_IMAGE_URL_PATTERN = /^(https?:\/\/|data:image\/)/i

function isAllowedImageUrl(url: string): boolean {
  return ALLOWED_IMAGE_URL_PATTERN.test(url)
}

/**
 * Pick the URL to render: a safe `url` wins, otherwise a bare `b64_json` is
 * wrapped into a data URL. Unusable values resolve to an empty string.
 */
function resolveImageUrl(rawUrl: string, rawBase64: string): string {
  if (isAllowedImageUrl(rawUrl)) return rawUrl
  if (rawBase64) return `${BASE64_IMAGE_PREFIX}${rawBase64}`
  return ''
}

/**
 * Normalize the upstream image payload into renderable images.
 * Non-string fields from a malformed upstream payload are ignored instead of
 * throwing.
 */
export function getGeneratedImages(
  response: ImageGenerationResponse
): GeneratedImage[] {
  const entries = response?.data
  if (!Array.isArray(entries)) return []

  return entries.flatMap((entry) => {
    const rawUrl = typeof entry?.url === 'string' ? entry.url.trim() : ''
    const rawBase64 =
      typeof entry?.b64_json === 'string' ? entry.b64_json.trim() : ''
    const resolvedUrl = resolveImageUrl(rawUrl, rawBase64)

    if (!resolvedUrl) return []

    const revisedPrompt =
      typeof entry?.revised_prompt === 'string'
        ? entry.revised_prompt.trim()
        : ''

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
 * `size` is the "<width>x<height>" actually sent, so the tiles can lay
 * themselves out at the real aspect ratio before the bytes arrive.
 */
export function applyImageGenerationResult(
  message: Message,
  images: GeneratedImage[],
  size?: string
): Message {
  const generatedImages = size
    ? images.map((image) => ({ ...image, size }))
    : images

  return completeAssistantTiming({
    ...message,
    generatedImages,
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
