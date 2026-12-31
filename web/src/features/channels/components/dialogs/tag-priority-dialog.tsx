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
  ArrowLeft,
  ArrowRight,
  CheckSquare,
  CircleHelp,
  Minus,
  X,
} from 'lucide-react'
import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type MouseEvent as ReactMouseEvent,
  type ReactNode,
} from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { StaticDataTable } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { dotColorMap } from '@/components/status-badge'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Separator } from '@/components/ui/separator'
import { Spinner } from '@/components/ui/spinner'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { handleServerError } from '@/lib/handle-server-error'
import { getServerErrorMessage } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

import { editTagChannels, updateChannel } from '../../api'
import { CHANNEL_STATUS, CHANNEL_STATUS_CONFIG } from '../../constants'
import { useTagChannels } from '../../hooks/use-tag-channels'
import { channelsQueryKeys } from '../../lib'
import type { Channel } from '../../types'
import { NumericSpinnerInput } from '../numeric-spinner-input'
import {
  ScrollSafeTooltip,
  TruncatedText,
  WheelScrollGuard,
} from './tag-dialog-primitives'

type RoutingValues = { priority: number; weight: number }

const PRIORITY_MIN = -999
const ROUTING_MAX = 999_999_999
const TOOLTIP_DELAY_MS = 100

type TagPriorityDialogProps = {
  tag: string
  onOpenChange: (open: boolean) => void
}

function sanitizeBoundedIntInput(
  raw: string,
  prev: string,
  min: number,
  max: number
): string {
  const trimmed = raw.trim()
  if (trimmed === '') return ''
  if (trimmed === '-') return min < 0 ? '-' : prev
  const pattern = min < 0 ? /^-?\d+$/ : /^\d+$/
  if (!pattern.test(trimmed)) return prev
  const num = Number(trimmed)
  if (!Number.isFinite(num)) return prev
  const clamped = Math.min(max, Math.max(min, Math.trunc(num)))
  return String(clamped)
}

function parseBoundedIntOrNull(raw: string): number | null {
  const trimmed = raw.trim()
  if (trimmed === '' || trimmed === '-') return null
  const num = Number(trimmed)
  return Number.isSafeInteger(num) ? num : null
}

function OverflowOnlyDiffTooltip(props: {
  children: ReactNode
  content: ReactNode
  className?: string
  side?: 'top' | 'bottom' | 'left' | 'right'
  sideOffset?: number
}) {
  const wrapRef = useRef<HTMLDivElement>(null)
  const [open, setOpen] = useState(false)

  useEffect(() => {
    if (!open) return
    const close = () => setOpen(false)
    window.addEventListener('scroll', close, { capture: true, passive: true })
    window.addEventListener('wheel', close, { capture: true, passive: true })
    return () => {
      window.removeEventListener('scroll', close, { capture: true })
      window.removeEventListener('wheel', close, { capture: true })
    }
  }, [open])

  const handleOpenChange = (next: boolean) => {
    if (next) {
      const el = wrapRef.current
      if (!el) return
      const truncated =
        el.scrollWidth > el.clientWidth + 1 ||
        [...el.querySelectorAll<HTMLElement>('.truncate')].some(
          (child) => child.scrollWidth > child.clientWidth + 1
        )
      if (!truncated) return
    }
    setOpen(next)
  }

  return (
    <Tooltip open={open} onOpenChange={handleOpenChange}>
      <TooltipTrigger
        delay={TOOLTIP_DELAY_MS}
        render={<div ref={wrapRef} className={props.className} />}
      >
        {props.children}
      </TooltipTrigger>
      <TooltipContent
        side={props.side ?? 'top'}
        sideOffset={props.sideOffset}
        className='max-w-xs tabular-nums'
      >
        {props.content}
      </TooltipContent>
    </Tooltip>
  )
}

