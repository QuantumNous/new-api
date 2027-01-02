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
import type { GroupOption, MessageImage, ModelOption } from '../../types'

export const MAX_PLAYGROUND_IMAGE_FILES = 4
export const MAX_PLAYGROUND_IMAGE_BYTES = 5 * 1024 * 1024

type InputFilePart = {
  id?: string
  url?: string
  mediaType?: string
  filename?: string
  previewUrl?: string
}

/** 把 PromptInput 转成 data URL 的附件转成消息里的图片附件（非图片一律忽略）。 */
export function toMessageImages(files?: InputFilePart[]): MessageImage[] {
  if (!files || files.length === 0) return []

  return files
    .filter(
      (file): file is InputFilePart & { url: string } =>
        typeof file.url === 'string' && file.url.startsWith('data:image/')
    )
    .map((file, index) => ({
      id: file.id ?? `image-${index}`,
      name: file.filename,
      mediaType: file.mediaType,
      dataUrl: file.url,
      ...(file.previewUrl ? { previewUrl: file.previewUrl } : {}),
    }))
}

type InputControlStateOptions = {
  disabled?: boolean
  groups: GroupOption[]
  hasAttachments?: boolean
  hasStopHandler: boolean
  isGenerating?: boolean
  isModelLoading?: boolean
  models: ModelOption[]
  text: string
}

type InputControlState = {
  canSubmit: boolean
  isSelectorDisabled: boolean
  shouldShowStop: boolean
}

type SubmittableInputMessage = {
  text?: string | null
}

export function getSubmittableInputText(
  message: SubmittableInputMessage,
  disabled?: boolean,
  hasAttachments = false
): string | null {
  if (disabled) {
    return null
  }

  const text = message.text?.trim() ?? ''
  if (!text && !hasAttachments) {
    return null
  }

  return text
}

export function getInputControlState({
  disabled,
  groups,
  hasAttachments = false,
  hasStopHandler,
  isGenerating,
  isModelLoading,
  models,
  text,
}: InputControlStateOptions): InputControlState {
  const hasModels = models.length > 0

  return {
    canSubmit:
      !disabled && hasModels && (text.trim().length > 0 || hasAttachments),
    isSelectorDisabled: disabled || isModelLoading || groups.length === 0,
    shouldShowStop: Boolean(isGenerating && hasStopHandler),
  }
}
