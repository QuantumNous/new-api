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
// End-to-end UI interactions on the whole My Keys page: every button is
// clicked as a user would, and each test checks what appears on the page and
// what request goes out. The dialogs used to be dropped by SectionPageLayout
// (it renders only its slots), so the buttons opened nothing.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { VendorKeys } from '..'
import { vendorKey } from './fixtures'

type Page = { items: ReturnType<typeof vendorKey>[]; total: number }

function mockApi(
  page: Page = {
    items: [
      vendorKey({ id: 1, name: 'one' }),
      vendorKey({ id: 2, name: 'two', status: 2 }),
    ],
    total: 2,
  }
) {
  const get = vi.spyOn(api, 'get').mockImplementation((url: string) => {
    if (url.startsWith('/api/supplier/summary')) {
      return Promise.resolve({
        data: {
          success: true,
          data: {
            keys: { active: 1, pending: 0, cooling: 0, dead: 0, removed: 0 },
          },
        },
      })
    }
    if (url.startsWith('/api/supplier/quota_groups')) {
      return Promise.resolve({ data: { success: true, data: [] } })
    }
    if (url.startsWith('/api/channel/')) {
      return Promise.resolve({
        data: { success: true, data: { ...page, page: 1, page_size: 100 } },
      })
    }
    return Promise.resolve({ data: { success: true, data: [] } })
  })
  const post = vi.spyOn(api, 'post').mockImplementation((url: string) => {
    if (url === '/api/channel/') {
      return Promise.resolve({
        data: {
          success: true,
          data: {
            ids: [9],
            created: [{ id: 9 }],
            rejected: [{ index: 1, reason: 'invalid_format' }],
          },
        },
      })
    }
    return Promise.resolve({ data: { success: true, data: null } })
  })
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({
      data: { success: true, data: vendorKey({ id: 1, name: 'renamed' }) },
    })
  const del = vi
    .spyOn(api, 'delete')
    .mockResolvedValue({ data: { success: true, data: null } })
  return { get, post, put, del }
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

const channelListCalls = (get: ReturnType<typeof mockApi>['get']) =>
  get.mock.calls.filter(([url]) => String(url).startsWith('/api/channel/'))
    .length

describe('My Keys page UI interactions', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  it('Add Key opens the dialog, submits and shows created and rejected keys', async () => {
    const { post } = mockApi()
    renderPage()
    const user = userEvent.setup()
    await screen.findByText('one')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Add Key' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('Add Key')).toBeInTheDocument()

    await user.type(
      within(dialog).getByLabelText('Key'),
      'AKIA|SECRET|us-east-1'
    )
    await user.click(within(dialog).getByRole('button', { name: 'Submit' }))

    await waitFor(() =>
      expect(post).toHaveBeenCalledWith(
        '/api/channel/',
        expect.objectContaining({ mode: 'single' })
      )
    )
    const body = post.mock.calls.find(
      ([url]) => url === '/api/channel/'
    )?.[1] as { channel: { key: string; type: number } }
    expect(body.channel.key).toBe('AKIA|SECRET|us-east-1')
    expect(
      (await within(dialog).findAllByText(/invalid_format|format/i)).length
    ).toBeGreaterThan(0)
    expect(within(dialog).getByLabelText('Key')).toHaveValue('')

    const footerClose = within(dialog)
      .getAllByRole('button', { name: 'Close' })
      .find((b) => b.textContent?.trim() === 'Close')
    expect(footerClose).toBeDefined()
    await user.click(footerClose as HTMLElement)
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    )
  })

  it('Submit stays disabled until a key is typed', async () => {
    mockApi()
    renderPage()
    const user = userEvent.setup()
    await screen.findByText('one')
    await user.click(screen.getByRole('button', { name: 'Add Key' }))
    const dialog = await screen.findByRole('dialog')
    expect(
      within(dialog).getByRole('button', { name: 'Submit' })
    ).toBeDisabled()
    await user.type(within(dialog).getByLabelText('Key'), 'x')
    expect(within(dialog).getByRole('button', { name: 'Submit' })).toBeEnabled()
  })

  it('Edit opens the dialog prefilled, has no key or type field, and saves only allowed fields', async () => {
    const { put } = mockApi()
    renderPage()
    const user = userEvent.setup()
    await screen.findByText('one')

    await user.click(screen.getByRole('button', { name: 'Edit one' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('Edit Key')).toBeInTheDocument()
    expect(within(dialog).queryByLabelText('Key')).not.toBeInTheDocument()
    expect(within(dialog).queryByLabelText('Type')).not.toBeInTheDocument()
    const name = within(dialog).getByLabelText('Name')
    expect(name).toHaveValue('one')

    await user.clear(name)
    await user.type(name, 'renamed')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
    const body = put.mock.calls[0][1] as Record<string, unknown>
    expect(body).toMatchObject({ id: 1, name: 'renamed' })
    expect(body).not.toHaveProperty('key')
    expect(body).not.toHaveProperty('type')
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    )
  })

  it('Edit Cancel closes without saving', async () => {
    const { put } = mockApi()
    renderPage()
    const user = userEvent.setup()
    await screen.findByText('one')
    await user.click(screen.getByRole('button', { name: 'Edit one' }))
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    )
    expect(put).not.toHaveBeenCalled()
  })

  it('Remove asks for confirmation, then deletes the key', async () => {
    const { del } = mockApi()
    renderPage()
    const user = userEvent.setup()
    await screen.findByText('two')

    await user.click(screen.getByRole('button', { name: 'Remove two' }))
    const dialog = await screen
      .findByRole('alertdialog')
      .catch(() => screen.findByRole('dialog'))
    expect(del).not.toHaveBeenCalled()
    await user.click(within(dialog).getByRole('button', { name: 'Remove' }))

    await waitFor(() => expect(del).toHaveBeenCalledWith('/api/channel/2'))
  })

  it('the row switch disables an enabled key', async () => {
    const { post } = mockApi()
    renderPage()
    const user = userEvent.setup()
    await screen.findByText('one')
    await user.click(screen.getByRole('switch', { name: 'Enable one' }))
    await waitFor(() =>
      expect(post).toHaveBeenCalledWith('/api/channel/1/status', { status: 2 })
    )
  })

  it('selecting keys and Disable selected sends one batch request', async () => {
    const { post } = mockApi()
    renderPage()
    const user = userEvent.setup()
    await screen.findByText('one')
    await user.click(screen.getByRole('checkbox', { name: 'Select one' }))
    await user.click(screen.getByRole('checkbox', { name: 'Select two' }))
    await user.click(screen.getByRole('button', { name: 'Disable selected' }))
    await waitFor(() =>
      expect(post).toHaveBeenCalledWith('/api/channel/status/batch', {
        ids: expect.arrayContaining([1, 2]),
        status: 2,
      })
    )
  })

  it('Refresh fetches the list again', async () => {
    const { get } = mockApi()
    renderPage()
    const user = userEvent.setup()
    await screen.findByText('one')
    const before = channelListCalls(get)
    await user.click(screen.getByRole('button', { name: 'Refresh' }))
    await waitFor(() => expect(channelListCalls(get)).toBeGreaterThan(before))
  })

  it('Next and Previous page through the list', async () => {
    const { get } = mockApi({
      items: [vendorKey({ id: 1, name: 'one' })],
      total: 250,
    })
    renderPage()
    const user = userEvent.setup()
    await screen.findByText('one')
    expect(screen.getByRole('button', { name: 'Previous' })).toBeDisabled()
    await user.click(screen.getByRole('button', { name: 'Next' }))
    await waitFor(() =>
      expect(
        get.mock.calls.some(([url]) => /[?&]p=2\b/.test(String(url)))
      ).toBe(true)
    )
    await user.click(screen.getByRole('button', { name: 'Previous' }))
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Previous' })).toBeDisabled()
    )
  })
})
