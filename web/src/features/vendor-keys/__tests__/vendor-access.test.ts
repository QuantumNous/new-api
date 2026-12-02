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
import { afterEach, describe, expect, it, vi } from 'vitest'

import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { isVendorUser, requireVendorUser } from '../lib/vendor-access'

function signIn(role: number, supplierId?: number) {
  useAuthStore.getState().auth.setUser({
    id: 7,
    username: 'vendor-test',
    role,
    supplier_id: supplierId,
  })
}

function redirectTarget(): string | null {
  try {
    requireVendorUser()
    return null
  } catch (error) {
    if (!isRedirect(error)) throw error
    return String(error.options.to)
  }
}

describe('vendor route guard', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    useAuthStore.getState().auth.reset()
  })

  it('lets a user with a supplier_id through', () => {
    signIn(ROLE.USER, 3)
    expect(redirectTarget()).toBeNull()
  })

  it('sends a plain user without supplier_id to 403', () => {
    signIn(ROLE.USER, 0)
    expect(redirectTarget()).toBe('/403')
  })

  it('sends an admin that is not a vendor to 403', () => {
    signIn(ROLE.ADMIN)
    expect(redirectTarget()).toBe('/403')
  })

  it('sends a signed-out visitor to sign-in', () => {
    expect(redirectTarget()).toBe('/sign-in')
  })

  it('treats missing or zero supplier_id as not a vendor', () => {
    expect(isVendorUser(null)).toBe(false)
    expect(isVendorUser({ id: 1, username: 'a', role: 1 })).toBe(false)
    expect(
      isVendorUser({ id: 1, username: 'a', role: 1, supplier_id: 0 })
    ).toBe(false)
    expect(
      isVendorUser({ id: 1, username: 'a', role: 1, supplier_id: 9 })
    ).toBe(true)
  })
})
