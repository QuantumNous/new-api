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
  DEFAULT_CONFIG,
  IMAGE_ASPECT_RATIO_OPTIONS,
  IMAGE_SIZE_OPTIONS,
} from '../../../constants'
import {
  getActiveImageParameterCount,
  getAspectRatioForSize,
  getImageAspectRatioOptions,
  parseImageSize,
  resolveImageSizeForModel,
  resolveSizeForAspectRatio,
} from '../playground-image-parameters'

describe('getAspectRatioForSize', () => {
  test('maps every size preset onto a ratio chip', () => {
    expect(getAspectRatioForSize('1024x1024')).toBe('1:1')
    expect(getAspectRatioForSize('1328x1328')).toBe('1:1')
    expect(getAspectRatioForSize('1664x928')).toBe('16:9')
    expect(getAspectRatioForSize('928x1664')).toBe('9:16')
    expect(getAspectRatioForSize('1472x1140')).toBe('4:3')
    expect(getAspectRatioForSize('1140x1472')).toBe('3:4')
  })

  test('normalizes casing and whitespace before matching a preset', () => {
    expect(getAspectRatioForSize(' 1664X928 ')).toBe('16:9')
    expect(getAspectRatioForSize('1024X1024')).toBe('1:1')
  })

  test('derives the exact ratio for sizes outside the preset list', () => {
    expect(getAspectRatioForSize('1536x1024')).toBe('3:2')
    expect(getAspectRatioForSize('1024x1536')).toBe('2:3')
    expect(getAspectRatioForSize('512x512')).toBe('1:1')
    expect(getAspectRatioForSize('2048X1024')).toBe('2:1')
  })

  test('returns null for sizes that are not concrete dimensions', () => {
    expect(getAspectRatioForSize('auto')).toBeNull()
    expect(getAspectRatioForSize('')).toBeNull()
    expect(getAspectRatioForSize('1024')).toBeNull()
    expect(getAspectRatioForSize('0x1024')).toBeNull()
  })
})

describe('parseImageSize', () => {
  test('reads width and height', () => {
    expect(parseImageSize('1664x928')).toEqual({ width: 1664, height: 928 })
    expect(parseImageSize(' 1024X1024 ')).toEqual({ width: 1024, height: 1024 })
  })

  test('rejects values that are not concrete dimensions', () => {
    expect(parseImageSize('auto')).toBeNull()
    expect(parseImageSize('1024x')).toBeNull()
    expect(parseImageSize('-1024x1024')).toBeNull()
  })
})

describe('getImageAspectRatioOptions', () => {
  test('groups model sizes by ratio in first-seen order', () => {
    expect(
      getImageAspectRatioOptions([
        '1024x1024',
        '1536x1024',
        '1024x1536',
        '2048x2048',
      ])
    ).toEqual([
      { id: '1:1', sizes: ['1024x1024', '2048x2048'] },
      { id: '3:2', sizes: ['1536x1024'] },
      { id: '2:3', sizes: ['1024x1536'] },
    ])
  })

  test('skips sizes without a concrete ratio', () => {
    expect(getImageAspectRatioOptions(['auto', '1536x1024'])).toEqual([
      { id: '3:2', sizes: ['1536x1024'] },
    ])
    expect(getImageAspectRatioOptions([])).toEqual([])
  })

  test('reproduces the built-in chips for the built-in presets', () => {
    expect(getImageAspectRatioOptions(IMAGE_SIZE_OPTIONS)).toEqual(
      IMAGE_ASPECT_RATIO_OPTIONS.map((option) => ({
        id: option.id,
        sizes: [...option.sizes],
      }))
    )
  })
})

describe('resolveSizeForAspectRatio', () => {
  test('picks the preset of the requested ratio', () => {
    expect(resolveSizeForAspectRatio('16:9', '1024x1024')).toBe('1664x928')
    expect(resolveSizeForAspectRatio('9:16', '1024x1024')).toBe('928x1664')
    expect(resolveSizeForAspectRatio('4:3', '1024x1024')).toBe('1472x1140')
    expect(resolveSizeForAspectRatio('3:4', '1024x1024')).toBe('1140x1472')
  })

  test('keeps the current size when it already has the requested ratio', () => {
    expect(resolveSizeForAspectRatio('1:1', '1328x1328')).toBe('1328x1328')
    expect(resolveSizeForAspectRatio('16:9', '1664x928')).toBe('1664x928')
  })

  test('falls back to the first preset when the current size has another ratio', () => {
    expect(resolveSizeForAspectRatio('1:1', '1664x928')).toBe('1024x1024')
  })

  test('leaves the size untouched for an unknown ratio', () => {
    expect(resolveSizeForAspectRatio('21:9', '1024x1024')).toBe('1024x1024')
  })

  test('resolves against an explicit option list', () => {
    const options = getImageAspectRatioOptions([
      '1536x1024',
      '1024x1536',
      '1024x1024',
    ])

    expect(resolveSizeForAspectRatio('3:2', '1024x1024', options)).toBe(
      '1536x1024'
    )
    expect(resolveSizeForAspectRatio('2:3', '1024x1536', options)).toBe(
      '1024x1536'
    )
    expect(resolveSizeForAspectRatio('16:9', '1536x1024', options)).toBe(
      '1536x1024'
    )
  })

  test('covers every size preset with a reachable ratio', () => {
    for (const size of IMAGE_SIZE_OPTIONS) {
      const ratio = getAspectRatioForSize(size)
      expect(ratio).not.toBeNull()
      expect(resolveSizeForAspectRatio(ratio as string, '0x0')).not.toBe('0x0')
    }
  })
})

describe('resolveImageSizeForModel', () => {
  const allowedSizes = ['1536x1024', '1024x1536', '1024x1024'] as const

  test('keeps a size the model publishes', () => {
    expect(resolveImageSizeForModel('1024x1536', allowedSizes)).toBe(
      '1024x1536'
    )
    expect(resolveImageSizeForModel('1024X1536', allowedSizes)).toBe(
      '1024x1536'
    )
  })

  test('falls back to the first published size for an unsupported size', () => {
    expect(resolveImageSizeForModel('1664x928', allowedSizes)).toBe('1536x1024')
  })

  test('keeps the stored size when the model publishes no sizes', () => {
    expect(resolveImageSizeForModel('1664x928', undefined)).toBe('1664x928')
    expect(resolveImageSizeForModel('1664x928', [])).toBe('1664x928')
  })
})

describe('getActiveImageParameterCount', () => {
  test('does not count a normalized model-default size as changed', () => {
    expect(
      getActiveImageParameterCount(
        { ...DEFAULT_CONFIG, size: '1536x1024' },
        '1536x1024'
      )
    ).toBe(0)
  })

  test('counts an explicit image seed but ignores the chat seed', () => {
    expect(
      getActiveImageParameterCount({ ...DEFAULT_CONFIG, seed: 42 })
    ).toBe(0)
    expect(
      getActiveImageParameterCount({ ...DEFAULT_CONFIG, image_seed: 42 })
    ).toBe(1)
  })
})
