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
import type { StatusVariant } from '@/components/status-badge'

import type { PoolStatus } from './types'

export const VENDOR_KEYS_QUERY_KEY = ['vendor-keys'] as const
export const VENDOR_SUMMARY_QUERY_KEY = ['vendor-summary'] as const
export const VENDOR_QUOTA_GROUPS_QUERY_KEY = ['vendor-quota-groups'] as const
export const VENDOR_POOL_MODELS_QUERY_KEY = ['vendor-pool-models'] as const

/** Keys the backend accepts in one upload (VENDOR_MAX_KEYS_PER_REQUEST default). */
export const MAX_KEYS_PER_UPLOAD = 500

/**
 * Prefilled in the add-keys dialog. The gateway picks a key only when its
 * model list contains the model of a pool candidate, by exact match.
 */
export const DEFAULT_VENDOR_MODELS = 'claude-opus-5-5,claude-sonnet-5-5'

/**
 * The only Base URL an Azure key may carry (Azure APIM). The backend checks
 * the same pattern, case sensitive, after trimming one trailing '/'.
 */
export const AZURE_BASE_URL_PATTERN =
  /^https:\/\/[a-z0-9][a-z0-9-]{1,62}\.azure-api\.net\/cloud\/v1\/messages$/

/**
 * An Azure resource name, as the backend checks it: 2 to 63 lower-case
 * letters, digits or hyphens, not starting with a hyphen. Never an address.
 */
export const AZURE_RESOURCE_PATTERN = /^[a-z0-9][a-z0-9-]{1,62}$/

export const AZURE_BASE_URL_PLACEHOLDER =
  'https://<name>.azure-api.net/cloud/v1/messages'

export const CHANNEL_STATUS = { ENABLED: 1, DISABLED: 2 } as const

export const VENDOR_CHANNEL_TYPE = {
  AZURE: 3,
  OPENROUTER: 20,
  ANTHROPIC: 14,
  AWS: 33,
  VERTEX: 41,
  /** Our own type, outside the upstream numbering. */
  VERCEL: 1001,
} as const

/** Every supplier channel type the app knows; the dialog offers VENDOR_OFFERED_CHANNEL_TYPES. */
export const VENDOR_CHANNEL_TYPES: {
  value: number
  labelKey: string
  keyHintKey: string
}[] = [
  {
    value: VENDOR_CHANNEL_TYPE.AWS,
    labelKey: 'AWS Bedrock',
    keyHintKey: 'AK|SK|Region, or Bedrock API key|Region',
  },
  {
    value: VENDOR_CHANNEL_TYPE.ANTHROPIC,
    labelKey: 'Anthropic',
    keyHintKey: 'Starts with sk-ant-',
  },
  {
    value: VENDOR_CHANNEL_TYPE.AZURE,
    labelKey: 'Azure',
    keyHintKey: 'Azure API key',
  },
  {
    value: VENDOR_CHANNEL_TYPE.VERTEX,
    labelKey: 'Google Vertex AI',
    keyHintKey:
      'Service account JSON (batch: a JSON array), or a Vertex API key',
  },
  {
    value: VENDOR_CHANNEL_TYPE.VERCEL,
    labelKey: 'Vercel AI Gateway',
    keyHintKey: 'Vercel AI Gateway API key',
  },
  {
    value: VENDOR_CHANNEL_TYPE.OPENROUTER,
    labelKey: 'OpenRouter',
    keyHintKey: 'Starts with sk-or-',
  },
]

/**
 * The types the Add Key dialog offers. Vercel AI Gateway is held back
 * (12-04): the backend refuses it (VENDOR_ALLOWED_CHANNEL_TYPES has no 1001)
 * and the gateway does not use such keys yet. To open it, drop this filter
 * together with the two backend switches. Keys of the type that already
 * exist still show with their label.
 */
export const VENDOR_OFFERED_CHANNEL_TYPES = VENDOR_CHANNEL_TYPES.filter(
  (item) =>
    item.value !== VENDOR_CHANNEL_TYPE.VERCEL &&
    item.value !== VENDOR_CHANNEL_TYPE.OPENROUTER
)

/**
 * The types only a key of an internal supplier (our own account) may have
 * (12-07): the backend accepts them for an internal supplier whatever
 * VENDOR_ALLOWED_CHANNEL_TYPES says, and refuses them to vendors.
 */
