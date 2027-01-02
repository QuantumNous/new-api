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
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, test, vi } from 'vitest'

import { ImageEditorDialog } from '../image-editor-dialog'

afterEach(() => {
  vi.unstubAllGlobals()
})

/** PNG header only: `readImageDimensions` reports the size without decoding. */
function pngFile(width: number, height: number, name = 'photo.png') {
  const bytes = new Uint8Array(24)
  bytes.set([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a], 0)
  bytes.set([0x00, 0x00, 0x00, 0x0d], 8)
  bytes.set([0x49, 0x48, 0x44, 0x52], 12)
  const view = new DataView(bytes.buffer)
  view.setUint32(16, width)
  view.setUint32(20, height)
  return new File([bytes], name, { type: 'image/png' })
}

type FakeBitmap = { width: number; height: number; close: () => void }

function stubImageBitmap(width = 400, height = 200) {
  const bitmaps: FakeBitmap[] = []
  const create = vi.fn((_blob: Blob, options?: ImageBitmapOptions) => {
    let outWidth = width
    let outHeight = height
    if (options?.resizeWidth) {
      outHeight = Math.round((height * options.resizeWidth) / width)
      outWidth = options.resizeWidth
    } else if (options?.resizeHeight) {
      outWidth = Math.round((width * options.resizeHeight) / height)
      outHeight = options.resizeHeight
    }
    const bitmap: FakeBitmap = {
      width: outWidth,
      height: outHeight,
      close: vi.fn(),
    }
    bitmaps.push(bitmap)
    return Promise.resolve(bitmap as unknown as ImageBitmap)
  })
  vi.stubGlobal('createImageBitmap', create)
  return { create, bitmaps }
}

/** jsdom has no 2D context; record the draw calls and fake an encoder. */
function stubCanvas(blobBytes = 8) {
  const proto = HTMLCanvasElement.prototype
  const originalGetContext = Object.getOwnPropertyDescriptor(
    proto,
    'getContext'
  )
  const originalToBlob = Object.getOwnPropertyDescriptor(proto, 'toBlob')
  const context = {
    save: vi.fn(),
    restore: vi.fn(),
    scale: vi.fn(),
    translate: vi.fn(),
    rotate: vi.fn(),
    drawImage: vi.fn(),
  }
  Object.defineProperty(proto, 'getContext', {
    configurable: true,
    writable: true,
    value: () => context,
  })
  Object.defineProperty(proto, 'toBlob', {
    configurable: true,
    writable: true,
    value: (callback: BlobCallback, type?: string) => {
      callback(
        new Blob([new Uint8Array(blobBytes)], { type: type ?? 'image/png' })
      )
    },
  })
  return {
    context,
    restore: () => {
      if (originalGetContext) {
        Object.defineProperty(proto, 'getContext', originalGetContext)
      } else {
        delete (proto as { getContext?: unknown }).getContext
      }
      if (originalToBlob) {
        Object.defineProperty(proto, 'toBlob', originalToBlob)
      } else {
        delete (proto as { toBlob?: unknown }).toBlob
      }
    },
  }
}

function stubPointerCapture() {
  const proto = HTMLElement.prototype as unknown as Record<string, unknown>
  const names = [
    'setPointerCapture',
    'hasPointerCapture',
    'releasePointerCapture',
  ] as const
  const originals = names.map((name) =>
    Object.getOwnPropertyDescriptor(proto, name)
  )
  Object.defineProperty(proto, 'setPointerCapture', {
    configurable: true,
    value: () => undefined,
  })
  Object.defineProperty(proto, 'hasPointerCapture', {
    configurable: true,
    value: () => false,
  })
  Object.defineProperty(proto, 'releasePointerCapture', {
    configurable: true,
    value: () => undefined,
  })
  return () => {
    names.forEach((name, index) => {
      const descriptor = originals[index]
      if (descriptor) Object.defineProperty(proto, name, descriptor)
      else delete proto[name]
    })
  }
}

function cropBox(): HTMLElement {
  return document.querySelector('[data-crop="true"]') as HTMLElement
}

function percent(value: string): number {
  return Number.parseFloat(value)
}

function drag(
  overlay: HTMLElement,
  handle: string,
  to: { x: number; y: number }
) {
  const target = overlay.querySelector(
    `[data-handle="${handle}"]`
  ) as HTMLElement
  fireEvent.pointerDown(target, { pointerId: 1, clientX: 0, clientY: 0 })
  fireEvent.pointerMove(overlay, { pointerId: 1, clientX: to.x, clientY: to.y })
  fireEvent.pointerUp(overlay, { pointerId: 1 })
}

