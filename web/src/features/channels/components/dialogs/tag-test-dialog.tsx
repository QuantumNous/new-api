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
import type {
  ColumnDef,
  RowSelectionState,
  Table as TanStackTable,
} from '@tanstack/react-table'
import {
  Check,
  CheckCircle2,
  ChevronDown,
  Copy,
  Gauge,
  Info,
  Power,
  PowerOff,
  Settings,
  X,
} from 'lucide-react'
import { useMemo, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import {
  DataTableBulkActions as BulkActionsToolbar,
  DataTablePagination,
  DataTableView,
  useDataTable,
} from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import {
  sideDrawerContentClassName,
  sideDrawerFooterClassName,
  sideDrawerFormClassName,
  sideDrawerHeaderClassName,
} from '@/components/drawer-layout'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { dotColorMap, StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Combobox } from '@/components/ui/combobox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Popover,
  PopoverContent,
  PopoverDescription,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
} from '@/components/ui/popover'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Spinner } from '@/components/ui/spinner'
import { Switch } from '@/components/ui/switch'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'
import { useIsMobile } from '@/hooks/use-mobile'
import { cn } from '@/lib/utils'

import { CHANNEL_STATUS, CHANNEL_STATUS_CONFIG } from '../../constants'
import {
  defaultTestModel,
  useTagChannelTests,
  type ChannelTestResult,
} from '../../hooks/use-tag-channel-tests'
import { useTagChannels } from '../../hooks/use-tag-channels'
import {
  formatResponseTime,
  handleBatchDisable,
  handleBatchEnable,
  parseModelsList,
} from '../../lib'
import type { Channel } from '../../types'
import { useChannels } from '../channels-provider'

const MASK = '••••'
const TOOLTIP_DELAY_MS = 100
const STREAM_INCOMPATIBLE_ENDPOINTS = new Set([
  'embeddings',
  'image-generation',
  'jina-rerank',
  'openai-response-compact',
])
const columnClasses: Record<string, string> = {
  select: 'w-10 min-w-10',
  channel: 'w-68 min-w-60 max-w-72',
  status: 'w-22 whitespace-nowrap',
  result: 'min-w-72 whitespace-normal',
  actions: 'bg-popover w-px whitespace-nowrap',
}

type FailureDetails = {
  channel: string
  model: string
  summary: string
  details: string
}

function TestFilter(props: {
  value: string
  placeholder: string
  onChange: (value: string) => void
}) {
  const { t } = useTranslation()
  return (
    <div className='relative'>
      <Input
        value={props.value}
        placeholder={props.placeholder}
        aria-label={props.placeholder}
        onChange={(e) => props.onChange(e.target.value)}
        className='h-8 pr-8 text-xs md:text-xs'
      />
      {props.value && (
        <Button
          variant='ghost'
          size='icon-xs'
          aria-label={t('Clear search')}
          onClick={() => props.onChange('')}
          className='text-muted-foreground absolute top-1/2 right-1 -translate-y-1/2'
        >
          <X />
        </Button>
      )}
    </div>
  )
}

