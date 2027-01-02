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
import { z } from 'zod'

import type { Model } from '../types'
import { parseModelTags as parseTagsFromUtils } from './model-utils'

// ============================================================================
// Model Form Schema
// ============================================================================

/**
 * Model form validation schema
 */
export const modelFormSchema = z
  .object({
    id: z.number().optional(),
    model_name: z.string().min(1, 'Model name is required'),
    description: z.string().default(''),
    icon: z.string().default(''),
    tags: z.array(z.string()).default([]),
    vendor_id: z.number(),
    endpoints: z.string().default(''),
    image_sizes: z.string().default(''),
    name_rule: z.number().min(0).max(3).default(0),
    status: z.boolean().default(true),
    sync_official: z.boolean().default(true),
    enable_groups: z.array(z.string()).default([]),
    quota_types: z.array(z.number()).default([]),
  })
  .superRefine((values, ctx) => {
    const message = validateImageSizes(values.image_sizes)
    if (message) {
      ctx.addIssue({
        code: 'custom',
        path: ['image_sizes'],
        message,
      })
    }
  })

export type ModelFormValues = z.infer<typeof modelFormSchema>

export const MODEL_FORM_DEFAULT_VALUES: ModelFormValues = {
  model_name: '',
  description: '',
  icon: '',
  tags: [],
  vendor_id: 0,
  endpoints: '',
  image_sizes: '',
  name_rule: 0,
  status: true,
  sync_official: true,
  enable_groups: [],
  quota_types: [],
}

// ============================================================================
// Vendor Form Schema
// ============================================================================

/**
 * Vendor form validation schema
 */
export const vendorFormSchema = z.object({
  id: z.number().optional(),
  name: z.string().min(1, 'Vendor name is required'),
  description: z.string().default(''),
  icon: z.string().default(''),
  status: z.number().default(1),
})

export type VendorFormValues = z.infer<typeof vendorFormSchema>

// ============================================================================
// Form Data Transformation
// ============================================================================

/**
 * Transform model to form default values
 */
export function transformModelToFormDefaults(model: Model): ModelFormValues {
  return {
    id: model.id,
    model_name: model.model_name,
    description: model.description || '',
    icon: model.icon || '',
    tags: parseTagsFromUtils(model.tags),
    vendor_id: model.vendor_id ?? 0,
    endpoints: model.endpoints || '',
    image_sizes: formatImageSizesForInput(model.image_sizes || ''),
    name_rule: model.name_rule || 0,
    status: model.status === 1,
    sync_official: model.sync_official === 1,
    enable_groups: model.enable_groups || [],
    quota_types: model.quota_types || [],
  }
}

/**
 * Transform form data to model create/update payload
 */
export function transformFormDataToModelPayload(
  formData: ModelFormValues
): Partial<Model> {
  return {
    id: formData.id,
    model_name: formData.model_name,
    description: formData.description || '',
    icon: formData.icon || '',
    tags: formatTagsArray(formData.tags),
    vendor_id: formData.vendor_id,
    endpoints: formData.endpoints || '',
    image_sizes: serializeImageSizes(formData.image_sizes),
    name_rule: formData.name_rule,
    status: formData.status ? 1 : 0,
    sync_official: formData.sync_official ? 1 : 0,
    enable_groups: formData.enable_groups,
    quota_types: formData.quota_types,
  }
}

// ============================================================================
// Parsing and Formatting Helpers
// ============================================================================

/**
 * Format tags array to string
 */
export function formatTagsArray(tags: string[]): string {
  return tags.filter(Boolean).join(',')
}

/**
 * Validate JSON string
 */
export function validateJSON(value: string): boolean {
  if (!value || value.trim() === '') return true

  try {
    JSON.parse(value)
    return true
  } catch {
    return false
  }
}

/**
 * Validate endpoints JSON
 */
export function validateEndpoints(endpoints: string): boolean {
  return validateJSON(endpoints)
}

// ============================================================================
// Image sizes (model metadata consumed by /api/pricing)
// ============================================================================

