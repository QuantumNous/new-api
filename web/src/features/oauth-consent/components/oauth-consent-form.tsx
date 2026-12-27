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
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQuery } from '@tanstack/react-query'
import { useLocation, useNavigate } from '@tanstack/react-router'
import { AppWindow, Loader2 } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import type { z } from 'zod'

import { CopyButton } from '@/components/copy-button'
import { DateTimePicker } from '@/components/datetime-picker'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { AuthLayout } from '@/features/auth/auth-layout'
import {
  ApiKeyGroupCombobox,
  type ApiKeyGroupOption,
} from '@/features/keys/components/api-key-group-combobox'
import { getUserGroups } from '@/lib/api'
import {
  getServerErrorStatus,
  requireServerSuccess,
  translateServerText,
} from '@/lib/server-error-message'

import { getOAuth2ErrorInfo, submitOAuth2Decision } from '../api'
import { assignLocation } from '../lib/navigation'
import {
  buildDecisionBase,
  buildOAuthConsentDefaults,
  getExpiryPresets,
  getOAuthConsentSchema,
  getScopeLabel,
  resolveExpiredTime,
  type OAuthConsentExpiry,
} from '../lib/oauth-consent-form'
import { getBrowserOAuthAuthorizeLocation } from '../lib/oauth-location'
import type { OAuth2AuthorizeData, OAuth2ErrorInfo } from '../types'

type OAuthConsentFormProps = {
  data: OAuth2AuthorizeData
  searchStr: string
  username: string
  onSubmitted: (result: {
    decision: 'approve' | 'deny'
    redirectUrl: string
  }) => void
}

function formatRedirectDestination(value: string): string {
  try {
    const url = new URL(value)
    return `${url.host}${url.pathname}`
  } catch {
    return value
  }
}

