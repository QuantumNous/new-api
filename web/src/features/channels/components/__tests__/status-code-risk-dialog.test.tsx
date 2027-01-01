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

import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'

import { StatusCodeRiskDialog } from '../dialogs/status-code-risk-dialog'

afterEach(cleanup)

test('requires all four checks and the correct phrase for each high-risk retry confirmation', async () => {
  const user = userEvent.setup()
  const props = {
    onOpenChange: vi.fn(),
    detailItems: ['401 → 429'],
    onConfirm: vi.fn(),
  }
  const { rerender } = render(<StatusCodeRiskDialog open {...props} />)
  expect(screen.getByText('401 → 429')).toBeVisible()
  const confirm = screen.getByRole('button', {
    name: 'I confirm enabling high-risk retry',
  })
  const field = screen.getByRole('textbox', { name: 'Action confirmation' })
  const checks = screen.getAllByRole('checkbox')
  expect(checks).toHaveLength(4)
  for (const check of checks) await user.click(check)
  await user.type(field, 'incorrect')
  expect(confirm).toBeDisabled()
  await user.clear(field)
  await user.type(field, 'High-risk status code retry confirmation text')
  expect(confirm).toBeEnabled()
  await user.click(checks[0])
  expect(confirm).toBeDisabled()
  await user.click(checks[0])
  await user.click(confirm)
  expect(props.onConfirm).toHaveBeenCalledTimes(1)
  rerender(<StatusCodeRiskDialog open={false} {...props} />)
  rerender(<StatusCodeRiskDialog open {...props} />)
  expect(screen.getByRole('textbox')).toHaveValue('')
  expect(
    screen.getByRole('button', { name: 'I confirm enabling high-risk retry' })
  ).toBeDisabled()
  await user.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(props.onOpenChange).toHaveBeenCalledWith(false, expect.anything())
  expect(props.onConfirm).toHaveBeenCalledTimes(1)
})
