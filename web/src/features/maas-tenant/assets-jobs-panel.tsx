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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  AlertTriangle,
  Download,
  FolderOpen,
  Image as ImageIcon,
  RefreshCw,
  RotateCcw,
  Trash2,
  Upload,
  XCircle,
} from 'lucide-react'
import * as React from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  NativeSelect,
  NativeSelectOption,
} from '@/components/ui/native-select'
import { Textarea } from '@/components/ui/textarea'
import { TitledCard } from '@/components/ui/titled-card'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber, formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { getServerErrorStatus } from '@/lib/server-error-message'

import {
  cancelJob,
  completeAssetUpload,
  createAssetDownloadUrl,
  createAssetUploadIntent,
  createJob,
  deleteAsset,
  listAssets,
  listJobs,
  maasP3QueryKeys,
  retryJob,
  uploadAssetToSignedUrl,
  type MaaSAsset,
  type MaaSAssetKind,
  type MaaSJob,
  type MaaSJobOperation,
  type MaaSProjectScope,
  type MaaSVideoJobScenario,
} from './p3-api'
import type { MaaSOrganization, MaaSProject } from './types'

export interface MaaSAssetsJobsPanelProps {
  organization: MaaSOrganization | null
  project: MaaSProject | null
  canInvoke?: boolean
  isActive?: boolean
}

const TABLE_PAGE_SIZE = 20
const INPUT_ASSETS_PAGE_SIZE = 100
const MAX_IMAGE_COUNT = 10
const MAX_VIDEO_DURATION_SECONDS = 300
const DEFAULT_VIDEO_DURATION_SECONDS = '5'
const MAX_TTS_INPUT_CHARACTERS = 100_000
const MAX_TTS_INPUT_UTF8_BYTES = 54_000
const MAX_ASR_AUDIO_DURATION_SECONDS = 7200
const MIN_JOB_POLL_INTERVAL_MS = 1000

const UTF8_ENCODER = new TextEncoder()
const AUDIO_COMPATIBLE_MIME_TYPES = new Set([
  'application/ogg',
  'video/webm',
  'video/mp4',
  'video/x-matroska',
])

const TTS_VOICES = ['alloy', 'nova', 'shimmer', 'echo', 'fable', 'onyx'] as const
const TTS_OUTPUT_FORMATS = ['mp3', 'wav', 'opus', 'flac'] as const
const ASR_OUTPUT_FORMATS = ['json', 'text', 'srt', 'vtt'] as const

const ACTIVE_CANCELLABLE_STATES = new Set([
  'admitted',
  'dispatching',
  'queued',
  'running',
])

const SAFE_RETRYABLE_STATES = new Set(['failed', 'cancelled'])

function isJobCancellable(job: MaaSJob): boolean {
  return (
    job.operation_type === 'video.generate' &&
    ACTIVE_CANCELLABLE_STATES.has(job.execution_state)
  )
}

function isJobRetryable(job: MaaSJob): boolean {
  return (
    job.operation_type === 'video.generate' &&
    SAFE_RETRYABLE_STATES.has(job.execution_state)
  )
}

const UPLOAD_ASSET_KINDS: MaaSAssetKind[] = [
  'input',
  'reference',
  'mask',
  'first_frame',
  'last_frame',
  'audio',
]

function getStateVariant(
  state: string
): 'success' | 'danger' | 'warning' | 'neutral' {
  switch (state) {
    case 'succeeded':
    case 'settled':
    case 'ready':
    case 'delivered':
    case 'released':
      return 'success'
    case 'failed':
    case 'transfer_failed':
    case 'cancelled':
    case 'outcome_unknown':
    case 'reconciliation_required':
    case 'deleted':
      return 'danger'
    case 'pending':
    case 'transferring':
    case 'admitted':
    case 'dispatching':
    case 'queued':
    case 'running':
    case 'reserved':
    case 'settlement_pending':
    case 'release_pending':
    case 'cancel_requested':
      return 'warning'
    default:
      return 'neutral'
  }
}

function getDeliveryStateLabel(
  state: string,
  t: (key: string) => string
): string {
  switch (state) {
    case 'pending':
      return t('Pending')
    case 'transferring':
      return t('Transferring')
    case 'ready':
      return t('Ready')
    case 'delivered':
      return t('Delivered')
    case 'transfer_failed':
      return t('Transfer Failed')
    case 'expired':
      return t('Expired')
    case 'deleted':
      return t('Deleted')
    default:
      return state
  }
}

function getExecutionStateLabel(
  state: string,
  t: (key: string) => string
): string {
  switch (state) {
    case 'admitted':
      return t('Admitted')
    case 'dispatching':
      return t('Dispatching')
    case 'queued':
      return t('Queued')
    case 'running':
      return t('Running')
    case 'succeeded':
      return t('Succeeded')
    case 'failed':
      return t('Failed')
    case 'cancel_requested':
      return t('Cancel Requested')
    case 'cancelled':
      return t('Cancelled')
    case 'outcome_unknown':
      return t('Outcome Unknown')
    default:
      return state
  }
}

function getFundingStateLabel(
  state: string,
  t: (key: string) => string
): string {
  switch (state) {
    case 'reserved':
      return t('Reserved')
    case 'settlement_pending':
      return t('Settlement Pending')
    case 'settled':
      return t('Settled')
    case 'release_pending':
      return t('Release Pending')
    case 'released':
      return t('Released')
    case 'reconciliation_required':
      return t('Reconciliation Required')
    default:
      return state
  }
}

function getOperationLabel(
  operation: string,
  t: (key: string) => string
): string {
  if (operation === 'image.generate') return t('Image Generation')
  if (operation === 'image.edit') return t('Image Edit')
  if (operation === 'video.generate') return t('Video Generation')
  if (operation === 'audio.synthesize') return t('Audio Synthesis')
  if (operation === 'audio.transcribe') return t('Audio Transcription')
  return operation
}

