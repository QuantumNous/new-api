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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'

import { DEFAULT_DASHBOARD_CHART_PREFERENCES } from '@/features/dashboard/constants'

import { ModelsFilter } from '../models-filter-dialog'

test('reversed dates disable applying the time range until a valid preset is chosen', async ({
  onTestFinished,
}) => {
  // jsdom has no Web Animations API for the scroll area in this dialog.
  const original = Object.getOwnPropertyDescriptor(
    HTMLElement.prototype,
    'getAnimations'
  )
  Object.defineProperty(HTMLElement.prototype, 'getAnimations', {
    configurable: true,
    value: () => [],
  })
  onTestFinished(() => {
    if (original) {
      Object.defineProperty(HTMLElement.prototype, 'getAnimations', original)
    } else Reflect.deleteProperty(HTMLElement.prototype, 'getAnimations')
  })
  const user = userEvent.setup()
  const apply = vi.fn()
  render(
    <ModelsFilter
      preferences={DEFAULT_DASHBOARD_CHART_PREFERENCES}
      currentFilters={{
        start_timestamp: new Date('2026-02-02'),
        end_timestamp: new Date('2026-02-01'),
      }}
      onReset={vi.fn()}
      onFilterChange={apply}
    />
  )
  await user.click(screen.getByRole('button', { name: 'Filter' }))
  const submit = await screen.findByRole('button', { name: 'Apply Filters' })
  expect(submit).toBeDisabled()
  expect(screen.getByRole('alert')).toHaveTextContent(
    'End time must be after start time'
  )
  const range = screen.getByRole('button', { name: '7 Days' })
  await user.click(range)
  expect(range).toHaveAttribute('aria-pressed', 'true')
  expect(submit).toBeEnabled()
  await user.click(submit)
  expect(apply).toHaveBeenCalledWith(
    expect.objectContaining({ time_granularity: 'day' })
  )
})
