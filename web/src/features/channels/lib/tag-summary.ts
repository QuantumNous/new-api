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
import { CHANNEL_STATUS } from '../constants'
import type { Channel } from '../types'
import { parseGroupsList, parseModelsList } from './channel-utils'

/** Consistent channel status display order: Enabled -> Auto Disabled -> Disabled -> Unknown. */
export function statusSortRank(status: number): number {
  if (status === CHANNEL_STATUS.ENABLED) return 0
  if (status === CHANNEL_STATUS.AUTO_DISABLED) return 1
  if (status === CHANNEL_STATUS.MANUAL_DISABLED) return 2
  return 3
}

export type CountedValue<T> = { value: T; count: number }

export type TagChannelSummary = {
  total: number
  enabled: number
  manualDisabled: number
  autoDisabled: number
  /** Channel types, most channels first. */
  types: CountedValue<number>[]
  /** Models served by channels in this tag, most supported channels first. */
  models: CountedValue<string>[]
  /** Priorities from highest to lowest, the order routing tries them. */
  priorities: CountedValue<number>[]
  /** Weights from highest to lowest. */
  weights: CountedValue<number>[]
  usedQuota: number
  /** Every group any channel serves, in alphabetical order. */
  groups: string[]
  /** Average response time in ms of the tested channels. */
  averageResponseTime: number | null
  testedCount: number
  lastTestTime: number | null
}

function countValues<T>(values: T[]): Map<T, number> {
  const counts = new Map<T, number>()
  for (const value of values) {
    counts.set(value, (counts.get(value) ?? 0) + 1)
  }
  return counts
}

function toCounted<T>(counts: Map<T, number>): CountedValue<T>[] {
  return [...counts].map(([value, count]) => ({ value, count }))
}

export function summarizeTagChannels(channels: Channel[]): TagChannelSummary {
  let usedQuota = 0
  let responseTotal = 0
  let testedCount = 0
  let lastTestTime: number | null = null

  for (const channel of channels) {
    usedQuota += channel.used_quota || 0
    if (channel.test_time > 0) {
      testedCount++
      responseTotal += channel.response_time || 0
      lastTestTime = Math.max(lastTestTime ?? 0, channel.test_time)
    }
  }

  const statuses = countValues(channels.map((channel) => channel.status))

  return {
    total: channels.length,
    enabled: statuses.get(CHANNEL_STATUS.ENABLED) ?? 0,
    manualDisabled: statuses.get(CHANNEL_STATUS.MANUAL_DISABLED) ?? 0,
    autoDisabled: statuses.get(CHANNEL_STATUS.AUTO_DISABLED) ?? 0,
    types: toCounted(countValues(channels.map((channel) => channel.type))).sort(
      (a, b) => b.count - a.count || a.value - b.value
    ),
    models: toCounted(
      countValues(
        channels.flatMap((channel) => [
          ...new Set(parseModelsList(channel.models)),
        ])
      )
    ).sort((a, b) => b.count - a.count || a.value.localeCompare(b.value)),
    priorities: toCounted(
      countValues(channels.map((channel) => channel.priority ?? 0))
    ).sort((a, b) => b.value - a.value),
    weights: toCounted(
      countValues(channels.map((channel) => channel.weight ?? 0))
    ).sort((a, b) => b.value - a.value),
    usedQuota,
    groups: [
      ...new Set(channels.flatMap((channel) => parseGroupsList(channel.group))),
    ].sort((a, b) => a.localeCompare(b)),
    averageResponseTime:
      testedCount > 0 ? Math.round(responseTotal / testedCount) : null,
    testedCount,
    lastTestTime,
  }
}

/**
 * Share of traffic each enabled channel gets among the enabled channels with
 * the same priority, following `PickWeightedChannel` in the backend: weights
 * are proportional, and a tier whose weights are all 0 is split evenly.
 * Disabled channels get no share.
 */
export function getPriorityTierShares(
  channels: { id: number; priority: number; weight: number; enabled: boolean }[]
): Map<number, number> {
  const tiers = new Map<number, { id: number; weight: number }[]>()
  for (const channel of channels) {
    if (!channel.enabled) continue
    const tier = tiers.get(channel.priority) ?? []
    tier.push({ id: channel.id, weight: channel.weight })
    tiers.set(channel.priority, tier)
  }
  const shares = new Map<number, number>()
  for (const tier of tiers.values()) {
    const sum = tier.reduce((total, channel) => total + channel.weight, 0)
    for (const channel of tier) {
      shares.set(channel.id, sum > 0 ? channel.weight / sum : 1 / tier.length)
    }
  }
  return shares
}
