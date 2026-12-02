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
import { ANY_REGION, QUOTA_GROUP_STATUS } from '../constants'
import type { QuotaGroup, QuotaGroupInput } from '../types'

export type QuotaGroupLimitRow = {
  /** Stable React key of the row; never sent. */
  rowId: number
  model: string
  declaredTpm: string
  declaredRpm: string
}

/** A quota group as form text. */
export type QuotaGroupFormValues = {
  name: string
  cloudType: string
  region: string
  awsApiType: string
  accountLabel: string
  declaredTpm: string
  declaredTpmStart: string
  declaredRpm: string
  declaredTpd: string
  dailyUsdLimit: string
  status: number
  limits: QuotaGroupLimitRow[]
}

export type QuotaGroupFormField =
  | 'name'
  | 'region'
  | 'accountLabel'
  | 'declaredTpm'
  | 'declaredTpmStart'
  | 'declaredRpm'
  | 'declaredTpd'
  | 'dailyUsdLimit'

/** What is wrong with the form: by field, and by limit row id. */
export type QuotaGroupFormErrors = {
  fields: Partial<Record<QuotaGroupFormField, string>>
  limits: Record<number, string>
}

let nextRowId = 1

export function newLimitRow(
  limit: { model: string; declared_tpm: number; declared_rpm: number } = {
    model: '',
    declared_tpm: 0,
    declared_rpm: 0,
  }
): QuotaGroupLimitRow {
  return {
    rowId: nextRowId++,
    model: limit.model,
    declaredTpm: String(limit.declared_tpm || 0),
    declaredRpm: String(limit.declared_rpm || 0),
  }
}

export function emptyQuotaGroupForm(): QuotaGroupFormValues {
  return {
    name: '',
    cloudType: 'aws',
    region: ANY_REGION,
    awsApiType: 'invoke_model',
    accountLabel: '',
    declaredTpm: '0',
    declaredTpmStart: '0',
    declaredRpm: '0',
    declaredTpd: '0',
    dailyUsdLimit: '0',
    status: QUOTA_GROUP_STATUS.ENABLED,
    limits: [],
  }
}

export function quotaGroupFormValuesOf(
  group: QuotaGroup
): QuotaGroupFormValues {
  return {
    name: group.name,
    cloudType: group.cloud_type,
    region: group.region || ANY_REGION,
    awsApiType: group.aws_api_type || 'invoke_model',
    accountLabel: group.account_label ?? '',
    declaredTpm: String(group.declared_tpm || 0),
    declaredTpmStart: String(group.declared_tpm_start || 0),
    declaredRpm: String(group.declared_rpm || 0),
    declaredTpd: String(group.declared_tpd || 0),
    dailyUsdLimit: String(group.daily_usd_limit || 0),
    status: group.status || QUOTA_GROUP_STATUS.ENABLED,
    limits: (group.limits ?? []).map((limit) => newLimitRow(limit)),
  }
}

/**
 * cloud_type, region and aws_api_type decide which keys fit a group; the
 * backend changes them only while the group has no key that is not removed.
 */
export function shapeEditable(group: QuotaGroup | null): boolean {
  return !group || group.key_count === 0
}

/** Below 1e12: what the numeric(18,6) daily_usd_limit column holds. */
const MAX_DAILY_USD = 1e12

/** The backend's region rule: "*" or a lower-case region name. */
const REGION_PATTERN = /^[a-z0-9][a-z0-9-]{0,63}$/

function parseNumber(text: string): number | null {
  const trimmed = text.trim()
  if (trimmed === '') return 0
  const parsed = Number(trimmed)
  return Number.isFinite(parsed) ? parsed : null
}

function wholeNumber(text: string): number | null {
  const parsed = parseNumber(text)
  return parsed !== null && parsed >= 0 && Number.isInteger(parsed)
    ? parsed
    : null
}

const INTEGER_FIELDS = [
  'declaredTpm',
  'declaredTpmStart',
  'declaredRpm',
  'declaredTpd',
] as const

const WHOLE_NUMBER_MESSAGE = 'Enter a whole number of at least 0'

/** Messages are i18n keys; the same checks as quotaGroupInput. */
export function validateQuotaGroupForm(
  values: QuotaGroupFormValues
): QuotaGroupFormErrors {
  const fields: QuotaGroupFormErrors['fields'] = {}
  const name = values.name.trim()
  if (!name) fields.name = 'Name is required'
  else if (new TextEncoder().encode(name).length > 64) {
    fields.name = 'At most 64 bytes'
  }
  const region = values.region.trim() || ANY_REGION
  if (region !== ANY_REGION && !REGION_PATTERN.test(region)) {
    fields.region =
      'Use * for any region, or a region name of lower-case letters, digits and -'
  }
  if (new TextEncoder().encode(values.accountLabel).length > 128) {
    fields.accountLabel = 'At most 128 bytes'
  }
  for (const field of INTEGER_FIELDS) {
    if (wholeNumber(values[field]) === null) {
      fields[field] = WHOLE_NUMBER_MESSAGE
    }
  }
  const usd = parseNumber(values.dailyUsdLimit)
  if (usd === null || usd < 0 || usd >= MAX_DAILY_USD) {
    fields.dailyUsdLimit = 'Enter an amount of at least 0 and below 1e12'
  }

  const limits: QuotaGroupFormErrors['limits'] = {}
  const seen = new Set<string>()
  for (const row of values.limits) {
    const model = row.model.trim()
    if (!model || model.includes(',') || model.length > 255) {
      limits[row.rowId] = 'Each limit needs a model name, without commas'
    } else if (seen.has(model)) {
      limits[row.rowId] = 'This model is listed twice'
    } else if (
      wholeNumber(row.declaredTpm) === null ||
      wholeNumber(row.declaredRpm) === null
    ) {
      limits[row.rowId] = WHOLE_NUMBER_MESSAGE
    }
    seen.add(model)
  }
  return { fields, limits }
}

export function hasFormErrors(errors: QuotaGroupFormErrors): boolean {
  return (
    Object.keys(errors.fields).length > 0 ||
    Object.keys(errors.limits).length > 0
  )
}

/**
 * The POST or PUT body. A new group names its supplier; an edit sends the
 * shape (cloud_type, region, aws_api_type) only while it may change, and
 * aws_api_type only for AWS.
 */
export function buildQuotaGroupInput(
  values: QuotaGroupFormValues,
  options: { supplierId?: number; sendShape: boolean }
): QuotaGroupInput {
  const input: QuotaGroupInput = {
    name: values.name.trim(),
    account_label: values.accountLabel.trim(),
    declared_tpm: wholeNumber(values.declaredTpm) ?? 0,
    declared_tpm_start: wholeNumber(values.declaredTpmStart) ?? 0,
    declared_rpm: wholeNumber(values.declaredRpm) ?? 0,
    declared_tpd: wholeNumber(values.declaredTpd) ?? 0,
    daily_usd_limit: parseNumber(values.dailyUsdLimit) ?? 0,
    status: values.status,
    limits: values.limits.map((row) => ({
      model: row.model.trim(),
      declared_tpm: wholeNumber(row.declaredTpm) ?? 0,
      declared_rpm: wholeNumber(row.declaredRpm) ?? 0,
    })),
  }
  if (options.supplierId) input.supplier_id = options.supplierId
  if (options.sendShape) {
    input.cloud_type = values.cloudType
    input.region = values.region.trim() || ANY_REGION
    if (values.cloudType === 'aws') input.aws_api_type = values.awsApiType
  }
  return input
}
