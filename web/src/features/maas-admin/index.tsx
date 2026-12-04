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
import axios from 'axios'
import {
  AlertTriangle,
  Boxes,
  CheckCircle2,
  ClipboardCheck,
  GitBranch,
  Link2,
  Rocket,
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
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  NativeSelect,
  NativeSelectOption,
} from '@/components/ui/native-select'
import { TitledCard } from '@/components/ui/titled-card'
import { maasQueryKeys } from '@/features/maas-tenant/query-keys'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import {
  getServerErrorMessage,
  getServerErrorStatus,
} from '@/lib/server-error-message'

import {
  createAdminManualAttestation,
  getAdminRevisionReadiness,
  listAdminCatalogModels,
  listAdminModelProducts,
  listAdminModelRevisions,
  listAdminRevisionBindings,
  parseOperationScenarios,
  publishAdminModelRevision,
  updateAdminModelRevision,
  type AdminCatalogModel,
  type AdminEndpointBinding,
  type AdminModelProduct,
  type AdminModelRevision,
  type ReadinessCheckItem,
  type VerificationResult,
} from './api'

export interface MaaSAdminWorkspaceProps {
  canWrite?: boolean
  canPublish?: boolean
}

interface PublishConflictState {
  revisionId: string
  status?: number
  code?: string
  message: string
}

function extractPublishError(
  revisionId: string,
  error: unknown,
  fallback: string
): PublishConflictState {
  if (
    axios.isAxiosError<{ code?: string; message?: string }>(error)
  ) {
    return {
      revisionId,
      status: error.response?.status,
      code: error.response?.data?.code,
      message: getServerErrorMessage(error, fallback),
    }
  }
  const maybeResponse =
    typeof error === 'object' && error !== null && 'response' in error
      ? (
          error as {
            response?: {
              status?: number
              data?: { code?: string; message?: string }
            }
          }
        ).response
      : undefined
  return {
    revisionId,
    status: maybeResponse?.status,
    code: maybeResponse?.data?.code,
    message:
      maybeResponse?.data?.message ||
      getServerErrorMessage(error, fallback),
  }
}

function getLifecycleVariant(
  lifecycle: string
): 'success' | 'info' | 'warning' | 'neutral' {
  if (lifecycle === 'published') return 'success'
  if (lifecycle === 'validated') return 'info'
  if (lifecycle === 'draft') return 'warning'
  return 'neutral'
}

