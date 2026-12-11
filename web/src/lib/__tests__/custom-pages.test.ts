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

import { customPagesSchema } from '@/features/custom-pages/lib/schema'

import {
  buildCustomPageLinks,
  customPageHighlightHex,
  customPageSlug,
  normalizeCustomPages,
  parseCustomPagesOption,
  serializeCustomPages,
} from '../custom-pages'

const page = {
  name: 'Status',
  url: 'https://status.example.com',
  adminOnly: false,
  highlight: true,
}

describe('custom page links', () => {
  it('non-latin names fall back to a stable name hash instead of a position', () => {
    expect(customPageSlug('状态页')).toMatch(/^page-[a-z0-9]+$/)
    expect(customPageSlug('状态页')).toBe(customPageSlug('状态页'))
  })
  it('slugs normalize separators, trim them and truncate to 40 characters', () => {
    expect(customPageSlug(' -- Status / Page -- ')).toBe('status-page')
    expect(customPageSlug('a'.repeat(50))).toBe('a'.repeat(40))
  })
  it('a page keeps the same slug whether admin-only pages precede it or not', () => {
    const pages = [
      { ...page, name: '管理', adminOnly: true },
      { ...page, name: '状态页' },
    ]
    const adminHref = buildCustomPageLinks(pages).find(
      (link) => link.name === '状态页'
    )?.href
    const userHref = buildCustomPageLinks(
      pages.filter((entry) => !entry.adminOnly)
    ).find((link) => link.name === '状态页')?.href
    expect(userHref).toBe(adminHref)
  })
  it('slug conflicts resolve deterministically without reusing positions', () => {
    const names = ['A B', 'A-B', 'A-B-2', 'A_B', '状态页', 'Page 5']
    const hrefs = buildCustomPageLinks(
      names.map((name) => ({ ...page, name }))
    ).map((link) => link.href)
    expect(new Set(hrefs).size).toBe(names.length)
    expect(hrefs[0]).toBe('/embed/a-b')
    expect(hrefs[2]).toBe('/embed/a-b-2')
    expect(hrefs[5]).toBe('/embed/page-5')
    expect(hrefs[1]).toMatch(/^\/embed\/a-b-[a-z0-9]+$/)
    expect(hrefs[3]).toMatch(/^\/embed\/a-b-[a-z0-9]+$/)
  })
})

describe('custom page colors', () => {
  it('maps preset names and custom hex colors to a display color', () => {
    expect(customPageHighlightHex('blue')).toBe('#3b82f6')
    expect(customPageHighlightHex('#A1B2C3')).toBe('#a1b2c3')
    expect(customPageHighlightHex('')).toBeUndefined()
    expect(customPageHighlightHex(undefined)).toBeUndefined()
    expect(customPageHighlightHex('invalid')).toBeUndefined()
  })
  it('accepts custom hex colors and rejects malformed ones', () => {
    const custom = { ...page, highlightColor: '#A1B2C3' }
    expect(customPagesSchema.safeParse({ pages: [custom] }).success).toBe(true)
    expect(parseCustomPagesOption(serializeCustomPages([custom]))).toEqual([
      { ...page, highlightColor: '#a1b2c3' },
    ])
    expect(
      normalizeCustomPages([{ ...page, highlightColor: '#12345' }])
    ).toEqual([])
    expect(
      normalizeCustomPages([{ ...page, highlightColor: '#GGGGGG' }])
    ).toEqual([])
    expect(
      customPagesSchema.safeParse({
        pages: [{ ...page, highlightColor: 'invalid' }],
      }).success
    ).toBe(false)
  })
})

