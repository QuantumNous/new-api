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
import type { GroupOption, ModelOption, PlaygroundMode } from '../../types'

/** endpoint type required by the chat completion relay */
export const CHAT_ENDPOINT_TYPE = 'openai'

/** endpoint type required by the image generation relay */
export const IMAGE_ENDPOINT_TYPE = 'image-generation'

/**
 * Keep the models whose endpoint capability matches the active mode.
 * The endpoint map comes from /api/pricing; when it is unavailable the
 * filter degrades to "no filtering" so the playground keeps working.
 * A model missing from the map is kept in chat mode and dropped in image
 * mode, because image generation needs positive capability evidence.
 */
export function filterModelsByMode(
  models: ModelOption[],
  endpointTypes: Record<string, string[]> | undefined,
  mode: PlaygroundMode
): ModelOption[] {
  if (!endpointTypes || Object.keys(endpointTypes).length === 0) {
    return models
  }

  const requiredType =
    mode === 'image' ? IMAGE_ENDPOINT_TYPE : CHAT_ENDPOINT_TYPE

  return models.filter((model) => {
    const types = endpointTypes[model.value]
    if (!types) return mode === 'chat'
    return types.includes(requiredType)
  })
}

export function getModelFallback(
  models: ModelOption[],
  currentModel: string
): string | null {
  const hasCurrentModel = models.some((model) => model.value === currentModel)

  if (hasCurrentModel || models.length === 0) {
    return null
  }

  return models[0].value
}

export function shouldClearModelForGroup(
  models: ModelOption[],
  currentModel: string
): boolean {
  if (currentModel === '') {
    return false
  }

  return !models.some((model) => model.value === currentModel)
}

export function getGroupFallback(
  groups: GroupOption[],
  currentGroup: string
): string | null {
  const hasCurrentGroup = groups.some((group) => group.value === currentGroup)

  if (hasCurrentGroup || groups.length === 0) {
    return null
  }

  return (
    groups.find((group) => group.value === 'default')?.value ?? groups[0].value
  )
}

export function getOptionLoadErrorMessage(
  error: unknown,
  fallbackMessage: string
): string {
  return error instanceof Error ? error.message : fallbackMessage
}
