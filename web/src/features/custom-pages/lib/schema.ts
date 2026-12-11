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
import * as z from 'zod'

import {
  CUSTOM_PAGE_ICONS,
  isCustomPageHighlightColor,
  isCustomPageURL,
  MAX_CUSTOM_PAGE_NAME_LENGTH,
  MAX_CUSTOM_PAGE_URL_LENGTH,
  MAX_CUSTOM_PAGES,
} from '@/lib/custom-pages'

export const customPagesSchema = z
  .object({
    pages: z.array(
      z.object({
        name: z
          .string()
          .refine(
            (name) => !/[\r\n\t]/.test(name),
            'Name cannot contain newlines or tabs'
          )
          .trim()
          .min(1, 'Name is required')
          .refine(
            (name) => [...name].length <= MAX_CUSTOM_PAGE_NAME_LENGTH,
            'Name cannot exceed 30 characters'
          ),
        url: z
          .string()
          .trim()
          .min(1, 'URL is required')
          .refine(
            (url) => [...url].length <= MAX_CUSTOM_PAGE_URL_LENGTH,
            'URL cannot exceed 500 characters'
          )
          .refine(isCustomPageURL, 'URL must start with http:// or https://'),
        icon: z
          .string()
          .refine(
            (value) =>
              value === '' || CUSTOM_PAGE_ICONS.includes(value as never),
            'Unsupported page icon'
          )
          .optional(),
        adminOnly: z.boolean(),
        highlight: z.boolean(),
        highlightColor: z
          .string()
          .refine(isCustomPageHighlightColor, 'Unsupported highlight color')
          .optional(),
      })
    ),
  })
  .superRefine((values, ctx) => {
    if (values.pages.length > MAX_CUSTOM_PAGES) {
      ctx.addIssue({
        code: 'custom',
        path: ['pages'],
        message: 'Too many custom pages',
      })
      return
    }
    const names = new Set<string>()
    const urls = new Set<string>()
    values.pages.forEach((page, index) => {
      const name = page.name.toLowerCase()
      if (names.has(name)) {
        ctx.addIssue({
          code: 'custom',
          path: ['pages', index, 'name'],
          message: 'Menu names must be unique',
        })
      }
      names.add(name)
      const url = page.url.trim().toLowerCase()
      if (urls.has(url)) {
        ctx.addIssue({
          code: 'custom',
          path: ['pages', index, 'url'],
          message: 'Page URLs must be unique',
        })
      }
      urls.add(url)
    })
  })

export type CustomPagesFormValues = z.infer<typeof customPagesSchema>