describe('custom page icons and limits', () => {
  it('icons round-trip and unknown icons are rejected', () => {
    const iconPage = { ...page, icon: 'globe' as const }
    expect(parseCustomPagesOption(serializeCustomPages([iconPage]))).toEqual([
      iconPage,
    ])
    expect(normalizeCustomPages([{ ...page, icon: 'evil' }])).toEqual([])
    expect(
      customPagesSchema.safeParse({ pages: [{ ...page, icon: 'evil' }] })
        .success
    ).toBe(false)
  })
  it('schema rejects duplicate URLs and more than 50 pages', () => {
    expect(
      customPagesSchema.safeParse({
        pages: [page, { ...page, name: 'Other' }],
      }).success
    ).toBe(false)
    const pages = Array.from({ length: 50 }, (_, i) => ({
      ...page,
      name: `Page ${i}`,
      url: `https://example.com/${i}`,
    }))
    expect(customPagesSchema.safeParse({ pages }).success).toBe(true)
    expect(
      customPagesSchema.safeParse({
        pages: [
          ...pages,
          { ...page, name: 'Extra', url: 'https://example.com/x' },
        ],
      }).success
    ).toBe(false)
  })
})

describe('custom page options', () => {
  it('colors round-trip through options while legacy pages retain the theme default', () => {
    const colored = { ...page, highlightColor: 'purple' as const }
    expect(
      parseCustomPagesOption(
        serializeCustomPages([page, { ...colored, name: 'Other' }])
      )
    ).toEqual([page, { ...colored, name: 'Other' }])
    expect(
      normalizeCustomPages([{ ...page, highlightColor: 'invalid' }])
    ).toEqual([])
    expect(customPagesSchema.safeParse({ pages: [colored] }).success).toBe(true)
  })
  it('normalization trims values, defaults flags and removes unsafe or malformed entries', () => {
    expect(
      normalizeCustomPages([
        null,
        {},
        { ...page, adminOnly: 'false' },
        { ...page, url: 'javascript:alert(1)' },
        { ...page, url: 'https://user:pass@example.com' },
        { ...page, url: '/page' },
        { ...page, url: 'https:///page' },
        { ...page, name: 'Bad\n' },
        { name: ' Status ', url: ' https://status.example.com ' },
        page,
      ])
    ).toEqual([{ ...page, highlight: false }])
    expect(normalizeCustomPages({ pages: [page] })).toEqual([])
  })
  it('parsing rejects malformed JSON and serialization preserves order and flags', () => {
    expect(parseCustomPagesOption('bad')).toEqual([])
    expect(parseCustomPagesOption('null')).toEqual([])
    const pages = [page, { ...page, name: '管理员', adminOnly: true }]
    expect(parseCustomPagesOption(serializeCustomPages(pages))).toEqual(pages)
    expect(
      JSON.parse(serializeCustomPages([{ ...page, name: ' Status ' }]))[0].name
    ).toBe('Status')
  })
  it('schema counts Unicode characters, accepts 30 runes and rejects 31', () => {
    expect(
      customPagesSchema.safeParse({
        pages: [{ ...page, name: '😀'.repeat(30) }],
      }).success
    ).toBe(true)
    expect(
      customPagesSchema.safeParse({
        pages: [{ ...page, name: '😀'.repeat(31) }],
      }).success
    ).toBe(false)
  })
  it.each([
    'javascript:alert(1)',
    'data:text/html,bad',
    '/page',
    'https:///page',
    'https://:443',
    'https://',
    'https://user:pass@example.com',
    'https://user@example.com',
  ])('schema rejects unsafe, hostless or credentialed URL %s', (url) => {
    expect(
      customPagesSchema.safeParse({ pages: [{ ...page, url }] }).success
    ).toBe(false)
  })
  it('schema rejects duplicate names, line breaks and long URLs', () => {
    expect(
      customPagesSchema.safeParse({
        pages: [page, { ...page, name: ' status ' }],
      }).success
    ).toBe(false)
    expect(
      customPagesSchema.safeParse({ pages: [{ ...page, name: 'Status\n' }] })
        .success
    ).toBe(false)
    expect(
      customPagesSchema.safeParse({
        pages: [{ ...page, url: page.url + '/'.repeat(500) }],
      }).success
    ).toBe(false)
  })
  it('more than 20 pages are accepted and preserved through options and menu links', () => {
    const pages = Array.from({ length: 21 }, (_, i) => ({
      ...page,
      name: `Page ${i}`,
      url: `https://example.com/${i}`,
    }))
    expect(customPagesSchema.safeParse({ pages }).success).toBe(true)
    expect(parseCustomPagesOption(serializeCustomPages(pages))).toEqual(pages)
    expect(buildCustomPageLinks(pages)).toHaveLength(21)
  })
})
