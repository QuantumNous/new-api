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
import { afterEach, expect, test, vi } from 'vitest'

import { assignLocation } from '../navigation'
import {
  captureInitialOAuthAuthorizeLocation,
  clearInitialOAuthAuthorizeLocation,
  getBrowserOAuthAuthorizeLocation,
  restoreBrowserOAuthAuthorizeLocation,
} from '../oauth-location'

afterEach(() => {
  clearInitialOAuthAuthorizeLocation()
  window.history.replaceState({}, '', '/')
  vi.unstubAllGlobals()
})

test('assigns only http and https URLs', () => {
  const assign = vi.fn()
  vi.stubGlobal('location', { assign })

  assignLocation('https://gateway.example.com/callback?code=1')
  expect(assign).toHaveBeenCalledWith(
    'https://gateway.example.com/callback?code=1'
  )
  assign.mockClear()

  assignLocation('http://127.0.0.1:51121/callback')
  expect(assign).toHaveBeenCalledWith('http://127.0.0.1:51121/callback')
  assign.mockClear()

  assignLocation('javascript:alert(1)')
  assignLocation('data:text/html,hello')
  assignLocation('/relative/path')
  assignLocation('not a url')
  expect(assign).not.toHaveBeenCalled()
})

test('captures and restores the initial raw authorize URL', () => {
  window.history.replaceState(
    {},
    '',
    '/oauth2/authorize?state=1e3&state=a&state=b'
  )
  captureInitialOAuthAuthorizeLocation()
  expect(getBrowserOAuthAuthorizeLocation()).toEqual({
    href: '/oauth2/authorize?state=1e3&state=a&state=b',
    search: '?state=1e3&state=a&state=b',
  })

  window.history.replaceState({}, '', '/oauth2/authorize?state=1000')
  expect(getBrowserOAuthAuthorizeLocation()?.search).toBe(
    '?state=1e3&state=a&state=b'
  )

  restoreBrowserOAuthAuthorizeLocation()
  expect(window.location.search).toBe('?state=1e3&state=a&state=b')

  window.history.replaceState({}, '', '/oauth2/authorize?state=1000')
  clearInitialOAuthAuthorizeLocation()
  expect(getBrowserOAuthAuthorizeLocation()?.search).toBe('?state=1000')
})
