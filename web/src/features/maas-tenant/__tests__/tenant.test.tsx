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

import { MaaSTenantProvider } from '../context'
import { MaaSTenantWorkspace } from '../index'
import type {
  MaaSOrganization,
  MaaSOrganizationDetail,
  MaaSOrganizationMember,
  MaaSProject,
  MaaSProjectDetail,
  MaaSProjectKey,
  MaaSProjectMember,
  MaaSProjectModelPolicy,
} from '../types'

vi.mock('@/lib/api', () => ({
  api: {
    get: vi.fn(),
    post: vi.fn(),
    patch: vi.fn(),
    put: vi.fn(),
    delete: vi.fn(),
  },
}))

const mockedApi = vi.mocked(api)

const orgAlpha: MaaSOrganization = {
  id: 1,
  public_id: 'org_alpha',
  name: 'Alpha Org',
  owner_user_id: 10,
  status: 'active',
  version: 1,
  created_at: 1700000000,
  updated_at: 1700000000,
}

const orgAlphaDetail: MaaSOrganizationDetail = {
  organization: orgAlpha,
  role: 'owner',
  permissions: {
    can_view: true,
    can_manage: true,
    can_transfer_ownership: true,
  },
}

const projectOne: MaaSProject = {
  id: 101,
  public_id: 'proj_one',
  organization_id: 1,
  name: 'Project One',
  status: 'active',
  policy_version: 2,
  version: 1,
  created_at: 1700000000,
  updated_at: 1700000000,
}

const projectOneDetail: MaaSProjectDetail = {
  organization: orgAlpha,
  project: projectOne,
  org_role: 'owner',
  project_role: 'admin',
  permissions: {
    can_view: true,
    can_manage: true,
    can_manage_keys: true,
    can_invoke: true,
  },
}

const projectTwo: MaaSProject = {
  id: 102,
  public_id: 'proj_two',
  organization_id: 1,
  name: 'Project Two',
  status: 'active',
  policy_version: 5,
  version: 1,
  created_at: 1700000000,
  updated_at: 1700000000,
}

const projectTwoDetail: MaaSProjectDetail = {
  organization: orgAlpha,
  project: projectTwo,
  org_role: 'owner',
  project_role: 'admin',
  permissions: {
    can_view: true,
    can_manage: true,
    can_manage_keys: true,
    can_invoke: true,
  },
}

const projectViewer: MaaSProject = {
  ...projectOne,
  public_id: 'proj_viewer',
  name: 'Viewer Project',
}

const projectViewerDetail: MaaSProjectDetail = {
  organization: orgAlpha,
  project: projectViewer,
  org_role: 'member',
  project_role: 'viewer',
  permissions: {
    can_view: true,
    can_manage: false,
    can_manage_keys: false,
    can_invoke: true,
  },
}

const keyOne: MaaSProjectKey = {
  public_id: 'key_one',
  organization_id: 1,
  project_id: 101,
  name: 'Primary Service Key',
  key_prefix: 'sk-maas_11223344',
  scopes: [],
  status: 'active',
  expires_at: 0,
  version: 3,
  created_by: 10,
  created_at: 1700000000,
  updated_at: 1700000000,
}

const keyTwo: MaaSProjectKey = {
  public_id: 'key_two',
  organization_id: 1,
  project_id: 102,
  name: 'Secondary Service Key',
  key_prefix: 'sk-maas_aabbccdd',
  scopes: [],
  status: 'active',
  expires_at: 1800000000,
  version: 1,
  created_by: 10,
  created_at: 1700000000,
  updated_at: 1700000000,
}

const policyOne: MaaSProjectModelPolicy = {
  model_id: 'mdl_gpt_preview',
  operation_scenarios: [{ operation: 'chat', scenario: 'default' }],
  status: 'active',
  version: 4,
  created_at: 1700000000,
  updated_at: 1700000000,
}

const orgOwnerMember: MaaSOrganizationMember = {
  id: 1,
  organization_id: 1,
  user_id: 10,
  role: 'owner',
  status: 'active',
  version: 1,
  created_at: 1700000000,
  updated_at: 1700000000,
}

const orgAdminMember: MaaSOrganizationMember = {
  id: 2,
  organization_id: 1,
  user_id: 22,
  role: 'admin',
  status: 'active',
  version: 2,
  created_at: 1700000000,
  updated_at: 1700000000,
}

const projectDevMember: MaaSProjectMember = {
  id: 3,
  organization_id: 1,
  project_id: 101,
  user_id: 22,
  role: 'developer',
  status: 'active',
  version: 1,
  created_at: 1700000000,
  updated_at: 1700000000,
}

function createTestQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  })
}

function renderWorkspace(
  options?: {
    initialOrganizationId?: string
    initialProjectId?: string
    requestKeyCreateProof?: (ctx: {
      project_id: string
      name?: string
    }) => Promise<string>
    requestTransferOwnershipProof?: (ctx: {
      organization_id: string
      target_user_id: number
    }) => Promise<string>
  }
) {
  const queryClient = createTestQueryClient()
  return render(
    <QueryClientProvider client={queryClient}>
      <MaaSTenantProvider
        initialOrganizationId={options?.initialOrganizationId}
        initialProjectId={options?.initialProjectId}
      >
        <MaaSTenantWorkspace
          requestKeyCreateProof={options?.requestKeyCreateProof}
          requestTransferOwnershipProof={options?.requestTransferOwnershipProof}
        />
      </MaaSTenantProvider>
    </QueryClientProvider>
  )
}

