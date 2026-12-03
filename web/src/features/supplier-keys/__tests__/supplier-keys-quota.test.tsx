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
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

import { vendorKey } from '@/features/vendor-keys/__tests__/fixtures'
import { formatUnixTime } from '@/features/vendor-keys/lib/format'
import { api } from '@/lib/api'

import { SupplierKeys } from '../index'
import type {
  QuotaGroup,
  QuotaGroupStat,
  SupplierKey,
  SupplierKeysPage,
} from '../types'

// The whole page against a fake backend that keeps keys and quota groups and
// applies every write, so each interaction is checked both by the request it
// sends and by what the page shows afterwards.

const SUPPLIERS = [
  { id: 2, code: 'supplier-a', name: 'A', status: 1 },
  { id: 3, code: 'supplier-b', name: 'B', status: 1 },
]

const COOLDOWN_UNTIL = 1_800_000_000

function key(
  id: number,
  name: string,
  supplierId: number,
  overrides: Partial<SupplierKey> = {}
): SupplierKey {
  const supplier = SUPPLIERS.find((item) => item.id === supplierId)
  return {
    ...vendorKey({ id, name }),
    aws_api_type: 'invoke_model',
    supplier_id: supplierId,
    supplier_code: supplier?.code ?? '',
    supplier_name: supplier?.name ?? '',
    ...overrides,
  }
}

