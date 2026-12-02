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
import { renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'

import { useSidebarData } from '@/hooks/use-sidebar-data'
import { ROLE } from '@/lib/roles'
import { Route as VendorRoute } from '@/routes/_authenticated/my-usage-logs/index'
import { Route as AdminRoute } from '@/routes/_authenticated/supplier-logs/index'
import { useAuthStore } from '@/stores/auth-store'

function signIn(role: number, supplierId?: number) {
  useAuthStore.getState().auth.setUser({
    id: 5,
    username: 'pool-logs-test',
    role,
    supplier_id: supplierId,
  })
}

function sidebarItem(url: string) {
  const { result } = renderHook(() => useSidebarData())
  for (const group of result.current.navGroups) {
    const item = group.items.find(
      (entry) => 'url' in entry && entry.url === url
    )
    if (item) return { group: group.id, item }
  }
  return null
}

function redirectOf(route: typeof VendorRoute | typeof AdminRoute) {
  try {
    const beforeLoad = route.options.beforeLoad as unknown as () => void
    beforeLoad()
    return null
  } catch (error) {
    if (!isRedirect(error)) throw error
    return String(error.options.to)
  }
}

describe('pool request log pages: sidebar entries and route guards', () => {
  afterEach(() => useAuthStore.getState().auth.reset())

  it('shows Usage Logs in the vendor group to a vendor account only', () => {
    signIn(ROLE.USER, 4)
    const entry = sidebarItem('/my-usage-logs')
    expect(entry?.group).toBe('vendor')
    expect(entry?.item.title).toBe('Usage Logs')

    signIn(ROLE.ADMIN)
    expect(sidebarItem('/my-usage-logs')).toBeNull()
  })

  it('lists Supplier Usage Logs in the admin group for the admin role', () => {
    signIn(ROLE.ADMIN)
    const entry = sidebarItem('/supplier-logs')
    expect(entry?.group).toBe('admin')
    expect(entry?.item.title).toBe('Supplier Usage Logs')
    expect(entry?.item.requiredRole).toBe(ROLE.ADMIN)
  })

  it('/my-usage-logs lets vendors in and sends others to 403 or sign-in', () => {
    signIn(ROLE.USER, 4)
    expect(redirectOf(VendorRoute)).toBeNull()
    signIn(ROLE.ADMIN)
    expect(redirectOf(VendorRoute)).toBe('/403')
    useAuthStore.getState().auth.reset()
    expect(redirectOf(VendorRoute)).toBe('/sign-in')
  })

  it('/supplier-logs lets admins in and sends vendors and users to 403', () => {
    signIn(ROLE.ADMIN)
    expect(redirectOf(AdminRoute)).toBeNull()
    signIn(ROLE.USER, 4)
    expect(redirectOf(AdminRoute)).toBe('/403')
    signIn(ROLE.USER)
    expect(redirectOf(AdminRoute)).toBe('/403')
  })
})
