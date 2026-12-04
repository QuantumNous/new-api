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
import { afterEach, describe, expect, it, vi } from 'vitest'

import { vendorKey } from '@/features/vendor-keys/__tests__/fixtures'
import { api } from '@/lib/api'

import { SupplierKeys } from '../index'
import type { SupplierKey } from '../types'

// Internal suppliers and the egress proxy of their keys: the admin adds keys
// for any supplier, enters a proxy URL only for an internal one, and sees of
// it only the host. Every proxy URL here is made up.

const EGRESS = 'http://user:password@proxy.example:8080'

const SUPPLIERS = [
  { id: 1, code: 'internal', name: 'Internal', status: 1, is_internal: true },
  { id: 2, code: 'supplier-a', name: 'A', status: 1, is_internal: false },
]

function key(
  id: number,
  name: string,
  supplierId: number,
  overrides: Partial<SupplierKey> = {}
): SupplierKey {
  const supplier = SUPPLIERS.find((item) => item.id === supplierId)
  return {
    ...vendorKey({ id, name }),
    supplier_id: supplierId,
    supplier_code: supplier?.code ?? '',
    supplier_name: supplier?.name ?? '',
    supplier_is_internal: supplier?.is_internal ?? false,
    has_egress: false,
    egress_host: '',
    ...overrides,
  }
}

const KEYS: SupplierKey[] = [
  key(21, 'ours-with', 1, {
    has_egress: true,
    egress_host: 'http://proxy.example:8080',
  }),
  key(22, 'ours-without', 1, {
    pool_status: 'pending',
    pool_reason: 'egress_missing',
  }),
  key(23, 'ours-broken', 1, {
    has_egress: true,
    pool_status: 'pending',
    pool_reason: 'egress_invalid',
  }),
  key(24, 'vendor-key', 2),
]

function setup() {
  vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url === '/api/pool/suppliers') {
      return { data: { success: true, data: SUPPLIERS } }
    }
    if (url.startsWith('/api/pool/keys?')) {
      return {
        data: {
          success: true,
          data: { items: KEYS, total: KEYS.length, page: 1, page_size: 50 },
        },
      }
    }
    if (url.startsWith('/api/pool/quota_groups')) {
      return { data: { success: true, data: [] } }
    }
    throw new Error(`unexpected GET ${url}`)
  })
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: { id: 30, ids: [30] } },
  })
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true, data: {} } })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <SupplierKeys />
    </QueryClientProvider>
  )
  return { post, put, user: userEvent.setup() }
}

function rowOf(name: string): HTMLElement {
  return screen.getByText(name).closest('tr') as HTMLElement
}

function sentChannel(post: ReturnType<typeof setup>['post']) {
  expect(post).toHaveBeenCalledTimes(1)
  expect(post.mock.calls[0][0]).toBe('/api/channel/')
  const body = post.mock.calls[0][1] as { channel: Record<string, unknown> }
  return body.channel
}

