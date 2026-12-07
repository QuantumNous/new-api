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
import { VENDOR_CHANNEL_TYPE } from '../constants'
import type {
  QuotaGroupLimit,
  VendorKey,
  VendorQuotaGroup,
  VendorQuotaGroupInput,
} from '../types'

/** The pool cloud type of a channel type, as quota groups name it. */
export function cloudTypeOf(channelType: number): string {
  switch (channelType) {
    case VENDOR_CHANNEL_TYPE.AWS:
      return 'aws'
    case VENDOR_CHANNEL_TYPE.AZURE:
      return 'azure'
    case VENDOR_CHANNEL_TYPE.VERTEX:
      return 'gcp'
    case VENDOR_CHANNEL_TYPE.ANTHROPIC:
      return 'anthropic'
    case VENDOR_CHANNEL_TYPE.VERCEL:
      return 'vercel'
    case VENDOR_CHANNEL_TYPE.OPENROUTER:
      return 'openrouter'
    default:
      return ''
  }
}

// Quota group forms. The checks mirror controller/quota_group.go
// (resolveShape, fieldUpdates, limitRows) so a form the page accepts is one
// the backend accepts.

export const QUOTA_GROUP_CLOUD_TYPES = [
  'aws',
  'azure',
  'gcp',
  'anthropic',
  'vercel',
  'openrouter',
] as const

export const QUOTA_GROUP_AWS_API_TYPES = ['invoke_model', 'mantle'] as const

export const QUOTA_GROUP_STATUS = { ENABLED: 1, DISABLED: 2 } as const

/** "*" admits keys of any region. */
export const QUOTA_GROUP_ANY_REGION = '*'

const REGION_PATTERN = /^[a-z0-9][a-z0-9-]{0,63}$/

export type QuotaGroupLimitRow = {
  /** Stable React key of the row; never sent. */
  rowId: number
  model: string
  tpm: string
  rpm: string
}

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
  enabled: boolean
  limits: QuotaGroupLimitRow[]
}

export type QuotaGroupFormError =
  | 'name'
  | 'region'
  | 'accountLabel'
  | 'declaredTpm'
  | 'declaredTpmStart'
  | 'declaredRpm'
  | 'declaredTpd'
  | 'dailyUsdLimit'
  | `limitModel:${number}`
  | `limitTpm:${number}`
  | `limitRpm:${number}`

let nextRowId = 1

export function newLimitRow(
  limit: Partial<Omit<QuotaGroupLimitRow, 'rowId'>> = {}
): QuotaGroupLimitRow {
  return {
    rowId: nextRowId++,
    model: limit.model ?? '',
    tpm: limit.tpm ?? '',
    rpm: limit.rpm ?? '',
  }
}

export function emptyQuotaGroupForm(): QuotaGroupFormValues {
  return {
    name: '',
    cloudType: 'aws',
    region: QUOTA_GROUP_ANY_REGION,
    awsApiType: 'invoke_model',
    accountLabel: '',
    declaredTpm: '',
    declaredTpmStart: '',
    declaredRpm: '',
    declaredTpd: '',
    dailyUsdLimit: '',
    enabled: true,
    limits: [],
  }
}

function numberText(value: number | undefined): string {
  return value ? String(value) : '0'
}

export function quotaGroupFormOf(
  group: VendorQuotaGroup
): QuotaGroupFormValues {
  return {
    name: group.name,
    cloudType: group.cloud_type,
    region: group.region || QUOTA_GROUP_ANY_REGION,
    awsApiType:
      group.cloud_type === 'aws' ? group.aws_api_type || 'invoke_model' : '',
    accountLabel: group.account_label ?? '',
    declaredTpm: numberText(group.declared_tpm),
    declaredTpmStart: numberText(group.declared_tpm_start),
    declaredRpm: numberText(group.declared_rpm),
    declaredTpd: numberText(group.declared_tpd),
    dailyUsdLimit: numberText(group.daily_usd_limit),
    enabled: group.status !== QUOTA_GROUP_STATUS.DISABLED,
    limits: (group.limits ?? []).map((limit) =>
      newLimitRow({
        model: limit.model,
        tpm: String(limit.declared_tpm),
        rpm: String(limit.declared_rpm),
      })
    ),
  }
}

/** Whole number of at least 0; empty text is 0. null when invalid. */
function wholeNumber(text: string): number | null {
  const trimmed = text.trim()
  if (trimmed === '') return 0
  const parsed = Number(trimmed)
  return Number.isInteger(parsed) && parsed >= 0 ? parsed : null
}

function usdAmount(text: string): number | null {
  const trimmed = text.trim()
  if (trimmed === '') return 0
  const parsed = Number(trimmed)
  return Number.isFinite(parsed) && parsed >= 0 && parsed < 1e12 ? parsed : null
}

function byteLength(text: string): number {
  return new TextEncoder().encode(text).length
}

const COUNT_FIELDS = [
  'declaredTpm',
  'declaredTpmStart',
  'declaredRpm',
  'declaredTpd',
] as const

