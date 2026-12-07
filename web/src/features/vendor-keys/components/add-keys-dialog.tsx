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
  AZURE_BASE_URL_PLACEHOLDER,
  DEFAULT_VENDOR_MODELS,
  ERROR_MESSAGES,
  MAX_KEYS_PER_UPLOAD,
  VENDOR_CHANNEL_TYPE,
  VENDOR_CHANNEL_TYPES,
  INTERNAL_ONLY_CHANNEL_TYPES,
  offeredChannelTypes,
} from '../constants'
import { useAzureApimEnabled } from '../hooks/use-azure-apim-enabled'
import {
  usePoolModelChoice,
  useVendorQuotaGroupsQuery,
} from '../hooks/use-vendor-keys'
import {
  type AddKeysFormValues,
  buildAddKeysRequest,
  countUploadKeys,
  exceedsUploadLimit,
  invalidAzureBaseUrl,
  invalidAzureResource,
  invalidEgress,
  missingAzureTarget,
} from '../lib/add-keys'
import { normalizeAzureBaseUrl } from '../lib/azure-base-url'
import { invalidLimitFields } from '../lib/edit-key'
import { cloudTypeOf } from '../lib/quota-groups'
import type { AddKeysResult } from '../types'
import { AddKeysResultPanel } from './add-keys-result'
import { EgressField } from './egress-field'
import { KeyLimitFields } from './key-limit-fields'
import { ModelsField } from './models-field'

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
  azureBaseUrl: '',
  apiVersion: '',
  vertexKeyType: 'json',
  vertexRegion: '',
  tpmLimit: '',
  tpmStart: '',
  rpmLimit: '',
  dailyUsdLimit: '',
}

/** A supplier an admin may upload keys for. */
export type AddKeysSupplier = {
  id: number
  label: string
  isInternal: boolean
}

/** A quota group as the group select needs it. */
type AddKeysQuotaGroup = {
  id: number
  name: string
  region: string
  cloud_type: string
}

/**
 * What turns the dialog into the admin one: the supplier is chosen, its
 * quota groups come from the caller. A vendor's dialog has none of it.
 */
export type AddKeysAdminOptions = {
  suppliers: AddKeysSupplier[]
  /** The groups of the chosen supplier. */
  quotaGroups: AddKeysQuotaGroup[]
  onSupplierChange: (supplierId: number) => void
}

type AddKeysDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  onAdded: () => void
  /**
   * Shows one key in the list behind the dialog, by id: a rejected duplicate
   * links to the key that already holds the credential.
   */
  onLocate?: (channelId: number) => void
  admin?: AddKeysAdminOptions
}

