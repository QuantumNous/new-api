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

import {
  CHANNEL_TYPE_ADVANCED_CUSTOM,
  ADVANCED_CUSTOM_CONVERTER_OPTIONS,
  ADVANCED_CUSTOM_INCOMING_PATH_OPTIONS,
  getAdvancedCustomConverterDefaults,
  getAdvancedCustomConverterOptions,
  getAdvancedCustomIncomingPathLabel,
  getAdvancedCustomIncomingPathOptions,
  isAdvancedCustomIncomingPathAllowed,
  parseAdvancedCustomConfig,
  stringifyAdvancedCustomConfig,
  validateAdvancedCustomConfig,
} from '../advanced-custom'
import {
  CHANNEL_FORM_DEFAULT_VALUES,
  channelFormSchema,
  routingFormSchema,
} from '../channel-form'

test('routing edits validate visible fields without requiring private routes', () => {
  const redacted = {
    ...CHANNEL_FORM_DEFAULT_VALUES,
    name: 'Gateway',
    type: CHANNEL_TYPE_ADVANCED_CUSTOM,
    models: 'model-a',
    group: ['default'],
    priority: 8,
  }
  expect(channelFormSchema.safeParse(redacted).success).toBe(false)
  expect(routingFormSchema.parse(redacted).priority).toBe(8)
  expect(routingFormSchema.safeParse({ ...redacted, models: '' }).success).toBe(
    false
  )
})

describe('advanced custom incoming path options', () => {
  test('the web search and web fetch paths are selectable with native forwarding', () => {
    const values = ADVANCED_CUSTOM_INCOMING_PATH_OPTIONS.map(
      (option) => option.value
    )

    expect(values).toContain('/v1/tools/search')
    expect(values).toContain('/v1/tools/fetch')
    expect(
      isAdvancedCustomIncomingPathAllowed('/v1/tools/search', 'none')
    ).toBe(true)
    expect(isAdvancedCustomIncomingPathAllowed('/v1/tools/fetch', 'none')).toBe(
      true
    )
  })

  test('the web search and web fetch paths are labelled after DeepSeek', () => {
    expect(getAdvancedCustomIncomingPathLabel('/v1/tools/search')).toBe(
      'DeepSeek Search'
    )
    expect(getAdvancedCustomIncomingPathLabel('/v1/tools/fetch')).toBe(
      'DeepSeek Fetch'
    )
  })

  test('the web search and web fetch paths reject every converting converter', () => {
    const convertingConverters = ADVANCED_CUSTOM_CONVERTER_OPTIONS.map(
      (option) => option.value
    ).filter((value) => value !== 'none')

    expect(convertingConverters.length).toBeGreaterThan(0)
    for (const converter of convertingConverters) {
      expect(
        isAdvancedCustomIncomingPathAllowed('/v1/tools/search', converter)
      ).toBe(false)
      expect(
        isAdvancedCustomIncomingPathAllowed('/v1/tools/fetch', converter)
      ).toBe(false)
    }
  })

  test('the web search path only offers native forwarding as its converter', () => {
    expect(
      getAdvancedCustomConverterOptions('/v1/tools/search').map(
        (option) => option.value
      )
    ).toEqual(['none'])
    expect(
      getAdvancedCustomConverterOptions('/v1/tools/fetch').map(
        (option) => option.value
      )
    ).toEqual(['none'])
  })

  test('native forwarding keeps the web search path as its own upstream path', () => {
    expect(
      getAdvancedCustomConverterDefaults('none', '/v1/tools/search')
    ).toEqual({
      upstream_path: '/v1/tools/search',
      auth: {
        type: 'header',
        name: 'Authorization',
        value: 'Bearer {api_key}',
      },
    })
  })

  test('the web search and web fetch paths are offered for native forwarding only', () => {
    const nativePaths = getAdvancedCustomIncomingPathOptions('none').map(
      (option) => option.value
    )
    const convertedPaths = getAdvancedCustomIncomingPathOptions(
      'openai_chat_completions_to_openai_responses'
    ).map((option) => option.value)

    expect(nativePaths).toContain('/v1/tools/search')
    expect(nativePaths).toContain('/v1/tools/fetch')
    expect(convertedPaths).not.toContain('/v1/tools/search')
    expect(convertedPaths).not.toContain('/v1/tools/fetch')
  })
})

describe('advanced custom Responses to Anthropic Messages converter', () => {
  const converter = 'openai_responses_to_claude_messages'

  test('is offered on the Responses path only', () => {
    expect(
      getAdvancedCustomConverterOptions('/v1/responses').map(
        (option) => option.value
      )
    ).toContain(converter)
    expect(
      isAdvancedCustomIncomingPathAllowed('/v1/responses', converter)
    ).toBe(true)
    for (const path of ['/v1/messages', '/v1/chat/completions']) {
      expect(isAdvancedCustomIncomingPathAllowed(path, converter)).toBe(false)
    }
  })

  test('defaults to the Anthropic Messages upstream with the x-api-key header', () => {
    expect(
      getAdvancedCustomConverterDefaults(converter, '/v1/responses')
    ).toEqual({
      upstream_path: '/v1/messages',
      auth: { type: 'header', name: 'x-api-key', value: '{api_key}' },
    })
  })
})

describe('advanced custom FunASR 2pass converter', () => {
  const converter = 'openai_realtime_to_funasr_2pass'
  const incomingPath = '/v1/realtime'

  test('is offered only on Realtime and keeps native forwarding first', () => {
    expect(
      getAdvancedCustomConverterOptions(incomingPath).map(
        (option) => option.value
      )
    ).toEqual(['none', converter])
    expect(
      getAdvancedCustomIncomingPathOptions(converter).map(
        (option) => option.value
      )
    ).toEqual([incomingPath])
    expect(
      getAdvancedCustomConverterDefaults('none', incomingPath)
    ).toMatchObject({
      upstream_path: incomingPath,
      auth: { type: 'header', name: 'Authorization' },
    })
  })

  test('saves a model-specific route to the unauthenticated WebSocket root', () => {
    const saved = stringifyAdvancedCustomConfig({
      advanced_routes: [
        {
          incoming_path: incomingPath,
          converter,
          models: ['meeting'],
          ...getAdvancedCustomConverterDefaults(converter, incomingPath),
        },
        {
          incoming_path: incomingPath,
          upstream_path: incomingPath,
          converter: 'none',
        },
      ],
    })
    const parsed = parseAdvancedCustomConfig(saved)
    expect(validateAdvancedCustomConfig(parsed)).toBeNull()
    expect(parsed?.advanced_routes?.[0]).toMatchObject({
      converter,
      upstream_path: '/',
      auth: { type: 'none' },
      models: ['meeting'],
    })
    expect(parsed?.advanced_routes?.[1]?.converter).toBe('none')
  })

  test('rejects raw pass-through and non-Realtime routes', () => {
    const route = {
      converter,
      upstream_path: '/',
      incoming_path: incomingPath,
    } as const
    expect(
      validateAdvancedCustomConfig({
        advanced_routes: [{ ...route, pass_through_body_enabled: true }],
      })
    ).toMatchObject({ message: 'Pass-through requires native forwarding' })
    expect(
      validateAdvancedCustomConfig({
        advanced_routes: [
          { ...route, incoming_path: '/v1/audio/transcriptions' },
        ],
      })
    ).toMatchObject({ message: 'Converter does not match incoming path' })
  })
})
