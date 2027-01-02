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
  getInputControlState,
  getSubmittableInputText,
  toMessageImages,
} from '../input-control-utils'

const DATA_URL = 'data:image/png;base64,AAAA'

describe('toMessageImages', () => {
  test('returns an empty list when there are no attachments', () => {
    expect(toMessageImages()).toEqual([])
    expect(toMessageImages([])).toEqual([])
  })

  test('keeps image data URLs and maps attachment fields', () => {
    const images = toMessageImages([
      {
        id: 'att-1',
        url: DATA_URL,
        mediaType: 'image/png',
        filename: 'shot.png',
      },
    ])

    expect(images).toEqual([
      {
        id: 'att-1',
        name: 'shot.png',
        mediaType: 'image/png',
        dataUrl: DATA_URL,
      },
    ])
  })

  test('falls back to a positional id when the attachment has none', () => {
    expect(toMessageImages([{ url: DATA_URL }])).toEqual([
      { id: 'image-0', name: undefined, mediaType: undefined, dataUrl: DATA_URL },
    ])
  })

  test('ignores non-image attachments such as plain text files', () => {
    const images = toMessageImages([
      { id: 'doc', url: 'data:text/plain;base64,AAAA', filename: 'notes.txt' },
      { id: 'blob', url: 'blob:http://localhost/abc' },
      { id: 'no-url' },
      { id: 'pic', url: DATA_URL },
    ])

    expect(images.map((image) => image.id)).toEqual(['pic'])
  })
})

describe('getSubmittableInputText', () => {
  test('accepts image-only submissions when attachments exist', () => {
    expect(getSubmittableInputText({ text: '' }, false, true)).toBe('')
    expect(getSubmittableInputText({ text: '   ' }, false, true)).toBe('')
  })

  test('rejects blank text without attachments', () => {
    expect(getSubmittableInputText({ text: '' })).toBeNull()
    expect(getSubmittableInputText({ text: '   ' }, false, false)).toBeNull()
    expect(getSubmittableInputText({ text: null }, false, false)).toBeNull()
  })

  test('trims text and refuses submission while disabled', () => {
    expect(getSubmittableInputText({ text: '  hi  ' }, false, false)).toBe('hi')
    expect(getSubmittableInputText({ text: 'hi' }, true, true)).toBeNull()
  })
})

describe('getInputControlState', () => {
  const baseOptions = {
    groups: [{ label: 'default', value: 'default', ratio: 1 }],
    hasStopHandler: false,
    models: [{ label: 'gpt-4o', value: 'gpt-4o' }],
    text: '',
  }

  test('enables submit for image-only input when a model is selected', () => {
    expect(
      getInputControlState({ ...baseOptions, hasAttachments: true }).canSubmit
    ).toBe(true)
  })

  test('keeps submit disabled for blank input without attachments', () => {
    expect(getInputControlState(baseOptions).canSubmit).toBe(false)
    expect(
      getInputControlState({ ...baseOptions, text: '  ' }).canSubmit
    ).toBe(false)
  })

  test('attachments never bypass disabled state or missing models', () => {
    expect(
      getInputControlState({
        ...baseOptions,
        disabled: true,
        hasAttachments: true,
      }).canSubmit
    ).toBe(false)
    expect(
      getInputControlState({
        ...baseOptions,
        hasAttachments: true,
        models: [],
      }).canSubmit
    ).toBe(false)
  })
})
