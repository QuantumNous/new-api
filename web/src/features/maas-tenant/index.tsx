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
  Building2,
  FolderKanban,
  Info,
  KeyRound,
  Lock,
  Pencil,
  Plus,
  ShieldCheck,
  Trash2,
  X,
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
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { TitledCard } from '@/components/ui/titled-card'
import {
  SecureVerificationDialog,
  useSecureVerification,
} from '@/features/auth/secure-verification'
import { listCatalogModels } from '@/features/maas-catalog/api'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import {
  getServerErrorSources,
  getServerErrorStatus,
} from '@/lib/server-error-message'

import {
  createOrganization,
  createProject,
  createProjectKey,
  listProjectKeys,
  listProjectModelPolicies,
  revokeProjectKey,
  updateOrganization,
  updateProject,
  updateProjectKey,
  upsertProjectModelPolicy,
} from './api'
import { MaaSAssetsJobsPanel } from './assets-jobs-panel'
import { MaaSBillingPanel } from './billing-panel'
import { useMaaSTenant } from './context'
import {
  MaaSMembersPanel,
  type RequestTransferOwnershipProofFn,
} from './members-panel'
import { maasQueryKeys } from './query-keys'
import {
  DEFAULT_PROJECT_KEY_TTL_DAYS,
  DEFAULT_PROJECT_KEY_TTL_SECONDS,
  type CreateProjectKeyPayload,
  type KeyModelScope,
  type MaaSOperation,
  type MaaSProjectKey,
  type MaaSProjectModelPolicy,
  type OperationScenario,
  type PolicyStatus,
  type TenantStatus,
  type UpdateProjectKeyPayload,
} from './types'

export type RequestKeyProofFn = (context: {
  project_id: string
  name?: string
}) => Promise<string>

export interface MaaSTenantWorkspaceProps {
  /**
   * Optional security proof provider for `maas.key.create` (K02).
   * Revoking keys (K05) intentionally executes without MFA barriers.
   */
  requestKeyCreateProof?: RequestKeyProofFn
  /**
   * Optional security proof provider for `maas.org.transfer_ownership` (T09).
   */
  requestTransferOwnershipProof?: RequestTransferOwnershipProofFn
}

type KeyExpirationOption = 'default_90d' | 'never'
type EditKeyExpirationOption = 'keep' | 'default_90d' | 'never'
type WorkspaceTab = 'overview' | 'policies' | 'billing' | 'assets' | 'members'

const TABLE_PAGE_SIZE = 20
const KEY_SCOPE_POLICIES_PAGE_SIZE = 100

interface CreatedKeyReveal {
  rawKey: string
  firstModelId: string
}

function isVersionConflictError(error: unknown): boolean {
  return (
    getServerErrorStatus(error) === 409 &&
    getServerErrorSources(error).some(
      (source) => source.code === 'version_conflict'
    )
  )
}

function buildKeyQuickstartCurl(rawKey: string, modelId: string): string {
  const origin =
    typeof window !== 'undefined' && window.location?.origin
      ? window.location.origin
      : 'https://your-gateway-host'
  return [
    `curl -X POST ${origin}/v1/chat/completions \\`,
    `  -H "Content-Type: application/json" \\`,
    `  -H "Authorization: Bearer ${rawKey}" \\`,
    `  -d '{"model":"${modelId}","messages":[{"role":"user","content":"Hello"}]}'`,
  ].join('\n')
}

function formatKeyExpiry(
  expiresAt: number,
  locale: string | undefined,
  t: (key: string) => string
): string {
  if (expiresAt === 0) {
    return t('Never expires')
  }
  return new Date(expiresAt * 1000).toLocaleDateString(locale)
}

function getStatusVariant(
  status: string
): 'success' | 'danger' | 'warning' | 'neutral' {
  if (status === 'active') return 'success'
  if (status === 'revoked' || status === 'disabled') return 'danger'
  if (status === 'suspended') return 'warning'
  return 'neutral'
}

function getStatusLabel(status: string, t: (key: string) => string): string {
  switch (status) {
    case 'active':
      return t('Active')
    case 'revoked':
      return t('Revoked')
    case 'suspended':
      return t('Suspended')
    case 'disabled':
      return t('Disabled')
    default:
      return t(status)
  }
}

function formatLimitsForEditor(
  limits: Record<string, unknown> | string | undefined
): string {
  if (!limits) return ''
  if (typeof limits === 'string') {
    const trimmed = limits.trim()
    if (!trimmed) return ''
    try {
      const parsed: unknown = JSON.parse(trimmed)
      if (typeof parsed === 'object' && parsed !== null && !Array.isArray(parsed)) {
        return JSON.stringify(parsed, null, 2)
      }
    } catch {
      return trimmed
    }
    return trimmed
  }
  if (Object.keys(limits).length === 0) return ''
  return JSON.stringify(limits, null, 2)
}

function parseLimitsJson(
  text: string
): { value: Record<string, unknown> | undefined; valid: boolean } {
  const trimmed = text.trim()
  if (!trimmed) {
    return { value: undefined, valid: true }
  }
  try {
    const parsed: unknown = JSON.parse(trimmed)
    if (
      typeof parsed === 'object' &&
      parsed !== null &&
      !Array.isArray(parsed)
    ) {
      return { value: parsed as Record<string, unknown>, valid: true }
    }
    return { value: undefined, valid: false }
  } catch {
    return { value: undefined, valid: false }
  }
}

const SCOPE_KEY_SEP = '\0'

const STANDARD_OPERATIONS: MaaSOperation[] = [
  'chat',
  'responses',
  'image.generate',
  'image.edit',
  'video.generate',
  'audio.synthesize',
  'audio.transcribe',
]

function encodeScopeSelection(modelId: string, item: OperationScenario): string {
  return `${modelId}${SCOPE_KEY_SEP}${item.operation}${SCOPE_KEY_SEP}${item.scenario}`
}

interface ScopeCandidateGroup {
  model_id: string
  display_label: string
  operation_scenarios: OperationScenario[]
}

function buildScopeCandidateGroups(
  policies: MaaSProjectModelPolicy[],
  existingScopes?: KeyModelScope[]
): ScopeCandidateGroup[] {
  const map = new Map<string, ScopeCandidateGroup>()

  for (const policy of policies) {
    map.set(policy.model_id, {
      model_id: policy.model_id,
      display_label: policy.public_model_id || policy.model_id,
      operation_scenarios: [...policy.operation_scenarios],
    })
  }

  for (const scope of existingScopes ?? []) {
    const existing = map.get(scope.model_id)
    if (!existing) {
      map.set(scope.model_id, {
        model_id: scope.model_id,
        display_label: scope.model_id,
        operation_scenarios: [...scope.operation_scenarios],
      })
      continue
    }
    for (const sc of scope.operation_scenarios) {
      const hasScenario = existing.operation_scenarios.some(
        (item) =>
          item.operation === sc.operation && item.scenario === sc.scenario
      )
      if (!hasScenario) {
        existing.operation_scenarios.push(sc)
      }
    }
  }

  return [...map.values()]
}

function buildKeyModelScopes(
  groups: ScopeCandidateGroup[],
  selectedKeys: Set<string>
): KeyModelScope[] {
  const scopes: KeyModelScope[] = []
  for (const group of groups) {
    const matched = group.operation_scenarios.filter((sc) =>
      selectedKeys.has(encodeScopeSelection(group.model_id, sc))
    )
    if (matched.length > 0) {
      scopes.push({
        model_id: group.model_id,
        operation_scenarios: matched,
      })
    }
  }
  return scopes
}

function extractScopeKeys(scopes: KeyModelScope[]): string[] {
  const keys: string[] = []
  for (const scope of scopes) {
    for (const sc of scope.operation_scenarios) {
      keys.push(encodeScopeSelection(scope.model_id, sc))
    }
  }
  return keys
}

