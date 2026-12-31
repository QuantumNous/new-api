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
import {
  AlertCircle,
  CheckCircle2,
  ChevronDown,
  RefreshCw,
  Search,
  X,
} from 'lucide-react'
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { dotColorMap } from '@/components/status-badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import { Separator } from '@/components/ui/separator'
import { Spinner } from '@/components/ui/spinner'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { api, type ApiRequestConfig } from '@/lib/api'
import { getLobeIcon } from '@/lib/lobe-icon'
import {
  createServerError,
  getServerErrorMessage,
} from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

import {
  CHANNEL_STATUS,
  CHANNEL_STATUS_CONFIG,
  CHANNEL_TYPE_TASK_PLUGIN,
  MODEL_FETCHABLE_TYPES,
} from '../../constants'
import { useTagChannels } from '../../hooks/use-tag-channels'
import { useTaskPluginModelFetchSupport } from '../../hooks/use-task-plugin-option'
import { channelsQueryKeys, getChannelTypeIcon } from '../../lib'
import { parseChannelSettings } from '../../lib/channel-utils'
import { statusSortRank } from '../../lib/tag-summary'
import { normalizeModelList } from '../../lib/upstream-update-utils'
import type { Channel } from '../../types'
import { UpstreamModelSelection } from '../upstream-model-selection'
import {
  ScrollSafeTooltip,
  TruncatedText,
  WheelScrollGuard,
} from './tag-dialog-primitives'

// ============================================================================
// Constants & Types
// ============================================================================

const DETECT_CONCURRENCY = 4
const APPLY_CONCURRENCY = 4
const TOOLTIP_DELAY_MS = 100
const LEFT_GRID_COLS = 'grid-cols-[20px_minmax(0,1fr)_48px_48px]'

const upstreamRequestConfig = {
  skipBusinessError: true,
  skipErrorHandler: true,
} satisfies ApiRequestConfig

type DetectStatus =
  | 'detecting'
  | 'updates'
  | 'up-to-date'
  | 'failed'
  | 'unsupported'

type UpstreamChannelItem = {
  channel: Channel
  detectStatus: DetectStatus
  addModels: string[]
  removeModels: string[]
  error?: string
  applyError?: string
}

type ChannelSelection = {
  add: string[]
  remove: string[]
}

type UpstreamApiResponse<T> = {
  success: boolean
  message?: string
  data?: T
}

type DetectApiData = {
  add_models: string[] | null
  remove_models: string[] | null
}

type ApplyApiData = {
  added_models: string[] | null
  removed_models: string[] | null
  remaining_models: string[] | null
  remaining_remove_models: string[] | null
}

type TagUpstreamUpdateDialogProps = {
  tag: string
  onOpenChange: (open: boolean) => void
}

const EMPTY_SELECTION: ChannelSelection = { add: [], remove: [] }

// ============================================================================
// Pure Helpers
// ============================================================================

function sortTagChannels(channels: readonly Channel[]): Channel[] {
  return [...channels].sort((a, b) => {
    const rankDiff = statusSortRank(a.status) - statusSortRank(b.status)
    if (rankDiff !== 0) return rankDiff
    return a.id - b.id
  })
}

function isChannelModelDetectSupported(
  channel: Pick<Channel, 'type' | 'setting'>,
  options: {
    pluginSupport: ReadonlyMap<string, boolean> | undefined
    canBind: boolean
  }
): boolean {
  if (MODEL_FETCHABLE_TYPES.has(channel.type)) return true
  if (channel.type !== CHANNEL_TYPE_TASK_PLUGIN) return false
  const pluginKey = parseChannelSettings(channel.setting)?.task_plugin_key
  if (!pluginKey) return false
  if (!options.canBind || !options.pluginSupport) return true
  return options.pluginSupport.get(pluginKey) === true
}

async function runWithConcurrency<T, R>(
  items: readonly T[],
  concurrency: number,
  worker: (item: T) => Promise<R>
): Promise<R[]> {
  if (items.length === 0) return []
  const results: R[] = Array.from({ length: items.length })
  let nextIndex = 0
  const workerCount = Math.min(Math.max(1, concurrency), items.length)
  await Promise.all(
    Array.from({ length: workerCount }, async () => {
      while (nextIndex < items.length) {
        const index = nextIndex++
        results[index] = await worker(items[index])
      }
    })
  )
  return results
}

// ============================================================================
// Cell Renderers (avoid nested ternaries)
// ============================================================================

function FractionCell(props: {
  chosen: number
  total: number
  tone: 'add' | 'remove'
}) {
  if (props.total === 0) {
    return <span className='text-muted-foreground/35'>—</span>
  }
  if (props.chosen > 0) {
    const colorClass =
      props.tone === 'add'
        ? 'text-success font-medium'
        : 'text-destructive font-medium'
    return (
      <span className={colorClass}>
        {props.chosen}/{props.total}
      </span>
    )
  }
  const mutedClass =
    props.tone === 'add'
      ? 'text-muted-foreground/50'
      : 'text-muted-foreground/55'
  return <span className={mutedClass}>0/{props.total}</span>
}

function StatusDot(props: { status: number }) {
  const { t } = useTranslation()
  const config =
    CHANNEL_STATUS_CONFIG[props.status as keyof typeof CHANNEL_STATUS_CONFIG] ??
    CHANNEL_STATUS_CONFIG[CHANNEL_STATUS.UNKNOWN]
  return (
    <ScrollSafeTooltip
      trigger={
        <span
          className={cn(
            'size-2 shrink-0 rounded-full',
            dotColorMap[config.variant]
          )}
        />
      }
      content={t(config.label)}
    />
  )
}

// ============================================================================
// Detection Details Popover
// ============================================================================

