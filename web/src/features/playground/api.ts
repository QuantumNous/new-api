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
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import { API_ENDPOINTS } from './constants'
import type {
  ChatCompletionRequest,
  ChatCompletionResponse,
  ImageGenerationRequest,
  ImageGenerationResponse,
  ModelOption,
  GroupOption,
} from './types'

/**
 * Send chat completion request (non-streaming)
 */
export async function sendChatCompletion(
  payload: ChatCompletionRequest,
  signal?: AbortSignal
): Promise<ChatCompletionResponse> {
  const res = await api.post(API_ENDPOINTS.CHAT_COMPLETIONS, payload, {
    signal,
    skipErrorHandler: true,
  } as Record<string, unknown>)
  return res.data
}

/**
 * Send image generation request (non-streaming)
 */
export async function sendImageGeneration(
  payload: ImageGenerationRequest,
  signal?: AbortSignal
): Promise<ImageGenerationResponse> {
  const res = await api.post(API_ENDPOINTS.IMAGE_GENERATIONS, payload, {
    signal,
    skipErrorHandler: true,
  } as Record<string, unknown>)
  return res.data
}

/**
 * Per-model capabilities published by the pricing feed.
 *
 * `endpointTypes` drives chat/image model filtering; `imageSizes` lists the
 * concrete "<width>x<height>" outputs a model accepts, so the playground can
 * build its size picker from model metadata instead of a global preset list.
 * `available` records whether the feed actually answered: when it did not,
 * callers fall back to local heuristics (and `endpointTypes` stays empty so
 * nothing is filtered by capability).
 */
export type PlaygroundModelCapabilities = {
  available: boolean
  endpointTypes: Record<string, string[]>
  imageSizes: Record<string, string[]>
}

function createUnavailableCapabilities(): PlaygroundModelCapabilities {
  return {
    available: false,
    endpointTypes: {},
    imageSizes: {},
  }
}

function toStringList(value: unknown): string[] {
  if (!Array.isArray(value)) return []
  return value.filter((item): item is string => typeof item === 'string')
}

export async function getPlaygroundModelCapabilities(): Promise<PlaygroundModelCapabilities> {
  const res = await api.get(API_ENDPOINTS.PRICING, {
    skipErrorHandler: true,
  })
  const payload = res.data as {
    success?: boolean
    data?: Array<{
      model_name?: string
      supported_endpoint_types?: string[]
      image_sizes?: string[]
    }>
  }

  // A malformed/unsuccessful answer is not proof that no model is capable:
  // mark the feed unavailable so callers degrade instead of filtering to zero.
  if (!payload?.success || !Array.isArray(payload.data)) {
    return createUnavailableCapabilities()
  }

  const capabilities: PlaygroundModelCapabilities = {
    available: true,
    endpointTypes: {},
    imageSizes: {},
  }

  for (const model of payload.data) {
    if (typeof model?.model_name !== 'string') continue
    capabilities.endpointTypes[model.model_name] = toStringList(
      model.supported_endpoint_types
    )
    const imageSizes = toStringList(model.image_sizes)
    if (imageSizes.length > 0) {
      capabilities.imageSizes[model.model_name] = imageSizes
    }
  }

  return capabilities
}

/**
 * Get user available models
 */
export async function getUserModels(group: string): Promise<ModelOption[]> {
  const res = await api.get(API_ENDPOINTS.USER_MODELS, {
    params: { group },
  })
  const { data } = res
  requireServerSuccess(data)

  if (!data.success || !Array.isArray(data.data)) {
    return []
  }

  return data.data.map((model: string) => ({
    label: model,
    value: model,
  }))
}

/**
 * Get user groups
 */
export async function getUserGroups(): Promise<GroupOption[]> {
  const res = await api.get(API_ENDPOINTS.USER_GROUPS)
  const { data } = res
  requireServerSuccess(data)

  if (!data.success || !data.data) {
    return []
  }

  const groupData = data.data as Record<
    string,
    { desc: string; ratio: number | string }
  >

  // label is for button display (name only); desc is for dropdown content
  return Object.entries(groupData).map(([group, info]) => ({
    label: group,
    value: group,
    ratio: info.ratio,
    desc: info.desc,
  }))
}
