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
import { useAuthStore } from '@/stores/auth-store'

import { MESSAGE_STATUS, STORAGE_KEYS } from '../../constants'
import type { PlaygroundConfig, ParameterEnabled, Message } from '../../types'
import {
  finalizeMessage,
  isAssistantMessagePending,
  sanitizeMessagesOnLoad,
} from '../message/message-streaming-utils'
import { completeAssistantTiming } from '../message/message-timing-utils'
import { hasMessageContent } from '../message/message-utils'
import {
  MAX_LOADED_MESSAGE_CHARS,
  MAX_LOADED_MESSAGES_CHARS,
  MAX_STORED_MESSAGES,
  MAX_STORED_MESSAGES_BYTES,
  STORAGE_VERSION,
  messagesSchema,
  parameterEnabledSchema,
  playgroundConfigSchema,
} from './storage-schema'

type StoredEnvelope<T> = {
  version: number
  data: T
}

const TRUNCATED_CONTENT_SUFFIX = '\n\n[...]'
// 生成图只有远程链接值得落盘：data URL（b64_json 响应）单张就可能上 MB，
// 会撞上 MAX_STORED_MESSAGES_BYTES 的读取上限，连带把整段历史清掉。
const PERSISTABLE_IMAGE_URL_PATTERN = /^https?:\/\//i
const MAX_PERSISTED_IMAGE_URL_CHARS = 2048
const MIN_PREFIX_COLLAPSE_LENGTH = 2000
const MIN_REPEATED_SECTION_COUNT = 3
const SECTION_HEADING_LINE_PATTERN = /^#{2,6}\s+\d+\.\s+.+$/gm
const MAX_SHRINK_ROUNDS = 20

function getUserStorageKey(key: string): string | null {
  // Legacy data has no owner; never assign it to the next signed-in account.
  for (const legacyKey of Object.values(STORAGE_KEYS)) {
    localStorage.removeItem(legacyKey)
  }
  const userId = useAuthStore.getState().auth.user?.id
  return userId == null ? null : `${key}:${userId}`
}

function readStoredValue(baseKey: string): unknown | null {
  const key = getUserStorageKey(baseKey)
  if (!key) return null
  const saved = localStorage.getItem(key)
  if (!saved) return null

  return JSON.parse(saved) as unknown
}

function estimateStoredMessagesSize(messages: unknown): number {
  return JSON.stringify({
    version: STORAGE_VERSION,
    data: messages,
  }).length
}

/**
 * Shrink the text of a message by the given divisor (2 halves it).
 * Returns the same object when nothing could be shortened.
 */
function shrinkMessageText(message: Message, divisor: number): Message {
  let changed = false

  const versions = message.versions.map((version) => {
    const maxLength = Math.floor(version.content.length / divisor)
    const content = truncateText(version.content, maxLength)
    if (content === version.content) return version
    changed = true
    return { ...version, content }
  })

  let reasoning = message.reasoning
  if (reasoning) {
    const maxLength = Math.floor(reasoning.content.length / divisor)
    const content = truncateText(reasoning.content, maxLength)
    if (content !== reasoning.content) {
      changed = true
      reasoning = { ...reasoning, content }
    }
  }

  if (!changed) return message
  return reasoning
    ? { ...message, versions, reasoning }
    : { ...message, versions }
}

/**
 * Fit a parsed message list into the localStorage byte budget while keeping
 * the newest turns. Oversized payloads used to wipe the whole key; instead we
 * drop the oldest messages first, then their generated image links, and only
 * as a last resort shrink the text so the latest message still survives.
 */
