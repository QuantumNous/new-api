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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import * as React from 'react'

import {
  getOrganization,
  getProject,
  listOrganizationProjects,
  listOrganizations,
} from './api'
import { maasQueryKeys } from './query-keys'
import type {
  MaaSOrganization,
  MaaSOrganizationDetail,
  MaaSProject,
  MaaSProjectDetail,
} from './types'

export interface MaaSTenantContextValue {
  organizations: MaaSOrganization[]
  projects: MaaSProject[]
  organizationId: string | null
  projectId: string | null
  /** Server-confirmed organization matching the current selection. */
  organization: MaaSOrganization | null
  /** Server-confirmed nested organization detail including role and permissions. */
  organizationDetail: MaaSOrganizationDetail | null
  /** Server-confirmed project matching the current selection. */
  project: MaaSProject | null
  /** Server-confirmed nested project detail including roles and permissions. */
  projectDetail: MaaSProjectDetail | null
  selectOrganization: (organizationId: string | null) => void
  selectProject: (projectId: string | null) => void
  isLoadingOrganizations: boolean
  isLoadingProjects: boolean
  isLoadingContext: boolean
  error: unknown
  refetch: () => void
}

const MaaSTenantContext = React.createContext<MaaSTenantContextValue | null>(
  null
)

export interface MaaSTenantProviderProps {
  initialOrganizationId?: string | null
  initialProjectId?: string | null
  children: React.ReactNode
}

