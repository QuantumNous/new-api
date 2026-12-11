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
export const MAX_CUSTOM_PAGE_NAME_LENGTH = 30
export const MAX_CUSTOM_PAGE_URL_LENGTH = 500
export const MAX_CUSTOM_PAGES = 50

export const CUSTOM_PAGE_ICONS = [
  'pages',
  'link',
  'globe',
  'book',
  'chart',
  'server',
  'terminal',
  'cloud',
  'database',
  'activity',
  'users',
  'shopping',
] as const

export type CustomPageIcon = (typeof CUSTOM_PAGE_ICONS)[number]

export function isCustomPageIcon(value: string): boolean {
  return (CUSTOM_PAGE_ICONS as readonly string[]).includes(value)
}

export const CUSTOM_PAGE_HIGHLIGHT_PRESETS = [
  { value: 'blue', hex: '#3b82f6', label: 'Blue' },
  { value: 'cyan', hex: '#06b6d4', label: 'Cyan' },
  { value: 'teal', hex: '#14b8a6', label: 'Teal' },
  { value: 'green', hex: '#22c55e', label: 'Green' },
  { value: 'yellow', hex: '#eab308', label: 'Yellow' },
  { value: 'orange', hex: '#f97316', label: 'Orange' },
  { value: 'purple', hex: '#a855f7', label: 'Purple' },
  { value: 'pink', hex: '#ec4899', label: 'Pink' },
  { value: 'red', hex: '#ef4444', label: 'Red' },
] as const

export type CustomPageHighlightColor = string

export function isCustomPageHexColor(value: string): boolean {
  return /^#[0-9a-f]{6}$/i.test(value)
}

export function isCustomPageHighlightColor(value: string): boolean {
  return (
    value === '' ||
    CUSTOM_PAGE_HIGHLIGHT_PRESETS.some(
      (preset) =>
        preset.value ===
        (value as (typeof CUSTOM_PAGE_HIGHLIGHT_PRESETS)[number]['value'])
    ) ||
    isCustomPageHexColor(value)
  )
}

export function customPageHighlightHex(
  value: string | undefined
): string | undefined {
  if (!value) return undefined
  if (isCustomPageHexColor(value)) return value.toLowerCase()
  return CUSTOM_PAGE_HIGHLIGHT_PRESETS.find((preset) => preset.value === value)
    ?.hex
}

export type CustomPage = {
  name: string
  url: string
  icon?: CustomPageIcon
  adminOnly: boolean
  highlight: boolean
  highlightColor?: CustomPageHighlightColor
}

export type CustomPageLink = CustomPage & { slug: string; href: string }

export function isCustomPageURL(value: string): boolean {
  if (!/^https?:\/\/[^/\\]/i.test(value) || /[\s\\]/u.test(value)) return false
  try {
    const url = new URL(value)
    return (
      Boolean(url.hostname) &&
      !url.username &&
      !url.password &&
      (url.protocol === 'http:' || url.protocol === 'https:')
    )
  } catch {
    return false
  }
}

export function normalizeCustomPages(value: unknown): CustomPage[] {
  if (!Array.isArray(value)) return []
  const pages: CustomPage[] = []
  const names = new Set<string>()
  for (const entry of value) {
    if (
      !entry ||
      typeof entry !== 'object' ||
      typeof entry.name !== 'string' ||
      typeof entry.url !== 'string'
    ) {
      continue
    }
    if (
      (entry.adminOnly !== undefined && typeof entry.adminOnly !== 'boolean') ||
      (entry.highlight !== undefined && typeof entry.highlight !== 'boolean') ||
      (entry.icon !== undefined &&
        (typeof entry.icon !== 'string' || !isCustomPageIcon(entry.icon))) ||
      (entry.highlightColor !== undefined &&
        (typeof entry.highlightColor !== 'string' ||
          !isCustomPageHighlightColor(entry.highlightColor)))
    ) {
      continue
    }
    const name = entry.name.trim()
    const url = entry.url.trim()
    if (
      !name ||
      /[\r\n\t]/.test(entry.name) ||
      [...name].length > MAX_CUSTOM_PAGE_NAME_LENGTH ||
      [...url].length > MAX_CUSTOM_PAGE_URL_LENGTH ||
      !isCustomPageURL(url) ||
      names.has(name.toLowerCase())
    ) {
      continue
    }
    names.add(name.toLowerCase())
    pages.push({
      name,
      url,
      ...(entry.icon ? { icon: entry.icon as CustomPageIcon } : {}),
      adminOnly: entry.adminOnly ?? false,
      highlight: entry.highlight ?? false,
      ...(entry.highlightColor
        ? { highlightColor: entry.highlightColor.toLowerCase() }
        : {}),
    })
  }
  return pages
}

function stableNameHash(name: string): string {
  let hash = 0x811c9dc5
  for (const char of name) {
    hash ^= char.codePointAt(0) ?? 0
    hash = Math.imul(hash, 0x01000193)
  }
  return (hash >>> 0).toString(36)
}

// Slugs depend only on the page name, never on its position or on which pages
// the current role can see, so a page keeps the same URL for admins and users.
export function customPageSlug(name: string): string {
  return (
    name
      .toLowerCase()
      .replaceAll(/[^a-z0-9]+/g, '-')
      .replaceAll(/^-|-$/g, '')
      .slice(0, 40)
      .replaceAll(/-$/g, '') || `page-${stableNameHash(name)}`
  )
}

export function buildCustomPageLinks(pages: CustomPage[]): CustomPageLink[] {
  const used = new Set<string>()
  return pages.map((page) => {
    const base = customPageSlug(page.name)
    const hashed = `${base}-${stableNameHash(page.name)}`
    let slug = used.has(base) ? hashed : base
    let suffix = 2
    while (used.has(slug)) slug = `${hashed}-${suffix++}`
    used.add(slug)
    return { ...page, slug, href: `/embed/${slug}` }
  })
}

export function parseCustomPagesOption(raw: string): CustomPage[] {
  try {
    return normalizeCustomPages(JSON.parse(raw))
  } catch {
    return []
  }
}

type CustomPageInput = Omit<CustomPage, 'icon' | 'highlightColor'> & {
  icon?: string
  highlightColor?: string
}

export function serializeCustomPages(pages: CustomPageInput[]): string {
  return JSON.stringify(
    pages.map((page) => ({
      name: page.name.trim(),
      url: page.url.trim(),
      ...(page.icon && isCustomPageIcon(page.icon) ? { icon: page.icon } : {}),
      adminOnly: page.adminOnly,
      highlight: page.highlight,
      ...(page.highlightColor ? { highlightColor: page.highlightColor } : {}),
    }))
  )
}
