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
import { afterEach, expect, it, vi } from 'vitest'

import { DatabaseStep } from '../database-step'

afterEach(() => {
  vi.unstubAllGlobals()
})

it('shows SQLite persistence advice without exposing a client-side data directory', () => {
  const dataDir = '/client/private-data'
  vi.stubGlobal('electron', { isElectron: true, dataDir })

  render(
    <DatabaseStep
      status={{ status: false, root_init: false, database_type: 'sqlite' }}
    />
  )

  const alert = screen.getByRole('alert')
  expect(alert).toHaveTextContent('Persist your data file')
  expect(alert).toHaveTextContent('persistent storage')
  expect(alert).not.toHaveTextContent(dataDir)
})
