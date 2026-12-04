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
  AdminCapabilityVerification,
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
  description: 'GPT product family',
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
  capability_schema: '{"operations":[{"operation":"chat","scenario":"default"}]}',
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

const sampleVerification: AdminCapabilityVerification = {
  id: 300,
  binding_id: 200,
  operation: 'chat',
  scenario: 'default',
  contract_hash: 'a'.repeat(64),
  config_fingerprint: 'b'.repeat(64),
  evidence_kind: 'manual_attestation',
  evidence_ref: 'AUDIT-99',
  result: 'passed',
  verified_at: 1700001000,
  expires_at: 1702593000,
  actor_user_id: 1,
  created_at: 1700001000,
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
      route_ready: true,
      evidence_ready: false,
      not_ready_reasons: ['evidence_not_ready'],
    },
  ],
  not_ready_reasons: [
    'evidence_not_ready',
    'pricing_not_ready',
    'funding_not_ready',
  ],
}

function setupDefaultGets(overrides?: {
  revisions?: AdminModelRevision[]
  productsTotal?: number
  modelsTotal?: number
}) {
  const revisionsList = overrides?.revisions ?? [sampleRevision]
  mockedApi.get.mockImplementation((url: string) => {
    if (url === '/api/maas/v1/admin/model-products') {
      return Promise.resolve({
        data: {
          success: true,
          data: {
            items: [sampleProduct],
            total: overrides?.productsTotal ?? 1,
            page: 1,
            size: 20,
          },
        },
      })
    }
    if (url === '/api/maas/v1/admin/catalog-models') {
      return Promise.resolve({
        data: {
          success: true,
          data: {
            items: [sampleModel],
            total: overrides?.modelsTotal ?? 1,
            page: 1,
            size: 20,
          },
        },
      })
    }
    if (url === '/api/maas/v1/admin/catalog-models/mdl_gpt_4o/revisions') {
      return Promise.resolve({
        data: {
          success: true,
          data: {
            items: revisionsList,
            total: revisionsList.length,
            page: 1,
            size: 20,
          },
        },
      })
    }
    if (url.endsWith('/bindings')) {
      return Promise.resolve({
        data: {
          success: true,
          data: { items: [sampleBinding], total: 1, page: 1, size: 20 },
        },
      })
    }
    if (url === '/api/maas/v1/admin/endpoint-bindings/bnd_01/verifications') {
      return Promise.resolve({
        data: {
          success: true,
          data: { items: [sampleVerification], total: 1, page: 1, size: 20 },
        },
      })
    }
    if (url.endsWith('/readiness')) {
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

  test('defaults canWrite and canPublish to false (fail-closed) when omitted', async () => {
    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace />
      </QueryClientProvider>
    )

    expect(await screen.findByText('OpenAI GPT')).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /Create Product/i })
    ).toBeDisabled()
    expect(
      screen.getByRole('button', { name: /Create Catalog Model/i })
    ).toBeDisabled()
    expect(
      await screen.findByRole('button', { name: /Publish Revision/i })
    ).toBeDisabled()
    expect(
      screen.getByRole('button', { name: /Validate Draft/i })
    ).toBeDisabled()
    expect(
      await screen.findByRole('button', { name: /Add Endpoint Binding/i })
    ).toBeDisabled()
  })

  test('displays products, models, revisions, bindings (with channel & status), and A06 per-scenario readiness', async () => {
    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canWrite canPublish />
      </QueryClientProvider>
    )

    expect(await screen.findByText('OpenAI GPT')).toBeInTheDocument()
    expect(screen.getByText('gpt-4o')).toBeInTheDocument()
    expect(await screen.findByText('gpt-4o-2024-11-20')).toBeInTheDocument()
    expect(screen.getByText('#5')).toBeInTheDocument()
    expect(
      await screen.findByTestId('maas-readiness-gate-pricing')
    ).toHaveTextContent('pricing_not_ready')
    expect(
      screen.getByTestId('maas-readiness-blocking-reasons')
    ).toHaveTextContent('pricing_not_ready')
    const scenarioRow = screen.getByTestId(
      'maas-readiness-scenario-chat:default'
    )
    expect(scenarioRow).toHaveTextContent('Route Ready')
    expect(scenarioRow).toHaveTextContent('Evidence Missing')
    expect(scenarioRow).toHaveTextContent('evidence_not_ready')
  })

  test('shows loading and error states for revisionsQuery instead of empty state', async () => {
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
        return Promise.reject(new Error('revisions failed'))
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canWrite canPublish />
      </QueryClientProvider>
    )

    expect(
      await screen.findByText('Failed to load model revisions')
    ).toBeInTheDocument()
    expect(
      screen.queryByText('No revisions found for this model')
    ).not.toBeInTheDocument()
  })

  test('disables Publish Revision for draft revisions and invalidates readiness on Validate Draft', async () => {
    let readinessFetches = 0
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
      if (url.endsWith('/bindings')) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [sampleBinding], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url.endsWith('/readiness')) {
        readinessFetches++
        return Promise.resolve({
          data: { success: true, data: sampleReadiness },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })
    mockedApi.patch.mockResolvedValueOnce({
      data: {
        success: true,
        data: { ...sampleRevision, lifecycle: 'validated', version: 4 },
      },
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canWrite canPublish />
      </QueryClientProvider>
    )

    const publishBtn = await screen.findByRole('button', {
      name: /Publish Revision/i,
    })
    expect(publishBtn).toBeDisabled()

    await waitFor(() => {
      expect(readinessFetches).toBeGreaterThanOrEqual(1)
    })
    const fetchesBeforeValidate = readinessFetches

    fireEvent.click(screen.getByRole('button', { name: /Validate Draft/i }))

    await waitFor(() => {
      expect(mockedApi.patch).toHaveBeenCalledWith(
        '/api/maas/v1/admin/model-revisions/rev_v1',
        { validate: true, expected_version: 3 },
        expect.any(Object)
      )
    })

    await waitFor(() => {
      expect(readinessFetches).toBeGreaterThan(fetchesBeforeValidate)
    })
  })

  test('clicking Publish Revision on a validated revision calls A07 and displays server 409 pricing_not_ready', async () => {
    setupDefaultGets({
      revisions: [{ ...sampleRevision, lifecycle: 'validated' }],
    })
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
        <MaaSAdminWorkspace canWrite canPublish />
      </QueryClientProvider>
    )

    const publishBtn = await screen.findByRole('button', {
      name: /Publish Revision/i,
    })
    expect(publishBtn).not.toBeDisabled()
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
        <MaaSAdminWorkspace canWrite canPublish />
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
    expect(screen.getByLabelText('Operation')).toBeDisabled()
    expect(screen.getByLabelText('Scenario')).toBeDisabled()

    const resultSelect = screen.getByLabelText('Verification Result')
    fireEvent.change(resultSelect, { target: { value: 'failed' } })

    const refInput = screen.getByLabelText('Evidence Reference')
    fireEvent.change(refInput, { target: { value: 'TICKET-42' } })

    fireEvent.click(screen.getByRole('button', { name: 'Submit Attestation' }))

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
        <MaaSAdminWorkspace canWrite canPublish />
      </QueryClientProvider>
    )

    expect(
      await screen.findByText('Failed to load publication readiness')
    ).toBeInTheDocument()
    expect(
      await screen.findByText('Failed to load endpoint bindings')
    ).toBeInTheDocument()
  })

  test('creates a model product (A01) and a catalog model (A02 POST)', async () => {
    mockedApi.post
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: {
            ...sampleProduct,
            id: 2,
            public_id: 'prod_anthropic',
            product_key: 'anthropic-claude',
            name: 'Anthropic Claude',
            developer_key: 'anthropic',
          },
        },
      })
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: {
            ...sampleModel,
            id: 11,
            public_id: 'mdl_gpt_4_1',
            public_model_id: 'gpt-4.1',
            visibility: 'public',
          },
        },
      })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canWrite canPublish />
      </QueryClientProvider>
    )

    // Create Product (A01)
    const createProductBtn = await screen.findByRole('button', {
      name: /Create Product/i,
    })
    fireEvent.click(createProductBtn)

    fireEvent.change(await screen.findByLabelText('Product Key'), {
      target: { value: 'anthropic-claude' },
    })
    fireEvent.change(screen.getByLabelText('Name'), {
      target: { value: 'Anthropic Claude' },
    })
    fireEvent.change(screen.getByLabelText('Developer Key'), {
      target: { value: 'anthropic' },
    })
    fireEvent.change(screen.getByLabelText('Description'), {
      target: { value: 'Claude model family' },
    })

    const productSubmitBtn = screen
      .getAllByRole('button', {
        name: /Create Product/i,
      })
      .at(-1)
    expect(productSubmitBtn).toBeDefined()
    fireEvent.click(productSubmitBtn as HTMLElement)

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/admin/model-products',
        {
          product_key: 'anthropic-claude',
          name: 'Anthropic Claude',
          developer_key: 'anthropic',
          description: 'Claude model family',
        },
        expect.any(Object)
      )
    })

    // Create Catalog Model (A02 POST)
    const createModelBtn = screen.getByRole('button', {
      name: /Create Catalog Model/i,
    })
    fireEvent.click(createModelBtn)

    fireEvent.change(await screen.findByLabelText('Public Model ID'), {
      target: { value: 'gpt-4.1' },
    })
    fireEvent.change(screen.getByLabelText('Visibility'), {
      target: { value: 'public' },
    })

    const modelSubmitBtn = screen
      .getAllByRole('button', {
        name: /Create Catalog Model/i,
      })
      .at(-1)
    expect(modelSubmitBtn).toBeDefined()
    fireEvent.click(modelSubmitBtn as HTMLElement)

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/admin/catalog-models',
        {
          public_model_id: 'gpt-4.1',
          product_id: 1,
          visibility: 'public',
        },
        expect.any(Object)
      )
    })
  })

  test('edits a model product (A01 PATCH) and catalog model visibility/status (A02 PATCH)', async () => {
    mockedApi.patch
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: { ...sampleProduct, name: 'OpenAI GPT-Next', status: 'archived', version: 2 },
        },
      })
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: { ...sampleModel, visibility: 'public', status: 'archived', version: 3 },
        },
      })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canWrite canPublish />
      </QueryClientProvider>
    )

    expect(await screen.findByText('OpenAI GPT')).toBeInTheDocument()
    const editButtons = await screen.findAllByRole('button', { name: 'Edit' })

    // First Edit button is in Model Products table
    fireEvent.click(editButtons[0])
    fireEvent.change(await screen.findByLabelText('Name'), {
      target: { value: 'OpenAI GPT-Next' },
    })
    fireEvent.change(screen.getByLabelText('Status'), {
      target: { value: 'archived' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => {
      expect(mockedApi.patch).toHaveBeenCalledWith(
        '/api/maas/v1/admin/model-products/prod_openai',
        {
          name: 'OpenAI GPT-Next',
          developer_key: 'openai',
          description: 'GPT product family',
          status: 'archived',
          expected_version: 1,
        },
        expect.any(Object)
      )
    })

    // Second Edit button is in Catalog Models table
    fireEvent.click(editButtons[1])
    fireEvent.change(await screen.findByLabelText('Visibility'), {
      target: { value: 'public' },
    })
    fireEvent.change(screen.getByLabelText('Status'), {
      target: { value: 'archived' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => {
      expect(mockedApi.patch).toHaveBeenCalledWith(
        '/api/maas/v1/admin/catalog-models/mdl_gpt_4o',
        {
          visibility: 'public',
          status: 'archived',
          expected_version: 2,
        },
        expect.any(Object)
      )
    })
  })

  test('edits draft revision capability_schema (A03 PATCH) with client-side JSON validation', async () => {
    mockedApi.patch.mockResolvedValueOnce({
      data: {
        success: true,
        data: { ...sampleRevision, version: 4 },
      },
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canWrite canPublish />
      </QueryClientProvider>
    )

    const editSchemaBtn = await screen.findByRole('button', {
      name: /Edit Schema/i,
    })
    fireEvent.click(editSchemaBtn)

    const schemaTextarea = await screen.findByLabelText(
      'Capability Schema (JSON)'
    )
    expect(schemaTextarea).toHaveValue(
      JSON.stringify(
        { operations: [{ operation: 'chat', scenario: 'default' }] },
        null,
        2
      )
    )

    fireEvent.change(schemaTextarea, { target: { value: '{invalid json' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save Schema' }))
    expect(
      await screen.findByText('Capability schema must be valid JSON')
    ).toBeInTheDocument()
    expect(mockedApi.patch).not.toHaveBeenCalled()

    const updatedSchema = '{"modalities":["text"],"operations":[]}'
    fireEvent.change(schemaTextarea, { target: { value: updatedSchema } })
    fireEvent.click(screen.getByRole('button', { name: 'Save Schema' }))

    await waitFor(() => {
      expect(mockedApi.patch).toHaveBeenCalledWith(
        '/api/maas/v1/admin/model-revisions/rev_v1',
        {
          capability_schema: updatedSchema,
          expected_version: 3,
        },
        expect.any(Object)
      )
    })
  })

  test('edits an endpoint binding (A04 PATCH) with custom protocol, status, and execution_config', async () => {
    mockedApi.patch.mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          ...sampleBinding,
          upstream_model: 'claude-3-7-sonnet',
          protocol: 'bedrock-converse',
          status: 'disabled',
          version: 2,
        },
      },
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canWrite canPublish />
      </QueryClientProvider>
    )

    expect(await screen.findByText('gpt-4o-2024-11-20')).toBeInTheDocument()
    const editButtons = screen.getAllByRole('button', { name: 'Edit' })
    // Third Edit button is in Endpoint Bindings table
    fireEvent.click(editButtons[2])

    fireEvent.change(await screen.findByLabelText('Upstream Model'), {
      target: { value: 'claude-3-7-sonnet' },
    })
    fireEvent.change(screen.getByLabelText('Protocol'), {
      target: { value: 'custom' },
    })
    fireEvent.change(await screen.findByLabelText('Custom Protocol'), {
      target: { value: 'bedrock-converse' },
    })
    fireEvent.change(screen.getByLabelText('Status'), {
      target: { value: 'disabled' },
    })
    fireEvent.change(
      screen.getByLabelText('Execution Config (Optional JSON)'),
      { target: { value: '{"timeout_ms":5000}' } }
    )
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => {
      expect(mockedApi.patch).toHaveBeenCalledWith(
        '/api/maas/v1/admin/endpoint-bindings/bnd_01',
        expect.objectContaining({
          upstream_model: 'claude-3-7-sonnet',
          protocol: 'bedrock-converse',
          status: 'disabled',
          execution_config: { timeout_ms: 5000 },
          expected_version: 1,
        }),
        expect.any(Object)
      )
    })
  })

  test('loads and renders A05 verification history when clicking Verifications on a binding', async () => {
    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canWrite canPublish />
      </QueryClientProvider>
    )

    const verifBtn = await screen.findByRole('button', {
      name: /Verifications/i,
    })
    fireEvent.click(verifBtn)

    const panel = await screen.findByTestId('maas-binding-verifications-panel')
    await waitFor(() => {
      expect(panel).toHaveTextContent('Manual Attestation')
      expect(panel).toHaveTextContent('AUDIT-99')
      expect(panel).toHaveTextContent('Passed')
    })
  })

  test('renders Prev/Next pagination for products and models when total exceeds page size', async () => {
    setupDefaultGets({ productsTotal: 25, modelsTotal: 25 })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canWrite canPublish />
      </QueryClientProvider>
    )

    const productsPagination = await screen.findByTestId(
      'maas-products-pagination'
    )
    expect(productsPagination).toHaveTextContent('Page 1 of 2 (25 items)')

    const nextButtons = screen.getAllByRole('button', { name: /Next/i })
    fireEvent.click(nextButtons[0])

    await waitFor(() => {
      expect(mockedApi.get).toHaveBeenCalledWith(
        '/api/maas/v1/admin/model-products',
        expect.objectContaining({
          params: { page: 2, size: 20 },
        })
      )
    })
  })

  test('sets and clears preview_revision_id (A02 PATCH) with expected_version and refreshes on 409', async () => {
    const validatedRevision: AdminModelRevision = {
      ...sampleRevision,
      id: 101,
      public_id: 'rev_v2',
      revision: 'v2',
      lifecycle: 'validated',
    }
    let modelsFetchCount = 0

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
        modelsFetchCount++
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
            data: {
              items: [sampleRevision, validatedRevision],
              total: 2,
              page: 1,
              size: 20,
            },
          },
        })
      }
      if (url.endsWith('/bindings')) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [sampleBinding], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url.endsWith('/readiness')) {
        return Promise.resolve({
          data: { success: true, data: sampleReadiness },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    mockedApi.patch
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: { ...sampleModel, preview_revision_id: 101, version: 3 },
        },
      })
      .mockRejectedValueOnce({
        response: {
          status: 409,
          data: { success: false, code: 'version_conflict', message: 'stale' },
        },
      })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canWrite canPublish />
      </QueryClientProvider>
    )

    // Set validated revision rev_v2 (id=101) as preview
    const setPreviewBtn = await screen.findByRole('button', {
      name: /Set as Preview/i,
    })
    fireEvent.click(setPreviewBtn)

    await waitFor(() => {
      expect(mockedApi.patch).toHaveBeenCalledWith(
        '/api/maas/v1/admin/catalog-models/mdl_gpt_4o',
        {
          preview_revision_id: 101,
          expected_version: 2,
        },
        expect.any(Object)
      )
    })

    // Clear preview on sampleRevision (id=100) and hit 409 conflict -> triggers model list refresh
    const fetchesBeforeClear = modelsFetchCount
    const clearPreviewBtn = await screen.findByRole('button', {
      name: /Clear Preview/i,
    })
    fireEvent.click(clearPreviewBtn)

    await waitFor(() => {
      expect(mockedApi.patch).toHaveBeenCalledWith(
        '/api/maas/v1/admin/catalog-models/mdl_gpt_4o',
        {
          preview_revision_id: 0,
          expected_version: 2,
        },
        expect.any(Object)
      )
    })

    await waitFor(() => {
      expect(modelsFetchCount).toBeGreaterThan(fetchesBeforeClear)
    })
  })

  test('creates a draft model revision (A03) and an endpoint binding (A04)', async () => {
    mockedApi.post
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: {
            ...sampleRevision,
            id: 102,
            public_id: 'rev_v2',
            revision: 'v2',
            lifecycle: 'draft',
          },
        },
      })
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: {
            ...sampleBinding,
            id: 201,
            public_id: 'bnd_02',
            channel_id: 9,
            upstream_model: 'gpt-4o-mini',
            protocol: 'openai',
          },
        },
      })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canWrite canPublish />
      </QueryClientProvider>
    )

    // A03 Create Revision
    const openCreateRevBtn = await screen.findByRole('button', {
      name: /Create Revision/i,
    })
    fireEvent.click(openCreateRevBtn)

    fireEvent.change(await screen.findByLabelText('Revision'), {
      target: { value: 'v2' },
    })

    const submitRevBtn = screen
      .getAllByRole('button', { name: /Create Revision/i })
      .at(-1)
    expect(submitRevBtn).toBeDefined()
    fireEvent.click(submitRevBtn as HTMLElement)

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/admin/catalog-models/mdl_gpt_4o/revisions',
        expect.objectContaining({
          revision: 'v2',
          schema_version: 1,
          capability_schema: expect.stringContaining('"operations"'),
        }),
        expect.any(Object)
      )
    })

    // A04 Add Endpoint Binding
    const openAddBindingBtn = await screen.findByRole('button', {
      name: /Add Endpoint Binding/i,
    })
    fireEvent.click(openAddBindingBtn)

    fireEvent.change(await screen.findByLabelText('Channel ID'), {
      target: { value: '9' },
    })
    fireEvent.change(screen.getByLabelText('Upstream Model'), {
      target: { value: 'gpt-4o-mini' },
    })
    fireEvent.change(screen.getByLabelText('Protocol'), {
      target: { value: 'openai' },
    })

    const submitBindingBtn = screen
      .getAllByRole('button', { name: /Add Endpoint Binding/i })
      .at(-1)
    expect(submitBindingBtn).toBeDefined()
    fireEvent.click(submitBindingBtn as HTMLElement)

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/admin/model-revisions/rev_v2/bindings',
        {
          channel_id: 9,
          upstream_model: 'gpt-4o-mini',
          protocol: 'openai',
          operation_scenarios: [{ operation: 'chat', scenario: 'default' }],
        },
        expect.any(Object)
      )
    })
  })
})
