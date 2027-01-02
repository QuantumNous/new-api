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
import { describe, expect, it } from 'vitest'

import {
  formatImageSizesForInput,
  IMAGE_SIZES_ERROR_MESSAGES,
  MAX_IMAGE_SIZES,
  MODEL_FORM_DEFAULT_VALUES,
  modelFormSchema,
  parseImageSizes,
  serializeImageSizes,
  validateImageSizes,
} from '../lib/model-form'

describe('parseImageSizes', () => {
  it('parses comma and whitespace separated lists with lowercase dedupe', () => {
    expect(parseImageSizes('1024X1024, 1536x1024  1024x1024,1024X1024')).toEqual(
      ['1024x1024', '1536x1024']
    )
    expect(parseImageSizes('')).toEqual([])
    expect(parseImageSizes('   ')).toEqual([])
  })

  it('parses stored JSON arrays with trim and lowercase', () => {
    expect(parseImageSizes('[" 1024X1024 ", "1536x1024", "1024x1024"]')).toEqual(
      ['1024x1024', '1536x1024']
    )
    expect(parseImageSizes('[]')).toEqual([])
  })

  it('rejects invalid JSON starting with a bracket instead of falling back', () => {
    expect(() => parseImageSizes('[1024x1024]')).toThrow(
      IMAGE_SIZES_ERROR_MESSAGES.invalidJSON
    )
    expect(() => parseImageSizes('[1024x1024, 1536x1024]')).toThrow(
      IMAGE_SIZES_ERROR_MESSAGES.invalidJSON
    )
  })

  it('rejects non-string JSON entries instead of silently dropping them', () => {
    expect(() => parseImageSizes('["1024x1024", 512]')).toThrow(
      IMAGE_SIZES_ERROR_MESSAGES.nonString
    )
    expect(() => parseImageSizes('["1024x1024", null]')).toThrow(
      IMAGE_SIZES_ERROR_MESSAGES.nonString
    )
  })

  it('rejects malformed sizes', () => {
    for (const raw of [
      '1024*1024',
      '0x0',
      '01024x1024',
      '1024x',
      'x1024',
      '100000x1024',
      '1024 x 1024',
      '["1024x1024", ""]',
    ]) {
      expect(() => parseImageSizes(raw), raw).toThrow(
        IMAGE_SIZES_ERROR_MESSAGES.invalidEntry
      )
    }
  })
})

describe('validateImageSizes', () => {
  it('accepts empty values and exactly 64 entries', () => {
    expect(validateImageSizes('')).toBeNull()
    const sizes = Array.from(
      { length: MAX_IMAGE_SIZES },
      (_, index) => `${1024 + index}x1024`
    )
    expect(validateImageSizes(sizes.join(', '))).toBeNull()
  })

  it('rejects more than 64 unique entries', () => {
    const sizes = Array.from(
      { length: MAX_IMAGE_SIZES + 1 },
      (_, index) => `${1024 + index}x1024`
    )
    expect(validateImageSizes(sizes.join(', '))).toBe(
      IMAGE_SIZES_ERROR_MESSAGES.tooMany
    )
  })

  it('counts duplicates only once', () => {
    const unique = Array.from(
      { length: MAX_IMAGE_SIZES - 1 },
      (_, index) => `${1024 + index}x1024`
    )
    const raw = [...unique, ...unique, '9999x9999'].join(', ')
    expect(validateImageSizes(raw)).toBeNull()
  })
})

describe('serializeImageSizes', () => {
  it('outputs a normalized lowercase deduped JSON array', () => {
    expect(serializeImageSizes('1024X1024, 1536x1024, 1024x1024')).toBe(
      '["1024x1024","1536x1024"]'
    )
    expect(serializeImageSizes('   ')).toBe('')
  })

  it('returns empty string for empty JSON arrays', () => {
    expect(serializeImageSizes('[]')).toBe('')
  })
})

describe('formatImageSizesForInput', () => {
  it('renders stored JSON lowercase as a comma separated list', () => {
    expect(formatImageSizesForInput('["1024X1024","1536x1024"]')).toBe(
      '1024x1024, 1536x1024'
    )
  })
})

describe('modelFormSchema image_sizes', () => {
  const base = { ...MODEL_FORM_DEFAULT_VALUES, model_name: 'example-model' }

  it('accepts valid comma input', () => {
    const result = modelFormSchema.safeParse({
      ...base,
      image_sizes: '1024x1024, 1536X1024',
    })
    expect(result.success).toBe(true)
  })

  it('reports invalid sizes on the image_sizes field', () => {
    const result = modelFormSchema.safeParse({
      ...base,
      image_sizes: '1024*1024',
    })
    expect(result.success).toBe(false)
    if (result.success) return
    expect(result.error.issues[0]?.path).toEqual(['image_sizes'])
    expect(result.error.issues[0]?.message).toBe(
      IMAGE_SIZES_ERROR_MESSAGES.invalidEntry
    )
  })

  it('reports bracket-prefixed invalid JSON on the image_sizes field', () => {
    const result = modelFormSchema.safeParse({
      ...base,
      image_sizes: '[1024x1024]',
    })
    expect(result.success).toBe(false)
    if (result.success) return
    expect(result.error.issues[0]?.message).toBe(
      IMAGE_SIZES_ERROR_MESSAGES.invalidJSON
    )
  })

  it('reports non-string JSON entries on the image_sizes field', () => {
    const result = modelFormSchema.safeParse({
      ...base,
      image_sizes: '["1024x1024", 512]',
    })
    expect(result.success).toBe(false)
    if (result.success) return
    expect(result.error.issues[0]?.message).toBe(
      IMAGE_SIZES_ERROR_MESSAGES.nonString
    )
  })

  it('reports too many entries on the image_sizes field', () => {
    const sizes = Array.from(
      { length: MAX_IMAGE_SIZES + 1 },
      (_, index) => `${1024 + index}x1024`
    )
    const result = modelFormSchema.safeParse({
      ...base,
      image_sizes: sizes.join(','),
    })
    expect(result.success).toBe(false)
    if (result.success) return
    expect(result.error.issues[0]?.message).toBe(
      IMAGE_SIZES_ERROR_MESSAGES.tooMany
    )
  })
})
