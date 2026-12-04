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
  MaaSApiEnvelope,
  MaaSPageParams,
  MaaSPageResult,
} from '@/features/maas-tenant/types'
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import type {
  CatalogModelCapabilities,
  CatalogModelDetail,
  CatalogModelsQueryParams,
  CatalogModelSummary,
  CatalogProductSummary,
  CatalogScopeParams,
} from './types'

const MAAS_CATALOG_BASE = '/maas/v1/catalog'

function unwrapEnvelope<T>(payload: MaaSApiEnvelope<T>): T {
  const checked = requireServerSuccess(payload)
  return checked.data as T
}

function buildScopeParams(scope?: CatalogScopeParams): Record<string, string> {
  if (!scope?.project_id) {
    return {}
  }
  const params: Record<string, string> = {
    project_id: scope.project_id,
  }
  if (scope.organization_id) {
    params.organization_id = scope.organization_id
  }
  return params
}

/** C01: GET /maas/v1/catalog/products */
export async function listCatalogProducts(
  params?: MaaSPageParams & CatalogScopeParams,
  signal?: AbortSignal
): Promise<MaaSPageResult<CatalogProductSummary>> {
  const res = await api.get<
    MaaSApiEnvelope<MaaSPageResult<CatalogProductSummary>>
  >(`${MAAS_CATALOG_BASE}/products`, {
    params: {
      ...buildScopeParams(params),
      page: params?.page,
      size: params?.size,
    },
    signal,
  })
  return unwrapEnvelope(res.data)
}

/** C02: GET /maas/v1/catalog/models */
export async function listCatalogModels(
  params?: CatalogModelsQueryParams,
  signal?: AbortSignal
): Promise<MaaSPageResult<CatalogModelSummary>> {
  const queryParams: Record<string, string | number> = {
    ...buildScopeParams(params),
  }
  if (params?.operation) queryParams.operation = params.operation
  if (params?.modality) queryParams.modality = params.modality
  if (params?.developer) queryParams.developer = params.developer
  if (params?.page) queryParams.page = params.page
  if (params?.size) queryParams.size = params.size

  const res = await api.get<
    MaaSApiEnvelope<MaaSPageResult<CatalogModelSummary>>
  >(`${MAAS_CATALOG_BASE}/models`, {
    params: queryParams,
    signal,
  })
  return unwrapEnvelope(res.data)
}

/** C03: GET /maas/v1/catalog/models/:id */
export async function getCatalogModel(
  modelId: string,
  scope?: CatalogScopeParams,
  signal?: AbortSignal
): Promise<CatalogModelDetail> {
  const res = await api.get<MaaSApiEnvelope<CatalogModelDetail>>(
    `${MAAS_CATALOG_BASE}/models/${encodeURIComponent(modelId)}`,
    {
      params: buildScopeParams(scope),
      signal,
    }
  )
  return unwrapEnvelope(res.data)
}

/** C04: GET /maas/v1/catalog/models/:id/capabilities */
export async function getCatalogModelCapabilities(
  modelId: string,
  scope?: CatalogScopeParams,
  signal?: AbortSignal
): Promise<CatalogModelCapabilities> {
  const res = await api.get<MaaSApiEnvelope<CatalogModelCapabilities>>(
    `${MAAS_CATALOG_BASE}/models/${encodeURIComponent(modelId)}/capabilities`,
    {
      params: buildScopeParams(scope),
      signal,
    }
  )
  return unwrapEnvelope(res.data)
}