describe('ImageEditorDialog', () => {
  test('moves and resizes the crop with the keyboard and resets it', async () => {
    const canvas = stubCanvas()
    stubImageBitmap(400, 200)
    const restorePointer = stubPointerCapture()
    try {
      render(
        <ImageEditorDialog
          file={pngFile(400, 200)}
          onApply={vi.fn()}
          onOpenChange={vi.fn()}
          open
        />
      )
      const overlay = await screen.findByRole('application')

      // Pull both corners in so the crop has room to move and grow.
      drag(overlay, 'nw', { x: 0.2, y: 0.2 })
      drag(overlay, 'se', { x: -0.1, y: -0.1 })
      expect(percent(cropBox().style.left)).toBeCloseTo(20, 3)
      expect(percent(cropBox().style.width)).toBeCloseTo(70, 3)

      fireEvent.keyDown(overlay, { key: 'ArrowLeft' })
      expect(percent(cropBox().style.left)).toBeCloseTo(19, 3)

      fireEvent.keyDown(overlay, { key: 'ArrowRight', shiftKey: true })
      expect(percent(cropBox().style.left)).toBeCloseTo(24, 3)

      // Alt resizes from a fixed edge per axis: east for horizontal keys,
      // south for vertical keys, so the arrow direction decides grow/shrink.
      fireEvent.keyDown(overlay, { key: 'ArrowRight', altKey: true })
      expect(percent(cropBox().style.width)).toBeCloseTo(71, 3)

      fireEvent.keyDown(overlay, { key: 'ArrowUp', altKey: true })
      expect(percent(cropBox().style.top)).toBeCloseTo(20, 3)
      expect(percent(cropBox().style.height)).toBeCloseTo(69, 3)

      fireEvent.keyDown(overlay, { key: 'ArrowDown', altKey: true })
      expect(percent(cropBox().style.height)).toBeCloseTo(70, 3)

      fireEvent.click(screen.getByRole('button', { name: 'Reset' }))
      expect(percent(cropBox().style.left)).toBeCloseTo(0, 3)
      expect(percent(cropBox().style.width)).toBeCloseTo(100, 3)
      expect(canvas.context.drawImage).toHaveBeenCalled()
    } finally {
      restorePointer()
      canvas.restore()
    }
  })

  test('shrinks a full crop with Alt+Arrow from the fixed resize edge', async () => {
    const canvas = stubCanvas()
    stubImageBitmap(400, 200)
    try {
      render(
        <ImageEditorDialog
          file={pngFile(400, 200)}
          onApply={vi.fn()}
          onOpenChange={vi.fn()}
          open
        />
      )
      const overlay = await screen.findByRole('application')
      expect(percent(cropBox().style.width)).toBeCloseTo(100, 3)
      expect(percent(cropBox().style.height)).toBeCloseTo(100, 3)

      fireEvent.keyDown(overlay, { key: 'ArrowLeft', altKey: true })
      expect(percent(cropBox().style.width)).toBeCloseTo(99, 3)

      fireEvent.keyDown(overlay, { key: 'ArrowUp', altKey: true })
      expect(percent(cropBox().style.height)).toBeCloseTo(99, 3)

      fireEvent.keyDown(overlay, { key: 'ArrowRight', altKey: true })
      expect(percent(cropBox().style.width)).toBeCloseTo(100, 3)
    } finally {
      canvas.restore()
    }
  })

  test('applies the edited image as a new file and closes', async () => {
    const canvas = stubCanvas(8)
    const { create } = stubImageBitmap(400, 200)
    const onApply = vi.fn()
    const onOpenChange = vi.fn()
    try {
      render(
        <ImageEditorDialog
          file={pngFile(400, 200)}
          onApply={onApply}
          onOpenChange={onOpenChange}
          open
        />
      )
      const apply = await screen.findByRole('button', { name: 'Apply' })
      await waitFor(() => expect(apply).toBeEnabled())
      fireEvent.click(apply)

      await waitFor(() => expect(onApply).toHaveBeenCalledTimes(1))
      const next = onApply.mock.calls[0][0] as File
      expect(next.name).toBe('photo.png')
      expect(next.type).toBe('image/png')
      expect(create).toHaveBeenCalled()
      expect(onOpenChange).toHaveBeenCalledWith(false)
    } finally {
      canvas.restore()
    }
  })

  test('reports when the edited image cannot fit the size limit', async () => {
    const canvas = stubCanvas(64)
    stubImageBitmap(400, 200)
    const onApply = vi.fn()
    const onError = vi.fn()
    try {
      render(
        <ImageEditorDialog
          file={pngFile(400, 200)}
          maxOutputBytes={1}
          onApply={onApply}
          onError={onError}
          onOpenChange={vi.fn()}
          open
        />
      )
      const apply = await screen.findByRole('button', { name: 'Apply' })
      await waitFor(() => expect(apply).toBeEnabled())
      fireEvent.click(apply)

      await waitFor(() =>
        expect(onError).toHaveBeenCalledWith(
          'The edited image is still larger than the size limit.'
        )
      )
      expect(onApply).not.toHaveBeenCalled()
      await waitFor(() =>
        expect(screen.getByRole('button', { name: 'Apply' })).toBeEnabled()
      )
    } finally {
      canvas.restore()
    }
  })

  test('closes the bitmap when the dialog unmounts before decoding finishes', async () => {
    const canvas = stubCanvas()
    const close = vi.fn()
    let resolveBitmap: ((bitmap: ImageBitmap) => void) | null = null
    vi.stubGlobal(
      'createImageBitmap',
      vi.fn(
        () =>
          new Promise<ImageBitmap>((resolve) => {
            resolveBitmap = resolve
          })
      )
    )
    try {
      const { unmount } = render(
        <ImageEditorDialog
          file={pngFile(400, 200)}
          onApply={vi.fn()}
          onOpenChange={vi.fn()}
          open
        />
      )
      await waitFor(() => expect(resolveBitmap).not.toBeNull())
      unmount()
      resolveBitmap!({
        width: 400,
        height: 200,
        close,
      } as unknown as ImageBitmap)
      await waitFor(() => expect(close).toHaveBeenCalledTimes(1))
    } finally {
      canvas.restore()
    }
  })

  test('shows the translated message when the browser cannot decode images', async () => {
    const canvas = stubCanvas()
    vi.stubGlobal('createImageBitmap', undefined)
    try {
      render(
        <ImageEditorDialog
          file={pngFile(400, 200)}
          onApply={vi.fn()}
          onOpenChange={vi.fn()}
          open
        />
      )
      expect(
        await screen.findByText('This browser cannot decode images')
      ).toBeInTheDocument()
    } finally {
      canvas.restore()
    }
  })
})
