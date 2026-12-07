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
import { useTranslation } from 'react-i18next'

import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'
import { POOL_STATUS_CONFIG } from '@/features/vendor-keys/constants'
import type { PoolStatus } from '@/features/vendor-keys/types'

import { supplierLabel } from '../lib/supplier-label'
import type { Supplier, SupplierKeysFilters } from '../types'

const POOL_STATUSES = Object.keys(POOL_STATUS_CONFIG) as PoolStatus[]

type SupplierKeysFiltersBarProps = {
  filters: SupplierKeysFilters
  /** The keyword as typed; `filters.keyword` follows it after a debounce. */
  keywordInput: string
  suppliers: Supplier[]
  onFiltersChange: (next: Partial<Omit<SupplierKeysFilters, 'keyword'>>) => void
  onKeywordInputChange: (value: string) => void
}

export function SupplierKeysFiltersBar(props: SupplierKeysFiltersBarProps) {
  const { t } = useTranslation()
  const { filters } = props

  return (
    <div className='flex flex-wrap items-center gap-2'>
      <NativeSelect
        aria-label={t('Supplier')}
        value={filters.supplierId ? String(filters.supplierId) : ''}
        onChange={(event) => {
          const id = Number(event.target.value)
          props.onFiltersChange({ supplierId: id > 0 ? id : undefined })
        }}
      >
        <NativeSelectOption value=''>{t('All suppliers')}</NativeSelectOption>
        {props.suppliers.map((supplier) => (
          <NativeSelectOption key={supplier.id} value={String(supplier.id)}>
            {supplierLabel(supplier.code, supplier.name)}
            {supplier.is_internal ? ` · ${t('Internal')}` : ''}
          </NativeSelectOption>
        ))}
      </NativeSelect>
      <NativeSelect
        aria-label={t('Pool Status')}
        value={filters.poolStatus ?? ''}
        onChange={(event) => {
          const value = event.target.value as PoolStatus | ''
          props.onFiltersChange({ poolStatus: value || undefined })
        }}
      >
        <NativeSelectOption value=''>
          {t('All pool statuses')}
        </NativeSelectOption>
        {POOL_STATUSES.map((status) => (
          <NativeSelectOption key={status} value={status}>
            {t(POOL_STATUS_CONFIG[status].labelKey)}
          </NativeSelectOption>
        ))}
      </NativeSelect>
      <Input
        className='w-56'
        aria-label={t('Search by name or ID')}
        placeholder={t('Search by name or ID')}
        value={props.keywordInput}
        onChange={(event) => props.onKeywordInputChange(event.target.value)}
      />
      <div className='flex items-center gap-2'>
        <Switch
          id='supplier-keys-include-removed'
          checked={filters.includeRemoved}
          onCheckedChange={(checked) =>
            props.onFiltersChange({ includeRemoved: checked })
          }
        />
        <Label htmlFor='supplier-keys-include-removed'>
          {t('Include removed')}
        </Label>
      </div>
    </div>
  )
}