function useBatchSelection(allChannels: Channel[], visibleChannels: Channel[]) {
  const [selectedIds, setSelectedIds] = useState<Set<number>>(new Set())
  const lastClickedIdRef = useRef<number | null>(null)

  const selectedChannels = useMemo(
    () => allChannels.filter((ch) => selectedIds.has(ch.id)),
    [allChannels, selectedIds]
  )
  const visibleSelectedChannels = useMemo(
    () => visibleChannels.filter((ch) => selectedIds.has(ch.id)),
    [visibleChannels, selectedIds]
  )
  const hiddenSelectedCount =
    selectedChannels.length - visibleSelectedChannels.length

  const allVisibleSelected =
    visibleChannels.length > 0 &&
    visibleChannels.every((ch) => selectedIds.has(ch.id))
  const someVisibleSelected =
    !allVisibleSelected && visibleChannels.some((ch) => selectedIds.has(ch.id))

  const toggleAllVisible = (checked: boolean) => {
    setSelectedIds((prev) => {
      const next = new Set(prev)
      for (const ch of visibleChannels) {
        if (checked) next.add(ch.id)
        else next.delete(ch.id)
      }
      return next
    })
  }

  const toggleRow = (
    channelId: number,
    checked: boolean,
    shiftKey: boolean
  ) => {
    setSelectedIds((prev) => {
      const next = new Set(prev)
      if (shiftKey && lastClickedIdRef.current !== null) {
        const fromIdx = visibleChannels.findIndex(
          (ch) => ch.id === lastClickedIdRef.current
        )
        const toIdx = visibleChannels.findIndex((ch) => ch.id === channelId)
        if (fromIdx !== -1 && toIdx !== -1) {
          const [start, end] =
            fromIdx < toIdx ? [fromIdx, toIdx] : [toIdx, fromIdx]
          for (let i = start; i <= end; i++) {
            const id = visibleChannels[i].id
            if (checked) next.add(id)
            else next.delete(id)
          }
          lastClickedIdRef.current = channelId
          return next
        }
      }
      if (checked) next.add(channelId)
      else next.delete(channelId)
      lastClickedIdRef.current = channelId
      return next
    })
  }

  const keepOnlyVisible = () => {
    setSelectedIds(new Set(visibleSelectedChannels.map((ch) => ch.id)))
  }

  const clear = () => {
    setSelectedIds(new Set())
    lastClickedIdRef.current = null
  }

  return {
    selectedIds,
    selectedChannels,
    visibleSelectedChannels,
    hiddenSelectedCount,
    allVisibleSelected,
    someVisibleSelected,
    toggleAllVisible,
    toggleRow,
    keepOnlyVisible,
    clear,
  }
}

function ColumnHelpHeader(props: { title: string; helpText: string }) {
  return (
    <div className='inline-flex w-[84px] justify-center'>
      <span className='inline-flex items-center gap-1'>
        <span>{props.title}</span>
        <Tooltip>
          <TooltipTrigger
            delay={TOOLTIP_DELAY_MS}
            render={
              <span
                tabIndex={0}
                className='text-muted-foreground hover:text-foreground inline-flex cursor-help items-center'
              />
            }
          >
            <CircleHelp className='size-3.5' />
          </TooltipTrigger>
          <TooltipContent side='top' className='max-w-xs'>
            {props.helpText}
          </TooltipContent>
        </Tooltip>
      </span>
    </div>
  )
}

function ChannelNameCell(props: { channel: Channel; error?: string }) {
  const { t } = useTranslation()
  const ch = props.channel
  const cfg =
    CHANNEL_STATUS_CONFIG[ch.status as keyof typeof CHANNEL_STATUS_CONFIG] ??
    CHANNEL_STATUS_CONFIG[CHANNEL_STATUS.UNKNOWN]
  return (
    <div className='flex min-w-0 flex-col gap-0.5 overflow-hidden'>
      <div className='flex min-w-0 items-center gap-1.5'>
        <ScrollSafeTooltip
          trigger={
            <span
              className={cn(
                'size-2 shrink-0 rounded-full',
                dotColorMap[cfg.variant]
              )}
            />
          }
          content={t(cfg.label)}
        />
        <TruncatedText
          text={ch.name}
          className='cursor-default text-sm font-medium'
        />
        <span className='text-muted-foreground shrink-0 text-xs tabular-nums'>
          #{ch.id}
        </span>
      </div>
      {props.error && (
        <ScrollSafeTooltip
          trigger={
            <span className='text-destructive flex min-w-0 items-center gap-1 pl-3.5 text-[11px]'>
              <AlertCircle className='size-3 shrink-0' />
              <span className='min-w-0 truncate'>{props.error}</span>
            </span>
          }
          content={props.error}
          contentClassName='max-w-sm break-words'
        />
      )}
    </div>
  )
}

