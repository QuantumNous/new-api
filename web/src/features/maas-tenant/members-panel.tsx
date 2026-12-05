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
  ArrowRightLeft,
  Pencil,
  Plus,
  Trash2,
  Users,
} from 'lucide-react'
import * as React from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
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
import {
  SecureVerificationDialog,
  useSecureVerification,
} from '@/features/auth/secure-verification'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import {
  getServerErrorSources,
  getServerErrorStatus,
} from '@/lib/server-error-message'

import {
  addOrganizationMember,
  addProjectMember,
  listOrganizationMembers,
  listProjectMembers,
  removeOrganizationMember,
  removeProjectMember,
  transferOrganizationOwnership,
  updateOrganizationMember,
  updateProjectMember,
} from './api'
import { maasQueryKeys } from './query-keys'
import type {
  MaaSOrganization,
  MaaSOrganizationMember,
  MaaSProject,
  MaaSProjectMember,
  MemberStatus,
  OrgRole,
  ProjectRole,
} from './types'

export type RequestTransferOwnershipProofFn = (context: {
  organization_id: string
  target_user_id: number
}) => Promise<string>

export interface MaaSMembersPanelProps {
  organization: MaaSOrganization | null
  project: MaaSProject | null
  canManageOrg: boolean
  canManageProject: boolean
  canTransferOwnership: boolean
  requestTransferOwnershipProof?: RequestTransferOwnershipProofFn
}

type AssignableOrgRole = Exclude<OrgRole, 'owner'>

const ASSIGNABLE_ORG_ROLES: AssignableOrgRole[] = ['admin', 'billing', 'member']
const PROJECT_ROLES: ProjectRole[] = ['admin', 'developer', 'viewer']

function getOrgRoleLabel(role: OrgRole, t: (key: string) => string): string {
  switch (role) {
    case 'owner':
      return t('Owner')
    case 'admin':
      return t('Admin')
    case 'billing':
      return t('Billing')
    case 'member':
      return t('Member')
    default:
      return t(role)
  }
}

function getProjectRoleLabel(
  role: ProjectRole,
  t: (key: string) => string
): string {
  switch (role) {
    case 'admin':
      return t('Admin')
    case 'developer':
      return t('Developer')
    case 'viewer':
      return t('Viewer')
    default:
      return t(role)
  }
}

function getMemberStatusLabel(
  status: MemberStatus,
  t: (key: string) => string
): string {
  if (status === 'active') return t('Active')
  if (status === 'revoked') return t('Revoked')
  return t(status)
}

function isVersionConflictError(error: unknown): boolean {
  return (
    getServerErrorStatus(error) === 409 &&
    getServerErrorSources(error).some(
      (source) => source.code === 'version_conflict'
    )
  )
}

function parsePositiveUserId(value: string): number | null {
  const trimmed = value.trim()
  if (!/^\d+$/.test(trimmed)) return null
  const parsed = Number.parseInt(trimmed, 10)
  if (!Number.isSafeInteger(parsed) || parsed <= 0) return null
  return parsed
}

