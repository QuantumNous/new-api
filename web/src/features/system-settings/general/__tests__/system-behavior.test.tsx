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
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { Route as billingRoute } from '@/routes/_authenticated/system-settings/billing/$section'

import { SystemBehaviorSection } from '../system-behavior-section'

afterEach(() => vi.restoreAllMocks())

test('self-use notice links directly to the unpriced-models tab', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data:
        url === '/api/option/model_pricing'
          ? { entries: [], options: {}, empty_version: '' }
          : [],
    },
  }))
  const root = createRootRoute()
  const authenticated = createRoute({
    getParentRoute: () => root,
    id: '_authenticated',
    component: Outlet,
  })
  const billing = createRoute({
    getParentRoute: () => authenticated,
    path: 'system-settings/billing/$section',
    validateSearch: billingRoute.options.validateSearch,
    component: billingRoute.options.component,
  })
  const behavior = createRoute({
    getParentRoute: () => authenticated,
    path: '/',
    component: () => (
      <SystemBehaviorSection
        defaultValues={{
          DefaultCollapseSidebar: false,
          DemoSiteEnabled: false,
          SelfUseModeEnabled: false,
        }}
      />
    ),
  })
  const router = createRouter({
    routeTree: root.addChildren([
      authenticated.addChildren([behavior, billing]),
    ]),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )

  expect(
    await screen.findByRole('switch', { name: 'Self-Use Mode' })
  ).toHaveAccessibleDescription(
    /37\.5.*upstream provider may charge a different amount/
  )
  await userEvent.click(
    screen.getByRole('link', { name: /Model Pricing.*Unset price models/ })
  )
  const unpricedTab = await screen.findByRole('tab', {
    name: 'Unset price models',
    selected: true,
  })
  expect(unpricedTab).toBeVisible()
  await userEvent.click(screen.getByRole('tab', { name: 'Model prices' }))
  expect(
    screen.getByRole('tab', { name: 'Model prices', selected: true })
  ).toBeVisible()
})
