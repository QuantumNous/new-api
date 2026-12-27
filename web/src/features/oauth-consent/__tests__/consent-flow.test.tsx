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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next, { createInstance, type i18n } from 'i18next'
import type { ComponentType, ReactNode } from 'react'
import { I18nextProvider } from 'react-i18next'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { OAuthConsentPage } from '@/features/oauth-consent/components/oauth-consent-page'
import type {
  OAuth2AuthorizeData,
  OAuth2DecisionRequest,
} from '@/features/oauth-consent/types'
import en from '@/i18n/locales/en.json'
import { api } from '@/lib/api'
import { Route as SignInRoute } from '@/routes/(auth)/sign-in'
import { Route as OAuth2AuthorizeRoute } from '@/routes/oauth2/authorize'
import { useAuthStore } from '@/stores/auth-store'

const navigation = vi.hoisted(() => ({ assignLocation: vi.fn() }))

vi.mock('@/features/oauth-consent/lib/navigation', () => ({
  assignLocation: navigation.assignLocation,
}))

const AUTHORIZE_QUERY =
  '?response_type=code&client_id=opencode&redirect_uri=http%3A%2F%2F127.0.0.1%3A51121%2Fcallback&code_challenge=challenge-123&code_challenge_method=S256&scope=openid+profile+email&state=state-abc'

const AUTHORIZE_URL = `/oauth2/authorize${AUTHORIZE_QUERY}`
const RAW_STATE_QUERY =
  '?response_type=code&client_id=opencode&redirect_uri=http%3A%2F%2F127.0.0.1%3A51121%2Fcallback&code_challenge=challenge-123&code_challenge_method=S256&scope=openid+profile+email&state=1e3'
const RAW_DUPLICATE_QUERY =
  '?response_type=code&client_id=opencode&redirect_uri=http%3A%2F%2F127.0.0.1%3A51121%2Fcallback&code_challenge=challenge-123&code_challenge_method=S256&scope=openid+profile+email&state=a&state=b'

const AUTHORIZE_DATA: OAuth2AuthorizeData = {
  client: { id: 'opencode', name: 'OpenCode' },
  redirect_uri: 'http://127.0.0.1:51121/callback',
  scopes: ['openid', 'profile', 'email'],
  state: 'state-abc',
  defaults: {
    token_name: 'OpenCode Key',
    token_group: 'default',
    default_expire_days: 0,
    allow_never_expire: true,
  },
}

const GROUPS = {
  default: { desc: 'Default group', ratio: 1 },
  vip: { desc: 'Priority group', ratio: 3 },
  auto: { desc: 'Automatic routing', ratio: 1 },
}

let testI18n: i18n

beforeEach(async () => {
  window.history.replaceState(null, '', '/')
  i18next.addResourceBundle('en', 'translation', en.translation, true, true)
  useAuthStore.getState().auth.reset('idle')
  navigation.assignLocation.mockReset()
  testI18n = createInstance()
  await testI18n.init({
    lng: 'en',
    fallbackLng: 'en',
    resources: { en },
    interpolation: { escapeValue: false },
  })
})

function mockAuthorizeApi(
  data: OAuth2AuthorizeData = AUTHORIZE_DATA,
  query = AUTHORIZE_QUERY
) {
  return vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === `/api/oauth2/authorize${query}`) {
      return { data: { success: true, data } }
    }
    if (url === '/api/user/self/groups') {
      return { data: { success: true, data: GROUPS } }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
}

async function renderConsentPage(ui?: ReactNode, initialEntry = AUTHORIZE_URL) {
  const rootRoute = createRootRoute({ component: Outlet })
  const indexRoute = createRoute({
    getParentRoute: () => rootRoute,
    path: '/',
    component: () => null,
  })
  const signInRoute = createRoute({
    getParentRoute: () => rootRoute,
    path: '/sign-in',
    component: () => <div>Sign-in page</div>,
  })
  const pageRoute = createRoute({
    getParentRoute: () => rootRoute,
    path: '/oauth2/authorize',
    component: () => ui ?? <OAuthConsentPage searchStr={AUTHORIZE_QUERY} />,
  })
  const router = createRouter({
    routeTree: rootRoute.addChildren([indexRoute, signInRoute, pageRoute]),
    history: createMemoryHistory({ initialEntries: [initialEntry] }),
  })
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  await router.load()
  const view = render(
    <I18nextProvider i18n={testI18n}>
      <QueryClientProvider client={queryClient}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </I18nextProvider>
  )
  return { ...view, router, queryClient }
}

