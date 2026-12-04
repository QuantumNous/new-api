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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { invalidEgress } from '@/features/vendor-keys/lib/add-keys'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { updateSupplierKeyLimits } from '../api'
import { QUOTA_GROUP_STATUS } from '../constants'
import { useQuotaGroupsQuery } from '../hooks/use-quota-groups'
import {
  buildKeyLimitsUpdate,
  invalidKeyLimitFields,
  type KeyLimitField,
  keyFitsGroup,
  type KeyLimitsFormValues,
  keyLimitsFormValuesOf,
} from '../lib/key-limits'
import { supplierLabel } from '../lib/supplier-label'
import type { SupplierKey } from '../types'

type EditKeyLimitsDialogProps = {
  supplierKey: SupplierKey | null
  onOpenChange: (open: boolean) => void
  onSaved: () => void
}

export function EditKeyLimitsDialog(props: EditKeyLimitsDialogProps) {
  const { t } = useTranslation()
  const key = props.supplierKey
  return (
    <Dialog
      open={key !== null}
      onOpenChange={props.onOpenChange}
      title={t('Edit limits')}
      description={
        key
          ? `${key.name || '-'} · #${key.id} · ${supplierLabel(key.supplier_code, key.supplier_name)}`
          : undefined
      }
    >
      {key && (
        <EditKeyLimitsForm
          key={key.id}
          supplierKey={key}
          onCancel={() => props.onOpenChange(false)}
          onSaved={() => {
            props.onSaved()
            props.onOpenChange(false)
          }}
        />
      )}
    </Dialog>
  )
}

const LIMIT_FIELDS: { field: KeyLimitField; labelKey: string }[] = [
  { field: 'tpmLimit', labelKey: 'TPM limit' },
  { field: 'tpmStart', labelKey: 'Starting TPM' },
  { field: 'rpmLimit', labelKey: 'RPM limit' },
  { field: 'dailyUsdLimit', labelKey: 'Daily USD limit' },
]

type EditKeyLimitsFormProps = {
  supplierKey: SupplierKey
  onCancel: () => void
  onSaved: () => void
}

function EditKeyLimitsForm(props: EditKeyLimitsFormProps) {
  const { t } = useTranslation()
  const key = props.supplierKey
  const [values, setValues] = useState<KeyLimitsFormValues>(() =>
    keyLimitsFormValuesOf(key)
  )
  // Never prefilled: the stored proxy URL is not sent to the browser.
  const [egress, setEgress] = useState('')
  const badEgress = invalidEgress(egress)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const groupsQuery = useQuotaGroupsQuery(key.supplier_id)
  // The group the key is in stays listed even if it no longer fits.
  const groups = (groupsQuery.data ?? []).filter(
    (group) => group.id === key.quota_group_id || keyFitsGroup(key, group)
  )
  const invalid = invalidKeyLimitFields(values)

  const set = <K extends keyof KeyLimitsFormValues>(
    field: K,
    value: KeyLimitsFormValues[K]
  ) => setValues((current) => ({ ...current, [field]: value }))

  const save = async () => {
    if (invalid.length > 0 || badEgress) return
    setSaving(true)
    setError('')
    try {
      const update = buildKeyLimitsUpdate(key.id, values)
      // Sent only when a new one was entered, so the stored one stays.
      if (key.supplier_is_internal && egress.trim()) {
        update.egress = egress.trim()
      }
      await updateSupplierKeyLimits(update)
      toast.success(t('Limits saved'))
      props.onSaved()
    } catch (err) {
      setError(getServerErrorMessage(err, t('Failed to save limits')))
    } finally {
      setSaving(false)
    }
  }

  return (
    <form
      className='grid gap-4'
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        void save()
      }}
    >
      {key.base_url && (
        <div className='grid gap-2'>
          <Label htmlFor='key-limits-base-url'>{t('Base URL')}</Label>
          <Input
            id='key-limits-base-url'
            readOnly
            className='font-mono text-xs'
            value={key.base_url}
          />
        </div>
      )}
      <div className='grid gap-4 sm:grid-cols-2'>
        {LIMIT_FIELDS.map((item) => {
          const isInvalid = invalid.includes(item.field)
          const id = `key-limits-${item.field}`
          return (
            <div className='grid gap-2' key={item.field}>
              <Label htmlFor={id}>{t(item.labelKey)}</Label>
              <Input
                id={id}
                inputMode='decimal'
                aria-invalid={isInvalid}
                aria-describedby={isInvalid ? `${id}-error` : undefined}
                value={values[item.field]}
                onChange={(event) => set(item.field, event.target.value)}
              />
              {isInvalid && (
                <p id={`${id}-error`} className='text-destructive text-xs'>
                  {t(
                    item.field === 'dailyUsdLimit'
                      ? 'Enter an amount of at least 0'
                      : 'Enter a whole number of at least 0'
                  )}
                </p>
              )}
            </div>
          )
        })}
      </div>
      <p className='text-muted-foreground text-xs'>
        {t('0 means no limit of its own.')}
      </p>
      <div className='grid gap-2'>
        <Label htmlFor='key-limits-group'>{t('Quota Group')}</Label>
        <NativeSelect
          id='key-limits-group'
          className='w-full'
          value={String(values.quotaGroupId)}
          onChange={(event) => set('quotaGroupId', Number(event.target.value))}
        >
          <NativeSelectOption value='0'>{t('None')}</NativeSelectOption>
          {groups.map((group) => (
            <NativeSelectOption key={group.id} value={String(group.id)}>
              {group.name} ({group.region})
              {group.status === QUOTA_GROUP_STATUS.DISABLED
                ? ` · ${t('Disabled')}`
                : ''}
            </NativeSelectOption>
          ))}
        </NativeSelect>
        <p className='text-muted-foreground text-xs'>
          {t(
            'Only groups of this supplier that fit the key (cloud, API type, region) are listed.'
          )}
        </p>
      </div>
      {key.supplier_is_internal && (
        <div className='grid gap-2'>
          <Label htmlFor='key-limits-egress'>{t('Egress proxy URL')}</Label>
          <Input
            id='key-limits-egress'
            type='password'
            autoComplete='new-password'
            spellCheck={false}
            aria-invalid={badEgress}
            aria-describedby={
              badEgress ? 'key-limits-egress-error' : 'key-limits-egress-hint'
            }
            value={egress}
            onChange={(event) => setEgress(event.target.value)}
          />
          <p
            id='key-limits-egress-hint'
            className='text-muted-foreground text-xs'
          >
            {key.egress_host ? (
              <>
                {t('Current egress:')}{' '}
                <span className='font-mono'>{key.egress_host}</span>.
              </>
            ) : (
              t('No egress proxy is set, so the key is not used.')
            )}{' '}
            {t(
              'Leave empty to keep it. With a new proxy the key is verified again and takes no traffic until it passes.'
            )}
          </p>
          {badEgress && (
            <p
              id='key-limits-egress-error'
              className='text-destructive text-xs'
              role='alert'
            >
              {t(
                'Enter an http, https, socks5 or socks5h proxy URL with no path, for example http://user:password@host:8080'
              )}
            </p>
          )}
        </div>
      )}
      {error && (
        <Alert variant='destructive'>
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}
      <div className='flex justify-end gap-2'>
        <Button type='button' variant='outline' onClick={props.onCancel}>
          {t('Cancel')}
        </Button>
        <Button
          type='submit'
          disabled={saving || invalid.length > 0 || badEgress}
        >
          {saving ? t('Saving...') : t('Save')}
        </Button>
      </div>
    </form>
  )
}
