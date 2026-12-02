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
// The admin page says 供应商 everywhere; the global "Supplier" (号商, used by
// the vendor pages) keeps its translation.
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'

import zh from '@/i18n/locales/zh.json'

import { setupPage } from './fixtures'

describe('admin pool request log page wording in Chinese', () => {
  beforeEach(async () => {
    window.localStorage.clear()
    i18next.addResourceBundle('zh', 'translation', zh.translation, true, true)
    await i18next.changeLanguage('zh')
  })

  afterEach(async () => {
    await i18next.changeLanguage('en')
  })

  it('uses 供应商 in the title, filter, its options and the column', async () => {
    setupPage('admin')
    await screen.findByText('aws-a1')

    expect(
      screen.getByRole('heading', { name: '供应商使用日志' })
    ).toBeInTheDocument()
    const filter = screen.getByRole('combobox', { name: '供应商' })
    expect(filter).toHaveTextContent('全部供应商')
    expect(
      screen.getByRole('columnheader', { name: '供应商' })
    ).toBeInTheDocument()

    await userEvent.setup().click(filter)
    const listbox = await screen.findByRole('listbox')
    expect(
      within(listbox).getByRole('option', { name: '全部供应商' })
    ).toBeInTheDocument()

    expect(document.body).not.toHaveTextContent('号商')
  })

  it('leaves the global Supplier translation as 号商 for other pages', () => {
    expect(i18next.t('Supplier')).toBe('号商')
    expect(i18next.t('All suppliers')).toBe('全部号商')
    expect(i18next.t('Supplier', { context: 'poolLogs' })).toBe('供应商')
  })
})
