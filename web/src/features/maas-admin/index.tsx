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
  Code2,
  Eye,
  EyeOff,
  GitBranch,
  History,
  Link2,
  Lock,
  Pencil,
  Plus,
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
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { TitledCard } from '@/components/ui/titled-card'
import {
  SecureVerificationDialog,
  useSecureVerification,
} from '@/features/auth/secure-verification'
import type {
  CatalogStatus,
  CatalogVisibility,
} from '@/features/maas-catalog/types'
import { maasQueryKeys } from '@/features/maas-tenant/query-keys'
import type { OperationScenario } from '@/features/maas-tenant/types'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { getServerErrorMessage } from '@/lib/server-error-message'

import {
  createAdminCatalogModel,
  createAdminManualAttestation,
  createAdminModelProduct,
  createAdminModelRevision,
  createAdminRevisionBinding,
  getAdminRevisionReadiness,
  listAdminCatalogModels,
  listAdminChannels,
  listAdminModelProducts,
  listAdminModelRevisions,
  listAdminRevisionBindings,
  parseOperationScenarios,
  publishAdminModelRevision,
  updateAdminCatalogModel,
  updateAdminEndpointBinding,
  updateAdminModelProduct,
  updateAdminModelRevision,
  type AdminCatalogModel,
  type AdminEndpointBinding,
  type AdminModelProduct,
  type AdminModelRevision,
  type BindingStatus,
  type ReadinessCheckItem,
  type VerificationResult,
} from './api'
import { BindingVerificationsPanel } from './binding-verifications-panel'
import {
  EditBindingDialog,
  EditCatalogModelDialog,
  EditProductDialog,
  EditRevisionSchemaDialog,
  OperationScenariosEditor,
  ProtocolField,
  TablePagination,
} from './edit-dialogs'
import {
  getBindingStatusLabel,
  getCatalogStatusLabel,
  getLifecycleLabel,
  getVisibilityLabel,
  isVersionConflictError,
  MAAS_ADMIN_PAGE_SIZE,
  validateJsonObject,
} from './helpers'
import { listAdminPriceRevisions, maasAdminP2QueryKeys } from './p2-api'
import {
  MaaSAdminPricingWatchdogPanel,
  type RequestOrgDepositProofFn,
  type RequestPricePublishProofFn,
} from './pricing-watchdog-panel'

export type RequestPublishProofFn = (context: {
  revision_id: string
}) => Promise<string | null>

export interface MaaSAdminWorkspaceProps {
  canRead?: boolean
  canWrite?: boolean
  canPublish?: boolean
  canReadBilling?: boolean
  canWriteBilling?: boolean
  canPublishBilling?: boolean
  requestPublishProof?: RequestPublishProofFn
  requestPricePublishProof?: RequestPricePublishProofFn
  requestOrgDepositProof?: RequestOrgDepositProofFn
}

