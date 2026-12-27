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
import { api } from '@/lib/api'
import {
  getServerErrorMessage,
  getServerErrorSources,
  requireServerSuccess,
} from '@/lib/server-error-message'

import type {
  OAuth2AuthorizeData,
  OAuth2AuthorizeResponse,
  OAuth2DecisionRequest,
  OAuth2DecisionResponse,
  OAuth2ErrorInfo,
} from './types'

export async function getOAuth2Authorize(
  searchStr: string
): Promise<OAuth2AuthorizeData> {
  const res = await api.get<OAuth2AuthorizeResponse>(
    `/api/oauth2/authorize${searchStr}`,
    { skipErrorHandler: true }
  )
  requireServerSuccess(res.data)
  if (!res.data.data) {
    throw new Error('Authorization request is invalid')
  }
  return res.data.data
}

export async function submitOAuth2Decision(
  payload: OAuth2DecisionRequest
): Promise<string> {
  const res = await api.post<OAuth2DecisionResponse>(
    '/api/oauth2/authorize/decision',
    payload,
    { skipErrorHandler: true }
  )
  requireServerSuccess(res.data)
  const redirectUrl = res.data.data?.redirect_url
  if (!redirectUrl) {
    throw new Error('Invalid authorization decision')
  }
  return redirectUrl
}

export function getOAuth2ErrorInfo(error: unknown): OAuth2ErrorInfo {
  let redirectUrl: string | undefined
  for (const source of getServerErrorSources(error)) {
    const data = source.data
    if (!data || typeof data !== 'object') continue
    const candidate = (data as Record<string, unknown>).redirect_url
    if (typeof candidate === 'string' && candidate) {
      redirectUrl = candidate
      break
    }
  }
  return {
    message: getServerErrorMessage(error),
    redirectUrl,
  }
}
