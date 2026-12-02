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
// Whole-page UI interactions of the quota groups tab of My Keys and of the
// per-key limits in Add Key: each test clicks and types as a user would,
// then checks what the page shows and what request goes out. The mock
// backend keeps its groups in memory so a refetch shows the change.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { VendorKeys } from '..'
import type { VendorKey, VendorQuotaGroup } from '../types'
import { vendorKey } from './fixtures'

function group(overrides: Partial<VendorQuotaGroup> = {}): VendorQuotaGroup {
  return {
    id: 1,
    name: 'g1',
    cloud_type: 'aws',
    region: 'us-east-1',
    aws_api_type: 'invoke_model',
    status: 1,
    account_label: 'acct-main',
    declared_tpm: 200_000,
    declared_tpm_start: 50_000,
    declared_rpm: 100,
    declared_tpd: 0,
    daily_usd_limit: 0,
    limits: [],
    key_count: 0,
    key_declared_tpm_sum: 0,
    stats: [],
    ...overrides,
  }
}

const COOLDOWN_UNTIL = 1_800_000_000

function stat(
  overrides: Partial<NonNullable<VendorQuotaGroup['stats']>[number]>
) {
  return {
    model: '*',
    ep: 'rt',
    state: 'active',
    state_reason: '',
    state_since: null,
    cooldown_until: null,
    cooldown_count: 0,
    ramp_pct: 100,
    effective_tpm: 0,
    last_min_tokens: 0,
    last_min_requests: 0,
    last_min_rate_limited: 0,
    last_min_errors: 0,
    day_tokens: 0,
    day_usd: 0,
    updated_at: null,
    ...overrides,
  }
}

type Backend = {
  groups: VendorQuotaGroup[]
  keys: VendorKey[]
  deleteError?: string
}

function defaultBackend(): Backend {
  return {
    groups: [
      group({
        id: 1,
        name: 'g1',
        key_count: 1,
        key_declared_tpm_sum: 120_000,
        limits: [
          { model: 'claude-opus-5', declared_tpm: 150_000, declared_rpm: 60 },
        ],
        stats: [
          stat({
            model: '*',
            last_min_tokens: 4321,
            last_min_requests: 7,
            day_tokens: 98_765,
            day_usd: 12.5,
          }),
          stat({
            model: 'claude-opus-5',
            state: 'cooling',
            state_reason: 'rate_limited',
            cooldown_until: COOLDOWN_UNTIL,
            // Already counted in the whole-group row: never added again.
            last_min_tokens: 1000,
            last_min_requests: 3,
            day_tokens: 50_000,
            day_usd: 4,
          }),
        ],
      }),
      group({
        id: 2,
        name: 'g2',
        cloud_type: 'azure',
        region: '*',
        aws_api_type: '',
        account_label: '',
        status: 2,
      }),
    ],
    keys: [
      vendorKey({
        id: 1,
        name: 'k-member',
        quota_group_id: 1,
        quota_group_name: 'g1',
      }),
      vendorKey({ id: 2, name: 'k-free' }),
      vendorKey({
        id: 3,
        name: 'k-azure',
        type: 3,
        cloud_type: 'azure',
        pool_region: '',
      }),
      vendorKey({ id: 4, name: 'k-removed', pool_status: 'removed' }),
      vendorKey({ id: 5, name: 'k-other-region', pool_region: 'us-west-2' }),
    ],
  }
}

const ok = (data: unknown) => Promise.resolve({ data: { success: true, data } })

