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
import { describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { RemoveKeyDialog } from '../components/remove-key-dialog'
import { vendorKey } from './fixtures'

describe('remove key dialog', () => {
  it('warns that removal cannot be undone and removes only after confirm', async () => {
    const del = vi
      .spyOn(api, 'delete')
      .mockResolvedValue({ data: { success: true } })
    const onRemoved = vi.fn()
    render(
      <RemoveKeyDialog
        vendorKey={vendorKey({ id: 42, name: 'old' })}
        onOpenChange={vi.fn()}
        onRemoved={onRemoved}
      />
    )

    expect(screen.getByText(/cannot be restored/)).toBeInTheDocument()
    expect(del).not.toHaveBeenCalled()

    await userEvent.click(screen.getByRole('button', { name: 'Remove' }))

    expect(del).toHaveBeenCalledWith('/api/channel/42')
    expect(onRemoved).toHaveBeenCalledTimes(1)
  })
})
