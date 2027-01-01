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
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription } from '@/components/ui/alert'

declare global {
  interface Window {
    turnstile?: {
      render: (element: HTMLElement, options: Record<string, unknown>) => string
      remove: (widgetId: string) => void
    }
  }
}

interface TurnstileProps {
  cap?: boolean
  siteKey: string
  onVerify: (token: string) => void
  onExpire?: () => void
  className?: string
}

export function Turnstile({
  cap,
  siteKey,
  onVerify,
  onExpire,
  className,
}: TurnstileProps) {
  const { t } = useTranslation()
  const ref = useRef<HTMLDivElement | null>(null)
  const onVerifyRef = useRef(onVerify)
  const onExpireRef = useRef(onExpire)

  useEffect(() => {
    onVerifyRef.current = onVerify
    onExpireRef.current = onExpire
  }, [onVerify, onExpire])

  const [failedSiteKey, setFailedSiteKey] = useState<string | null>(null)
  const loadFailed = Boolean(cap && siteKey && failedSiteKey === siteKey)
  useEffect(() => {
    if (!siteKey) return
    if (cap) {
      const host = ref.current
      if (!host) return
      let disposed = false
      const widget = document.createElement('cap-widget')
      widget.setAttribute('data-cap-api-endpoint', siteKey)
      const solve = (event: CustomEvent<{ token: string }>) =>
        onVerifyRef.current(event.detail.token)
      const reset = () => onExpireRef.current?.()
      widget.addEventListener('solve', solve)
      widget.addEventListener('reset', reset)
      widget.addEventListener('error', reset)
      import('@cap.js/widget')
        .then(() => {
          if (!disposed) {
            setFailedSiteKey(null)
            host.replaceChildren(widget)
          }
        })
        .catch(() => {
          if (!disposed) setFailedSiteKey(siteKey)
        })
      return () => {
        disposed = true
        widget.removeEventListener('solve', solve as EventListener)
        widget.removeEventListener('reset', reset)
        widget.removeEventListener('error', reset)
        widget.remove()
      }
    }
    let widgetId: string | undefined
    let script: HTMLScriptElement | null = null
    const render = () => {
      if (!ref.current || !window.turnstile) return
      try {
        widgetId = window.turnstile.render(ref.current, {
          sitekey: siteKey,
          callback: (token: string) => onVerifyRef.current(token),
          'error-callback': () => onExpireRef.current?.(),
          'expired-callback': () => onExpireRef.current?.(),
        })
      } catch {
        /* empty */
      }
    }

    if (window.turnstile) {
      render()
    } else {
      // A previous page may have started loading the script before navigation.
      script = document.querySelector<HTMLScriptElement>('#cf-turnstile')
      if (!script) {
        script = document.createElement('script')
        script.id = 'cf-turnstile'
        script.src =
          'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit'
        script.async = true
        script.defer = true
        document.head.appendChild(script)
      }
      script.addEventListener('load', render, { once: true })
    }
    return () => {
      script?.removeEventListener('load', render)
      if (widgetId) window.turnstile?.remove(widgetId)
    }
  }, [cap, siteKey])

  if (!siteKey || (cap && loadFailed)) {
    return (
      <Alert variant='destructive'>
        <AlertDescription>
          {cap
            ? t('Cap verification failed. Please try again.')
            : t('Turnstile is enabled but site key is empty.')}
        </AlertDescription>
      </Alert>
    )
  }

  return <div ref={ref} className={className} />
}
