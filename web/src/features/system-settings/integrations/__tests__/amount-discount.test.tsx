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
import { act, fireEvent, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { expect, it, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import zhCN from '@/i18n/locales/zh.json'

import { AmountDiscountVisualEditor } from '../amount-discount-visual-editor'

async function renderEditor() {
  const i18n = createInstance()
  await i18n.init({ lng: 'zhCN', fallbackLng: 'en', resources: { en, zhCN } })
  render(
    <I18nextProvider i18n={i18n}>
      <AmountDiscountVisualEditor value='{"50":0.96}' onChange={vi.fn()} />
    </I18nextProvider>
  )
  return i18n
}

it('shows savings in both the table and mobile card when the language changes', async () => {
  const i18n = await renderEditor()
  expect(screen.getAllByText('优惠 4%')).toHaveLength(2)

  await act(async () => {
    await i18n.changeLanguage('en')
  })
  expect(screen.getAllByText('4% off')).toHaveLength(2)
})

it('previews the share paid and savings for the current multiplier only', async () => {
  const user = userEvent.setup()
  await renderEditor()
  await user.click(screen.getByRole('button', { name: '编辑' }))
  const dialog = within(await screen.findByRole('dialog'))
  const rate = dialog.getByRole('spinbutton', { name: '实付比例' })
  expect(rate).toHaveAccessibleDescription('按原价的 96% 支付，优惠 4%。')

  fireEvent.change(rate, { target: { value: '0.4' } })
  expect(rate).toHaveAccessibleDescription('按原价的 40% 支付，优惠 60%。')

  fireEvent.change(rate, { target: { value: '1' } })
  expect(rate).toHaveAccessibleDescription(/无优惠/)
})
