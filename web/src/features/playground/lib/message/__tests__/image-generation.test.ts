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

import { DEFAULT_CONFIG, MESSAGE_STATUS } from '../../../constants'
import type {
  ImageGenerationResponse,
  Message,
  PlaygroundConfig,
} from '../../../types'
import {
  getActiveImageParameterCount,
  normalizeImageCountValue,
} from '../../parameters/playground-image-parameters'
import { buildImageGenerationPayload } from '../../streaming/payload-builder'
import {
  applyImageGenerationInterrupted,
  applyImageGenerationResult,
  getGeneratedImages,
  getImageGenerationPrompt,
  markGeneratedImageExpired,
} from '../message-image-utils'

function loadingAssistantMessage(overrides: Partial<Message> = {}): Message {
  return {
    key: 'assistant-1',
    from: 'assistant',
    versions: [{ id: 'v1', content: '' }],
    createdAt: 1_000,
    startedAt: 1_000,
    status: MESSAGE_STATUS.LOADING,
    ...overrides,
  }
}

function imageConfig(overrides: Partial<PlaygroundConfig> = {}) {
  return {
    ...DEFAULT_CONFIG,
    mode: 'image' as const,
    model: 'qwen-image-3.0',
    group: 'default',
    ...overrides,
  }
}

describe('getGeneratedImages', () => {
  test('maps url entries and keeps the revised prompt', () => {
    const images = getGeneratedImages({
      data: [
        { url: 'https://cdn.example.com/a.png', revised_prompt: 'a red fox' },
      ],
    })

    expect(images).toHaveLength(1)
    expect(images[0].url).toBe('https://cdn.example.com/a.png')
    expect(images[0].revisedPrompt).toBe('a red fox')
    expect(images[0].id).toBeTruthy()
  })

  test('falls back to a data URL when only b64_json is returned', () => {
    const images = getGeneratedImages({ data: [{ b64_json: 'AAAA' }] })

    expect(images[0].url).toBe('data:image/png;base64,AAAA')
    expect(images[0].revisedPrompt).toBeUndefined()
  })

  test('returns an empty list for entries without any image payload', () => {
    expect(getGeneratedImages({})).toEqual([])
    expect(getGeneratedImages({ data: [{}] })).toEqual([])
    expect(getGeneratedImages({ data: [{ url: '   ' }] })).toEqual([])
  })

  test('ignores non-string fields instead of throwing', () => {
    const malformed = {
      data: [
        { url: 42, b64_json: true, revised_prompt: { text: 'nope' } },
        { b64_json: { nested: true } },
      ],
    } as unknown as ImageGenerationResponse

    expect(() => getGeneratedImages(malformed)).not.toThrow()
    expect(getGeneratedImages(malformed)).toEqual([])
  })

  test('drops URLs whose protocol is not http(s) or an image data URL', () => {
    const images = getGeneratedImages({
      data: [
        { url: 'javascript:alert(1)' },
        { url: 'file:///etc/passwd' },
        { url: 'https://cdn.example.com/ok.png' },
        { b64_json: 'AAAA' },
      ],
    })

    expect(images.map((image) => image.url)).toEqual([
      'https://cdn.example.com/ok.png',
      'data:image/png;base64,AAAA',
    ])
  })

  test('keeps the b64 suffix next to a dropped url', () => {
    const images = getGeneratedImages({
      data: [{ url: 'javascript:alert(1)', b64_json: 'BBBB' }],
    })

    expect(images).toHaveLength(1)
    expect(images[0].url).toBe('data:image/png;base64,BBBB')
  })
})

describe('getImageGenerationPrompt', () => {
  test('trims the latest user message', () => {
    const messages: Message[] = [
      { key: 'u1', from: 'user', versions: [{ id: 'v1', content: 'first' }] },
      {
        key: 'a1',
        from: 'assistant',
        versions: [{ id: 'v2', content: 'answer' }],
      },
      {
        key: 'u2',
        from: 'user',
        versions: [{ id: 'v3', content: '  a red fox  ' }],
      },
      loadingAssistantMessage(),
    ]

    expect(getImageGenerationPrompt(messages)).toBe('a red fox')
  })

  test('returns an empty prompt when there is no user message', () => {
    expect(getImageGenerationPrompt([])).toBe('')
    expect(getImageGenerationPrompt([loadingAssistantMessage()])).toBe('')
  })
})

describe('applyImageGenerationResult', () => {
  test('stores the images, completes the message and stops reasoning', () => {
    const images = [
      { id: 'i1', url: 'https://cdn.example.com/a.png' },
      { id: 'i2', url: 'https://cdn.example.com/b.png' },
    ]
    const result = applyImageGenerationResult(
      loadingAssistantMessage({ imageCount: 2 }),
      images
    )

    expect(result.generatedImages).toEqual(images)
    expect(result.imageCount).toBe(2)
    expect(result.status).toBe(MESSAGE_STATUS.COMPLETE)
    expect(result.isReasoningStreaming).toBe(false)
    expect(result.durationMs).toBeGreaterThanOrEqual(0)
  })

  test('records the requested size on every image', () => {
    const images = [
      { id: 'i1', url: 'https://cdn.example.com/a.png' },
      { id: 'i2', url: 'https://cdn.example.com/b.png' },
    ]
    const result = applyImageGenerationResult(
      loadingAssistantMessage({ imageCount: 2 }),
      images,
      '1664x928'
    )

    expect(result.generatedImages).toEqual([
      { id: 'i1', url: 'https://cdn.example.com/a.png', size: '1664x928' },
      { id: 'i2', url: 'https://cdn.example.com/b.png', size: '1664x928' },
    ])
  })
})

