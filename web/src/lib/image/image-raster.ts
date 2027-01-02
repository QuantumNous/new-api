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

export type ImageErrorCode = 'unsupported' | 'canvas' | 'encode' | 'read'

/**
 * Failure with a stable, translatable code. Callers map `code` to a localized
 * message instead of showing the English `message` to users.
 */
export class ImageError extends Error {
  readonly code: ImageErrorCode

  constructor(code: ImageErrorCode, message: string) {
    super(message)
    this.name = 'ImageError'
    this.code = code
  }
}

export function isImageError(error: unknown): error is ImageError {
  return error instanceof ImageError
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
        else reject(new ImageError('encode', 'Failed to encode image'))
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
      reject(
        new ImageError('read', reader.error?.message || 'Failed to read image')
      )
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
    throw new ImageError('unsupported', 'This browser cannot decode images')
  }
  const dimensions = await readImageDimensions(blob)
  // Unknown container (AVIF/HEIC/...): read the natural size without
  // rasterizing anything, so small images are never upscaled to `maxEdge`.
  const natural = dimensions ?? (await probeNaturalSize(blob))
  const options: ImageBitmapOptions = {
    imageOrientation: 'from-image',
    resizeQuality: 'high',
  }
  const capped =
    natural !== null && Math.max(natural.width, natural.height) > maxEdge
  if (capped) {
    if (natural.width >= natural.height) options.resizeWidth = maxEdge
    else options.resizeHeight = maxEdge
  }

  let bitmap = await createImageBitmap(blob, options)
  if (capped && Math.max(bitmap.width, bitmap.height) > maxEdge) {
    // The probe cannot always tell which axis is displayed longest (EXIF or
    // container rotation in an unknown format), so retry on the actual axis.
    const width = bitmap.width
    const height = bitmap.height
    bitmap.close()
    const retry: ImageBitmapOptions = {
      imageOrientation: 'from-image',
      resizeQuality: 'high',
    }
    if (width >= height) retry.resizeWidth = maxEdge
    else retry.resizeHeight = maxEdge
    bitmap = await createImageBitmap(blob, retry)
  }

  return {
    bitmap,
    width: bitmap.width,
    height: bitmap.height,
    close: () => bitmap.close(),
  }
}

type NaturalSize = { width: number; height: number }

type ImageDecoderTrack = {
  codedWidth: number
  codedHeight: number
}

type ImageDecoderLike = {
  tracks: {
    ready: Promise<void>
    selectedTrack: ImageDecoderTrack | null
  }
  close: () => void
}

type ImageDecoderCtor = new (init: {
  data: ArrayBuffer
  type: string
}) => ImageDecoderLike

/**
 * Natural pixel size of a blob the header parser does not understand.
 *
 * WebCodecs `ImageDecoder` reports the coded size without rasterizing pixels;
 * a detached `<img>` reports the intrinsic (orientation-aware) size. Neither
 * allocates a scaled bitmap, so nothing is upscaled. Returns `null` when no
 * probe is available.
 */
async function probeNaturalSize(blob: Blob): Promise<NaturalSize | null> {
  return (await probeWithImageDecoder(blob)) ?? (await probeWithImage(blob))
}

async function probeWithImageDecoder(blob: Blob): Promise<NaturalSize | null> {
  const ctor = (
    globalThis as typeof globalThis & { ImageDecoder?: ImageDecoderCtor }
  ).ImageDecoder
  if (typeof ctor !== 'function') return null
  try {
    const decoder = new ctor({
      data: await blob.arrayBuffer(),
      type: blob.type,
    }) as unknown as ImageDecoderLike
    try {
      await decoder.tracks.ready
      const track = decoder.tracks.selectedTrack
      if (track && track.codedWidth > 0 && track.codedHeight > 0) {
        return { width: track.codedWidth, height: track.codedHeight }
      }
      return null
    } finally {
      decoder.close()
    }
  } catch {
    return null
  }
}

function probeWithImage(blob: Blob): Promise<NaturalSize | null> {
  if (
    typeof Image === 'undefined' ||
    typeof URL === 'undefined' ||
    typeof URL.createObjectURL !== 'function'
  ) {
    return Promise.resolve(null)
  }
  return new Promise<NaturalSize | null>((resolve) => {
    const url = URL.createObjectURL(blob)
    const image = new Image()
    const finish = (size: NaturalSize | null) => {
      image.onload = null
      image.onerror = null
      URL.revokeObjectURL(url)
      resolve(size)
    }
    image.onload = () => {
      const width = image.naturalWidth
      const height = image.naturalHeight
      finish(width > 0 && height > 0 ? { width, height } : null)
    }
    image.onerror = () => finish(null)
    image.src = url
  })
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
    throw new ImageError('canvas', '2D canvas is not available')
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
