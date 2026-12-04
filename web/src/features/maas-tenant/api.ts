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
import { api } from '@/lib/api'
import { authRequestOptions, authResult } from '@/lib/secure-verification'
import { requireServerSuccess } from '@/lib/server-error-message'

import type {
  CreateProjectKeyPayload,
  CreateProjectKeyResult,
  MaaSApiEnvelope,
  MaaSOrganization,
  MaaSOrganizationDetail,
  MaaSOrganizationMember,
  MaaSPageParams,
  MaaSPageResult,
  MaaSProject,
  MaaSProjectDetail,
  MaaSProjectKey,
  MaaSProjectMember,
  MaaSProjectModelAccess,
  MaaSProjectModelPolicy,
  MemberStatus,
  OrgRole,
  ProjectRole,
  TenantStatus,
  UpdateProjectKeyPayload,
  UpsertProjectModelPolicyPayload,
} from './types'

const MAAS_CONTROL_BASE = '/api/maas/v1'

function unwrapEnvelope<T>(payload: MaaSApiEnvelope<T>): T {
  const checked = requireServerSuccess(payload)
  return checked.data as T
}

// ============================================================================
// T01-T09: Organizations & Members
// ============================================================================

/** T01: GET /api/maas/v1/organizations */
export async function listOrganizations(
  params?: MaaSPageParams,
  signal?: AbortSignal
): Promise<MaaSPageResult<MaaSOrganization>> {
  const res = await api.get<MaaSApiEnvelope<MaaSPageResult<MaaSOrganization>>>(
    `${MAAS_CONTROL_BASE}/organizations`,
    { params, signal }
  )
  return unwrapEnvelope(res.data)
}

