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

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { type AuthUser, useAuthStore } from '@/stores/auth-store'

import { SupplierKeys } from '../index'
import { parseSupplierEgress } from '../lib/supplier-egress'

// The egress proxy list of an external supplier: root only, one URL a line,
// at most 50, never shown again. Every proxy URL here is made up.

const SUPPLIERS = [
  { id: 1, code: 'internal', name: 'Internal', status: 1, is_internal: true },
  {
    id: 2,
    code: 'supplier-a',
    name: 'A',
    status: 1,
    is_internal: false,
    egress_count: 1,
    egress_hosts: ['http://old.example:8080'],
  },
]

function setup(role: number) {
  useAuthStore.getState().auth.setUser({ id: 1, role } as unknown as AuthUser)
  vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url === '/api/pool/suppliers') {
      return { data: { success: true, data: SUPPLIERS } }
    }
    if (url.startsWith('/api/pool/keys?')) {
      return {
        data: {
          success: true,
          data: { items: [], total: 0, page: 1, page_size: 50 },
        },
      }
    }
    throw new Error(`unexpected GET ${url}`)
  })
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true, data: SUPPLIERS[1] } })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <SupplierKeys />
    </QueryClientProvider>
  )
  return { put, user: userEvent.setup() }
}

async function openDialog(user: ReturnType<typeof userEvent.setup>) {
  await user.click(
    await screen.findByRole('button', { name: 'Supplier egress' })
  )
  const dialog = within(await screen.findByRole('dialog'))
  await dialog.findByRole('option', { name: 'supplier-a · A' })
  return dialog
}

afterEach(() => {
  vi.restoreAllMocks()
  useAuthStore.getState().auth.setUser(null)
})

describe('supplier egress dialog', () => {
  it('is offered to root only', async () => {
    setup(ROLE.ADMIN)
    await screen.findByRole('button', { name: 'Add Key' })
    expect(
      screen.queryByRole('button', { name: 'Supplier egress' })
    ).not.toBeInTheDocument()
  })

  it('lists external suppliers and shows only the hosts of the stored list', async () => {
    const { user } = setup(ROLE.SUPER_ADMIN)
    const dialog = await openDialog(user)

    expect(
      dialog.queryByRole('option', { name: /internal/ })
    ).not.toBeInTheDocument()
    expect(dialog.getByRole('button', { name: 'Save' })).toBeDisabled()
    await user.selectOptions(dialog.getByLabelText('Supplier'), '2')
    expect(dialog.getByText('Current egress proxies: 1')).toBeInTheDocument()
    expect(dialog.getByText('http://old.example:8080')).toBeInTheDocument()
    expect(dialog.getByLabelText('New egress proxies')).toHaveValue('')
  })

  it('replaces the list with one URL a line', async () => {
    const { user, put } = setup(ROLE.SUPER_ADMIN)
    const dialog = await openDialog(user)

    await user.selectOptions(dialog.getByLabelText('Supplier'), '2')
    await user.click(dialog.getByLabelText('New egress proxies'))
    await user.paste(
      ' http://u:p@a.example:8080 \n\nsocks5h://b.example:1080\nhttp://u:p@a.example:8080\n'
    )
    await user.click(dialog.getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
    expect(put.mock.calls[0][0]).toBe('/api/pool/suppliers/2/egress')
    expect(put.mock.calls[0][1]).toEqual({
      egress: ['http://u:p@a.example:8080', 'socks5h://b.example:1080'],
    })
  })

  it('refuses a bad URL before sending, naming its line', async () => {
    const { user, put } = setup(ROLE.SUPER_ADMIN)
    const dialog = await openDialog(user)

    await user.selectOptions(dialog.getByLabelText('Supplier'), '2')
    await user.click(dialog.getByLabelText('New egress proxies'))
    await user.paste('http://a.example:8080\nftp://b.example:21')
    expect(dialog.getByRole('alert')).toHaveTextContent('Line 2')
    expect(dialog.getByRole('button', { name: 'Save' })).toBeDisabled()
    expect(put).not.toHaveBeenCalled()
  })

  it('clears the list with an empty one', async () => {
    const { user, put } = setup(ROLE.SUPER_ADMIN)
    const dialog = await openDialog(user)

    await user.selectOptions(dialog.getByLabelText('Supplier'), '2')
    await user.click(dialog.getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
    expect(put.mock.calls[0][1]).toEqual({ egress: [] })
  })
})

describe('parseSupplierEgress', () => {
  it('allows 50 proxies and refuses the 51st', () => {
    const lines = (n: number) =>
      Array.from({ length: n }, (_, i) => `http://p${i}.example:8080`).join(
        '\n'
      )
    expect(parseSupplierEgress(lines(50))).toMatchObject({ tooMany: false })
    expect(parseSupplierEgress(lines(50)).urls).toHaveLength(50)
    expect(parseSupplierEgress(lines(51)).tooMany).toBe(true)
  })
})