describe('MaaSTenantWorkspace', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  test('isolates project context so a late-resolving response from the previous project does not overwrite the active project', async () => {
    const deferred: { resolve?: (value: unknown) => void } = {}
    const slowProjOneKeysPromise = new Promise((resolve) => {
      deferred.resolve = resolve
    })

    mockedApi.get.mockImplementation((url: string) => {
      if (url === '/api/maas/v1/organizations') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [orgAlpha], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha') {
        return Promise.resolve({
          data: { success: true, data: orgAlphaDetail },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha/projects') {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              items: [projectOne, projectTwo],
              total: 2,
              page: 1,
              size: 20,
            },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one') {
        return Promise.resolve({
          data: { success: true, data: projectOneDetail },
        })
      }
      if (url === '/api/maas/v1/projects/proj_two') {
        return Promise.resolve({
          data: { success: true, data: projectTwoDetail },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one/keys') {
        return slowProjOneKeysPromise as Promise<{ data: unknown }>
      }
      if (url === '/api/maas/v1/projects/proj_two/keys') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [keyTwo], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url.endsWith('/model-policies') || url.endsWith('/members')) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      if (url.endsWith('/members')) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    renderWorkspace({
      initialOrganizationId: 'org_alpha',
      initialProjectId: 'proj_one',
    })

    const projectSelect = await screen.findByLabelText('Project')
    await waitFor(() => {
      expect(screen.getByText(/Policy Version.*v2/i)).toBeInTheDocument()
    })

    // Switch to Project Two while Project One's keys request is still in-flight.
    fireEvent.change(projectSelect, { target: { value: 'proj_two' } })

    expect(await screen.findByText('Secondary Service Key')).toBeInTheDocument()

    // Now resolve the stale Project One keys response late.
    deferred.resolve?.({
      data: {
        success: true,
        data: { items: [keyOne], total: 1, page: 1, size: 20 },
      },
    })

    await waitFor(() => {
      expect(screen.getByText('Secondary Service Key')).toBeInTheDocument()
    })
    expect(screen.queryByText('Primary Service Key')).not.toBeInTheDocument()
  })

  test('shows never-expiring warning, supports scope selection, reveals created plaintext key once with copy button, and clears it on close', async () => {
    const proofSpy = vi.fn().mockResolvedValue('proof_tok_k02')
    const createdRawKey =
      'sk-maas_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef'

    mockedApi.get.mockImplementation((url: string) => {
      if (url === '/api/maas/v1/organizations') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [orgAlpha], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha') {
        return Promise.resolve({
          data: { success: true, data: orgAlphaDetail },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha/projects') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [projectOne], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one') {
        return Promise.resolve({
          data: { success: true, data: projectOneDetail },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one/keys') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one/model-policies') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [policyOne], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url.endsWith('/members')) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    mockedApi.post.mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          key: keyOne,
          raw_key: createdRawKey,
        },
      },
    })

    renderWorkspace({
      initialOrganizationId: 'org_alpha',
      initialProjectId: 'proj_one',
      requestKeyCreateProof: proofSpy,
    })

    const createBtn = await screen.findByRole('button', {
      name: /Create Project Key/i,
    })
    fireEvent.click(createBtn)

    const nameInput = await screen.findByLabelText('Key Name')
    fireEvent.change(nameInput, { target: { value: 'CI Deploy Key' } })

    const expirationSelect = screen.getByLabelText('Expiration')
    fireEvent.change(expirationSelect, { target: { value: 'never' } })

    expect(screen.getByText('Never-expiring key warning')).toBeInTheDocument()

    const scopeCheckbox = await screen.findByRole('checkbox', {
      name: 'chat:default',
    })
    fireEvent.click(scopeCheckbox)

    fireEvent.click(screen.getByRole('button', { name: 'Create Key' }))

    await waitFor(() => {
      expect(proofSpy).toHaveBeenCalledWith({
        project_id: 'proj_one',
        name: 'CI Deploy Key',
      })
    })
    expect(mockedApi.post).toHaveBeenCalledWith(
      '/api/maas/v1/projects/proj_one/keys',
      {
        name: 'CI Deploy Key',
        expires_at: 0,
        scopes: [
          {
            model_id: 'mdl_gpt_preview',
            operation_scenarios: [{ operation: 'chat', scenario: 'default' }],
          },
        ],
      },
      expect.objectContaining({
        headers: { 'X-Security-Proof': 'proof_tok_k02' },
      })
    )

    expect(await screen.findByTestId('maas-created-raw-key')).toHaveTextContent(
      createdRawKey
    )
    expect(
      screen.getByRole('button', { name: 'Copy project key' })
    ).toBeInTheDocument()
    const quickstartSnippet = screen.getByTestId('maas-created-key-quickstart')
    expect(quickstartSnippet).toHaveTextContent('POST')
    expect(quickstartSnippet).toHaveTextContent('/v1/chat/completions')
    expect(quickstartSnippet).toHaveTextContent(
      `Authorization: Bearer ${createdRawKey}`
    )
    expect(quickstartSnippet).toHaveTextContent('mdl_gpt_preview')
    expect(
      screen.getByRole('button', { name: 'Copy quickstart command' })
    ).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'I have saved this key' }))
    await waitFor(() => {
      expect(screen.queryByTestId('maas-created-raw-key')).not.toBeInTheDocument()
    })
    expect(
      screen.queryByTestId('maas-created-key-quickstart')
    ).not.toBeInTheDocument()
  })

  test('revokes a project key directly via ConfirmDialog without MFA barrier', async () => {
    const proofSpy = vi.fn()

    mockedApi.get.mockImplementation((url: string) => {
      if (url === '/api/maas/v1/organizations') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [orgAlpha], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha') {
        return Promise.resolve({
          data: { success: true, data: orgAlphaDetail },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha/projects') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [projectOne], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one') {
        return Promise.resolve({
          data: { success: true, data: projectOneDetail },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one/keys') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [keyOne], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one/model-policies') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      if (url.endsWith('/members')) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    mockedApi.delete.mockResolvedValueOnce({
      data: {
        success: true,
        data: { ...keyOne, status: 'revoked', version: 4 },
      },
    })

    renderWorkspace({
      initialOrganizationId: 'org_alpha',
      initialProjectId: 'proj_one',
      requestKeyCreateProof: proofSpy,
    })

    const revokeBtn = await screen.findByRole('button', { name: /Revoke Key/i })
    fireEvent.click(revokeBtn)

    const confirmBtn = await screen.findByRole('button', {
      name: 'Confirm Revoke',
    })
    fireEvent.click(confirmBtn)

    await waitFor(() => {
      expect(mockedApi.delete).toHaveBeenCalledWith(
        '/api/maas/v1/projects/proj_one/keys/key_one',
        expect.objectContaining({
          data: { expected_version: 3 },
        })
      )
    })
    expect(proofSpy).not.toHaveBeenCalled()
  })

  test('refreshes project keys automatically when K05 revoke hits 409 version conflict', async () => {
    let keysFetchCount = 0
    mockedApi.get.mockImplementation((url: string) => {
      if (url === '/api/maas/v1/organizations') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [orgAlpha], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha') {
        return Promise.resolve({
          data: { success: true, data: orgAlphaDetail },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha/projects') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [projectOne], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one') {
        return Promise.resolve({
          data: { success: true, data: projectOneDetail },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one/keys') {
        keysFetchCount++
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [keyOne], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one/model-policies') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      if (url.endsWith('/members')) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    mockedApi.delete.mockRejectedValueOnce({
      response: {
        status: 409,
        data: { success: false, code: 'version_conflict', message: 'stale' },
      },
    })

    renderWorkspace({
      initialOrganizationId: 'org_alpha',
      initialProjectId: 'proj_one',
    })

    const revokeBtn = await screen.findByRole('button', { name: /Revoke Key/i })
    const initialFetches = keysFetchCount
    fireEvent.click(revokeBtn)

    const confirmBtn = await screen.findByRole('button', {
      name: 'Confirm Revoke',
    })
    fireEvent.click(confirmBtn)

    await waitFor(() => {
      expect(keysFetchCount).toBeGreaterThan(initialFetches)
    })
  })

  test('gates project keys query and renders read-only permission notice when project member lacks can_manage_keys permission', async () => {
    mockedApi.get.mockImplementation((url: string) => {
      if (url === '/api/maas/v1/organizations') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [orgAlpha], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha') {
        return Promise.resolve({
          data: { success: true, data: orgAlphaDetail },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha/projects') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [projectViewer], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_viewer') {
        return Promise.resolve({
          data: { success: true, data: projectViewerDetail },
        })
      }
      if (url === '/api/maas/v1/projects/proj_viewer/model-policies') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      if (url.endsWith('/members')) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    renderWorkspace({
      initialOrganizationId: 'org_alpha',
      initialProjectId: 'proj_viewer',
    })

    expect(
      await screen.findByTestId('maas-keys-readonly-notice')
    ).toBeInTheDocument()
    const createBtn = screen.getByRole('button', {
      name: /Create Project Key/i,
    })
    expect(createBtn).toBeDisabled()
    expect(mockedApi.get).not.toHaveBeenCalledWith(
      '/api/maas/v1/projects/proj_viewer/keys',
      expect.anything()
    )
  })

  test('creates an organization (T02), refreshes list, and automatically switches to the new organization', async () => {
    const orgBeta: MaaSOrganization = {
      ...orgAlpha,
      id: 2,
      public_id: 'org_beta',
      name: 'Beta Platform',
    }
    const orgBetaDetail: MaaSOrganizationDetail = {
      organization: orgBeta,
      role: 'owner',
      permissions: {
        can_view: true,
        can_manage: true,
        can_transfer_ownership: true,
      },
    }
    let orgs: MaaSOrganization[] = [orgAlpha]

    mockedApi.get.mockImplementation((url: string) => {
      if (url === '/api/maas/v1/organizations') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: orgs, total: orgs.length, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha') {
        return Promise.resolve({
          data: { success: true, data: orgAlphaDetail },
        })
      }
      if (url === '/api/maas/v1/organizations/org_beta') {
        return Promise.resolve({
          data: { success: true, data: orgBetaDetail },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha/projects') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [projectOne], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/organizations/org_beta/projects') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one') {
        return Promise.resolve({
          data: { success: true, data: projectOneDetail },
        })
      }
      if (url.endsWith('/keys') || url.endsWith('/model-policies')) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      if (url.endsWith('/members')) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    mockedApi.post.mockImplementationOnce(() => {
      orgs = [orgAlpha, orgBeta]
      return Promise.resolve({
        data: { success: true, data: orgBeta },
      })
    })

    renderWorkspace({
      initialOrganizationId: 'org_alpha',
      initialProjectId: 'proj_one',
    })

    const openBtn = await screen.findByRole('button', {
      name: /Create Organization/i,
    })
    fireEvent.click(openBtn)

    const nameInput = await screen.findByLabelText('Organization Name')
    fireEvent.change(nameInput, { target: { value: 'Beta Platform' } })

    const submitBtn = screen
      .getAllByRole('button', {
        name: /Create Organization/i,
      })
      .at(-1)
    expect(submitBtn).toBeDefined()
    fireEvent.click(submitBtn as HTMLElement)

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/organizations',
        { name: 'Beta Platform' },
        expect.any(Object)
      )
    })

    const orgSelect = (await screen.findByLabelText(
      'Organization'
    )) as HTMLSelectElement
    await waitFor(() => {
      expect(orgSelect.value).toBe('org_beta')
    })
  })

  test('creates a project (T11) under the active organization and switches to the new project', async () => {
    const projectThree: MaaSProject = {
      ...projectOne,
      id: 103,
      public_id: 'proj_three',
      name: 'Inference Prod',
      policy_version: 1,
    }
    const projectThreeDetail: MaaSProjectDetail = {
      ...projectOneDetail,
      project: projectThree,
    }
    let projects: MaaSProject[] = [projectOne]

    mockedApi.get.mockImplementation((url: string) => {
      if (url === '/api/maas/v1/organizations') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [orgAlpha], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha') {
        return Promise.resolve({
          data: { success: true, data: orgAlphaDetail },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha/projects') {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              items: projects,
              total: projects.length,
              page: 1,
              size: 20,
            },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one') {
        return Promise.resolve({
          data: { success: true, data: projectOneDetail },
        })
      }
      if (url === '/api/maas/v1/projects/proj_three') {
        return Promise.resolve({
          data: { success: true, data: projectThreeDetail },
        })
      }
      if (url.endsWith('/keys') || url.endsWith('/model-policies')) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      if (url.endsWith('/members')) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    mockedApi.post.mockImplementationOnce(() => {
      projects = [projectOne, projectThree]
      return Promise.resolve({
        data: { success: true, data: projectThree },
      })
    })

    renderWorkspace({
      initialOrganizationId: 'org_alpha',
      initialProjectId: 'proj_one',
    })

    const openBtn = await screen.findByRole('button', {
      name: /Create Project$/i,
    })
    fireEvent.click(openBtn)

    const nameInput = await screen.findByLabelText('Project Name')
    fireEvent.change(nameInput, { target: { value: 'Inference Prod' } })

    const submitBtn = screen
      .getAllByRole('button', {
        name: /Create Project$/i,
      })
      .at(-1)
    expect(submitBtn).toBeDefined()
    fireEvent.click(submitBtn as HTMLElement)

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/organizations/org_alpha/projects',
        { name: 'Inference Prod' },
        expect.any(Object)
      )
    })

    const projectSelect = (await screen.findByLabelText(
      'Project'
    )) as HTMLSelectElement
    await waitFor(() => {
      expect(projectSelect.value).toBe('proj_three')
    })
  })

  test('upserts a project model policy (M02) with custom operation scenarios and refreshes policies', async () => {
    let policyFetchCount = 0

    mockedApi.get.mockImplementation((url: string) => {
      if (url === '/api/maas/v1/organizations') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [orgAlpha], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha') {
        return Promise.resolve({
          data: { success: true, data: orgAlphaDetail },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha/projects') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [projectOne], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one') {
        return Promise.resolve({
          data: { success: true, data: projectOneDetail },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one/keys') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one/model-policies') {
        policyFetchCount++
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [policyOne], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url.endsWith('/members')) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    mockedApi.put.mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          ...policyOne,
          model_id: 'mdl_claude_sonnet',
          operation_scenarios: [
            { operation: 'chat', scenario: 'default' },
            { operation: 'responses', scenario: 'streaming' },
          ],
          status: 'active',
          version: 1,
        },
      },
    })

    renderWorkspace({
      initialOrganizationId: 'org_alpha',
      initialProjectId: 'proj_one',
    })

    const addPolicyBtn = await screen.findByRole('button', {
      name: /Add Model Policy/i,
    })
    const initialFetches = policyFetchCount
    fireEvent.click(addPolicyBtn)

    const modelIdInput = await screen.findByLabelText('Model ID')
    fireEvent.change(modelIdInput, { target: { value: 'mdl_claude_sonnet' } })

    const customOpSelect = screen.getByLabelText('Operation')
    fireEvent.change(customOpSelect, { target: { value: 'responses' } })

    const customScenarioInput = screen.getByLabelText('Scenario')
    fireEvent.change(customScenarioInput, { target: { value: 'streaming' } })
    fireEvent.click(screen.getByRole('button', { name: 'Add Scenario' }))

    fireEvent.click(screen.getByRole('button', { name: 'Save Policy' }))

    await waitFor(() => {
      expect(mockedApi.put).toHaveBeenCalledWith(
        '/api/maas/v1/projects/proj_one/model-policies/mdl_claude_sonnet',
        {
          operation_scenarios: [
            { operation: 'chat', scenario: 'default' },
            { operation: 'responses', scenario: 'streaming' },
          ],
          status: 'active',
          expected_version: 0,
        },
        expect.any(Object)
      )
    })

    await waitFor(() => {
      expect(policyFetchCount).toBeGreaterThan(initialFetches)
    })
  })

  test('selects a catalog model by public_model_id in M02 dialog, submits opaque model_id, displays public_model_id in policy table, and resets K02 dialog on cancel', async () => {
    const policyWithPublicId: MaaSProjectModelPolicy = {
      ...policyOne,
      public_model_id: 'gpt-4o-preview',
    }

    mockedApi.get.mockImplementation((url: string) => {
      if (url === '/api/maas/v1/organizations') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [orgAlpha], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha') {
        return Promise.resolve({
          data: { success: true, data: orgAlphaDetail },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha/projects') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [projectOne], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one') {
        return Promise.resolve({
          data: { success: true, data: projectOneDetail },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one/keys') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one/model-policies') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [policyWithPublicId], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/maas/v1/catalog/models') {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              items: [
                {
                  model_id: 'mdl_opaque_09',
                  public_model_id: 'claude-3-7-sonnet',
                  product_id: 'prod_1',
                  visibility: 'public',
                  status: 'active',
                },
              ],
              total: 1,
              page: 1,
              size: 100,
            },
          },
        })
      }
      if (url.endsWith('/members')) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    mockedApi.put.mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          ...policyOne,
          model_id: 'mdl_opaque_09',
          public_model_id: 'claude-3-7-sonnet',
          version: 1,
        },
      },
    })

    renderWorkspace({
      initialOrganizationId: 'org_alpha',
      initialProjectId: 'proj_one',
    })

    // Table shows public_model_id instead of raw model_id
    expect(await screen.findByText('gpt-4o-preview')).toBeInTheDocument()

    // M02 dropdown selection queries catalog with active org/project scope and populates opaque model_id
    fireEvent.click(screen.getByRole('button', { name: /Add Model Policy/i }))
    const catalogSelect = await screen.findByLabelText('Catalog Model')
    expect(mockedApi.get).toHaveBeenCalledWith(
      '/maas/v1/catalog/models',
      expect.objectContaining({
        params: expect.objectContaining({
          organization_id: 'org_alpha',
          project_id: 'proj_one',
          size: 100,
        }),
      })
    )
    fireEvent.change(catalogSelect, { target: { value: 'mdl_opaque_09' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save Policy' }))

    await waitFor(() => {
      expect(mockedApi.put).toHaveBeenCalledWith(
        '/api/maas/v1/projects/proj_one/model-policies/mdl_opaque_09',
        expect.objectContaining({
          operation_scenarios: [{ operation: 'chat', scenario: 'default' }],
          status: 'active',
          expected_version: 0,
        }),
        expect.any(Object)
      )
    })

    // K02 cancel resets keyName and expirationMode
    fireEvent.click(screen.getByRole('button', { name: /Create Project Key/i }))
    fireEvent.change(await screen.findByLabelText('Key Name'), {
      target: { value: 'Temporary Name' },
    })
    fireEvent.change(screen.getByLabelText('Expiration'), {
      target: { value: 'never' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))

    fireEvent.click(screen.getByRole('button', { name: /Create Project Key/i }))
    expect(
      ((await screen.findByLabelText('Key Name')) as HTMLInputElement).value
    ).toBe('')
    expect(
      (screen.getByLabelText('Expiration') as HTMLSelectElement).value
    ).toBe('default_90d')
  })

  test('renders cold-start onboarding empty state with Create Organization action when user has 0 organizations', async () => {
    mockedApi.get.mockImplementation((url: string) => {
      if (url === '/api/maas/v1/organizations') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    renderWorkspace()

    expect(await screen.findByText('Welcome to MaaS')).toBeInTheDocument()
    expect(screen.queryByLabelText('Organization')).not.toBeInTheDocument()
    expect(screen.queryByText('No project selected')).not.toBeInTheDocument()

    const createBtn = screen.getByRole('button', {
      name: /Create Organization/i,
    })
    fireEvent.click(createBtn)
    expect(
      await screen.findByLabelText('Organization Name')
    ).toBeInTheDocument()
  })

  test('edits active organization (T04) and active project (T13)', async () => {
    mockedApi.get.mockImplementation((url: string) => {
      if (url === '/api/maas/v1/organizations') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [orgAlpha], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha') {
        return Promise.resolve({
          data: { success: true, data: orgAlphaDetail },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha/projects') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [projectOne], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one') {
        return Promise.resolve({
          data: { success: true, data: projectOneDetail },
        })
      }
      if (
        url.endsWith('/keys') ||
        url.endsWith('/model-policies') ||
        url.endsWith('/members')
      ) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    mockedApi.patch.mockResolvedValue({
      data: { success: true, data: { ...orgAlpha, name: 'Alpha Renamed' } },
    })

    renderWorkspace({
      initialOrganizationId: 'org_alpha',
      initialProjectId: 'proj_one',
    })

    const editOrgBtn = await screen.findByRole('button', {
      name: /Edit Organization/i,
    })
    fireEvent.click(editOrgBtn)
    fireEvent.change(await screen.findByLabelText('Organization Name'), {
      target: { value: 'Alpha Renamed' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => {
      expect(mockedApi.patch).toHaveBeenCalledWith(
        '/api/maas/v1/organizations/org_alpha',
        { name: 'Alpha Renamed', status: 'active', expected_version: 1 },
        expect.any(Object)
      )
    })

    const editProjectBtn = await screen.findByRole('button', {
      name: /Edit Project/i,
    })
    fireEvent.click(editProjectBtn)
    fireEvent.change(await screen.findByLabelText('Project Name'), {
      target: { value: 'Project One Updated' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => {
      expect(mockedApi.patch).toHaveBeenCalledWith(
        '/api/maas/v1/projects/proj_one',
        {
          name: 'Project One Updated',
          status: 'active',
          expected_version: 1,
        },
        expect.any(Object)
      )
    })
  })

  test('manages org/project members (T06, T08, T15) and transfers ownership with security proof (T09)', async () => {
    const transferProofSpy = vi.fn().mockResolvedValue('proof_tok_t09')

    mockedApi.get.mockImplementation((url: string) => {
      if (url === '/api/maas/v1/organizations') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [orgAlpha], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha') {
        return Promise.resolve({
          data: { success: true, data: orgAlphaDetail },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha/projects') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [projectOne], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one') {
        return Promise.resolve({
          data: { success: true, data: projectOneDetail },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha/members') {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              items: [orgOwnerMember, orgAdminMember],
              total: 2,
              page: 1,
              size: 20,
            },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one/members') {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              items: [projectDevMember],
              total: 1,
              page: 1,
              size: 20,
            },
          },
        })
      }
      if (url.endsWith('/keys') || url.endsWith('/model-policies')) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    mockedApi.post.mockResolvedValue({
      data: { success: true, data: orgAlpha },
    })
    mockedApi.delete.mockResolvedValue({
      data: { success: true },
    })

    renderWorkspace({
      initialOrganizationId: 'org_alpha',
      initialProjectId: 'proj_one',
      requestTransferOwnershipProof: transferProofSpy,
    })

    // Add organization member (T06)
    const addOrgMemberBtn = await screen.findByRole('button', {
      name: /Add Organization Member/i,
    })
    fireEvent.click(addOrgMemberBtn)
    fireEvent.change(await screen.findByLabelText('User ID'), {
      target: { value: '55' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Add Member' }))

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/api/maas/v1/organizations/org_alpha/members',
        { user_id: 55, role: 'member' },
        expect.any(Object)
      )
    })

    // Transfer ownership (T09)
    const transferBtn = screen.getByRole('button', {
      name: /Transfer Ownership/i,
    })
    fireEvent.click(transferBtn)
    fireEvent.change(await screen.findByLabelText('Target User ID'), {
      target: { value: '22' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Confirm Transfer' }))

    await waitFor(() => {
      expect(transferProofSpy).toHaveBeenCalledWith({
        organization_id: 'org_alpha',
        target_user_id: 22,
      })
    })
    expect(mockedApi.post).toHaveBeenCalledWith(
      '/api/maas/v1/organizations/org_alpha/transfer-ownership',
      { target_user_id: 22, expected_version: 1 },
      expect.objectContaining({
        headers: { 'X-Security-Proof': 'proof_tok_t09' },
      })
    )
  })

  test('displays key scopes, shows 0-scopes hint on create, edits key (K04), validates policy limits JSON, and paginates tables', async () => {
    const scopedKey: MaaSProjectKey = {
      ...keyOne,
      scopes: [
        {
          model_id: 'mdl_gpt_preview',
          operation_scenarios: [{ operation: 'chat', scenario: 'default' }],
        },
      ],
    }

    mockedApi.get.mockImplementation((url: string) => {
      if (url === '/api/maas/v1/organizations') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [orgAlpha], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha') {
        return Promise.resolve({
          data: { success: true, data: orgAlphaDetail },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha/projects') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [projectOne], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one') {
        return Promise.resolve({
          data: { success: true, data: projectOneDetail },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one/keys') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [scopedKey], total: 25, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one/model-policies') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [policyOne], total: 25, page: 1, size: 20 },
          },
        })
      }
      if (url.endsWith('/members') || url === '/maas/v1/catalog/models') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    mockedApi.patch.mockResolvedValueOnce({
      data: { success: true, data: { ...scopedKey, name: 'Renamed Key' } },
    })
    mockedApi.put.mockResolvedValueOnce({
      data: { success: true, data: { ...policyOne, limits: { rpm: 60 } } },
    })

    renderWorkspace({
      initialOrganizationId: 'org_alpha',
      initialProjectId: 'proj_one',
    })

    // Key scopes summary & pagination controls are visible
    expect(
      await screen.findByText('1 models / 1 scenarios')
    ).toBeInTheDocument()
    expect(screen.getByTestId('maas-keys-pagination')).toBeInTheDocument()
    expect(screen.getByTestId('maas-policies-pagination')).toBeInTheDocument()

    // Create key dialog shows non-blocking hint when 0 scopes are selected
    fireEvent.click(screen.getByRole('button', { name: /Create Project Key/i }))
    expect(
      await screen.findByTestId('maas-key-empty-scopes-hint')
    ).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))

    // Edit Key (K04)
    fireEvent.click(screen.getByRole('button', { name: /Edit Key/i }))
    fireEvent.change(await screen.findByLabelText('Key Name'), {
      target: { value: 'Renamed Key' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => {
      expect(mockedApi.patch).toHaveBeenCalledWith(
        '/api/maas/v1/projects/proj_one/keys/key_one',
        expect.objectContaining({
          name: 'Renamed Key',
          expected_version: 3,
          scopes: [
            {
              model_id: 'mdl_gpt_preview',
              operation_scenarios: [{ operation: 'chat', scenario: 'default' }],
            },
          ],
        }),
        expect.any(Object)
      )
    })

    // Policy limits JSON validation & submission (M02)
    fireEvent.click(screen.getByRole('button', { name: /Edit Policy/i }))
    const limitsInput = await screen.findByLabelText('Limits (JSON)')
    fireEvent.change(limitsInput, { target: { value: '[1, 2, 3]' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save Policy' }))

    expect(
      await screen.findByTestId('maas-policy-limits-error')
    ).toBeInTheDocument()
    expect(mockedApi.put).not.toHaveBeenCalled()

    fireEvent.change(limitsInput, { target: { value: '{"rpm": 60}' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save Policy' }))

    await waitFor(() => {
      expect(mockedApi.put).toHaveBeenCalledWith(
        '/api/maas/v1/projects/proj_one/model-policies/mdl_gpt_preview',
        expect.objectContaining({
          limits: { rpm: 60 },
          expected_version: 4,
        }),
        expect.any(Object)
      )
    })
  })

  test('gates organization billing queries for member role while still loading project operations', async () => {
    const orgMemberDetail: MaaSOrganizationDetail = {
      organization: orgAlpha,
      role: 'member',
      permissions: {
        can_view: true,
        can_manage: false,
        can_transfer_ownership: false,
      },
    }

    mockedApi.get.mockImplementation((url: string) => {
      if (url === '/api/maas/v1/organizations') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [orgAlpha], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha') {
        return Promise.resolve({
          data: { success: true, data: orgMemberDetail },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha/projects') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [projectViewer], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_viewer') {
        return Promise.resolve({
          data: { success: true, data: projectViewerDetail },
        })
      }
      if (
        url ===
        '/api/maas/v1/organizations/org_alpha/projects/proj_viewer/operations'
      ) {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              items: [
                {
                  id: 1,
                  public_id: 'op_proj_01',
                  root_request_id: 'req_1',
                  request_id: 'req_1',
                  parent_request_id: '',
                  parent_operation_id: 0,
                  organization_id: 1,
                  project_id: 101,
                  project_key_id: 10,
                  actor_user_id: 10,
                  operation_type: 'chat',
                  scenario: 'default',
                  requested_model: 'gpt-4o-maas',
                  catalog_model_id: 5,
                  resolved_revision_id: 8,
                  sale_price_rev_id: 3,
                  payload_hash: 'abc',
                  max_charge_quota: 5000,
                  admission_snapshot: '',
                  execution_state: 'succeeded',
                  delivery_state: 'delivered',
                  funding_state: 'settled',
                  latency_ms: 420,
                  ttft_ms: 115,
                  error_code: '',
                  version: 1,
                  created_at: 1700000000,
                  updated_at: 1700000000,
                },
              ],
              total: 1,
              page: 1,
              size: 20,
            },
          },
        })
      }
      if (url.endsWith('/model-policies') || url.endsWith('/members')) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    renderWorkspace({
      initialOrganizationId: 'org_alpha',
      initialProjectId: 'proj_viewer',
    })

    expect(
      await screen.findByTestId('maas-billing-readonly-notice')
    ).toBeInTheDocument()
    expect(await screen.findByText('op_proj_01')).toBeInTheDocument()
    expect(screen.getByText('gpt-4o-maas')).toBeInTheDocument()
    expect(screen.getByText('420 ms')).toBeInTheDocument()
    expect(screen.getByText('115 ms')).toBeInTheDocument()

    expect(mockedApi.get).not.toHaveBeenCalledWith(
      '/api/maas/v1/organizations/org_alpha/billing/account',
      expect.anything()
    )
    expect(mockedApi.get).not.toHaveBeenCalledWith(
      '/api/maas/v1/organizations/org_alpha/billing/ledger',
      expect.anything()
    )
    expect(mockedApi.get).not.toHaveBeenCalledWith(
      '/api/maas/v1/organizations/org_alpha/billing/operations',
      expect.anything()
    )
  })

  test('renders billing summary with currency, hides tenant deposit action, switches ledger/operations tabs, and handles CAS version_conflict on threshold update', async () => {
    let accountFetchCount = 0
    const billingOrgDetail: MaaSOrganizationDetail = {
      organization: orgAlpha,
      role: 'billing',
      permissions: {
        can_view: true,
        can_manage: false,
        can_transfer_ownership: false,
      },
    }

    mockedApi.get.mockImplementation((url: string) => {
      if (url === '/api/maas/v1/organizations') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [orgAlpha], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha') {
        return Promise.resolve({
          data: { success: true, data: billingOrgDetail },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha/projects') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [projectOne], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one') {
        return Promise.resolve({
          data: { success: true, data: projectOneDetail },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha/billing/account') {
        accountFetchCount++
        return Promise.resolve({
          data: {
            success: true,
            data: {
              account: {
                id: 10,
                public_id: 'ba_org_alpha',
                organization_id: 1,
                currency: 'USD',
                available_quota: 80000,
                reserved_quota: 5000,
                low_balance_threshold_quota: 100000,
                next_entry_seq: 3,
                status: 'frozen',
                freeze_reason: 'chargeback_review',
                version: 7,
                created_at: 1700000000,
                updated_at: 1700000000,
              },
              low_balance_warning: true,
            },
          },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha/billing/ledger') {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              items: [
                {
                  id: 1,
                  billing_operation_id: 50,
                  organization_id: 1,
                  account_id: 10,
                  entry_seq: 2,
                  available_delta: 80000,
                  reserved_delta: 0,
                  available_after: 80000,
                  reserved_after: 5000,
                  business_ref: 'dep_seed_01',
                  created_at: 1700000000,
                },
              ],
              total: 1,
              page: 1,
              size: 20,
            },
          },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha/billing/operations') {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              items: [
                {
                  id: 50,
                  public_id: 'bop_seed_01',
                  business_key: 'dep_seed_01',
                  organization_id: 1,
                  account_id: 10,
                  operation_id: 0,
                  type: 'deposit',
                  intent_hash: 'hash_1',
                  charge_ref: 'inv_1',
                  requested_quota: 80000,
                  applied_quota: 80000,
                  uncovered_quota: 0,
                  currency: 'USD',
                  source_amount: '',
                  metadata: '',
                  state: 'applied',
                  error_message: '',
                  created_at: 1700000000,
                  updated_at: 1700000000,
                },
                {
                  id: 51,
                  public_id: 'bop_reconcile_01',
                  business_key: 'dep_reconcile_01',
                  organization_id: 1,
                  account_id: 10,
                  operation_id: 0,
                  type: 'deposit',
                  intent_hash: 'hash_2',
                  charge_ref: 'inv_2',
                  requested_quota: 10000,
                  applied_quota: 0,
                  uncovered_quota: 0,
                  currency: 'USD',
                  source_amount: '',
                  metadata: '',
                  state: 'reconciliation_required',
                  error_message: '',
                  created_at: 1700000100,
                  updated_at: 1700000100,
                },
              ],
              total: 2,
              page: 1,
              size: 20,
            },
          },
        })
      }
      if (
        url.endsWith('/keys') ||
        url.endsWith('/model-policies') ||
        url.endsWith('/members') ||
        url.endsWith('/operations')
      ) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    renderWorkspace({
      initialOrganizationId: 'org_alpha',
      initialProjectId: 'proj_one',
    })

    const availableQuotaEl = await screen.findByTestId(
      'maas-billing-available-quota'
    )
    expect(availableQuotaEl).toHaveTextContent('$0.16')
    expect(availableQuotaEl).toHaveTextContent('80,000 quota')
    expect(availableQuotaEl).not.toHaveTextContent('80,000 USD')

    const reservedQuotaEl = screen.getByTestId('maas-billing-reserved-quota')
    expect(reservedQuotaEl).toHaveTextContent('$0.01')
    expect(reservedQuotaEl).toHaveTextContent('5,000 quota')
    expect(reservedQuotaEl).not.toHaveTextContent('5,000 USD')

    const thresholdQuotaEl = screen.getByTestId('maas-billing-threshold-quota')
    expect(thresholdQuotaEl).toHaveTextContent('$0.2')
    expect(thresholdQuotaEl).toHaveTextContent('100,000 quota')
    expect(thresholdQuotaEl).not.toHaveTextContent('100,000 USD')
    expect(screen.getByTestId('maas-low-balance-warning')).toBeInTheDocument()
    expect(screen.getByTestId('maas-billing-freeze-reason')).toHaveTextContent(
      'chargeback_review'
    )
    expect(
      screen.queryByRole('button', { name: /Deposit Funds/i })
    ).not.toBeInTheDocument()
    expect(await screen.findByText('dep_seed_01')).toBeInTheDocument()

    // Switch to Billing Operations tab
    fireEvent.click(screen.getByRole('tab', { name: 'Billing Operations' }))
    expect(await screen.findByText('bop_seed_01')).toBeInTheDocument()
    const reconcileRow = screen.getByText('bop_reconcile_01').closest('tr')
    expect(reconcileRow).not.toBeNull()
    expect(reconcileRow).toHaveTextContent('Reconciliation Required')

    // Clicking a Billing Operation row opens the Operation Detail Dialog
    fireEvent.click(screen.getByText('bop_reconcile_01'))
    const billingDetailDialog = await screen.findByTestId(
      'maas-operation-detail-dialog'
    )
    expect(billingDetailDialog).toHaveTextContent('bop_reconcile_01')
    expect(billingDetailDialog).toHaveTextContent('dep_reconcile_01')
    expect(billingDetailDialog).toHaveTextContent('Reconciliation Required')
    expect(billingDetailDialog).toHaveTextContent('10,000')
    const closeButton = screen
      .getAllByRole('button', { name: 'Close' })
      .at(-1)
    expect(closeButton).toBeDefined()
    if (closeButton) {
      fireEvent.click(closeButton)
    }
    await waitFor(() => {
      expect(
        screen.queryByTestId('maas-operation-detail-dialog')
      ).not.toBeInTheDocument()
    })

    // Low Balance Threshold CAS 409 version_conflict closes dialog and refreshes account
    mockedApi.patch.mockRejectedValueOnce({
      response: {
        status: 409,
        data: { success: false, code: 'version_conflict', message: 'stale' },
      },
    })

    const beforeConflictFetches = accountFetchCount
    fireEvent.click(
      screen.getByRole('button', { name: /Low Balance Threshold/i })
    )
    const thresholdInput = await screen.findByLabelText(
      'Low Balance Threshold (Quota)'
    )
    fireEvent.change(thresholdInput, { target: { value: '50000' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save Threshold' }))

    await waitFor(() => {
      expect(mockedApi.patch).toHaveBeenCalledWith(
        '/api/maas/v1/organizations/org_alpha/billing/account',
        {
          low_balance_threshold_quota: 50000,
          expected_version: 7,
        },
        expect.any(Object)
      )
    })
    await waitFor(() => {
      expect(accountFetchCount).toBeGreaterThan(beforeConflictFetches)
    })
    await waitFor(() => {
      expect(
        screen.queryByLabelText('Low Balance Threshold (Quota)')
      ).not.toBeInTheDocument()
    })
  })

  test('displays copyable organization public_id in both workspace header and billing header', async () => {
    mockedApi.get.mockImplementation((url: string) => {
      if (url === '/api/maas/v1/organizations') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [orgAlpha], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha') {
        return Promise.resolve({
          data: { success: true, data: orgAlphaDetail },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha/projects') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [projectOne], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_one') {
        return Promise.resolve({
          data: { success: true, data: projectOneDetail },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha/billing/account') {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              account: {
                id: 10,
                public_id: 'ba_org_alpha',
                organization_id: 1,
                currency: 'USD',
                available_quota: 50000,
                reserved_quota: 0,
                low_balance_threshold_quota: 10000,
                next_entry_seq: 1,
                status: 'active',
                freeze_reason: '',
                version: 1,
                created_at: 1700000000,
                updated_at: 1700000000,
              },
              low_balance_warning: false,
            },
          },
        })
      }
      if (
        url.endsWith('/keys') ||
        url.endsWith('/model-policies') ||
        url.endsWith('/members') ||
        url.endsWith('/ledger') ||
        url.endsWith('/operations')
      ) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    renderWorkspace({
      initialOrganizationId: 'org_alpha',
      initialProjectId: 'proj_one',
    })

    const workspaceOrgId = await screen.findByTestId('maas-org-public-id')
    expect(workspaceOrgId).toHaveTextContent('org_alpha')

    const billingOrgId = await screen.findByTestId('maas-billing-org-public-id')
    expect(billingOrgId).toHaveTextContent('org_alpha')

    expect(
      screen.getAllByRole('button', { name: 'Copy organization ID' })
    ).toHaveLength(2)
  })

  test('filters project operations by execution_state and funding_state and opens Operation Detail Dialog on row click', async () => {
    const failedOp = {
      id: 99,
      public_id: 'op_failed_99',
      root_request_id: 'req_root_99',
      request_id: 'req_99',
      parent_request_id: '',
      parent_operation_id: 0,
      organization_id: 1,
      project_id: 101,
      project_key_id: 10,
      actor_user_id: 10,
      operation_type: 'image.generate',
      scenario: 'high_res',
      requested_model: 'flux-pro',
      catalog_model_id: 9,
      resolved_revision_id: 12,
      sale_price_rev_id: 4,
      payload_hash: 'hash_99',
      max_charge_quota: 12000,
      settled_quota: 8000,
      uncovered_quota: 2500,
      admission_snapshot: '',
      execution_state: 'failed',
      delivery_state: 'transfer_failed',
      funding_state: 'reconciliation_required',
      latency_ms: 910,
      ttft_ms: 0,
      error_code: 'upstream_timeout',
      error_message: 'Upstream timed out after 30s',
      version: 2,
      created_at: 1700000000,
      updated_at: 1700000000,
    }

    mockedApi.get.mockImplementation(
      (url: string, config?: { params?: Record<string, unknown> }) => {
        if (url === '/api/maas/v1/organizations') {
          return Promise.resolve({
            data: {
              success: true,
              data: { items: [orgAlpha], total: 1, page: 1, size: 20 },
            },
          })
        }
        if (url === '/api/maas/v1/organizations/org_alpha') {
          return Promise.resolve({
            data: { success: true, data: orgAlphaDetail },
          })
        }
        if (url === '/api/maas/v1/organizations/org_alpha/projects') {
          return Promise.resolve({
            data: {
              success: true,
              data: { items: [projectOne], total: 1, page: 1, size: 20 },
            },
          })
        }
        if (url === '/api/maas/v1/projects/proj_one') {
          return Promise.resolve({
            data: { success: true, data: projectOneDetail },
          })
        }
        if (
          url ===
          '/api/maas/v1/organizations/org_alpha/projects/proj_one/operations'
        ) {
          const matchesExec =
            !config?.params?.execution_state ||
            config.params.execution_state === 'failed'
          const matchesFunding =
            !config?.params?.funding_state ||
            config.params.funding_state === 'reconciliation_required'
          const items = matchesExec && matchesFunding ? [failedOp] : []
          return Promise.resolve({
            data: {
              success: true,
              data: { items, total: items.length, page: 1, size: 20 },
            },
          })
        }
        if (url === '/api/maas/v1/organizations/org_alpha/billing/account') {
          return Promise.resolve({
            data: {
              success: true,
              data: {
                account: {
                  id: 10,
                  public_id: 'ba_org_alpha',
                  organization_id: 1,
                  currency: 'USD',
                  available_quota: 50000,
                  reserved_quota: 0,
                  low_balance_threshold_quota: 10000,
                  next_entry_seq: 1,
                  status: 'active',
                  freeze_reason: '',
                  version: 1,
                  created_at: 1700000000,
                  updated_at: 1700000000,
                },
                low_balance_warning: false,
              },
            },
          })
        }
        if (
          url.endsWith('/keys') ||
          url.endsWith('/model-policies') ||
          url.endsWith('/members') ||
          url.endsWith('/ledger') ||
          url.endsWith('/operations')
        ) {
          return Promise.resolve({
            data: {
              success: true,
              data: { items: [], total: 0, page: 1, size: 20 },
            },
          })
        }
        return Promise.reject(new Error(`Unexpected GET ${url}`))
      }
    )

    renderWorkspace({
      initialOrganizationId: 'org_alpha',
      initialProjectId: 'proj_one',
    })

    expect(await screen.findByText('op_failed_99')).toBeInTheDocument()
    expect(screen.getByText('Image Generation')).toBeInTheDocument()

    // Filter by execution_state and funding_state
    const execFilter = screen.getByLabelText('Execution State')
    const fundingFilter = screen.getByLabelText('Funding State')
    fireEvent.change(execFilter, { target: { value: 'failed' } })
    fireEvent.change(fundingFilter, {
      target: { value: 'reconciliation_required' },
    })

    await waitFor(() => {
      expect(mockedApi.get).toHaveBeenCalledWith(
        '/api/maas/v1/organizations/org_alpha/projects/proj_one/operations',
        expect.objectContaining({
          params: {
            page: 1,
            size: 20,
            execution_state: 'failed',
            funding_state: 'reconciliation_required',
          },
        })
      )
    })

    // Click row to open Operation Detail Dialog
    fireEvent.click(await screen.findByText('op_failed_99'))
    const detailDialog = await screen.findByTestId(
      'maas-operation-detail-dialog'
    )
    expect(detailDialog).toHaveTextContent('op_failed_99')
    expect(detailDialog).toHaveTextContent('req_root_99')
    expect(detailDialog).toHaveTextContent('Image Generation')
    expect(detailDialog).toHaveTextContent('high_res')
    expect(detailDialog).toHaveTextContent('Failed')
    expect(detailDialog).toHaveTextContent('Reconciliation Required')
    expect(detailDialog).toHaveTextContent('Transfer Failed')
    expect(detailDialog).toHaveTextContent('upstream_timeout')
    expect(detailDialog).toHaveTextContent('Upstream timed out after 30s')
    expect(detailDialog).toHaveTextContent('12,000')
    expect(detailDialog).toHaveTextContent('8,000')
    expect(detailDialog).toHaveTextContent('2,500')
    expect(
      screen.getByRole('button', { name: 'Copy operation ID' })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Copy root request ID' })
    ).toBeInTheDocument()
  })

  test('fetches key scope policies with size=100 independent of table pagination and distinguishes non-version_conflict 409 errors from version_conflict', async () => {
    const pageTwoPolicy: MaaSProjectModelPolicy = {
      model_id: 'mdl_page_two_model',
      public_model_id: 'claude-sonnet-4',
      operation_scenarios: [{ operation: 'responses', scenario: 'default' }],
      status: 'active',
      version: 1,
      created_at: 1700000000,
      updated_at: 1700000000,
    }

    mockedApi.get.mockImplementation(
      (url: string, config?: { params?: Record<string, unknown> }) => {
        if (url === '/api/maas/v1/organizations') {
          return Promise.resolve({
            data: {
              success: true,
              data: { items: [orgAlpha], total: 1, page: 1, size: 20 },
            },
          })
        }
        if (url === '/api/maas/v1/organizations/org_alpha') {
          return Promise.resolve({
            data: { success: true, data: orgAlphaDetail },
          })
        }
        if (url === '/api/maas/v1/organizations/org_alpha/projects') {
          return Promise.resolve({
            data: {
              success: true,
              data: { items: [projectOne], total: 1, page: 1, size: 20 },
            },
          })
        }
        if (url === '/api/maas/v1/projects/proj_one') {
          return Promise.resolve({
            data: { success: true, data: projectOneDetail },
          })
        }
        if (url === '/api/maas/v1/projects/proj_one/model-policies') {
          if (config?.params?.size === 100) {
            return Promise.resolve({
              data: {
                success: true,
                data: {
                  items: [policyOne, pageTwoPolicy],
                  total: 25,
                  page: 1,
                  size: 100,
                },
              },
            })
          }
          return Promise.resolve({
            data: {
              success: true,
              data: { items: [policyOne], total: 25, page: 1, size: 20 },
            },
          })
        }
        if (url === '/api/maas/v1/organizations/org_alpha/members') {
          return Promise.resolve({
            data: {
              success: true,
              data: {
                items: [orgOwnerMember, orgAdminMember],
                total: 2,
                page: 1,
                size: 20,
              },
            },
          })
        }
        if (url === '/api/maas/v1/projects/proj_one/members') {
          return Promise.resolve({
            data: {
              success: true,
              data: { items: [projectDevMember], total: 1, page: 1, size: 20 },
            },
          })
        }
        if (
          url.endsWith('/keys') ||
          url.endsWith('/ledger') ||
          url.endsWith('/operations')
        ) {
          return Promise.resolve({
            data: {
              success: true,
              data: { items: [], total: 0, page: 1, size: 20 },
            },
          })
        }
        if (url === '/api/maas/v1/organizations/org_alpha/billing/account') {
          return Promise.resolve({
            data: {
              success: true,
              data: {
                account: {
                  id: 10,
                  public_id: 'ba_org_alpha',
                  organization_id: 1,
                  currency: 'USD',
                  available_quota: 50000,
                  reserved_quota: 0,
                  low_balance_threshold_quota: 10000,
                  next_entry_seq: 1,
                  status: 'active',
                  freeze_reason: '',
                  version: 1,
                  created_at: 1700000000,
                  updated_at: 1700000000,
                },
                low_balance_warning: false,
              },
            },
          })
        }
        return Promise.reject(new Error(`Unexpected GET ${url}`))
      }
    )

    renderWorkspace({
      initialOrganizationId: 'org_alpha',
      initialProjectId: 'proj_one',
    })

    // Open Create Project Key dialog -> fetches policies with size=100 and shows claude-sonnet-4
    fireEvent.click(
      await screen.findByRole('button', { name: /Create Project Key/i })
    )
    expect(await screen.findByText('claude-sonnet-4')).toBeInTheDocument()
    expect(mockedApi.get).toHaveBeenCalledWith(
      '/api/maas/v1/projects/proj_one/model-policies',
      expect.objectContaining({
        params: { page: 1, size: 100 },
      })
    )
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))

    // Non-version_conflict 409 on Edit Organization keeps dialog open
    mockedApi.patch.mockRejectedValueOnce({
      response: {
        status: 409,
        data: {
          success: false,
          code: 'organization_name_conflict',
          message: 'Name already taken',
        },
      },
    })

    fireEvent.click(screen.getByRole('button', { name: /Edit Organization/i }))
    const orgNameInput = await screen.findByLabelText('Organization Name')
    fireEvent.change(orgNameInput, { target: { value: 'Duplicate Org' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() => {
      expect(mockedApi.patch).toHaveBeenCalledWith(
        '/api/maas/v1/organizations/org_alpha',
        expect.objectContaining({ name: 'Duplicate Org' }),
        expect.any(Object)
      )
    })
    // Dialog remains open for business 409
    expect(screen.getByLabelText('Organization Name')).toBeInTheDocument()

    // True version_conflict 409 closes dialog
    mockedApi.patch.mockRejectedValueOnce({
      response: {
        status: 409,
        data: {
          success: false,
          code: 'version_conflict',
          message: 'Stale version',
        },
      },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))
    await waitFor(() => {
      expect(
        screen.queryByLabelText('Organization Name')
      ).not.toBeInTheDocument()
    })
  })
})
