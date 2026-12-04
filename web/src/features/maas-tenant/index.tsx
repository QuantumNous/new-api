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
  KeyRound,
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
  upsertProjectModelPolicy,
} from './api'
import { useMaaSTenant } from './context'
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
}

type KeyExpirationOption = 'default_90d' | 'never'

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

function getStatusVariant(status: string): 'success' | 'danger' | 'warning' | 'neutral' {
  if (status === 'active') return 'success'
  if (status === 'revoked' || status === 'disabled') return 'danger'
  if (status === 'suspended') return 'warning'
  return 'neutral'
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

function buildKeyModelScopes(
  policies: MaaSProjectModelPolicy[],
  selectedKeys: Set<string>
): KeyModelScope[] {
  const scopes: KeyModelScope[] = []
  for (const policy of policies) {
    const matched = policy.operation_scenarios.filter((sc) =>
      selectedKeys.has(encodeScopeSelection(policy.model_id, sc))
    )
    if (matched.length > 0) {
      scopes.push({
        model_id: policy.model_id,
        operation_scenarios: matched,
      })
    }
  }
  return scopes
}

export function MaaSTenantWorkspace(props: MaaSTenantWorkspaceProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const tenant = useMaaSTenant()
  const verification = useSecureVerification()

  const [createOrgDialogOpen, setCreateOrgDialogOpen] = React.useState(false)
  const [newOrgName, setNewOrgName] = React.useState('')
  const [createProjectDialogOpen, setCreateProjectDialogOpen] =
    React.useState(false)
  const [newProjectName, setNewProjectName] = React.useState('')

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

  const [createDialogOpen, setCreateDialogOpen] = React.useState(false)
  const [keyName, setKeyName] = React.useState('')
  const [expirationMode, setExpirationMode] =
    React.useState<KeyExpirationOption>('default_90d')
  const [selectedScopeKeys, setSelectedScopeKeys] = React.useState<string[]>([])
  const [revealedKey, setRevealedKey] = React.useState<string | null>(null)
  const [keyToRevoke, setKeyToRevoke] = React.useState<MaaSProjectKey | null>(
    null
  )

  const activeProjectId = tenant.project?.public_id ?? null
  const activeOrgId = tenant.organization?.public_id ?? null
  const canManageOrg = Boolean(
    tenant.organizationDetail?.permissions.can_manage ??
      tenant.organization?.permissions?.can_manage
  )
  const canManageProject = Boolean(
    tenant.projectDetail?.permissions.can_manage ??
      tenant.project?.permissions?.can_manage
  )
  const canManageKeys = Boolean(
    tenant.projectDetail?.permissions.can_manage_keys ??
      tenant.project?.permissions?.can_manage_keys
  )

  const keysQuery = useQuery({
    queryKey: maasQueryKeys.projectKeys(activeOrgId, activeProjectId ?? ''),
    queryFn: ({ signal }) =>
      listProjectKeys(activeProjectId as string, undefined, signal),
    enabled: Boolean(activeProjectId),
  })

  const policiesQuery = useQuery({
    queryKey: maasQueryKeys.projectModelPolicies(
      activeOrgId,
      activeProjectId ?? ''
    ),
    queryFn: ({ signal }) =>
      listProjectModelPolicies(activeProjectId as string, undefined, signal),
    enabled: Boolean(activeProjectId),
  })

  const catalogModelsQuery = useQuery({
    queryKey: maasQueryKeys.catalogModels(
      { organizationId: null, projectId: null },
      { purpose: 'policy-picker', size: 100 }
    ),
    queryFn: ({ signal }) => listCatalogModels({ size: 100 }, signal),
    enabled: policyDialogOpen && !editingPolicy,
  })

  const catalogModels = React.useMemo(
    () => catalogModelsQuery.data?.items ?? [],
    [catalogModelsQuery.data?.items]
  )

  const activePolicies = React.useMemo(
    () =>
      (policiesQuery.data?.items ?? []).filter(
        (policy) => policy.status === 'active'
      ),
    [policiesQuery.data?.items]
  )

  // Reset transient dialogs when switching organizations or projects.
  React.useEffect(() => {
    setCreateProjectDialogOpen(false)
    setNewProjectName('')
  }, [activeOrgId])

  React.useEffect(() => {
    setRevealedKey(null)
    setKeyToRevoke(null)
    setCreateDialogOpen(false)
    setKeyName('')
    setExpirationMode('default_90d')
    setSelectedScopeKeys([])
    setPolicyDialogOpen(false)
    setEditingPolicy(null)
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
      toast.success(t('Model policy saved'))
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.projectModelPolicies(
          activeOrgId,
          input.projectId
        ),
      })
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.project(activeOrgId, input.projectId),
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
        setPolicyDialogOpen(false)
        setEditingPolicy(null)
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.projectModelPolicies(
            activeOrgId,
            input.projectId
          ),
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

  const handleOpenPolicyDialog = React.useCallback(
    (policy: MaaSProjectModelPolicy | null) => {
      setEditingPolicy(policy)
      if (policy) {
        setPolicyModelId(policy.model_id)
        setPolicyScenarios(
          policy.operation_scenarios.length > 0
            ? [...policy.operation_scenarios]
            : []
        )
        setPolicyStatus(policy.status)
      } else {
        setPolicyModelId('')
        setPolicyScenarios([{ operation: 'chat', scenario: 'default' }])
        setPolicyStatus('active')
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

    upsertPolicyMutation.mutate({
      projectId: activeProjectId,
      modelId: trimmedModelId,
      operation_scenarios: policyScenarios,
      limits: editingPolicy?.limits,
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
    onSuccess: (result) => {
      if (!result) return
      setCreateDialogOpen(false)
      setKeyName('')
      setExpirationMode('default_90d')
      setSelectedScopeKeys([])
      setRevealedKey(result.raw_key)
      toast.success(t('Project key created'))
      if (activeProjectId) {
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.projectKeys(activeOrgId, activeProjectId),
        })
      }
    },
    onError: (error) => {
      handleServerError(error, t('Failed to create project key'))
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
          queryKey: maasQueryKeys.projectKeys(activeOrgId, activeProjectId),
        })
      }
    },
    onError: (error) => {
      if (getServerErrorStatus(error) === 409) {
        setKeyToRevoke(null)
        if (activeProjectId) {
          void queryClient.invalidateQueries({
            queryKey: maasQueryKeys.projectKeys(activeOrgId, activeProjectId),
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

  const handleToggleScope = (scopeKey: string, checked: boolean) => {
    setSelectedScopeKeys((prev) => {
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
      activePolicies,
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
        id: 'status',
        header: t('Status'),
        cell: (row) => (
          <StatusBadge
            label={row.status}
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
        ),
      },
    ],
    [canManageKeys, locale, t]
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
            label={row.status}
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

  const renderKeysContent = () => {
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
    )
  }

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
          <div className='mt-4 flex flex-wrap items-center gap-3 border-t pt-4 text-sm'>
            <span className='inline-flex items-center gap-1.5 font-medium'>
              <FolderKanban className='size-4' aria-hidden='true' />
              {tenant.project.name}
            </span>
            <StatusBadge
              label={tenant.project.status}
              variant={getStatusVariant(tenant.project.status)}
              copyable={false}
            />
            <span className='text-muted-foreground'>
              {t('Policy Version')}: v
              {formatNumber(tenant.project.policy_version, locale)}
            </span>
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

      {/* Project Keys Panel */}
      {tenant.project && (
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
      )}

      {/* Project Model Policies Panel */}
      {tenant.project && (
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
      )}

      {/* Create Organization Dialog (T02) */}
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

      {/* Upsert Project Model Policy Dialog (M02) */}
      <Dialog
        open={policyDialogOpen}
        onOpenChange={(open) => {
          setPolicyDialogOpen(open)
          if (!open) setEditingPolicy(null)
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

      {/* Create Project Key Dialog */}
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
            {activePolicies.length === 0 ? (
              <p className='text-muted-foreground rounded-md border px-3 py-2 text-xs'>
                {t('No active model policies available to scope this key.')}
              </p>
            ) : (
              <div
                className='flex max-h-48 flex-col gap-2.5 overflow-y-auto rounded-md border p-3'
                data-testid='maas-key-scope-selector'
              >
                {activePolicies.map((policy) => (
                  <div
                    key={policy.model_id}
                    className='flex flex-col gap-1.5 border-b pb-2 last:border-b-0 last:pb-0'
                  >
                    <span className='font-mono text-xs font-medium'>
                      {policy.public_model_id || policy.model_id}
                    </span>
                    <div className='flex flex-wrap gap-3'>
                      {policy.operation_scenarios.map((sc) => {
                        const scopeKey = encodeScopeSelection(
                          policy.model_id,
                          sc
                        )
                        const inputId = `maas-scope-${policy.model_id}-${sc.operation}-${sc.scenario}`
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

      {/* Reveal-Once Plaintext Key Dialog */}
      <Dialog
        open={revealedKey !== null}
        onOpenChange={(open) => {
          if (!open) setRevealedKey(null)
        }}
        title={t('Save Your Project Key')}
        description={t(
          'This plaintext key is shown only once. Store it securely now; it cannot be retrieved after closing this dialog.'
        )}
        footer={
          <Button type='button' onClick={() => setRevealedKey(null)}>
            {t('I have saved this key')}
          </Button>
        }
      >
        {revealedKey && (
          <div className='flex items-center gap-2 rounded-lg border p-3'>
            <code
              data-testid='maas-created-raw-key'
              className='min-w-0 flex-1 break-all font-mono text-sm'
            >
              {revealedKey}
            </code>
            <CopyButton
              value={revealedKey}
              aria-label={t('Copy project key')}
            />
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
