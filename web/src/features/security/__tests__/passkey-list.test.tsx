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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { PasskeyCard } from '../components/passkey-card'

const passkeys = [
  {
    id: 11,
    name: 'Laptop',
    created_at: '2026-01-01T00:00:00Z',
    last_used_at: null,
    backup_eligible: true,
    backup_state: true,
    clone_warning: false,
  },
  {
    id: 12,
    name: '',
    created_at: '2026-02-01T00:00:00Z',
    last_used_at: null,
    backup_eligible: false,
    backup_state: false,
    clone_warning: false,
  },
]

beforeEach(() => {
  vi.stubGlobal(
    'PublicKeyCredential',
    class {
      static isUserVerifyingPlatformAuthenticatorAvailable() {
        return Promise.resolve(true)
      }
    }
  )
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

function mockStatus(items: typeof passkeys) {
  return vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/user/passkey') {
      return {
        data: {
          success: true,
          data: { enabled: items.length > 0, passkeys: items },
        },
      }
    }
    if (url === '/api/verify/methods') {
      return {
        data: {
          success: true,
          data: {
            scope: 'passkey.delete',
            methods: [{ method: 'password', available: true }],
            oauth_providers: [],
            password_encryption_enabled: false,
          },
        },
      }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
}

it('lists every Passkey and keeps the add button available when some exist', async () => {
  mockStatus(passkeys)

  render(<PasskeyCard loading={false} />)

  expect(await screen.findByText('Laptop')).toBeVisible()
  expect(screen.getByText('Passkey 2')).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Remove Passkey Laptop' })
  ).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Add another Passkey' })
  ).toBeEnabled()
})

it('shows only the enable button when no Passkey exists', async () => {
  mockStatus([])

  render(<PasskeyCard loading={false} />)

  expect(
    await screen.findByRole('button', { name: 'Enable Passkey' })
  ).toBeVisible()
  expect(screen.queryByRole('button', { name: /^Remove Passkey/ })).toBeNull()
})

it('removes only the chosen Passkey using a proof bound to its id', async () => {
  mockStatus(passkeys)
  const posts = vi.spyOn(api, 'post').mockImplementation(async (url) => {
    if (url === '/api/verify') {
      return {
        data: {
          success: true,
          data: {
            proof_token: 'delete-proof',
            scope: 'passkey.delete',
            method: 'password',
            expires_at: Math.floor(Date.now() / 1000) + 300,
          },
        },
      }
    }
    throw new Error(`Unexpected POST ${url}`)
  })
  const deletes = vi.spyOn(api, 'delete').mockResolvedValue({
    data: { success: true, data: {} },
  })
  const user = userEvent.setup()

  render(<PasskeyCard loading={false} />)
  await user.click(
    await screen.findByRole('button', { name: 'Remove Passkey Laptop' })
  )
  await user.click(await screen.findByRole('button', { name: 'Remove' }))
  await user.type(
    await screen.findByLabelText('Password', { selector: 'input' }),
    'password'
  )
  await user.click(screen.getByRole('button', { name: 'Verify' }))

  await waitFor(() =>
    expect(deletes).toHaveBeenCalledWith(
      '/api/user/passkey/11',
      expect.objectContaining({
        headers: { 'X-Security-Proof': 'delete-proof' },
      })
    )
  )
  const verifyBody = posts.mock.calls.find(
    ([url]) => url === '/api/verify'
  )?.[1]
  expect(JSON.stringify(verifyBody)).toContain('"passkey_id":11')
})

it('disables adding a Passkey while a removal is in progress', async () => {
  mockStatus(passkeys)
  vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: {
        proof_token: 'delete-proof',
        scope: 'passkey.delete',
        method: 'password',
        expires_at: Math.floor(Date.now() / 1000) + 300,
      },
    },
  })
  let finishDelete: ((value: unknown) => void) | undefined
  const deletion = new Promise((resolve) => {
    finishDelete = resolve
  })
  vi.spyOn(api, 'delete').mockImplementation(() => deletion as never)
  const user = userEvent.setup()

  render(<PasskeyCard loading={false} />)
  await user.click(
    await screen.findByRole('button', { name: 'Remove Passkey Laptop' })
  )
  await user.click(await screen.findByRole('button', { name: 'Remove' }))
  await user.type(
    await screen.findByLabelText('Password', { selector: 'input' }),
    'password'
  )
  await user.click(screen.getByRole('button', { name: 'Verify' }))

  const add = screen.getByRole('button', { name: 'Add another Passkey' })
  await waitFor(() => expect(add).toBeDisabled())

  finishDelete?.({ data: { success: true, data: {} } })
  await waitFor(() => expect(add).toBeEnabled())
})
