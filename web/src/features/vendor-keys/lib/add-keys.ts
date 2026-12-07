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
  AZURE_RESOURCE_PATTERN,
  KEY_REJECTION_LABEL_KEYS,
  MAX_KEYS_PER_UPLOAD,
  VENDOR_CHANNEL_TYPE,
} from '../constants'
import type { AddKeysChannel, AddKeysMode } from '../types'
import { isValidAzureBaseUrl, normalizeAzureBaseUrl } from './azure-base-url'
import { type KeyLimitFormValues, typedLimits } from './edit-key'

/** The per-key limits are optional: empty or missing text is not sent. */
export type AddKeysFormValues = Partial<KeyLimitFormValues> & {
  type: number
  batch: boolean
  name: string
  key: string
  models: string
  remark: string
  quotaGroupId: number
  awsApiType: string
  azureResource: string
  /** Azure APIM address; when set, no resource name is needed. */
  azureBaseUrl: string
  apiVersion: string
  vertexKeyType: 'json' | 'api_key'
  vertexRegion: string
  /** Admin uploads only; a vendor's keys go to its own supplier. */
  supplierId?: number
  /** The egress proxy URL of the keys, optional. */
  egress?: string
}

/** Vertex service-account keys come as one JSON value, a JSON array in batch. */
function isJsonKeyUpload(values: AddKeysFormValues): boolean {
  return (
    values.type === VENDOR_CHANNEL_TYPE.VERTEX &&
    values.vertexKeyType === 'json'
  )
}

/**
 * How many keys the upload holds, as the backend splits them: one per
 * non-empty line, or one per array entry for Vertex JSON keys. null when the
 * JSON array cannot be read here; the backend then answers for it.
 */
export function countUploadKeys(values: AddKeysFormValues): number | null {
  const raw = values.key
  if (!raw.trim()) return 0
  if (!values.batch) return 1
  if (isJsonKeyUpload(values)) {
    try {
      const parsed: unknown = JSON.parse(raw)
      return Array.isArray(parsed) ? parsed.length : null
    } catch {
      return null
    }
  }
  return raw.split('\n').filter((line) => line.trim() !== '').length
}

export function exceedsUploadLimit(values: AddKeysFormValues): boolean {
  return (countUploadKeys(values) ?? 0) > MAX_KEYS_PER_UPLOAD
}

/** The normalized Base URL of an Azure upload, '' when none is entered. */
function azureBaseUrlOf(values: AddKeysFormValues): string {
  if (values.type !== VENDOR_CHANNEL_TYPE.AZURE) return ''
  return normalizeAzureBaseUrl(values.azureBaseUrl)
}

/** A Base URL was entered but does not match the one supported format. */
export function invalidAzureBaseUrl(values: AddKeysFormValues): boolean {
  const baseUrl = azureBaseUrlOf(values)
  return baseUrl !== '' && !isValidAzureBaseUrl(values.azureBaseUrl)
}

/** An Azure key needs a Base URL or a resource name. */
export function missingAzureTarget(values: AddKeysFormValues): boolean {
  return (
    values.type === VENDOR_CHANNEL_TYPE.AZURE &&
    azureBaseUrlOf(values) === '' &&
    !values.azureResource.trim()
  )
}

/**
 * A resource name was entered but is not one the backend takes (for example
 * the full address, or upper-case letters). With a Base URL it is not used.
 */
export function invalidAzureResource(values: AddKeysFormValues): boolean {
  if (values.type !== VENDOR_CHANNEL_TYPE.AZURE) return false
  if (azureBaseUrlOf(values) !== '') return false
  const resource = values.azureResource.trim()
  return resource !== '' && !AZURE_RESOURCE_PATTERN.test(resource)
}

/** The settings JSON of the channel type, only the fields that apply. */
function buildSettings(values: AddKeysFormValues): string | undefined {
  const settings: Record<string, string> = {}
  switch (values.type) {
    case VENDOR_CHANNEL_TYPE.AWS:
      if (values.awsApiType) settings.aws_api_type = values.awsApiType
      break
    case VENDOR_CHANNEL_TYPE.AZURE:
      // With a Base URL the resource name is not used, so it is not sent.
      if (!azureBaseUrlOf(values)) {
        settings.azure_resource = values.azureResource.trim()
      }
      if (values.apiVersion.trim()) {
        settings.api_version = values.apiVersion.trim()
      }
      break
    case VENDOR_CHANNEL_TYPE.VERTEX:
      settings.vertex_key_type = values.vertexKeyType
      if (values.vertexRegion.trim()) {
        settings.vertex_region = values.vertexRegion.trim()
      }
      break
  }
  return Object.keys(settings).length ? JSON.stringify(settings) : undefined
}

export function buildAddKeysRequest(values: AddKeysFormValues): {
  mode: AddKeysMode
  channel: AddKeysChannel
} {
  const channel: AddKeysChannel = {
    type: values.type,
    key: values.key,
    name: values.name.trim(),
    models: values.models.trim(),
  }
  if (values.remark.trim()) channel.remark = values.remark.trim()
  if (values.quotaGroupId > 0) channel.quota_group_id = values.quotaGroupId
  const settings = buildSettings(values)
  if (settings) channel.settings = settings
  const baseUrl = azureBaseUrlOf(values)
  if (baseUrl) channel.base_url = baseUrl
  if (values.supplierId) channel.supplier_id = values.supplierId
  if (values.egress?.trim()) channel.egress = values.egress.trim()
  Object.assign(channel, typedLimits(values))
  return { mode: values.batch ? 'batch' : 'single', channel }
}

/**
 * The egress proxy rule the backend checks (supplierEgress): http, https,
 * socks5 or socks5h, a host, and no path, query or fragment.
 */
const EGRESS_PATTERN = /^(https?|socks5h?):\/\/[^\s/?#]+\/?$/

/** Text was entered that the backend would refuse as an egress proxy. */
export function invalidEgress(text: string): boolean {
  const egress = text.trim()
  return egress !== '' && !EGRESS_PATTERN.test(egress)
}

/** The i18n key explaining a rejection reason; unknown reasons stay as is. */
export function rejectionLabelKey(reason: string): string {
  return KEY_REJECTION_LABEL_KEYS[reason] ?? reason
}