export const INTERNAL_ONLY_CHANNEL_TYPES: number[] = [
  VENDOR_CHANNEL_TYPE.OPENROUTER,
]

/** The types the Add Key dialog offers for a supplier, internal or not. */
export function offeredChannelTypes(internal: boolean) {
  if (!internal) return VENDOR_OFFERED_CHANNEL_TYPES
  return VENDOR_CHANNEL_TYPES.filter(
    (item) =>
      VENDOR_OFFERED_CHANNEL_TYPES.includes(item) ||
      INTERNAL_ONLY_CHANNEL_TYPES.includes(item.value)
  )
}

export function channelTypeLabelKey(type: number): string {
  return (
    VENDOR_CHANNEL_TYPES.find((item) => item.value === type)?.labelKey ??
    `Type ${type}`
  )
}

export const POOL_STATUS_CONFIG: Record<
  PoolStatus,
  { labelKey: string; variant: StatusVariant }
> = {
  pending: { labelKey: 'Pending', variant: 'neutral' },
  active: { labelKey: 'Active', variant: 'success' },
  cooling: { labelKey: 'Cooling', variant: 'warning' },
  dead: { labelKey: 'Dead', variant: 'danger' },
  removed: { labelKey: 'Removed', variant: 'grey' },
  standby: { labelKey: 'Standby', variant: 'info' },
}

/** An empty pool_status means no stats yet, shown as pending. */
export function poolStatusOf(value: string): PoolStatus {
  return value in POOL_STATUS_CONFIG ? (value as PoolStatus) : 'pending'
}

/**
 * Pool reasons (key_stats.state_reason) that need explaining, as i18n keys;
 * every other reason shows as the gateway wrote it.
 */
export const POOL_REASON_LABEL_KEYS: Record<string, string> = {
  egress_missing: 'No egress proxy is set, so the key is not used',
  egress_invalid:
    'The egress proxy cannot be read or is not valid, so the key is not used',
}

/** Rejection reasons of one key in an upload, as i18n keys. */
export const KEY_REJECTION_LABEL_KEYS: Record<string, string> = {
  invalid_format: 'Invalid key format for this type',
  unsupported_type: 'Unsupported key type (for example an admin key)',
  credential_unavailable:
    'This key is already in the list and cannot be uploaded again',
  quota_group_mismatch: 'Key does not match the quota group (cloud or region)',
}

export const ERROR_MESSAGES = {
  LOAD_KEYS: 'Failed to load keys',
  ADD_KEYS: 'Failed to add keys',
  UPDATE_KEY: 'Failed to update key',
  UPDATE_STATUS: 'Failed to update status',
  REMOVE_KEY: 'Failed to remove key',
  SAVE_QUOTA_GROUP: 'Failed to save quota group',
  DELETE_QUOTA_GROUP: 'Failed to delete quota group',
  ASSIGN_QUOTA_GROUP_KEYS: 'Failed to update the keys of the quota group',
} as const

export const SUCCESS_MESSAGES = {
  KEY_UPDATED: 'Key updated',
  STATUS_UPDATED: 'Status updated',
  KEY_REMOVED: 'Key removed',
  QUOTA_GROUP_CREATED: 'Quota group created',
  QUOTA_GROUP_UPDATED: 'Quota group updated',
  QUOTA_GROUP_DELETED: 'Quota group deleted',
  QUOTA_GROUP_KEYS_UPDATED: 'Keys of the quota group updated',
} as const

/** group_stats states (active / cooling / disabled); others show as is. */
export const GROUP_STATE_CONFIG: Record<
  string,
  { labelKey: string; variant: StatusVariant }
> = {
  active: { labelKey: 'Active', variant: 'success' },
  cooling: { labelKey: 'Cooling', variant: 'warning' },
  disabled: { labelKey: 'Disabled', variant: 'danger' },
}

/** The cloud types of a quota group, with the label of their channel type. */
export const QUOTA_GROUP_CLOUD_LABEL_KEYS: Record<string, string> = {
  aws: 'AWS Bedrock',
  azure: 'Azure',
  gcp: 'Google Vertex AI',
  anthropic: 'Anthropic',
  vercel: 'Vercel AI Gateway',
  openrouter: 'OpenRouter',
}
