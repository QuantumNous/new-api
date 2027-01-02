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
import { afterEach, beforeEach, expect, test } from 'vitest'

import { useAuthStore } from '@/stores/auth-store'

import { STORAGE_KEYS } from '../../../constants'
import type { Message } from '../../../types'
import {
  MAX_STORED_MESSAGES_BYTES,
  STORAGE_VERSION,
} from '../storage-schema'
import {
  clearPlaygroundData,
  loadConfig,
  loadMessages,
  loadParameterEnabled,
  saveConfig,
  saveMessages,
  saveParameterEnabled,
} from '../storage'

const messages: Message[] = [
  {
    key: 'a-chat',
    from: 'user',
    versions: [{ id: 'a-version', content: 'Account A private chat' }],
  },
]

function signIn(userId = 1) {
  useAuthStore.getState().auth.setUser({ id: userId, username: 'A', role: 1 })
}

function storedMessagesKey(userId = 1): string {
  return `${STORAGE_KEYS.MESSAGES}:${userId}`
}

function textMessage(key: string, contentLength: number): Message {
  return {
    key,
    from: 'user',
    versions: [{ id: `${key}-v1`, content: 'x'.repeat(contentLength) }],
  }
}

function imageMessage(key: string, imageCount: number): Message {
  return {
    key,
    from: 'assistant',
    versions: [{ id: `${key}-v1`, content: '' }],
    status: 'complete',
    imageCount,
    generatedImages: Array.from({ length: imageCount }, (_, index) => ({
      id: `${key}-img-${index}`,
      url: `https://cdn.example.com/${'a'.repeat(1900)}-${index}.png`,
    })),
  }
}

beforeEach(() => {
  localStorage.clear()
  useAuthStore.getState().auth.reset()
})

afterEach(() => {
  localStorage.clear()
  useAuthStore.getState().auth.reset()
})

test('switching accounts isolates config, messages and parameter toggles and preserves returning account data', () => {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'A', role: 1 })
  saveConfig({ model: 'account-a-model' })
  saveMessages(messages)
  saveParameterEnabled({ temperature: true })

  useAuthStore.getState().auth.reset()
  useAuthStore.getState().auth.setUser({ id: 2, username: 'B', role: 1 })
  expect(loadConfig()).toEqual({})
  expect(loadMessages()).toBeNull()
  expect(loadParameterEnabled()).toEqual({})
  saveConfig({ model: 'account-b-model' })
  saveMessages([])
  saveParameterEnabled({ temperature: false })

  useAuthStore.getState().auth.setUser({ id: 1, username: 'A', role: 1 })
  expect(loadConfig()).toEqual({ model: 'account-a-model' })
  expect(loadMessages()).toEqual(messages)
  expect(loadParameterEnabled()).toEqual({ temperature: true })

  clearPlaygroundData()
  expect(loadMessages()).toBeNull()
  useAuthStore.getState().auth.setUser({ id: 2, username: 'B', role: 1 })
  expect(loadConfig()).toEqual({ model: 'account-b-model' })
  expect(loadMessages()).toEqual([])
  expect(loadParameterEnabled()).toEqual({ temperature: false })
})

test('legacy global data is removed instead of assigned to the first signed-in account', () => {
  localStorage.setItem(
    STORAGE_KEYS.CONFIG,
    JSON.stringify({ model: 'legacy-model' })
  )
  localStorage.setItem(STORAGE_KEYS.MESSAGES, JSON.stringify(messages))
  localStorage.setItem(
    STORAGE_KEYS.PARAMETER_ENABLED,
    JSON.stringify({ temperature: true })
  )
  useAuthStore.getState().auth.setUser({ id: 2, username: 'B', role: 1 })

  expect(loadConfig()).toEqual({})
  expect(loadMessages()).toBeNull()
  expect(loadParameterEnabled()).toEqual({})
  for (const key of Object.values(STORAGE_KEYS)) {
    expect(localStorage.getItem(key)).toBeNull()
  }
})

test('storage calls without a signed-in user do not persist shared data', () => {
  saveConfig({ model: 'signed-out-model' })
  saveMessages(messages)
  saveParameterEnabled({ temperature: true })
  expect(loadConfig()).toEqual({})
  expect(loadMessages()).toBeNull()
  expect(loadParameterEnabled()).toEqual({})
  expect(localStorage.length).toBe(0)
})