type AdminWorkspaceTab = 'catalog' | 'pricing' | 'operations'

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
  if (axios.isAxiosError<{ code?: string; message?: string }>(error)) {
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
      maybeResponse?.data?.message || getServerErrorMessage(error, fallback),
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

function getReadinessGateLabel(
  gate: string,
  t: (key: string) => string
): string {
  switch (gate) {
    case 'schema':
      return t('Schema')
    case 'route':
      return t('Route')
    case 'evidence':
      return t('Evidence')
    case 'pricing':
      return t('Pricing')
    case 'funding':
      return t('Funding')
    case 'delivery':
      return t('Delivery')
    default:
      return gate
  }
}

function getReadinessReasonLabel(
  reason: string,
  t: (key: string) => string
): string {
  switch (reason) {
    case 'preview_revision_not_ready':
      return t('Preview revision not ready')
    case 'evidence_not_ready':
      return t('Trusted verification evidence not ready')
    case 'pricing_not_ready':
      return t('Pricing not ready')
    case 'funding_not_ready':
      return t('Funding not ready')
    case 'route_not_ready':
      return t('Route not ready')
    case 'schema_not_validated':
      return t('Schema not validated')
    case 'delivery_not_ready':
      return t('Delivery not ready')
    default:
      return reason
  }
}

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
  const verification = useSecureVerification()

  const canRead = props.canRead ?? false
  const canWrite = props.canWrite ?? false
  const canPublish = props.canPublish ?? false
  const canReadBilling = props.canReadBilling ?? false
  const canWriteBilling = props.canWriteBilling ?? false
  const canPublishBilling = props.canPublishBilling ?? false

  let defaultTab: AdminWorkspaceTab = 'catalog'
  if (!canRead && canReadBilling) {
    defaultTab = 'pricing'
  }
  const [activeTab, setActiveTab] =
    React.useState<AdminWorkspaceTab>(defaultTab)
  const [productsPage, setProductsPage] = React.useState(1)
  const [modelsPage, setModelsPage] = React.useState(1)

  const [createProductDialogOpen, setCreateProductDialogOpen] =
    React.useState(false)
  const [productKey, setProductKey] = React.useState('')
  const [productName, setProductName] = React.useState('')
  const [developerKey, setDeveloperKey] = React.useState('')
  const [productDescription, setProductDescription] = React.useState('')
  const [editingProduct, setEditingProduct] =
    React.useState<AdminModelProduct | null>(null)

  const [createModelDialogOpen, setCreateModelDialogOpen] =
    React.useState(false)
  const [newPublicModelId, setNewPublicModelId] = React.useState('')
  const [newModelProductId, setNewModelProductId] = React.useState('')
  const [newModelVisibility, setNewModelVisibility] =
    React.useState<CatalogVisibility>('private')
  const [editingModel, setEditingModel] =
    React.useState<AdminCatalogModel | null>(null)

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
  const [editingSchemaRevision, setEditingSchemaRevision] =
    React.useState<AdminModelRevision | null>(null)

  const [createBindingDialogOpen, setCreateBindingDialogOpen] =
    React.useState(false)
  const [bindingChannelId, setBindingChannelId] = React.useState('')
  const [bindingUpstreamModel, setBindingUpstreamModel] = React.useState('')
  const [bindingProtocol, setBindingProtocol] = React.useState('openai')
  const [bindingScenarios, setBindingScenarios] = React.useState<
    OperationScenario[]
  >([{ operation: 'chat', scenario: 'default' }])
  const [bindingCostPriceRevisionId, setBindingCostPriceRevisionId] =
    React.useState('0')
  const [editingBinding, setEditingBinding] =
    React.useState<AdminEndpointBinding | null>(null)
  const [selectedBindingId, setSelectedBindingId] = React.useState<
    string | null
  >(null)

  const [selectedModelId, setSelectedModelId] = React.useState<string | null>(
    null
  )
  const [selectedModelRecord, setSelectedModelRecord] =
    React.useState<AdminCatalogModel | null>(null)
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
    queryKey: maasQueryKeys.adminProducts({
      page: productsPage,
      size: MAAS_ADMIN_PAGE_SIZE,
    }),
    queryFn: ({ signal }) =>
      listAdminModelProducts(
        { page: productsPage, size: MAAS_ADMIN_PAGE_SIZE },
        signal
      ),
    enabled: canRead,
  })

  const productOptionsQuery = useQuery({
    queryKey: maasQueryKeys.adminProducts({
      page: 1,
      size: 100,
    }),
    queryFn: ({ signal }) =>
      listAdminModelProducts({ page: 1, size: 100 }, signal),
    enabled: canRead && canWrite,
  })

  const modelsQuery = useQuery({
    queryKey: maasQueryKeys.adminCatalogModels({
      page: modelsPage,
      size: MAAS_ADMIN_PAGE_SIZE,
    }),
    queryFn: ({ signal }) =>
      listAdminCatalogModels(
        { page: modelsPage, size: MAAS_ADMIN_PAGE_SIZE },
        signal
      ),
    enabled: canRead,
  })

  const products = React.useMemo(
    () => productsQuery.data?.items ?? [],
    [productsQuery.data?.items]
  )

  const productOptions = React.useMemo(
    () => productOptionsQuery.data?.items ?? products,
    [productOptionsQuery.data?.items, products]
  )

  const models = React.useMemo(
    () => modelsQuery.data?.items ?? [],
    [modelsQuery.data?.items]
  )

  const selectedModel = React.useMemo(() => {
    if (!selectedModelId) return null
    const fromPage = models.find((m) => m.public_id === selectedModelId)
    if (fromPage) return fromPage
    if (selectedModelRecord?.public_id === selectedModelId) {
      return selectedModelRecord
    }
    return null
  }, [models, selectedModelId, selectedModelRecord])

  React.useEffect(() => {
    if (!selectedModelId && models.length > 0) {
      setSelectedModelId(models[0].public_id)
      setSelectedModelRecord(models[0])
      return
    }
    if (!selectedModelId) return
    const fromPage = models.find((m) => m.public_id === selectedModelId)
    if (fromPage) {
      setSelectedModelRecord(fromPage)
    }
  }, [selectedModelId, models])

  React.useEffect(() => {
    if (
      createModelDialogOpen &&
      !newModelProductId &&
      productOptions.length > 0
    ) {
      setNewModelProductId(String(productOptions[0].id))
    }
  }, [createModelDialogOpen, newModelProductId, productOptions])

  const revisionsQuery = useQuery({
    queryKey: maasQueryKeys.adminModelRevisions(selectedModelId ?? ''),
    queryFn: ({ signal }) =>
      listAdminModelRevisions(selectedModelId as string, undefined, signal),
    enabled: canRead && Boolean(selectedModelId),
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

  React.useEffect(() => {
    setSelectedBindingId(null)
  }, [selectedRevisionId])

  const bindingsQuery = useQuery({
    queryKey: maasQueryKeys.adminRevisionBindings(selectedRevisionId ?? ''),
    queryFn: ({ signal }) =>
      listAdminRevisionBindings(selectedRevisionId as string, signal),
    enabled: canRead && Boolean(selectedRevisionId),
  })

  const bindings = React.useMemo(
    () => bindingsQuery.data?.items ?? [],
    [bindingsQuery.data?.items]
  )

  const selectedBinding = React.useMemo(
    () => bindings.find((b) => b.public_id === selectedBindingId) ?? null,
    [bindings, selectedBindingId]
  )

  const readinessQuery = useQuery({
    queryKey: maasQueryKeys.adminRevisionReadiness(selectedRevisionId ?? ''),
    queryFn: ({ signal }) =>
      getAdminRevisionReadiness(selectedRevisionId as string, signal),
    enabled: canRead && Boolean(selectedRevisionId),
  })

  const channelsQuery = useQuery({
    queryKey: ['maas', 'admin', 'channels', { limit: 100 }] as const,
    queryFn: ({ signal }) => listAdminChannels({ limit: 100 }, signal),
    enabled: canRead && createBindingDialogOpen,
  })

  const channelOptions = React.useMemo(
    () => channelsQuery.data?.items ?? [],
    [channelsQuery.data?.items]
  )

  const publishedSalePricesQuery = useQuery({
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
    enabled: canReadBilling,
  })

  const publishedCostPricesQuery = useQuery({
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
    enabled: canReadBilling,
  })

  const publishedSalePrices = React.useMemo(
    () =>
      (publishedSalePricesQuery.data?.items ?? []).filter(
        (r) => r.kind === 'sale' && r.target_type === 'model_revision'
      ),
    [publishedSalePricesQuery.data?.items]
  )

  const publishedCostPrices = React.useMemo(
    () =>
      (publishedCostPricesQuery.data?.items ?? []).filter(
        (r) => r.kind === 'cost' && r.target_type === 'endpoint_binding'
      ),
    [publishedCostPricesQuery.data?.items]
  )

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
        queryKey: ['maas', 'admin', 'products'],
      })
    },
    onError: (error) => {
      handleServerError(error, t('Failed to create model product'))
    },
  })

  const updateProductMutation = useMutation({
    retry: false,
    mutationFn: (input: {
      product: AdminModelProduct
      name: string
      developer_key: string
      description: string
      status: CatalogStatus
    }) =>
      updateAdminModelProduct(input.product.public_id, {
        name: input.name,
        developer_key: input.developer_key,
        description: input.description,
        status: input.status,
        expected_version: input.product.version,
      }),
    onSuccess: () => {
      setEditingProduct(null)
      toast.success(t('Model product updated'))
      void queryClient.invalidateQueries({
        queryKey: ['maas', 'admin', 'products'],
      })
      void queryClient.invalidateQueries({
        queryKey: ['maas', 'catalog'],
      })
    },
    onError: (error) => {
      if (isVersionConflictError(error)) {
        void queryClient.invalidateQueries({
          queryKey: ['maas', 'admin', 'products'],
        })
        setEditingProduct(null)
        toast.error(
          t(
            'Resource was modified by another request. Data has been refreshed; please retry.'
          )
        )
        return
      }
      handleServerError(error, t('Failed to update model product'))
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
      setSelectedModelRecord(created)
      setSelectedRevisionId(null)
      setPublishConflict(null)
      toast.success(t('Catalog model created'))
      void queryClient.invalidateQueries({
        queryKey: ['maas', 'admin', 'catalog-models'],
      })
    },
    onError: (error) => {
      handleServerError(error, t('Failed to create catalog model'))
    },
  })

  const updateModelMutation = useMutation({
    retry: false,
    mutationFn: (input: {
      model: AdminCatalogModel
      visibility: CatalogVisibility
      status: CatalogStatus
    }) =>
      updateAdminCatalogModel(input.model.public_id, {
        visibility: input.visibility,
        status: input.status,
        expected_version: input.model.version,
      }),
    onSuccess: (updated) => {
      setEditingModel(null)
      if (updated.public_id === selectedModelId) {
        setSelectedModelRecord(updated)
      }
      toast.success(t('Catalog model updated'))
      void queryClient.invalidateQueries({
        queryKey: ['maas', 'admin', 'catalog-models'],
      })
      void queryClient.invalidateQueries({
        queryKey: ['maas', 'catalog'],
      })
    },
    onError: (error) => {
      if (isVersionConflictError(error)) {
        void queryClient.invalidateQueries({
          queryKey: ['maas', 'admin', 'catalog-models'],
        })
        setEditingModel(null)
        toast.error(
          t(
            'Resource was modified by another request. Data has been refreshed; please retry.'
          )
        )
        return
      }
      handleServerError(error, t('Failed to update catalog model'))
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
    onSuccess: (updated, input) => {
      if (updated.public_id === selectedModelId) {
        setSelectedModelRecord(updated)
      }
      toast.success(
        input.previewRevisionId === 0
          ? t('Preview revision cleared')
          : t('Preview revision updated')
      )
      void queryClient.invalidateQueries({
        queryKey: ['maas', 'admin', 'catalog-models'],
      })
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.adminModelRevisions(input.model.public_id),
      })
      void queryClient.invalidateQueries({
        queryKey: ['maas', 'catalog'],
      })
    },
    onError: (error, input) => {
      if (isVersionConflictError(error)) {
        void queryClient.invalidateQueries({
          queryKey: ['maas', 'admin', 'catalog-models'],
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
    setNewModelProductId(productOptions[0] ? String(productOptions[0].id) : '')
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
    setBindingCostPriceRevisionId('0')
    setCreateBindingDialogOpen(true)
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

  const updateRevisionSchemaMutation = useMutation({
    retry: false,
    mutationFn: (input: {
      revision: AdminModelRevision
      capability_schema?: string
      sale_price_revision_id?: number
    }) =>
      updateAdminModelRevision(input.revision.public_id, {
        ...(input.capability_schema !== undefined
          ? { capability_schema: input.capability_schema }
          : {}),
        ...(input.sale_price_revision_id !== undefined
          ? { sale_price_revision_id: input.sale_price_revision_id }
          : {}),
        expected_version: input.revision.version,
      }),
    onSuccess: (_updated, input) => {
      setEditingSchemaRevision(null)
      toast.success(
        input.capability_schema !== undefined
          ? t('Capability schema updated')
          : t('Revision pricing updated')
      )
      if (selectedModelId) {
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.adminModelRevisions(selectedModelId),
        })
      }
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.adminRevisionReadiness(
          input.revision.public_id
        ),
      })
    },
    onError: (error, input) => {
      if (isVersionConflictError(error)) {
        if (selectedModelId) {
          void queryClient.invalidateQueries({
            queryKey: maasQueryKeys.adminModelRevisions(selectedModelId),
          })
        }
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.adminRevisionReadiness(
            input.revision.public_id
          ),
        })
        setEditingSchemaRevision(null)
        toast.error(
          t(
            'Resource was modified by another request. Data has been refreshed; please retry.'
          )
        )
        return
      }
      handleServerError(
        error,
        input.capability_schema !== undefined
          ? t('Failed to update capability schema')
          : t('Failed to update revision pricing')
      )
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
      cost_price_revision_id?: number
    }) =>
      createAdminRevisionBinding(input.revisionId, {
        channel_id: input.channel_id,
        upstream_model: input.upstream_model,
        protocol: input.protocol,
        operation_scenarios: input.operation_scenarios,
        ...(input.cost_price_revision_id !== undefined
          ? { cost_price_revision_id: input.cost_price_revision_id }
          : {}),
      }),
    onSuccess: (_created, input) => {
      setCreateBindingDialogOpen(false)
      setBindingChannelId('')
      setBindingUpstreamModel('')
      setBindingProtocol('openai')
      setBindingScenarios([{ operation: 'chat', scenario: 'default' }])
      setBindingCostPriceRevisionId('0')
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

  const updateBindingMutation = useMutation({
    retry: false,
    mutationFn: (input: {
      binding: AdminEndpointBinding
      upstream_model: string
      protocol: string
      status: BindingStatus
      operation_scenarios: OperationScenario[]
      execution_config?: Record<string, unknown>
      cost_price_revision_id?: number
      subsidy_approved?: number
      max_cost_per_operation?: number
    }) =>
      updateAdminEndpointBinding(input.binding.public_id, {
        upstream_model: input.upstream_model,
        protocol: input.protocol,
        status: input.status,
        operation_scenarios: input.operation_scenarios,
        ...(input.execution_config
          ? { execution_config: input.execution_config }
          : {}),
        ...(input.cost_price_revision_id !== undefined
          ? { cost_price_revision_id: input.cost_price_revision_id }
          : {}),
        ...(input.subsidy_approved !== undefined
          ? { subsidy_approved: input.subsidy_approved }
          : {}),
        ...(input.max_cost_per_operation !== undefined
          ? { max_cost_per_operation: input.max_cost_per_operation }
          : {}),
        expected_version: input.binding.version,
      }),
    onSuccess: () => {
      setEditingBinding(null)
      toast.success(t('Endpoint binding updated'))
      if (selectedRevisionId) {
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.adminRevisionBindings(selectedRevisionId),
        })
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.adminRevisionReadiness(selectedRevisionId),
        })
      }
    },
    onError: (error) => {
      if (isVersionConflictError(error)) {
        if (selectedRevisionId) {
          void queryClient.invalidateQueries({
            queryKey: maasQueryKeys.adminRevisionBindings(selectedRevisionId),
          })
          void queryClient.invalidateQueries({
            queryKey: maasQueryKeys.adminRevisionReadiness(selectedRevisionId),
          })
        }
        setEditingBinding(null)
        toast.error(
          t(
            'Resource was modified by another request. Data has been refreshed; please retry.'
          )
        )
        return
      }
      handleServerError(error, t('Failed to update endpoint binding'))
    },
  })

  const validateMutation = useMutation({
    retry: false,
    mutationFn: (revision: AdminModelRevision) =>
      updateAdminModelRevision(revision.public_id, {
        validate: true,
        expected_version: revision.version,
      }),
    onSuccess: (_updated, revision) => {
      toast.success(t('Revision statically validated'))
      if (selectedModelId) {
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.adminModelRevisions(selectedModelId),
        })
      }
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.adminRevisionReadiness(revision.public_id),
      })
    },
    onError: (error, revision) => {
      if (isVersionConflictError(error)) {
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

  // A07 publish: requires Step-Up MFA proof (`maas.catalog.publish`).
  const publishMutation = useMutation({
    retry: false,
    mutationFn: async (revision: AdminModelRevision) => {
      let proofToken: string | null = null
      if (props.requestPublishProof) {
        proofToken = await props.requestPublishProof({
          revision_id: revision.public_id,
        })
      } else {
        const proof = await verification.requestVerification({
          scope: 'maas.catalog.publish',
          context: { revision_id: revision.public_id },
          title: t('Verify revision publication'),
          description: t(
            'Confirm your identity before publishing this model revision.'
          ),
        })
        proofToken = proof?.proof_token ?? null
      }
      if (!proofToken) {
        return null
      }
      return publishAdminModelRevision(
        revision.public_id,
        { expected_version: revision.version },
        proofToken
      )
    },
    onMutate: () => {
      setPublishConflict(null)
    },
    onSuccess: (published, revision) => {
      if (!published) return
      toast.success(t('Revision published'))
      if (selectedModelId) {
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.adminModelRevisions(selectedModelId),
        })
      }
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.adminRevisionReadiness(revision.public_id),
      })
      void queryClient.invalidateQueries({
        queryKey: ['maas', 'admin', 'catalog-models'],
      })
      void queryClient.invalidateQueries({
        queryKey: ['maas', 'catalog'],
      })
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
    mutationFn: async (bindingId: string) => {
      const trimmedOperation = attestOperation.trim()
      const trimmedScenario = attestScenario.trim()
      if (!trimmedOperation || !trimmedScenario) {
        throw new Error('Operation and scenario are required')
      }
      return createAdminManualAttestation(bindingId, {
        operation: trimmedOperation,
        scenario: trimmedScenario,
        result: attestResult,
        evidence_ref: attestRef.trim() || undefined,
      })
    },
    onSuccess: (_created, bindingId) => {
      setAttestBinding(null)
      setAttestRef('')
      setAttestResult('passed')
      toast.success(t('Manual attestation recorded'))
      if (selectedRevisionId) {
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.adminRevisionReadiness(selectedRevisionId),
        })
      }
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.adminBindingVerifications(bindingId),
      })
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
        cell: (row) => (
          <span className='font-mono text-sm'>{row.product_key}</span>
        ),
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
            label={getCatalogStatusLabel(t, row.status)}
            variant={row.status === 'active' ? 'success' : 'neutral'}
            copyable={false}
          />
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
            onClick={() => setEditingProduct(row)}
          >
            <Pencil className='mr-1 size-3.5' aria-hidden='true' />
            {t('Edit')}
          </Button>
        ),
      },
    ],
    [canWrite, t]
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
        cell: (row) => (
          <Badge variant='outline'>
            {getVisibilityLabel(t, row.visibility)}
          </Badge>
        ),
      },
      {
        id: 'status',
        header: t('Status'),
        cell: (row) => (
          <StatusBadge
            label={getCatalogStatusLabel(t, row.status)}
            variant={row.status === 'active' ? 'success' : 'neutral'}
            copyable={false}
          />
        ),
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
          <div className='flex flex-wrap gap-1.5'>
            <Button
              type='button'
              size='sm'
              variant={
                selectedModelId === row.public_id ? 'default' : 'outline'
              }
              onClick={() => {
                setSelectedModelId(row.public_id)
                setSelectedModelRecord(row)
                setSelectedRevisionId(null)
                setPublishConflict(null)
              }}
            >
              {t('Manage Revisions')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant='outline'
              disabled={!canWrite}
              onClick={() => setEditingModel(row)}
            >
              <Pencil className='mr-1 size-3.5' aria-hidden='true' />
              {t('Edit')}
            </Button>
          </div>
        ),
      },
    ],
    [canWrite, locale, selectedModelId, t]
  )

  const revisionColumns = React.useMemo<
    StaticDataTableColumn<AdminModelRevision>[]
  >(
    () => [
      {
        id: 'revision',
        header: t('Revision'),
        cell: (row) => (
          <div className='flex flex-col gap-0.5'>
            <div className='flex items-center gap-1.5'>
              <span className='font-mono text-sm font-medium'>
                {row.revision}
              </span>
              {selectedModel?.preview_revision_id === row.id && (
                <Badge variant='secondary'>{t('Preview')}</Badge>
              )}
            </div>
            <div className='text-muted-foreground flex items-center gap-1 font-mono text-xs'>
              <span>#{row.id}</span>
              <span>·</span>
              <span>{row.public_id}</span>
            </div>
          </div>
        ),
      },
      {
        id: 'lifecycle',
        header: t('Lifecycle'),
        cell: (row) => (
          <StatusBadge
            label={getLifecycleLabel(t, row.lifecycle)}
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
        cell: (row) => {
          let schemaBtnLabel = t('View Schema')
          if (row.lifecycle === 'draft') {
            schemaBtnLabel = t('Edit Schema')
          } else if (row.lifecycle === 'validated' && canWrite) {
            schemaBtnLabel = t('Edit Pricing')
          }
          return (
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
              <Button
                type='button'
                size='sm'
                variant='outline'
                disabled={row.lifecycle === 'draft' && !canWrite}
                onClick={() => setEditingSchemaRevision(row)}
              >
                <Code2 className='mr-1 size-3.5' aria-hidden='true' />
                {schemaBtnLabel}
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
                disabled={
                  !canPublish ||
                  row.lifecycle !== 'validated' ||
                  publishMutation.isPending
                }
                onClick={() => publishMutation.mutate(row)}
              >
                <Rocket className='mr-1 size-3.5' aria-hidden='true' />
                {t('Publish Revision')}
              </Button>
            </div>
          )
        },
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
        id: 'channel_id',
        header: t('Channel ID'),
        cell: (row) => (
          <span className='font-mono text-sm'>
            #{formatNumber(row.channel_id, locale)}
          </span>
        ),
      },
      {
        id: 'upstream_model',
        header: t('Upstream Model'),
        cell: (row) => (
          <div className='flex flex-col gap-0.5'>
            <span className='font-mono text-sm'>{row.upstream_model}</span>
            <div className='text-muted-foreground flex items-center gap-1 font-mono text-xs'>
              <span>#{row.id}</span>
              <span>·</span>
              <span>{row.public_id}</span>
            </div>
          </div>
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
        id: 'status',
        header: t('Status'),
        cell: (row) => (
          <StatusBadge
            label={getBindingStatusLabel(t, row.status)}
            variant={row.status === 'active' ? 'success' : 'neutral'}
            copyable={false}
          />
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
              disabled={!canWrite}
              onClick={() => setEditingBinding(row)}
            >
              <Pencil className='mr-1 size-3.5' aria-hidden='true' />
              {t('Edit')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant={
                selectedBindingId === row.public_id ? 'default' : 'outline'
              }
              onClick={() =>
                setSelectedBindingId((prev) =>
                  prev === row.public_id ? null : row.public_id
                )
              }
            >
              <History className='mr-1 size-3.5' aria-hidden='true' />
              {t('Verifications')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant='outline'
              disabled={!canWrite}
              onClick={() => handleOpenAttestDialog(row)}
            >
              {t('Record Manual Attestation')}
            </Button>
          </div>
        ),
      },
    ],
    [canWrite, handleOpenAttestDialog, locale, selectedBindingId, t]
  )

  const readinessEntries: Array<[string, ReadinessCheckItem]> =
    readinessQuery.data?.checks
      ? Object.entries(readinessQuery.data.checks)
      : []
  const readinessScenarios = readinessQuery.data?.scenarios ?? []
  const notReadyReasons = readinessQuery.data?.not_ready_reasons ?? []

  const renderRevisionsContent = () => {
    if (revisionsQuery.isLoading) {
      return <LoadingState message={t('Loading model revisions...')} />
    }
    if (revisionsQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load model revisions')}
          onRetry={() => void revisionsQuery.refetch()}
        />
      )
    }
    return (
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
    )
  }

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
      <div className='flex flex-col gap-4'>
        <div className='grid gap-2 sm:grid-cols-2'>
          {readinessEntries.map(([gate, item]) => {
            const isReady = item.status === 'ready'
            const firstReason = item.reasons?.[0]
            let gateStatusLabel = t('Not Ready')
            if (isReady) {
              gateStatusLabel = t('Ready')
            } else if (firstReason) {
              gateStatusLabel = getReadinessReasonLabel(firstReason, t)
            }
            return (
              <div
                key={gate}
                data-testid={`maas-readiness-gate-${gate}`}
                className='flex items-center justify-between rounded-md border px-3 py-2 text-sm'
              >
                <span className='font-medium'>
                  {getReadinessGateLabel(gate, t)}
                </span>
                <StatusBadge
                  label={gateStatusLabel}
                  variant={isReady ? 'success' : 'danger'}
                  copyable={false}
                />
              </div>
            )
          })}
        </div>

        {readinessScenarios.length > 0 && (
          <div
            className='flex flex-col gap-2'
            data-testid='maas-readiness-scenarios'
          >
            <h4 className='text-muted-foreground text-xs font-medium tracking-wide uppercase'>
              {t('Per-Scenario Readiness')}
            </h4>
            <div className='flex flex-col gap-2'>
              {readinessScenarios.map((sc) => {
                const key = `${sc.operation}:${sc.scenario}`
                const reasons = sc.not_ready_reasons ?? []
                return (
                  <div
                    key={key}
                    data-testid={`maas-readiness-scenario-${key}`}
                    className='flex flex-col gap-1.5 rounded-md border px-3 py-2 text-xs'
                  >
                    <div className='flex flex-wrap items-center justify-between gap-2'>
                      <span className='font-mono font-medium'>{key}</span>
                      <div className='flex flex-wrap items-center gap-1.5'>
                        <StatusBadge
                          label={
                            sc.route_ready
                              ? t('Route Ready')
                              : t('Route Missing')
                          }
                          variant={sc.route_ready ? 'success' : 'danger'}
                          copyable={false}
                        />
                        <StatusBadge
                          label={
                            sc.evidence_ready
                              ? t('Evidence Ready')
                              : t('Evidence Missing')
                          }
                          variant={sc.evidence_ready ? 'success' : 'danger'}
                          copyable={false}
                        />
                      </div>
                    </div>
                    {reasons.length > 0 && (
                      <div className='flex flex-wrap gap-1'>
                        {reasons.map((reason) => (
                          <Badge key={reason} variant='destructive'>
                            {getReadinessReasonLabel(reason, t)}
                          </Badge>
                        ))}
                      </div>
                    )}
                  </div>
                )
              })}
            </div>
          </div>
        )}

        {notReadyReasons.length > 0 && (
          <div
            className='flex flex-wrap gap-1.5'
            data-testid='maas-readiness-blocking-reasons'
          >
            {notReadyReasons.map((reason) => (
              <Badge key={reason} variant='destructive'>
                {getReadinessReasonLabel(reason, t)}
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
        data={bindings}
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

  const renderCatalogTabContent = () => {
    if (!canRead) {
      return (
        <Alert data-testid='maas-admin-catalog-readonly-notice'>
          <Lock className='size-4' aria-hidden='true' />
          <AlertTitle>{t('Restricted Access')}</AlertTitle>
          <AlertDescription>
            {t('Catalog administration requires maas.catalog:read permission.')}
          </AlertDescription>
        </Alert>
      )
    }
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
    return (
      <>
        {/* Model Products (A01) */}
        <TitledCard
          title={t('Model Products')}
          description={t(
            'Developer product families managed by platform admins.'
          )}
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
          <TablePagination
            page={productsPage}
            pageSize={productsQuery.data?.size || MAAS_ADMIN_PAGE_SIZE}
            total={productsQuery.data?.total ?? 0}
            onPageChange={setProductsPage}
            testId='maas-products-pagination'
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
              disabled={!canWrite || productOptions.length === 0}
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
          <TablePagination
            page={modelsPage}
            pageSize={modelsQuery.data?.size || MAAS_ADMIN_PAGE_SIZE}
            total={modelsQuery.data?.total ?? 0}
            onPageChange={setModelsPage}
            testId='maas-models-pagination'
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

            {renderRevisionsContent()}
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

        {/* A05 Verification History Panel */}
        {selectedBinding && (
          <BindingVerificationsPanel
            binding={selectedBinding}
            onClose={() => setSelectedBindingId(null)}
          />
        )}
      </>
    )
  }

  return (
    <div className='flex flex-col gap-6'>
      <Tabs
        value={activeTab}
        onValueChange={(value) => setActiveTab(value as AdminWorkspaceTab)}
      >
        <TabsList>
          <TabsTrigger value='catalog'>{t('Catalog & Bindings')}</TabsTrigger>
          <TabsTrigger value='pricing'>
            {t('Pricing & Anti-Inversion')}
          </TabsTrigger>
          <TabsTrigger value='operations'>
            {t('Deposits & Operations')}
          </TabsTrigger>
        </TabsList>

        <TabsContent value='catalog' className='flex flex-col gap-6 pt-4'>
          {renderCatalogTabContent()}
        </TabsContent>

        <TabsContent value='pricing' className='pt-4'>
          {/* P2 Pricing Revisions & Anti-Inversion Gate */}
          <MaaSAdminPricingWatchdogPanel
            section='pricing'
            canRead={canReadBilling}
            canWrite={canWriteBilling}
            canPublish={canPublishBilling}
            requestPricePublishProof={props.requestPricePublishProof}
            requestOrgDepositProof={props.requestOrgDepositProof}
          />
        </TabsContent>

        <TabsContent value='operations' className='pt-4'>
          {/* P2 Deposits, Margin Summary, Reconciliation, Stuck Payments & Outbox Replay */}
          <MaaSAdminPricingWatchdogPanel
            section='operations'
            canRead={canReadBilling}
            canWrite={canWriteBilling}
            canPublish={canPublishBilling}
            requestPricePublishProof={props.requestPricePublishProof}
            requestOrgDepositProof={props.requestOrgDepositProof}
          />
        </TabsContent>
      </Tabs>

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

      {/* A01 Edit Product Dialog */}
      <EditProductDialog
        product={editingProduct}
        isPending={updateProductMutation.isPending}
        onClose={() => setEditingProduct(null)}
        onSubmit={(input) => updateProductMutation.mutate(input)}
      />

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
              {productOptions.map((prod) => (
                <NativeSelectOption
                  key={prod.public_id}
                  value={String(prod.id)}
                >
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

      {/* A02 Edit Catalog Model Dialog */}
      <EditCatalogModelDialog
        model={editingModel}
        isPending={updateModelMutation.isPending}
        onClose={() => setEditingModel(null)}
        onSubmit={(input) => updateModelMutation.mutate(input)}
      />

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
            const result = validateJsonObject(trimmedSchema)
            if (!result.ok) {
              setRevisionSchemaError(
                result.reason === 'not_object'
                  ? t('Capability schema must be a valid JSON object')
                  : t('Capability schema must be valid JSON')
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

      {/* A03 View / Edit Revision Capability Schema Dialog */}
      <EditRevisionSchemaDialog
        revision={editingSchemaRevision}
        salePriceRevisions={publishedSalePrices}
        canWrite={canWrite}
        isPending={updateRevisionSchemaMutation.isPending}
        onClose={() => setEditingSchemaRevision(null)}
        onSubmit={(input) => updateRevisionSchemaMutation.mutate(input)}
      />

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
            setBindingCostPriceRevisionId('0')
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
            const trimmedCostPriceId = bindingCostPriceRevisionId.trim()
            const parsedCostPriceId =
              trimmedCostPriceId === '' ? 0 : Number(trimmedCostPriceId)
            if (
              !Number.isInteger(parsedChannelId) ||
              parsedChannelId <= 0 ||
              !trimmedUpstream ||
              !trimmedProtocol ||
              bindingScenarios.length === 0 ||
              !Number.isInteger(parsedCostPriceId) ||
              parsedCostPriceId < 0
            ) {
              return
            }
            createBindingMutation.mutate({
              revisionId: selectedRevisionId,
              channel_id: parsedChannelId,
              upstream_model: trimmedUpstream,
              protocol: trimmedProtocol,
              operation_scenarios: bindingScenarios,
              ...(parsedCostPriceId > 0
                ? { cost_price_revision_id: parsedCostPriceId }
                : {}),
            })
          }}
        >
          {canRead && (
            <div className='flex flex-col gap-1.5'>
              <Label htmlFor='maas-admin-binding-channel-picker'>
                {t('Channel Picker')}
              </Label>
              <NativeSelect
                id='maas-admin-binding-channel-picker'
                aria-label={t('Channel Picker')}
                className='w-full'
                value={
                  channelOptions.some(
                    (ch) => String(ch.id) === bindingChannelId
                  )
                    ? bindingChannelId
                    : ''
                }
                onChange={(event) => {
                  if (event.target.value) {
                    setBindingChannelId(event.target.value)
                  }
                }}
              >
                <NativeSelectOption value=''>
                  {channelsQuery.isLoading
                    ? t('Loading channels...')
                    : t('Select a channel')}
                </NativeSelectOption>
                {channelOptions.map((ch) => (
                  <NativeSelectOption key={ch.id} value={String(ch.id)}>
                    {`#${ch.id} — ${ch.name}`}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            </div>
          )}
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
          <ProtocolField
            idPrefix='maas-admin-binding'
            value={bindingProtocol}
            onChange={setBindingProtocol}
          />
          <OperationScenariosEditor
            idPrefix='maas-binding'
            scenarios={bindingScenarios}
            onChange={setBindingScenarios}
            testId='maas-binding-selected-scenarios'
          />
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-admin-binding-cost-price-id'>
              {t('Cost Price Revision ID')}
            </Label>
            <NativeSelect
              id='maas-admin-binding-cost-price-id'
              aria-label={t('Cost Price Revision ID')}
              className='w-full'
              value={bindingCostPriceRevisionId}
              onChange={(event) =>
                setBindingCostPriceRevisionId(event.target.value)
              }
            >
              <NativeSelectOption value='0'>{t('None (0)')}</NativeSelectOption>
              {publishedCostPrices.map((rev) => (
                <NativeSelectOption key={rev.id} value={String(rev.id)}>
                  {`#${rev.id} · ${rev.public_id} · ${rev.revision}`}
                </NativeSelectOption>
              ))}
            </NativeSelect>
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

      {/* A04 Edit Endpoint Binding Dialog */}
      <EditBindingDialog
        binding={editingBinding}
        costPriceRevisions={publishedCostPrices}
        canPublish={canPublish}
        isPending={updateBindingMutation.isPending}
        onClose={() => setEditingBinding(null)}
        onSubmit={(input) => updateBindingMutation.mutate(input)}
      />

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
            if (
              !attestBinding ||
              !attestOperation.trim() ||
              !attestScenario.trim()
            ) {
              return
            }
            attestMutation.mutate(attestBinding.public_id)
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
                    (sc) =>
                      `${sc.operation}:${sc.scenario}` === event.target.value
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

      <SecureVerificationDialog {...verification.dialogProps} />
    </div>
  )
}