export function MaaSAdminWorkspace(props: MaaSAdminWorkspaceProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()

  const canWrite = props.canWrite ?? true
  const canPublish = props.canPublish ?? true

  const [selectedModelId, setSelectedModelId] = React.useState<string | null>(
    null
  )
  const [selectedRevisionId, setSelectedRevisionId] = React.useState<
    string | null
  >(null)
  const [publishConflict, setPublishConflict] =
    React.useState<PublishConflictState | null>(null)
  const [attestBinding, setAttestBinding] =
    React.useState<AdminEndpointBinding | null>(null)
  const [attestOperation, setAttestOperation] = React.useState('chat')
  const [attestScenario, setAttestScenario] = React.useState('default')
  const [attestResult, setAttestResult] =
    React.useState<VerificationResult>('passed')
  const [attestRef, setAttestRef] = React.useState('')

  const attestBindingScenarios = React.useMemo(
    () =>
      attestBinding
        ? parseOperationScenarios(attestBinding.operation_scenarios)
        : [],
    [attestBinding]
  )

  const handleOpenAttestDialog = React.useCallback(
    (binding: AdminEndpointBinding) => {
      const scenarios = parseOperationScenarios(binding.operation_scenarios)
      setAttestBinding(binding)
      if (scenarios.length > 0) {
        setAttestOperation(scenarios[0].operation)
        setAttestScenario(scenarios[0].scenario)
      } else {
        setAttestOperation('chat')
        setAttestScenario('default')
      }
      setAttestResult('passed')
      setAttestRef('')
    },
    []
  )

  const productsQuery = useQuery({
    queryKey: maasQueryKeys.adminProducts(),
    queryFn: ({ signal }) => listAdminModelProducts(undefined, signal),
  })

  const modelsQuery = useQuery({
    queryKey: maasQueryKeys.adminCatalogModels(),
    queryFn: ({ signal }) => listAdminCatalogModels(undefined, signal),
  })

  const models = React.useMemo(
    () => modelsQuery.data?.items ?? [],
    [modelsQuery.data?.items]
  )

  React.useEffect(() => {
    if (!selectedModelId && models.length > 0) {
      setSelectedModelId(models[0].public_id)
    }
  }, [selectedModelId, models])

  const revisionsQuery = useQuery({
    queryKey: maasQueryKeys.adminModelRevisions(selectedModelId ?? ''),
    queryFn: ({ signal }) =>
      listAdminModelRevisions(selectedModelId as string, undefined, signal),
    enabled: Boolean(selectedModelId),
  })

  const revisions = React.useMemo(
    () => revisionsQuery.data?.items ?? [],
    [revisionsQuery.data?.items]
  )

  React.useEffect(() => {
    if (!selectedRevisionId && revisions.length > 0) {
      setSelectedRevisionId(revisions[0].public_id)
    }
  }, [selectedRevisionId, revisions])

  const bindingsQuery = useQuery({
    queryKey: maasQueryKeys.adminRevisionBindings(selectedRevisionId ?? ''),
    queryFn: ({ signal }) =>
      listAdminRevisionBindings(selectedRevisionId as string, signal),
    enabled: Boolean(selectedRevisionId),
  })

  const readinessQuery = useQuery({
    queryKey: maasQueryKeys.adminRevisionReadiness(selectedRevisionId ?? ''),
    queryFn: ({ signal }) =>
      getAdminRevisionReadiness(selectedRevisionId as string, signal),
    enabled: Boolean(selectedRevisionId),
  })

  const validateMutation = useMutation({
    retry: false,
    mutationFn: (revision: AdminModelRevision) =>
      updateAdminModelRevision(revision.public_id, {
        validate: true,
        expected_version: revision.version,
      }),
    onSuccess: () => {
      toast.success(t('Revision statically validated'))
      if (selectedModelId) {
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.adminModelRevisions(selectedModelId),
        })
      }
    },
    onError: (error, revision) => {
      if (getServerErrorStatus(error) === 409) {
        if (selectedModelId) {
          void queryClient.invalidateQueries({
            queryKey: maasQueryKeys.adminModelRevisions(selectedModelId),
          })
        }
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.adminRevisionReadiness(revision.public_id),
        })
        toast.error(
          t(
            'Resource was modified by another request. Data has been refreshed; please retry.'
          )
        )
        return
      }
      handleServerError(error, t('Failed to validate revision'))
    },
  })

  // P1 A07 publish: no MFA prompt in P1; surfaces server 409 pricing_not_ready.
  const publishMutation = useMutation({
    retry: false,
    mutationFn: (revision: AdminModelRevision) =>
      publishAdminModelRevision(revision.public_id, {
        expected_version: revision.version,
      }),
    onMutate: () => {
      setPublishConflict(null)
    },
    onSuccess: () => {
      toast.success(t('Revision published'))
      if (selectedModelId) {
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.adminModelRevisions(selectedModelId),
        })
      }
    },
    onError: (error, revision) => {
      const conflict = extractPublishError(
        revision.public_id,
        error,
        t('Revision cannot be published yet')
      )
      setPublishConflict(conflict)
      if (conflict.status === 409) {
        if (selectedModelId) {
          void queryClient.invalidateQueries({
            queryKey: maasQueryKeys.adminModelRevisions(selectedModelId),
          })
        }
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.adminRevisionReadiness(revision.public_id),
        })
        if (conflict.code === 'version_conflict') {
          toast.error(
            t(
              'Resource was modified by another request. Data has been refreshed; please retry.'
            )
          )
        }
      }
    },
  })

  const attestMutation = useMutation({
    retry: false,
    mutationFn: async () => {
      if (!attestBinding) throw new Error('No binding selected')
      return createAdminManualAttestation(attestBinding.public_id, {
        operation: attestOperation,
        scenario: attestScenario,
        result: attestResult,
        evidence_ref: attestRef.trim() || undefined,
      })
    },
    onSuccess: () => {
      setAttestBinding(null)
      setAttestRef('')
      setAttestResult('passed')
      toast.success(t('Manual attestation recorded'))
      if (selectedRevisionId) {
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.adminRevisionReadiness(selectedRevisionId),
        })
      }
    },
    onError: (error) => {
      handleServerError(error, t('Failed to record manual attestation'))
    },
  })

  const productColumns = React.useMemo<
    StaticDataTableColumn<AdminModelProduct>[]
  >(
    () => [
      {
        id: 'product_key',
        header: t('Product Key'),
        cell: (row) => <span className='font-mono text-sm'>{row.product_key}</span>,
      },
      {
        id: 'name',
        header: t('Name'),
        cell: (row) => <span className='font-medium'>{row.name}</span>,
      },
      {
        id: 'developer_key',
        header: t('Developer'),
        cell: (row) => <Badge variant='outline'>{row.developer_key}</Badge>,
      },
      {
        id: 'status',
        header: t('Status'),
        cell: (row) => (
          <StatusBadge
            label={row.status}
            variant={row.status === 'active' ? 'success' : 'neutral'}
            copyable={false}
          />
        ),
      },
    ],
    [t]
  )

  const modelColumns = React.useMemo<StaticDataTableColumn<AdminCatalogModel>[]>(
    () => [
      {
        id: 'public_model_id',
        header: t('Public Model ID'),
        cell: (row) => (
          <span className='font-mono text-sm font-medium'>
            {row.public_model_id}
          </span>
        ),
      },
      {
        id: 'visibility',
        header: t('Visibility'),
        cell: (row) => <Badge variant='outline'>{row.visibility}</Badge>,
      },
      {
        id: 'version',
        header: t('Version'),
        cell: (row) => (
          <span className='text-muted-foreground text-sm'>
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
            variant={selectedModelId === row.public_id ? 'default' : 'outline'}
            onClick={() => {
              setSelectedModelId(row.public_id)
              setSelectedRevisionId(null)
              setPublishConflict(null)
            }}
          >
            {t('Manage Revisions')}
          </Button>
        ),
      },
    ],
    [locale, selectedModelId, t]
  )

  const revisionColumns = React.useMemo<
    StaticDataTableColumn<AdminModelRevision>[]
  >(
    () => [
      {
        id: 'revision',
        header: t('Revision'),
        cell: (row) => (
          <span className='font-mono text-sm font-medium'>{row.revision}</span>
        ),
      },
      {
        id: 'lifecycle',
        header: t('Lifecycle'),
        cell: (row) => (
          <StatusBadge
            label={row.lifecycle}
            variant={getLifecycleVariant(row.lifecycle)}
            copyable={false}
          />
        ),
      },
      {
        id: 'schema_version',
        header: t('Schema Version'),
        cell: (row) => (
          <span className='text-muted-foreground text-sm'>
            v{formatNumber(row.schema_version, locale)}
          </span>
        ),
      },
      {
        id: 'actions',
        header: t('Actions'),
        cell: (row) => (
          <div className='flex flex-wrap gap-1.5'>
            <Button
              type='button'
              size='sm'
              variant='outline'
              onClick={() => {
                setSelectedRevisionId(row.public_id)
                setPublishConflict(null)
              }}
            >
              {t('Inspect Readiness')}
            </Button>
            {row.lifecycle === 'draft' && (
              <Button
                type='button'
                size='sm'
                variant='secondary'
                disabled={!canWrite || validateMutation.isPending}
                onClick={() => validateMutation.mutate(row)}
              >
                <CheckCircle2 className='mr-1 size-3.5' aria-hidden='true' />
                {t('Validate Draft')}
              </Button>
            )}
            <Button
              type='button'
              size='sm'
              disabled={!canPublish || publishMutation.isPending}
              onClick={() => publishMutation.mutate(row)}
            >
              <Rocket className='mr-1 size-3.5' aria-hidden='true' />
              {t('Publish Revision')}
            </Button>
          </div>
        ),
      },
    ],
    [canPublish, canWrite, locale, publishMutation, t, validateMutation]
  )

  const bindingColumns = React.useMemo<
    StaticDataTableColumn<AdminEndpointBinding>[]
  >(
    () => [
      {
        id: 'upstream_model',
        header: t('Upstream Model'),
        cell: (row) => (
          <span className='font-mono text-sm'>{row.upstream_model}</span>
        ),
      },
      {
        id: 'protocol',
        header: t('Protocol'),
        cell: (row) => <Badge variant='outline'>{row.protocol}</Badge>,
      },
      {
        id: 'operation_scenarios',
        header: t('Operation Scenarios'),
        cell: (row) => (
          <div className='flex flex-wrap gap-1'>
            {parseOperationScenarios(row.operation_scenarios).map((sc) => (
              <Badge
                key={`${sc.operation}:${sc.scenario}`}
                variant='secondary'
              >
                {sc.operation}:{sc.scenario}
              </Badge>
            ))}
          </div>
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
            disabled={!canWrite}
            onClick={() => handleOpenAttestDialog(row)}
          >
            {t('Record Manual Attestation')}
          </Button>
        ),
      },
    ],
    [canWrite, handleOpenAttestDialog, t]
  )

  if (productsQuery.isLoading || modelsQuery.isLoading) {
    return <LoadingState message={t('Loading catalog governance...')} />
  }

  if (productsQuery.isError || modelsQuery.isError) {
    return (
      <ErrorState
        title={t('Failed to load catalog governance')}
        onRetry={() => {
          void productsQuery.refetch()
          void modelsQuery.refetch()
        }}
      />
    )
  }

  const readinessEntries: Array<[string, ReadinessCheckItem]> =
    readinessQuery.data?.checks
      ? Object.entries(readinessQuery.data.checks)
      : []
  const notReadyReasons = readinessQuery.data?.not_ready_reasons ?? []

  const renderReadinessContent = () => {
    if (readinessQuery.isLoading) {
      return <LoadingState message={t('Checking readiness...')} />
    }
    if (readinessQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load publication readiness')}
          onRetry={() => void readinessQuery.refetch()}
        />
      )
    }
    return (
      <div className='flex flex-col gap-3'>
        <div className='grid gap-2 sm:grid-cols-2'>
          {readinessEntries.map(([gate, item]) => {
            const isReady = item.status === 'ready'
            const firstReason = item.reasons?.[0]
            return (
              <div
                key={gate}
                data-testid={`maas-readiness-gate-${gate}`}
                className='flex items-center justify-between rounded-md border px-3 py-2 text-sm'
              >
                <span className='font-medium capitalize'>{gate}</span>
                <StatusBadge
                  label={
                    isReady ? t('Ready') : (firstReason ?? t('Not Ready'))
                  }
                  variant={isReady ? 'success' : 'danger'}
                  copyable={false}
                />
              </div>
            )
          })}
        </div>
        {notReadyReasons.length > 0 && (
          <div
            className='flex flex-wrap gap-1.5'
            data-testid='maas-readiness-blocking-reasons'
          >
            {notReadyReasons.map((reason) => (
              <Badge key={reason} variant='destructive'>
                {reason}
              </Badge>
            ))}
          </div>
        )}
      </div>
    )
  }

  const renderBindingsContent = () => {
    if (bindingsQuery.isLoading) {
      return <LoadingState message={t('Loading endpoint bindings...')} />
    }
    if (bindingsQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load endpoint bindings')}
          onRetry={() => void bindingsQuery.refetch()}
        />
      )
    }
    return (
      <StaticDataTable
        columns={bindingColumns}
        data={bindingsQuery.data?.items ?? []}
        getRowKey={(row) => row.public_id}
        emptyContent={
          <EmptyState
            className='min-h-[120px]'
            title={t('No endpoint bindings configured')}
          />
        }
      />
    )
  }

  return (
    <div className='flex flex-col gap-6'>
      {/* Model Products (A01) */}
      <TitledCard
        title={t('Model Products')}
        description={t('Developer product families managed by platform admins.')}
        icon={<Boxes className='size-5' aria-hidden='true' />}
      >
        <StaticDataTable
          columns={productColumns}
          data={productsQuery.data?.items ?? []}
          getRowKey={(row) => row.public_id}
          emptyContent={
            <EmptyState
              className='min-h-[120px]'
              title={t('No model products yet')}
            />
          }
        />
      </TitledCard>

      {/* Catalog Models (A02) */}
      <TitledCard
        title={t('Catalog Models')}
        description={t('Strict public model identities and preview pointers.')}
        icon={<GitBranch className='size-5' aria-hidden='true' />}
      >
        <StaticDataTable
          columns={modelColumns}
          data={models}
          getRowKey={(row) => row.public_id}
          emptyContent={
            <EmptyState
              className='min-h-[120px]'
              title={t('No catalog models yet')}
            />
          }
        />
      </TitledCard>

      {/* Revisions (A03 / A07) */}
      {selectedModelId && (
        <TitledCard
          title={t('Model Revisions')}
          description={t(
            'Draft validation, capability contract hashes, and release governance.'
          )}
          icon={<ClipboardCheck className='size-5' aria-hidden='true' />}
        >
          {publishConflict && (
            <Alert
              variant='destructive'
              className='mb-4'
              data-testid='maas-publish-conflict-alert'
            >
              <AlertTriangle className='size-4' aria-hidden='true' />
              <AlertTitle>
                {publishConflict.status
                  ? `${publishConflict.status} ${publishConflict.code ?? ''}`.trim()
                  : (publishConflict.code ?? t('Publish blocked'))}
              </AlertTitle>
              <AlertDescription>{publishConflict.message}</AlertDescription>
            </Alert>
          )}

          <StaticDataTable
            columns={revisionColumns}
            data={revisions}
            getRowKey={(row) => row.public_id}
            emptyContent={
              <EmptyState
                className='min-h-[120px]'
                title={t('No revisions found for this model')}
              />
            }
          />
        </TitledCard>
      )}

      {/* A06 Readiness & A04/A05 Endpoint Bindings */}
      {selectedRevisionId && (
        <div className='grid gap-6 lg:grid-cols-2'>
          <TitledCard
            title={t('Publication Readiness')}
            description={t(
              'Per-gate checks for schema, route, evidence, pricing, funding, and delivery.'
            )}
            icon={<ClipboardCheck className='size-5' aria-hidden='true' />}
          >
            {renderReadinessContent()}
          </TitledCard>

          <TitledCard
            title={t('Endpoint Bindings')}
            description={t(
              'Upstream channel bindings and manual attestation records.'
            )}
            icon={<Link2 className='size-5' aria-hidden='true' />}
          >
            {renderBindingsContent()}
          </TitledCard>
        </div>
      )}

      {/* A05 Manual Attestation Dialog */}
      <Dialog
        open={attestBinding !== null}
        onOpenChange={(open) => {
          if (!open) setAttestBinding(null)
        }}
        title={t('Record Manual Attestation')}
        description={t(
          'Manual attestations are audit records only and do not count as trusted contract_test evidence.'
        )}
      >
        <form
          className='flex flex-col gap-4'
          onSubmit={(event) => {
            event.preventDefault()
            attestMutation.mutate()
          }}
        >
          {attestBindingScenarios.length > 0 && (
            <div className='flex flex-col gap-1.5'>
              <Label htmlFor='maas-attest-scenario-select'>
                {t('Operation Scenario')}
              </Label>
              <NativeSelect
                id='maas-attest-scenario-select'
                aria-label={t('Operation Scenario')}
                className='w-full'
                value={`${attestOperation}:${attestScenario}`}
                onChange={(event) => {
                  const selected = attestBindingScenarios.find(
                    (sc) => `${sc.operation}:${sc.scenario}` === event.target.value
                  )
                  if (selected) {
                    setAttestOperation(selected.operation)
                    setAttestScenario(selected.scenario)
                  }
                }}
              >
                {attestBindingScenarios.map((sc) => {
                  const value = `${sc.operation}:${sc.scenario}`
                  return (
                    <NativeSelectOption key={value} value={value}>
                      {value}
                    </NativeSelectOption>
                  )
                })}
              </NativeSelect>
            </div>
          )}
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-attest-op'>{t('Operation')}</Label>
            <Input
              id='maas-attest-op'
              value={attestOperation}
              onChange={(event) => setAttestOperation(event.target.value)}
              required
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-attest-scenario'>{t('Scenario')}</Label>
            <Input
              id='maas-attest-scenario'
              value={attestScenario}
              onChange={(event) => setAttestScenario(event.target.value)}
              required
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-attest-result'>
              {t('Verification Result')}
            </Label>
            <NativeSelect
              id='maas-attest-result'
              aria-label={t('Verification Result')}
              className='w-full'
              value={attestResult}
              onChange={(event) =>
                setAttestResult(event.target.value as VerificationResult)
              }
            >
              <NativeSelectOption value='passed'>
                {t('Passed')}
              </NativeSelectOption>
              <NativeSelectOption value='failed'>
                {t('Failed')}
              </NativeSelectOption>
            </NativeSelect>
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-attest-ref'>{t('Evidence Reference')}</Label>
            <Input
              id='maas-attest-ref'
              value={attestRef}
              onChange={(event) => setAttestRef(event.target.value)}
              placeholder={t('Ticket or audit reference URL')}
            />
          </div>
          <div className='flex justify-end gap-2 pt-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => setAttestBinding(null)}
            >
              {t('Cancel')}
            </Button>
            <Button type='submit' disabled={attestMutation.isPending}>
              {t('Submit Attestation')}
            </Button>
          </div>
        </form>
      </Dialog>
    </div>
  )
}
