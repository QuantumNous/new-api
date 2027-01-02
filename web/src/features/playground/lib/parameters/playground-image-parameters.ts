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
import {
  DEFAULT_CONFIG,
  IMAGE_ASPECT_RATIO_OPTIONS,
  MAX_IMAGE_COUNT,
  MIN_IMAGE_COUNT,
} from '../../constants'
import type { PlaygroundConfig } from '../../types'

/**
 * Count the image generation parameters that differ from their defaults.
 * Drives the badge on the parameter panel button.
 */
export function getActiveImageParameterCount(
  config: PlaygroundConfig,
  defaultSize: string = DEFAULT_CONFIG.size
): number {
  let count = 0

  if (normalizeImageSize(config.size) !== normalizeImageSize(defaultSize))
    count += 1
  if (config.n !== DEFAULT_CONFIG.n) count += 1
  if (config.image_seed !== null) count += 1
  if (config.negative_prompt.trim() !== '') count += 1
  if (config.prompt_extend) count += 1
  if (config.watermark) count += 1

  return count
}

/**
 * Normalize the image count input: parse, fall back to the default on a
 * non-numeric value, then clamp into [MIN_IMAGE_COUNT, MAX_IMAGE_COUNT].
 */
export function normalizeImageCountValue(value: string | number): number {
  const parsed = typeof value === 'number' ? value : Number.parseInt(value, 10)
  if (!Number.isFinite(parsed)) {
    return DEFAULT_CONFIG.n
  }

  return Math.min(
    MAX_IMAGE_COUNT,
    Math.max(MIN_IMAGE_COUNT, Math.trunc(parsed))
  )
}

export type ImageAspectRatioOption = {
  id: string
  sizes: readonly string[]
}

const IMAGE_SIZE_PATTERN = /^([1-9]\d{0,4})x([1-9]\d{0,4})$/

function normalizeImageSize(size: string): string {
  return size.trim().toLowerCase()
}

const DEFAULT_ASPECT_RATIO_OPTIONS: readonly ImageAspectRatioOption[] =
  IMAGE_ASPECT_RATIO_OPTIONS.map((option) => ({
    id: option.id,
    sizes: [...option.sizes],
  }))

function greatestCommonDivisor(left: number, right: number): number {
  let a = left
  let b = right
  while (b !== 0) {
    const rest = a % b
    a = b
    b = rest
  }
  return a
}

/**
 * Parse a "<width>x<height>" output size. Returns null for values that are
 * not a concrete size (for example "auto"), so callers can skip them.
 */
export function parseImageSize(
  size: string
): { width: number; height: number } | null {
  const match = IMAGE_SIZE_PATTERN.exec(size.trim().toLowerCase())
  if (!match) return null
  return { width: Number(match[1]), height: Number(match[2]) }
}

/**
 * Aspect-ratio chip a size belongs to. Built-in presets keep their published
 * ratio (their pixel values are rounded), other sizes fall back to the exact
 * reduced ratio, and unparseable sizes get no chip.
 */
export function getAspectRatioForSize(size: string): string | null {
  const normalizedSize = normalizeImageSize(size)
  const option = IMAGE_ASPECT_RATIO_OPTIONS.find((candidate) =>
    (candidate.sizes as readonly string[]).some(
      (candidateSize) => normalizeImageSize(candidateSize) === normalizedSize
    )
  )
  if (option) return option.id

  const parsed = parseImageSize(size)
  if (!parsed) return null
  const divisor = greatestCommonDivisor(parsed.width, parsed.height)
  return `${parsed.width / divisor}:${parsed.height / divisor}`
}

/**
 * Ratio chips for an arbitrary size list (for example the sizes published by
 * the pricing feed for one model): one chip per distinct ratio, in first-seen
 * order, each listing the sizes it can select.
 */
export function getImageAspectRatioOptions(
  sizes: readonly string[]
): ImageAspectRatioOption[] {
  const grouped = new Map<string, string[]>()
  for (const size of sizes) {
    const ratio = getAspectRatioForSize(size)
    if (!ratio) continue
    const bucket = grouped.get(ratio)
    if (bucket) {
      bucket.push(size)
      continue
    }
    grouped.set(ratio, [size])
  }
  return Array.from(grouped, ([id, groupedSizes]) => ({
    id,
    sizes: groupedSizes,
  }))
}

/**
 * Size preset a ratio chip should select. The current size is kept when it
 * already has the requested ratio, so picking 1:1 keeps the 1328x1328 square.
 */
export function resolveSizeForAspectRatio(
  ratioId: string,
  currentSize: string,
  options: readonly ImageAspectRatioOption[] = DEFAULT_ASPECT_RATIO_OPTIONS
): string {
  const option = options.find((candidate) => candidate.id === ratioId)
  if (!option || option.sizes.length === 0) return currentSize

  const normalizedCurrent = normalizeImageSize(currentSize)
  return (
    option.sizes.find(
      (candidate) => normalizeImageSize(candidate) === normalizedCurrent
    ) ?? option.sizes[0]
  )
}

/**
 * Size to actually send for a model. A model only accepts the sizes it
 * publishes, so a stored size it does not offer falls back to its first entry
 * instead of sending an invalid value. Without published sizes the stored
 * value is kept and the built-in presets stay in charge.
 */
export function resolveImageSizeForModel(
  size: string,
  allowedSizes?: readonly string[]
): string {
  if (!allowedSizes?.length) return size
  const normalizedSize = normalizeImageSize(size)
  return (
    allowedSizes.find(
      (candidate) => normalizeImageSize(candidate) === normalizedSize
    ) ?? allowedSizes[0]
  )
}