function stat(overrides: Partial<QuotaGroupStat>): QuotaGroupStat {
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

function group(
  id: number,
  name: string,
  supplierId: number,
  overrides: Partial<QuotaGroup> = {}
): QuotaGroup {
  return {
    id,
    supplier_id: supplierId,
    name,
    cloud_type: 'aws',
    region: '*',
    aws_api_type: 'invoke_model',
    account_label: '',
    declared_tpm: 0,
    declared_tpm_start: 0,
    declared_rpm: 0,
    declared_tpd: 0,
    daily_usd_limit: 0,
    status: 1,
    created_at: 1_700_000_000,
    updated_at: 1_700_000_000,
    limits: [],
    key_count: 0,
    key_declared_tpm_sum: 0,
    stats: [],
    usage: {
      requests_total: 0,
      rate_limited_total: 0,
      errors_total: 0,
      input_tokens_total: 0,
      output_tokens_total: 0,
      cache_read_tokens_total: 0,
      cache_write_tokens_total: 0,
      usd_total: 0,
    },
    ...overrides,
  }
}

function defaultKeys(): SupplierKey[] {
  return [
    key(11, 'aws-a1', 2, {
      tpm_limit: 1000,
      tpm_start: 100,
      rpm_limit: 50,
      daily_usd_limit: 5,
      quota_group_id: 101,
    }),
    key(12, 'aws-a2', 2, { pool_region: 'us-west-2' }),
    key(15, 'mantle-a', 2, { aws_api_type: 'mantle' }),
    key(13, 'gcp-b1', 3, {
      type: 41,
      cloud_type: 'gcp',
      aws_api_type: undefined,
      pool_region: 'us-central1',
    }),
  ]
}

function defaultGroups(): QuotaGroup[] {
  return [
    group(101, 'a-east', 2, {
      region: 'us-east-1',
      account_label: 'acct-a',
      declared_tpm: 400000,
      declared_tpm_start: 20000,
      declared_rpm: 300,
      declared_tpd: 9000000,
      daily_usd_limit: 120,
      limits: [
        { model: 'claude-opus-5', declared_tpm: 250000, declared_rpm: 100 },
      ],
      stats: [
        stat({
          last_min_tokens: 1200,
          last_min_requests: 7,
          last_min_rate_limited: 1,
          day_tokens: 50000,
          day_usd: 3.5,
        }),
        stat({
          model: 'claude-opus-5',
          state: 'cooling',
          cooldown_until: COOLDOWN_UNTIL,
        }),
      ],
    }),
    group(102, 'a-any', 2),
    group(103, 'a-mantle', 2, { aws_api_type: 'mantle' }),
    group(104, 'a-gcp', 2, { cloud_type: 'gcp', aws_api_type: '' }),
    group(201, 'b-gcp', 3, { cloud_type: 'gcp', aws_api_type: '' }),
  ]
}

type Recorded = { method: string; url: string; body?: unknown }

type Failure = { method: string; url: RegExp; message: string }

function setup(keys: SupplierKey[] = defaultKeys()) {
  const server = {
    keys,
    groups: defaultGroups(),
    nextGroupId: 900,
    failures: [] as Failure[],
  }
  const requests: Recorded[] = []

  /** Keys carry their group's name; groups count their keys. */
  const keysView = () =>
    server.keys.map((item) => ({
      ...item,
      quota_group_name:
        server.groups.find((g) => g.id === item.quota_group_id)?.name ?? '',
    }))
  const groupsView = () =>
    server.groups.map((g) => ({
      ...g,
      key_count: server.keys.filter((item) => item.quota_group_id === g.id)
        .length,
    }))

  const answer = (method: string, url: string, body?: unknown) => {
    requests.push({ method, url, body })
    const failure = server.failures.find(
      (item) => item.method === method && item.url.test(url)
    )
    if (failure) {
      return { data: { success: false, message: failure.message } }
    }
    return null
  }
  const ok = (data: unknown) => ({ data: { success: true, data } })

  vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    const failed = answer('GET', url)
    if (failed) return failed
    if (url === '/api/pool/suppliers') return ok(SUPPLIERS)
    if (url.startsWith('/api/pool/keys?')) {
      const params = new URLSearchParams(url.split('?')[1])
      const supplierId = Number(params.get('supplier_id') ?? 0)
      const items = keysView().filter(
        (item) => !supplierId || item.supplier_id === supplierId
      )
      const page: SupplierKeysPage = {
        items,
        total: items.length,
        page: 1,
        page_size: Number(params.get('page_size') ?? 50),
        summary: {
          keys_total: items.length,
          usd_total: 0,
          pool_status_counts: {},
          suppliers: [],
        },
      }
      return ok(page)
    }
    if (url.startsWith('/api/pool/quota_groups')) {
      const params = new URLSearchParams(url.split('?')[1] ?? '')
      const supplierId = Number(params.get('supplier_id') ?? 0)
      return ok(
        groupsView().filter((g) => !supplierId || g.supplier_id === supplierId)
      )
    }
    throw new Error(`unexpected GET ${url}`)
  })

  vi.spyOn(api, 'put').mockImplementation(
    async (url: string, body?: unknown) => {
      const failed = answer('PUT', url, body)
      if (failed) return failed
      if (url === '/api/channel/') {
        const update = body as Record<string, number>
        server.keys = server.keys.map((item) =>
          item.id === update.id ? { ...item, ...update } : item
        )
        return ok({ id: update.id })
      }
      const match = url.match(/^\/api\/pool\/quota_groups\/(\d+)$/)
      if (match) {
        const id = Number(match[1])
        server.groups = server.groups.map((g) =>
          g.id === id ? { ...g, ...(body as Partial<QuotaGroup>) } : g
        )
        return ok(server.groups.find((g) => g.id === id))
      }
      throw new Error(`unexpected PUT ${url}`)
    }
  )

  vi.spyOn(api, 'post').mockImplementation(
    async (url: string, body?: unknown) => {
      const failed = answer('POST', url, body)
      if (failed) return failed
      if (url === '/api/pool/quota_groups') {
        const input = body as Partial<QuotaGroup> & { supplier_id: number }
        const created = group(server.nextGroupId++, input.name ?? '', 0, {
          ...input,
        })
        server.groups = [...server.groups, created]
        return ok(created)
      }
      const match = url.match(/^\/api\/pool\/quota_groups\/(\d+)\/keys$/)
      if (match) {
        const id = Number(match[1])
        const change = body as { add: number[]; remove: number[] }
        server.keys = server.keys.map((item) => {
          if (change.add.includes(item.id)) {
            return { ...item, quota_group_id: id }
          }
          if (change.remove.includes(item.id)) {
            return { ...item, quota_group_id: 0 }
          }
          return item
        })
        return ok({ added: change.add.length, removed: change.remove.length })
      }
      throw new Error(`unexpected POST ${url}`)
    }
  )

  vi.spyOn(api, 'delete').mockImplementation(async (url: string) => {
    const failed = answer('DELETE', url)
    if (failed) return failed
    const match = url.match(/^\/api\/pool\/quota_groups\/(\d+)$/)
    if (match) {
      const id = Number(match[1])
      server.groups = server.groups.filter((g) => g.id !== id)
      return ok({ id })
    }
    throw new Error(`unexpected DELETE ${url}`)
  })

  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <SupplierKeys />
    </QueryClientProvider>
  )
  const writes = () => requests.filter((r) => r.method !== 'GET')
  return {
    server,
    requests,
    writes,
    gets: (prefix: string) =>
      requests.filter((r) => r.method === 'GET' && r.url.startsWith(prefix)),
    user: userEvent.setup(),
  }
}

