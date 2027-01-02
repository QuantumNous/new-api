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
import { useEffect } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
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
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'

import {
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'

const botProtectionSchema = z.object({
  BotProtectionProvider: z.string().optional(),
  CapEndpoint: z.string().optional(),
  CapSecretKey: z.string().optional(),
  TurnstileCheckEnabled: z.boolean(),
  TurnstileSiteKey: z.string().optional(),
  TurnstileSecretKey: z.string().optional(),
})

type BotProtectionFormValues = z.infer<typeof botProtectionSchema>

type BotProtectionSectionProps = {
  defaultValues: BotProtectionFormValues
}

export function BotProtectionSection({
  defaultValues,
}: BotProtectionSectionProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()

  const form = useForm<BotProtectionFormValues>({
    resolver: zodResolver(botProtectionSchema),
    defaultValues,
  })

  useEffect(() => {
    form.reset(defaultValues)
  }, [defaultValues, form])

  const cap =
    useWatch({ control: form.control, name: 'BotProtectionProvider' }) === 'cap'
  const onSubmit = async (data: BotProtectionFormValues) => {
    const provider = data.BotProtectionProvider ?? 'turnstile'
    const save = (key: string, value: string | boolean) =>
      updateOption.mutateAsync({ key, value })
    if (provider === 'cap') {
      const endpoint = data.CapEndpoint?.trim() ?? ''
      const secret = data.CapSecretKey?.trim()
      if (
        endpoint !== (defaultValues.CapEndpoint ?? '') ||
        secret ||
        (data.TurnstileCheckEnabled && !endpoint)
      ) {
        if (!endpoint.startsWith('https://') || !secret) {
          form.setError(
            !endpoint.startsWith('https://') ? 'CapEndpoint' : 'CapSecretKey',
            {
              message: t(
                'Enter the HTTPS Cap endpoint including the site key and its secret.'
              ),
            }
          )
          return
        }
        await save('CapConfigSecret', JSON.stringify({ endpoint, secret }))
        form.resetField('CapSecretKey', { defaultValue: '' })
      }
    } else {
      for (const key of ['TurnstileSiteKey', 'TurnstileSecretKey'] as const) {
        if (data[key] !== defaultValues[key]) await save(key, data[key] ?? '')
      }
    }
    if (!data.TurnstileCheckEnabled && defaultValues.TurnstileCheckEnabled) {
      await save('TurnstileCheckEnabled', false)
    }
    if (provider !== (defaultValues.BotProtectionProvider ?? 'turnstile')) {
      await save('BotProtectionProvider', provider)
    }
    if (data.TurnstileCheckEnabled && !defaultValues.TurnstileCheckEnabled) {
      await save('TurnstileCheckEnabled', true)
    }
  }

  return (
    <SettingsSection title={t('Bot Protection')}>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)} autoComplete='off'>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending}
          />
          <FormField
            control={form.control}
            name='BotProtectionProvider'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Provider')}</FormLabel>
                <Select
                  items={[
                    { value: 'turnstile', label: 'Cloudflare Turnstile' },
                    { value: 'cap', label: 'Cap' },
                  ]}
                  value={field.value ?? 'turnstile'}
                  onValueChange={field.onChange}
                >
                  <FormControl>
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                  </FormControl>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value='turnstile'>
                        Cloudflare Turnstile
                      </SelectItem>
                      <SelectItem value='cap'>Cap</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='TurnstileCheckEnabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>
                    {cap ? t('Enable Cap') : t('Enable Turnstile')}
                  </FormLabel>
                  <FormDescription>
                    {cap
                      ? t(
                          'Enter the HTTPS Cap endpoint including the site key and its secret.'
                        )
                      : t(
                          'Protect login and registration with Cloudflare Turnstile'
                        )}
                  </FormDescription>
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

          {cap ? (
            <>
              <FormField
                control={form.control}
                name='CapEndpoint'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Cap endpoint')}</FormLabel>
                    <FormControl>
                      <Input
                        type='url'
                        placeholder='https://cap.example.com/site-key/'
                        autoComplete='off'
                        {...field}
                        value={field.value ?? ''}
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
              <FormField
                control={form.control}
                name='CapSecretKey'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Secret Key')}</FormLabel>
                    <FormControl>
                      <Input
                        type='password'
                        autoComplete='new-password'
                        {...field}
                        value={field.value ?? ''}
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
            </>
          ) : (
            <>
              <FormField
                control={form.control}
                name='TurnstileSiteKey'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Site Key')}</FormLabel>
                    <FormControl>
                      <Input
                        placeholder={t('Your Turnstile site key')}
                        autoComplete='off'
                        {...field}
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='TurnstileSecretKey'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Secret Key')}</FormLabel>
                    <FormControl>
                      <Input
                        type='password'
                        placeholder={t('Your Turnstile secret key')}
                        autoComplete='new-password'
                        {...field}
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
            </>
          )}
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
