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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { PerformanceSection } from '../performance-section'

test('clearing inactive files refreshes stats without saving pending cache settings', async () => {
  const user = userEvent.setup()
  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValue({ data: { success: true, data: {} } })
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true } })
  const put = vi.spyOn(api, 'put')
  render(
    <QueryClientProvider client={new QueryClient()}>
      <PerformanceSection
        defaultValues={{
          'performance_setting.disk_cache_enabled': false,
          'performance_setting.disk_cache_threshold_mb': 10,
          'performance_setting.disk_cache_max_size_mb': 100,
          'performance_setting.disk_cache_path': '',
          'performance_setting.monitor_enabled': false,
          'performance_setting.monitor_cpu_threshold': 80,
          'performance_setting.monitor_memory_threshold': 80,
          'performance_setting.monitor_disk_threshold': 80,
        }}
      />
    </QueryClientProvider>
  )
  const size = screen.getByRole('spinbutton', {
    name: 'Max Disk Cache Size (MB)',
  })
  expect(size).toBeDisabled()
  await user.click(screen.getByRole('switch', { name: 'Enable Disk Cache' }))
  expect(size).toBeEnabled()
  await user.click(
    screen.getByRole('button', { name: 'Clean up inactive cache' })
  )
  expect(post).not.toHaveBeenCalled()
  get.mockClear()
  await user.click(
    within(await screen.findByRole('alertdialog')).getByRole('button', {
      name: 'Confirm',
    })
  )
  expect(post).toHaveBeenCalledExactlyOnceWith(
    '/api/performance/disk_cache/clear'
  )
  await waitFor(() =>
    expect(get).toHaveBeenCalledWith('/api/performance/stats')
  )
  expect(put).not.toHaveBeenCalled()
  expect(size).toBeEnabled()
})
