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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { MaaSCatalogWorkspace, MaaSModelDetail } from '../index'
import type { CatalogModelCapabilities, CatalogModelSummary } from '../types'

vi.mock('@/lib/api', () => ({
  api: {
    get: vi.fn(),
  },
}))

const mockedApi = vi.mocked(api)

const sampleModel: CatalogModelSummary = {
  model_id: 'mdl_preview_01',
  public_model_id: 'gpt-4o-maas',
  product_id: 'prod_10',
  developer_key: 'openai',
  visibility: 'private',
  status: 'active',
  operations: ['chat', 'responses'],
  modalities: ['text', 'image'],
}

function createTestQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false },
    },
  })
}

describe('MaaSCatalogWorkspace & MaaSModelDetail', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  test('passes project scope and operation filter to catalog models API', async () => {
    mockedApi.get.mockResolvedValue({
      data: {
        success: true,
        data: { items: [sampleModel], total: 1, page: 1, size: 20 },
      },
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSCatalogWorkspace
          scope={{ organization_id: 'org_1', project_id: 'proj_1' }}
        />
      </QueryClientProvider>
    )

    expect(await screen.findByText('gpt-4o-maas')).toBeInTheDocument()
    expect(mockedApi.get).toHaveBeenCalledWith(
      '/maas/v1/catalog/models',
      expect.objectContaining({
        params: expect.objectContaining({
          organization_id: 'org_1',
          project_id: 'proj_1',
        }),
      })
    )

    const opSelect = screen.getByLabelText('Operation')
    fireEvent.change(opSelect, { target: { value: 'chat' } })

    await waitFor(() => {
      expect(mockedApi.get).toHaveBeenCalledWith(
        '/maas/v1/catalog/models',
        expect.objectContaining({
          params: expect.objectContaining({
            organization_id: 'org_1',
            project_id: 'proj_1',
            operation: 'chat',
          }),
        })
      )
    })
  })

  test('omits organization_id and project_id when organization is set without a project (falls back to public catalog)', async () => {
    mockedApi.get.mockResolvedValue({
      data: {
        success: true,
        data: { items: [sampleModel], total: 1, page: 1, size: 20 },
      },
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSCatalogWorkspace
          scope={{ organization_id: 'org_1', project_id: undefined }}
        />
      </QueryClientProvider>
    )

    expect(await screen.findByText('gpt-4o-maas')).toBeInTheDocument()
    const lastCall = mockedApi.get.mock.calls.at(-1)
    expect(lastCall?.[0]).toBe('/maas/v1/catalog/models')
    const passedParams = (lastCall?.[1] as { params?: Record<string, unknown> })
      ?.params
    expect(passedParams?.organization_id).toBeUndefined()
    expect(passedParams?.project_id).toBeUndefined()
  })

  test('displays preview_revision_not_ready when preview pointer is missing', async () => {
    const caps: CatalogModelCapabilities = {
      model_id: 'mdl_preview_01',
      revision_id: '',
      public_model_id: 'gpt-4o-maas',
      catalog_visible: true,
      project_allowed: true,
      operation_scenarios: [],
      callable: false,
      not_ready_reasons: ['preview_revision_not_ready'],
    }

    mockedApi.get.mockImplementation((url: string) => {
      if (url.endsWith('/capabilities')) {
        return Promise.resolve({ data: { success: true, data: caps } })
      }
      return Promise.resolve({ data: { success: true, data: sampleModel } })
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSModelDetail
          modelId='mdl_preview_01'
          scope={{ organization_id: 'org_1', project_id: 'proj_1' }}
        />
      </QueryClientProvider>
    )

    expect(await screen.findByTestId('maas-preview-not-ready')).toBeInTheDocument()
    expect(screen.getByText('Not Callable')).toBeInTheDocument()
    expect(
      screen.getByTestId('maas-empty-effective-scenarios')
    ).toBeInTheDocument()
    // C04-only detail fetch: should not make a redundant blocking C03 call.
    expect(mockedApi.get).toHaveBeenCalledTimes(1)
    expect(mockedApi.get).toHaveBeenCalledWith(
      '/maas/v1/catalog/models/mdl_preview_01/capabilities',
      expect.any(Object)
    )
  })

  test('shows approved preview revision, empty effective scenarios, evidence_not_ready, and callable=false without invocation entry when no trusted evidence exists', async () => {
    const caps: CatalogModelCapabilities = {
      model_id: 'mdl_preview_01',
      revision_id: 'rev_approved_01',
      public_model_id: 'gpt-4o-maas',
      catalog_visible: true,
      project_allowed: true,
      operation_scenarios: [],
      callable: false,
      not_ready_reasons: ['evidence_not_ready', 'pricing_not_ready'],
    }

    mockedApi.get.mockImplementation((url: string) => {
      if (url.endsWith('/capabilities')) {
        return Promise.resolve({ data: { success: true, data: caps } })
      }
      return Promise.resolve({ data: { success: true, data: sampleModel } })
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSModelDetail
          modelId='mdl_preview_01'
          scope={{ organization_id: 'org_1', project_id: 'proj_1' }}
        />
      </QueryClientProvider>
    )

    expect(
      await screen.findByTestId('maas-preview-revision-id')
    ).toHaveTextContent('rev_approved_01')
    expect(screen.getByTestId('maas-evidence-not-ready')).toBeInTheDocument()
    expect(
      screen.getByTestId('maas-empty-effective-scenarios')
    ).toBeInTheDocument()
    expect(screen.getByText('Not Callable')).toBeInTheDocument()
    expect(
      screen.getByTestId('maas-invocation-disabled-note')
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /Invoke|Try|Run/i })
    ).not.toBeInTheDocument()
  })

  test('clears selected model detail when switching to a different project scope', async () => {
    const caps: CatalogModelCapabilities = {
      model_id: 'mdl_preview_01',
      revision_id: 'rev_approved_01',
      public_model_id: 'gpt-4o-maas',
      catalog_visible: true,
      project_allowed: true,
      operation_scenarios: [],
      callable: false,
      not_ready_reasons: ['evidence_not_ready'],
    }

    mockedApi.get.mockImplementation((url: string) => {
      if (url === '/maas/v1/catalog/models') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [sampleModel], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url.endsWith('/capabilities')) {
        return Promise.resolve({ data: { success: true, data: caps } })
      }
      return Promise.resolve({ data: { success: true, data: sampleModel } })
    })

    const queryClient = createTestQueryClient()
    const { rerender } = render(
      <QueryClientProvider client={queryClient}>
        <MaaSCatalogWorkspace
          scope={{ organization_id: 'org_1', project_id: 'proj_1' }}
        />
      </QueryClientProvider>
    )

    const inspectBtn = await screen.findByRole('button', {
      name: 'Inspect Capabilities',
    })
    fireEvent.click(inspectBtn)

    expect(
      await screen.findByTestId('maas-preview-revision-id')
    ).toHaveTextContent('rev_approved_01')

    rerender(
      <QueryClientProvider client={queryClient}>
        <MaaSCatalogWorkspace
          scope={{ organization_id: 'org_1', project_id: 'proj_2' }}
        />
      </QueryClientProvider>
    )

    await waitFor(() => {
      expect(
        screen.queryByTestId('maas-preview-revision-id')
      ).not.toBeInTheDocument()
    })
  })

  test('renders developer_key, operations, modalities, translated enum badges, and pagination controls', async () => {
    mockedApi.get.mockResolvedValue({
      data: {
        success: true,
        data: { items: [sampleModel], total: 45, page: 1, size: 20 },
      },
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSCatalogWorkspace
          scope={{ organization_id: 'org_1', project_id: 'proj_1' }}
        />
      </QueryClientProvider>
    )

    expect(await screen.findByText('gpt-4o-maas')).toBeInTheDocument()
    expect(screen.getByText('openai')).toBeInTheDocument()
    expect(screen.getByText('Private')).toBeInTheDocument()
    expect(screen.getByText('Active')).toBeInTheDocument()
    expect(screen.getByTestId('maas-catalog-pagination')).toBeInTheDocument()

    const nextBtn = screen.getByRole('button', { name: 'Next' })
    fireEvent.click(nextBtn)

    await waitFor(() => {
      expect(mockedApi.get).toHaveBeenCalledWith(
        '/maas/v1/catalog/models',
        expect.objectContaining({
          params: expect.objectContaining({
            page: 2,
            size: 20,
          }),
        })
      )
    })
  })

  test('shows human-readable labels for route/schema/delivery reasons without duplicates and hides Project Allowed in public mode', async () => {
    const caps: CatalogModelCapabilities = {
      model_id: 'mdl_preview_01',
      revision_id: 'rev_approved_01',
      public_model_id: 'gpt-4o-maas',
      catalog_visible: true,
      project_allowed: false,
      operation_scenarios: [],
      callable: false,
      not_ready_reasons: [
        'route_not_ready',
        'schema_not_validated',
        'delivery_not_ready',
      ],
    }

    mockedApi.get.mockResolvedValue({
      data: { success: true, data: caps },
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSModelDetail modelId='mdl_preview_01' scope={{}} />
      </QueryClientProvider>
    )

    expect(await screen.findByText('Route not ready')).toBeInTheDocument()
    expect(screen.getByText('Schema not validated')).toBeInTheDocument()
    expect(screen.getByText('Delivery not ready')).toBeInTheDocument()
    expect(
      screen.queryByText(/route_not_ready — route_not_ready/i)
    ).not.toBeInTheDocument()
    expect(screen.queryByText(/Project Allowed/i)).not.toBeInTheDocument()
  })
})
