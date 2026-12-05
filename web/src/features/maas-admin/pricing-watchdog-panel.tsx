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
  ArrowRightLeft,
  CheckCircle2,
  DollarSign,
  Eye,
  FileCheck2,
  FileSpreadsheet,
  Lock,
  Plus,
  RefreshCw,
  Rocket,
  RotateCcw,
  ShieldAlert,
  Upload,
} from 'lucide-react'
import * as React from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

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
import {
  SecureVerificationDialog,
  useSecureVerification,
} from '@/features/auth/secure-verification'
import { maasBillingQueryKeys } from '@/features/maas-tenant/billing-api'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import { TablePagination } from './edit-dialogs'
import { isVersionConflictError, MAAS_ADMIN_PAGE_SIZE } from './helpers'
import {
  approveAdminVendorItem,
  checkAdminAntiInversion,
  createAdminOrgDeposit,
  createAdminPriceRevision,
  getAdminMarginSummary,
  getAdminVendorBatch,
  importAdminVendorBatch,
  listAdminOrganizations,
  listAdminPriceRevisions,
  listAdminStuckPayments,
  listAdminVendorBatches,
  maasAdminP2QueryKeys,
  migrateAdminLegacyBalance,
  publishAdminPriceRevision,
  reconcileAdminOutcomeUnknownOperation,
  replayAdminOutboxEvent,
  runAdminReconciliationWatchdog,
  sealAdminOrgStatement,
  type AdminPaymentEvent,
  type AdminPriceRevision,
  type AdminVendorReconciliationBatch,
  type AdminVendorReconciliationItem,
  type AntiInversionReport,
  type CreateAdminPriceRevisionPayload,
  type ImportAdminVendorBatchPayload,
  type LegacyFundingSource,
  type OutcomeUnknownReconcileDecision,
  type PriceRevisionKind,
  type PriceRevisionTargetType,
  type ReconciliationResult,
  type VendorApprovalDecision,
} from './p2-api'

export type RequestPricePublishProofFn = (context: {
  price_revision_id: string
}) => Promise<string | null>

export type RequestOrgDepositProofFn = (context: {
  organization_id: string
  amount_quota: number
}) => Promise<string | null>

export type PricingWatchdogSection = 'all' | 'pricing' | 'operations'

export interface MaaSAdminPricingWatchdogPanelProps {
  section?: PricingWatchdogSection
  canRead?: boolean
  canWrite?: boolean
  canPublish?: boolean
  requestPricePublishProof?: RequestPricePublishProofFn
  requestOrgDepositProof?: RequestOrgDepositProofFn
}

type KindFilter = 'all' | PriceRevisionKind

const STUCK_PAYMENT_THRESHOLD_SECONDS = 300

function getPriceStatusVariant(
  status: string
): 'success' | 'warning' | 'neutral' {
  if (status === 'published') return 'success'
  if (status === 'draft') return 'warning'
  return 'neutral'
}

function getPaymentStateVariant(
  state: string
): 'success' | 'warning' | 'danger' | 'neutral' {
  if (state === 'applied') return 'success'
  if (state === 'received') return 'warning'
  if (state === 'failed' || state === 'reconciliation_required') return 'danger'
  return 'neutral'
}

function getVendorStatusVariant(
  status: string
): 'success' | 'warning' | 'danger' | 'neutral' {
  if (
    status === 'reconciled' ||
    status === 'matched' ||
    status === 'approved' ||
    status === 'closed'
  ) {
    return 'success'
  }
  if (status === 'pending' || status === 'imported' || status === 'pending_review') {
    return 'warning'
  }
  if (
    status === 'discrepancy' ||
    status === 'variance' ||
    status === 'unmatched' ||
    status === 'rejected'
  ) {
    return 'danger'
  }
  return 'neutral'
}

const DEFAULT_VENDOR_BATCH_JSON = JSON.stringify(
  {
    vendor_account: 'openai-prod',
    period_key: '2026-04',
    import_batch_key: 'batch_2026_04_001',
    currency: 'USD',
    items: [
      {
        line_key: 'line_001',
        match_mode: 'attempt',
        provider_request_id: 'req_001',
        model_name: 'gpt-4o',
        vendor_amount_str: '1.25',
        vendor_cost_quota: 625000,
      },
    ],
  },
  null,
  2
)