export function MaaSMembersPanel(props: MaaSMembersPanelProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const verification = useSecureVerification()

  const activeOrgId = props.organization?.public_id ?? null
  const activeProjectId = props.project?.public_id ?? null

  // Organization member dialog states
  const [addOrgMemberOpen, setAddOrgMemberOpen] = React.useState(false)
  const [newOrgMemberUserId, setNewOrgMemberUserId] = React.useState('')
  const [newOrgMemberRole, setNewOrgMemberRole] =
    React.useState<AssignableOrgRole>('member')

  const [editingOrgMember, setEditingOrgMember] =
    React.useState<MaaSOrganizationMember | null>(null)
  const [editOrgMemberRole, setEditOrgMemberRole] =
    React.useState<AssignableOrgRole>('member')
  const [editOrgMemberStatus, setEditOrgMemberStatus] =
    React.useState<MemberStatus>('active')
  const [orgMemberToRemove, setOrgMemberToRemove] =
    React.useState<MaaSOrganizationMember | null>(null)

  // Ownership transfer dialog state
  const [transferDialogOpen, setTransferDialogOpen] = React.useState(false)
  const [transferTargetUserId, setTransferTargetUserId] = React.useState('')

  // Project member dialog states
  const [addProjectMemberOpen, setAddProjectMemberOpen] = React.useState(false)
  const [newProjectMemberUserId, setNewProjectMemberUserId] = React.useState('')
  const [newProjectMemberRole, setNewProjectMemberRole] =
    React.useState<ProjectRole>('developer')

  const [editingProjectMember, setEditingProjectMember] =
    React.useState<MaaSProjectMember | null>(null)
  const [editProjectMemberRole, setEditProjectMemberRole] =
    React.useState<ProjectRole>('developer')
  const [editProjectMemberStatus, setEditProjectMemberStatus] =
    React.useState<MemberStatus>('active')
  const [projectMemberToRemove, setProjectMemberToRemove] =
    React.useState<MaaSProjectMember | null>(null)

  React.useEffect(() => {
    setAddOrgMemberOpen(false)
    setEditingOrgMember(null)
    setOrgMemberToRemove(null)
    setTransferDialogOpen(false)
    setTransferTargetUserId('')
  }, [activeOrgId])

  React.useEffect(() => {
    setAddProjectMemberOpen(false)
    setEditingProjectMember(null)
    setProjectMemberToRemove(null)
  }, [activeProjectId])

  const orgMembersQuery = useQuery({
    queryKey: maasQueryKeys.organizationMembers(activeOrgId ?? ''),
    queryFn: ({ signal }) =>
      listOrganizationMembers(activeOrgId as string, undefined, signal),
    enabled: Boolean(activeOrgId),
  })

  const projectMembersQuery = useQuery({
    queryKey: maasQueryKeys.projectMembers(activeOrgId, activeProjectId ?? ''),
    queryFn: ({ signal }) =>
      listProjectMembers(activeProjectId as string, undefined, signal),
    enabled: Boolean(activeProjectId),
  })

  const activeNonOwnerOrgMembers = React.useMemo(
    () =>
      (orgMembersQuery.data?.items ?? []).filter(
        (m) => m.status === 'active' && m.role !== 'owner'
      ),
    [orgMembersQuery.data?.items]
  )

  const addOrgMemberMutation = useMutation({
    retry: false,
    mutationFn: (input: {
      organizationId: string
      user_id: number
      role: AssignableOrgRole
    }) =>
      addOrganizationMember(input.organizationId, {
        user_id: input.user_id,
        role: input.role,
      }),
    onSuccess: (_member, input) => {
      setAddOrgMemberOpen(false)
      setNewOrgMemberUserId('')
      setNewOrgMemberRole('member')
      toast.success(t('Organization member added'))
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.organizationMembers(input.organizationId),
      })
    },
    onError: (error) => {
      handleServerError(error, t('Failed to add organization member'))
    },
  })

  const updateOrgMemberMutation = useMutation({
    retry: false,
    mutationFn: (input: {
      organizationId: string
      userId: number
      role: AssignableOrgRole
      status: MemberStatus
      expected_version: number
    }) =>
      updateOrganizationMember(input.organizationId, input.userId, {
        role: input.role,
        status: input.status,
        expected_version: input.expected_version,
      }),
    onSuccess: (_member, input) => {
      setEditingOrgMember(null)
      toast.success(t('Organization member updated'))
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.organizationMembers(input.organizationId),
      })
    },
    onError: (error, input) => {
      if (isVersionConflictError(error)) {
        setEditingOrgMember(null)
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.organizationMembers(input.organizationId),
        })
        toast.error(
          t(
            'Resource was modified by another request. Data has been refreshed; please retry.'
          )
        )
        return
      }
      handleServerError(error, t('Failed to update organization member'))
    },
  })

  const removeOrgMemberMutation = useMutation({
    retry: false,
    mutationFn: (input: { organizationId: string; userId: number }) =>
      removeOrganizationMember(input.organizationId, input.userId),
    onSuccess: (_void, input) => {
      setOrgMemberToRemove(null)
      toast.success(t('Organization member removed'))
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.organizationMembers(input.organizationId),
      })
    },
    onError: (error) => {
      handleServerError(error, t('Failed to remove organization member'))
    },
  })

  const transferOwnershipMutation = useMutation({
    retry: false,
    mutationFn: async (input: {
      organizationId: string
      target_user_id: number
      expected_version: number
    }) => {
      let proofToken: string | null = null
      if (props.requestTransferOwnershipProof) {
        proofToken = await props.requestTransferOwnershipProof({
          organization_id: input.organizationId,
          target_user_id: input.target_user_id,
        })
      } else {
        const proof = await verification.requestVerification({
          scope: 'maas.org.transfer_ownership',
          context: {
            organization_id: input.organizationId,
            target_user_id: input.target_user_id,
          },
          title: t('Verify ownership transfer'),
          description: t(
            'Confirm your identity before transferring organization ownership.'
          ),
        })
        proofToken = proof?.proof_token ?? null
      }
      if (!proofToken) {
        return null
      }
      return transferOrganizationOwnership(
        input.organizationId,
        {
          target_user_id: input.target_user_id,
          expected_version: input.expected_version,
        },
        proofToken
      )
    },
    onSuccess: (result, input) => {
      if (!result) return
      setTransferDialogOpen(false)
      setTransferTargetUserId('')
      toast.success(t('Organization ownership transferred'))
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.organizations(),
      })
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.organization(input.organizationId),
      })
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.organizationMembers(input.organizationId),
      })
    },
    onError: (error, input) => {
      if (isVersionConflictError(error)) {
        setTransferDialogOpen(false)
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.organization(input.organizationId),
        })
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.organizationMembers(input.organizationId),
        })
        toast.error(
          t(
            'Resource was modified by another request. Data has been refreshed; please retry.'
          )
        )
        return
      }
      handleServerError(error, t('Failed to transfer organization ownership'))
    },
  })

  const addProjectMemberMutation = useMutation({
    retry: false,
    mutationFn: (input: {
      projectId: string
      user_id: number
      role: ProjectRole
    }) =>
      addProjectMember(input.projectId, {
        user_id: input.user_id,
        role: input.role,
      }),
    onSuccess: (_member, input) => {
      setAddProjectMemberOpen(false)
      setNewProjectMemberUserId('')
      setNewProjectMemberRole('developer')
      toast.success(t('Project member added'))
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.projectMembers(activeOrgId, input.projectId),
      })
    },
    onError: (error) => {
      handleServerError(error, t('Failed to add project member'))
    },
  })

  const updateProjectMemberMutation = useMutation({
    retry: false,
    mutationFn: (input: {
      projectId: string
      userId: number
      role: ProjectRole
      status: MemberStatus
      expected_version: number
    }) =>
      updateProjectMember(input.projectId, input.userId, {
        role: input.role,
        status: input.status,
        expected_version: input.expected_version,
      }),
    onSuccess: (_member, input) => {
      setEditingProjectMember(null)
      toast.success(t('Project member updated'))
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.projectMembers(activeOrgId, input.projectId),
      })
    },
    onError: (error, input) => {
      if (isVersionConflictError(error)) {
        setEditingProjectMember(null)
        void queryClient.invalidateQueries({
          queryKey: maasQueryKeys.projectMembers(activeOrgId, input.projectId),
        })
        toast.error(
          t(
            'Resource was modified by another request. Data has been refreshed; please retry.'
          )
        )
        return
      }
      handleServerError(error, t('Failed to update project member'))
    },
  })

  const removeProjectMemberMutation = useMutation({
    retry: false,
    mutationFn: (input: { projectId: string; userId: number }) =>
      removeProjectMember(input.projectId, input.userId),
    onSuccess: (_void, input) => {
      setProjectMemberToRemove(null)
      toast.success(t('Project member removed'))
      void queryClient.invalidateQueries({
        queryKey: maasQueryKeys.projectMembers(activeOrgId, input.projectId),
      })
    },
    onError: (error) => {
      handleServerError(error, t('Failed to remove project member'))
    },
  })

  const orgMemberColumns = React.useMemo<
    StaticDataTableColumn<MaaSOrganizationMember>[]
  >(
    () => [
      {
        id: 'user_id',
        header: t('User ID'),
        cell: (row) => (
          <span className='font-mono text-sm'>
            #{formatNumber(row.user_id, locale)}
          </span>
        ),
      },
      {
        id: 'role',
        header: t('Role'),
        cell: (row) => (
          <Badge variant={row.role === 'owner' ? 'default' : 'outline'}>
            {getOrgRoleLabel(row.role, t)}
          </Badge>
        ),
      },
      {
        id: 'status',
        header: t('Status'),
        cell: (row) => (
          <StatusBadge
            label={getMemberStatusLabel(row.status, t)}
            variant={row.status === 'active' ? 'success' : 'danger'}
            copyable={false}
          />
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
              disabled={!props.canManageOrg || row.role === 'owner'}
              onClick={() => {
                setEditingOrgMember(row)
                setEditOrgMemberRole(
                  row.role === 'owner' ? 'admin' : row.role
                )
                setEditOrgMemberStatus(row.status)
              }}
            >
              <Pencil className='mr-1.5 size-3.5' aria-hidden='true' />
              {t('Edit')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant='destructive'
              disabled={!props.canManageOrg || row.role === 'owner'}
              onClick={() => setOrgMemberToRemove(row)}
            >
              <Trash2 className='mr-1.5 size-3.5' aria-hidden='true' />
              {t('Remove')}
            </Button>
          </div>
        ),
      },
    ],
    [locale, props.canManageOrg, t]
  )

  const projectMemberColumns = React.useMemo<
    StaticDataTableColumn<MaaSProjectMember>[]
  >(
    () => [
      {
        id: 'user_id',
        header: t('User ID'),
        cell: (row) => (
          <span className='font-mono text-sm'>
            #{formatNumber(row.user_id, locale)}
          </span>
        ),
      },
      {
        id: 'role',
        header: t('Role'),
        cell: (row) => (
          <Badge variant='outline'>{getProjectRoleLabel(row.role, t)}</Badge>
        ),
      },
      {
        id: 'status',
        header: t('Status'),
        cell: (row) => (
          <StatusBadge
            label={getMemberStatusLabel(row.status, t)}
            variant={row.status === 'active' ? 'success' : 'danger'}
            copyable={false}
          />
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
              disabled={!props.canManageProject}
              onClick={() => {
                setEditingProjectMember(row)
                setEditProjectMemberRole(row.role)
                setEditProjectMemberStatus(row.status)
              }}
            >
              <Pencil className='mr-1.5 size-3.5' aria-hidden='true' />
              {t('Edit')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant='destructive'
              disabled={!props.canManageProject}
              onClick={() => setProjectMemberToRemove(row)}
            >
              <Trash2 className='mr-1.5 size-3.5' aria-hidden='true' />
              {t('Remove')}
            </Button>
          </div>
        ),
      },
    ],
    [locale, props.canManageProject, t]
  )

  const renderOrgMembersContent = () => {
    if (orgMembersQuery.isLoading) {
      return <LoadingState message={t('Loading organization members...')} />
    }
    if (orgMembersQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load organization members')}
          onRetry={() => void orgMembersQuery.refetch()}
        />
      )
    }
    return (
      <StaticDataTable
        columns={orgMemberColumns}
        data={orgMembersQuery.data?.items ?? []}
        getRowKey={(row) => String(row.user_id)}
        emptyContent={
          <EmptyState
            className='min-h-[120px]'
            title={t('No organization members found')}
          />
        }
      />
    )
  }

  const renderProjectMembersContent = () => {
    if (projectMembersQuery.isLoading) {
      return <LoadingState message={t('Loading project members...')} />
    }
    if (projectMembersQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load project members')}
          onRetry={() => void projectMembersQuery.refetch()}
        />
      )
    }
    return (
      <StaticDataTable
        columns={projectMemberColumns}
        data={projectMembersQuery.data?.items ?? []}
        getRowKey={(row) => String(row.user_id)}
        emptyContent={
          <EmptyState
            className='min-h-[120px]'
            title={t('No project members yet')}
            description={t(
              'Add organization members to grant project-level access.'
            )}
          />
        }
      />
    )
  }

  if (!props.organization) {
    return null
  }

  const parsedNewOrgUserId = parsePositiveUserId(newOrgMemberUserId)
  const parsedTransferUserId = parsePositiveUserId(transferTargetUserId)
  const parsedNewProjectUserId = parsePositiveUserId(newProjectMemberUserId)

  return (
    <>
      <TitledCard
        title={t('Organization Members')}
        description={t(
          'Manage organization membership roles, access status, and ownership.'
        )}
        icon={<Users className='size-5' aria-hidden='true' />}
        action={
          <div className='flex flex-wrap gap-2'>
            {props.canTransferOwnership && (
              <Button
                type='button'
                size='sm'
                variant='outline'
                onClick={() => setTransferDialogOpen(true)}
              >
                <ArrowRightLeft
                  className='mr-1.5 size-4'
                  aria-hidden='true'
                />
                {t('Transfer Ownership')}
              </Button>
            )}
            <Button
              type='button'
              size='sm'
              disabled={!props.canManageOrg}
              onClick={() => setAddOrgMemberOpen(true)}
            >
              <Plus className='mr-1.5 size-4' aria-hidden='true' />
              {t('Add Organization Member')}
            </Button>
          </div>
        }
      >
        {renderOrgMembersContent()}
      </TitledCard>

      {props.project && (
        <TitledCard
          title={t('Project Members')}
          description={t(
            'Manage project-level member roles and access for this project.'
          )}
          icon={<Users className='size-5' aria-hidden='true' />}
          action={
            <Button
              type='button'
              size='sm'
              disabled={!props.canManageProject}
              onClick={() => setAddProjectMemberOpen(true)}
            >
              <Plus className='mr-1.5 size-4' aria-hidden='true' />
              {t('Add Project Member')}
            </Button>
          }
        >
          {renderProjectMembersContent()}
        </TitledCard>
      )}

      {/* Add Organization Member Dialog (T06) */}
      <Dialog
        open={addOrgMemberOpen}
        onOpenChange={(open) => {
          setAddOrgMemberOpen(open)
          if (!open) {
            setNewOrgMemberUserId('')
            setNewOrgMemberRole('member')
          }
        }}
        title={t('Add Organization Member')}
        description={t('Grant a user access to this organization.')}
      >
        <form
          className='flex flex-col gap-4'
          onSubmit={(event) => {
            event.preventDefault()
            if (!activeOrgId || !parsedNewOrgUserId) return
            addOrgMemberMutation.mutate({
              organizationId: activeOrgId,
              user_id: parsedNewOrgUserId,
              role: newOrgMemberRole,
            })
          }}
        >
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-org-member-user-id'>{t('User ID')}</Label>
            <Input
              id='maas-org-member-user-id'
              inputMode='numeric'
              value={newOrgMemberUserId}
              onChange={(event) => setNewOrgMemberUserId(event.target.value)}
              placeholder={t('e.g. 42')}
              required
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-org-member-role'>{t('Role')}</Label>
            <NativeSelect
              id='maas-org-member-role'
              aria-label={t('Role')}
              className='w-full'
              value={newOrgMemberRole}
              onChange={(event) =>
                setNewOrgMemberRole(event.target.value as AssignableOrgRole)
              }
            >
              {ASSIGNABLE_ORG_ROLES.map((role) => (
                <NativeSelectOption key={role} value={role}>
                  {getOrgRoleLabel(role, t)}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>
          <div className='flex justify-end gap-2 pt-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => setAddOrgMemberOpen(false)}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              disabled={addOrgMemberMutation.isPending || !parsedNewOrgUserId}
            >
              {t('Add Member')}
            </Button>
          </div>
        </form>
      </Dialog>

      {/* Edit Organization Member Dialog (T07) */}
      <Dialog
        open={editingOrgMember !== null}
        onOpenChange={(open) => {
          if (!open) setEditingOrgMember(null)
        }}
        title={t('Edit Organization Member')}
        description={t('Update member role or status in this organization.')}
      >
        <form
          className='flex flex-col gap-4'
          onSubmit={(event) => {
            event.preventDefault()
            if (!activeOrgId || !editingOrgMember) return
            updateOrgMemberMutation.mutate({
              organizationId: activeOrgId,
              userId: editingOrgMember.user_id,
              role: editOrgMemberRole,
              status: editOrgMemberStatus,
              expected_version: editingOrgMember.version,
            })
          }}
        >
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-edit-org-member-role'>{t('Role')}</Label>
            <NativeSelect
              id='maas-edit-org-member-role'
              aria-label={t('Role')}
              className='w-full'
              value={editOrgMemberRole}
              onChange={(event) =>
                setEditOrgMemberRole(event.target.value as AssignableOrgRole)
              }
            >
              {ASSIGNABLE_ORG_ROLES.map((role) => (
                <NativeSelectOption key={role} value={role}>
                  {getOrgRoleLabel(role, t)}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-edit-org-member-status'>{t('Status')}</Label>
            <NativeSelect
              id='maas-edit-org-member-status'
              aria-label={t('Status')}
              className='w-full'
              value={editOrgMemberStatus}
              onChange={(event) =>
                setEditOrgMemberStatus(event.target.value as MemberStatus)
              }
            >
              <NativeSelectOption value='active'>
                {t('Active')}
              </NativeSelectOption>
              <NativeSelectOption value='revoked'>
                {t('Revoked')}
              </NativeSelectOption>
            </NativeSelect>
          </div>
          <div className='flex justify-end gap-2 pt-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => setEditingOrgMember(null)}
            >
              {t('Cancel')}
            </Button>
            <Button type='submit' disabled={updateOrgMemberMutation.isPending}>
              {t('Save Changes')}
            </Button>
          </div>
        </form>
      </Dialog>

      {/* Remove Organization Member ConfirmDialog (T08) */}
      <ConfirmDialog
        open={orgMemberToRemove !== null}
        onOpenChange={(open) => {
          if (!open) setOrgMemberToRemove(null)
        }}
        title={t('Remove Organization Member')}
        desc={t(
          'This user will immediately lose access to this organization and its projects.'
        )}
        confirmText={t('Confirm Remove')}
        destructive
        isLoading={removeOrgMemberMutation.isPending}
        handleConfirm={() => {
          if (activeOrgId && orgMemberToRemove) {
            removeOrgMemberMutation.mutate({
              organizationId: activeOrgId,
              userId: orgMemberToRemove.user_id,
            })
          }
        }}
      />

      {/* Transfer Organization Ownership Dialog (T09) */}
      <Dialog
        open={transferDialogOpen}
        onOpenChange={(open) => {
          setTransferDialogOpen(open)
          if (!open) setTransferTargetUserId('')
        }}
        title={t('Transfer Ownership')}
        description={t(
          'Transfer organization ownership to another active member. Security verification is required.'
        )}
      >
        <form
          className='flex flex-col gap-4'
          onSubmit={(event) => {
            event.preventDefault()
            if (
              !activeOrgId ||
              !props.organization ||
              !parsedTransferUserId
            ) {
              return
            }
            transferOwnershipMutation.mutate({
              organizationId: activeOrgId,
              target_user_id: parsedTransferUserId,
              expected_version: props.organization.version,
            })
          }}
        >
          <Alert variant='destructive'>
            <AlertTriangle className='size-4' aria-hidden='true' />
            <AlertTitle>{t('Ownership transfer warning')}</AlertTitle>
            <AlertDescription>
              {t(
                'You will no longer be the owner of this organization once ownership is transferred.'
              )}
            </AlertDescription>
          </Alert>

          {activeNonOwnerOrgMembers.length > 0 && (
            <div className='flex flex-col gap-1.5'>
              <Label htmlFor='maas-transfer-member-select'>
                {t('Select Active Member')}
              </Label>
              <NativeSelect
                id='maas-transfer-member-select'
                aria-label={t('Select Active Member')}
                className='w-full'
                value={
                  activeNonOwnerOrgMembers.some(
                    (m) => String(m.user_id) === transferTargetUserId
                  )
                    ? transferTargetUserId
                    : ''
                }
                onChange={(event) => {
                  if (event.target.value) {
                    setTransferTargetUserId(event.target.value)
                  }
                }}
              >
                <NativeSelectOption value=''>
                  {t('Choose a member or enter User ID')}
                </NativeSelectOption>
                {activeNonOwnerOrgMembers.map((member) => (
                  <NativeSelectOption
                    key={member.user_id}
                    value={String(member.user_id)}
                  >
                    #{formatNumber(member.user_id, locale)} (
                    {getOrgRoleLabel(member.role, t)})
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            </div>
          )}

          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-transfer-target-user-id'>
              {t('Target User ID')}
            </Label>
            <Input
              id='maas-transfer-target-user-id'
              inputMode='numeric'
              value={transferTargetUserId}
              onChange={(event) => setTransferTargetUserId(event.target.value)}
              placeholder={t('e.g. 42')}
              required
            />
          </div>

          <div className='flex justify-end gap-2 pt-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => setTransferDialogOpen(false)}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              variant='destructive'
              disabled={
                transferOwnershipMutation.isPending || !parsedTransferUserId
              }
            >
              {t('Confirm Transfer')}
            </Button>
          </div>
        </form>
      </Dialog>

      {/* Add Project Member Dialog (T15) */}
      <Dialog
        open={addProjectMemberOpen}
        onOpenChange={(open) => {
          setAddProjectMemberOpen(open)
          if (!open) {
            setNewProjectMemberUserId('')
            setNewProjectMemberRole('developer')
          }
        }}
        title={t('Add Project Member')}
        description={t('Grant a user access to this project.')}
      >
        <form
          className='flex flex-col gap-4'
          onSubmit={(event) => {
            event.preventDefault()
            if (!activeProjectId || !parsedNewProjectUserId) return
            addProjectMemberMutation.mutate({
              projectId: activeProjectId,
              user_id: parsedNewProjectUserId,
              role: newProjectMemberRole,
            })
          }}
        >
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-project-member-user-id'>{t('User ID')}</Label>
            <Input
              id='maas-project-member-user-id'
              inputMode='numeric'
              value={newProjectMemberUserId}
              onChange={(event) =>
                setNewProjectMemberUserId(event.target.value)
              }
              placeholder={t('e.g. 42')}
              required
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-project-member-role'>{t('Role')}</Label>
            <NativeSelect
              id='maas-project-member-role'
              aria-label={t('Role')}
              className='w-full'
              value={newProjectMemberRole}
              onChange={(event) =>
                setNewProjectMemberRole(event.target.value as ProjectRole)
              }
            >
              {PROJECT_ROLES.map((role) => (
                <NativeSelectOption key={role} value={role}>
                  {getProjectRoleLabel(role, t)}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>
          <div className='flex justify-end gap-2 pt-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => setAddProjectMemberOpen(false)}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              disabled={
                addProjectMemberMutation.isPending || !parsedNewProjectUserId
              }
            >
              {t('Add Member')}
            </Button>
          </div>
        </form>
      </Dialog>

      {/* Edit Project Member Dialog (T16) */}
      <Dialog
        open={editingProjectMember !== null}
        onOpenChange={(open) => {
          if (!open) setEditingProjectMember(null)
        }}
        title={t('Edit Project Member')}
        description={t('Update member role or status in this project.')}
      >
        <form
          className='flex flex-col gap-4'
          onSubmit={(event) => {
            event.preventDefault()
            if (!activeProjectId || !editingProjectMember) return
            updateProjectMemberMutation.mutate({
              projectId: activeProjectId,
              userId: editingProjectMember.user_id,
              role: editProjectMemberRole,
              status: editProjectMemberStatus,
              expected_version: editingProjectMember.version,
            })
          }}
        >
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-edit-project-member-role'>{t('Role')}</Label>
            <NativeSelect
              id='maas-edit-project-member-role'
              aria-label={t('Role')}
              className='w-full'
              value={editProjectMemberRole}
              onChange={(event) =>
                setEditProjectMemberRole(event.target.value as ProjectRole)
              }
            >
              {PROJECT_ROLES.map((role) => (
                <NativeSelectOption key={role} value={role}>
                  {getProjectRoleLabel(role, t)}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-edit-project-member-status'>
              {t('Status')}
            </Label>
            <NativeSelect
              id='maas-edit-project-member-status'
              aria-label={t('Status')}
              className='w-full'
              value={editProjectMemberStatus}
              onChange={(event) =>
                setEditProjectMemberStatus(event.target.value as MemberStatus)
              }
            >
              <NativeSelectOption value='active'>
                {t('Active')}
              </NativeSelectOption>
              <NativeSelectOption value='revoked'>
                {t('Revoked')}
              </NativeSelectOption>
            </NativeSelect>
          </div>
          <div className='flex justify-end gap-2 pt-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => setEditingProjectMember(null)}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              disabled={updateProjectMemberMutation.isPending}
            >
              {t('Save Changes')}
            </Button>
          </div>
        </form>
      </Dialog>

      {/* Remove Project Member ConfirmDialog (T17) */}
      <ConfirmDialog
        open={projectMemberToRemove !== null}
        onOpenChange={(open) => {
          if (!open) setProjectMemberToRemove(null)
        }}
        title={t('Remove Project Member')}
        desc={t('This user will immediately lose access to this project.')}
        confirmText={t('Confirm Remove')}
        destructive
        isLoading={removeProjectMemberMutation.isPending}
        handleConfirm={() => {
          if (activeProjectId && projectMemberToRemove) {
            removeProjectMemberMutation.mutate({
              projectId: activeProjectId,
              userId: projectMemberToRemove.user_id,
            })
          }
        }}
      />

      <SecureVerificationDialog {...verification.dialogProps} />
    </>
  )
}
