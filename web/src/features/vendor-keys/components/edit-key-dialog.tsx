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
  AZURE_BASE_URL_PLACEHOLDER,
  channelTypeLabelKey,
  ERROR_MESSAGES,
  SUCCESS_MESSAGES,
} from '../constants'
import { useAzureApimEnabled } from '../hooks/use-azure-apim-enabled'
import {
  usePoolModelChoice,
  useVendorQuotaGroupsQuery,
} from '../hooks/use-vendor-keys'
import { invalidEgress } from '../lib/add-keys'
import {
  buildKeyUpdate,
  type EditKeyFormValues,
  editFormValuesOf,
  invalidEditBaseUrl,
  invalidLimitFields,
} from '../lib/edit-key'
import type { VendorKey } from '../types'
import { EgressField } from './egress-field'
import { KeyLimitFields } from './key-limit-fields'
import { ModelsField } from './models-field'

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

/** Only what a vendor may change; the key and its type are never editable. */
function EditKeyForm(props: EditKeyFormProps) {
  const { t } = useTranslation()
  const [values, setValues] = useState<EditKeyFormValues>(() =>
    editFormValuesOf(props.vendorKey)
  )
  // Never prefilled: the stored proxy URL is not sent to the browser.
  const [egress, setEgress] = useState('')
  const [clearEgress, setClearEgress] = useState(false)
  const badEgress = !clearEgress && invalidEgress(egress)
  const [saving, setSaving] = useState(false)
  const groupsQuery = useVendorQuotaGroupsQuery()
  const groups = (groupsQuery.data ?? []).filter(
    (group) => group.cloud_type === props.vendorKey.cloud_type
  )
  const invalid = invalidLimitFields(values)
  const apimEnabled = useAzureApimEnabled()
  // The value the key was uploaded with; '' means it has no Base URL field.
  const storedBaseUrl = props.vendorKey.base_url ?? ''
  // With Azure APIM off the address is shown read only and never sent: the
  // backend refuses moving the key, and every other field stays editable.
  const originalBaseUrl = apimEnabled ? storedBaseUrl : ''
  const badBaseUrl = invalidEditBaseUrl(values, originalBaseUrl)
  // The backend refuses the edit for a model it has not mapped.
  const { unavailable: unavailableModels } = usePoolModelChoice(
    values.models,
    props.vendorKey.cloud_type,
    false
  )

  const set = <K extends keyof EditKeyFormValues>(
    field: K,
    value: EditKeyFormValues[K]
  ) => setValues((current) => ({ ...current, [field]: value }))

  const save = async () => {
    if (badBaseUrl || badEgress || unavailableModels.length > 0) return
    setSaving(true)
    try {
      const update = buildKeyUpdate(props.vendorKey.id, values, originalBaseUrl)
      // Sent only when it is removed or a new one was entered, so the
      // stored one stays otherwise.
      if (clearEgress) {
        update.egress = ''
      } else if (egress.trim()) {
        update.egress = egress.trim()
      }
      await updateVendorKey(update)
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
      {storedBaseUrl && (
        <div className='grid gap-2'>
          <Label htmlFor='edit-key-base-url'>{t('Base URL')}</Label>
          <Input
            id='edit-key-base-url'
            className='font-mono text-xs'
            placeholder={AZURE_BASE_URL_PLACEHOLDER}
            autoComplete='off'
            spellCheck={false}
            readOnly={!apimEnabled}
            aria-invalid={badBaseUrl}
            aria-describedby={
              badBaseUrl ? 'edit-key-base-url-error' : 'edit-key-base-url-hint'
            }
            value={values.baseUrl}
            onChange={(event) => set('baseUrl', event.target.value)}
          />
          <p
            id='edit-key-base-url-hint'
            className='text-muted-foreground text-xs'
          >
            {apimEnabled
              ? t(
                  'After the address changes, the key is verified again and takes no traffic until it passes.'
                )
              : t(
                  'Azure APIM keys are no longer accepted, so the address cannot be changed.'
                )}
          </p>
          {badBaseUrl && (
            <p
              id='edit-key-base-url-error'
              className='text-destructive text-xs'
              role='alert'
            >
              {t('The Base URL must have this format:')}{' '}
              {AZURE_BASE_URL_PLACEHOLDER}
            </p>
          )}
        </div>
      )}
      <div className='grid gap-2'>
        <Label htmlFor='edit-key-name'>{t('Name')}</Label>
        <Input
          id='edit-key-name'
          value={values.name}
          onChange={(event) => set('name', event.target.value)}
        />
      </div>
      <ModelsField
        id='edit-key-models'
        value={values.models}
        onChange={(value) => set('models', value)}
        cloudType={props.vendorKey.cloud_type}
      />
      <EgressField
        idPrefix='edit-key'
        value={egress}
        onChange={setEgress}
        stored={{
          hasEgress: props.vendorKey.has_egress === true,
          host: props.vendorKey.egress_host ?? '',
        }}
        clear={clearEgress}
        onClearChange={setClearEgress}
      />
      <KeyLimitFields
        idPrefix='edit-key'
        values={values}
        invalid={invalid}
        onChange={set}
      />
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
          disabled={
            saving ||
            invalid.length > 0 ||
            badBaseUrl ||
            badEgress ||
            !values.models.trim() ||
            unavailableModels.length > 0
          }
        >
          {saving ? t('Saving...') : t('Save')}
        </Button>
      </div>
    </form>
  )
}