function rowOf(name: string): HTMLElement {
  const cell = screen
    .getAllByText(name)
    .find((item) => item.closest('tr') && item.closest('[role="tabpanel"]'))
  const row = cell?.closest('tr')
  if (!row) throw new Error(`no row for ${name}`)
  return row as HTMLElement
}

async function openGroupsTab(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('tab', { name: 'Quota Groups' }))
  await screen.findByText('a-east')
}

/** Names in the first column of the quota group table, in order. */
function listedGroupNames(): string[] {
  // hidden: an open dialog makes the page behind it aria-hidden.
  const panel = screen.getByRole('tabpanel', { hidden: true })
  const table = within(panel).getByRole('table', { hidden: true })
  return within(table)
    .getAllByRole('row', { hidden: true })
    .slice(1)
    .map((row) => row.querySelector('td:first-child .font-medium'))
    .filter((cell): cell is Element => cell !== null)
    .map((cell) => cell.textContent ?? '')
}

describe('Key tab: Edit limits', () => {
  it('opens prefilled, saves only id, limits and group, closes and refreshes', async () => {
    const { user, writes, gets } = setup()
    await screen.findByText('aws-a1')
    expect(gets('/api/pool/quota_groups')).toHaveLength(0)
    expect(screen.queryByRole('dialog')).toBeNull()

    await user.click(
      screen.getByRole('button', { name: 'Edit limits of aws-a1' })
    )
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('Edit limits')).toBeInTheDocument()
    expect(within(dialog).getByLabelText('TPM limit')).toHaveValue('1000')
    expect(within(dialog).getByLabelText('Starting TPM')).toHaveValue('100')
    expect(within(dialog).getByLabelText('RPM limit')).toHaveValue('50')
    expect(within(dialog).getByLabelText('Daily USD limit')).toHaveValue('5')
    // No other key field is editable here.
    expect(within(dialog).queryByLabelText('Name')).toBeNull()
    expect(within(dialog).queryByLabelText('Models')).toBeNull()

    // Only the supplier's groups that fit the key: aws, invoke_model, us-east-1.
    const groupSelect = within(dialog).getByLabelText('Quota Group')
    await waitFor(() =>
      expect(
        within(groupSelect)
          .getAllByRole('option')
          .map((o) => o.textContent)
      ).toEqual(['None', 'a-east (us-east-1)', 'a-any (*)'])
    )
    expect(groupSelect).toHaveValue('101')
    expect(gets('/api/pool/quota_groups').at(-1)?.url).toBe(
      '/api/pool/quota_groups?supplier_id=2'
    )

    const tpm = within(dialog).getByLabelText('TPM limit')
    await user.clear(tpm)
    await user.type(tpm, '2000')
    await user.selectOptions(groupSelect, '102')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(writes()).toEqual([
      {
        method: 'PUT',
        url: '/api/channel/',
        body: {
          id: 11,
          tpm_limit: 2000,
          tpm_start: 100,
          rpm_limit: 50,
          daily_usd_limit: 5,
          quota_group_id: 102,
        },
      },
    ])
    // The list is fetched again and shows what the backend now has.
    await waitFor(() =>
      expect(
        within(rowOf('aws-a1')).getByTestId('limits-11')
      ).toHaveTextContent('TPM 2,000')
    )
    expect(within(rowOf('aws-a1')).getByText('a-any')).toBeInTheDocument()
  })

  it('shows an error for an invalid value and sends nothing', async () => {
    const { user, writes } = setup()
    await screen.findByText('aws-a1')
    await user.click(
      screen.getByRole('button', { name: 'Edit limits of aws-a1' })
    )
    const dialog = await screen.findByRole('dialog')
    const tpm = within(dialog).getByLabelText('TPM limit')
    const save = within(dialog).getByRole('button', { name: 'Save' })

    await user.clear(tpm)
    await user.type(tpm, '-5')
    expect(tpm).toHaveAttribute('aria-invalid', 'true')
    expect(
      within(dialog).getByText('Enter a whole number of at least 0')
    ).toBeInTheDocument()
    expect(save).toBeDisabled()
    await user.type(tpm, '{Enter}')

    const rpm = within(dialog).getByLabelText('RPM limit')
    await user.clear(rpm)
    await user.type(rpm, '1.5')
    expect(rpm).toHaveAttribute('aria-invalid', 'true')
    const usd = within(dialog).getByLabelText('Daily USD limit')
    await user.clear(usd)
    await user.type(usd, 'abc')
    expect(
      within(dialog).getByText('Enter an amount of at least 0')
    ).toBeInTheDocument()
    await user.click(save)
    expect(writes()).toEqual([])
    expect(screen.getByRole('dialog')).toBeInTheDocument()

    // Fixed values enable Save again.
    await user.clear(tpm)
    await user.type(tpm, '10')
    await user.clear(rpm)
    await user.type(rpm, '2')
    await user.clear(usd)
    await user.type(usd, '1.25')
    expect(save).toBeEnabled()
    expect(within(dialog).queryByText(/^Enter /)).toBeNull()
  })

  it('shows the Base URL of an Azure key read only and does not send it', async () => {
    const baseUrl = 'https://my-apim.azure-api.net/cloud/v1/messages'
    const { user, writes } = setup([
      ...defaultKeys(),
      key(16, 'azure-a', 2, {
        type: 3,
        cloud_type: 'azure',
        aws_api_type: undefined,
        base_url: baseUrl,
      }),
    ])
    await screen.findByText('azure-a')
    await user.click(
      screen.getByRole('button', { name: 'Edit limits of azure-a' })
    )
    const dialog = await screen.findByRole('dialog')
    const input = within(dialog).getByLabelText('Base URL')
    expect(input).toHaveValue(baseUrl)
    expect(input).toHaveAttribute('readonly')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(writes()).toHaveLength(1)
    expect(writes()[0].body).not.toHaveProperty('base_url')
  })

  it('shows no Base URL row for a key without one', async () => {
    const { user } = setup()
    await screen.findByText('aws-a1')
    await user.click(
      screen.getByRole('button', { name: 'Edit limits of aws-a1' })
    )
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).queryByLabelText('Base URL')).toBeNull()
  })

  it('Cancel closes without a request and drops the changes', async () => {
    const { user, writes } = setup()
    await screen.findByText('aws-a1')
    await user.click(
      screen.getByRole('button', { name: 'Edit limits of aws-a1' })
    )
    let dialog = await screen.findByRole('dialog')
    const tpm = within(dialog).getByLabelText('TPM limit')
    await user.clear(tpm)
    await user.type(tpm, '999')
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(writes()).toEqual([])

    await user.click(
      screen.getByRole('button', { name: 'Edit limits of aws-a1' })
    )
    dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByLabelText('TPM limit')).toHaveValue('1000')
  })

  it('keeps the dialog open and shows the backend error', async () => {
    const { user, server, writes } = setup()
    server.failures.push({
      method: 'PUT',
      url: /^\/api\/channel\/$/,
      message:
        'changing quota_group_id requires the channel sensitive write permission',
    })
    await screen.findByText('aws-a2')
    await user.click(
      screen.getByRole('button', { name: 'Edit limits of aws-a2' })
    )
    const dialog = await screen.findByRole('dialog')
    const groupSelect = within(dialog).getByLabelText('Quota Group')
    // us-west-2 fits only the any-region group.
    await waitFor(() =>
      expect(
        within(groupSelect)
          .getAllByRole('option')
          .map((o) => o.textContent)
      ).toEqual(['None', 'a-any (*)'])
    )
    await user.selectOptions(groupSelect, '102')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(
      await within(dialog).findByText(
        'changing quota_group_id requires the channel sensitive write permission'
      )
    ).toBeInTheDocument()
    expect(screen.getByRole('dialog')).toBeInTheDocument()
    expect(writes()).toHaveLength(1)
    expect(within(rowOf('aws-a2')).queryByText('a-any')).toBeNull()
  })
})

