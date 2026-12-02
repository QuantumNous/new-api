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

import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

/**
 * Route guard of the admin Supplier Keys page, the same rule as /channels:
 * signed-out visitors go to sign-in, everyone below admin to 403. The backend
 * checks the role and channel read permission on its own.
 */
export function requireAdminUser(): void {
  const { auth } = useAuthStore.getState()
  if (!auth.user) {
    throw redirect({ to: '/sign-in' })
  }
  if (auth.user.role < ROLE.ADMIN) {
    throw redirect({ to: '/403' })
  }
}