function fitMessagesIntoStorageBudget(
  messages: Message[],
  maxBytes: number
): Message[] {
  let fitted = trimMessages(messages)

  // 1. Drop the oldest messages while more than one remains.
  while (fitted.length > 1 && estimateStoredMessagesSize(fitted) > maxBytes) {
    fitted = fitted.slice(1)
  }

  if (estimateStoredMessagesSize(fitted) <= maxBytes) {
    return fitted
  }

  // 2. Drop generated image links, oldest message first. They are remote
  //    links only; the message keeps `imageCount` for the expiry hint.
  for (let index = 0; index < fitted.length; index++) {
    if (estimateStoredMessagesSize(fitted) <= maxBytes) break
    const message = fitted[index]
    if (!message?.generatedImages?.length) continue
    const next = [...fitted]
    next[index] = { ...message, generatedImages: [] }
    fitted = next
  }

  if (estimateStoredMessagesSize(fitted) <= maxBytes) {
    return fitted
  }

  // 3. Last resort: halve the text of every message until the payload fits.
  for (let round = 0; round < MAX_SHRINK_ROUNDS; round++) {
    const next = fitted.map((message) => shrinkMessageText(message, 2))
    if (next.every((message, index) => message === fitted[index])) {
      break
    }
    fitted = next
    if (estimateStoredMessagesSize(fitted) <= maxBytes) break
  }

  return fitted
}

function readStoredMessagesValue(): unknown | null {
  const key = getUserStorageKey(STORAGE_KEYS.MESSAGES)
  if (!key) return null
  const saved = localStorage.getItem(key)
  if (!saved) return null

  const parsed = JSON.parse(saved) as unknown
  if (saved.length <= MAX_STORED_MESSAGES_BYTES) {
    return parsed
  }

  // Over-budget payload: trim the oldest data instead of removing the whole
  // key, then persist the trimmed version so the next load is cheap.
  const data = unwrapStoredValue(parsed)
  if (!Array.isArray(data)) {
    localStorage.removeItem(key)
    return null
  }

  const fitted = fitMessagesIntoStorageBudget(
    data as Message[],
    MAX_STORED_MESSAGES_BYTES
  )
  localStorage.setItem(
    key,
    JSON.stringify({ version: STORAGE_VERSION, data: fitted })
  )
  return fitted
}

function unwrapStoredValue(value: unknown): unknown {
  if (!value || typeof value !== 'object') {
    return value
  }

  if ('version' in value && 'data' in value) {
    return (value as StoredEnvelope<unknown>).data
  }

  return value
}

function writeStoredValue<T>(baseKey: string, data: T): void {
  const key = getUserStorageKey(baseKey)
  if (!key) return
  const payload: StoredEnvelope<T> = {
    version: STORAGE_VERSION,
    data,
  }

  localStorage.setItem(key, JSON.stringify(payload))
}

function trimMessages(messages: Message[]): Message[] {
  if (messages.length <= MAX_STORED_MESSAGES) {
    return messages
  }

  return messages.slice(-MAX_STORED_MESSAGES)
}

function isPersistableImageUrl(url: string): boolean {
  return (
    url.length <= MAX_PERSISTED_IMAGE_URL_CHARS &&
    PERSISTABLE_IMAGE_URL_PATTERN.test(url)
  )
}

/**
 * Drop generated images that cannot be re-downloaded after a reload.
 * Inline data URLs stay in memory only; the message keeps its `imageCount`,
 * so the expiry hint still explains where the picture went.
 */
function sanitizeMessageForSave(message: Message): Message {
  const generatedImages = message.generatedImages
  if (!generatedImages || generatedImages.length === 0) {
    return message
  }

  const persistable = generatedImages.filter((image) =>
    isPersistableImageUrl(image.url)
  )
  if (persistable.length === generatedImages.length) {
    return message
  }

  return { ...message, generatedImages: persistable }
}

function getMessageSize(message: Message): number {
  const versionsSize = message.versions.reduce(
    (total, version) => total + version.content.length,
    0
  )
  const reasoningSize = message.reasoning?.content.length ?? 0
  const generatedImagesSize = message.generatedImages?.length
    ? JSON.stringify(message.generatedImages).length
    : 0

  return versionsSize + reasoningSize + generatedImagesSize
}

