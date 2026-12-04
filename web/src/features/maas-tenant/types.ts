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

export type MaaSModality = 'text' | 'image' | 'video' | 'audio'

export type MaaSOperation =
  | 'chat'
  | 'responses'
  | 'image.generate'
  | 'image.edit'
  | 'video.generate'
  | 'audio.synthesize'
  | 'audio.transcribe'

export interface OperationScenario {
  operation: MaaSOperation
  scenario: string
}

export type OrgRole = 'owner' | 'admin' | 'billing' | 'member'
export type ProjectRole = 'admin' | 'developer' | 'viewer'
export type TenantStatus = 'active' | 'suspended' | 'disabled'
export type MemberStatus = 'active' | 'revoked'
export type ProjectKeyStatus = 'active' | 'revoked'
export type PolicyStatus = 'active' | 'disabled'

export interface MaaSApiEnvelope<T> {
  success: boolean
  message?: string
  code?: string
  request_id?: string
  data?: T
}

export interface MaaSPageParams {
  page?: number
  size?: number
}

export interface MaaSPageResult<T> {
  items: T[]
  total: number
  page: number
  size: number
}

export interface MaaSOrganizationPermissions {
  can_view: boolean
  can_manage: boolean
  can_transfer_ownership: boolean
}

export interface MaaSOrganization {
  id: number
  public_id: string
  name: string
  owner_user_id: number
  status: TenantStatus
  version: number
  created_at: number
  updated_at: number
  role?: OrgRole
  permissions?: MaaSOrganizationPermissions
}

export interface MaaSOrganizationDetail {
  organization: MaaSOrganization
  role: OrgRole
  permissions: MaaSOrganizationPermissions
}

export interface MaaSOrganizationMember {
  id: number
  organization_id: number
  user_id: number
  role: OrgRole
  status: MemberStatus
  version: number
  created_at: number
  updated_at: number
}

export interface MaaSProjectPermissions {
  can_view: boolean
  can_manage: boolean
  can_manage_keys: boolean
  can_invoke: boolean
}

export interface MaaSProject {
  id: number
  public_id: string
  organization_id: number
  organization_public_id?: string
  name: string
  status: TenantStatus
  budget_config?: string
  policy_version: number
  version: number
  created_at: number
  updated_at: number
  role?: ProjectRole | ''
  permissions?: MaaSProjectPermissions
}

export interface MaaSProjectDetail {
  organization: MaaSOrganization
  project: MaaSProject
  org_role: OrgRole
  project_role: ProjectRole | ''
  permissions: MaaSProjectPermissions
}

export interface MaaSProjectMember {
  id: number
  organization_id: number
  project_id: number
  user_id: number
  role: ProjectRole
  status: MemberStatus
  version: number
  created_at: number
  updated_at: number
}

export interface KeyModelScope {
  model_id: string
  operation_scenarios: OperationScenario[]
}

/**
 * Isolated project service key metadata.
 * `expires_at === 0` explicitly denotes a never-expiring key.
 */
export interface MaaSProjectKey {
  public_id: string
  organization_id: number
  project_id: number
  name: string
  key_prefix: string
  scopes: KeyModelScope[]
  status: ProjectKeyStatus
  expires_at: number
  version: number
  created_by: number
  created_at: number
  updated_at: number
}

export interface CreateProjectKeyPayload {
  name: string
  /** Unix timestamp in seconds; omit for 90-day default, or pass 0 for never-expiring. */
  expires_at?: number
  scopes: KeyModelScope[]
}

export interface CreateProjectKeyResult {
  key: MaaSProjectKey
  /** Plaintext credential returned once at creation time only. */
  raw_key: string
}

export interface UpdateProjectKeyPayload {
  name?: string
  expires_at?: number
  scopes?: KeyModelScope[]
  expected_version: number
}

/**
 * Project model policy bound to `(project_id, model_id)` without `revision_id`
 * or `preview_generation`; effective scenarios are computed dynamically on read.
 */
export interface MaaSProjectModelPolicy {
  id?: number
  organization_id?: number
  project_id?: number
  catalog_model_id?: number
  model_id: string
  public_model_id?: string
  operation_scenarios: OperationScenario[]
  limits?: Record<string, unknown> | string
  status: PolicyStatus
  version: number
  created_at: number
  updated_at: number
}

export interface UpsertProjectModelPolicyPayload {
  operation_scenarios: OperationScenario[]
  limits?: Record<string, unknown> | string
  status?: PolicyStatus
  expected_version: number
}

export interface MaaSProjectModelAccess {
  model_id: string
  revision_id: string
  public_model_id: string
  catalog_visible: boolean
  project_allowed: boolean
  operation_scenarios: OperationScenario[]
  callable: boolean
  not_ready_reasons: string[]
}

export const DEFAULT_PROJECT_KEY_TTL_DAYS = 90
export const DEFAULT_PROJECT_KEY_TTL_SECONDS =
  DEFAULT_PROJECT_KEY_TTL_DAYS * 24 * 60 * 60