function findCommandItem(label: string): HTMLElement {
  const item = [
    ...document.querySelectorAll<HTMLElement>('[data-slot="command-item"]'),
  ].find((candidate) => candidate.textContent?.includes(label))
  if (!item) throw new Error(`Expected command item containing "${label}"`)
  return item
}

describe('OAuth 2.0 consent page', () => {
  it('redirects unauthenticated visitors to sign-in with the full authorize URL', async () => {
    useAuthStore.getState().auth.reset('complete')
    const rootRoute = createRootRoute({ component: Outlet })
    const signInRoute = createRoute({
      getParentRoute: () => rootRoute,
      path: '/sign-in',
      component: () => <div>Sign-in page</div>,
    })
    const authorizeRoute = createRoute({
      getParentRoute: () => rootRoute,
      path: '/oauth2/authorize',
      validateSearch: (search: Record<string, unknown>) => search,
      beforeLoad: OAuth2AuthorizeRoute.options
        .beforeLoad as unknown as () => Promise<void>,
      component: () => <div>Authorize</div>,
    })
    const router = createRouter({
      routeTree: rootRoute.addChildren([signInRoute, authorizeRoute]),
      history: createMemoryHistory({ initialEntries: [AUTHORIZE_URL] }),
    })
    await router.load()

    expect(router.state.location.pathname).toBe('/sign-in')
    expect(router.state.location.search).toMatchObject({
      redirect: AUTHORIZE_URL,
    })
  })

  it('renders client, scopes, redirect host, and API key options when authenticated', async () => {
    useAuthStore.getState().auth.setUser({ id: 1, username: 'alice', role: 1 })
    const get = mockAuthorizeApi()
    await renderConsentPage()

    expect(
      await screen.findByRole('heading', { name: 'Authorize OpenCode' })
    ).toBeVisible()
    expect(screen.getByText('Signed in as alice')).toBeVisible()
    expect(screen.getByText('Verify your identity')).toBeVisible()
    expect(screen.getByText('Read your profile information')).toBeVisible()
    expect(screen.getByText('Read your email address')).toBeVisible()
    expect(screen.getByText('127.0.0.1:51121/callback')).toBeVisible()
    expect(screen.getByRole('textbox', { name: 'Name' })).toHaveValue(
      'OpenCode Key'
    )
    expect(screen.getByRole('combobox')).toBeVisible()
    expect(screen.getByRole('button', { name: 'Never' })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Custom' })).toBeVisible()
    expect(get).toHaveBeenCalledWith(
      `/api/oauth2/authorize${AUTHORIZE_QUERY}`,
      expect.objectContaining({ skipErrorHandler: true })
    )
    expect(screen.queryByText('auto')).not.toBeInTheDocument()
  })

  it('preserves raw OAuth state=1e3 for authorize and decision requests', async () => {
    useAuthStore.getState().auth.setUser({ id: 1, username: 'alice', role: 1 })
    window.history.replaceState(null, '', `/oauth2/authorize${RAW_STATE_QUERY}`)
    try {
      const get = mockAuthorizeApi(
        { ...AUTHORIZE_DATA, state: '1e3' },
        RAW_STATE_QUERY
      )
      const redirectUrl =
        'http://127.0.0.1:51121/callback?code=code-1&state=1e3'
      const post = vi.spyOn(api, 'post').mockResolvedValue({
        data: { success: true, data: { redirect_url: redirectUrl } },
      })
      const AuthorizeComponent = OAuth2AuthorizeRoute.options
        .component as ComponentType
      await renderConsentPage(
        <AuthorizeComponent />,
        `/oauth2/authorize${RAW_STATE_QUERY}`
      )
      const user = userEvent.setup()

      await screen.findByRole('heading', { name: 'Authorize OpenCode' })
      expect(get).toHaveBeenCalledWith(
        `/api/oauth2/authorize${RAW_STATE_QUERY}`,
        expect.objectContaining({ skipErrorHandler: true })
      )
      await user.click(screen.getByRole('button', { name: 'Authorize' }))
      await waitFor(() =>
        expect(post).toHaveBeenCalledWith(
          '/api/oauth2/authorize/decision',
          expect.objectContaining({ state: '1e3' }),
          expect.objectContaining({ skipErrorHandler: true })
        )
      )
      await waitFor(() =>
        expect(navigation.assignLocation).toHaveBeenCalledWith(redirectUrl)
      )
    } finally {
      window.history.replaceState(null, '', '/')
    }
  })

  it('forwards duplicate raw OAuth state parameters to authorize', async () => {
    useAuthStore.getState().auth.setUser({ id: 1, username: 'alice', role: 1 })
    window.history.replaceState(
      null,
      '',
      `/oauth2/authorize${RAW_DUPLICATE_QUERY}`
    )
    try {
      const get = mockAuthorizeApi(AUTHORIZE_DATA, RAW_DUPLICATE_QUERY)
      const AuthorizeComponent = OAuth2AuthorizeRoute.options
        .component as ComponentType
      await renderConsentPage(
        <AuthorizeComponent />,
        `/oauth2/authorize${RAW_DUPLICATE_QUERY}`
      )

      await screen.findByRole('heading', { name: 'Authorize OpenCode' })
      expect(get).toHaveBeenCalledWith(
        `/api/oauth2/authorize${RAW_DUPLICATE_QUERY}`,
        expect.objectContaining({ skipErrorHandler: true })
      )
    } finally {
      window.history.replaceState(null, '', '/')
    }
  })

  it('preserves the raw authorize query when an authenticated visitor hits sign-in', async () => {
    useAuthStore.getState().auth.setBundle({
      access_token: 'token',
      token_type: 'Bearer',
      access_expires_at: 9999999999,
      user: { id: 1, username: 'alice', role: 1 },
      session: {
        sid: 'sid',
        current: true,
        login_method: 'password',
        ip: '',
        user_agent: '',
        created_at: 1,
        last_active_at: 1,
        expires_at: 9999999999,
      },
    })
    const replace = vi.fn()
    const origin = window.location.origin
    const pathname = window.location.pathname
    const search = window.location.search
    const hash = window.location.hash
    vi.stubGlobal('location', {
      origin,
      pathname,
      search,
      hash,
      href: origin + pathname,
      replace,
      assign: vi.fn(),
    })
    try {
      const rootRoute = createRootRoute({ component: Outlet })
      const signInRoute = createRoute({
        getParentRoute: () => rootRoute,
        path: '/sign-in',
        validateSearch: SignInRoute.options.validateSearch as unknown as (
          search: Record<string, unknown>
        ) => { redirect?: string },
        beforeLoad: SignInRoute.options.beforeLoad as unknown as (opts: {
          search: { redirect?: string }
        }) => Promise<void>,
        component: () => null,
      })
      const authorizeRoute = createRoute({
        getParentRoute: () => rootRoute,
        path: '/oauth2/authorize',
        validateSearch: (search: Record<string, unknown>) => search,
        component: () => null,
      })
      const router = createRouter({
        routeTree: rootRoute.addChildren([signInRoute, authorizeRoute]),
        history: createMemoryHistory({
          initialEntries: [
            `/sign-in?redirect=${encodeURIComponent('/oauth2/authorize?state=1e3&state=a&state=b')}`,
          ],
        }),
      })
      await router.load()
      expect(replace).toHaveBeenCalledWith(
        '/oauth2/authorize?state=1e3&state=a&state=b'
      )
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it('shows an error without redirecting when authorization fails without redirect_url', async () => {
    useAuthStore.getState().auth.setUser({ id: 1, username: 'alice', role: 1 })
    vi.spyOn(api, 'get').mockRejectedValue(
      Object.assign(new Error('Unknown OAuth2 client.'), {
        isAxiosError: true,
        response: {
          status: 400,
          data: { success: false, message: 'Unknown OAuth2 client.' },
        },
      })
    )
    await renderConsentPage()

    expect(
      await screen.findByText('Authorization request failed')
    ).toBeVisible()
    expect(screen.getByText('Unknown OAuth2 client.')).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Return to application' })
    ).not.toBeInTheDocument()
    expect(navigation.assignLocation).not.toHaveBeenCalled()
  })

  it('translates parameterized backend authorization errors', async () => {
    useAuthStore.getState().auth.setUser({ id: 1, username: 'alice', role: 1 })
    vi.spyOn(api, 'get').mockRejectedValue(
      Object.assign(new Error('Maximum number of tokens reached (5)'), {
        isAxiosError: true,
        response: {
          status: 400,
          data: {
            success: false,
            message: 'Maximum number of tokens reached (5)',
            message_key: 'Maximum number of tokens reached ({{max}})',
            message_params: { max: 5 },
          },
        },
      })
    )
    await renderConsentPage()

    expect(
      await screen.findByText('Maximum number of tokens reached (5)')
    ).toBeVisible()
  })

  it('submits approve with token options and redirects to the callback', async () => {
    useAuthStore.getState().auth.setUser({ id: 1, username: 'alice', role: 1 })
    mockAuthorizeApi()
    const redirectUrl =
      'http://127.0.0.1:51121/callback?code=code-1&state=state-abc'
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: { redirect_url: redirectUrl } },
    })
    await renderConsentPage()
    const user = userEvent.setup()

    const nameInput = await screen.findByRole('textbox', { name: 'Name' })
    await user.clear(nameInput)
    await user.type(nameInput, '  My Key  ')
    await user.click(screen.getByRole('combobox'))
    await user.click(findCommandItem('vip'))
    await user.click(screen.getByRole('button', { name: 'Authorize' }))

    await waitFor(() =>
      expect(post).toHaveBeenCalledWith(
        '/api/oauth2/authorize/decision',
        expect.objectContaining({
          decision: 'approve',
          response_type: 'code',
          client_id: 'opencode',
          redirect_uri: 'http://127.0.0.1:51121/callback',
          code_challenge: 'challenge-123',
          code_challenge_method: 'S256',
          scope: 'openid profile email',
          state: 'state-abc',
          token: {
            name: 'My Key',
            group: 'vip',
            expired_time: -1,
          },
        }),
        expect.objectContaining({ skipErrorHandler: true })
      )
    )
    await waitFor(() =>
      expect(navigation.assignLocation).toHaveBeenCalledWith(redirectUrl)
    )
    expect(
      screen.getByRole('heading', {
        name: 'Redirecting back to OpenCode...',
      })
    ).toBeVisible()
  })

  it('submits deny without token preferences and redirects to the callback', async () => {
    useAuthStore.getState().auth.setUser({ id: 1, username: 'alice', role: 1 })
    mockAuthorizeApi()
    const redirectUrl =
      'http://127.0.0.1:51121/callback?error=access_denied&state=state-abc'
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: { redirect_url: redirectUrl } },
    })
    await renderConsentPage()
    const user = userEvent.setup()

    await screen.findByRole('heading', { name: 'Authorize OpenCode' })
    await user.click(screen.getByRole('button', { name: 'Deny' }))

    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
    const [url, payload] = post.mock.calls[0] as [string, OAuth2DecisionRequest]
    expect(url).toBe('/api/oauth2/authorize/decision')
    expect(payload).toEqual({
      decision: 'deny',
      response_type: 'code',
      client_id: 'opencode',
      redirect_uri: 'http://127.0.0.1:51121/callback',
      code_challenge: 'challenge-123',
      code_challenge_method: 'S256',
      scope: 'openid profile email',
      state: 'state-abc',
    })
    expect(payload).not.toHaveProperty('token')
    await waitFor(() =>
      expect(navigation.assignLocation).toHaveBeenCalledWith(redirectUrl)
    )
    expect(
      screen.getByRole('heading', {
        name: 'Authorization denied. Returning to OpenCode...',
      })
    ).toBeVisible()
  })

  it('hides the Never preset when allow_never_expire is false', async () => {
    useAuthStore.getState().auth.setUser({ id: 1, username: 'alice', role: 1 })
    mockAuthorizeApi({
      ...AUTHORIZE_DATA,
      defaults: {
        ...AUTHORIZE_DATA.defaults,
        default_expire_days: 30,
        allow_never_expire: false,
      },
    })
    await renderConsentPage()
    const user = userEvent.setup()

    await screen.findByRole('heading', { name: 'Authorize OpenCode' })
    expect(
      screen.queryByRole('button', { name: 'Never' })
    ).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '7 days' })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Custom' })).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Custom' }))
    expect(screen.getByLabelText('Time')).toBeVisible()
  })
})
