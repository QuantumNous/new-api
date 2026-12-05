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
import { createFileRoute } from '@tanstack/react-router'

import { Main } from '@/components/layout'
import { MaaSAdminWorkspace } from '@/features/maas-admin'
import {
  canPublishMaaSBilling,
  canPublishMaaSCatalog,
  canReadMaaSBilling,
  canReadMaaSCatalog,
  canWriteMaaSBilling,
  canWriteMaaSCatalog,
} from '@/lib/admin-permissions'
import { useAuthStore } from '@/stores/auth-store'

function MaaSAdminRoute() {
  const user = useAuthStore((s) => s.auth.user)
  return (
    <Main className='overflow-y-auto p-4 sm:p-6'>
      <MaaSAdminWorkspace
        canRead={canReadMaaSCatalog(user)}
        canWrite={canWriteMaaSCatalog(user)}
        canPublish={canPublishMaaSCatalog(user)}
        canReadBilling={canReadMaaSBilling(user)}
        canWriteBilling={canWriteMaaSBilling(user)}
        canPublishBilling={canPublishMaaSBilling(user)}
      />
    </Main>
  )
}

export const Route = createFileRoute('/_authenticated/maas-admin/')({
  component: MaaSAdminRoute,
})
