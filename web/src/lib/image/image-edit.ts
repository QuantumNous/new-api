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
 * Non-destructive image edit model.
 *
 * An edit is a tiny descriptor (rotation + flips + a normalized crop rect in
 * display space). Nothing here touches pixels: the preview redraws from the
 * decoded bitmap and the output is rasterized once, on demand.
 */

export type ImageRotation = 0 | 90 | 180 | 270

/** Normalized crop rectangle in display space (after rotation and flips). */
export type ImageCrop = {
  x: number
  y: number
  w: number
  h: number
}

export type ImageEdit = {
  rotation: ImageRotation
  flipH: boolean
  flipV: boolean
  crop: ImageCrop
}

export type CropHandle = 'n' | 's' | 'e' | 'w' | 'ne' | 'nw' | 'se' | 'sw'

/** Smallest crop side, as a fraction of the display size. */
export const MIN_CROP_SIZE = 0.05

export const FULL_CROP: ImageCrop = { x: 0, y: 0, w: 1, h: 1 }

export const IDENTITY_EDIT: ImageEdit = {
  rotation: 0,
  flipH: false,
  flipV: false,
  crop: FULL_CROP,
}

const NON_EDITABLE_IMAGE_TYPES = new Set([
  'image/gif',
  'image/apng',
  'image/svg+xml',
])

/** Animated or vector formats would be flattened by a canvas round-trip. */
export function isEditableImageType(mediaType?: string | null): boolean {
  if (!mediaType) return true
  const type = mediaType.toLowerCase()
  if (!type.startsWith('image/')) return false
  return !NON_EDITABLE_IMAGE_TYPES.has(type)
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value))
}

function finite(value: number, fallback: number): number {
  return Number.isFinite(value) ? value : fallback
}

export function clampCrop(crop: ImageCrop, minSize = MIN_CROP_SIZE): ImageCrop {
  const min = clamp(minSize, 0, 1)
  const w = clamp(finite(crop.w, 1), min, 1)
  const h = clamp(finite(crop.h, 1), min, 1)
  const x = clamp(finite(crop.x, 0), 0, 1 - w)
  const y = clamp(finite(crop.y, 0), 0, 1 - h)
  return { x, y, w, h }
}

/**
 * Clamp a crop into the frame without forcing the minimum size. A locked
 * ratio may legitimately need a side below `MIN_CROP_SIZE` (for example a 1:1
 * crop on a 4000 x 100 panorama), so geometry that consumes an existing crop
 * must not enlarge it.
 */
function frameCrop(crop: ImageCrop): ImageCrop {
  const w = clamp(finite(crop.w, 1), 0, 1)
  const h = clamp(finite(crop.h, 1), 0, 1)
  const x = clamp(finite(crop.x, 0), 0, 1 - w)
  const y = clamp(finite(crop.y, 0), 0, 1 - h)
  return { x, y, w, h }
}

/** Re-express a crop rect after the display space rotates clockwise. */
export function rotateCrop(crop: ImageCrop, delta: 90 | 180 | 270): ImageCrop {
  const c = frameCrop(crop)
  if (delta === 90) {
    return frameCrop({ x: 1 - (c.y + c.h), y: c.x, w: c.h, h: c.w })
  }
  if (delta === 180) {
    return frameCrop({
      x: 1 - (c.x + c.w),
      y: 1 - (c.y + c.h),
      w: c.w,
      h: c.h,
    })
  }
  return frameCrop({ x: c.y, y: 1 - (c.x + c.w), w: c.h, h: c.w })
}

/** Mirror the crop rect so the same content stays selected after a flip. */
export function mirrorCrop(crop: ImageCrop, axis: 'h' | 'v'): ImageCrop {
  const c = frameCrop(crop)
  if (axis === 'h') {
    return { x: 1 - (c.x + c.w), y: c.y, w: c.w, h: c.h }
  }
  return { x: c.x, y: 1 - (c.y + c.h), w: c.w, h: c.h }
}

export function rotateEdit(edit: ImageEdit, delta: 90 | 180 | 270): ImageEdit {
  const rotation = (((edit.rotation + delta) % 360) + 360) % 360
  // Flips live in display space: a quarter turn swaps the horizontal and
  // vertical axes, so the flags swap with it. A half turn keeps both.
  const quarterTurn = delta === 90 || delta === 270
  return {
    ...edit,
    rotation: rotation as ImageRotation,
    flipH: quarterTurn ? edit.flipV : edit.flipH,
    flipV: quarterTurn ? edit.flipH : edit.flipV,
    crop: rotateCrop(edit.crop, delta),
  }
}

export function flipEdit(edit: ImageEdit, axis: 'h' | 'v'): ImageEdit {
  return {
    ...edit,
    flipH: axis === 'h' ? !edit.flipH : edit.flipH,
    flipV: axis === 'v' ? !edit.flipV : edit.flipV,
    crop: mirrorCrop(edit.crop, axis),
  }
}