export const MAX_IMAGE_SIZES = 64

const IMAGE_SIZE_PATTERN = /^[1-9]\d{0,4}x[1-9]\d{0,4}$/

/**
 * Validation messages mirrored from the backend `ValidateModelImageSizes`
 * contract. They double as i18n keys (FormMessage translates error messages).
 */
export const IMAGE_SIZES_ERROR_MESSAGES = {
  invalidJSON:
    'Image sizes must be a valid JSON array of "<width>x<height>" strings',
  nonString: 'Image sizes must only contain "<width>x<height>" strings',
  invalidEntry: 'Invalid image size: expected "<width>x<height>"',
  tooMany: 'Image sizes must not exceed 64 entries',
} as const

/**
 * Parse the image size field, which accepts either the stored JSON array
 * or a comma/whitespace separated list typed in the form.
 *
 * Normalizes every entry to `trim().toLowerCase()` and de-duplicates while
 * keeping the first occurrence. Throws an Error (whose message is an i18n key)
 * when the raw `[` prefix is not valid JSON, when JSON items are not strings,
 * or when an entry does not match the `<width>x<height>` contract.
 */
export function parseImageSizes(raw: string): string[] {
  const text = raw.trim()
  if (text === '') return []

  let entries: string[]
  if (text.startsWith('[')) {
    let parsed: unknown
    try {
      parsed = JSON.parse(text)
    } catch {
      throw new Error(IMAGE_SIZES_ERROR_MESSAGES.invalidJSON)
    }
    if (!Array.isArray(parsed)) {
      throw new Error(IMAGE_SIZES_ERROR_MESSAGES.invalidJSON)
    }
    entries = parsed.map((item) => {
      if (typeof item !== 'string') {
        throw new Error(IMAGE_SIZES_ERROR_MESSAGES.nonString)
      }
      const size = item.trim().toLowerCase()
      if (!IMAGE_SIZE_PATTERN.test(size)) {
        throw new Error(IMAGE_SIZES_ERROR_MESSAGES.invalidEntry)
      }
      return size
    })
  } else {
    entries = text
      .split(/[,\s]+/)
      .map((item) => item.trim().toLowerCase())
      .filter(Boolean)
    for (const size of entries) {
      if (!IMAGE_SIZE_PATTERN.test(size)) {
        throw new Error(IMAGE_SIZES_ERROR_MESSAGES.invalidEntry)
      }
    }
  }

  const seen = new Set<string>()
  const sizes: string[] = []
  for (const size of entries) {
    if (seen.has(size)) continue
    seen.add(size)
    sizes.push(size)
  }
  return sizes
}

/**
 * Validate the image size form input, returning an i18n error message or null.
 */
export function validateImageSizes(raw: string): string | null {
  let sizes: string[]
  try {
    sizes = parseImageSizes(raw)
  } catch (error) {
    return error instanceof Error
      ? error.message
      : IMAGE_SIZES_ERROR_MESSAGES.invalidEntry
  }
  if (sizes.length > MAX_IMAGE_SIZES) {
    return IMAGE_SIZES_ERROR_MESSAGES.tooMany
  }
  return null
}

/**
 * Render the stored JSON array as an editable comma separated list, always in
 * lower case. Invalid stored values fall back to the raw text so the editor
 * surfaces them instead of silently dropping data.
 */
export function formatImageSizesForInput(raw: string): string {
  try {
    return parseImageSizes(raw).join(', ')
  } catch {
    return raw.trim()
  }
}

/**
 * Store the form text as the normalized JSON array the backend validates
 * (lower case, de-duplicated, first occurrence order) or an empty string.
 * Invalid input falls back to the trimmed raw text so server-side validation
 * can still reject it instead of silently discarding the user's input.
 */
export function serializeImageSizes(input: string): string {
  let sizes: string[]
  try {
    sizes = parseImageSizes(input)
  } catch {
    return input.trim()
  }
  return sizes.length > 0 ? JSON.stringify(sizes) : ''
}
