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
import { useQueryClient } from '@tanstack/react-query'
import { RefreshCw } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Button } from '@/components/ui/button'
import { useDebounce } from '@/hooks/use-debounce'

import { SupplierKeysFiltersBar } from './components/supplier-keys-filters'
import { SupplierKeysPagination } from './components/supplier-keys-pagination'
import { SupplierKeysSummaryPanel } from './components/supplier-keys-summary'
import { SupplierKeysTable } from './components/supplier-keys-table'
import { SUPPLIER_KEYS_PAGE_SIZE, SUPPLIER_KEYS_QUERY_KEY } from './constants'
import {
  usePoolSuppliersQuery,
  useSupplierKeysQuery,
} from './hooks/use-supplier-keys'
import type { SupplierKeysFilters } from './types'

type FilterState = Omit<SupplierKeysFilters, 'keyword'>

const INITIAL_FILTERS: FilterState = { includeRemoved: false }

/**
 * Admin view of every supplier's keys: status and spend only. Changes to a
 * key still go through the Channels page.
 */
export function SupplierKeys() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [filterState, setFilterState] = useState<FilterState>(INITIAL_FILTERS)
  const [keywordInput, setKeywordInput] = useState('')
  const [page, setPage] = useState(1)
  const keyword = useDebounce(keywordInput, 300)
  const filters = useMemo<SupplierKeysFilters>(
    () => ({ ...filterState, keyword }),
    [filterState, keyword]
  )
  const suppliersQuery = usePoolSuppliersQuery()
  const keysQuery = useSupplierKeysQuery(filters, page)
  const data = keysQuery.data

  const changeFilters = (next: Partial<FilterState>) => {
    setFilterState((current) => ({ ...current, ...next }))
    setPage(1)
  }

  const changeKeyword = (value: string) => {
    setKeywordInput(value)
    setPage(1)
  }

  return (
    <SectionPageLayout fixedContent>
      <SectionPageLayout.Title>{t('Supplier Keys')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button
          variant='outline'
          onClick={() =>
            void queryClient.invalidateQueries({
              queryKey: SUPPLIER_KEYS_QUERY_KEY,
            })
          }
          disabled={keysQuery.isFetching}
        >
          <RefreshCw
            className={keysQuery.isFetching ? 'size-4 animate-spin' : 'size-4'}
          />
          {t('Refresh')}
        </Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='flex flex-col gap-4'>
          <SupplierKeysFiltersBar
            filters={filters}
            keywordInput={keywordInput}
            suppliers={suppliersQuery.data ?? []}
            onFiltersChange={changeFilters}
            onKeywordInputChange={changeKeyword}
          />
          <SupplierKeysSummaryPanel
            summary={data?.summary}
            showSuppliers={!filters.supplierId}
            onSelectSupplier={(supplierId) => changeFilters({ supplierId })}
          />
          <SupplierKeysTable
            keys={data?.items ?? []}
            isLoading={keysQuery.isLoading}
          />
          <SupplierKeysPagination
            page={page}
            pageSize={SUPPLIER_KEYS_PAGE_SIZE}
            total={data?.total ?? 0}
            onPageChange={setPage}
          />
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