function getJobCreatedToast(
  operation: MaaSJobOperation,
  t: (key: string) => string
): string {
  if (operation === 'video.generate') return t('Video job created')
  if (operation === 'audio.synthesize' || operation === 'audio.transcribe') {
    return t('Audio job created')
  }
  return t('Image job created')
}

function getJobCreateFailedToast(
  operation: MaaSJobOperation,
  t: (key: string) => string
): string {
  if (operation === 'video.generate') return t('Failed to create video job')
  if (operation === 'audio.synthesize' || operation === 'audio.transcribe') {
    return t('Failed to create audio job')
  }
  return t('Failed to create image job')
}

function getJobSubmitLabel(
  operation: MaaSJobOperation,
  t: (key: string) => string
): string {
  if (operation === 'video.generate') return t('Create Video Job')
  if (operation === 'audio.synthesize' || operation === 'audio.transcribe') {
    return t('Create Audio Job')
  }
  return t('Create Image Job')
}

function getModelPlaceholder(
  operation: MaaSJobOperation,
  t: (key: string) => string
): string {
  if (operation === 'video.generate') return t('e.g. sora-2')
  if (operation === 'audio.synthesize') return t('e.g. tts-1')
  if (operation === 'audio.transcribe') return t('e.g. whisper-1')
  return t('e.g. gpt-image-1')
}

function isAudioAsset(asset: MaaSAsset): boolean {
  const normalizedMime = asset.mime_type.split(';', 1)[0].trim().toLowerCase()
  return (
    (normalizedMime.startsWith('audio/') && normalizedMime.length > 6) ||
    AUDIO_COMPATIBLE_MIME_TYPES.has(normalizedMime)
  )
}

function formatBytes(bytes: number, locale: string | undefined): string {
  if (bytes <= 0) return '0 B'
  if (bytes < 1024) return `${formatNumber(bytes, locale)} B`
  const kb = bytes / 1024
  if (kb < 1024) return `${formatNumber(Math.round(kb * 10) / 10, locale)} KB`
  const mb = kb / 1024
  return `${formatNumber(Math.round(mb * 100) / 100, locale)} MB`
}

interface PaginationBarProps {
  page: number
  totalPages: number
  total: number
  locale: string | undefined
  testId: string
  onPrevious: () => void
  onNext: () => void
}

function P3PaginationBar(props: PaginationBarProps) {
  const { t } = useTranslation()

  return (
    <div
      className='flex flex-wrap items-center justify-between gap-2 border-t pt-3 text-sm'
      data-testid={props.testId}
    >
      <span className='text-muted-foreground'>
        {t('Page {{page}} of {{totalPages}} ({{total}} total)', {
          page: formatNumber(props.page, props.locale),
          totalPages: formatNumber(props.totalPages, props.locale),
          total: formatNumber(props.total, props.locale),
        })}
      </span>
      <div className='flex items-center gap-2'>
        <Button
          type='button'
          size='sm'
          variant='outline'
          disabled={props.page <= 1}
          onClick={props.onPrevious}
        >
          {t('Previous')}
        </Button>
        <Button
          type='button'
          size='sm'
          variant='outline'
          disabled={props.page >= props.totalPages}
          onClick={props.onNext}
        >
          {t('Next')}
        </Button>
      </div>
    </div>
  )
}

