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
  AlertTriangle,
  ArrowLeftRight,
  Filter,
  Plus,
  RotateCcw,
  Search,
  Tags,
  X,
} from 'lucide-react'
import { useMemo, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { dotColorMap } from '@/components/status-badge'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Spinner } from '@/components/ui/spinner'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { handleServerError } from '@/lib/handle-server-error'
import { getLobeIcon } from '@/lib/lobe-icon'
import { cn } from '@/lib/utils'

import { batchSetChannelTag } from '../../api'
import { CHANNEL_STATUS, CHANNEL_STATUS_CONFIG } from '../../constants'
import { useAllChannels } from '../../hooks/use-tag-channels'
import { channelsQueryKeys, getChannelTypeIcon } from '../../lib'
import type { Channel } from '../../types'
import {
  ScrollSafeTooltip,
  TruncatedText,
  WheelScrollGuard,
} from './tag-dialog-primitives'

const TOOLTIP_DELAY_MS = 100
const ALL_OTHER_TAGS_VALUE = '__all__'

type CandidateScope = 'all' | 'untagged' | 'other'

type LastMove = {
  direction: 'to-left' | 'to-right'
  channel: Channel
}

type TagMembersDialogProps = {
  tag: string
  onOpenChange: (open: boolean) => void
}

function ChannelIdentity(props: { channel: Channel }) {
  const { t } = useTranslation()
  const ch = props.channel
  const cfg =
    CHANNEL_STATUS_CONFIG[ch.status as keyof typeof CHANNEL_STATUS_CONFIG] ??
    CHANNEL_STATUS_CONFIG[CHANNEL_STATUS.UNKNOWN]
  return (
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
      <span className='shrink-0'>
        {getLobeIcon(`${getChannelTypeIcon(ch.type)}.Color`, 14)}
      </span>
      <TruncatedText text={ch.name} className='text-xs font-medium' />
      <span className='text-muted-foreground shrink-0 text-xs tabular-nums'>
        #{ch.id}
      </span>
    </div>
  )
}

function ChannelFilterInput(props: {
  value: string
  onChange: (value: string) => void
  placeholder: string
  clearLabel: string
}) {
  return (
    <div className='relative min-w-0 flex-1'>
      <Search className='text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2' />
      <Input
        value={props.value}
        onChange={(e) => props.onChange(e.target.value)}
        placeholder={props.placeholder}
        className='h-8 pr-7 pl-8 text-xs md:text-xs'
      />
      {props.value && (
        <Button
          type='button'
          variant='ghost'
          size='icon-xs'
          aria-label={props.clearLabel}
          onClick={() => props.onChange('')}
          className='text-muted-foreground absolute top-1/2 right-1 -translate-y-1/2'
        >
          <X />
        </Button>
      )}
    </div>
  )
}

