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
import { useQueryClient } from '@tanstack/react-query'
import { useMemo, useState } from 'react'
import { useForm, useWatch, type FieldPath } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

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
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { api } from '@/lib/api'
import { handleServerError } from '@/lib/handle-server-error'
import {
  getServerErrorMessage,
  requireServerSuccess,
} from '@/lib/server-error-message'

import { FormDirtyIndicator } from '../components/form-dirty-indicator'
import { FormNavigationGuard } from '../components/form-navigation-guard'
import {
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useResetForm } from '../hooks/use-reset-form'
import { safeNumberFieldProps } from '../utils/numeric-field'

export type OAuth2ServerDefaults = {
  'oauth2_server.issuer': string
  'oauth2_server.default_token_expire_days': number
  'oauth2_server.allow_never_expire': boolean
  'oauth2_server.clients': string
}

const OPENCODE_CLIENT_EXAMPLE =
  '[{"client_id":"opencode","name":"OpenCode","public":true,"redirect_uris":["http://127.0.0.1/callback"],"loopback_any_port":true,"scopes":["openid","profile","email"]}]'

const SAVE_KEYS = [
  'oauth2_server.issuer',
  'oauth2_server.default_token_expire_days',
  'oauth2_server.allow_never_expire',
  'oauth2_server.clients',
] as const

function getOAuth2ServerSchema(t: (key: string) => string) {
  const expirationMessage = t(
    'Default token expiration days must be between 0 and 3650'
  )
  return z.object({
    oauth2_server: z.object({
      issuer: z.string(),
      default_token_expire_days: z
        .number()
        .int(expirationMessage)
        .min(0, expirationMessage)
        .max(3650, expirationMessage),
      allow_never_expire: z.boolean(),
      clients: z.string().superRefine((value, ctx) => {
        const trimmed = value.trim()
        if (!trimmed) return
        try {
          const parsed: unknown = JSON.parse(trimmed)
          if (Array.isArray(parsed)) return
        } catch {
          // Report the same inline validation message below.
        }
        ctx.addIssue({
          code: 'custom',
          message: t('Allowed clients must be a valid JSON array'),
        })
      }),
    }),
  })
}

type OAuth2ServerFormValues = z.infer<ReturnType<typeof getOAuth2ServerSchema>>

const buildFormDefaults = (
  defaults: OAuth2ServerDefaults
): OAuth2ServerFormValues => ({
  oauth2_server: {
    issuer: defaults['oauth2_server.issuer'] ?? '',
    default_token_expire_days:
      defaults['oauth2_server.default_token_expire_days'] ?? 0,
    allow_never_expire: defaults['oauth2_server.allow_never_expire'],
    clients: defaults['oauth2_server.clients'] ?? '[]',
  },
})

const normalizeFormValues = (
  values: OAuth2ServerFormValues
): OAuth2ServerDefaults => ({
  'oauth2_server.issuer': values.oauth2_server.issuer.trim(),
  'oauth2_server.default_token_expire_days':
    values.oauth2_server.default_token_expire_days,
  'oauth2_server.allow_never_expire': values.oauth2_server.allow_never_expire,
  'oauth2_server.clients': values.oauth2_server.clients.trim() || '[]',
})

type OAuth2ServerSectionProps = {
  defaultValues: OAuth2ServerDefaults
}