export function MaaSAssetsJobsPanel(props: MaaSAssetsJobsPanelProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()

  const activeOrgId = props.organization?.public_id ?? null
  const activeProjectId = props.project?.public_id ?? null
  const canInvoke = props.canInvoke ?? false
  const isActive = props.isActive ?? false
  const canMutate = canInvoke && isActive

  const scope = React.useMemo<MaaSProjectScope | null>(() => {
    if (!activeProjectId) return null
    return {
      organization_id: activeOrgId,
      project_id: activeProjectId,
    }
  }, [activeOrgId, activeProjectId])

  const fileInputRef = React.useRef<HTMLInputElement | null>(null)
  const [uploadKind, setUploadKind] = React.useState<MaaSAssetKind>('input')
  const [assetsPage, setAssetsPage] = React.useState(1)
  const [assetToDelete, setAssetToDelete] = React.useState<MaaSAsset | null>(
    null
  )

  const [jobsPage, setJobsPage] = React.useState(1)
  const [jobOperation, setJobOperation] =
    React.useState<MaaSJobOperation>('image.generate')
  const [jobModelId, setJobModelId] = React.useState('')
  const [jobScenario, setJobScenario] =
    React.useState<MaaSVideoJobScenario>('text_to_video')
  const [jobImageCount, setJobImageCount] = React.useState('1')
  const [jobDurationSeconds, setJobDurationSeconds] = React.useState(
    DEFAULT_VIDEO_DURATION_SECONDS
  )
  const [audioVoice, setAudioVoice] = React.useState('alloy')
  const [ttsFormat, setTtsFormat] = React.useState('mp3')
  const [asrFormat, setAsrFormat] = React.useState('json')
  const [asrDurationSeconds, setAsrDurationSeconds] = React.useState('')
  const [jobPrompt, setJobPrompt] = React.useState('')
  const [selectedInputAssetIds, setSelectedInputAssetIds] = React.useState<
    string[]
  >([])
  const [jobToCancel, setJobToCancel] = React.useState<MaaSJob | null>(null)

  React.useEffect(() => {
    setAssetsPage(1)
    setJobsPage(1)
    setAssetToDelete(null)
    setJobToCancel(null)
    setSelectedInputAssetIds([])
  }, [activeOrgId, activeProjectId])

  const assetsQuery = useQuery({
    queryKey: maasP3QueryKeys.assets(activeOrgId, activeProjectId ?? '', {
      page: assetsPage,
      size: TABLE_PAGE_SIZE,
    }),
    queryFn: ({ signal }) =>
      listAssets(
        scope as MaaSProjectScope,
        { page: assetsPage, size: TABLE_PAGE_SIZE },
        signal
      ),
    enabled: scope !== null && isActive,
  })

  const readyInputAssetsQuery = useQuery({
    queryKey: maasP3QueryKeys.assets(activeOrgId, activeProjectId ?? '', {
      page: 1,
      size: INPUT_ASSETS_PAGE_SIZE,
      delivery_state: 'ready',
    }),
    queryFn: ({ signal }) =>
      listAssets(
        scope as MaaSProjectScope,
        { page: 1, size: INPUT_ASSETS_PAGE_SIZE, delivery_state: 'ready' },
        signal
      ),
    enabled: scope !== null && isActive,
  })

  const jobsQuery = useQuery({
    queryKey: maasP3QueryKeys.jobs(activeOrgId, activeProjectId ?? '', {
      page: jobsPage,
      size: TABLE_PAGE_SIZE,
    }),
    queryFn: ({ signal }) =>
      listJobs(
        scope as MaaSProjectScope,
        { page: jobsPage, size: TABLE_PAGE_SIZE },
        signal
      ),
    enabled: scope !== null && isActive,
    refetchInterval: (query) => {
      const items = query.state.data?.items
      if (!items || items.length === 0) return false
      const activePollSeconds = items
        .map((job) => job.poll_after_seconds ?? 0)
        .filter((seconds) => seconds > 0)
      if (activePollSeconds.length === 0) return false
      return Math.max(
        MIN_JOB_POLL_INTERVAL_MS,
        Math.min(...activePollSeconds) * 1000
      )
    },
  })

  const readyAssets = React.useMemo(
    () =>
      (readyInputAssetsQuery.data?.items ?? []).filter(
        (asset) => asset.delivery_state === 'ready'
      ),
    [readyInputAssetsQuery.data?.items]
  )

  const uploadAssetMutation = useMutation({
    retry: false,
    mutationFn: async (input: {
      scope: MaaSProjectScope
      file: File
      kind: MaaSAssetKind
    }) => {
      const mimeType = input.file.type || 'application/octet-stream'
      const intent = await createAssetUploadIntent(input.scope, {
        kind: input.kind,
        mime_type: mimeType,
        size_bytes: input.file.size,
      })
      await uploadAssetToSignedUrl(intent.upload_url, input.file, mimeType)
      return completeAssetUpload(input.scope, intent.asset.public_id, {
        mime_type: mimeType,
      })
    },
    onSuccess: (_asset, input) => {
      toast.success(t('Asset uploaded'))
      void queryClient.invalidateQueries({
        queryKey: maasP3QueryKeys.assetsRoot(
          input.scope.organization_id ?? null,
          input.scope.project_id
        ),
      })
    },
    onError: (error) => {
      handleServerError(error, t('Failed to upload asset'))
    },
  })

  const downloadAssetMutation = useMutation({
    retry: false,
    mutationFn: (input: { scope: MaaSProjectScope; assetId: string }) =>
      createAssetDownloadUrl(input.scope, input.assetId, { audience: 'user' }),
    onSuccess: (result) => {
      if (typeof window !== 'undefined' && result.url) {
        window.open(result.url, '_blank', 'noopener,noreferrer')
      }
    },
    onError: (error) => {
      handleServerError(error, t('Failed to generate download link'))
    },
  })

  const deleteAssetMutation = useMutation({
    retry: false,
    mutationFn: (input: { scope: MaaSProjectScope; assetId: string }) =>
      deleteAsset(input.scope, input.assetId),
    onSuccess: (_result, input) => {
      setAssetToDelete(null)
      setSelectedInputAssetIds((prev) =>
        prev.filter((id) => id !== input.assetId)
      )
      toast.success(t('Asset deleted'))
      void queryClient.invalidateQueries({
        queryKey: maasP3QueryKeys.assetsRoot(
          input.scope.organization_id ?? null,
          input.scope.project_id
        ),
      })
    },
    onError: (error) => {
      setAssetToDelete(null)
      if (getServerErrorStatus(error) === 409) {
        toast.error(
          t('Cannot delete asset while it is referenced by an active operation.')
        )
        return
      }
      handleServerError(error, t('Failed to delete asset'))
    },
  })

  const createJobMutation = useMutation({
    retry: false,
    mutationFn: (input: {
      scope: MaaSProjectScope
      operation: MaaSJobOperation
      model_id: string
      scenario?: MaaSVideoJobScenario
      image_count?: number
      duration_seconds?: number
      input_characters?: number
      audio_duration_seconds?: number
      voice?: string
      format?: string
      input_asset_ids: string[]
      prompt?: string
    }) =>
      createJob(input.scope, {
        operation: input.operation,
        model_id: input.model_id,
        ...(input.scenario ? { scenario: input.scenario } : {}),
        ...(input.image_count !== undefined
          ? { image_count: input.image_count }
          : {}),
        ...(input.duration_seconds !== undefined
          ? { duration_seconds: input.duration_seconds }
          : {}),
        ...(input.input_characters !== undefined
          ? { input_characters: input.input_characters }
          : {}),
        ...(input.audio_duration_seconds !== undefined
          ? { audio_duration_seconds: input.audio_duration_seconds }
          : {}),
        ...(input.voice ? { voice: input.voice } : {}),
        ...(input.format ? { format: input.format } : {}),
        ...(input.input_asset_ids.length > 0
          ? { input_asset_ids: input.input_asset_ids }
          : {}),
        ...(input.prompt !== undefined ? { prompt: input.prompt } : {}),
      }),
    onSuccess: (_job, input) => {
      setJobPrompt('')
      setAsrDurationSeconds('')
      setSelectedInputAssetIds([])
      toast.success(getJobCreatedToast(input.operation, t))
      void queryClient.invalidateQueries({
        queryKey: maasP3QueryKeys.jobsRoot(
          input.scope.organization_id ?? null,
          input.scope.project_id
        ),
      })
    },
    onError: (error, input) => {
      handleServerError(error, getJobCreateFailedToast(input.operation, t))
    },
  })

  const cancelJobMutation = useMutation({
    retry: false,
    mutationFn: (input: {
      scope: MaaSProjectScope
      jobId: string
      reason?: string
    }) => cancelJob(input.scope, input.jobId, input.reason),
    onSuccess: (_job, input) => {
      setJobToCancel(null)
      toast.success(t('Job cancellation requested'))
      void queryClient.invalidateQueries({
        queryKey: maasP3QueryKeys.jobsRoot(
          input.scope.organization_id ?? null,
          input.scope.project_id
        ),
      })
    },
    onError: (error) => {
      setJobToCancel(null)
      handleServerError(error, t('Failed to cancel job'))
    },
  })

  const retryJobMutation = useMutation({
    retry: false,
    mutationFn: (input: { scope: MaaSProjectScope; jobId: string }) =>
      retryJob(input.scope, input.jobId),
    onSuccess: (_job, input) => {
      toast.success(t('Retry job created'))
      void queryClient.invalidateQueries({
        queryKey: maasP3QueryKeys.jobsRoot(
          input.scope.organization_id ?? null,
          input.scope.project_id
        ),
      })
    },
    onError: (error) => {
      handleServerError(error, t('Failed to retry job'))
    },
  })

  const handleFileChange = (event: React.ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0]
    event.target.value = ''
    if (!file || !scope || !canMutate) return
    if (file.size === 0) {
      toast.error(t('Empty files (0 bytes) cannot be uploaded.'))
      return
    }
    uploadAssetMutation.mutate({
      scope,
      file,
      kind: uploadKind,
    })
  }

  const handleToggleInputAsset = (assetId: string, checked: boolean) => {
    setSelectedInputAssetIds((prev) => {
      if (checked) {
        return prev.includes(assetId) ? prev : [...prev, assetId]
      }
      return prev.filter((item) => item !== assetId)
    })
  }

  const handleTriggerDownload = React.useCallback(
    (assetId: string) => {
      if (!scope || !isActive) return
      downloadAssetMutation.mutate({ scope, assetId })
    },
    [downloadAssetMutation, isActive, scope]
  )

  const handleTriggerRetry = React.useCallback(
    (jobId: string) => {
      if (!scope || !canMutate) return
      retryJobMutation.mutate({ scope, jobId })
    },
    [canMutate, retryJobMutation, scope]
  )

  const isVideoOperation = jobOperation === 'video.generate'
  const isTtsOperation = jobOperation === 'audio.synthesize'
  const isAsrOperation = jobOperation === 'audio.transcribe'

  const parsedImageCount = Number.parseInt(jobImageCount.trim(), 10)
  const isImageCountValid =
    Number.isFinite(parsedImageCount) &&
    parsedImageCount >= 1 &&
    parsedImageCount <= MAX_IMAGE_COUNT

  const parsedDurationSeconds = Number.parseInt(jobDurationSeconds.trim(), 10)
  const isDurationSecondsValid =
    Number.isFinite(parsedDurationSeconds) &&
    parsedDurationSeconds >= 1 &&
    parsedDurationSeconds <= MAX_VIDEO_DURATION_SECONDS

  const trimmedPrompt = jobPrompt.trim()
  const ttsInputCharacters = [...trimmedPrompt].length
  const ttsInputUtf8Bytes = isTtsOperation
    ? UTF8_ENCODER.encode(trimmedPrompt).length
    : 0
  const isTtsValid =
    ttsInputCharacters >= 1 &&
    ttsInputCharacters <= MAX_TTS_INPUT_CHARACTERS &&
    ttsInputUtf8Bytes <= MAX_TTS_INPUT_UTF8_BYTES &&
    audioVoice.trim().length > 0 &&
    ttsFormat.trim().length > 0

  const trimmedAsrDuration = asrDurationSeconds.trim()
  const parsedAsrDurationSeconds =
    trimmedAsrDuration === ''
      ? undefined
      : Number.parseInt(trimmedAsrDuration, 10)
  const isAsrDurationValid =
    trimmedAsrDuration === '' ||
    (/^\d+$/.test(trimmedAsrDuration) &&
      parsedAsrDurationSeconds !== undefined &&
      Number.isFinite(parsedAsrDurationSeconds) &&
      parsedAsrDurationSeconds >= 1 &&
      parsedAsrDurationSeconds <= MAX_ASR_AUDIO_DURATION_SECONDS)
  const isAsrValid =
    isAsrDurationValid &&
    asrFormat.trim().length > 0 &&
    selectedInputAssetIds.length > 0

  const selectableInputAssets = React.useMemo(
    () => (isAsrOperation ? readyAssets.filter(isAudioAsset) : readyAssets),
    [isAsrOperation, readyAssets]
  )

  let isJobFormValid = false
  if (jobModelId.trim().length > 0) {
    if (isVideoOperation) {
      isJobFormValid = isDurationSecondsValid && trimmedPrompt.length > 0
    } else if (isTtsOperation) {
      isJobFormValid = isTtsValid
    } else if (isAsrOperation) {
      isJobFormValid = isAsrValid
    } else {
      isJobFormValid = isImageCountValid && trimmedPrompt.length > 0
    }
  }

  const handleCreateJobSubmit = (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!scope || !canMutate || !isJobFormValid) return
    const trimmedModelId = jobModelId.trim()
    if (isVideoOperation) {
      createJobMutation.mutate({
        scope,
        operation: 'video.generate',
        model_id: trimmedModelId,
        scenario: jobScenario,
        duration_seconds: parsedDurationSeconds,
        input_asset_ids: selectedInputAssetIds,
        prompt: trimmedPrompt,
      })
      return
    }
    if (isTtsOperation) {
      createJobMutation.mutate({
        scope,
        operation: 'audio.synthesize',
        model_id: trimmedModelId,
        input_characters: ttsInputCharacters,
        voice: audioVoice.trim(),
        format: ttsFormat.trim(),
        input_asset_ids: [],
        prompt: trimmedPrompt,
      })
      return
    }
    if (isAsrOperation) {
      createJobMutation.mutate({
        scope,
        operation: 'audio.transcribe',
        model_id: trimmedModelId,
        ...(parsedAsrDurationSeconds !== undefined
          ? { audio_duration_seconds: parsedAsrDurationSeconds }
          : {}),
        format: asrFormat.trim(),
        input_asset_ids: selectedInputAssetIds,
      })
      return
    }
    createJobMutation.mutate({
      scope,
      operation: jobOperation,
      model_id: trimmedModelId,
      image_count: parsedImageCount,
      input_asset_ids: selectedInputAssetIds,
      prompt: trimmedPrompt,
    })
  }

  const assetColumns = React.useMemo<StaticDataTableColumn<MaaSAsset>[]>(
    () => [
      {
        id: 'public_id',
        header: t('Asset ID'),
        cell: (row) => (
          <div className='flex items-center gap-1.5'>
            <code className='font-mono text-xs'>{row.public_id}</code>
            <CopyButton
              value={row.public_id}
              size='icon'
              className='size-6'
              iconClassName='size-3.5'
              aria-label={t('Copy asset ID')}
            />
          </div>
        ),
      },
      {
        id: 'kind',
        header: t('Kind'),
        cell: (row) => <Badge variant='secondary'>{row.kind}</Badge>,
      },
      {
        id: 'mime_type',
        header: t('MIME Type'),
        cell: (row) => (
          <span className='font-mono text-xs'>{row.mime_type}</span>
        ),
      },
      {
        id: 'size_bytes',
        header: t('Size'),
        cell: (row) => (
          <span className='font-mono text-xs'>
            {formatBytes(row.size_bytes, locale)}
          </span>
        ),
      },
      {
        id: 'delivery_state',
        header: t('Delivery State'),
        cell: (row) => (
          <StatusBadge
            label={getDeliveryStateLabel(row.delivery_state, t)}
            variant={getStateVariant(row.delivery_state)}
            copyable={false}
          />
        ),
      },
      {
        id: 'created_at',
        header: t('Created'),
        cell: (row) => (
          <span className='text-muted-foreground text-xs'>
            {formatTimestampToDate(row.created_at)}
          </span>
        ),
      },
      {
        id: 'actions',
        header: t('Actions'),
        cell: (row) => (
          <div className='flex flex-wrap gap-2'>
            <Button
              type='button'
              size='sm'
              variant='outline'
              disabled={
                !isActive ||
                row.delivery_state !== 'ready' ||
                downloadAssetMutation.isPending
              }
              onClick={() => handleTriggerDownload(row.public_id)}
            >
              <Download className='mr-1.5 size-3.5' aria-hidden='true' />
              {t('Download')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant='destructive'
              disabled={
                !canMutate ||
                row.delivery_state === 'deleted' ||
                deleteAssetMutation.isPending
              }
              onClick={() => setAssetToDelete(row)}
            >
              <Trash2 className='mr-1.5 size-3.5' aria-hidden='true' />
              {t('Delete')}
            </Button>
          </div>
        ),
      },
    ],
    [
      canMutate,
      deleteAssetMutation.isPending,
      downloadAssetMutation.isPending,
      handleTriggerDownload,
      isActive,
      locale,
      t,
    ]
  )

  const jobColumns = React.useMemo<StaticDataTableColumn<MaaSJob>[]>(
    () => [
      {
        id: 'id',
        header: t('Job ID'),
        cell: (row) => (
          <div className='flex flex-wrap items-center gap-1.5'>
            <code className='font-mono text-xs'>{row.id}</code>
            {(row.retry_no ?? 0) > 0 && (
              <Badge variant='secondary' className='text-[11px]'>
                {t('Retry #{{count}}', {
                  count: formatNumber(row.retry_no ?? 0, locale),
                })}
              </Badge>
            )}
          </div>
        ),
      },
      {
        id: 'operation_type',
        header: t('Operation'),
        cell: (row) => (
          <span className='text-xs'>
            {getOperationLabel(row.operation_type, t)}
          </span>
        ),
      },
      {
        id: 'requested_model',
        header: t('Model'),
        cell: (row) => (
          <span className='font-mono text-xs'>{row.requested_model}</span>
        ),
      },
      {
        id: 'execution_state',
        header: t('Execution State'),
        cell: (row) => (
          <StatusBadge
            label={getExecutionStateLabel(row.execution_state, t)}
            variant={getStateVariant(row.execution_state)}
            copyable={false}
          />
        ),
      },
      {
        id: 'delivery_state',
        header: t('Delivery State'),
        cell: (row) => (
          <StatusBadge
            label={getDeliveryStateLabel(row.delivery_state, t)}
            variant={getStateVariant(row.delivery_state)}
            copyable={false}
          />
        ),
      },
      {
        id: 'funding_state',
        header: t('Funding State'),
        cell: (row) => (
          <StatusBadge
            label={getFundingStateLabel(row.funding_state, t)}
            variant={getStateVariant(row.funding_state)}
            copyable={false}
          />
        ),
      },
      {
        id: 'output_assets',
        header: t('Output Assets'),
        cell: (row) => {
          const outputs = (row.assets ?? []).filter(
            (asset) => asset.role === 'output'
          )
          if (outputs.length === 0) {
            return <span className='text-muted-foreground text-xs'>-</span>
          }
          return (
            <div className='flex flex-wrap gap-1.5'>
              {outputs.map((output) => (
                <Button
                  key={`${row.id}-${output.asset_public_id}-${output.position}`}
                  type='button'
                  size='sm'
                  variant='outline'
                  className='h-6 px-2 font-mono text-xs'
                  disabled={!isActive || output.delivery_state !== 'ready'}
                  onClick={() => handleTriggerDownload(output.asset_public_id)}
                >
                  <Download className='mr-1 size-3' aria-hidden='true' />
                  {output.asset_public_id}
                </Button>
              ))}
            </div>
          )
        },
      },
      {
        id: 'created_at',
        header: t('Created'),
        cell: (row) => (
          <span className='text-muted-foreground text-xs'>
            {formatTimestampToDate(row.created_at)}
          </span>
        ),
      },
      {
        id: 'actions',
        header: t('Actions'),
        cell: (row) => {
          const showCancel = canMutate && isJobCancellable(row)
          const showRetry = canMutate && isJobRetryable(row)
          if (!showCancel && !showRetry) {
            return <span className='text-muted-foreground text-xs'>-</span>
          }
          return (
            <div className='flex flex-wrap gap-2'>
              {showCancel && (
                <Button
                  type='button'
                  size='sm'
                  variant='outline'
                  disabled={cancelJobMutation.isPending}
                  onClick={() => setJobToCancel(row)}
                >
                  <XCircle className='mr-1.5 size-3.5' aria-hidden='true' />
                  {t('Cancel')}
                </Button>
              )}
              {showRetry && (
                <Button
                  type='button'
                  size='sm'
                  variant='outline'
                  disabled={retryJobMutation.isPending}
                  onClick={() => handleTriggerRetry(row.id)}
                >
                  <RotateCcw className='mr-1.5 size-3.5' aria-hidden='true' />
                  {t('Retry')}
                </Button>
              )}
            </div>
          )
        },
      },
    ],
    [
      canMutate,
      cancelJobMutation.isPending,
      handleTriggerDownload,
      handleTriggerRetry,
      isActive,
      locale,
      retryJobMutation.isPending,
      t,
    ]
  )

  if (!props.organization || !props.project) {
    return (
      <EmptyState
        bordered
        icon={FolderOpen}
        title={t('No project selected')}
        description={t(
          'Select an organization and project to manage media assets and jobs.'
        )}
      />
    )
  }

  const assetsTotal = assetsQuery.data?.total ?? 0
  const assetsPageSize = assetsQuery.data?.size || TABLE_PAGE_SIZE
  const assetsTotalPages = Math.max(1, Math.ceil(assetsTotal / assetsPageSize))
  const showAssetsPagination = assetsTotal > assetsPageSize || assetsPage > 1

  const jobsTotal = jobsQuery.data?.total ?? 0
  const jobsPageSize = jobsQuery.data?.size || TABLE_PAGE_SIZE
  const jobsTotalPages = Math.max(1, Math.ceil(jobsTotal / jobsPageSize))
  const showJobsPagination = jobsTotal > jobsPageSize || jobsPage > 1

  const renderAssetsTable = () => {
    if (assetsQuery.isLoading) {
      return <LoadingState message={t('Loading assets...')} />
    }
    if (assetsQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load assets')}
          onRetry={() => void assetsQuery.refetch()}
        />
      )
    }
    return (
      <div className='flex flex-col gap-3'>
        <StaticDataTable
          columns={assetColumns}
          data={assetsQuery.data?.items ?? []}
          getRowKey={(row) => row.public_id}
          emptyContent={
            <EmptyState
              className='min-h-[140px]'
              title={t('No assets yet')}
              description={t(
                'Upload input, reference, or audio media files to use with media jobs.'
              )}
            />
          }
        />
        {showAssetsPagination && (
          <P3PaginationBar
            page={assetsPage}
            totalPages={assetsTotalPages}
            total={assetsTotal}
            locale={locale}
            testId='maas-assets-pagination'
            onPrevious={() => setAssetsPage((prev) => Math.max(1, prev - 1))}
            onNext={() =>
              setAssetsPage((prev) => Math.min(assetsTotalPages, prev + 1))
            }
          />
        )}
      </div>
    )
  }

  const renderJobsTable = () => {
    if (jobsQuery.isLoading) {
      return <LoadingState message={t('Loading media jobs...')} />
    }
    if (jobsQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load media jobs')}
          onRetry={() => void jobsQuery.refetch()}
        />
      )
    }
    return (
      <div className='flex flex-col gap-3'>
        <StaticDataTable
          columns={jobColumns}
          data={jobsQuery.data?.items ?? []}
          getRowKey={(row) => row.id}
          emptyContent={
            <EmptyState
              className='min-h-[140px]'
              title={t('No media jobs yet')}
              description={t(
                'Submit an image, video, or audio job above to track execution and outputs.'
              )}
            />
          }
        />
        {showJobsPagination && (
          <P3PaginationBar
            page={jobsPage}
            totalPages={jobsTotalPages}
            total={jobsTotal}
            locale={locale}
            testId='maas-jobs-pagination'
            onPrevious={() => setJobsPage((prev) => Math.max(1, prev - 1))}
            onNext={() =>
              setJobsPage((prev) => Math.min(jobsTotalPages, prev + 1))
            }
          />
        )}
      </div>
    )
  }

  const renderOperationFields = () => {
    if (isVideoOperation) {
      return (
        <>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-job-scenario'>{t('Scenario')}</Label>
            <NativeSelect
              id='maas-job-scenario'
              aria-label={t('Scenario')}
              className='w-full'
              value={jobScenario}
              onChange={(event) =>
                setJobScenario(event.target.value as MaaSVideoJobScenario)
              }
            >
              <NativeSelectOption value='text_to_video'>
                {t('Text to Video')} (text_to_video)
              </NativeSelectOption>
              <NativeSelectOption value='image_to_video'>
                {t('Image to Video')} (image_to_video)
              </NativeSelectOption>
              <NativeSelectOption value='default'>
                {t('Default')} (default)
              </NativeSelectOption>
            </NativeSelect>
          </div>

          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-job-duration-seconds'>
              {t('Duration (Seconds)')}
            </Label>
            <Input
              id='maas-job-duration-seconds'
              type='number'
              min={1}
              max={MAX_VIDEO_DURATION_SECONDS}
              step={1}
              value={jobDurationSeconds}
              onChange={(event) => setJobDurationSeconds(event.target.value)}
              required
            />
          </div>
        </>
      )
    }

    if (isTtsOperation) {
      return (
        <>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-job-audio-voice'>{t('Voice')}</Label>
            <NativeSelect
              id='maas-job-audio-voice'
              aria-label={t('Voice')}
              className='w-full'
              value={audioVoice}
              onChange={(event) => setAudioVoice(event.target.value)}
            >
              {TTS_VOICES.map((voice) => (
                <NativeSelectOption key={voice} value={voice}>
                  {voice}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>

          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-job-audio-format'>{t('Output Format')}</Label>
            <NativeSelect
              id='maas-job-audio-format'
              aria-label={t('Output Format')}
              className='w-full'
              value={ttsFormat}
              onChange={(event) => setTtsFormat(event.target.value)}
            >
              {TTS_OUTPUT_FORMATS.map((fmt) => (
                <NativeSelectOption key={fmt} value={fmt}>
                  {fmt}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>
        </>
      )
    }

    if (isAsrOperation) {
      return (
        <>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-job-audio-duration'>
              {t('Audio Duration (Seconds)')}
            </Label>
            <Input
              id='maas-job-audio-duration'
              type='number'
              min={1}
              max={MAX_ASR_AUDIO_DURATION_SECONDS}
              step={1}
              value={asrDurationSeconds}
              onChange={(event) => setAsrDurationSeconds(event.target.value)}
              placeholder={t('Optional (1-7200)')}
            />
          </div>

          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-job-audio-format'>{t('Output Format')}</Label>
            <NativeSelect
              id='maas-job-audio-format'
              aria-label={t('Output Format')}
              className='w-full'
              value={asrFormat}
              onChange={(event) => setAsrFormat(event.target.value)}
            >
              {ASR_OUTPUT_FORMATS.map((fmt) => (
                <NativeSelectOption key={fmt} value={fmt}>
                  {fmt}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>
        </>
      )
    }

    return (
      <div className='flex flex-col gap-1.5'>
        <Label htmlFor='maas-job-image-count'>{t('Image Count')}</Label>
        <Input
          id='maas-job-image-count'
          type='number'
          min={1}
          max={MAX_IMAGE_COUNT}
          step={1}
          value={jobImageCount}
          onChange={(event) => setJobImageCount(event.target.value)}
          required
        />
      </div>
    )
  }

  const useFourColumnGrid =
    isVideoOperation || isTtsOperation || isAsrOperation

  return (
    <div className='flex flex-col gap-6'>
      {!isActive && (
        <Alert data-testid='maas-assets-jobs-inactive-notice'>
          <AlertTriangle className='size-4' aria-hidden='true' />
          <AlertTitle>{t('Restricted Access')}</AlertTitle>
          <AlertDescription>
            {t(
              'Project or organization is not active. Assets and media jobs are unavailable.'
            )}
          </AlertDescription>
        </Alert>
      )}

      {/* Assets Library Card */}
      <TitledCard
        title={t('Assets Library')}
        description={t(
          'Upload, inspect, download, and manage private media assets scoped to this project.'
        )}
        icon={<FolderOpen className='size-5' aria-hidden='true' />}
        action={
          <div className='flex flex-wrap items-center gap-2'>
            <NativeSelect
              id='maas-asset-upload-kind'
              aria-label={t('Asset Kind')}
              className='w-auto'
              value={uploadKind}
              disabled={!canMutate || uploadAssetMutation.isPending}
              onChange={(event) =>
                setUploadKind(event.target.value as MaaSAssetKind)
              }
            >
              {UPLOAD_ASSET_KINDS.map((kind) => (
                <NativeSelectOption key={kind} value={kind}>
                  {kind}
                </NativeSelectOption>
              ))}
            </NativeSelect>
            <input
              ref={fileInputRef}
              type='file'
              className='sr-only'
              aria-label={t('Select asset file')}
              data-testid='maas-asset-file-input'
              disabled={!canMutate || uploadAssetMutation.isPending}
              onChange={handleFileChange}
            />
            <Button
              type='button'
              size='sm'
              disabled={!canMutate || uploadAssetMutation.isPending}
              onClick={() => fileInputRef.current?.click()}
            >
              <Upload className='mr-1.5 size-4' aria-hidden='true' />
              {uploadAssetMutation.isPending
                ? t('Uploading...')
                : t('Upload Asset')}
            </Button>
          </div>
        }
      >
        {renderAssetsTable()}
      </TitledCard>

      {/* Media Jobs Card */}
      <TitledCard
        title={t('Media Jobs')}
        description={t(
          'Create asynchronous image, video, or audio jobs and inspect execution, funding, and output assets.'
        )}
        icon={<ImageIcon className='size-5' aria-hidden='true' />}
        action={
          <Button
            type='button'
            size='sm'
            variant='outline'
            disabled={!isActive}
            onClick={() => void jobsQuery.refetch()}
          >
            <RefreshCw className='mr-1.5 size-3.5' aria-hidden='true' />
            {t('Refresh')}
          </Button>
        }
      >
        <div className='flex flex-col gap-6'>
          <form
            className='flex flex-col gap-4 rounded-lg border p-4'
            data-testid='maas-create-job-form'
            onSubmit={handleCreateJobSubmit}
          >
            <div
              className={
                useFourColumnGrid
                  ? 'grid gap-4 sm:grid-cols-2 lg:grid-cols-4'
                  : 'grid gap-4 sm:grid-cols-3'
              }
            >
              <div className='flex flex-col gap-1.5'>
                <Label htmlFor='maas-job-operation'>{t('Operation')}</Label>
                <NativeSelect
                  id='maas-job-operation'
                  aria-label={t('Operation')}
                  className='w-full'
                  value={jobOperation}
                  onChange={(event) => {
                    setJobOperation(event.target.value as MaaSJobOperation)
                    setSelectedInputAssetIds([])
                  }}
                >
                  <NativeSelectOption value='image.generate'>
                    {t('Image Generation')} (image.generate)
                  </NativeSelectOption>
                  <NativeSelectOption value='image.edit'>
                    {t('Image Edit')} (image.edit)
                  </NativeSelectOption>
                  <NativeSelectOption value='video.generate'>
                    {t('Video Generation')} (video.generate)
                  </NativeSelectOption>
                  <NativeSelectOption value='audio.synthesize'>
                    {t('Audio Synthesis')} (audio.synthesize)
                  </NativeSelectOption>
                  <NativeSelectOption value='audio.transcribe'>
                    {t('Audio Transcription')} (audio.transcribe)
                  </NativeSelectOption>
                </NativeSelect>
              </div>

              <div className='flex flex-col gap-1.5'>
                <Label htmlFor='maas-job-model-id'>{t('Model ID')}</Label>
                <Input
                  id='maas-job-model-id'
                  value={jobModelId}
                  onChange={(event) => setJobModelId(event.target.value)}
                  placeholder={getModelPlaceholder(jobOperation, t)}
                  required
                />
              </div>

              {renderOperationFields()}
            </div>

            {isTtsOperation && (
              <div className='flex flex-col gap-1.5'>
                <div className='flex items-center justify-between gap-2'>
                  <Label htmlFor='maas-job-prompt'>{t('Text Input')}</Label>
                  <span
                    className='text-muted-foreground font-mono text-xs'
                    data-testid='maas-tts-character-count'
                  >
                    {t('{{count}} characters', {
                      count: formatNumber(ttsInputCharacters, locale),
                    })}
                  </span>
                </div>
                <Textarea
                  id='maas-job-prompt'
                  rows={3}
                  value={jobPrompt}
                  onChange={(event) => setJobPrompt(event.target.value)}
                  placeholder={t('Enter text to synthesize into speech...')}
                  aria-invalid={
                    ttsInputCharacters > MAX_TTS_INPUT_CHARACTERS ||
                    ttsInputUtf8Bytes > MAX_TTS_INPUT_UTF8_BYTES
                  }
                  required
                />
              </div>
            )}

            {!isTtsOperation && !isAsrOperation && (
              <div className='flex flex-col gap-1.5'>
                <Label htmlFor='maas-job-prompt'>{t('Prompt')}</Label>
                <Textarea
                  id='maas-job-prompt'
                  rows={3}
                  value={jobPrompt}
                  onChange={(event) => setJobPrompt(event.target.value)}
                  placeholder={
                    isVideoOperation
                      ? t('Describe the video to generate...')
                      : t('Describe the image to generate or edit...')
                  }
                  required
                />
              </div>
            )}

            {!isTtsOperation && (
              <div className='flex flex-col gap-2'>
                <Label>
                  {isAsrOperation
                    ? t('Audio Input Assets')
                    : t('Input Assets (Optional)')}
                </Label>
                {selectableInputAssets.length === 0 ? (
                  <p className='text-muted-foreground rounded-md border px-3 py-2 text-xs'>
                    {isAsrOperation
                      ? t('No ready audio assets available in this project.')
                      : t('No ready assets available in this project.')}
                  </p>
                ) : (
                  <div
                    className='flex max-h-36 flex-wrap gap-3 overflow-y-auto rounded-md border p-3'
                    data-testid='maas-job-input-assets'
                  >
                    {selectableInputAssets.map((asset) => {
                      const inputId = `maas-job-input-asset-${asset.public_id}`
                      const checked = selectedInputAssetIds.includes(
                        asset.public_id
                      )
                      return (
                        <label
                          key={asset.public_id}
                          htmlFor={inputId}
                          className='inline-flex cursor-pointer items-center gap-1.5 text-xs'
                        >
                          <Checkbox
                            id={inputId}
                            checked={checked}
                            onCheckedChange={(next) =>
                              handleToggleInputAsset(
                                asset.public_id,
                                Boolean(next)
                              )
                            }
                          />
                          <code className='font-mono'>{asset.public_id}</code>
                          <span className='text-muted-foreground'>
                            ({asset.mime_type})
                          </span>
                        </label>
                      )
                    })}
                  </div>
                )}
              </div>
            )}

            <div className='flex justify-end'>
              <Button
                type='submit'
                size='sm'
                disabled={
                  !canMutate ||
                  createJobMutation.isPending ||
                  !isJobFormValid
                }
              >
                {getJobSubmitLabel(jobOperation, t)}
              </Button>
            </div>
          </form>

          {renderJobsTable()}
        </div>
      </TitledCard>

      {/* Delete Asset ConfirmDialog */}
      <ConfirmDialog
        open={assetToDelete !== null}
        onOpenChange={(open) => {
          if (!open) setAssetToDelete(null)
        }}
        title={t('Delete Asset')}
        desc={t(
          'Deleting this asset removes its stored content permanently. Assets referenced by active operations cannot be deleted.'
        )}
        confirmText={t('Confirm Delete')}
        destructive
        isLoading={deleteAssetMutation.isPending}
        handleConfirm={() => {
          if (assetToDelete && scope && canMutate) {
            deleteAssetMutation.mutate({
              scope,
              assetId: assetToDelete.public_id,
            })
          }
        }}
      />

      {/* Cancel Job ConfirmDialog */}
      <ConfirmDialog
        open={jobToCancel !== null}
        onOpenChange={(open) => {
          if (!open) setJobToCancel(null)
        }}
        title={t('Cancel Job')}
        desc={t(
          'Request cancellation for this active job? In-flight provider work may still finish if already dispatched.'
        )}
        confirmText={t('Confirm Cancel')}
        destructive
        isLoading={cancelJobMutation.isPending}
        handleConfirm={() => {
          if (jobToCancel && scope && canMutate) {
            cancelJobMutation.mutate({
              scope,
              jobId: jobToCancel.id,
            })
          }
        }}
      />
    </div>
  )
}
