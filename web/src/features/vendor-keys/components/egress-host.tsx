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

import { StatusBadge } from '@/components/status-badge'

import type { VendorKey } from '../types'

/**
 * Where a key's requests leave from: the host of its own egress proxy, a
 * warning when that proxy cannot be read or the gateway reports that the key
 * has none where it needs one, and a dash for the default egress.
 */
export function EgressHost(props: { vendorKey: VendorKey }) {
  const { t } = useTranslation()
  const key = props.vendorKey
  if (key.egress_host) {
    return <span className='font-mono text-xs'>{key.egress_host}</span>
  }
  if (!key.has_egress && key.pool_reason !== 'egress_missing') {
    return <span>-</span>
  }
  return (
    <StatusBadge
      label={t(key.has_egress ? 'Egress proxy unreadable' : 'No egress proxy')}
      variant='warning'
      copyable={false}
    />
  )
}
