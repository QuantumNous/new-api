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
import { useDebounce } from '@/hooks/use-debounce'

import { AddKeysDialog } from './components/add-keys-dialog'
import { BulkStatusBar } from './components/bulk-status-bar'
import { DeleteQuotaGroupDialog } from './components/delete-quota-group-dialog'
import { EditKeyDialog } from './components/edit-key-dialog'
import {
  QuotaGroupDialog,
  type QuotaGroupDialogTarget,
} from './components/quota-group-dialog'
import { QuotaGroupKeysDialog } from './components/quota-group-keys-dialog'
import { QuotaGroupsTable } from './components/quota-groups-table'
import { RemoveKeyDialog } from './components/remove-key-dialog'
import { VendorKeysFiltersBar } from './components/vendor-keys-filters'
import { VendorKeysTable } from './components/vendor-keys-table'
import { VendorSummaryCards } from './components/vendor-summary-cards'
import { CHANNEL_STATUS } from './constants'
import {
  useInvalidateVendorKeys,
  useInvalidateVendorQuotaGroups,
  useSetVendorKeysStatus,
  useVendorKeysQuery,
  useVendorQuotaGroupsQuery,
  useVendorSummaryQuery,
  VENDOR_KEYS_PAGE_SIZE,
} from './hooks/use-vendor-keys'
import type { VendorKey, VendorKeysFilters, VendorQuotaGroup } from './types'

type MyKeysTab = 'keys' | 'groups'

type FilterState = Omit<VendorKeysFilters, 'keyword'>