/** Size of the image after rotation (before cropping). */
export function getDisplaySize(
  width: number,
  height: number,
  rotation: ImageRotation
): { width: number; height: number } {
  return rotation === 90 || rotation === 270
    ? { width: height, height: width }
    : { width, height }
}

/** Output pixel size for the current crop, optionally capped by `maxEdge`. */
export function getOutputSize(
  sourceWidth: number,
  sourceHeight: number,
  edit: ImageEdit,
  maxEdge?: number
): { width: number; height: number } {
  const display = getDisplaySize(sourceWidth, sourceHeight, edit.rotation)
  const crop = frameCrop(edit.crop)
  const rawWidth = Math.max(1, crop.w * display.width)
  const rawHeight = Math.max(1, crop.h * display.height)
  const limit = maxEdge && maxEdge > 0 ? maxEdge : Number.POSITIVE_INFINITY
  const scale = Math.min(1, limit / Math.max(rawWidth, rawHeight))
  return {
    width: Math.max(1, Math.round(rawWidth * scale)),
    height: Math.max(1, Math.round(rawHeight * scale)),
  }
}

/**
 * Ordered canvas transform operations.
 *
 * Ops are applied to the 2D context in order; canvas composes them so the last
 * op is applied to the source point first. The resulting mapping is
 * `crop+scale(flip(rotate(source)))`, matching the display-space crop model.
 */
export type DrawOp =
  | { kind: 'scale'; x: number; y: number }
  | { kind: 'translate'; x: number; y: number }
  | { kind: 'rotate'; radians: number }

export type DrawPlan = {
  sourceWidth: number
  sourceHeight: number
  displayWidth: number
  displayHeight: number
  outputWidth: number
  outputHeight: number
  ops: DrawOp[]
}

export function buildDrawPlan(
  sourceWidth: number,
  sourceHeight: number,
  edit: ImageEdit,
  maxEdge?: number
): DrawPlan {
  const display = getDisplaySize(sourceWidth, sourceHeight, edit.rotation)
  const crop = frameCrop(edit.crop)
  const output = getOutputSize(sourceWidth, sourceHeight, edit, maxEdge)
  const cropPxWidth = Math.max(1e-6, crop.w * display.width)
  const cropPxHeight = Math.max(1e-6, crop.h * display.height)

  const ops: DrawOp[] = [
    {
      kind: 'scale',
      x: output.width / cropPxWidth,
      y: output.height / cropPxHeight,
    },
    {
      kind: 'translate',
      x: -crop.x * display.width,
      y: -crop.y * display.height,
    },
  ]

  if (edit.flipH) {
    ops.push(
      { kind: 'translate', x: display.width, y: 0 },
      { kind: 'scale', x: -1, y: 1 }
    )
  }
  if (edit.flipV) {
    ops.push(
      { kind: 'translate', x: 0, y: display.height },
      { kind: 'scale', x: 1, y: -1 }
    )
  }

  if (edit.rotation === 90) {
    ops.push(
      { kind: 'translate', x: sourceHeight, y: 0 },
      { kind: 'rotate', radians: Math.PI / 2 }
    )
  } else if (edit.rotation === 180) {
    ops.push(
      { kind: 'translate', x: sourceWidth, y: sourceHeight },
      { kind: 'rotate', radians: Math.PI }
    )
  } else if (edit.rotation === 270) {
    ops.push(
      { kind: 'translate', x: 0, y: sourceWidth },
      { kind: 'rotate', radians: -Math.PI / 2 }
    )
  }

  return {
    sourceWidth,
    sourceHeight,
    displayWidth: display.width,
    displayHeight: display.height,
    outputWidth: output.width,
    outputHeight: output.height,
    ops,
  }
}

/** Minimal 2D-context surface so the plan stays testable without a canvas. */
export type TransformTarget = {
  scale(x: number, y: number): void
  translate(x: number, y: number): void
  rotate(angle: number): void
}

export function applyDrawPlan(target: TransformTarget, plan: DrawPlan): void {
  for (const op of plan.ops) {
    if (op.kind === 'scale') {
      target.scale(op.x, op.y)
    } else if (op.kind === 'translate') {
      target.translate(op.x, op.y)
    } else {
      target.rotate(op.radians)
    }
  }
}

export function isIdentityEdit(edit: ImageEdit): boolean {
  const crop = frameCrop(edit.crop)
  return (
    edit.rotation === 0 &&
    !edit.flipH &&
    !edit.flipV &&
    crop.x === 0 &&
    crop.y === 0 &&
    crop.w === 1 &&
    crop.h === 1
  )
}

/**
 * Resize a crop rect by dragging `handle`, optionally locking the pixel aspect
 * ratio. Deltas and the result are normalized to the display space.
 */
