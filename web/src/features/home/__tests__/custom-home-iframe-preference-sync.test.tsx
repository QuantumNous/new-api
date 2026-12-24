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
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { Home } from '../index'

const mockPreferences = vi.hoisted(() => ({
  language: 'zh-CN',
  theme: 'dark',
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    i18n: { language: mockPreferences.language },
    t: (key: string) => key,
  }),
}))

vi.mock('@/context/theme-provider', () => ({
  useTheme: () => ({ resolvedTheme: mockPreferences.theme }),
}))

vi.mock('@/components/layout', () => ({
  PublicLayout: (props: { children: ReactNode }) => <div>{props.children}</div>,
}))

vi.mock('@/components/layout/components/footer', () => ({
  Footer: () => null,
}))

vi.mock('@/components/rich-content', () => ({
  RichContent: () => null,
}))

vi.mock('../components', () => ({
  CTA: () => null,
  Features: () => null,
  Hero: () => null,
  HowItWorks: () => null,
  Stats: () => null,
}))

vi.mock('../hooks', () => ({
  useHomePageContent: () => ({
    content: 'https://example.com/custom-home',
    isLoaded: true,
    isUrl: true,
  }),
}))

function dispatchReady(iframe: HTMLIFrameElement, data: unknown) {
  const event = new MessageEvent('message', { data })
  Object.defineProperty(event, 'source', { value: iframe.contentWindow })
  window.dispatchEvent(event)
}

function getIframeWindow() {
  const iframe = screen.getByTitle('Custom Home Page') as HTMLIFrameElement
  const contentWindow = iframe.contentWindow
  if (!contentWindow) {
    throw new Error('Expected the custom home iframe contentWindow')
  }
  return { iframe, contentWindow }
}

describe('custom home iframe preference sync', () => {
  beforeEach(() => {
    mockPreferences.language = 'zh-CN'
    mockPreferences.theme = 'dark'
  })

  test('replies with the current language and theme when the iframe reports ready', () => {
    render(<Home />)
    const { iframe, contentWindow } = getIframeWindow()
    const postMessage = vi
      .spyOn(contentWindow, 'postMessage')
      .mockImplementation(() => {})
    postMessage.mockClear()

    dispatchReady(iframe, 'newapi:custom-home:ready')

    expect(postMessage).toHaveBeenCalledWith({ themeMode: 'dark' }, '*')
    expect(postMessage).toHaveBeenCalledWith({ lang: 'zh-CN' }, '*')
  })

  test('ignores ready messages from another window or with another payload', () => {
    render(<Home />)
    const { iframe, contentWindow } = getIframeWindow()
    const postMessage = vi
      .spyOn(contentWindow, 'postMessage')
      .mockImplementation(() => {})
    postMessage.mockClear()

    const event = new MessageEvent('message', {
      data: 'newapi:custom-home:ready',
    })
    Object.defineProperty(event, 'source', { value: window })
    window.dispatchEvent(event)
    dispatchReady(iframe, { type: 'newapi:custom-home:ready' })

    expect(postMessage).not.toHaveBeenCalled()
  })

  test('syncs language and theme changes after the iframe has mounted', () => {
    const view = render(<Home />)
    const { contentWindow } = getIframeWindow()
    const postMessage = vi
      .spyOn(contentWindow, 'postMessage')
      .mockImplementation(() => {})
    postMessage.mockClear()

    mockPreferences.language = 'en'
    mockPreferences.theme = 'light'
    view.rerender(<Home />)

    expect(postMessage).toHaveBeenCalledWith({ themeMode: 'light' }, '*')
    expect(postMessage).toHaveBeenCalledWith({ lang: 'en' }, '*')
  })

  test('replies with updated preferences when the iframe reports ready after a change', () => {
    const view = render(<Home />)
    const { iframe, contentWindow } = getIframeWindow()
    const postMessage = vi
      .spyOn(contentWindow, 'postMessage')
      .mockImplementation(() => {})
    postMessage.mockClear()

    mockPreferences.language = 'en'
    mockPreferences.theme = 'light'
    view.rerender(<Home />)
    postMessage.mockClear()

    dispatchReady(iframe, 'newapi:custom-home:ready')

    expect(postMessage).toHaveBeenCalledWith({ themeMode: 'light' }, '*')
    expect(postMessage).toHaveBeenCalledWith({ lang: 'en' }, '*')
  })
})
