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
import { describe, expect, it } from 'vitest'

import { poolLogSearchParams } from '../api'
import { emptyPoolLogFilters } from '../constants'
import type { PoolLogFilters } from '../types'

const RANGE = {
  start: new Date('2026-12-01T00:00:00Z'),
  end: new Date('2026-12-02T00:00:00Z'),
}

function filters(patch: Partial<PoolLogFilters> = {}): PoolLogFilters {
  return { ...emptyPoolLogFilters(RANGE), ...patch }
}

describe('pool request log query string', () => {
  it('sends only the page and the time range when nothing is filtered', () => {
    const params = poolLogSearchParams('vendor', filters(), 1, 100)
    expect(Object.fromEntries(params)).toEqual({
      p: '1',
      page_size: '100',
      start_timestamp: String(Date.UTC(2026, 11, 1) / 1000),
      end_timestamp: String(Date.UTC(2026, 11, 2) / 1000),
    })
  })

  it('sends quota_group_id=0 for keys in no group and leaves it out for all groups', () => {
    expect(
      poolLogSearchParams('vendor', filters({ quotaGroupId: '0' }), 1, 20).get(
        'quota_group_id'
      )
    ).toBe('0')
    expect(
      poolLogSearchParams('vendor', filters({ quotaGroupId: '' }), 1, 20).has(
        'quota_group_id'
      )
    ).toBe(false)
  })

  it('sends an exact outcome without type, and success or error as type', () => {
    const outcome = poolLogSearchParams(
      'admin',
      filters({ type: 'outcome:banned' }),
      1,
      20
    )
    expect(outcome.get('outcome')).toBe('banned')
    expect(outcome.has('type')).toBe(false)
    const error = poolLogSearchParams(
      'admin',
      filters({ type: 'error' }),
      1,
      20
    )
    expect(error.get('type')).toBe('error')
    expect(error.has('outcome')).toBe(false)
  })

  it('trims text filters and drops blank ones', () => {
    const params = poolLogSearchParams(
      'vendor',
      filters({
        modelName: '  claude-opus-5 ',
        requestId: '   ',
        channelId: ' 12 ',
      }),
      2,
      20
    )
    expect(params.get('model_name')).toBe('claude-opus-5')
    expect(params.get('channel_id')).toBe('12')
    expect(params.has('request_id')).toBe(false)
    expect(params.get('p')).toBe('2')
  })

  it('sends supplier_id only from the admin page', () => {
    expect(
      poolLogSearchParams('admin', filters({ supplierId: '3' }), 1, 20).get(
        'supplier_id'
      )
    ).toBe('3')
    expect(
      poolLogSearchParams('vendor', filters({ supplierId: '3' }), 1, 20).has(
        'supplier_id'
      )
    ).toBe(false)
  })
})