export function VendorKeys() {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const [filterState, setFilterState] = useState<FilterState>({})
  const [keywordInput, setKeywordInput] = useState('')
  const keyword = useDebounce(keywordInput, 300).trim()
  const filters = useMemo<VendorKeysFilters>(
    () => ({ ...filterState, keyword: keyword || undefined }),
    [filterState, keyword]
  )
  const filtered =
    filters.poolStatus !== undefined ||
    filters.enabled !== undefined ||
    filters.keyword !== undefined
  const keysQuery = useVendorKeysQuery(page, filters)
  const summaryQuery = useVendorSummaryQuery()
  const invalidate = useInvalidateVendorKeys()
  const statusMutation = useSetVendorKeysStatus()
  const [selectedIds, setSelectedIds] = useState<Set<number>>(new Set())
  const [addOpen, setAddOpen] = useState(false)
  const [removing, setRemoving] = useState<VendorKey | null>(null)
  const [editing, setEditing] = useState<VendorKey | null>(null)
  const [tab, setTab] = useState<MyKeysTab>('keys')
  const groupsQuery = useVendorQuotaGroupsQuery(tab === 'groups')
  const invalidateGroups = useInvalidateVendorQuotaGroups()
  const [groupTarget, setGroupTarget] = useState<QuotaGroupDialogTarget>(null)
  const [deletingGroup, setDeletingGroup] = useState<VendorQuotaGroup | null>(
    null
  )
  const [groupKeys, setGroupKeys] = useState<VendorQuotaGroup | null>(null)
  const keys = keysQuery.data?.items ?? []
  const total = keysQuery.data?.total ?? 0
  const pageCount = Math.max(1, Math.ceil(total / VENDOR_KEYS_PAGE_SIZE))
  const pendingIds = new Set(
    statusMutation.isPending ? (statusMutation.variables?.ids ?? []) : []
  )

  // A changed filter starts from page 1 and drops the selection: a batch
  // action must not reach keys the list no longer shows.
  const changeFilters = (next: Partial<FilterState>) => {
    setFilterState((current) => ({ ...current, ...next }))
    setPage(1)
    setSelectedIds(new Set())
  }

  const changeKeyword = (value: string) => {
    setKeywordInput(value)
    setPage(1)
    setSelectedIds(new Set())
  }

  // Shows one key by id: the search matches the id, every other filter is
  // dropped so the key cannot be hidden by one.
  const locateKey = (channelId: number) => {
    setTab('keys')
    setFilterState({})
    changeKeyword(String(channelId))
  }

  const setSelectedStatus = (status: number) => {
    statusMutation.mutate(
      { ids: [...selectedIds], status },
      { onSuccess: () => setSelectedIds(new Set()) }
    )
  }

  const toggleStatus = (key: VendorKey, enabled: boolean) => {
    statusMutation.mutate({
      ids: [key.id],
      status: enabled ? CHANNEL_STATUS.ENABLED : CHANNEL_STATUS.DISABLED,
    })
  }

  return (
    <>
      <SectionPageLayout>
        <SectionPageLayout.Title>{t('My Keys')}</SectionPageLayout.Title>
        <SectionPageLayout.Actions>
          {tab === 'keys' ? (
            <>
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
              <Button onClick={() => setAddOpen(true)}>
                <Plus className='size-4' />
                {t('Add Key')}
              </Button>
            </>
          ) : (
            <>
              <Button
                variant='outline'
                onClick={() => void invalidateGroups()}
                disabled={groupsQuery.isFetching}
              >
                <RefreshCw
                  className={
                    groupsQuery.isFetching ? 'size-4 animate-spin' : 'size-4'
                  }
                />
                {t('Refresh')}
              </Button>
              <Button onClick={() => setGroupTarget('new')}>
                <Plus className='size-4' />
                {t('New quota group')}
              </Button>
            </>
          )}
        </SectionPageLayout.Actions>
        <SectionPageLayout.Content>
          <Tabs
            value={tab}
            onValueChange={(value) => setTab(value as MyKeysTab)}
          >
            <TabsList>
              <TabsTrigger value='keys'>{t('Key list')}</TabsTrigger>
              <TabsTrigger value='groups'>{t('Quota Groups')}</TabsTrigger>
            </TabsList>
            <TabsContent value='keys'>
              <div className='flex flex-col gap-4'>
                <VendorSummaryCards
                  summary={summaryQuery.data}
                  isLoading={summaryQuery.isLoading}
                />
                <VendorKeysFiltersBar
                  filters={filterState}
                  keywordInput={keywordInput}
                  onFiltersChange={changeFilters}
                  onKeywordInputChange={changeKeyword}
                />
                <BulkStatusBar
                  count={selectedIds.size}
                  pending={statusMutation.isPending}
                  onEnable={() => setSelectedStatus(CHANNEL_STATUS.ENABLED)}
                  onDisable={() => setSelectedStatus(CHANNEL_STATUS.DISABLED)}
                  onClear={() => setSelectedIds(new Set())}
                />
                <VendorKeysTable
                  keys={keys}
                  isLoading={keysQuery.isLoading}
                  emptyText={
                    filtered ? t('No keys match the filters') : undefined
                  }
                  selectedIds={selectedIds}
                  onSelectedIdsChange={setSelectedIds}
                  statusPendingIds={pendingIds}
                  onToggleStatus={toggleStatus}
                  onEdit={setEditing}
                  onRemove={setRemoving}
                />
                {pageCount > 1 && (
                  <div className='flex items-center justify-end gap-2 text-sm'>
                    <span className='text-muted-foreground'>
                      {t('Page {{page}} of {{count}} · {{total}} keys', {
                        page,
                        count: pageCount,
                        total,
                      })}
                    </span>
                    <Button
                      size='sm'
                      variant='outline'
                      disabled={page <= 1}
                      onClick={() => setPage(page - 1)}
                    >
                      {t('Previous')}
                    </Button>
                    <Button
                      size='sm'
                      variant='outline'
                      disabled={page >= pageCount}
                      onClick={() => setPage(page + 1)}
                    >
                      {t('Next')}
                    </Button>
                  </div>
                )}
              </div>
            </TabsContent>
            <TabsContent value='groups'>
              <QuotaGroupsTable
                groups={groupsQuery.data ?? []}
                isLoading={groupsQuery.isLoading}
                onEdit={setGroupTarget}
                onDelete={setDeletingGroup}
                onManageKeys={setGroupKeys}
              />
            </TabsContent>
          </Tabs>
        </SectionPageLayout.Content>
      </SectionPageLayout>
      {/* Dialogs sit outside SectionPageLayout: it renders only its slots and drops other children. */}
      <AddKeysDialog
        open={addOpen}
        onOpenChange={setAddOpen}
        onAdded={() => void invalidate()}
        onLocate={locateKey}
      />
      <EditKeyDialog
        vendorKey={editing}
        onOpenChange={(open) => {
          if (!open) setEditing(null)
        }}
        onSaved={() => void invalidate()}
      />
      <RemoveKeyDialog
        vendorKey={removing}
        onOpenChange={(open) => {
          if (!open) setRemoving(null)
        }}
        onRemoved={() => void invalidate()}
      />
      <QuotaGroupDialog
        target={groupTarget}
        onOpenChange={(open) => {
          if (!open) setGroupTarget(null)
        }}
        onSaved={() => void invalidateGroups()}
      />
      <DeleteQuotaGroupDialog
        group={deletingGroup}
        onOpenChange={(open) => {
          if (!open) setDeletingGroup(null)
        }}
        onDeleted={() => void invalidateGroups()}
      />
      <QuotaGroupKeysDialog
        group={groupKeys}
        onOpenChange={(open) => {
          if (!open) setGroupKeys(null)
        }}
        onSaved={() => void invalidateGroups()}
      />
    </>
  )
}
