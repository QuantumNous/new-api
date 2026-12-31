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
import { act, fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { Turnstile } from '@/components/turnstile'

afterEach(() => {
  document.querySelector('#cf-turnstile')?.remove()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

function pendingScript() {
  const script = document.querySelector<HTMLScriptElement>('#cf-turnstile')
  if (!script) throw new Error('Expected a pending Turnstile script')
  return script
}

it('retries a failed script with the keyboard without submitting the form', async () => {
  const user = userEvent.setup()
  const verify = vi.fn()
  const submit = vi.fn()
  render(
    <form onSubmit={submit}>
      <Turnstile siteKey='test-site' onVerify={verify} />
    </form>
  )
  const first = pendingScript()
  fireEvent.error(first)
  expect(screen.getByRole('alert')).toHaveTextContent('Verification failed')
  expect(first).not.toBeInTheDocument()

  await user.tab()
  expect(screen.getByRole('button', { name: 'Retry' })).toHaveFocus()
  await user.keyboard('{Enter}')
  expect(submit).not.toHaveBeenCalled()
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  const next = pendingScript()
  expect(next).not.toBe(first)
  expect(verify).not.toHaveBeenCalled()

  vi.stubGlobal('turnstile', {
    render: (
      _element: HTMLElement,
      options: { callback: (value: string) => void }
    ) => {
      options.callback('fresh')
      return 'widget'
    },
    remove: vi.fn(),
  })
  fireEvent.load(first)
  expect(verify).not.toHaveBeenCalled()
  fireEvent.load(next)
  expect(verify).toHaveBeenCalledExactlyOnceWith('fresh')
})

it('offers a retry if the script loads without the Turnstile API', () => {
  render(<Turnstile siteKey='test-site' onVerify={vi.fn()} />)
  const script = pendingScript()
  fireEvent.load(script)
  expect(script).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled()
})

it('removes a stalled script at the deadline and waits for an explicit retry', () => {
  vi.useFakeTimers()
  render(<Turnstile siteKey='test-site' onVerify={vi.fn()} />)
  act(() => {
    vi.advanceTimersByTime(15_000)
  })
  expect(document.querySelector('#cf-turnstile')).toBeNull()
  expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled()
})

it('recovers from a render exception without accepting the failed widget callback', () => {
  const verify = vi.fn()
  const renderWidget = vi
    .fn<
      (
        _element: HTMLElement,
        options: { callback: (value: string) => void }
      ) => string
    >()
    .mockImplementationOnce(() => {
      throw new Error('render failed')
    })
    .mockReturnValue('widget')
  vi.stubGlobal('turnstile', { render: renderWidget, remove: vi.fn() })
  render(<Turnstile siteKey='test-site' onVerify={verify} />)
  fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
  renderWidget.mock.calls[0][1].callback('stale')
  expect(verify).not.toHaveBeenCalled()
  renderWidget.mock.calls[1][1].callback('fresh')
  expect(verify).toHaveBeenCalledExactlyOnceWith('fresh')
})

it('leaves a shared script available when another widget unmounts', () => {
  vi.useFakeTimers()
  const first = render(<Turnstile siteKey='first' onVerify={vi.fn()} />)
  const script = pendingScript()
  const renderWidget = vi.fn().mockReturnValue('widget')
  render(<Turnstile siteKey='second' onVerify={vi.fn()} />)
  first.unmount()
  vi.stubGlobal('turnstile', { render: renderWidget, remove: vi.fn() })
  fireEvent.load(script)
  act(() => {
    vi.advanceTimersByTime(15_000)
  })
  expect(renderWidget).toHaveBeenCalledOnce()
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
})

it('keeps the original deadline when the parent replaces its callbacks', () => {
  vi.useFakeTimers()
  const view = render(
    <Turnstile siteKey='test-site' onVerify={vi.fn()} onExpire={vi.fn()} />
  )
  act(() => {
    vi.advanceTimersByTime(14_000)
  })
  view.rerender(
    <Turnstile siteKey='test-site' onVerify={vi.fn()} onExpire={vi.fn()} />
  )
  act(() => {
    vi.advanceTimersByTime(1_000)
  })
  expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled()
})

it('uses current callbacks until an explicit key change retires the widget', () => {
  const verify = vi.fn()
  const expire = vi.fn()
  const renderWidget = vi
    .fn<
      (
        _element: HTMLElement,
        options: {
          callback: (value: string) => void
          'expired-callback': () => void
        }
      ) => string
    >()
    .mockReturnValue('widget')
  vi.stubGlobal('turnstile', { render: renderWidget, remove: vi.fn() })
  const view = render(
    <Turnstile key={1} siteKey='test-site' onVerify={vi.fn()} />
  )
  const first = renderWidget.mock.calls[0][1]
  view.rerender(
    <Turnstile
      key={1}
      siteKey='test-site'
      onVerify={verify}
      onExpire={expire}
    />
  )
  first.callback('current')
  first['expired-callback']()
  expect(verify).toHaveBeenCalledExactlyOnceWith('current')
  expect(expire).toHaveBeenCalledOnce()

  view.rerender(
    <Turnstile
      key={2}
      siteKey='test-site'
      onVerify={verify}
      onExpire={expire}
    />
  )
  first.callback('stale')
  first['expired-callback']()
  expect(verify).toHaveBeenCalledOnce()
  expect(expire).toHaveBeenCalledOnce()
  renderWidget.mock.calls[1][1].callback('fresh')
  expect(verify).toHaveBeenLastCalledWith('fresh')
})

it.each(['timeout', 'error'])(
  'releases staggered waiters on shared script %s',
  (cause) => {
    vi.useFakeTimers()
    render(<Turnstile siteKey='first' onVerify={vi.fn()} />)
    const script = pendingScript()
    act(() => {
      vi.advanceTimersByTime(10_000)
    })
    render(<Turnstile siteKey='second' onVerify={vi.fn()} />)
    if (cause === 'error') {
      fireEvent.error(script)
    } else {
      act(() => {
        vi.advanceTimersByTime(5_000)
      })
    }
    const retries = screen.getAllByRole('button', { name: 'Retry' })
    expect(retries).toHaveLength(2)
    fireEvent.click(retries[0])
    const next = pendingScript()
    expect(next).not.toBe(script)
    const renderWidget = vi.fn().mockReturnValue('widget')
    vi.stubGlobal('turnstile', { render: renderWidget, remove: vi.fn() })
    fireEvent.load(next)
    fireEvent.click(retries[1])
    expect(renderWidget).toHaveBeenCalledTimes(2)
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  }
)
