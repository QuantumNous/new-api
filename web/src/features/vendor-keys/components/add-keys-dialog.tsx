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

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { handleServerError } from '@/lib/handle-server-error'

import { addVendorKeys } from '../api'
import {
  DEFAULT_VENDOR_MODELS,
  ERROR_MESSAGES,
  MAX_KEYS_PER_UPLOAD,
  VENDOR_CHANNEL_TYPE,
  VENDOR_CHANNEL_TYPES,
} from '../constants'
import { useVendorQuotaGroupsQuery } from '../hooks/use-vendor-keys'
import {
  type AddKeysFormValues,
  buildAddKeysRequest,
  countUploadKeys,
  exceedsUploadLimit,
} from '../lib/add-keys'
import { invalidLimitFields } from '../lib/edit-key'
import { cloudTypeOf } from '../lib/quota-groups'
import type { AddKeysResult } from '../types'
import { AddKeysResultPanel } from './add-keys-result'
import { KeyLimitFields } from './key-limit-fields'

const INITIAL_VALUES: AddKeysFormValues = {
  type: VENDOR_CHANNEL_TYPE.AWS,
  batch: false,
  name: '',
  key: '',
  models: DEFAULT_VENDOR_MODELS,
  remark: '',
  quotaGroupId: 0,
  awsApiType: '',
  azureResource: '',
  apiVersion: '',
  vertexKeyType: 'json',
  vertexRegion: '',
  tpmLimit: '',
  tpmStart: '',
  rpmLimit: '',
  dailyUsdLimit: '',
}

type AddKeysDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  onAdded: () => void
}