function mockApi(backend: Backend = defaultBackend()) {
  let nextId = 10
  const get = vi.spyOn(api, 'get').mockImplementation((url: string) => {
    if (url.startsWith('/api/supplier/summary')) {
      return ok({ keys: { active: 1 } })
    }
    if (url.startsWith('/api/supplier/quota_groups')) {
      return ok(backend.groups.map((item) => ({ ...item })))
    }
    if (url.startsWith('/api/channel/')) {
      return ok({
        items: backend.keys,
        total: backend.keys.length,
        page: 1,
        page_size: 100,
      })
    }
    return ok([])
  })
  const post = vi
    .spyOn(api, 'post')
    .mockImplementation((url: string, body?: unknown) => {
      if (url === '/api/supplier/quota_groups') {
        const created = group({
          ...(body as Partial<VendorQuotaGroup>),
          id: nextId++,
        })
        backend.groups = [...backend.groups, created]
        return ok(created)
      }
      if (url.endsWith('/keys')) return ok({ added: 1, removed: 1 })
      if (url === '/api/channel/') return ok({ ids: [9] })
      return ok(null)
    })
  const put = vi
    .spyOn(api, 'put')
    .mockImplementation((url: string, body?: unknown) => {
      const id = Number(url.split('/').pop())
      backend.groups = backend.groups.map((item) =>
        item.id === id
          ? { ...item, ...(body as Partial<VendorQuotaGroup>) }
          : item
      )
      return ok(backend.groups.find((item) => item.id === id))
    })
  const del = vi.spyOn(api, 'delete').mockImplementation((url: string) => {
    if (backend.deleteError) {
      return Promise.resolve({
        data: { success: false, message: backend.deleteError },
      })
    }
    const id = Number(url.split('/').pop())
    backend.groups = backend.groups.filter((item) => item.id !== id)
    return ok({ id })
  })
  return { get, post, put, del, backend }
}

function renderPage() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <VendorKeys />
    </QueryClientProvider>
  )
}

const groupListCalls = (get: ReturnType<typeof mockApi>['get']) =>
  get.mock.calls.filter(([url]) =>
    String(url).startsWith('/api/supplier/quota_groups')
  ).length

/** Opens the page and switches to the quota groups tab. */
async function openGroupsTab() {
  const user = userEvent.setup()
  renderPage()
  await screen.findByText('k-member')
  await user.click(screen.getByRole('tab', { name: 'Quota Groups' }))
  await screen.findByRole('button', { name: 'Edit g1' })
  return user
}

const rowOf = (name: string) => {
  const row = screen.getByText(name).closest('tr')
  expect(row).not.toBeNull()
  return row as HTMLElement
}