function ChannelTestModelPicker(props: {
  channel: Channel
  model: string
  disabled: boolean
  onSelect: (id: number, model: string) => void
}) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  const defaultModel = defaultTestModel(props.channel)
  const models = useMemo(() => {
    const options = new Set(parseModelsList(props.channel.models))
    // A saved test model can be separate from the advertised models.
    if (options.size > 1 && defaultModel) options.add(defaultModel)
    return [...options]
  }, [props.channel.models, defaultModel])
  const badge = (
    <StatusBadge
      label={t('Default')}
      variant='info'
      size='sm'
      copyable={false}
      className='h-4 shrink-0 px-1.5 !text-[10px]'
    />
  )
  const keyword = query.trim().toLowerCase()
  const filtered = models.filter((model) =>
    model.toLowerCase().includes(keyword)
  )

  let modelControl: ReactNode = (
    <span data-table-text='secondary' className='text-muted-foreground'>
      -
    </span>
  )
  if (models.length > 1) {
    modelControl = (
      <Tooltip>
        <Popover
          open={open}
          onOpenChange={(next) => {
            setOpen(next)
            if (!next) setQuery('')
          }}
        >
          <TooltipTrigger
            delay={TOOLTIP_DELAY_MS}
            render={
              <PopoverTrigger
                disabled={props.disabled}
                render={
                  <Button
                    variant='ghost'
                    size='xs'
                    data-table-text='secondary'
                    className='text-muted-foreground hover:text-muted-foreground aria-expanded:text-muted-foreground -ml-1 h-auto max-w-full min-w-0 shrink gap-1 rounded px-1 py-0.5 font-mono'
                  />
                }
              />
            }
          >
            <span className='truncate'>{props.model}</span>
            <ChevronDown className='size-3 shrink-0 opacity-65' />
          </TooltipTrigger>
          {!open && props.model && (
            <TooltipContent side='top' className='max-w-sm font-mono break-all'>
              {props.model}
            </TooltipContent>
          )}
          <PopoverContent
            align='start'
            className='w-max max-w-[min(28rem,calc(100vw-2rem))] min-w-68 gap-2 p-2.5 text-xs shadow-md'
          >
            <PopoverHeader className='gap-0.5 px-1'>
              <PopoverTitle className='text-xs font-semibold'>
                {t('Switch channel test model')}
              </PopoverTitle>
              <PopoverDescription className='text-[11px] leading-snug'>
                {t('Only for this test run. Channel defaults stay unchanged.')}
              </PopoverDescription>
            </PopoverHeader>
            {models.length > 6 && (
              <TestFilter
                value={query}
                onChange={setQuery}
                placeholder={t('Filter models...')}
              />
            )}
            <ul className='max-h-52 space-y-0.5 overflow-y-auto overscroll-contain'>
              {filtered.map((model) => (
                <li key={model}>
                  <Button
                    variant='ghost'
                    size='sm'
                    aria-label={
                      model === defaultModel
                        ? `${model} ${t('Default')}`
                        : model
                    }
                    aria-pressed={model === props.model}
                    className='aria-pressed:bg-muted/80 h-auto w-full items-start justify-start gap-1.5 px-2 py-1.5 text-left whitespace-normal'
                    onClick={() => {
                      if (model !== props.model) {
                        props.onSelect(props.channel.id, model)
                      }
                      setOpen(false)
                      setQuery('')
                    }}
                  >
                    <span className='min-w-0 flex-1 font-mono text-xs break-all whitespace-normal'>
                      {model}
                    </span>
                    {model === defaultModel && badge}
                    {model === props.model && (
                      <Check className='text-primary mt-0.5 ml-auto size-3.5 shrink-0' />
                    )}
                  </Button>
                </li>
              ))}
              {!filtered.length && (
                <li className='text-muted-foreground py-4 text-center text-xs'>
                  {t('No matching models')}
                </li>
              )}
            </ul>
          </PopoverContent>
        </Popover>
      </Tooltip>
    )
  } else if (props.model) {
    modelControl = (
      <Tooltip>
        <TooltipTrigger
          delay={TOOLTIP_DELAY_MS}
          render={
            <span
              tabIndex={0}
              data-table-text='secondary'
              className='text-muted-foreground min-w-0 cursor-default truncate font-mono outline-none focus-visible:underline'
            />
          }
        >
          {props.model}
        </TooltipTrigger>
        <TooltipContent side='top' className='max-w-sm font-mono break-all'>
          {props.model}
        </TooltipContent>
      </Tooltip>
    )
  }

  return (
    <div className='flex min-w-0 items-center gap-1.5'>
      {modelControl}
      {props.model && props.model === defaultModel && badge}
    </div>
  )
}

