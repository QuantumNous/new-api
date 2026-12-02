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
  }
}

function nonNegative(value: string): number | null {
  const trimmed = value.trim()
  if (trimmed === '') return 0
  const parsed = Number(trimmed)
  return Number.isFinite(parsed) && parsed >= 0 ? parsed : null
}

/** The fields whose text is not a number of at least 0, by form field. */
export function invalidLimitFields(
  values: EditKeyFormValues
): (keyof EditKeyFormValues)[] {
  const fields: (keyof EditKeyFormValues)[] = [
    'tpmLimit',
    'tpmStart',
    'rpmLimit',
    'dailyUsdLimit',
  ]
  return fields.filter((field) => {
    const parsed = nonNegative(String(values[field]))
    if (parsed === null) return true
    return field !== 'dailyUsdLimit' && !Number.isInteger(parsed)
  })
}

/** The PUT body: only fields a vendor may change (see limitUpdates). */
export function buildKeyUpdate(
  id: number,
  values: EditKeyFormValues
): VendorKeyUpdate {
  return {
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
}
