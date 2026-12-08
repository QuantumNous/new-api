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
import { render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { SecureVerificationDialog } from '../components/secure-verification-dialog'
import type { SecureVerificationState } from '../types'

afterEach(() => {
  vi.restoreAllMocks()
})

const loginState: SecureVerificationState = {
  phase: 'ready',
  request: {
    scope: 'auth.login',
    challenge: {
      require_verification: true,
      flow_token: 'pending-login',
      expires_at: 0,
      methods: [],
    },
  },
  requirements: {
    scope: 'auth.login',
    methods: [
      { method: '2fa', available: true },
      { method: 'passkey', available: true },
    ],
    oauth_providers: [],
    password_encryption_enabled: false,
  },
  input: { method: 'passkey' },
}

it('renders every login method as a pill and marks only the selected one as active', () => {
  vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data: {} } })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <SecureVerificationDialog
        state={loginState}
        onVerify={vi.fn()}
        onCancel={vi.fn()}
        onRetry={vi.fn()}
        onInputChange={vi.fn()}
      />
    </QueryClientProvider>
  )

  const selected = screen.getByRole('tab', { name: 'Passkey' })
  const selectable = screen.getByRole('tab', { name: 'Authenticator code' })

  expect(selected).toHaveAttribute('aria-selected', 'true')
  expect(selected).toHaveAttribute('data-active')
  expect(selectable).toHaveAttribute('aria-selected', 'false')
  expect(selectable).not.toHaveAttribute('data-active')
  expect(selected).toHaveClass('rounded-full')
  expect(selectable).toHaveClass('rounded-full')
  expect(selected).toHaveClass('data-active:bg-primary')
  expect(selectable).toHaveClass('border-border')
  expect(selected).toHaveClass('border-border')
  const tablist = screen.getByRole('tablist')
  expect(tablist).toHaveClass('flex-wrap')
  expect(tablist).toHaveClass('group-data-horizontal/tabs:h-auto')
  expect(tablist).not.toHaveClass('group-data-horizontal/tabs:h-8')
})