export function OAuthConsentForm(props: OAuthConsentFormProps) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const routeHref = useLocation({ select: (location) => location.href })
  const locationHref = getBrowserOAuthAuthorizeLocation()?.href ?? routeHref
  const [pendingDecision, setPendingDecision] = useState<
    'approve' | 'deny' | null
  >(null)
  const [submitError, setSubmitError] = useState<OAuth2ErrorInfo | null>(null)
  const allowNeverExpire = props.data.defaults.allow_never_expire
  const schema = useMemo(
    () => getOAuthConsentSchema(t, allowNeverExpire),
    [t, allowNeverExpire]
  )
  const defaultValues = useMemo(
    () => buildOAuthConsentDefaults(props.data.defaults),
    [props.data.defaults]
  )
  const form = useForm<z.infer<ReturnType<typeof getOAuthConsentSchema>>>({
    resolver: zodResolver(schema),
    defaultValues,
  })
  const expiry = useWatch({ control: form.control, name: 'expiry' })
  const [minCustomDate] = useState(() => new Date(Date.now() + 60_000))

  const { data: groupsData } = useQuery({
    queryKey: ['user-groups'],
    queryFn: async () => requireServerSuccess(await getUserGroups()),
    staleTime: 0,
    meta: { errorToast: false },
  })

  const groupOptions = useMemo<ApiKeyGroupOption[]>(() => {
    const options: ApiKeyGroupOption[] = [
      { value: '', label: t('Follow account default') },
    ]
    for (const [key, info] of Object.entries(groupsData?.data ?? {})) {
      if (key === 'auto') continue
      options.push({
        value: key,
        label: key,
        desc: info.desc ? translateServerText(t, info.desc) : key,
        ratio: info.ratio,
      })
    }
    return options
  }, [groupsData, t])

  const decisionMutation = useMutation({
    mutationFn: submitOAuth2Decision,
    meta: { errorToast: false },
  })

  const submitDecision = async (
    decision: 'approve' | 'deny',
    token?: {
      name: string
      group: string
      expired_time: number
    }
  ) => {
    if (decisionMutation.isPending) return
    setSubmitError(null)
    setPendingDecision(decision)
    try {
      const redirectUrl = await decisionMutation.mutateAsync({
        ...buildDecisionBase(props.searchStr, props.data),
        decision,
        ...(token ? { token } : {}),
      })
      props.onSubmitted({ decision, redirectUrl })
    } catch (error) {
      if (getServerErrorStatus(error) === 401) {
        void navigate({
          to: '/sign-in',
          search: { redirect: locationHref },
          replace: true,
        })
        return
      }
      setSubmitError(getOAuth2ErrorInfo(error))
    } finally {
      setPendingDecision(null)
    }
  }

  const onSubmitApprove = form.handleSubmit(async (values) => {
    await submitDecision('approve', {
      name: values.name.trim(),
      group: values.group === 'auto' ? '' : values.group,
      expired_time: resolveExpiredTime(values),
    })
  })

  const handleDeny = () => {
    void submitDecision('deny')
  }

  const submitErrorMessage = submitError
    ? t(submitError.message ?? 'Authorization request failed', {
        defaultValue: submitError.message ?? undefined,
      })
    : ''

  return (
    <AuthLayout>
      <div className='w-full space-y-5'>
        <div className='flex items-center gap-3'>
          <div className='bg-muted flex size-11 shrink-0 items-center justify-center rounded-xl'>
            <AppWindow className='size-5' aria-hidden='true' />
          </div>
          <div className='min-w-0 space-y-1'>
            <h2 className='text-2xl font-semibold tracking-tight break-words'>
              {t('Authorize {{client}}', { client: props.data.client.name })}
            </h2>
            <p className='text-muted-foreground text-sm'>
              {t('Signed in as {{username}}', { username: props.username })}
            </p>
          </div>
        </div>

        <Card size='sm'>
          <CardContent className='space-y-3 text-sm'>
            <div>
              <p className='font-medium'>{t('Requested permissions')}</p>
              <ul className='text-muted-foreground mt-1 list-disc space-y-1 pl-5'>
                {props.data.scopes.map((scope) => (
                  <li key={scope}>{getScopeLabel(t, scope)}</li>
                ))}
              </ul>
            </div>
            <div>
              <p className='font-medium'>{t('Redirect destination')}</p>
              <p className='text-muted-foreground mt-1 font-mono text-xs break-all'>
                {formatRedirectDestination(props.data.redirect_uri)}
              </p>
            </div>
            <p className='text-muted-foreground text-xs'>
              {t(
                'Approving creates a new API key for this application. You can change or revoke it anytime under API Keys.'
              )}
            </p>
          </CardContent>
        </Card>

        <Form {...form}>
          <form onSubmit={onSubmitApprove} className='space-y-4'>
            <FormField
              control={form.control}
              name='name'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Name')}</FormLabel>
                  <FormControl>
                    <Input
                      {...field}
                      autoComplete='off'
                      placeholder={t('Enter a name')}
                    />
                  </FormControl>
                  <FormDescription>{t('1-50 characters')}</FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />

            <FormField
              control={form.control}
              name='group'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Group')}</FormLabel>
                  <FormControl>
                    <ApiKeyGroupCombobox
                      options={groupOptions}
                      value={field.value}
                      onValueChange={field.onChange}
                      placeholder={t('Select a group')}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />

            <FormField
              control={form.control}
              name='expiry'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Expiration')}</FormLabel>
                  <FormControl>
                    <ToggleGroup
                      value={[field.value]}
                      onValueChange={(values) => {
                        const next = values.find(
                          (value) => value !== field.value
                        )
                        if (next) {
                          field.onChange(next as OAuthConsentExpiry)
                        }
                      }}
                      aria-label={t('Expiration')}
                      variant='outline'
                      spacing={2}
                      className='grid w-full grid-cols-3 gap-2 sm:grid-cols-6'
                    >
                      {getExpiryPresets(allowNeverExpire).map((option) => (
                        <ToggleGroupItem
                          key={option.value}
                          value={option.value}
                          className='w-full'
                        >
                          {t(option.labelKey)}
                        </ToggleGroupItem>
                      ))}
                    </ToggleGroup>
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />

            {expiry === 'custom' && (
              <FormField
                control={form.control}
                name='customExpiresAt'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Custom expiration date')}</FormLabel>
                    <FormControl>
                      <DateTimePicker
                        value={field.value}
                        onChange={field.onChange}
                        minDate={minCustomDate}
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}

            {submitError && (
              <Alert variant='destructive'>
                <AlertDescription className='space-y-2'>
                  <p>{submitErrorMessage}</p>
                  {submitError.redirectUrl && (
                    <div className='flex flex-wrap items-center gap-2'>
                      <Button
                        type='button'
                        size='sm'
                        variant='outline'
                        onClick={() =>
                          assignLocation(submitError.redirectUrl ?? '')
                        }
                      >
                        {t('Return to application')}
                      </Button>
                      <CopyButton
                        value={submitError.redirectUrl}
                        variant='outline'
                        size='sm'
                        aria-label={t('Copy callback URL')}
                      >
                        {t('Copy callback URL')}
                      </CopyButton>
                    </div>
                  )}
                </AlertDescription>
              </Alert>
            )}

            <div className='flex flex-col-reverse gap-2 pt-1 sm:flex-row'>
              <Button
                type='button'
                variant='outline'
                className='flex-1'
                disabled={decisionMutation.isPending}
                onClick={handleDeny}
              >
                {pendingDecision === 'deny' && (
                  <Loader2 className='animate-spin' aria-hidden='true' />
                )}
                {t('Deny')}
              </Button>
              <Button
                type='submit'
                className='flex-1'
                disabled={decisionMutation.isPending}
              >
                {pendingDecision === 'approve' && (
                  <Loader2 className='animate-spin' aria-hidden='true' />
                )}
                {t('Authorize')}
              </Button>
            </div>
          </form>
        </Form>
      </div>
    </AuthLayout>
  )
}