export function resizeCrop(
  start: ImageCrop,
  handle: CropHandle,
  deltaX: number,
  deltaY: number,
  aspectRatio: number | null,
  displayWidth: number,
  displayHeight: number
): ImageCrop {
  const base = clampCrop(start)
  let left = base.x
  let top = base.y
  let right = base.x + base.w
  let bottom = base.y + base.h

  const movesLeft = handle.includes('w')
  const movesRight = handle.includes('e')
  const movesTop = handle.includes('n')
  const movesBottom = handle.includes('s')

  if (movesLeft) left = clamp(left + deltaX, 0, right - MIN_CROP_SIZE)
  if (movesRight) right = clamp(right + deltaX, left + MIN_CROP_SIZE, 1)
  if (movesTop) top = clamp(top + deltaY, 0, bottom - MIN_CROP_SIZE)
  if (movesBottom) bottom = clamp(bottom + deltaY, top + MIN_CROP_SIZE, 1)

  let width = right - left
  let height = bottom - top

  const locked =
    aspectRatio != null &&
    aspectRatio > 0 &&
    displayWidth > 0 &&
    displayHeight > 0
  if (!locked) {
    return clampCrop({ x: left, y: top, w: width, h: height })
  }

  // Normalized width/height ratio that yields the requested pixel aspect.
  const ratio = (aspectRatio * displayHeight) / displayWidth
  const horizontal = movesLeft || movesRight
  const vertical = movesTop || movesBottom

  if (horizontal && vertical) {
    if (Math.abs(deltaX) >= Math.abs(deltaY)) {
      height = width / ratio
    } else {
      width = height * ratio
    }
  } else if (horizontal) {
    height = width / ratio
  } else {
    width = height * ratio
  }

  // Enforce the minimum size on both axes without changing the locked ratio.
  // When the ratio cannot satisfy the minimum inside the frame, relax it.
  if (width < MIN_CROP_SIZE || height < MIN_CROP_SIZE) {
    const grow = Math.max(MIN_CROP_SIZE / width, MIN_CROP_SIZE / height)
    width *= grow
    height *= grow
  }
  if (width > 1 || height > 1) {
    const shrink = Math.min(1 / width, 1 / height)
    width *= shrink
    height *= shrink
  }

  if (movesLeft) left = right - width
  if (movesTop) top = bottom - height

  return {
    x: clamp(left, 0, 1 - width),
    y: clamp(top, 0, 1 - height),
    w: width,
    h: height,
  }
}

/** Fit the current crop to `aspect` (pixel ratio), keeping its center. */
export function fitCropToAspect(
  crop: ImageCrop,
  aspect: number,
  displayWidth: number,
  displayHeight: number
): ImageCrop {
  const base = clampCrop(crop)
  if (
    !Number.isFinite(aspect) ||
    aspect <= 0 ||
    displayWidth <= 0 ||
    displayHeight <= 0
  ) {
    return base
  }
  const pxWidth = base.w * displayWidth
  const pxHeight = base.h * displayHeight
  const current = pxWidth / pxHeight
  let nextWidth = base.w
  let nextHeight = base.h
  if (current > aspect) {
    nextWidth = (pxHeight * aspect) / displayWidth
  } else {
    nextHeight = pxWidth / aspect / displayHeight
  }
  // Enforce the minimum size on both axes while keeping the ratio; relax the
  // minimum when the ratio cannot fit inside the frame.
  if (nextWidth < MIN_CROP_SIZE || nextHeight < MIN_CROP_SIZE) {
    const grow = Math.max(MIN_CROP_SIZE / nextWidth, MIN_CROP_SIZE / nextHeight)
    nextWidth *= grow
    nextHeight *= grow
  }
  if (nextWidth > 1 || nextHeight > 1) {
    const shrink = Math.min(1 / nextWidth, 1 / nextHeight)
    nextWidth *= shrink
    nextHeight *= shrink
  }
  const centerX = base.x + base.w / 2
  const centerY = base.y + base.h / 2
  return {
    x: clamp(centerX - nextWidth / 2, 0, 1 - nextWidth),
    y: clamp(centerY - nextHeight / 2, 0, 1 - nextHeight),
    w: nextWidth,
    h: nextHeight,
  }
}

export type AspectPresetId =
  | 'free'
  | 'original'
  | '1:1'
  | '4:3'
  | '3:4'
  | '16:9'
  | '9:16'

export const ASPECT_PRESETS: { id: AspectPresetId; ratio: number | null }[] = [
  { id: 'free', ratio: null },
  { id: 'original', ratio: null },
  { id: '1:1', ratio: 1 },
  { id: '4:3', ratio: 4 / 3 },
  { id: '3:4', ratio: 3 / 4 },
  { id: '16:9', ratio: 16 / 9 },
  { id: '9:16', ratio: 9 / 16 },
]

/** Resolve a preset to a pixel aspect ratio (null = unconstrained). */
export function resolveAspect(
  preset: AspectPresetId,
  displayWidth: number,
  displayHeight: number
): number | null {
  if (preset === 'free') return null
  if (preset === 'original') {
    if (displayWidth <= 0 || displayHeight <= 0) return null
    return displayWidth / displayHeight
  }
  const found = ASPECT_PRESETS.find((item) => item.id === preset)
  return found?.ratio ?? null
}