function RoutingSpinnerCell(props: {
  kind: 'priority' | 'weight'
  channel: Channel
  value: number
  saving: boolean
  onChange: (value: number) => void
}) {
  const { t } = useTranslation()
  const isPriority = props.kind === 'priority'
  const orig = isPriority
    ? (props.channel.priority ?? 0)
    : (props.channel.weight ?? 0)
  const diff = props.value !== orig
  const fieldLabel = isPriority ? t('Priority') : t('Weight')

  return (
    <div className='flex min-w-0 items-center gap-1'>
      <span className='inline-flex min-w-[84px] shrink-0 justify-center'>
        <span
          className={cn(
            'inline-flex shrink-0 rounded-md',
            diff && '[&_.group\\/spinner]:border-primary'
          )}
        >
          <NumericSpinnerInput
            value={props.value}
            disabled={props.saving}
            onChange={props.onChange}
            min={isPriority ? PRIORITY_MIN : 0}
            max={ROUTING_MAX}
          />
        </span>
      </span>

      <span className='inline-flex min-w-0 flex-1 items-center'>
        {diff && (
          <ScrollSafeTooltip
            trigger={
              <button
                type='button'
                disabled={props.saving}
                onClick={() => props.onChange(orig)}
                aria-label={t('Restore {{field}} to {{value}}', {
                  field: fieldLabel,
                  value: orig,
                })}
                className='text-muted-foreground/75 hover:bg-muted hover:text-foreground inline-flex h-6 max-w-full cursor-pointer items-center gap-0.5 rounded-md px-1 text-[11px] leading-none tabular-nums transition-colors disabled:pointer-events-none disabled:opacity-50'
              />
            }
            triggerChildren={
              <>
                <ArrowLeft className='size-2.5 shrink-0' />
                <span className='truncate whitespace-nowrap'>{orig}</span>
              </>
            }
            content={t('Restore to {{value}}', { value: orig })}
          />
        )}
      </span>
    </div>
  )
}

function PendingChangesPanel(props: {
  changed: Channel[]
  valuesOf: (ch: Channel) => RoutingValues
  rowErrors: Record<number, string>
  saving: boolean
  onRevertRow: (id: number) => void
  onResetAll: () => void
}) {
  const { t } = useTranslation()

  return (
    <aside className='flex min-w-0 flex-col gap-2.5'>
      <div className='flex min-h-8 items-center justify-between gap-2'>
        <div className='flex items-center gap-1.5 text-xs font-medium'>
          <span>{t('Pending changes')}</span>
          <Badge
            variant={props.changed.length > 0 ? 'default' : 'secondary'}
            className='h-5 min-w-5 px-1.5 text-[11px] tabular-nums'
          >
            {props.changed.length}
          </Badge>
        </div>
        {props.changed.length > 0 && (
          <Button
            type='button'
            variant='ghost'
            size='xs'
            className='text-muted-foreground hover:text-foreground h-6 px-1.5 text-xs'
            disabled={props.saving}
            onClick={props.onResetAll}
          >
            {t('Clear')}
          </Button>
        )}
      </div>

      <WheelScrollGuard
        scrollSelector='[data-scroll-list]'
        className='bg-muted/20 flex max-h-80 min-h-36 flex-1 flex-col overflow-hidden overscroll-contain rounded-md border'
      >
        {props.changed.length === 0 ? (
          <div className='text-muted-foreground flex flex-1 flex-col items-center justify-center gap-1 p-5 text-center text-xs'>
            <p className='text-foreground/75 font-medium'>
              {t('No pending changes')}
            </p>
            <p className='leading-relaxed'>
              {t(
                'Updated priorities and weights will appear here before saving.'
              )}
            </p>
          </div>
        ) : (
          <ul
            data-scroll-list=''
            className='divide-y overflow-y-auto overscroll-contain'
          >
            {props.changed.map((ch) => {
              const v = props.valuesOf(ch)
              const origP = ch.priority ?? 0
              const origW = ch.weight ?? 0
              const pChanged = v.priority !== origP
              const wChanged = v.weight !== origW
              const err = props.rowErrors[ch.id]
              const cfg =
                CHANNEL_STATUS_CONFIG[
                  ch.status as keyof typeof CHANNEL_STATUS_CONFIG
                ] ?? CHANNEL_STATUS_CONFIG[CHANNEL_STATUS.UNKNOWN]

              const diffTooltipNode = (
                <div className='flex flex-col gap-0.5'>
                  {pChanged && (
                    <span>
                      {t('Priority')} {origP} → {v.priority}
                    </span>
                  )}
                  {wChanged && (
                    <span>
                      {t('Weight')} {origW} → {v.weight}
                    </span>
                  )}
                </div>
              )

              return (
                <li
                  key={ch.id}
                  className={cn(
                    'bg-background flex min-w-0 flex-col gap-0.5 px-2.5 py-1.5 text-xs',
                    err && 'bg-destructive/5'
                  )}
                >
                  <div className='flex min-w-0 items-center gap-1.5'>
                    <span
                      className={cn(
                        'size-1.5 shrink-0 rounded-full',
                        dotColorMap[cfg.variant]
                      )}
                    />

                    <div className='flex min-w-0 flex-1 items-center'>
                      <TruncatedText
                        text={ch.name}
                        tooltipText={`${ch.name} #${ch.id}`}
                        alwaysOpen
                        side='top'
                        className='cursor-default text-xs font-medium'
                      />
                    </div>

                    <OverflowOnlyDiffTooltip
                      content={diffTooltipNode}
                      side='top'
                      className='flex max-w-[205px] shrink-0 items-center gap-1.5 overflow-hidden text-[11px] whitespace-nowrap tabular-nums'
                    >
                      {pChanged && (
                        <span className='inline-flex min-w-0 items-center gap-0.5 truncate'>
                          <span className='text-muted-foreground'>
                            {t('Priority')}
                          </span>
                          <span className='text-muted-foreground'>{origP}</span>
                          <ArrowRight className='text-muted-foreground size-2.5 shrink-0' />
                          <strong className='text-primary font-semibold'>
                            {v.priority}
                          </strong>
                        </span>
                      )}
                      {pChanged && wChanged && (
                        <span className='text-muted-foreground/40 shrink-0'>
                          ·
                        </span>
                      )}
                      {wChanged && (
                        <span className='inline-flex min-w-0 items-center gap-0.5 truncate'>
                          <span className='text-muted-foreground'>
                            {t('Weight')}
                          </span>
                          <span className='text-muted-foreground'>{origW}</span>
                          <ArrowRight className='text-muted-foreground size-2.5 shrink-0' />
                          <strong className='text-primary font-semibold'>
                            {v.weight}
                          </strong>
                        </span>
                      )}
                    </OverflowOnlyDiffTooltip>

                    <ScrollSafeTooltip
                      trigger={
                        <Button
                          type='button'
                          variant='ghost'
                          size='icon-xs'
                          className='text-muted-foreground hover:text-foreground size-5 shrink-0'
                          aria-label={t('Restore {{name}}', { name: ch.name })}
                          disabled={props.saving}
                          onClick={() => props.onRevertRow(ch.id)}
                        />
                      }
                      triggerChildren={<Minus className='size-3.5' />}
                      content={t('Restore')}
                      side='top'
                    />
                  </div>
                  {err && (
                    <ScrollSafeTooltip
                      trigger={
                        <p className='text-destructive flex min-w-0 items-center gap-1 pl-3 text-[11px]'>
                          <AlertCircle className='size-3 shrink-0' />
                          <span className='min-w-0 truncate'>{err}</span>
                        </p>
                      }
                      content={err}
                      side='top'
                      contentClassName='max-w-xs break-words'
                    />
                  )}
                </li>
              )
            })}
          </ul>
        )}
      </WheelScrollGuard>
    </aside>
  )
}