/** Every field the backend would refuse; empty when the form can be sent. */
export function quotaGroupFormErrors(
  values: QuotaGroupFormValues
): QuotaGroupFormError[] {
  const errors: QuotaGroupFormError[] = []
  const name = values.name.trim()
  if (name === '' || byteLength(name) > 64) errors.push('name')
  const region = values.region.trim() || QUOTA_GROUP_ANY_REGION
  if (region !== QUOTA_GROUP_ANY_REGION && !REGION_PATTERN.test(region)) {
    errors.push('region')
  }
  if (byteLength(values.accountLabel) > 128) errors.push('accountLabel')
  for (const field of COUNT_FIELDS) {
    if (wholeNumber(values[field]) === null) errors.push(field)
  }
  if (usdAmount(values.dailyUsdLimit) === null) errors.push('dailyUsdLimit')
  const seen = new Set<string>()
  values.limits.forEach((row, index) => {
    const model = row.model.trim()
    if (
      model === '' ||
      model.includes(',') ||
      byteLength(model) > 255 ||
      seen.has(model)
    ) {
      errors.push(`limitModel:${index}`)
    }
    seen.add(model)
    if (wholeNumber(row.tpm) === null) errors.push(`limitTpm:${index}`)
    if (wholeNumber(row.rpm) === null) errors.push(`limitRpm:${index}`)
  })
  return errors
}

function limitsOf(values: QuotaGroupFormValues): QuotaGroupLimit[] {
  return values.limits.map((row) => ({
    model: row.model.trim(),
    declared_tpm: wholeNumber(row.tpm) ?? 0,
    declared_rpm: wholeNumber(row.rpm) ?? 0,
  }))
}

/** Every field of the form as the backend names it. */
function fullInput(values: QuotaGroupFormValues): VendorQuotaGroupInput {
  const input: VendorQuotaGroupInput = {
    name: values.name.trim(),
    cloud_type: values.cloudType,
    region: values.region.trim() || QUOTA_GROUP_ANY_REGION,
    account_label: values.accountLabel.trim(),
    declared_tpm: wholeNumber(values.declaredTpm) ?? 0,
    declared_tpm_start: wholeNumber(values.declaredTpmStart) ?? 0,
    declared_rpm: wholeNumber(values.declaredRpm) ?? 0,
    declared_tpd: wholeNumber(values.declaredTpd) ?? 0,
    daily_usd_limit: usdAmount(values.dailyUsdLimit) ?? 0,
    status: values.enabled
      ? QUOTA_GROUP_STATUS.ENABLED
      : QUOTA_GROUP_STATUS.DISABLED,
    limits: limitsOf(values),
  }
  // aws_api_type is refused for any cloud but AWS.
  if (values.cloudType === 'aws') {
    input.aws_api_type = values.awsApiType || 'invoke_model'
  }
  return input
}

export function buildCreateQuotaGroup(
  values: QuotaGroupFormValues
): VendorQuotaGroupInput {
  return fullInput(values)
}

/**
 * The PUT body: only the fields that changed. cloud_type, region and
 * aws_api_type are sent only when the group has no key (the backend refuses
 * them otherwise); limits are sent whole when any row changed.
 */
export function buildUpdateQuotaGroup(
  group: VendorQuotaGroup,
  values: QuotaGroupFormValues
): VendorQuotaGroupInput {
  const before = fullInput(quotaGroupFormOf(group))
  const after = fullInput(values)
  const update: VendorQuotaGroupInput = {}
  const plain = [
    'name',
    'account_label',
    'declared_tpm',
    'declared_tpm_start',
    'declared_rpm',
    'declared_tpd',
    'daily_usd_limit',
    'status',
  ] as const
  for (const field of plain) {
    if (after[field] !== before[field]) {
      ;(update as Record<string, unknown>)[field] = after[field]
    }
  }
  if (JSON.stringify(after.limits) !== JSON.stringify(before.limits)) {
    update.limits = after.limits
  }
  if (shapeEditable(group)) {
    const shapeChanged =
      after.cloud_type !== before.cloud_type ||
      after.region !== before.region ||
      after.aws_api_type !== before.aws_api_type
    if (shapeChanged) {
      update.cloud_type = after.cloud_type
      update.region = after.region
      if (after.aws_api_type) update.aws_api_type = after.aws_api_type
    }
  }
  return update
}

/** cloud_type, region and aws_api_type change only while no key is in it. */
export function shapeEditable(group: VendorQuotaGroup): boolean {
  return (group.key_count ?? 0) === 0
}

/** The group_stats endpoint of a group: mantle for Bedrock Mantle, else rt. */
export function groupEndpoint(group: VendorQuotaGroup): string {
  return group.aws_api_type === 'mantle' ? 'mantle' : 'rt'
}

/**
 * What the group used in the last minute and today: the whole-group row
 * (model "*") of its endpoint, or the sum of its model rows when the
 * gateway has not written that row.
 */
export function groupUsageNow(group: VendorQuotaGroup): {
  lastMinTokens: number
  lastMinRequests: number
  dayTokens: number
  dayUsd: number
} {
  const ep = groupEndpoint(group)
  const rows = (group.stats ?? []).filter((stat) => stat.ep === ep)
  const whole = rows.find((stat) => stat.model === '*')
  const counted = whole ? [whole] : rows
  return counted.reduce(
    (sum, stat) => ({
      lastMinTokens: sum.lastMinTokens + (stat.last_min_tokens || 0),
      lastMinRequests: sum.lastMinRequests + (stat.last_min_requests || 0),
      dayTokens: sum.dayTokens + (stat.day_tokens || 0),
      dayUsd: sum.dayUsd + (stat.day_usd || 0),
    }),
    { lastMinTokens: 0, lastMinRequests: 0, dayTokens: 0, dayUsd: 0 }
  )
}

/** Whether a key may join the group, as quotaGroupKeyMismatch decides. */
export function keyFitsGroup(key: VendorKey, group: VendorQuotaGroup): boolean {
  if (key.cloud_type !== group.cloud_type) return false
  if (
    group.cloud_type === 'aws' &&
    (key.aws_api_type || 'invoke_model') !==
      (group.aws_api_type || 'invoke_model')
  ) {
    return false
  }
  return (
    group.region === QUOTA_GROUP_ANY_REGION || key.pool_region === group.region
  )
}