test('persists remote generated image links and drops inline data URLs', () => {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'A', role: 1 })
  saveMessages([
    {
      key: 'assistant-images',
      from: 'assistant',
      versions: [{ id: 'v1', content: '' }],
      status: 'complete',
      imageCount: 2,
      generatedImages: [
        {
          id: 'remote',
          url: 'https://cdn.example.com/a.png',
          size: '1664x928',
          revisedPrompt: 'a red fox',
        },
        { id: 'inline', url: 'data:image/png;base64,AAAA' },
        { id: 'dead', url: 'https://cdn.example.com/b.png', expired: true },
      ],
    },
  ])

  const restored = loadMessages()
  expect(restored).toHaveLength(1)
  // 刷新后链接还在（浏览器重新下载），尺寸与过期标记也保留
  expect(restored?.[0].generatedImages).toEqual([
    {
      id: 'remote',
      url: 'https://cdn.example.com/a.png',
      size: '1664x928',
      revisedPrompt: 'a red fox',
    },
    { id: 'dead', url: 'https://cdn.example.com/b.png', expired: true },
  ])
  expect(restored?.[0].imageCount).toBe(2)
})

test('keeps imageCount when every generated image link is unusable inline', () => {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'A', role: 1 })
  saveMessages([
    {
      key: 'assistant-inline',
      from: 'assistant',
      versions: [{ id: 'v1', content: '' }],
      status: 'complete',
      imageCount: 1,
      generatedImages: [{ id: 'inline', url: 'data:image/png;base64,AAAA' }],
    },
  ])

  const restored = loadMessages()
  expect(restored?.[0].generatedImages).toEqual([])
  // imageCount 仍在 → 渲染时走“链接已过期”提示
  expect(restored?.[0].imageCount).toBe(1)
})

test('trims an oversized stored payload to the newest messages instead of dropping the key', () => {
  signIn()
  const oversized = Array.from({ length: 45 }, (_, index) =>
    textMessage(`old-${index}`, 30_000)
  )
  const raw = JSON.stringify({ version: STORAGE_VERSION, data: oversized })
  expect(raw.length).toBeGreaterThan(MAX_STORED_MESSAGES_BYTES)
  localStorage.setItem(storedMessagesKey(), raw)

  const restored = loadMessages()

  // Regression: the whole key used to be removed, losing the conversation.
  expect(restored).not.toBeNull()
  expect(restored?.length).toBeGreaterThan(0)
  expect(restored?.at(-1)?.key).toBe('old-44')
  const persisted = localStorage.getItem(storedMessagesKey())
  expect(persisted).not.toBeNull()
  expect((persisted ?? '').length).toBeLessThanOrEqual(
    MAX_STORED_MESSAGES_BYTES
  )
  expect(JSON.parse(persisted ?? '{}').data.at(-1).key).toBe('old-44')
})

test('counts generated image links toward the loaded content-size budget', () => {
  signIn()
  saveMessages([
    // Small text but ~200 KB of generated image links.
    imageMessage('with-images', 100),
    {
      key: 'newest',
      from: 'user',
      versions: [{ id: 'newest-v1', content: 'latest turn' }],
    },
  ])

  const restored = loadMessages()

  // The older message is over the per-load content budget once its image
  // links are counted, so only the newest turn survives.
  expect(restored?.map((message) => message.key)).toEqual(['newest'])
})

test('never writes more than the storage budget and keeps the newest messages', () => {
  signIn()
  const huge = Array.from({ length: 60 }, (_, index) =>
    textMessage(`msg-${index}`, 30_000)
  )

  saveMessages(huge)

  const persisted = localStorage.getItem(storedMessagesKey())
  expect(persisted).not.toBeNull()
  expect((persisted ?? '').length).toBeLessThanOrEqual(
    MAX_STORED_MESSAGES_BYTES
  )
  const storedData = JSON.parse(persisted ?? '{}').data as Message[]
  expect(storedData.length).toBeGreaterThan(0)
  expect(storedData.length).toBeLessThan(huge.length)
  expect(storedData.at(-1)?.key).toBe('msg-59')
  expect(loadMessages()?.at(-1)?.key).toBe('msg-59')
})
