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
import { redirect } from '@tanstack/react-router'

import { type AuthUser, useAuthStore } from '@/stores/auth-store'

/** A vendor account acts for a supplier; supplier_id 0 or missing is not one. */
export function isVendorUser(user: AuthUser | null | undefined): boolean {
  return (user?.supplier_id ?? 0) > 0
}

/**
 * Route guard of the vendor pages. The `_authenticated` layout already sends
 * signed-out visitors to sign-in; this sends everyone who is not a vendor to
 * 403. The backend scopes every vendor call on its own.
 */
export function requireVendorUser(): void {
  const { auth } = useAuthStore.getState()
  if (!auth.user) {
    throw redirect({ to: '/sign-in' })
  }
  if (!isVendorUser(auth.user)) {
    throw redirect({ to: '/403' })
  }
}
