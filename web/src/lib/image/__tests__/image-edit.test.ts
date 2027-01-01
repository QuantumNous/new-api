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
  FULL_CROP,
  IDENTITY_EDIT,
  applyDrawPlan,
  buildDrawPlan,
  clampCrop,
  fitCropToAspect,
  flipEdit,
  getDisplaySize,
  getOutputSize,
  isEditableImageType,
  isIdentityEdit,
  resizeCrop,
  resolveAspect,
  rotateCrop,
  rotateEdit,
  type DrawPlan,
  type ImageEdit,
} from '../image-edit'

type Point = { x: number; y: number }

/**
 * Apply a draw plan to a source-space point using the same composition the
 * canvas performs: ops in order, last op applied first to the point.
 */
function mapPoint(plan: DrawPlan, point: Point): Point {
  let { x, y } = point
  for (let i = plan.ops.length - 1; i >= 0; i -= 1) {
    const op = plan.ops[i]
    if (op.kind === 'scale') {
      x *= op.x
      y *= op.y
    } else if (op.kind === 'translate') {
      x += op.x
      y += op.y
    } else {
      const cos = Math.cos(op.radians)
      const sin = Math.sin(op.radians)
      const nextX = x * cos - y * sin
      const nextY = x * sin + y * cos
      x = nextX
      y = nextY
    }
  }
  return { x, y }
}

function expectPoint(actual: Point, expected: Point) {
  expect(actual.x).toBeCloseTo(expected.x, 6)
  expect(actual.y).toBeCloseTo(expected.y, 6)
}

describe('clampCrop', () => {
  test('keeps a valid rect untouched', () => {
    expect(clampCrop({ x: 0.1, y: 0.2, w: 0.5, h: 0.4 })).toEqual({
      x: 0.1,
      y: 0.2,
      w: 0.5,
      h: 0.4,
    })
  })

  test('enforces the minimum size and stays inside the image', () => {
    const crop = clampCrop({ x: 0.99, y: 0.99, w: 0.001, h: 0.001 })
    expect(crop.w).toBeCloseTo(0.05)
    expect(crop.h).toBeCloseTo(0.05)
    expect(crop.x).toBeCloseTo(0.95)
    expect(crop.y).toBeCloseTo(0.95)
  })

  test('recovers from non-finite input', () => {
    expect(clampCrop({ x: Number.NaN, y: 0, w: 0, h: 2 })).toEqual({
      x: 0,
      y: 0,
      w: 0.05,
      h: 1,
    })
  })

  test('frame-only clamp keeps a small locked-ratio crop intact', () => {
    const small = { x: 0.4875, y: 0, w: 0.025, h: 1 }
    expect(clampCrop(small, 0)).toEqual(small)
    // The default clamp still enforces the minimum for resize operations.
    expect(clampCrop(small).w).toBeCloseTo(0.05, 6)
  })
})

describe('rotateCrop', () => {
  test('rotating 4x90 returns to the original rect', () => {
    let crop = { x: 0.1, y: 0.2, w: 0.3, h: 0.4 }
    for (let i = 0; i < 4; i += 1) crop = rotateCrop(crop, 90)
    expect(crop.x).toBeCloseTo(0.1)
    expect(crop.y).toBeCloseTo(0.2)
    expect(crop.w).toBeCloseTo(0.3)
    expect(crop.h).toBeCloseTo(0.4)
  })

  test('90 degrees moves the top-left quadrant to the top-right', () => {
    const crop = rotateCrop({ x: 0, y: 0, w: 0.5, h: 0.5 }, 90)
    expect(crop).toEqual({ x: 0.5, y: 0, w: 0.5, h: 0.5 })
  })

  test('180 degrees mirrors both axes', () => {
    const crop = rotateCrop({ x: 0, y: 0, w: 0.25, h: 0.5 }, 180)
    expect(crop).toEqual({ x: 0.75, y: 0.5, w: 0.25, h: 0.5 })
  })
})