function DetectionDetailsPopoverContent(props: {
  failedItems: UpstreamChannelItem[]
  retryingItems: UpstreamChannelItem[]
  upToDateItems: UpstreamChannelItem[]
  unsupportedItems: UpstreamChannelItem[]
  applying: boolean
  onRedetectUnupdated: () => Promise<void>
}) {
  const { t } = useTranslation()
  const [expandedErrorIds, setExpandedErrorIds] = useState<Set<number>>(
    () => new Set()
  )

  const failedAndRetrying = [...props.failedItems, ...props.retryingItems]
  const unlistedCount =
    failedAndRetrying.length +
    props.upToDateItems.length +
    props.unsupportedItems.length
  const canRedetect = props.failedItems.length + props.upToDateItems.length > 0

  const toggleExpandError = (id: number) => {
    setExpandedErrorIds((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  return (
    <WheelScrollGuard
      scrollSelector='[data-popover-scroll]'
      className='flex flex-col gap-2 text-xs'
    >
      <div className='flex items-center justify-between gap-2'>
        <span className='font-medium'>{t('Detection details')}</span>
        {canRedetect && (
          <Button
            type='button'
            variant='outline'
            size='xs'
            disabled={props.retryingItems.length > 0 || props.applying}
            className='h-6 shrink-0 gap-1 px-2 text-[11px]'
            onClick={() => void props.onRedetectUnupdated()}
          >
            <RefreshCw
              className={cn(
                'size-3',
                props.retryingItems.length > 0 && 'animate-spin'
              )}
            />
            {t('Re-detect')}
          </Button>
        )}
      </div>

      <Separator className='opacity-60' />

      {unlistedCount === 0 ? (
        <p className='text-muted-foreground py-2 text-center text-[11px]'>
          {t('All channels have updates and are listed on the left.')}
        </p>
      ) : (
        <ul
          data-popover-scroll=''
          className='-mr-2 max-h-60 divide-y overflow-y-auto overscroll-contain pr-2.5'
        >
          {failedAndRetrying.map((item) => {
            const ch = item.channel
            const isRetrying = item.detectStatus === 'detecting'
            const isExpanded = !isRetrying && expandedErrorIds.has(ch.id)
            const errorText = item.error || t('Detection failed')
            return (
              <li
                key={ch.id}
                className='flex flex-col gap-1 py-1.5 first:pt-0.5 last:pb-0.5'
              >
                <div className='flex min-w-0 items-center justify-between gap-2'>
                  <div className='flex min-w-0 items-center gap-1.5'>
                    <span
                      className={cn(
                        'size-1.5 shrink-0 rounded-full',
                        isRetrying ? 'bg-muted-foreground/50' : 'bg-destructive'
                      )}
                    />
                    <span className='truncate font-medium'>{ch.name}</span>
                    <span className='text-muted-foreground shrink-0 text-[11px] tabular-nums'>
                      #{ch.id}
                    </span>
                  </div>

                  {isRetrying ? (
                    <span className='text-muted-foreground inline-flex shrink-0 items-center gap-1 text-[11px]'>
                      <Spinner className='size-3' />
                      {t('Checking...')}
                    </span>
                  ) : (
                    <div className='flex shrink-0 items-center gap-1'>
                      <Button
                        type='button'
                        variant='ghost'
                        size='xs'
                        onClick={() => toggleExpandError(ch.id)}
                        className='text-muted-foreground hover:text-foreground h-5 shrink-0 gap-0.5 px-1.5 text-[11px]'
                      >
                        {isExpanded ? t('Collapse') : t('Details')}
                        <ChevronDown
                          className={cn(
                            'size-3 transition-transform',
                            isExpanded && 'rotate-180'
                          )}
                        />
                      </Button>
                      <span className='text-destructive w-11 shrink-0 text-right text-[11px]'>
                        {t('Failed')}
                      </span>
                    </div>
                  )}
                </div>

                {isExpanded && (
                  <p className='bg-destructive/5 text-destructive/90 rounded px-2 py-1.5 text-[11px] leading-snug break-words select-text'>
                    {errorText}
                  </p>
                )}
              </li>
            )
          })}

          {props.upToDateItems.map((item) => (
            <li
              key={item.channel.id}
              className='flex min-w-0 items-center justify-between gap-2 py-1.5 first:pt-0.5 last:pb-0.5'
            >
              <div className='flex min-w-0 items-center gap-1.5'>
                <span className='bg-success size-1.5 shrink-0 rounded-full' />
                <span className='truncate'>{item.channel.name}</span>
                <span className='text-muted-foreground shrink-0 text-[11px] tabular-nums'>
                  #{item.channel.id}
                </span>
              </div>
              <span className='text-success w-11 shrink-0 text-right text-[11px]'>
                {t('No updates')}
              </span>
            </li>
          ))}

          {props.unsupportedItems.map((item) => (
            <li
              key={item.channel.id}
              className='flex min-w-0 items-center justify-between gap-2 py-1.5 first:pt-0.5 last:pb-0.5'
            >
              <div className='flex min-w-0 items-center gap-1.5'>
                <span className='bg-muted-foreground/40 size-1.5 shrink-0 rounded-full' />
                <span className='text-muted-foreground truncate'>
                  {item.channel.name}
                </span>
                <span className='text-muted-foreground shrink-0 text-[11px] tabular-nums'>
                  #{item.channel.id}
                </span>
              </div>
              <span className='text-muted-foreground/80 w-11 shrink-0 text-right text-[11px]'>
                {t('Unsupported')}
              </span>
            </li>
          ))}
        </ul>
      )}
    </WheelScrollGuard>
  )
}

// ============================================================================
// Main Dialog Component
// ============================================================================

export function TagUpstreamUpdateDialog(props: TagUpstreamUpdateDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const channelsQuery = useTagChannels(props.tag, true)

  const sortedChannels = useMemo(
    () => sortTagChannels(channelsQuery.data ?? []),
    [channelsQuery.data]
  )
  const hasPluginChannel = useMemo(
    () => sortedChannels.some((ch) => ch.type === CHANNEL_TYPE_TASK_PLUGIN),
    [sortedChannels]
  )
  const pluginModelFetch = useTaskPluginModelFetchSupport(hasPluginChannel)

  const [items, setItems] = useState<UpstreamChannelItem[]>([])
  const [selections, setSelections] = useState<
    Record<number, ChannelSelection>
  >({})
  const savedBeforeUncheckRef = useRef<Record<number, ChannelSelection>>({})
  const [detectingAll, setDetectingAll] = useState(false)
  const [hasInitializedDetect, setHasInitializedDetect] = useState(false)
  const [applying, setApplying] = useState(false)
  const [search, setSearch] = useState('')
  const [selectedId, setSelectedId] = useState<number>(-1)
  const [tabByChannel, setTabByChannel] = useState<
    Record<number, 'add' | 'remove'>
  >({})

  const mountedRef = useRef(true)
  const fullRunIdRef = useRef(0)
  const scopedRunIdRef = useRef(0)
  const itemsRef = useRef<UpstreamChannelItem[]>([])

  useEffect(() => {
    itemsRef.current = items
  }, [items])

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
      fullRunIdRef.current += 1
      scopedRunIdRef.current += 1
    }
  }, [])

  const detectSingleChannel = useCallback(
    async (channel: Channel): Promise<UpstreamChannelItem> => {
      try {
        const res = await api.post<UpstreamApiResponse<DetectApiData>>(
          '/api/channel/upstream_updates/detect',
          { id: channel.id },
          upstreamRequestConfig
        )
        if (!res.data?.success || !res.data.data) {
          throw createServerError(res.data, t('Detection failed'))
        }
        const addModels = normalizeModelList(res.data.data.add_models ?? [])
        const removeModels = normalizeModelList(
          res.data.data.remove_models ?? []
        )
        return {
          channel,
          detectStatus:
            addModels.length > 0 || removeModels.length > 0
              ? 'updates'
              : 'up-to-date',
          addModels,
          removeModels,
        }
      } catch (error: unknown) {
        return {
          channel,
          detectStatus: 'failed',
          addModels: [],
          removeModels: [],
          error: getServerErrorMessage(error, t('Detection failed')),
        }
      }
    },
    [t]
  )

  const runFullDetection = useCallback(
    async (
      channels: readonly Channel[],
      pluginOptions: {
        pluginSupport: ReadonlyMap<string, boolean> | undefined
        canBind: boolean
      }
    ) => {
      const runId = ++fullRunIdRef.current
      scopedRunIdRef.current += 1

      const supported: Channel[] = []
      const initialItems: UpstreamChannelItem[] = channels.map((channel) => {
        if (isChannelModelDetectSupported(channel, pluginOptions)) {
          supported.push(channel)
          return {
            channel,
            detectStatus: 'detecting',
            addModels: [],
            removeModels: [],
          }
        }
        return {
          channel,
          detectStatus: 'unsupported',
          addModels: [],
          removeModels: [],
        }
      })

      setItems(initialItems)
      setSelections({})
      savedBeforeUncheckRef.current = {}
      setSelectedId(-1)
      setTabByChannel({})
      setHasInitializedDetect(true)

      if (supported.length === 0) {
        setDetectingAll(false)
        return
      }

      setDetectingAll(true)
      const detected = await runWithConcurrency(
        supported,
        DETECT_CONCURRENCY,
        detectSingleChannel
      )

      if (!mountedRef.current || fullRunIdRef.current !== runId) return

      const detectedById = new Map<number, UpstreamChannelItem>(
        detected.map((item) => [item.channel.id, item])
      )
      const nextItems = initialItems.map(
        (item) => detectedById.get(item.channel.id) ?? item
      )
      const nextSelections: Record<number, ChannelSelection> = {}
      let firstUpdateId = -1
      for (const item of nextItems) {
        if (item.detectStatus === 'updates') {
          if (firstUpdateId === -1) firstUpdateId = item.channel.id
          nextSelections[item.channel.id] = {
            add: [...item.addModels],
            remove: [],
          }
        }
      }

      setItems(nextItems)
      setSelections(nextSelections)
      setSelectedId(firstUpdateId)
      setDetectingAll(false)
    },
    [detectSingleChannel]
  )

  const initialStartedRef = useRef(false)
  useEffect(() => {
    if (
      initialStartedRef.current ||
      !channelsQuery.isSuccess ||
      pluginModelFetch.isPending
    ) {
      return
    }
    initialStartedRef.current = true
    void runFullDetection(sortedChannels, {
      pluginSupport: pluginModelFetch.support,
      canBind: pluginModelFetch.canBind,
    })
  }, [
    channelsQuery.isSuccess,
    pluginModelFetch.isPending,
    pluginModelFetch.support,
    pluginModelFetch.canBind,
    sortedChannels,
    runFullDetection,
  ])

  const stats = useMemo(() => {
    const updateItems: UpstreamChannelItem[] = []
    const failedItems: UpstreamChannelItem[] = []
    const upToDateItems: UpstreamChannelItem[] = []
    const unsupportedItems: UpstreamChannelItem[] = []
    const detectingItems: UpstreamChannelItem[] = []
    for (const item of items) {
      if (item.detectStatus === 'updates') updateItems.push(item)
      else if (item.detectStatus === 'failed') failedItems.push(item)
      else if (item.detectStatus === 'up-to-date') upToDateItems.push(item)
      else if (item.detectStatus === 'unsupported') unsupportedItems.push(item)
      else detectingItems.push(item)
    }
    return {
      total: items.length,
      supported: items.length - unsupportedItems.length,
      updateItems,
      failedItems,
      upToDateItems,
      unsupportedItems,
      detectingItems,
    }
  }, [items])

  const getSelection = useCallback(
    (id: number): ChannelSelection => selections[id] ?? EMPTY_SELECTION,
    [selections]
  )

  const getCheckState = useCallback(
    (item: UpstreamChannelItem): 'checked' | 'indeterminate' | 'unchecked' => {
      if (item.detectStatus !== 'updates') return 'unchecked'
      const sel = getSelection(item.channel.id)
      if (sel.add.length === 0 && sel.remove.length === 0) return 'unchecked'
      if (item.addModels.length > 0) {
        return sel.add.length === item.addModels.length
          ? 'checked'
          : 'indeterminate'
      }
      return sel.remove.length === item.removeModels.length
        ? 'checked'
        : 'indeterminate'
    },
    [getSelection]
  )

  const toggleChannelCheck = (
    item: UpstreamChannelItem,
    nextChecked: boolean
  ) => {
    if (item.detectStatus !== 'updates' || applying) return
    const id = item.channel.id
    if (!nextChecked) {
      const current = getSelection(id)
      if (current.add.length > 0 || current.remove.length > 0) {
        savedBeforeUncheckRef.current[id] = current
      }
      setSelections((prev) => ({ ...prev, [id]: { add: [], remove: [] } }))
      return
    }
    const remembered = savedBeforeUncheckRef.current[id]
    if (
      remembered &&
      (remembered.add.length > 0 || remembered.remove.length > 0)
    ) {
      setSelections((prev) => ({ ...prev, [id]: remembered }))
      return
    }
    if (item.addModels.length > 0) {
      setSelections((prev) => ({
        ...prev,
        [id]: {
          add: [...item.addModels],
          remove: prev[id]?.remove ?? [],
        },
      }))
    } else {
      setSelections((prev) => ({
        ...prev,
        [id]: { add: [], remove: [...item.removeModels] },
      }))
    }
  }

  const toggleAllVisibleUpdates = (
    visibleItems: readonly UpstreamChannelItem[],
    nextChecked: boolean
  ) => {
    for (const item of visibleItems) {
      if (item.detectStatus === 'updates') {
        toggleChannelCheck(item, nextChecked)
      }
    }
  }

  const setChannelAdd = (id: number, models: string[]) => {
    delete savedBeforeUncheckRef.current[id]
    setSelections((prev) => ({
      ...prev,
      [id]: { add: models, remove: prev[id]?.remove ?? [] },
    }))
  }

  const setChannelRemove = (id: number, models: string[]) => {
    delete savedBeforeUncheckRef.current[id]
    setSelections((prev) => ({
      ...prev,
      [id]: { add: prev[id]?.add ?? [], remove: models },
    }))
  }

  const selectedSummary = useMemo(() => {
    let channelsAffected = 0
    let addTotal = 0
    let removeTotal = 0
    for (const item of items) {
      if (item.detectStatus !== 'updates') continue
      const sel = selections[item.channel.id] ?? EMPTY_SELECTION
      if (sel.add.length > 0 || sel.remove.length > 0) {
        channelsAffected += 1
        addTotal += sel.add.length
        removeTotal += sel.remove.length
      }
    }
    return { channelsAffected, addTotal, removeTotal }
  }, [items, selections])

  const handleRedetectAll = async () => {
    if (detectingAll || applying) return
    await runFullDetection(sortedChannels, {
      pluginSupport: pluginModelFetch.support,
      canBind: pluginModelFetch.canBind,
    })
  }

  const handleRedetectUnupdated = async () => {
    if (detectingAll || applying) return
    const currentItems = itemsRef.current
    const targets = currentItems.filter(
      (item) =>
        item.detectStatus === 'failed' || item.detectStatus === 'up-to-date'
    )
    if (targets.length === 0) return

    const fullRunSnapshot = fullRunIdRef.current
    const scopedRunId = ++scopedRunIdRef.current
    const targetIds = new Set(targets.map((item) => item.channel.id))
    const hadNoUpdates = currentItems.every(
      (item) => item.detectStatus !== 'updates'
    )

    setItems((prev) =>
      prev.map((item) =>
        targetIds.has(item.channel.id)
          ? {
              ...item,
              detectStatus: 'detecting',
              error: undefined,
              applyError: undefined,
            }
          : item
      )
    )

    const results = await runWithConcurrency(
      targets.map((item) => item.channel),
      DETECT_CONCURRENCY,
      detectSingleChannel
    )

    if (
      !mountedRef.current ||
      fullRunIdRef.current !== fullRunSnapshot ||
      scopedRunIdRef.current !== scopedRunId
    ) {
      return
    }

    const resultById = new Map<number, UpstreamChannelItem>(
      results.map((item) => [item.channel.id, item])
    )
    let firstRecoveredUpdateId = -1
    const newlyUpdated: UpstreamChannelItem[] = []
    for (const item of results) {
      if (item.detectStatus === 'updates') {
        if (firstRecoveredUpdateId === -1) {
          firstRecoveredUpdateId = item.channel.id
        }
        newlyUpdated.push(item)
      }
    }

    setItems((prev) =>
      prev.map((item) => resultById.get(item.channel.id) ?? item)
    )
    if (newlyUpdated.length > 0) {
      setSelections((prev) => {
        const next = { ...prev }
        for (const item of newlyUpdated) {
          next[item.channel.id] = { add: [...item.addModels], remove: [] }
        }
        return next
      })
      if (hadNoUpdates && firstRecoveredUpdateId !== -1) {
        setSelectedId(firstRecoveredUpdateId)
      }
    }
  }

  const handleApplySelected = async () => {
    if (selectedSummary.channelsAffected === 0 || applying || detectingAll) {
      return
    }

    const targets = itemsRef.current
      .filter((item) => item.detectStatus === 'updates')
      .map((item) => {
        const sel = getSelection(item.channel.id)
        const addModels = normalizeModelList(sel.add).filter((m) =>
          item.addModels.includes(m)
        )
        const removeModels = normalizeModelList(sel.remove).filter((m) =>
          item.removeModels.includes(m)
        )
        return { item, addModels, removeModels }
      })
      .filter(
        (entry) => entry.addModels.length > 0 || entry.removeModels.length > 0
      )

    if (targets.length === 0) return

    setApplying(true)
    const outcomes = await runWithConcurrency(
      targets,
      APPLY_CONCURRENCY,
      async (entry) => {
        try {
          const res = await api.post<UpstreamApiResponse<ApplyApiData>>(
            '/api/channel/upstream_updates/apply',
            {
              id: entry.item.channel.id,
              add_models: entry.addModels,
              ignore_models: [],
              remove_models: entry.removeModels,
            },
            upstreamRequestConfig
          )
          if (!res.data?.success || !res.data.data) {
            throw createServerError(res.data, t('Operation failed'))
          }
          const data = res.data.data
          return {
            ok: true as const,
            id: entry.item.channel.id,
            addedModels: normalizeModelList(data.added_models ?? []),
            removedModels: normalizeModelList(data.removed_models ?? []),
            remainingModels: normalizeModelList(data.remaining_models ?? []),
            remainingRemoveModels: normalizeModelList(
              data.remaining_remove_models ?? []
            ),
          }
        } catch (error: unknown) {
          return {
            ok: false as const,
            id: entry.item.channel.id,
            error: getServerErrorMessage(error, t('Operation failed')),
          }
        }
      }
    )

    if (!mountedRef.current) return

    let succeededCount = 0
    let failedCount = 0
    let addedTotal = 0
    let removedTotal = 0
    const outcomeById = new Map(outcomes.map((o) => [o.id, o]))

    for (const outcome of outcomes) {
      if (outcome.ok) {
        succeededCount += 1
        addedTotal += outcome.addedModels.length
        removedTotal += outcome.removedModels.length
      } else {
        failedCount += 1
      }
    }

    if (succeededCount > 0) {
      void queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.lists(),
      })
    }

    if (failedCount === 0) {
      setApplying(false)
      toast.success(
        t(
          'Updated {{channels}} channel(s): {{added}} added, {{removed}} removed',
          {
            channels: succeededCount,
            added: addedTotal,
            removed: removedTotal,
          }
        )
      )
      props.onOpenChange(false)
      return
    }

    // Partial or full failure: keep dialog open, preserve failed channels &
    // their selections so the user can retry without re-applying succeeded ones.
    let firstFailedId = -1
    const nextSelections: Record<number, ChannelSelection> = { ...selections }
    const nextItems = itemsRef.current.map((item) => {
      const outcome = outcomeById.get(item.channel.id)
      if (!outcome) return item
      if (outcome.ok) {
        delete savedBeforeUncheckRef.current[item.channel.id]
        nextSelections[item.channel.id] = { add: [], remove: [] }
        const hasRemaining =
          outcome.remainingModels.length > 0 ||
          outcome.remainingRemoveModels.length > 0
        return {
          ...item,
          addModels: outcome.remainingModels,
          removeModels: outcome.remainingRemoveModels,
          detectStatus: hasRemaining
            ? ('updates' as const)
            : ('up-to-date' as const),
          applyError: undefined,
        }
      }
      if (firstFailedId === -1) firstFailedId = item.channel.id
      return {
        ...item,
        applyError: outcome.error,
      }
    })

    setItems(nextItems)
    setSelections(nextSelections)
    if (firstFailedId !== -1) setSelectedId(firstFailedId)
    setApplying(false)

    if (succeededCount > 0) {
      toast.warning(
        t(
          'Updated {{succeeded}} channel(s) ({{added}} added, {{removed}} removed); {{failed}} channel(s) failed',
          {
            succeeded: succeededCount,
            added: addedTotal,
            removed: removedTotal,
            failed: failedCount,
          }
        )
      )
    } else {
      toast.error(
        t('Failed to update {{count}} channel(s)', { count: failedCount })
      )
    }
  }

  const visibleUpdates = useMemo(() => {
    const q = search.trim().toLowerCase()
    if (!q) return stats.updateItems
    const idQ = q.replace(/^#/, '')
    return stats.updateItems.filter(
      (item) =>
        item.channel.name.toLowerCase().includes(q) ||
        (idQ !== '' && String(item.channel.id).includes(idQ))
    )
  }, [stats.updateItems, search])

  const activeItem =
    stats.updateItems.find((item) => item.channel.id === selectedId) ??
    stats.updateItems.at(0) ??
    null

  const activeTab: 'add' | 'remove' = useMemo(() => {
    if (!activeItem) return 'add'
    const preferred = tabByChannel[activeItem.channel.id]
    if (preferred === 'add' && activeItem.addModels.length > 0) return 'add'
    if (preferred === 'remove' && activeItem.removeModels.length > 0) {
      return 'remove'
    }
    return activeItem.addModels.length > 0 ? 'add' : 'remove'
  }, [activeItem, tabByChannel])

  const allChecked =
    visibleUpdates.length > 0 &&
    visibleUpdates.every((item) => getCheckState(item) === 'checked')
  const someChecked =
    !allChecked &&
    visibleUpdates.some((item) => getCheckState(item) !== 'unchecked')

  const updatesCount = stats.updateItems.length
  const failedCount = stats.failedItems.length
  const retryingCount = stats.detectingItems.length
  const upToDateCount = stats.upToDateItems.length
  const unsupportedCount = stats.unsupportedItems.length

  const isLoadingChannels =
    channelsQuery.isLoading ||
    (channelsQuery.isSuccess && pluginModelFetch.isPending)
  const isWaitingForDetectStart =
    channelsQuery.isSuccess &&
    !pluginModelFetch.isPending &&
    sortedChannels.length > 0 &&
    !hasInitializedDetect
  const isAllUnsupported =
    hasInitializedDetect &&
    !detectingAll &&
    stats.total > 0 &&
    stats.supported === 0
  const isAllLatest =
    hasInitializedDetect &&
    !detectingAll &&
    stats.supported > 0 &&
    updatesCount === 0 &&
    failedCount === 0 &&
    retryingCount === 0
  const isFailedOnly =
    hasInitializedDetect &&
    !detectingAll &&
    updatesCount === 0 &&
    (failedCount > 0 || retryingCount > 0)

  const activeSel = activeItem
    ? getSelection(activeItem.channel.id)
    : EMPTY_SELECTION

  const title = (
    <span className='inline-flex max-w-full min-w-0 items-center gap-1.5 pr-6'>
      <span className='shrink-0'>{t('Detect upstream model updates')}:</span>
      <TruncatedText text={props.tag} side='bottom' className='font-medium' />
    </span>
  )
  const description = t(
    'Select channels on the left and adjust models on the right. Unselected models stay unchanged.'
  )

  const renderAllLatestDescription = () => {
    if (unsupportedCount > 0) {
      return t(
        'Checked {{checked}} channels with no additions or removals; skipped {{unsupported}} unsupported channels.',
        { checked: upToDateCount, unsupported: unsupportedCount }
      )
    }
    return t('Checked {{checked}} channels with no additions or removals.', {
      checked: upToDateCount,
    })
  }

  const renderFailedOnlyDescription = () => {
    if (unsupportedCount > 0) {
      return t(
        '{{failed}} failed (hover below for details), {{upToDate}} no updates, {{unsupported}} unsupported.',
        {
          failed: failedCount,
          upToDate: upToDateCount,
          unsupported: unsupportedCount,
        }
      )
    }
    return t(
      '{{failed}} failed (hover below for details), {{upToDate}} no updates.',
      { failed: failedCount, upToDate: upToDateCount }
    )
  }

  let bodyContent: ReactNode = null
  if (isLoadingChannels || isWaitingForDetectStart) {
    bodyContent = <LoadingState message={t('Loading channels...')} />
  } else if (channelsQuery.isError) {
    bodyContent = (
      <ErrorState
        title={t(
          'Failed to fetch channels with this tag. Please try again later'
        )}
        onRetry={() => void channelsQuery.refetch()}
      />
    )
  } else if (sortedChannels.length === 0) {
    bodyContent = <EmptyState title={t('No channels')} />
  } else if (detectingAll) {
    bodyContent = (
      <LoadingState
        message={t(
          'Checking upstream model updates for {{count}} supported channels...',
          { count: stats.supported }
        )}
      />
    )
  } else if (isAllUnsupported) {
    bodyContent = (
      <div className='flex flex-col items-center justify-center gap-2.5 rounded-lg border border-dashed px-6 py-16 text-center text-xs'>
        <AlertCircle className='text-muted-foreground size-8' />
        <p className='text-foreground text-sm font-medium'>
          {t('No channels support upstream model detection')}
        </p>
        <p className='text-muted-foreground max-w-lg tabular-nums'>
          {t(
            'All {{count}} channel(s) under this tag do not support automatic upstream model detection.',
            { count: unsupportedCount }
          )}
        </p>
      </div>
    )
  } else if (isAllLatest) {
    bodyContent = (
      <div className='flex flex-col items-center justify-center gap-2.5 rounded-lg border border-dashed px-6 py-16 text-center text-xs'>
        <CheckCircle2 className='text-success size-8' />
        <p className='text-foreground text-sm font-medium'>
          {t('No updates for any supported channels')}
        </p>
        <p className='text-muted-foreground tabular-nums'>
          {renderAllLatestDescription()}
        </p>
        <Button
          type='button'
          variant='outline'
          size='xs'
          className='mt-1 gap-1'
          onClick={() => void handleRedetectAll()}
        >
          <RefreshCw className='size-3' />
          {t('Re-detect')}
        </Button>
      </div>
    )
  } else if (isFailedOnly) {
    bodyContent = (
      <div className='flex flex-col items-center justify-center gap-2.5 rounded-lg border border-dashed px-6 py-16 text-center text-xs'>
        <AlertCircle className='text-destructive size-8' />
        <p className='text-foreground text-sm font-medium'>
          {t('No updates found; some channels failed detection')}
        </p>
        <p className='text-muted-foreground max-w-lg tabular-nums'>
          {renderFailedOnlyDescription()}
        </p>
        <Button
          type='button'
          variant='outline'
          size='xs'
          disabled={retryingCount > 0}
          className='mt-1 gap-1'
          onClick={() => void handleRedetectUnupdated()}
        >
          <RefreshCw
            className={cn('size-3', retryingCount > 0 && 'animate-spin')}
          />
          {t('Re-detect')}
        </Button>
      </div>
    )
  } else {
    bodyContent = (
      <div className='grid min-w-0 gap-4 md:grid-cols-[404px_minmax(0,1fr)]'>
        {/* Left Pane: Channels with detected updates */}
        <div className='flex h-[min(460px,54dvh)] min-w-0 flex-col gap-2'>
          <div className='flex items-center gap-2'>
            <div className='relative min-w-0 flex-1'>
              <Search className='text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2' />
              <Input
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder={t('Filter by channel name or ID')}
                className='h-8 pr-7 pl-8 text-xs md:text-xs'
              />
              {search && (
                <Button
                  type='button'
                  variant='ghost'
                  size='icon-xs'
                  aria-label={t('Clear search')}
                  onClick={() => setSearch('')}
                  className='text-muted-foreground absolute top-1/2 right-1 -translate-y-1/2'
                >
                  <X />
                </Button>
              )}
            </div>
            <Button
              type='button'
              variant='outline'
              size='xs'
              className='h-8 shrink-0 gap-1 px-2 text-xs'
              disabled={detectingAll || applying}
              onClick={() => void handleRedetectAll()}
            >
              <RefreshCw
                className={cn('size-3', detectingAll && 'animate-spin')}
              />
              {t('Re-detect')}
            </Button>
          </div>

          <WheelScrollGuard
            scrollSelector='[data-scroll-list]'
            className='bg-muted/20 flex min-h-0 flex-1 flex-col overflow-hidden rounded-lg border'
          >
            <div
              className={cn(
                'bg-muted/50 text-muted-foreground grid shrink-0 items-center gap-2 border-b px-3 py-2 text-[11px] font-medium',
                LEFT_GRID_COLS
              )}
            >
              <Checkbox
                checked={allChecked}
                indeterminate={someChecked}
                disabled={visibleUpdates.length === 0 || applying}
                onCheckedChange={(v) =>
                  toggleAllVisibleUpdates(visibleUpdates, Boolean(v))
                }
                aria-label={t('Select all')}
              />
              <span>
                {t('Channel ({{count}})', { count: visibleUpdates.length })}
              </span>
              <span className='text-right'>{t('Upstream add')}</span>
              <span className='text-right'>{t('Upstream delete')}</span>
            </div>

            <ul
              data-scroll-list=''
              className='flex-1 divide-y overflow-y-auto overscroll-contain'
            >
              {visibleUpdates.map((item) => {
                const ch = item.channel
                const active = ch.id === activeItem?.channel.id
                const checkState = getCheckState(item)
                const sel = getSelection(ch.id)
                return (
                  <li
                    key={ch.id}
                    aria-current={active ? 'true' : undefined}
                    onClick={() => setSelectedId(ch.id)}
                    className={cn(
                      'grid h-10 items-center gap-2 px-3 text-xs select-none',
                      LEFT_GRID_COLS,
                      active ? 'bg-muted' : 'bg-background'
                    )}
                  >
                    <span
                      className='inline-flex items-center'
                      onClick={(e) => e.stopPropagation()}
                    >
                      <Checkbox
                        checked={checkState === 'checked'}
                        indeterminate={checkState === 'indeterminate'}
                        disabled={applying}
                        onCheckedChange={(v) =>
                          toggleChannelCheck(item, Boolean(v))
                        }
                        aria-label={ch.name}
                      />
                    </span>

                    <div className='flex min-w-0 items-center gap-1.5'>
                      <StatusDot status={ch.status} />
                      <TruncatedText text={ch.name} className='font-medium' />
                      <span className='text-muted-foreground shrink-0 text-[11px] tabular-nums'>
                        #{ch.id}
                      </span>
                    </div>

                    <div className='text-right text-[11px] whitespace-nowrap tabular-nums'>
                      <FractionCell
                        chosen={sel.add.length}
                        total={item.addModels.length}
                        tone='add'
                      />
                    </div>

                    <div className='text-right text-[11px] whitespace-nowrap tabular-nums'>
                      <FractionCell
                        chosen={sel.remove.length}
                        total={item.removeModels.length}
                        tone='remove'
                      />
                    </div>
                  </li>
                )
              })}

              {visibleUpdates.length === 0 && (
                <li className='text-muted-foreground py-16 text-center text-xs'>
                  {search.trim()
                    ? t('No matching channels')
                    : t('No applicable upstream model updates')}
                </li>
              )}
            </ul>
          </WheelScrollGuard>
        </div>

        {/* Right Pane: Channel model diff picker aligned with UpstreamUpdateDialog */}
        <WheelScrollGuard className='flex h-[min(460px,54dvh)] min-w-0 flex-col overflow-y-auto overscroll-contain rounded-lg border p-4'>
          {!activeItem ? (
            <div className='text-muted-foreground flex flex-1 items-center justify-center text-xs'>
              {t('Select a channel on the left to review changes')}
            </div>
          ) : (
            <div className='flex min-w-0 flex-col gap-3'>
              <div className='flex items-center justify-between gap-2 border-b pb-2.5'>
                <div className='flex min-w-0 items-center gap-2'>
                  <span className='shrink-0'>
                    {getLobeIcon(
                      `${getChannelTypeIcon(activeItem.channel.type)}.Color`,
                      16
                    )}
                  </span>
                  <TruncatedText
                    text={activeItem.channel.name}
                    className='text-sm font-medium'
                  />
                  <span className='text-muted-foreground shrink-0 text-xs tabular-nums'>
                    #{activeItem.channel.id}
                  </span>
                </div>
                <span className='text-muted-foreground shrink-0 text-xs tabular-nums'>
                  {t('Selected')}{' '}
                  <strong
                    className={
                      activeSel.add.length > 0
                        ? 'text-success font-semibold'
                        : 'text-muted-foreground/60 font-normal'
                    }
                  >
                    +{activeSel.add.length}
                  </strong>
                  {' / '}
                  <strong
                    className={
                      activeSel.remove.length > 0
                        ? 'text-destructive font-semibold'
                        : 'text-muted-foreground/60 font-normal'
                    }
                  >
                    -{activeSel.remove.length}
                  </strong>
                </span>
              </div>

              {activeItem.applyError && (
                <Alert variant='destructive'>
                  <AlertDescription className='break-words'>
                    {activeItem.applyError}
                  </AlertDescription>
                </Alert>
              )}

              <Tabs
                value={activeTab}
                onValueChange={(value) => {
                  if (value === 'add' || value === 'remove') {
                    setTabByChannel((prev) => ({
                      ...prev,
                      [activeItem.channel.id]: value,
                    }))
                  }
                }}
              >
                <TabsList className='grid w-full grid-cols-2 group-data-horizontal/tabs:h-auto'>
                  <TabsTrigger
                    value='add'
                    disabled={activeItem.addModels.length === 0}
                    className='h-auto min-h-7 whitespace-normal'
                  >
                    {t('Add Models')} ({activeItem.addModels.length})
                  </TabsTrigger>
                  <TabsTrigger
                    value='remove'
                    disabled={activeItem.removeModels.length === 0}
                    className='h-auto min-h-7 whitespace-normal'
                  >
                    {t('Remove Models')} ({activeItem.removeModels.length})
                  </TabsTrigger>
                </TabsList>

                <TabsContent value='add' className='mt-2'>
                  {activeItem.addModels.length === 0 ? (
                    <p className='text-muted-foreground py-8 text-center text-xs'>
                      {t('No models to add for this channel')}
                    </p>
                  ) : (
                    <UpstreamModelSelection
                      key={`${activeItem.channel.id}-add`}
                      models={activeItem.addModels}
                      existingModels={[]}
                      selected={activeSel.add}
                      onChange={(models) =>
                        !applying &&
                        setChannelAdd(activeItem.channel.id, models)
                      }
                      showChanges={false}
                      summaryText={t('Add Models')}
                    />
                  )}
                </TabsContent>

                <TabsContent value='remove' className='mt-2 space-y-3'>
                  {activeItem.removeModels.length === 0 ? (
                    <p className='text-muted-foreground py-8 text-center text-xs'>
                      {t('No models to remove for this channel')}
                    </p>
                  ) : (
                    <>
                      <Alert variant='destructive'>
                        <AlertDescription>
                          {t(
                            'Removed models will no longer be available through this channel. Select removals explicitly.'
                          )}
                        </AlertDescription>
                      </Alert>
                      <UpstreamModelSelection
                        key={`${activeItem.channel.id}-remove`}
                        models={activeItem.removeModels}
                        existingModels={[]}
                        selected={activeSel.remove}
                        onChange={(models) =>
                          !applying &&
                          setChannelRemove(activeItem.channel.id, models)
                        }
                        showChanges={false}
                        summaryText={t('Remove Models')}
                      />
                    </>
                  )}
                </TabsContent>
              </Tabs>
            </div>
          )}
        </WheelScrollGuard>
      </div>
    )
  }

  const showApplyButton =
    hasInitializedDetect &&
    !detectingAll &&
    !isAllUnsupported &&
    !isAllLatest &&
    !isFailedOnly &&
    sortedChannels.length > 0 &&
    !channelsQuery.isError

  const applyButtonLabel =
    selectedSummary.channelsAffected > 0
      ? t('Apply to {{count}} channels', {
          count: selectedSummary.channelsAffected,
        })
      : t('Apply updates')

  const footer = (
    <div className='flex w-full flex-wrap items-center justify-between gap-2'>
      <div className='flex items-center text-xs tabular-nums'>
        {hasInitializedDetect && !detectingAll && stats.total > 0 && (
          <Popover>
            <PopoverTrigger
              openOnHover
              delay={TOOLTIP_DELAY_MS}
              render={
                <button
                  type='button'
                  className='text-muted-foreground hover:bg-muted hover:text-foreground inline-flex cursor-pointer items-center gap-1.5 rounded-md px-1.5 py-1 transition-colors'
                />
              }
            >
              {failedCount > 0 && (
                <span
                  className='bg-destructive size-1.5 shrink-0 rounded-full'
                  aria-hidden='true'
                />
              )}
              <span>
                {t('Checked {{checked}} / {{total}}', {
                  checked: stats.supported,
                  total: stats.total,
                })}
              </span>
            </PopoverTrigger>
            <PopoverContent
              side='top'
              align='start'
              className='w-[356px] max-w-[calc(100vw-2rem)] p-3'
            >
              <DetectionDetailsPopoverContent
                failedItems={stats.failedItems}
                retryingItems={stats.detectingItems}
                upToDateItems={stats.upToDateItems}
                unsupportedItems={stats.unsupportedItems}
                applying={applying}
                onRedetectUnupdated={handleRedetectUnupdated}
              />
            </PopoverContent>
          </Popover>
        )}
      </div>

      <div className='flex items-center gap-2'>
        <Button
          variant='outline'
          disabled={applying}
          onClick={() => props.onOpenChange(false)}
        >
          {t('Close')}
        </Button>
        {showApplyButton && (
          <Button
            disabled={
              detectingAll || applying || selectedSummary.channelsAffected === 0
            }
            onClick={() => void handleApplySelected()}
          >
            {applying ? (
              <>
                <Spinner />
                {t('Applying...')}
              </>
            ) : (
              applyButtonLabel
            )}
          </Button>
        )}
      </div>
    </div>
  )

  return (
    <Dialog
      open
      onOpenChange={(open) => !open && !applying && props.onOpenChange(false)}
      showCloseButton={!applying}
      title={title}
      description={description}
      contentClassName='max-h-[min(90dvh,var(--dialog-available-height))] overflow-y-auto sm:max-w-6xl'
      footer={footer}
    >
      {bodyContent}
    </Dialog>
  )
}
