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
import { useQuery } from '@tanstack/react-query'

import { listPoolSuppliers } from '@/features/supplier-keys/api'
import { supplierLabel } from '@/features/supplier-keys/lib/supplier-label'

import type { PoolLogOption, PoolLogScope } from '../types'

/** Options of the admin supplier filter (none for vendors). */
export function useSupplierOptions(scope: PoolLogScope): PoolLogOption[] {
  const { data } = useQuery({
    queryKey: ['pool-request-logs-suppliers'],
    queryFn: async () => {
      const suppliers = await listPoolSuppliers()
      return suppliers.map((supplier) => ({
        value: String(supplier.id),
        label: supplierLabel(supplier.code, supplier.name),
      }))
    },
    enabled: scope === 'admin',
    meta: { errorToast: false },
  })
  return data ?? []
}
