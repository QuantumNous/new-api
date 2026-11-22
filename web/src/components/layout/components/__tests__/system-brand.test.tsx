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
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import { beforeEach, describe, expect, test } from 'vitest'

import { STATUS_QUERY_KEY } from '@/lib/status-query'

import { SystemBrand } from '../system-brand'

let client: QueryClient

async function renderInlineBrand(props: { showVersion?: boolean }) {
  const router = createRouter({
    routeTree: createRootRoute({
      component: () => <SystemBrand variant='inline' {...props} />,
    }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
}

beforeEach(() => {
  window.localStorage.clear()
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
})

describe('inline system brand', () => {
  test('renders the system version next to the name when showVersion is enabled', async () => {
    client.setQueryData(STATUS_QUERY_KEY, { version: 'v1.0.0-rc.36' })
    await renderInlineBrand({ showVersion: true })

    expect(screen.getByText('New API')).toBeInTheDocument()
    expect(screen.getByText('v1.0.0-rc.36')).toBeInTheDocument()
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
    expect(screen.queryByText('Update available')).not.toBeInTheDocument()
  })

  test('renders only the name when showVersion is omitted', async () => {
    client.setQueryData(STATUS_QUERY_KEY, { version: 'v1.0.0-rc.36' })
    await renderInlineBrand({})

    expect(screen.getByText('New API')).toBeInTheDocument()
    expect(screen.queryByText('v1.0.0-rc.36')).not.toBeInTheDocument()
  })

  test('shows the unknown-version label when the status has no version', async () => {
    client.setQueryData(STATUS_QUERY_KEY, { version: '' })
    await renderInlineBrand({ showVersion: true })

    expect(screen.getByText('Unknown version')).toBeInTheDocument()
  })
})
