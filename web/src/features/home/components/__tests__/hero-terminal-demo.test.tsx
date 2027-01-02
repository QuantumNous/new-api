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
import { fireEvent, render, screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'

import { HeroTerminalDemo } from '../hero-terminal-demo'

it('switches examples without submitting an enclosing form', async () => {
  const onSubmit = vi.fn((event: React.FormEvent) => event.preventDefault())
  render(
    <form onSubmit={onSubmit}>
      <HeroTerminalDemo />
    </form>
  )

  fireEvent.click(screen.getByRole('button', { name: 'Claude' }))

  expect(onSubmit).not.toHaveBeenCalled()
  expect(await screen.findByText('/v1/messages')).toBeVisible()
  expect(
    screen.getByText('Claude message routed.', { exact: false })
  ).toBeVisible()
})