function truncateText(text: string, maxLength: number): string {
  if (text.length <= maxLength) {
    return text
  }

  if (maxLength <= TRUNCATED_CONTENT_SUFFIX.length) {
    return text.slice(0, maxLength)
  }

  return `${text.slice(0, maxLength - TRUNCATED_CONTENT_SUFFIX.length)}${TRUNCATED_CONTENT_SUFFIX}`
}

type SectionOccurrence = {
  heading: string
  index: number
}

function getSectionOccurrences(text: string): SectionOccurrence[] {
  const occurrences: SectionOccurrence[] = []
  const matches = text.matchAll(SECTION_HEADING_LINE_PATTERN)
  for (const match of matches) {
    const index = match.index
    if (index === undefined) {
      continue
    }

    occurrences.push({
      heading: match[0],
      index,
    })
  }

  return occurrences
}

function getHeadingCounts(
  occurrences: SectionOccurrence[]
): Map<string, number> {
  const counts = new Map<string, number>()

  for (const occurrence of occurrences) {
    counts.set(occurrence.heading, (counts.get(occurrence.heading) ?? 0) + 1)
  }

  return counts
}

function findLastRepeatedSectionRunStart(text: string): number {
  const occurrences = getSectionOccurrences(text)
  const headingCounts = getHeadingCounts(occurrences)
  const lastRepeatedIndexes: number[] = []
  const seenHeadings = new Set<string>()

  for (let index = occurrences.length - 1; index >= 0; index--) {
    const occurrence = occurrences[index]
    const count = headingCounts.get(occurrence.heading) ?? 0

    if (
      count < MIN_REPEATED_SECTION_COUNT ||
      seenHeadings.has(occurrence.heading)
    ) {
      continue
    }

    seenHeadings.add(occurrence.heading)
    lastRepeatedIndexes.push(occurrence.index)
  }

  if (lastRepeatedIndexes.length === 0) {
    return -1
  }

  return Math.min(...lastRepeatedIndexes)
}

function collapseRepeatedSectionSnapshots(text: string): string {
  if (text.length < MIN_PREFIX_COLLAPSE_LENGTH) {
    return text
  }

  const lastRepeatedRunStart = findLastRepeatedSectionRunStart(text)
  if (lastRepeatedRunStart === -1) {
    return text
  }

  return text.slice(lastRepeatedRunStart)
}

function normalizeStoredMessageForLoad(message: Message): Message {
  let changed = false
  const versions = message.versions.map((version) => {
    const collapsedContent = collapseRepeatedSectionSnapshots(version.content)
    const content = truncateText(collapsedContent, MAX_LOADED_MESSAGE_CHARS)

    if (content === version.content && collapsedContent === version.content) {
      return version
    }

    changed = true
    return {
      ...version,
      content,
    }
  })

  const reasoning = message.reasoning
    ? {
        ...message.reasoning,
        content: truncateText(
          message.reasoning.content,
          MAX_LOADED_MESSAGE_CHARS
        ),
      }
    : undefined

  if (reasoning?.content !== message.reasoning?.content) {
    changed = true
  }

  const normalized = changed ? { ...message, versions, reasoning } : message

  if (!isAssistantMessagePending(normalized)) {
    return normalized
  }

  const hasContent = hasMessageContent(normalized)
  const hasReasoning = normalized.reasoning?.content.trim()

  if (!hasContent && !hasReasoning) {
    return normalized
  }

  const completedAt =
    normalized.completedAt ??
    normalized.reasoning?.completedAt ??
    normalized.startedAt ??
    normalized.createdAt ??
    Date.now()

  return completeAssistantTiming(
    {
      ...finalizeMessage(normalized),
      status: MESSAGE_STATUS.COMPLETE,
      isReasoningStreaming: false,
    },
    completedAt
  )
}

function trimMessagesByContentSize(messages: Message[]): Message[] {
  let totalSize = 0
  const result: Message[] = []

  for (let index = messages.length - 1; index >= 0; index--) {
    const message = messages[index]
    const messageSize = getMessageSize(message)

    if (
      result.length > 0 &&
      totalSize + messageSize > MAX_LOADED_MESSAGES_CHARS
    ) {
      break
    }

    totalSize += messageSize
    result.push(message)
  }

  return result.reverse()
}