export function MaaSTenantProvider(props: MaaSTenantProviderProps) {
  const queryClient = useQueryClient()
  const [organizationId, setOrganizationId] = React.useState<string | null>(
    props.initialOrganizationId ?? null
  )
  const [projectId, setProjectId] = React.useState<string | null>(
    props.initialProjectId ?? null
  )

  const organizationsQuery = useQuery({
    queryKey: maasQueryKeys.organizations(),
    queryFn: ({ signal }) => listOrganizations(undefined, signal),
    staleTime: 30_000,
  })

  const organizations = React.useMemo(
    () => organizationsQuery.data?.items ?? [],
    [organizationsQuery.data?.items]
  )

  // Auto-select first organization when none is explicitly selected.
  React.useEffect(() => {
    if (organizationId !== null) return
    if (organizations.length > 0) {
      setOrganizationId(organizations[0].public_id)
    }
  }, [organizationId, organizations])

  const organizationDetailQuery = useQuery({
    queryKey: maasQueryKeys.organization(organizationId ?? ''),
    queryFn: ({ signal }) => getOrganization(organizationId as string, signal),
    enabled: Boolean(organizationId),
    staleTime: 30_000,
  })

  const projectsQuery = useQuery({
    queryKey: maasQueryKeys.organizationProjects(organizationId ?? ''),
    queryFn: ({ signal }) =>
      listOrganizationProjects(organizationId as string, undefined, signal),
    enabled: Boolean(organizationId),
    staleTime: 30_000,
  })

  const projects = React.useMemo(
    () => projectsQuery.data?.items ?? [],
    [projectsQuery.data?.items]
  )

  // Auto-select first project in the active organization when none is selected.
  React.useEffect(() => {
    if (!organizationId || projectId !== null) return
    if (projects.length > 0) {
      setProjectId(projects[0].public_id)
    }
  }, [organizationId, projectId, projects])

  const projectDetailQuery = useQuery({
    queryKey: maasQueryKeys.project(organizationId, projectId ?? ''),
    queryFn: ({ signal }) => getProject(projectId as string, signal),
    enabled: Boolean(projectId),
    staleTime: 30_000,
  })

  const selectOrganization = React.useCallback(
    (nextOrgId: string | null) => {
      if (nextOrgId === organizationId) return
      const prevOrgId = organizationId
      const prevProjectId = projectId
      if (prevOrgId) {
        void queryClient.cancelQueries({
          queryKey: ['maas', 'org', prevOrgId],
        })
      }
      if (prevProjectId) {
        void queryClient.cancelQueries({
          queryKey: maasQueryKeys.projectScope(prevOrgId, prevProjectId),
        })
      }
      void queryClient.cancelQueries({
        queryKey: ['maas', 'catalog'],
      })
      setOrganizationId(nextOrgId)
      setProjectId(null)
    },
    [organizationId, projectId, queryClient]
  )

  const selectProject = React.useCallback(
    (nextProjectId: string | null) => {
      if (nextProjectId === projectId) return
      const prevProjectId = projectId
      if (prevProjectId) {
        void queryClient.cancelQueries({
          queryKey: maasQueryKeys.projectScope(organizationId, prevProjectId),
        })
      }
      void queryClient.cancelQueries({
        queryKey: ['maas', 'catalog'],
      })
      setProjectId(nextProjectId)
    },
    [organizationId, projectId, queryClient]
  )

  const confirmedOrganizationDetail = React.useMemo(() => {
    if (!organizationId) return null
    const detail = organizationDetailQuery.data
    if (detail && detail.organization.public_id === organizationId) {
      return detail
    }
    return null
  }, [organizationId, organizationDetailQuery.data])

  const confirmedOrganization = React.useMemo(() => {
    if (!confirmedOrganizationDetail) return null
    return {
      ...confirmedOrganizationDetail.organization,
      role: confirmedOrganizationDetail.role,
      permissions: confirmedOrganizationDetail.permissions,
    }
  }, [confirmedOrganizationDetail])

  const confirmedProjectDetail = React.useMemo(() => {
    if (!projectId) return null
    const detail = projectDetailQuery.data
    if (detail && detail.project.public_id === projectId) {
      return detail
    }
    return null
  }, [projectId, projectDetailQuery.data])

  const confirmedProject = React.useMemo(() => {
    if (!confirmedProjectDetail) return null
    return {
      ...confirmedProjectDetail.project,
      role: confirmedProjectDetail.project_role,
      permissions: confirmedProjectDetail.permissions,
    }
  }, [confirmedProjectDetail])

  const refetch = React.useCallback(() => {
    void organizationsQuery.refetch()
    if (organizationId) {
      void organizationDetailQuery.refetch()
      void projectsQuery.refetch()
    }
    if (projectId) {
      void projectDetailQuery.refetch()
    }
  }, [
    organizationId,
    projectId,
    organizationsQuery,
    organizationDetailQuery,
    projectsQuery,
    projectDetailQuery,
  ])

  const value = React.useMemo<MaaSTenantContextValue>(
    () => ({
      organizations,
      projects,
      organizationId,
      projectId,
      organization: confirmedOrganization,
      organizationDetail: confirmedOrganizationDetail,
      project: confirmedProject,
      projectDetail: confirmedProjectDetail,
      selectOrganization,
      selectProject,
      isLoadingOrganizations: organizationsQuery.isLoading,
      isLoadingProjects: projectsQuery.isLoading,
      isLoadingContext:
        organizationsQuery.isLoading ||
        organizationDetailQuery.isLoading ||
        projectDetailQuery.isLoading,
      error:
        organizationsQuery.error ??
        organizationDetailQuery.error ??
        projectsQuery.error ??
        projectDetailQuery.error ??
        null,
      refetch,
    }),
    [
      organizations,
      projects,
      organizationId,
      projectId,
      confirmedOrganization,
      confirmedOrganizationDetail,
      confirmedProject,
      confirmedProjectDetail,
      selectOrganization,
      selectProject,
      organizationsQuery.isLoading,
      organizationsQuery.error,
      organizationDetailQuery.isLoading,
      organizationDetailQuery.error,
      projectsQuery.isLoading,
      projectsQuery.error,
      projectDetailQuery.isLoading,
      projectDetailQuery.error,
      refetch,
    ]
  )

  return (
    <MaaSTenantContext.Provider value={value}>
      {props.children}
    </MaaSTenantContext.Provider>
  )
}

// eslint-disable-next-line react-refresh/only-export-components
export function useMaaSTenant(): MaaSTenantContextValue {
  const ctx = React.useContext(MaaSTenantContext)
  if (!ctx) {
    throw new Error('useMaaSTenant must be used within MaaSTenantProvider')
  }
  return ctx
}
