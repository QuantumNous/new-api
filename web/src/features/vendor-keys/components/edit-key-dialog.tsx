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
import { handleServerError } from '@/lib/handle-server-error'

import { updateVendorKey } from '../api'
import {
  channelTypeLabelKey,
  ERROR_MESSAGES,
  SUCCESS_MESSAGES,
} from '../constants'
import { useVendorQuotaGroupsQuery } from '../hooks/use-vendor-keys'
import {
  buildKeyUpdate,
  type EditKeyFormValues,
  editFormValuesOf,
  invalidLimitFields,
} from '../lib/edit-key'
import type { VendorKey } from '../types'

type EditKeyDialogProps = {
  vendorKey: VendorKey | null
  onOpenChange: (open: boolean) => void
  onSaved: () => void
}

export function EditKeyDialog(props: EditKeyDialogProps) {
  const { t } = useTranslation()
  const key = props.vendorKey
  return (
    <Dialog
      open={key !== null}
      onOpenChange={props.onOpenChange}
      title={t('Edit Key')}
      description={
        key
          ? `#${key.id} · ${t(channelTypeLabelKey(key.type))}${key.pool_region ? ` · ${key.pool_region}` : ''}`
          : undefined
      }
    >
      {key && (
        <EditKeyForm
          key={key.id}
          vendorKey={key}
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

type EditKeyFormProps = {
  vendorKey: VendorKey
  onCancel: () => void
  onSaved: () => void
}

const LIMIT_FIELDS: {
  field: 'tpmLimit' | 'tpmStart' | 'rpmLimit' | 'dailyUsdLimit'
  labelKey: string
}[] = [
  { field: 'tpmLimit', labelKey: 'TPM limit' },
  { field: 'tpmStart', labelKey: 'Starting TPM' },
  { field: 'rpmLimit', labelKey: 'RPM limit' },
  { field: 'dailyUsdLimit', labelKey: 'Daily USD limit' },
]

/** Only what a vendor may change; the key and its type are never editable. */
function EditKeyForm(props: EditKeyFormProps) {
  const { t } = useTranslation()
  const [values, setValues] = useState<EditKeyFormValues>(() =>
    editFormValuesOf(props.vendorKey)
  )
  const [saving, setSaving] = useState(false)
  const groupsQuery = useVendorQuotaGroupsQuery()
  const groups = (groupsQuery.data ?? []).filter(
    (group) => group.cloud_type === props.vendorKey.cloud_type
  )
  const invalid = invalidLimitFields(values)

  const set = <K extends keyof EditKeyFormValues>(
    field: K,
    value: EditKeyFormValues[K]
  ) => setValues((current) => ({ ...current, [field]: value }))

  const save = async () => {
    setSaving(true)
    try {
      await updateVendorKey(buildKeyUpdate(props.vendorKey.id, values))
      toast.success(t(SUCCESS_MESSAGES.KEY_UPDATED))
      props.onSaved()
    } catch (error) {
      handleServerError(error, t(ERROR_MESSAGES.UPDATE_KEY))
    } finally {
      setSaving(false)
    }
  }

  return (
    <form
      className='grid gap-4'
      onSubmit={(event) => {
        event.preventDefault()
        void save()
      }}
    >
      <Alert>
        <AlertDescription>
          {t(
            'The key itself and its type cannot be changed. To replace a key, remove it and upload the new one.'
          )}
        </AlertDescription>
      </Alert>
      <div className='grid gap-2'>
        <Label htmlFor='edit-key-name'>{t('Name')}</Label>
        <Input
          id='edit-key-name'
          value={values.name}
          onChange={(event) => set('name', event.target.value)}
        />
      </div>
      <div className='grid gap-2'>
        <Label htmlFor='edit-key-models'>{t('Models')}</Label>
        <Input
          id='edit-key-models'
          value={values.models}
          onChange={(event) => set('models', event.target.value)}
        />
      </div>
      <div className='grid gap-4 sm:grid-cols-2'>
        {LIMIT_FIELDS.map((item) => (
          <div className='grid gap-2' key={item.field}>
            <Label htmlFor={`edit-key-${item.field}`}>{t(item.labelKey)}</Label>
            <Input
              id={`edit-key-${item.field}`}
              inputMode='decimal'
              aria-invalid={invalid.includes(item.field)}
              value={values[item.field]}
              onChange={(event) => set(item.field, event.target.value)}
            />
          </div>
        ))}
      </div>
      <p className='text-muted-foreground text-xs'>
        {t('0 means no limit of its own.')}
      </p>
      <div className='grid gap-2'>
        <Label htmlFor='edit-key-group'>{t('Quota Group')}</Label>
        <NativeSelect
          id='edit-key-group'
          className='w-full'
          value={String(values.quotaGroupId)}
          onChange={(event) => set('quotaGroupId', Number(event.target.value))}
        >
          <NativeSelectOption value='0'>{t('None')}</NativeSelectOption>
          {groups.map((group) => (
            <NativeSelectOption key={group.id} value={String(group.id)}>
              {group.name} ({group.region})
            </NativeSelectOption>
          ))}
        </NativeSelect>
      </div>
      <div className='grid gap-4 sm:grid-cols-2'>
        <div className='grid gap-2'>
          <Label htmlFor='edit-key-tag'>{t('Tag')}</Label>
          <Input
            id='edit-key-tag'
            value={values.tag}
            onChange={(event) => set('tag', event.target.value)}
          />
        </div>
        <div className='grid gap-2'>
          <Label htmlFor='edit-key-remark'>{t('Remark')}</Label>
          <Input
            id='edit-key-remark'
            value={values.remark}
            onChange={(event) => set('remark', event.target.value)}
          />
        </div>
      </div>
      <div className='flex justify-end gap-2'>
        <Button type='button' variant='outline' onClick={props.onCancel}>
          {t('Cancel')}
        </Button>
        <Button
          type='submit'
          disabled={saving || invalid.length > 0 || !values.models.trim()}
        >
          {saving ? t('Saving...') : t('Save')}
        </Button>
      </div>
    </form>
  )
}
