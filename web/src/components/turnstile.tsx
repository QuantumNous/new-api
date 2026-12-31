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
import { useEffect, useEffectEvent, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'

declare global {
  interface Window {
    turnstile?: {
      render: (element: HTMLElement, options: Record<string, unknown>) => string
      remove: (widgetId: string) => void
    }
  }
}

interface TurnstileProps {
  siteKey: string
  onVerify: (token: string) => void
  onExpire?: () => void
  className?: string
}

export function Turnstile({
  siteKey,
  onVerify,
  onExpire,
  className,
}: TurnstileProps) {
  const { t } = useTranslation()
  const ref = useRef<HTMLDivElement | null>(null)
  const verify = useEffectEvent(onVerify)
  const expire = useEffectEvent(() => onExpire?.())
  const [failedSiteKey, setFailedSiteKey] = useState<string | null>(null)
  const failed = failedSiteKey === siteKey

  useEffect(() => {
    if (!siteKey || failed) return
    let active = true
    let timeout: number | undefined
    let widgetId: string | undefined
    let script: HTMLScriptElement | null = null
    const stopWaiting = () => {
      window.clearTimeout(timeout)
      script?.removeEventListener('load', render)
      script?.removeEventListener('error', render)
      script?.removeEventListener('turnstile-timeout', render)
    }
    const render = () => {
      stopWaiting()
      if (!active || !ref.current) return
      if (!window.turnstile) {
        // A failed tag cannot fire load again. Retry must insert a new one.
        script?.remove()
        setFailedSiteKey(siteKey)
        return
      }
      const invalidate = () => {
        if (active) expire()
      }
      try {
        widgetId = window.turnstile.render(ref.current, {
          sitekey: siteKey,
          callback: (token: string) => {
            if (active) verify(token)
          },
          'error-callback': invalidate,
          'expired-callback': invalidate,
        })
      } catch {
        active = false
        setFailedSiteKey(siteKey)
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
      }
      script.addEventListener('load', render)
      script.addEventListener('error', render)
      // All widgets waiting on this tag must settle before a retry replaces it.
      script.addEventListener('turnstile-timeout', render)
      timeout = window.setTimeout(() => {
        script?.dispatchEvent(new Event('turnstile-timeout'))
      }, 15_000)
      if (!script.isConnected) document.head.appendChild(script)
    }
    return () => {
      active = false
      stopWaiting()
      if (widgetId) window.turnstile?.remove(widgetId)
    }
  }, [siteKey, failed])

  if (!siteKey) {
    return (
      <Alert variant='destructive'>
        <AlertDescription>
          {t('Turnstile is enabled but site key is empty.')}
        </AlertDescription>
      </Alert>
    )
  }

  if (failed) {
    return (
      <Alert variant='destructive'>
        <AlertDescription>
          {t('Verification failed. Please try again.')}
        </AlertDescription>
        <Button
          type='button'
          variant='outline'
          size='sm'
          className='mt-1 justify-self-start'
          onClick={() => setFailedSiteKey(null)}
        >
          {t('Retry')}
        </Button>
      </Alert>
    )
  }

  return <div ref={ref} className={className} />
}
