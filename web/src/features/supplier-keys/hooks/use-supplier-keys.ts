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
  keepPreviousData,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import { useCallback } from 'react'

import { listPoolSuppliers, listSupplierKeys } from '../api'
import {
  POOL_SUPPLIERS_QUERY_KEY,
  SUPPLIER_KEYS_PAGE_SIZE,
  SUPPLIER_KEYS_QUERY_KEY,
} from '../constants'
import type { SupplierKeysFilters } from '../types'

export function useSupplierKeysQuery(
  filters: SupplierKeysFilters,
  page: number,
  pageSize = SUPPLIER_KEYS_PAGE_SIZE
) {
  return useQuery({
    queryKey: [...SUPPLIER_KEYS_QUERY_KEY, filters, page, pageSize],
    queryFn: () => listSupplierKeys(filters, page, pageSize),
    placeholderData: keepPreviousData,
  })
}

export function usePoolSuppliersQuery() {
  return useQuery({
    queryKey: POOL_SUPPLIERS_QUERY_KEY,
    queryFn: listPoolSuppliers,
  })
}

export function useInvalidatePoolSuppliers() {
  const queryClient = useQueryClient()
  return useCallback(
    () => queryClient.invalidateQueries({ queryKey: POOL_SUPPLIERS_QUERY_KEY }),
    [queryClient]
  )
}