function TestStatusBadge({ result }: { result?: ChannelTestResult }) {
  const { t } = useTranslation()
  if (!result) {
    return (
      <StatusBadge label={t('Not tested')} variant='neutral' copyable={false} />
    )
  }
  if (result.status === 'testing') {
    return (
      <StatusBadge variant='info' copyable={false}>
        <Spinner className='size-3.5' aria-hidden='true' />
        {t('Testing...')}
      </StatusBadge>
    )
  }
  if (result.status === 'success') {
    return (
      <StatusBadge label={t('Success')} variant='success' copyable={false} />
    )
  }
  if (result.status === 'skipped') {
    return (
      <StatusBadge label={t('Skipped')} variant='neutral' copyable={false} />
    )
  }
  return <StatusBadge label={t('Failed')} variant='danger' copyable={false} />
}

// Match ChannelTestDialog's first-line preview without shortening the copyable response.
function getFailureStatusDisplay(
  error: string | undefined,
  fallback: string,
  priceSummary?: string
) {
  const raw = error?.trim()
  if (!raw) return { summary: fallback }
  const first = raw.split(/\r?\n/, 1)[0].replaceAll(/\s+/g, ' ').trim()
  const summary =
    priceSummary ??
    (first.length > 96 ? `${first.slice(0, 96).trimEnd()}...` : first)
  return {
    summary,
    details: summary === raw.replaceAll(/\s+/g, ' ') ? undefined : raw,
  }
}

function TestResultCell(props: {
  channel: Channel
  model: string
  result?: ChannelTestResult
  onDetails: (details: FailureDetails) => void
}) {
  const { t } = useTranslation()
  const { sensitiveVisible } = useChannels()
  const result = props.result
  if (!result) return <span className='text-muted-foreground'>-</span>
  if (result.status === 'testing') {
    return (
      <div className='text-muted-foreground flex items-center gap-2'>
        <Spinner aria-hidden='true' />
        {t('Testing...')}
      </div>
    )
  }
  if (result.status === 'success') {
    return (
      <span className='text-muted-foreground text-sm tabular-nums'>
        {result.responseTime == null
          ? '-'
          : formatResponseTime(result.responseTime, t)}
      </span>
    )
  }
  if (!sensitiveVisible) {
    return <span className='text-muted-foreground'>{MASK}</span>
  }
  const priceError = result.errorCode === 'model_price_error'
  const { summary, details } = getFailureStatusDisplay(
    result.error,
    result.status === 'skipped' ? t('Skipped') : t('Test failed'),
    priceError
      ? t(
          'Model price is not configured. Please complete model pricing in settings.'
        )
      : undefined
  )
  return (
    <div className='flex min-w-0 flex-wrap items-center gap-1.5 text-xs whitespace-normal'>
      <p className='text-muted-foreground line-clamp-2 min-w-36 flex-1 leading-snug wrap-anywhere'>
        {summary}
      </p>
      {priceError && (
        <Button
          size='sm'
          variant='outline'
          className='h-7 px-2 text-xs'
          onClick={() =>
            window.open(
              '/system-settings/billing/model-pricing',
              '_blank',
              'noopener,noreferrer'
            )
          }
        >
          <Settings />
          {t('Go to Settings')}
        </Button>
      )}
      {details && (
        <Button
          size='sm'
          variant='ghost'
          className='h-7 px-2 text-xs'
          aria-haspopup='dialog'
          onClick={() =>
            props.onDetails({
              channel: `#${props.channel.id} ${props.channel.name}`,
              model: props.model,
              summary,
              details,
            })
          }
        >
          <Info />
          {t('Details')}
        </Button>
      )}
    </div>
  )
}

