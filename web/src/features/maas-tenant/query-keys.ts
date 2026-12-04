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

export interface MaaSTenantScopeKey {
  organizationId: string | null
  projectId: string | null
}

/**
 * Context-scoped TanStack Query keys for all MaaS tenant and catalog resources.
 * Every tenant-scoped key embeds `organizationId` and/or `projectId` so cache
 * entries are strictly isolated across organization and project switches.
 */
export const maasQueryKeys = {
  all: ['maas'] as const,

  organizations: (params?: Record<string, unknown>) =>
    ['maas', 'organizations', params ?? {}] as const,

  organization: (organizationId: string) =>
    ['maas', 'org', organizationId, 'detail'] as const,

  organizationMembers: (
    organizationId: string,
    params?: Record<string, unknown>
  ) => ['maas', 'org', organizationId, 'members', params ?? {}] as const,

  organizationProjects: (
    organizationId: string,
    params?: Record<string, unknown>
  ) => ['maas', 'org', organizationId, 'projects', params ?? {}] as const,

  projectScope: (organizationId: string | null, projectId: string) =>
    ['maas', 'org', organizationId ?? 'unknown', 'project', projectId] as const,

  project: (organizationId: string | null, projectId: string) =>
    [
      'maas',
      'org',
      organizationId ?? 'unknown',
      'project',
      projectId,
      'detail',
    ] as const,

  projectMembers: (
    organizationId: string | null,
    projectId: string,
    params?: Record<string, unknown>
  ) =>
    [
      'maas',
      'org',
      organizationId ?? 'unknown',
      'project',
      projectId,
      'members',
      params ?? {},
    ] as const,

  projectKeys: (
    organizationId: string | null,
    projectId: string,
    params?: Record<string, unknown>
  ) =>
    [
      'maas',
      'org',
      organizationId ?? 'unknown',
      'project',
      projectId,
      'keys',
      params ?? {},
    ] as const,

  projectKey: (
    organizationId: string | null,
    projectId: string,
    keyId: string
  ) =>
    [
      'maas',
      'org',
      organizationId ?? 'unknown',
      'project',
      projectId,
      'keys',
      keyId,
    ] as const,

  projectModelPolicies: (
    organizationId: string | null,
    projectId: string,
    params?: Record<string, unknown>
  ) =>
    [
      'maas',
      'org',
      organizationId ?? 'unknown',
      'project',
      projectId,
      'model-policies',
      params ?? {},
    ] as const,

  projectModelAccess: (
    organizationId: string | null,
    projectId: string,
    modelId: string
  ) =>
    [
      'maas',
      'org',
      organizationId ?? 'unknown',
      'project',
      projectId,
      'model-access',
      modelId,
    ] as const,

  catalogProducts: (
    scope: MaaSTenantScopeKey,
    params?: Record<string, unknown>
  ) =>
    [
      'maas',
      'catalog',
      scope.organizationId ?? 'public',
      scope.projectId ?? 'public',
      'products',
      params ?? {},
    ] as const,

  catalogModels: (
    scope: MaaSTenantScopeKey,
    params?: Record<string, unknown>
  ) =>
    [
      'maas',
      'catalog',
      scope.organizationId ?? 'public',
      scope.projectId ?? 'public',
      'models',
      params ?? {},
    ] as const,

  catalogModelDetail: (scope: MaaSTenantScopeKey, modelId: string) =>
    [
      'maas',
      'catalog',
      scope.organizationId ?? 'public',
      scope.projectId ?? 'public',
      'model',
      modelId,
    ] as const,

  catalogModelCapabilities: (scope: MaaSTenantScopeKey, modelId: string) =>
    [
      'maas',
      'catalog',
      scope.organizationId ?? 'public',
      scope.projectId ?? 'public',
      'model',
      modelId,
      'capabilities',
    ] as const,

  adminProducts: (params?: Record<string, unknown>) =>
    ['maas', 'admin', 'products', params ?? {}] as const,

  adminCatalogModels: (params?: Record<string, unknown>) =>
    ['maas', 'admin', 'catalog-models', params ?? {}] as const,

  adminModelRevisions: (modelId: string, params?: Record<string, unknown>) =>
    ['maas', 'admin', 'catalog-models', modelId, 'revisions', params ?? {}] as const,

  adminRevisionDetail: (revisionId: string) =>
    ['maas', 'admin', 'revisions', revisionId] as const,

  adminRevisionBindings: (revisionId: string) =>
    ['maas', 'admin', 'revisions', revisionId, 'bindings'] as const,

  adminBindingVerifications: (bindingId: string) =>
    ['maas', 'admin', 'bindings', bindingId, 'verifications'] as const,

  adminRevisionReadiness: (revisionId: string) =>
    ['maas', 'admin', 'revisions', revisionId, 'readiness'] as const,
} as const
