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
  isModelMappingValue,
  type ModelMappingValue,
} from './model-mapping-validation'

export type ModelMappingPair = {
  /** Request model name that users call. */
  from: string
  /** Upstream model name sent to the provider. */
  to: string
}

/** Which side of the mapping the selected model names belong to. */
export type ModelMappingDirection = 'upstream' | 'request'

/**
 * A naming rule applied to the selected names to derive the other side of the
 * mapping. `strip-*` rules accept several comma-separated affixes and remove
 * the first one that matches. The backend matches mapping keys exactly, so
 * rules are expanded on the client into explicit pairs before saving.
 */
export type ModelMappingRule =
  | { type: 'strip-prefix'; values: string }
  | { type: 'strip-suffix'; values: string }
  | { type: 'add-prefix'; value: string }
  | { type: 'add-suffix'; value: string }
  | { type: 'replace'; find: string; replaceWith: string }

export type ModelMappingDerivation = {
  pairs: ModelMappingPair[]
  /** Selected models the rule left unchanged; they produce no mapping. */
  unchanged: string[]
  /** Selected models whose request name is already taken by an earlier pair. */
  conflicts: string[]
}

export function deriveModelMappingPairs(
  models: readonly string[],
  direction: ModelMappingDirection,
  rule: ModelMappingRule
): ModelMappingDerivation {
  const seen = new Set<string>()
  const requestNames = new Set<string>()
  const result: ModelMappingDerivation = {
    pairs: [],
    unchanged: [],
    conflicts: [],
  }
  const affixes =
    'values' in rule
      ? rule.values
          .split(',')
          .map((value) => value.trim())
          .filter(Boolean)
      : []
  for (const raw of models) {
    const model = raw.trim()
    if (!model || seen.has(model)) continue
    seen.add(model)
    let derived = model
    if (rule.type === 'strip-prefix') {
      const prefix = affixes.find((affix) => model.startsWith(affix))
      if (prefix) derived = model.slice(prefix.length)
    } else if (rule.type === 'strip-suffix') {
      const suffix = affixes.find((affix) => model.endsWith(affix))
      if (suffix) derived = model.slice(0, -suffix.length)
    } else if (rule.type === 'add-prefix') {
      derived = `${rule.value}${model}`
    } else if (rule.type === 'add-suffix') {
      derived = `${model}${rule.value}`
    } else if (rule.find) {
      derived = model.replaceAll(rule.find, rule.replaceWith)
    }
    derived = derived.trim()
    if (!derived || derived === model) {
      result.unchanged.push(model)
      continue
    }
    const pair =
      direction === 'upstream'
        ? { from: derived, to: model }
        : { from: model, to: derived }
    if (requestNames.has(pair.from)) {
      result.conflicts.push(model)
      continue
    }
    requestNames.add(pair.from)
    result.pairs.push(pair)
  }
  return result
}

export type ModelMappingMergeResult = {
  /** The merged JSON, or null when the current document is not a valid mapping. */
  value: string | null
  /**
   * Pairs whose request name already maps to a candidate array. Those arrays
   * are preserved as-is and the pairs are reported so the UI can surface them.
   */
  conflicts: ModelMappingPair[]
}

/**
 * Merges pairs into a model-mapping JSON document. Existing string request
 * names keep their position and receive the new upstream name; new pairs are
 * appended. Existing candidate arrays are left untouched and the colliding
 * pairs are returned in `conflicts` instead of being overwritten.
 * Returns `value: null` when the current document is not a valid mapping.
 */
export function mergeModelMappingPairsDetailed(
  current: string,
  pairs: readonly ModelMappingPair[]
): ModelMappingMergeResult {
  const mapping = new Map<string, ModelMappingValue>()
  const trimmed = current.trim()
  if (trimmed) {
    let parsed: unknown
    try {
      parsed = JSON.parse(trimmed)
    } catch {
      return { value: null, conflicts: [] }
    }
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return { value: null, conflicts: [] }
    }
    for (const [key, value] of Object.entries(parsed)) {
      if (!isModelMappingValue(value)) return { value: null, conflicts: [] }
      mapping.set(key, value)
    }
  }
  const conflicts: ModelMappingPair[] = []
  for (const pair of pairs) {
    if (Array.isArray(mapping.get(pair.from))) {
      conflicts.push(pair)
      continue
    }
    mapping.set(pair.from, pair.to)
  }
  if (mapping.size === 0) {
    return { value: '', conflicts }
  }
  return {
    value: JSON.stringify(Object.fromEntries(mapping), null, 2),
    conflicts,
  }
}

/**
 * Merges pairs into a model-mapping JSON document. Existing request names keep
 * their position and receive the new upstream name; new pairs are appended.
 * Candidate-array entries are preserved. Returns `null` when the current
 * document is not a valid mapping object.
 */
export function mergeModelMappingPairs(
  current: string,
  pairs: readonly ModelMappingPair[]
): string | null {
  return mergeModelMappingPairsDetailed(current, pairs).value
}
