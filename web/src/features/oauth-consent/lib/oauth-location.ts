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
export type OAuthAuthorizeLocation = {
  href: string
  search: string
}

let initialLocation: OAuthAuthorizeLocation | null = null

function isCanonicalAuthorizePath(pathname: string): boolean {
  let path = pathname
  while (path.length > 1 && path.endsWith('/')) {
    path = path.slice(0, -1)
  }
  return path === '/oauth2/authorize'
}

function currentAuthorizeLocation(): OAuthAuthorizeLocation {
  return {
    href: `${window.location.pathname}${window.location.search}${window.location.hash}`,
    search: window.location.search,
  }
}

export function captureInitialOAuthAuthorizeLocation(): void {
  if (typeof window === 'undefined') return
  if (!isCanonicalAuthorizePath(window.location.pathname)) {
    initialLocation = null
    return
  }
  initialLocation = currentAuthorizeLocation()
}

export function clearInitialOAuthAuthorizeLocation(): void {
  initialLocation = null
}

export function getBrowserOAuthAuthorizeLocation(): OAuthAuthorizeLocation | null {
  if (
    typeof window === 'undefined' ||
    !isCanonicalAuthorizePath(window.location.pathname)
  ) {
    return null
  }
  if (initialLocation) return initialLocation
  return currentAuthorizeLocation()
}

export function restoreBrowserOAuthAuthorizeLocation(): void {
  if (
    typeof window === 'undefined' ||
    !initialLocation ||
    !isCanonicalAuthorizePath(window.location.pathname)
  ) {
    return
  }
  if (window.location.search !== initialLocation.search) {
    window.history.replaceState(window.history.state, '', initialLocation.href)
  }
}
