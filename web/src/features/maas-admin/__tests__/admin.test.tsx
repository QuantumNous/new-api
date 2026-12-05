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
  AdminChannelPickerItem,
  AdminEndpointBinding,
  AdminModelProduct,
  AdminModelRevision,
  AdminRevisionReadiness,
} from '../api'
import { MaaSAdminWorkspace } from '../index'
import type {
  AdminOrganizationItem,
  AdminPaymentEvent,
  AdminPriceRevision,
  AdminVendorReconciliationBatch,
  AdminVendorReconciliationItem,
  MarginSummaryReport,
} from '../p2-api'

const mockRequestVerification = vi.fn()

vi.mock('@/features/auth/secure-verification', async (importOriginal) => {
  const actual =
    await importOriginal<
      typeof import('@/features/auth/secure-verification')
    >()
  return {
    ...actual,
    useSecureVerification: () => {
      const real = actual.useSecureVerification()
      return {
        ...real,
        requestVerification: mockRequestVerification,
      }
    },
  }
})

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

const sampleSalePriceRevision: AdminPriceRevision = {
  id: 501,
  public_id: 'prc_sale_v1',
  kind: 'sale',
  target_type: 'model_revision',
  target_id: 100,
  revision: 'v1',
  expression: 'P * 5 + C * 15',
  expression_version: 'v1',
  unit: 'token',
  currency: 'USD',
  quota_per_unit: 500000,
  rounding_mode: 'half_up',
  min_charge_quota: 0,
  max_cost_per_operation: 0,
  source: 'manual',
  evidence_ref: '',
  effective_from: 1700000000,
  status: 'draft',
  version: 1,
  created_at: 1700000000,
  updated_at: 1700000000,
}

const sampleCostPriceRevision: AdminPriceRevision = {
  ...sampleSalePriceRevision,
  id: 502,
  public_id: 'prc_cost_v1',
  kind: 'cost',
  target_type: 'endpoint_binding',
  target_id: 200,
  expression: 'P * 2 + C * 6',
  status: 'published',
  version: 2,
}

const sampleMarginSummary: MarginSummaryReport = {
  from_unix: 1700000000,
  to_unix: 1700086400,
  total_sale_quota: 150000,
  total_cost_quota: 90000,
  total_adjustment_quota: 0,
  total_margin_quota: 60000,
  items: [],
  negative_margin_items: [],
}

const sampleStuckPayment: AdminPaymentEvent = {
  id: 701,
  provider: 'stripe',
  provider_event_id: 'evt_stuck_1',
  provider_order_id: 'ord_stuck_99',
  organization_id: 10,
  event_type: 'checkout.session.completed',
  amount_quota: 500000,
  currency: 'USD',
  source_amount: '1.00',
  payload: '{}',
  state: 'received',
  billing_operation_id: 0,
  error_message: '',
  created_at: 1700000000,
  updated_at: 1700000000,
}

const sampleChannels: AdminChannelPickerItem[] = [
  {
    id: 5,
    name: 'OpenAI Primary',
    type: 1,
    status: 1,
    models: ['gpt-4o', 'gpt-4o-mini'],
  },
  {
    id: 12,
    name: 'Image Relay Pool',
    type: 1,
    status: 1,
    models: ['gpt-image-1'],
  },
]

const sampleOrganizations: AdminOrganizationItem[] = [
  {
    public_id: 'org_alpha',
    name: 'Alpha Labs',
    status: 'active',
    currency: 'USD',
    available_quota: 250000,
  },
  {
    public_id: 'org_beta',
    name: 'Beta Studio',
    status: 'active',
    currency: 'USD',
    available_quota: 50000,
  },
]

const sampleVendorBatch: AdminVendorReconciliationBatch = {
  id: 801,
  public_id: 'vrb_2026_04_01',
  vendor_account: 'openai-prod',
  period_key: '2026-04',
  import_batch_key: 'batch_2026_04_001',
  currency: 'USD',
  source_currency: 'USD',
  status: 'pending_review',
  total_items: 2,
  matched_items: 1,
  unmatched_items: 0,
  discrepancy_items: 1,
  total_vendor_amount: 1250000,
  total_internal_cost_quota: 1000000,
  total_variance_quota: 250000,
  evidence_ref: 'INV-2026-04',
  imported_by_user_id: 1,
  version: 1,
  created_at: 1700000000,
  updated_at: 1700000000,
  replayed: false,
}

const sampleVendorItem: AdminVendorReconciliationItem = {
  id: 901,
  public_id: 'vri_line_001',
  batch_id: 801,
  line_key: 'line_001',
  match_mode: 'attempt',
  provider_request_id: 'req_001',
  provider_task_id: '',
  operation_id: 42,
  attempt_id: 7,
  model_name: 'gpt-4o',
  vendor_currency: 'USD',
  vendor_amount_str: '2.50',
  vendor_cost_quota: 1250000,
  internal_cost_quota: 1000000,
  variance_quota: 250000,
  match_status: 'discrepancy',
  approval_status: 'pending',
  adjustment_charge_record_id: 0,
  evidence_note: '',
  version: 2,
  created_at: 1700000000,
  updated_at: 1700000000,
  replayed: false,
}

function resolveP2DefaultGet(
  url: string,
  overrides?: {
    priceRevisions?: AdminPriceRevision[]
    marginSummary?: MarginSummaryReport
    stuckPayments?: AdminPaymentEvent[]
    channels?: AdminChannelPickerItem[]
    organizations?: AdminOrganizationItem[]
    vendorBatches?: AdminVendorReconciliationBatch[]
    vendorItems?: AdminVendorReconciliationItem[]
  }
) {
  if (url === '/api/maas/v1/admin/channels') {
    const items = overrides?.channels ?? sampleChannels
    return Promise.resolve({
      data: {
        success: true,
        data: { items, total: items.length },
      },
    })
  }
  if (url === '/api/maas/v1/admin/organizations') {
    const items = overrides?.organizations ?? sampleOrganizations
    return Promise.resolve({
      data: {
        success: true,
        data: { items, total: items.length, page: 1, size: 100 },
      },
    })
  }
  if (url === '/api/maas/v1/admin/price-revisions') {
    const items = overrides?.priceRevisions ?? [
      sampleSalePriceRevision,
      sampleCostPriceRevision,
    ]
    return Promise.resolve({
      data: {
        success: true,
        data: { items, total: items.length, page: 1, size: 20 },
      },
    })
  }
  if (url === '/api/maas/v1/admin/billing/margin-summary') {
    return Promise.resolve({
      data: {
        success: true,
        data: overrides?.marginSummary ?? sampleMarginSummary,
      },
    })
  }
  if (url === '/api/maas/v1/admin/billing/stuck-payments') {
    const items = overrides?.stuckPayments ?? []
    return Promise.resolve({
      data: {
        success: true,
        data: { items, total: items.length },
      },
    })
  }
  if (url === '/api/maas/v1/admin/vendor-reconciliation/batches') {
    const items = overrides?.vendorBatches ?? [sampleVendorBatch]
    return Promise.resolve({
      data: {
        success: true,
        data: { items, total: items.length, page: 1, size: 20 },
      },
    })
  }
  if (url === '/api/maas/v1/admin/vendor-reconciliation/batches/vrb_2026_04_01') {
    const items = overrides?.vendorItems ?? [sampleVendorItem]
    return Promise.resolve({
      data: {
        success: true,
        data: {
          batch: sampleVendorBatch,
          items,
          total: items.length,
          page: 1,
          size: 20,
        },
      },
    })
  }
  return null
}

