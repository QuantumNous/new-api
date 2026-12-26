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
import { createFileRoute, redirect, useLocation } from '@tanstack/react-router'
import { useEffect } from 'react'
import { z } from 'zod'

import { OAuthConsentPage } from '@/features/oauth-consent'
import {
  clearInitialOAuthAuthorizeLocation,
  getBrowserOAuthAuthorizeLocation,
  restoreBrowserOAuthAuthorizeLocation,
} from '@/features/oauth-consent/lib/oauth-location'
import { resolveAuthentication } from '@/lib/auth-session'
import { useAuthStore } from '@/stores/auth-store'

const oauth2AuthorizeSearchSchema = z.object({}).passthrough()

function OAuth2AuthorizeRoute() {
  useEffect(() => {
    restoreBrowserOAuthAuthorizeLocation()
  }, [])
  const routeSearchStr = useLocation({
    select: (location) => location.searchStr,
  })
  const searchStr = getBrowserOAuthAuthorizeLocation()?.search ?? routeSearchStr
  return <OAuthConsentPage searchStr={searchStr} />
}

export const Route = createFileRoute('/oauth2/authorize')({
  caseSensitive: true,
  validateSearch: oauth2AuthorizeSearchSchema,
  beforeLoad: async ({ location }) => {
    const rawLocation = getBrowserOAuthAuthorizeLocation()
    await resolveAuthentication()
    const { auth } = useAuthStore.getState()
    if (!auth.user || !auth.accessToken) {
      clearInitialOAuthAuthorizeLocation()
      throw redirect({
        to: '/sign-in',
        search: {
          redirect: rawLocation?.href ?? location.href,
        },
      })
    }
  },
  component: OAuth2AuthorizeRoute,
})
