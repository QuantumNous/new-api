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
import type { Control, FieldPathByValue, FieldValues } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Combobox } from '@/components/ui/combobox'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { getAdminPlans, getGroups } from '@/features/subscriptions/api'
import { requireServerSuccess } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

type OAuthRegistrationFieldsProps<TFieldValues extends FieldValues> = {
  control: Control<TFieldValues>
  groupName: FieldPathByValue<TFieldValues, string>
  planIdName: FieldPathByValue<TFieldValues, number>
  enabled?: boolean
  className?: string
}

export function OAuthRegistrationFields<TFieldValues extends FieldValues>(
  props: OAuthRegistrationFieldsProps<TFieldValues>
) {
  const { t } = useTranslation()
  const enabled = props.enabled ?? true

  const groups = useQuery({
    queryKey: ['oauth-registration', 'groups'],
    queryFn: async () => requireServerSuccess(await getGroups()).data ?? [],
    enabled,
  })
  const plans = useQuery({
    queryKey: ['oauth-registration', 'admin-subscription-plans'],
    queryFn: async () => requireServerSuccess(await getAdminPlans()).data ?? [],
    enabled,
  })

  const groupOptions = [
    { value: '', label: t('None') },
    ...(groups.data ?? []).map((group) => ({ value: group, label: group })),
  ]
  const planOptions = [
    { value: '0', label: t('None') },
    ...(plans.data ?? []).map(({ plan }) => ({
      value: String(plan.id),
      label: [
        plan.title || `#${plan.id}`,
        plan.upgrade_group && `→ ${plan.upgrade_group}`,
        !plan.enabled && `(${t('Unlisted plan')})`,
      ]
        .filter(Boolean)
        .join(' '),
    })),
  ]

  return (
    <div className={cn('space-y-4', props.className)}>
      <h4 className='text-sm font-medium'>
        {t('New user registration settings')}
      </h4>
      <div className='grid gap-4 sm:grid-cols-2'>
        <FormField
          control={props.control}
          name={props.groupName}
          render={({ field }) => {
            const value = String(field.value ?? '')
            return (
              <FormItem>
                <FormLabel>{t('Default group')}</FormLabel>
                <FormControl>
                  <Combobox
                    options={groupOptions}
                    value={value}
                    onValueChange={field.onChange}
                    disabled={!groups.data}
                  />
                </FormControl>
                {groups.isError && (
                  <FormDescription>{t('Failed to load')}</FormDescription>
                )}
                {groups.isSuccess && value && !groups.data.includes(value) && (
                  <FormDescription>
                    {t('The default group does not exist')}
                  </FormDescription>
                )}
                <FormMessage />
              </FormItem>
            )
          }}
        />
        <FormField
          control={props.control}
          name={props.planIdName}
          render={({ field }) => {
            const value = Number(field.value ?? 0)
            return (
              <FormItem>
                <FormLabel>{t('Registration gift plan')}</FormLabel>
                <FormControl>
                  <Combobox
                    options={planOptions}
                    value={String(value)}
                    onValueChange={(selected) =>
                      field.onChange(Number(selected))
                    }
                    disabled={!plans.data}
                  />
                </FormControl>
                {plans.isError && (
                  <FormDescription>{t('Failed to load')}</FormDescription>
                )}
                {plans.isSuccess &&
                  value > 0 &&
                  !plans.data.some(({ plan }) => plan.id === value) && (
                    <FormDescription>
                      {t('The subscription plan does not exist')}
                    </FormDescription>
                  )}
                <FormMessage />
              </FormItem>
            )
          }}
        />
      </div>
      <p className='text-muted-foreground text-sm'>
        {t(
          'Only new accounts receive the plan. Its upgrade group takes priority, and the default group is saved as the pre-purchase group.'
        )}
      </p>
    </div>
  )
}
