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
import { z } from 'zod'

import type { OAuth2AuthorizeData } from '../types'

export const EXPIRY_PRESETS = [
  { value: '7d', days: 7, labelKey: '7 days' },
  { value: '30d', days: 30, labelKey: '30 days' },
  { value: '90d', days: 90, labelKey: '90 days' },
  { value: '1y', days: 365, labelKey: '1 year' },
  { value: 'never', days: 0, labelKey: 'Never' },
  { value: 'custom', days: 0, labelKey: 'Custom' },
] as const

export type OAuthConsentExpiry = (typeof EXPIRY_PRESETS)[number]['value']

const DAY_SECONDS = 24 * 60 * 60

export function getOAuthConsentSchema(t: TFunction, allowNeverExpire: boolean) {
  return z
    .object({
      name: z
        .string()
        .trim()
        .min(1, t('Token name must be between 1 and 50 characters'))
        .refine((value) => [...value].length <= 50, {
          message: t('Token name must be between 1 and 50 characters'),
        }),
      group: z.string().refine((value) => value !== 'auto', {
        message: t('Auto group is not supported for OAuth authorization'),
      }),
      expiry: z.enum(['7d', '30d', '90d', '1y', 'never', 'custom']),
      customExpiresAt: z.date().optional(),
    })
    .superRefine((values, ctx) => {
      if (!allowNeverExpire && values.expiry === 'never') {
        ctx.addIssue({
          code: 'custom',
          path: ['expiry'],
          message: t(
            'Never-expiring API keys are disabled by the administrator'
          ),
        })
      }
      if (
        values.expiry === 'custom' &&
        (!values.customExpiresAt ||
          values.customExpiresAt.getTime() <= Date.now())
      ) {
        ctx.addIssue({
          code: 'custom',
          path: ['customExpiresAt'],
          message: t('Token expiration must be in the future'),
        })
      }
    })
}

export type OAuthConsentFormValues = z.infer<
  ReturnType<typeof getOAuthConsentSchema>
>

export function getExpiryPresets(allowNeverExpire: boolean) {
  return EXPIRY_PRESETS.filter(
    (option) => allowNeverExpire || option.value !== 'never'
  )
}

export function resolveInitialExpiry(
  days: number,
  allowNeverExpire: boolean
): Pick<OAuthConsentFormValues, 'expiry' | 'customExpiresAt'> {
  const safeDays = Number.isFinite(days) ? Math.max(0, Math.trunc(days)) : 0
  if (safeDays === 0) {
    if (allowNeverExpire) return { expiry: 'never' }
    return {
      expiry: 'custom',
      customExpiresAt: new Date(Date.now() + 30 * DAY_SECONDS * 1000),
    }
  }
  const preset = EXPIRY_PRESETS.find(
    (option) =>
      option.days === safeDays &&
      option.value !== 'never' &&
      option.value !== 'custom'
  )
  if (preset) return { expiry: preset.value }
  return {
    expiry: 'custom',
    customExpiresAt: new Date(Date.now() + safeDays * DAY_SECONDS * 1000),
  }
}

export function buildOAuthConsentDefaults(
  defaults: OAuth2AuthorizeData['defaults']
): OAuthConsentFormValues {
  return {
    name: defaults.token_name,
    group: defaults.token_group === 'auto' ? '' : defaults.token_group,
    ...resolveInitialExpiry(
      defaults.default_expire_days,
      defaults.allow_never_expire
    ),
  }
}

export function resolveExpiredTime(
  values: Pick<OAuthConsentFormValues, 'expiry' | 'customExpiresAt'>
): number {
  if (values.expiry === 'never') return -1
  if (values.expiry === 'custom') {
    return Math.floor((values.customExpiresAt?.getTime() ?? 0) / 1000)
  }
  const days =
    EXPIRY_PRESETS.find((option) => option.value === values.expiry)?.days ?? 0
  return Math.floor(Date.now() / 1000) + days * DAY_SECONDS
}

export function buildDecisionBase(
  searchStr: string,
  data: OAuth2AuthorizeData
) {
  const params = new URLSearchParams(
    searchStr.startsWith('?') ? searchStr.slice(1) : searchStr
  )
  return {
    response_type: params.get('response_type') ?? '',
    client_id: params.get('client_id') ?? data.client.id,
    redirect_uri: params.get('redirect_uri') ?? data.redirect_uri,
    code_challenge: params.get('code_challenge') ?? '',
    code_challenge_method: params.get('code_challenge_method') ?? '',
    scope: params.get('scope') ?? data.scopes.join(' '),
    state: params.get('state') ?? data.state ?? '',
  }
}

const SCOPE_LABEL_KEYS: Record<string, string> = {
  openid: 'Verify your identity',
  profile: 'Read your profile information',
  email: 'Read your email address',
}

export function getScopeLabel(t: TFunction, scope: string): string {
  const key = SCOPE_LABEL_KEYS[scope]
  return key ? t(key, { defaultValue: scope }) : scope
}
