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

import { StaticDataTable } from '@/components/data-table'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { POOL_STATUS_CONFIG } from '@/features/vendor-keys/constants'
import { formatUSD } from '@/features/vendor-keys/lib/format'
import type { PoolStatus } from '@/features/vendor-keys/types'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { supplierLabel } from '../lib/supplier-label'
import type {
  PoolStatusCounts,
  SupplierKeysSummary,
  SupplierKeysSupplierSummary,
} from '../types'

const POOL_STATUSES = Object.keys(POOL_STATUS_CONFIG) as PoolStatus[]

function PoolStatusCountList(props: { counts: PoolStatusCounts }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  return (
    <div className='flex flex-wrap gap-1.5'>
      {POOL_STATUSES.map((status) => (
        <StatusBadge
          key={status}
          label={`${t(POOL_STATUS_CONFIG[status].labelKey)} ${formatNumber(
            props.counts[status] ?? 0,
            locale
          )}`}
          variant={POOL_STATUS_CONFIG[status].variant}
          copyable={false}
          data-pool-status-count={status}
        />
      ))}
    </div>
  )
}

type SupplierKeysSummaryPanelProps = {
  summary: SupplierKeysSummary | undefined
  /** Without a supplier filter every supplier gets its own row. */
  showSuppliers: boolean
  onSelectSupplier: (supplierId: number) => void
}

export function SupplierKeysSummaryPanel(props: SupplierKeysSummaryPanelProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const summary = props.summary

  return (
    <div className='flex flex-col gap-3' data-testid='supplier-keys-summary'>
      <div className='flex flex-wrap items-center gap-x-6 gap-y-2 text-sm'>
        <div>
          <span className='text-muted-foreground'>{t('Total keys')}: </span>
          <span className='font-medium' data-testid='summary-keys-total'>
            {formatNumber(summary?.keys_total ?? 0, locale)}
          </span>
        </div>
        <div>
          <span className='text-muted-foreground'>{t('Total USD')}: </span>
          <span className='font-medium' data-testid='summary-usd-total'>
            {formatUSD(summary?.usd_total ?? 0, locale)}
          </span>
        </div>
        <PoolStatusCountList counts={summary?.pool_status_counts ?? {}} />
      </div>
      {props.showSuppliers && (summary?.suppliers.length ?? 0) > 0 && (
        <StaticDataTable<SupplierKeysSupplierSummary>
          data={summary?.suppliers ?? []}
          getRowKey={(row) => row.supplier_id}
          columns={[
            {
              id: 'supplier',
              header: t('Supplier'),
              cell: (row) => (
                <Button
                  variant='link'
                  className='h-auto p-0'
                  onClick={() => props.onSelectSupplier(row.supplier_id)}
                >
                  {supplierLabel(row.supplier_code, row.supplier_name)}
                </Button>
              ),
            },
            {
              id: 'keys_total',
              header: t('Keys'),
              cell: (row) => formatNumber(row.keys_total, locale),
            },
            {
              id: 'pool_status_counts',
              header: t('Pool Status'),
              cell: (row) => (
                <PoolStatusCountList counts={row.pool_status_counts} />
              ),
            },
            {
              id: 'usd_total',
              header: t('Total USD'),
              cell: (row) => formatUSD(row.usd_total, locale),
            },
          ]}
        />
      )}
    </div>
  )
}