describe('My Keys quota groups tab UI interactions', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  it('switching to Quota Groups lists the groups with limits, states and usage', async () => {
    const { get } = mockApi()
    const user = userEvent.setup()
    renderPage()
    await screen.findByText('k-member')
    expect(groupListCalls(get)).toBe(0)
    expect(
      screen.queryByRole('button', { name: 'Edit g1' })
    ).not.toBeInTheDocument()

    await user.click(screen.getByRole('tab', { name: 'Quota Groups' }))
    await screen.findByText('g1')
    expect(groupListCalls(get)).toBe(1)
    // The key table is gone, the header action is New quota group.
    expect(screen.queryByText('k-member')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Add Key' })
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'New quota group' })
    ).toBeInTheDocument()

    const g1 = rowOf('g1')
    expect(within(g1).getByText(/acct-main/)).toBeInTheDocument()
    expect(within(g1).getByText(/invoke_model/)).toBeInTheDocument()
    expect(within(g1).getByText('us-east-1')).toBeInTheDocument()
    expect(within(g1).getByText(/TPM 200,000/)).toBeInTheDocument()
    expect(within(g1).getByText(/start 50,000/)).toBeInTheDocument()
    // Per-model limit summary.
    expect(g1).toHaveTextContent('claude-opus-5: TPM 150,000 · RPM 60')
    // States: the whole group is active, claude-opus-5 cools until a time.
    const whole = g1.querySelector('[data-group-stat="*|rt"]') as HTMLElement
    expect(within(whole).getByText('All models')).toBeInTheDocument()
    expect(
      whole.querySelector('[data-group-state="active"]')
    ).toHaveTextContent('Active')
    const cooling = g1.querySelector(
      '[data-group-stat="claude-opus-5|rt"]'
    ) as HTMLElement
    expect(
      cooling.querySelector('[data-group-state="cooling"]')
    ).toHaveTextContent('Cooling')
    expect(within(cooling).getByText('rate_limited')).toBeInTheDocument()
    expect(
      within(cooling).getByText(/^Until \d{4}-\d{2}-\d{2}/)
    ).toBeInTheDocument()
    // Key count, last minute and today come from the whole-group row.
    expect(within(g1).getByText('Key TPM sum 120K')).toBeInTheDocument()
    expect(within(g1).getByText('4.3K tokens')).toBeInTheDocument()
    expect(within(g1).getByText('7 requests')).toBeInTheDocument()
    expect(within(g1).getByText('98.8K tokens')).toBeInTheDocument()
    expect(within(g1).getByText('$12.50')).toBeInTheDocument()

    const g2 = rowOf('g2')
    expect(within(g2).getByText('Disabled')).toBeInTheDocument()
    expect(within(g2).getByText('Any region')).toBeInTheDocument()
    expect(within(g2).getByText('No data yet')).toBeInTheDocument()
  })

  it('New quota group: AWS API type follows the cloud, limit rows add and remove, the body is right, the list refreshes', async () => {
    const { post, get } = mockApi()
    const user = await openGroupsTab()
    await user.click(screen.getByRole('button', { name: 'New quota group' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('New quota group')).toBeInTheDocument()
    const create = within(dialog).getByRole('button', { name: 'Create' })
    // Name is required.
    expect(create).toBeDisabled()

    // AWS (the default) shows the API type; another cloud hides it.
    expect(within(dialog).getByLabelText('AWS API type')).toBeInTheDocument()
    await user.selectOptions(within(dialog).getByLabelText('Cloud'), 'azure')
    expect(
      within(dialog).queryByLabelText('AWS API type')
    ).not.toBeInTheDocument()
    await user.selectOptions(within(dialog).getByLabelText('Cloud'), 'aws')
    await user.selectOptions(
      within(dialog).getByLabelText('AWS API type'),
      'mantle'
    )

    await user.type(within(dialog).getByLabelText('Name'), 'new-group')
    expect(create).toBeEnabled()
    const region = within(dialog).getByLabelText('Region')
    await user.clear(region)
    await user.type(region, 'us-west-2')
    await user.type(within(dialog).getByLabelText('Account label'), 'acct-2')
    await user.type(within(dialog).getByLabelText('TPM limit'), '400000')
    await user.type(within(dialog).getByLabelText('Starting TPM'), '40000')
    await user.type(within(dialog).getByLabelText('RPM limit'), '200')
    await user.type(
      within(dialog).getByLabelText('Tokens per day limit'),
      '90000000'
    )
    await user.type(within(dialog).getByLabelText('Daily USD limit'), '250.5')

    // Two limit rows, then the first one removed.
    await user.click(
      within(dialog).getByRole('button', { name: 'Add model limit' })
    )
    await user.click(
      within(dialog).getByRole('button', { name: 'Add model limit' })
    )
    await user.type(
      within(dialog).getByLabelText('Model of limit 1'),
      'claude-opus-5'
    )
    await user.type(within(dialog).getByLabelText('TPM of limit 1'), '1000')
    await user.type(
      within(dialog).getByLabelText('Model of limit 2'),
      'claude-opus-5-5'
    )
    await user.type(within(dialog).getByLabelText('TPM of limit 2'), '300000')
    await user.type(within(dialog).getByLabelText('RPM of limit 2'), '90')
    await user.click(
      within(dialog).getByRole('button', { name: 'Remove limit 1' })
    )
    expect(
      within(dialog).queryByLabelText('Model of limit 2')
    ).not.toBeInTheDocument()
    expect(within(dialog).getByLabelText('Model of limit 1')).toHaveValue(
      'claude-opus-5-5'
    )

    const listCallsBefore = groupListCalls(get)
    await user.click(create)

    await waitFor(() =>
      expect(post).toHaveBeenCalledWith(
        '/api/supplier/quota_groups',
        expect.anything()
      )
    )
    const body = post.mock.calls.find(
      ([url]) => url === '/api/supplier/quota_groups'
    )?.[1]
    expect(body).toEqual({
      name: 'new-group',
      cloud_type: 'aws',
      region: 'us-west-2',
      aws_api_type: 'mantle',
      account_label: 'acct-2',
      declared_tpm: 400000,
      declared_tpm_start: 40000,
      declared_rpm: 200,
      declared_tpd: 90000000,
      daily_usd_limit: 250.5,
      status: 1,
      limits: [
        { model: 'claude-opus-5-5', declared_tpm: 300000, declared_rpm: 90 },
      ],
    })
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    )
    expect(await screen.findByText('new-group')).toBeInTheDocument()
    expect(groupListCalls(get)).toBeGreaterThan(listCallsBefore)
  })

  it('New quota group for a non-AWS cloud sends no aws_api_type', async () => {
    const { post } = mockApi()
    const user = await openGroupsTab()
    await user.click(screen.getByRole('button', { name: 'New quota group' }))
    const dialog = await screen.findByRole('dialog')
    await user.selectOptions(within(dialog).getByLabelText('Cloud'), 'gcp')
    await user.type(within(dialog).getByLabelText('Name'), 'vertex-group')
    await user.click(within(dialog).getByRole('button', { name: 'Create' }))
    await waitFor(() => expect(post).toHaveBeenCalled())
    const body = post.mock.calls[0][1] as Record<string, unknown>
    expect(body).toMatchObject({
      name: 'vertex-group',
      cloud_type: 'gcp',
      region: '*',
    })
    expect(body).not.toHaveProperty('aws_api_type')
  })

  it('New quota group: invalid values show errors and nothing is sent', async () => {
    const { post } = mockApi()
    const user = await openGroupsTab()
    await user.click(screen.getByRole('button', { name: 'New quota group' }))
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByLabelText('Name'), 'bad')
    const create = within(dialog).getByRole('button', { name: 'Create' })
    expect(create).toBeEnabled()

    const tpm = within(dialog).getByLabelText('TPM limit')
    await user.type(tpm, '-5')
    expect(tpm).toHaveAttribute('aria-invalid', 'true')
    expect(
      within(dialog).getByText('Enter a whole number of at least 0.')
    ).toBeInTheDocument()
    expect(create).toBeDisabled()
    await user.clear(tpm)
    await user.type(tpm, '1.5')
    expect(create).toBeDisabled()
    await user.clear(tpm)
    expect(create).toBeEnabled()

    const region = within(dialog).getByLabelText('Region')
    await user.clear(region)
    await user.type(region, 'US East')
    expect(region).toHaveAttribute('aria-invalid', 'true')
    expect(
      within(dialog).getByText(/Use \* for any region/)
    ).toBeInTheDocument()
    expect(create).toBeDisabled()
    await user.clear(region)
    await user.type(region, '*')

    // The same model twice is refused, as the backend does.
    await user.click(
      within(dialog).getByRole('button', { name: 'Add model limit' })
    )
    await user.click(
      within(dialog).getByRole('button', { name: 'Add model limit' })
    )
    await user.type(within(dialog).getByLabelText('Model of limit 1'), 'm')
    await user.type(within(dialog).getByLabelText('Model of limit 2'), 'm')
    expect(
      within(dialog).getByText('Enter each model once, without a comma.')
    ).toBeInTheDocument()
    expect(create).toBeDisabled()

    await user.click(create)
    expect(post).not.toHaveBeenCalled()
  })

  it('Edit: prefilled, shape locked while keys are in it, PUT sends only the changed TPM, the list refreshes', async () => {
    const { put } = mockApi()
    const user = await openGroupsTab()
    await user.click(screen.getByRole('button', { name: 'Edit g1' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('Edit quota group')).toBeInTheDocument()
    expect(within(dialog).getByLabelText('Name')).toHaveValue('g1')
    expect(within(dialog).getByLabelText('Account label')).toHaveValue(
      'acct-main'
    )
    expect(within(dialog).getByLabelText('Model of limit 1')).toHaveValue(
      'claude-opus-5'
    )
    // g1 holds a key: cloud, region and AWS API type cannot change.
    expect(within(dialog).getByLabelText('Cloud')).toBeDisabled()
    expect(within(dialog).getByLabelText('Region')).toBeDisabled()
    expect(within(dialog).getByLabelText('AWS API type')).toBeDisabled()
    const save = within(dialog).getByRole('button', { name: 'Save' })
    // Nothing changed yet.
    expect(save).toBeDisabled()

    const tpm = within(dialog).getByLabelText('TPM limit')
    expect(tpm).toHaveValue('200000')
    await user.clear(tpm)
    await user.type(tpm, '300000')
    await user.click(save)

    await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
    expect(put.mock.calls[0][0]).toBe('/api/supplier/quota_groups/1')
    expect(put.mock.calls[0][1]).toEqual({ declared_tpm: 300000 })
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    )
    expect(
      await within(rowOf('g1')).findByText(/TPM 300,000/)
    ).toBeInTheDocument()
  })

  it('Edit an empty group: cloud and region can change and are sent together', async () => {
    const { put } = mockApi()
    const user = await openGroupsTab()
    await user.click(screen.getByRole('button', { name: 'Edit g2' }))
    const dialog = await screen.findByRole('dialog')
    const region = within(dialog).getByLabelText('Region')
    expect(region).toBeEnabled()
    expect(
      within(dialog).queryByLabelText('AWS API type')
    ).not.toBeInTheDocument()
    await user.clear(region)
    await user.type(region, 'eastus')
    await user.click(within(dialog).getByRole('switch', { name: 'Enabled' }))
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
    // g2 was disabled (status 2); the switch turned it on.
    expect(put.mock.calls[0][1]).toEqual({
      status: 1,
      cloud_type: 'azure',
      region: 'eastus',
    })
  })

  it('Edit Cancel closes without a request', async () => {
    const { put } = mockApi()
    const user = await openGroupsTab()
    await user.click(screen.getByRole('button', { name: 'Edit g1' }))
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByLabelText('Name'), '-x')
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    )
    expect(put).not.toHaveBeenCalled()
  })

  it('Delete asks first, then deletes and the row goes away', async () => {
    const { del } = mockApi()
    const user = await openGroupsTab()
    await user.click(screen.getByRole('button', { name: 'Delete g2' }))
    const dialog = await screen.findByRole('alertdialog')
    expect(
      within(dialog).getByText('Delete quota group g2?')
    ).toBeInTheDocument()
    expect(del).not.toHaveBeenCalled()
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))
    await waitFor(() =>
      expect(del).toHaveBeenCalledWith('/api/supplier/quota_groups/2')
    )
    await waitFor(() =>
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    )
    await waitFor(() =>
      expect(screen.queryByText('g2')).not.toBeInTheDocument()
    )
  })

  it('Delete refused by the backend shows its message and keeps the group', async () => {
    const backend = defaultBackend()
    backend.deleteError =
      'quota_group_not_empty: the group still has keys that are not removed; move them out or remove them first'
    const { del } = mockApi(backend)
    const user = await openGroupsTab()
    await user.click(screen.getByRole('button', { name: 'Delete g1' }))
    const dialog = await screen.findByRole('alertdialog')
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))
    await waitFor(() =>
      expect(del).toHaveBeenCalledWith('/api/supplier/quota_groups/1')
    )
    expect(
      await within(dialog).findByText(
        /quota_group_not_empty: the group still has keys/
      )
    ).toBeInTheDocument()
    expect(screen.getByRole('alertdialog')).toBeInTheDocument()
    expect(screen.getByText('g1')).toBeInTheDocument()
  })

  it('Manage keys: lists fitting keys, checking adds and unchecking removes', async () => {
    const { post } = mockApi()
    const user = await openGroupsTab()
    await user.click(screen.getByRole('button', { name: 'Manage keys of g1' }))
    const dialog = await screen.findByRole('dialog')
    const member = await within(dialog).findByRole('checkbox', {
      name: 'Select k-member',
    })
    const free = within(dialog).getByRole('checkbox', { name: 'Select k-free' })
    expect(member).toBeChecked()
    expect(free).not.toBeChecked()
    // Other cloud, removed, and other region (g1 is us-east-1) are not listed.
    expect(within(dialog).queryByText('k-azure')).not.toBeInTheDocument()
    expect(within(dialog).queryByText('k-removed')).not.toBeInTheDocument()
    expect(within(dialog).queryByText('k-other-region')).not.toBeInTheDocument()
    const save = within(dialog).getByRole('button', { name: 'Save' })
    expect(save).toBeDisabled()

    await user.click(free)
    await user.click(member)
    expect(
      within(dialog).getByText('1 to add · 1 to remove')
    ).toBeInTheDocument()
    await user.click(save)

    await waitFor(() =>
      expect(post).toHaveBeenCalledWith('/api/supplier/quota_groups/1/keys', {
        add: [2],
        remove: [1],
      })
    )
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    )
  })
})