describe('applyImageGenerationInterrupted', () => {
  test('writes the interrupted text and marks the message as an error', () => {
    const result = applyImageGenerationInterrupted(
      loadingAssistantMessage({ imageCount: 2 }),
      'Request error occurred: Generation was interrupted'
    )

    expect(result.versions[0].content).toBe(
      'Request error occurred: Generation was interrupted'
    )
    expect(result.status).toBe(MESSAGE_STATUS.ERROR)
    expect(result.isReasoningStreaming).toBe(false)
  })
})

describe('buildImageGenerationPayload', () => {
  test('always sends model, group, prompt, n and size', () => {
    expect(buildImageGenerationPayload('a red fox', imageConfig())).toEqual({
      model: 'qwen-image-3.0',
      group: 'default',
      prompt: 'a red fox',
      n: 1,
      size: '1024x1024',
    })
  })

  test('sends optional fields only when they are non-default', () => {
    const payload = buildImageGenerationPayload(
      'a red fox',
      imageConfig({
        n: 3,
        size: '1328x1328',
        image_seed: 42,
        negative_prompt: '  blurry  ',
        prompt_extend: true,
        watermark: true,
      })
    )

    expect(payload).toEqual({
      model: 'qwen-image-3.0',
      group: 'default',
      prompt: 'a red fox',
      n: 3,
      size: '1328x1328',
      seed: 42,
      negative_prompt: 'blurry',
      prompt_extend: true,
      watermark: true,
    })
  })

  test('does not leak the chat seed into an image request', () => {
    const payload = buildImageGenerationPayload(
      'a red fox',
      imageConfig({ seed: 42, image_seed: null })
    )

    expect(payload).not.toHaveProperty('seed')
  })

  test('omits a blank negative prompt', () => {
    const payload = buildImageGenerationPayload(
      'a red fox',
      imageConfig({ negative_prompt: '   ' })
    )

    expect(payload).not.toHaveProperty('negative_prompt')
  })

  test('resolves the size against the sizes the model publishes', () => {
    const payload = buildImageGenerationPayload(
      'a red fox',
      imageConfig({ size: '1664x928' }),
      ['1536x1024', '1024x1024']
    )

    expect(payload.size).toBe('1536x1024')
  })

  test('keeps the stored size when it is one the model publishes', () => {
    const payload = buildImageGenerationPayload(
      'a red fox',
      imageConfig({ size: '1024x1024' }),
      ['1536x1024', '1024x1024']
    )

    expect(payload.size).toBe('1024x1024')
  })
})

describe('image parameter helpers', () => {
  test('counts only the values that differ from the defaults', () => {
    expect(getActiveImageParameterCount(DEFAULT_CONFIG)).toBe(0)
    expect(
      getActiveImageParameterCount(
        imageConfig({
          size: '1328x1328',
          n: 2,
          image_seed: 7,
          negative_prompt: 'blurry',
          prompt_extend: true,
          watermark: true,
        })
      )
    ).toBe(6)
  })

  test('normalizes the image count into the supported range', () => {
    expect(normalizeImageCountValue('3')).toBe(3)
    expect(normalizeImageCountValue('')).toBe(1)
    expect(normalizeImageCountValue('0')).toBe(1)
    expect(normalizeImageCountValue('99')).toBe(6)
    expect(normalizeImageCountValue('abc')).toBe(1)
  })
})

describe('markGeneratedImageExpired', () => {
  function messageWithImages(overrides: Partial<Message> = {}): Message {
    return loadingAssistantMessage({
      key: 'assistant-2',
      status: MESSAGE_STATUS.COMPLETE,
      generatedImages: [
        { id: 'i1', url: 'https://cdn.example.com/a.png' },
        { id: 'i2', url: 'https://cdn.example.com/b.png' },
      ],
      ...overrides,
    })
  }

  test('flags only the dead link and keeps the rest intact', () => {
    const next = markGeneratedImageExpired(
      [messageWithImages()],
      'assistant-2',
      'i1'
    )

    expect(next[0].generatedImages).toEqual([
      { id: 'i1', url: 'https://cdn.example.com/a.png', expired: true },
      { id: 'i2', url: 'https://cdn.example.com/b.png' },
    ])
  })

  test('returns the same array when nothing changed', () => {
    const alreadyExpired = [
      messageWithImages({
        generatedImages: [
          { id: 'i1', url: 'https://cdn.example.com/a.png', expired: true },
        ],
      }),
    ]
    expect(markGeneratedImageExpired(alreadyExpired, 'assistant-2', 'i1')).toBe(
      alreadyExpired
    )
    expect(markGeneratedImageExpired(alreadyExpired, 'other', 'i1')).toBe(
      alreadyExpired
    )
    expect(
      markGeneratedImageExpired(
        [messageWithImages()],
        'assistant-2',
        'missing'
      )
    ).toHaveLength(1)
  })
})
