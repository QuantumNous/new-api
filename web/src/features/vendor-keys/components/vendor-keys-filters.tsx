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
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'

import { POOL_STATUS_CONFIG } from '../constants'
import type { PoolStatus, VendorKeysFilters } from '../types'

const POOL_STATUSES = Object.keys(POOL_STATUS_CONFIG) as PoolStatus[]

type VendorKeysFiltersBarProps = {
  filters: Omit<VendorKeysFilters, 'keyword'>
  /** The keyword as typed; the list follows it after a debounce. */
  keywordInput: string
  onFiltersChange: (next: Omit<VendorKeysFilters, 'keyword'>) => void
  onKeywordInputChange: (value: string) => void
}

function enabledValue(enabled: boolean | undefined): string {
  if (enabled === undefined) return ''
  return enabled ? 'enabled' : 'disabled'
}

export function VendorKeysFiltersBar(props: VendorKeysFiltersBarProps) {
  const { t } = useTranslation()
  const { filters } = props

  return (
    <div className='flex flex-wrap items-center gap-2'>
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
      <NativeSelect
        aria-label={t('Enabled')}
        value={enabledValue(filters.enabled)}
        onChange={(event) => {
          const value = event.target.value
          props.onFiltersChange({
            enabled: value === '' ? undefined : value === 'enabled',
          })
        }}
      >
        <NativeSelectOption value=''>
          {t('Enabled or disabled')}
        </NativeSelectOption>
        <NativeSelectOption value='enabled'>{t('Enabled')}</NativeSelectOption>
        <NativeSelectOption value='disabled'>
          {t('Disabled')}
        </NativeSelectOption>
      </NativeSelect>
      <Input
        className='w-56'
        aria-label={t('Search by name or ID')}
        placeholder={t('Search by name or ID')}
        value={props.keywordInput}
        onChange={(event) => props.onKeywordInputChange(event.target.value)}
      />
    </div>
  )
}