describe('Add Key per-key limits UI interactions', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  async function openAddKey() {
    const user = userEvent.setup()
    renderPage()
    await screen.findByText('k-member')
    await user.click(screen.getByRole('button', { name: 'Add Key' }))
    const dialog = await screen.findByRole('dialog')
    await user.type(
      within(dialog).getByLabelText('Key'),
      'AKIA|SECRET|us-east-1'
    )
    return { user, dialog }
  }

  it('sends the typed limits as tpm_limit, tpm_start, rpm_limit and daily_usd_limit', async () => {
    const { post } = mockApi()
    const { user, dialog } = await openAddKey()
    await user.type(within(dialog).getByLabelText('TPM limit'), '100000')
    await user.type(within(dialog).getByLabelText('Starting TPM'), '20000')
    await user.type(within(dialog).getByLabelText('RPM limit'), '60')
    await user.type(within(dialog).getByLabelText('Daily USD limit'), '12.5')
    await user.click(within(dialog).getByRole('button', { name: 'Submit' }))
    await waitFor(() =>
      expect(post).toHaveBeenCalledWith('/api/channel/', expect.anything())
    )
    const body = post.mock.calls[0][1] as { channel: Record<string, unknown> }
    expect(body.channel).toMatchObject({
      key: 'AKIA|SECRET|us-east-1',
      tpm_limit: 100000,
      tpm_start: 20000,
      rpm_limit: 60,
      daily_usd_limit: 12.5,
    })
  })

  it('leaves empty limits out of the request', async () => {
    const { post } = mockApi()
    const { user, dialog } = await openAddKey()
    await user.type(within(dialog).getByLabelText('RPM limit'), '0')
    await user.click(within(dialog).getByRole('button', { name: 'Submit' }))
    await waitFor(() => expect(post).toHaveBeenCalled())
    const body = post.mock.calls[0][1] as { channel: Record<string, unknown> }
    expect(body.channel.rpm_limit).toBe(0)
    expect(body.channel).not.toHaveProperty('tpm_limit')
    expect(body.channel).not.toHaveProperty('tpm_start')
    expect(body.channel).not.toHaveProperty('daily_usd_limit')
  })

  it('a negative or fractional TPM shows an error and sends nothing', async () => {
    const { post } = mockApi()
    const { user, dialog } = await openAddKey()
    const submit = within(dialog).getByRole('button', { name: 'Submit' })
    expect(submit).toBeEnabled()

    const tpm = within(dialog).getByLabelText('TPM limit')
    await user.type(tpm, '-1')
    expect(tpm).toHaveAttribute('aria-invalid', 'true')
    expect(
      within(dialog).getByText('Enter a whole number of at least 0.')
    ).toBeInTheDocument()
    expect(submit).toBeDisabled()
    await user.click(submit)

    await user.clear(tpm)
    await user.type(tpm, '1.5')
    expect(
      within(dialog).getByText('Enter a whole number of at least 0.')
    ).toBeInTheDocument()
    expect(submit).toBeDisabled()

    await user.clear(tpm)
    const usd = within(dialog).getByLabelText('Daily USD limit')
    await user.type(usd, '-2')
    expect(
      within(dialog).getByText('Enter an amount of at least 0 and below 1e12.')
    ).toBeInTheDocument()
    expect(submit).toBeDisabled()
    await user.click(submit)
    expect(post).not.toHaveBeenCalled()

    await user.clear(usd)
    expect(submit).toBeEnabled()
  })
})