/**
 * Load playground config from localStorage
 */
export function loadConfig(): Partial<PlaygroundConfig> {
  try {
    const saved = readStoredValue(STORAGE_KEYS.CONFIG)
    if (!saved) return {}

    return playgroundConfigSchema.parse(unwrapStoredValue(saved))
  } catch (error) {
    // eslint-disable-next-line no-console
    console.error('Failed to load config:', error)
  }
  return {}
}

/**
 * Save playground config to localStorage
 */
export function saveConfig(config: Partial<PlaygroundConfig>): void {
  try {
    const parsed = playgroundConfigSchema.parse(config)
    writeStoredValue(STORAGE_KEYS.CONFIG, parsed)
  } catch (error) {
    // eslint-disable-next-line no-console
    console.error('Failed to save config:', error)
  }
}

/**
 * Load parameter enabled state from localStorage
 */
export function loadParameterEnabled(): Partial<ParameterEnabled> {
  try {
    const saved = readStoredValue(STORAGE_KEYS.PARAMETER_ENABLED)
    if (!saved) return {}

    return parameterEnabledSchema.parse(unwrapStoredValue(saved))
  } catch (error) {
    // eslint-disable-next-line no-console
    console.error('Failed to load parameter enabled:', error)
  }
  return {}
}

/**
 * Save parameter enabled state to localStorage
 */
export function saveParameterEnabled(
  parameterEnabled: Partial<ParameterEnabled>
): void {
  try {
    const parsed = parameterEnabledSchema.parse(parameterEnabled)
    writeStoredValue(STORAGE_KEYS.PARAMETER_ENABLED, parsed)
  } catch (error) {
    // eslint-disable-next-line no-console
    console.error('Failed to save parameter enabled:', error)
  }
}

/**
 * Load messages from localStorage
 */
export function loadMessages(): Message[] | null {
  try {
    const saved = readStoredMessagesValue()
    if (!saved) return null

    const parsed = messagesSchema.parse(unwrapStoredValue(saved)) as Message[]
    const normalized = parsed.map(normalizeStoredMessageForLoad)
    const normalizedChanged = normalized.some(
      (message, index) => message !== parsed[index]
    )
    const trimmed = trimMessages(normalized)
    const sizeTrimmed = trimMessagesByContentSize(trimmed)
    const sanitized = sanitizeMessagesOnLoad(sizeTrimmed)

    if (
      normalizedChanged ||
      trimmed !== normalized ||
      sizeTrimmed !== trimmed ||
      sanitized !== sizeTrimmed
    ) {
      saveMessages(sanitized)
    }

    return sanitized
  } catch (error) {
    // eslint-disable-next-line no-console
    console.error('Failed to load messages:', error)
  }
  return null
}

/**
 * Save messages to localStorage
 */
export function saveMessages(messages: Message[]): void {
  try {
    const trimmed = trimMessages(messages)
    const persistable = trimmed.map(sanitizeMessageForSave)
    const parsed = messagesSchema.parse(persistable) as Message[]
    // Never write more than the reader accepts, otherwise the next load would
    // have to trim (or, before this guard, drop the whole key).
    const fitted = fitMessagesIntoStorageBudget(
      parsed,
      MAX_STORED_MESSAGES_BYTES
    )
    writeStoredValue(STORAGE_KEYS.MESSAGES, fitted)
  } catch (error) {
    // eslint-disable-next-line no-console
    console.error('Failed to save messages:', error)
  }
}

/**
 * Clear the signed-in user's playground data
 */
export function clearPlaygroundData(): void {
  try {
    for (const baseKey of Object.values(STORAGE_KEYS)) {
      const key = getUserStorageKey(baseKey)
      if (key) localStorage.removeItem(key)
    }
  } catch (error) {
    // eslint-disable-next-line no-console
    console.error('Failed to clear playground data:', error)
  }
}