async function openAddKey(user: ReturnType<typeof userEvent.setup>) {
  await screen.findByText('ours-with')
  await user.click(screen.getByRole('button', { name: 'Add Key' }))
  const dialog = await screen.findByRole('dialog')
  await within(dialog).findByRole('option', { name: 'supplier-a · A' })
  return within(dialog)
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('supplier keys egress column', () => {
  it('shows the proxy host, and warns for an internal key without one', async () => {
    setup()
    await screen.findByText('ours-with')

    expect(
      screen.getByRole('columnheader', { name: 'Egress' })
    ).toBeInTheDocument()
    expect(
      within(rowOf('ours-with')).getByText('http://proxy.example:8080')
    ).toBeInTheDocument()
    expect(
      within(rowOf('ours-without')).getByText('No egress proxy')
    ).toBeInTheDocument()
    expect(
      within(rowOf('ours-broken')).getByText('Egress proxy unreadable')
    ).toBeInTheDocument()
    const vendorRow = within(rowOf('vendor-key'))
    expect(vendorRow.queryByText('No egress proxy')).not.toBeInTheDocument()
  })

  it('explains the two egress reasons of the gateway', async () => {
    setup()
    await screen.findByText('ours-with')

    expect(
      within(rowOf('ours-without')).getByText(
        'No egress proxy is set, so the key is not used (egress_missing)'
      )
    ).toBeInTheDocument()
    expect(
      within(rowOf('ours-broken')).getByText(
        'The egress proxy cannot be read or is not valid, so the key is not used (egress_invalid)'
      )
    ).toBeInTheDocument()
  })

  it('marks internal suppliers in the supplier filter', async () => {
    setup()
    expect(
      await screen.findByRole('option', {
        name: 'internal · Internal · Internal',
      })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('option', { name: 'supplier-a · A' })
    ).toBeInTheDocument()
  })
})

describe('supplier keys, Add Key', () => {
  it('needs a supplier before it can submit', async () => {
    const { user, post } = setup()
    const dialog = await openAddKey(user)

    await user.click(dialog.getByLabelText('Key'))
    await user.paste('AK1|SK1|us-east-1')
    const submit = dialog.getByRole('button', { name: 'Submit' })
    expect(submit).toBeDisabled()
    expect(dialog.queryByLabelText('Egress proxy URL')).not.toBeInTheDocument()

    await user.selectOptions(dialog.getByLabelText('Supplier'), '2')
    expect(submit).toBeEnabled()
    expect(post).not.toHaveBeenCalled()
  })

  it('uploads for an external supplier with no egress field', async () => {
    const { user, post } = setup()
    const dialog = await openAddKey(user)

    await user.selectOptions(dialog.getByLabelText('Supplier'), '2')
    expect(dialog.queryByLabelText('Egress proxy URL')).not.toBeInTheDocument()
    await user.click(dialog.getByLabelText('Key'))
    await user.paste('AK1|SK1|us-east-1')
    await user.click(dialog.getByRole('button', { name: 'Submit' }))

    const channel = sentChannel(post)
    expect(channel.supplier_id).toBe(2)
    expect(channel).not.toHaveProperty('egress')
  })

  it('takes an egress proxy URL for an internal supplier, masked', async () => {
    const { user, post } = setup()
    const dialog = await openAddKey(user)

    await user.selectOptions(dialog.getByLabelText('Supplier'), '1')
    const egress = dialog.getByLabelText('Egress proxy URL')
    expect(egress).toHaveAttribute('type', 'password')
    expect(
      dialog.queryByRole('option', { name: 'Vercel AI Gateway' })
    ).not.toBeInTheDocument()
    await user.click(egress)
    await user.paste(` ${EGRESS} `)
    await user.click(dialog.getByLabelText('Key'))
    await user.paste('AK1|SK1|us-east-1')
    await user.click(dialog.getByRole('button', { name: 'Submit' }))

    const channel = sentChannel(post)
    expect(channel.supplier_id).toBe(1)
    expect(channel.type).toBe(33)
    expect(channel.egress).toBe(EGRESS)
    // Neither secret stays in the form once it was sent.
    await waitFor(() => expect(dialog.getByLabelText('Key')).toHaveValue(''))
    expect(dialog.getByLabelText('Egress proxy URL')).toHaveValue('')
  })

  it('lets an internal key go up without a proxy', async () => {
    const { user, post } = setup()
    const dialog = await openAddKey(user)

    await user.selectOptions(dialog.getByLabelText('Supplier'), '1')
    await user.click(dialog.getByLabelText('Key'))
    await user.paste('AK1|SK1|us-east-1')
    await user.click(dialog.getByRole('button', { name: 'Submit' }))

    expect(sentChannel(post)).not.toHaveProperty('egress')
  })

  it('blocks an egress proxy URL the backend would refuse', async () => {
    const { user, post } = setup()
    const dialog = await openAddKey(user)

    await user.selectOptions(dialog.getByLabelText('Supplier'), '1')
    await user.click(dialog.getByLabelText('Key'))
    await user.paste('AK1|SK1|us-east-1')
    const egress = dialog.getByLabelText('Egress proxy URL')
    for (const bad of [
      'proxy.example:8080',
      'ftp://proxy.example',
      'http://proxy.example:8080/path',
      'http://proxy.example:8080?a=1',
    ]) {
      await user.clear(egress)
      await user.click(egress)
      await user.paste(bad)
      expect(egress).toHaveAttribute('aria-invalid', 'true')
      expect(dialog.getByRole('alert')).toBeInTheDocument()
      expect(dialog.getByRole('button', { name: 'Submit' })).toBeDisabled()
    }
    expect(post).not.toHaveBeenCalled()
  })

  it('drops a typed proxy when the supplier turns external', async () => {
    const { user, post } = setup()
    const dialog = await openAddKey(user)

    await user.selectOptions(dialog.getByLabelText('Supplier'), '1')
    await user.click(dialog.getByLabelText('Egress proxy URL'))
    await user.paste(EGRESS)
    await user.selectOptions(dialog.getByLabelText('Supplier'), '2')
    await user.click(dialog.getByLabelText('Key'))
    await user.paste('AK1|SK1|us-east-1')
    await user.click(dialog.getByRole('button', { name: 'Submit' }))

    expect(sentChannel(post)).not.toHaveProperty('egress')
  })
})

describe('supplier keys, egress proxy in Edit limits', () => {
  async function openEdit(
    user: ReturnType<typeof userEvent.setup>,
    name: string
  ) {
    await screen.findByText('ours-with')
    await user.click(
      screen.getByRole('button', { name: `Edit limits of ${name}` })
    )
    return within(await screen.findByRole('dialog'))
  }

  function sentUpdate(put: ReturnType<typeof setup>['put']) {
    expect(put).toHaveBeenCalledTimes(1)
    return put.mock.calls[0][1] as Record<string, unknown>
  }

  it('shows the current host, never the URL, and keeps it when left empty', async () => {
    const { user, put } = setup()
    const dialog = await openEdit(user, 'ours-with')

    const egress = dialog.getByLabelText('Egress proxy URL')
    expect(egress).toHaveAttribute('type', 'password')
    expect(egress).toHaveValue('')
    expect(dialog.getByText('http://proxy.example:8080')).toBeInTheDocument()
    expect(egress).toHaveAccessibleDescription(/Current egress:/)
    await user.click(dialog.getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(put).toHaveBeenCalled())
    expect(sentUpdate(put)).not.toHaveProperty('egress')
  })

  it('sends a new proxy URL', async () => {
    const { user, put } = setup()
    const dialog = await openEdit(user, 'ours-without')

    expect(
      dialog.getByText(/No egress proxy is set, so the key is not used\./)
    ).toBeInTheDocument()
    await user.click(dialog.getByLabelText('Egress proxy URL'))
    await user.paste(EGRESS)
    await user.click(dialog.getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(put).toHaveBeenCalled())
    const update = sentUpdate(put)
    expect(update.id).toBe(22)
    expect(update.egress).toBe(EGRESS)
  })

  it('blocks an invalid proxy URL', async () => {
    const { user, put } = setup()
    const dialog = await openEdit(user, 'ours-with')

    await user.click(dialog.getByLabelText('Egress proxy URL'))
    await user.paste('http://proxy.example:8080/path')
    expect(dialog.getByRole('alert')).toBeInTheDocument()
    expect(dialog.getByRole('button', { name: 'Save' })).toBeDisabled()
    expect(put).not.toHaveBeenCalled()
  })

  it('has no egress field for a key of an external supplier', async () => {
    const { user } = setup()
    const dialog = await openEdit(user, 'vendor-key')

    expect(dialog.queryByLabelText('Egress proxy URL')).not.toBeInTheDocument()
  })
})
