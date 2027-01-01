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
 * Browser image rasterization with bounded memory.
 *
 * Every entry point decodes into a capped `ImageBitmap` (never the natural
 * 12MP+ size), draws once into an output-sized canvas and releases both the
 * bitmap and the canvas backing store before resolving.
 */

import { readImageDimensions } from './image-dimensions'
import {
  IDENTITY_EDIT,
  applyDrawPlan,
  buildDrawPlan,
  type ImageEdit,
} from './image-edit'

/** Longest edge of the decoded working bitmap used by the editor. */
export const MAX_EDIT_EDGE = 2048
/** Longest edge of a rendered output. */
export const MAX_OUTPUT_EDGE = 2048
/** Longest edge of the inline preview thumbnail. */
export const THUMBNAIL_EDGE = 384

export type DecodedImage = {
  bitmap: ImageBitmap
  /** Width of the working bitmap (already capped, EXIF orientation applied). */
  width: number
  height: number
  close: () => void
}

export type RenderedImage = {
  blob: Blob
  width: number
  height: number
}

type AnyCanvas = OffscreenCanvas | HTMLCanvasElement
type AnyContext2D = OffscreenCanvasRenderingContext2D | CanvasRenderingContext2D

function supportsOffscreenCanvas(): boolean {
  return typeof OffscreenCanvas !== 'undefined'
}

function createCanvas(width: number, height: number): AnyCanvas {
  if (supportsOffscreenCanvas()) {
    return new OffscreenCanvas(width, height)
  }
  const canvas = document.createElement('canvas')
  canvas.width = width
  canvas.height = height
  return canvas
}

function getContext2D(canvas: AnyCanvas): AnyContext2D | null {
  return canvas.getContext('2d') as AnyContext2D | null
}

function canvasToBlob(
  canvas: AnyCanvas,
  type: string,
  quality?: number
): Promise<Blob> {
  if ('convertToBlob' in canvas) {
    return canvas.convertToBlob({ type, quality })
  }
  return new Promise<Blob>((resolve, reject) => {
    canvas.toBlob(
      (blob) => {
        if (blob) resolve(blob)
        else reject(new Error('Failed to encode image'))
      },
      type,
      quality
    )
  })
}

function releaseCanvas(canvas: AnyCanvas): void {
  canvas.width = 0
  canvas.height = 0
}

function blobToDataUrl(blob: Blob): Promise<string> {
  return new Promise<string>((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result))
    reader.onerror = () =>
      reject(reader.error ?? new Error('Failed to read image'))
    reader.readAsDataURL(blob)
  })
}

/**
 * Decode a blob into an `ImageBitmap` whose longest edge is at most `maxEdge`.
 * Images that are already smaller are decoded untouched (no upscaling).
 */
export async function decodeImage(
  blob: Blob,
  maxEdge = MAX_EDIT_EDGE
): Promise<DecodedImage> {
  if (typeof createImageBitmap !== 'function') {
    throw new Error('This browser cannot decode images')
  }
  const dimensions = await readImageDimensions(blob)
  const options: ImageBitmapOptions = {
    imageOrientation: 'from-image',
    resizeQuality: 'high',
  }

  let targetWidth: number | undefined
  let targetHeight: number | undefined
  if (dimensions) {
    if (Math.max(dimensions.width, dimensions.height) > maxEdge) {
      if (dimensions.width >= dimensions.height) targetWidth = maxEdge
      else targetHeight = maxEdge
    }
  } else {
    // Unknown container (AVIF/HEIC/...): probe the aspect ratio cheaply.
    const aspect = await probeAspect(blob)
    if (aspect) {
      if (aspect.width >= aspect.height) targetWidth = maxEdge
      else targetHeight = maxEdge
    }
  }
  if (targetWidth !== undefined) options.resizeWidth = targetWidth
  if (targetHeight !== undefined) options.resizeHeight = targetHeight

  const bitmap = await createImageBitmap(blob, options)
  return {
    bitmap,
    width: bitmap.width,
    height: bitmap.height,
    close: () => bitmap.close(),
  }
}

async function probeAspect(
  blob: Blob
): Promise<{ width: number; height: number } | null> {
  try {
    const probe = await createImageBitmap(blob, {
      imageOrientation: 'from-image',
      resizeWidth: 64,
      resizeQuality: 'low',
    })
    const aspect = { width: probe.width, height: probe.height }
    probe.close()
    return aspect
  } catch {
    return null
  }
}

export type RenderOptions = {
  maxEdge?: number
  mimeType?: string
  quality?: number
}

/**
 * Rasterize `source` with `edit` applied. The canvas is sized to the cropped
 * output (never the source), and both the canvas backing store and the plan
 * are released before resolving.
 */
export async function renderEditedImage(
  source: DecodedImage,
  edit: ImageEdit,
  options: RenderOptions = {}
): Promise<RenderedImage> {
  const maxEdge = options.maxEdge ?? MAX_OUTPUT_EDGE
  const plan = buildDrawPlan(source.width, source.height, edit, maxEdge)
  const canvas = createCanvas(plan.outputWidth, plan.outputHeight)
  const context = getContext2D(canvas)
  if (!context) {
    releaseCanvas(canvas)
    throw new Error('2D canvas is not available')
  }

  context.save()
  applyDrawPlan(context, plan)
  context.drawImage(source.bitmap, 0, 0, source.width, source.height)
  context.restore()

  const mimeType = options.mimeType ?? 'image/png'
  const blob = await canvasToBlob(canvas, mimeType, options.quality)
  releaseCanvas(canvas)
  return { blob, width: plan.outputWidth, height: plan.outputHeight }
}

/** Pick the output MIME type, preserving alpha and lossless sources. */
export function pickOutputMime(sourceType?: string | null): string {
  const type = (sourceType ?? '').toLowerCase()
  if (type === 'image/png' || type === 'image/webp') return type
  if (
    type === 'image/gif' ||
    type === 'image/apng' ||
    type === 'image/svg+xml'
  ) {
    return 'image/png'
  }
  return 'image/jpeg'
}

/** Encoder quality for the given MIME type (PNG is lossless). */
export function pickOutputQuality(mimeType: string): number | undefined {
  if (mimeType === 'image/png') return undefined
  return mimeType === 'image/webp' ? 0.9 : 0.92
}

/**
 * Render a small inline preview (data URL) for the given blob.
 *
 * Returns `null` when the image cannot be decoded — callers fall back to a
 * placeholder instead of the full-size image, which is the whole point.
 */
export async function createThumbnailDataUrl(
  blob: Blob,
  edge = THUMBNAIL_EDGE
): Promise<string | null> {
  try {
    const source = await decodeImage(blob, edge)
    try {
      const plan = buildDrawPlan(
        source.width,
        source.height,
        IDENTITY_EDIT,
        edge
      )
      const canvas = createCanvas(plan.outputWidth, plan.outputHeight)
      const context = getContext2D(canvas)
      if (!context) {
        releaseCanvas(canvas)
        return null
      }
      context.drawImage(
        source.bitmap,
        0,
        0,
        plan.outputWidth,
        plan.outputHeight
      )
      const out = await canvasToBlob(canvas, 'image/webp', 0.8)
      releaseCanvas(canvas)
      return await blobToDataUrl(out)
    } finally {
      source.close()
    }
  } catch {
    return null
  }
}
