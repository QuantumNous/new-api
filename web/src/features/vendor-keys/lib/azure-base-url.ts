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
import { AZURE_BASE_URL_PATTERN } from '../constants'

/** The Base URL as the backend checks it: trimmed, one trailing '/' dropped. */
export function normalizeAzureBaseUrl(raw: string): string {
  const trimmed = raw.trim()
  return trimmed.endsWith('/') ? trimmed.slice(0, -1) : trimmed
}

/** The normalized Base URL matches the one supported format (Azure APIM). */
export function isValidAzureBaseUrl(raw: string): boolean {
  return AZURE_BASE_URL_PATTERN.test(normalizeAzureBaseUrl(raw))
}
