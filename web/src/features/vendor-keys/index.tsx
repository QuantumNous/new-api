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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Button } from '@/components/ui/button'

import { AddKeysDialog } from './components/add-keys-dialog'
import { BulkStatusBar } from './components/bulk-status-bar'
import { EditKeyDialog } from './components/edit-key-dialog'
import { RemoveKeyDialog } from './components/remove-key-dialog'
import { VendorKeysTable } from './components/vendor-keys-table'
import { VendorSummaryCards } from './components/vendor-summary-cards'
import { CHANNEL_STATUS } from './constants'
import {
  useInvalidateVendorKeys,
  useSetVendorKeysStatus,
  useVendorKeysQuery,
  useVendorSummaryQuery,
  VENDOR_KEYS_PAGE_SIZE,
} from './hooks/use-vendor-keys'
import type { VendorKey } from './types'

export function VendorKeys() {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const keysQuery = useVendorKeysQuery(page)
  const summaryQuery = useVendorSummaryQuery()
  const invalidate = useInvalidateVendorKeys()
  const statusMutation = useSetVendorKeysStatus()
  const [selectedIds, setSelectedIds] = useState<Set<number>>(new Set())
  const [addOpen, setAddOpen] = useState(false)
  const [removing, setRemoving] = useState<VendorKey | null>(null)
  const [editing, setEditing] = useState<VendorKey | null>(null)
  const keys = keysQuery.data?.items ?? []
  const total = keysQuery.data?.total ?? 0
  const pageCount = Math.max(1, Math.ceil(total / VENDOR_KEYS_PAGE_SIZE))
  const pendingIds = new Set(
    statusMutation.isPending ? (statusMutation.variables?.ids ?? []) : []
  )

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
      <SectionPageLayout fixedContent>
        <SectionPageLayout.Title>{t('My Keys')}</SectionPageLayout.Title>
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
          <Button onClick={() => setAddOpen(true)}>
            <Plus className='size-4' />
            {t('Add Key')}
          </Button>
        </SectionPageLayout.Actions>
        <SectionPageLayout.Content>
          <div className='flex flex-col gap-4'>
            <VendorSummaryCards
              summary={summaryQuery.data}
              isLoading={summaryQuery.isLoading}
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
        </SectionPageLayout.Content>
      </SectionPageLayout>
      {/* Dialogs sit outside SectionPageLayout: it renders only its slots and drops other children. */}
      <AddKeysDialog
        open={addOpen}
        onOpenChange={setAddOpen}
        onAdded={() => void invalidate()}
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
    </>
  )
}
