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

import type { Message, MessageImage } from '../../../types'
import {
  buildMessageContent,
  createUserMessage,
  formatMessageForAPI,
} from '../message-utils'

const IMAGE: MessageImage = {
  id: 'img-1',
  name: 'shot.png',
  mediaType: 'image/png',
  dataUrl: 'data:image/png;base64,AAAA',
}

describe('createUserMessage with images', () => {
  test('omits the images key when no image is attached', () => {
    const message = createUserMessage('hello', 1)

    expect(message.images).toBeUndefined()
    expect('images' in message).toBe(false)
  })

  test('stores attached images on the user message', () => {
    const message = createUserMessage('', 1, [IMAGE])

    expect(message.images).toEqual([IMAGE])
  })
})

describe('buildMessageContent', () => {
  test('returns plain text when there are no images', () => {
    expect(buildMessageContent('hello', [])).toBe('hello')
  })

  test('returns a text part followed by image parts', () => {
    expect(buildMessageContent('hello', [IMAGE.dataUrl])).toEqual([
      { type: 'text', text: 'hello' },
      { type: 'image_url', image_url: { url: IMAGE.dataUrl } },
    ])
  })

  test('omits the text part for image-only content', () => {
    expect(buildMessageContent('   ', [IMAGE.dataUrl])).toEqual([
      { type: 'image_url', image_url: { url: IMAGE.dataUrl } },
    ])
  })

  test('drops blank image urls', () => {
    expect(buildMessageContent('hello', ['   ', ''])).toBe('hello')
  })
})

describe('formatMessageForAPI', () => {
  test('sends images as multimodal content parts', () => {
    const message = createUserMessage('what is this', 1, [IMAGE])

    expect(formatMessageForAPI(message)).toEqual({
      role: 'user',
      content: [
        { type: 'text', text: 'what is this' },
        { type: 'image_url', image_url: { url: IMAGE.dataUrl } },
      ],
    })
  })

  test('keeps a plain string for text-only messages', () => {
    const message: Message = createUserMessage('hello', 1)

    expect(formatMessageForAPI(message)).toEqual({
      role: 'user',
      content: 'hello',
    })
  })

  test('uses the currently selected version text with the attached images', () => {
    const message: Message = {
      ...createUserMessage('old text', 1, [IMAGE]),
      versions: [
        { id: 'v1', content: 'old text' },
        { id: 'v2', content: 'edited text' },
      ],
    }

    expect(formatMessageForAPI(message).content).toEqual([
      { type: 'text', text: 'old text' },
      { type: 'image_url', image_url: { url: IMAGE.dataUrl } },
    ])
  })
})
