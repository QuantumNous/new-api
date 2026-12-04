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
import { invalidEgress } from '@/features/vendor-keys/lib/add-keys'

/** The backend limit (model.MaxSupplierEgress). */
export const MAX_SUPPLIER_EGRESS = 50

export type SupplierEgressInput = {
  /** One proxy URL a line, trimmed, blank lines and repeats dropped. */
  urls: string[]
  /** 1-based line numbers of the URLs the backend would refuse. */
  invalidLines: number[]
  tooMany: boolean
}

/** Reads the textarea of the supplier egress dialog. */
export function parseSupplierEgress(text: string): SupplierEgressInput {
  const urls: string[] = []
  const invalidLines: number[] = []
  text.split('\n').forEach((line, index) => {
    const url = line.trim()
    if (url === '') return
    if (invalidEgress(url)) {
      invalidLines.push(index + 1)
      return
    }
    if (!urls.includes(url)) urls.push(url)
  })
  return { urls, invalidLines, tooMany: urls.length > MAX_SUPPLIER_EGRESS }
}