export function AddKeysDialog(props: AddKeysDialogProps) {
  const { t } = useTranslation()
  const apimEnabled = useAzureApimEnabled()
  const [formValues, setValues] = useState<AddKeysFormValues>(INITIAL_VALUES)
  // With Azure APIM off the Base URL field is not shown, so nothing typed
  // into it earlier may be validated or sent.
  const values = apimEnabled ? formValues : { ...formValues, azureBaseUrl: '' }
  const [submitting, setSubmitting] = useState(false)
  const [result, setResult] = useState<AddKeysResult | null>(null)
  const admin = props.admin
  const groupsQuery = useVendorQuotaGroupsQuery(props.open && !admin)
  const cloudType = cloudTypeOf(values.type)
  const groups: AddKeysQuotaGroup[] = (
    admin ? admin.quotaGroups : (groupsQuery.data ?? [])
  ).filter((group) => group.cloud_type === cloudType)
  const supplier = admin?.suppliers.find(
    (item) => item.id === values.supplierId
  )
  const missingSupplier = admin !== undefined && !supplier
  // A vendor's dialog has no supplier, and is never an internal one.
  const offeredTypes = offeredChannelTypes(supplier?.isInternal === true)
  const egress = (values.egress ?? '').trim()
  const badEgress = invalidEgress(egress)
  const typeConfig = VENDOR_CHANNEL_TYPES.find(
    (item) => item.value === values.type
  )
  const keyCount = countUploadKeys(values)
  const tooMany = exceedsUploadLimit(values)
  const missingAzure = missingAzureTarget(values)
  const badAzureBaseUrl = invalidAzureBaseUrl(values)
  const badAzureResource = invalidAzureResource(values)
  // The backend refuses the whole upload for a model it has not mapped.
  const { unavailable: unavailableModels } = usePoolModelChoice(
    values.models,
    cloudType,
    admin !== undefined
  )
  const invalidLimits = invalidLimitFields(values)
  const canSubmit =
    !submitting &&
    invalidLimits.length === 0 &&
    values.key.trim() !== '' &&
    values.models.trim() !== '' &&
    !tooMany &&
    !missingAzure &&
    !badAzureResource &&
    unavailableModels.length === 0 &&
    !badAzureBaseUrl &&
    !missingSupplier &&
    !badEgress

  const set = <K extends keyof AddKeysFormValues>(
    field: K,
    value: AddKeysFormValues[K]
  ) => setValues((current) => ({ ...current, [field]: value }))

  const close = (open: boolean) => {
    if (!open) {
      setValues(INITIAL_VALUES)
      setResult(null)
      admin?.onSupplierChange(0)
    }
    props.onOpenChange(open)
  }

  const submit = async () => {
    if (!canSubmit) return
    const request = buildAddKeysRequest({ ...values, egress })
    setSubmitting(true)
    try {
      const added = await addVendorKeys(request.mode, request.channel)
      setResult(added)
      // The key text and the proxy URL are not kept once they were sent.
      setValues((current) => ({ ...current, key: '', egress: '' }))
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
        {result && (
          <AddKeysResultPanel
            result={result}
            onLocate={
              props.onLocate &&
              ((channelId) => {
                close(false)
                props.onLocate?.(channelId)
              })
            }
          />
        )}
        {admin && (
          <div className='grid gap-2'>
            <Label htmlFor='vendor-key-supplier'>{t('Supplier')}</Label>
            <NativeSelect
              id='vendor-key-supplier'
              className='w-full'
              value={String(values.supplierId ?? 0)}
              onChange={(event) => {
                const supplierId = Number(event.target.value)
                const internal =
                  admin.suppliers.find((item) => item.id === supplierId)
                    ?.isInternal === true
                setValues((current) => ({
                  ...current,
                  supplierId,
                  quotaGroupId: 0,
                  // A type of ours only does not stay chosen for a vendor.
                  type:
                    !internal &&
                    INTERNAL_ONLY_CHANNEL_TYPES.includes(current.type)
                      ? INITIAL_VALUES.type
                      : current.type,
                }))
                admin.onSupplierChange(supplierId)
              }}
            >
              <NativeSelectOption value='0'>
                {t('Choose a supplier')}
              </NativeSelectOption>
              {admin.suppliers.map((item) => (
                <NativeSelectOption key={item.id} value={String(item.id)}>
                  {item.label}
                  {item.isInternal ? ` · ${t('Internal')}` : ''}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>
        )}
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
            {offeredTypes.map((item) => (
              <NativeSelectOption key={item.value} value={String(item.value)}>
                {t(item.labelKey)}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </div>
        <TypeSettingsFields
          values={values}
          apimEnabled={apimEnabled}
          onChange={set}
        />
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
        <ModelsField
          id='vendor-key-models'
          value={values.models}
          onChange={(value) => set('models', value)}
          cloudType={cloudType}
          admin={admin !== undefined}
        />
        <EgressField
          idPrefix='vendor-key'
          value={values.egress ?? ''}
          onChange={(value) => set('egress', value)}
        />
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
  /** Show the Base URL field of an Azure key (Azure APIM). */
  apimEnabled: boolean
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
    // Same normalized value as submit and validation: ' / ' means no address.
    const hasBaseUrl = normalizeAzureBaseUrl(props.values.azureBaseUrl) !== ''
    const badBaseUrl = invalidAzureBaseUrl(props.values)
    const badResource = invalidAzureResource(props.values)
    return (
      <div className='grid gap-4 sm:grid-cols-2'>
        {props.apimEnabled && (
          <div className='grid gap-2 sm:col-span-2'>
            <Label htmlFor='vendor-key-azure-base-url'>{t('Base URL')}</Label>
            <Input
              id='vendor-key-azure-base-url'
              placeholder={AZURE_BASE_URL_PLACEHOLDER}
              autoComplete='off'
              spellCheck={false}
              aria-invalid={badBaseUrl}
              aria-describedby={
                badBaseUrl
                  ? 'vendor-key-azure-base-url-error'
                  : 'vendor-key-azure-base-url-hint'
              }
              value={props.values.azureBaseUrl}
              onChange={(event) =>
                props.onChange('azureBaseUrl', event.target.value)
              }
            />
            <p
              id='vendor-key-azure-base-url-hint'
              className='text-muted-foreground text-xs'
            >
              {t(
                'Optional. With a Base URL the key connects through Azure APIM and needs no resource name. Only this address format is supported.'
              )}
            </p>
            {badBaseUrl && (
              <p
                id='vendor-key-azure-base-url-error'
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
          <Label htmlFor='vendor-key-azure-resource'>
            {t('Azure resource name')}
          </Label>
          <Input
            id='vendor-key-azure-resource'
            disabled={hasBaseUrl}
            placeholder={hasBaseUrl ? t('Not needed with a Base URL') : ''}
            value={hasBaseUrl ? '' : props.values.azureResource}
            autoComplete='off'
            spellCheck={false}
            aria-invalid={badResource}
            aria-describedby={
              badResource ? 'vendor-key-azure-resource-error' : undefined
            }
            onChange={(event) =>
              props.onChange('azureResource', event.target.value)
            }
          />
          {badResource && (
            <p
              id='vendor-key-azure-resource-error'
              className='text-destructive text-xs'
              role='alert'
            >
              {t(
                'Enter only the resource name: 2 to 63 lower-case letters, digits or hyphens, not starting with a hyphen. Not the full address.'
              )}
            </p>
          )}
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
