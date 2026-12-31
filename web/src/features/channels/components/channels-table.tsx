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
import { getRouteApi } from '@tanstack/react-router'
import type {
  ColumnFiltersState,
  ExpandedState,
  OnChangeFn,
  SortingState,
  Row,
  ColumnDef,
} from '@tanstack/react-table'
import { Eye, EyeOff, RefreshCw } from 'lucide-react'
import { useState, useMemo, useEffect } from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'

import {
  DISABLED_ROW_DESKTOP,
  DISABLED_ROW_MOBILE,
  DataTablePage,
  useDebouncedColumnFilter,
  useDataTable,
  useDataTableViewMode,
} from '@/components/data-table'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { useMediaQuery } from '@/hooks'
import { useTableUrlState } from '@/hooks/use-table-url-state'
import { hasPermission } from '@/lib/admin-permissions'
import { requireServerSuccess } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import { getChannels, searchChannels, getGroups } from '../api'
import {
  DEFAULT_PAGE_SIZE,
  CHANNEL_STATUS,
  CHANNEL_STATUS_OPTIONS,
} from '../constants'
import { useChannelPriorityDrag } from '../hooks/use-channel-priority-drag'
import { useChannelPriorityOrder } from '../hooks/use-channel-priority-order'
import {
  channelsQueryKeys,
  aggregateChannelsByTag,
  getChannelTableRowId,
  isTagAggregateRow,
  getChannelTypeLabel,
} from '../lib'
import type { Channel, ChannelSortBy } from '../types'
import { ChannelCard } from './channel-card'
import { ChannelPriorityContext } from './channel-priority-context'
import {
  ChannelPriorityHandle,
  ChannelPriorityModeToggle,
  ChannelPriorityStatus,
} from './channel-priority-controls'
import { ChannelPriorityDropHint } from './channel-priority-drop-hint'
import { ChannelTypeLogo } from './channel-type-badge'
import { useChannelsColumns } from './channels-columns'
import { useChannels } from './channels-provider'
import { DataTableBulkActions } from './data-table-bulk-actions'
import { TagChannelsCardGrid } from './tag-channels-card-grid'

const route = getRouteApi('/_authenticated/channels/')
const CHANNELS_COLUMN_VISIBILITY_STORAGE_KEY = 'channels:column-visibility'
const CHANNELS_COLUMN_SIZING_STORAGE_KEY = 'channels:column-sizing'
const CHANNELS_VIEW_MODE_STORAGE_KEY = 'channels:view-mode'
const CHANNELS_STATUS_FILTER_STORAGE_KEY = 'channel-status-filter'
const CHANNELS_TAG_SINGLE_EXPAND_STORAGE_KEY = 'channels:tag-single-expand'

function applySingleExpand(
  previous: ExpandedState,
  next: ExpandedState
): ExpandedState {
  if (next === true) return next
  const prevKeys =
    previous === true
      ? new Set<string>()
      : new Set(
          Object.entries(previous)
            .filter(([, value]) => value)
            .map(([key]) => key)
        )
  const activeKeys = Object.entries(next)
    .filter(([, value]) => value)
    .map(([key]) => key)
  if (activeKeys.length <= 1) return next
  const newlyOpened = activeKeys.find((key) => !prevKeys.has(key))
  const kept = newlyOpened ?? activeKeys[0]
  return { [kept]: true }
}

const CHANNEL_SORTABLE_COLUMNS = new Set<ChannelSortBy>([
  'id',
  'name',
  'priority',
  'balance',
  'response_time',
  'test_time',
])

function isDisabledChannelRow(channel: Channel) {
  return (
    !isTagAggregateRow(channel) && channel.status !== CHANNEL_STATUS.ENABLED
  )
}

