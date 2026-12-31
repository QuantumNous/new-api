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
import { describe, expect, test } from 'vitest'

import { CHANNEL_STATUS } from '../../constants'
import { channelSchema, type Channel } from '../../types'
import { getPriorityTierShares, summarizeTagChannels } from '../tag-summary'

function makeChannel(id: number, overrides: Partial<Channel> = {}): Channel {
  return channelSchema.parse({
    id,
    name: `channel-${id}`,
    type: 1,
    key: '',
    status: CHANNEL_STATUS.ENABLED,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
    tag: 'pool',
    ...overrides,
  })
}

describe('summarizeTagChannels', () => {
  test('counts each channel state separately', () => {
    const summary = summarizeTagChannels([
      makeChannel(1),
      makeChannel(2),
      makeChannel(3, { status: CHANNEL_STATUS.MANUAL_DISABLED }),
      makeChannel(4, { status: CHANNEL_STATUS.AUTO_DISABLED }),
    ])

    expect(summary).toMatchObject({
      total: 4,
      enabled: 2,
      manualDisabled: 1,
      autoDisabled: 1,
    })
  })

  test('orders types by how many channels use them', () => {
    const summary = summarizeTagChannels([
      makeChannel(1, { type: 3 }),
      makeChannel(2, { type: 1 }),
      makeChannel(3, { type: 1 }),
    ])

    expect(summary.types).toEqual([
      { value: 1, count: 2 },
      { value: 3, count: 1 },
    ])
  })

  test('counts unique models per channel ordered by coverage then name', () => {
    const summary = summarizeTagChannels([
      makeChannel(1, { models: 'gpt-4o,gpt-4o,o3' }),
      makeChannel(2, { models: 'gpt-4o,claude-sonnet-4' }),
    ])

    expect(summary.models).toEqual([
      { value: 'gpt-4o', count: 2 },
      { value: 'claude-sonnet-4', count: 1 },
      { value: 'o3', count: 1 },
    ])
  })

  test('lists priorities from highest to lowest with their channel counts', () => {
    const summary = summarizeTagChannels([
      makeChannel(1, { priority: 0 }),
      makeChannel(2, { priority: 10 }),
      makeChannel(3, { priority: 10 }),
      makeChannel(4, { priority: 5 }),
    ])

    expect(summary.priorities).toEqual([
      { value: 10, count: 2 },
      { value: 5, count: 1 },
      { value: 0, count: 1 },
    ])
  })

  test('counts the channels at each weight from the highest weight down', () => {
    const summary = summarizeTagChannels([
      makeChannel(1, { weight: 1 }),
      makeChannel(2, { weight: 20 }),
      makeChannel(3, { weight: 1 }),
      makeChannel(4, { weight: 5 }),
    ])

    expect(summary.weights).toEqual([
      { value: 20, count: 1 },
      { value: 5, count: 1 },
      { value: 1, count: 2 },
    ])
  })

  test('sums cumulative used quota across all channels', () => {
    const summary = summarizeTagChannels([
      makeChannel(1, { used_quota: 500_000 }),
      makeChannel(2, {
        used_quota: 250_000,
        status: CHANNEL_STATUS.MANUAL_DISABLED,
      }),
      makeChannel(3, { used_quota: 0 }),
    ])

    expect(summary.usedQuota).toBe(750_000)
  })

  test('averages response times over tested channels only', () => {
    const summary = summarizeTagChannels([
      makeChannel(1, { test_time: 100, response_time: 400 }),
      makeChannel(2, { test_time: 300, response_time: 800 }),
      makeChannel(3),
    ])

    expect(summary.averageResponseTime).toBe(600)
    expect(summary.lastTestTime).toBe(300)
  })

  test('reports no response time when no channel was tested', () => {
    const summary = summarizeTagChannels([makeChannel(1), makeChannel(2)])

    expect(summary.averageResponseTime).toBeNull()
    expect(summary.lastTestTime).toBeNull()
  })

  test('merges the groups of all channels without duplicates', () => {
    const summary = summarizeTagChannels([
      makeChannel(1, { group: 'vip,default' }),
      makeChannel(2, { group: 'default' }),
    ])

    expect(summary.groups).toEqual(['default', 'vip'])
  })
})

describe('getPriorityTierShares', () => {
  test('splits a priority tier by weight', () => {
    const shares = getPriorityTierShares([
      { id: 1, priority: 10, weight: 3, enabled: true },
      { id: 2, priority: 10, weight: 1, enabled: true },
      { id: 3, priority: 5, weight: 7, enabled: true },
    ])

    expect([shares.get(1), shares.get(2), shares.get(3)]).toEqual([
      0.75, 0.25, 1,
    ])
  })

  test('splits a tier evenly when every weight is 0', () => {
    const shares = getPriorityTierShares([
      { id: 1, priority: 10, weight: 0, enabled: true },
      { id: 2, priority: 10, weight: 0, enabled: true },
    ])

    expect([shares.get(1), shares.get(2)]).toEqual([0.5, 0.5])
  })

  test('gives disabled channels no share', () => {
    const shares = getPriorityTierShares([
      { id: 1, priority: 10, weight: 1, enabled: true },
      { id: 2, priority: 10, weight: 9, enabled: false },
    ])

    expect(shares.get(1)).toBe(1)
    expect(shares.has(2)).toBe(false)
  })
})
