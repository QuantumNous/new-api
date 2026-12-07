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
export const SUPPLIER_KEYS_QUERY_KEY = ['supplier-keys'] as const
export const POOL_SUPPLIERS_QUERY_KEY = ['pool-suppliers'] as const

export const SUPPLIER_KEYS_PAGE_SIZE = 50
export const QUOTA_GROUPS_QUERY_KEY = ['supplier-quota-groups'] as const
export const SUPPLIER_ALL_KEYS_QUERY_KEY = ['supplier-all-keys'] as const

/** The backend caps page_size at 100 (common.GetPageQuery). */
export const MAX_PAGE_SIZE = 100

export const QUOTA_GROUP_STATUS = { ENABLED: 1, DISABLED: 2 } as const

export const QUOTA_GROUP_CLOUD_TYPES = [
  'aws',
  'azure',
  'gcp',
  'anthropic',
  'vercel',
  'openrouter',
] as const

export const AWS_API_TYPES = ['invoke_model', 'mantle'] as const

/** Region of a group that admits keys of any region. */
export const ANY_REGION = '*'
