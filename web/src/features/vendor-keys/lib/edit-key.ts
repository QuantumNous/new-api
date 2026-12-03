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
import type { VendorKey, VendorKeyUpdate } from '../types'
import { isValidAzureBaseUrl, normalizeAzureBaseUrl } from './azure-base-url'

/** The editable fields of a key as form text; never its key or type. */
export type EditKeyFormValues = {
  name: string
  remark: string
  models: string
  tag: string
  tpmLimit: string
  tpmStart: string
  rpmLimit: string
  dailyUsdLimit: string
  quotaGroupId: number
  /** Only used when the key was uploaded with a Base URL (Azure APIM). */
  baseUrl: string
}

export function editFormValuesOf(key: VendorKey): EditKeyFormValues {
  return {
    name: key.name,
    remark: key.remark ?? '',
    models: key.models,
    tag: key.tag ?? '',
    tpmLimit: String(key.tpm_limit || 0),
    tpmStart: String(key.tpm_start || 0),
    rpmLimit: String(key.rpm_limit || 0),
    dailyUsdLimit: String(key.daily_usd_limit || 0),
    quotaGroupId: key.quota_group_id || 0,
    baseUrl: key.base_url ?? '',
  }
}

/**
 * A key uploaded with a Base URL keeps one: the new value may not be empty
 * and must match the supported format. Keys without one have nothing to check.
 */
export function invalidEditBaseUrl(
  values: EditKeyFormValues,
  originalBaseUrl: string
): boolean {
  if (!originalBaseUrl) return false
  return !isValidAzureBaseUrl(values.baseUrl)
}

/** The per-key limits as form text, shared by the add and edit dialogs. */
export type KeyLimitFormValues = Pick<
  EditKeyFormValues,
  'tpmLimit' | 'tpmStart' | 'rpmLimit' | 'dailyUsdLimit'
>

export type KeyLimitField = keyof KeyLimitFormValues

export const KEY_LIMIT_FIELDS: KeyLimitField[] = [
  'tpmLimit',
  'tpmStart',
  'rpmLimit',
  'dailyUsdLimit',
]

/** daily_usd_limit fits numeric(18,6): strictly below 1e12 (backend). */
export const MAX_DAILY_USD_LIMIT = 1e12

function nonNegative(value: string): number | null {
  const trimmed = value.trim()
  if (trimmed === '') return 0
  const parsed = Number(trimmed)
  return Number.isFinite(parsed) && parsed >= 0 ? parsed : null
}

/**
 * The fields whose text is not a whole number of at least 0 (the daily USD
 * limit may have decimals and stays below 1e12), by form field. Empty text
 * is valid and means 0.
 */
export function invalidLimitFields(
  values: Partial<KeyLimitFormValues>
): KeyLimitField[] {
  return KEY_LIMIT_FIELDS.filter((field) => {
    const parsed = nonNegative(values[field] ?? '')
    if (parsed === null) return true
    if (field === 'dailyUsdLimit') return parsed >= MAX_DAILY_USD_LIMIT
    return !Number.isInteger(parsed)
  })
}

/** The limits typed in, by request field; empty text is left out. */
export function typedLimits(values: Partial<KeyLimitFormValues>): {
  tpm_limit?: number
  tpm_start?: number
  rpm_limit?: number
  daily_usd_limit?: number
} {
  const result: ReturnType<typeof typedLimits> = {}
  const columns = {
    tpmLimit: 'tpm_limit',
    tpmStart: 'tpm_start',
    rpmLimit: 'rpm_limit',
    dailyUsdLimit: 'daily_usd_limit',
  } as const
  for (const field of KEY_LIMIT_FIELDS) {
    const text = values[field] ?? ''
    if (text.trim() === '') continue
    const parsed = nonNegative(text)
    if (parsed !== null) result[columns[field]] = parsed
  }
  return result
}

/**
 * The PUT body: only fields a vendor may change (see limitUpdates). base_url
 * is sent only for a key that has one and only when it changed; a key
 * without one never gets it (the backend refuses switching the form).
 */
export function buildKeyUpdate(
  id: number,
  values: EditKeyFormValues,
  originalBaseUrl = ''
): VendorKeyUpdate {
  const update: VendorKeyUpdate = {
    id,
    name: values.name.trim(),
    remark: values.remark.trim(),
    models: values.models.trim(),
    tag: values.tag.trim(),
    tpm_limit: nonNegative(values.tpmLimit) ?? 0,
    tpm_start: nonNegative(values.tpmStart) ?? 0,
    rpm_limit: nonNegative(values.rpmLimit) ?? 0,
    daily_usd_limit: nonNegative(values.dailyUsdLimit) ?? 0,
    quota_group_id: values.quotaGroupId,
  }
  if (originalBaseUrl) {
    const baseUrl = normalizeAzureBaseUrl(values.baseUrl)
    if (baseUrl !== originalBaseUrl) update.base_url = baseUrl
  }
  return update
}
