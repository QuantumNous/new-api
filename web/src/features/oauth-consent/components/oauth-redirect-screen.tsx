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
import { Loader2 } from 'lucide-react'
import { useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Button } from '@/components/ui/button'
import { AuthLayout } from '@/features/auth/auth-layout'

import { assignLocation } from '../lib/navigation'

type OAuthRedirectScreenProps = {
  decision: 'approve' | 'deny'
  redirectUrl: string
  clientName: string
}

export function OAuthRedirectScreen(props: OAuthRedirectScreenProps) {
  const { t } = useTranslation()
  const hasRedirected = useRef(false)

  useEffect(() => {
    if (hasRedirected.current) return
    hasRedirected.current = true
    assignLocation(props.redirectUrl)
  }, [props.redirectUrl])

  const title =
    props.decision === 'deny'
      ? t('Authorization denied. Returning to {{client}}...', {
          client: props.clientName,
        })
      : t('Redirecting back to {{client}}...', { client: props.clientName })

  return (
    <AuthLayout>
      <div className='w-full space-y-6 text-center'>
        <div className='space-y-3'>
          <div className='bg-muted mx-auto flex size-16 items-center justify-center rounded-2xl'>
            <Loader2 className='size-7 animate-spin' aria-hidden='true' />
          </div>
          <h2 className='text-center text-2xl font-semibold tracking-tight'>
            {title}
          </h2>
          <p className='text-muted-foreground text-sm'>
            {t(
              'If nothing happens, use the button below. For SSH or remote browser sessions, copy the callback URL and paste it into OpenCode.'
            )}
          </p>
        </div>
        <div className='flex flex-col items-center gap-3'>
          <Button
            type='button'
            className='w-full sm:w-auto'
            onClick={() => assignLocation(props.redirectUrl)}
          >
            {t('Return to application')}
          </Button>
          <CopyButton
            value={props.redirectUrl}
            variant='outline'
            size='sm'
            aria-label={t('Copy callback URL')}
          >
            {t('Copy callback URL')}
          </CopyButton>
        </div>
      </div>
    </AuthLayout>
  )
}
