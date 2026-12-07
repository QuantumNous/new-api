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
import { Plus, RefreshCw } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Button } from '@/components/ui/button'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { AddKeysDialog } from '@/features/vendor-keys/components/add-keys-dialog'
import { useDebounce } from '@/hooks/use-debounce'

import { DeleteQuotaGroupDialog } from './components/delete-quota-group-dialog'
import { EditKeyLimitsDialog } from './components/edit-key-limits-dialog'
import {
  QuotaGroupDialog,
  type QuotaGroupDialogTarget,
} from './components/quota-group-dialog'
import { QuotaGroupKeysDialog } from './components/quota-group-keys-dialog'
import { QuotaGroupsPanel } from './components/quota-groups-panel'
import { SupplierKeysFiltersBar } from './components/supplier-keys-filters'
import { SupplierKeysPagination } from './components/supplier-keys-pagination'
import { SupplierKeysSummaryPanel } from './components/supplier-keys-summary'
import { SupplierKeysTable } from './components/supplier-keys-table'
import { SUPPLIER_KEYS_PAGE_SIZE } from './constants'
import {
  useInvalidateSupplierQuota,
  useQuotaGroupsQuery,
} from './hooks/use-quota-groups'
import {
  usePoolSuppliersQuery,
  useSupplierKeysQuery,
} from './hooks/use-supplier-keys'
import { supplierLabel } from './lib/supplier-label'
import type { QuotaGroup, SupplierKey, SupplierKeysFilters } from './types'

type FilterState = Omit<SupplierKeysFilters, 'keyword'>

type PageTab = 'keys' | 'quota-groups'

const INITIAL_FILTERS: FilterState = { includeRemoved: false }

/**
 * Admin view of every supplier's keys and quota groups. An admin adds keys
 * for any supplier, changes a key's limits, quota group and egress proxy, and
 * manages the groups here; enabling and removing keys still go through the
 * Channels page.
 */