export function AddKeysDialog(props: AddKeysDialogProps) {
  const { t } = useTranslation()
  const [values, setValues] = useState<AddKeysFormValues>(INITIAL_VALUES)
  const [submitting, setSubmitting] = useState(false)
  const [result, setResult] = useState<AddKeysResult | null>(null)
  const groupsQuery = useVendorQuotaGroupsQuery(props.open)
  const cloudType = cloudTypeOf(values.type)
  const groups = (groupsQuery.data ?? []).filter(
    (group) => group.cloud_type === cloudType
  )
  const typeConfig = VENDOR_CHANNEL_TYPES.find(
    (item) => item.value === values.type
  )
  const keyCount = countUploadKeys(values)
  const tooMany = exceedsUploadLimit(values)
  const missingAzureResource =
    values.type === VENDOR_CHANNEL_TYPE.AZURE && !values.azureResource.trim()
  const invalidLimits = invalidLimitFields(values)
  const canSubmit =
    !submitting &&
    invalidLimits.length === 0 &&
    values.key.trim() !== '' &&
    values.models.trim() !== '' &&
    !tooMany &&
    !missingAzureResource

  const set = <K extends keyof AddKeysFormValues>(
    field: K,
    value: AddKeysFormValues[K]
  ) => setValues((current) => ({ ...current, [field]: value }))

  const close = (open: boolean) => {
    if (!open) {
      setValues(INITIAL_VALUES)
      setResult(null)
    }
    props.onOpenChange(open)
  }

  const submit = async () => {
    if (!canSubmit) return
    const request = buildAddKeysRequest(values)
    setSubmitting(true)
    try {
      const added = await addVendorKeys(request.mode, request.channel)
      setResult(added)
      // The key text is not kept once it was sent.
      setValues((current) => ({ ...current, key: '' }))
      if ((added.ids?.length ?? 0) > 0) props.onAdded()
    } catch (error) {
      handleServerError(error, t(ERROR_MESSAGES.ADD_KEYS))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={close}
      title={t('Add Key')}
      description={t(
        'Each key becomes one entry in your pool. Model redirects are not needed.'
      )}
      footer={
        <>
          <Button variant='outline' onClick={() => close(false)}>
            {t('Close')}
          </Button>
          <Button onClick={() => void submit()} disabled={!canSubmit}>
            {submitting ? t('Submitting...') : t('Submit')}
          </Button>
        </>
      }
    >
      <div className='grid gap-4'>
        {result && <AddKeysResultPanel result={result} />}
        <div className='grid gap-2'>
          <Label htmlFor='vendor-key-type'>{t('Type')}</Label>
          <NativeSelect
            id='vendor-key-type'
            className='w-full'
            value={String(values.type)}
            onChange={(event) => {
              set('type', Number(event.target.value))
              set('quotaGroupId', 0)
            }}
          >
            {VENDOR_CHANNEL_TYPES.map((item) => (
              <NativeSelectOption key={item.value} value={String(item.value)}>
                {t(item.labelKey)}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </div>
        <TypeSettingsFields values={values} onChange={set} />
        <div className='flex items-center gap-2'>
          <Switch
            id='vendor-key-batch'
            checked={values.batch}
            onCheckedChange={(checked) => set('batch', checked)}
          />
          <Label htmlFor='vendor-key-batch'>
            {t('Batch upload (one key per line)')}
          </Label>
        </div>
        <div className='grid gap-2'>
          <Label htmlFor='vendor-key-name'>{t('Name')}</Label>
          <Input
            id='vendor-key-name'
            value={values.name}
            onChange={(event) => set('name', event.target.value)}
          />
        </div>
        <div className='grid gap-2'>
          <Label htmlFor='vendor-key-secret'>{t('Key')}</Label>
          <Textarea
            id='vendor-key-secret'
            className='min-h-28 font-mono text-xs'
            autoComplete='off'
            spellCheck={false}
            value={values.key}
            placeholder={typeConfig ? t(typeConfig.keyHintKey) : ''}
            onChange={(event) => set('key', event.target.value)}
          />
          <p className='text-muted-foreground text-xs'>
            {values.batch
              ? t('One key per line, at most {{max}} keys at a time.', {
                  max: MAX_KEYS_PER_UPLOAD,
                })
              : t(typeConfig?.keyHintKey ?? '')}
            {values.batch && keyCount !== null && keyCount > 0
              ? ` ${t('{{count}} keys entered.', { count: keyCount })}`
              : ''}
          </p>
          {tooMany && (
            <p className='text-destructive text-xs' role='alert'>
              {t('Too many keys: at most {{max}} keys at a time.', {
                max: MAX_KEYS_PER_UPLOAD,
              })}
            </p>
          )}
        </div>
        <div className='grid gap-2'>
          <Label htmlFor='vendor-key-models'>{t('Models')}</Label>
          <Input
            id='vendor-key-models'
            value={values.models}
            onChange={(event) => set('models', event.target.value)}
          />
          <p className='text-muted-foreground text-xs'>
            {t('Comma separated. No model redirect is needed.')}
          </p>
        </div>
        <KeyLimitFields
          idPrefix='vendor-key'
          values={values}
          invalid={invalidLimits}
          onChange={set}
        />
        <div className='grid gap-2'>
          <Label htmlFor='vendor-key-group'>{t('Quota Group')}</Label>
          <NativeSelect
            id='vendor-key-group'
            className='w-full'
            value={String(values.quotaGroupId)}
            onChange={(event) =>
              set('quotaGroupId', Number(event.target.value))
            }
          >
            <NativeSelectOption value='0'>{t('None')}</NativeSelectOption>
            {groups.map((group) => (
              <NativeSelectOption key={group.id} value={String(group.id)}>
                {group.name} ({group.region})
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </div>
        <div className='grid gap-2'>
          <Label htmlFor='vendor-key-remark'>{t('Remark')}</Label>
          <Input
            id='vendor-key-remark'
            value={values.remark}
            onChange={(event) => set('remark', event.target.value)}
          />
        </div>
      </div>
    </Dialog>
  )
}

type TypeSettingsFieldsProps = {
  values: AddKeysFormValues
  onChange: <K extends keyof AddKeysFormValues>(
    field: K,
    value: AddKeysFormValues[K]
  ) => void
}

/** The settings that decide how the gateway calls the cloud of the type. */
function TypeSettingsFields(props: TypeSettingsFieldsProps) {
  const { t } = useTranslation()
  if (props.values.type === VENDOR_CHANNEL_TYPE.AWS) {
    return (
      <div className='grid gap-2'>
        <Label htmlFor='vendor-key-aws-api'>{t('AWS API type')}</Label>
        <NativeSelect
          id='vendor-key-aws-api'
          className='w-full'
          value={props.values.awsApiType}
          onChange={(event) => props.onChange('awsApiType', event.target.value)}
        >
          <NativeSelectOption value=''>
            {t('Bedrock InvokeModel (default)')}
          </NativeSelectOption>
          <NativeSelectOption value='mantle'>
            {t('Bedrock Mantle')}
          </NativeSelectOption>
        </NativeSelect>
      </div>
    )
  }
  if (props.values.type === VENDOR_CHANNEL_TYPE.AZURE) {
    return (
      <div className='grid gap-4 sm:grid-cols-2'>
        <div className='grid gap-2'>
          <Label htmlFor='vendor-key-azure-resource'>
            {t('Azure resource name')}
          </Label>
          <Input
            id='vendor-key-azure-resource'
            value={props.values.azureResource}
            onChange={(event) =>
              props.onChange('azureResource', event.target.value)
            }
          />
        </div>
        <div className='grid gap-2'>
          <Label htmlFor='vendor-key-azure-version'>{t('API version')}</Label>
          <Input
            id='vendor-key-azure-version'
            placeholder='2024-10-21'
            value={props.values.apiVersion}
            onChange={(event) =>
              props.onChange('apiVersion', event.target.value)
            }
          />
        </div>
      </div>
    )
  }
  if (props.values.type === VENDOR_CHANNEL_TYPE.VERTEX) {
    return (
      <div className='grid gap-4 sm:grid-cols-2'>
        <div className='grid gap-2'>
          <Label htmlFor='vendor-key-vertex-type'>{t('Vertex key type')}</Label>
          <NativeSelect
            id='vendor-key-vertex-type'
            className='w-full'
            value={props.values.vertexKeyType}
            onChange={(event) =>
              props.onChange(
                'vertexKeyType',
                event.target.value === 'api_key' ? 'api_key' : 'json'
              )
            }
          >
            <NativeSelectOption value='json'>
              {t('Service account JSON')}
            </NativeSelectOption>
            <NativeSelectOption value='api_key'>
              {t('API key')}
            </NativeSelectOption>
          </NativeSelect>
        </div>
        <div className='grid gap-2'>
          <Label htmlFor='vendor-key-vertex-region'>{t('Region')}</Label>
          <Input
            id='vendor-key-vertex-region'
            placeholder='global'
            value={props.values.vertexRegion}
            onChange={(event) =>
              props.onChange('vertexRegion', event.target.value)
            }
          />
        </div>
      </div>
    )
  }
  return null
}