describe('rotateEdit / flipEdit', () => {
  test('rotation accumulates modulo 360 and rotates the crop', () => {
    let edit: ImageEdit = IDENTITY_EDIT
    edit = rotateEdit(edit, 90)
    edit = rotateEdit(edit, 180)
    expect(edit.rotation).toBe(270)
  })

  test('flip toggles the axis and mirrors the crop', () => {
    const start: ImageEdit = {
      ...IDENTITY_EDIT,
      crop: { x: 0, y: 0, w: 0.25, h: 0.5 },
    }
    const flipped = flipEdit(start, 'h')
    expect(flipped.flipH).toBe(true)
    expect(flipped.crop.x).toBeCloseTo(0.75)
    expect(flipEdit(flipped, 'h')).toEqual(start)
  })

  test('a quarter turn swaps the flip axes and a half turn keeps them', () => {
    const flippedH: ImageEdit = { ...IDENTITY_EDIT, flipH: true }
    const quarter = rotateEdit(flippedH, 90)
    expect(quarter.flipH).toBe(false)
    expect(quarter.flipV).toBe(true)

    const threeQuarter = rotateEdit(flippedH, 270)
    expect(threeQuarter.flipH).toBe(false)
    expect(threeQuarter.flipV).toBe(true)

    const half = rotateEdit(flippedH, 180)
    expect(half.flipH).toBe(true)
    expect(half.flipV).toBe(false)
  })

  test('rotating a flipped image moves the same source corner', () => {
    // 400x200: flipH puts the source top-left at (400, 0); a clockwise quarter
    // turn must move that corner to (200, 400) in the 200x400 display space.
    const edit = rotateEdit({ ...IDENTITY_EDIT, flipH: true }, 90)
    const plan = buildDrawPlan(400, 200, edit)
    expect(plan.outputWidth).toBe(200)
    expect(plan.outputHeight).toBe(400)
    expectPoint(mapPoint(plan, { x: 0, y: 0 }), { x: 200, y: 400 })
  })
})

describe('getDisplaySize / getOutputSize', () => {
  test('swaps dimensions for quarter turns', () => {
    expect(getDisplaySize(4000, 3000, 0)).toEqual({ width: 4000, height: 3000 })
    expect(getDisplaySize(4000, 3000, 90)).toEqual({
      width: 3000,
      height: 4000,
    })
    expect(getDisplaySize(4000, 3000, 180)).toEqual({
      width: 4000,
      height: 3000,
    })
    expect(getDisplaySize(4000, 3000, 270)).toEqual({
      width: 3000,
      height: 4000,
    })
  })

  test('applies the crop and caps the longest edge', () => {
    const edit: ImageEdit = {
      ...IDENTITY_EDIT,
      crop: { x: 0, y: 0, w: 0.5, h: 0.5 },
    }
    expect(getOutputSize(4000, 3000, edit)).toEqual({
      width: 2000,
      height: 1500,
    })
    expect(getOutputSize(4000, 3000, edit, 1000)).toEqual({
      width: 1000,
      height: 750,
    })
  })

  test('never upscales past the source resolution', () => {
    expect(getOutputSize(400, 300, IDENTITY_EDIT, 2048)).toEqual({
      width: 400,
      height: 300,
    })
  })
})

