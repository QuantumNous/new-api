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
import { act, render, waitFor } from '@testing-library/react'
import { expect, test, vi } from 'vitest'

import { Turnstile } from '../turnstile'

test('keeps the Cap widget mounted across callback re-renders and calls the latest handlers', async () => {
  const firstVerify = vi.fn()
  const secondVerify = vi.fn()
  const firstExpire = vi.fn()
  const secondExpire = vi.fn()

  const { rerender } = render(
    <Turnstile
      cap
      siteKey='https://cap.example.com/site/'
      onVerify={firstVerify}
      onExpire={firstExpire}
    />
  )

  const widget = await waitFor(() => {
    const element = document.querySelector('cap-widget')
    expect(element).toHaveAttribute(
      'data-cap-api-endpoint',
      'https://cap.example.com/site/'
    )
    if (!element) throw new Error('Missing Cap widget')
    return element
  })

  rerender(
    <Turnstile
      cap
      siteKey='https://cap.example.com/site/'
      onVerify={secondVerify}
      onExpire={secondExpire}
    />
  )

  expect(document.querySelector('cap-widget')).toBe(widget)

  act(() => {
    EventTarget.prototype.dispatchEvent.call(
      widget,
      new CustomEvent('solve', { detail: { token: 'cap-token' } })
    )
    EventTarget.prototype.dispatchEvent.call(widget, new Event('reset'))
  })

  expect(firstVerify).not.toHaveBeenCalled()
  expect(secondVerify).toHaveBeenCalledExactlyOnceWith('cap-token')
  expect(firstExpire).not.toHaveBeenCalled()
  expect(secondExpire).toHaveBeenCalledTimes(1)
})
