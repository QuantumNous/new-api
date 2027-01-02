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

import { parseImageDimensions } from '../image-dimensions'

function bytes(...values: number[]): Uint8Array {
  return new Uint8Array(values)
}

function concat(...parts: Uint8Array[]): Uint8Array {
  const total = parts.reduce((sum, part) => sum + part.length, 0)
  const out = new Uint8Array(total)
  let offset = 0
  for (const part of parts) {
    out.set(part, offset)
    offset += part.length
  }
  return out
}

function asciiBytes(text: string): Uint8Array {
  const out = new Uint8Array(text.length)
  for (let i = 0; i < text.length; i += 1) out[i] = text.charCodeAt(i)
  return out
}

function u16be(value: number): Uint8Array {
  return bytes((value >> 8) & 0xff, value & 0xff)
}

function u16le(value: number): Uint8Array {
  return bytes(value & 0xff, (value >> 8) & 0xff)
}

function u24le(value: number): Uint8Array {
  return bytes(value & 0xff, (value >> 8) & 0xff, (value >> 16) & 0xff)
}

function u32be(value: number): Uint8Array {
  return bytes(
    (value >>> 24) & 0xff,
    (value >>> 16) & 0xff,
    (value >>> 8) & 0xff,
    value & 0xff
  )
}

function u32le(value: number): Uint8Array {
  return bytes(
    value & 0xff,
    (value >>> 8) & 0xff,
    (value >>> 16) & 0xff,
    (value >>> 24) & 0xff
  )
}

function pngHeader(width: number, height: number): Uint8Array {
  return concat(
    bytes(0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a),
    u32be(13),
    asciiBytes('IHDR'),
    u32be(width),
    u32be(height),
    bytes(8, 6, 0, 0, 0)
  )
}

function gifHeader(width: number, height: number): Uint8Array {
  return concat(
    asciiBytes('GIF89a'),
    u16le(width),
    u16le(height),
    bytes(0, 0, 0)
  )
}

/** RIFF/WEBP container: chunk payload starts at byte 20. */
function webpFile(chunk: string, payload: Uint8Array): Uint8Array {
  return concat(
    asciiBytes('RIFF'),
    u32le(payload.length + 12),
    asciiBytes('WEBP'),
    asciiBytes(chunk),
    u32le(payload.length),
    payload
  )
}

function jpegWithExif(
  width: number,
  height: number,
  orientation: number | null
): Uint8Array {
  const parts: Uint8Array[] = [bytes(0xff, 0xd8)]
  if (orientation !== null) {
    const tiff = concat(
      bytes(0x49, 0x49, 0x2a, 0x00, 0x08, 0x00, 0x00, 0x00),
      u16le(1),
      u16le(0x0112),
      u16le(3),
      u32le(1),
      u16le(orientation),
      u16le(0),
      u32le(0)
    )
    const app1Payload = concat(bytes(0x45, 0x78, 0x69, 0x66, 0x00, 0x00), tiff)
    parts.push(bytes(0xff, 0xe1), u16be(app1Payload.length + 2), app1Payload)
  }
  const sof = concat(
    bytes(0x08),
    u16be(height),
    u16be(width),
    bytes(0x03, 0x01, 0x11, 0x00, 0x02, 0x11, 0x01, 0x03, 0x11, 0x01)
  )
  parts.push(bytes(0xff, 0xc0), u16be(sof.length + 2), sof)
  parts.push(bytes(0xff, 0xd9))
  return concat(...parts)
}

describe('parseImageDimensions', () => {
  test('reads PNG dimensions', () => {
    expect(parseImageDimensions(pngHeader(1920, 1080))).toEqual({
      width: 1920,
      height: 1080,
      orientation: 1,
    })
  })

  test('reads GIF dimensions', () => {
    expect(parseImageDimensions(gifHeader(320, 240))).toEqual({
      width: 320,
      height: 240,
      orientation: 1,
    })
  })

  test('reads WebP VP8X canvas dimensions', () => {
    const width = 4000
    const height = 3000
    const payload = concat(
      bytes(0, 0, 0, 0),
      u24le(width - 1),
      u24le(height - 1)
    )
    expect(parseImageDimensions(webpFile('VP8X', payload))).toEqual({
      width,
      height,
      orientation: 1,
    })
  })

  test('reads WebP VP8L lossless dimensions', () => {
    const width = 640
    const height = 480
    const bits = ((width - 1) | ((height - 1) << 14)) >>> 0
    const payload = concat(bytes(0x2f), u32le(bits))
    expect(parseImageDimensions(webpFile('VP8L', payload))).toEqual({
      width,
      height,
      orientation: 1,
    })
  })

  test('reads WebP VP8 lossy dimensions', () => {
    const width = 1280
    const height = 720
    const payload = concat(
      bytes(0x30, 0x01, 0x00), // frame tag
      bytes(0x9d, 0x01, 0x2a), // start code
      u16le(width),
      u16le(height)
    )
    expect(parseImageDimensions(webpFile('VP8 ', payload))).toEqual({
      width,
      height,
      orientation: 1,
    })
  })

  test('reads JPEG dimensions without EXIF', () => {
    expect(parseImageDimensions(jpegWithExif(4032, 3024, null))).toEqual({
      width: 4032,
      height: 3024,
      orientation: 1,
    })
  })

  test('applies EXIF orientation 6 (rotate 90) by swapping width/height', () => {
    expect(parseImageDimensions(jpegWithExif(4032, 3024, 6))).toEqual({
      width: 3024,
      height: 4032,
      orientation: 6,
    })
  })

  test('keeps width/height for EXIF orientations 1-4', () => {
    for (const orientation of [1, 2, 3, 4]) {
      const parsed = parseImageDimensions(jpegWithExif(4032, 3024, orientation))
      expect(parsed?.width).toBe(4032)
      expect(parsed?.height).toBe(3024)
      expect(parsed?.orientation).toBe(orientation)
    }
  })

  test('returns null for unknown or truncated input', () => {
    expect(parseImageDimensions(bytes(1, 2, 3))).toBeNull()
    expect(parseImageDimensions(bytes(0x52, 0x49, 0x46, 0x46))).toBeNull()
    expect(
      parseImageDimensions(concat(bytes(0xff, 0xd8), bytes(0xff, 0xe0)))
    ).toBeNull()
  })
})
