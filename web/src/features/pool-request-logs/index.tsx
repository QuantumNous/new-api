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
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'

import { PoolLogsTable } from './components/pool-logs-table'
import { PoolLogsViewProvider } from './components/pool-logs-view-context'
import type { PoolLogScope } from './types'

const PAGE_TITLE: Record<PoolLogScope, string> = {
  vendor: 'Usage Logs',
  admin: 'Supplier Usage Logs',
}

function PoolRequestLogsPage(props: { scope: PoolLogScope }) {
  const { t } = useTranslation()
  return (
    <PoolLogsViewProvider
      compactStorageKey={`pool-request-logs:${props.scope}:compact`}
    >
      <SectionPageLayout fixedContent>
        <SectionPageLayout.Title>
          {t(PAGE_TITLE[props.scope])}
        </SectionPageLayout.Title>
        <SectionPageLayout.Content>
          <div className='h-full min-h-0'>
            <PoolLogsTable scope={props.scope} />
          </div>
        </SectionPageLayout.Content>
      </SectionPageLayout>
    </PoolLogsViewProvider>
  )
}

/** Vendor page (/my-usage-logs): every attempt made with the vendor's keys. */
export function VendorUsageLogs() {
  return <PoolRequestLogsPage scope='vendor' />
}

/** Admin page (/supplier-logs): attempts on every supplier's keys. */
export function SupplierUsageLogs() {
  return <PoolRequestLogsPage scope='admin' />
}
