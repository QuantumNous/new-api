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
import { MaaSCatalogWorkspace } from '@/features/maas-catalog'
import { useMaaSTenant } from '@/features/maas-tenant/context'

function MaaSCatalogRoute() {
  const tenant = useMaaSTenant()
  const scope = {
    organization_id: tenant.organization?.public_id,
    project_id: tenant.project?.public_id,
  }

  return (
    <Main className='overflow-y-auto p-4 sm:p-6'>
      <MaaSCatalogWorkspace scope={scope} />
    </Main>
  )
}

export const Route = createFileRoute('/_authenticated/maas/catalog')({
  component: MaaSCatalogRoute,
})
