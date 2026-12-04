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
import type { TFunction } from 'i18next'

import type { MaaSOperation } from '@/features/maas-tenant/types'
import {
  getServerErrorSources,
  getServerErrorStatus,
} from '@/lib/server-error-message'

export const MAAS_ADMIN_PAGE_SIZE = 20

export const STANDARD_OPERATIONS: MaaSOperation[] = [
  'chat',
  'responses',
  'image.generate',
  'image.edit',
  'video.generate',
  'audio.synthesize',
  'audio.transcribe',
]

export const COMMON_PROTOCOLS = [
  'openai',
  'anthropic',
  'gemini',
  'openai-responses',
] as const

export type ProtocolPreset = (typeof COMMON_PROTOCOLS)[number] | 'custom'

export function isCommonProtocol(protocol: string): boolean {
  return (COMMON_PROTOCOLS as readonly string[]).includes(protocol)
}

export function isVersionConflictError(error: unknown): boolean {
  return (
    getServerErrorStatus(error) === 409 &&
    getServerErrorSources(error).some(
      (source) => source.code === 'version_conflict'
    )
  )
}

export function formatJsonString(raw: string): string {
  const trimmed = raw.trim()
  if (!trimmed) return ''
  try {
    return JSON.stringify(JSON.parse(trimmed), null, 2)
  } catch {
    return raw
  }
}

export function validateJsonObject(
  raw: string
): { ok: true; value: Record<string, unknown> } | { ok: false; reason: 'syntax' | 'not_object' } {
  try {
    const parsed: unknown = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return { ok: false, reason: 'not_object' }
    }
    return { ok: true, value: parsed as Record<string, unknown> }
  } catch {
    return { ok: false, reason: 'syntax' }
  }
}

export function getCatalogStatusLabel(t: TFunction, status: string): string {
  if (status === 'active') return t('Active')
  if (status === 'disabled') return t('Disabled')
  if (status === 'archived') return t('Archived')
  return status
}

export function getVisibilityLabel(t: TFunction, visibility: string): string {
  if (visibility === 'public') return t('Public')
  if (visibility === 'private') return t('Private')
  if (visibility === 'unlisted') return t('Unlisted')
  return visibility
}

export function getLifecycleLabel(t: TFunction, lifecycle: string): string {
  if (lifecycle === 'draft') return t('Draft')
  if (lifecycle === 'validated') return t('Validated')
  if (lifecycle === 'published') return t('Published')
  if (lifecycle === 'deprecated') return t('Deprecated')
  return lifecycle
}

export function getBindingStatusLabel(t: TFunction, status: string): string {
  if (status === 'active') return t('Active')
  if (status === 'disabled') return t('Disabled')
  return status
}

export function getVerificationResultLabel(
  t: TFunction,
  result: string
): string {
  if (result === 'passed') return t('Passed')
  if (result === 'failed') return t('Failed')
  return result
}

export function getEvidenceKindLabel(t: TFunction, kind: string): string {
  if (kind === 'manual_attestation') return t('Manual Attestation')
  if (kind === 'contract_test') return t('Contract Test')
  return kind
}