describe('buildDrawPlan', () => {
  const corners = (width: number, height: number): Point[] => [
    { x: 0, y: 0 },
    { x: width, y: 0 },
    { x: 0, y: height },
    { x: width, y: height },
  ]

  test('identity maps source corners onto the output unchanged', () => {
    const plan = buildDrawPlan(400, 300, IDENTITY_EDIT)
    expect(plan.outputWidth).toBe(400)
    expect(plan.outputHeight).toBe(300)
    const mapped = corners(400, 300).map((point) => mapPoint(plan, point))
    expectPoint(mapped[0], { x: 0, y: 0 })
    expectPoint(mapped[1], { x: 400, y: 0 })
    expectPoint(mapped[2], { x: 0, y: 300 })
    expectPoint(mapped[3], { x: 400, y: 300 })
  })

  test('90 degree rotation sends the source top-left to the top-right', () => {
    const plan = buildDrawPlan(400, 200, { ...IDENTITY_EDIT, rotation: 90 })
    expect(plan.outputWidth).toBe(200)
    expect(plan.outputHeight).toBe(400)
    // source (0,0) -> display (width=200, 0)
    expectPoint(mapPoint(plan, { x: 0, y: 0 }), { x: 200, y: 0 })
    expectPoint(mapPoint(plan, { x: 400, y: 0 }), { x: 200, y: 400 })
    expectPoint(mapPoint(plan, { x: 0, y: 200 }), { x: 0, y: 0 })
  })

  test('180 and 270 rotations land on the expected corners', () => {
    const r180 = buildDrawPlan(400, 200, { ...IDENTITY_EDIT, rotation: 180 })
    expectPoint(mapPoint(r180, { x: 0, y: 0 }), { x: 400, y: 200 })
    expectPoint(mapPoint(r180, { x: 400, y: 200 }), { x: 0, y: 0 })

    const r270 = buildDrawPlan(400, 200, { ...IDENTITY_EDIT, rotation: 270 })
    expect(r270.outputWidth).toBe(200)
    expect(r270.outputHeight).toBe(400)
    expectPoint(mapPoint(r270, { x: 0, y: 0 }), { x: 0, y: 400 })
    expectPoint(mapPoint(r270, { x: 400, y: 0 }), { x: 0, y: 0 })
  })

  test('crop selects the requested source region', () => {
    const plan = buildDrawPlan(400, 300, {
      ...IDENTITY_EDIT,
      crop: { x: 0.25, y: 0.5, w: 0.5, h: 0.5 },
    })
    expect(plan.outputWidth).toBe(200)
    expect(plan.outputHeight).toBe(150)
    // Source point (100, 150) is the crop's top-left corner.
    expectPoint(mapPoint(plan, { x: 100, y: 150 }), { x: 0, y: 0 })
    expectPoint(mapPoint(plan, { x: 300, y: 300 }), { x: 200, y: 150 })
  })

  test('flipH mirrors horizontally inside the display space', () => {
    const plan = buildDrawPlan(400, 300, { ...IDENTITY_EDIT, flipH: true })
    expectPoint(mapPoint(plan, { x: 0, y: 0 }), { x: 400, y: 0 })
    expectPoint(mapPoint(plan, { x: 400, y: 0 }), { x: 0, y: 0 })
    expectPoint(mapPoint(plan, { x: 0, y: 300 }), { x: 400, y: 300 })
  })

  test('flipV mirrors vertically inside the display space', () => {
    const plan = buildDrawPlan(400, 300, { ...IDENTITY_EDIT, flipV: true })
    expectPoint(mapPoint(plan, { x: 0, y: 0 }), { x: 0, y: 300 })
    expectPoint(mapPoint(plan, { x: 0, y: 300 }), { x: 0, y: 0 })
  })

  test('rotation + flip + crop compose consistently', () => {
    const edit: ImageEdit = {
      rotation: 90,
      flipH: true,
      flipV: false,
      crop: { x: 0, y: 0, w: 1, h: 1 },
    }
    const plan = buildDrawPlan(400, 200, edit)
    // rotate 90: (0,0) -> (200, 0); then flipH over display width 200 -> (0, 0)
    expectPoint(mapPoint(plan, { x: 0, y: 0 }), { x: 0, y: 0 })
    // rotate 90: (400,0) -> (200,400); flipH -> (0, 400)
    expectPoint(mapPoint(plan, { x: 400, y: 0 }), { x: 0, y: 400 })
  })

  test('output is capped by maxEdge while keeping the aspect ratio', () => {
    const plan = buildDrawPlan(4000, 3000, IDENTITY_EDIT, 1024)
    expect(plan.outputWidth).toBe(1024)
    expect(plan.outputHeight).toBe(768)
  })
})

describe('applyDrawPlan', () => {
  test('replays ops in order against the target', () => {
    const calls: string[] = []
    applyDrawPlan(
      {
        scale: (x, y) => calls.push(`scale:${x}:${y}`),
        translate: (x, y) => calls.push(`translate:${x}:${y}`),
        rotate: (angle) => calls.push(`rotate:${angle}`),
      },
      buildDrawPlan(400, 200, { ...IDENTITY_EDIT, rotation: 90 })
    )
    expect(calls[0]).toBe('scale:1:1')
    expect(calls[calls.length - 1]).toBe(`rotate:${Math.PI / 2}`)
  })
})

describe('isIdentityEdit', () => {
  test('detects the untouched edit', () => {
    expect(isIdentityEdit(IDENTITY_EDIT)).toBe(true)
    expect(isIdentityEdit({ ...IDENTITY_EDIT, rotation: 90 })).toBe(false)
    expect(
      isIdentityEdit({ ...IDENTITY_EDIT, crop: { ...FULL_CROP, w: 0.5 } })
    ).toBe(false)
  })
})