function setupDefaultGets(overrides?: {
  revisions?: AdminModelRevision[]
  productsTotal?: number
  modelsTotal?: number
  priceRevisions?: AdminPriceRevision[]
  marginSummary?: MarginSummaryReport
  stuckPayments?: AdminPaymentEvent[]
  channels?: AdminChannelPickerItem[]
  organizations?: AdminOrganizationItem[]
  vendorBatches?: AdminVendorReconciliationBatch[]
  vendorItems?: AdminVendorReconciliationItem[]
}) {
  const revisionsList = overrides?.revisions ?? [sampleRevision]
  mockedApi.get.mockImplementation((url: string) => {
    const p2Result = resolveP2DefaultGet(url, overrides)
    if (p2Result) return p2Result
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
        <MaaSAdminWorkspace canRead />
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
    const pricePublishProofSpy = vi
      .fn()
      .mockResolvedValue('proof_price_pub_01')

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          canReadBilling
          canWriteBilling
          canPublishBilling
          requestPricePublishProof={pricePublishProofSpy}
        />
      </QueryClientProvider>
    )

    expect(await screen.findByText('OpenAI GPT')).toBeInTheDocument()
    expect(screen.getByText('gpt-4o')).toBeInTheDocument()
    expect(await screen.findByText('gpt-4o-2024-11-20')).toBeInTheDocument()
    expect(screen.getByText('#5')).toBeInTheDocument()
    const pricingGate = await screen.findByTestId('maas-readiness-gate-pricing')
    expect(pricingGate).toHaveTextContent('Pricing')
    expect(pricingGate).toHaveTextContent('Pricing not ready')
    expect(
      screen.getByTestId('maas-readiness-blocking-reasons')
    ).toHaveTextContent('Pricing not ready')
    const scenarioRow = screen.getByTestId(
      'maas-readiness-scenario-chat:default'
    )
    expect(scenarioRow).toHaveTextContent('Route Ready')
    expect(scenarioRow).toHaveTextContent('Evidence Missing')
    expect(scenarioRow).toHaveTextContent(
      'Trusted verification evidence not ready'
    )
  })

  test('shows loading and error states for revisionsQuery instead of empty state', async () => {
    mockedApi.get.mockImplementation((url: string) => {
      const p2Result = resolveP2DefaultGet(url)
      if (p2Result) return p2Result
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

    const pricePublishProofSpy = vi
      .fn()
      .mockResolvedValue('proof_price_pub_01')

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          canReadBilling
          canWriteBilling
          canPublishBilling
          requestPricePublishProof={pricePublishProofSpy}
        />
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
      const p2Result = resolveP2DefaultGet(url)
      if (p2Result) return p2Result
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

    const pricePublishProofSpy = vi
      .fn()
      .mockResolvedValue('proof_price_pub_01')

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          canReadBilling
          canWriteBilling
          canPublishBilling
          requestPricePublishProof={pricePublishProofSpy}
        />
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

  test('clicking Publish Revision on a validated revision requests Step-Up MFA proof, sends X-Security-Proof, and displays server 409 pricing_not_ready', async () => {
    setupDefaultGets({
      revisions: [{ ...sampleRevision, lifecycle: 'validated' }],
    })
    const requestPublishProof = vi.fn().mockResolvedValue('proof_a07_token')
    mockedApi.post.mockRejectedValueOnce({
      response: {
        status: 409,
        data: {
          success: false,
          code: 'pricing_not_ready',
          message: 'Production pricing is not configured.',
        },
      },
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          requestPublishProof={requestPublishProof}
        />
      </QueryClientProvider>
    )

    const publishBtn = await screen.findByRole('button', {
      name: /Publish Revision/i,
    })
    expect(publishBtn).not.toBeDisabled()
    fireEvent.click(publishBtn)

    await waitFor(() => {
      expect(requestPublishProof).toHaveBeenCalledWith({
        revision_id: 'rev_v1',
      })
    })

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/admin/model-revisions/rev_v1/publish',
        { expected_version: 3 },
        expect.objectContaining({
          skipErrorHandler: true,
          skipBusinessError: true,
          singleUseAuthorization: true,
          headers: { 'X-Security-Proof': 'proof_a07_token' },
        })
      )
    })

    const conflictAlert = await screen.findByTestId(
      'maas-publish-conflict-alert'
    )
    expect(conflictAlert).toHaveTextContent('409 pricing_not_ready')
    expect(conflictAlert).toHaveTextContent(
      'Production pricing is not configured.'
    )
  })

  test('cancelling Step-Up MFA proof during Publish Revision does not call A07 publish endpoint', async () => {
    setupDefaultGets({
      revisions: [{ ...sampleRevision, lifecycle: 'validated' }],
    })
    const requestPublishProof = vi.fn().mockResolvedValue(null)

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          requestPublishProof={requestPublishProof}
        />
      </QueryClientProvider>
    )

    const publishBtn = await screen.findByRole('button', {
      name: /Publish Revision/i,
    })
    fireEvent.click(publishBtn)

    await waitFor(() => {
      expect(requestPublishProof).toHaveBeenCalledWith({
        revision_id: 'rev_v1',
      })
    })
    expect(mockedApi.post).not.toHaveBeenCalled()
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

    const pricePublishProofSpy = vi
      .fn()
      .mockResolvedValue('proof_price_pub_01')

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          canReadBilling
          canWriteBilling
          canPublishBilling
          requestPricePublishProof={pricePublishProofSpy}
        />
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
      const p2Result = resolveP2DefaultGet(url)
      if (p2Result) return p2Result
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

    const pricePublishProofSpy = vi
      .fn()
      .mockResolvedValue('proof_price_pub_01')

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          canReadBilling
          canWriteBilling
          canPublishBilling
          requestPricePublishProof={pricePublishProofSpy}
        />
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

    const pricePublishProofSpy = vi
      .fn()
      .mockResolvedValue('proof_price_pub_01')

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          canReadBilling
          canWriteBilling
          canPublishBilling
          requestPricePublishProof={pricePublishProofSpy}
        />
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

    const pricePublishProofSpy = vi
      .fn()
      .mockResolvedValue('proof_price_pub_01')

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          canReadBilling
          canWriteBilling
          canPublishBilling
          requestPricePublishProof={pricePublishProofSpy}
        />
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

    const pricePublishProofSpy = vi
      .fn()
      .mockResolvedValue('proof_price_pub_01')

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          canReadBilling
          canWriteBilling
          canPublishBilling
          requestPricePublishProof={pricePublishProofSpy}
        />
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

    const pricePublishProofSpy = vi
      .fn()
      .mockResolvedValue('proof_price_pub_01')

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          canReadBilling
          canWriteBilling
          canPublishBilling
          requestPricePublishProof={pricePublishProofSpy}
        />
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
    const pricePublishProofSpy = vi
      .fn()
      .mockResolvedValue('proof_price_pub_01')

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          canReadBilling
          canWriteBilling
          canPublishBilling
          requestPricePublishProof={pricePublishProofSpy}
        />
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

    const pricePublishProofSpy = vi
      .fn()
      .mockResolvedValue('proof_price_pub_01')

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          canReadBilling
          canWriteBilling
          canPublishBilling
          requestPricePublishProof={pricePublishProofSpy}
        />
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
      const p2Result = resolveP2DefaultGet(url)
      if (p2Result) return p2Result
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

    const pricePublishProofSpy = vi
      .fn()
      .mockResolvedValue('proof_price_pub_01')

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          canReadBilling
          canWriteBilling
          canPublishBilling
          requestPricePublishProof={pricePublishProofSpy}
        />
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

    const pricePublishProofSpy = vi
      .fn()
      .mockResolvedValue('proof_price_pub_01')

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          canReadBilling
          canWriteBilling
          canPublishBilling
          requestPricePublishProof={pricePublishProofSpy}
        />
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

  test('edits sale_price_revision_id on revision and cost_price_revision_id, subsidy_approved, max_cost_per_operation on binding', async () => {
    mockedApi.patch
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: {
            ...sampleRevision,
            sale_price_revision_id: 501,
            version: 4,
          },
        },
      })
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: {
            ...sampleBinding,
            cost_price_revision_id: 502,
            subsidy_approved: 1,
            max_cost_per_operation: 25000,
            version: 2,
          },
        },
      })

    const pricePublishProofSpy = vi
      .fn()
      .mockResolvedValue('proof_price_pub_01')

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          canReadBilling
          canWriteBilling
          canPublishBilling
          requestPricePublishProof={pricePublishProofSpy}
        />
      </QueryClientProvider>
    )

    fireEvent.click(await screen.findByRole('button', { name: /Edit Schema/i }))
    fireEvent.change(await screen.findByLabelText('Sale Price Revision ID'), {
      target: { value: '501' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Save Schema' }))

    await waitFor(() => {
      expect(mockedApi.patch).toHaveBeenCalledWith(
        '/api/maas/v1/admin/model-revisions/rev_v1',
        expect.objectContaining({
          sale_price_revision_id: 501,
          expected_version: 3,
        }),
        expect.any(Object)
      )
    })

    expect(await screen.findByText('gpt-4o-2024-11-20')).toBeInTheDocument()
    const editButtons = screen.getAllByRole('button', { name: 'Edit' })
    fireEvent.click(editButtons[2])
    fireEvent.change(await screen.findByLabelText('Cost Price Revision ID'), {
      target: { value: '502' },
    })
    fireEvent.change(
      screen.getByLabelText('Max Cost Per Operation (Quota)'),
      { target: { value: '25000' } }
    )
    fireEvent.click(
      screen.getByRole('checkbox', {
        name: 'Subsidy Approved (allow negative margin)',
      })
    )
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => {
      expect(mockedApi.patch).toHaveBeenCalledWith(
        '/api/maas/v1/admin/endpoint-bindings/bnd_01',
        expect.objectContaining({
          cost_price_revision_id: 502,
          max_cost_per_operation: 25000,
          subsidy_approved: 1,
          expected_version: 1,
        }),
        expect.any(Object)
      )
    })
  })

  test('manages price revisions (filter, create, publish) and runs anti-inversion check with failing probe details', async () => {
    mockedApi.post
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: {
            ...sampleSalePriceRevision,
            id: 503,
            public_id: 'prc_sale_v2',
            revision: 'v2',
          },
        },
      })
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: {
            ...sampleSalePriceRevision,
            status: 'published',
            version: 2,
          },
        },
      })
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: {
            passed: false,
            subsidy_bypassed: false,
            sale_revision_id: 'prc_sale_v1',
            cost_revision_id: 'prc_cost_v1',
            scenarios: [
              {
                name: 'small_balanced',
                prompt_tokens: 1000,
                completion_tokens: 500,
                sale_quota: 100,
                cost_quota: 250,
                margin_quota: -150,
                sale_tier: 'default',
                cost_tier: 'default',
                inverted: true,
              },
            ],
            inversions: [
              {
                name: 'small_balanced',
                prompt_tokens: 1000,
                completion_tokens: 500,
                sale_quota: 100,
                cost_quota: 250,
                margin_quota: -150,
                sale_tier: 'default',
                cost_tier: 'default',
                inverted: true,
              },
            ],
          },
        },
      })

    const pricePublishProofSpy = vi
      .fn()
      .mockResolvedValue('proof_price_pub_01')

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          canReadBilling
          canWriteBilling
          canPublishBilling
          requestPricePublishProof={pricePublishProofSpy}
        />
      </QueryClientProvider>
    )

    fireEvent.click(
      await screen.findByRole('tab', { name: /Pricing & Anti-Inversion/i })
    )

    expect(await screen.findByText('prc_sale_v1')).toBeInTheDocument()
    expect(screen.getByText('prc_cost_v1')).toBeInTheDocument()

    // Filter by kind
    fireEvent.change(screen.getByLabelText('Filter by Kind'), {
      target: { value: 'sale' },
    })
    await waitFor(() => {
      expect(mockedApi.get).toHaveBeenCalledWith(
        '/api/maas/v1/admin/price-revisions',
        expect.objectContaining({
          params: { page: 1, size: 20, kind: 'sale' },
        })
      )
    })

    // Create price revision
    fireEvent.click(
      screen.getByRole('button', { name: /Create Price Revision/i })
    )
    fireEvent.change(await screen.findByLabelText('Target ID'), {
      target: { value: '100' },
    })
    fireEvent.change(screen.getByLabelText('Revision'), {
      target: { value: 'v2' },
    })
    fireEvent.change(screen.getByLabelText('Billing Expression'), {
      target: { value: 'P * 10 + C * 30' },
    })
    const createSubmit = screen
      .getAllByRole('button', { name: /Create Price Revision/i })
      .at(-1)
    fireEvent.click(createSubmit as HTMLElement)

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/admin/price-revisions',
        expect.objectContaining({
          kind: 'sale',
          target_type: 'model_revision',
          target_id: 100,
          revision: 'v2',
          expression: 'P * 10 + C * 30',
        }),
        expect.any(Object)
      )
    })

    // Publish draft price revision (Step-Up MFA proof required)
    const publishButtons = screen.getAllByRole('button', { name: /^Publish$/i })
    expect(publishButtons[0]).not.toBeDisabled()
    expect(publishButtons[1]).toBeDisabled() // already published
    fireEvent.click(publishButtons[0])

    await waitFor(() => {
      expect(pricePublishProofSpy).toHaveBeenCalledWith({
        price_revision_id: 'prc_sale_v1',
      })
    })
    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/admin/price-revisions/prc_sale_v1/publish',
        { expected_version: 1 },
        expect.objectContaining({
          headers: { 'X-Security-Proof': 'proof_price_pub_01' },
          singleUseAuthorization: true,
        })
      )
    })

    // Anti-inversion check dialog
    fireEvent.click(
      screen.getByRole('button', { name: /Anti-Inversion Check/i })
    )
    fireEvent.change(
      await screen.findByLabelText('Sale Price Revision Public ID'),
      { target: { value: 'prc_sale_v1' } }
    )
    fireEvent.change(screen.getByLabelText('Cost Price Revision Public ID'), {
      target: { value: 'prc_cost_v1' },
    })
    fireEvent.click(screen.getByRole('button', { name: /Run Check/i }))

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/admin/price-revisions/anti-inversion-check',
        {
          sale_price_revision_id: 'prc_sale_v1',
          cost_price_revision_id: 'prc_cost_v1',
        },
        expect.any(Object)
      )
    })

    expect(
      await screen.findByTestId('maas-anti-inversion-result')
    ).toHaveTextContent('Price Inversion Detected')
    expect(screen.getByTestId('maas-anti-inversion-probes')).toHaveTextContent(
      'small_balanced'
    )
  })

  test('renders commercial watchdogs: negative margin alerts, reconciliation drift, stuck payments, and outbox replay', async () => {
    setupDefaultGets({
      marginSummary: {
        ...sampleMarginSummary,
        total_sale_quota: 10000,
        total_cost_quota: 12000,
        total_margin_quota: -2000,
        negative_margin_items: [
          {
            organization_id: 10,
            catalog_model_id: 1,
            requested_model: 'gpt-4o',
            sale_quota: 10000,
            cost_quota: 12000,
            adjustment_quota: 0,
            gross_margin_quota: -2000,
            margin_rate: -0.2,
            negative_margin: true,
            record_count: 5,
          },
        ],
      },
      stuckPayments: [sampleStuckPayment],
    })

    mockedApi.post
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: {
            results: [
              {
                account_id: 1,
                organization_id: 10,
                expected_available: 5000,
                actual_available: 6000,
                expected_reserved: 0,
                actual_reserved: 0,
                available_drift: 1000,
                reserved_drift: 0,
                drifted: true,
                account_frozen: true,
                freeze_reason: 'ledger_drift_detected',
                ledger_entry_count: 12,
              },
            ],
          },
        },
      })
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: {
            id: 42,
            event_key: 'evt_42',
            aggregate_type: 'operation',
            aggregate_id: 99,
            event_type: 'operation.settled',
            destination: 'internal',
            payload: '{}',
            state: 'pending',
            attempts: 0,
            max_attempts: 10,
            next_run_at: 1700000100,
            lease_version: 2,
            last_error: '',
            created_at: 1700000000,
            updated_at: 1700000100,
          },
        },
      })

    const pricePublishProofSpy = vi
      .fn()
      .mockResolvedValue('proof_price_pub_01')

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          canReadBilling
          canWriteBilling
          canPublishBilling
          requestPricePublishProof={pricePublishProofSpy}
        />
      </QueryClientProvider>
    )

    fireEvent.click(
      await screen.findByRole('tab', { name: /Deposits & Operations/i })
    )

    // Negative margin alert
    const negAlert = await screen.findByTestId('maas-negative-margin-alert')
    expect(negAlert).toHaveTextContent('Negative Margin Detected')
    expect(negAlert).toHaveTextContent('gpt-4o')

    // Stuck payments table
    expect(await screen.findByText('ord_stuck_99')).toBeInTheDocument()
    expect(screen.getByText('stripe')).toBeInTheDocument()

    // Reconciliation watchdog
    fireEvent.click(
      screen.getByRole('button', {
        name: /Run Ledger Reconciliation Watchdog/i,
      })
    )
    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/admin/billing/reconcile',
        {},
        expect.any(Object)
      )
    })
    const reconcilePanel = await screen.findByTestId(
      'maas-reconciliation-results'
    )
    expect(reconcilePanel).toHaveTextContent('Checked 1 accounts')
    expect(reconcilePanel).toHaveTextContent('Available Drift: 1,000')
    expect(reconcilePanel).toHaveTextContent('Reserved Drift: 0')
    expect(reconcilePanel).toHaveTextContent('ledger_drift_detected')

    // Dead-letter outbox replay
    fireEvent.change(screen.getByLabelText('Dead-Letter Outbox Event ID'), {
      target: { value: '42' },
    })
    fireEvent.click(
      screen.getByRole('button', { name: /Replay Outbox Event/i })
    )
    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/admin/outbox/42/replay',
        {},
        expect.any(Object)
      )
    })
  })

  test('exposes numeric DB IDs, allows validated revision pricing-only edit, clears price/cost fields to 0, records admin org deposit, and closes dialogs on 409 version_conflict', async () => {
    const validatedRevision: AdminModelRevision = {
      ...sampleRevision,
      id: 100,
      public_id: 'rev_v1',
      lifecycle: 'validated',
      sale_price_revision_id: 501,
      version: 5,
    }
    const pricedBinding: AdminEndpointBinding = {
      ...sampleBinding,
      id: 200,
      public_id: 'bnd_01',
      cost_price_revision_id: 502,
      max_cost_per_operation: 15000,
      version: 4,
    }

    mockedApi.get.mockImplementation((url: string) => {
      const p2Result = resolveP2DefaultGet(url)
      if (p2Result) return p2Result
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
            data: { items: [validatedRevision], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url.endsWith('/bindings')) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [pricedBinding], total: 1, page: 1, size: 20 },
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
          data: { ...validatedRevision, sale_price_revision_id: 0, version: 6 },
        },
      })
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: {
            ...pricedBinding,
            cost_price_revision_id: 0,
            max_cost_per_operation: 0,
            version: 5,
          },
        },
      })
      .mockRejectedValueOnce({
        response: {
          status: 409,
          data: { success: false, code: 'version_conflict', message: 'stale' },
        },
      })

    mockedApi.post.mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          id: 90,
          public_id: 'bop_admin_dep_1',
          business_key: 'dep_admin_01',
          state: 'applied',
        },
      },
    })

    const orgDepositProofSpy = vi.fn().mockResolvedValue('proof_org_dep_01')

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          canReadBilling
          canWriteBilling
          canPublishBilling
          requestOrgDepositProof={orgDepositProofSpy}
        />
      </QueryClientProvider>
    )
    expect(await screen.findByText('#100')).toBeInTheDocument()
    expect(screen.getByText('rev_v1')).toBeInTheDocument()
    expect(await screen.findByText('#200')).toBeInTheDocument()
    expect(screen.getByText('bnd_01')).toBeInTheDocument()

    // Validated revision: Edit Pricing keeps capability_schema read-only and sends ONLY sale_price_revision_id + expected_version (clearing to 0)
    fireEvent.click(
      await screen.findByRole('button', { name: /Edit Pricing/i })
    )
    const schemaTextarea = await screen.findByLabelText(
      'Capability Schema (JSON)'
    )
    expect(schemaTextarea).toHaveAttribute('readonly')
    const saleSelect = screen.getByLabelText('Sale Price Revision ID')
    fireEvent.change(saleSelect, { target: { value: '0' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => {
      expect(mockedApi.patch).toHaveBeenCalledWith(
        '/api/maas/v1/admin/model-revisions/rev_v1',
        {
          sale_price_revision_id: 0,
          expected_version: 5,
        },
        expect.any(Object)
      )
    })
    const firstPatchBody = mockedApi.patch.mock.calls[0]?.[1] as Record<
      string,
      unknown
    >
    expect(firstPatchBody.capability_schema).toBeUndefined()

    // Binding: clearing cost_price_revision_id and max_cost_per_operation sends 0
    expect(await screen.findByText('gpt-4o-2024-11-20')).toBeInTheDocument()
    const editButtons = screen.getAllByRole('button', { name: 'Edit' })
    fireEvent.click(editButtons[2])
    const costSelect = await screen.findByLabelText('Cost Price Revision ID')
    fireEvent.change(costSelect, { target: { value: '0' } })
    const maxCostInput = screen.getByLabelText('Max Cost Per Operation (Quota)')
    fireEvent.change(maxCostInput, { target: { value: '' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => {
      expect(mockedApi.patch).toHaveBeenCalledWith(
        '/api/maas/v1/admin/endpoint-bindings/bnd_01',
        expect.objectContaining({
          cost_price_revision_id: 0,
          max_cost_per_operation: 0,
          expected_version: 4,
        }),
        expect.any(Object)
      )
    })

    // 409 version_conflict on edit dialog closes the dialog automatically
    fireEvent.click(editButtons[0])
    await screen.findByLabelText('Developer Key')
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))
    await waitFor(() => {
      expect(screen.queryByLabelText('Developer Key')).not.toBeInTheDocument()
    })

    // Verify numeric DB ID in Pricing tab
    fireEvent.click(
      screen.getByRole('tab', { name: /Pricing & Anti-Inversion/i })
    )
    expect(await screen.findByText('#501')).toBeInTheDocument()
    expect(screen.getByText('prc_sale_v1')).toBeInTheDocument()

    // Admin Record Org Deposit dialog in Operations tab
    fireEvent.click(screen.getByRole('tab', { name: /Deposits & Operations/i }))
    fireEvent.click(
      await screen.findByRole('button', { name: /Record Org Deposit/i })
    )
    fireEvent.change(await screen.findByLabelText('Organization Public ID'), {
      target: { value: 'org_alpha' },
    })
    fireEvent.change(screen.getByLabelText('Business Key'), {
      target: { value: 'dep_admin_01' },
    })
    fireEvent.change(screen.getByLabelText('Amount (Quota)'), {
      target: { value: '300000' },
    })
    fireEvent.change(screen.getByLabelText('Charge Reference (Optional)'), {
      target: { value: 'inv_admin_99' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Confirm Deposit' }))

    await waitFor(() => {
      expect(orgDepositProofSpy).toHaveBeenCalledWith({
        organization_id: 'org_alpha',
        amount_quota: 300000,
      })
    })
    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/admin/organizations/org_alpha/billing/deposits',
        {
          business_key: 'dep_admin_01',
          amount_quota: 300000,
          charge_ref: 'inv_admin_99',
        },
        expect.objectContaining({
          headers: { 'X-Security-Proof': 'proof_org_dep_01' },
          singleUseAuthorization: true,
        })
      )
    })
  })

  test('gates billing queries and actions behind maas.billing permissions even when catalog write/publish is granted', async () => {
    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canRead canWrite canPublish />
      </QueryClientProvider>
    )

    expect(await screen.findByText('OpenAI GPT')).toBeInTheDocument()

    fireEvent.click(
      screen.getByRole('tab', { name: /Pricing & Anti-Inversion/i })
    )
    expect(
      await screen.findByTestId('maas-admin-billing-readonly-notice')
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /Create Price Revision/i })
    ).toBeDisabled()
    expect(
      screen.getByRole('button', { name: /Anti-Inversion Check/i })
    ).toBeDisabled()

    fireEvent.click(screen.getByRole('tab', { name: /Deposits & Operations/i }))
    expect(
      await screen.findByTestId('maas-admin-margin-readonly-notice')
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /Record Org Deposit/i })
    ).toBeDisabled()
    expect(
      screen.getByRole('button', {
        name: /Run Ledger Reconciliation Watchdog/i,
      })
    ).toBeDisabled()

    expect(mockedApi.get).not.toHaveBeenCalledWith(
      '/api/maas/v1/admin/price-revisions',
      expect.anything()
    )
    expect(mockedApi.get).not.toHaveBeenCalledWith(
      '/api/maas/v1/admin/billing/margin-summary',
      expect.anything()
    )
    expect(mockedApi.get).not.toHaveBeenCalledWith(
      '/api/maas/v1/admin/billing/stuck-payments',
      expect.anything()
    )
    expect(mockedApi.get).not.toHaveBeenCalledWith(
      '/api/maas/v1/admin/organizations',
      expect.anything()
    )
  })

  test('disables subsidy_approved for canWrite-only editors and omits untouched subsidy_approved from binding PATCH payload', async () => {
    const subsidizedBinding: AdminEndpointBinding = {
      ...sampleBinding,
      subsidy_approved: 1,
      version: 3,
    }
    mockedApi.get.mockImplementation((url: string) => {
      const p2Result = resolveP2DefaultGet(url)
      if (p2Result) return p2Result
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
            data: { items: [subsidizedBinding], total: 1, page: 1, size: 20 },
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
    mockedApi.patch.mockResolvedValueOnce({
      data: {
        success: true,
        data: { ...subsidizedBinding, upstream_model: 'gpt-4o-updated', version: 4 },
      },
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canRead canWrite canPublish={false} canReadBilling />
      </QueryClientProvider>
    )

    expect(await screen.findByText('gpt-4o-2024-11-20')).toBeInTheDocument()
    const editButtons = screen.getAllByRole('button', { name: 'Edit' })
    fireEvent.click(editButtons[2])

    const subsidyCheckbox = await screen.findByRole('checkbox', {
      name: 'Subsidy Approved (allow negative margin)',
    })
    expect(subsidyCheckbox).toHaveAttribute('aria-disabled', 'true')

    fireEvent.change(screen.getByLabelText('Upstream Model'), {
      target: { value: 'gpt-4o-updated' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => {
      expect(mockedApi.patch).toHaveBeenCalledWith(
        '/api/maas/v1/admin/endpoint-bindings/bnd_01',
        expect.objectContaining({
          upstream_model: 'gpt-4o-updated',
          expected_version: 3,
        }),
        expect.any(Object)
      )
    })
    const patchBody = mockedApi.patch.mock.calls[0]?.[1] as Record<
      string,
      unknown
    >
    expect(patchBody.subsidy_approved).toBeUndefined()
  })

  test('keeps selectedModel stable across catalog model pagination and fetches size=100 products for Create Catalog Model', async () => {
    const page2Model: AdminCatalogModel = {
      ...sampleModel,
      id: 11,
      public_id: 'mdl_page_2',
      public_model_id: 'gpt-4.1',
      preview_revision_id: 0,
    }
    const extraProduct: AdminModelProduct = {
      ...sampleProduct,
      id: 25,
      public_id: 'prod_extra',
      product_key: 'extra-family',
      name: 'Extra Family',
    }
    mockedApi.get.mockImplementation(
      (url: string, config?: { params?: Record<string, unknown> }) => {
        const p2Result = resolveP2DefaultGet(url)
        if (p2Result) return p2Result
        if (url === '/api/maas/v1/admin/model-products') {
          const isAllOptions = config?.params?.size === 100
          return Promise.resolve({
            data: {
              success: true,
              data: {
                items: isAllOptions
                  ? [sampleProduct, extraProduct]
                  : [sampleProduct],
                total: 25,
                page: Number(config?.params?.page ?? 1),
                size: Number(config?.params?.size ?? 20),
              },
            },
          })
        }
        if (url === '/api/maas/v1/admin/catalog-models') {
          const page = Number(config?.params?.page ?? 1)
          return Promise.resolve({
            data: {
              success: true,
              data: {
                items: page === 2 ? [page2Model] : [sampleModel],
                total: 25,
                page,
                size: 20,
              },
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
          return Promise.resolve({
            data: { success: true, data: sampleReadiness },
          })
        }
        return Promise.reject(new Error(`Unexpected GET ${url}`))
      }
    )

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canRead canWrite canPublish />
      </QueryClientProvider>
    )

    // Initially on page 1: sampleModel is selected and sampleRevision shows Clear Preview
    expect(
      await screen.findByRole('button', { name: /Clear Preview/i })
    ).toBeInTheDocument()

    // Paginate Catalog Models to page 2 (sampleModel is no longer in page 2 items)
    const modelsPagination = screen.getByTestId('maas-models-pagination')
    const nextBtn = modelsPagination.querySelectorAll('button')[1]
    fireEvent.click(nextBtn)

    expect(await screen.findByText('gpt-4.1')).toBeInTheDocument()
    // selectedModel stays stable so Clear Preview button remains rendered
    expect(
      screen.getByRole('button', { name: /Clear Preview/i })
    ).toBeInTheDocument()

    // Create Catalog Model dropdown includes product from size=100 query
    fireEvent.click(
      screen.getByRole('button', { name: /Create Catalog Model/i })
    )
    const productSelect = await screen.findByLabelText('Product')
    expect(productSelect).toHaveTextContent('Extra Family (extra-family)')
  })

  test('supports optional cost_price_revision_id when creating an endpoint binding and decouples Anti-Inversion dropdowns by target_type and dialog reset', async () => {
    const publishedSale: AdminPriceRevision = {
      ...sampleSalePriceRevision,
      id: 601,
      public_id: 'prc_sale_pub',
      kind: 'sale',
      target_type: 'model_revision',
      status: 'published',
    }
    const mismatchedSaleOnBinding: AdminPriceRevision = {
      ...sampleSalePriceRevision,
      id: 602,
      public_id: 'prc_sale_wrong_target',
      kind: 'sale',
      target_type: 'endpoint_binding',
      status: 'published',
    }
    const publishedCost: AdminPriceRevision = {
      ...sampleCostPriceRevision,
      id: 603,
      public_id: 'prc_cost_pub',
      kind: 'cost',
      target_type: 'endpoint_binding',
      status: 'published',
    }
    const mismatchedCostOnRevision: AdminPriceRevision = {
      ...sampleCostPriceRevision,
      id: 604,
      public_id: 'prc_cost_wrong_target',
      kind: 'cost',
      target_type: 'model_revision',
      status: 'published',
    }

    setupDefaultGets({
      priceRevisions: [
        publishedSale,
        mismatchedSaleOnBinding,
        publishedCost,
        mismatchedCostOnRevision,
      ],
    })
    mockedApi.post.mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          ...sampleBinding,
          id: 205,
          public_id: 'bnd_with_cost',
          cost_price_revision_id: 603,
        },
      },
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          canReadBilling
          canWriteBilling
          canPublishBilling
        />
      </QueryClientProvider>
    )

    // 1. Add Endpoint Binding with published endpoint_binding cost price revision
    fireEvent.click(
      await screen.findByRole('button', { name: /Add Endpoint Binding/i })
    )
    const costSelect = await screen.findByLabelText('Cost Price Revision ID')
    expect(costSelect).toHaveTextContent('prc_cost_pub')
    expect(costSelect).not.toHaveTextContent('prc_cost_wrong_target')

    fireEvent.change(screen.getByLabelText('Channel ID'), {
      target: { value: '7' },
    })
    fireEvent.change(screen.getByLabelText('Upstream Model'), {
      target: { value: 'gpt-4o-costed' },
    })
    fireEvent.change(costSelect, { target: { value: '603' } })

    const submitBindingBtn = screen
      .getAllByRole('button', { name: /Add Endpoint Binding/i })
      .at(-1)
    fireEvent.click(submitBindingBtn as HTMLElement)

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/admin/model-revisions/rev_v1/bindings',
        {
          channel_id: 7,
          upstream_model: 'gpt-4o-costed',
          protocol: 'openai',
          operation_scenarios: [{ operation: 'chat', scenario: 'default' }],
          cost_price_revision_id: 603,
        },
        expect.any(Object)
      )
    })

    // 2. Switch to Pricing tab and filter price table to 'sale' only — Anti-Inversion dropdowns still show both published sale & cost filtered by target_type
    fireEvent.click(
      screen.getByRole('tab', { name: /Pricing & Anti-Inversion/i })
    )
    fireEvent.change(await screen.findByLabelText('Filter by Kind'), {
      target: { value: 'sale' },
    })
    fireEvent.click(
      screen.getByRole('button', { name: /Anti-Inversion Check/i })
    )

    const salePicker = await screen.findByLabelText(
      'Published Sale Price Revision'
    )
    const costPicker = screen.getByLabelText('Published Cost Price Revision')
    expect(salePicker).toHaveTextContent('prc_sale_pub')
    expect(salePicker).not.toHaveTextContent('prc_sale_wrong_target')
    expect(costPicker).toHaveTextContent('prc_cost_pub')
    expect(costPicker).not.toHaveTextContent('prc_cost_wrong_target')

    // Change input to custom value, close dialog, reopen -> values reset to default instead of stale custom value
    fireEvent.change(screen.getByLabelText('Sale Price Revision Public ID'), {
      target: { value: 'prc_stale_custom' },
    })
    fireEvent.click(screen.getAllByRole('button', { name: 'Close' })[0])

    fireEvent.click(
      screen.getByRole('button', { name: /Anti-Inversion Check/i })
    )
    expect(
      await screen.findByLabelText('Sale Price Revision Public ID')
    ).toHaveValue('prc_sale_pub')
  })

  test('loads Channel Picker in Add Endpoint Binding dialog, populates Channel ID, and preserves manual fallback', async () => {
    mockedApi.post.mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          ...sampleBinding,
          id: 210,
          public_id: 'bnd_picker_01',
          channel_id: 12,
          upstream_model: 'gpt-image-1',
        },
      },
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canRead canWrite canPublish />
      </QueryClientProvider>
    )

    fireEvent.click(
      await screen.findByRole('button', { name: /Add Endpoint Binding/i })
    )

    const channelPicker = await screen.findByLabelText('Channel Picker')
    await waitFor(() => {
      expect(channelPicker).toHaveTextContent('#5 — OpenAI Primary')
      expect(channelPicker).toHaveTextContent('#12 — Image Relay Pool')
    })

    fireEvent.change(channelPicker, { target: { value: '12' } })
    const channelIdInput = screen.getByLabelText('Channel ID')
    expect(channelIdInput).toHaveValue(12)

    // Manual numeric input fallback overrides picker value cleanly
    fireEvent.change(channelIdInput, { target: { value: '99' } })
    expect(channelIdInput).toHaveValue(99)
    expect(channelPicker).toHaveValue('')

    // Re-select from picker and submit
    fireEvent.change(channelPicker, { target: { value: '12' } })
    fireEvent.change(screen.getByLabelText('Upstream Model'), {
      target: { value: 'gpt-image-1' },
    })

    const submitBindingBtn = screen
      .getAllByRole('button', { name: /Add Endpoint Binding/i })
      .at(-1)
    fireEvent.click(submitBindingBtn as HTMLElement)

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/admin/model-revisions/rev_v1/bindings',
        expect.objectContaining({
          channel_id: 12,
          upstream_model: 'gpt-image-1',
        }),
        expect.any(Object)
      )
    })
  })

  test('loads Organization Picker in Record Org Deposit dialog, fills org public ID, and preserves manual fallback', async () => {
    mockedApi.post.mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          id: 95,
          public_id: 'bop_picker_dep_1',
          business_key: 'dep_picker_01',
          state: 'applied',
        },
      },
    })
    const orgDepositProofSpy = vi.fn().mockResolvedValue('proof_org_picker_01')

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          canReadBilling
          canWriteBilling
          canPublishBilling
          requestOrgDepositProof={orgDepositProofSpy}
        />
      </QueryClientProvider>
    )

    fireEvent.click(
      await screen.findByRole('tab', { name: /Deposits & Operations/i })
    )
    fireEvent.click(
      await screen.findByRole('button', { name: /Record Org Deposit/i })
    )

    const orgPicker = await screen.findByLabelText('Organization Picker')
    await waitFor(() => {
      expect(orgPicker).toHaveTextContent('Alpha Labs (org_alpha)')
      expect(orgPicker).toHaveTextContent('Beta Studio (org_beta)')
    })

    fireEvent.change(orgPicker, { target: { value: 'org_beta' } })
    const orgIdInput = screen.getByLabelText('Organization Public ID')
    expect(orgIdInput).toHaveValue('org_beta')

    // Manual org_... input fallback still works
    fireEvent.change(orgIdInput, { target: { value: 'org_custom_99' } })
    expect(orgIdInput).toHaveValue('org_custom_99')
    expect(orgPicker).toHaveValue('')

    fireEvent.change(screen.getByLabelText('Business Key'), {
      target: { value: 'dep_picker_01' },
    })
    fireEvent.change(screen.getByLabelText('Amount (Quota)'), {
      target: { value: '120000' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Confirm Deposit' }))

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/admin/organizations/org_custom_99/billing/deposits',
        {
          business_key: 'dep_picker_01',
          amount_quota: 120000,
        },
        expect.objectContaining({
          headers: { 'X-Security-Proof': 'proof_org_picker_01' },
          singleUseAuthorization: true,
        })
      )
    })
  })

  test('defaults canRead to false (fail-closed) and lets billing-only admins land on pricing without calling catalog endpoints', async () => {
    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canReadBilling canWriteBilling />
      </QueryClientProvider>
    )

    // Billing-only admin lands directly on the Pricing tab
    expect(await screen.findByText('prc_sale_v1')).toBeInTheDocument()

    // Catalog endpoints must NOT be called when canRead is omitted/false
    const calledUrls = mockedApi.get.mock.calls.map((call) => call[0])
    expect(calledUrls).not.toContain('/api/maas/v1/admin/model-products')
    expect(calledUrls).not.toContain('/api/maas/v1/admin/catalog-models')
    expect(calledUrls).not.toContain('/api/maas/v1/admin/channels')

    // Switching to Catalog tab shows Restricted Access notice inside the tab
    fireEvent.click(
      screen.getByRole('tab', { name: /Catalog & Bindings/i })
    )
    expect(
      await screen.findByTestId('maas-admin-catalog-readonly-notice')
    ).toBeInTheDocument()
  })

  test('renders catalog error state inside the catalog tab while keeping billing tabs accessible', async () => {
    mockedApi.get.mockImplementation((url: string) => {
      const p2Result = resolveP2DefaultGet(url)
      if (p2Result) return p2Result
      if (
        url === '/api/maas/v1/admin/model-products' ||
        url === '/api/maas/v1/admin/catalog-models'
      ) {
        return Promise.reject(new Error('Catalog 500'))
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canRead canReadBilling />
      </QueryClientProvider>
    )

    expect(
      await screen.findByText('Failed to load catalog governance')
    ).toBeInTheDocument()

    // Tabs shell remains visible so admin can still navigate to Pricing
    fireEvent.click(
      screen.getByRole('tab', { name: /Pricing & Anti-Inversion/i })
    )
    expect(await screen.findByText('prc_sale_v1')).toBeInTheDocument()
  })

  test('reconciles outcome-unknown operation with Step-Up MFA scope/context, X-Security-Proof, and conditional actual_duration_seconds', async () => {
    mockRequestVerification.mockResolvedValueOnce({
      proof_token: 'proof_reconcile_01',
      expires_at: 1700003600,
      method: '2fa',
      scope: 'maas.billing.operation.reconcile',
    })
    mockedApi.post.mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          id: 'op_unknown_42',
          operation_id: 42,
          organization_id: 1,
          project_id: 2,
          project_key_id: 3,
          operation_type: 'video.generate',
          scenario: 'text_to_video',
          requested_model: 'sora-2',
          execution_state: 'succeeded',
          delivery_state: 'ready',
          funding_state: 'settled',
          max_charge_quota: 500000,
          latency_ms: 12000,
          version: 4,
          created_at: 1700000000,
          updated_at: 1700000100,
        },
      },
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace
          canRead
          canWrite
          canPublish
          canReadBilling
          canWriteBilling
          canPublishBilling
        />
      </QueryClientProvider>
    )

    fireEvent.click(
      await screen.findByRole('tab', { name: /Deposits & Operations/i })
    )
    fireEvent.click(
      await screen.findByRole('button', { name: /Reconcile Operation/i })
    )

    // Default decision is confirm_failed_release: Actual Duration input is hidden
    expect(
      screen.queryByLabelText('Actual Duration (Seconds)')
    ).not.toBeInTheDocument()

    fireEvent.change(screen.getByLabelText('Operation Public ID'), {
      target: { value: 'op_unknown_42' },
    })
    fireEvent.change(screen.getByLabelText('Decision'), {
      target: { value: 'confirm_succeeded_settle' },
    })

    const durationInput = await screen.findByLabelText(
      'Actual Duration (Seconds)'
    )
    fireEvent.change(durationInput, { target: { value: '12' } })
    fireEvent.change(screen.getByLabelText('Evidence Note'), {
      target: { value: 'Verified output delivered in upstream console' },
    })

    fireEvent.click(
      screen.getByRole('button', { name: 'Confirm Reconciliation' })
    )

    await waitFor(() => {
      expect(mockRequestVerification).toHaveBeenCalledWith(
        expect.objectContaining({
          scope: 'maas.billing.operation.reconcile',
          context: {
            operation_id: 'op_unknown_42',
            decision: 'confirm_succeeded_settle',
          },
        })
      )
    })

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/admin/operations/op_unknown_42/reconcile-unknown',
        {
          decision: 'confirm_succeeded_settle',
          evidence_note: 'Verified output delivered in upstream console',
          actual_duration_seconds: 12,
        },
        expect.objectContaining({
          skipErrorHandler: true,
          skipBusinessError: true,
          singleUseAuthorization: true,
          headers: { 'X-Security-Proof': 'proof_reconcile_01' },
        })
      )
    })
  })

  test('cancelling Step-Up MFA proof during outcome-unknown reconciliation skips API call and enforces canWriteBilling gate', async () => {
    mockRequestVerification.mockResolvedValueOnce(null)

    const queryClient = createTestQueryClient()
    const { rerender } = render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canReadBilling canWriteBilling={false} />
      </QueryClientProvider>
    )

    fireEvent.click(
      await screen.findByRole('tab', { name: /Deposits & Operations/i })
    )
    expect(
      await screen.findByRole('button', { name: /Reconcile Operation/i })
    ).toBeDisabled()

    rerender(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canReadBilling canWriteBilling />
      </QueryClientProvider>
    )

    fireEvent.click(
      await screen.findByRole('button', { name: /Reconcile Operation/i })
    )
    fireEvent.change(screen.getByLabelText('Operation Public ID'), {
      target: { value: 'op_unknown_99' },
    })
    fireEvent.change(screen.getByLabelText('Evidence Note'), {
      target: { value: 'Supplier confirmed job failed before render' },
    })
    fireEvent.click(
      screen.getByRole('button', { name: 'Confirm Reconciliation' })
    )

    await waitFor(() => {
      expect(mockRequestVerification).toHaveBeenCalledWith(
        expect.objectContaining({
          scope: 'maas.billing.operation.reconcile',
          context: {
            operation_id: 'op_unknown_99',
            decision: 'confirm_failed_release',
          },
        })
      )
    })
    expect(mockedApi.post).not.toHaveBeenCalled()
  })

  test('seals a monthly statement using Organization Picker, period YYYY-MM, and UTC timezone', async () => {
    mockedApi.post.mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          id: 101,
          public_id: 'stmt_2026_04_alpha',
          organization_id: 1,
          period_key: '2026-04',
          currency: 'USD',
          statement_version: 1,
          business_timezone: 'UTC',
          status: 'sealed',
          replayed: false,
        },
      },
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canReadBilling canWriteBilling />
      </QueryClientProvider>
    )

    fireEvent.click(
      await screen.findByRole('tab', { name: /Deposits & Operations/i })
    )
    fireEvent.click(
      await screen.findByRole('button', { name: /Seal Monthly Statement/i })
    )

    const orgPicker = await screen.findByLabelText('Organization Picker')
    await waitFor(() => {
      expect(orgPicker).toHaveTextContent('Alpha Labs (org_alpha)')
    })
    fireEvent.change(orgPicker, { target: { value: 'org_alpha' } })
    expect(screen.getByLabelText('Organization Public ID')).toHaveValue(
      'org_alpha'
    )

    fireEvent.change(screen.getByLabelText('Period (YYYY-MM)'), {
      target: { value: '2026-04' },
    })
    expect(screen.getByLabelText('Business Timezone')).toHaveValue('UTC')

    fireEvent.click(screen.getByRole('button', { name: 'Confirm Seal' }))

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/admin/organizations/org_alpha/billing/statements/seal',
        {
          period_key: '2026-04',
          business_timezone: 'UTC',
        },
        expect.any(Object)
      )
    })
  })

  test('imports vendor batch JSON and approves a batch item with Step-Up MFA scope maas.billing.vendor.approve', async () => {
    mockedApi.post
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: sampleVendorBatch,
        },
      })
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: {
            ...sampleVendorItem,
            approval_status: 'approved',
            version: 3,
          },
        },
      })
    mockRequestVerification.mockResolvedValueOnce({
      proof_token: 'proof_vendor_approve_01',
      expires_at: 1700003600,
      method: '2fa',
      scope: 'maas.billing.vendor.approve',
    })

    const queryClient = createTestQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canReadBilling canWriteBilling />
      </QueryClientProvider>
    )

    fireEvent.click(
      await screen.findByRole('tab', { name: /Deposits & Operations/i })
    )

    // Batches table renders sample batch
    expect(await screen.findByText('vrb_2026_04_01')).toBeInTheDocument()

    // Import Batch JSON dialog validates invalid JSON first, then submits valid JSON
    fireEvent.click(screen.getByRole('button', { name: /Import Batch JSON/i }))
    const jsonTextarea = await screen.findByLabelText('Batch Payload (JSON)')
    fireEvent.change(jsonTextarea, { target: { value: '{not-valid-json' } })
    fireEvent.click(screen.getByRole('button', { name: 'Import Batch' }))
    expect(
      await screen.findByTestId('maas-vendor-import-error')
    ).toBeInTheDocument()

    const validPayload = {
      vendor_account: 'openai-prod',
      period_key: '2026-04',
      import_batch_key: 'batch_2026_04_001',
      items: [
        {
          line_key: 'line_001',
          vendor_amount_str: '2.50',
          vendor_cost_quota: 1250000,
        },
      ],
    }
    fireEvent.change(jsonTextarea, {
      target: { value: JSON.stringify(validPayload) },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Import Batch' }))

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/admin/vendor-reconciliation/batches',
        validPayload,
        expect.any(Object)
      )
    })

    // Inspect batch items and approve with Step-Up MFA
    fireEvent.click(screen.getByRole('button', { name: /Inspect Items/i }))
    expect(await screen.findByText('line_001')).toBeInTheDocument()

    fireEvent.change(screen.getByLabelText('Evidence Note (Optional)'), {
      target: { value: 'Confirmed against vendor invoice' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Approve' }))

    await waitFor(() => {
      expect(mockRequestVerification).toHaveBeenCalledWith(
        expect.objectContaining({
          scope: 'maas.billing.vendor.approve',
          context: {
            item_id: 'vri_line_001',
            decision: 'approve',
          },
        })
      )
    })

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/admin/vendor-reconciliation/items/vri_line_001/approve',
        {
          decision: 'approve',
          expected_version: 2,
          evidence_note: 'Confirmed against vendor invoice',
        },
        expect.objectContaining({
          skipErrorHandler: true,
          skipBusinessError: true,
          singleUseAuthorization: true,
          headers: { 'X-Security-Proof': 'proof_vendor_approve_01' },
        })
      )
    })
  })

  test('migrates legacy balance with Step-Up MFA scope maas.billing.migrate and enforces canWriteBilling gate', async () => {
    mockRequestVerification.mockResolvedValueOnce({
      proof_token: 'proof_migrate_01',
      expires_at: 1700003600,
      method: '2fa',
      scope: 'maas.billing.migrate',
    })
    mockedApi.post.mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          organization_id: 2,
          legacy_user_id: 1042,
          funding_source: 'legacy_grant',
          responsible_party: 'finance-ops',
          business_key: 'legacy_migrate_1042',
          billing_operation_id: 501,
          billing_op_public_id: 'bop_mig_01',
          amount_quota: 250000,
          currency: 'USD',
          available_after: 300000,
          replayed: false,
        },
      },
    })

    const queryClient = createTestQueryClient()
    const { rerender } = render(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canReadBilling canWriteBilling={false} />
      </QueryClientProvider>
    )

    fireEvent.click(
      await screen.findByRole('tab', { name: /Deposits & Operations/i })
    )
    expect(
      await screen.findByRole('button', { name: /Migrate Legacy Balance/i })
    ).toBeDisabled()

    rerender(
      <QueryClientProvider client={queryClient}>
        <MaaSAdminWorkspace canReadBilling canWriteBilling />
      </QueryClientProvider>
    )

    fireEvent.click(
      await screen.findByRole('button', { name: /Migrate Legacy Balance/i })
    )
    const orgPicker = await screen.findByLabelText('Organization Picker')
    await waitFor(() => {
      expect(orgPicker).toHaveTextContent('Beta Studio (org_beta)')
    })
    fireEvent.change(orgPicker, { target: { value: 'org_beta' } })
    fireEvent.change(screen.getByLabelText('Legacy User ID'), {
      target: { value: '1042' },
    })
    fireEvent.change(screen.getByLabelText('Amount (Quota)'), {
      target: { value: '250000' },
    })
    fireEvent.change(screen.getByLabelText('Funding Source'), {
      target: { value: 'legacy_grant' },
    })
    fireEvent.change(screen.getByLabelText('Responsible Party'), {
      target: { value: 'finance-ops' },
    })
    fireEvent.change(screen.getByLabelText('Reference Note (Optional)'), {
      target: { value: 'Ticket #402' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Confirm Migration' }))

    await waitFor(() => {
      expect(mockRequestVerification).toHaveBeenCalledWith(
        expect.objectContaining({
          scope: 'maas.billing.migrate',
          context: {
            organization_id: 'org_beta',
            amount_quota: 250000,
          },
        })
      )
    })

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/admin/organizations/org_beta/billing/migrate-legacy-balance',
        {
          legacy_user_id: 1042,
          amount_quota: 250000,
          funding_source: 'legacy_grant',
          responsible_party: 'finance-ops',
          reference_note: 'Ticket #402',
        },
        expect.objectContaining({
          skipErrorHandler: true,
          skipBusinessError: true,
          singleUseAuthorization: true,
          headers: { 'X-Security-Proof': 'proof_migrate_01' },
        })
      )
    })
  })
})
