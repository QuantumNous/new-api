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
import { afterEach, describe, expect, test, vi } from 'vitest'

import { ImageError, decodeImage } from '../image-raster'

afterEach(() => {
  vi.unstubAllGlobals()
})

/** Unknown container: the header parser returns null and probes take over. */
function unknownImage() {
  return new Blob([new Uint8Array(16)], { type: 'image/avif' })
}

function stubImageDecoder(codedWidth: number, codedHeight: number) {
  const close = vi.fn()
  class FakeImageDecoder {
    tracks = {
      ready: Promise.resolve(),
      selectedTrack: { codedWidth, codedHeight },
    }
    close = close
  }
  vi.stubGlobal('ImageDecoder', FakeImageDecoder)
  return { close }
}

function stubCreateImageBitmap(
  sizes: Array<{ width: number; height: number }>
) {
  const bitmaps: Array<{ width: number; height: number; close: () => void }> =
    []
  const create = vi.fn((_blob: Blob, options?: ImageBitmapOptions) => {
    const next = sizes[Math.min(bitmaps.length, sizes.length - 1)]
    let width = next.width
    let height = next.height
    if (options?.resizeWidth) {
      height = Math.round((height * options.resizeWidth) / width)
      width = options.resizeWidth
    } else if (options?.resizeHeight) {
      width = Math.round((width * options.resizeHeight) / height)
      height = options.resizeHeight
    }
    const bitmap = { width, height, close: vi.fn() }
    bitmaps.push(bitmap)
    return Promise.resolve(bitmap as unknown as ImageBitmap)
  })
  vi.stubGlobal('createImageBitmap', create)
  return { create, bitmaps }
}

describe('decodeImage', () => {
  test('never upscales a small image from an unknown container', async () => {
    stubImageDecoder(32, 24)
    const { create, bitmaps } = stubCreateImageBitmap([
      { width: 32, height: 24 },
    ])

    const decoded = await decodeImage(unknownImage(), 2048)

    expect(create).toHaveBeenCalledTimes(1)
    const options = create.mock.calls[0][1]
    expect(options?.resizeWidth).toBeUndefined()
    expect(options?.resizeHeight).toBeUndefined()
    expect(decoded.width).toBe(32)
    expect(decoded.height).toBe(24)
    expect(bitmaps[0].close).not.toHaveBeenCalled()
  })

  test('caps a large image from an unknown container on its longest edge', async () => {
    stubImageDecoder(4000, 3000)
    const { create } = stubCreateImageBitmap([{ width: 4000, height: 3000 }])

    const decoded = await decodeImage(unknownImage(), 2048)

    expect(create).toHaveBeenCalledTimes(1)
    expect(create.mock.calls[0][1]?.resizeWidth).toBe(2048)
    expect(decoded.width).toBe(2048)
    expect(decoded.height).toBe(1536)
  })

  test('retries on the other axis when the probe guessed the orientation wrong', async () => {
    stubImageDecoder(4000, 3000)
    const { create, bitmaps } = stubCreateImageBitmap([
      { width: 2048, height: 2731 },
      { width: 1536, height: 2048 },
    ])

    const decoded = await decodeImage(unknownImage(), 2048)

    expect(create).toHaveBeenCalledTimes(2)
    expect(create.mock.calls[1][1]?.resizeHeight).toBe(2048)
    expect(bitmaps[0].close).toHaveBeenCalledTimes(1)
    expect(decoded.width).toBe(1536)
    expect(decoded.height).toBe(2048)
  })

  test('reports an unsupported browser with a typed error', async () => {
    vi.stubGlobal('createImageBitmap', undefined)

    const failure = await decodeImage(unknownImage()).catch(
      (error: unknown) => error
    )

    expect(failure).toBeInstanceOf(ImageError)
    expect((failure as ImageError).code).toBe('unsupported')
  })
})
