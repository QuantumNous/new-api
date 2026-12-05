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
  Activity,
  AlertTriangle,
  CreditCard,
  Download,
  FileText,
  Lock,
  SlidersHorizontal,
  Wallet,
} from 'lucide-react'
import * as React from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { CopyButton } from '@/components/copy-button'
import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  NativeSelect,
  NativeSelectOption,
} from '@/components/ui/native-select'
import { TableCell, TableRow } from '@/components/ui/table'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { TitledCard } from '@/components/ui/titled-card'
import { toIntlLocale } from '@/i18n/languages'
import {
  formatBillingCurrencyFromUSD,
  getCurrencyDisplay,
} from '@/lib/currency'
import { formatNumber, formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import {
  getServerErrorSources,
  getServerErrorStatus,
} from '@/lib/server-error-message'

import {
  downloadOrgMonthlyStatement,
  getOrgBillingAccount,
  listOrgBillingOperations,
  listOrgLedgerEntries,
  listOrgMonthlyStatements,
  listProjectOperations,
  maasBillingQueryKeys,
  updateOrgBillingAccount,
  type MaaSBillingOperation,
  type MaaSLedgerEntry,
  type MaaSProjectOperation,
  type MonthlyStatementView,
} from './billing-api'
import { createOrgStripeCheckout } from './p3-api'
import type { MaaSOrganization, MaaSProject, OrgRole } from './types'

export interface MaaSBillingPanelProps {
  organization: MaaSOrganization | null
  project: MaaSProject | null
  orgRole: OrgRole | null
}

type BillingTableTab = 'ledger' | 'operations'

type MaaSProjectOperationDetail = MaaSProjectOperation & {
  error_message?: string
  settled_quota?: number
  uncovered_quota?: number
}

type SelectedOperationDetail =
  | { kind: 'project'; op: MaaSProjectOperationDetail }
  | { kind: 'billing'; op: MaaSBillingOperation }

const TABLE_PAGE_SIZE = 20
const STRIPE_PRESET_AMOUNTS_USD = [10, 50, 100] as const

const EXECUTION_STATE_OPTIONS = [
  'admitted',
  'dispatching',
  'queued',
  'running',
  'succeeded',
  'failed',
  'cancel_requested',
  'cancelled',
  'outcome_unknown',
] as const

const FUNDING_STATE_OPTIONS = [
  'reserved',
  'settlement_pending',
  'settled',
  'release_pending',
  'released',
  'reconciliation_required',
] as const

function getBillingAccountStatusVariant(
  status: string
): 'success' | 'danger' | 'warning' | 'neutral' {
  if (status === 'active') return 'success'
  if (status === 'frozen') return 'danger'
  return 'neutral'
}

function getBillingAccountStatusLabel(
  status: string,
  t: (key: string) => string
): string {
  if (status === 'active') return t('Active')
  if (status === 'frozen') return t('Frozen')
  return status
}

function getStatementStatusVariant(
  status: string
): 'success' | 'danger' | 'warning' | 'neutral' {
  if (status === 'sealed') return 'success'
  return 'neutral'
}

function getStatementStatusLabel(
  status: string,
  t: (key: string) => string
): string {
  if (status === 'sealed') return t('Sealed')
  if (status === 'superseded') return t('Superseded')
  return status
}

function getOperationStateVariant(
  state: string
): 'success' | 'danger' | 'warning' | 'neutral' {
  switch (state) {
    case 'succeeded':
    case 'settled':
    case 'applied':
    case 'completed':
    case 'ready':
    case 'delivered':
    case 'released':
      return 'success'
    case 'failed':
    case 'uncovered':
    case 'outcome_unknown':
    case 'reconciliation_required':
    case 'transfer_failed':
    case 'cancelled':
      return 'danger'
    case 'reserved':
    case 'pending':
    case 'running':
    case 'admitted':
    case 'dispatching':
    case 'queued':
    case 'cancel_requested':
    case 'settlement_pending':
    case 'release_pending':
    case 'transferring':
    case 'partially_applied':
      return 'warning'
    default:
      return 'neutral'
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
    case 'uncovered':
      return t('Uncovered')
    default:
      return state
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
    default:
      return state
  }
}

function getBillingOpStateLabel(
  state: string,
  t: (key: string) => string
): string {
  switch (state) {
    case 'pending':
      return t('Pending')
    case 'applied':
      return t('Applied')
    case 'partially_applied':
      return t('Partially Applied')
    case 'failed':
      return t('Failed')
    case 'reconciliation_required':
      return t('Reconciliation Required')
    case 'completed':
      return t('Completed')
    default:
      return state
  }
}

function getBillingOpTypeLabel(
  type: string,
  t: (key: string) => string
): string {
  switch (type) {
    case 'deposit':
      return t('Deposit')
    case 'reserve':
      return t('Reserve')
    case 'capture':
      return t('Capture')
    case 'release':
      return t('Release')
    case 'refund':
      return t('Refund')
    case 'chargeback':
      return t('Chargeback')
    case 'adjustment':
      return t('Adjustment')
    default:
      return type
  }
}

function getOperationTypeLabel(
  opType: string,
  t: (key: string) => string
): string {
  switch (opType) {
    case 'chat':
      return t('Chat')
    case 'responses':
      return t('Responses')
    case 'image.generate':
      return t('Image Generation')
    case 'image.edit':
      return t('Image Edit')
    case 'video.generate':
      return t('Video Generation')
    case 'audio.synthesize':
      return t('Audio Synthesis')
    case 'audio.transcribe':
      return t('Audio Transcription')
    default:
      return opType
  }
}

function formatSignedDelta(
  value: number,
  locale: string | undefined
): string {
  if (value > 0) {
    return `+${formatNumber(value, locale)}`
  }
  return formatNumber(value, locale)
}

function formatLatencyMs(
  value: number,
  locale: string | undefined
): string {
  if (value <= 0) {
    return '-'
  }
  return `${formatNumber(value, locale)} ms`
}

function formatBillingQuotaMonetary(
  quota: number,
  currency: string | undefined,
  locale: string | undefined
): string {
  const quotaPerUnit = getCurrencyDisplay().config.quotaPerUnit
  const amount = quota / quotaPerUnit
  const normalizedCurrency = currency?.trim().toUpperCase()
  if (!normalizedCurrency || normalizedCurrency === 'USD') {
    return formatBillingCurrencyFromUSD(amount, { locale })
  }
  try {
    return new Intl.NumberFormat(locale, {
      style: 'currency',
      currency: normalizedCurrency,
      currencyDisplay: 'narrowSymbol',
      minimumFractionDigits: 0,
      maximumFractionDigits: Math.abs(amount) >= 1 ? 2 : 4,
    }).format(amount)
  } catch {
    return formatBillingCurrencyFromUSD(amount, { locale })
  }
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

function TablePaginationBar(props: PaginationBarProps) {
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

export function MaaSBillingPanel(props: MaaSBillingPanelProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()

  const activeOrgId = props.organization?.public_id ?? null
  const activeProjectId = props.project?.public_id ?? null
  const canAccessOrgBilling =
    props.orgRole === 'owner' ||
    props.orgRole === 'admin' ||
    props.orgRole === 'billing'
  const canTopUpViaStripe =
    props.orgRole === 'owner' || props.orgRole === 'admin'
  const isOrgActive = props.organization?.status === 'active'

  const [activeBillingTab, setActiveBillingTab] =
    React.useState<BillingTableTab>('ledger')
  const [ledgerPage, setLedgerPage] = React.useState(1)
  const [billingOpsPage, setBillingOpsPage] = React.useState(1)
  const [statementsPage, setStatementsPage] = React.useState(1)
  const [downloadingStatementId, setDownloadingStatementId] = React.useState<
    string | null
  >(null)
  const [projectOpsPage, setProjectOpsPage] = React.useState(1)
  const [projectOpsExecState, setProjectOpsExecState] = React.useState('')
  const [projectOpsFundingState, setProjectOpsFundingState] = React.useState('')
  const [selectedOp, setSelectedOp] =
    React.useState<SelectedOperationDetail | null>(null)

  const [thresholdDialogOpen, setThresholdDialogOpen] = React.useState(false)
  const [thresholdQuotaInput, setThresholdQuotaInput] = React.useState('')
  const [stripeDialogOpen, setStripeDialogOpen] = React.useState(false)
  const [stripeAmountInput, setStripeAmountInput] = React.useState('50')
  const [stripeFallbackUrl, setStripeFallbackUrl] = React.useState<
    string | null
  >(null)

  React.useEffect(() => {
    setLedgerPage(1)
    setBillingOpsPage(1)
    setStatementsPage(1)
    setDownloadingStatementId(null)
    setThresholdDialogOpen(false)
    setStripeDialogOpen(false)
    setStripeFallbackUrl(null)
    setSelectedOp(null)
  }, [activeOrgId])

  React.useEffect(() => {
    setProjectOpsPage(1)
    setProjectOpsExecState('')
    setProjectOpsFundingState('')
    setSelectedOp(null)
  }, [activeOrgId, activeProjectId])

  const accountQuery = useQuery({
    queryKey: maasBillingQueryKeys.orgAccount(activeOrgId ?? ''),
    queryFn: ({ signal }) =>
      getOrgBillingAccount(activeOrgId as string, signal),
    enabled: Boolean(activeOrgId) && canAccessOrgBilling,
  })

  const ledgerQuery = useQuery({
    queryKey: maasBillingQueryKeys.orgLedger(activeOrgId ?? '', {
      page: ledgerPage,
      size: TABLE_PAGE_SIZE,
    }),
    queryFn: ({ signal }) =>
      listOrgLedgerEntries(
        activeOrgId as string,
        { page: ledgerPage, size: TABLE_PAGE_SIZE },
        signal
      ),
    enabled:
      Boolean(activeOrgId) &&
      canAccessOrgBilling &&
      activeBillingTab === 'ledger',
  })

  const billingOpsQuery = useQuery({
    queryKey: maasBillingQueryKeys.orgBillingOperations(activeOrgId ?? '', {
      page: billingOpsPage,
      size: TABLE_PAGE_SIZE,
    }),
    queryFn: ({ signal }) =>
      listOrgBillingOperations(
        activeOrgId as string,
        { page: billingOpsPage, size: TABLE_PAGE_SIZE },
        signal
      ),
    enabled:
      Boolean(activeOrgId) &&
      canAccessOrgBilling &&
      activeBillingTab === 'operations',
  })

  const statementsQuery = useQuery({
    queryKey: maasBillingQueryKeys.statements(activeOrgId ?? '', {
      page: statementsPage,
      size: TABLE_PAGE_SIZE,
    }),
    queryFn: ({ signal }) =>
      listOrgMonthlyStatements(
        activeOrgId as string,
        { page: statementsPage, size: TABLE_PAGE_SIZE },
        signal
      ),
    enabled: Boolean(activeOrgId) && canAccessOrgBilling,
  })

  const projectOpsParams = React.useMemo(
    () => ({
      page: projectOpsPage,
      size: TABLE_PAGE_SIZE,
      ...(projectOpsExecState ? { execution_state: projectOpsExecState } : {}),
      ...(projectOpsFundingState
        ? { funding_state: projectOpsFundingState }
        : {}),
    }),
    [projectOpsPage, projectOpsExecState, projectOpsFundingState]
  )

  const projectOpsQuery = useQuery({
    queryKey: maasBillingQueryKeys.projectOperations(
      activeOrgId,
      activeProjectId ?? '',
      projectOpsParams
    ),
    queryFn: ({ signal }) =>
      listProjectOperations(
        activeOrgId as string,
        activeProjectId as string,
        projectOpsParams,
        signal
      ),
    enabled: Boolean(activeOrgId && activeProjectId),
  })

  const updateThresholdMutation = useMutation({
    retry: false,
    mutationFn: (input: {
      organizationId: string
      low_balance_threshold_quota: number
      expected_version: number
    }) =>
      updateOrgBillingAccount(input.organizationId, {
        low_balance_threshold_quota: input.low_balance_threshold_quota,
        expected_version: input.expected_version,
      }),
    onSuccess: (_updated, input) => {
      setThresholdDialogOpen(false)
      toast.success(t('Low balance threshold updated'))
      void queryClient.invalidateQueries({
        queryKey: maasBillingQueryKeys.orgAccount(input.organizationId),
      })
    },
    onError: (error, input) => {
      const isVersionConflict =
        getServerErrorStatus(error) === 409 &&
        getServerErrorSources(error).some(
          (source) => source.code === 'version_conflict'
        )
      if (isVersionConflict) {
        setThresholdDialogOpen(false)
        void queryClient.invalidateQueries({
          queryKey: maasBillingQueryKeys.orgAccount(input.organizationId),
        })
        toast.error(
          t(
            'Resource was modified by another request. Data has been refreshed; please retry.'
          )
        )
        return
      }
      handleServerError(error, t('Failed to update low balance threshold'))
    },
  })

  const stripeCheckoutMutation = useMutation({
    retry: false,
    mutationFn: (input: { organizationId: string; amount_usd: number }) => {
      const currentUrl =
        typeof window !== 'undefined' && window.location?.href
          ? window.location.href
          : undefined
      return createOrgStripeCheckout(input.organizationId, {
        amount_usd: input.amount_usd,
        ...(currentUrl
          ? { success_url: currentUrl, cancel_url: currentUrl }
          : {}),
      })
    },
    onSuccess: (result) => {
      if (typeof window !== 'undefined' && result.checkout_url) {
        const popup = window.open(
          result.checkout_url,
          '_blank',
          'noopener,noreferrer'
        )
        if (!popup) {
          setStripeFallbackUrl(result.checkout_url)
          return
        }
      }
      setStripeFallbackUrl(null)
      setStripeDialogOpen(false)
      toast.success(t('Redirecting to Stripe Checkout...'))
    },
    onError: (error) => {
      handleServerError(
        error,
        t(
          'Stripe checkout is not available right now. Please contact an administrator.'
        )
      )
    },
  })

  const downloadStatementMutation = useMutation({
    retry: false,
    mutationFn: (input: {
      organizationId: string
      statementPublicId: string
    }) =>
      downloadOrgMonthlyStatement(
        input.organizationId,
        input.statementPublicId
      ),
    onMutate: (input) => {
      setDownloadingStatementId(input.statementPublicId)
    },
    onSuccess: (blob, input) => {
      if (
        typeof document !== 'undefined' &&
        typeof URL !== 'undefined' &&
        typeof URL.createObjectURL === 'function'
      ) {
        const objectUrl = URL.createObjectURL(blob)
        try {
          const anchor = document.createElement('a')
          anchor.href = objectUrl
          anchor.download = `${input.statementPublicId}.json`
          anchor.click()
        } finally {
          if (typeof URL.revokeObjectURL === 'function') {
            URL.revokeObjectURL(objectUrl)
          }
        }
      }
    },
    onError: (error) => {
      handleServerError(error, t('Failed to download monthly statement'))
    },
    onSettled: () => {
      setDownloadingStatementId(null)
    },
  })

  const handleDownloadStatement = React.useCallback(
    (statementPublicId: string) => {
      if (!activeOrgId || !canAccessOrgBilling) return
      downloadStatementMutation.mutate({
        organizationId: activeOrgId,
        statementPublicId,
      })
    },
    [activeOrgId, canAccessOrgBilling, downloadStatementMutation]
  )

  const accountSummary = accountQuery.data ?? null
  const account = accountSummary?.account ?? null

  const handleOpenThresholdDialog = () => {
    if (!account) return
    setThresholdQuotaInput(String(account.low_balance_threshold_quota))
    setThresholdDialogOpen(true)
  }

  const handleThresholdSubmit = (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!activeOrgId || !account || !canAccessOrgBilling) return
    const parsedThreshold = Number.parseInt(thresholdQuotaInput.trim(), 10)
    if (!Number.isFinite(parsedThreshold) || parsedThreshold < 0) {
      return
    }
    updateThresholdMutation.mutate({
      organizationId: activeOrgId,
      low_balance_threshold_quota: parsedThreshold,
      expected_version: account.version,
    })
  }

  const parsedStripeAmount = Number.parseFloat(stripeAmountInput.trim())
  const isStripeAmountValid =
    Number.isFinite(parsedStripeAmount) && parsedStripeAmount > 0

  const handleStripeCheckoutSubmit = (
    event: React.FormEvent<HTMLFormElement>
  ) => {
    event.preventDefault()
    if (!activeOrgId || !canTopUpViaStripe || !isOrgActive) return
    if (!isStripeAmountValid) return
    setStripeFallbackUrl(null)
    stripeCheckoutMutation.mutate({
      organizationId: activeOrgId,
      amount_usd: parsedStripeAmount,
    })
  }

  const ledgerColumns = React.useMemo<StaticDataTableColumn<MaaSLedgerEntry>[]>(
    () => [
      {
        id: 'entry_seq',
        header: t('Entry #'),
        cell: (row) => (
          <span className='font-mono text-xs'>
            #{formatNumber(row.entry_seq, locale)}
          </span>
        ),
      },
      {
        id: 'available_delta',
        header: t('Available Delta'),
        cell: (row) => (
          <span className='font-mono text-xs'>
            {formatSignedDelta(row.available_delta, locale)}
          </span>
        ),
      },
      {
        id: 'reserved_delta',
        header: t('Reserved Delta'),
        cell: (row) => (
          <span className='font-mono text-xs'>
            {formatSignedDelta(row.reserved_delta, locale)}
          </span>
        ),
      },
      {
        id: 'available_after',
        header: t('Available After'),
        cell: (row) => (
          <span className='font-mono text-xs'>
            {formatNumber(row.available_after, locale)}
          </span>
        ),
      },
      {
        id: 'reserved_after',
        header: t('Reserved After'),
        cell: (row) => (
          <span className='font-mono text-xs'>
            {formatNumber(row.reserved_after, locale)}
          </span>
        ),
      },
      {
        id: 'business_ref',
        header: t('Business Reference'),
        cell: (row) => (
          <span className='font-mono text-xs'>{row.business_ref || '-'}</span>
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
    ],
    [locale, t]
  )

  const billingOpColumns = React.useMemo<
    StaticDataTableColumn<MaaSBillingOperation>[]
  >(
    () => [
      {
        id: 'public_id',
        header: t('Operation ID'),
        cell: (row) => <span className='font-mono text-xs'>{row.public_id}</span>,
      },
      {
        id: 'type',
        header: t('Type'),
        cell: (row) => (
          <span className='text-xs'>{getBillingOpTypeLabel(row.type, t)}</span>
        ),
      },
      {
        id: 'business_key',
        header: t('Business Key'),
        cell: (row) => (
          <span className='font-mono text-xs'>{row.business_key}</span>
        ),
      },
      {
        id: 'requested_quota',
        header: t('Requested Quota'),
        cell: (row) => (
          <span className='font-mono text-xs'>
            {formatNumber(row.requested_quota, locale)}
          </span>
        ),
      },
      {
        id: 'applied_quota',
        header: t('Applied Quota'),
        cell: (row) => (
          <span className='font-mono text-xs'>
            {formatNumber(row.applied_quota, locale)}
          </span>
        ),
      },
      {
        id: 'state',
        header: t('State'),
        cell: (row) => (
          <StatusBadge
            label={getBillingOpStateLabel(row.state, t)}
            variant={getOperationStateVariant(row.state)}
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
    ],
    [locale, t]
  )

  const projectOpColumns = React.useMemo<
    StaticDataTableColumn<MaaSProjectOperation>[]
  >(
    () => [
      {
        id: 'public_id',
        header: t('Operation ID'),
        cell: (row) => <span className='font-mono text-xs'>{row.public_id}</span>,
      },
      {
        id: 'requested_model',
        header: t('Model'),
        cell: (row) => (
          <span className='font-mono text-xs'>{row.requested_model}</span>
        ),
      },
      {
        id: 'operation_type',
        header: t('Operation Type'),
        cell: (row) => (
          <span className='text-xs'>
            {getOperationTypeLabel(row.operation_type, t)}
          </span>
        ),
      },
      {
        id: 'execution_state',
        header: t('Execution State'),
        cell: (row) => (
          <StatusBadge
            label={getExecutionStateLabel(row.execution_state, t)}
            variant={getOperationStateVariant(row.execution_state)}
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
            variant={getOperationStateVariant(row.funding_state)}
            copyable={false}
          />
        ),
      },
      {
        id: 'latency_ms',
        header: t('Latency'),
        cell: (row) => (
          <span className='font-mono text-xs'>
            {formatLatencyMs(row.latency_ms, locale)}
          </span>
        ),
      },
      {
        id: 'ttft_ms',
        header: t('TTFT'),
        cell: (row) => (
          <span className='font-mono text-xs'>
            {formatLatencyMs(row.ttft_ms, locale)}
          </span>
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
    ],
    [locale, t]
  )

  const statementColumns = React.useMemo<
    StaticDataTableColumn<MonthlyStatementView>[]
  >(
    () => [
      {
        id: 'period_key',
        header: t('Period'),
        cell: (row) => (
          <span className='font-mono text-xs font-medium'>{row.period_key}</span>
        ),
      },
      {
        id: 'statement_version',
        header: t('Version'),
        cell: (row) => (
          <div className='flex items-center gap-1.5'>
            <span className='font-mono text-xs'>v{row.statement_version}</span>
            <StatusBadge
              label={getStatementStatusLabel(row.status, t)}
              variant={getStatementStatusVariant(row.status)}
              copyable={false}
            />
          </div>
        ),
      },
      {
        id: 'net_sales_quota',
        header: t('Net Sales'),
        cell: (row) => (
          <div className='flex flex-col'>
            <span className='font-mono text-xs font-medium'>
              {formatBillingQuotaMonetary(
                row.net_sales_quota,
                row.currency,
                locale
              )}
            </span>
            <span className='text-muted-foreground font-mono text-[11px]'>
              {t('{{quota}} quota', {
                quota: formatNumber(row.net_sales_quota, locale),
              })}
            </span>
          </div>
        ),
      },
      {
        id: 'closing_balance_quota',
        header: t('Closing Balance'),
        cell: (row) => (
          <div className='flex flex-col'>
            <span className='font-mono text-xs font-medium'>
              {formatBillingQuotaMonetary(
                row.closing_balance_quota,
                row.currency,
                locale
              )}
            </span>
            <span className='text-muted-foreground font-mono text-[11px]'>
              {t('{{quota}} quota', {
                quota: formatNumber(row.closing_balance_quota, locale),
              })}
            </span>
          </div>
        ),
      },
      {
        id: 'content_sha256',
        header: t('SHA-256'),
        cell: (row) => {
          const shaPrefix = row.content_sha256
            ? row.content_sha256.slice(0, 12)
            : '-'
          return (
            <div className='flex items-center gap-1'>
              <code
                className='font-mono text-xs'
                title={row.content_sha256 || undefined}
              >
                {shaPrefix}
              </code>
              {row.content_sha256 && (
                <CopyButton
                  value={row.content_sha256}
                  size='icon'
                  className='size-6'
                  iconClassName='size-3.5'
                  aria-label={t('Copy SHA-256')}
                />
              )}
            </div>
          )
        },
      },
      {
        id: 'sealed_at',
        header: t('Sealed At'),
        cell: (row) => (
          <span className='text-muted-foreground text-xs'>
            {formatTimestampToDate(row.sealed_at)}
          </span>
        ),
      },
      {
        id: 'actions',
        header: t('Actions'),
        cell: (row) => (
          <Button
            type='button'
            size='sm'
            variant='outline'
            disabled={downloadingStatementId === row.public_id}
            onClick={() => handleDownloadStatement(row.public_id)}
          >
            <Download className='mr-1.5 size-3.5' aria-hidden='true' />
            {t('Download')}
          </Button>
        ),
      },
    ],
    [downloadingStatementId, handleDownloadStatement, locale, t]
  )

  if (!props.organization) {
    return null
  }

  const ledgerTotal = ledgerQuery.data?.total ?? 0
  const ledgerPageSize = ledgerQuery.data?.size || TABLE_PAGE_SIZE
  const ledgerTotalPages = Math.max(1, Math.ceil(ledgerTotal / ledgerPageSize))
  const showLedgerPagination = ledgerTotal > ledgerPageSize || ledgerPage > 1

  const billingOpsTotal = billingOpsQuery.data?.total ?? 0
  const billingOpsPageSize = billingOpsQuery.data?.size || TABLE_PAGE_SIZE
  const billingOpsTotalPages = Math.max(
    1,
    Math.ceil(billingOpsTotal / billingOpsPageSize)
  )
  const showBillingOpsPagination =
    billingOpsTotal > billingOpsPageSize || billingOpsPage > 1

  const statementsTotal = statementsQuery.data?.total ?? 0
  const statementsPageSize = statementsQuery.data?.size || TABLE_PAGE_SIZE
  const statementsTotalPages = Math.max(
    1,
    Math.ceil(statementsTotal / statementsPageSize)
  )
  const showStatementsPagination =
    statementsTotal > statementsPageSize || statementsPage > 1

  const projectOpsTotal = projectOpsQuery.data?.total ?? 0
  const projectOpsPageSize = projectOpsQuery.data?.size || TABLE_PAGE_SIZE
  const projectOpsTotalPages = Math.max(
    1,
    Math.ceil(projectOpsTotal / projectOpsPageSize)
  )
  const showProjectOpsPagination =
    projectOpsTotal > projectOpsPageSize || projectOpsPage > 1

  const parsedThresholdQuota = Number.parseInt(thresholdQuotaInput.trim(), 10)
  const isThresholdValid =
    Number.isFinite(parsedThresholdQuota) && parsedThresholdQuota >= 0

  const renderLedgerTab = () => {
    if (ledgerQuery.isLoading) {
      return <LoadingState message={t('Loading ledger entries...')} />
    }
    if (ledgerQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load ledger entries')}
          onRetry={() => void ledgerQuery.refetch()}
        />
      )
    }
    return (
      <div className='flex flex-col gap-3'>
        <StaticDataTable
          columns={ledgerColumns}
          data={ledgerQuery.data?.items ?? []}
          getRowKey={(row) => String(row.id)}
          emptyContent={
            <EmptyState
              className='min-h-[140px]'
              title={t('No ledger entries yet')}
              description={t(
                'Deposits, reservations, and settlements will appear here.'
              )}
            />
          }
        />
        {showLedgerPagination && (
          <TablePaginationBar
            page={ledgerPage}
            totalPages={ledgerTotalPages}
            total={ledgerTotal}
            locale={locale}
            testId='maas-ledger-pagination'
            onPrevious={() => setLedgerPage((prev) => Math.max(1, prev - 1))}
            onNext={() =>
              setLedgerPage((prev) => Math.min(ledgerTotalPages, prev + 1))
            }
          />
        )}
      </div>
    )
  }

  const renderBillingOpsTab = () => {
    if (billingOpsQuery.isLoading) {
      return <LoadingState message={t('Loading billing operations...')} />
    }
    if (billingOpsQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load billing operations')}
          onRetry={() => void billingOpsQuery.refetch()}
        />
      )
    }
    return (
      <div className='flex flex-col gap-3'>
        <StaticDataTable
          columns={billingOpColumns}
          data={billingOpsQuery.data?.items ?? []}
          getRowKey={(row) => row.public_id}
          renderRow={(row, index) => (
            <TableRow
              key={row.public_id}
              tabIndex={0}
              className='hover:bg-muted/50 cursor-pointer'
              onClick={() => setSelectedOp({ kind: 'billing', op: row })}
              onKeyDown={(event) => {
                if (event.key === 'Enter' || event.key === ' ') {
                  event.preventDefault()
                  setSelectedOp({ kind: 'billing', op: row })
                }
              }}
            >
              {billingOpColumns.map((column) => (
                <TableCell
                  key={column.id}
                  className='max-w-full min-w-0 overflow-hidden'
                >
                  {column.cell?.(row, index)}
                </TableCell>
              ))}
            </TableRow>
          )}
          emptyContent={
            <EmptyState
              className='min-h-[140px]'
              title={t('No billing operations yet')}
              description={t(
                'Idempotent deposit and settlement operations will appear here.'
              )}
            />
          }
        />
        {showBillingOpsPagination && (
          <TablePaginationBar
            page={billingOpsPage}
            totalPages={billingOpsTotalPages}
            total={billingOpsTotal}
            locale={locale}
            testId='maas-billing-ops-pagination'
            onPrevious={() =>
              setBillingOpsPage((prev) => Math.max(1, prev - 1))
            }
            onNext={() =>
              setBillingOpsPage((prev) =>
                Math.min(billingOpsTotalPages, prev + 1)
              )
            }
          />
        )}
      </div>
    )
  }

  const renderOrgBillingContent = () => {
    if (!canAccessOrgBilling) {
      return (
        <Alert data-testid='maas-billing-readonly-notice'>
          <Lock className='size-4' aria-hidden='true' />
          <AlertTitle>{t('Restricted Access')}</AlertTitle>
          <AlertDescription>
            {t(
              'Organization billing is restricted to organization owners, admins, and billing managers.'
            )}
          </AlertDescription>
        </Alert>
      )
    }

    if (accountQuery.isLoading) {
      return <LoadingState message={t('Loading billing account...')} />
    }

    if (accountQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load billing account')}
          onRetry={() => void accountQuery.refetch()}
        />
      )
    }

    if (!account) {
      return (
        <EmptyState
          className='min-h-[140px]'
          title={t('Billing account unavailable')}
          description={t(
            'Unable to display organization billing balance at this time.'
          )}
        />
      )
    }

    return (
      <div className='flex flex-col gap-4'>
        {accountSummary?.low_balance_warning && (
          <Alert variant='destructive' data-testid='maas-low-balance-warning'>
            <AlertTriangle className='size-4' aria-hidden='true' />
            <AlertTitle>{t('Low Balance Warning')}</AlertTitle>
            <AlertDescription>
              {t(
                'Available quota is at or below the configured low balance threshold. Deposit funds to avoid service interruption.'
              )}
            </AlertDescription>
          </Alert>
        )}

        {account.status === 'frozen' && (
          <Alert variant='destructive' data-testid='maas-account-frozen-alert'>
            <AlertTriangle className='size-4' aria-hidden='true' />
            <AlertTitle>{t('Billing Account Frozen')}</AlertTitle>
            <AlertDescription>
              {account.freeze_reason ||
                t('New billable operations are blocked while this account is frozen.')}
            </AlertDescription>
          </Alert>
        )}

        <div className='grid gap-3 sm:grid-cols-2 lg:grid-cols-4'>
          <div className='rounded-lg border p-3'>
            <div className='text-muted-foreground text-xs'>
              {t('Available Quota')}
            </div>
            <div className='mt-1' data-testid='maas-billing-available-quota'>
              <div className='font-mono text-lg font-semibold'>
                {formatBillingQuotaMonetary(
                  account.available_quota,
                  account.currency,
                  locale
                )}
              </div>
              <div className='text-muted-foreground font-mono text-xs'>
                {t('{{quota}} quota', {
                  quota: formatNumber(account.available_quota, locale),
                })}
              </div>
            </div>
          </div>
          <div className='rounded-lg border p-3'>
            <div className='text-muted-foreground text-xs'>
              {t('Reserved Quota')}
            </div>
            <div className='mt-1' data-testid='maas-billing-reserved-quota'>
              <div className='font-mono text-lg font-semibold'>
                {formatBillingQuotaMonetary(
                  account.reserved_quota,
                  account.currency,
                  locale
                )}
              </div>
              <div className='text-muted-foreground font-mono text-xs'>
                {t('{{quota}} quota', {
                  quota: formatNumber(account.reserved_quota, locale),
                })}
              </div>
            </div>
          </div>
          <div className='rounded-lg border p-3'>
            <div className='text-muted-foreground text-xs'>
              {t('Low Balance Threshold')}
            </div>
            <div className='mt-1' data-testid='maas-billing-threshold-quota'>
              <div className='font-mono text-lg font-semibold'>
                {formatBillingQuotaMonetary(
                  account.low_balance_threshold_quota,
                  account.currency,
                  locale
                )}
              </div>
              <div className='text-muted-foreground font-mono text-xs'>
                {t('{{quota}} quota', {
                  quota: formatNumber(
                    account.low_balance_threshold_quota,
                    locale
                  ),
                })}
              </div>
            </div>
          </div>
          <div className='rounded-lg border p-3'>
            <div className='text-muted-foreground text-xs'>{t('Status')}</div>
            <div className='mt-1.5 flex flex-wrap items-center gap-2'>
              <StatusBadge
                label={getBillingAccountStatusLabel(account.status, t)}
                variant={getBillingAccountStatusVariant(account.status)}
                copyable={false}
              />
              {account.freeze_reason && (
                <span
                  className='text-destructive text-xs'
                  data-testid='maas-billing-freeze-reason'
                >
                  {account.freeze_reason}
                </span>
              )}
            </div>
          </div>
        </div>

        <Tabs
          value={activeBillingTab}
          onValueChange={(value) =>
            setActiveBillingTab(value as BillingTableTab)
          }
        >
          <TabsList>
            <TabsTrigger value='ledger'>{t('Ledger Entries')}</TabsTrigger>
            <TabsTrigger value='operations'>
              {t('Billing Operations')}
            </TabsTrigger>
          </TabsList>
          <TabsContent value='ledger' className='pt-2'>
            {renderLedgerTab()}
          </TabsContent>
          <TabsContent value='operations' className='pt-2'>
            {renderBillingOpsTab()}
          </TabsContent>
        </Tabs>
      </div>
    )
  }

  const renderStatementsContent = () => {
    if (statementsQuery.isLoading) {
      return <LoadingState message={t('Loading monthly statements...')} />
    }
    if (statementsQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load monthly statements')}
          onRetry={() => void statementsQuery.refetch()}
        />
      )
    }
    return (
      <div className='flex flex-col gap-3'>
        <StaticDataTable
          columns={statementColumns}
          data={statementsQuery.data?.items ?? []}
          getRowKey={(row) => row.public_id}
          emptyContent={
            <EmptyState
              className='min-h-[140px]'
              title={t('No monthly statements yet')}
              description={t(
                'Sealed monthly billing statements will appear here once generated.'
              )}
            />
          }
        />
        {showStatementsPagination && (
          <TablePaginationBar
            page={statementsPage}
            totalPages={statementsTotalPages}
            total={statementsTotal}
            locale={locale}
            testId='maas-statements-pagination'
            onPrevious={() =>
              setStatementsPage((prev) => Math.max(1, prev - 1))
            }
            onNext={() =>
              setStatementsPage((prev) =>
                Math.min(statementsTotalPages, prev + 1)
              )
            }
          />
        )}
      </div>
    )
  }

  const renderProjectOpsContent = () => {
    if (projectOpsQuery.isLoading) {
      return <LoadingState message={t('Loading project operations...')} />
    }
    if (projectOpsQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load project operations')}
          onRetry={() => void projectOpsQuery.refetch()}
        />
      )
    }
    return (
      <div className='flex flex-col gap-3'>
        <StaticDataTable
          columns={projectOpColumns}
          data={projectOpsQuery.data?.items ?? []}
          getRowKey={(row) => row.public_id}
          renderRow={(row, index) => (
            <TableRow
              key={row.public_id}
              tabIndex={0}
              className='hover:bg-muted/50 cursor-pointer'
              onClick={() => setSelectedOp({ kind: 'project', op: row })}
              onKeyDown={(event) => {
                if (event.key === 'Enter' || event.key === ' ') {
                  event.preventDefault()
                  setSelectedOp({ kind: 'project', op: row })
                }
              }}
            >
              {projectOpColumns.map((column) => (
                <TableCell
                  key={column.id}
                  className='max-w-full min-w-0 overflow-hidden'
                >
                  {column.cell?.(row, index)}
                </TableCell>
              ))}
            </TableRow>
          )}
          emptyContent={
            <EmptyState
              className='min-h-[140px]'
              title={t('No project operations yet')}
              description={t(
                'Model invocations executed under this project will appear here.'
              )}
            />
          }
        />
        {showProjectOpsPagination && (
          <TablePaginationBar
            page={projectOpsPage}
            totalPages={projectOpsTotalPages}
            total={projectOpsTotal}
            locale={locale}
            testId='maas-project-ops-pagination'
            onPrevious={() =>
              setProjectOpsPage((prev) => Math.max(1, prev - 1))
            }
            onNext={() =>
              setProjectOpsPage((prev) =>
                Math.min(projectOpsTotalPages, prev + 1)
              )
            }
          />
        )}
      </div>
    )
  }

  return (
    <div className='flex flex-col gap-6'>
      {/* Organization Billing & Ledger Card */}
      <TitledCard
        title={t('Organization Billing')}
        description={t(
          'Manage prepaid quota balance, low-balance alerts, ledger entries, and billing operations.'
        )}
        icon={<Wallet className='size-5' aria-hidden='true' />}
        action={
          <div className='flex flex-wrap items-center gap-2'>
            <div
              className='flex items-center gap-1.5 rounded-md border px-2 py-1 text-xs'
              data-testid='maas-billing-org-public-id'
            >
              <span className='text-muted-foreground'>
                {t('Organization Public ID')}:
              </span>
              <code className='text-foreground font-mono'>
                {props.organization.public_id}
              </code>
              <CopyButton
                value={props.organization.public_id}
                size='icon'
                className='size-6'
                iconClassName='size-3.5'
                aria-label={t('Copy organization ID')}
              />
            </div>
            {canTopUpViaStripe && (
              <Button
                type='button'
                size='sm'
                disabled={!isOrgActive}
                onClick={() => setStripeDialogOpen(true)}
              >
                <CreditCard className='mr-1.5 size-3.5' aria-hidden='true' />
                {t('Top Up via Stripe')}
              </Button>
            )}
            {canAccessOrgBilling && (
              <Button
                type='button'
                size='sm'
                variant='outline'
                disabled={!account}
                onClick={handleOpenThresholdDialog}
              >
                <SlidersHorizontal
                  className='mr-1.5 size-3.5'
                  aria-hidden='true'
                />
                {t('Low Balance Threshold')}
              </Button>
            )}
          </div>
        }
      >
        {renderOrgBillingContent()}
      </TitledCard>

      {/* Monthly Statements Card */}
      {canAccessOrgBilling && (
        <div data-testid='maas-monthly-statements-card'>
          <TitledCard
            title={t('Monthly Statements')}
            description={t(
              'Download immutable sealed monthly billing statements with SHA-256 verification.'
            )}
            icon={<FileText className='size-5' aria-hidden='true' />}
          >
            {renderStatementsContent()}
          </TitledCard>
        </div>
      )}

      {/* Project Operations Card */}
      {props.project && (
        <TitledCard
          title={t('Project Operations')}
          description={t(
            'Recent model requests, execution states, funding states, and latency metrics for this project.'
          )}
          icon={<Activity className='size-5' aria-hidden='true' />}
        >
          <div className='flex flex-col gap-4'>
            <div
              className='grid gap-3 sm:grid-cols-2'
              data-testid='maas-project-ops-filters'
            >
              <div className='flex flex-col gap-1.5'>
                <Label htmlFor='maas-project-ops-exec-filter'>
                  {t('Execution State')}
                </Label>
                <NativeSelect
                  id='maas-project-ops-exec-filter'
                  aria-label={t('Execution State')}
                  className='w-full'
                  value={projectOpsExecState}
                  onChange={(event) => {
                    setProjectOpsExecState(event.target.value)
                    setProjectOpsPage(1)
                  }}
                >
                  <NativeSelectOption value=''>
                    {t('All execution states')}
                  </NativeSelectOption>
                  {EXECUTION_STATE_OPTIONS.map((state) => (
                    <NativeSelectOption key={state} value={state}>
                      {getExecutionStateLabel(state, t)}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              </div>
              <div className='flex flex-col gap-1.5'>
                <Label htmlFor='maas-project-ops-funding-filter'>
                  {t('Funding State')}
                </Label>
                <NativeSelect
                  id='maas-project-ops-funding-filter'
                  aria-label={t('Funding State')}
                  className='w-full'
                  value={projectOpsFundingState}
                  onChange={(event) => {
                    setProjectOpsFundingState(event.target.value)
                    setProjectOpsPage(1)
                  }}
                >
                  <NativeSelectOption value=''>
                    {t('All funding states')}
                  </NativeSelectOption>
                  {FUNDING_STATE_OPTIONS.map((state) => (
                    <NativeSelectOption key={state} value={state}>
                      {getFundingStateLabel(state, t)}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              </div>
            </div>
            {renderProjectOpsContent()}
          </div>
        </TitledCard>
      )}

      {/* Operation Detail Dialog */}
      <Dialog
        open={selectedOp !== null}
        onOpenChange={(open) => {
          if (!open) setSelectedOp(null)
        }}
        title={t('Operation Details')}
        description={t(
          'Inspect execution, funding, delivery, and error details for this operation.'
        )}
        footer={
          <Button
            type='button'
            variant='outline'
            onClick={() => setSelectedOp(null)}
          >
            {t('Close')}
          </Button>
        }
      >
        {selectedOp?.kind === 'project' && (
          <div
            className='flex flex-col gap-4 text-sm'
            data-testid='maas-operation-detail-dialog'
          >
            {(selectedOp.op.error_code || selectedOp.op.error_message) && (
              <Alert variant='destructive' data-testid='maas-operation-error'>
                <AlertTriangle className='size-4' aria-hidden='true' />
                <AlertTitle>
                  {selectedOp.op.error_code || t('Error Message')}
                </AlertTitle>
                {selectedOp.op.error_message && (
                  <AlertDescription>
                    {selectedOp.op.error_message}
                  </AlertDescription>
                )}
              </Alert>
            )}

            <dl className='grid gap-3 sm:grid-cols-2'>
              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Operation ID')}
                </dt>
                <dd className='flex items-center justify-between gap-2'>
                  <code className='break-all font-mono text-xs'>
                    {selectedOp.op.public_id}
                  </code>
                  <CopyButton
                    value={selectedOp.op.public_id}
                    size='icon'
                    className='size-6'
                    iconClassName='size-3.5'
                    aria-label={t('Copy operation ID')}
                  />
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Root Request ID')}
                </dt>
                <dd className='flex items-center justify-between gap-2'>
                  <code className='break-all font-mono text-xs'>
                    {selectedOp.op.root_request_id || '-'}
                  </code>
                  {selectedOp.op.root_request_id && (
                    <CopyButton
                      value={selectedOp.op.root_request_id}
                      size='icon'
                      className='size-6'
                      iconClassName='size-3.5'
                      aria-label={t('Copy root request ID')}
                    />
                  )}
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Operation Type')}
                </dt>
                <dd className='text-xs font-medium'>
                  {getOperationTypeLabel(selectedOp.op.operation_type, t)}
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Scenario')}
                </dt>
                <dd className='font-mono text-xs'>
                  {selectedOp.op.scenario || '-'}
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Execution State')}
                </dt>
                <dd>
                  <StatusBadge
                    label={getExecutionStateLabel(
                      selectedOp.op.execution_state,
                      t
                    )}
                    variant={getOperationStateVariant(
                      selectedOp.op.execution_state
                    )}
                    copyable={false}
                  />
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Funding State')}
                </dt>
                <dd>
                  <StatusBadge
                    label={getFundingStateLabel(selectedOp.op.funding_state, t)}
                    variant={getOperationStateVariant(
                      selectedOp.op.funding_state
                    )}
                    copyable={false}
                  />
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Delivery State')}
                </dt>
                <dd>
                  <StatusBadge
                    label={getDeliveryStateLabel(
                      selectedOp.op.delivery_state,
                      t
                    )}
                    variant={getOperationStateVariant(
                      selectedOp.op.delivery_state
                    )}
                    copyable={false}
                  />
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>{t('Model')}</dt>
                <dd className='font-mono text-xs'>
                  {selectedOp.op.requested_model || '-'}
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Error Code')}
                </dt>
                <dd className='font-mono text-xs'>
                  {selectedOp.op.error_code || '-'}
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Error Message')}
                </dt>
                <dd className='break-words text-xs'>
                  {selectedOp.op.error_message || '-'}
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Max Charge Quota')}
                </dt>
                <dd className='font-mono text-xs'>
                  {formatNumber(selectedOp.op.max_charge_quota, locale)}
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Settled Quota')}
                </dt>
                <dd className='font-mono text-xs'>
                  {selectedOp.op.settled_quota !== undefined
                    ? formatNumber(selectedOp.op.settled_quota, locale)
                    : '-'}
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Uncovered Quota')}
                </dt>
                <dd className='font-mono text-xs'>
                  {selectedOp.op.uncovered_quota !== undefined
                    ? formatNumber(selectedOp.op.uncovered_quota, locale)
                    : '-'}
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Created')}
                </dt>
                <dd className='text-muted-foreground text-xs'>
                  {formatTimestampToDate(selectedOp.op.created_at)}
                </dd>
              </div>
            </dl>
          </div>
        )}

        {selectedOp?.kind === 'billing' && (
          <div
            className='flex flex-col gap-4 text-sm'
            data-testid='maas-operation-detail-dialog'
          >
            {selectedOp.op.error_message && (
              <Alert variant='destructive' data-testid='maas-operation-error'>
                <AlertTriangle className='size-4' aria-hidden='true' />
                <AlertTitle>{t('Error Message')}</AlertTitle>
                <AlertDescription>
                  {selectedOp.op.error_message}
                </AlertDescription>
              </Alert>
            )}

            <dl className='grid gap-3 sm:grid-cols-2'>
              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Operation ID')}
                </dt>
                <dd className='flex items-center justify-between gap-2'>
                  <code className='break-all font-mono text-xs'>
                    {selectedOp.op.public_id}
                  </code>
                  <CopyButton
                    value={selectedOp.op.public_id}
                    size='icon'
                    className='size-6'
                    iconClassName='size-3.5'
                    aria-label={t('Copy operation ID')}
                  />
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Business Key')}
                </dt>
                <dd className='flex items-center justify-between gap-2'>
                  <code className='break-all font-mono text-xs'>
                    {selectedOp.op.business_key || '-'}
                  </code>
                  {selectedOp.op.business_key && (
                    <CopyButton
                      value={selectedOp.op.business_key}
                      size='icon'
                      className='size-6'
                      iconClassName='size-3.5'
                      aria-label={t('Copy business key')}
                    />
                  )}
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Operation Type')}
                </dt>
                <dd className='text-xs font-medium'>
                  {getBillingOpTypeLabel(selectedOp.op.type, t)}
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>{t('State')}</dt>
                <dd>
                  <StatusBadge
                    label={getBillingOpStateLabel(selectedOp.op.state, t)}
                    variant={getOperationStateVariant(selectedOp.op.state)}
                    copyable={false}
                  />
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Requested Quota')}
                </dt>
                <dd className='font-mono text-xs'>
                  {formatNumber(selectedOp.op.requested_quota, locale)}
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Settled Quota')}
                </dt>
                <dd className='font-mono text-xs'>
                  {formatNumber(selectedOp.op.applied_quota, locale)}
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Uncovered Quota')}
                </dt>
                <dd className='font-mono text-xs'>
                  {formatNumber(selectedOp.op.uncovered_quota, locale)}
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Charge Reference')}
                </dt>
                <dd className='font-mono text-xs'>
                  {selectedOp.op.charge_ref || '-'}
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5 sm:col-span-2'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Error Message')}
                </dt>
                <dd className='break-words text-xs'>
                  {selectedOp.op.error_message || '-'}
                </dd>
              </div>

              <div className='flex flex-col gap-1 rounded-md border p-2.5'>
                <dt className='text-muted-foreground text-xs'>
                  {t('Created')}
                </dt>
                <dd className='text-muted-foreground text-xs'>
                  {formatTimestampToDate(selectedOp.op.created_at)}
                </dd>
              </div>
            </dl>
          </div>
        )}
      </Dialog>

      {/* Low Balance Threshold Dialog */}
      <Dialog
        open={thresholdDialogOpen}
        onOpenChange={setThresholdDialogOpen}
        title={t('Low Balance Threshold')}
        description={t(
          'Set the quota threshold below which a low balance warning is displayed.'
        )}
      >
        <form className='flex flex-col gap-4' onSubmit={handleThresholdSubmit}>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-threshold-quota'>
              {t('Low Balance Threshold (Quota)')}
            </Label>
            <Input
              id='maas-threshold-quota'
              type='number'
              min={0}
              step={1}
              value={thresholdQuotaInput}
              onChange={(event) => setThresholdQuotaInput(event.target.value)}
              required
            />
          </div>
          <div className='flex justify-end gap-2 pt-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => setThresholdDialogOpen(false)}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              disabled={updateThresholdMutation.isPending || !isThresholdValid}
            >
              {t('Save Threshold')}
            </Button>
          </div>
        </form>
      </Dialog>

      {/* Self-Serve Stripe Checkout Dialog */}
      <Dialog
        open={stripeDialogOpen}
        onOpenChange={(open) => {
          setStripeDialogOpen(open)
          if (!open) {
            setStripeFallbackUrl(null)
          }
        }}
        title={t('Top Up via Stripe')}
        description={t(
          'Add prepaid balance to this organization using Stripe Checkout.'
        )}
      >
        <form
          className='flex flex-col gap-4'
          data-testid='maas-stripe-checkout-form'
          onSubmit={handleStripeCheckoutSubmit}
        >
          <div className='flex flex-col gap-2'>
            <Label>{t('Preset Amounts')}</Label>
            <div className='flex flex-wrap gap-2'>
              {STRIPE_PRESET_AMOUNTS_USD.map((preset) => (
                <Button
                  key={preset}
                  type='button'
                  size='sm'
                  variant={parsedStripeAmount === preset ? 'default' : 'outline'}
                  onClick={() => setStripeAmountInput(String(preset))}
                >
                  ${preset}
                </Button>
              ))}
            </div>
          </div>

          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-stripe-amount-usd'>{t('Amount (USD)')}</Label>
            <Input
              id='maas-stripe-amount-usd'
              type='number'
              min={1}
              step='any'
              value={stripeAmountInput}
              onChange={(event) => setStripeAmountInput(event.target.value)}
              required
            />
          </div>

          {stripeFallbackUrl && (
            <Alert data-testid='maas-stripe-popup-fallback'>
              <AlertTriangle className='size-4' aria-hidden='true' />
              <AlertTitle>{t('Popup blocked by browser')}</AlertTitle>
              <AlertDescription className='flex flex-col gap-2'>
                <span>
                  {t(
                    'Your browser blocked the Stripe Checkout window. Click the link below to continue.'
                  )}
                </span>
                <a
                  href={stripeFallbackUrl}
                  target='_blank'
                  rel='noopener noreferrer'
                  className='text-primary font-medium underline underline-offset-4'
                >
                  {t('Open Stripe Checkout')}
                </a>
              </AlertDescription>
            </Alert>
          )}

          <div className='flex justify-end gap-2 pt-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => {
                setStripeDialogOpen(false)
                setStripeFallbackUrl(null)
              }}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              disabled={
                stripeCheckoutMutation.isPending ||
                !isStripeAmountValid ||
                !isOrgActive
              }
            >
              {t('Proceed to Checkout')}
            </Button>
          </div>
        </form>
      </Dialog>
    </div>
  )
}
