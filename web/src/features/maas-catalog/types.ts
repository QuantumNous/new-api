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
import type {
  MaaSModality,
  MaaSOperation,
  MaaSPageParams,
  OperationScenario,
} from '@/features/maas-tenant/types'

export type CatalogVisibility = 'public' | 'private' | 'unlisted'
export type CatalogStatus = 'active' | 'disabled' | 'archived'

export interface CatalogScopeParams {
  organization_id?: string
  project_id?: string
}

export interface CatalogProductSummary {
  product_id: string
  product_key: string
  name: string
  developer_key: string
  description?: string
  recommended_model_id?: string
  status: CatalogStatus
}

export interface CatalogModelSummary {
  model_id: string
  public_model_id: string
  product_id: string
  developer_key?: string
  visibility: CatalogVisibility
  status: CatalogStatus
  operations?: MaaSOperation[]
  modalities?: MaaSModality[]
}

export interface CatalogModelDetail {
  model_id: string
  public_model_id: string
  product_id: string
  product_key: string
  developer_key: string
  visibility: CatalogVisibility
  status: CatalogStatus
  catalog_visible: boolean
  project_allowed?: boolean
  preview_revision_id?: string
  active_revision_id?: string
}

export interface CatalogModelsQueryParams
  extends MaaSPageParams, CatalogScopeParams {
  operation?: MaaSOperation | ''
  modality?: MaaSModality | ''
  developer?: string
}

export interface CatalogModelCapabilities {
  model_id: string
  revision_id: string
  public_model_id: string
  catalog_visible: boolean
  project_allowed: boolean
  operation_scenarios: OperationScenario[]
  callable: boolean
  not_ready_reasons: string[]
  capability_schema?: Record<string, unknown>
}
