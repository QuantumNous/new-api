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
import { useQuery } from '@tanstack/react-query'

import { requireServerSuccess } from '@/lib/server-error-message'

import { getChannels } from '../api'
import { channelsQueryKeys } from '../lib'
import type { Channel } from '../types'

const TAG_PAGE_SIZE = 100

/**
 * Every channel of a tag, ignoring the list filters. Tag mode pages by tag,
 * so this walks the tag pages until it reaches the tag.
 */
async function fetchTagChannels(tag: string): Promise<Channel[]> {
  for (let page = 1; ; page++) {
    const response = requireServerSuccess(
      await getChannels({ tag_mode: true, p: page, page_size: TAG_PAGE_SIZE })
    )
    const items = response.data?.items ?? []
    const channels = items.filter((channel) => channel.tag === tag)
    if (channels.length > 0) return channels
    const total = response.data?.total ?? 0
    if (items.length === 0 || page * TAG_PAGE_SIZE >= total) return []
  }
}

/** Loads every channel of a tag while `enabled` is true. */
export function useTagChannels(tag: string, enabled: boolean) {
  return useQuery({
    queryKey: [...channelsQueryKeys.lists(), 'tag', tag],
    queryFn: () => fetchTagChannels(tag),
    enabled: enabled && tag !== '',
  })
}

/**
 * Fetches distinct tag names and their channel counts across all tag-mode pages,
 * ignoring list filters, so rename/merge dialogs can detect collisions accurately.
 */
async function fetchAllTagCounts(): Promise<Record<string, number>> {
  const counts: Record<string, number> = {}
  for (let page = 1; ; page++) {
    const response = requireServerSuccess(
      await getChannels({ tag_mode: true, p: page, page_size: TAG_PAGE_SIZE })
    )
    const items = response.data?.items ?? []
    for (const channel of items) {
      if (channel.tag) {
        counts[channel.tag] = (counts[channel.tag] ?? 0) + 1
      }
    }
    const total = response.data?.total ?? 0
    if (items.length === 0 || page * TAG_PAGE_SIZE >= total) return counts
  }
}

/** Loads all existing tag names and channel counts while `enabled` is true. */
export function useAllTagCounts(enabled: boolean) {
  return useQuery({
    queryKey: [...channelsQueryKeys.lists(), 'tag-counts'],
    queryFn: fetchAllTagCounts,
    enabled,
  })
}

/**
 * Loads every channel across all non-tag-mode pages, ignoring list filters, so
 * tag member management can view both current members and available candidates.
 */
async function fetchAllChannels(): Promise<Channel[]> {
  const all: Channel[] = []
  const seen = new Set<number>()
  for (let page = 1; ; page++) {
    const response = requireServerSuccess(
      await getChannels({ tag_mode: false, p: page, page_size: TAG_PAGE_SIZE })
    )
    const items = response.data?.items ?? []
    for (const channel of items) {
      if (!seen.has(channel.id)) {
        seen.add(channel.id)
        all.push(channel)
      }
    }
    const total = response.data?.total ?? 0
    if (items.length === 0 || page * TAG_PAGE_SIZE >= total) return all
  }
}

/** Loads all channels across the site while `enabled` is true. */
export function useAllChannels(enabled: boolean) {
  return useQuery({
    queryKey: [...channelsQueryKeys.lists(), 'all-channels'],
    queryFn: fetchAllChannels,
    enabled,
  })
}
