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
import { cleanup, render, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, test } from 'vitest'

import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { Footer } from '../footer'

function renderFooterWithHtml(footerHtml: string): HTMLElement {
  useSystemConfigStore.getState().setConfig({ footerHtml })
  const queryClient = new QueryClient()
  queryClient.setQueryData(STATUS_QUERY_KEY, {})
  const view = render(
    <QueryClientProvider client={queryClient}>
      <Footer />
    </QueryClientProvider>
  )
  const host = view.container.querySelector<HTMLElement>('.custom-footer')
  if (!host) {
    throw new Error('custom footer container not rendered')
  }
  return host
}

async function renderedFooterContent(host: HTMLElement): Promise<ParentNode> {
  let content: ParentNode = host
  await waitFor(() => {
    content = host.shadowRoot ?? host
    expect(content.querySelector('a')).not.toBeNull()
  })
  return content
}

afterEach(() => {
  cleanup()
  useSystemConfigStore.getState().setConfig({ footerHtml: undefined })
})

describe('custom footer HTML', () => {
  test('footer HTML with an inline event handler renders without the handler', async () => {
    const host = renderFooterWithHtml(
      '<a href="https://example.com">Support</a><img src="x" onerror="alert(1)">'
    )

    const content = await renderedFooterContent(host)

    expect(content.querySelector('img')).not.toBeNull()
    expect(content.querySelector('[onerror]')).toBeNull()
  })

  test('footer link opening a new tab keeps target and gains noopener', async () => {
    const host = renderFooterWithHtml(
      '<a href="https://example.com/support" target="_blank">Support</a>'
    )

    const content = await renderedFooterContent(host)
    const link = content.querySelector('a')

    expect(link).toHaveAttribute('href', 'https://example.com/support')
    expect(link).toHaveAttribute('target', '_blank')
    expect(link?.getAttribute('rel')?.split(' ')).toEqual(
      expect.arrayContaining(['noopener', 'noreferrer'])
    )
  })
})
