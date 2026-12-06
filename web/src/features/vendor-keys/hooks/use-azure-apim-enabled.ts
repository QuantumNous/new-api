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
import { useStatus } from '@/hooks/use-status'

/**
 * Whether the platform accepts Azure keys with a Base URL (Azure APIM), from
 * `vendor_azure_apim_enabled` of `/api/status` (VENDOR_AZURE_APIM_ENABLED on
 * the backend, off by default). Off until the status says otherwise: the
 * backend refuses such an upload anyway, so the field stays hidden.
 */
export function useAzureApimEnabled(): boolean {
  const { status } = useStatus()
  return status?.vendor_azure_apim_enabled === true
}
