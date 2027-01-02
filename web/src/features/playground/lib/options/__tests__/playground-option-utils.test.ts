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
import { describe, expect, test } from 'vitest'

import type { PlaygroundModelCapabilities } from '../../../api'
import type { ModelOption } from '../../../types'
import {
  CHAT_ENDPOINT_TYPE,
  filterModelsByMode,
  IMAGE_ENDPOINT_TYPE,
  isLikelyImageModelName,
} from '../playground-option-utils'

const models: ModelOption[] = [
  { label: 'gpt-4o', value: 'gpt-4o' },
  { label: 'qwen-image-3.0', value: 'qwen-image-3.0' },
  { label: 'unlisted-model', value: 'unlisted-model' },
]

const endpointTypes: Record<string, string[]> = {
  'gpt-4o': [CHAT_ENDPOINT_TYPE],
  'qwen-image-3.0': ['openai-response', IMAGE_ENDPOINT_TYPE],
}

function availableCapabilities(
  overrides: Partial<PlaygroundModelCapabilities> = {}
): PlaygroundModelCapabilities {
  return {
    available: true,
    endpointTypes,
    imageSizes: {},
    ...overrides,
  }
}

function unavailableCapabilities(): PlaygroundModelCapabilities {
  return { available: false, endpointTypes: {}, imageSizes: {} }
}

function values(list: ModelOption[]): string[] {
  return list.map((model) => model.value)
}

describe('filterModelsByMode', () => {
  test('returns every model while the capabilities are still loading', () => {
    expect(values(filterModelsByMode(models, undefined, 'image'))).toEqual(
      values(models)
    )
    expect(values(filterModelsByMode(models, undefined, 'chat'))).toEqual(
      values(models)
    )
  })

  test('keeps every chat model but filters image models by name when the feed is unavailable', () => {
    const capabilities = unavailableCapabilities()

    expect(values(filterModelsByMode(models, capabilities, 'chat'))).toEqual(
      values(models)
    )
    expect(values(filterModelsByMode(models, capabilities, 'image'))).toEqual([
      'qwen-image-3.0',
    ])
  })

  test('keeps chat-capable models and unlisted models in chat mode', () => {
    expect(
      values(filterModelsByMode(models, availableCapabilities(), 'chat'))
    ).toEqual(['gpt-4o', 'unlisted-model'])
  })

  test('keeps only image-capable models in image mode', () => {
    expect(
      values(filterModelsByMode(models, availableCapabilities(), 'image'))
    ).toEqual(['qwen-image-3.0'])
  })

  test('drops unlisted models in image mode but not chat-only models', () => {
    const chatOnly = [{ label: 'gpt-4o', value: 'gpt-4o' }]
    expect(
      filterModelsByMode(chatOnly, availableCapabilities(), 'image')
    ).toEqual([])
  })

  test('falls back to the image name heuristic for an empty successful feed', () => {
    const capabilities = availableCapabilities({ endpointTypes: {} })

    expect(values(filterModelsByMode(models, capabilities, 'chat'))).toEqual(
      values(models)
    )
    expect(values(filterModelsByMode(models, capabilities, 'image'))).toEqual([
      'qwen-image-3.0',
    ])
  })

  test('treats an empty endpoint type list like an unlisted model', () => {
    const capabilities = availableCapabilities({
      endpointTypes: { 'gpt-4o': [], 'qwen-image-3.0': [IMAGE_ENDPOINT_TYPE] },
    })

    // Regression: a model published with `supported_endpoint_types: []` used
    // to be dropped from chat as well, hiding every chat model.
    expect(values(filterModelsByMode(models, capabilities, 'chat'))).toEqual([
      'gpt-4o',
      'unlisted-model',
    ])
    expect(values(filterModelsByMode(models, capabilities, 'image'))).toEqual([
      'qwen-image-3.0',
    ])
  })
})

describe('isLikelyImageModelName', () => {
  test('matches common image model names case-insensitively', () => {
    expect(isLikelyImageModelName('dall-e-3')).toBe(true)
    expect(isLikelyImageModelName('gpt-image-1')).toBe(true)
    expect(isLikelyImageModelName('Qwen-Image-3.0')).toBe(true)
    expect(isLikelyImageModelName('z-image-turbo')).toBe(true)
    expect(isLikelyImageModelName('wan2.2-t2i-flash')).toBe(true)
    expect(isLikelyImageModelName('wanx2.1-t2i-turbo')).toBe(true)
    expect(isLikelyImageModelName('imagen-3.0-generate')).toBe(true)
    expect(isLikelyImageModelName('flux-schnell')).toBe(true)
    expect(isLikelyImageModelName('flux.1-dev')).toBe(true)
    expect(isLikelyImageModelName('t2i-model')).toBe(true)
  })

  test('does not match plain chat model names', () => {
    expect(isLikelyImageModelName('gpt-4o')).toBe(false)
    expect(isLikelyImageModelName('qwen3-vl-plus')).toBe(false)
    expect(isLikelyImageModelName('')).toBe(false)
  })
})
