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
import { t } from 'i18next'
import {
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useRef,
  useState,
} from 'react'

import { fetchTokenKey, getApiKey, getApiKeys } from '@/features/keys/api'
import { API_KEY_STATUS } from '@/features/keys/constants'
import type { ApiKey } from '@/features/keys/types'
import { createServerError } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { chatLinkRequiresApiKey, type ChatPreset } from '../lib/chat-links'

export type ChatKeyOption = Pick<
  ApiKey,
  'id' | 'name' | 'group' | 'expired_time'
>

function unexpired(key: ChatKeyOption) {
  return key.expired_time === -1 || key.expired_time * 1000 > Date.now()
}

function usable(key: ApiKey) {
  return (
    key.status === API_KEY_STATUS.ENABLED &&
    unexpired(key) &&
    (key.unlimited_quota || key.remain_quota > 0)
  )
}

export async function fetchChatKeyOptions() {
  // Offset pagination can skip a key when another tab changes the list.
  // Discard a shifted scan and retry once before refusing to auto-select.
  const options = (await readChatKeyPages()) ?? (await readChatKeyPages())
  if (!options) throw new Error(t('Failed to load API keys'))
  if (!options.choices.length) throw new Error(t('No enabled tokens available'))
  return options
}

async function readChatKeyPages() {
  let firstPage: { total: number; pageSize: number } | undefined
  const seen = new Set<number>()
  const options: ChatKeyOption[] = []
  for (let p = 1; ; p++) {
    const result = await getApiKeys({ p, size: 100 })
    const page = result.data
    if (
      !result.success ||
      !page ||
      page.page !== p ||
      !Number.isSafeInteger(page.page_size) ||
      page.page_size < 1 ||
      !Number.isSafeInteger(page.total) ||
      page.total < 0
    ) {
      throw createServerError(result, t('Failed to load API keys'))
    }
    firstPage ??= { total: page.total, pageSize: page.page_size }
    if (
      page.total !== firstPage.total ||
      page.page_size !== firstPage.pageSize ||
      (page.items?.length ?? 0) !==
        Math.min(page.page_size, page.total - (p - 1) * page.page_size)
    ) {
      return null
    }
    for (const key of page.items ?? []) {
      if (seen.has(key.id)) return null
      seen.add(key.id)
      if (!usable(key)) continue
      const { id, name, group, expired_time } = key
      options.push({ id, name, group, expired_time })
    }
    if (p * page.page_size >= page.total) {
      // Separate pages are not a snapshot. A status change on a page we
      // already read can leave the count and every ID unchanged.
      return { choices: options, singlePage: p === 1 }
    }
  }
}

type LaunchResult =
  | { data: string; error?: never }
  | { error: Error; data?: never }
type LaunchState = {
  scope: string
  result?: LaunchResult
  picker?: {
    choices: ChatKeyOption[]
    select: (choice: ChatKeyOption) => void
  }
}

// Scope each choice to a single launch. Never cache a revealed key in React Query.
export function useActiveChatKey(
  preset: ChatPreset | undefined,
  serverAddress: string,
  onComplete?: (result: LaunchResult) => void,
  rowKeyId?: number
) {
  const userId = useAuthStore((state) => state.auth.user?.id)
  const needsKey = Boolean(preset && chatLinkRequiresApiKey(preset.url))
  const scope =
    needsKey && userId
      ? JSON.stringify([
          userId,
          preset?.id,
          preset?.url,
          serverAddress,
          rowKeyId,
        ])
      : ''
  const [state, setState] = useState<LaunchState>()
  if (state && state.scope !== scope) setState(undefined)

  // Invalidate pending work on commit, before passive cleanup can run.
  const committedScope = useRef('')
  useLayoutEffect(() => {
    committedScope.current = scope
    return () => {
      committedScope.current = ''
    }
  }, [scope])

  const finish = useEffectEvent(
    (requestScope: string, result: LaunchResult) => {
      // A previous request can finish before its effect cleanup runs.
      if (requestScope !== scope) return
      if (onComplete) onComplete(result)
      else setState({ scope: requestScope, result })
    }
  )

  useEffect(() => {
    if (!scope) return
    let active = true
    let selected = false
    const isCurrent = () => active && committedScope.current === scope

    function fail(error: unknown) {
      if (!isCurrent()) return
      finish(scope, {
        error:
          error instanceof Error
            ? error
            : new Error(t('Failed to load API keys')),
      })
    }

    async function reveal(id: number) {
      const current = await getApiKey(id)
      if (!isCurrent()) return
      if (!current.success || !current.data || current.data.id !== id) {
        throw createServerError(current, t('Failed to load API keys'))
      }
      if (!usable(current.data)) {
        throw new Error(t('No enabled tokens available'))
      }
      const result = await fetchTokenKey(id)
      if (!isCurrent()) return
      if (!result.success || !result.data?.key) {
        throw createServerError(result, t('Failed to load API keys'))
      }
      finish(scope, { data: `sk-${result.data.key}` })
    }

    async function prepare() {
      // A key-row action is already scoped to a specific key.
      if (rowKeyId !== undefined) return reveal(rowKeyId)
      const { choices, singlePage } = await fetchChatKeyOptions()
      if (!isCurrent()) return
      if (singlePage && choices.length === 1) return reveal(choices[0].id)
      setState({
        scope,
        picker: {
          choices,
          select(choice) {
            if (!isCurrent() || selected || !choices.includes(choice)) return
            selected = true
            setState({ scope })
            void reveal(choice.id).catch(fail)
          },
        },
      })
    }

    void prepare().catch(fail)
    return () => {
      active = false
    }
  }, [scope, rowKeyId])

  return {
    data: state?.result?.data,
    error: state?.result?.error,
    isPending: needsKey && !state?.result,
    picker: state?.picker,
  }
}