export function OAuth2ServerSection(props: OAuth2ServerSectionProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const schema = useMemo(() => getOAuth2ServerSchema(t), [t])
  const formDefaults = useMemo(
    () => buildFormDefaults(props.defaultValues),
    [props.defaultValues]
  )
  const form = useForm<OAuth2ServerFormValues>({
    resolver: zodResolver(schema),
    defaultValues: formDefaults,
  })
  const allowNeverExpire = useWatch({
    control: form.control,
    name: 'oauth2_server.allow_never_expire',
  })
  const defaultsSerialized = JSON.stringify(props.defaultValues)
  const [previousDefaultsSerialized, setPreviousDefaultsSerialized] =
    useState(defaultsSerialized)
  const [baseline, setBaseline] = useState(props.defaultValues)
  if (defaultsSerialized !== previousDefaultsSerialized) {
    setPreviousDefaultsSerialized(defaultsSerialized)
    setBaseline(props.defaultValues)
  }
  const protectDirtyForm =
    form.formState.isDirty || Object.keys(form.formState.errors).length > 0
  useResetForm(form, protectDirtyForm ? undefined : formDefaults)

  const onSubmit = async (values: OAuth2ServerFormValues) => {
    const normalized = normalizeFormValues(values)
    const changedKeys = SAVE_KEYS.filter(
      (key) => normalized[key] !== baseline[key]
    )
    if (changedKeys.length === 0) {
      toast.info(t('No changes to save'))
      return
    }
    const saved: Partial<OAuth2ServerDefaults> = {}
    let failedKey: (typeof SAVE_KEYS)[number] | null = null
    let failure: unknown = null
    for (const key of changedKeys) {
      try {
        const response = await api.put(
          '/api/option/',
          { key, value: normalized[key] },
          { skipErrorHandler: true }
        )
        requireServerSuccess(response.data)
        Object.assign(saved, { [key]: normalized[key] })
      } catch (error) {
        failedKey = key
        failure = error
        break
      }
    }
    const savedKeys = Object.keys(saved) as Array<keyof OAuth2ServerDefaults>
    if (!failedKey) {
      setBaseline(normalized)
      form.reset(buildFormDefaults(normalized))
      if (savedKeys.length > 0) {
        queryClient.invalidateQueries({ queryKey: ['system-options'] })
      }
      toast.success(t('Setting updated successfully'))
      return
    }
    if (savedKeys.length > 0) {
      const nextBaseline = { ...baseline, ...saved }
      setBaseline(nextBaseline)
      form.reset(buildFormDefaults(nextBaseline), {
        keepValues: true,
        keepErrors: true,
      })
      queryClient.invalidateQueries({ queryKey: ['system-options'] })
    }
    form.setError(failedKey as FieldPath<OAuth2ServerFormValues>, {
      type: 'server',
      message: getServerErrorMessage(failure, t('Failed to update setting')),
    })
    handleServerError(failure, t('Failed to update setting'))
  }

  const handleReset = () => {
    form.reset(buildFormDefaults(baseline))
    toast.success(t('Form reset to saved values'))
  }

  return (
    <>
      <FormNavigationGuard when={form.formState.isDirty} />
      <SettingsSection title={t('OAuth 2.0 Authorization Server')}>
        <p className='text-muted-foreground text-sm'>
          {t(
            'Allow CLI and desktop clients such as OpenCode to sign in through the browser and create an API key.'
          )}
        </p>
        <Form {...form}>
          <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
            <SettingsPageFormActions
              onSave={form.handleSubmit(onSubmit)}
              onReset={handleReset}
              isSaving={form.formState.isSubmitting}
              isResetDisabled={!form.formState.isDirty}
            />
            <FormDirtyIndicator isDirty={form.formState.isDirty} />

            <FormField
              control={form.control}
              name='oauth2_server.issuer'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Issuer URL')}</FormLabel>
                  <FormControl>
                    <Input
                      placeholder={t('https://gateway.example.com')}
                      autoComplete='off'
                      value={field.value ?? ''}
                      onChange={(event) => field.onChange(event.target.value)}
                      name={field.name}
                      onBlur={field.onBlur}
                      ref={field.ref}
                    />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'Defaults to Server Address when empty. Use HTTPS except for localhost.'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />

            <FormField
              control={form.control}
              name='oauth2_server.default_token_expire_days'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>
                    {t('Default API key expiration (days)')}
                  </FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0}
                      max={3650}
                      {...safeNumberFieldProps(field)}
                    />
                  </FormControl>
                  <FormDescription>
                    {allowNeverExpire
                      ? t('0 means never expire')
                      : t(
                          '0 uses the 30-day default while never-expiring keys are disabled'
                        )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />

            <FormField
              control={form.control}
              name='oauth2_server.allow_never_expire'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Allow never-expiring API keys')}</FormLabel>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />

            <FormField
              control={form.control}
              name='oauth2_server.clients'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Allowed clients (JSON)')}</FormLabel>
                  <FormControl>
                    <Textarea
                      rows={6}
                      className='font-mono text-xs'
                      value={field.value ?? ''}
                      onChange={(event) => field.onChange(event.target.value)}
                      name={field.name}
                      onBlur={field.onBlur}
                      ref={field.ref}
                    />
                  </FormControl>
                  <FormDescription className='space-y-1.5'>
                    <span className='block'>
                      {t(
                        'Leave empty or set to [] to disable client OAuth login.'
                      )}
                    </span>
                    <span className='block'>
                      {t('Minimal OpenCode client entry:')}
                    </span>
                    <code className='bg-muted text-foreground block rounded px-1.5 py-1 font-mono text-[11px] break-all'>
                      {OPENCODE_CLIENT_EXAMPLE}
                    </code>
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
          </SettingsForm>
        </Form>
      </SettingsSection>
    </>
  )
}
