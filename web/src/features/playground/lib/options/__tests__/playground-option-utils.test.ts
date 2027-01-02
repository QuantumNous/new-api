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

import type { ModelOption } from '../../../types'
import {
  CHAT_ENDPOINT_TYPE,
  filterModelsByMode,
  IMAGE_ENDPOINT_TYPE,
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

function values(list: ModelOption[]): string[] {
  return list.map((model) => model.value)
}

describe('filterModelsByMode', () => {
  test('returns every model when the endpoint map is unavailable', () => {
    expect(values(filterModelsByMode(models, undefined, 'image'))).toEqual(
      values(models)
    )
    expect(values(filterModelsByMode(models, {}, 'chat'))).toEqual(
      values(models)
    )
  })

  test('keeps chat-capable models and unlisted models in chat mode', () => {
    expect(values(filterModelsByMode(models, endpointTypes, 'chat'))).toEqual([
      'gpt-4o',
      'unlisted-model',
    ])
  })

  test('keeps only image-capable models in image mode', () => {
    expect(values(filterModelsByMode(models, endpointTypes, 'image'))).toEqual([
      'qwen-image-3.0',
    ])
  })

  test('drops unlisted models in image mode but not chat-only models', () => {
    const chatOnly = [{ label: 'gpt-4o', value: 'gpt-4o' }]
    expect(filterModelsByMode(chatOnly, endpointTypes, 'image')).toEqual([])
  })
})
