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
  MaaSProject,
  MaaSProjectDetail,
  MaaSProjectKey,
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
  id: 1,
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
  id: 2,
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
  id: 11,
  organization_id: 1,
  project_id: 101,
  catalog_model_id: 501,
  model_id: 'mdl_gpt_preview',
  operation_scenarios: [{ operation: 'chat', scenario: 'default' }],
  status: 'active',
  version: 4,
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
      if (url.endsWith('/model-policies')) {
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

    fireEvent.click(screen.getByRole('button', { name: 'I have saved this key' }))
    await waitFor(() => {
      expect(screen.queryByTestId('maas-created-raw-key')).not.toBeInTheDocument()
    })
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

  test('disables key management actions when project member lacks can_manage_keys permission', async () => {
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
      if (url === '/api/maas/v1/projects/proj_viewer/keys') {
        return Promise.resolve({
          data: {
            success: true,
            data: { items: [keyOne], total: 1, page: 1, size: 20 },
          },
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
      return Promise.reject(new Error(`Unexpected GET ${url}`))
    })

    renderWorkspace({
      initialOrganizationId: 'org_alpha',
      initialProjectId: 'proj_viewer',
    })

    const createBtn = await screen.findByRole('button', {
      name: /Create Project Key/i,
    })
    const revokeBtn = await screen.findByRole('button', { name: /Revoke Key/i })

    expect(createBtn).toBeDisabled()
    expect(revokeBtn).toBeDisabled()
  })
})
