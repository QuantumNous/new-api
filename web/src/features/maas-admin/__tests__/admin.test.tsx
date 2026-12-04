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

import type {
  AdminCatalogModel,
  AdminEndpointBinding,
  AdminModelProduct,
  AdminModelRevision,
  AdminRevisionReadiness,
} from '../api'
import { MaaSAdminWorkspace } from '../index'

vi.mock('@/lib/api', () => ({
  api: {
    get: vi.fn(),
    post: vi.fn(),
    patch: vi.fn(),
  },
}))

const mockedApi = vi.mocked(api)

const sampleProduct: AdminModelProduct = {
  id: 1,
  public_id: 'prod_openai',
  product_key: 'openai-gpt',
  name: 'OpenAI GPT',
  developer_key: 'openai',
  recommended_model_id: 10,
  status: 'active',
  version: 1,
  created_at: 1700000000,
  updated_at: 1700000000,
}

const sampleModel: AdminCatalogModel = {
  id: 10,
  public_id: 'mdl_gpt_4o',
  public_model_id: 'gpt-4o',
  product_id: 1,
  preview_revision_id: 100,
  active_revision_id: 0,
  visibility: 'private',
  status: 'active',
  version: 2,
  created_at: 1700000000,
  updated_at: 1700000000,
}

const sampleRevision: AdminModelRevision = {
  id: 100,
  public_id: 'rev_v1',
  catalog_model_id: 10,
  revision: 'v1',
  capability_schema: '{"operations":["chat"]}',
  schema_version: 1,
  schema_hash: 'a'.repeat(64),
  lifecycle: 'draft',
  version: 3,
  created_at: 1700000000,
  updated_at: 1700000000,
}

const sampleBinding: AdminEndpointBinding = {
  id: 200,
  public_id: 'bnd_01',
  revision_id: 100,
  operation_scenarios: JSON.stringify([
    { operation: 'chat', scenario: 'default' },
    { operation: 'responses', scenario: 'streaming' },
  ]),
  channel_id: 5,
  upstream_model: 'gpt-4o-2024-11-20',
  protocol: 'openai',
  plugin_version_id: 0,
  config_fingerprint: 'b'.repeat(64),
  status: 'active',
  version: 1,
  created_at: 1700000000,
  updated_at: 1700000000,
}

const sampleReadiness: AdminRevisionReadiness = {
  revision_id: 'rev_v1',
  lifecycle: 'draft',
  callable: false,
  checks: {
    schema: { status: 'ready', reasons: [] },
    route: { status: 'ready', reasons: [] },
    evidence: { status: 'not_ready', reasons: ['evidence_not_ready'] },
    pricing: { status: 'not_ready', reasons: ['pricing_not_ready'] },
    funding: { status: 'not_ready', reasons: ['funding_not_ready'] },
    delivery: { status: 'ready', reasons: [] },
  },
  scenarios: [
    {
      operation: 'chat',
      scenario: 'default',
      ready: false,
      reasons: ['evidence_not_ready'],
    },
  ],
  not_ready_reasons: [
    'evidence_not_ready',
    'pricing_not_ready',
    'funding_not_ready',
  ],
}

function setupDefaultGets() {
  mockedApi.get.mockImplementation((url: string) => {
    if (url === '/api/maas/v1/admin/model-products') {
      return Promise.resolve({
        data: {
          success: true,
          data: { items: [sampleProduct], total: 1, page: 1, size: 20 },
        },
      })
    }
    if (url === '/api/maas/v1/admin/catalog-models') {
      return Promise.resolve({
        data: {
          success: true,
          data: { items: [sampleModel], total: 1, page: 1, size: 20 },
        },
      })
    }
    if (url === '/api/maas/v1/admin/catalog-models/mdl_gpt_4o/revisions') {
      return Promise.resolve({
        data: {
          success: true,
          data: { items: [sampleRevision], total: 1, page: 1, size: 20 },
        },
      })
    }
    if (url === '/api/maas/v1/admin/model-revisions/rev_v1/bindings') {
      return Promise.resolve({
        data: {
          success: true,
          data: { items: [sampleBinding], total: 1, page: 1, size: 20 },
        },
      })
    }
    if (url === '/api/maas/v1/admin/model-revisions/rev_v1/readiness') {
      return Promise.resolve({
        data: { success: true, data: sampleReadiness },
      })
    }
    return Promise.reject(new Error(`Unexpected GET ${url}`))
  })
}

function createTestQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  })
}

describe('MaaSAdminWorkspace', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    setupDefaultGets()
  })

  test('displays products, models, revisions, endpoint bindings, and A06 readiness including pricing_not_ready', async () => {
    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace />
      </QueryClientProvider>
    )

    expect(await screen.findByText('OpenAI GPT')).toBeInTheDocument()
    expect(screen.getByText('gpt-4o')).toBeInTheDocument()
    expect(await screen.findByText('gpt-4o-2024-11-20')).toBeInTheDocument()
    expect(
      await screen.findByTestId('maas-readiness-gate-pricing')
    ).toHaveTextContent('pricing_not_ready')
    expect(
      screen.getByTestId('maas-readiness-blocking-reasons')
    ).toHaveTextContent('pricing_not_ready')
  })

  test('clicking Publish Revision in P1 calls A07 directly without MFA and displays server 409 pricing_not_ready', async () => {
    mockedApi.post.mockRejectedValueOnce({
      response: {
        status: 409,
        data: {
          success: false,
          code: 'pricing_not_ready',
          message: 'Production pricing is not configured for P1.',
        },
      },
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace />
      </QueryClientProvider>
    )

    const publishBtn = await screen.findByRole('button', {
      name: /Publish Revision/i,
    })
    fireEvent.click(publishBtn)

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/admin/model-revisions/rev_v1/publish',
        { expected_version: 3 },
        expect.objectContaining({ skipErrorHandler: true })
      )
    })

    const conflictAlert = await screen.findByTestId(
      'maas-publish-conflict-alert'
    )
    expect(conflictAlert).toHaveTextContent('409 pricing_not_ready')
    expect(conflictAlert).toHaveTextContent(
      'Production pricing is not configured for P1.'
    )
  })

  test('records manual attestation with scenario dropdown, passed/failed selection, and evidence_kind forced to manual_attestation', async () => {
    mockedApi.post.mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          id: 901,
          binding_id: 200,
          operation: 'responses',
          scenario: 'streaming',
          evidence_kind: 'manual_attestation',
          result: 'failed',
        },
      },
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace />
      </QueryClientProvider>
    )

    const attestBtn = await screen.findByRole('button', {
      name: 'Record Manual Attestation',
    })
    fireEvent.click(attestBtn)

    const scenarioSelect = await screen.findByLabelText('Operation Scenario')
    fireEvent.change(scenarioSelect, {
      target: { value: 'responses:streaming' },
    })

    const resultSelect = screen.getByLabelText('Verification Result')
    fireEvent.change(resultSelect, { target: { value: 'failed' } })

    const refInput = screen.getByLabelText('Evidence Reference')
    fireEvent.change(refInput, { target: { value: 'TICKET-42' } })

    fireEvent.click(
      screen.getByRole('button', { name: 'Submit Attestation' })
    )

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/admin/endpoint-bindings/bnd_01/verifications',
        expect.objectContaining({
          operation: 'responses',
          scenario: 'streaming',
          result: 'failed',
          evidence_kind: 'manual_attestation',
          evidence_ref: 'TICKET-42',
        }),
        expect.any(Object)
      )
    })
  })

  test('shows error states when readiness or bindings queries fail', async () => {
    mockedApi.get.mockImplementation((url: string) => {
      if (url === '/api/maas/v1/admin/model-products') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [sampleProduct], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/admin/catalog-models') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [sampleModel], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/admin/catalog-models/mdl_gpt_4o/revisions') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [sampleRevision], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/admin/model-revisions/rev_v1/bindings') {
        return Promise.reject(new Error('bindings error'))
      }
      if (url === '/api/maas/v1/admin/model-revisions/rev_v1/readiness') {
        return Promise.reject(new Error('readiness error'))
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace />
      </QueryClientProvider>
    )

    expect(
      await screen.findByText('Failed to load publication readiness')
    ).toBeInTheDocument()
    expect(
      await screen.findByText('Failed to load endpoint bindings')
    ).toBeInTheDocument()
  })
})
