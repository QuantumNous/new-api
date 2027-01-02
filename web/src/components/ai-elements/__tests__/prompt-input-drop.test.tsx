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
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { PromptInput, PromptInputTextarea } from '../prompt-input'

afterEach(() => vi.unstubAllGlobals())

it.each([false, true])(
  'submits one copy of a file dropped on the form with globalDrop=%s',
  async (globalDrop) => {
    const createObjectURL = vi.fn(() => 'blob:http://localhost/notes.txt')
    vi.stubGlobal(
      'URL',
      class extends URL {
        static createObjectURL = createObjectURL
        static revokeObjectURL = vi.fn()
      }
    )
    vi.stubGlobal('fetch', async () => ({
      ok: true,
      blob: async () => new Blob(['notes'], { type: 'text/plain' }),
    }))
    const onSubmit = vi.fn()
    const user = userEvent.setup()
    render(
      <PromptInput globalDrop={globalDrop} onSubmit={onSubmit}>
        <PromptInputTextarea />
        <button type='submit'>Send</button>
      </PromptInput>
    )
    fireEvent.drop(screen.getByRole('textbox'), {
      dataTransfer: {
        types: ['Files'],
        files: [new File(['notes'], 'notes.txt', { type: 'text/plain' })],
      },
    })
    expect(createObjectURL).toHaveBeenCalledOnce()

    await user.click(screen.getByRole('button', { name: 'Send' }))
    await waitFor(() =>
      expect(onSubmit).toHaveBeenCalledExactlyOnceWith(
        {
          text: '',
          files: [expect.objectContaining({ filename: 'notes.txt' })],
        },
        expect.anything()
      )
    )
  }
)
