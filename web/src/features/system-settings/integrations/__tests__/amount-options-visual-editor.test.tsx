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
import { expect, it, vi } from 'vitest'

import { AmountOptionsVisualEditor } from '../amount-options-visual-editor'

it('keeps fractional recharge presets out of the saved amount list', async () => {
  const user = userEvent.setup()
  const onChange = vi.fn()
  render(<AmountOptionsVisualEditor value='[10, 50]' onChange={onChange} />)
  const input = screen.getByRole('spinbutton', { name: 'Add new amount' })

  await user.type(input, '12.5')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  await user.keyboard('{Enter}')
  expect(onChange).not.toHaveBeenCalled()

  await user.clear(input)
  await user.type(input, '25{Enter}')
  expect(onChange).toHaveBeenCalledExactlyOnceWith('[\n  10,\n  25,\n  50\n]')
})

it('keeps valid presets when the existing list has a null placeholder', async () => {
  const user = userEvent.setup()
  const onChange = vi.fn()
  render(
    <AmountOptionsVisualEditor value='[null, 10, 50]' onChange={onChange} />
  )

  expect(screen.queryByText('$0')).not.toBeInTheDocument()
  expect(screen.getByText('$10')).toBeInTheDocument()
  expect(screen.getByText('$50')).toBeInTheDocument()
  await user.type(
    screen.getByRole('spinbutton', { name: 'Add new amount' }),
    '25{Enter}'
  )
  expect(onChange).toHaveBeenCalledExactlyOnceWith('[\n  10,\n  25,\n  50\n]')
})
