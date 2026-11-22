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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { useAuthStore } from '@/stores/auth-store'

import { useTopNavLinks } from '../use-top-nav-links'

beforeEach(() => {
  vi.stubGlobal('localStorage', {
    getItem: () => null,
    setItem: () => undefined,
    removeItem: () => undefined,
  })
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  useAuthStore.getState().auth.reset()
})

function renderTopNavLinks(status?: Record<string, unknown>) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(STATUS_QUERY_KEY, status ?? {})

  function Wrapper(props: { children: ReactNode }) {
    return (
      <QueryClientProvider client={client}>
        {props.children}
      </QueryClientProvider>
    )
  }

  return renderHook(() => useTopNavLinks(), { wrapper: Wrapper })
}

describe('top navigation links', () => {
  it('default enabled modules hide Home, Model Square, and About while keeping Console, Rankings, and Docs', () => {
    const { result } = renderTopNavLinks()

    const hrefs = result.current.map((link) => link.href)
    expect(hrefs).not.toContain('/')
    expect(hrefs).not.toContain('/pricing')
    expect(hrefs).not.toContain('/about')
    expect(hrefs).toContain('/dashboard')
    expect(hrefs).toContain('/rankings')
    expect(hrefs).toContain('/docs')
  })

  it('explicitly enabled backend HeaderNavModules keep Home, Model Square, and About hidden', () => {
    const { result } = renderTopNavLinks({
      HeaderNavModules: {
        home: true,
        console: true,
        pricing: { enabled: true, requireAuth: false },
        rankings: { enabled: true, requireAuth: false },
        docs: true,
        about: true,
      },
    })

    const hrefs = result.current.map((link) => link.href)
    expect(hrefs).not.toContain('/')
    expect(hrefs).not.toContain('/pricing')
    expect(hrefs).not.toContain('/about')
    expect(hrefs).toContain('/dashboard')
  })
})
