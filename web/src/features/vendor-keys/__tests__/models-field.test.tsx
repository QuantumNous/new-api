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
// The models of a key are picked from the ones the platform has mapped for
// the cloud type of the key. Each test picks as a user would and checks the
// request that goes out.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { listAdminPoolModels } from '../api'
import { AddKeysDialog } from '../components/add-keys-dialog'
import { EditKeyDialog } from '../components/edit-key-dialog'
import { splitModels, unavailableModels } from '../lib/models'
import { vendorKey } from './fixtures'

const POOL_MODELS = {
  aws: [
    'claude-opus-4-5',
    'claude-opus-5-5',
    'claude-sonnet-4-6',
    'claude-sonnet-5-5',
  ],
  azure: ['claude-opus-5-5'],
}

function mockGet(models: unknown = POOL_MODELS) {
  return vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url === '/api/supplier/models') {
      if (models instanceof Error) throw models
      return { data: { success: true, data: models } }
    }
    return { data: { success: true, data: [] } }
  })
}

function mockWrite(method: 'post' | 'put') {
  return vi
    .spyOn(api, method)
    .mockResolvedValue({ data: { success: true, data: { ids: [1] } } })
}

function wrap(children: React.ReactNode) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(<QueryClientProvider client={client}>{children}</QueryClientProvider>)
}

function renderAdd() {
  wrap(<AddKeysDialog open onOpenChange={vi.fn()} onAdded={vi.fn()} />)
}

function renderEdit(models: string) {
  wrap(
    <EditKeyDialog
      vendorKey={vendorKey({ id: 9, name: 'edit-me', models })}
      onOpenChange={vi.fn()}
      onSaved={vi.fn()}
    />
  )
}

/** Opens the model list and picks the option with this name. */
async function pickModel(
  user: ReturnType<typeof userEvent.setup>,
  name: string
) {
  await user.click(screen.getByRole('combobox', { name: 'Select models' }))
  await user.click(await screen.findByRole('option', { name }))
}

/** Leaves the open model list, as a user moving on to another field. */
async function leaveModels(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByLabelText('Name'))
}

describe('model list helpers', () => {
  it('splits a comma separated list, trimmed and once each', () => {
    expect(splitModels(' a, b ,,a,c ')).toEqual(['a', 'b', 'c'])
    expect(splitModels('')).toEqual([])
  })

  it('names the chosen models the platform does not offer', () => {
    expect(unavailableModels(['a', 'x'], ['a', 'b'])).toEqual(['x'])
  })

  it('builds the admin list from the enabled rows of the model map', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: [
          { model: 'b', cloud_type: 'aws', enabled: true },
          { model: 'a', cloud_type: 'aws', enabled: true },
          { model: 'a', cloud_type: 'aws', enabled: true },
          { model: 'off', cloud_type: 'aws', enabled: false },
          { model: 'z', cloud_type: 'gcp', enabled: true },
        ],
      },
    })
    expect(await listAdminPoolModels()).toEqual({ aws: ['a', 'b'], gcp: ['z'] })
  })
})

describe('models of a key', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  it('edit: adds a model from the list and sends the full list', async () => {
    mockGet()
    const put = mockWrite('put')
    renderEdit('claude-opus-5-5')
    const user = userEvent.setup()

    await pickModel(user, 'claude-opus-4-5')
    await pickModel(user, 'claude-sonnet-4-6')
    await leaveModels(user)
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
    expect(put.mock.calls[0][1]).toMatchObject({
      id: 9,
      models: 'claude-opus-5-5,claude-opus-4-5,claude-sonnet-4-6',
    })
  })

  it('edit: offers only the models of the cloud type of the key', async () => {
    mockGet({ aws: ['claude-opus-5-5'], azure: ['only-azure'] })
    renderEdit('claude-opus-5-5')
    const user = userEvent.setup()

    await user.click(screen.getByRole('combobox', { name: 'Select models' }))

    expect(
      await screen.findByRole('option', { name: 'claude-opus-5-5' })
    ).toBeInTheDocument()
    expect(screen.queryByRole('option', { name: 'only-azure' })).toBeNull()
  })

  it('edit: cannot be saved with no model left', async () => {
    mockGet()
    renderEdit('claude-opus-5-5')
    const user = userEvent.setup()

    await pickModel(user, 'claude-opus-5-5')
    await leaveModels(user)

    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
  })

  it('names a chosen model the platform does not offer for the type', async () => {
    mockGet()
    renderEdit('claude-opus-5-5,claude-gone')

    expect(
      await screen.findByText('Not available for this type: claude-gone')
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
  })

  it('edit: can be saved again once the refused model is taken off', async () => {
    mockGet()
    const put = mockWrite('put')
    renderEdit('claude-opus-5-5,claude-gone')
    const user = userEvent.setup()
    await screen.findByText('Not available for this type: claude-gone')

    // The chip's remove button has no name of its own: find it by its chip.
    const chip = screen
      .getByText('claude-gone')
      .closest('[data-slot=combobox-chip]') as HTMLElement
    await user.click(within(chip).getByRole('button'))

    await waitFor(() =>
      expect(screen.queryByText(/Not available for this type/)).toBeNull()
    )
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
    expect(put.mock.calls[0][1]).toMatchObject({ models: 'claude-opus-5-5' })
  })

  it('add: does not submit a model the platform does not offer for the type', async () => {
    mockGet({ aws: ['claude-opus-5-5'] })
    const post = mockWrite('post')
    renderAdd()
    const user = userEvent.setup()

    await user.type(screen.getByLabelText('Key'), 'AK1|SK1|us-east-1')

    expect(
      await screen.findByText('Not available for this type: claude-sonnet-5-5')
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Submit' })).toBeDisabled()
    expect(post).not.toHaveBeenCalled()
  })

  it('still takes a typed name when the list cannot be loaded', async () => {
    mockGet(new Error('boom'))
    const put = mockWrite('put')
    renderEdit('claude-opus-5-5')
    const user = userEvent.setup()

    const input = screen.getByRole('combobox', { name: 'Select models' })
    await user.click(input)
    await user.paste('claude-opus-4-5,claude-sonnet-4-6')
    await leaveModels(user)
    expect(screen.queryByText(/Not available for this type/)).toBeNull()
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
    expect(put.mock.calls[0][1]).toMatchObject({
      models: 'claude-opus-5-5,claude-opus-4-5,claude-sonnet-4-6',
    })
  })

  it('add: keeps the prefilled models and sends what was picked', async () => {
    mockGet()
    const post = mockWrite('post')
    renderAdd()
    const user = userEvent.setup()

    expect(screen.getByText('claude-opus-5-5')).toBeInTheDocument()
    expect(screen.getByText('claude-sonnet-5-5')).toBeInTheDocument()
    // Picking a chosen model again takes it off.
    await pickModel(user, 'claude-sonnet-5-5')
    await pickModel(user, 'claude-opus-4-5')
    await user.type(screen.getByLabelText('Key'), 'AK1|SK1|us-east-1')
    await user.click(screen.getByRole('button', { name: 'Submit' }))

    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
    const body = post.mock.calls[0][1] as { channel: { models: string } }
    expect(body.channel.models).toBe('claude-opus-5-5,claude-opus-4-5')
  })
})
