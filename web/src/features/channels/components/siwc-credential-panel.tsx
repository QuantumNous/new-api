import { useMutation } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { completeSIWCLogin, startSIWCLogin } from '../api'

export function SIWCCredentialPanel(props: {
  channelId: number | null
  disabled: boolean
}) {
  const { t } = useTranslation()
  const [authorizeUrl, setAuthorizeUrl] = useState('')
  const [callbackUrl, setCallbackUrl] = useState('')
  const [signedIn, setSignedIn] = useState(false)
  const start = useMutation({
    mutationFn: startSIWCLogin,
    onSuccess: (url) => {
      setAuthorizeUrl(url)
      setCallbackUrl('')
    },
    onError: (error) =>
      toast.error(getServerErrorMessage(error, t('Sign-in failed'))),
  })
  const complete = useMutation({
    mutationFn: completeSIWCLogin,
    onSuccess: () => {
      setAuthorizeUrl('')
      setCallbackUrl('')
      setSignedIn(true)
      toast.success(t('ChatGPT account authorized'))
    },
    onError: (error) => {
      setCallbackUrl('')
      toast.error(getServerErrorMessage(error, t('Sign-in failed')))
    },
  })

  if (props.channelId === null) {
    return (
      <p className='text-muted-foreground text-sm'>
        {t('Save this channel, then reopen it to sign in with ChatGPT.')}
      </p>
    )
  }

  const busy = start.isPending || complete.isPending
  return (
    <div className='space-y-3'>
      <Button
        type='button'
        variant='outline'
        disabled={props.disabled || busy}
        onClick={() => {
          if (props.channelId !== null) start.mutate(props.channelId)
        }}
      >
        {t('Sign in with ChatGPT')}
      </Button>
      {authorizeUrl && (
        <div className='space-y-2'>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Start the local SIWC callback listener before opening the authorization page. Then paste the full callback URL here.'
            )}
          </p>
          <a
            className='text-primary text-sm underline'
            href={authorizeUrl}
            target='_blank'
            rel='noreferrer'
          >
            {t('Open ChatGPT authorization')}
          </a>
          <Input
            aria-label={t('ChatGPT callback URL')}
            placeholder='http://127.0.0.1:1455/auth/callback'
            type='password'
            autoComplete='off'
            value={callbackUrl}
            disabled={props.disabled || busy}
            onChange={(event) => setCallbackUrl(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === 'Enter') event.preventDefault()
            }}
          />
          <Button
            type='button'
            disabled={props.disabled || busy || !callbackUrl.trim()}
            onClick={() => {
              if (props.channelId !== null) {
                complete.mutate({ channelId: props.channelId, callbackUrl })
              }
            }}
          >
            {t('Complete ChatGPT sign-in')}
          </Button>
        </div>
      )}
      {signedIn && (
        <p className='text-muted-foreground text-sm' role='status'>
          {t(
            'ChatGPT account authorized. Fetch the models before enabling this channel.'
          )}
        </p>
      )}
    </div>
  )
}