export function MaaSAdminPricingWatchdogPanel(
  props: MaaSAdminPricingWatchdogPanelProps
) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const verification = useSecureVerification()

  const section = props.section ?? 'all'
  const showPricing = section === 'all' || section === 'pricing'
  const showOperations = section === 'all' || section === 'operations'

  const canRead = props.canRead ?? false
  const canWrite = props.canWrite ?? false
  const canPublish = props.canPublish ?? false

  // Price revisions state
  const [kindFilter, setKindFilter] = React.useState<KindFilter>('all')
  const [pricePage, setPricePage] = React.useState(1)

  // Create price revision dialog state
  const [createDialogOpen, setCreateDialogOpen] = React.useState(false)
  const [newKind, setNewKind] = React.useState<PriceRevisionKind>('sale')
  const [newTargetType, setNewTargetType] =
    React.useState<PriceRevisionTargetType>('model_revision')
  const [newTargetId, setNewTargetId] = React.useState('')
  const [newRevision, setNewRevision] = React.useState('')
  const [newExpression, setNewExpression] = React.useState('')
  const [newMinChargeQuota, setNewMinChargeQuota] = React.useState('')
  const [newMaxCostPerOp, setNewMaxCostPerOp] = React.useState('')
  const [newSource, setNewSource] = React.useState('manual')

  // Anti-inversion dialog state
  const [antiInversionDialogOpen, setAntiInversionDialogOpen] =
    React.useState(false)
  const [saleRevPublicId, setSaleRevPublicId] = React.useState('')
  const [costRevPublicId, setCostRevPublicId] = React.useState('')
  const [checkSubsidyApproved, setCheckSubsidyApproved] = React.useState(false)
  const [antiInversionReport, setAntiInversionReport] =
    React.useState<AntiInversionReport | null>(null)

  // Watchdogs state
  const [reconciliationResults, setReconciliationResults] = React.useState<
    ReconciliationResult[] | null
  >(null)
  const [outboxEventIdText, setOutboxEventIdText] = React.useState('')

  // Admin Org Deposit dialog state
  const [orgDepositDialogOpen, setOrgDepositDialogOpen] = React.useState(false)
  const [depositOrgPublicId, setDepositOrgPublicId] = React.useState('')
  const [depositBusinessKey, setDepositBusinessKey] = React.useState('')
  const [depositAmountQuota, setDepositAmountQuota] = React.useState('')
  const [depositChargeRef, setDepositChargeRef] = React.useState('')

  // Reconcile Outcome-Unknown Operation dialog state
  const [reconcileOpDialogOpen, setReconcileOpDialogOpen] =
    React.useState(false)
  const [reconcileOpPublicId, setReconcileOpPublicId] = React.useState('')
  const [reconcileDecision, setReconcileDecision] =
    React.useState<OutcomeUnknownReconcileDecision>('confirm_failed_release')
  const [reconcileEvidenceNote, setReconcileEvidenceNote] = React.useState('')
  const [reconcileActualDuration, setReconcileActualDuration] =
    React.useState('')

  // Seal Monthly Statement dialog state
  const [sealStatementDialogOpen, setSealStatementDialogOpen] =
    React.useState(false)
  const [sealOrgPublicId, setSealOrgPublicId] = React.useState('')
  const [sealPeriodKey, setSealPeriodKey] = React.useState('')
  const [sealTimezone, setSealTimezone] = React.useState('UTC')

  // Vendor Procurement Reconciliation state
  const [vendorBatchPage, setVendorBatchPage] = React.useState(1)
  const [importBatchDialogOpen, setImportBatchDialogOpen] =
    React.useState(false)
  const [importBatchJson, setImportBatchJson] = React.useState('')
  const [importBatchError, setImportBatchError] = React.useState<string | null>(
    null
  )
  const [inspectBatchPublicId, setInspectBatchPublicId] = React.useState<
    string | null
  >(null)
  const [inspectItemsPage, setInspectItemsPage] = React.useState(1)
  const [vendorApprovalNote, setVendorApprovalNote] = React.useState('')

  // Migrate Legacy Balance dialog state
  const [migrateBalanceDialogOpen, setMigrateBalanceDialogOpen] =
    React.useState(false)
  const [migrateOrgPublicId, setMigrateOrgPublicId] = React.useState('')
  const [migrateLegacyUserId, setMigrateLegacyUserId] = React.useState('')
  const [migrateAmountQuota, setMigrateAmountQuota] = React.useState('')
  const [migrateFundingSource, setMigrateFundingSource] =
    React.useState<LegacyFundingSource>('legacy_paid')
  const [migrateResponsibleParty, setMigrateResponsibleParty] =
    React.useState('')
  const [migrateReferenceNote, setMigrateReferenceNote] = React.useState('')

  const priceListParams = React.useMemo(
    () => ({
      page: pricePage,
      size: MAAS_ADMIN_PAGE_SIZE,
      ...(kindFilter !== 'all' ? { kind: kindFilter } : {}),
    }),
    [kindFilter, pricePage]
  )

  const priceRevisionsQuery = useQuery({
    queryKey: maasAdminP2QueryKeys.priceRevisions(priceListParams),
    queryFn: ({ signal }) => listAdminPriceRevisions(priceListParams, signal),
    enabled: canRead && showPricing,
  })

  const marginSummaryQuery = useQuery({
    queryKey: maasAdminP2QueryKeys.marginSummary(),
    queryFn: ({ signal }) => getAdminMarginSummary(undefined, signal),
    enabled: canRead && showOperations,
  })

  const stuckPaymentsQuery = useQuery({
    queryKey: maasAdminP2QueryKeys.stuckPayments({
      older_than_seconds: STUCK_PAYMENT_THRESHOLD_SECONDS,
    }),
    queryFn: ({ signal }) =>
      listAdminStuckPayments(
        { older_than_seconds: STUCK_PAYMENT_THRESHOLD_SECONDS },
        signal
      ),
    enabled: canRead && showOperations,
  })

  const organizationsQuery = useQuery({
    queryKey: maasAdminP2QueryKeys.organizations({ page: 1, size: 100 }),
    queryFn: ({ signal }) =>
      listAdminOrganizations({ page: 1, size: 100 }, signal),
    enabled:
      canRead &&
      showOperations &&
      (orgDepositDialogOpen ||
        sealStatementDialogOpen ||
        migrateBalanceDialogOpen),
  })

  const vendorBatchesParams = React.useMemo(
    () => ({
      page: vendorBatchPage,
      size: MAAS_ADMIN_PAGE_SIZE,
    }),
    [vendorBatchPage]
  )

  const vendorBatchesQuery = useQuery({
    queryKey: maasAdminP2QueryKeys.vendorBatches(vendorBatchesParams),
    queryFn: ({ signal }) =>
      listAdminVendorBatches(vendorBatchesParams, signal),
    enabled: canRead && showOperations,
  })

  const vendorBatchDetailParams = React.useMemo(
    () => ({
      page: inspectItemsPage,
      size: MAAS_ADMIN_PAGE_SIZE,
    }),
    [inspectItemsPage]
  )

  const vendorBatchDetailQuery = useQuery({
    queryKey: maasAdminP2QueryKeys.vendorBatchDetail(
      inspectBatchPublicId ?? '',
      vendorBatchDetailParams
    ),
    queryFn: ({ signal }) =>
      getAdminVendorBatch(
        inspectBatchPublicId ?? '',
        vendorBatchDetailParams,
        signal
      ),
    enabled: canRead && showOperations && Boolean(inspectBatchPublicId),
  })

  const organizationOptions = React.useMemo(
    () => organizationsQuery.data?.items ?? [],
    [organizationsQuery.data?.items]
  )

  const publishedSaleRevisionsQuery = useQuery({
    queryKey: maasAdminP2QueryKeys.priceRevisions({
      kind: 'sale',
      target_type: 'model_revision',
      status: 'published',
      page: 1,
      size: 100,
    }),
    queryFn: ({ signal }) =>
      listAdminPriceRevisions(
        {
          kind: 'sale',
          target_type: 'model_revision',
          status: 'published',
          page: 1,
          size: 100,
        },
        signal
      ),
    enabled: canRead && showPricing,
  })

  const publishedCostRevisionsQuery = useQuery({
    queryKey: maasAdminP2QueryKeys.priceRevisions({
      kind: 'cost',
      target_type: 'endpoint_binding',
      status: 'published',
      page: 1,
      size: 100,
    }),
    queryFn: ({ signal }) =>
      listAdminPriceRevisions(
        {
          kind: 'cost',
          target_type: 'endpoint_binding',
          status: 'published',
          page: 1,
          size: 100,
        },
        signal
      ),
    enabled: canRead && showPricing,
  })

  const priceRevisions = React.useMemo(
    () => priceRevisionsQuery.data?.items ?? [],
    [priceRevisionsQuery.data?.items]
  )

  const saleRevisionOptions = React.useMemo(
    () =>
      (publishedSaleRevisionsQuery.data?.items ?? []).filter(
        (r) => r.kind === 'sale' && r.target_type === 'model_revision'
      ),
    [publishedSaleRevisionsQuery.data?.items]
  )

  const costRevisionOptions = React.useMemo(
    () =>
      (publishedCostRevisionsQuery.data?.items ?? []).filter(
        (r) => r.kind === 'cost' && r.target_type === 'endpoint_binding'
      ),
    [publishedCostRevisionsQuery.data?.items]
  )

  const createPriceRevisionMutation = useMutation({
    retry: false,
    mutationFn: (payload: CreateAdminPriceRevisionPayload) =>
      createAdminPriceRevision(payload),
    onSuccess: () => {
      setCreateDialogOpen(false)
      setNewKind('sale')
      setNewTargetType('model_revision')
      setNewTargetId('')
      setNewRevision('')
      setNewExpression('')
      setNewMinChargeQuota('')
      setNewMaxCostPerOp('')
      setNewSource('manual')
      toast.success(t('Price revision created'))
      void queryClient.invalidateQueries({
        queryKey: ['maas', 'admin', 'price-revisions'],
      })
    },
    onError: (error) => {
      handleServerError(error, t('Failed to create price revision'))
    },
  })

  const publishPriceRevisionMutation = useMutation({
    retry: false,
    mutationFn: async (rev: AdminPriceRevision) => {
      let proofToken: string | null = null
      if (props.requestPricePublishProof) {
        proofToken = await props.requestPricePublishProof({
          price_revision_id: rev.public_id,
        })
      } else {
        const proof = await verification.requestVerification({
          scope: 'maas.billing.price.publish',
          context: { price_revision_id: rev.public_id },
          title: t('Verify price revision publication'),
          description: t(
            'Confirm your identity before publishing this price revision.'
          ),
        })
        proofToken = proof?.proof_token ?? null
      }
      if (!proofToken) {
        return null
      }
      return publishAdminPriceRevision(
        rev.public_id,
        { expected_version: rev.version },
        proofToken
      )
    },
    onSuccess: (published) => {
      if (!published) return
      toast.success(t('Price revision published'))
      void queryClient.invalidateQueries({
        queryKey: ['maas', 'admin', 'price-revisions'],
      })
    },
    onError: (error) => {
      if (isVersionConflictError(error)) {
        void queryClient.invalidateQueries({
          queryKey: ['maas', 'admin', 'price-revisions'],
        })
        toast.error(
          t(
            'Resource was modified by another request. Data has been refreshed; please retry.'
          )
        )
        return
      }
      handleServerError(error, t('Failed to publish price revision'))
    },
  })

  const antiInversionMutation = useMutation({
    retry: false,
    mutationFn: (input: {
      sale_price_revision_id: string
      cost_price_revision_id: string
      subsidy_approved?: boolean
    }) => checkAdminAntiInversion(input),
    onSuccess: (report) => {
      setAntiInversionReport(report)
    },
    onError: (error) => {
      handleServerError(error, t('Failed to run anti-inversion check'))
    },
  })

  const reconcileMutation = useMutation({
    retry: false,
    mutationFn: () => runAdminReconciliationWatchdog(),
    onSuccess: (res) => {
      const results = res.results ?? []
      setReconciliationResults(results)
      const driftedCount = results.filter((r) => r.drifted).length
      if (driftedCount > 0) {
        toast.warning(
          t('Reconciliation completed with {{count}} drifted accounts', {
            count: formatNumber(driftedCount, locale),
          })
        )
      } else {
        toast.success(t('Ledger reconciliation completed with no drift'))
      }
    },
    onError: (error) => {
      handleServerError(error, t('Failed to run ledger reconciliation'))
    },
  })

  const replayOutboxMutation = useMutation({
    retry: false,
    mutationFn: (eventId: number) => replayAdminOutboxEvent(eventId),
    onSuccess: (evt) => {
      setOutboxEventIdText('')
      toast.success(
        t('Outbox event #{{id}} re-queued ({{state}})', {
          id: formatNumber(evt.id, locale),
          state: evt.state,
        })
      )
    },
    onError: (error) => {
      handleServerError(error, t('Failed to replay outbox event'))
    },
  })

  const createOrgDepositMutation = useMutation({
    retry: false,
    mutationFn: async (input: {
      orgPublicId: string
      business_key: string
      amount_quota: number
      charge_ref?: string
    }) => {
      let proofToken: string | null = null
      if (props.requestOrgDepositProof) {
        proofToken = await props.requestOrgDepositProof({
          organization_id: input.orgPublicId,
          amount_quota: input.amount_quota,
        })
      } else {
        const proof = await verification.requestVerification({
          scope: 'maas.billing.deposit',
          context: {
            organization_id: input.orgPublicId,
            amount_quota: input.amount_quota,
          },
          title: t('Verify organization deposit'),
          description: t(
            'Confirm your identity before crediting quota to this organization.'
          ),
        })
        proofToken = proof?.proof_token ?? null
      }
      if (!proofToken) {
        return null
      }
      return createAdminOrgDeposit(
        input.orgPublicId,
        {
          business_key: input.business_key,
          amount_quota: input.amount_quota,
          ...(input.charge_ref ? { charge_ref: input.charge_ref } : {}),
        },
        proofToken
      )
    },
    onSuccess: (op, input) => {
      if (!op) return
      setOrgDepositDialogOpen(false)
      setDepositOrgPublicId('')
      setDepositBusinessKey('')
      setDepositAmountQuota('')
      setDepositChargeRef('')
      toast.success(t('Organization deposit recorded'))
      void queryClient.invalidateQueries({
        queryKey: maasBillingQueryKeys.orgBillingRoot(input.orgPublicId),
      })
    },
    onError: (error) => {
      handleServerError(error, t('Failed to record organization deposit'))
    },
  })

  const handleOpenOrgDepositDialog = () => {
    setDepositOrgPublicId('')
    setDepositBusinessKey(`dep_${Date.now()}`)
    setDepositAmountQuota('')
    setDepositChargeRef('')
    setOrgDepositDialogOpen(true)
  }

  const reconcileOutcomeUnknownMutation = useMutation({
    retry: false,
    mutationFn: async (input: {
      operationPublicId: string
      decision: OutcomeUnknownReconcileDecision
      evidence_note: string
      actual_duration_seconds?: number
    }) => {
      const proof = await verification.requestVerification({
        scope: 'maas.billing.operation.reconcile',
        context: {
          operation_id: input.operationPublicId,
          decision: input.decision,
        },
        title: t('Verify outcome-unknown reconciliation'),
        description: t(
          'Confirm your identity before manually reconciling this outcome-unknown operation.'
        ),
      })
      const proofToken = proof?.proof_token ?? null
      if (!proofToken) {
        return null
      }
      return reconcileAdminOutcomeUnknownOperation(
        input.operationPublicId,
        {
          decision: input.decision,
          evidence_note: input.evidence_note,
          ...(input.actual_duration_seconds !== undefined
            ? { actual_duration_seconds: input.actual_duration_seconds }
            : {}),
        },
        proofToken
      )
    },
    onSuccess: (job) => {
      if (!job) return
      setReconcileOpDialogOpen(false)
      setReconcileOpPublicId('')
      setReconcileDecision('confirm_failed_release')
      setReconcileEvidenceNote('')
      setReconcileActualDuration('')
      toast.success(
        t('Operation {{id}} reconciled ({{state}})', {
          id: job.id,
          state: job.execution_state,
        })
      )
    },
    onError: (error) => {
      handleServerError(error, t('Failed to reconcile outcome-unknown operation'))
    },
  })

  const handleOpenReconcileOpDialog = () => {
    setReconcileOpPublicId('')
    setReconcileDecision('confirm_failed_release')
    setReconcileEvidenceNote('')
    setReconcileActualDuration('')
    setReconcileOpDialogOpen(true)
  }

  const sealStatementMutation = useMutation({
    retry: false,
    mutationFn: (input: {
      orgPublicId: string
      period_key: string
      business_timezone: string
    }) =>
      sealAdminOrgStatement(input.orgPublicId, {
        period_key: input.period_key,
        business_timezone: input.business_timezone,
      }),
    onSuccess: (stmt, input) => {
      setSealStatementDialogOpen(false)
      setSealOrgPublicId('')
      setSealPeriodKey('')
      setSealTimezone('UTC')
      toast.success(
        t('Monthly statement {{id}} sealed for {{period}}', {
          id: stmt.public_id,
          period: stmt.period_key,
        })
      )
      void queryClient.invalidateQueries({
        queryKey: maasBillingQueryKeys.orgBillingRoot(input.orgPublicId),
      })
    },
    onError: (error) => {
      handleServerError(error, t('Failed to seal monthly statement'))
    },
  })

  const handleOpenSealStatementDialog = () => {
    setSealOrgPublicId('')
    setSealPeriodKey('')
    setSealTimezone('UTC')
    setSealStatementDialogOpen(true)
  }

  const importVendorBatchMutation = useMutation({
    retry: false,
    mutationFn: (payload: ImportAdminVendorBatchPayload) =>
      importAdminVendorBatch(payload),
    onSuccess: (batch) => {
      setImportBatchDialogOpen(false)
      setImportBatchJson('')
      setImportBatchError(null)
      toast.success(
        t('Vendor batch {{id}} imported ({{count}} items)', {
          id: batch.public_id,
          count: formatNumber(batch.total_items, locale),
        })
      )
      void queryClient.invalidateQueries({
        queryKey: ['maas', 'admin', 'vendor-reconciliation'],
      })
    },
    onError: (error) => {
      handleServerError(error, t('Failed to import vendor batch'))
    },
  })

  const handleOpenImportBatchDialog = () => {
    setImportBatchJson(DEFAULT_VENDOR_BATCH_JSON)
    setImportBatchError(null)
    setImportBatchDialogOpen(true)
  }

  const approveVendorItemMutation = useMutation({
    retry: false,
    mutationFn: async (input: {
      item: AdminVendorReconciliationItem
      decision: VendorApprovalDecision
      evidence_note?: string
    }) => {
      const proof = await verification.requestVerification({
        scope: 'maas.billing.vendor.approve',
        context: {
          item_id: input.item.public_id,
          decision: input.decision,
        },
        title: t('Verify vendor reconciliation decision'),
        description: t(
          'Confirm your identity before applying this vendor reconciliation adjustment decision.'
        ),
      })
      const proofToken = proof?.proof_token ?? null
      if (!proofToken) {
        return null
      }
      return approveAdminVendorItem(
        input.item.public_id,
        {
          decision: input.decision,
          expected_version: input.item.version,
          ...(input.evidence_note ? { evidence_note: input.evidence_note } : {}),
        },
        proofToken
      )
    },
    onSuccess: (updated) => {
      if (!updated) return
      setVendorApprovalNote('')
      toast.success(
        t('Vendor item {{id}} updated ({{status}})', {
          id: updated.public_id,
          status: updated.approval_status,
        })
      )
      void queryClient.invalidateQueries({
        queryKey: ['maas', 'admin', 'vendor-reconciliation'],
      })
    },
    onError: (error) => {
      if (isVersionConflictError(error)) {
        void queryClient.invalidateQueries({
          queryKey: ['maas', 'admin', 'vendor-reconciliation'],
        })
        toast.error(
          t(
            'Resource was modified by another request. Data has been refreshed; please retry.'
          )
        )
        return
      }
      handleServerError(error, t('Failed to update vendor item approval'))
    },
  })

  const migrateLegacyBalanceMutation = useMutation({
    retry: false,
    mutationFn: async (input: {
      orgPublicId: string
      legacy_user_id: number
      amount_quota: number
      funding_source: LegacyFundingSource
      responsible_party: string
      reference_note?: string
    }) => {
      const proof = await verification.requestVerification({
        scope: 'maas.billing.migrate',
        context: {
          organization_id: input.orgPublicId,
          amount_quota: input.amount_quota,
        },
        title: t('Verify legacy balance migration'),
        description: t(
          'Confirm your identity before migrating legacy user balance into this organization.'
        ),
      })
      const proofToken = proof?.proof_token ?? null
      if (!proofToken) {
        return null
      }
      return migrateAdminLegacyBalance(
        input.orgPublicId,
        {
          legacy_user_id: input.legacy_user_id,
          amount_quota: input.amount_quota,
          funding_source: input.funding_source,
          responsible_party: input.responsible_party,
          ...(input.reference_note
            ? { reference_note: input.reference_note }
            : {}),
        },
        proofToken
      )
    },
    onSuccess: (res, input) => {
      if (!res) return
      setMigrateBalanceDialogOpen(false)
      setMigrateOrgPublicId('')
      setMigrateLegacyUserId('')
      setMigrateAmountQuota('')
      setMigrateFundingSource('legacy_paid')
      setMigrateResponsibleParty('')
      setMigrateReferenceNote('')
      toast.success(
        t('Legacy balance migrated ({{opId}})', {
          opId: res.billing_op_public_id,
        })
      )
      void queryClient.invalidateQueries({
        queryKey: maasBillingQueryKeys.orgBillingRoot(input.orgPublicId),
      })
    },
    onError: (error) => {
      handleServerError(error, t('Failed to migrate legacy balance'))
    },
  })

  const handleOpenMigrateBalanceDialog = () => {
    setMigrateOrgPublicId('')
    setMigrateLegacyUserId('')
    setMigrateAmountQuota('')
    setMigrateFundingSource('legacy_paid')
    setMigrateResponsibleParty('')
    setMigrateReferenceNote('')
    setMigrateBalanceDialogOpen(true)
  }

  const handleCloseAntiInversionDialog = () => {
    setAntiInversionDialogOpen(false)
    setSaleRevPublicId('')
    setCostRevPublicId('')
    setCheckSubsidyApproved(false)
    setAntiInversionReport(null)
  }

  const handleOpenAntiInversionDialog = () => {
    setAntiInversionReport(null)
    setSaleRevPublicId(saleRevisionOptions[0]?.public_id ?? '')
    setCostRevPublicId(costRevisionOptions[0]?.public_id ?? '')
    setCheckSubsidyApproved(false)
    setAntiInversionDialogOpen(true)
  }

  const priceRevisionColumns = React.useMemo<
    StaticDataTableColumn<AdminPriceRevision>[]
  >(
    () => [
      {
        id: 'public_id',
        header: t('Public ID'),
        cell: (row) => (
          <div className='flex items-center gap-1.5 font-mono text-xs'>
            <span className='text-muted-foreground'>#{row.id}</span>
            <span>{row.public_id}</span>
          </div>
        ),
      },
      {
        id: 'kind',
        header: t('Kind'),
        cell: (row) => (
          <Badge variant={row.kind === 'sale' ? 'default' : 'secondary'}>
            {row.kind === 'sale' ? t('Sale') : t('Cost')}
          </Badge>
        ),
      },
      {
        id: 'target',
        header: t('Target'),
        cell: (row) => (
          <span className='font-mono text-xs'>
            {row.target_type} #{formatNumber(row.target_id, locale)}
          </span>
        ),
      },
      {
        id: 'revision',
        header: t('Revision'),
        cell: (row) => (
          <span className='font-mono text-sm font-medium'>{row.revision}</span>
        ),
      },
      {
        id: 'expression',
        header: t('Expression'),
        cell: (row) => (
          <span
            className='block max-w-[220px] truncate font-mono text-xs'
            title={row.expression}
          >
            {row.expression}
          </span>
        ),
      },
      {
        id: 'status',
        header: t('Status'),
        cell: (row) => {
          let label = row.status as string
          if (row.status === 'draft') label = t('Draft')
          else if (row.status === 'published') label = t('Published')
          else if (row.status === 'deprecated') label = t('Deprecated')
          return (
            <StatusBadge
              label={label}
              variant={getPriceStatusVariant(row.status)}
              copyable={false}
            />
          )
        },
      },
      {
        id: 'version',
        header: t('Version'),
        cell: (row) => (
          <span className='text-muted-foreground text-xs'>
            v{formatNumber(row.version, locale)}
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
            disabled={
              !canPublish ||
              row.status !== 'draft' ||
              publishPriceRevisionMutation.isPending
            }
            onClick={() => publishPriceRevisionMutation.mutate(row)}
          >
            <Rocket className='mr-1 size-3.5' aria-hidden='true' />
            {t('Publish')}
          </Button>
        ),
      },
    ],
    [canPublish, locale, publishPriceRevisionMutation, t]
  )

  const stuckPaymentColumns = React.useMemo<
    StaticDataTableColumn<AdminPaymentEvent>[]
  >(
    () => [
      {
        id: 'provider',
        header: t('Provider'),
        cell: (row) => <Badge variant='outline'>{row.provider}</Badge>,
      },
      {
        id: 'provider_order_id',
        header: t('Provider Order ID'),
        cell: (row) => (
          <span className='font-mono text-xs'>{row.provider_order_id}</span>
        ),
      },
      {
        id: 'amount_quota',
        header: t('Amount (Quota)'),
        cell: (row) => (
          <span className='font-mono text-sm'>
            {formatNumber(row.amount_quota, locale)}
          </span>
        ),
      },
      {
        id: 'state',
        header: t('State'),
        cell: (row) => (
          <StatusBadge
            label={row.state}
            variant={getPaymentStateVariant(row.state)}
            copyable={false}
          />
        ),
      },
      {
        id: 'created_at',
        header: t('Created At'),
        cell: (row) => (
          <span className='text-muted-foreground text-xs'>
            {new Date(row.created_at * 1000).toLocaleString(locale)}
          </span>
        ),
      },
    ],
    [locale, t]
  )

  const vendorBatchColumns = React.useMemo<
    StaticDataTableColumn<AdminVendorReconciliationBatch>[]
  >(
    () => [
      {
        id: 'public_id',
        header: t('Batch ID'),
        cell: (row) => (
          <div className='flex flex-col font-mono text-xs'>
            <span>{row.public_id}</span>
            <span className='text-muted-foreground'>{row.import_batch_key}</span>
          </div>
        ),
      },
      {
        id: 'vendor_account',
        header: t('Vendor Account'),
        cell: (row) => (
          <span className='text-sm font-medium'>{row.vendor_account}</span>
        ),
      },
      {
        id: 'period_key',
        header: t('Period'),
        cell: (row) => <span className='font-mono text-xs'>{row.period_key}</span>,
      },
      {
        id: 'status',
        header: t('Status'),
        cell: (row) => (
          <StatusBadge
            label={row.status}
            variant={getVendorStatusVariant(row.status)}
            copyable={false}
          />
        ),
      },
      {
        id: 'items',
        header: t('Matched / Total'),
        cell: (row) => (
          <div className='flex flex-col font-mono text-xs'>
            <span>
              {formatNumber(row.matched_items, locale)} /{' '}
              {formatNumber(row.total_items, locale)}
            </span>
            {row.discrepancy_items > 0 && (
              <span className='text-destructive'>
                {t('{{count}} discrepancies', {
                  count: formatNumber(row.discrepancy_items, locale),
                })}
              </span>
            )}
          </div>
        ),
      },
      {
        id: 'total_variance_quota',
        header: t('Variance (Quota)'),
        cell: (row) => (
          <span className='font-mono text-xs'>
            {formatNumber(row.total_variance_quota, locale)}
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
            onClick={() => {
              setInspectBatchPublicId(row.public_id)
              setInspectItemsPage(1)
              setVendorApprovalNote('')
            }}
          >
            <Eye className='mr-1 size-3.5' aria-hidden='true' />
            {t('Inspect Items')}
          </Button>
        ),
      },
    ],
    [locale, t]
  )

  const vendorItemColumns = React.useMemo<
    StaticDataTableColumn<AdminVendorReconciliationItem>[]
  >(
    () => [
      {
        id: 'line_key',
        header: t('Line Key'),
        cell: (row) => (
          <div className='flex flex-col font-mono text-xs'>
            <span>{row.line_key}</span>
            {row.model_name && (
              <span className='text-muted-foreground'>{row.model_name}</span>
            )}
          </div>
        ),
      },
      {
        id: 'vendor_cost_quota',
        header: t('Vendor Cost'),
        cell: (row) => (
          <span className='font-mono text-xs'>
            {formatNumber(row.vendor_cost_quota, locale)}
          </span>
        ),
      },
      {
        id: 'internal_cost_quota',
        header: t('Internal Cost'),
        cell: (row) => (
          <span className='font-mono text-xs'>
            {formatNumber(row.internal_cost_quota, locale)}
          </span>
        ),
      },
      {
        id: 'variance_quota',
        header: t('Variance (Quota)'),
        cell: (row) => (
          <span className='font-mono text-xs'>
            {formatNumber(row.variance_quota, locale)}
          </span>
        ),
      },
      {
        id: 'match_status',
        header: t('Match Status'),
        cell: (row) => (
          <StatusBadge
            label={row.match_status}
            variant={getVendorStatusVariant(row.match_status)}
            copyable={false}
          />
        ),
      },
      {
        id: 'approval_status',
        header: t('Approval Status'),
        cell: (row) => (
          <StatusBadge
            label={row.approval_status}
            variant={getVendorStatusVariant(row.approval_status)}
            copyable={false}
          />
        ),
      },
      {
        id: 'actions',
        header: t('Actions'),
        cell: (row) => {
          const disabled =
            !canWrite ||
            row.approval_status !== 'pending' ||
            approveVendorItemMutation.isPending
          const trimmedNote = vendorApprovalNote.trim()
          return (
            <div className='flex items-center gap-1.5'>
              <Button
                type='button'
                size='sm'
                disabled={disabled}
                onClick={() =>
                  approveVendorItemMutation.mutate({
                    item: row,
                    decision: 'approve',
                    ...(trimmedNote ? { evidence_note: trimmedNote } : {}),
                  })
                }
              >
                {t('Approve')}
              </Button>
              <Button
                type='button'
                size='sm'
                variant='outline'
                disabled={disabled}
                onClick={() =>
                  approveVendorItemMutation.mutate({
                    item: row,
                    decision: 'reject',
                    ...(trimmedNote ? { evidence_note: trimmedNote } : {}),
                  })
                }
              >
                {t('Reject')}
              </Button>
            </div>
          )
        },
      },
    ],
    [approveVendorItemMutation, canWrite, locale, t, vendorApprovalNote]
  )

  const renderBillingRestrictedAlert = (testId: string) => (
    <Alert data-testid={testId}>
      <Lock className='size-4' aria-hidden='true' />
      <AlertTitle>{t('Restricted Access')}</AlertTitle>
      <AlertDescription>
        {t('Billing administration requires maas.billing:read permission.')}
      </AlertDescription>
    </Alert>
  )

  const renderPriceRevisionsContent = () => {
    if (!canRead) {
      return renderBillingRestrictedAlert('maas-admin-billing-readonly-notice')
    }
    if (priceRevisionsQuery.isLoading) {
      return <LoadingState message={t('Loading price revisions...')} />
    }
    if (priceRevisionsQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load price revisions')}
          onRetry={() => void priceRevisionsQuery.refetch()}
        />
      )
    }
    return (
      <>
        <StaticDataTable
          columns={priceRevisionColumns}
          data={priceRevisions}
          getRowKey={(row) => row.public_id}
          emptyContent={
            <EmptyState
              className='min-h-[120px]'
              title={t('No price revisions found')}
            />
          }
        />
        <TablePagination
          page={pricePage}
          pageSize={priceRevisionsQuery.data?.size || MAAS_ADMIN_PAGE_SIZE}
          total={priceRevisionsQuery.data?.total ?? 0}
          onPageChange={setPricePage}
          testId='maas-price-revisions-pagination'
        />
      </>
    )
  }

  const renderMarginSummaryContent = () => {
    if (!canRead) {
      return renderBillingRestrictedAlert('maas-admin-margin-readonly-notice')
    }
    if (marginSummaryQuery.isLoading) {
      return <LoadingState message={t('Loading margin summary...')} />
    }
    if (marginSummaryQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load margin summary')}
          onRetry={() => void marginSummaryQuery.refetch()}
        />
      )
    }
    const report = marginSummaryQuery.data
    if (!report) {
      return null
    }
    const negativeItems = report.negative_margin_items ?? []
    return (
      <div
        className='flex flex-col gap-3'
        data-testid='maas-admin-margin-summary'
      >
        <div className='grid gap-3 sm:grid-cols-2 lg:grid-cols-4'>
          <div className='rounded-md border p-3'>
            <div className='text-muted-foreground text-xs'>
              {t('Total Sale Quota (24h)')}
            </div>
            <div className='mt-1 font-mono text-lg font-semibold'>
              {formatNumber(report.total_sale_quota, locale)}
            </div>
          </div>
          <div className='rounded-md border p-3'>
            <div className='text-muted-foreground text-xs'>
              {t('Total Cost Quota (24h)')}
            </div>
            <div className='mt-1 font-mono text-lg font-semibold'>
              {formatNumber(report.total_cost_quota, locale)}
            </div>
          </div>
          <div className='rounded-md border p-3'>
            <div className='text-muted-foreground text-xs'>
              {t('Gross Margin Quota (24h)')}
            </div>
            <div className='mt-1 font-mono text-lg font-semibold'>
              {formatNumber(report.total_margin_quota, locale)}
            </div>
          </div>
          <div className='flex flex-col justify-between rounded-md border p-3'>
            <div className='text-muted-foreground text-xs'>
              {t('Negative Margin Alerts')}
            </div>
            <div className='mt-1'>
              <StatusBadge
                label={
                  negativeItems.length > 0
                    ? t('{{count}} negative margin', {
                        count: formatNumber(negativeItems.length, locale),
                      })
                    : t('Healthy')
                }
                variant={negativeItems.length > 0 ? 'danger' : 'success'}
                copyable={false}
              />
            </div>
          </div>
        </div>

        {negativeItems.length > 0 && (
          <Alert
            variant='destructive'
            data-testid='maas-negative-margin-alert'
          >
            <AlertTriangle className='size-4' aria-hidden='true' />
            <AlertTitle>{t('Negative Margin Detected')}</AlertTitle>
            <AlertDescription>
              <div className='mt-1 flex flex-wrap gap-1.5'>
                {negativeItems.map((item) => (
                  <Badge
                    key={`${item.organization_id}-${item.catalog_model_id}-${item.requested_model ?? ''}`}
                    variant='destructive'
                  >
                    {item.requested_model ||
                      `model #${formatNumber(item.catalog_model_id, locale)}`}
                    {' · '}
                    {t('Org #{{orgId}}', {
                      orgId: formatNumber(item.organization_id, locale),
                    })}
                    {' · '}
                    {formatNumber(item.gross_margin_quota, locale)}
                  </Badge>
                ))}
              </div>
            </AlertDescription>
          </Alert>
        )}
      </div>
    )
  }

  const renderStuckPaymentsContent = () => {
    if (!canRead) {
      return renderBillingRestrictedAlert(
        'maas-admin-stuck-payments-readonly-notice'
      )
    }
    if (stuckPaymentsQuery.isLoading) {
      return <LoadingState message={t('Loading stuck payments...')} />
    }
    if (stuckPaymentsQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load stuck payments')}
          onRetry={() => void stuckPaymentsQuery.refetch()}
        />
      )
    }
    const items = stuckPaymentsQuery.data?.items ?? []
    return (
      <StaticDataTable
        columns={stuckPaymentColumns}
        data={items}
        getRowKey={(row) => String(row.id)}
        emptyContent={
          <EmptyState
            className='min-h-[100px]'
            title={t('No stuck payments (>5m)')}
          />
        }
      />
    )
  }

  const renderVendorBatchesContent = () => {
    if (!canRead) {
      return renderBillingRestrictedAlert(
        'maas-admin-vendor-recon-readonly-notice'
      )
    }
    if (vendorBatchesQuery.isLoading) {
      return (
        <LoadingState message={t('Loading vendor reconciliation batches...')} />
      )
    }
    if (vendorBatchesQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load vendor reconciliation batches')}
          onRetry={() => void vendorBatchesQuery.refetch()}
        />
      )
    }
    const items = vendorBatchesQuery.data?.items ?? []
    return (
      <>
        <StaticDataTable
          columns={vendorBatchColumns}
          data={items}
          getRowKey={(row) => row.public_id}
          emptyContent={
            <EmptyState
              className='min-h-[120px]'
              title={t('No vendor reconciliation batches found')}
            />
          }
        />
        <TablePagination
          page={vendorBatchPage}
          pageSize={vendorBatchesQuery.data?.size || MAAS_ADMIN_PAGE_SIZE}
          total={vendorBatchesQuery.data?.total ?? 0}
          onPageChange={setVendorBatchPage}
          testId='maas-vendor-batches-pagination'
        />
      </>
    )
  }

  const renderVendorBatchDetailContent = () => {
    if (vendorBatchDetailQuery.isLoading) {
      return <LoadingState message={t('Loading batch items...')} />
    }
    if (vendorBatchDetailQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load batch items')}
          onRetry={() => void vendorBatchDetailQuery.refetch()}
        />
      )
    }
    const detail = vendorBatchDetailQuery.data
    if (!detail) return null
    return (
      <div className='flex flex-col gap-4'>
        <div className='grid gap-3 rounded-md border p-3 text-xs sm:grid-cols-4'>
          <div>
            <div className='text-muted-foreground'>{t('Vendor Account')}</div>
            <div className='mt-0.5 font-medium'>
              {detail.batch.vendor_account}
            </div>
          </div>
          <div>
            <div className='text-muted-foreground'>{t('Period')}</div>
            <div className='mt-0.5 font-mono'>{detail.batch.period_key}</div>
          </div>
          <div>
            <div className='text-muted-foreground'>{t('Status')}</div>
            <div className='mt-0.5'>
              <StatusBadge
                label={detail.batch.status}
                variant={getVendorStatusVariant(detail.batch.status)}
                copyable={false}
              />
            </div>
          </div>
          <div>
            <div className='text-muted-foreground'>{t('Variance (Quota)')}</div>
            <div className='mt-0.5 font-mono font-medium'>
              {formatNumber(detail.batch.total_variance_quota, locale)}
            </div>
          </div>
        </div>

        <div className='flex flex-col gap-1.5'>
          <Label htmlFor='maas-admin-vendor-approval-note'>
            {t('Evidence Note (Optional)')}
          </Label>
          <Input
            id='maas-admin-vendor-approval-note'
            value={vendorApprovalNote}
            disabled={!canWrite}
            onChange={(event) => setVendorApprovalNote(event.target.value)}
            placeholder={t('Optional justification for approve or reject...')}
          />
        </div>

        <StaticDataTable
          columns={vendorItemColumns}
          data={detail.items ?? []}
          getRowKey={(row) => row.public_id}
          emptyContent={
            <EmptyState
              className='min-h-[100px]'
              title={t('No reconciliation items found')}
            />
          }
        />
        <TablePagination
          page={inspectItemsPage}
          pageSize={detail.size || MAAS_ADMIN_PAGE_SIZE}
          total={detail.total ?? 0}
          onPageChange={setInspectItemsPage}
          testId='maas-vendor-batch-items-pagination'
        />
      </div>
    )
  }

  const driftedAccounts = React.useMemo(
    () =>
      (reconciliationResults ?? []).filter(
        (res) => res.drifted || res.account_frozen
      ),
    [reconciliationResults]
  )

  const renderAntiInversionResult = () => {
    if (!antiInversionReport) return null
    const inversions = antiInversionReport.inversions ?? []
    const warnings = antiInversionReport.warnings ?? []

    let statusAlert: React.ReactNode
    if (!antiInversionReport.passed) {
      statusAlert = (
        <Alert
          variant='destructive'
          data-testid='maas-anti-inversion-result'
        >
          <AlertTriangle className='size-4' aria-hidden='true' />
          <AlertTitle>{t('Price Inversion Detected')}</AlertTitle>
          <AlertDescription>
            {t('{{count}} probe scenarios have cost exceeding sale price.', {
              count: formatNumber(inversions.length, locale),
            })}
          </AlertDescription>
        </Alert>
      )
    } else if (antiInversionReport.subsidy_bypassed) {
      statusAlert = (
        <Alert data-testid='maas-anti-inversion-result'>
          <ShieldAlert className='size-4' aria-hidden='true' />
          <AlertTitle>{t('Subsidy Bypassed')}</AlertTitle>
          <AlertDescription>
            {t(
              'Inversions were detected but bypassed because subsidy is approved.'
            )}
          </AlertDescription>
        </Alert>
      )
    } else {
      statusAlert = (
        <Alert data-testid='maas-anti-inversion-result'>
          <CheckCircle2 className='size-4' aria-hidden='true' />
          <AlertTitle>{t('Anti-Inversion Check Passed')}</AlertTitle>
          <AlertDescription>
            {t('All {{count}} probe scenarios have non-negative margin.', {
              count: formatNumber(antiInversionReport.scenarios.length, locale),
            })}
          </AlertDescription>
        </Alert>
      )
    }

    return (
      <div className='flex flex-col gap-3'>
        {statusAlert}
        {inversions.length > 0 && (
          <div
            className='flex flex-col gap-1.5 rounded-md border p-3 text-xs'
            data-testid='maas-anti-inversion-probes'
          >
            <div className='font-medium'>{t('Failing Probe Scenarios')}</div>
            {inversions.map((probe) => (
              <div
                key={probe.name}
                className='flex flex-wrap items-center justify-between gap-2 border-t pt-1.5 font-mono'
              >
                <span>{probe.name}</span>
                <span>
                  {t('Sale: {{sale}} / Cost: {{cost}} / Margin: {{margin}}', {
                    sale: formatNumber(probe.sale_quota, locale),
                    cost: formatNumber(probe.cost_quota, locale),
                    margin: formatNumber(probe.margin_quota, locale),
                  })}
                </span>
              </div>
            ))}
          </div>
        )}
        {warnings.length > 0 && (
          <div className='flex flex-col gap-1 text-xs'>
            {warnings.map((warning) => (
              <p key={warning} className='text-muted-foreground'>
                {warning}
              </p>
            ))}
          </div>
        )}
      </div>
    )
  }

  return (
    <div className='flex flex-col gap-6'>
      {/* Price Revisions & Anti-Inversion Gate */}
      {showPricing && (
        <TitledCard
          title={t('Price Revisions')}
          description={t(
            'Immutable sale and cost billing expressions with static anti-inversion checks.'
          )}
          icon={<DollarSign className='size-5' aria-hidden='true' />}
          action={
            <div className='flex flex-wrap items-center gap-2'>
              <NativeSelect
                id='maas-admin-price-kind-filter'
                aria-label={t('Filter by Kind')}
                value={kindFilter}
                onChange={(event) => {
                  setKindFilter(event.target.value as KindFilter)
                  setPricePage(1)
                }}
              >
                <NativeSelectOption value='all'>{t('All')}</NativeSelectOption>
                <NativeSelectOption value='sale'>{t('Sale')}</NativeSelectOption>
                <NativeSelectOption value='cost'>{t('Cost')}</NativeSelectOption>
              </NativeSelect>
              <Button
                type='button'
                size='sm'
                variant='outline'
                disabled={!canRead}
                onClick={handleOpenAntiInversionDialog}
              >
                <ShieldAlert className='mr-1.5 size-4' aria-hidden='true' />
                {t('Anti-Inversion Check')}
              </Button>
              <Button
                type='button'
                size='sm'
                disabled={!canWrite}
                onClick={() => setCreateDialogOpen(true)}
              >
                <Plus className='mr-1.5 size-4' aria-hidden='true' />
                {t('Create Price Revision')}
              </Button>
            </div>
          }
        >
          {renderPriceRevisionsContent()}
        </TitledCard>
      )}

      {/* Commercial Watchdogs */}
      {showOperations && (
        <TitledCard
          title={t('Commercial Watchdogs')}
          description={t(
            'Daily gross margin telemetry, ledger reconciliation, stuck payment alerts, and outbox replay.'
          )}
          icon={<Activity className='size-5' aria-hidden='true' />}
          action={
            <Button
              type='button'
              size='sm'
              disabled={!canWrite}
              onClick={handleOpenOrgDepositDialog}
            >
              <Plus className='mr-1.5 size-4' aria-hidden='true' />
              {t('Record Org Deposit')}
            </Button>
          }
        >
        <div className='flex flex-col gap-6'>
          {/* Daily Margin Summary (24h) */}
          <div className='flex flex-col gap-2'>
            <h4 className='text-sm font-medium'>
              {t('Daily Margin Summary (24h)')}
            </h4>
            {renderMarginSummaryContent()}
          </div>

          {/* Ledger Reconciliation Watchdog */}
          <div className='flex flex-col gap-3 rounded-md border p-4'>
            <div className='flex flex-wrap items-center justify-between gap-2'>
              <div>
                <h4 className='text-sm font-medium'>
                  {t('Ledger Reconciliation Watchdog')}
                </h4>
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'Verify billing account balances against double-entry ledger totals and freeze drifted accounts.'
                  )}
                </p>
              </div>
              <Button
                type='button'
                size='sm'
                variant='outline'
                disabled={!canWrite || reconcileMutation.isPending}
                onClick={() => reconcileMutation.mutate()}
              >
                <RefreshCw className='mr-1.5 size-4' aria-hidden='true' />
                {t('Run Ledger Reconciliation Watchdog')}
              </Button>
            </div>

            {reconciliationResults !== null && (
              <div
                className='flex flex-col gap-2'
                data-testid='maas-reconciliation-results'
              >
                <div className='text-xs'>
                  {t('Checked {{count}} accounts', {
                    count: formatNumber(reconciliationResults.length, locale),
                  })}
                </div>
                {driftedAccounts.length > 0 ? (
                  <Alert variant='destructive'>
                    <AlertTriangle className='size-4' aria-hidden='true' />
                    <AlertTitle>{t('Account Drift Detected')}</AlertTitle>
                    <AlertDescription>
                      <div className='mt-1 flex flex-col gap-1 font-mono text-xs'>
                        {driftedAccounts.map((acct) => (
                          <div
                            key={acct.account_id}
                            className='flex flex-wrap items-center gap-2'
                          >
                            <span>
                              {t('Account #{{accountId}} (Org #{{orgId}})', {
                                accountId: formatNumber(
                                  acct.account_id,
                                  locale
                                ),
                                orgId: formatNumber(
                                  acct.organization_id,
                                  locale
                                ),
                              })}
                            </span>
                            <span>
                              {t('Available Drift: {{drift}}', {
                                drift: formatNumber(
                                  acct.available_drift,
                                  locale
                                ),
                              })}
                            </span>
                            <span>
                              {t('Reserved Drift: {{drift}}', {
                                drift: formatNumber(
                                  acct.reserved_drift,
                                  locale
                                ),
                              })}
                            </span>
                            {acct.account_frozen && (
                              <StatusBadge
                                label={acct.freeze_reason || t('Frozen')}
                                variant='danger'
                                copyable={false}
                              />
                            )}
                          </div>
                        ))}
                      </div>
                    </AlertDescription>
                  </Alert>
                ) : (
                  <StatusBadge
                    label={t('No Drift Detected')}
                    variant='success'
                    copyable={false}
                  />
                )}
              </div>
            )}
          </div>

          {/* Stuck Payments (>5m) */}
          <div className='flex flex-col gap-2'>
            <h4 className='text-sm font-medium'>{t('Stuck Payments (>5m)')}</h4>
            {renderStuckPaymentsContent()}
          </div>

          {/* Dead-Letter Outbox Replay */}
          <form
            className='flex flex-wrap items-end gap-3 rounded-md border p-4'
            onSubmit={(event) => {
              event.preventDefault()
              const parsedId = Number(outboxEventIdText.trim())
              if (!Number.isInteger(parsedId) || parsedId <= 0) return
              replayOutboxMutation.mutate(parsedId)
            }}
          >
            <div className='flex min-w-[220px] flex-1 flex-col gap-1.5'>
              <Label htmlFor='maas-admin-outbox-event-id'>
                {t('Dead-Letter Outbox Event ID')}
              </Label>
              <Input
                id='maas-admin-outbox-event-id'
                type='number'
                min={1}
                step={1}
                value={outboxEventIdText}
                disabled={!canWrite}
                onChange={(event) => setOutboxEventIdText(event.target.value)}
                placeholder={t('e.g. 42')}
              />
            </div>
            <Button
              type='submit'
              size='sm'
              variant='outline'
              disabled={
                !canWrite ||
                replayOutboxMutation.isPending ||
                !outboxEventIdText.trim()
              }
            >
              <RotateCcw className='mr-1.5 size-4' aria-hidden='true' />
              {t('Replay Outbox Event')}
            </Button>
          </form>

          {/* Outcome-Unknown Operation Reconciliation */}
          <div className='flex flex-wrap items-center justify-between gap-2 rounded-md border p-4'>
            <div>
              <h4 className='text-sm font-medium'>
                {t('Reconcile Outcome-Unknown Operation')}
              </h4>
              <p className='text-muted-foreground text-xs'>
                {t(
                  'Manually resolve an outcome-unknown job after verifying upstream execution, releasing or settling reserved funds with Step-Up MFA.'
                )}
              </p>
            </div>
            <Button
              type='button'
              size='sm'
              variant='outline'
              disabled={!canWrite}
              onClick={handleOpenReconcileOpDialog}
            >
              <ShieldAlert className='mr-1.5 size-4' aria-hidden='true' />
              {t('Reconcile Operation')}
            </Button>
          </div>

          {/* Monthly Statement Sealing */}
          <div className='flex flex-wrap items-center justify-between gap-2 rounded-md border p-4'>
            <div>
              <h4 className='text-sm font-medium'>
                {t('Monthly Statement Sealing')}
              </h4>
              <p className='text-muted-foreground text-xs'>
                {t(
                  'Seal an immutable monthly billing statement snapshot for an organization and period.'
                )}
              </p>
            </div>
            <Button
              type='button'
              size='sm'
              variant='outline'
              disabled={!canWrite}
              onClick={handleOpenSealStatementDialog}
            >
              <FileCheck2 className='mr-1.5 size-4' aria-hidden='true' />
              {t('Seal Monthly Statement')}
            </Button>
          </div>

          {/* Legacy Balance Migration */}
          <div className='flex flex-wrap items-center justify-between gap-2 rounded-md border p-4'>
            <div>
              <h4 className='text-sm font-medium'>
                {t('Legacy Balance Migration')}
              </h4>
              <p className='text-muted-foreground text-xs'>
                {t(
                  'Migrate a legacy user balance into a MaaS organization account with Step-Up MFA.'
                )}
              </p>
            </div>
            <Button
              type='button'
              size='sm'
              variant='outline'
              disabled={!canWrite}
              onClick={handleOpenMigrateBalanceDialog}
            >
              <ArrowRightLeft className='mr-1.5 size-4' aria-hidden='true' />
              {t('Migrate Legacy Balance')}
            </Button>
          </div>
        </div>
        </TitledCard>
      )}

      {/* Vendor Procurement Reconciliation */}
      {showOperations && (
        <TitledCard
          title={t('Vendor Procurement Reconciliation')}
          description={t(
            'Import vendor procurement bills, inspect variance items, and approve or reject adjustments with Step-Up MFA.'
          )}
          icon={<FileSpreadsheet className='size-5' aria-hidden='true' />}
          action={
            <Button
              type='button'
              size='sm'
              disabled={!canWrite}
              onClick={handleOpenImportBatchDialog}
            >
              <Upload className='mr-1.5 size-4' aria-hidden='true' />
              {t('Import Batch JSON')}
            </Button>
          }
        >
          {renderVendorBatchesContent()}
        </TitledCard>
      )}

      {/* Create Price Revision Dialog */}
      {showPricing && (
        <Dialog
          open={createDialogOpen}
        onOpenChange={(open) => {
          setCreateDialogOpen(open)
          if (!open) {
            setNewKind('sale')
            setNewTargetType('model_revision')
            setNewTargetId('')
            setNewRevision('')
            setNewExpression('')
            setNewMinChargeQuota('')
            setNewMaxCostPerOp('')
            setNewSource('manual')
          }
        }}
        title={t('Create Price Revision')}
        description={t(
          'Define a draft sale or cost billing expression for a model revision or endpoint binding.'
        )}
      >
        <form
          className='flex flex-col gap-4'
          onSubmit={(event) => {
            event.preventDefault()
            const parsedTargetId = Number(newTargetId.trim())
            const trimmedRev = newRevision.trim()
            const trimmedExpr = newExpression.trim()
            if (
              !Number.isInteger(parsedTargetId) ||
              parsedTargetId <= 0 ||
              !trimmedRev ||
              !trimmedExpr
            ) {
              return
            }
            const payload: CreateAdminPriceRevisionPayload = {
              kind: newKind,
              target_type: newTargetType,
              target_id: parsedTargetId,
              revision: trimmedRev,
              expression: trimmedExpr,
            }
            const trimmedMin = newMinChargeQuota.trim()
            if (trimmedMin !== '') {
              const parsedMin = Number(trimmedMin)
              if (!Number.isInteger(parsedMin) || parsedMin < 0) return
              payload.min_charge_quota = parsedMin
            }
            const trimmedMax = newMaxCostPerOp.trim()
            if (trimmedMax !== '') {
              const parsedMax = Number(trimmedMax)
              if (!Number.isInteger(parsedMax) || parsedMax < 0) return
              payload.max_cost_per_operation = parsedMax
            }
            const trimmedSource = newSource.trim()
            if (trimmedSource) {
              payload.source = trimmedSource
            }
            createPriceRevisionMutation.mutate(payload)
          }}
        >
          <div className='grid gap-3 sm:grid-cols-2'>
            <div className='flex flex-col gap-1.5'>
              <Label htmlFor='maas-price-kind'>{t('Kind')}</Label>
              <NativeSelect
                id='maas-price-kind'
                aria-label={t('Kind')}
                className='w-full'
                value={newKind}
                onChange={(event) => {
                  const nextKind = event.target.value as PriceRevisionKind
                  setNewKind(nextKind)
                  setNewTargetType(
                    nextKind === 'sale' ? 'model_revision' : 'endpoint_binding'
                  )
                }}
              >
                <NativeSelectOption value='sale'>{t('Sale')}</NativeSelectOption>
                <NativeSelectOption value='cost'>{t('Cost')}</NativeSelectOption>
              </NativeSelect>
            </div>
            <div className='flex flex-col gap-1.5'>
              <Label htmlFor='maas-price-target-type'>{t('Target Type')}</Label>
              <NativeSelect
                id='maas-price-target-type'
                aria-label={t('Target Type')}
                className='w-full'
                value={newTargetType}
                onChange={(event) =>
                  setNewTargetType(
                    event.target.value as PriceRevisionTargetType
                  )
                }
              >
                <NativeSelectOption value='model_revision'>
                  model_revision
                </NativeSelectOption>
                <NativeSelectOption value='endpoint_binding'>
                  endpoint_binding
                </NativeSelectOption>
              </NativeSelect>
            </div>
          </div>

          <div className='grid gap-3 sm:grid-cols-2'>
            <div className='flex flex-col gap-1.5'>
              <Label htmlFor='maas-price-target-id'>{t('Target ID')}</Label>
              <Input
                id='maas-price-target-id'
                type='number'
                min={1}
                step={1}
                value={newTargetId}
                onChange={(event) => setNewTargetId(event.target.value)}
                placeholder={t('e.g. 100')}
                required
              />
            </div>
            <div className='flex flex-col gap-1.5'>
              <Label htmlFor='maas-price-revision'>{t('Revision')}</Label>
              <Input
                id='maas-price-revision'
                value={newRevision}
                onChange={(event) => setNewRevision(event.target.value)}
                placeholder={t('e.g. v1')}
                required
              />
            </div>
          </div>

          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-price-expression'>
              {t('Billing Expression')}
            </Label>
            <Textarea
              id='maas-price-expression'
              className='min-h-[90px] font-mono text-xs'
              value={newExpression}
              onChange={(event) => setNewExpression(event.target.value)}
              placeholder={t('e.g. P * 5 + C * 15')}
              required
            />
          </div>

          <div className='grid gap-3 sm:grid-cols-2'>
            <div className='flex flex-col gap-1.5'>
              <Label htmlFor='maas-price-min-charge'>
                {t('Min Charge Quota')}
              </Label>
              <Input
                id='maas-price-min-charge'
                type='number'
                min={0}
                step={1}
                value={newMinChargeQuota}
                onChange={(event) => setNewMinChargeQuota(event.target.value)}
                placeholder='0'
              />
            </div>
            <div className='flex flex-col gap-1.5'>
              <Label htmlFor='maas-price-max-cost'>
                {t('Max Cost Per Operation')}
              </Label>
              <Input
                id='maas-price-max-cost'
                type='number'
                min={0}
                step={1}
                value={newMaxCostPerOp}
                onChange={(event) => setNewMaxCostPerOp(event.target.value)}
                placeholder='0'
              />
            </div>
          </div>

          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-price-source'>{t('Source')}</Label>
            <Input
              id='maas-price-source'
              value={newSource}
              onChange={(event) => setNewSource(event.target.value)}
              placeholder='manual'
            />
          </div>

          <div className='flex justify-end gap-2 pt-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => setCreateDialogOpen(false)}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              disabled={
                createPriceRevisionMutation.isPending ||
                !newTargetId.trim() ||
                !newRevision.trim() ||
                !newExpression.trim()
              }
            >
              {t('Create Price Revision')}
            </Button>
          </div>
        </form>
        </Dialog>
      )}

      {/* Anti-Inversion Check Dialog */}
      {showPricing && (
        <Dialog
          open={antiInversionDialogOpen}
        onOpenChange={(open) => {
          if (open) {
            setAntiInversionDialogOpen(true)
          } else {
            handleCloseAntiInversionDialog()
          }
        }}
        title={t('Anti-Inversion Check')}
        description={t(
          'Compare a sale price revision against a cost price revision across the static probe matrix.'
        )}
      >
        <form
          className='flex flex-col gap-4'
          onSubmit={(event) => {
            event.preventDefault()
            const trimmedSale = saleRevPublicId.trim()
            const trimmedCost = costRevPublicId.trim()
            if (!trimmedSale || !trimmedCost) return
            antiInversionMutation.mutate({
              sale_price_revision_id: trimmedSale,
              cost_price_revision_id: trimmedCost,
              ...(checkSubsidyApproved ? { subsidy_approved: true } : {}),
            })
          }}
        >
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-anti-inversion-sale-select'>
              {t('Published Sale Price Revision')}
            </Label>
            <NativeSelect
              id='maas-anti-inversion-sale-select'
              aria-label={t('Published Sale Price Revision')}
              className='w-full'
              value={
                saleRevisionOptions.some((r) => r.public_id === saleRevPublicId)
                  ? saleRevPublicId
                  : ''
              }
              onChange={(event) => {
                if (event.target.value) {
                  setSaleRevPublicId(event.target.value)
                }
              }}
            >
              <NativeSelectOption value=''>
                {t('Select a published sale price revision')}
              </NativeSelectOption>
              {saleRevisionOptions.map((rev) => (
                <NativeSelectOption key={rev.public_id} value={rev.public_id}>
                  {`#${rev.id} · ${rev.public_id} · ${rev.revision}`}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-anti-inversion-sale-id'>
              {t('Sale Price Revision Public ID')}
            </Label>
            <Input
              id='maas-anti-inversion-sale-id'
              value={saleRevPublicId}
              onChange={(event) => setSaleRevPublicId(event.target.value)}
              placeholder='prc_...'
              required
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-anti-inversion-cost-select'>
              {t('Published Cost Price Revision')}
            </Label>
            <NativeSelect
              id='maas-anti-inversion-cost-select'
              aria-label={t('Published Cost Price Revision')}
              className='w-full'
              value={
                costRevisionOptions.some((r) => r.public_id === costRevPublicId)
                  ? costRevPublicId
                  : ''
              }
              onChange={(event) => {
                if (event.target.value) {
                  setCostRevPublicId(event.target.value)
                }
              }}
            >
              <NativeSelectOption value=''>
                {t('Select a published cost price revision')}
              </NativeSelectOption>
              {costRevisionOptions.map((rev) => (
                <NativeSelectOption key={rev.public_id} value={rev.public_id}>
                  {`#${rev.id} · ${rev.public_id} · ${rev.revision}`}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-anti-inversion-cost-id'>
              {t('Cost Price Revision Public ID')}
            </Label>
            <Input
              id='maas-anti-inversion-cost-id'
              value={costRevPublicId}
              onChange={(event) => setCostRevPublicId(event.target.value)}
              placeholder='prc_...'
              required
            />
          </div>
          <label
            htmlFor='maas-anti-inversion-subsidy'
            className='inline-flex cursor-pointer items-center gap-2 text-sm'
          >
            <Checkbox
              id='maas-anti-inversion-subsidy'
              checked={checkSubsidyApproved}
              onCheckedChange={(checked) =>
                setCheckSubsidyApproved(Boolean(checked))
              }
            />
            <span>{t('Simulate with Subsidy Approved')}</span>
          </label>

          {renderAntiInversionResult()}

          <div className='flex justify-end gap-2 pt-2'>
            <Button
              type='button'
              variant='outline'
              onClick={handleCloseAntiInversionDialog}
            >
              {t('Close')}
            </Button>
            <Button
              type='submit'
              disabled={
                antiInversionMutation.isPending ||
                !saleRevPublicId.trim() ||
                !costRevPublicId.trim()
              }
            >
              {t('Run Check')}
            </Button>
          </div>
        </form>
        </Dialog>
      )}

      {/* Admin Record Org Deposit Dialog */}
      {showOperations && (
        <Dialog
          open={orgDepositDialogOpen}
          onOpenChange={(open) => {
            setOrgDepositDialogOpen(open)
            if (!open) {
              setDepositOrgPublicId('')
              setDepositBusinessKey('')
              setDepositAmountQuota('')
              setDepositChargeRef('')
            }
          }}
          title={t('Record Org Deposit')}
          description={t(
            'Credit quota to an organization billing account using an idempotent business key.'
          )}
        >
          <form
            className='flex flex-col gap-4'
            onSubmit={(event) => {
              event.preventDefault()
              if (!canWrite) return
              const trimmedOrg = depositOrgPublicId.trim()
              const trimmedKey = depositBusinessKey.trim()
              const parsedAmount = Number.parseInt(depositAmountQuota.trim(), 10)
              if (
                !trimmedOrg ||
                !trimmedKey ||
                !Number.isFinite(parsedAmount) ||
                parsedAmount <= 0
              ) {
                return
              }
              const trimmedRef = depositChargeRef.trim()
              createOrgDepositMutation.mutate({
                orgPublicId: trimmedOrg,
                business_key: trimmedKey,
                amount_quota: parsedAmount,
                ...(trimmedRef ? { charge_ref: trimmedRef } : {}),
              })
            }}
          >
            {canRead && (
              <div className='flex flex-col gap-1.5'>
                <Label htmlFor='maas-admin-deposit-org-picker'>
                  {t('Organization Picker')}
                </Label>
                <NativeSelect
                  id='maas-admin-deposit-org-picker'
                  aria-label={t('Organization Picker')}
                  className='w-full'
                  value={
                    organizationOptions.some(
                      (org) => org.public_id === depositOrgPublicId
                    )
                      ? depositOrgPublicId
                      : ''
                  }
                  onChange={(event) => {
                    if (event.target.value) {
                      setDepositOrgPublicId(event.target.value)
                    }
                  }}
                >
                  <NativeSelectOption value=''>
                    {organizationsQuery.isLoading
                      ? t('Loading organizations...')
                      : t('Select an organization')}
                  </NativeSelectOption>
                  {organizationOptions.map((org) => (
                    <NativeSelectOption
                      key={org.public_id}
                      value={org.public_id}
                    >
                      {`${org.name} (${org.public_id})`}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              </div>
            )}
            <div className='flex flex-col gap-1.5'>
              <Label htmlFor='maas-admin-deposit-org-id'>
                {t('Organization Public ID')}
              </Label>
              <Input
                id='maas-admin-deposit-org-id'
                value={depositOrgPublicId}
                onChange={(event) => setDepositOrgPublicId(event.target.value)}
                placeholder='org_...'
                required
              />
            </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-admin-deposit-business-key'>
              {t('Business Key')}
            </Label>
            <Input
              id='maas-admin-deposit-business-key'
              value={depositBusinessKey}
              onChange={(event) => setDepositBusinessKey(event.target.value)}
              required
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-admin-deposit-amount'>
              {t('Amount (Quota)')}
            </Label>
            <Input
              id='maas-admin-deposit-amount'
              type='number'
              min={1}
              step={1}
              value={depositAmountQuota}
              onChange={(event) => setDepositAmountQuota(event.target.value)}
              placeholder='500000'
              required
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-admin-deposit-charge-ref'>
              {t('Charge Reference (Optional)')}
            </Label>
            <Input
              id='maas-admin-deposit-charge-ref'
              value={depositChargeRef}
              onChange={(event) => setDepositChargeRef(event.target.value)}
              placeholder={t('e.g. inv_2026_001')}
            />
          </div>
          <div className='flex justify-end gap-2 pt-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => setOrgDepositDialogOpen(false)}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              disabled={
                createOrgDepositMutation.isPending ||
                !depositOrgPublicId.trim() ||
                !depositBusinessKey.trim() ||
                !(
                  Number.isFinite(
                    Number.parseInt(depositAmountQuota.trim(), 10)
                  ) && Number.parseInt(depositAmountQuota.trim(), 10) > 0
                )
              }
            >
              {t('Confirm Deposit')}
            </Button>
          </div>
        </form>
        </Dialog>
      )}

      {/* Reconcile Outcome-Unknown Operation Dialog */}
      {showOperations && (
        <Dialog
          open={reconcileOpDialogOpen}
          onOpenChange={(open) => {
            setReconcileOpDialogOpen(open)
            if (!open) {
              setReconcileOpPublicId('')
              setReconcileDecision('confirm_failed_release')
              setReconcileEvidenceNote('')
              setReconcileActualDuration('')
            }
          }}
          title={t('Reconcile Outcome-Unknown Operation')}
          description={t(
            'Manually resolve an outcome-unknown job after verifying upstream execution, releasing or settling reserved funds with Step-Up MFA.'
          )}
        >
          <form
            className='flex flex-col gap-4'
            onSubmit={(event) => {
              event.preventDefault()
              if (!canWrite) return
              const trimmedOpId = reconcileOpPublicId.trim()
              const trimmedNote = reconcileEvidenceNote.trim()
              if (!trimmedOpId || !trimmedNote) return
              let parsedDuration: number | undefined
              if (reconcileDecision === 'confirm_succeeded_settle') {
                const trimmedDur = reconcileActualDuration.trim()
                if (trimmedDur !== '') {
                  const num = Number(trimmedDur)
                  if (!Number.isInteger(num) || num < 1 || num > 300) {
                    return
                  }
                  parsedDuration = num
                }
              }
              reconcileOutcomeUnknownMutation.mutate({
                operationPublicId: trimmedOpId,
                decision: reconcileDecision,
                evidence_note: trimmedNote,
                ...(parsedDuration !== undefined
                  ? { actual_duration_seconds: parsedDuration }
                  : {}),
              })
            }}
          >
            <div className='flex flex-col gap-1.5'>
              <Label htmlFor='maas-admin-reconcile-op-id'>
                {t('Operation Public ID')}
              </Label>
              <Input
                id='maas-admin-reconcile-op-id'
                value={reconcileOpPublicId}
                onChange={(event) => setReconcileOpPublicId(event.target.value)}
                placeholder='op_...'
                required
              />
            </div>

            <div className='flex flex-col gap-1.5'>
              <Label htmlFor='maas-admin-reconcile-decision'>
                {t('Decision')}
              </Label>
              <NativeSelect
                id='maas-admin-reconcile-decision'
                aria-label={t('Decision')}
                className='w-full'
                value={reconcileDecision}
                onChange={(event) =>
                  setReconcileDecision(
                    event.target.value as OutcomeUnknownReconcileDecision
                  )
                }
              >
                <NativeSelectOption value='confirm_failed_release'>
                  {t('Confirm Failed (Release Funds)')}
                </NativeSelectOption>
                <NativeSelectOption value='confirm_succeeded_settle'>
                  {t('Confirm Succeeded (Settle Funds)')}
                </NativeSelectOption>
              </NativeSelect>
            </div>

            <div className='flex flex-col gap-1.5'>
              <Label htmlFor='maas-admin-reconcile-evidence'>
                {t('Evidence Note')}
              </Label>
              <Textarea
                id='maas-admin-reconcile-evidence'
                className='min-h-[80px]'
                value={reconcileEvidenceNote}
                onChange={(event) =>
                  setReconcileEvidenceNote(event.target.value)
                }
                placeholder={t('Describe upstream verification evidence...')}
                required
              />
            </div>

            {reconcileDecision === 'confirm_succeeded_settle' && (
              <div className='flex flex-col gap-1.5'>
                <Label htmlFor='maas-admin-reconcile-duration'>
                  {t('Actual Duration (Seconds)')}
                </Label>
                <Input
                  id='maas-admin-reconcile-duration'
                  type='number'
                  min={1}
                  max={300}
                  step={1}
                  value={reconcileActualDuration}
                  onChange={(event) =>
                    setReconcileActualDuration(event.target.value)
                  }
                  placeholder={t('Optional (1–300)')}
                />
              </div>
            )}

            <div className='flex justify-end gap-2 pt-2'>
              <Button
                type='button'
                variant='outline'
                onClick={() => setReconcileOpDialogOpen(false)}
              >
                {t('Cancel')}
              </Button>
              <Button
                type='submit'
                disabled={
                  !canWrite ||
                  reconcileOutcomeUnknownMutation.isPending ||
                  !reconcileOpPublicId.trim() ||
                  !reconcileEvidenceNote.trim() ||
                  (reconcileDecision === 'confirm_succeeded_settle' &&
                    reconcileActualDuration.trim() !== '' &&
                    (!Number.isInteger(Number(reconcileActualDuration.trim())) ||
                      Number(reconcileActualDuration.trim()) < 1 ||
                      Number(reconcileActualDuration.trim()) > 300))
                }
              >
                {t('Confirm Reconciliation')}
              </Button>
            </div>
          </form>
        </Dialog>
      )}

      {/* Seal Monthly Statement Dialog */}
      {showOperations && (
        <Dialog
          open={sealStatementDialogOpen}
          onOpenChange={(open) => {
            setSealStatementDialogOpen(open)
            if (!open) {
              setSealOrgPublicId('')
              setSealPeriodKey('')
              setSealTimezone('UTC')
            }
          }}
          title={t('Seal Monthly Statement')}
          description={t(
            'Generate and seal an immutable monthly billing statement for an organization.'
          )}
        >
          <form
            className='flex flex-col gap-4'
            onSubmit={(event) => {
              event.preventDefault()
              if (!canWrite) return
              const trimmedOrg = sealOrgPublicId.trim()
              const trimmedPeriod = sealPeriodKey.trim()
              const trimmedTz = sealTimezone.trim() || 'UTC'
              if (!trimmedOrg || !/^\d{4}-\d{2}$/.test(trimmedPeriod)) {
                return
              }
              sealStatementMutation.mutate({
                orgPublicId: trimmedOrg,
                period_key: trimmedPeriod,
                business_timezone: trimmedTz,
              })
            }}
          >
            {canRead && (
              <div className='flex flex-col gap-1.5'>
                <Label htmlFor='maas-admin-seal-org-picker'>
                  {t('Organization Picker')}
                </Label>
                <NativeSelect
                  id='maas-admin-seal-org-picker'
                  aria-label={t('Organization Picker')}
                  className='w-full'
                  value={
                    organizationOptions.some(
                      (org) => org.public_id === sealOrgPublicId
                    )
                      ? sealOrgPublicId
                      : ''
                  }
                  onChange={(event) => {
                    if (event.target.value) {
                      setSealOrgPublicId(event.target.value)
                    }
                  }}
                >
                  <NativeSelectOption value=''>
                    {organizationsQuery.isLoading
                      ? t('Loading organizations...')
                      : t('Select an organization')}
                  </NativeSelectOption>
                  {organizationOptions.map((org) => (
                    <NativeSelectOption
                      key={org.public_id}
                      value={org.public_id}
                    >
                      {`${org.name} (${org.public_id})`}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              </div>
            )}
            <div className='flex flex-col gap-1.5'>
              <Label htmlFor='maas-admin-seal-org-id'>
                {t('Organization Public ID')}
              </Label>
              <Input
                id='maas-admin-seal-org-id'
                value={sealOrgPublicId}
                onChange={(event) => setSealOrgPublicId(event.target.value)}
                placeholder='org_...'
                required
              />
            </div>
            <div className='grid gap-3 sm:grid-cols-2'>
              <div className='flex flex-col gap-1.5'>
                <Label htmlFor='maas-admin-seal-period'>
                  {t('Period (YYYY-MM)')}
                </Label>
                <Input
                  id='maas-admin-seal-period'
                  value={sealPeriodKey}
                  onChange={(event) => setSealPeriodKey(event.target.value)}
                  placeholder='2026-04'
                  required
                />
              </div>
              <div className='flex flex-col gap-1.5'>
                <Label htmlFor='maas-admin-seal-timezone'>
                  {t('Business Timezone')}
                </Label>
                <Input
                  id='maas-admin-seal-timezone'
                  value={sealTimezone}
                  onChange={(event) => setSealTimezone(event.target.value)}
                  placeholder='UTC'
                  required
                />
              </div>
            </div>
            <div className='flex justify-end gap-2 pt-2'>
              <Button
                type='button'
                variant='outline'
                onClick={() => setSealStatementDialogOpen(false)}
              >
                {t('Cancel')}
              </Button>
              <Button
                type='submit'
                disabled={
                  !canWrite ||
                  sealStatementMutation.isPending ||
                  !sealOrgPublicId.trim() ||
                  !/^\d{4}-\d{2}$/.test(sealPeriodKey.trim())
                }
              >
                {t('Confirm Seal')}
              </Button>
            </div>
          </form>
        </Dialog>
      )}

      {/* Import Vendor Batch JSON Dialog */}
      {showOperations && (
        <Dialog
          open={importBatchDialogOpen}
          onOpenChange={(open) => {
            setImportBatchDialogOpen(open)
            if (!open) {
              setImportBatchJson('')
              setImportBatchError(null)
            }
          }}
          title={t('Import Batch JSON')}
          description={t(
            'Paste a vendor reconciliation batch JSON payload containing vendor_account, period_key, import_batch_key, and items.'
          )}
        >
          <form
            className='flex flex-col gap-4'
            onSubmit={(event) => {
              event.preventDefault()
              if (!canWrite) return
              setImportBatchError(null)
              let parsed: unknown
              try {
                parsed = JSON.parse(importBatchJson)
              } catch {
                setImportBatchError(t('Batch payload must be valid JSON'))
                return
              }
              if (
                !parsed ||
                typeof parsed !== 'object' ||
                Array.isArray(parsed)
              ) {
                setImportBatchError(
                  t('Batch payload must be a JSON object with items')
                )
                return
              }
              const obj = parsed as Record<string, unknown>
              if (
                typeof obj.vendor_account !== 'string' ||
                !obj.vendor_account.trim() ||
                typeof obj.period_key !== 'string' ||
                !obj.period_key.trim() ||
                typeof obj.import_batch_key !== 'string' ||
                !obj.import_batch_key.trim() ||
                !Array.isArray(obj.items) ||
                obj.items.length === 0
              ) {
                setImportBatchError(
                  t(
                    'Batch JSON must include vendor_account, period_key, import_batch_key, and a non-empty items array'
                  )
                )
                return
              }
              importVendorBatchMutation.mutate(
                parsed as ImportAdminVendorBatchPayload
              )
            }}
          >
            <div className='flex flex-col gap-1.5'>
              <Label htmlFor='maas-admin-vendor-batch-json'>
                {t('Batch Payload (JSON)')}
              </Label>
              <Textarea
                id='maas-admin-vendor-batch-json'
                className='min-h-[220px] font-mono text-xs'
                value={importBatchJson}
                onChange={(event) => {
                  setImportBatchJson(event.target.value)
                  if (importBatchError) setImportBatchError(null)
                }}
                required
              />
              {importBatchError && (
                <p
                  className='text-destructive text-xs'
                  role='alert'
                  data-testid='maas-vendor-import-error'
                >
                  {importBatchError}
                </p>
              )}
            </div>
            <div className='flex justify-end gap-2 pt-2'>
              <Button
                type='button'
                variant='outline'
                onClick={() => setImportBatchDialogOpen(false)}
              >
                {t('Cancel')}
              </Button>
              <Button
                type='submit'
                disabled={
                  !canWrite ||
                  importVendorBatchMutation.isPending ||
                  !importBatchJson.trim()
                }
              >
                {t('Import Batch')}
              </Button>
            </div>
          </form>
        </Dialog>
      )}

      {/* Inspect Vendor Batch Items Dialog */}
      {showOperations && (
        <Dialog
          open={Boolean(inspectBatchPublicId)}
          onOpenChange={(open) => {
            if (!open) {
              setInspectBatchPublicId(null)
              setInspectItemsPage(1)
              setVendorApprovalNote('')
            }
          }}
          title={t('Vendor Batch Items')}
          description={
            inspectBatchPublicId
              ? t('Inspect and approve or reject variance items for batch {{id}}.', {
                  id: inspectBatchPublicId,
                })
              : undefined
          }
          contentClassName='sm:max-w-4xl'
        >
          {renderVendorBatchDetailContent()}
        </Dialog>
      )}

      {/* Migrate Legacy Balance Dialog */}
      {showOperations && (
        <Dialog
          open={migrateBalanceDialogOpen}
          onOpenChange={(open) => {
            setMigrateBalanceDialogOpen(open)
            if (!open) {
              setMigrateOrgPublicId('')
              setMigrateLegacyUserId('')
              setMigrateAmountQuota('')
              setMigrateFundingSource('legacy_paid')
              setMigrateResponsibleParty('')
              setMigrateReferenceNote('')
            }
          }}
          title={t('Migrate Legacy Balance')}
          description={t(
            'Transfer an idempotent opening balance from a legacy user account into a MaaS organization.'
          )}
        >
          <form
            className='flex flex-col gap-4'
            onSubmit={(event) => {
              event.preventDefault()
              if (!canWrite) return
              const trimmedOrg = migrateOrgPublicId.trim()
              const parsedLegacyUserId = Number.parseInt(
                migrateLegacyUserId.trim(),
                10
              )
              const parsedAmount = Number.parseInt(
                migrateAmountQuota.trim(),
                10
              )
              const trimmedParty = migrateResponsibleParty.trim()
              const trimmedNote = migrateReferenceNote.trim()
              if (
                !trimmedOrg ||
                !Number.isInteger(parsedLegacyUserId) ||
                parsedLegacyUserId <= 0 ||
                !Number.isInteger(parsedAmount) ||
                parsedAmount <= 0 ||
                !trimmedParty
              ) {
                return
              }
              migrateLegacyBalanceMutation.mutate({
                orgPublicId: trimmedOrg,
                legacy_user_id: parsedLegacyUserId,
                amount_quota: parsedAmount,
                funding_source: migrateFundingSource,
                responsible_party: trimmedParty,
                ...(trimmedNote ? { reference_note: trimmedNote } : {}),
              })
            }}
          >
            {canRead && (
              <div className='flex flex-col gap-1.5'>
                <Label htmlFor='maas-admin-migrate-org-picker'>
                  {t('Organization Picker')}
                </Label>
                <NativeSelect
                  id='maas-admin-migrate-org-picker'
                  aria-label={t('Organization Picker')}
                  className='w-full'
                  value={
                    organizationOptions.some(
                      (org) => org.public_id === migrateOrgPublicId
                    )
                      ? migrateOrgPublicId
                      : ''
                  }
                  onChange={(event) => {
                    if (event.target.value) {
                      setMigrateOrgPublicId(event.target.value)
                    }
                  }}
                >
                  <NativeSelectOption value=''>
                    {organizationsQuery.isLoading
                      ? t('Loading organizations...')
                      : t('Select an organization')}
                  </NativeSelectOption>
                  {organizationOptions.map((org) => (
                    <NativeSelectOption
                      key={org.public_id}
                      value={org.public_id}
                    >
                      {`${org.name} (${org.public_id})`}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              </div>
            )}
            <div className='flex flex-col gap-1.5'>
              <Label htmlFor='maas-admin-migrate-org-id'>
                {t('Organization Public ID')}
              </Label>
              <Input
                id='maas-admin-migrate-org-id'
                value={migrateOrgPublicId}
                onChange={(event) => setMigrateOrgPublicId(event.target.value)}
                placeholder='org_...'
                required
              />
            </div>
            <div className='grid gap-3 sm:grid-cols-2'>
              <div className='flex flex-col gap-1.5'>
                <Label htmlFor='maas-admin-migrate-legacy-user-id'>
                  {t('Legacy User ID')}
                </Label>
                <Input
                  id='maas-admin-migrate-legacy-user-id'
                  type='number'
                  min={1}
                  step={1}
                  value={migrateLegacyUserId}
                  onChange={(event) =>
                    setMigrateLegacyUserId(event.target.value)
                  }
                  placeholder='1001'
                  required
                />
              </div>
              <div className='flex flex-col gap-1.5'>
                <Label htmlFor='maas-admin-migrate-amount'>
                  {t('Amount (Quota)')}
                </Label>
                <Input
                  id='maas-admin-migrate-amount'
                  type='number'
                  min={1}
                  step={1}
                  value={migrateAmountQuota}
                  onChange={(event) =>
                    setMigrateAmountQuota(event.target.value)
                  }
                  placeholder='500000'
                  required
                />
              </div>
            </div>
            <div className='grid gap-3 sm:grid-cols-2'>
              <div className='flex flex-col gap-1.5'>
                <Label htmlFor='maas-admin-migrate-funding-source'>
                  {t('Funding Source')}
                </Label>
                <NativeSelect
                  id='maas-admin-migrate-funding-source'
                  aria-label={t('Funding Source')}
                  className='w-full'
                  value={migrateFundingSource}
                  onChange={(event) =>
                    setMigrateFundingSource(
                      event.target.value as LegacyFundingSource
                    )
                  }
                >
                  <NativeSelectOption value='legacy_paid'>
                    {t('Legacy Paid')}
                  </NativeSelectOption>
                  <NativeSelectOption value='legacy_grant'>
                    {t('Legacy Grant')}
                  </NativeSelectOption>
                </NativeSelect>
              </div>
              <div className='flex flex-col gap-1.5'>
                <Label htmlFor='maas-admin-migrate-responsible-party'>
                  {t('Responsible Party')}
                </Label>
                <Input
                  id='maas-admin-migrate-responsible-party'
                  value={migrateResponsibleParty}
                  onChange={(event) =>
                    setMigrateResponsibleParty(event.target.value)
                  }
                  placeholder={t('e.g. finance-ops')}
                  required
                />
              </div>
            </div>
            <div className='flex flex-col gap-1.5'>
              <Label htmlFor='maas-admin-migrate-reference-note'>
                {t('Reference Note (Optional)')}
              </Label>
              <Input
                id='maas-admin-migrate-reference-note'
                value={migrateReferenceNote}
                onChange={(event) =>
                  setMigrateReferenceNote(event.target.value)
                }
                placeholder={t('e.g. Migration ticket #402')}
              />
            </div>
            <div className='flex justify-end gap-2 pt-2'>
              <Button
                type='button'
                variant='outline'
                onClick={() => setMigrateBalanceDialogOpen(false)}
              >
                {t('Cancel')}
              </Button>
              <Button
                type='submit'
                disabled={
                  !canWrite ||
                  migrateLegacyBalanceMutation.isPending ||
                  !migrateOrgPublicId.trim() ||
                  !(
                    Number.isInteger(Number(migrateLegacyUserId.trim())) &&
                    Number(migrateLegacyUserId.trim()) > 0
                  ) ||
                  !(
                    Number.isInteger(Number(migrateAmountQuota.trim())) &&
                    Number(migrateAmountQuota.trim()) > 0
                  ) ||
                  !migrateResponsibleParty.trim()
                }
              >
                {t('Confirm Migration')}
              </Button>
            </div>
          </form>
        </Dialog>
      )}

      <SecureVerificationDialog {...verification.dialogProps} />
    </div>
  )
}
