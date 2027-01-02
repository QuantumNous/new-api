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
  MAX_IMAGE_COUNT,
  MIN_IMAGE_COUNT,
} from '../../constants'
import type { PlaygroundConfig } from '../../types'

/**
 * Count the image generation parameters that differ from their defaults.
 * Drives the badge on the parameter panel button.
 */
export function getActiveImageParameterCount(config: PlaygroundConfig): number {
  let count = 0

  if (config.size !== DEFAULT_CONFIG.size) count += 1
  if (config.n !== DEFAULT_CONFIG.n) count += 1
  if (config.seed !== null) count += 1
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
