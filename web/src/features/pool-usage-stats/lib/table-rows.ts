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
import type { UsageNumbers, UsagePage, UsageRow } from '../types'

export type UsageTableItem =
  | { kind: 'data'; row: UsageRow }
  | {
      kind: 'subtotal'
      channelId: number
      /** The key's figures over the whole range (group_totals). */
      numbers: UsageNumbers
      /** Rows of the key, when they are all on this page. */
      rowCount: number | null
    }

const FIELDS: (keyof UsageNumbers)[] = [
  'requests',
  'success',
  'rate_limited',
  'errors',
  'input_tokens',
  'output_tokens',
  'cache_read_tokens',
  'cache_write_tokens',
  'list_cost_usd',
]

function sameFigures(rows: UsageRow[], total: UsageNumbers): boolean {
  return FIELDS.every((field) => {
    const sum = rows.reduce((acc, row) => acc + (row[field] ?? 0), 0)
    return Math.abs(sum - (total[field] ?? 0)) < 1e-6
  })
}

/**
 * The rows of one page as the API orders them (key ID ascending, then time,
 * like the CSV), each key's run of rows closed by its subtotal when the key
 * ends on this page and has more than one row.
 *
 * Whether a key ends on this page: a later key follows it on the page, or
 * this is the last page, or (last key of a page) its rows here already add
 * up to its total. A key that started on an earlier page has more than one
 * row even if only one is here, which shows as rows that do not add up.
 */
export function buildUsageTableRows(
  data: UsagePage,
  options: { lastPage: boolean }
): UsageTableItem[] {
  const rows = data.items
  const totals = new Map(
    data.group_totals.map((group) => [group.channel_id, group])
  )

  const items: UsageTableItem[] = []
  let index = 0
  while (index < rows.length) {
    const channelId = rows[index].channel_id
    let end = index
    while (end < rows.length && rows[end].channel_id === channelId) end++
    const group = rows.slice(index, end)
    for (const row of group) items.push({ kind: 'data', row })

    const total = totals.get(channelId)
    const complete = total ? sameFigures(group, total) : false
    const isLastOnPage = end === rows.length
    const endsHere = !isLastOnPage || options.lastPage || complete
    const multiRow = group.length > 1 || !complete
    if (total && endsHere && multiRow) {
      items.push({
        kind: 'subtotal',
        channelId,
        numbers: total,
        rowCount: complete ? group.length : null,
      })
    }
    index = end
  }
  return items
}
