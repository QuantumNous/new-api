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
import type { PlaygroundModelCapabilities } from '../../api'
import type { GroupOption, ModelOption, PlaygroundMode } from '../../types'

/** endpoint type required by the chat completion relay */
export const CHAT_ENDPOINT_TYPE = 'openai'

/** endpoint type required by the image generation relay */
export const IMAGE_ENDPOINT_TYPE = 'image-generation'

/**
 * Well-known image model names/prefixes, matched case-insensitively. Used only
 * when the pricing feed is unavailable, so image mode can still offer a
 * sensible subset without capability evidence.
 */
const IMAGE_MODEL_NAME_HINTS = [
  'dall-e',
  'gpt-image-',
  'qwen-image',
  'z-image',
  'wan2.',
  'wanx',
  'imagen-',
  'flux-',
  'flux.1-',
  't2i',
]

export function isLikelyImageModelName(name: string): boolean {
  const normalized = name.trim().toLowerCase()
  if (!normalized) return false
  return IMAGE_MODEL_NAME_HINTS.some((hint) => normalized.includes(hint))
}

/**
 * Keep the models whose endpoint capability matches the active mode.
 *
 * - capabilities `undefined` (still loading) → keep every model.
 * - `available: false` (feed failed) → chat keeps every model, image falls
 *   back to a name heuristic.
 * - otherwise the endpoint map is authoritative: a model missing from the map
 *   (or listed with an empty type list) is kept in chat mode and dropped in
 *   image mode, because image generation needs positive capability evidence.
 */
export function filterModelsByMode(
  models: ModelOption[],
  capabilities: PlaygroundModelCapabilities | undefined,
  mode: PlaygroundMode
): ModelOption[] {
  if (!capabilities) return models

  if (!capabilities.available) {
    if (mode !== 'image') return models
    return models.filter((model) => isLikelyImageModelName(model.value))
  }

  // A successful but empty pricing feed carries no positive capability
  // evidence (for example before any model is configured). Do not turn that
  // into an empty image-model list; degrade to the local name heuristic.
  if (Object.keys(capabilities.endpointTypes).length === 0) {
    if (mode !== 'image') return models
    return models.filter((model) => isLikelyImageModelName(model.value))
  }

  const requiredType =
    mode === 'image' ? IMAGE_ENDPOINT_TYPE : CHAT_ENDPOINT_TYPE

  return models.filter((model) => {
    const types = capabilities.endpointTypes[model.value]
    if (!types || types.length === 0) return mode === 'chat'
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