/** T02: POST /api/maas/v1/organizations */
export async function createOrganization(
  payload: { name: string },
  signal?: AbortSignal
): Promise<MaaSOrganization> {
  const res = await api.post<MaaSApiEnvelope<MaaSOrganization>>(
    `${MAAS_CONTROL_BASE}/organizations`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

/** T03: GET /api/maas/v1/organizations/:org */
export async function getOrganization(
  organizationId: string,
  signal?: AbortSignal
): Promise<MaaSOrganizationDetail> {
  const res = await api.get<MaaSApiEnvelope<MaaSOrganizationDetail>>(
    `${MAAS_CONTROL_BASE}/organizations/${encodeURIComponent(organizationId)}`,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

/** T04: PATCH /api/maas/v1/organizations/:org */
export async function updateOrganization(
  organizationId: string,
  payload: {
    name?: string
    status?: TenantStatus
    expected_version: number
  },
  signal?: AbortSignal
): Promise<MaaSOrganization> {
  const res = await api.patch<MaaSApiEnvelope<MaaSOrganization>>(
    `${MAAS_CONTROL_BASE}/organizations/${encodeURIComponent(organizationId)}`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

/** T05: GET /api/maas/v1/organizations/:org/members */
export async function listOrganizationMembers(
  organizationId: string,
  params?: MaaSPageParams,
  signal?: AbortSignal
): Promise<MaaSPageResult<MaaSOrganizationMember>> {
  const res = await api.get<
    MaaSApiEnvelope<MaaSPageResult<MaaSOrganizationMember>>
  >(
    `${MAAS_CONTROL_BASE}/organizations/${encodeURIComponent(organizationId)}/members`,
    { params, signal }
  )
  return unwrapEnvelope(res.data)
}

/** T06: POST /api/maas/v1/organizations/:org/members */
export async function addOrganizationMember(
  organizationId: string,
  payload: { user_id: number; role: Exclude<OrgRole, 'owner'> },
  signal?: AbortSignal
): Promise<MaaSOrganizationMember> {
  const res = await api.post<MaaSApiEnvelope<MaaSOrganizationMember>>(
    `${MAAS_CONTROL_BASE}/organizations/${encodeURIComponent(organizationId)}/members`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

/** T07: PATCH /api/maas/v1/organizations/:org/members/:user */
export async function updateOrganizationMember(
  organizationId: string,
  userId: number,
  payload: {
    role?: Exclude<OrgRole, 'owner'>
    status?: MemberStatus
    expected_version: number
  },
  signal?: AbortSignal
): Promise<MaaSOrganizationMember> {
  const res = await api.patch<MaaSApiEnvelope<MaaSOrganizationMember>>(
    `${MAAS_CONTROL_BASE}/organizations/${encodeURIComponent(organizationId)}/members/${userId}`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

/** T08: DELETE /api/maas/v1/organizations/:org/members/:user */
export async function removeOrganizationMember(
  organizationId: string,
  userId: number,
  signal?: AbortSignal
): Promise<void> {
  const res = await api.delete<MaaSApiEnvelope<unknown>>(
    `${MAAS_CONTROL_BASE}/organizations/${encodeURIComponent(organizationId)}/members/${userId}`,
    { signal }
  )
  requireServerSuccess(res.data)
}

/** T09: POST /api/maas/v1/organizations/:org/transfer-ownership (requires security proof) */
export function transferOrganizationOwnership(
  organizationId: string,
  payload: { target_user_id: number; expected_version: number },
  proofToken: string,
  signal?: AbortSignal
): Promise<MaaSOrganization> {
  return authResult(
    api.post<MaaSApiEnvelope<MaaSOrganization>>(
      `${MAAS_CONTROL_BASE}/organizations/${encodeURIComponent(organizationId)}/transfer-ownership`,
      payload,
      {
        ...authRequestOptions,
        headers: { 'X-Security-Proof': proofToken },
        singleUseAuthorization: true,
        signal,
      }
    )
  )
}

// ============================================================================
// T10-T17: Projects & Project Members
// ============================================================================

/** T10: GET /api/maas/v1/organizations/:org/projects */
export async function listOrganizationProjects(
  organizationId: string,
  params?: MaaSPageParams,
  signal?: AbortSignal
): Promise<MaaSPageResult<MaaSProject>> {
  const res = await api.get<MaaSApiEnvelope<MaaSPageResult<MaaSProject>>>(
    `${MAAS_CONTROL_BASE}/organizations/${encodeURIComponent(organizationId)}/projects`,
    { params, signal }
  )
  return unwrapEnvelope(res.data)
}

/** T11: POST /api/maas/v1/organizations/:org/projects */
export async function createProject(
  organizationId: string,
  payload: { name: string },
  signal?: AbortSignal
): Promise<MaaSProject> {
  const res = await api.post<MaaSApiEnvelope<MaaSProject>>(
    `${MAAS_CONTROL_BASE}/organizations/${encodeURIComponent(organizationId)}/projects`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

/** T12: GET /api/maas/v1/projects/:project */
export async function getProject(
  projectId: string,
  signal?: AbortSignal
): Promise<MaaSProjectDetail> {
  const res = await api.get<MaaSApiEnvelope<MaaSProjectDetail>>(
    `${MAAS_CONTROL_BASE}/projects/${encodeURIComponent(projectId)}`,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

/** T13: PATCH /api/maas/v1/projects/:project */
export async function updateProject(
  projectId: string,
  payload: {
    name?: string
    status?: TenantStatus
    budget_config?: string
    expected_version: number
  },
  signal?: AbortSignal
): Promise<MaaSProject> {
  const res = await api.patch<MaaSApiEnvelope<MaaSProject>>(
    `${MAAS_CONTROL_BASE}/projects/${encodeURIComponent(projectId)}`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

/** T14: GET /api/maas/v1/projects/:project/members */
export async function listProjectMembers(
  projectId: string,
  params?: MaaSPageParams,
  signal?: AbortSignal
): Promise<MaaSPageResult<MaaSProjectMember>> {
  const res = await api.get<
    MaaSApiEnvelope<MaaSPageResult<MaaSProjectMember>>
  >(
    `${MAAS_CONTROL_BASE}/projects/${encodeURIComponent(projectId)}/members`,
    { params, signal }
  )
  return unwrapEnvelope(res.data)
}

/** T15: POST /api/maas/v1/projects/:project/members */
export async function addProjectMember(
  projectId: string,
  payload: { user_id: number; role: ProjectRole },
  signal?: AbortSignal
): Promise<MaaSProjectMember> {
  const res = await api.post<MaaSApiEnvelope<MaaSProjectMember>>(
    `${MAAS_CONTROL_BASE}/projects/${encodeURIComponent(projectId)}/members`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

/** T16: PATCH /api/maas/v1/projects/:project/members/:user */
export async function updateProjectMember(
  projectId: string,
  userId: number,
  payload: {
    role?: ProjectRole
    status?: MemberStatus
    expected_version: number
  },
  signal?: AbortSignal
): Promise<MaaSProjectMember> {
  const res = await api.patch<MaaSApiEnvelope<MaaSProjectMember>>(
    `${MAAS_CONTROL_BASE}/projects/${encodeURIComponent(projectId)}/members/${userId}`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

/** T17: DELETE /api/maas/v1/projects/:project/members/:user */
export async function removeProjectMember(
  projectId: string,
  userId: number,
  signal?: AbortSignal
): Promise<void> {
  const res = await api.delete<MaaSApiEnvelope<unknown>>(
    `${MAAS_CONTROL_BASE}/projects/${encodeURIComponent(projectId)}/members/${userId}`,
    { signal }
  )
  requireServerSuccess(res.data)
}

// ============================================================================
// K01-K05: Project Keys
// ============================================================================

/** K01: GET /api/maas/v1/projects/:project/keys */
export async function listProjectKeys(
  projectId: string,
  params?: MaaSPageParams,
  signal?: AbortSignal
): Promise<MaaSPageResult<MaaSProjectKey>> {
  const res = await api.get<MaaSApiEnvelope<MaaSPageResult<MaaSProjectKey>>>(
    `${MAAS_CONTROL_BASE}/projects/${encodeURIComponent(projectId)}/keys`,
    { params, signal }
  )
  return unwrapEnvelope(res.data)
}

/** K02: POST /api/maas/v1/projects/:project/keys (requires security proof; plaintext returned once) */
export function createProjectKey(
  projectId: string,
  payload: CreateProjectKeyPayload,
  proofToken: string,
  signal?: AbortSignal
): Promise<CreateProjectKeyResult> {
  return authResult(
    api.post<MaaSApiEnvelope<CreateProjectKeyResult>>(
      `${MAAS_CONTROL_BASE}/projects/${encodeURIComponent(projectId)}/keys`,
      payload,
      {
        ...authRequestOptions,
        headers: { 'X-Security-Proof': proofToken },
        singleUseAuthorization: true,
        signal,
      }
    )
  )
}

/** K03: GET /api/maas/v1/projects/:project/keys/:key */
export async function getProjectKey(
  projectId: string,
  keyId: string,
  signal?: AbortSignal
): Promise<MaaSProjectKey> {
  const res = await api.get<MaaSApiEnvelope<MaaSProjectKey>>(
    `${MAAS_CONTROL_BASE}/projects/${encodeURIComponent(projectId)}/keys/${encodeURIComponent(keyId)}`,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

/** K04: PATCH /api/maas/v1/projects/:project/keys/:key (standard session + RBAC + CSRF, no MFA) */
export async function updateProjectKey(
  projectId: string,
  keyId: string,
  payload: UpdateProjectKeyPayload,
  signal?: AbortSignal
): Promise<MaaSProjectKey> {
  const res = await api.patch<MaaSApiEnvelope<MaaSProjectKey>>(
    `${MAAS_CONTROL_BASE}/projects/${encodeURIComponent(projectId)}/keys/${encodeURIComponent(keyId)}`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

/** K05: DELETE /api/maas/v1/projects/:project/keys/:key (emergency revoke without MFA barrier) */
export async function revokeProjectKey(
  projectId: string,
  keyId: string,
  payload: { expected_version: number },
  signal?: AbortSignal
): Promise<MaaSProjectKey> {
  const res = await api.delete<MaaSApiEnvelope<MaaSProjectKey>>(
    `${MAAS_CONTROL_BASE}/projects/${encodeURIComponent(projectId)}/keys/${encodeURIComponent(keyId)}`,
    { data: payload, signal }
  )
  return unwrapEnvelope(res.data)
}

// ============================================================================
// M01-M03: Project Model Policies & Effective Access
// ============================================================================

/** M01: GET /api/maas/v1/projects/:project/model-policies */
export async function listProjectModelPolicies(
  projectId: string,
  params?: MaaSPageParams,
  signal?: AbortSignal
): Promise<MaaSPageResult<MaaSProjectModelPolicy>> {
  const res = await api.get<
    MaaSApiEnvelope<MaaSPageResult<MaaSProjectModelPolicy>>
  >(
    `${MAAS_CONTROL_BASE}/projects/${encodeURIComponent(projectId)}/model-policies`,
    { params, signal }
  )
  return unwrapEnvelope(res.data)
}

/** M02: PUT /api/maas/v1/projects/:project/model-policies/:model (standard session + RBAC + CSRF, no MFA) */
export async function upsertProjectModelPolicy(
  projectId: string,
  modelId: string,
  payload: UpsertProjectModelPolicyPayload,
  signal?: AbortSignal
): Promise<MaaSProjectModelPolicy> {
  const res = await api.put<MaaSApiEnvelope<MaaSProjectModelPolicy>>(
    `${MAAS_CONTROL_BASE}/projects/${encodeURIComponent(projectId)}/model-policies/${encodeURIComponent(modelId)}`,
    payload,
    { signal }
  )
  return unwrapEnvelope(res.data)
}

/** M03: GET /api/maas/v1/projects/:project/model-access/:model */
export async function getProjectModelAccess(
  projectId: string,
  modelId: string,
  signal?: AbortSignal
): Promise<MaaSProjectModelAccess> {
  const res = await api.get<MaaSApiEnvelope<MaaSProjectModelAccess>>(
    `${MAAS_CONTROL_BASE}/projects/${encodeURIComponent(projectId)}/model-access/${encodeURIComponent(modelId)}`,
    { signal }
  )
  return unwrapEnvelope(res.data)
}
