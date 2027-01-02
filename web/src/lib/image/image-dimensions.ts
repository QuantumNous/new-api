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

/**
 * Header-only image dimension probing.
 *
 * Decoding a 12MP photo just to learn its size costs ~48MB of RGBA. Reading
 * the first few kilobytes of the container is free, so the editor uses it to
 * decide whether a bounded decode is needed and to report the natural size.
 * Unsupported containers return `null`; callers fall back to a probe decode.
 */

export type ImageDimensions = {
  width: number
  height: number
  /** EXIF orientation (1 = as stored). Width/height already account for it. */
  orientation: number
}

const HEADER_BYTES = 64 * 1024

export async function readImageDimensions(
  blob: Blob
): Promise<ImageDimensions | null> {
  try {
    const head = blob.slice(0, HEADER_BYTES)
    const buffer = await head.arrayBuffer()
    return parseImageDimensions(new Uint8Array(buffer))
  } catch {
    return null
  }
}

export function parseImageDimensions(
  bytes: Uint8Array
): ImageDimensions | null {
  return (
    parseJpeg(bytes) ?? parsePng(bytes) ?? parseWebp(bytes) ?? parseGif(bytes)
  )
}

function readUint16BE(bytes: Uint8Array, offset: number): number {
  return (bytes[offset] << 8) | bytes[offset + 1]
}

function readUint16LE(bytes: Uint8Array, offset: number): number {
  return bytes[offset] | (bytes[offset + 1] << 8)
}

function readUint32BE(bytes: Uint8Array, offset: number): number {
  return (
    ((bytes[offset] << 24) |
      (bytes[offset + 1] << 16) |
      (bytes[offset + 2] << 8) |
      bytes[offset + 3]) >>>
    0
  )
}

function ascii(bytes: Uint8Array, offset: number, length: number): string {
  let out = ''
  for (let i = 0; i < length; i += 1) {
    out += String.fromCharCode(bytes[offset + i] ?? 0)
  }
  return out
}

function isSofMarker(marker: number): boolean {
  return (
    marker >= 0xc0 &&
    marker <= 0xcf &&
    marker !== 0xc4 &&
    marker !== 0xc8 &&
    marker !== 0xcc
  )
}

function parseExifOrientation(
  bytes: Uint8Array,
  start: number,
  end: number
): number | null {
  if (end - start < 14) return null
  if (ascii(bytes, start, 6) !== 'Exif\0\0') return null
  const tiff = start + 6
  const little = bytes[tiff] === 0x49 && bytes[tiff + 1] === 0x49
  const big = bytes[tiff] === 0x4d && bytes[tiff + 1] === 0x4d
  if (!little && !big) return null
  const u16 = (offset: number) =>
    little ? readUint16LE(bytes, offset) : readUint16BE(bytes, offset)
  const u32 = (offset: number) =>
    little
      ? (bytes[offset] |
          (bytes[offset + 1] << 8) |
          (bytes[offset + 2] << 16) |
          (bytes[offset + 3] << 24)) >>>
        0
      : readUint32BE(bytes, offset)
  if (u16(tiff + 2) !== 0x2a) return null
  const ifd = tiff + u32(tiff + 4)
  if (ifd + 2 > end) return null
  const count = u16(ifd)
  for (let i = 0; i < count; i += 1) {
    const entry = ifd + 2 + i * 12
    if (entry + 12 > end) break
    if (u16(entry) === 0x0112) {
      const value = u16(entry + 8)
      return value >= 1 && value <= 8 ? value : null
    }
  }
  return null
}

function parseJpeg(bytes: Uint8Array): ImageDimensions | null {
  if (bytes.length < 4 || bytes[0] !== 0xff || bytes[1] !== 0xd8) return null
  let offset = 2
  let orientation = 1
  while (offset + 4 <= bytes.length) {
    if (bytes[offset] !== 0xff) {
      offset += 1
      continue
    }
    let marker = bytes[offset + 1]
    while (marker === 0xff && offset + 2 < bytes.length) {
      offset += 1
      marker = bytes[offset + 1]
    }
    if (
      marker === 0xd8 ||
      marker === 0x01 ||
      (marker >= 0xd0 && marker <= 0xd7)
    ) {
      offset += 2
      continue
    }
    if (marker === 0xd9 || marker === 0xda) break
    const length = readUint16BE(bytes, offset + 2)
    if (length < 2) break
    const segmentStart = offset + 4
    const segmentEnd = Math.min(offset + 2 + length, bytes.length)
    if (marker === 0xe1) {
      const found = parseExifOrientation(bytes, segmentStart, segmentEnd)
      if (found) orientation = found
    }
    if (isSofMarker(marker) && segmentStart + 5 <= bytes.length) {
      const height = readUint16BE(bytes, segmentStart + 1)
      const width = readUint16BE(bytes, segmentStart + 3)
      if (width > 0 && height > 0) {
        const swapped = orientation >= 5 && orientation <= 8
        return swapped
          ? { width: height, height: width, orientation }
          : { width, height, orientation }
      }
    }
    offset = segmentEnd
  }
  return null
}

function parsePng(bytes: Uint8Array): ImageDimensions | null {
  if (bytes.length < 24) return null
  const signature = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]
  for (let i = 0; i < signature.length; i += 1) {
    if (bytes[i] !== signature[i]) return null
  }
  const width = readUint32BE(bytes, 16)
  const height = readUint32BE(bytes, 20)
  if (!width || !height) return null
  return { width, height, orientation: 1 }
}

function parseWebp(bytes: Uint8Array): ImageDimensions | null {
  if (bytes.length < 25) return null
  if (ascii(bytes, 0, 4) !== 'RIFF' || ascii(bytes, 8, 4) !== 'WEBP')
    return null
  const chunk = ascii(bytes, 12, 4)
  if (chunk === 'VP8 ') {
    if (bytes.length < 30) return null
    // frame tag (3) + start code (3) + 14-bit width/height (LE)
    const width = readUint16LE(bytes, 26) & 0x3fff
    const height = readUint16LE(bytes, 28) & 0x3fff
    if (!width || !height) return null
    return { width, height, orientation: 1 }
  }
  if (chunk === 'VP8L') {
    if (bytes[20] !== 0x2f) return null
    const bits =
      (bytes[21] | (bytes[22] << 8) | (bytes[23] << 16) | (bytes[24] << 24)) >>>
      0
    const width = (bits & 0x3fff) + 1
    const height = ((bits >> 14) & 0x3fff) + 1
    if (!width || !height) return null
    return { width, height, orientation: 1 }
  }
  if (chunk === 'VP8X') {
    if (bytes.length < 30) return null
    const width = (bytes[24] | (bytes[25] << 8) | (bytes[26] << 16)) + 1
    const height = (bytes[27] | (bytes[28] << 8) | (bytes[29] << 16)) + 1
    if (!width || !height) return null
    return { width, height, orientation: 1 }
  }
  return null
}

function parseGif(bytes: Uint8Array): ImageDimensions | null {
  if (bytes.length < 10) return null
  const magic = ascii(bytes, 0, 6)
  if (magic !== 'GIF87a' && magic !== 'GIF89a') return null
  const width = readUint16LE(bytes, 6)
  const height = readUint16LE(bytes, 8)
  if (!width || !height) return null
  return { width, height, orientation: 1 }
}