export function SupplierKeys() {
  const { t } = useTranslation()
  const invalidate = useInvalidateSupplierQuota()
  const [tab, setTab] = useState<PageTab>('keys')
  const [filterState, setFilterState] = useState<FilterState>(INITIAL_FILTERS)
  const [keywordInput, setKeywordInput] = useState('')
  const [page, setPage] = useState(1)
  const [editingKey, setEditingKey] = useState<SupplierKey | null>(null)
  const [groupTarget, setGroupTarget] = useState<QuotaGroupDialogTarget | null>(
    null
  )
  const [deletingGroup, setDeletingGroup] = useState<QuotaGroup | null>(null)
  const [keysGroup, setKeysGroup] = useState<QuotaGroup | null>(null)
  const [adding, setAdding] = useState(false)
  const [addingSupplierId, setAddingSupplierId] = useState(0)
  const keyword = useDebounce(keywordInput, 300)
  const filters = useMemo<SupplierKeysFilters>(
    () => ({ ...filterState, keyword }),
    [filterState, keyword]
  )
  const suppliersQuery = usePoolSuppliersQuery()
  const suppliers = suppliersQuery.data ?? []
  const keysQuery = useSupplierKeysQuery(filters, page)
  const addingGroupsQuery = useQuotaGroupsQuery(
    addingSupplierId,
    adding && addingSupplierId > 0
  )
  const addKeysSuppliers = suppliers.map((supplier) => ({
    id: supplier.id,
    label: supplierLabel(supplier.code, supplier.name),
    isInternal: supplier.is_internal === true,
  }))
  const data = keysQuery.data

  const changeFilters = (next: Partial<FilterState>) => {
    setFilterState((current) => ({ ...current, ...next }))
    setPage(1)
  }

  const changeKeyword = (value: string) => {
    setKeywordInput(value)
    setPage(1)
  }

  // Shows one key by id, with every other filter dropped. A duplicate is
  // always a listed key, so hiding removed keys does not hide it.
  const locateKey = (channelId: number) => {
    setTab('keys')
    setFilterState(INITIAL_FILTERS)
    changeKeyword(String(channelId))
  }

  return (
    <>
      <SectionPageLayout>
        <SectionPageLayout.Title>{t('Supplier Keys')}</SectionPageLayout.Title>
        <SectionPageLayout.Actions>
          <Button
            variant='outline'
            onClick={() => void invalidate()}
            disabled={keysQuery.isFetching}
          >
            <RefreshCw
              className={
                keysQuery.isFetching ? 'size-4 animate-spin' : 'size-4'
              }
            />
            {t('Refresh')}
          </Button>
          <Button onClick={() => setAdding(true)}>
            <Plus className='size-4' />
            {t('Add Key')}
          </Button>
        </SectionPageLayout.Actions>
        <SectionPageLayout.Content>
          <Tabs value={tab} onValueChange={(value) => setTab(value as PageTab)}>
            <TabsList>
              <TabsTrigger value='keys'>
                {t('Keys', { context: 'tab' })}
              </TabsTrigger>
              <TabsTrigger value='quota-groups'>
                {t('Quota Groups')}
              </TabsTrigger>
            </TabsList>
            <TabsContent value='keys'>
              <div className='flex flex-col gap-4'>
                <SupplierKeysFiltersBar
                  filters={filters}
                  keywordInput={keywordInput}
                  suppliers={suppliers}
                  onFiltersChange={changeFilters}
                  onKeywordInputChange={changeKeyword}
                />
                <SupplierKeysSummaryPanel
                  summary={data?.summary}
                  showSuppliers={!filters.supplierId}
                  onSelectSupplier={(supplierId) =>
                    changeFilters({ supplierId })
                  }
                />
                <SupplierKeysTable
                  keys={data?.items ?? []}
                  isLoading={keysQuery.isLoading}
                  onEditLimits={setEditingKey}
                />
                <SupplierKeysPagination
                  page={page}
                  pageSize={SUPPLIER_KEYS_PAGE_SIZE}
                  total={data?.total ?? 0}
                  onPageChange={setPage}
                />
              </div>
            </TabsContent>
            <TabsContent value='quota-groups'>
              {/* Rendered only while open, so its queries run only then. */}
              {tab === 'quota-groups' && (
                <QuotaGroupsPanel
                  supplierId={filters.supplierId}
                  suppliers={suppliers}
                  onSupplierChange={(supplierId) =>
                    changeFilters({ supplierId })
                  }
                  onCreate={(supplier) =>
                    setGroupTarget({ mode: 'create', supplier })
                  }
                  onEdit={(group) =>
                    setGroupTarget({
                      mode: 'edit',
                      group,
                      supplier: suppliers.find(
                        (item) => item.id === group.supplier_id
                      ),
                    })
                  }
                  onManageKeys={setKeysGroup}
                  onDelete={setDeletingGroup}
                />
              )}
            </TabsContent>
          </Tabs>
        </SectionPageLayout.Content>
      </SectionPageLayout>
      {/* Dialogs sit outside SectionPageLayout: it renders only its slots and drops other children. */}
      <AddKeysDialog
        open={adding}
        onOpenChange={setAdding}
        onAdded={() => void invalidate()}
        onLocate={locateKey}
        admin={{
          suppliers: addKeysSuppliers,
          quotaGroups:
            addingSupplierId > 0 ? (addingGroupsQuery.data ?? []) : [],
          onSupplierChange: setAddingSupplierId,
        }}
      />
      <EditKeyLimitsDialog
        supplierKey={editingKey}
        onOpenChange={(open) => {
          if (!open) setEditingKey(null)
        }}
        onSaved={() => void invalidate()}
      />
      <QuotaGroupDialog
        target={groupTarget}
        onOpenChange={(open) => {
          if (!open) setGroupTarget(null)
        }}
        onSaved={() => void invalidate()}
      />
      <DeleteQuotaGroupDialog
        group={deletingGroup}
        onOpenChange={(open) => {
          if (!open) setDeletingGroup(null)
        }}
        onDeleted={() => void invalidate()}
      />
      <QuotaGroupKeysDialog
        group={keysGroup}
        onOpenChange={(open) => {
          if (!open) setKeysGroup(null)
        }}
        onSaved={() => void invalidate()}
      />
    </>
  )
}
