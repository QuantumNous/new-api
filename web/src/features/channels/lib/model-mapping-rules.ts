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

export type ModelMappingPair = {
  /** Request model name that users call. */
  from: string
  /** Upstream model name sent to the provider. */
  to: string
}

/** Which side of the mapping the selected model names belong to. */
export type ModelMappingDirection = 'upstream' | 'request'

/**
 * Strip rules remove the first matching affix in the comma-separated list.
 * The client expands one-time batches into pairs. The server applies enabled
 * rules to current and future upstream models.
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
  /**
   * Models skipped because their request names collide. In upstream mode,
   * skipAmbiguous rejects every alias that duplicates another alias or an
   * original model name.
   */
  conflicts: string[]
}

export function deriveModelMappingPairs(
  models: readonly string[],
  direction: ModelMappingDirection,
  rule: ModelMappingRule,
  skipAmbiguous = false
): ModelMappingDerivation {
  const seen = new Set<string>()
  const requestNames = new Set<string>()
  const ambiguous = new Set<string>()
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
      derived = model.replaceAll(rule.find, () => rule.replaceWith)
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
      if (skipAmbiguous) ambiguous.add(pair.from)
      result.conflicts.push(model)
      continue
    }
    requestNames.add(pair.from)
    result.pairs.push(pair)
  }
  if (skipAmbiguous && direction === 'upstream') {
    result.pairs = result.pairs.filter((pair) => {
      if (!ambiguous.has(pair.from) && !seen.has(pair.from)) return true
      result.conflicts.push(pair.to)
      return false
    })
  }
  return result
}

/**
 * Merges pairs into a model-mapping JSON document. By default, each pair
 * overwrites any mapping for its request name. With preserve-existing,
 * a pair is skipped if its request name is already mapped.
 * Returns null if the current document is not a valid mapping object.
 */
export function mergeModelMappingPairs(
  current: string,
  pairs: readonly ModelMappingPair[],
  conflictPolicy: 'overwrite' | 'preserve-existing' = 'overwrite'
): string | null {
  const mapping: Record<string, string> = Object.create(null)
  const trimmed = current.trim()
  if (trimmed) {
    let parsed: unknown
    try {
      parsed = JSON.parse(trimmed)
    } catch {
      return null
    }
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return null
    }
    for (const [key, value] of Object.entries(parsed)) {
      if (typeof value !== 'string') return null
      mapping[key] = value
    }
  }
  for (const pair of pairs) {
    if (
      conflictPolicy === 'preserve-existing' &&
      Object.hasOwn(mapping, pair.from)
    ) {
      continue
    }
    mapping[pair.from] = pair.to
  }
  if (Object.keys(mapping).length === 0) return ''
  return JSON.stringify(mapping, null, 2)
}
