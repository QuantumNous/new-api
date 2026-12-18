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
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { DesktopConnectPage } from '..'
import { issueDesktopConnectCode } from '../api'

vi.mock('../api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api')>()
  return {
    ...actual,
    issueDesktopConnectCode: vi.fn(),
  }
})

const issueMock = vi.mocked(issueDesktopConnectCode)

const HANDED_OFF_TEXT =
  'Sent to YesChoy desktop. Switch to the app to continue, or click again if it did not open.'
const MISSING_APP_HINT =
  'If your browser asks for confirmation, click Open. If nothing popped up or you have not installed the app yet, use the download link below or try again.'

describe('DesktopConnectPage deep-link handoff', () => {
  const originalLocation = window.location
  const originalHiddenDescriptor = Object.getOwnPropertyDescriptor(
    Document.prototype,
    'hidden'
  )
  let assignMock: ReturnType<typeof vi.fn>
  let locationHref: string

  beforeEach(() => {
    vi.useFakeTimers()
    issueMock.mockReset()
    assignMock = vi.fn()
    locationHref = 'https://yeschoy.com/desktop/connect'

    Object.defineProperty(window, 'location', {
      configurable: true,
      value: {
        protocol: 'https:',
        origin: 'https://yeschoy.com',
        search: '',
        get href() {
          return locationHref
        },
        set href(value: string) {
          locationHref = value
        },
        assign: assignMock,
      },
    })
  })

  afterEach(() => {
    vi.useRealTimers()
    Object.defineProperty(window, 'location', {
      configurable: true,
      value: originalLocation,
    })
    if (originalHiddenDescriptor) {
      Object.defineProperty(
        Document.prototype,
        'hidden',
        originalHiddenDescriptor
      )
    }
  })

  it('does not redirect to download page after 2s when Windows confirmation dialog keeps focus, and still handles a delayed blur', async () => {
    issueMock.mockResolvedValue({
      code: 'code-win-1',
      origin: 'https://yeschoy.com',
    })

    render(<DesktopConnectPage initialSignedIn />)

    await act(async () => {
      fireEvent.click(
        screen.getByRole('button', { name: 'Open YesChoy desktop' })
      )
      await Promise.resolve()
    })

    expect(locationHref).toBe(
      'yeschoy://connect?origin=https%3A%2F%2Fyeschoy.com&code=code-win-1'
    )

    act(() => {
      vi.advanceTimersByTime(2500)
    })

    expect(assignMock).not.toHaveBeenCalled()
    expect(screen.getByRole('status')).toHaveTextContent(MISSING_APP_HINT)
    expect(
      screen.getByRole('button', { name: 'Open YesChoy desktop' })
    ).toBeEnabled()

    // User clicks "Open" in browser confirmation prompt after 2.5s
    act(() => {
      window.dispatchEvent(new Event('blur'))
    })

    expect(assignMock).not.toHaveBeenCalled()
    expect(screen.getByRole('status')).toHaveTextContent(HANDED_OFF_TEXT)
    expect(
      screen.getByRole('button', { name: 'Open YesChoy desktop' })
    ).toBeEnabled()
  })

  it('exits opening state and re-enables button on window blur', async () => {
    issueMock.mockResolvedValue({
      code: 'code-mac-1',
      origin: 'https://yeschoy.com',
    })

    render(<DesktopConnectPage initialSignedIn />)

    await act(async () => {
      fireEvent.click(
        screen.getByRole('button', { name: 'Open YesChoy desktop' })
      )
      await Promise.resolve()
    })

    expect(
      screen.getByRole('button', { name: 'Opening the desktop app…' })
    ).toBeDisabled()

    act(() => {
      window.dispatchEvent(new Event('blur'))
    })

    expect(screen.getByRole('status')).toHaveTextContent(HANDED_OFF_TEXT)
    expect(
      screen.getByRole('button', { name: 'Open YesChoy desktop' })
    ).toBeEnabled()

    act(() => {
      vi.advanceTimersByTime(5000)
    })

    expect(assignMock).not.toHaveBeenCalled()
    expect(screen.getByRole('status')).toHaveTextContent(HANDED_OFF_TEXT)
  })

  it('exits opening state when the tab becomes hidden', async () => {
    issueMock.mockResolvedValue({
      code: 'code-vis-1',
      origin: 'https://yeschoy.com',
    })

    render(<DesktopConnectPage initialSignedIn />)

    await act(async () => {
      fireEvent.click(
        screen.getByRole('button', { name: 'Open YesChoy desktop' })
      )
      await Promise.resolve()
    })

    Object.defineProperty(Document.prototype, 'hidden', {
      configurable: true,
      get: () => true,
    })

    act(() => {
      document.dispatchEvent(new Event('visibilitychange'))
    })

    expect(screen.getByRole('status')).toHaveTextContent(HANDED_OFF_TEXT)
    expect(
      screen.getByRole('button', { name: 'Open YesChoy desktop' })
    ).toBeEnabled()
    expect(assignMock).not.toHaveBeenCalled()
  })

  it('allows retrying after timeout without stale timers overriding the new attempt', async () => {
    issueMock
      .mockResolvedValueOnce({
        code: 'code-retry-1',
        origin: 'https://yeschoy.com',
      })
      .mockResolvedValueOnce({
        code: 'code-retry-2',
        origin: 'https://yeschoy.com',
      })

    render(<DesktopConnectPage initialSignedIn />)

    await act(async () => {
      fireEvent.click(
        screen.getByRole('button', { name: 'Open YesChoy desktop' })
      )
      await Promise.resolve()
    })

    act(() => {
      vi.advanceTimersByTime(2100)
    })

    expect(screen.getByRole('status')).toHaveTextContent(MISSING_APP_HINT)

    await act(async () => {
      fireEvent.click(
        screen.getByRole('button', { name: 'Open YesChoy desktop' })
      )
      await Promise.resolve()
    })

    expect(locationHref).toBe(
      'yeschoy://connect?origin=https%3A%2F%2Fyeschoy.com&code=code-retry-2'
    )
    expect(screen.getByRole('status')).toHaveTextContent(
      'Opening the desktop app…'
    )

    act(() => {
      window.dispatchEvent(new Event('blur'))
    })

    expect(screen.getByRole('status')).toHaveTextContent(HANDED_OFF_TEXT)
    expect(assignMock).not.toHaveBeenCalled()
  })

  it('cleans up pending timer and listeners on unmount', async () => {
    issueMock.mockResolvedValue({
      code: 'code-unmount-1',
      origin: 'https://yeschoy.com',
    })

    const { unmount } = render(<DesktopConnectPage initialSignedIn />)

    await act(async () => {
      fireEvent.click(
        screen.getByRole('button', { name: 'Open YesChoy desktop' })
      )
      await Promise.resolve()
    })

    unmount()

    act(() => {
      vi.advanceTimersByTime(5000)
      window.dispatchEvent(new Event('blur'))
    })

    expect(assignMock).not.toHaveBeenCalled()
  })
})
