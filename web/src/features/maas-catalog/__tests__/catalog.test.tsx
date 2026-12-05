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
    post: vi.fn(),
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
    // C04 capabilities + public QoS fetch: should not make a redundant blocking C03 call.
    expect(mockedApi.get).toHaveBeenCalledWith(
      '/maas/v1/catalog/models/mdl_preview_01/capabilities',
      expect.any(Object)
    )
    expect(mockedApi.get).not.toHaveBeenCalledWith(
      '/maas/v1/catalog/models/mdl_preview_01',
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

  test('renders Live Model QoS (60m) metrics and gracefully handles zero-request windows', async () => {
    const caps: CatalogModelCapabilities = {
      model_id: 'mdl_preview_01',
      revision_id: 'rev_approved_01',
      public_model_id: 'gpt-4o-maas',
      catalog_visible: true,
      project_allowed: true,
      operation_scenarios: [{ operation: 'chat', scenario: 'default' }],
      callable: true,
      not_ready_reasons: [],
    }

    mockedApi.get.mockImplementation((url: string) => {
      if (url.endsWith('/capabilities')) {
        return Promise.resolve({ data: { success: true, data: caps } })
      }
      if (url.endsWith('/qos')) {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              catalog_model_id: 1,
              window_seconds: 3600,
              total_requests: 120,
              succeeded_count: 119,
              failed_count: 1,
              availability_rate: 0.9917,
              error_rate: 0.0083,
              ttft_p50_ms: 140,
              ttft_p95_ms: 310,
              latency_p50_ms: 620,
              latency_p95_ms: 1450,
            },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    const queryClient = createTestQueryClient()
    const { unmount } = render(
      <QueryClientProvider client={queryClient}>
        <MaaSModelDetail
          modelId='mdl_preview_01'
          scope={{ organization_id: 'org_1', project_id: 'proj_1' }}
        />
      </QueryClientProvider>
    )

    expect(
      await screen.findByTestId('maas-qos-availability')
    ).toHaveTextContent('99.17%')
    expect(screen.getByTestId('maas-qos-total-requests')).toHaveTextContent(
      '120'
    )
    expect(screen.getByTestId('maas-qos-ttft')).toHaveTextContent(
      '140 ms / 310 ms'
    )
    expect(screen.getByTestId('maas-qos-latency')).toHaveTextContent(
      '620 ms / 1,450 ms'
    )
    expect(
      screen.queryByTestId('maas-qos-zero-traffic')
    ).not.toBeInTheDocument()
    unmount()

    // Zero-request window fallback
    mockedApi.get.mockImplementation((url: string) => {
      if (url.endsWith('/capabilities')) {
        return Promise.resolve({ data: { success: true, data: caps } })
      }
      if (url.endsWith('/qos')) {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              catalog_model_id: 1,
              window_seconds: 3600,
              total_requests: 0,
              succeeded_count: 0,
              failed_count: 0,
              availability_rate: 0,
              error_rate: 0,
              ttft_p50_ms: 0,
              ttft_p95_ms: 0,
              latency_p50_ms: 0,
              latency_p95_ms: 0,
            },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    const zeroQueryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={zeroQueryClient}>
        <MaaSModelDetail modelId='mdl_preview_01' scope={{}} />
      </QueryClientProvider>
    )

    expect(
      await screen.findByTestId('maas-qos-zero-traffic')
    ).toBeInTheDocument()
    expect(screen.getByTestId('maas-qos-availability')).toHaveTextContent('-')
  })

  test('submits Quick Cost Estimate form and displays estimate result or pricing_not_ready error', async () => {
    const caps: CatalogModelCapabilities = {
      model_id: 'mdl_preview_01',
      revision_id: 'rev_approved_01',
      public_model_id: 'gpt-4o-maas',
      catalog_visible: true,
      project_allowed: true,
      operation_scenarios: [{ operation: 'chat', scenario: 'default' }],
      callable: true,
      not_ready_reasons: [],
    }

    mockedApi.get.mockImplementation((url: string) => {
      if (url.endsWith('/capabilities')) {
        return Promise.resolve({ data: { success: true, data: caps } })
      }
      if (url.endsWith('/qos')) {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              catalog_model_id: 1,
              window_seconds: 3600,
              total_requests: 0,
              succeeded_count: 0,
              failed_count: 0,
              availability_rate: 0,
              error_rate: 0,
              ttft_p50_ms: 0,
              ttft_p95_ms: 0,
              latency_p50_ms: 0,
              latency_p95_ms: 0,
            },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    mockedApi.post.mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          model_id: 'mdl_preview_01',
          revision_id: 'rev_approved_01',
          sale_price_revision_id: 42,
          sale_price_revision_public_id: 'prev_sale_42',
          expression_version: 'v1',
          currency: 'USD',
          quota_per_unit: 500000,
          estimated_quota: 12500,
          max_charge_quota: 28000,
          estimated_tier: 'standard',
          max_charge_tier: 'standard',
          bounded_prompt_tokens: 2000,
          bounded_expected_output_tokens: 400,
          bounded_max_output_tokens: 1024,
          clamped: false,
          assumptions: [],
        },
      },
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

    const promptInput = await screen.findByLabelText('Prompt Tokens')
    const completionInput = screen.getByLabelText('Completion Tokens')
    const maxInput = screen.getByLabelText('Max Tokens (Optional)')

    fireEvent.change(promptInput, { target: { value: '2000' } })
    fireEvent.change(completionInput, { target: { value: '400' } })
    fireEvent.change(maxInput, { target: { value: '1024' } })
    fireEvent.click(screen.getByRole('button', { name: 'Estimate Cost' }))

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/maas/v1/estimates',
        {
          model_id: 'mdl_preview_01',
          revision_id: 'rev_approved_01',
          estimated_prompt_tokens: 2000,
          expected_completion_tokens: 400,
          max_tokens: 1024,
        },
        expect.objectContaining({
          params: {
            organization_id: 'org_1',
            project_id: 'proj_1',
          },
        })
      )
    })

    const estimatedQuotaEl = await screen.findByTestId(
      'maas-estimate-estimated-quota'
    )
    expect(estimatedQuotaEl).toHaveTextContent('$0.025')
    expect(estimatedQuotaEl).toHaveTextContent('12,500 quota')
    expect(estimatedQuotaEl).not.toHaveTextContent('12,500 USD')

    const maxChargeQuotaEl = screen.getByTestId(
      'maas-estimate-max-charge-quota'
    )
    expect(maxChargeQuotaEl).toHaveTextContent('$0.056')
    expect(maxChargeQuotaEl).toHaveTextContent('28,000 quota')
    expect(maxChargeQuotaEl).not.toHaveTextContent('28,000 USD')
    expect(screen.getByTestId('maas-estimate-rate')).toHaveTextContent(
      '500,000'
    )
    expect(
      screen.getByTestId('maas-estimate-sale-price-rev')
    ).toHaveTextContent('prev_sale_42')
    expect(screen.getByTestId('maas-estimate-tier')).toHaveTextContent(
      'standard'
    )

    // Pricing not ready error state
    mockedApi.post.mockRejectedValueOnce({
      response: {
        status: 409,
        data: {
          success: false,
          code: 'pricing_not_ready',
          message: 'model revision has no sale price revision',
        },
      },
    })

    fireEvent.click(screen.getByRole('button', { name: 'Estimate Cost' }))
    expect(await screen.findByTestId('maas-estimate-error')).toHaveTextContent(
      'No published pricing is available for this model.'
    )
  })

  test('omits revision_id from public catalog estimate payload when not project-scoped', async () => {
    const caps: CatalogModelCapabilities = {
      model_id: 'mdl_public_01',
      revision_id: 'rev_published_01',
      public_model_id: 'gpt-4o-public',
      catalog_visible: true,
      project_allowed: false,
      operation_scenarios: [{ operation: 'chat', scenario: 'default' }],
      callable: true,
      not_ready_reasons: [],
    }

    mockedApi.get.mockImplementation((url: string) => {
      if (url.endsWith('/capabilities')) {
        return Promise.resolve({ data: { success: true, data: caps } })
      }
      if (url.endsWith('/qos')) {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              catalog_model_id: 1,
              window_seconds: 3600,
              total_requests: 0,
              succeeded_count: 0,
              failed_count: 0,
              availability_rate: 0,
              error_rate: 0,
              ttft_p50_ms: 0,
              ttft_p95_ms: 0,
              latency_p50_ms: 0,
              latency_p95_ms: 0,
            },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    mockedApi.post.mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          model_id: 'mdl_public_01',
          revision_id: 'rev_published_01',
          sale_price_revision_id: 42,
          sale_price_revision_public_id: 'prev_sale_42',
          expression_version: 'v1',
          currency: 'USD',
          quota_per_unit: 500000,
          estimated_quota: 500000,
          max_charge_quota: 1000000,
          estimated_tier: 'standard',
          max_charge_tier: 'standard',
          bounded_prompt_tokens: 1000,
          bounded_expected_output_tokens: 500,
          bounded_max_output_tokens: 500,
          clamped: false,
          assumptions: [],
        },
      },
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSModelDetail modelId='mdl_public_01' scope={{}} />
      </QueryClientProvider>
    )

    fireEvent.click(
      await screen.findByRole('button', { name: 'Estimate Cost' })
    )

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/maas/v1/estimates',
        {
          model_id: 'mdl_public_01',
          estimated_prompt_tokens: 1000,
          expected_completion_tokens: 500,
        },
        expect.not.objectContaining({
          params: expect.anything(),
        })
      )
    })

    const postedPayload = mockedApi.post.mock.calls[0]?.[1] as Record<
      string,
      unknown
    >
    expect(postedPayload.revision_id).toBeUndefined()

    const estimatedQuotaEl = await screen.findByTestId(
      'maas-estimate-estimated-quota'
    )
    expect(estimatedQuotaEl).toHaveTextContent('$1')
    expect(estimatedQuotaEl).toHaveTextContent('500,000 quota')
    expect(estimatedQuotaEl).not.toHaveTextContent('500,000 USD')
  })
})