/**
 * Sets the priority and weight of a tag's channels individually or via on-demand
 * batch mode, summarizing all pending changes in a compact side panel before saving.
 */
export function TagPriorityDialog(props: TagPriorityDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const channelsQuery = useTagChannels(props.tag, true)

  const [savedOverrides, setSavedOverrides] = useState<
    Record<number, RoutingValues>
  >({})
  const [drafts, setDrafts] = useState<Record<number, RoutingValues>>({})
  const [rowErrors, setRowErrors] = useState<Record<number, string>>({})
  const [saving, setSaving] = useState(false)
  const [discardOpen, setDiscardOpen] = useState(false)
  const [search, setSearch] = useState('')
  const [batchMode, setBatchMode] = useState(false)
  const [priorityRaw, setPriorityRaw] = useState('')
  const [weightRaw, setWeightRaw] = useState('')
  const priorityInputRef = useRef<HTMLInputElement>(null)
  const shiftHeldRef = useRef(false)

  // Rows keep the order of the loaded saved values so they do not jump while editing.
  const baseChannels = useMemo(
    () =>
      [...(channelsQuery.data ?? [])].sort(
        (a, b) =>
          (b.priority ?? 0) - (a.priority ?? 0) ||
          (b.weight ?? 0) - (a.weight ?? 0) ||
          a.id - b.id
      ),
    [channelsQuery.data]
  )

  const channels = useMemo(
    () =>
      baseChannels.map((ch) => {
        const override = savedOverrides[ch.id]
        return override
          ? { ...ch, priority: override.priority, weight: override.weight }
          : ch
      }),
    [baseChannels, savedOverrides]
  )

  const valuesOf = (ch: Channel): RoutingValues =>
    drafts[ch.id] ?? {
      priority: ch.priority ?? 0,
      weight: ch.weight ?? 0,
    }

  const isRowChanged = (ch: Channel) => {
    const v = valuesOf(ch)
    return v.priority !== (ch.priority ?? 0) || v.weight !== (ch.weight ?? 0)
  }

  const changed = channels.filter(isRowChanged)
  const failedCount = Object.keys(rowErrors).length

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase()
    if (!q) return channels
    const idQ = q.replace(/^#/, '')
    return channels.filter(
      (ch) =>
        ch.name.toLowerCase().includes(q) ||
        (idQ !== '' && String(ch.id).includes(idQ))
    )
  }, [channels, search])

  const selection = useBatchSelection(channels, filtered)

  const parsedP = parseBoundedIntOrNull(priorityRaw)
  const parsedW = parseBoundedIntOrNull(weightRaw)
  const canApplyBatch =
    selection.selectedChannels.length > 0 &&
    (parsedP !== null || parsedW !== null)

  const clearRowError = (id: number) => {
    setRowErrors((prev) => {
      if (!(id in prev)) return prev
      const next = { ...prev }
      delete next[id]
      return next
    })
  }

  const setValue = (ch: Channel, patch: Partial<RoutingValues>) => {
    clearRowError(ch.id)
    setDrafts((prev) => {
      const cur = prev[ch.id] ?? {
        priority: ch.priority ?? 0,
        weight: ch.weight ?? 0,
      }
      const next: RoutingValues = {
        priority: Math.min(
          ROUTING_MAX,
          Math.max(PRIORITY_MIN, patch.priority ?? cur.priority)
        ),
        weight: Math.min(ROUTING_MAX, Math.max(0, patch.weight ?? cur.weight)),
      }
      if (
        next.priority === (ch.priority ?? 0) &&
        next.weight === (ch.weight ?? 0)
      ) {
        const copy = { ...prev }
        delete copy[ch.id]
        return copy
      }
      return { ...prev, [ch.id]: next }
    })
  }

  const applyBatch = () => {
    if (!canApplyBatch) return
    const patch: Partial<RoutingValues> = {}
    if (parsedP !== null) patch.priority = parsedP
    if (parsedW !== null) patch.weight = parsedW

    const targets = selection.selectedChannels
    const targetIds = new Set(targets.map((ch) => ch.id))
    setRowErrors((prev) => {
      const next = { ...prev }
      for (const id of targetIds) delete next[id]
      return next
    })
    setDrafts((prev) => {
      const next = { ...prev }
      for (const ch of targets) {
        const cur = next[ch.id] ?? {
          priority: ch.priority ?? 0,
          weight: ch.weight ?? 0,
        }
        const updated: RoutingValues = {
          priority: Math.min(
            ROUTING_MAX,
            Math.max(PRIORITY_MIN, Math.round(patch.priority ?? cur.priority))
          ),
          weight: Math.min(
            ROUTING_MAX,
            Math.max(0, Math.round(patch.weight ?? cur.weight))
          ),
        }
        if (
          updated.priority === (ch.priority ?? 0) &&
          updated.weight === (ch.weight ?? 0)
        ) {
          delete next[ch.id]
        } else {
          next[ch.id] = updated
        }
      }
      return next
    })
    setPriorityRaw('')
    setWeightRaw('')
    selection.clear()
  }

  const revertRow = (id: number) => {
    clearRowError(id)
    setDrafts((prev) => {
      const copy = { ...prev }
      delete copy[id]
      return copy
    })
  }

  const resetAll = () => {
    setDrafts({})
    setRowErrors({})
  }

  const exitBatchMode = () => {
    setBatchMode(false)
    selection.clear()
    setPriorityRaw('')
    setWeightRaw('')
  }

  const toggleBatchMode = () => {
    if (batchMode) exitBatchMode()
    else setBatchMode(true)
  }

  const handleToggleSelectAll = () => {
    if (selection.allVisibleSelected) {
      selection.toggleAllVisible(false)
    } else {
      selection.toggleAllVisible(true)
      requestAnimationFrame(() => priorityInputRef.current?.focus())
    }
  }

  const handleRequestClose = () => {
    if (saving) return
    if (changed.length > 0) {
      setDiscardOpen(true)
      return
    }
    props.onOpenChange(false)
  }

  const save = async () => {
    if (changed.length === 0) {
      props.onOpenChange(false)
      return
    }
    setSaving(true)

    const firstFinal = channels.length > 0 ? valuesOf(channels[0]) : null
    const uniform =
      firstFinal !== null &&
      channels.every((ch) => {
        const v = valuesOf(ch)
        return (
          v.priority === firstFinal.priority && v.weight === firstFinal.weight
        )
      })

    try {
      if (uniform && firstFinal) {
        // Single tag update keeps the whole tag consistent in one request.
        const response = await editTagChannels({
          tag: props.tag,
          priority: firstFinal.priority,
          weight: firstFinal.weight,
        })
        if (!response.success) {
          handleServerError(response, t('Update failed'))
          return
        }
        toast.success(
          t('Priority and weight updated for {{count}} channels', {
            count: changed.length,
          })
        )
        props.onOpenChange(false)
        return
      }

      const succeeded: Array<{ id: number; values: RoutingValues }> = []
      const failedErrors: Record<number, string> = {}

      for (const ch of changed) {
        const nextValues = valuesOf(ch)
        try {
          const response = await updateChannel(ch.id, nextValues)
          if (response?.success) {
            succeeded.push({ id: ch.id, values: nextValues })
          } else {
            failedErrors[ch.id] = getServerErrorMessage(
              response,
              t('Update failed')
            )
          }
        } catch (error) {
          failedErrors[ch.id] = getServerErrorMessage(error, t('Update failed'))
        }
      }

      if (succeeded.length > 0) {
        setSavedOverrides((prev) => {
          const next = { ...prev }
          for (const item of succeeded) next[item.id] = item.values
          return next
        })
        setDrafts((prev) => {
          const next = { ...prev }
          for (const item of succeeded) delete next[item.id]
          return next
        })
      }

      const nextFailedCount = Object.keys(failedErrors).length
      if (nextFailedCount > 0) {
        setRowErrors(failedErrors)
        if (succeeded.length > 0) {
          toast.error(
            t(
              'Saved {{succeeded}} channels, {{failed}} failed (unsaved drafts kept)',
              {
                succeeded: succeeded.length,
                failed: nextFailedCount,
              }
            )
          )
        } else {
          toast.error(
            t('{{count}} channels failed to save. You can retry saving.', {
              count: nextFailedCount,
            })
          )
        }
        return
      }

      setRowErrors({})
      toast.success(
        t('Priority and weight updated for {{count}} channels', {
          count: changed.length,
        })
      )
      props.onOpenChange(false)
    } catch (error) {
      handleServerError(error, t('Update failed'))
    } finally {
      setSaving(false)
      void queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.lists(),
      })
    }
  }

  const isReady = channelsQuery.isSuccess && channels.length > 0

  const columns = [
    ...(batchMode
      ? [
          {
            id: 'select',
            className: 'w-10',
            header: (
              <Checkbox
                checked={selection.allVisibleSelected}
                indeterminate={selection.someVisibleSelected}
                disabled={saving || filtered.length === 0}
                onCheckedChange={(v) => selection.toggleAllVisible(Boolean(v))}
                aria-label={t('Select all channels')}
              />
            ),
            cell: (ch: Channel) => (
              <span
                className='inline-flex items-center'
                onPointerDown={(e: ReactMouseEvent) => {
                  shiftHeldRef.current = e.shiftKey
                }}
              >
                <Checkbox
                  checked={selection.selectedIds.has(ch.id)}
                  disabled={saving}
                  onCheckedChange={(v) => {
                    selection.toggleRow(ch.id, Boolean(v), shiftHeldRef.current)
                    shiftHeldRef.current = false
                  }}
                  aria-label={ch.name}
                />
              </span>
            ),
          },
        ]
      : []),
    {
      id: 'channel',
      header: t('Channel'),
      cell: (ch: Channel) => (
        <ChannelNameCell channel={ch} error={rowErrors[ch.id]} />
      ),
    },
    {
      id: 'priority',
      header: (
        <ColumnHelpHeader
          title={t('Priority')}
          helpText={t(
            'Higher priority channels are selected first (integer from {{min}} to {{max}})',
            { min: PRIORITY_MIN, max: ROUTING_MAX }
          )}
        />
      ),
      className: 'w-[152px]',
      cell: (ch: Channel) => (
        <RoutingSpinnerCell
          kind='priority'
          channel={ch}
          value={valuesOf(ch).priority}
          saving={saving}
          onChange={(priority) => setValue(ch, { priority })}
        />
      ),
    },
    {
      id: 'weight',
      header: (
        <ColumnHelpHeader
          title={t('Weight')}
          helpText={t(
            'Used for load balancing among channels with the same priority; higher weight receives more requests (integer from 0 to {{max}})',
            { max: ROUTING_MAX }
          )}
        />
      ),
      className: 'w-[152px]',
      cell: (ch: Channel) => (
        <RoutingSpinnerCell
          kind='weight'
          channel={ch}
          value={valuesOf(ch).weight}
          saving={saving}
          onChange={(weight) => setValue(ch, { weight })}
        />
      ),
    },
  ]

  let saveButtonContent: ReactNode = t('Save')
  if (saving) {
    saveButtonContent = (
      <>
        <Spinner />
        {t('Saving...')}
      </>
    )
  } else if (failedCount > 0) {
    saveButtonContent = t('Retry save ({{count}})', { count: changed.length })
  } else if (changed.length > 0) {
    saveButtonContent = t('Save changes ({{count}})', { count: changed.length })
  }

  let bodyContent: ReactNode = null
  if (channelsQuery.isLoading) {
    bodyContent = <LoadingState />
  } else if (channelsQuery.isError) {
    bodyContent = (
      <ErrorState
        title={t(
          'Failed to fetch channels with this tag. Please try again later'
        )}
        onRetry={() => void channelsQuery.refetch()}
      />
    )
  } else if (channels.length === 0) {
    bodyContent = <EmptyState title={t('No channels')} />
  } else {
    bodyContent = (
      <div className='grid min-w-0 gap-4 md:grid-cols-[minmax(0,1fr)_348px]'>
        <div className='flex min-w-0 flex-col gap-2.5'>
          <div className='flex min-h-8 flex-wrap items-center justify-between gap-2'>
            <div className='flex items-center gap-2 text-xs'>
              <span className='text-muted-foreground tabular-nums'>
                {t('Total {{count}} channels', { count: channels.length })}
              </span>
              <Button
                type='button'
                variant={batchMode ? 'default' : 'outline'}
                size='xs'
                aria-pressed={batchMode}
                className='h-7 gap-1'
                disabled={saving || channels.length === 0}
                onClick={toggleBatchMode}
              >
                <CheckSquare className='size-3.5' />
                {t('Batch mode')}
              </Button>
            </div>

            {channels.length > 5 && (
              <div className='relative w-52'>
                <Input
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                  placeholder={t('Filter by channel name or ID')}
                  className='h-8 pr-7 text-xs md:text-xs'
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
            )}
          </div>

          <WheelScrollGuard className='max-h-80 overflow-y-auto overscroll-contain rounded-md border'>
            <StaticDataTable
              className='overflow-visible rounded-none border-0'
              tableProps={{ withContainer: false }}
              tableClassName='w-full table-fixed'
              data={filtered}
              getRowKey={(ch) => ch.id}
              getRowClassName={(ch) =>
                cn(
                  rowErrors[ch.id] && 'bg-destructive/5',
                  !rowErrors[ch.id] && isRowChanged(ch) && 'bg-primary/5',
                  !rowErrors[ch.id] &&
                    !isRowChanged(ch) &&
                    batchMode &&
                    selection.selectedIds.has(ch.id) &&
                    'bg-muted/40'
                )
              }
              emptyContent={
                <p className='text-muted-foreground p-6 text-center text-sm'>
                  {t('No matching channels')}
                </p>
              }
              columns={columns}
            />
          </WheelScrollGuard>
        </div>

        <PendingChangesPanel
          changed={changed}
          valuesOf={valuesOf}
          rowErrors={rowErrors}
          saving={saving}
          onRevertRow={revertRow}
          onResetAll={resetAll}
        />
      </div>
    )
  }

  return (
    <>
      <Dialog
        open
        onOpenChange={(open) => {
          if (!open) handleRequestClose()
        }}
        title={
          <span className='inline-flex max-w-full min-w-0 items-center gap-1.5 pr-6'>
            <span className='shrink-0'>
              {t('Batch set priority and weight')}:
            </span>
            <TruncatedText
              text={props.tag}
              side='bottom'
              className='cursor-default font-medium'
            />
          </span>
        }
        description={t(
          'Adjust individual channels or use Batch mode to set multiple at once. Changes apply on save.'
        )}
        contentClassName='max-h-[min(90dvh,var(--dialog-available-height))] overflow-y-auto sm:max-w-5xl'
        footer={
          <div className='flex w-full flex-wrap items-center justify-between gap-2'>
            <div className='flex flex-wrap items-center gap-2'>
              {isReady && failedCount > 0 && (
                <Badge variant='destructive' className='gap-1 tabular-nums'>
                  <AlertCircle className='size-3' />
                  {t('{{count}} failed to save', { count: failedCount })}
                </Badge>
              )}
            </div>

            <div className='flex flex-wrap items-center gap-2'>
              <Button
                variant='outline'
                disabled={saving}
                onClick={handleRequestClose}
              >
                {t('Cancel')}
              </Button>
              <Button
                disabled={!isReady || changed.length === 0 || saving}
                onClick={() => void save()}
              >
                {saveButtonContent}
              </Button>
            </div>
          </div>
        }
      >
        <div className='min-w-0 space-y-3'>{bodyContent}</div>

        {isReady && batchMode && (
          <div className='fixed bottom-6 left-1/2 z-50 w-max max-w-[calc(100vw-2rem)] -translate-x-1/2 rounded-xl transition-all delay-100 duration-300 ease-out hover:scale-105'>
            <div
              role='toolbar'
              aria-label={t('Batch mode toolbar')}
              className='bg-background/95 supports-[backdrop-filter]:bg-background/60 flex flex-wrap items-center gap-2 rounded-xl border p-2 text-xs shadow-xl backdrop-blur-lg'
            >
              <Tooltip>
                <TooltipTrigger
                  delay={TOOLTIP_DELAY_MS}
                  render={
                    <Button
                      variant='outline'
                      size='icon'
                      className='size-6'
                      aria-label={t('Exit batch mode')}
                      onClick={exitBatchMode}
                    />
                  }
                >
                  <X className='size-3.5' />
                </TooltipTrigger>
                <TooltipContent>{t('Exit batch mode')}</TooltipContent>
              </Tooltip>

              <Separator orientation='vertical' className='h-5' />

              <Button
                type='button'
                variant={selection.allVisibleSelected ? 'secondary' : 'outline'}
                size='xs'
                className='h-7 px-2.5'
                disabled={saving || filtered.length === 0}
                onClick={handleToggleSelectAll}
              >
                {selection.allVisibleSelected
                  ? t('Deselect all')
                  : t('Select all')}
              </Button>

              <div className='flex items-center gap-1'>
                <Badge
                  variant={
                    selection.selectedChannels.length > 0
                      ? 'default'
                      : 'secondary'
                  }
                  className='min-w-6 rounded-lg tabular-nums'
                >
                  {selection.selectedChannels.length}
                </Badge>
                <span className='text-muted-foreground font-medium'>
                  {t('selected')}
                </span>
                {selection.hiddenSelectedCount > 0 && (
                  <Tooltip>
                    <TooltipTrigger
                      delay={TOOLTIP_DELAY_MS}
                      render={
                        <Button
                          type='button'
                          variant='outline'
                          size='xs'
                          className='border-warning/40 bg-warning/10 text-warning h-5 px-1.5 text-[11px]'
                          onClick={selection.keepOnlyVisible}
                        />
                      }
                    >
                      {t('{{count}} hidden', {
                        count: selection.hiddenSelectedCount,
                      })}
                    </TooltipTrigger>
                    <TooltipContent>
                      {t(
                        '{{count}} selected channels are hidden by the current filter. Click to keep only visible selections.',
                        { count: selection.hiddenSelectedCount }
                      )}
                    </TooltipContent>
                  </Tooltip>
                )}
              </div>

              <Separator orientation='vertical' className='h-5' />

              <label className='flex items-center gap-1.5'>
                <span className='text-muted-foreground'>{t('Priority')}</span>
                <Input
                  ref={priorityInputRef}
                  value={priorityRaw}
                  disabled={saving}
                  onChange={(e) =>
                    setPriorityRaw((prev) =>
                      sanitizeBoundedIntInput(
                        e.target.value,
                        prev,
                        PRIORITY_MIN,
                        ROUTING_MAX
                      )
                    )
                  }
                  onBlur={() => {
                    if (priorityRaw === '-') setPriorityRaw('')
                  }}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault()
                      applyBatch()
                    }
                  }}
                  placeholder={t('Enter value')}
                  className='bg-background h-7 w-20 font-mono text-xs tabular-nums'
                />
              </label>

              <label className='flex items-center gap-1.5'>
                <span className='text-muted-foreground'>{t('Weight')}</span>
                <Input
                  inputMode='numeric'
                  value={weightRaw}
                  disabled={saving}
                  onChange={(e) =>
                    setWeightRaw((prev) =>
                      sanitizeBoundedIntInput(
                        e.target.value,
                        prev,
                        0,
                        ROUTING_MAX
                      )
                    )
                  }
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault()
                      applyBatch()
                    }
                  }}
                  placeholder={t('Enter value')}
                  className='bg-background h-7 w-20 font-mono text-xs tabular-nums'
                />
              </label>

              <Button
                size='xs'
                className='h-7 px-3'
                disabled={!canApplyBatch || saving}
                onClick={applyBatch}
              >
                {t('Apply to list')}
              </Button>
            </div>
          </div>
        )}
      </Dialog>

      <ConfirmDialog
        open={discardOpen}
        onOpenChange={setDiscardOpen}
        title={t('Discard unsaved changes?')}
        desc={t(
          'You have {{count}} channels with unsaved priority or weight changes. Closing will discard them.',
          { count: changed.length }
        )}
        confirmText={t('Discard changes')}
        destructive
        handleConfirm={() => {
          setDiscardOpen(false)
          props.onOpenChange(false)
        }}
      />
    </>
  )
}
