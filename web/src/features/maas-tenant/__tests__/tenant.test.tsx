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
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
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

    fireEvent.click(
      await screen.findByRole('tab', { name: 'Model Policies' })
    )
    const addPolicyBtn = await screen.findByRole('button', {
      name: /Add Model Policy/i,
    })
    await waitFor(() => {
      expect(policyFetchCount).toBeGreaterThan(0)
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

    // Switch to Model Policies tab
    fireEvent.click(
      await screen.findByRole('tab', { name: 'Model Policies' })
    )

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

    // Switch back to Overview tab for K02 cancel test
    fireEvent.click(screen.getByRole('tab', { name: 'Overview' }))

    // K02 cancel resets keyName and expirationMode
    fireEvent.click(
      await screen.findByRole('button', { name: /Create Project Key/i })
    )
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

    // Switch to Members tab
    fireEvent.click(await screen.findByRole('tab', { name: 'Members' }))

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

    // Key scopes summary & pagination controls are visible on Overview tab
    expect(
      await screen.findByText('1 models / 1 scenarios')
    ).toBeInTheDocument()
    expect(screen.getByTestId('maas-keys-pagination')).toBeInTheDocument()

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

    // Switch to Model Policies tab for policy pagination & limits validation
    fireEvent.click(screen.getByRole('tab', { name: 'Model Policies' }))
    expect(
      await screen.findByTestId('maas-policies-pagination')
    ).toBeInTheDocument()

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

    fireEvent.click(
      await screen.findByRole('tab', { name: 'Billing & Operations' })
    )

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
    expect(mockedApi.get).not.toHaveBeenCalledWith(
      '/api/maas/v1/organizations/org_alpha/billing/statements',
      expect.anything()
    )
    expect(
      screen.queryByTestId('maas-monthly-statements-card')
    ).not.toBeInTheDocument()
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

    fireEvent.click(
      await screen.findByRole('tab', { name: 'Billing & Operations' })
    )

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

    fireEvent.click(screen.getByRole('tab', { name: 'Billing & Operations' }))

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

    fireEvent.click(
      await screen.findByRole('tab', { name: 'Billing & Operations' })
    )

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

  test('renders tabbed workspace navigation and switches across overview, policies, billing, assets, and members tabs', async () => {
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
        url.endsWith('/operations') ||
        url === '/maas/v1/assets' ||
        url === '/maas/v1/jobs'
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

    // Overview tab is active by default
    expect(await screen.findByTestId('maas-workspace-tabs')).toBeInTheDocument()
    expect(await screen.findByText('Project Keys')).toBeInTheDocument()

    // Switch to Model Policies tab
    fireEvent.click(screen.getByRole('tab', { name: 'Model Policies' }))
    expect(await screen.findByText('Project Model Policies')).toBeInTheDocument()

    // Switch to Billing & Operations tab
    fireEvent.click(screen.getByRole('tab', { name: 'Billing & Operations' }))
    expect(await screen.findByText('Organization Billing')).toBeInTheDocument()

    // Switch to Assets & Image Jobs tab
    fireEvent.click(screen.getByRole('tab', { name: 'Assets & Image Jobs' }))
    expect(await screen.findByText('Assets Library')).toBeInTheDocument()
    expect(screen.getByText('Media Jobs')).toBeInTheDocument()

    // Switch to Members tab
    fireEvent.click(screen.getByRole('tab', { name: 'Members' }))
    expect(
      await screen.findByRole('button', { name: /Add Organization Member/i })
    ).toBeInTheDocument()
  })

  test('opens self-serve Stripe Checkout dialog with preset chips and redirects to checkout_url', async () => {
    const windowOpenSpy = vi
      .spyOn(window, 'open')
      .mockImplementation(() => null)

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

    mockedApi.post.mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          checkout_url: 'https://checkout.stripe.com/c/pay/cs_test_123',
          session_id: 'cs_test_123',
        },
      },
    })

    try {
      renderWorkspace({
        initialOrganizationId: 'org_alpha',
        initialProjectId: 'proj_one',
      })

      fireEvent.click(
        await screen.findByRole('tab', { name: 'Billing & Operations' })
      )

      const topUpBtn = await screen.findByRole('button', {
        name: /Top Up via Stripe/i,
      })
      expect(topUpBtn).toBeEnabled()
      fireEvent.click(topUpBtn)

      expect(
        await screen.findByTestId('maas-stripe-checkout-form')
      ).toBeInTheDocument()

      // Click $100 preset chip
      fireEvent.click(screen.getByRole('button', { name: '$100' }))
      expect(
        (screen.getByLabelText('Amount (USD)') as HTMLInputElement).value
      ).toBe('100')

      fireEvent.click(
        screen.getByRole('button', { name: 'Proceed to Checkout' })
      )

      await waitFor(() => {
        expect(mockedApi.post).toHaveBeenCalledWith(
          '/api/maas/v1/organizations/org_alpha/billing/stripe-checkout',
          expect.objectContaining({
            amount_usd: 100,
          }),
          expect.any(Object)
        )
      })

      await waitFor(() => {
        expect(windowOpenSpy).toHaveBeenCalledWith(
          'https://checkout.stripe.com/c/pay/cs_test_123',
          '_blank',
          'noopener,noreferrer'
        )
      })

      // When window.open returns null (popup blocked), dialog stays open with clickable fallback link
      const fallback = await screen.findByTestId('maas-stripe-popup-fallback')
      expect(fallback).toBeInTheDocument()
      const fallbackLink = screen.getByRole('link', {
        name: 'Open Stripe Checkout',
      })
      expect(fallbackLink).toHaveAttribute(
        'href',
        'https://checkout.stripe.com/c/pay/cs_test_123'
      )
      expect(fallbackLink).toHaveAttribute('target', '_blank')
      expect(fallbackLink).toHaveAttribute('rel', 'noopener noreferrer')
    } finally {
      windowOpenSpy.mockRestore()
    }
  })

  test('uploads via plain fetch (no axios PUT), loads dedicated ready input assets, handles 409 delete conflict, and creates image jobs with Idempotency-Key', async () => {
    const windowOpenSpy = vi
      .spyOn(window, 'open')
      .mockImplementation(() => null)
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          success: true,
          data: {
            id: 2,
            public_id: 'ast_new_02',
            delivery_state: 'transferring',
          },
        }),
        {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }
      )
    )

    const readyAsset = {
      id: 1,
      public_id: 'ast_ready_01',
      organization_id: 1,
      project_id: 101,
      owner_user_id: 10,
      project_key_id: 0,
      kind: 'input',
      source: 'upload',
      storage_backend: 'local',
      mime_type: 'image/png',
      size_bytes: 2048,
      sha256: 'abc',
      width: 512,
      height: 512,
      duration_ms: 0,
      validation_state: 'validated',
      delivery_state: 'ready',
      expires_at: 1800000000,
      deleted_at: 0,
      version: 1,
      created_at: 1700000000,
      updated_at: 1700000000,
    }

    const existingJob = {
      id: 'op_job_01',
      operation_id: 77,
      organization_id: 1,
      project_id: 101,
      project_key_id: 0,
      operation_type: 'image.generate',
      scenario: 'default',
      requested_model: 'gpt-image-1',
      execution_state: 'succeeded',
      delivery_state: 'ready',
      funding_state: 'settled',
      max_charge_quota: 4000,
      latency_ms: 1200,
      version: 2,
      assets: [
        {
          id: 9,
          operation_id: 77,
          asset_id: 2,
          asset_public_id: 'ast_out_01',
          role: 'output',
          position: 0,
          attempt_id: 1,
          kind: 'output',
          mime_type: 'image/png',
          size_bytes: 4096,
          delivery_state: 'ready',
          created_at: 1700000050,
        },
      ],
      created_at: 1700000000,
      updated_at: 1700000050,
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
      if (url === '/maas/v1/assets') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [readyAsset], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/maas/v1/jobs') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [existingJob], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url.endsWith('/keys')) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    mockedApi.post.mockImplementation((url: string) => {
      if (url === '/maas/v1/assets/upload-intents') {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              asset: { ...readyAsset, public_id: 'ast_new_02', delivery_state: 'pending' },
              upload_token: 'tok_up_02',
              upload_url: '/maas/v1/assets/ast_new_02/upload?token=tok_up_02',
              expires_at: 1800000300,
              max_bytes: 10485760,
            },
          },
        })
      }
      if (url === '/maas/v1/assets/ast_new_02/complete') {
        return Promise.resolve({
          data: {
            success: true,
            data: { ...readyAsset, public_id: 'ast_new_02' },
          },
        })
      }
      if (url === '/maas/v1/assets/ast_ready_01/download-url') {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              asset_public_id: 'ast_ready_01',
              audience: 'user',
              token: 'tok_dl_01',
              url: '/maas/v1/assets/ast_ready_01/download?token=tok_dl_01',
              expires_at: 1800000300,
            },
          },
        })
      }
      if (url === '/maas/v1/jobs') {
        return Promise.resolve({
          data: {
            success: true,
            data: { ...existingJob, id: 'op_job_02', execution_state: 'queued' },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected POST ${url}`))
    })

    mockedApi.delete.mockRejectedValueOnce({
      response: {
        status: 409,
        data: {
          success: false,
          code: 'conflict',
          message: 'asset is referenced by an active operation',
        },
      },
    })

    try {
      renderWorkspace({
        initialOrganizationId: 'org_alpha',
        initialProjectId: 'proj_one',
      })

      fireEvent.click(
        await screen.findByRole('tab', { name: 'Assets & Image Jobs' })
      )

      // Assets & Jobs tables load with project scope query params, plus dedicated ready input assets query (size: 100)
      expect(
        (await screen.findAllByText('ast_ready_01')).length
      ).toBeGreaterThanOrEqual(1)
      expect(await screen.findByText('op_job_01')).toBeInTheDocument()
      expect(screen.getByText('ast_out_01')).toBeInTheDocument()
      expect(mockedApi.get).toHaveBeenCalledWith(
        '/maas/v1/assets',
        expect.objectContaining({
          params: expect.objectContaining({
            organization_id: 'org_alpha',
            project_id: 'proj_one',
            page: 1,
            size: 20,
          }),
        })
      )
      expect(mockedApi.get).toHaveBeenCalledWith(
        '/maas/v1/assets',
        expect.objectContaining({
          params: expect.objectContaining({
            organization_id: 'org_alpha',
            project_id: 'proj_one',
            page: 1,
            size: 100,
            delivery_state: 'ready',
          }),
        })
      )

      // 0-byte files are rejected client-side before calling upload-intents
      const emptyFile = new File([], 'empty.png', { type: 'image/png' })
      const fileInput = screen.getByTestId('maas-asset-file-input')
      fireEvent.change(fileInput, { target: { files: [emptyFile] } })
      expect(mockedApi.post).not.toHaveBeenCalledWith(
        '/maas/v1/assets/upload-intents',
        expect.anything(),
        expect.anything()
      )

      // Upload flow: intent -> plain fetch PUT signed URL (no axios api.put) -> complete
      const file = new File(['png-bytes'], 'sample.png', { type: 'image/png' })
      fireEvent.change(fileInput, { target: { files: [file] } })

      await waitFor(() => {
        expect(mockedApi.post).toHaveBeenCalledWith(
          '/maas/v1/assets/upload-intents',
          expect.objectContaining({ kind: 'input', mime_type: 'image/png' }),
          expect.objectContaining({
            params: { organization_id: 'org_alpha', project_id: 'proj_one' },
          })
        )
      })
      await waitFor(() => {
        expect(fetchSpy).toHaveBeenCalledWith(
          '/maas/v1/assets/ast_new_02/upload?token=tok_up_02',
          expect.objectContaining({
            method: 'PUT',
            body: file,
            headers: { 'Content-Type': 'image/png' },
            credentials: 'omit',
          })
        )
      })
      expect(mockedApi.put).not.toHaveBeenCalled()
      await waitFor(() => {
        expect(mockedApi.post).toHaveBeenCalledWith(
          '/maas/v1/assets/ast_new_02/complete',
          { mime_type: 'image/png' },
          expect.objectContaining({
            params: { organization_id: 'org_alpha', project_id: 'proj_one' },
          })
        )
      })

      // Signed download action
      fireEvent.click(screen.getByRole('button', { name: 'Download' }))
      await waitFor(() => {
        expect(windowOpenSpy).toHaveBeenCalledWith(
          '/maas/v1/assets/ast_ready_01/download?token=tok_dl_01',
          '_blank',
          'noopener,noreferrer'
        )
      })

      // Delete asset via ConfirmDialog + 409 conflict handling
      fireEvent.click(screen.getByRole('button', { name: 'Delete' }))
      fireEvent.click(
        await screen.findByRole('button', { name: 'Confirm Delete' })
      )
      await waitFor(() => {
        expect(mockedApi.delete).toHaveBeenCalledWith(
          '/maas/v1/assets/ast_ready_01',
          expect.objectContaining({
            params: { organization_id: 'org_alpha', project_id: 'proj_one' },
          })
        )
      })

      // Create Image Job with selected ready input asset and fresh Idempotency-Key
      fireEvent.change(screen.getByLabelText('Operation'), {
        target: { value: 'image.edit' },
      })
      fireEvent.change(screen.getByLabelText('Model ID'), {
        target: { value: 'gpt-image-1' },
      })
      fireEvent.change(screen.getByLabelText('Image Count'), {
        target: { value: '2' },
      })
      fireEvent.change(screen.getByLabelText('Prompt'), {
        target: { value: 'Add dramatic studio lighting' },
      })
      const inputAssetCheckbox = screen.getByRole('checkbox', {
        name: /ast_ready_01/i,
      })
      fireEvent.click(inputAssetCheckbox)
      fireEvent.click(screen.getByRole('button', { name: 'Create Image Job' }))

      await waitFor(() => {
        expect(mockedApi.post).toHaveBeenCalledWith(
          '/maas/v1/jobs',
          {
            operation: 'image.edit',
            model_id: 'gpt-image-1',
            image_count: 2,
            input_asset_ids: ['ast_ready_01'],
            prompt: 'Add dramatic studio lighting',
          },
          expect.objectContaining({
            params: { organization_id: 'org_alpha', project_id: 'proj_one' },
            headers: expect.objectContaining({
              'Idempotency-Key': expect.stringMatching(/^job_/),
            }),
          })
        )
      })
    } finally {
      windowOpenSpy.mockRestore()
      fetchSpy.mockRestore()
    }
  })

  test('gates assets and jobs queries when project is suspended and disables mutation controls when can_invoke is false', async () => {
    const suspendedProject: MaaSProject = {
      ...projectOne,
      public_id: 'proj_suspended',
      name: 'Suspended Project',
      status: 'suspended',
    }
    const suspendedProjectDetail: MaaSProjectDetail = {
      organization: orgAlpha,
      project: suspendedProject,
      org_role: 'owner',
      project_role: 'admin',
      permissions: {
        can_view: true,
        can_manage: true,
        can_manage_keys: true,
        can_invoke: false,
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
          data: { success: true, data: orgAlphaDetail },
        })
      }
      if (url === '/api/maas/v1/organizations/org_alpha/projects') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [suspendedProject], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (url === '/api/maas/v1/projects/proj_suspended') {
        return Promise.resolve({
          data: { success: true, data: suspendedProjectDetail },
        })
      }
      if (url.endsWith('/keys')) {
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
      initialProjectId: 'proj_suspended',
    })

    fireEvent.click(
      await screen.findByRole('tab', { name: 'Assets & Image Jobs' })
    )

    expect(
      await screen.findByTestId('maas-assets-jobs-inactive-notice')
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Upload Asset/i })).toBeDisabled()
    expect(
      screen.getByRole('button', { name: 'Create Image Job' })
    ).toBeDisabled()

    const calledUrls = mockedApi.get.mock.calls.map((call) => call[0])
    expect(calledUrls).not.toContain('/maas/v1/assets')
    expect(calledUrls).not.toContain('/maas/v1/jobs')
  })

  test('supports video job creation with duration_seconds and scenario, cancels active jobs, retries failed jobs, and hides Retry on outcome_unknown', async () => {
    const runningVideoJob = {
      id: 'op_vid_running',
      operation_id: 201,
      organization_id: 1,
      project_id: 101,
      project_key_id: 0,
      operation_type: 'video.generate',
      scenario: 'text_to_video',
      requested_model: 'sora-2',
      execution_state: 'running',
      delivery_state: 'pending',
      funding_state: 'reserved',
      max_charge_quota: 50000,
      latency_ms: 0,
      poll_after_seconds: 3,
      retry_no: 0,
      version: 1,
      assets: [],
      created_at: 1700000100,
      updated_at: 1700000100,
    }

    const failedVideoJob = {
      ...runningVideoJob,
      id: 'op_vid_failed',
      operation_id: 202,
      parent_operation_id: 200,
      retry_no: 1,
      execution_state: 'failed',
      funding_state: 'released',
      poll_after_seconds: 0,
      version: 2,
    }

    const outcomeUnknownJob = {
      ...runningVideoJob,
      id: 'op_vid_unknown',
      operation_id: 203,
      execution_state: 'outcome_unknown',
      funding_state: 'reconciliation_required',
      poll_after_seconds: 0,
      retry_no: 0,
      version: 3,
    }

    const cancelRequestedJob = {
      ...runningVideoJob,
      id: 'op_vid_cancelling',
      operation_id: 204,
      execution_state: 'cancel_requested',
      poll_after_seconds: 3,
      retry_no: 0,
      version: 2,
    }

    const runningImageJob = {
      ...runningVideoJob,
      id: 'op_img_running',
      operation_id: 205,
      operation_type: 'image.generate',
      scenario: 'default',
      requested_model: 'gpt-image-1',
      execution_state: 'running',
      poll_after_seconds: 2,
      retry_no: 0,
      version: 1,
    }

    const failedImageJob = {
      ...runningImageJob,
      id: 'op_img_failed',
      operation_id: 206,
      execution_state: 'failed',
      funding_state: 'released',
      poll_after_seconds: 0,
      version: 2,
    }

    const cancelledImageEditJob = {
      ...runningImageJob,
      id: 'op_img_edit_cancelled',
      operation_id: 207,
      operation_type: 'image.edit',
      execution_state: 'cancelled',
      funding_state: 'released',
      poll_after_seconds: 0,
      version: 2,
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
      if (url === '/maas/v1/assets') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      if (url === '/maas/v1/jobs') {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              items: [
                runningVideoJob,
                failedVideoJob,
                outcomeUnknownJob,
                cancelRequestedJob,
                runningImageJob,
                failedImageJob,
                cancelledImageEditJob,
              ],
              total: 7,
              page: 1,
              size: 20,
            },
          },
        })
      }
      if (url.endsWith('/keys')) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    mockedApi.post.mockImplementation((url: string) => {
      if (url === '/maas/v1/jobs') {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              ...runningVideoJob,
              id: 'op_vid_created',
              scenario: 'image_to_video',
            },
          },
        })
      }
      if (url === '/maas/v1/jobs/op_vid_running/cancel') {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              ...runningVideoJob,
              execution_state: 'cancel_requested',
              version: 2,
            },
          },
        })
      }
      if (url === '/maas/v1/jobs/op_vid_failed/retry') {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              ...runningVideoJob,
              id: 'op_vid_retried',
              parent_operation_id: 202,
              retry_no: 2,
              execution_state: 'queued',
            },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected POST ${url}`))
    })

    renderWorkspace({
      initialOrganizationId: 'org_alpha',
      initialProjectId: 'proj_one',
    })

    fireEvent.click(
      await screen.findByRole('tab', { name: 'Assets & Image Jobs' })
    )

    // Verify table rows render Retry #1 badge, Outcome Unknown badge, and exact Cancel/Retry visibility
    expect(await screen.findByText('op_vid_running')).toBeInTheDocument()
    const runningRow = screen.getByText('op_vid_running').closest('tr')
    const failedRow = screen.getByText('op_vid_failed').closest('tr')
    const unknownRow = screen.getByText('op_vid_unknown').closest('tr')
    const cancellingRow = screen.getByText('op_vid_cancelling').closest('tr')

    expect(runningRow).not.toBeNull()
    expect(failedRow).not.toBeNull()
    expect(unknownRow).not.toBeNull()
    expect(cancellingRow).not.toBeNull()

    // Active running job: Cancel is shown, Retry is strictly hidden
    expect(
      within(runningRow as HTMLElement).getByRole('button', { name: 'Cancel' })
    ).toBeEnabled()
    expect(
      within(runningRow as HTMLElement).queryByRole('button', { name: 'Retry' })
    ).not.toBeInTheDocument()

    // Failed job with retry_no=1: Retry #1 badge and Retry button shown, Cancel hidden
    expect(
      within(failedRow as HTMLElement).getByText('Retry #1')
    ).toBeInTheDocument()
    expect(
      within(failedRow as HTMLElement).getByRole('button', { name: 'Retry' })
    ).toBeEnabled()
    expect(
      within(failedRow as HTMLElement).queryByRole('button', { name: 'Cancel' })
    ).not.toBeInTheDocument()

    // outcome_unknown job: clear Outcome Unknown badge, neither Cancel nor Retry allowed
    expect(
      within(unknownRow as HTMLElement).getByText('Outcome Unknown')
    ).toBeInTheDocument()
    expect(
      within(unknownRow as HTMLElement).queryByRole('button', { name: 'Retry' })
    ).not.toBeInTheDocument()
    expect(
      within(unknownRow as HTMLElement).queryByRole('button', {
        name: 'Cancel',
      })
    ).not.toBeInTheDocument()

    // cancel_requested job: neither Cancel nor Retry allowed
    expect(
      within(cancellingRow as HTMLElement).queryByRole('button', {
        name: 'Retry',
      })
    ).not.toBeInTheDocument()
    expect(
      within(cancellingRow as HTMLElement).queryByRole('button', {
        name: 'Cancel',
      })
    ).not.toBeInTheDocument()

    // Non-video jobs (image.generate / image.edit): neither Cancel nor Retry rendered even in running/failed/cancelled states
    const runningImageRow = screen.getByText('op_img_running').closest('tr')
    const failedImageRow = screen.getByText('op_img_failed').closest('tr')
    const cancelledImageEditRow = screen
      .getByText('op_img_edit_cancelled')
      .closest('tr')
    expect(runningImageRow).not.toBeNull()
    expect(failedImageRow).not.toBeNull()
    expect(cancelledImageEditRow).not.toBeNull()
    for (const nonVideoRow of [
      runningImageRow,
      failedImageRow,
      cancelledImageEditRow,
    ]) {
      expect(
        within(nonVideoRow as HTMLElement).queryByRole('button', {
          name: 'Cancel',
        })
      ).not.toBeInTheDocument()
      expect(
        within(nonVideoRow as HTMLElement).queryByRole('button', {
          name: 'Retry',
        })
      ).not.toBeInTheDocument()
    }

    // Switch form to video.generate: Scenario + Duration (Seconds) replace Image Count
    fireEvent.change(screen.getByLabelText('Operation'), {
      target: { value: 'video.generate' },
    })
    expect(screen.queryByLabelText('Image Count')).not.toBeInTheDocument()
    const scenarioSelect = screen.getByLabelText('Scenario')
    const durationInput = screen.getByLabelText(
      'Duration (Seconds)'
    ) as HTMLInputElement
    expect(durationInput.value).toBe('5')

    fireEvent.change(screen.getByLabelText('Model ID'), {
      target: { value: 'sora-2' },
    })
    fireEvent.change(scenarioSelect, {
      target: { value: 'image_to_video' },
    })
    fireEvent.change(durationInput, {
      target: { value: '12' },
    })
    fireEvent.change(screen.getByLabelText('Prompt'), {
      target: { value: 'Slow cinematic pan across mountains at sunrise' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Create Video Job' }))

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/maas/v1/jobs',
        {
          operation: 'video.generate',
          model_id: 'sora-2',
          scenario: 'image_to_video',
          duration_seconds: 12,
          prompt: 'Slow cinematic pan across mountains at sunrise',
        },
        expect.objectContaining({
          params: { organization_id: 'org_alpha', project_id: 'proj_one' },
          headers: expect.objectContaining({
            'Idempotency-Key': expect.stringMatching(/^job_/),
          }),
        })
      )
    })

    // Cancel active running job via ConfirmDialog
    fireEvent.click(
      within(runningRow as HTMLElement).getByRole('button', { name: 'Cancel' })
    )
    fireEvent.click(
      await screen.findByRole('button', { name: 'Confirm Cancel' })
    )

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/maas/v1/jobs/op_vid_running/cancel',
        {},
        expect.objectContaining({
          params: { organization_id: 'org_alpha', project_id: 'proj_one' },
        })
      )
    })

    // Retry failed job with a fresh Idempotency-Key header
    fireEvent.click(
      within(failedRow as HTMLElement).getByRole('button', { name: 'Retry' })
    )

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/maas/v1/jobs/op_vid_failed/retry',
        {},
        expect.objectContaining({
          params: { organization_id: 'org_alpha', project_id: 'proj_one' },
          headers: expect.objectContaining({
            'Idempotency-Key': expect.stringMatching(/^retry_/),
          }),
        })
      )
    })
  })

  test('supports audio.synthesize (TTS) and audio.transcribe (ASR) job creation with UTF-8 character counting and ready audio asset filtering', async () => {
    const readyImageAsset = {
      id: 301,
      public_id: 'ast_img_01',
      organization_id: 1,
      project_id: 101,
      owner_user_id: 10,
      project_key_id: 0,
      kind: 'input',
      source: 'user_upload',
      storage_backend: 'local',
      mime_type: 'image/png',
      size_bytes: 2048,
      sha256: 'img_sha',
      width: 512,
      height: 512,
      duration_ms: 0,
      validation_state: 'valid',
      delivery_state: 'ready',
      expires_at: 1800000000,
      deleted_at: 0,
      version: 1,
      created_at: 1700000000,
      updated_at: 1700000000,
    }

    const readyAudioAsset = {
      ...readyImageAsset,
      id: 302,
      public_id: 'ast_audio_01',
      kind: 'audio',
      mime_type: 'audio/mpeg',
      size_bytes: 64000,
      sha256: 'audio_sha',
      width: 0,
      height: 0,
      duration_ms: 45000,
    }

    const ttsJob = {
      id: 'op_tts_01',
      operation_id: 301,
      organization_id: 1,
      project_id: 101,
      project_key_id: 0,
      operation_type: 'audio.synthesize',
      scenario: 'default',
      requested_model: 'tts-1',
      execution_state: 'succeeded',
      delivery_state: 'ready',
      funding_state: 'settled',
      max_charge_quota: 600,
      latency_ms: 420,
      poll_after_seconds: 0,
      retry_no: 0,
      version: 1,
      assets: [],
      created_at: 1700000200,
      updated_at: 1700000200,
    }

    const asrJob = {
      ...ttsJob,
      id: 'op_asr_01',
      operation_id: 302,
      operation_type: 'audio.transcribe',
      requested_model: 'whisper-1',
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
      if (url === '/maas/v1/assets') {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              items: [readyImageAsset, readyAudioAsset],
              total: 2,
              page: 1,
              size: 20,
            },
          },
        })
      }
      if (url === '/maas/v1/jobs') {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              items: [ttsJob, asrJob],
              total: 2,
              page: 1,
              size: 20,
            },
          },
        })
      }
      if (url.endsWith('/keys')) {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    mockedApi.post.mockImplementation((url: string) => {
      if (url === '/maas/v1/jobs') {
        return Promise.resolve({
          data: {
            success: true,
            data: { ...ttsJob, id: 'op_audio_created', execution_state: 'queued' },
          },
        })
      }
      return Promise.reject(new Error(`Unexpected POST ${url}`))
    })

    renderWorkspace({
      initialOrganizationId: 'org_alpha',
      initialProjectId: 'proj_one',
    })

    fireEvent.click(
      await screen.findByRole('tab', { name: 'Assets & Image Jobs' })
    )

    expect(await screen.findByText('Media Jobs')).toBeInTheDocument()
    expect(await screen.findByText('op_tts_01')).toBeInTheDocument()
    expect(screen.getByText('op_asr_01')).toBeInTheDocument()
    expect(screen.getByText('Audio Synthesis')).toBeInTheDocument()
    expect(screen.getByText('Audio Transcription')).toBeInTheDocument()

    // 1. Switch to audio.synthesize (TTS)
    fireEvent.change(screen.getByLabelText('Operation'), {
      target: { value: 'audio.synthesize' },
    })
    expect(screen.queryByLabelText('Image Count')).not.toBeInTheDocument()
    expect(screen.queryByTestId('maas-job-input-assets')).not.toBeInTheDocument()

    fireEvent.change(screen.getByLabelText('Model ID'), {
      target: { value: 'tts-1' },
    })
    fireEvent.change(screen.getByLabelText('Voice'), {
      target: { value: 'nova' },
    })
    fireEvent.change(screen.getByLabelText('Output Format'), {
      target: { value: 'wav' },
    })
    // '你好世界 🌍' has 6 Unicode runes (7 UTF-16 code units)
    fireEvent.change(screen.getByLabelText('Text Input'), {
      target: { value: '你好世界 🌍' },
    })
    expect(screen.getByTestId('maas-tts-character-count')).toHaveTextContent(
      '6 characters'
    )

    fireEvent.click(screen.getByRole('button', { name: 'Create Audio Job' }))

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/maas/v1/jobs',
        {
          operation: 'audio.synthesize',
          model_id: 'tts-1',
          input_characters: 6,
          voice: 'nova',
          format: 'wav',
          prompt: '你好世界 🌍',
        },
        expect.objectContaining({
          params: { organization_id: 'org_alpha', project_id: 'proj_one' },
          headers: expect.objectContaining({
            'Idempotency-Key': expect.stringMatching(/^job_/),
          }),
        })
      )
    })

    // 2. Switch to audio.transcribe (ASR)
    fireEvent.change(screen.getByLabelText('Operation'), {
      target: { value: 'audio.transcribe' },
    })
    expect(screen.queryByLabelText('Voice')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Text Input')).not.toBeInTheDocument()

    // Only ready audio assets are shown in the Audio Input Assets picker
    const inputAssetsContainer = screen.getByTestId('maas-job-input-assets')
    expect(
      within(inputAssetsContainer).getByRole('checkbox', {
        name: /ast_audio_01/i,
      })
    ).toBeInTheDocument()
    expect(
      within(inputAssetsContainer).queryByRole('checkbox', {
        name: /ast_img_01/i,
      })
    ).not.toBeInTheDocument()

    fireEvent.change(screen.getByLabelText('Model ID'), {
      target: { value: 'whisper-1' },
    })
    fireEvent.change(screen.getByLabelText('Audio Duration (Seconds)'), {
      target: { value: '45' },
    })
    fireEvent.change(screen.getByLabelText('Output Format'), {
      target: { value: 'srt' },
    })
    fireEvent.click(
      within(inputAssetsContainer).getByRole('checkbox', {
        name: /ast_audio_01/i,
      })
    )
    fireEvent.click(screen.getByRole('button', { name: 'Create Audio Job' }))

    await waitFor(() => {
      expect(mockedApi.post).toHaveBeenCalledWith(
        '/maas/v1/jobs',
        {
          operation: 'audio.transcribe',
          model_id: 'whisper-1',
          audio_duration_seconds: 45,
          format: 'srt',
          input_asset_ids: ['ast_audio_01'],
        },
        expect.objectContaining({
          params: { organization_id: 'org_alpha', project_id: 'proj_one' },
          headers: expect.objectContaining({
            'Idempotency-Key': expect.stringMatching(/^job_/),
          }),
        })
      )
    })
  })

  test('enforces TTS 54000-byte UTF-8 cap, requires an ASR audio asset, and filters ASR assets by audio-compatible MIME types case-insensitively', async () => {
    const baseAsset = {
      id: 400,
      public_id: 'ast_base',
      organization_id: 1,
      project_id: 101,
      owner_user_id: 10,
      project_key_id: 0,
      kind: 'input',
      source: 'user_upload',
      storage_backend: 'local',
      mime_type: 'image/png',
      size_bytes: 2048,
      sha256: 'sha_base',
      width: 0,
      height: 0,
      duration_ms: 0,
      validation_state: 'valid',
      delivery_state: 'ready',
      expires_at: 1800000000,
      deleted_at: 0,
      version: 1,
      created_at: 1700000000,
      updated_at: 1700000000,
    }

    const assets = [
      { ...baseAsset, id: 401, public_id: 'ast_upper_audio', kind: 'input', mime_type: 'AUDIO/MPEG' },
      { ...baseAsset, id: 402, public_id: 'ast_app_ogg', kind: 'input', mime_type: 'APPLICATION/OGG; codecs=opus' },
      { ...baseAsset, id: 403, public_id: 'ast_video_webm', kind: 'input', mime_type: 'video/webm' },
      { ...baseAsset, id: 404, public_id: 'ast_video_mp4', kind: 'input', mime_type: 'Video/MP4' },
      { ...baseAsset, id: 405, public_id: 'ast_video_mkv', kind: 'input', mime_type: 'video/x-matroska' },
      { ...baseAsset, id: 406, public_id: 'ast_bad_audio_kind', kind: 'audio', mime_type: 'image/png' },
      { ...baseAsset, id: 407, public_id: 'ast_video_mov', kind: 'input', mime_type: 'video/quicktime' },
    ]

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
      if (url === '/maas/v1/assets') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: assets, total: assets.length, page: 1, size: 20 },
          },
        })
      }
      if (url === '/maas/v1/jobs') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [], total: 0, page: 1, size: 20 },
          },
        })
      }
      if (url.endsWith('/keys')) {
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

    fireEvent.click(
      await screen.findByRole('tab', { name: 'Assets & Image Jobs' })
    )
    expect(await screen.findByText('Media Jobs')).toBeInTheDocument()

    // 1. TTS 54_000-byte UTF-8 cap (18_001 CJK chars = 54_003 UTF-8 bytes > 54_000, despite <= 100_000 runes)
    fireEvent.change(screen.getByLabelText('Operation'), {
      target: { value: 'audio.synthesize' },
    })
    fireEvent.change(screen.getByLabelText('Model ID'), {
      target: { value: 'tts-1' },
    })
    const ttsTextarea = screen.getByLabelText('Text Input')
    const submitBtn = screen.getByRole('button', { name: 'Create Audio Job' })

    fireEvent.change(ttsTextarea, {
      target: { value: '你'.repeat(18_001) },
    })
    expect(ttsTextarea).toHaveAttribute('aria-invalid', 'true')
    expect(submitBtn).toBeDisabled()

    // 18_000 CJK chars = exactly 54_000 UTF-8 bytes -> valid
    fireEvent.change(ttsTextarea, {
      target: { value: '你'.repeat(18_000) },
    })
    expect(ttsTextarea).toHaveAttribute('aria-invalid', 'false')
    expect(submitBtn).toBeEnabled()

    // 2. ASR requires >= 1 audio asset even when duration is filled, and filters MIME types accurately
    fireEvent.change(screen.getByLabelText('Operation'), {
      target: { value: 'audio.transcribe' },
    })
    fireEvent.change(screen.getByLabelText('Model ID'), {
      target: { value: 'whisper-1' },
    })
    fireEvent.change(screen.getByLabelText('Audio Duration (Seconds)'), {
      target: { value: '45' },
    })
    expect(
      screen.getByRole('button', { name: 'Create Audio Job' })
    ).toBeDisabled()

    const inputAssetsContainer = screen.getByTestId('maas-job-input-assets')
    for (const acceptedId of [
      'ast_upper_audio',
      'ast_app_ogg',
      'ast_video_webm',
      'ast_video_mp4',
      'ast_video_mkv',
    ]) {
      expect(
        within(inputAssetsContainer).getByRole('checkbox', {
          name: new RegExp(acceptedId, 'i'),
        })
      ).toBeInTheDocument()
    }
    for (const rejectedId of ['ast_bad_audio_kind', 'ast_video_mov']) {
      expect(
        within(inputAssetsContainer).queryByRole('checkbox', {
          name: new RegExp(rejectedId, 'i'),
        })
      ).not.toBeInTheDocument()
    }

    fireEvent.click(
      within(inputAssetsContainer).getByRole('checkbox', {
        name: /ast_video_webm/i,
      })
    )
    expect(
      screen.getByRole('button', { name: 'Create Audio Job' })
    ).toBeEnabled()
  })

  test('renders monthly statements with currency, raw quota, copyable SHA-256 prefix, and triggers sealed JSON download', async () => {
    const sealedStatement = {
      id: 901,
      public_id: 'stmt_2026_11_v1',
      organization_id: 1,
      period_key: '2026-11',
      currency: 'USD',
      statement_version: 1,
      business_timezone: 'UTC',
      period_start_at: 1793491200,
      period_end_at: 1796083200,
      cutoff_watermark_at: 1796083200,
      status: 'sealed',
      total_operations: 42,
      gross_sales_quota: 2600000,
      refunds_and_adjustments_quota: -100000,
      net_sales_quota: 2500000,
      deposits_quota: 10000000,
      opening_balance_quota: 0,
      closing_balance_quota: 7500000,
      canonical_payload: '{"period_key":"2026-11"}',
      content_sha256:
        'a1b2c3d4e5f67890abcdef1234567890abcdef1234567890abcdef1234567890',
      sealed_by_user_id: 1,
      sealed_at: 1796083260,
      created_at: 1796083260,
      replayed: false,
    }

    const statementBlob = new Blob([sealedStatement.canonical_payload], {
      type: 'application/json; charset=utf-8',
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
                id: 11,
                public_id: 'acct_alpha',
                organization_id: 1,
                currency: 'USD',
                available_quota: 7500000,
                reserved_quota: 0,
                low_balance_threshold_quota: 100000,
                next_entry_seq: 10,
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
      if (url === '/api/maas/v1/organizations/org_alpha/billing/statements') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [sealedStatement], total: 1, page: 1, size: 20 },
          },
        })
      }
      if (
        url ===
        '/api/maas/v1/organizations/org_alpha/billing/statements/stmt_2026_11_v1/download'
      ) {
        return Promise.resolve({
          data: statementBlob,
        })
      }
      if (
        url.endsWith('/billing/ledger') ||
        url.endsWith('/billing/operations') ||
        url.endsWith('/operations') ||
        url.endsWith('/keys')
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

    const originalCreateObjectURL = URL.createObjectURL
    const originalRevokeObjectURL = URL.revokeObjectURL
    const createObjectURLSpy = vi.fn(() => 'blob:statement-download')
    const revokeObjectURLSpy = vi.fn()
    Object.defineProperty(URL, 'createObjectURL', {
      configurable: true,
      writable: true,
      value: createObjectURLSpy,
    })
    Object.defineProperty(URL, 'revokeObjectURL', {
      configurable: true,
      writable: true,
      value: revokeObjectURLSpy,
    })

    let clickedDownloadFilename = ''
    const anchorClickSpy = vi
      .spyOn(HTMLAnchorElement.prototype, 'click')
      .mockImplementation(function (this: HTMLAnchorElement) {
        clickedDownloadFilename = this.download
      })

    try {
      renderWorkspace({
        initialOrganizationId: 'org_alpha',
        initialProjectId: 'proj_one',
      })

      fireEvent.click(
        await screen.findByRole('tab', { name: 'Billing & Operations' })
      )

      const statementsCard = await screen.findByTestId(
        'maas-monthly-statements-card'
      )
      expect(await within(statementsCard).findByText('2026-11')).toBeInTheDocument()
      expect(within(statementsCard).getByText('v1')).toBeInTheDocument()
      expect(within(statementsCard).getByText('Sealed')).toBeInTheDocument()
      expect(
        within(statementsCard).getByText('2,500,000 quota')
      ).toBeInTheDocument()
      expect(
        within(statementsCard).getByText('7,500,000 quota')
      ).toBeInTheDocument()
      expect(within(statementsCard).getByText('a1b2c3d4e5f6')).toBeInTheDocument()
      expect(
        within(statementsCard).getByRole('button', { name: 'Copy SHA-256' })
      ).toBeInTheDocument()

      fireEvent.click(
        within(statementsCard).getByRole('button', { name: 'Download' })
      )

      await waitFor(() => {
        expect(mockedApi.get).toHaveBeenCalledWith(
          '/api/maas/v1/organizations/org_alpha/billing/statements/stmt_2026_11_v1/download',
          expect.objectContaining({
            responseType: 'blob',
          })
        )
      })
      await waitFor(() => {
        expect(createObjectURLSpy).toHaveBeenCalledWith(statementBlob)
      })
      expect(anchorClickSpy).toHaveBeenCalledTimes(1)
      expect(clickedDownloadFilename).toBe('stmt_2026_11_v1.json')
      expect(revokeObjectURLSpy).toHaveBeenCalledWith('blob:statement-download')
    } finally {
      anchorClickSpy.mockRestore()
      Object.defineProperty(URL, 'createObjectURL', {
        configurable: true,
        writable: true,
        value: originalCreateObjectURL,
      })
      Object.defineProperty(URL, 'revokeObjectURL', {
        configurable: true,
        writable: true,
        value: originalRevokeObjectURL,
      })
    }
  })
})
