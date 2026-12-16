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
import { render, screen, within } from '@testing-library/react'
import i18n from 'i18next'
import { act } from 'react'
import { afterEach, beforeAll, expect, it } from 'vitest'

import en from '@/i18n/locales/en.json'
import zhCN from '@/i18n/locales/zh.json'

import { ModelConnections } from '../components/model-connections'
import type { Model } from '../types'

function modelBoundTo(channelType: number): Model {
  return {
    id: 1,
    model_name: 'gpt-4o',
    square_state: 'visible',
    status: 1,
    sync_official: 1,
    created_time: 1,
    updated_time: 1,
    name_rule: 0,
    bound_channels: [{ name: 'Main', type: channelType }],
  }
}

function boundChannelRow() {
  return screen.getByRole('row', { name: /Main/ })
}

beforeAll(() => {
  i18n.addResourceBundle('en', 'translation', en.translation, true, true)
  i18n.addResourceBundle('zhCN', 'translation', zhCN.translation, true, true)
})

afterEach(async () => {
  await i18n.changeLanguage('en')
})

it('names the channel type of a bound channel in the current language', async () => {
  render(<ModelConnections model={modelBoundTo(17)} />)
  expect(within(boundChannelRow()).getByText('Alibaba Bailian')).toBeVisible()
  expect(within(boundChannelRow()).queryByText('17')).not.toBeInTheDocument()

  await act(() => i18n.changeLanguage('zhCN'))

  expect(within(boundChannelRow()).getByText('阿里百炼')).toBeVisible()
})

it('shows Unknown for a channel type the console does not know', () => {
  render(<ModelConnections model={modelBoundTo(999)} />)
  expect(within(boundChannelRow()).getByText('Unknown')).toBeVisible()
})