export function ChannelsTable() {
  const { t } = useTranslation()
  const {
    enableTagMode,
    sorting,
    setSorting,
    batchMode,
    sensitiveVisible,
    setSensitiveVisible,
    priorityActionContainer,
  } = useChannels()
  const isMobile = useMediaQuery('(max-width: 640px)')

  const idSort = sorting[0]?.id === 'id'

  // URL state management
  const {
    globalFilter,
    onGlobalFilterChange,
    columnFilters,
    onColumnFiltersChange,
    pagination,
    onPaginationChange,
    ensurePageInRange,
  } = useTableUrlState({
    search: route.useSearch(),
    navigate: route.useNavigate(),
    pagination: {
      defaultPage: 1,
      defaultPageSize: isMobile ? 10 : DEFAULT_PAGE_SIZE,
    },
    globalFilter: { enabled: true, key: 'filter' },
    columnFilters: [
      {
        columnId: 'status',
        searchKey: 'status',
        type: 'array',
        deserialize: (value) => {
          if (value !== undefined) return value
          const stored = localStorage.getItem(
            CHANNELS_STATUS_FILTER_STORAGE_KEY
          )
          return stored === 'enabled' || stored === 'disabled' ? [stored] : []
        },
      },
      { columnId: 'type', searchKey: 'type', type: 'array' },
      { columnId: 'group', searchKey: 'group', type: 'array' },
      { columnId: 'model', searchKey: 'model', type: 'string' },
    ],
  })

  const handleColumnFiltersChange: OnChangeFn<ColumnFiltersState> = (
    updater
  ) => {
    onColumnFiltersChange((previous) => {
      const next = typeof updater === 'function' ? updater(previous) : updater
      const status = next.find((f) => f.id === 'status')?.value as
        | string[]
        | undefined
      localStorage.setItem(
        CHANNELS_STATUS_FILTER_STORAGE_KEY,
        status?.[0] ?? 'all'
      )
      return next
    })
  }

  // Extract filters from column filters
  const statusFilter =
    (columnFilters.find((f) => f.id === 'status')?.value as string[]) || []
  const typeFilter = useMemo(
    () => (columnFilters.find((f) => f.id === 'type')?.value as string[]) || [],
    [columnFilters]
  )
  const groupFilter =
    (columnFilters.find((f) => f.id === 'group')?.value as string[]) || []
  const {
    value: modelFilter,
    inputValue: modelFilterInput,
    onChange: onModelFilterInputChange,
    onCompositionStart: onModelFilterCompositionStart,
    onCompositionEnd: onModelFilterCompositionEnd,
    resetInput: resetModelFilterInput,
  } = useDebouncedColumnFilter({
    columnFilters,
    columnId: 'model',
    onColumnFiltersChange,
  })

  // Determine whether to use search or regular list API
  const shouldSearch = Boolean(globalFilter?.trim() || modelFilter.trim())

  const sortParams = useMemo(() => {
    const activeSort = sorting[0]
    if (
      !activeSort ||
      !CHANNEL_SORTABLE_COLUMNS.has(activeSort.id as ChannelSortBy)
    ) {
      return {}
    }

    return {
      sort_by: activeSort.id as ChannelSortBy,
      sort_order: activeSort.desc ? 'desc' : 'asc',
    } as const
  }, [sorting])

  const handleSortingChange: OnChangeFn<SortingState> = (updater) => {
    setSorting(updater)
    if (pagination.pageIndex > 0) {
      onPaginationChange({ ...pagination, pageIndex: 0 })
    }
  }

  // Fetch groups for filter
  const { data: groupsData } = useQuery({
    queryKey: ['groups'],
    queryFn: async () => requireServerSuccess(await getGroups()),
  })

  const groupOptions = useMemo(
    () =>
      (groupsData?.data || []).map((g) => ({
        label: g,
        value: g,
      })),
    [groupsData]
  )

  // Fetch channels data
  // eslint-disable-next-line @tanstack/query/exhaustive-deps
  const { data, isLoading, isFetching, refetch } = useQuery({
    queryKey: channelsQueryKeys.list({
      keyword: globalFilter,
      model: modelFilter,
      group:
        groupFilter.length > 0 && !groupFilter.includes('all')
          ? groupFilter[0]
          : undefined,
      status:
        statusFilter.length > 0 && !statusFilter.includes('all')
          ? statusFilter[0]
          : undefined,
      type:
        typeFilter.length > 0 && !typeFilter.includes('all')
          ? Number(typeFilter[0])
          : undefined,
      tag_mode: enableTagMode,
      id_sort: idSort,
      ...sortParams,
      p: pagination.pageIndex + 1,
      page_size: pagination.pageSize,
    }),
    queryFn: async () => {
      if (shouldSearch) {
        return requireServerSuccess(
          await searchChannels({
            keyword: globalFilter,
            model: modelFilter,
            group:
              groupFilter.length > 0 && !groupFilter.includes('all')
                ? groupFilter[0]
                : undefined,
            status:
              statusFilter.length > 0 && !statusFilter.includes('all')
                ? statusFilter[0]
                : undefined,
            type:
              typeFilter.length > 0 && !typeFilter.includes('all')
                ? Number(typeFilter[0])
                : undefined,
            tag_mode: enableTagMode,
            id_sort: idSort,
            ...sortParams,
            p: pagination.pageIndex + 1,
            page_size: pagination.pageSize,
          })
        )
      } else {
        return requireServerSuccess(
          await getChannels({
            group:
              groupFilter.length > 0 && !groupFilter.includes('all')
                ? groupFilter[0]
                : undefined,
            status:
              statusFilter.length > 0 && !statusFilter.includes('all')
                ? statusFilter[0]
                : undefined,
            type:
              typeFilter.length > 0 && !typeFilter.includes('all')
                ? Number(typeFilter[0])
                : undefined,
            tag_mode: enableTagMode,
            id_sort: idSort,
            ...sortParams,
            p: pagination.pageIndex + 1,
            page_size: pagination.pageSize,
          })
        )
      }
    },
    placeholderData: (previousData) => previousData,
  })

  // Apply tag aggregation if tag mode is enabled
  const channels = useMemo(() => {
    const rawChannels = data?.data?.items || []

    if (enableTagMode && rawChannels.length > 0) {
      return aggregateChannelsByTag(rawChannels)
    }

    return rawChannels
  }, [data, enableTagMode])

  const totalCount = data?.data?.total || 0
  const typeCounts = data?.data?.type_counts

  const [viewMode, setViewMode] = useDataTableViewMode({
    storageKey: CHANNELS_VIEW_MODE_STORAGE_KEY,
    defaultMode: 'card',
  })
  const [singleExpand, setSingleExpand] = useState(() => {
    const stored = localStorage.getItem(CHANNELS_TAG_SINGLE_EXPAND_STORAGE_KEY)
    return stored === null ? true : stored === 'true'
  })
  const [expanded, setExpanded] = useState<ExpandedState>({})

  const handleExpandedChange: OnChangeFn<ExpandedState> = (updater) => {
    setExpanded((previous) => {
      const next = typeof updater === 'function' ? updater(previous) : updater
      if (!enableTagMode || !singleExpand) {
        return next
      }
      return applySingleExpand(previous, next)
    })
  }

  const handleSingleExpandChange = (next: boolean) => {
    setSingleExpand(next)
    localStorage.setItem(CHANNELS_TAG_SINGLE_EXPAND_STORAGE_KEY, String(next))
    if (next) {
      setExpanded((previous) => {
        if (previous === true) return {}
        const firstOpen = Object.entries(previous).find(([, value]) => value)
        return firstOpen ? { [firstOpen[0]]: true } : {}
      })
    }
  }
  const user = useAuthStore((state) => state.auth.user)
  const sortField = (sorting[0]?.id ??
    (idSort ? 'id' : 'priority')) as ChannelSortBy
  const sortDesc = sorting[0]?.desc ?? true
  const [reorderEnabled, setReorderEnabled] = useState(false)
  const canReorder =
    sortField === 'priority' &&
    !enableTagMode &&
    hasPermission(user, 'channel', 'write')
  const reorderActive = reorderEnabled && canReorder
  useEffect(() => {
    if (!canReorder) setReorderEnabled(false)
  }, [canReorder])
  const reorderScope = JSON.stringify([
    viewMode,
    reorderActive,
    sorting,
    idSort,
    enableTagMode,
    columnFilters,
    globalFilter,
    pagination,
    channels.map((channel) => [channel.id, channel.priority]),
  ])
  const priorityOrder = useChannelPriorityOrder({
    channels,
    desc: sortDesc,
    scope: reorderScope,
    enabled: reorderActive,
  })
  const drag = useChannelPriorityDrag({
    items: channels,
    desc: sortDesc,
    enabled: reorderActive && !priorityOrder.saving && !isFetching,
    scope: reorderScope,
    begin: priorityOrder.begin,
    select: priorityOrder.select,
    commit: priorityOrder.commit,
    cancel: priorityOrder.cancel,
    previewStore: priorityOrder.previewStore,
  })
  let dragReason: 'sort' | 'tag' | 'permission' | 'busy' | null = null
  if (sortField !== 'priority') dragReason = 'sort'
  else if (enableTagMode) dragReason = 'tag'
  else if (!hasPermission(user, 'channel', 'write')) dragReason = 'permission'
  else if (priorityOrder.saving || isFetching) dragReason = 'busy'

  const dragControls = useMemo(
    () => ({ reason: dragReason, start: drag.start, keyDown: drag.keyDown }),
    [dragReason, drag.start, drag.keyDown]
  )

  // Reuse the same handle cell in the table and channel cards.
  const baseColumns = useChannelsColumns({ enableSelection: batchMode })
  const columns = useMemo<ColumnDef<Channel>[]>(
    () =>
      reorderActive
        ? [
            {
              id: 'reorder',
              header: '',
              size: 40,
              minSize: 40,
              maxSize: 40,
              enableSorting: false,
              enableHiding: false,
              enableResizing: false,
              meta: { mobileHidden: true },
              cell: ({ row }) => <ChannelPriorityHandle id={row.original.id} />,
            },
            ...baseColumns,
          ]
        : baseColumns,
    [baseColumns, reorderActive]
  )

  // React Table instance
  const { table } = useDataTable({
    data: priorityOrder.items,
    columns,
    totalCount,
    sorting,
    initialColumnVisibility: {
      models: false,
      tag: false,
    },
    columnVisibilityStorageKey: CHANNELS_COLUMN_VISIBILITY_STORAGE_KEY,
    columnSizingStorageKey: isMobile
      ? false
      : CHANNELS_COLUMN_SIZING_STORAGE_KEY,
    columnFilters,
    pagination,
    globalFilter,
    expanded,
    enableRowSelection: batchMode
      ? (row: Row<Channel>) => !isTagAggregateRow(row.original)
      : false,
    onSortingChange: handleSortingChange,
    onColumnFiltersChange: handleColumnFiltersChange,
    onPaginationChange,
    onGlobalFilterChange,
    onExpandedChange: handleExpandedChange,
    getRowId: getChannelTableRowId,
    getSubRows: (row: Channel & { children?: Channel[] }) => row.children,
    manualPagination: true,
    manualSorting: true,
    manualFiltering: true,
    withExpandedRowModel: true,
    enableColumnResizing: !isMobile,
    ensurePageInRange,
  })

  useEffect(() => {
    if (!batchMode) {
      table.resetRowSelection()
    }
  }, [batchMode, table])

  // Prepare filter options from existing channel types only.
  const typeFilterOptions = useMemo(() => {
    const counts = typeCounts || {}
    const typeIds = Object.entries(counts)
      .map(([type, count]) => ({
        type: Number(type),
        count: Number(count) || 0,
      }))
      .filter((item) => item.type > 0 && item.count > 0)
      .sort((a, b) => {
        const labelA = t(getChannelTypeLabel(a.type))
        const labelB = t(getChannelTypeLabel(b.type))
        return labelA.localeCompare(labelB)
      })

    const selectedType = typeFilter.find((value) => value !== 'all')
    if (selectedType) {
      const selectedTypeId = Number(selectedType)
      const alreadyIncluded = typeIds.some(
        (item) => item.type === selectedTypeId
      )
      if (selectedTypeId > 0 && !alreadyIncluded) {
        typeIds.push({
          type: selectedTypeId,
          count: Number(counts[selectedType]) || 0,
        })
      }
    }

    const totalTypes = Object.values(counts).reduce(
      (sum, count) => sum + (Number(count) || 0),
      0
    )

    return [
      {
        label: 'All Types',
        value: 'all',
        count: totalTypes,
      },
      ...typeIds.map((item) => {
        return {
          label: getChannelTypeLabel(item.type),
          value: String(item.type),
          count: item.count,
          iconNode: <ChannelTypeLogo type={item.type} size={16} />,
        }
      }),
    ]
  }, [t, typeCounts, typeFilter])

  const groupFilterOptions = [
    { label: t('All Groups'), value: 'all' },
    ...groupOptions.map((option) => ({
      ...option,
      label: sensitiveVisible ? option.label : '••••',
    })),
  ]

  return (
    <ChannelPriorityContext.Provider value={dragControls}>
      {priorityActionContainer &&
        createPortal(
          <ChannelPriorityModeToggle
            active={reorderActive}
            viewMode={viewMode}
            reason={dragReason}
            onChange={() => setReorderEnabled((value) => !value)}
          />,
          priorityActionContainer
        )}
      <ChannelPriorityDropHint
        container={drag.feedbackContainer}
        order={priorityOrder}
        channels={channels}
      />
      <div
        ref={drag.root}
        role='region'
        aria-label={t('Channels')}
        {...drag.rootEvents}
        className='relative h-full min-h-0 data-[priority-dragging=true]:select-none data-[priority-dragging=true]:[&_[data-sortable-id]]:pointer-events-none'
      >
        <DataTablePage
          table={table}
          columns={columns}
          isLoading={isLoading}
          isFetching={isFetching}
          emptyTitle={t('No Channels Found')}
          emptyDescription={t(
            'No channels available. Create your first channel to get started.'
          )}
          skeletonKeyPrefix='channel-skeleton'
          enableCardView
          viewMode={viewMode}
          onViewModeChange={setViewMode}
          renderCard={(row, { isSelected }) => (
            <ChannelCard
              row={row}
              isSelected={isSelected}
              isExpanded={row.getIsExpanded()}
              reorderEnabled={reorderActive}
            />
          )}
          renderCardGrid={
            enableTagMode
              ? (gridProps) => (
                  <TagChannelsCardGrid
                    {...gridProps}
                    singleExpand={singleExpand}
                    onSingleExpandChange={handleSingleExpandChange}
                    onCollapseAll={() => setExpanded({})}
                  />
                )
              : undefined
          }
          cardGridClassName='grid grid-cols-1 gap-3 sm:gap-4 lg:grid-cols-3'
          applyHeaderSize
          afterTable={<ChannelPriorityStatus order={priorityOrder} />}
          toolbarProps={{
            collapsibleOnMobile: true,
            searchPlaceholder: t('Filter by name, ID, or key...'),
            searchDebounceMs: 500,
            onReset: () => {
              resetModelFilterInput()
            },
            additionalSearch: (
              <Input
                placeholder={t('Filter by model...')}
                value={modelFilterInput}
                onChange={onModelFilterInputChange}
                onCompositionStart={onModelFilterCompositionStart}
                onCompositionEnd={onModelFilterCompositionEnd}
                className='w-full sm:w-[150px] lg:w-[180px]'
              />
            ),
            filters: [
              {
                columnId: 'status',
                title: t('Status'),
                options: [...CHANNEL_STATUS_OPTIONS],
                singleSelect: true,
              },
              {
                columnId: 'type',
                title: t('Type'),
                options: typeFilterOptions,
                singleSelect: true,
              },
              {
                columnId: 'group',
                title: t('Group'),
                options: groupFilterOptions,
                singleSelect: true,
                translateOptionLabels: false,
              },
            ],
            preActions: (
              <>
                <Tooltip>
                  <TooltipTrigger
                    render={
                      <Button
                        variant='ghost'
                        size='icon'
                        onClick={() => setSensitiveVisible(!sensitiveVisible)}
                        aria-label={sensitiveVisible ? t('Hide') : t('Show')}
                        className='text-muted-foreground hover:text-foreground size-8'
                      />
                    }
                  >
                    {sensitiveVisible ? (
                      <Eye aria-hidden />
                    ) : (
                      <EyeOff aria-hidden />
                    )}
                  </TooltipTrigger>
                  <TooltipContent>
                    {sensitiveVisible ? t('Hide') : t('Show')}
                  </TooltipContent>
                </Tooltip>
                <Tooltip>
                  <TooltipTrigger
                    render={
                      <Button
                        variant='ghost'
                        size='icon'
                        onClick={() => void refetch()}
                        aria-label={t('Refresh')}
                        aria-busy={isFetching}
                        className='text-muted-foreground hover:text-foreground size-8'
                      />
                    }
                  >
                    <RefreshCw
                      aria-hidden
                      className={cn(isFetching && 'animate-spin')}
                    />
                  </TooltipTrigger>
                  <TooltipContent>{t('Refresh')}</TooltipContent>
                </Tooltip>
              </>
            ),
          }}
          getRowClassName={(row, { isMobile }) => {
            if (!isDisabledChannelRow(row.original)) {
              return undefined
            }
            if (isMobile) {
              return DISABLED_ROW_MOBILE
            }
            return DISABLED_ROW_DESKTOP
          }}
          bulkActions={
            batchMode ? <DataTableBulkActions table={table} /> : null
          }
        />
      </div>
    </ChannelPriorityContext.Provider>
  )
}