describe('Quota Groups tab', () => {
  it('lists every group with its supplier, limits, state and usage', async () => {
    const { user, gets } = setup()
    await screen.findByText('aws-a1')
    await openGroupsTab(user)

    expect(gets('/api/pool/quota_groups').at(-1)?.url).toBe(
      '/api/pool/quota_groups'
    )
    expect(listedGroupNames()).toEqual([
      'a-east',
      'a-any',
      'a-mantle',
      'a-gcp',
      'b-gcp',
    ])
    const panel = screen.getByRole('tabpanel')
    expect(
      within(panel).getByRole('columnheader', { name: 'Supplier' })
    ).toBeInTheDocument()
    expect(within(rowOf('b-gcp')).getByText('supplier-b · B')).toBeVisible()

    const row = within(rowOf('a-east'))
    expect(row.getByText('supplier-a · A')).toBeVisible()
    expect(row.getByText('aws · us-east-1 · invoke_model')).toBeVisible()
    expect(row.getByText('acct-a')).toBeVisible()
    const declared = row.getByTestId('declared-101')
    expect(declared).toHaveTextContent('TPM 400,000')
    expect(declared).toHaveTextContent('Starting TPM 20,000')
    expect(declared).toHaveTextContent('RPM 300')
    expect(declared).toHaveTextContent('Tokens a day 9,000,000')
    expect(declared).toHaveTextContent('$120')
    expect(row.getByText('claude-opus-5: TPM 250,000 · RPM 100')).toBeVisible()
    expect(row.getByTestId('key-count-101')).toHaveTextContent('1')
    expect(row.getByText('All models · Active')).toBeVisible()
    expect(row.getByText('claude-opus-5 · Cooling')).toBeVisible()
    expect(
      row.getByText(`Cooling until ${formatUnixTime(COOLDOWN_UNTIL)}`)
    ).toBeVisible()
    expect(row.getByText('1.2K tokens')).toBeVisible()
    expect(row.getByText('7 requests · 1 rate limited')).toBeVisible()
    expect(row.getByText('50K tokens')).toBeVisible()
    expect(row.getByText('$3.50')).toBeVisible()
    expect(within(rowOf('a-any')).getByText('No stats yet')).toBeVisible()

    // Back to Key: the key table is there again.
    await user.click(screen.getByRole('tab', { name: 'Keys' }))
    expect(await screen.findByText('aws-a1')).toBeInTheDocument()
  })

  it('filters by supplier with supplier_id and hides the supplier column', async () => {
    const { user, gets } = setup()
    await screen.findByText('aws-a1')
    await openGroupsTab(user)

    const panel = screen.getByRole('tabpanel')
    const select = within(panel).getByRole('combobox', { name: 'Supplier' })
    await user.selectOptions(select, '3')

    await waitFor(() => expect(listedGroupNames()).toEqual(['b-gcp']))
    expect(gets('/api/pool/quota_groups').at(-1)?.url).toBe(
      '/api/pool/quota_groups?supplier_id=3'
    )
    expect(
      within(panel).queryByRole('columnheader', { name: 'Supplier' })
    ).toBeNull()

    await user.selectOptions(select, '')
    await waitFor(() => expect(listedGroupNames()).toHaveLength(5))
  })

  it('creates a group of the picked supplier', async () => {
    const { user, writes } = setup()
    await screen.findByText('aws-a1')
    await openGroupsTab(user)

    const newButton = screen.getByRole('button', { name: 'New quota group' })
    expect(newButton).toBeDisabled()
    expect(
      screen.getByText('Pick a supplier to create a quota group.')
    ).toBeVisible()
    await user.selectOptions(
      within(screen.getByRole('tabpanel')).getByRole('combobox', {
        name: 'Supplier',
      }),
      '2'
    )
    await waitFor(() => expect(newButton).toBeEnabled())
    await user.click(newButton)

    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('New quota group')).toBeInTheDocument()
    expect(
      within(dialog).getByText('Supplier: supplier-a · A')
    ).toBeInTheDocument()
    // aws_api_type is for AWS only.
    expect(within(dialog).getByLabelText('AWS API type')).toBeInTheDocument()
    await user.selectOptions(within(dialog).getByLabelText('Cloud'), 'gcp')
    expect(within(dialog).queryByLabelText('AWS API type')).toBeNull()
    await user.selectOptions(within(dialog).getByLabelText('Cloud'), 'aws')
    await user.selectOptions(
      within(dialog).getByLabelText('AWS API type'),
      'mantle'
    )

    await user.type(within(dialog).getByLabelText('Name'), 'a-new')
    const region = within(dialog).getByLabelText('Region')
    await user.clear(region)
    await user.type(region, 'us-east-2')
    await user.type(within(dialog).getByLabelText('Account label'), 'acct-new')
    const tpm = within(dialog).getByLabelText('TPM limit')
    await user.clear(tpm)
    await user.type(tpm, '500000')
    const usd = within(dialog).getByLabelText('Daily USD limit')
    await user.clear(usd)
    await user.type(usd, '42.5')

    // Two limit rows, the first removed again.
    const addLimit = within(dialog).getByRole('button', {
      name: 'Add model limit',
    })
    await user.click(addLimit)
    await user.click(addLimit)
    expect(within(dialog).getAllByTestId('quota-group-limit-row')).toHaveLength(
      2
    )
    await user.type(
      within(dialog).getByLabelText('Model of limit 1'),
      'claude-opus-5'
    )
    await user.type(
      within(dialog).getByLabelText('Model of limit 2'),
      'claude-opus-5-5'
    )
    const tpm2 = within(dialog).getByLabelText('TPM of limit 2')
    await user.clear(tpm2)
    await user.type(tpm2, '1000')
    const rpm2 = within(dialog).getByLabelText('RPM of limit 2')
    await user.clear(rpm2)
    await user.type(rpm2, '20')
    await user.click(
      within(dialog).getByRole('button', { name: 'Remove limit 1' })
    )
    expect(within(dialog).getAllByTestId('quota-group-limit-row')).toHaveLength(
      1
    )
    expect(within(dialog).getByLabelText('Model of limit 1')).toHaveValue(
      'claude-opus-5-5'
    )

    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(writes()).toEqual([
      {
        method: 'POST',
        url: '/api/pool/quota_groups',
        body: {
          supplier_id: 2,
          name: 'a-new',
          cloud_type: 'aws',
          region: 'us-east-2',
          aws_api_type: 'mantle',
          account_label: 'acct-new',
          declared_tpm: 500000,
          declared_tpm_start: 0,
          declared_rpm: 0,
          declared_tpd: 0,
          daily_usd_limit: 42.5,
          status: 1,
          limits: [
            { model: 'claude-opus-5-5', declared_tpm: 1000, declared_rpm: 20 },
          ],
        },
      },
    ])
    await waitFor(() => expect(listedGroupNames()).toContain('a-new'))
    expect(
      within(rowOf('a-new')).getByText('aws · us-east-2 · mantle')
    ).toBeVisible()
  })

  it('sends no aws_api_type for a non-AWS group', async () => {
    const { user, writes } = setup()
    await screen.findByText('aws-a1')
    await openGroupsTab(user)
    await user.selectOptions(
      within(screen.getByRole('tabpanel')).getByRole('combobox', {
        name: 'Supplier',
      }),
      '3'
    )
    await user.click(
      await screen.findByRole('button', { name: 'New quota group' })
    )
    const dialog = await screen.findByRole('dialog')
    await user.selectOptions(within(dialog).getByLabelText('Cloud'), 'gcp')
    await user.type(within(dialog).getByLabelText('Name'), 'b-new')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    const body = writes()[0].body as Record<string, unknown>
    expect(body.supplier_id).toBe(3)
    expect(body.cloud_type).toBe('gcp')
    expect(body.region).toBe('*')
    expect(body).not.toHaveProperty('aws_api_type')
  })

  it('refuses an invalid group form without a request', async () => {
    const { user, writes } = setup()
    await screen.findByText('aws-a1')
    await openGroupsTab(user)
    await user.selectOptions(
      within(screen.getByRole('tabpanel')).getByRole('combobox', {
        name: 'Supplier',
      }),
      '2'
    )
    await user.click(
      await screen.findByRole('button', { name: 'New quota group' })
    )
    const dialog = await screen.findByRole('dialog')
    const save = within(dialog).getByRole('button', { name: 'Save' })

    // Empty name.
    await user.click(save)
    expect(within(dialog).getByText('Name is required')).toBeInTheDocument()
    expect(within(dialog).getByLabelText('Name')).toHaveAttribute(
      'aria-invalid',
      'true'
    )

    await user.type(within(dialog).getByLabelText('Name'), 'dup')
    const rpm = within(dialog).getByLabelText('RPM limit')
    await user.clear(rpm)
    await user.type(rpm, '-1')
    const region = within(dialog).getByLabelText('Region')
    await user.clear(region)
    await user.type(region, 'US East')
    const addLimit = within(dialog).getByRole('button', {
      name: 'Add model limit',
    })
    await user.click(addLimit)
    await user.click(addLimit)
    await user.type(within(dialog).getByLabelText('Model of limit 1'), 'm1')
    await user.type(within(dialog).getByLabelText('Model of limit 2'), 'm1')
    await user.click(save)

    expect(within(dialog).queryByText('Name is required')).toBeNull()
    expect(
      within(dialog).getByText('Enter a whole number of at least 0')
    ).toBeInTheDocument()
    expect(
      within(dialog).getByText(
        'Use * for any region, or a region name of lower-case letters, digits and -'
      )
    ).toBeInTheDocument()
    expect(
      within(dialog).getByText('This model is listed twice')
    ).toBeInTheDocument()
    expect(writes()).toEqual([])
    expect(screen.getByRole('dialog')).toBeInTheDocument()
  })

  it('shows the backend error when creating fails and stays open', async () => {
    const { user, server } = setup()
    server.failures.push({
      method: 'POST',
      url: /^\/api\/pool\/quota_groups$/,
      message: 'quota group name already exists for this supplier',
    })
    await screen.findByText('aws-a1')
    await openGroupsTab(user)
    await user.selectOptions(
      within(screen.getByRole('tabpanel')).getByRole('combobox', {
        name: 'Supplier',
      }),
      '2'
    )
    await user.click(
      await screen.findByRole('button', { name: 'New quota group' })
    )
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByLabelText('Name'), 'a-east')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(
      await within(dialog).findByText(
        'quota group name already exists for this supplier'
      )
    ).toBeInTheDocument()
    expect(screen.getByRole('dialog')).toBeInTheDocument()
  })

  it('edits a group with keys: shape locked and not sent, other fields saved', async () => {
    const { user, writes } = setup()
    await screen.findByText('aws-a1')
    await openGroupsTab(user)

    await user.click(
      screen.getByRole('button', { name: 'Edit quota group a-east' })
    )
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('Edit quota group')).toBeInTheDocument()
    expect(within(dialog).getByLabelText('Name')).toHaveValue('a-east')
    expect(within(dialog).getByLabelText('TPM limit')).toHaveValue('400000')
    expect(within(dialog).getByLabelText('Model of limit 1')).toHaveValue(
      'claude-opus-5'
    )
    // One key is in the group: cloud, region and API type cannot change.
    expect(within(dialog).getByLabelText('Cloud')).toBeDisabled()
    expect(within(dialog).getByLabelText('Region')).toBeDisabled()
    expect(within(dialog).getByLabelText('AWS API type')).toBeDisabled()

    const name = within(dialog).getByLabelText('Name')
    await user.clear(name)
    await user.type(name, 'a-east-2')
    const rpm = within(dialog).getByLabelText('RPM limit')
    await user.clear(rpm)
    await user.type(rpm, '600')
    await user.selectOptions(within(dialog).getByLabelText('Status'), '2')
    await user.click(
      within(dialog).getByRole('button', { name: 'Remove limit 1' })
    )
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(writes()).toEqual([
      {
        method: 'PUT',
        url: '/api/pool/quota_groups/101',
        body: {
          name: 'a-east-2',
          account_label: 'acct-a',
          declared_tpm: 400000,
          declared_tpm_start: 20000,
          declared_rpm: 600,
          declared_tpd: 9000000,
          daily_usd_limit: 120,
          status: 2,
          limits: [],
        },
      },
    ])
    await waitFor(() => expect(listedGroupNames()).toContain('a-east-2'))
    const row = within(rowOf('a-east-2'))
    expect(row.getByTestId('declared-101')).toHaveTextContent('RPM 600')
    expect(row.getByText('Disabled')).toBeVisible()
  })

  it('edits an empty group: shape editable and sent', async () => {
    const { user, writes } = setup()
    await screen.findByText('aws-a1')
    await openGroupsTab(user)

    await user.click(
      screen.getByRole('button', { name: 'Edit quota group a-any' })
    )
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByLabelText('Cloud')).toBeEnabled()
    const region = within(dialog).getByLabelText('Region')
    expect(region).toBeEnabled()
    await user.clear(region)
    await user.type(region, 'eu-west-1')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    const [put] = writes()
    expect(put.method).toBe('PUT')
    expect(put.url).toBe('/api/pool/quota_groups/102')
    expect(put.body).toMatchObject({
      cloud_type: 'aws',
      region: 'eu-west-1',
      aws_api_type: 'invoke_model',
    })
    expect(put.body).not.toHaveProperty('supplier_id')
    expect(
      await within(rowOf('a-any')).findByText('aws · eu-west-1 · invoke_model')
    ).toBeVisible()
  })

  it('deletes a group after confirmation; Cancel sends nothing', async () => {
    const { user, writes } = setup()
    await screen.findByText('aws-a1')
    await openGroupsTab(user)

    await user.click(
      screen.getByRole('button', { name: 'Delete quota group a-gcp' })
    )
    let confirm = await screen.findByRole('alertdialog')
    expect(
      within(confirm).getByText('Delete quota group a-gcp?')
    ).toBeInTheDocument()
    await user.click(within(confirm).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    expect(writes()).toEqual([])
    expect(listedGroupNames()).toContain('a-gcp')

    await user.click(
      screen.getByRole('button', { name: 'Delete quota group a-gcp' })
    )
    confirm = await screen.findByRole('alertdialog')
    await user.click(within(confirm).getByRole('button', { name: 'Delete' }))

    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    expect(writes()).toEqual([
      { method: 'DELETE', url: '/api/pool/quota_groups/104', body: undefined },
    ])
    await waitFor(() => expect(listedGroupNames()).not.toContain('a-gcp'))
  })

  it('shows why the backend refuses a delete and keeps the group', async () => {
    const { user, server, writes } = setup()
    server.failures.push({
      method: 'DELETE',
      url: /\/101$/,
      message:
        'quota_group_not_empty: the group still has keys that are not removed; move them out or remove them first',
    })
    await screen.findByText('aws-a1')
    await openGroupsTab(user)

    await user.click(
      screen.getByRole('button', { name: 'Delete quota group a-east' })
    )
    const confirm = await screen.findByRole('alertdialog')
    await user.click(within(confirm).getByRole('button', { name: 'Delete' }))

    expect(
      await within(confirm).findByText(/^quota_group_not_empty: /)
    ).toBeInTheDocument()
    expect(screen.getByRole('alertdialog')).toBeInTheDocument()
    expect(writes()).toHaveLength(1)
    expect(listedGroupNames()).toContain('a-east')
  })

  it('manages the keys of a group: only its supplier, add and remove', async () => {
    const { user, writes, gets } = setup()
    await screen.findByText('aws-a1')
    await openGroupsTab(user)
    expect(
      within(rowOf('a-any')).getByTestId('key-count-102')
    ).toHaveTextContent('0')

    await user.click(
      screen.getByRole('button', { name: 'Manage keys of a-any' })
    )
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('Keys of a-any')).toBeInTheDocument()
    await within(dialog).findByTestId('group-key-11')
    expect(
      gets('/api/pool/keys?').some((r) => {
        const params = new URLSearchParams(r.url.split('?')[1])
        return (
          params.get('supplier_id') === '2' && params.get('page_size') === '100'
        )
      })
    ).toBe(true)
    // Supplier B's key is not listed; the mantle key does not fit.
    expect(within(dialog).queryByTestId('group-key-13')).toBeNull()
    const mantle = within(dialog).getByRole('checkbox', {
      name: 'Select mantle-a',
    })
    expect(mantle).toHaveAttribute('aria-disabled', 'true')
    expect(within(dialog).getByText(/does not fit this group/)).toBeVisible()
    await user.click(mantle)
    expect(mantle).not.toBeChecked()
    const a1 = within(dialog).getByRole('checkbox', { name: 'Select aws-a1' })
    const a2 = within(dialog).getByRole('checkbox', { name: 'Select aws-a2' })
    expect(a1).not.toBeChecked()
    expect(within(dialog).getByText(/now in a-east/)).toBeInTheDocument()
    const save = within(dialog).getByRole('button', { name: 'Save' })
    expect(save).toBeDisabled()

    await user.click(a1)
    await user.click(a2)
    await user.click(save)
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(writes()).toEqual([
      {
        method: 'POST',
        url: '/api/pool/quota_groups/102/keys',
        body: { add: [11, 12], remove: [] },
      },
    ])
    await waitFor(() =>
      expect(
        within(rowOf('a-any')).getByTestId('key-count-102')
      ).toHaveTextContent('2')
    )
    expect(
      within(rowOf('a-east')).getByTestId('key-count-101')
    ).toHaveTextContent('0')

    // Now take one out again.
    await user.click(
      screen.getByRole('button', { name: 'Manage keys of a-any' })
    )
    const again = await screen.findByRole('dialog')
    const a2Again = await within(again).findByRole('checkbox', {
      name: 'Select aws-a2',
    })
    expect(a2Again).toBeChecked()
    await user.click(a2Again)
    await user.click(within(again).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(writes().at(-1)).toEqual({
      method: 'POST',
      url: '/api/pool/quota_groups/102/keys',
      body: { add: [], remove: [12] },
    })
    await waitFor(() =>
      expect(
        within(rowOf('a-any')).getByTestId('key-count-102')
      ).toHaveTextContent('1')
    )
  })

  it('shows the backend error when assigning keys fails', async () => {
    const { user, server } = setup()
    server.failures.push({
      method: 'POST',
      url: /\/keys$/,
      message:
        "quota_group_mismatch: key 12: the key's region is not the group's region",
    })
    await screen.findByText('aws-a1')
    await openGroupsTab(user)
    await user.click(
      screen.getByRole('button', { name: 'Manage keys of a-any' })
    )
    const dialog = await screen.findByRole('dialog')
    await user.click(
      await within(dialog).findByRole('checkbox', { name: 'Select aws-a2' })
    )
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(
      await within(dialog).findByText(/^quota_group_mismatch: key 12/)
    ).toBeInTheDocument()
    expect(screen.getByRole('dialog')).toBeInTheDocument()
  })
})
