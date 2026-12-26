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
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { AuthLayout } from '@/features/auth/auth-layout'
import { useAuthStore } from '@/stores/auth-store'

import { getOAuth2Authorize, getOAuth2ErrorInfo } from '../api'
import { assignLocation } from '../lib/navigation'
import { OAuthConsentForm } from './oauth-consent-form'
import { OAuthRedirectScreen } from './oauth-redirect-screen'

type OAuthConsentPageProps = {
  searchStr: string
}

type RedirectState = {
  decision: 'approve' | 'deny'
  redirectUrl: string
  clientName: string
}

export function OAuthConsentPage(props: OAuthConsentPageProps) {
  const { t } = useTranslation()
  const username = useAuthStore((state) => state.auth.user?.username ?? '')
  const [redirectState, setRedirectState] = useState<RedirectState | null>(null)
  const authorizeQuery = useQuery({
    queryKey: ['oauth2-authorize', props.searchStr],
    queryFn: () => getOAuth2Authorize(props.searchStr),
    retry: false,
    meta: { errorToast: false },
  })

  if (authorizeQuery.isPending) {
    return (
      <AuthLayout>
        <LoadingState message={t('Loading authorization request...')} />
      </AuthLayout>
    )
  }

  if (authorizeQuery.isError) {
    const errorInfo = getOAuth2ErrorInfo(authorizeQuery.error)
    const message =
      errorInfo.message ?? t('Failed to load authorization request')
    const redirectUrl = errorInfo.redirectUrl
    return (
      <AuthLayout>
        <ErrorState
          title={t('Authorization request failed')}
          description={t(message, { defaultValue: message })}
          onRetry={() => void authorizeQuery.refetch()}
          action={
            redirectUrl ? (
              <div className='flex flex-col items-center gap-2'>
                <Button
                  type='button'
                  onClick={() => assignLocation(redirectUrl)}
                >
                  {t('Return to application')}
                </Button>
                <CopyButton
                  value={redirectUrl}
                  variant='outline'
                  size='sm'
                  aria-label={t('Copy callback URL')}
                >
                  {t('Copy callback URL')}
                </CopyButton>
              </div>
            ) : undefined
          }
        />
      </AuthLayout>
    )
  }

  const data = authorizeQuery.data
  if (!data) {
    return (
      <AuthLayout>
        <ErrorState
          title={t('Authorization request failed')}
          description={t('Authorization request is invalid')}
        />
      </AuthLayout>
    )
  }

  if (redirectState) {
    return (
      <OAuthRedirectScreen
        decision={redirectState.decision}
        redirectUrl={redirectState.redirectUrl}
        clientName={redirectState.clientName}
      />
    )
  }

  return (
    <OAuthConsentForm
      data={data}
      searchStr={props.searchStr}
      username={username}
      onSubmitted={({ decision, redirectUrl }) =>
        setRedirectState({
          decision,
          redirectUrl,
          clientName: data.client.name,
        })
      }
    />
  )
}