function FailureDetailsSheet(props: {
  failure: FailureDetails
  onClose: () => void
}) {
  const { t } = useTranslation()
  const mobile = useIsMobile()
  const failure = props.failure
  return (
    <Sheet
      open
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
    >
      <SheetContent
        side={mobile ? 'bottom' : 'right'}
        className={sideDrawerContentClassName(
          mobile ? 'h-auto max-h-[85dvh] rounded-t-xl' : 'sm:max-w-lg'
        )}
      >
        <SheetHeader className={sideDrawerHeaderClassName('sm:px-5')}>
          <SheetTitle>{t('Details')}</SheetTitle>
          <SheetDescription className='pr-10 wrap-anywhere'>
            {failure.channel}
          </SheetDescription>
        </SheetHeader>
        <div className={sideDrawerFormClassName('gap-4 sm:px-5')}>
          <section className='space-y-1'>
            <p className='text-muted-foreground text-xs font-medium'>
              {t('Test Model')}
            </p>
            <p className='font-mono text-sm break-all'>
              {failure.model || '-'}
            </p>
          </section>
          <section className='space-y-1'>
            <p className='text-muted-foreground text-xs font-medium'>
              {t('Failed')}
            </p>
            <p className='text-sm wrap-anywhere'>{failure.summary}</p>
          </section>
          <section className='space-y-2'>
            <p className='text-muted-foreground text-xs font-medium'>
              {t('Full error response')}
            </p>
            <pre className='bg-muted/30 text-muted-foreground max-w-full rounded-md border p-3 text-xs wrap-anywhere whitespace-pre-wrap'>
              {failure.details}
            </pre>
          </section>
        </div>
        <SheetFooter className={sideDrawerFooterClassName('sm:px-5')}>
          <CopyButton
            value={failure.details}
            variant='outline'
            size='default'
            aria-label={t('Copy')}
          >
            {t('Copy')}
          </CopyButton>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}

function TagTestBulkActions(props: {
  table: TanStackTable<Channel>
  busy: boolean
  sensitiveVisible: boolean
  onTest: (channels: Channel[]) => void
  onUpdateStatus: (ids: number[], enabled: boolean) => void
}) {
  const { t } = useTranslation()
  const { copyToClipboard } = useCopyToClipboard()
  const selectedRows = props.table.getFilteredSelectedRowModel().rows
  const selected = selectedRows.map((row) => row.original)
  const count = selected.length
  const toEnable = selected
    .filter((ch) => ch.status !== CHANNEL_STATUS.ENABLED)
    .map((ch) => ch.id)
  const toDisable = selected
    .filter((ch) => ch.status === CHANNEL_STATUS.ENABLED)
    .map((ch) => ch.id)

  const handleCopySelected = () => {
    if (!props.sensitiveVisible || count === 0) return
    void copyToClipboard(selected.map((ch) => ch.name).join(','))
  }

  return (
    <BulkActionsToolbar table={props.table} entityName={t('channel')}>
      <Button
        size='sm'
        disabled={props.busy || count === 0}
        onClick={() => props.onTest(selected)}
      >
        <Gauge data-icon='inline-start' />
        {t('Test')}
      </Button>
      {toEnable.length > 0 && (
        <Tooltip>
          <TooltipTrigger
            delay={TOOLTIP_DELAY_MS}
            render={
              <Button
                size='sm'
                variant='outline'
                disabled={props.busy}
                onClick={() => props.onUpdateStatus(toEnable, true)}
              />
            }
          >
            <Power data-icon='inline-start' />
            {toEnable.length < count
              ? t('Enable ({{count}})', { count: toEnable.length })
              : t('Enable')}
          </TooltipTrigger>
          <TooltipContent>{t('Enable selected channels')}</TooltipContent>
        </Tooltip>
      )}
      {toDisable.length > 0 && (
        <Tooltip>
          <TooltipTrigger
            delay={TOOLTIP_DELAY_MS}
            render={
              <Button
                size='sm'
                variant='outline'
                disabled={props.busy}
                onClick={() => props.onUpdateStatus(toDisable, false)}
              />
            }
          >
            <PowerOff data-icon='inline-start' />
            {toDisable.length < count
              ? t('Disable ({{count}})', { count: toDisable.length })
              : t('Disable')}
          </TooltipTrigger>
          <TooltipContent>{t('Disable selected channels')}</TooltipContent>
        </Tooltip>
      )}
      <Tooltip>
        <TooltipTrigger
          delay={TOOLTIP_DELAY_MS}
          render={
            <span
              className='inline-flex'
              tabIndex={props.sensitiveVisible ? undefined : 0}
            />
          }
        >
          <Button
            size='sm'
            variant='outline'
            disabled={count === 0 || !props.sensitiveVisible}
            onClick={handleCopySelected}
          >
            <Copy data-icon='inline-start' />
            {t('Copy selected channels')}
          </Button>
        </TooltipTrigger>
        <TooltipContent>
          <p>
            {props.sensitiveVisible
              ? t('Copy selected channels separated by commas (e.g. a,b)')
              : t('Show sensitive info to copy channel names')}
          </p>
        </TooltipContent>
      </Tooltip>
    </BulkActionsToolbar>
  )
}

type TagTestDialogProps = { tag: string; onOpenChange: (open: boolean) => void }

export function TagTestDialog(props: TagTestDialogProps) {
  const { t } = useTranslation()
  const { sensitiveVisible } = useChannels()
  const client = useQueryClient()
  const channelsQuery = useTagChannels(props.tag, true)
  const channels = useMemo(
    () => [...(channelsQuery.data ?? [])].sort((a, b) => a.id - b.id),
    [channelsQuery.data]
  )
  const [endpointType, setEndpointType] = useState('auto')
  const [stream, setStream] = useState(false)
  const [search, setSearch] = useState('')
  const [selection, setSelection] = useState<RowSelectionState>({})
  const [pagination, setPagination] = useState({ pageIndex: 0, pageSize: 30 })
  const [failure, setFailure] = useState<FailureDetails | null>(null)
  // Do not restore a previously opened error when the mask is removed.
  if (!sensitiveVisible && failure) setFailure(null)
  const [confirmIds, setConfirmIds] = useState<number[]>([])
  const [saving, setSaving] = useState(false)
  const isMobile = useIsMobile()
  const streamDisabled = STREAM_INCOMPATIBLE_ENDPOINTS.has(endpointType)
  const effectiveStreamTest = !streamDisabled && stream
  const {
    models,
    selectModel,
    clearResults,
    results,
    testSingle,
    runBatch,
    batchState,
    stop,
    close,
  } = useTagChannelTests(endpointType, effectiveStreamTest)
  const running = batchState !== 'idle'
  const busy =
    running ||
    saving ||
    Object.values(results).some((result) => result.status === 'testing')
  const keyword = search.trim().toLowerCase()
  const filtered = useMemo(() => {
    if (!keyword) return channels
    const id = keyword.replace(/^#/, '')
    return channels.filter(
      (ch) =>
        ch.name.toLowerCase().includes(keyword) ||
        (id !== '' && String(ch.id).includes(id))
    )
  }, [channels, keyword])
  const successChannels = channels.filter(
    (ch) => results[ch.id]?.status === 'success'
  )
  const failedEnabledChannels = channels.filter(
    (ch) =>
      ch.status === CHANNEL_STATUS.ENABLED && results[ch.id]?.status === 'error'
  )

  const changeSearch = (value: string) => {
    setSearch(value)
    setPagination((prev) => ({ ...prev, pageIndex: 0 }))
  }
  const updateStatus = async (ids: number[], enabled: boolean) => {
    if (busy || !ids.length) return
    setSaving(true)
    try {
      const update = enabled ? handleBatchEnable : handleBatchDisable
      await update(ids, client, () => {
        setSelection({})
        setConfirmIds([])
      })
    } finally {
      setSaving(false)
    }
  }
  const handleClose = () => {
    close()
    props.onOpenChange(false)
  }

  const columns = useMemo<ColumnDef<Channel>[]>(
    () => [
      {
        id: 'select',
        header: ({ table }) => (
          <Checkbox
            aria-label={t('Select all channels')}
            checked={table.getIsAllRowsSelected()}
            indeterminate={
              table.getFilteredSelectedRowModel().rows.length > 0 &&
              !table.getIsAllRowsSelected()
            }
            onCheckedChange={(checked) => table.toggleAllRowsSelected(checked)}
          />
        ),
        cell: ({ row }) => (
          <Checkbox
            aria-label={
              sensitiveVisible
                ? row.original.name
                : t('Select row {{number}}', { number: row.index + 1 })
            }
            checked={row.getIsSelected()}
            onCheckedChange={(checked) => row.toggleSelected(checked)}
          />
        ),
      },
      {
        id: 'channel',
        header: t('Channel / Test Model'),
        cell: ({ row }) => {
          const ch = row.original
          const cfg =
            CHANNEL_STATUS_CONFIG[
              ch.status as keyof typeof CHANNEL_STATUS_CONFIG
            ] ?? CHANNEL_STATUS_CONFIG[CHANNEL_STATUS.UNKNOWN]
          return (
            <div className='flex w-full max-w-64 min-w-0 flex-col gap-0.5'>
              <div className='flex min-w-0 items-center gap-1.5'>
                <Tooltip>
                  <TooltipTrigger
                    delay={TOOLTIP_DELAY_MS}
                    render={
                      <span
                        className={cn(
                          'size-2 shrink-0 rounded-full',
                          dotColorMap[cfg.variant]
                        )}
                      />
                    }
                  >
                    <span className='sr-only'>{t(cfg.label)}</span>
                  </TooltipTrigger>
                  <TooltipContent side='top'>{t(cfg.label)}</TooltipContent>
                </Tooltip>
                {sensitiveVisible ? (
                  <Tooltip>
                    <TooltipTrigger
                      delay={TOOLTIP_DELAY_MS}
                      render={
                        <span
                          tabIndex={0}
                          className='min-w-0 cursor-default truncate text-sm font-medium outline-none focus-visible:underline'
                        />
                      }
                    >
                      {ch.name}
                    </TooltipTrigger>
                    <TooltipContent side='top' className='max-w-sm break-all'>
                      {ch.name}
                    </TooltipContent>
                  </Tooltip>
                ) : (
                  <span className='text-sm font-medium'>{MASK}</span>
                )}
                <span
                  data-table-text='secondary'
                  className='text-muted-foreground shrink-0 tabular-nums'
                >
                  #{sensitiveVisible ? ch.id : MASK}
                </span>
              </div>
              <div className='min-w-0 pl-3'>
                <ChannelTestModelPicker
                  channel={ch}
                  model={models[ch.id] ?? defaultTestModel(ch)}
                  disabled={busy}
                  onSelect={selectModel}
                />
              </div>
            </div>
          )
        },
      },
      {
        id: 'status',
        header: t('Status'),
        cell: ({ row }) => (
          <TestStatusBadge result={results[row.original.id]} />
        ),
      },
      {
        id: 'result',
        header: t('Result'),
        cell: ({ row }) => (
          <TestResultCell
            channel={row.original}
            model={models[row.original.id] ?? defaultTestModel(row.original)}
            result={results[row.original.id]}
            onDetails={setFailure}
          />
        ),
      },
      {
        id: 'actions',
        header: t('Actions'),
        cell: ({ row }) => (
          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  variant='ghost'
                  size='icon-sm'
                  disabled={busy}
                  aria-label={t('Test Connection')}
                  onClick={() => void testSingle(row.original)}
                />
              }
            >
              {results[row.original.id]?.status === 'testing' ? (
                <Spinner aria-hidden='true' />
              ) : (
                <Gauge className='size-4' />
              )}
            </TooltipTrigger>
            <TooltipContent>{t('Test Connection')}</TooltipContent>
          </Tooltip>
        ),
      },
    ],
    [t, sensitiveVisible, models, results, selectModel, testSingle, busy]
  )
  const { table } = useDataTable({
    data: filtered,
    columns,
    rowSelection: selection,
    onRowSelectionChange: setSelection,
    enableRowSelection: true,
    getRowId: (ch) => String(ch.id),
    pagination,
    onPaginationChange: setPagination,
    autoResetPageIndex: false,
    enableSorting: false,
    withFilteredRowModel: false,
    withSortedRowModel: false,
    withFacetedRowModel: false,
  })
  const endpointTypeOptions = [
    { value: 'auto', label: t('Auto detect (default)') },
    { value: 'openai', label: 'OpenAI (/v1/chat/completions)' },
    { value: 'openai-response', label: 'OpenAI Responses (/v1/responses)' },
    {
      value: 'openai-response-compact',
      label: 'OpenAI Response Compaction (/v1/responses/compact)',
    },
    { value: 'anthropic', label: 'Anthropic (/v1/messages)' },
    {
      value: 'gemini',
      label: 'Gemini (/v1beta/models/{model}:generateContent)',
    },
    { value: 'jina-rerank', label: 'Jina Rerank (/v1/rerank)' },
    {
      value: 'image-generation',
      label: `${t('Image Generation')} (/v1/images/generations)`,
    },
    { value: 'embeddings', label: `${t('Embeddings')} (/v1/embeddings)` },
  ]
  return (
    <>
      <Dialog
        open
        onOpenChange={(open) => {
          if (!open) handleClose()
        }}
        title={
          <span className='inline-flex max-w-full min-w-0 items-center gap-1.5'>
            <span className='shrink-0'>
              {t('Test tag channel connections')}:
            </span>
            <Tooltip>
              <TooltipTrigger
                delay={TOOLTIP_DELAY_MS}
                render={<span className='min-w-0 cursor-default truncate' />}
              >
                {props.tag}
              </TooltipTrigger>
              <TooltipContent side='bottom' className='max-w-sm break-all'>
                {props.tag}
              </TooltipContent>
            </Tooltip>
          </span>
        }
        contentClassName='max-h-[min(90dvh,var(--dialog-available-height))] overflow-y-auto sm:max-w-4xl'
        footer={
          <Button variant='outline' onClick={handleClose}>
            {t('Close')}
          </Button>
        }
      >
        <div className='space-y-4'>
          {channelsQuery.isLoading && <LoadingState />}
          {channelsQuery.isError && (
            <ErrorState
              title={t(
                'Failed to fetch channels with this tag. Please try again later'
              )}
              onRetry={() => void channelsQuery.refetch()}
            />
          )}
          {channelsQuery.isSuccess && !channels.length && (
            <EmptyState title={t('No channels')} />
          )}
          {channelsQuery.isSuccess && channels.length > 0 && (
            <>
              <div className='grid gap-4 md:grid-cols-2'>
                <div className='grid min-w-0 gap-2'>
                  <Label htmlFor='tag-endpoint-type'>
                    {t('Endpoint Type')}
                  </Label>
                  <Combobox
                    options={endpointTypeOptions}
                    value={endpointType}
                    id='tag-endpoint-type'
                    className='w-full min-w-0'
                    disabled={busy}
                    placeholder={t('Auto detect (default)')}
                    onValueChange={(value) => {
                      const next = value || 'auto'
                      if (next === endpointType) return
                      clearResults()
                      setFailure(null)
                      setEndpointType(next)
                      if (STREAM_INCOMPATIBLE_ENDPOINTS.has(next)) {
                        setStream(false)
                      }
                    }}
                  />
                  <p className='text-muted-foreground text-xs'>
                    {t(
                      'Override the endpoint used for testing. Leave empty to auto detect.'
                    )}
                  </p>
                </div>
                <div className='grid gap-2'>
                  <Label htmlFor='tag-stream-toggle'>{t('Stream Mode')}</Label>
                  <div className='flex h-8 items-center gap-2'>
                    <Switch
                      id='tag-stream-toggle'
                      checked={effectiveStreamTest}
                      onCheckedChange={setStream}
                      disabled={busy || streamDisabled}
                    />
                    <span className='text-sm'>
                      {effectiveStreamTest ? t('Enabled') : t('Disabled')}
                    </span>
                  </div>
                  <p className='text-muted-foreground text-xs'>
                    {t('Enable streaming mode for the test request.')}
                  </p>
                </div>
              </div>
              <div className='space-y-3'>
                <div className='flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between'>
                  <div className='min-w-0 space-y-2'>
                    <p className='text-sm font-medium'>
                      {t('Tag channels ({{count}})', {
                        count: channels.length,
                      })}
                    </p>
                    <p className='text-muted-foreground text-xs'>
                      {t(
                        'Click a model name to change it for this test only. Test requests use upstream quota.'
                      )}
                    </p>
                    <div className='flex flex-wrap items-center gap-2'>
                      {running ? (
                        <Button
                          variant='outline'
                          size='sm'
                          onClick={stop}
                          disabled={batchState === 'stopping'}
                        >
                          {batchState === 'stopping'
                            ? t('Stopping...')
                            : t('Stop testing')}
                        </Button>
                      ) : (
                        <>
                          <Button
                            size='sm'
                            disabled={busy || !filtered.length}
                            onClick={() => void runBatch(filtered)}
                          >
                            {keyword
                              ? t('Test {{count}} matching channels', {
                                  count: filtered.length,
                                })
                              : t('Test all {{count}} channels', {
                                  count: filtered.length,
                                })}
                          </Button>
                          {successChannels.length > 0 && (
                            <Button
                              size='sm'
                              variant='outline'
                              disabled={busy}
                              onClick={() => {
                                changeSearch('')
                                setSelection(
                                  Object.fromEntries(
                                    successChannels.map((ch) => [ch.id, true])
                                  )
                                )
                              }}
                            >
                              <CheckCircle2 />
                              {t('Select successful channels ({{count}})', {
                                count: successChannels.length,
                              })}
                            </Button>
                          )}
                          {failedEnabledChannels.length > 0 && (
                            <Button
                              size='sm'
                              variant='outline'
                              disabled={busy}
                              onClick={() =>
                                setConfirmIds(
                                  failedEnabledChannels.map((ch) => ch.id)
                                )
                              }
                            >
                              <PowerOff />
                              {t('Disable failed channels ({{count}})', {
                                count: failedEnabledChannels.length,
                              })}
                            </Button>
                          )}
                        </>
                      )}
                    </div>
                  </div>
                  <div className='shrink-0 sm:w-56'>
                    <TestFilter
                      value={search}
                      onChange={changeSearch}
                      placeholder={t('Filter by channel name or ID')}
                    />
                  </div>
                </div>
                <DataTableView
                  table={table}
                  containerClassName='rounded-md'
                  containerProps={{
                    role: 'region',
                    'aria-label': t('Channels'),
                  }}
                  tableContainerClassName='max-h-[420px] overflow-auto **:data-[slot=table-container]:overflow-visible'
                  tableClassName='w-full table-auto'
                  pinnedColumns={[
                    {
                      columnId: 'actions',
                      side: 'right',
                      cellClassName: 'bg-popover',
                    },
                  ]}
                  getColumnClassName={(id) => columnClasses[id]}
                  emptyContent={t('No matching channels')}
                  emptyCellClassName='text-muted-foreground h-16 text-center text-sm'
                />
                <DataTablePagination table={table} compact={isMobile} />
              </div>
            </>
          )}
        </div>
        {channelsQuery.isSuccess && channels.length > 0 && (
          <TagTestBulkActions
            table={table}
            busy={busy}
            sensitiveVisible={sensitiveVisible}
            onTest={(targets) => void runBatch(targets)}
            onUpdateStatus={updateStatus}
          />
        )}
      </Dialog>
      <ConfirmDialog
        open={confirmIds.length > 0}
        onOpenChange={(open) => {
          if (!open && !saving) setConfirmIds([])
        }}
        title={t('Disable failed channels?')}
        desc={t(
          'This will manually disable {{count}} enabled channels that failed testing. They will stop receiving requests.',
          { count: confirmIds.length }
        )}
        destructive
        isLoading={saving}
        confirmText={t('Confirm disable')}
        handleConfirm={() => void updateStatus(confirmIds, false)}
      />
      {sensitiveVisible && failure && (
        <FailureDetailsSheet
          failure={failure}
          onClose={() => setFailure(null)}
        />
      )}
    </>
  )
}
