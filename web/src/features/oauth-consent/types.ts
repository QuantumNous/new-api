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
export interface OAuth2AuthorizeSearch {
  response_type?: string
  client_id?: string
  redirect_uri?: string
  code_challenge?: string
  code_challenge_method?: string
  scope?: string
  state?: string
  [key: string]: unknown
}

export interface OAuth2AuthorizeData {
  client: {
    id: string
    name: string
  }
  redirect_uri: string
  scopes: string[]
  state?: string
  defaults: {
    token_name: string
    token_group: string
    default_expire_days: number
    allow_never_expire: boolean
  }
}

export interface OAuth2AuthorizeResponse {
  success: boolean
  message?: string
  data?: OAuth2AuthorizeData
}

export interface OAuth2DecisionToken {
  name: string
  group: string
  expired_time: number
}

export interface OAuth2DecisionRequest {
  decision: 'approve' | 'deny'
  response_type: string
  client_id: string
  redirect_uri: string
  code_challenge: string
  code_challenge_method: string
  scope: string
  state: string
  token?: OAuth2DecisionToken
}

export interface OAuth2DecisionResponse {
  success: boolean
  message?: string
  data?: {
    redirect_url?: string
  }
}

export interface OAuth2ErrorInfo {
  message?: string
  redirectUrl?: string
}