describe('resizeCrop', () => {
  test('dragging the south-east handle grows the crop', () => {
    const crop = resizeCrop(
      { x: 0.25, y: 0.25, w: 0.5, h: 0.5 },
      'se',
      0.1,
      0.1,
      null,
      1000,
      1000
    )
    expect(crop.x).toBeCloseTo(0.25)
    expect(crop.y).toBeCloseTo(0.25)
    expect(crop.w).toBeCloseTo(0.6)
    expect(crop.h).toBeCloseTo(0.6)
  })

  test('dragging the north-west handle moves the origin', () => {
    const crop = resizeCrop(
      { x: 0.25, y: 0.25, w: 0.5, h: 0.5 },
      'nw',
      -0.1,
      -0.05,
      null,
      1000,
      1000
    )
    expect(crop.x).toBeCloseTo(0.15)
    expect(crop.y).toBeCloseTo(0.2)
    expect(crop.w).toBeCloseTo(0.6)
    expect(crop.h).toBeCloseTo(0.55)
  })

  test('cannot shrink below the minimum or leave the image', () => {
    const crop = resizeCrop(
      { x: 0, y: 0, w: 0.2, h: 0.2 },
      'se',
      -10,
      -10,
      null,
      1000,
      1000
    )
    expect(crop.w).toBeCloseTo(0.05)
    expect(crop.h).toBeCloseTo(0.05)

    const clamped = resizeCrop(
      { x: 0.5, y: 0.5, w: 0.5, h: 0.5 },
      'se',
      1,
      1,
      null,
      1000,
      1000
    )
    expect(clamped.x + clamped.w).toBeCloseTo(1)
    expect(clamped.y + clamped.h).toBeCloseTo(1)
  })

  test('locked aspect keeps the requested pixel ratio', () => {
    const crop = resizeCrop(
      { x: 0.1, y: 0.1, w: 0.4, h: 0.4 },
      'se',
      0.2,
      0.05,
      1,
      1000,
      1000
    )
    const pxWidth = crop.w * 1000
    const pxHeight = crop.h * 1000
    expect(pxWidth / pxHeight).toBeCloseTo(1, 4)
  })

  test('locked aspect respects non-square display dimensions', () => {
    const crop = resizeCrop(
      { x: 0, y: 0, w: 0.5, h: 0.5 },
      'se',
      0.1,
      0,
      1,
      1600,
      900
    )
    expect((crop.w * 1600) / (crop.h * 900)).toBeCloseTo(1, 4)
  })

  test('locked aspect keeps the ratio when the crop reaches the minimum size', () => {
    // 1:1 crop on a 1600x900 image; the south handle is dragged far past the
    // minimum, which must grow both sides together instead of turning 16:9.
    const start = { x: 0.21875, y: 0, w: 0.5625, h: 1 }
    const crop = resizeCrop(start, 's', 0, -10, 1, 1600, 900)
    expect(crop.w).toBeCloseTo(0.05, 6)
    expect(crop.h).toBeCloseTo(0.0888889, 5)
    expect((crop.w * 1600) / (crop.h * 900)).toBeCloseTo(1, 4)
    expect(crop.y + crop.h).toBeLessThanOrEqual(1)
  })
})

describe('fitCropToAspect', () => {
  test('fits the crop to a square and keeps its center', () => {
    const crop = fitCropToAspect({ x: 0, y: 0, w: 1, h: 0.5 }, 1, 1000, 1000)
    expect(crop.w).toBeCloseTo(0.5)
    expect(crop.h).toBeCloseTo(0.5)
    expect(crop.x).toBeCloseTo(0.25)
    // the crop started as the top half, so its center sits at y = 0.25
    expect(crop.y).toBeCloseTo(0)
  })

  test('returns the crop when the aspect is invalid', () => {
    const start = { x: 0, y: 0, w: 0.5, h: 0.5 }
    expect(fitCropToAspect(start, 0, 1000, 1000)).toEqual(start)
    expect(fitCropToAspect(start, 1, 0, 0)).toEqual(start)
  })

  test('keeps the ratio when the minimum size cannot fit inside the frame', () => {
    // A 1:1 crop of a 4000x100 panorama needs w = 0.025 at full height, which
    // is below MIN_CROP_SIZE: the minimum is relaxed, not the ratio.
    const crop = fitCropToAspect({ x: 0, y: 0, w: 1, h: 1 }, 1, 4000, 100)
    expect(crop.h).toBeCloseTo(1, 6)
    expect(crop.w).toBeCloseTo(0.025, 6)
    expect((crop.w * 4000) / (crop.h * 100)).toBeCloseTo(1, 4)
  })
})

describe('resolveAspect', () => {
  test('free returns null, original returns the display ratio', () => {
    expect(resolveAspect('free', 1600, 900)).toBeNull()
    expect(resolveAspect('original', 1600, 900)).toBeCloseTo(16 / 9)
    expect(resolveAspect('1:1', 1600, 900)).toBe(1)
  })
})

describe('isEditableImageType', () => {
  test('allows still raster images', () => {
    expect(isEditableImageType('image/png')).toBe(true)
    expect(isEditableImageType('image/jpeg')).toBe(true)
    expect(isEditableImageType('image/webp')).toBe(true)
    expect(isEditableImageType(undefined)).toBe(true)
  })

  test('rejects animated, vector and non-image types', () => {
    expect(isEditableImageType('image/gif')).toBe(false)
    expect(isEditableImageType('image/svg+xml')).toBe(false)
    expect(isEditableImageType('application/pdf')).toBe(false)
  })
})
