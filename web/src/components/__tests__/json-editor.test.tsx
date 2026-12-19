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
import { afterEach, describe, expect, it, vi } from 'vitest'

import { JsonEditor } from '../json-editor'

afterEach(() => {
  cleanup()
})

describe('JsonEditor Fill Template', () => {
  it('merges template keys into existing JSON and preserves other entries', async () => {
    const onChange = vi.fn()
    const initial = JSON.stringify(
      {
        custom: { path: '/v1/custom', method: 'POST' },
        openai: { path: '/v1/old', method: 'GET' },
      },
      null,
      2
    )
    const template = {
      openai: { path: '/v1/chat/completions', method: 'POST' },
      anthropic: { path: '/v1/messages', method: 'POST' },
    }
    render(
      <JsonEditor
        value={initial}
        onChange={onChange}
        template={template}
        valueType='any'
      />
    )
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Fill Template' }))

    expect(onChange).toHaveBeenCalledTimes(1)
    expect(JSON.parse(onChange.mock.calls[0][0])).toEqual({
      custom: { path: '/v1/custom', method: 'POST' },
      openai: { path: '/v1/chat/completions', method: 'POST' },
      anthropic: { path: '/v1/messages', method: 'POST' },
    })
  })

  it('falls back to template when existing JSON is invalid', async () => {
    const onChange = vi.fn()
    const template = {
      openai: { path: '/v1/chat/completions', method: 'POST' },
    }
    render(
      <JsonEditor
        value='{invalid'
        onChange={onChange}
        template={template}
        valueType='any'
      />
    )
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Fill Template' }))

    expect(onChange).toHaveBeenCalledTimes(1)
    expect(JSON.parse(onChange.mock.calls[0][0])).toEqual(template)
  })
})
