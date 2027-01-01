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
import { useNavigate } from '@tanstack/react-router'
import { Loader2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { PasswordInput } from '@/components/password-input'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useCountdown } from '@/hooks/use-countdown'
import { api } from '@/lib/api'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'
import { createServerError } from '@/lib/server-error-message'

import { AuthLayout } from '../auth-layout'

export type ResetPasswordSearchParams = {
  email?: string
  token?: string
}

type ResetPasswordConfirmProps = ResetPasswordSearchParams

export function ResetPasswordConfirm({
  email,
  token,
}: ResetPasswordConfirmProps) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [newPassword, setNewPassword] = useState('')
  const [confirmPassword, setConfirmPassword] = useState('')
  const [loading, setLoading] = useState(false)
  const [completed, setCompleted] = useState(false)
  const {
    secondsLeft,
    isActive,
    start: startCountdown,
  } = useCountdown({ initialSeconds: 30 })

  const isValidResetLink = Boolean(email && token)

  async function handleSubmit() {
    if (!isValidResetLink || !email || !token) {
      toast.error(t('Invalid reset link, please request a new password reset'))
      return
    }
    if (!newPassword) {
      toast.error(t('Please enter a new password'))
      return
    }
    if (newPassword !== confirmPassword) {
      toast.error(t('Passwords do not match'))
      return
    }

    startCountdown()
    setLoading(true)
    try {
      const res = await api.post(
        '/api/user/reset',
        { email, token, new_password: newPassword },
        {
          skipBusinessError: true,
        } as Record<string, unknown>
      )

      if (res?.data?.success) {
        setCompleted(true)
        toast.success(t('auth.resetPasswordConfirm.success'))
      } else {
        handleServerError(createServerError(res.data, t('Request failed')))
      }
    } catch (error) {
      handleServerError(AuthOperationError.from(error))
    } finally {
      setLoading(false)
    }
  }

  return (
    <AuthLayout>
      <div className='w-full space-y-8'>
        <div className='space-y-2'>
          <h2 className='text-center text-2xl font-semibold tracking-tight sm:text-left'>
            {t('Reset password')}
          </h2>
          <p className='text-muted-foreground text-left text-sm sm:text-base'>
            {completed
              ? t('auth.resetPasswordConfirm.success')
              : t('auth.resetPasswordConfirm.description')}
          </p>
        </div>

        <div className='space-y-4'>
          {!isValidResetLink && (
            <Alert variant='destructive'>
              <AlertDescription>
                {t('Invalid reset link, please request a new password reset.')}
              </AlertDescription>
            </Alert>
          )}

          {!completed && (
            <>
              <div className='space-y-2'>
                <Label htmlFor='email'>{t('Email')}</Label>
                <Input
                  id='email'
                  type='email'
                  value={email || ''}
                  disabled
                  placeholder={t('Waiting for email...')}
                />
              </div>

              <div className='space-y-2'>
                <Label htmlFor='password'>{t('New password')}</Label>
                <PasswordInput
                  id='password'
                  value={newPassword}
                  onChange={(event) => setNewPassword(event.target.value)}
                  autoComplete='new-password'
                  placeholder={t('Enter password (8–128 characters)')}
                />
              </div>

              <div className='space-y-2'>
                <Label htmlFor='confirm-password'>{t('Confirm password')}</Label>
                <PasswordInput
                  id='confirm-password'
                  value={confirmPassword}
                  onChange={(event) => setConfirmPassword(event.target.value)}
                  autoComplete='new-password'
                  placeholder={t('Confirm password')}
                />
              </div>
            </>
          )}

          <Button
            className='w-full'
            onClick={
              completed
                ? () => navigate({ to: '/sign-in', replace: true })
                : handleSubmit
            }
            disabled={
              completed ? false : loading || isActive || !isValidResetLink
            }
          >
            {completed && t('auth.resetPasswordConfirm.backToLogin')}
            {!completed && loading && <Loader2 className='h-4 w-4 animate-spin' />}
            {!completed &&
              !loading &&
              isActive &&
              t('auth.resetPasswordConfirm.retry', {
                seconds: secondsLeft,
              })}
            {!completed &&
              !loading &&
              !isActive &&
              t('auth.resetPasswordConfirm.confirm')}
          </Button>

          {!completed && (
            <Button
              variant='link'
              className='w-full'
              onClick={() => navigate({ to: '/sign-in', replace: true })}
            >
              {t('Back to login')}
            </Button>
          )}
        </div>
      </div>
    </AuthLayout>
  )
}