function matchesChannelQuery(ch: Channel, raw: string) {
  const q = raw.trim().toLowerCase()
  if (!q) return true
  const idQ = q.replace(/^#/, '')
  return (
    ch.name.toLowerCase().includes(q) ||
    (idQ !== '' && String(ch.id).includes(idQ))
  )
}

function normalizeTag(tag: string | null | undefined): string | null {
  return tag && tag.length > 0 ? tag : null
}

/**
 * Dual-pane live transfer dialog for managing channels associated with a tag.
 * Left pane shows live tag members (guarding at least 1 member); right pane
 * lists available untagged and other-tag channels with scope & source-tag filters.
 */
export function TagMembersDialog(props: TagMembersDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const channelsQuery = useAllChannels(true)

  // Local overrides applied after partial save success (e.g. additions saved while removals failed)
  const [savedTagOverrides, setSavedTagOverrides] = useState<
    Record<number, string | null>
  >({})
  // LIFO move ordering so newly moved channels always appear at row 0
  const [addedOrder, setAddedOrder] = useState<number[]>([])
  const [removedOrder, setRemovedOrder] = useState<number[]>([])
  const [saving, setSaving] = useState(false)
  const [discardOpen, setDiscardOpen] = useState(false)
  const [confirmTransferOpen, setConfirmTransferOpen] = useState(false)

  const [leftSearch, setLeftSearch] = useState('')
  const [rightSearch, setRightSearch] = useState('')
  const [rightScope, setRightScope] = useState<CandidateScope>('all')
  const [sourceTagFilter, setSourceTagFilter] =
    useState<string>(ALL_OTHER_TAGS_VALUE)
  const [changesOnly, setChangesOnly] = useState(false)
  const [lastMove, setLastMove] = useState<LastMove | null>(null)

  const leftListRef = useRef<HTMLUListElement>(null)
  const rightListRef = useRef<HTMLUListElement>(null)

  const channels = useMemo(() => {
    const raw = channelsQuery.data ?? []
    return raw.map((ch) => {
      if (ch.id in savedTagOverrides) {
        return { ...ch, tag: savedTagOverrides[ch.id] }
      }
      return ch
    })
  }, [channelsQuery.data, savedTagOverrides])

  const channelMap = useMemo(
    () => new Map(channels.map((ch) => [ch.id, ch])),
    [channels]
  )
  const addedSet = useMemo(() => new Set(addedOrder), [addedOrder])
  const removedSet = useMemo(() => new Set(removedOrder), [removedOrder])

  const addedList = useMemo(
    () =>
      addedOrder
        .map((id) => channelMap.get(id))
        .filter((ch): ch is Channel => Boolean(ch)),
    [addedOrder, channelMap]
  )
  const removedList = useMemo(
    () =>
      removedOrder
        .map((id) => channelMap.get(id))
        .filter((ch): ch is Channel => Boolean(ch)),
    [removedOrder, channelMap]
  )
  const originalMembers = useMemo(
    () => channels.filter((ch) => normalizeTag(ch.tag) === props.tag),
    [channels, props.tag]
  )
  const originalOthers = useMemo(
    () => channels.filter((ch) => normalizeTag(ch.tag) !== props.tag),
    [channels, props.tag]
  )
  const transferList = useMemo(
    () =>
      addedList.filter((ch) => {
        const currentTag = normalizeTag(ch.tag)
        return Boolean(currentTag && currentTag !== props.tag)
      }),
    [addedList, props.tag]
  )

  const liveMembers = useMemo(
    () => [
      ...addedList,
      ...originalMembers.filter((ch) => !removedSet.has(ch.id)),
    ],
    [addedList, originalMembers, removedSet]
  )
  const liveCandidates = useMemo(
    () => [
      ...removedList,
      ...originalOthers.filter((ch) => !addedSet.has(ch.id)),
    ],
    [removedList, originalOthers, addedSet]
  )

  const otherTagOptions = useMemo(() => {
    const counts = new Map<string, number>()
    for (const ch of liveCandidates) {
      const currentTag = normalizeTag(ch.tag)
      if (currentTag && currentTag !== props.tag) {
        counts.set(currentTag, (counts.get(currentTag) ?? 0) + 1)
      }
    }
    return [...counts.entries()].sort((a, b) => a[0].localeCompare(b[0]))
  }, [liveCandidates, props.tag])

  const effectiveSourceTagFilter =
    rightScope === 'other' &&
    sourceTagFilter !== ALL_OTHER_TAGS_VALUE &&
    otherTagOptions.some(([tag]) => tag === sourceTagFilter)
      ? sourceTagFilter
      : ALL_OTHER_TAGS_VALUE

  const changeCount = addedList.length + removedList.length
  const activeChangesOnly = changeCount > 0 && changesOnly

  const visibleMembers = useMemo(
    () =>
      liveMembers.filter((ch) => {
        if (activeChangesOnly && !addedSet.has(ch.id)) return false
        return matchesChannelQuery(ch, leftSearch)
      }),
    [liveMembers, activeChangesOnly, addedSet, leftSearch]
  )

  const visibleCandidates = useMemo(
    () =>
      liveCandidates.filter((ch) => {
        if (activeChangesOnly && !removedSet.has(ch.id)) return false
        const currentTag = normalizeTag(ch.tag)
        if (
          rightScope === 'untagged' &&
          Boolean(currentTag) &&
          currentTag !== props.tag
        ) {
          return false
        }
        if (
          rightScope === 'other' &&
          (!currentTag || currentTag === props.tag)
        ) {
          return false
        }
        if (
          rightScope === 'other' &&
          effectiveSourceTagFilter !== ALL_OTHER_TAGS_VALUE &&
          currentTag !== effectiveSourceTagFilter
        ) {
          return false
        }
        return matchesChannelQuery(ch, rightSearch)
      }),
    [
      liveCandidates,
      activeChangesOnly,
      removedSet,
      rightScope,
      effectiveSourceTagFilter,
      rightSearch,
      props.tag,
    ]
  )

  const showLeftHiddenBanner = useMemo(() => {
    if (!lastMove || lastMove.direction !== 'to-left') return false
    const inMembers = liveMembers.some((ch) => ch.id === lastMove.channel.id)
    const visible = visibleMembers.some((ch) => ch.id === lastMove.channel.id)
    return inMembers && !visible
  }, [lastMove, liveMembers, visibleMembers])

  const showRightHiddenBanner = useMemo(() => {
    if (!lastMove || lastMove.direction !== 'to-right') return false
    const inCandidates = liveCandidates.some(
      (ch) => ch.id === lastMove.channel.id
    )
    const visible = visibleCandidates.some(
      (ch) => ch.id === lastMove.channel.id
    )
    return inCandidates && !visible
  }, [lastMove, liveCandidates, visibleCandidates])

  const scrollPaneToChannel = (
    side: 'left' | 'right',
    channelId: number,
    atTop: boolean
  ) => {
    requestAnimationFrame(() => {
      const list = side === 'left' ? leftListRef.current : rightListRef.current
      if (!list) return
      if (atTop) {
        if (typeof list.scrollTo === 'function') {
          list.scrollTo({ top: 0, behavior: 'smooth' })
        }
        return
      }
      const row = list.querySelector<HTMLElement>(
        `li[data-ch-id="${channelId}"]`
      )
      if (row && typeof row.scrollIntoView === 'function') {
        row.scrollIntoView({ block: 'nearest', behavior: 'smooth' })
      } else if (typeof list.scrollTo === 'function') {
        list.scrollTo({ top: 0, behavior: 'smooth' })
      }
    })
  }

  const moveToTag = (ch: Channel) => {
    if (saving) return
    const wasOrigMember = normalizeTag(ch.tag) === props.tag
    if (wasOrigMember) {
      setRemovedOrder((prev) => prev.filter((id) => id !== ch.id))
    } else {
      setAddedOrder((prev) => [ch.id, ...prev.filter((id) => id !== ch.id)])
    }
    setLastMove({ direction: 'to-left', channel: ch })

    const visibleNow =
      !(activeChangesOnly && wasOrigMember) &&
      matchesChannelQuery(ch, leftSearch)
    if (visibleNow) {
      scrollPaneToChannel('left', ch.id, !wasOrigMember)
    }
  }

  const removeFromTag = (ch: Channel) => {
    if (saving || liveMembers.length <= 1) return
    const wasOrigMember = normalizeTag(ch.tag) === props.tag
    if (wasOrigMember) {
      setRemovedOrder((prev) => [ch.id, ...prev.filter((id) => id !== ch.id)])
    } else {
      setAddedOrder((prev) => prev.filter((id) => id !== ch.id))
    }
    setLastMove({ direction: 'to-right', channel: ch })

    const currentTag = normalizeTag(ch.tag)
    const matchesScope =
      (rightScope !== 'untagged' || !currentTag || currentTag === props.tag) &&
      (rightScope !== 'other' ||
        (Boolean(currentTag) &&
          currentTag !== props.tag &&
          (effectiveSourceTagFilter === ALL_OTHER_TAGS_VALUE ||
            currentTag === effectiveSourceTagFilter)))
    const visibleNow =
      !(activeChangesOnly && !wasOrigMember) &&
      matchesScope &&
      matchesChannelQuery(ch, rightSearch)
    if (visibleNow) {
      scrollPaneToChannel('right', ch.id, wasOrigMember)
    }
  }

  const revealLastMove = (move: LastMove) => {
    const isOrigMember = normalizeTag(move.channel.tag) === props.tag
    if (move.direction === 'to-left') {
      setLeftSearch('')
      if (changesOnly && isOrigMember) setChangesOnly(false)
      scrollPaneToChannel('left', move.channel.id, !isOrigMember)
    } else {
      setRightSearch('')
      setRightScope('all')
      setSourceTagFilter(ALL_OTHER_TAGS_VALUE)
      if (changesOnly && !isOrigMember) setChangesOnly(false)
      scrollPaneToChannel('right', move.channel.id, isOrigMember)
    }
    setLastMove(null)
  }

  const resetAll = () => {
    setAddedOrder([])
    setRemovedOrder([])
    setChangesOnly(false)
    setLastMove(null)
  }

  const handleRequestClose = () => {
    if (saving) return
    if (changeCount > 0) {
      setDiscardOpen(true)
      return
    }
    props.onOpenChange(false)
  }

  const executeSave = async () => {
    if (changeCount === 0 || saving) return
    setSaving(true)

    const addIds = addedList.map((ch) => ch.id)
    const removeIds = removedList.map((ch) => ch.id)
    let addedSucceeded = false

    try {
      // Execute additions first so a tag never temporarily drops to 0 members
      // when replacing its only channel(s).
      if (addIds.length > 0) {
        const addResponse = await batchSetChannelTag({
          ids: addIds,
          tag: props.tag,
        })
        if (!addResponse.success) {
          handleServerError(addResponse, t('Failed to update tag members'))
          return
        }
        addedSucceeded = true
        setSavedTagOverrides((prev) => {
          const next = { ...prev }
          for (const id of addIds) next[id] = props.tag
          return next
        })
        setAddedOrder([])
      }

      if (removeIds.length > 0) {
        const removeResponse = await batchSetChannelTag({
          ids: removeIds,
          tag: null,
        })
        if (!removeResponse.success) {
          if (addedSucceeded) {
            toast.error(
              t(
                'Added {{added}} channels, but failed to remove {{removed}} (unsaved changes kept for retry)',
                { added: addIds.length, removed: removeIds.length }
              )
            )
          } else {
            handleServerError(removeResponse, t('Failed to update tag members'))
          }
          return
        }
      }

      if (addIds.length > 0 && removeIds.length > 0) {
        toast.success(
          t('Tag members saved: {{added}} added, {{removed}} removed', {
            added: addIds.length,
            removed: removeIds.length,
          })
        )
      } else if (addIds.length > 0) {
        toast.success(
          t('Added {{count}} channels to tag "{{tag}}"', {
            count: addIds.length,
            tag: props.tag,
          })
        )
      } else {
        toast.success(
          t('Removed {{count}} channels from tag "{{tag}}"', {
            count: removeIds.length,
            tag: props.tag,
          })
        )
      }
      props.onOpenChange(false)
    } catch (error) {
      if (addedSucceeded && removeIds.length > 0) {
        toast.error(
          t(
            'Added {{added}} channels, but failed to remove {{removed}} (unsaved changes kept for retry)',
            { added: addIds.length, removed: removeIds.length }
          )
        )
      } else {
        handleServerError(error, t('Failed to update tag members'))
      }
    } finally {
      setSaving(false)
      void queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.lists(),
      })
    }
  }

  const handleSaveClick = () => {
    if (changeCount === 0 || saving) return
    if (transferList.length > 0) {
      setConfirmTransferOpen(true)
      return
    }
    void executeSave()
  }

  const isReady = channelsQuery.isSuccess && channels.length > 0
  const searchPlaceholder = t('Filter by channel name or ID')
  const clearSearchLabel = t('Clear search')
  const transferSourceTags = [
    ...new Set(
      transferList
        .map((ch) => normalizeTag(ch.tag))
        .filter((tag): tag is string => Boolean(tag))
    ),
  ].join(', ')

  const blockLastTooltip = t(
    'A tag must keep at least 1 member. Use "Remove tag" to disband it.'
  )

  let rightEmptyText = t('No matching channels')
  if (activeChangesOnly) {
    rightEmptyText = t('No pending changes in this list')
  } else if (liveCandidates.length === 0) {
    rightEmptyText = t('No other channels available')
  }

  let saveButtonContent: ReactNode = t('Save')
  if (saving) {
    saveButtonContent = (
      <>
        <Spinner />
        {t('Saving...')}
      </>
    )
  } else if (changeCount > 0) {
    saveButtonContent = t('Save changes ({{count}})', { count: changeCount })
  }

  let bodyContent: ReactNode = null
  if (channelsQuery.isLoading) {
    bodyContent = <LoadingState />
  } else if (channelsQuery.isError) {
    bodyContent = (
      <ErrorState
        title={t('Failed to load channels. Please try again later.')}
        onRetry={() => void channelsQuery.refetch()}
      />
    )
  } else if (channels.length === 0) {
    bodyContent = <EmptyState title={t('No channels')} />
  } else {
    bodyContent = (
      <div className='grid min-w-0 items-stretch gap-3 md:grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)]'>
        {/* Left Pane: Live Tag Members */}
        <div className='flex min-w-0 flex-col gap-2'>
          <div className='flex min-h-7 items-center justify-between gap-2'>
            <div className='flex min-w-0 items-center gap-1.5 text-xs font-medium'>
              <span className='truncate'>{t('Tag members')}</span>
              <Badge
                variant='default'
                className='h-5 shrink-0 px-1.5 tabular-nums'
              >
                {liveMembers.length}
              </Badge>
            </div>
          </div>

          <ChannelFilterInput
            value={leftSearch}
            onChange={setLeftSearch}
            placeholder={searchPlaceholder}
            clearLabel={clearSearchLabel}
          />

          <WheelScrollGuard
            scrollSelector='[data-scroll-list]'
            className='bg-muted/20 flex h-[min(450px,50dvh)] flex-col overflow-hidden rounded-lg border'
          >
            {showLeftHiddenBanner && lastMove && (
              <div className='bg-primary/10 text-primary flex shrink-0 items-center justify-between gap-2 border-b px-3 py-1.5 text-xs'>
                <span className='min-w-0 truncate'>
                  {t('Added "{{name}}" (hidden by current filter)', {
                    name: lastMove.channel.name,
                  })}
                </span>
                <Button
                  type='button'
                  variant='ghost'
                  size='xs'
                  className='text-primary hover:bg-primary/15 h-5 shrink-0 px-1.5 text-[11px]'
                  onClick={() => revealLastMove(lastMove)}
                >
                  {t('Clear filter')}
                </Button>
              </div>
            )}

            <ul
              ref={leftListRef}
              data-scroll-list=''
              className='flex-1 divide-y overflow-y-auto overscroll-contain'
            >
              {visibleMembers.map((ch) => {
                const isNew = addedSet.has(ch.id)
                const currentTag = normalizeTag(ch.tag)
                const isTransfer =
                  isNew && Boolean(currentTag && currentTag !== props.tag)
                const isLastLocked = liveMembers.length <= 1

                let statusBadge: ReactNode = null
                if (isTransfer && currentTag) {
                  statusBadge = (
                    <Badge
                      variant='outline'
                      className='border-warning/50 bg-warning/10 text-warning max-w-28 text-[10px] font-normal'
                    >
                      <TruncatedText
                        text={t('From {{tag}}', { tag: currentTag })}
                      />
                    </Badge>
                  )
                } else if (isNew) {
                  statusBadge = (
                    <Badge
                      variant='outline'
                      className='border-primary/40 bg-primary/10 text-primary text-[10px] font-normal'
                    >
                      {t('Newly added')}
                    </Badge>
                  )
                }

                return (
                  <li
                    key={ch.id}
                    data-ch-id={ch.id}
                    className={cn(
                      'bg-background flex min-w-0 items-center justify-between gap-2 px-3 py-2 text-xs',
                      isNew && 'bg-primary/5'
                    )}
                  >
                    <div className='min-w-0 flex-1'>
                      <ChannelIdentity channel={ch} />
                    </div>
                    <div className='flex shrink-0 items-center gap-1.5'>
                      {statusBadge}

                      {isLastLocked ? (
                        <ScrollSafeTooltip
                          trigger={
                            <span className='inline-flex cursor-not-allowed'>
                              <Button
                                type='button'
                                variant='ghost'
                                size='icon-xs'
                                disabled
                                aria-label={blockLastTooltip}
                                className='text-muted-foreground size-6 shrink-0'
                              >
                                <X className='size-3.5' />
                              </Button>
                            </span>
                          }
                          content={blockLastTooltip}
                          contentClassName='max-w-xs'
                        />
                      ) : (
                        <Button
                          type='button'
                          variant='ghost'
                          size='icon-xs'
                          disabled={saving}
                          aria-label={t('Remove {{name}}', { name: ch.name })}
                          onClick={() => removeFromTag(ch)}
                          className='text-muted-foreground hover:text-destructive size-6 shrink-0'
                        >
                          <X className='size-3.5' />
                        </Button>
                      )}
                    </div>
                  </li>
                )
              })}
              {visibleMembers.length === 0 && (
                <li className='text-muted-foreground py-16 text-center text-xs'>
                  {activeChangesOnly
                    ? t('No pending changes in this list')
                    : t('No matching members')}
                </li>
              )}
            </ul>
          </WheelScrollGuard>
        </div>

        {/* Center Bidirectional Transfer Indicator */}
        <div className='text-muted-foreground hidden items-center justify-center pt-16 md:flex'>
          <ArrowLeftRight className='size-4 opacity-50' aria-hidden='true' />
        </div>

        {/* Right Pane: Available Candidate Channels */}
        <div className='flex min-w-0 flex-col gap-2'>
          <div className='flex min-h-7 flex-wrap items-center justify-between gap-1.5'>
            <div className='flex min-w-0 items-center gap-1.5 text-xs font-medium'>
              <span className='truncate'>{t('Available channels')}</span>
              <Badge
                variant='secondary'
                className='h-5 shrink-0 px-1.5 tabular-nums'
              >
                {liveCandidates.length}
              </Badge>
            </div>
            <div className='bg-muted/60 inline-flex shrink-0 rounded-md border p-0.5 text-[11px]'>
              {(
                [
                  ['all', t('All')],
                  ['untagged', t('Untagged')],
                  ['other', t('Other tags')],
                ] as const
              ).map(([scopeKey, label]) => (
                <Button
                  key={scopeKey}
                  type='button'
                  variant={rightScope === scopeKey ? 'secondary' : 'ghost'}
                  size='xs'
                  className='h-5 px-1.5 text-[11px]'
                  onClick={() => {
                    setRightScope(scopeKey)
                    if (scopeKey !== 'other') {
                      setSourceTagFilter(ALL_OTHER_TAGS_VALUE)
                    }
                  }}
                >
                  {label}
                </Button>
              ))}
            </div>
          </div>

          <div className='flex items-center gap-1.5'>
            <ChannelFilterInput
              value={rightSearch}
              onChange={setRightSearch}
              placeholder={searchPlaceholder}
              clearLabel={clearSearchLabel}
            />
            {rightScope === 'other' && otherTagOptions.length > 0 && (
              <Select
                items={[
                  {
                    value: ALL_OTHER_TAGS_VALUE,
                    label: t('All other tags'),
                  },
                  ...otherTagOptions.map(([tag, count]) => ({
                    value: tag,
                    label: `${tag} (${count})`,
                  })),
                ]}
                value={effectiveSourceTagFilter}
                onValueChange={(value) =>
                  setSourceTagFilter(value ?? ALL_OTHER_TAGS_VALUE)
                }
              >
                <SelectTrigger
                  aria-label={t('Filter by source tag')}
                  className='h-8 w-36 shrink-0 px-2 text-xs'
                >
                  <SelectValue className='truncate' />
                </SelectTrigger>
                <SelectContent align='end' alignItemWithTrigger={false}>
                  <SelectGroup>
                    <SelectItem value={ALL_OTHER_TAGS_VALUE}>
                      {t('All other tags')}
                    </SelectItem>
                    {otherTagOptions.map(([tag, count]) => (
                      <SelectItem key={tag} value={tag}>
                        {tag} ({count})
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            )}
          </div>

          <WheelScrollGuard
            scrollSelector='[data-scroll-list]'
            className='bg-muted/20 flex h-[min(450px,50dvh)] flex-col overflow-hidden rounded-lg border'
          >
            {showRightHiddenBanner && lastMove && (
              <div className='bg-destructive/10 text-destructive flex shrink-0 items-center justify-between gap-2 border-b px-3 py-1.5 text-xs'>
                <span className='min-w-0 truncate'>
                  {t('Removed "{{name}}" (hidden by current filter)', {
                    name: lastMove.channel.name,
                  })}
                </span>
                <Button
                  type='button'
                  variant='ghost'
                  size='xs'
                  className='text-destructive hover:bg-destructive/15 h-5 shrink-0 px-1.5 text-[11px]'
                  onClick={() => revealLastMove(lastMove)}
                >
                  {t('Clear filter')}
                </Button>
              </div>
            )}

            <ul
              ref={rightListRef}
              data-scroll-list=''
              className='flex-1 divide-y overflow-y-auto overscroll-contain'
            >
              {visibleCandidates.map((ch) => {
                const currentTag = normalizeTag(ch.tag)
                const wasMember = currentTag === props.tag

                let statusBadge: ReactNode = null
                if (wasMember) {
                  statusBadge = (
                    <Badge
                      variant='outline'
                      className='border-destructive/40 bg-destructive/10 text-destructive text-[10px] font-normal'
                    >
                      {t('Removed from tag')}
                    </Badge>
                  )
                } else if (currentTag) {
                  statusBadge = (
                    <Badge
                      variant='outline'
                      className='max-w-28 text-[10px] font-normal'
                    >
                      <Tags className='size-2.5 shrink-0' />
                      <TruncatedText text={currentTag} />
                    </Badge>
                  )
                }

                return (
                  <li
                    key={ch.id}
                    data-ch-id={ch.id}
                    className={cn(
                      'bg-background flex min-w-0 items-center justify-between gap-2 px-3 py-2 text-xs',
                      wasMember && 'bg-destructive/5'
                    )}
                  >
                    <div className='min-w-0 flex-1'>
                      <ChannelIdentity channel={ch} />
                    </div>
                    <div className='flex shrink-0 items-center gap-1.5'>
                      {statusBadge}
                      <Button
                        type='button'
                        variant='ghost'
                        size='icon-xs'
                        disabled={saving}
                        aria-label={t('Add {{name}}', { name: ch.name })}
                        onClick={() => moveToTag(ch)}
                        className='text-muted-foreground hover:text-primary size-6 shrink-0'
                      >
                        <Plus className='size-3.5' />
                      </Button>
                    </div>
                  </li>
                )
              })}
              {visibleCandidates.length === 0 && (
                <li className='text-muted-foreground py-16 text-center text-xs'>
                  {rightEmptyText}
                </li>
              )}
            </ul>
          </WheelScrollGuard>
        </div>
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
            <span className='shrink-0'>{t('Manage tag members')}:</span>
            <TruncatedText
              text={props.tag}
              side='bottom'
              className='font-medium'
            />
          </span>
        }
        description={t(
          'Add or remove channels associated with this tag without affecting their settings or status.'
        )}
        contentClassName='max-h-[min(90dvh,var(--dialog-available-height))] overflow-y-auto sm:max-w-4xl'
        footer={
          <div className='flex w-full flex-wrap items-center justify-between gap-2'>
            <div className='text-muted-foreground flex flex-wrap items-center gap-2 text-xs tabular-nums'>
              {isReady && changeCount > 0 && (
                <>
                  <Tooltip>
                    <TooltipTrigger
                      delay={TOOLTIP_DELAY_MS}
                      render={
                        <Button
                          type='button'
                          variant={activeChangesOnly ? 'secondary' : 'outline'}
                          size='xs'
                          aria-pressed={activeChangesOnly}
                          onClick={() => setChangesOnly((v) => !v)}
                          className={cn(
                            'h-6 gap-1.5 px-2 text-xs tabular-nums',
                            activeChangesOnly &&
                              'border-primary/50 text-foreground'
                          )}
                        />
                      }
                    >
                      <Filter className='size-3' />
                      <span>
                        {t('Added')}{' '}
                        <strong className='text-primary'>
                          {addedList.length}
                        </strong>{' '}
                        · {t('Removed', { context: 'tag_member' })}{' '}
                        <strong className='text-destructive'>
                          {removedList.length}
                        </strong>
                      </span>
                      {activeChangesOnly && (
                        <span className='text-primary text-[11px]'>
                          ({t('Changes only')})
                        </span>
                      )}
                    </TooltipTrigger>
                    <TooltipContent side='top'>
                      {activeChangesOnly
                        ? t('Click to show all channels')
                        : t('Click to show changes only')}
                    </TooltipContent>
                  </Tooltip>

                  <Button
                    type='button'
                    variant='ghost'
                    size='xs'
                    disabled={saving}
                    onClick={resetAll}
                    className='text-muted-foreground hover:text-foreground h-6 shrink-0 gap-1 px-1.5 text-xs'
                  >
                    <RotateCcw className='size-3' />
                    {t('Reset')}
                  </Button>

                  {transferList.length > 0 && (
                    <span className='text-warning inline-flex items-center gap-1'>
                      <AlertTriangle className='size-3.5 shrink-0' />
                      {t(
                        '{{count}} transferred from other tags (will leave their current tag on save)',
                        { count: transferList.length }
                      )}
                    </span>
                  )}
                </>
              )}
            </div>

            <div className='flex items-center gap-2'>
              <Button
                variant='outline'
                disabled={saving}
                onClick={handleRequestClose}
              >
                {t('Cancel')}
              </Button>
              <Button
                disabled={!isReady || changeCount === 0 || saving}
                onClick={handleSaveClick}
              >
                {saveButtonContent}
              </Button>
            </div>
          </div>
        }
      >
        <div className='min-w-0'>{bodyContent}</div>
      </Dialog>

      <ConfirmDialog
        open={discardOpen}
        onOpenChange={setDiscardOpen}
        title={t('Discard unsaved changes?')}
        desc={t(
          'You have {{count}} unsaved member changes. Closing will discard them.',
          { count: changeCount }
        )}
        confirmText={t('Discard changes')}
        destructive
        handleConfirm={() => {
          setDiscardOpen(false)
          props.onOpenChange(false)
        }}
      />

      <ConfirmDialog
        open={confirmTransferOpen}
        onOpenChange={setConfirmTransferOpen}
        title={t('Confirm member changes?')}
        desc={t(
          '{{count}} channel(s) will leave their current tag ({{tags}}) and move to this tag on save.',
          {
            count: transferList.length,
            tags: transferSourceTags,
          }
        )}
        confirmText={t('Confirm save')}
        handleConfirm={() => {
          setConfirmTransferOpen(false)
          void executeSave()
        }}
      />
    </>
  )
}