export function MaaSTenantWorkspace(props: MaaSTenantWorkspaceProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const tenant = useMaaSTenant()
  const verification = useSecureVerification()

  const [createOrgDialogOpen, setCreateOrgDialogOpen] = React.useState(false)
  const [newOrgName, setNewOrgName] = React.useState('')
  const [editOrgDialogOpen, setEditOrgDialogOpen] = React.useState(false)
  const [editOrgName, setEditOrgName] = React.useState('')
  const [editOrgStatus, setEditOrgStatus] =
    React.useState<TenantStatus>('active')

  const [createProjectDialogOpen, setCreateProjectDialogOpen] =
    React.useState(false)
  const [newProjectName, setNewProjectName] = React.useState('')
  const [editProjectDialogOpen, setEditProjectDialogOpen] =
    React.useState(false)
  const [editProjectName, setEditProjectName] = React.useState('')
  const [editProjectStatus, setEditProjectStatus] =
    React.useState<TenantStatus>('active')

  const [activeWorkspaceTab, setActiveWorkspaceTab] =
    React.useState<WorkspaceTab>('overview')
  const [keysPage, setKeysPage] = React.useState(1)
  const [policiesPage, setPoliciesPage] = React.useState(1)

  const [policyDialogOpen, setPolicyDialogOpen] = React.useState(false)
  const [editingPolicy, setEditingPolicy] =
    React.useState<MaaSProjectModelPolicy | null>(null)
  const [policyModelId, setPolicyModelId] = React.useState('')
  const [policyScenarios, setPolicyScenarios] = React.useState<
    OperationScenario[]
  >([{ operation: 'chat', scenario: 'default' }])
  const [customScenarioOp, setCustomScenarioOp] =
    React.useState<MaaSOperation>('chat')
  const [customScenarioName, setCustomScenarioName] = React.useState('')
  const [policyStatus, setPolicyStatus] = React.useState<PolicyStatus>('active')
  const [policyLimitsText, setPolicyLimitsText] = React.useState('')
  const [policyLimitsError, setPolicyLimitsError] = React.useState<
    string | null
  >(null)

  const [createDialogOpen, setCreateDialogOpen] = React.useState(false)
  const [keyName, setKeyName] = React.useState('')
  const [expirationMode, setExpirationMode] =
    React.useState<KeyExpirationOption>('default_90d')
  const [selectedScopeKeys, setSelectedScopeKeys] = React.useState<string[]>([])
  const [createdKey, setCreatedKey] = React.useState<CreatedKeyReveal | null>(
    null
  )
  const [keyToRevoke, setKeyToRevoke] = React.useState<MaaSProjectKey | null>(
    null
  )

  const [editingKey, setEditingKey] = React.useState<MaaSProjectKey | null>(
    null
  )
  const [editKeyName, setEditKeyName] = React.useState('')
  const [editKeyExpirationMode, setEditKeyExpirationMode] =
    React.useState<EditKeyExpirationOption>('keep')
  const [editKeyScopeKeys, setEditKeyScopeKeys] = React.useState<string[]>([])

  const activeProjectId = tenant.project?.public_id ?? null
  const activeOrgId = tenant.organization?.public_id ?? null
  const orgRole =
    tenant.organizationDetail?.role ?? tenant.organization?.role ?? null
  const canManageOrg = Boolean(
    tenant.organizationDetail?.permissions.can_manage ??
      tenant.organization?.permissions?.can_manage
  )
  const canTransferOwnership = Boolean(
    tenant.organizationDetail?.permissions.can_transfer_ownership ??
      tenant.organization?.permissions?.can_transfer_ownership
  )
  const canManageProject = Boolean(
    tenant.projectDetail?.permissions.can_manage ??
      tenant.project?.permissions?.can_manage
  )
  const canManageKeys = Boolean(
    tenant.projectDetail?.permissions.can_manage_keys ??
      tenant.project?.permissions?.can_manage_keys
  )
  const canInvoke = Boolean(
    tenant.projectDetail?.permissions.can_invoke ??
      tenant.project?.permissions?.can_invoke
  )
  const orgActive =
    (tenant.organizationDetail?.organization.status ??
      tenant.organization?.status) === 'active'
  const projectActive =
    (tenant.projectDetail?.project.status ?? tenant.project?.status) ===
    'active'
  const isActive = orgActive && projectActive

  const keysQuery = useQuery({
    queryKey: maasQueryKeys.projectKeys(activeOrgId, activeProjectId ?? '', {
      page: keysPage,
      size: TABLE_PAGE_SIZE,
    }),
    queryFn: ({ signal }) =>
      listProjectKeys(
        activeProjectId as string,
        { page: keysPage, size: TABLE_PAGE_SIZE },
        signal
      ),
    enabled: Boolean(activeProjectId) && canManageKeys,
  })

  const policiesQuery = useQuery({
    queryKey: maasQueryKeys.projectModelPolicies(
      activeOrgId,
      activeProjectId ?? '',
      { page: policiesPage, size: TABLE_PAGE_SIZE }
    ),
    queryFn: ({ signal }) =>
      listProjectModelPolicies(
        activeProjectId as string,
        { page: policiesPage, size: TABLE_PAGE_SIZE },
        signal
      ),
    enabled: Boolean(activeProjectId) && activeWorkspaceTab === 'policies',
  })

  const keyScopePoliciesQuery = useQuery({
    queryKey: maasQueryKeys.projectModelPolicies(
      activeOrgId,
      activeProjectId ?? '',
      { page: 1, size: KEY_SCOPE_POLICIES_PAGE_SIZE }
    ),
    queryFn: ({ signal }) =>
      listProjectModelPolicies(
        activeProjectId as string,
        { page: 1, size: KEY_SCOPE_POLICIES_PAGE_SIZE },
        signal
      ),
    enabled: Boolean(activeProjectId) && (createDialogOpen || editingKey !== null),
  })

  const catalogModelsQuery = useQuery({
    queryKey: maasQueryKeys.catalogModels(
      { organizationId: activeOrgId, projectId: activeProjectId },
      { purpose: 'policy-picker', size: 100 }
    ),
    queryFn: ({ signal }) =>
      listCatalogModels(
        {
          organization_id: activeOrgId ?? undefined,
          project_id: activeProjectId ?? undefined,
          size: 100,
        },
        signal
      ),
    enabled: policyDialogOpen && !editingPolicy,
  })

  const catalogModels = React.useMemo(
    () => catalogModelsQuery.data?.items ?? [],
    [catalogModelsQuery.data?.items]
  )

  const activePolicies = React.useMemo(
    () =>
      (
        keyScopePoliciesQuery.data?.items ??
        policiesQuery.data?.items ??
        []
      ).filter((policy) => policy.status === 'active'),
    [keyScopePoliciesQuery.data?.items, policiesQuery.data?.items]
  )

  const createKeyScopeGroups = React.useMemo(
    () => buildScopeCandidateGroups(activePolicies),
    [activePolicies]
  )

  const editKeyScopeGroups = React.useMemo(
    () => buildScopeCandidateGroups(activePolicies, editingKey?.scopes),
    [activePolicies, editingKey?.scopes]
  )

  // Reset transient dialogs when switching organizations or projects.
  React.useEffect(() => {
    setCreateProjectDialogOpen(false)
    setNewProjectName('')
    setEditOrgDialogOpen(false)
  }, [activeOrgId])

  React.useEffect(() => {
    setKeysPage(1)
    setPoliciesPage(1)
    setEditProjectDialogOpen(false)
    setCreatedKey(null)
    setKeyToRevoke(null)
    setEditingKey(null)
    setCreateDialogOpen(false)
    setKeyName('')
    setExpirationMode('default_90d')
    setSelectedScopeKeys([])
    setPolicyDialogOpen(false)
    setEditingPolicy(null)
    setPolicyLimitsText('')
    setPolicyLimitsError(null)
  }, [activeProjectId])

  const createOrgMutation = useMutation({
    retry: false,
    mutationFn: (name: string) => createOrganization({ name }),
    onSuccess: (created) => {
      setCreateOrgDialogOpen(false)
      setNewOrgName('')
      toast.success(t('Organization created'))
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.organizations(),
      })
      tenant.selectOrganization(created.public_id)
    },
    onError: (error) => {
      handleServerError(error, t('Failed to create organization'))
    },
  })

  const updateOrgMutation = useMutation({
    retry: false,
    mutationFn: (input: {
      organizationId: string
      name: string
      status: TenantStatus
      expected_version: number
    }) =>
      updateOrganization(input.organizationId, {
        name: input.name,
        status: input.status,
        expected_version: input.expected_version,
      }),
    onSuccess: (_updated, input) => {
      setEditOrgDialogOpen(false)
      toast.success(t('Organization updated'))
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.organizations(),
      })
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.organization(input.organizationId),
      })
    },
    onError: (error, input) => {
      if (isVersionConflictError(error)) {
        setEditOrgDialogOpen(false)
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.organizations(),
        })
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.organization(input.organizationId),
        })
        toast.error(
          t(
            'Resource was modified by another request. Data has been refreshed; please retry.'
          )
        )
        return
      }
      handleServerError(error, t('Failed to update organization'))
    },
  })

  const createProjectMutation = useMutation({
    retry: false,
    mutationFn: (input: { organizationId: string; name: string }) =>
      createProject(input.organizationId, { name: input.name }),
    onSuccess: (created, input) => {
      setCreateProjectDialogOpen(false)
      setNewProjectName('')
      toast.success(t('Project created'))
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.organizationProjects(input.organizationId),
      })
      tenant.selectProject(created.public_id)
    },
    onError: (error) => {
      handleServerError(error, t('Failed to create project'))
    },
  })

  const updateProjectMutation = useMutation({
    retry: false,
    mutationFn: (input: {
      projectId: string
      name: string
      status: TenantStatus
      expected_version: number
    }) =>
      updateProject(input.projectId, {
        name: input.name,
        status: input.status,
        expected_version: input.expected_version,
      }),
    onSuccess: (_updated, input) => {
      setEditProjectDialogOpen(false)
      toast.success(t('Project updated'))
      if (activeOrgId) {
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.organizationProjects(activeOrgId),
        })
      }
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.project(activeOrgId, input.projectId),
      })
    },
    onError: (error, input) => {
      if (isVersionConflictError(error)) {
        setEditProjectDialogOpen(false)
        if (activeOrgId) {
          void queryClient.invalidateQueries({
            queryKey: maasQueryKeys.organizationProjects(activeOrgId),
          })
        }
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.project(activeOrgId, input.projectId),
        })
        toast.error(
          t(
            'Resource was modified by another request. Data has been refreshed; please retry.'
          )
        )
        return
      }
      handleServerError(error, t('Failed to update project'))
    },
  })

  const upsertPolicyMutation = useMutation({
    retry: false,
    mutationFn: (input: {
      projectId: string
      modelId: string
      operation_scenarios: OperationScenario[]
      limits?: Record<string, unknown> | string
      status: PolicyStatus
      expected_version: number
    }) =>
      upsertProjectModelPolicy(input.projectId, input.modelId, {
        operation_scenarios: input.operation_scenarios,
        ...(input.limits !== undefined ? { limits: input.limits } : {}),
        status: input.status,
        expected_version: input.expected_version,
      }),
    onSuccess: (_saved, input) => {
      setPolicyDialogOpen(false)
      setEditingPolicy(null)
      setPolicyLimitsText('')
      setPolicyLimitsError(null)
      toast.success(t('Model policy saved'))
      void queryClient.invalidateQueries({
        queryKey: [
          'maas',
          'org',
          activeOrgId ?? 'unknown',
          'project',
          input.projectId,
          'model-policies',
        ],
      })
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.project(activeOrgId, input.projectId),
      })
      void queryClient.invalidateQueries({
        queryKey: ['maas', 'catalog'],
      })
    },
    onError: (error, input) => {
      if (isVersionConflictError(error)) {
        setPolicyDialogOpen(false)
        setEditingPolicy(null)
        void queryClient.invalidateQueries({
          queryKey: [
            'maas',
            'org',
            activeOrgId ?? 'unknown',
            'project',
            input.projectId,
            'model-policies',
          ],
        })
        toast.error(
          t(
            'Resource was modified by another request. Data has been refreshed; please retry.'
          )
        )
        return
      }
      handleServerError(error, t('Failed to save model policy'))
    },
  })

  const handleOpenEditOrgDialog = () => {
    if (!tenant.organization) return
    setEditOrgName(tenant.organization.name)
    setEditOrgStatus(tenant.organization.status)
    setEditOrgDialogOpen(true)
  }

  const handleOpenEditProjectDialog = () => {
    if (!tenant.project) return
    setEditProjectName(tenant.project.name)
    setEditProjectStatus(tenant.project.status)
    setEditProjectDialogOpen(true)
  }

  const handleOpenPolicyDialog = React.useCallback(
    (policy: MaaSProjectModelPolicy | null) => {
      setEditingPolicy(policy)
      setPolicyLimitsError(null)
      if (policy) {
        setPolicyModelId(policy.model_id)
        setPolicyScenarios(
          policy.operation_scenarios.length > 0
            ? [...policy.operation_scenarios]
            : []
        )
        setPolicyStatus(policy.status)
        setPolicyLimitsText(formatLimitsForEditor(policy.limits))
      } else {
        setPolicyModelId('')
        setPolicyScenarios([{ operation: 'chat', scenario: 'default' }])
        setPolicyStatus('active')
        setPolicyLimitsText('')
      }
      setCustomScenarioOp('chat')
      setCustomScenarioName('')
      setPolicyDialogOpen(true)
    },
    []
  )

  const handleTogglePolicyDefaultOperation = (
    operation: MaaSOperation,
    checked: boolean
  ) => {
    setPolicyScenarios((prev) => {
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

  const handleAddCustomPolicyScenario = () => {
    const trimmedScenario = customScenarioName.trim()
    if (!trimmedScenario) return
    setPolicyScenarios((prev) => {
      const exists = prev.some(
        (sc) =>
          sc.operation === customScenarioOp && sc.scenario === trimmedScenario
      )
      if (exists) return prev
      return [
        ...prev,
        { operation: customScenarioOp, scenario: trimmedScenario },
      ]
    })
    setCustomScenarioName('')
  }

  const handleRemovePolicyScenario = (target: OperationScenario) => {
    setPolicyScenarios((prev) =>
      prev.filter(
        (sc) =>
          !(
            sc.operation === target.operation && sc.scenario === target.scenario
          )
      )
    )
  }

  const handlePolicySubmit = (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!activeProjectId || !canManageProject) return
    const trimmedModelId = policyModelId.trim()
    if (!trimmedModelId || policyScenarios.length === 0) return

    const parsedLimits = parseLimitsJson(policyLimitsText)
    if (!parsedLimits.valid) {
      setPolicyLimitsError(t('Limits must be a valid JSON object.'))
      return
    }
    setPolicyLimitsError(null)

    upsertPolicyMutation.mutate({
      projectId: activeProjectId,
      modelId: trimmedModelId,
      operation_scenarios: policyScenarios,
      limits: parsedLimits.value,
      status: policyStatus,
      expected_version: editingPolicy?.version ?? 0,
    })
  }

  const createKeyMutation = useMutation({
    retry: false,
    mutationFn: async (input: {
      projectId: string
      payload: CreateProjectKeyPayload
    }) => {
      let proofToken: string | null = null
      if (props.requestKeyCreateProof) {
        proofToken = await props.requestKeyCreateProof({
          project_id: input.projectId,
          name: input.payload.name,
        })
      } else {
        const proof = await verification.requestVerification({
          scope: 'maas.key.create',
          context: {
            project_id: input.projectId,
            name: input.payload.name,
          },
          title: t('Verify key creation'),
          description: t(
            'Confirm your identity before creating a project key.'
          ),
        })
        proofToken = proof?.proof_token ?? null
      }
      if (!proofToken) {
        return null
      }
      return createProjectKey(input.projectId, input.payload, proofToken)
    },
    onSuccess: (result, input) => {
      if (!result) return
      const firstScopedModelId =
        result.key?.scopes?.[0]?.model_id ??
        input.payload.scopes?.[0]?.model_id ??
        ''
      const matchedGroup = createKeyScopeGroups.find(
        (group) => group.model_id === firstScopedModelId
      )
      const firstModelId =
        matchedGroup?.display_label || firstScopedModelId || 'your-model-id'
      setCreateDialogOpen(false)
      setKeyName('')
      setExpirationMode('default_90d')
      setSelectedScopeKeys([])
      setCreatedKey({
        rawKey: result.raw_key,
        firstModelId,
      })
      toast.success(t('Project key created'))
      if (activeProjectId) {
        void queryClient.invalidateQueries({
          queryKey: [
            'maas',
            'org',
            activeOrgId ?? 'unknown',
            'project',
            activeProjectId,
            'keys',
          ],
        })
      }
    },
    onError: (error) => {
      handleServerError(error, t('Failed to create project key'))
    },
  })

  const updateKeyMutation = useMutation({
    retry: false,
    mutationFn: (input: {
      projectId: string
      keyId: string
      payload: UpdateProjectKeyPayload
    }) => updateProjectKey(input.projectId, input.keyId, input.payload),
    onSuccess: (_updated, input) => {
      setEditingKey(null)
      toast.success(t('Project key updated'))
      void queryClient.invalidateQueries({
        queryKey: [
          'maas',
          'org',
          activeOrgId ?? 'unknown',
          'project',
          input.projectId,
          'keys',
        ],
      })
    },
    onError: (error, input) => {
      if (isVersionConflictError(error)) {
        setEditingKey(null)
        void queryClient.invalidateQueries({
          queryKey: [
            'maas',
            'org',
            activeOrgId ?? 'unknown',
            'project',
            input.projectId,
            'keys',
          ],
        })
        toast.error(
          t(
            'Resource was modified by another request. Data has been refreshed; please retry.'
          )
        )
        return
      }
      handleServerError(error, t('Failed to update project key'))
    },
  })

  const revokeKeyMutation = useMutation({
    retry: false,
    mutationFn: async (key: MaaSProjectKey) => {
      if (!activeProjectId) {
        throw new Error('No active project selected')
      }
      return revokeProjectKey(activeProjectId, key.public_id, {
        expected_version: key.version,
      })
    },
    onSuccess: () => {
      setKeyToRevoke(null)
      toast.success(t('Project key revoked'))
      if (activeProjectId) {
        void queryClient.invalidateQueries({
          queryKey: [
            'maas',
            'org',
            activeOrgId ?? 'unknown',
            'project',
            activeProjectId,
            'keys',
          ],
        })
      }
    },
    onError: (error) => {
      if (isVersionConflictError(error)) {
        setKeyToRevoke(null)
        if (activeProjectId) {
          void queryClient.invalidateQueries({
            queryKey: [
              'maas',
              'org',
              activeOrgId ?? 'unknown',
              'project',
              activeProjectId,
              'keys',
            ],
          })
        }
        toast.error(
          t(
            'Resource was modified by another request. Data has been refreshed; please retry.'
          )
        )
        return
      }
      handleServerError(error, t('Failed to revoke project key'))
    },
  })

  const handleCreateKeyDialogOpenChange = (open: boolean) => {
    setCreateDialogOpen(open)
    if (!open) {
      setKeyName('')
      setExpirationMode('default_90d')
      setSelectedScopeKeys([])
    }
  }

  const handleOpenEditKeyDialog = React.useCallback((key: MaaSProjectKey) => {
    setEditingKey(key)
    setEditKeyName(key.name)
    setEditKeyExpirationMode('keep')
    setEditKeyScopeKeys(extractScopeKeys(key.scopes ?? []))
  }, [])

  const handleToggleScope = (scopeKey: string, checked: boolean) => {
    setSelectedScopeKeys((prev) => {
      if (checked) {
        return prev.includes(scopeKey) ? prev : [...prev, scopeKey]
      }
      return prev.filter((item) => item !== scopeKey)
    })
  }

  const handleToggleEditKeyScope = (scopeKey: string, checked: boolean) => {
    setEditKeyScopeKeys((prev) => {
      if (checked) {
        return prev.includes(scopeKey) ? prev : [...prev, scopeKey]
      }
      return prev.filter((item) => item !== scopeKey)
    })
  }

  const handleCreateKeySubmit = (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!activeProjectId || !canManageKeys) return
    const trimmedName = keyName.trim()
    if (!trimmedName) return

    const nowSec = Math.floor(Date.now() / 1000)
    const expiresAt =
      expirationMode === 'never'
        ? 0
        : nowSec + DEFAULT_PROJECT_KEY_TTL_SECONDS
    const scopes = buildKeyModelScopes(
      createKeyScopeGroups,
      new Set(selectedScopeKeys)
    )

    createKeyMutation.mutate({
      projectId: activeProjectId,
      payload: {
        name: trimmedName,
        expires_at: expiresAt,
        scopes,
      },
    })
  }

  const handleEditKeySubmit = (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!activeProjectId || !canManageKeys || !editingKey) return
    const trimmedName = editKeyName.trim()
    if (!trimmedName) return

    let expiresAt: number | undefined
    if (editKeyExpirationMode === 'never') {
      expiresAt = 0
    } else if (editKeyExpirationMode === 'default_90d') {
      expiresAt = Math.floor(Date.now() / 1000) + DEFAULT_PROJECT_KEY_TTL_SECONDS
    }

    const scopes = buildKeyModelScopes(
      editKeyScopeGroups,
      new Set(editKeyScopeKeys)
    )

    updateKeyMutation.mutate({
      projectId: activeProjectId,
      keyId: editingKey.public_id,
      payload: {
        name: trimmedName,
        ...(expiresAt !== undefined ? { expires_at: expiresAt } : {}),
        scopes,
        expected_version: editingKey.version,
      },
    })
  }

  const keyColumns = React.useMemo<StaticDataTableColumn<MaaSProjectKey>[]>(
    () => [
      {
        id: 'name',
        header: t('Key Name'),
        cell: (row) => <span className='font-medium'>{row.name}</span>,
      },
      {
        id: 'prefix',
        header: t('Key Prefix'),
        cell: (row) => (
          <code className='bg-muted rounded px-1.5 py-0.5 font-mono text-xs'>
            {row.key_prefix}...
          </code>
        ),
      },
      {
        id: 'scopes',
        header: t('Scopes'),
        cell: (row) => {
          const scopes = row.scopes ?? []
          const scenarioCount = scopes.reduce(
            (sum, item) => sum + item.operation_scenarios.length,
            0
          )
          if (scopes.length === 0 || scenarioCount === 0) {
            return (
              <span className='text-muted-foreground text-xs'>
                {t('No scopes')}
              </span>
            )
          }
          return (
            <div className='flex flex-wrap items-center gap-1'>
              <Badge variant='outline'>
                {t('{{models}} models / {{scenarios}} scenarios', {
                  models: formatNumber(scopes.length, locale),
                  scenarios: formatNumber(scenarioCount, locale),
                })}
              </Badge>
              {scopes.slice(0, 2).map((scope) => (
                <Badge key={scope.model_id} variant='secondary'>
                  {scope.model_id}
                </Badge>
              ))}
              {scopes.length > 2 && (
                <Badge variant='secondary'>
                  +{formatNumber(scopes.length - 2, locale)}
                </Badge>
              )}
            </div>
          )
        },
      },
      {
        id: 'status',
        header: t('Status'),
        cell: (row) => (
          <StatusBadge
            label={getStatusLabel(row.status, t)}
            variant={getStatusVariant(row.status)}
            copyable={false}
          />
        ),
      },
      {
        id: 'expires_at',
        header: t('Expiration'),
        cell: (row) => (
          <span className='text-muted-foreground text-sm'>
            {formatKeyExpiry(row.expires_at, locale, t)}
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
              disabled={!canManageKeys || row.status === 'revoked'}
              onClick={() => handleOpenEditKeyDialog(row)}
            >
              <Pencil className='mr-1.5 size-3.5' aria-hidden='true' />
              {t('Edit Key')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant='destructive'
              disabled={!canManageKeys || row.status === 'revoked'}
              onClick={() => setKeyToRevoke(row)}
            >
              <Trash2 className='mr-1.5 size-3.5' aria-hidden='true' />
              {t('Revoke Key')}
            </Button>
          </div>
        ),
      },
    ],
    [canManageKeys, handleOpenEditKeyDialog, locale, t]
  )

  const policyColumns = React.useMemo<
    StaticDataTableColumn<MaaSProjectModelPolicy>[]
  >(
    () => [
      {
        id: 'model_id',
        header: t('Model'),
        cell: (row) => (
          <span className='font-mono text-sm'>
            {row.public_model_id || row.model_id}
          </span>
        ),
      },
      {
        id: 'operation_scenarios',
        header: t('Operation Scenarios'),
        cell: (row) => (
          <div className='flex flex-wrap gap-1'>
            {row.operation_scenarios.map((item) => (
              <Badge
                key={`${item.operation}:${item.scenario}`}
                variant='secondary'
              >
                {item.operation}:{item.scenario}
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
            label={getStatusLabel(row.status, t)}
            variant={getStatusVariant(row.status)}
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
          <Button
            type='button'
            size='sm'
            variant='outline'
            disabled={!canManageProject}
            onClick={() => handleOpenPolicyDialog(row)}
          >
            <Pencil className='mr-1.5 size-3.5' aria-hidden='true' />
            {t('Edit Policy')}
          </Button>
        ),
      },
    ],
    [canManageProject, handleOpenPolicyDialog, locale, t]
  )

  if (tenant.isLoadingOrganizations) {
    return <LoadingState message={t('Loading tenant workspace...')} />
  }

  if (tenant.error) {
    return (
      <ErrorState
        title={t('Failed to load tenant workspace')}
        onRetry={tenant.refetch}
      />
    )
  }

  const createOrgDialog = (
    <Dialog
      open={createOrgDialogOpen}
      onOpenChange={(open) => {
        setCreateOrgDialogOpen(open)
        if (!open) setNewOrgName('')
      }}
      title={t('Create Organization')}
      description={t(
        'Create an isolated organization to group projects, policies, and service keys.'
      )}
    >
      <form
        className='flex flex-col gap-4'
        onSubmit={(event) => {
          event.preventDefault()
          const trimmed = newOrgName.trim()
          if (!trimmed) return
          createOrgMutation.mutate(trimmed)
        }}
      >
        <div className='flex flex-col gap-1.5'>
          <Label htmlFor='maas-org-name'>{t('Organization Name')}</Label>
          <Input
            id='maas-org-name'
            value={newOrgName}
            onChange={(event) => setNewOrgName(event.target.value)}
            placeholder={t('e.g. Acme Platform Team')}
            required
          />
        </div>
        <div className='flex justify-end gap-2 pt-2'>
          <Button
            type='button'
            variant='outline'
            onClick={() => setCreateOrgDialogOpen(false)}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            disabled={createOrgMutation.isPending || !newOrgName.trim()}
          >
            {t('Create Organization')}
          </Button>
        </div>
      </form>
    </Dialog>
  )

  // Cold-start onboarding when the user has 0 organizations.
  if (tenant.organizations.length === 0) {
    return (
      <div className='flex flex-col gap-6'>
        <EmptyState
          bordered
          icon={Building2}
          title={t('Welcome to MaaS')}
          description={t(
            'Create your first organization to manage isolated projects, model policies, and service keys.'
          )}
          action={
            <Button type='button' onClick={() => setCreateOrgDialogOpen(true)}>
              <Plus className='mr-1.5 size-4' aria-hidden='true' />
              {t('Create Organization')}
            </Button>
          }
        />
        {createOrgDialog}
      </div>
    )
  }

  const keysTotal = keysQuery.data?.total ?? 0
  const keysPageSize = keysQuery.data?.size || TABLE_PAGE_SIZE
  const keysTotalPages = Math.max(1, Math.ceil(keysTotal / keysPageSize))
  const showKeysPagination = keysTotal > keysPageSize || keysPage > 1

  const policiesTotal = policiesQuery.data?.total ?? 0
  const policiesPageSize = policiesQuery.data?.size || TABLE_PAGE_SIZE
  const policiesTotalPages = Math.max(
    1,
    Math.ceil(policiesTotal / policiesPageSize)
  )
  const showPoliciesPagination =
    policiesTotal > policiesPageSize || policiesPage > 1

  const renderKeysContent = () => {
    if (!canManageKeys) {
      return (
        <Alert data-testid='maas-keys-readonly-notice'>
          <Lock className='size-4' aria-hidden='true' />
          <AlertTitle>{t('Restricted Access')}</AlertTitle>
          <AlertDescription>
            {t(
              'You do not have permission to view or manage project keys. Contact a project or organization administrator.'
            )}
          </AlertDescription>
        </Alert>
      )
    }
    if (keysQuery.isLoading) {
      return <LoadingState message={t('Loading project keys...')} />
    }
    if (keysQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load project keys')}
          onRetry={() => void keysQuery.refetch()}
        />
      )
    }
    return (
      <div className='flex flex-col gap-3'>
        <StaticDataTable
          columns={keyColumns}
          data={keysQuery.data?.items ?? []}
          getRowKey={(row) => row.public_id}
          emptyContent={
            <EmptyState
              className='min-h-[140px]'
              title={t('No project keys yet')}
              description={t(
                'Create a scoped project key to authenticate MaaS requests.'
              )}
            />
          }
        />
        {showKeysPagination && (
          <div
            className='flex flex-wrap items-center justify-between gap-2 border-t pt-3 text-sm'
            data-testid='maas-keys-pagination'
          >
            <span className='text-muted-foreground'>
              {t('Page {{page}} of {{totalPages}} ({{total}} total)', {
                page: formatNumber(keysPage, locale),
                totalPages: formatNumber(keysTotalPages, locale),
                total: formatNumber(keysTotal, locale),
              })}
            </span>
            <div className='flex items-center gap-2'>
              <Button
                type='button'
                size='sm'
                variant='outline'
                disabled={keysPage <= 1}
                onClick={() => setKeysPage((prev) => Math.max(1, prev - 1))}
              >
                {t('Previous')}
              </Button>
              <Button
                type='button'
                size='sm'
                variant='outline'
                disabled={keysPage >= keysTotalPages}
                onClick={() =>
                  setKeysPage((prev) => Math.min(keysTotalPages, prev + 1))
                }
              >
                {t('Next')}
              </Button>
            </div>
          </div>
        )}
      </div>
    )
  }

  const renderPoliciesContent = () => {
    if (policiesQuery.isLoading) {
      return <LoadingState message={t('Loading model policies...')} />
    }
    if (policiesQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load model policies')}
          onRetry={() => void policiesQuery.refetch()}
        />
      )
    }
    return (
      <div className='flex flex-col gap-3'>
        <StaticDataTable
          columns={policyColumns}
          data={policiesQuery.data?.items ?? []}
          getRowKey={(row) => row.model_id}
          emptyContent={
            <EmptyState
              className='min-h-[140px]'
              title={t('No model policies configured')}
              description={t(
                'Model access is denied by default until a policy is added.'
              )}
            />
          }
        />
        {showPoliciesPagination && (
          <div
            className='flex flex-wrap items-center justify-between gap-2 border-t pt-3 text-sm'
            data-testid='maas-policies-pagination'
          >
            <span className='text-muted-foreground'>
              {t('Page {{page}} of {{totalPages}} ({{total}} total)', {
                page: formatNumber(policiesPage, locale),
                totalPages: formatNumber(policiesTotalPages, locale),
                total: formatNumber(policiesTotal, locale),
              })}
            </span>
            <div className='flex items-center gap-2'>
              <Button
                type='button'
                size='sm'
                variant='outline'
                disabled={policiesPage <= 1}
                onClick={() => setPoliciesPage((prev) => Math.max(1, prev - 1))}
              >
                {t('Previous')}
              </Button>
              <Button
                type='button'
                size='sm'
                variant='outline'
                disabled={policiesPage >= policiesTotalPages}
                onClick={() =>
                  setPoliciesPage((prev) =>
                    Math.min(policiesTotalPages, prev + 1)
                  )
                }
              >
                {t('Next')}
              </Button>
            </div>
          </div>
        )}
      </div>
    )
  }

  const quickstartCurl = createdKey
    ? buildKeyQuickstartCurl(createdKey.rawKey, createdKey.firstModelId)
    : null

  return (
    <div className='flex flex-col gap-6'>
      {/* Organization & Project Switcher */}
      <TitledCard
        title={t('MaaS Workspace')}
        description={t(
          'Switch organizations and projects to manage isolated project keys and model policies.'
        )}
        icon={<Building2 className='size-5' aria-hidden='true' />}
        action={
          <div className='flex flex-wrap gap-2'>
            <Button
              type='button'
              size='sm'
              variant='outline'
              onClick={() => setCreateOrgDialogOpen(true)}
            >
              <Plus className='mr-1.5 size-4' aria-hidden='true' />
              {t('Create Organization')}
            </Button>
            {tenant.organization && canManageOrg && (
              <Button
                type='button'
                size='sm'
                variant='outline'
                onClick={handleOpenEditOrgDialog}
              >
                <Pencil className='mr-1.5 size-3.5' aria-hidden='true' />
                {t('Edit Organization')}
              </Button>
            )}
            <Button
              type='button'
              size='sm'
              disabled={!activeOrgId || !canManageOrg}
              onClick={() => setCreateProjectDialogOpen(true)}
            >
              <Plus className='mr-1.5 size-4' aria-hidden='true' />
              {t('Create Project')}
            </Button>
          </div>
        }
      >
        <div className='grid gap-4 sm:grid-cols-2'>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-org-select'>{t('Organization')}</Label>
            <NativeSelect
              id='maas-org-select'
              aria-label={t('Organization')}
              className='w-full'
              value={tenant.organizationId ?? ''}
              onChange={(event) =>
                tenant.selectOrganization(event.target.value || null)
              }
            >
              {tenant.organizations.map((org) => (
                <NativeSelectOption key={org.public_id} value={org.public_id}>
                  {org.name}
                </NativeSelectOption>
              ))}
            </NativeSelect>
            {tenant.organization && (
              <div
                className='text-muted-foreground flex items-center gap-1.5 text-xs'
                data-testid='maas-org-public-id'
              >
                <span>{t('Organization Public ID')}:</span>
                <code className='bg-muted text-foreground rounded px-1.5 py-0.5 font-mono'>
                  {tenant.organization.public_id}
                </code>
                <CopyButton
                  value={tenant.organization.public_id}
                  size='icon'
                  className='size-6'
                  iconClassName='size-3.5'
                  aria-label={t('Copy organization ID')}
                />
              </div>
            )}
          </div>

          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-project-select'>{t('Project')}</Label>
            <NativeSelect
              id='maas-project-select'
              aria-label={t('Project')}
              className='w-full'
              value={tenant.projectId ?? ''}
              disabled={tenant.projects.length === 0}
              onChange={(event) =>
                tenant.selectProject(event.target.value || null)
              }
            >
              {tenant.projects.map((proj) => (
                <NativeSelectOption key={proj.public_id} value={proj.public_id}>
                  {proj.name}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>
        </div>

        {tenant.project ? (
          <div className='mt-4 flex flex-wrap items-center justify-between gap-3 border-t pt-4 text-sm'>
            <div className='flex flex-wrap items-center gap-3'>
              <span className='inline-flex items-center gap-1.5 font-medium'>
                <FolderKanban className='size-4' aria-hidden='true' />
                {tenant.project.name}
              </span>
              <StatusBadge
                label={getStatusLabel(tenant.project.status, t)}
                variant={getStatusVariant(tenant.project.status)}
                copyable={false}
              />
              <span className='text-muted-foreground'>
                {t('Policy Version')}: v
                {formatNumber(tenant.project.policy_version, locale)}
              </span>
            </div>
            {canManageProject && (
              <Button
                type='button'
                size='sm'
                variant='outline'
                onClick={handleOpenEditProjectDialog}
              >
                <Pencil className='mr-1.5 size-3.5' aria-hidden='true' />
                {t('Edit Project')}
              </Button>
            )}
          </div>
        ) : (
          <EmptyState
            className='mt-4 min-h-[160px]'
            title={t('No project selected')}
            description={t(
              'Select an organization and project to inspect keys and model policies.'
            )}
          />
        )}
      </TitledCard>

      {/* Tabbed Workspace Sections */}
      <Tabs
        value={activeWorkspaceTab}
        onValueChange={(value) => setActiveWorkspaceTab(value as WorkspaceTab)}
        data-testid='maas-workspace-tabs'
      >
        <TabsList className='flex-wrap'>
          <TabsTrigger value='overview'>{t('Overview')}</TabsTrigger>
          <TabsTrigger value='policies'>{t('Model Policies')}</TabsTrigger>
          <TabsTrigger value='billing'>{t('Billing & Operations')}</TabsTrigger>
          <TabsTrigger value='assets'>{t('Assets & Image Jobs')}</TabsTrigger>
          <TabsTrigger value='members'>{t('Members')}</TabsTrigger>
        </TabsList>

        <TabsContent value='overview' className='pt-4'>
          {tenant.project ? (
            <TitledCard
              title={t('Project Keys')}
              description={t(
                'Isolated sk-maas_ service credentials scoped to this project.'
              )}
              icon={<KeyRound className='size-5' aria-hidden='true' />}
              action={
                <Button
                  type='button'
                  size='sm'
                  disabled={!canManageKeys}
                  onClick={() => setCreateDialogOpen(true)}
                >
                  <Plus className='mr-1.5 size-4' aria-hidden='true' />
                  {t('Create Project Key')}
                </Button>
              }
            >
              {renderKeysContent()}
            </TitledCard>
          ) : (
            <EmptyState
              bordered
              icon={KeyRound}
              title={t('No project selected')}
              description={t(
                'Select or create a project to manage isolated service keys.'
              )}
            />
          )}
        </TabsContent>

        <TabsContent value='policies' className='pt-4'>
          {tenant.project ? (
            <TitledCard
              title={t('Project Model Policies')}
              description={t(
                'Declared model and operation scenario policies for this project.'
              )}
              icon={<ShieldCheck className='size-5' aria-hidden='true' />}
              action={
                <Button
                  type='button'
                  size='sm'
                  disabled={!canManageProject}
                  onClick={() => handleOpenPolicyDialog(null)}
                >
                  <Plus className='mr-1.5 size-4' aria-hidden='true' />
                  {t('Add Model Policy')}
                </Button>
              }
            >
              {renderPoliciesContent()}
            </TitledCard>
          ) : (
            <EmptyState
              bordered
              icon={ShieldCheck}
              title={t('No project selected')}
              description={t(
                'Select or create a project to configure model policies.'
              )}
            />
          )}
        </TabsContent>

        <TabsContent value='billing' className='pt-4'>
          <MaaSBillingPanel
            organization={tenant.organization}
            project={tenant.project}
            orgRole={orgRole}
          />
        </TabsContent>

        <TabsContent value='assets' className='pt-4'>
          <MaaSAssetsJobsPanel
            organization={tenant.organization}
            project={tenant.project}
            canInvoke={canInvoke}
            isActive={isActive}
          />
        </TabsContent>

        <TabsContent value='members' className='pt-4'>
          <MaaSMembersPanel
            organization={tenant.organization}
            project={tenant.project}
            canManageOrg={canManageOrg}
            canManageProject={canManageProject}
            canTransferOwnership={canTransferOwnership}
            requestTransferOwnershipProof={props.requestTransferOwnershipProof}
          />
        </TabsContent>
      </Tabs>

      {/* Create Organization Dialog (T02) */}
      {createOrgDialog}

      {/* Edit Organization Dialog (T04) */}
      <Dialog
        open={editOrgDialogOpen}
        onOpenChange={setEditOrgDialogOpen}
        title={t('Edit Organization')}
        description={t('Update organization name and status.')}
      >
        <form
          className='flex flex-col gap-4'
          onSubmit={(event) => {
            event.preventDefault()
            if (!activeOrgId || !tenant.organization) return
            const trimmed = editOrgName.trim()
            if (!trimmed) return
            updateOrgMutation.mutate({
              organizationId: activeOrgId,
              name: trimmed,
              status: editOrgStatus,
              expected_version: tenant.organization.version,
            })
          }}
        >
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-edit-org-name'>{t('Organization Name')}</Label>
            <Input
              id='maas-edit-org-name'
              value={editOrgName}
              onChange={(event) => setEditOrgName(event.target.value)}
              required
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-edit-org-status'>{t('Status')}</Label>
            <NativeSelect
              id='maas-edit-org-status'
              aria-label={t('Status')}
              className='w-full'
              value={editOrgStatus}
              onChange={(event) =>
                setEditOrgStatus(event.target.value as TenantStatus)
              }
            >
              <NativeSelectOption value='active'>
                {t('Active')}
              </NativeSelectOption>
              <NativeSelectOption value='suspended'>
                {t('Suspended')}
              </NativeSelectOption>
              <NativeSelectOption value='disabled'>
                {t('Disabled')}
              </NativeSelectOption>
            </NativeSelect>
          </div>
          <div className='flex justify-end gap-2 pt-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => setEditOrgDialogOpen(false)}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              disabled={updateOrgMutation.isPending || !editOrgName.trim()}
            >
              {t('Save Changes')}
            </Button>
          </div>
        </form>
      </Dialog>

      {/* Create Project Dialog (T11) */}
      <Dialog
        open={createProjectDialogOpen}
        onOpenChange={(open) => {
          setCreateProjectDialogOpen(open)
          if (!open) setNewProjectName('')
        }}
        title={t('Create Project')}
        description={t(
          'Create a project under the current organization to manage keys and model policies.'
        )}
      >
        <form
          className='flex flex-col gap-4'
          onSubmit={(event) => {
            event.preventDefault()
            const trimmed = newProjectName.trim()
            if (!activeOrgId || !trimmed) return
            createProjectMutation.mutate({
              organizationId: activeOrgId,
              name: trimmed,
            })
          }}
        >
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-project-name'>{t('Project Name')}</Label>
            <Input
              id='maas-project-name'
              value={newProjectName}
              onChange={(event) => setNewProjectName(event.target.value)}
              placeholder={t('e.g. Production Inference')}
              required
            />
          </div>
          <div className='flex justify-end gap-2 pt-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => setCreateProjectDialogOpen(false)}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              disabled={
                createProjectMutation.isPending ||
                !activeOrgId ||
                !newProjectName.trim()
              }
            >
              {t('Create Project')}
            </Button>
          </div>
        </form>
      </Dialog>

      {/* Edit Project Dialog (T13) */}
      <Dialog
        open={editProjectDialogOpen}
        onOpenChange={setEditProjectDialogOpen}
        title={t('Edit Project')}
        description={t('Update project name and status.')}
      >
        <form
          className='flex flex-col gap-4'
          onSubmit={(event) => {
            event.preventDefault()
            if (!activeProjectId || !tenant.project) return
            const trimmed = editProjectName.trim()
            if (!trimmed) return
            updateProjectMutation.mutate({
              projectId: activeProjectId,
              name: trimmed,
              status: editProjectStatus,
              expected_version: tenant.project.version,
            })
          }}
        >
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-edit-project-name'>{t('Project Name')}</Label>
            <Input
              id='maas-edit-project-name'
              value={editProjectName}
              onChange={(event) => setEditProjectName(event.target.value)}
              required
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-edit-project-status'>{t('Status')}</Label>
            <NativeSelect
              id='maas-edit-project-status'
              aria-label={t('Status')}
              className='w-full'
              value={editProjectStatus}
              onChange={(event) =>
                setEditProjectStatus(event.target.value as TenantStatus)
              }
            >
              <NativeSelectOption value='active'>
                {t('Active')}
              </NativeSelectOption>
              <NativeSelectOption value='suspended'>
                {t('Suspended')}
              </NativeSelectOption>
              <NativeSelectOption value='disabled'>
                {t('Disabled')}
              </NativeSelectOption>
            </NativeSelect>
          </div>
          <div className='flex justify-end gap-2 pt-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => setEditProjectDialogOpen(false)}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              disabled={
                updateProjectMutation.isPending || !editProjectName.trim()
              }
            >
              {t('Save Changes')}
            </Button>
          </div>
        </form>
      </Dialog>

      {/* Upsert Project Model Policy Dialog (M02) */}
      <Dialog
        open={policyDialogOpen}
        onOpenChange={(open) => {
          setPolicyDialogOpen(open)
          if (!open) {
            setEditingPolicy(null)
            setPolicyLimitsError(null)
          }
        }}
        title={
          editingPolicy ? t('Edit Model Policy') : t('Add Model Policy')
        }
        description={t(
          'Declare allowed operation scenarios and status for this model in the current project.'
        )}
      >
        <form className='flex flex-col gap-4' onSubmit={handlePolicySubmit}>
          {!editingPolicy && catalogModels.length > 0 && (
            <div className='flex flex-col gap-1.5'>
              <Label htmlFor='maas-policy-model-select'>
                {t('Catalog Model')}
              </Label>
              <NativeSelect
                id='maas-policy-model-select'
                aria-label={t('Catalog Model')}
                className='w-full'
                value={
                  catalogModels.some((item) => item.model_id === policyModelId)
                    ? policyModelId
                    : ''
                }
                onChange={(event) => {
                  if (event.target.value) {
                    setPolicyModelId(event.target.value)
                  }
                }}
              >
                <NativeSelectOption value=''>
                  {t('Select a catalog model or enter manually')}
                </NativeSelectOption>
                {catalogModels.map((item) => (
                  <NativeSelectOption key={item.model_id} value={item.model_id}>
                    {item.public_model_id}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            </div>
          )}

          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-policy-model-id'>{t('Model ID')}</Label>
            <Input
              id='maas-policy-model-id'
              value={policyModelId}
              onChange={(event) => setPolicyModelId(event.target.value)}
              placeholder={t('e.g. mdl_gpt_4o')}
              disabled={editingPolicy !== null}
              required
            />
          </div>

          <div className='flex flex-col gap-2'>
            <Label>{t('Operation Scenarios')}</Label>
            <div className='flex flex-wrap gap-3 rounded-md border p-3'>
              {STANDARD_OPERATIONS.map((op) => {
                const inputId = `maas-policy-op-${op}`
                const checked = policyScenarios.some(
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
                        handleTogglePolicyDefaultOperation(op, Boolean(next))
                      }
                    />
                    <span>{`${op}:default`}</span>
                  </label>
                )
              })}
            </div>

            <div className='flex flex-wrap items-end gap-2'>
              <div className='flex min-w-[140px] flex-1 flex-col gap-1'>
                <Label htmlFor='maas-policy-custom-op'>{t('Operation')}</Label>
                <NativeSelect
                  id='maas-policy-custom-op'
                  aria-label={t('Operation')}
                  className='w-full'
                  value={customScenarioOp}
                  onChange={(event) =>
                    setCustomScenarioOp(event.target.value as MaaSOperation)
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
                <Label htmlFor='maas-policy-custom-scenario'>
                  {t('Scenario')}
                </Label>
                <Input
                  id='maas-policy-custom-scenario'
                  value={customScenarioName}
                  onChange={(event) =>
                    setCustomScenarioName(event.target.value)
                  }
                  placeholder={t('e.g. streaming')}
                />
              </div>
              <Button
                type='button'
                size='sm'
                variant='outline'
                disabled={!customScenarioName.trim()}
                onClick={handleAddCustomPolicyScenario}
              >
                {t('Add Scenario')}
              </Button>
            </div>

            {policyScenarios.length > 0 && (
              <div
                className='flex flex-wrap gap-1.5'
                data-testid='maas-policy-selected-scenarios'
              >
                {policyScenarios.map((sc) => {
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
                        onClick={() => handleRemovePolicyScenario(sc)}
                      >
                        <X className='size-3' aria-hidden='true' />
                      </button>
                    </Badge>
                  )
                })}
              </div>
            )}
          </div>

          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-policy-limits'>{t('Limits (JSON)')}</Label>
            <Textarea
              id='maas-policy-limits'
              className='font-mono text-xs'
              rows={3}
              value={policyLimitsText}
              aria-invalid={policyLimitsError !== null}
              onChange={(event) => {
                setPolicyLimitsText(event.target.value)
                if (policyLimitsError) setPolicyLimitsError(null)
              }}
              placeholder='{"rpm": 60, "tpm": 100000}'
            />
            {policyLimitsError && (
              <p
                className='text-destructive text-xs'
                role='alert'
                data-testid='maas-policy-limits-error'
              >
                {policyLimitsError}
              </p>
            )}
          </div>

          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-policy-status'>{t('Status')}</Label>
            <NativeSelect
              id='maas-policy-status'
              aria-label={t('Status')}
              className='w-full'
              value={policyStatus}
              onChange={(event) =>
                setPolicyStatus(event.target.value as PolicyStatus)
              }
            >
              <NativeSelectOption value='active'>
                {t('Active')}
              </NativeSelectOption>
              <NativeSelectOption value='disabled'>
                {t('Disabled')}
              </NativeSelectOption>
            </NativeSelect>
          </div>

          <div className='flex justify-end gap-2 pt-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => setPolicyDialogOpen(false)}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              disabled={
                upsertPolicyMutation.isPending ||
                !policyModelId.trim() ||
                policyScenarios.length === 0
              }
            >
              {t('Save Policy')}
            </Button>
          </div>
        </form>
      </Dialog>

      {/* Create Project Key Dialog (K02) */}
      <Dialog
        open={createDialogOpen}
        onOpenChange={handleCreateKeyDialogOpenChange}
        title={t('Create Project Key')}
        description={t(
          'Plaintext keys are displayed only once upon creation and cannot be recovered later.'
        )}
      >
        <form className='flex flex-col gap-4' onSubmit={handleCreateKeySubmit}>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-key-name'>{t('Key Name')}</Label>
            <Input
              id='maas-key-name'
              value={keyName}
              onChange={(event) => setKeyName(event.target.value)}
              placeholder={t('e.g. Production Inference Key')}
              required
            />
          </div>

          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-key-expiration'>{t('Expiration')}</Label>
            <NativeSelect
              id='maas-key-expiration'
              aria-label={t('Expiration')}
              className='w-full'
              value={expirationMode}
              onChange={(event) =>
                setExpirationMode(event.target.value as KeyExpirationOption)
              }
            >
              <NativeSelectOption value='default_90d'>
                {t('90 days (Recommended)', {
                  days: DEFAULT_PROJECT_KEY_TTL_DAYS,
                })}
              </NativeSelectOption>
              <NativeSelectOption value='never'>
                {t('Never expires')}
              </NativeSelectOption>
            </NativeSelect>
          </div>

          {expirationMode === 'never' && (
            <Alert variant='destructive'>
              <AlertTriangle className='size-4' aria-hidden='true' />
              <AlertTitle>{t('Never-expiring key warning')}</AlertTitle>
              <AlertDescription>
                {t(
                  'A never-expiring key remains valid until manually revoked. Rotate or revoke immediately if compromised.'
                )}
              </AlertDescription>
            </Alert>
          )}

          <div className='flex flex-col gap-2'>
            <Label>{t('Key Scopes')}</Label>
            <p className='text-muted-foreground text-xs'>
              {t('Select allowed models and operation scenarios for this key.')}
            </p>
            {createKeyScopeGroups.length === 0 ? (
              <p className='text-muted-foreground rounded-md border px-3 py-2 text-xs'>
                {t('No active model policies available to scope this key.')}
              </p>
            ) : (
              <div
                className='flex max-h-48 flex-col gap-2.5 overflow-y-auto rounded-md border p-3'
                data-testid='maas-key-scope-selector'
              >
                {createKeyScopeGroups.map((group) => (
                  <div
                    key={group.model_id}
                    className='flex flex-col gap-1.5 border-b pb-2 last:border-b-0 last:pb-0'
                  >
                    <span className='font-mono text-xs font-medium'>
                      {group.display_label}
                    </span>
                    <div className='flex flex-wrap gap-3'>
                      {group.operation_scenarios.map((sc) => {
                        const scopeKey = encodeScopeSelection(
                          group.model_id,
                          sc
                        )
                        const inputId = `maas-scope-${group.model_id}-${sc.operation}-${sc.scenario}`
                        const checked = selectedScopeKeys.includes(scopeKey)
                        return (
                          <label
                            key={scopeKey}
                            htmlFor={inputId}
                            className='inline-flex cursor-pointer items-center gap-1.5 text-xs'
                          >
                            <Checkbox
                              id={inputId}
                              checked={checked}
                              onCheckedChange={(next) =>
                                handleToggleScope(scopeKey, Boolean(next))
                              }
                            />
                            <span>
                              {sc.operation}:{sc.scenario}
                            </span>
                          </label>
                        )
                      })}
                    </div>
                  </div>
                ))}
              </div>
            )}

            {selectedScopeKeys.length === 0 && (
              <Alert data-testid='maas-key-empty-scopes-hint'>
                <Info className='size-4' aria-hidden='true' />
                <AlertDescription>
                  {t(
                    'No scopes selected. This key will not be able to invoke any models until scopes are added.'
                  )}
                </AlertDescription>
              </Alert>
            )}
          </div>

          <div className='flex justify-end gap-2 pt-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => handleCreateKeyDialogOpenChange(false)}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              disabled={createKeyMutation.isPending || !keyName.trim()}
            >
              {t('Create Key')}
            </Button>
          </div>
        </form>
      </Dialog>

      {/* Edit Project Key Dialog (K04) */}
      <Dialog
        open={editingKey !== null}
        onOpenChange={(open) => {
          if (!open) setEditingKey(null)
        }}
        title={t('Edit Project Key')}
        description={t('Update key name, expiration, and model scopes.')}
      >
        <form className='flex flex-col gap-4' onSubmit={handleEditKeySubmit}>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-edit-key-name'>{t('Key Name')}</Label>
            <Input
              id='maas-edit-key-name'
              value={editKeyName}
              onChange={(event) => setEditKeyName(event.target.value)}
              required
            />
          </div>

          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-edit-key-expiration'>{t('Expiration')}</Label>
            <NativeSelect
              id='maas-edit-key-expiration'
              aria-label={t('Expiration')}
              className='w-full'
              value={editKeyExpirationMode}
              onChange={(event) =>
                setEditKeyExpirationMode(
                  event.target.value as EditKeyExpirationOption
                )
              }
            >
              <NativeSelectOption value='keep'>
                {editingKey
                  ? t('Keep current ({{expiry}})', {
                      expiry: formatKeyExpiry(editingKey.expires_at, locale, t),
                    })
                  : t('Keep current')}
              </NativeSelectOption>
              <NativeSelectOption value='default_90d'>
                {t('90 days (Recommended)', {
                  days: DEFAULT_PROJECT_KEY_TTL_DAYS,
                })}
              </NativeSelectOption>
              <NativeSelectOption value='never'>
                {t('Never expires')}
              </NativeSelectOption>
            </NativeSelect>
          </div>

          {editKeyExpirationMode === 'never' && (
            <Alert variant='destructive'>
              <AlertTriangle className='size-4' aria-hidden='true' />
              <AlertTitle>{t('Never-expiring key warning')}</AlertTitle>
              <AlertDescription>
                {t(
                  'A never-expiring key remains valid until manually revoked. Rotate or revoke immediately if compromised.'
                )}
              </AlertDescription>
            </Alert>
          )}

          <div className='flex flex-col gap-2'>
            <Label>{t('Key Scopes')}</Label>
            {editKeyScopeGroups.length === 0 ? (
              <p className='text-muted-foreground rounded-md border px-3 py-2 text-xs'>
                {t('No active model policies available to scope this key.')}
              </p>
            ) : (
              <div
                className='flex max-h-48 flex-col gap-2.5 overflow-y-auto rounded-md border p-3'
                data-testid='maas-edit-key-scope-selector'
              >
                {editKeyScopeGroups.map((group) => (
                  <div
                    key={group.model_id}
                    className='flex flex-col gap-1.5 border-b pb-2 last:border-b-0 last:pb-0'
                  >
                    <span className='font-mono text-xs font-medium'>
                      {group.display_label}
                    </span>
                    <div className='flex flex-wrap gap-3'>
                      {group.operation_scenarios.map((sc) => {
                        const scopeKey = encodeScopeSelection(
                          group.model_id,
                          sc
                        )
                        const inputId = `maas-edit-scope-${group.model_id}-${sc.operation}-${sc.scenario}`
                        const checked = editKeyScopeKeys.includes(scopeKey)
                        return (
                          <label
                            key={scopeKey}
                            htmlFor={inputId}
                            className='inline-flex cursor-pointer items-center gap-1.5 text-xs'
                          >
                            <Checkbox
                              id={inputId}
                              checked={checked}
                              onCheckedChange={(next) =>
                                handleToggleEditKeyScope(
                                  scopeKey,
                                  Boolean(next)
                                )
                              }
                            />
                            <span>
                              {sc.operation}:{sc.scenario}
                            </span>
                          </label>
                        )
                      })}
                    </div>
                  </div>
                ))}
              </div>
            )}
          </div>

          <div className='flex justify-end gap-2 pt-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => setEditingKey(null)}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              disabled={updateKeyMutation.isPending || !editKeyName.trim()}
            >
              {t('Save Changes')}
            </Button>
          </div>
        </form>
      </Dialog>

      {/* Reveal-Once Plaintext Key Dialog */}
      <Dialog
        open={createdKey !== null}
        onOpenChange={(open) => {
          if (!open) setCreatedKey(null)
        }}
        title={t('Save Your Project Key')}
        description={t(
          'This plaintext key is shown only once. Store it securely now; it cannot be retrieved after closing this dialog.'
        )}
        footer={
          <Button type='button' onClick={() => setCreatedKey(null)}>
            {t('I have saved this key')}
          </Button>
        }
      >
        {createdKey && (
          <div className='flex flex-col gap-4'>
            <div className='flex items-center gap-2 rounded-lg border p-3'>
              <code
                data-testid='maas-created-raw-key'
                className='min-w-0 flex-1 break-all font-mono text-sm'
              >
                {createdKey.rawKey}
              </code>
              <CopyButton
                value={createdKey.rawKey}
                aria-label={t('Copy project key')}
              />
            </div>

            {quickstartCurl && (
              <div className='flex flex-col gap-2'>
                <div className='flex items-center justify-between gap-2'>
                  <span className='text-xs font-medium'>
                    {t('Quickstart (cURL)')}
                  </span>
                  <CopyButton
                    value={quickstartCurl}
                    size='sm'
                    variant='outline'
                    aria-label={t('Copy quickstart command')}
                  >
                    {t('Copy')}
                  </CopyButton>
                </div>
                <pre
                  data-testid='maas-created-key-quickstart'
                  className='bg-muted overflow-x-auto rounded-lg border p-3 font-mono text-xs whitespace-pre-wrap break-all'
                >
                  {quickstartCurl}
                </pre>
              </div>
            )}
          </div>
        )}
      </Dialog>

      {/* Direct Revoke ConfirmDialog (No MFA barrier for rapid incident response) */}
      <ConfirmDialog
        open={keyToRevoke !== null}
        onOpenChange={(open) => {
          if (!open) setKeyToRevoke(null)
        }}
        title={t('Revoke Project Key')}
        desc={t(
          'Revoking this key takes effect immediately and cannot be undone.'
        )}
        confirmText={t('Confirm Revoke')}
        destructive
        isLoading={revokeKeyMutation.isPending}
        handleConfirm={() => {
          if (keyToRevoke) {
            revokeKeyMutation.mutate(keyToRevoke)
          }
        }}
      />

      <SecureVerificationDialog {...verification.dialogProps} />
    </div>
  )
}
