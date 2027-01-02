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
import i18next from 'i18next'
import { useCallback, useState } from 'react'
import { toast } from 'sonner'

import { useStatus } from '@/hooks/use-status'

/**
 * Hook for managing Turnstile verification
 */
export function useTurnstile() {
  const { status } = useStatus()
  const [turnstileToken, setTurnstileToken] = useState('')
  const [turnstileWidgetKey, setTurnstileWidgetKey] = useState(0)
  const clearToken = useCallback(() => setTurnstileToken(''), [])

  const isTurnstileEnabled =
    status?.turnstile_check ?? status?.data?.turnstile_check ?? false
  const cap =
    (status?.bot_protection_provider ??
      status?.data?.bot_protection_provider) === 'cap'
  const siteKey = cap
    ? (status?.cap_endpoint ?? status?.data?.cap_endpoint ?? '')
    : (status?.turnstile_site_key ?? status?.data?.turnstile_site_key ?? '')
  const turnstileReady =
    !isTurnstileEnabled || Boolean(siteKey && turnstileToken)

  // Siteverify can consume the token even when the operation that follows fails.
  const consumeTurnstileToken = (): string | null => {
    if (!isTurnstileEnabled) return ''
    if (!turnstileReady) {
      toast.info(
        i18next.t(
          cap
            ? 'Please complete the human verification first.'
            : 'Please wait a moment, human check is initializing...'
        )
      )
      return null
    }
    clearToken()
    setTurnstileWidgetKey((current) => current + 1)
    return turnstileToken
  }

  return {
    isTurnstileEnabled,
    turnstileReady,
    turnstileWidgetKey,
    turnstileProps: {
      cap,
      siteKey,
      onVerify: setTurnstileToken,
      onExpire: clearToken,
    },
    consumeTurnstileToken,
  }
}
