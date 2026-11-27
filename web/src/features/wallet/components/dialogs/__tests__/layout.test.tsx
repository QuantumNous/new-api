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
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { BillingHistoryDialog } from '../billing-history-dialog'

const i18n = createInstance()

beforeEach(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'zh',
    fallbackLng: false,
    nsSeparator: false,
    resources: { en, zh },
    interpolation: { escapeValue: false },
  })
  // Wallet quota maps 1:1 to display units so balance fixtures stay
  // human-scale.
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG, quotaPerUnit: 1 },
  })
})

afterEach(() => {
  useAuthStore.setState(useAuthStore.getInitialState(), true)
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
})

function renderDialog(records: unknown[]) {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: { total: records.length, items: records },
    },
  })
  render(
    <I18nextProvider i18n={i18n}>
      <BillingHistoryDialog open onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
}

function makeRecord(overrides: Record<string, unknown> = {}) {
  return {
    id: 0,
    user_id: 7,
    status: 'success',
    amount: 10,
    money: 10,
    credited_quota: 25,
    quota_before: 200,
    trade_no: 'order-0',
    payment_method: 'wechatpay',
    create_time: 1,
    ...overrides,
  }
}

it('renders the seven requested columns as table headers in order', async () => {
  renderDialog([makeRecord()])
  await screen.findByText('order-0')

  expect(screen.getByRole('table')).toBeInTheDocument()
  const headers = screen
    .getAllByRole('columnheader')
    .map((header) => header.textContent)
  expect(headers).toEqual([
    '时间',
    '付款方式',
    '订单号',
    '支付金额',
    '充值数量',
    '余额变化',
    '结果',
  ])
})

it('renders one row per record with the cells in column order', async () => {
  renderDialog([makeRecord(), makeRecord({ id: 1, trade_no: 'order-1' })])
  await screen.findByText('order-0')

  expect(screen.getAllByRole('row')).toHaveLength(3)

  const firstRow = screen.getAllByRole('row')[1]
  const cells = within(firstRow)
    .getAllByRole('cell')
    .map((cell) => cell.textContent)

  expect(cells[0]).not.toBe('')
  expect(cells[1]).toBe('微信')
  expect(cells[2]).toContain('order-0')
  expect(cells[3]).toBe('¥10')
  // The quantity column renders the quota stored by the backend at order
  // creation, never an estimate from the paid money.
  expect(cells[4]).toBe('25')
  // The balance column shows the wallet quota before and after the top-up.
  expect(cells[5]).toBe('200→225')
  expect(cells[6]).toContain('成功')
})

it('keeps the copy button for the order number inside the order column', async () => {
  renderDialog([makeRecord()])
  await screen.findByText('order-0')

  const firstRow = screen.getAllByRole('row')[1]
  const orderCell = within(firstRow).getAllByRole('cell')[2]
  expect(
    within(orderCell).getByRole('button', { name: '复制到剪贴板' })
  ).toBeInTheDocument()
})

it('gives the table its own vertical scroll area and a horizontal scroll container', async () => {
  renderDialog([makeRecord()])
  await screen.findByText('order-0')

  const table = screen.getByRole('table')
  const scrollArea = table.closest('[data-slot=billing-history-scroll-area]')
  expect(scrollArea).not.toBeNull()
  expect(scrollArea?.className).toContain('overflow-y-auto')

  const horizontalContainer = table.closest('[data-slot=table-container]')
  expect(horizontalContainer).not.toBeNull()
})

it('shows the Complete Order action on pending rows for admins only', async () => {
  useAuthStore.setState((state) => ({
    auth: {
      ...state.auth,
      user: { id: 7, username: 'alice', role: ROLE.ADMIN },
    },
  }))
  renderDialog([
    makeRecord(),
    makeRecord({ id: 1, trade_no: 'order-pending', status: 'pending' }),
  ])
  await screen.findByText('order-pending')

  expect(screen.getByRole('button', { name: '补单' })).toBeInTheDocument()
})

it('does not render the Complete Order action for non-admin users', async () => {
  renderDialog([makeRecord({ trade_no: 'order-pending', status: 'pending' })])
  await screen.findByText('order-pending')

  expect(screen.queryByRole('button', { name: '补单' })).not.toBeInTheDocument()
})

it('shows the user id badge of each record in the order column for admins', async () => {
  useAuthStore.setState((state) => ({
    auth: {
      ...state.auth,
      user: { id: 7, username: 'alice', role: ROLE.ADMIN },
    },
  }))
  renderDialog([makeRecord()])
  await screen.findByText('order-0')

  const firstRow = screen.getAllByRole('row')[1]
  const orderCell = within(firstRow).getAllByRole('cell')[2]
  expect(within(orderCell).getByText('用户 ID: 7')).toBeInTheDocument()
})

it('opens the confirmation dialog when completing a pending order', async () => {
  useAuthStore.setState((state) => ({
    auth: {
      ...state.auth,
      user: { id: 7, username: 'alice', role: ROLE.ADMIN },
    },
  }))
  renderDialog([makeRecord({ trade_no: 'order-pending', status: 'pending' })])
  await screen.findByText('order-pending')

  await screen.getByRole('button', { name: '补单' }).click()

  const dialog = await screen.findByRole('alertdialog')
  expect(dialog).toBeInTheDocument()
  expect(
    within(dialog).getByRole('heading', { name: '补单' })
  ).toBeInTheDocument()
  expect(
    within(dialog).getByRole('button', { name: '确认' })
  ).toBeInTheDocument()
})
