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
  Eye,
  EyeOff,
  GitBranch,
  Link2,
  Plus,
  Rocket,
  X,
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
import type { CatalogVisibility } from '@/features/maas-catalog/types'
import { maasQueryKeys } from '@/features/maas-tenant/query-keys'
import type {
  MaaSOperation,
  OperationScenario,
} from '@/features/maas-tenant/types'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import {
  getServerErrorMessage,
  getServerErrorSources,
  getServerErrorStatus,
} from '@/lib/server-error-message'

import {
  createAdminCatalogModel,
  createAdminManualAttestation,
  createAdminModelProduct,
  createAdminModelRevision,
  createAdminRevisionBinding,
  getAdminRevisionReadiness,
  listAdminCatalogModels,
  listAdminModelProducts,
  listAdminModelRevisions,
  listAdminRevisionBindings,
  parseOperationScenarios,
  publishAdminModelRevision,
  updateAdminCatalogModel,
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

const STANDARD_OPERATIONS: MaaSOperation[] = [
  'chat',
  'responses',
  'image.generate',
  'image.edit',
  'video.generate',
  'audio.synthesize',
  'audio.transcribe',
]

const DEFAULT_CAPABILITY_SCHEMA_TEMPLATE = JSON.stringify(
  {
    modalities: ['text'],
    operations: [
      {
        operation: 'chat',
        scenario: 'default',
        parameters: {
          temperature: { type: 'number', min: 0, max: 2, default: 0 },
          stream: { type: 'boolean', default: false },
        },
      },
    ],
  },
  null,
  2
)

export function MaaSAdminWorkspace(props: MaaSAdminWorkspaceProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()

  const canWrite = props.canWrite ?? true
  const canPublish = props.canPublish ?? true

  const [createProductDialogOpen, setCreateProductDialogOpen] =
    React.useState(false)
  const [productKey, setProductKey] = React.useState('')
  const [productName, setProductName] = React.useState('')
  const [developerKey, setDeveloperKey] = React.useState('')
  const [productDescription, setProductDescription] = React.useState('')

  const [createModelDialogOpen, setCreateModelDialogOpen] =
    React.useState(false)
  const [newPublicModelId, setNewPublicModelId] = React.useState('')
  const [newModelProductId, setNewModelProductId] = React.useState('')
  const [newModelVisibility, setNewModelVisibility] =
    React.useState<CatalogVisibility>('private')

  const [createRevisionDialogOpen, setCreateRevisionDialogOpen] =
    React.useState(false)
  const [newRevisionName, setNewRevisionName] = React.useState('')
  const [newRevisionSchemaVersion, setNewRevisionSchemaVersion] =
    React.useState('1')
  const [newRevisionCapabilitySchema, setNewRevisionCapabilitySchema] =
    React.useState(DEFAULT_CAPABILITY_SCHEMA_TEMPLATE)
  const [revisionSchemaError, setRevisionSchemaError] = React.useState<
    string | null
  >(null)

  const [createBindingDialogOpen, setCreateBindingDialogOpen] =
    React.useState(false)
  const [bindingChannelId, setBindingChannelId] = React.useState('')
  const [bindingUpstreamModel, setBindingUpstreamModel] = React.useState('')
  const [bindingProtocol, setBindingProtocol] = React.useState('openai')
  const [bindingScenarios, setBindingScenarios] = React.useState<
    OperationScenario[]
  >([{ operation: 'chat', scenario: 'default' }])
  const [customBindingOp, setCustomBindingOp] =
    React.useState<MaaSOperation>('chat')
  const [customBindingScenario, setCustomBindingScenario] = React.useState('')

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

  const products = React.useMemo(
    () => productsQuery.data?.items ?? [],
    [productsQuery.data?.items]
  )

  const models = React.useMemo(
    () => modelsQuery.data?.items ?? [],
    [modelsQuery.data?.items]
  )

  const selectedModel = React.useMemo(
    () => models.find((m) => m.public_id === selectedModelId) ?? null,
    [models, selectedModelId]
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

  const createProductMutation = useMutation({
    retry: false,
    mutationFn: (payload: {
      product_key: string
      name: string
      developer_key: string
      description?: string
    }) => createAdminModelProduct(payload),
    onSuccess: () => {
      setCreateProductDialogOpen(false)
      setProductKey('')
      setProductName('')
      setDeveloperKey('')
      setProductDescription('')
      toast.success(t('Model product created'))
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.adminProducts(),
      })
    },
    onError: (error) => {
      handleServerError(error, t('Failed to create model product'))
    },
  })

  const createModelMutation = useMutation({
    retry: false,
    mutationFn: (payload: {
      product_id: number
      public_model_id: string
      visibility: CatalogVisibility
    }) => createAdminCatalogModel(payload),
    onSuccess: (created) => {
      setCreateModelDialogOpen(false)
      setNewPublicModelId('')
      setNewModelVisibility('private')
      setSelectedModelId(created.public_id)
      setSelectedRevisionId(null)
      setPublishConflict(null)
      toast.success(t('Catalog model created'))
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.adminCatalogModels(),
      })
    },
    onError: (error) => {
      handleServerError(error, t('Failed to create catalog model'))
    },
  })

  const updatePreviewMutation = useMutation({
    retry: false,
    mutationFn: (input: {
      model: AdminCatalogModel
      previewRevisionId: number
    }) =>
      updateAdminCatalogModel(input.model.public_id, {
        preview_revision_id: input.previewRevisionId,
        expected_version: input.model.version,
      }),
    onSuccess: (_updated, input) => {
      toast.success(
        input.previewRevisionId === 0
          ? t('Preview revision cleared')
          : t('Preview revision updated')
      )
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.adminCatalogModels(),
      })
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.adminModelRevisions(input.model.public_id),
      })
      void queryClient.invalidateQueries({
        queryKey: ['maas', 'catalog'],
      })
    },
    onError: (error, input) => {
      const isVersionConflict =
        getServerErrorStatus(error) === 409 &&
        getServerErrorSources(error).some(
          (source) => source.code === 'version_conflict'
        )
      if (isVersionConflict) {
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.adminCatalogModels(),
        })
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.adminModelRevisions(input.model.public_id),
        })
        toast.error(
          t(
            'Resource was modified by another request. Data has been refreshed; please retry.'
          )
        )
        return
      }
      handleServerError(error, t('Failed to update preview revision'))
    },
  })

  const handleOpenCreateModelDialog = () => {
    setNewPublicModelId('')
    setNewModelProductId(products[0] ? String(products[0].id) : '')
    setNewModelVisibility('private')
    setCreateModelDialogOpen(true)
  }

  const handleOpenCreateRevisionDialog = () => {
    setNewRevisionName('')
    setNewRevisionSchemaVersion('1')
    setNewRevisionCapabilitySchema(DEFAULT_CAPABILITY_SCHEMA_TEMPLATE)
    setRevisionSchemaError(null)
    setCreateRevisionDialogOpen(true)
  }

  const handleOpenCreateBindingDialog = () => {
    setBindingChannelId('')
    setBindingUpstreamModel('')
    setBindingProtocol('openai')
    setBindingScenarios([{ operation: 'chat', scenario: 'default' }])
    setCustomBindingOp('chat')
    setCustomBindingScenario('')
    setCreateBindingDialogOpen(true)
  }

  const handleToggleBindingDefaultOperation = (
    operation: MaaSOperation,
    checked: boolean
  ) => {
    setBindingScenarios((prev) => {
      const exists = prev.some(
        (sc) => sc.operation === operation && sc.scenario === 'default'
      )
      if (checked) {
        return exists ? prev : [...prev, { operation, scenario: 'default' }]
      }
      return prev.filter(
        (sc) => !(sc.operation === operation && sc.scenario === 'default')
      )
    })
  }

  const handleAddCustomBindingScenario = () => {
    const trimmedScenario = customBindingScenario.trim()
    if (!trimmedScenario) return
    setBindingScenarios((prev) => {
      const exists = prev.some(
        (sc) =>
          sc.operation === customBindingOp && sc.scenario === trimmedScenario
      )
      if (exists) return prev
      return [
        ...prev,
        { operation: customBindingOp, scenario: trimmedScenario },
      ]
    })
    setCustomBindingScenario('')
  }

  const handleRemoveBindingScenario = (target: OperationScenario) => {
    setBindingScenarios((prev) =>
      prev.filter(
        (sc) =>
          !(
            sc.operation === target.operation && sc.scenario === target.scenario
          )
      )
    )
  }

  const createRevisionMutation = useMutation({
    retry: false,
    mutationFn: (input: {
      modelId: string
      revision: string
      schema_version: number
      capability_schema: string
    }) =>
      createAdminModelRevision(input.modelId, {
        revision: input.revision,
        schema_version: input.schema_version,
        capability_schema: input.capability_schema,
      }),
    onSuccess: (created, input) => {
      setCreateRevisionDialogOpen(false)
      setNewRevisionName('')
      setNewRevisionSchemaVersion('1')
      setNewRevisionCapabilitySchema(DEFAULT_CAPABILITY_SCHEMA_TEMPLATE)
      setRevisionSchemaError(null)
      setSelectedRevisionId(created.public_id)
      setPublishConflict(null)
      toast.success(t('Model revision created'))
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.adminModelRevisions(input.modelId),
      })
    },
    onError: (error) => {
      handleServerError(error, t('Failed to create model revision'))
    },
  })

  const createBindingMutation = useMutation({
    retry: false,
    mutationFn: (input: {
      revisionId: string
      channel_id: number
      upstream_model: string
      protocol: string
      operation_scenarios: OperationScenario[]
    }) =>
      createAdminRevisionBinding(input.revisionId, {
        channel_id: input.channel_id,
        upstream_model: input.upstream_model,
        protocol: input.protocol,
        operation_scenarios: input.operation_scenarios,
      }),
    onSuccess: (_created, input) => {
      setCreateBindingDialogOpen(false)
      setBindingChannelId('')
      setBindingUpstreamModel('')
      setBindingProtocol('openai')
      setBindingScenarios([{ operation: 'chat', scenario: 'default' }])
      setCustomBindingScenario('')
      toast.success(t('Endpoint binding created'))
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.adminRevisionBindings(input.revisionId),
      })
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.adminRevisionReadiness(input.revisionId),
      })
    },
    onError: (error) => {
      handleServerError(error, t('Failed to create endpoint binding'))
    },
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
      const isVersionConflict =
        getServerErrorStatus(error) === 409 &&
        getServerErrorSources(error).some(
          (source) => source.code === 'version_conflict'
        )
      if (isVersionConflict) {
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
      const trimmedOperation = attestOperation.trim()
      const trimmedScenario = attestScenario.trim()
      if (!trimmedOperation || !trimmedScenario) {
        throw new Error('Operation and scenario are required')
      }
      return createAdminManualAttestation(attestBinding.public_id, {
        operation: trimmedOperation,
        scenario: trimmedScenario,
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
          <div className='flex items-center gap-1.5'>
            <span className='font-mono text-sm font-medium'>
              {row.revision}
            </span>
            {selectedModel?.preview_revision_id === row.id && (
              <Badge variant='secondary'>{t('Preview')}</Badge>
            )}
          </div>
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
            {selectedModel &&
              selectedModel.preview_revision_id === row.id && (
                <Button
                  type='button'
                  size='sm'
                  variant='outline'
                  disabled={!canWrite || updatePreviewMutation.isPending}
                  onClick={() =>
                    updatePreviewMutation.mutate({
                      model: selectedModel,
                      previewRevisionId: 0,
                    })
                  }
                >
                  <EyeOff className='mr-1 size-3.5' aria-hidden='true' />
                  {t('Clear Preview')}
                </Button>
              )}
            {selectedModel &&
              row.lifecycle === 'validated' &&
              selectedModel.preview_revision_id !== row.id && (
                <Button
                  type='button'
                  size='sm'
                  variant='secondary'
                  disabled={!canWrite || updatePreviewMutation.isPending}
                  onClick={() =>
                    updatePreviewMutation.mutate({
                      model: selectedModel,
                      previewRevisionId: row.id,
                    })
                  }
                >
                  <Eye className='mr-1 size-3.5' aria-hidden='true' />
                  {t('Set as Preview')}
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
    [
      canPublish,
      canWrite,
      locale,
      publishMutation,
      selectedModel,
      t,
      updatePreviewMutation,
      validateMutation,
    ]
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
        action={
          <Button
            type='button'
            size='sm'
            disabled={!canWrite}
            onClick={() => setCreateProductDialogOpen(true)}
          >
            <Plus className='mr-1.5 size-4' aria-hidden='true' />
            {t('Create Product')}
          </Button>
        }
      >
        <StaticDataTable
          columns={productColumns}
          data={products}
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
        action={
          <Button
            type='button'
            size='sm'
            disabled={!canWrite || products.length === 0}
            onClick={handleOpenCreateModelDialog}
          >
            <Plus className='mr-1.5 size-4' aria-hidden='true' />
            {t('Create Catalog Model')}
          </Button>
        }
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
          action={
            <Button
              type='button'
              size='sm'
              disabled={!canWrite}
              onClick={handleOpenCreateRevisionDialog}
            >
              <Plus className='mr-1.5 size-4' aria-hidden='true' />
              {t('Create Revision')}
            </Button>
          }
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
            action={
              <Button
                type='button'
                size='sm'
                disabled={!canWrite}
                onClick={handleOpenCreateBindingDialog}
              >
                <Plus className='mr-1.5 size-4' aria-hidden='true' />
                {t('Add Endpoint Binding')}
              </Button>
            }
          >
            {renderBindingsContent()}
          </TitledCard>
        </div>
      )}

      {/* A01 Create Product Dialog */}
      <Dialog
        open={createProductDialogOpen}
        onOpenChange={(open) => {
          setCreateProductDialogOpen(open)
          if (!open) {
            setProductKey('')
            setProductName('')
            setDeveloperKey('')
            setProductDescription('')
          }
        }}
        title={t('Create Product')}
        description={t(
          'Register a developer product family to organize catalog models.'
        )}
      >
        <form
          className='flex flex-col gap-4'
          onSubmit={(event) => {
            event.preventDefault()
            const trimmedKey = productKey.trim()
            const trimmedName = productName.trim()
            const trimmedDeveloper = developerKey.trim()
            if (!trimmedKey || !trimmedName || !trimmedDeveloper) return
            createProductMutation.mutate({
              product_key: trimmedKey,
              name: trimmedName,
              developer_key: trimmedDeveloper,
              description: productDescription.trim() || undefined,
            })
          }}
        >
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-admin-product-key'>{t('Product Key')}</Label>
            <Input
              id='maas-admin-product-key'
              value={productKey}
              onChange={(event) => setProductKey(event.target.value)}
              placeholder={t('e.g. openai-gpt')}
              required
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-admin-product-name'>{t('Name')}</Label>
            <Input
              id='maas-admin-product-name'
              value={productName}
              onChange={(event) => setProductName(event.target.value)}
              placeholder={t('e.g. OpenAI GPT')}
              required
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-admin-developer-key'>
              {t('Developer Key')}
            </Label>
            <Input
              id='maas-admin-developer-key'
              value={developerKey}
              onChange={(event) => setDeveloperKey(event.target.value)}
              placeholder={t('e.g. openai')}
              required
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-admin-product-description'>
              {t('Description')}
            </Label>
            <Textarea
              id='maas-admin-product-description'
              value={productDescription}
              onChange={(event) => setProductDescription(event.target.value)}
              placeholder={t('Optional product family summary')}
            />
          </div>
          <div className='flex justify-end gap-2 pt-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => setCreateProductDialogOpen(false)}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              disabled={
                createProductMutation.isPending ||
                !productKey.trim() ||
                !productName.trim() ||
                !developerKey.trim()
              }
            >
              {t('Create Product')}
            </Button>
          </div>
        </form>
      </Dialog>

      {/* A02 Create Catalog Model Dialog */}
      <Dialog
        open={createModelDialogOpen}
        onOpenChange={(open) => {
          setCreateModelDialogOpen(open)
          if (!open) {
            setNewPublicModelId('')
            setNewModelVisibility('private')
          }
        }}
        title={t('Create Catalog Model')}
        description={t(
          'Define a strict public model identity under an existing product family.'
        )}
      >
        <form
          className='flex flex-col gap-4'
          onSubmit={(event) => {
            event.preventDefault()
            const trimmedModelId = newPublicModelId.trim()
            const parsedProductId = Number(newModelProductId)
            if (
              !trimmedModelId ||
              !Number.isInteger(parsedProductId) ||
              parsedProductId <= 0
            ) {
              return
            }
            createModelMutation.mutate({
              public_model_id: trimmedModelId,
              product_id: parsedProductId,
              visibility: newModelVisibility,
            })
          }}
        >
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-admin-public-model-id'>
              {t('Public Model ID')}
            </Label>
            <Input
              id='maas-admin-public-model-id'
              value={newPublicModelId}
              onChange={(event) => setNewPublicModelId(event.target.value)}
              placeholder={t('e.g. gpt-4o')}
              required
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-admin-model-product'>{t('Product')}</Label>
            <NativeSelect
              id='maas-admin-model-product'
              aria-label={t('Product')}
              className='w-full'
              value={newModelProductId}
              onChange={(event) => setNewModelProductId(event.target.value)}
            >
              {products.map((prod) => (
                <NativeSelectOption key={prod.public_id} value={String(prod.id)}>
                  {`${prod.name} (${prod.product_key})`}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-admin-model-visibility'>
              {t('Visibility')}
            </Label>
            <NativeSelect
              id='maas-admin-model-visibility'
              aria-label={t('Visibility')}
              className='w-full'
              value={newModelVisibility}
              onChange={(event) =>
                setNewModelVisibility(event.target.value as CatalogVisibility)
              }
            >
              <NativeSelectOption value='private'>
                {t('Private')}
              </NativeSelectOption>
              <NativeSelectOption value='public'>
                {t('Public')}
              </NativeSelectOption>
              <NativeSelectOption value='unlisted'>
                {t('Unlisted')}
              </NativeSelectOption>
            </NativeSelect>
          </div>
          <div className='flex justify-end gap-2 pt-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => setCreateModelDialogOpen(false)}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              disabled={
                createModelMutation.isPending ||
                !newPublicModelId.trim() ||
                !newModelProductId
              }
            >
              {t('Create Catalog Model')}
            </Button>
          </div>
        </form>
      </Dialog>

      {/* A03 Create Revision (Draft) Dialog */}
      <Dialog
        open={createRevisionDialogOpen}
        onOpenChange={(open) => {
          setCreateRevisionDialogOpen(open)
          if (!open) {
            setNewRevisionName('')
            setNewRevisionSchemaVersion('1')
            setNewRevisionCapabilitySchema(DEFAULT_CAPABILITY_SCHEMA_TEMPLATE)
            setRevisionSchemaError(null)
          }
        }}
        title={t('Create Revision')}
        description={t(
          'Create a draft model revision with its capability schema JSON.'
        )}
      >
        <form
          className='flex flex-col gap-4'
          onSubmit={(event) => {
            event.preventDefault()
            if (!selectedModelId) return
            const trimmedRevision = newRevisionName.trim()
            const parsedSchemaVersion = Number(newRevisionSchemaVersion)
            const trimmedSchema = newRevisionCapabilitySchema.trim()
            if (
              !trimmedRevision ||
              !Number.isInteger(parsedSchemaVersion) ||
              parsedSchemaVersion <= 0 ||
              !trimmedSchema
            ) {
              return
            }
            try {
              const parsed: unknown = JSON.parse(trimmedSchema)
              if (
                !parsed ||
                typeof parsed !== 'object' ||
                Array.isArray(parsed)
              ) {
                setRevisionSchemaError(
                  t('Capability schema must be a valid JSON object')
                )
                return
              }
            } catch {
              setRevisionSchemaError(
                t('Capability schema must be valid JSON')
              )
              return
            }
            setRevisionSchemaError(null)
            createRevisionMutation.mutate({
              modelId: selectedModelId,
              revision: trimmedRevision,
              schema_version: parsedSchemaVersion,
              capability_schema: trimmedSchema,
            })
          }}
        >
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-admin-revision-name'>{t('Revision')}</Label>
            <Input
              id='maas-admin-revision-name'
              value={newRevisionName}
              onChange={(event) => setNewRevisionName(event.target.value)}
              placeholder={t('e.g. v1')}
              required
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-admin-revision-schema-version'>
              {t('Schema Version')}
            </Label>
            <Input
              id='maas-admin-revision-schema-version'
              type='number'
              min={1}
              step={1}
              value={newRevisionSchemaVersion}
              onChange={(event) =>
                setNewRevisionSchemaVersion(event.target.value)
              }
              required
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-admin-revision-capability-schema'>
              {t('Capability Schema (JSON)')}
            </Label>
            <Textarea
              id='maas-admin-revision-capability-schema'
              className='min-h-[180px] font-mono text-xs'
              value={newRevisionCapabilitySchema}
              onChange={(event) => {
                setNewRevisionCapabilitySchema(event.target.value)
                if (revisionSchemaError) setRevisionSchemaError(null)
              }}
              required
            />
            {revisionSchemaError && (
              <p className='text-destructive text-xs'>{revisionSchemaError}</p>
            )}
          </div>
          <div className='flex justify-end gap-2 pt-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => setCreateRevisionDialogOpen(false)}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              disabled={
                createRevisionMutation.isPending ||
                !newRevisionName.trim() ||
                !newRevisionCapabilitySchema.trim()
              }
            >
              {t('Create Revision')}
            </Button>
          </div>
        </form>
      </Dialog>

      {/* A04 Create Endpoint Binding Dialog */}
      <Dialog
        open={createBindingDialogOpen}
        onOpenChange={(open) => {
          setCreateBindingDialogOpen(open)
          if (!open) {
            setBindingChannelId('')
            setBindingUpstreamModel('')
            setBindingProtocol('openai')
            setBindingScenarios([{ operation: 'chat', scenario: 'default' }])
            setCustomBindingOp('chat')
            setCustomBindingScenario('')
          }
        }}
        title={t('Add Endpoint Binding')}
        description={t(
          'Bind an upstream channel, model name, protocol, and operation scenarios to this revision.'
        )}
      >
        <form
          className='flex flex-col gap-4'
          onSubmit={(event) => {
            event.preventDefault()
            if (!selectedRevisionId) return
            const parsedChannelId = Number(bindingChannelId)
            const trimmedUpstream = bindingUpstreamModel.trim()
            const trimmedProtocol = bindingProtocol.trim()
            if (
              !Number.isInteger(parsedChannelId) ||
              parsedChannelId <= 0 ||
              !trimmedUpstream ||
              !trimmedProtocol ||
              bindingScenarios.length === 0
            ) {
              return
            }
            createBindingMutation.mutate({
              revisionId: selectedRevisionId,
              channel_id: parsedChannelId,
              upstream_model: trimmedUpstream,
              protocol: trimmedProtocol,
              operation_scenarios: bindingScenarios,
            })
          }}
        >
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-admin-binding-channel-id'>
              {t('Channel ID')}
            </Label>
            <Input
              id='maas-admin-binding-channel-id'
              type='number'
              min={1}
              step={1}
              value={bindingChannelId}
              onChange={(event) => setBindingChannelId(event.target.value)}
              placeholder={t('e.g. 5')}
              required
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-admin-binding-upstream-model'>
              {t('Upstream Model')}
            </Label>
            <Input
              id='maas-admin-binding-upstream-model'
              value={bindingUpstreamModel}
              onChange={(event) => setBindingUpstreamModel(event.target.value)}
              placeholder={t('e.g. gpt-4o-2024-11-20')}
              required
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-admin-binding-protocol'>{t('Protocol')}</Label>
            <Input
              id='maas-admin-binding-protocol'
              value={bindingProtocol}
              onChange={(event) => setBindingProtocol(event.target.value)}
              placeholder={t('e.g. openai')}
              required
            />
          </div>
          <div className='flex flex-col gap-2'>
            <Label>{t('Operation Scenarios')}</Label>
            <div className='flex flex-wrap gap-3 rounded-md border p-3'>
              {STANDARD_OPERATIONS.map((op) => {
                const inputId = `maas-binding-op-${op}`
                const checked = bindingScenarios.some(
                  (sc) => sc.operation === op && sc.scenario === 'default'
                )
                return (
                  <label
                    key={op}
                    htmlFor={inputId}
                    className='inline-flex cursor-pointer items-center gap-1.5 text-xs'
                  >
                    <Checkbox
                      id={inputId}
                      checked={checked}
                      onCheckedChange={(next) =>
                        handleToggleBindingDefaultOperation(op, Boolean(next))
                      }
                    />
                    <span>{`${op}:default`}</span>
                  </label>
                )
              })}
            </div>
            <div className='flex flex-wrap items-end gap-2'>
              <div className='flex min-w-[140px] flex-1 flex-col gap-1'>
                <Label htmlFor='maas-binding-custom-op'>{t('Operation')}</Label>
                <NativeSelect
                  id='maas-binding-custom-op'
                  aria-label={t('Operation')}
                  className='w-full'
                  value={customBindingOp}
                  onChange={(event) =>
                    setCustomBindingOp(event.target.value as MaaSOperation)
                  }
                >
                  {STANDARD_OPERATIONS.map((op) => (
                    <NativeSelectOption key={op} value={op}>
                      {op}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              </div>
              <div className='flex min-w-[140px] flex-1 flex-col gap-1'>
                <Label htmlFor='maas-binding-custom-scenario'>
                  {t('Scenario')}
                </Label>
                <Input
                  id='maas-binding-custom-scenario'
                  value={customBindingScenario}
                  onChange={(event) =>
                    setCustomBindingScenario(event.target.value)
                  }
                  placeholder={t('e.g. streaming')}
                />
              </div>
              <Button
                type='button'
                size='sm'
                variant='outline'
                disabled={!customBindingScenario.trim()}
                onClick={handleAddCustomBindingScenario}
              >
                {t('Add Scenario')}
              </Button>
            </div>
            {bindingScenarios.length > 0 && (
              <div
                className='flex flex-wrap gap-1.5'
                data-testid='maas-binding-selected-scenarios'
              >
                {bindingScenarios.map((sc) => {
                  const label = `${sc.operation}:${sc.scenario}`
                  return (
                    <Badge
                      key={label}
                      variant='secondary'
                      className='inline-flex items-center gap-1'
                    >
                      <span>{label}</span>
                      <button
                        type='button'
                        className='hover:text-foreground text-muted-foreground rounded-sm p-0.5'
                        aria-label={t('Remove scenario {{scenario}}', {
                          scenario: label,
                        })}
                        onClick={() => handleRemoveBindingScenario(sc)}
                      >
                        <X className='size-3' aria-hidden='true' />
                      </button>
                    </Badge>
                  )
                })}
              </div>
            )}
          </div>
          <div className='flex justify-end gap-2 pt-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => setCreateBindingDialogOpen(false)}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              disabled={
                createBindingMutation.isPending ||
                !bindingChannelId.trim() ||
                !bindingUpstreamModel.trim() ||
                !bindingProtocol.trim() ||
                bindingScenarios.length === 0
              }
            >
              {t('Add Endpoint Binding')}
            </Button>
          </div>
        </form>
      </Dialog>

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
            if (!attestOperation.trim() || !attestScenario.trim()) return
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
              disabled={attestBindingScenarios.length > 0}
              onChange={(event) => setAttestOperation(event.target.value)}
              required
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-attest-scenario'>{t('Scenario')}</Label>
            <Input
              id='maas-attest-scenario'
              value={attestScenario}
              disabled={attestBindingScenarios.length > 0}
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
            <Button
              type='submit'
              disabled={
                attestMutation.isPending ||
                !attestOperation.trim() ||
                !attestScenario.trim()
              }
            >
              {t('Submit Attestation')}
            </Button>
          </div>
        </form>
      </Dialog>
    </div>
  )
}
