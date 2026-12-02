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
import { Plus } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'

import { useQuotaGroupsQuery } from '../hooks/use-quota-groups'
import { supplierLabel } from '../lib/supplier-label'
import type { QuotaGroup, Supplier } from '../types'
import { QuotaGroupsTable } from './quota-groups-table'

type QuotaGroupsPanelProps = {
  supplierId: number | undefined
  suppliers: Supplier[]
  onSupplierChange: (supplierId: number | undefined) => void
  onCreate: (supplier: Supplier) => void
  onEdit: (group: QuotaGroup) => void
  onManageKeys: (group: QuotaGroup) => void
  onDelete: (group: QuotaGroup) => void
}

/** The Quota Groups tab: one supplier's groups, or every supplier's. */
export function QuotaGroupsPanel(props: QuotaGroupsPanelProps) {
  const { t } = useTranslation()
  const groupsQuery = useQuotaGroupsQuery(props.supplierId)
  const supplier = props.suppliers.find((item) => item.id === props.supplierId)

  return (
    <div className='flex flex-col gap-4'>
      <div className='flex flex-wrap items-center gap-2'>
        <NativeSelect
          aria-label={t('Supplier')}
          value={props.supplierId ? String(props.supplierId) : ''}
          onChange={(event) => {
            const id = Number(event.target.value)
            props.onSupplierChange(id > 0 ? id : undefined)
          }}
        >
          <NativeSelectOption value=''>{t('All suppliers')}</NativeSelectOption>
          {props.suppliers.map((item) => (
            <NativeSelectOption key={item.id} value={String(item.id)}>
              {supplierLabel(item.code, item.name)}
            </NativeSelectOption>
          ))}
        </NativeSelect>
        <Button
          disabled={!supplier}
          onClick={() => supplier && props.onCreate(supplier)}
        >
          <Plus className='size-4' />
          {t('New quota group')}
        </Button>
        {!supplier && (
          <span className='text-muted-foreground text-xs'>
            {t('Pick a supplier to create a quota group.')}
          </span>
        )}
      </div>
      {groupsQuery.isError && (
        <p className='text-destructive text-sm'>
          {groupsQuery.error.message || t('Failed to load quota groups')}
        </p>
      )}
      <QuotaGroupsTable
        groups={groupsQuery.data ?? []}
        suppliers={props.suppliers}
        showSupplier={!props.supplierId}
        isLoading={groupsQuery.isLoading}
        onEdit={props.onEdit}
        onManageKeys={props.onManageKeys}
        onDelete={props.onDelete}
      />
    </div>
  )
}
