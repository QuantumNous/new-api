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
// ============================================================================
// Model Mapping Validation Utilities
// ============================================================================

/** One model_mapping value: an upstream name or a list of candidate names. */
export type ModelMappingValue = string | string[]

/** True for a string or an array whose items are all strings. */
export function isModelMappingValue(
  value: unknown
): value is ModelMappingValue {
  return (
    typeof value === 'string' ||
    (Array.isArray(value) && value.every((item) => typeof item === 'string'))
  )
}

/**
 * Parse a model_mapping JSON document. Returns null when it is not a JSON object
 * or any value is not a string / string array. Empty input parses to an empty
 * object; individual value semantics are left to the callers.
 */
export function parseModelMapping(
  value: string
): Record<string, ModelMappingValue> | null {
  if (typeof value !== 'string') return null
  const trimmed = value.trim()
  if (!trimmed) return {}
  try {
    const parsed: unknown = JSON.parse(trimmed)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return null
    }
    const entries: [string, ModelMappingValue][] = []
    for (const [key, item] of Object.entries(parsed)) {
      if (!isModelMappingValue(item)) return null
      entries.push([key, item])
    }
    return Object.fromEntries(entries)
  } catch {
    return null
  }
}

/**
 * Extract the effective upstream candidates from one mapping value. String
 * values keep the legacy trimmed behavior. Array items are used as-is and only
 * exact empty strings are ignored, matching the relay: an array of only empty
 * strings means "no mapping", while a whitespace-only candidate is still sent.
 * Candidate order is preserved.
 *
 * Do not use this for editor round-tripping: the editor must keep the raw array
 * (order, duplicates and empty strings) intact.
 */
export function extractModelMappingCandidates(
  value: ModelMappingValue
): string[] {
  if (typeof value === 'string') {
    const trimmed = value.trim()
    return trimmed ? [trimmed] : []
  }
  return value.filter((item) => item !== '')
}

/** Compact UI summary for candidate names: first candidate plus "+N". */
export function summarizeModelMappingCandidates(
  candidates: readonly string[]
): string {
  if (candidates.length === 0) return ''
  if (candidates.length === 1) return candidates[0]
  return `${candidates[0]} +${candidates.length - 1}`
}

/**
 * Parse models string to array
 */
export function parseModelsString(modelsStr: string): string[] {
  return modelsStr
    ? modelsStr
        .split(',')
        .map((m) => m.trim())
        .filter(Boolean)
    : []
}

/**
 * Format models array to string
 */
export function formatModelsArray(models: string[]): string {
  return [...new Set(models)].join(',')
}

/**
 * Normalize model name
 */
export function normalizeModelName(model: string): string {
  return typeof model === 'string' ? model.trim() : ''
}

/**
 * Extract source keys from model_mapping JSON
 * (the keys of the mapping object — models being remapped FROM)
 */
export function extractMappingSourceModels(modelMapping: string): string[] {
  const parsed = parseModelMapping(modelMapping)
  if (!parsed) return []

  const keys = Object.entries(parsed)
    .filter(([, value]) => extractModelMappingCandidates(value).length > 0)
    .map(([key]) => key.trim())
    .filter(Boolean)

  return [...new Set(keys)]
}

/**
 * Extract redirect models from model_mapping JSON. Candidate arrays are
 * flattened and deduplicated; empty candidates are ignored.
 */
export function extractRedirectModels(modelMapping: string): string[] {
  const parsed = parseModelMapping(modelMapping)
  if (!parsed) return []

  const values = Object.values(parsed).flatMap((value) =>
    extractModelMappingCandidates(value)
  )

  return [...new Set(values)]
}

/**
 * Check if model configuration has changed
 */
export function hasModelConfigChanged(
  currentModels: string[],
  currentModelMapping: string,
  initialModels: string[],
  initialModelMapping: string
): boolean {
  // Always return true if not editing (new channel)
  if (initialModels.length === 0 && !initialModelMapping) {
    return true
  }

  // Check if models array changed
  if (currentModels.length !== initialModels.length) {
    return true
  }
  for (let i = 0; i < currentModels.length; i++) {
    if (currentModels[i] !== initialModels[i]) {
      return true
    }
  }

  // Check if model_mapping changed
  const normalizedCurrent = (currentModelMapping || '').trim()
  const normalizedInitial = (initialModelMapping || '').trim()

  return normalizedCurrent !== normalizedInitial
}

/**
 * Find models in model_mapping that are missing from the models list
 */
export function findMissingModelsInMapping(
  modelMapping: string,
  currentModels: string[]
): string[] {
  if (!modelMapping || modelMapping.trim() === '') {
    return []
  }

  const parsedMapping = parseModelMapping(modelMapping)
  if (!parsedMapping) {
    return []
  }

  const modelSet = new Set(currentModels.map((m) => normalizeModelName(m)))
  const missingModels = Object.entries(parsedMapping)
    .filter(([, value]) => extractModelMappingCandidates(value).length > 0)
    .map(([key]) => normalizeModelName(key))
    .filter((key) => key && !modelSet.has(key))

  return [...new Set(missingModels)]
}

/**
 * Validate model mapping JSON format
 */
export function validateModelMappingJson(modelMapping: string): {
  valid: boolean
  error?: string
} {
  if (!modelMapping || modelMapping.trim() === '') {
    return { valid: true }
  }

  try {
    const parsed = JSON.parse(modelMapping)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return {
        valid: false,
        error: 'Model mapping must be a valid JSON object',
      }
    }
    if (Object.values(parsed).some((value) => !isModelMappingValue(value))) {
      return {
        valid: false,
        error: 'Model mapping values must be strings or arrays of strings',
      }
    }
    return { valid: true }
  } catch {
    return {
      valid: false,
      error: 'Model mapping must be valid JSON format',
    }
  }
}

/**
 * Get redirect models that are also in the models list
 * (These should be removed from models list to keep /v1/models clean)
 */
export function findExposedTargetModels(
  modelMapping: string,
  currentModels: string[]
): string[] {
  const redirectModels = extractRedirectModels(modelMapping)
  if (redirectModels.length === 0) return []

  const normalizedModels = currentModels.map((m) => normalizeModelName(m))
  const modelSet = new Set(normalizedModels)

  return redirectModels.filter((model) =>
    modelSet.has(normalizeModelName(model))
  )
}

/**
 * Categorize models into different sets for UI display
 */
export function categorizeModelsWithRedirect(
  currentModels: string[],
  redirectModels: string[]
): {
  normalizedCurrentModels: Set<string>
  normalizedRedirectModels: Set<string>
  classificationSet: Set<string>
  redirectOnlySet: Set<string>
} {
  const normalizedCurrentModels = new Set(
    currentModels.map((m) => normalizeModelName(m)).filter(Boolean)
  )

  const normalizedRedirectModels = new Set(
    redirectModels.map((m) => normalizeModelName(m)).filter(Boolean)
  )

  const classificationSet = new Set([
    ...normalizedCurrentModels,
    ...normalizedRedirectModels,
  ])

  const redirectOnlySet = new Set(
    [...normalizedRedirectModels].filter((m) => !normalizedCurrentModels.has(m))
  )

  return {
    normalizedCurrentModels,
    normalizedRedirectModels,
    classificationSet,
    redirectOnlySet,
  }
}
