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
import { KeyRound, Loader2, ShieldAlert, Trash2 } from 'lucide-react'
import { useCallback, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { IconBadge } from '@/components/ui/icon-badge'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { usePasskeyManagement, type PasskeyItem } from '@/features/auth/passkey'
import {
  SecureVerificationDialog,
  useSecureVerification,
} from '@/features/auth/secure-verification'
import { toIntlLocale } from '@/i18n/languages'
import { formatTimestampRelative } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'

const MAX_PASSKEY_NAME_LENGTH = 64

interface PasskeyCardProps {
  loading: boolean
}

export function PasskeyCard({ loading: pageLoading }: PasskeyCardProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [pendingRemoval, setPendingRemoval] = useState<PasskeyItem | null>(null)
  const [newName, setNewName] = useState('')
  const {
    statusError,
    fetchStatus,
    loading,
    registering,
    removing,
    supported,
    enabled,
    passkeys,
    register,
    remove,
  } = usePasskeyManagement()

  const verification = useSecureVerification()

  const handleRegister = useCallback(async () => {
    if (registering || removing || verification.isActive) return
    const proof = await verification.requestVerification({
      scope: 'passkey.register',
    })
    if (!proof) return
    try {
      await register(proof.proof_token, newName.trim())
      setNewName('')
      toast.success(t('Passkey registered successfully'))
    } catch (error) {
      const failure = AuthOperationError.from(error)
      if (failure.code !== 'AUTH_CANCELLED') handleServerError(failure)
    }
  }, [newName, register, registering, removing, t, verification])

  const handleRemove = useCallback(async () => {
    const target = pendingRemoval
    if (!target || registering || removing || verification.isActive) return
    setPendingRemoval(null)
    const proof = await verification.requestVerification({
      scope: 'passkey.delete',
      context: { passkey_id: target.id },
    })
    if (!proof) return
    try {
      await remove(target.id, proof.proof_token)
      toast.success(t('Passkey removed successfully'))
    } catch (error) {
      const failure = AuthOperationError.from(error)
      if (failure.code !== 'AUTH_CANCELLED') handleServerError(failure)
    }
  }, [pendingRemoval, registering, remove, removing, t, verification])

  if (pageLoading || loading) {
    return (
      <Card data-card-hover='false' className='gap-0 overflow-hidden py-0'>
        <CardHeader className='p-3 sm:p-5'>
          <Skeleton className='h-6 w-48' />
          <Skeleton className='mt-2 h-4 w-64' />
        </CardHeader>
        <CardContent className='p-3 sm:p-5'>
          <Skeleton className='h-20 w-full' />
        </CardContent>
      </Card>
    )
  }

  if (statusError) {
    return (
      <Card>
        <CardHeader>
          <CardTitle>{t('Passkey Login')}</CardTitle>
        </CardHeader>
        <CardContent className='space-y-3'>
          <p role='alert'>{t(statusError)}</p>
          <Button onClick={() => void fetchStatus()}>{t('Retry')}</Button>
        </CardContent>
      </Card>
    )
  }

  const showUnsupportedNotice = !supported && !enabled

  return (
    <>
      <Card data-card-hover='false' className='gap-0 overflow-hidden py-0'>
        <CardHeader className='p-3 sm:p-5'>
          <CardTitle className='text-lg tracking-tight sm:text-xl'>
            {t('Passkey Login')}
          </CardTitle>
          <CardDescription className='text-xs sm:text-sm'>
            {t('Use Passkey to sign in without entering your password.')}
          </CardDescription>
        </CardHeader>

        <CardContent className='p-3 sm:p-5'>
          <div className='space-y-6'>
            <div className='flex items-start gap-4'>
              <IconBadge tone='info' size='sm'>
                <KeyRound />
              </IconBadge>
              <div className='space-y-1'>
                <div className='flex flex-wrap items-center gap-2'>
                  <p className='font-medium'>{t('Passkey Authentication')}</p>
                  <StatusBadge
                    label={enabled ? t('Enabled') : t('Disabled')}
                    variant={enabled ? 'success' : 'neutral'}
                    showDot
                    copyable={false}
                  />
                </div>
                <p className='text-muted-foreground text-sm'>
                  {t(
                    'You can register several Passkeys, for example one per device.'
                  )}
                </p>
              </div>
            </div>

            {passkeys.length > 0 && (
              <ul className='divide-y rounded-md border'>
                {passkeys.map((item, index) => {
                  const lastUsed =
                    item.last_used_at &&
                    !Number.isNaN(Date.parse(item.last_used_at))
                      ? formatTimestampRelative(
                          Date.parse(item.last_used_at),
                          'milliseconds',
                          locale
                        )
                      : t('Not used yet')
                  let backup: {
                    label: string
                    variant: 'success' | 'warning' | 'neutral'
                  } = {
                    label: t('No backup'),
                    variant: 'neutral',
                  }
                  if (item.backup_eligible) {
                    backup = item.backup_state
                      ? { label: t('Backed up'), variant: 'success' }
                      : { label: t('Not backed up'), variant: 'warning' }
                  }
                  return (
                    <li
                      key={item.id}
                      className='flex flex-col gap-3 p-3 sm:flex-row sm:items-center sm:justify-between'
                    >
                      <div className='space-y-1'>
                        <div className='flex flex-wrap items-center gap-2'>
                          <p className='font-medium break-all'>
                            {item.name ||
                              t('Passkey {{index}}', { index: index + 1 })}
                          </p>
                          <StatusBadge
                            label={backup.label}
                            variant={backup.variant}
                            showDot
                            copyable={false}
                          />
                          {item.clone_warning && (
                            <StatusBadge
                              label={t('Possible clone detected')}
                              variant='danger'
                              showDot
                              copyable={false}
                            />
                          )}
                        </div>
                        <p className='text-muted-foreground text-sm'>
                          {t('Last used:')} {lastUsed}
                        </p>
                      </div>
                      <Button
                        variant='destructive'
                        size='sm'
                        disabled={
                          removing || registering || verification.isActive
                        }
                        onClick={() => setPendingRemoval(item)}
                        aria-label={t('Remove Passkey {{name}}', {
                          name: item.name || index + 1,
                        })}
                      >
                        <Trash2 className='mr-2 h-4 w-4' aria-hidden='true' />
                        {t('Remove')}
                      </Button>
                    </li>
                  )
                })}
              </ul>
            )}

            <div className='flex flex-col gap-3 sm:flex-row sm:items-center'>
              <Input
                value={newName}
                maxLength={MAX_PASSKEY_NAME_LENGTH}
                onChange={(event) => setNewName(event.target.value)}
                placeholder={t('Passkey name (optional)')}
                aria-label={t('Passkey name (optional)')}
                disabled={registering}
                className='sm:max-w-xs'
              />
              <Button
                className='w-full sm:w-auto'
                onClick={handleRegister}
                disabled={
                  !supported || registering || removing || verification.isActive
                }
              >
                {registering && (
                  <Loader2 className='mr-2 h-4 w-4 animate-spin' />
                )}
                {enabled ? t('Add another Passkey') : t('Enable Passkey')}
              </Button>
            </div>

            {showUnsupportedNotice && (
              <div className='bg-muted/60 text-muted-foreground flex items-start gap-3 rounded-md p-4 text-sm'>
                <ShieldAlert className='mt-0.5 h-4 w-4 flex-shrink-0 text-amber-500' />
                <div>
                  <p className='text-foreground font-medium'>
                    {t('Passkey not supported on this device')}
                  </p>
                  <p>
                    {t(
                      'Use a compatible browser or device with biometric authentication or a security key to register a Passkey.'
                    )}
                  </p>
                </div>
              </div>
            )}
          </div>
        </CardContent>
      </Card>

      <ConfirmDialog
        open={pendingRemoval !== null}
        onOpenChange={(open) => {
          if (!open) setPendingRemoval(null)
        }}
        title={t('Remove Passkey?')}
        desc={t(
          'This Passkey can no longer be used to sign in or verify actions. Your other Passkeys are not affected.'
        )}
        confirmText={t('Remove')}
        destructive
        handleConfirm={handleRemove}
      />

      <SecureVerificationDialog {...verification.dialogProps} />
    </>
  )
}
