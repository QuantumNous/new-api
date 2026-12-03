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
// The admin side of the stats tab (supplier filter, the stale or unpriced
// warning, 供应商 wording) and the controls the page keeps hidden for now.
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import zh from '@/i18n/locales/zh.json'

import type { UsageScope } from '../types'
import { NOW_MS, setupUsagePage, waitForTable } from './fixtures'

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW_MS)
  window.localStorage.clear()
})

afterEach(() => {
  vi.useRealTimers()
})

describe('admin usage stats', () => {
  it('the supplier filter asks for that supplier and lists only its keys', async () => {
    const user = userEvent.setup()
    const page = setupUsagePage('admin')
    await waitForTable()
    // Every supplier: keys of all of them, rows of all of them.
    expect(page.keyRequests().at(-1)?.params.has('supplier_id')).toBe(false)
    expect(page.keyRequests().at(-1)?.params.get('include_removed')).toBe(
      'true'
    )
    expect(screen.getAllByTestId('usage-data-row')).toHaveLength(3)

    // Pick a key of supplier B first; changing supplier drops it.
    await user.click(screen.getByRole('button', { name: 'Key' }))
    await user.click(
      await screen.findByRole('checkbox', { name: /#9 b-vertex-1/ })
    )
    await user.click(screen.getByRole('button', { name: 'Done' }))
    await waitFor(() => expect(page.lastUsage().get('channel_ids')).toBe('9'))

    await user.click(screen.getByRole('combobox', { name: 'Supplier' }))
    await user.click(await screen.findByRole('option', { name: /supplier-a/ }))

    await waitFor(() => expect(page.lastUsage().get('supplier_id')).toBe('2'))
    expect(page.lastUsage().has('channel_ids')).toBe(false)
    await waitFor(() =>
      expect(page.keyRequests().at(-1)?.params.get('supplier_id')).toBe('2')
    )
    await waitFor(() =>
      expect(screen.getAllByTestId('usage-data-row')).toHaveLength(2)
    )
    await user.click(screen.getByRole('button', { name: 'Key' }))
    const list = await screen.findByRole('group', { name: 'Keys' })
    expect(within(list).queryByText('b-vertex-1')).toBeNull()
    expect(within(list).getByText('cw-azure-east')).toBeInTheDocument()
  })

  it.each([
    [
      { lag_seconds: 60, zero_cost_hours: 3 },
      '3 key-hours used tokens at a $0 amount; a price may be missing',
    ],
    [
      { lag_seconds: 1200, zero_cost_hours: 0 },
      'The figures were last summed 20 minutes ago',
    ],
  ])(
    'health %o shows a yellow warning next to the badges',
    async (health, text) => {
      const page = setupUsagePage('admin')
      page.server.health = health
      await waitForTable()
      const warning = within(
        screen.getByTestId('usage-stats-badges')
      ).getByRole('status')
      expect(warning).toHaveTextContent(text)
      expect(warning).toHaveClass('bg-amber-50', 'rounded-full')
    }
  )

  it('an answer before the first summing run (lag null) shows no lag warning', async () => {
    const page = setupUsagePage('admin')
    page.server.updatedAt = null
    page.server.health = { lag_seconds: null, zero_cost_hours: 0 }
    await waitForTable()
    expect(screen.queryByTestId('usage-health-warning')).toBeNull()
    expect(
      within(screen.getByTestId('usage-stats-badges')).getByText('-')
    ).toBeInTheDocument()
  })

  it('a healthy answer (lag at most 15 minutes, every hour priced) shows no warning', async () => {
    const page = setupUsagePage('admin')
    page.server.health = { lag_seconds: 900, zero_cost_hours: 0 }
    await waitForTable()
    expect(screen.queryByTestId('usage-health-warning')).toBeNull()
  })
})

describe('vendor usage stats', () => {
  it('has no supplier filter and no health warning', async () => {
    const page = setupUsagePage('vendor')
    page.server.answer = () => ({
      health: { lag_seconds: 5000, zero_cost_hours: 9 },
    })
    await waitForTable()
    expect(screen.queryByRole('combobox', { name: 'Supplier' })).toBeNull()
    expect(screen.queryByTestId('usage-health-warning')).toBeNull()
    expect(page.keyRequests().at(-1)?.path).toBe('/api/channel/')
  })
})

describe.each<UsageScope>(['vendor', 'admin'])(
  '%s usage stats in Chinese',
  (scope) => {
    beforeEach(async () => {
      i18next.addResourceBundle('zh', 'translation', zh.translation, true, true)
      await i18next.changeLanguage('zh')
    })

    afterEach(async () => {
      await i18next.changeLanguage('en')
    })

    it('shows the prototype controls only, none of the reserved ones and no Search button', async () => {
      setupUsagePage(scope)
      await waitForTable()
      const filters = within(screen.getByTestId('usage-stats-filters'))

      for (const name of [
        '今天',
        '昨天',
        '最近 7 天',
        '本月',
        '上月',
        '自定义',
      ]) {
        expect(filters.getByRole('button', { name })).toBeInTheDocument()
      }
      expect(filters.getByRole('button', { name: '按天' })).toBeInTheDocument()
      expect(
        filters.getByRole('button', { name: '按小时' })
      ).toBeInTheDocument()
      expect(filters.getByText('北京时间 UTC+8')).toBeInTheDocument()
      expect(filters.getByRole('button', { name: '重置' })).toBeInTheDocument()
      expect(
        filters.getByRole('button', { name: '导出 CSV' })
      ).toBeInTheDocument()

      // Reserved in the API, hidden on the page.
      for (const text of [
        '汇总到',
        '配额组',
        '整体',
        '再按模型拆分',
        '包含无消耗的 Key',
        '更多筛选',
        '全部配额组',
        '全部模型',
        '全部云类型',
        '全部区域',
      ]) {
        expect(filters.queryByText(text)).toBeNull()
      }
      expect(filters.queryByRole('button', { name: '查询' })).toBeNull()
      expect(filters.queryByRole('button', { name: '搜索' })).toBeNull()
      // The only dropdown is the admin supplier filter.
      expect(screen.queryAllByRole('combobox')).toHaveLength(
        scope === 'admin' ? 1 : 0
      )
      expect(screen.getByRole('tab', { name: '消耗统计' })).toHaveAttribute(
        'aria-selected',
        'true'
      )
      expect(screen.getByRole('tab', { name: '明细' })).toBeInTheDocument()
    })

    it('the definitions fold open with list price, Beijing time and the update cycle', async () => {
      const user = userEvent.setup()
      setupUsagePage(scope)
      await waitForTable()
      expect(screen.queryByTestId('usage-caliber')).toBeNull()
      const toggle = screen.getByRole('button', { name: /口径/ })
      expect(toggle).toHaveAttribute('aria-expanded', 'false')

      await user.click(toggle)

      const notes = screen.getByTestId('usage-caliber')
      expect(notes).toHaveTextContent('官方标价（优惠前）')
      expect(notes).toHaveTextContent('北京时间（UTC+8）')
      expect(notes).toHaveTextContent('数据每 5 分钟更新')
      expect(toggle).toHaveAttribute('aria-expanded', 'true')
    })
  }
)

describe('admin usage stats wording in Chinese', () => {
  beforeEach(async () => {
    i18next.addResourceBundle('zh', 'translation', zh.translation, true, true)
    await i18next.changeLanguage('zh')
  })

  afterEach(async () => {
    await i18next.changeLanguage('en')
  })

  it('says 供应商, never 号商', async () => {
    const user = userEvent.setup()
    const page = setupUsagePage('admin')
    page.server.health = { lag_seconds: 1200, zero_cost_hours: 2 }
    await waitForTable()

    expect(
      screen.getByRole('heading', { name: '供应商使用日志' })
    ).toBeInTheDocument()
    const filter = screen.getByRole('combobox', { name: '供应商' })
    expect(filter).toHaveTextContent('全部供应商')
    await user.click(filter)
    expect(
      await screen.findByRole('option', { name: '全部供应商' })
    ).toBeInTheDocument()
    await user.keyboard('{Escape}')
    await user.click(screen.getByRole('button', { name: /口径/ }))

    expect(document.body).not.toHaveTextContent('号商')
  })
})
