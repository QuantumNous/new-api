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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback } from 'react'

import { listAllSupplierKeys, listQuotaGroups } from '../api'
import {
  QUOTA_GROUPS_QUERY_KEY,
  SUPPLIER_ALL_KEYS_QUERY_KEY,
  SUPPLIER_KEYS_QUERY_KEY,
} from '../constants'

/** One supplier's groups, or every supplier's when supplierId is unset. */
export function useQuotaGroupsQuery(supplierId?: number, enabled = true) {
  return useQuery({
    queryKey: [...QUOTA_GROUPS_QUERY_KEY, supplierId ?? 0],
    queryFn: () => listQuotaGroups(supplierId),
    enabled,
  })
}

export function useAllSupplierKeysQuery(supplierId: number, enabled = true) {
  return useQuery({
    queryKey: [...SUPPLIER_ALL_KEYS_QUERY_KEY, supplierId],
    queryFn: () => listAllSupplierKeys(supplierId),
    enabled: enabled && supplierId > 0,
  })
}

/** After any change: keys show their group, groups their key count. */
export function useInvalidateSupplierQuota() {
  const queryClient = useQueryClient()
  return useCallback(
    () =>
      Promise.all(
        [
          SUPPLIER_KEYS_QUERY_KEY,
          QUOTA_GROUPS_QUERY_KEY,
          SUPPLIER_ALL_KEYS_QUERY_KEY,
        ].map((queryKey) => queryClient.invalidateQueries({ queryKey }))
      ),
    [queryClient]
  )
}
