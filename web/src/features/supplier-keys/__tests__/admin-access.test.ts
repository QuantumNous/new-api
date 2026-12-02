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
import { isRedirect } from '@tanstack/react-router'
import { afterEach, describe, expect, it } from 'vitest'

import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { requireAdminUser } from '../lib/admin-access'

function signIn(role: number, supplierId?: number) {
  useAuthStore.getState().auth.setUser({
    id: 7,
    username: 'admin-test',
    role,
    supplier_id: supplierId,
  })
}

function redirectTarget(): string | null {
  try {
    requireAdminUser()
    return null
  } catch (error) {
    if (!isRedirect(error)) throw error
    return String(error.options.to)
  }
}

describe('supplier keys route guard', () => {
  afterEach(() => useAuthStore.getState().auth.reset())

  it('lets an admin and a root user through', () => {
    signIn(ROLE.ADMIN)
    expect(redirectTarget()).toBeNull()
    signIn(ROLE.SUPER_ADMIN)
    expect(redirectTarget()).toBeNull()
  })

  it('sends a plain user to 403', () => {
    signIn(ROLE.USER)
    expect(redirectTarget()).toBe('/403')
  })

  it('sends a vendor account to 403', () => {
    signIn(ROLE.USER, 3)
    expect(redirectTarget()).toBe('/403')
  })

  it('sends a signed-out visitor to sign-in', () => {
    expect(redirectTarget()).toBe('/sign-in')
  })
})
