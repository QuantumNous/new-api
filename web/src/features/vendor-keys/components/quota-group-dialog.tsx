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
import { Plus, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { createVendorQuotaGroup, updateVendorQuotaGroup } from '../api'
import {
  ERROR_MESSAGES,
  QUOTA_GROUP_CLOUD_LABEL_KEYS,
  SUCCESS_MESSAGES,
} from '../constants'
import {
  buildCreateQuotaGroup,
  buildUpdateQuotaGroup,
  emptyQuotaGroupForm,
  newLimitRow,
  QUOTA_GROUP_CLOUD_TYPES,
  type QuotaGroupFormError,
  type QuotaGroupFormValues,
  quotaGroupFormErrors,
  quotaGroupFormOf,
  shapeEditable,
} from '../lib/quota-groups'
import type { VendorQuotaGroup } from '../types'

/** null: closed; 'new': create; a group: edit it. */
export type QuotaGroupDialogTarget = VendorQuotaGroup | 'new' | null

type QuotaGroupDialogProps = {
  target: QuotaGroupDialogTarget
  onOpenChange: (open: boolean) => void
  onSaved: () => void
}

export function QuotaGroupDialog(props: QuotaGroupDialogProps) {
  const { t } = useTranslation()
  const group = props.target === 'new' ? null : props.target
  return (
    <Dialog
      open={props.target !== null}
      onOpenChange={props.onOpenChange}
      title={group ? t('Edit quota group') : t('New quota group')}
      description={t(
        'Keys of one cloud account share the quota of their group. 0 means no limit.'
      )}
    >
      {props.target !== null && (
        <QuotaGroupForm
          key={group ? group.id : 'new'}
          group={group}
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

type QuotaGroupFormProps = {
  group: VendorQuotaGroup | null
  onCancel: () => void
  onSaved: () => void
}

const COUNT_FIELDS: {
  field: 'declaredTpm' | 'declaredTpmStart' | 'declaredRpm' | 'declaredTpd'
  labelKey: string
}[] = [
  { field: 'declaredTpm', labelKey: 'TPM limit' },
  { field: 'declaredTpmStart', labelKey: 'Starting TPM' },
  { field: 'declaredRpm', labelKey: 'RPM limit' },
  { field: 'declaredTpd', labelKey: 'Tokens per day limit' },
]

function FieldError(props: { id: string; show: boolean; text: string }) {
  if (!props.show) return null
  return (
    <p id={props.id} className='text-destructive text-xs' role='alert'>
      {props.text}
    </p>
  )
}

function QuotaGroupForm(props: QuotaGroupFormProps) {
  const { t } = useTranslation()
  const { group } = props
  const [values, setValues] = useState<QuotaGroupFormValues>(() =>
    group ? quotaGroupFormOf(group) : emptyQuotaGroupForm()
  )
  const [saving, setSaving] = useState(false)
  const [serverError, setServerError] = useState('')
  const errors = quotaGroupFormErrors(values)
  const has = (error: QuotaGroupFormError) => errors.includes(error)
  const shapeLocked = group !== null && !shapeEditable(group)
  const update = group ? buildUpdateQuotaGroup(group, values) : null
  const unchanged = update !== null && Object.keys(update).length === 0
  const canSave = !saving && errors.length === 0 && !unchanged
  let submitLabel = group ? t('Save') : t('Create')
  if (saving) submitLabel = t('Saving...')

  const set = <K extends keyof QuotaGroupFormValues>(
    field: K,
    value: QuotaGroupFormValues[K]
  ) => setValues((current) => ({ ...current, [field]: value }))

  const setLimit = (
    rowId: number,
    field: 'model' | 'tpm' | 'rpm',
    value: string
  ) =>
    setValues((current) => ({
      ...current,
      limits: current.limits.map((row) =>
        row.rowId === rowId ? { ...row, [field]: value } : row
      ),
    }))

  const save = async () => {
    if (!canSave) return
    setSaving(true)
    setServerError('')
    try {
      if (group) {
        await updateVendorQuotaGroup(group.id, update ?? {})
        toast.success(t(SUCCESS_MESSAGES.QUOTA_GROUP_UPDATED))
      } else {
        await createVendorQuotaGroup(buildCreateQuotaGroup(values))
        toast.success(t(SUCCESS_MESSAGES.QUOTA_GROUP_CREATED))
      }
      props.onSaved()
    } catch (error) {
      setServerError(
        getServerErrorMessage(error, t(ERROR_MESSAGES.SAVE_QUOTA_GROUP))
      )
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
      {serverError && (
        <Alert variant='destructive'>
          <AlertDescription role='alert'>{serverError}</AlertDescription>
        </Alert>
      )}
      <div className='grid gap-2'>
        <Label htmlFor='quota-group-name'>{t('Name')}</Label>
        <Input
          id='quota-group-name'
          value={values.name}
          aria-invalid={values.name.trim() !== '' && has('name')}
          onChange={(event) => set('name', event.target.value)}
        />
        <FieldError
          id='quota-group-name-error'
          show={values.name.trim() !== '' && has('name')}
          text={t('Name is required, at most 64 bytes.')}
        />
      </div>
      <div className='grid gap-4 sm:grid-cols-2'>
        <div className='grid gap-2'>
          <Label htmlFor='quota-group-cloud'>{t('Cloud')}</Label>
          <NativeSelect
            id='quota-group-cloud'
            className='w-full'
            value={values.cloudType}
            disabled={shapeLocked}
            onChange={(event) => {
              const cloudType = event.target.value
              setValues((current) => ({
                ...current,
                cloudType,
                awsApiType: cloudType === 'aws' ? 'invoke_model' : '',
              }))
            }}
          >
            {QUOTA_GROUP_CLOUD_TYPES.map((cloud) => (
              <NativeSelectOption key={cloud} value={cloud}>
                {t(QUOTA_GROUP_CLOUD_LABEL_KEYS[cloud])}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </div>
        <div className='grid gap-2'>
          <Label htmlFor='quota-group-region'>{t('Region')}</Label>
          <Input
            id='quota-group-region'
            placeholder='*'
            value={values.region}
            disabled={shapeLocked}
            aria-invalid={has('region')}
            onChange={(event) => set('region', event.target.value)}
          />
          <FieldError
            id='quota-group-region-error'
            show={has('region')}
            text={t(
              'Use * for any region, or a region name of lower-case letters, digits and -.'
            )}
          />
        </div>
      </div>
      {values.cloudType === 'aws' && (
        <div className='grid gap-2'>
          <Label htmlFor='quota-group-aws-api'>{t('AWS API type')}</Label>
          <NativeSelect
            id='quota-group-aws-api'
            className='w-full'
            value={values.awsApiType || 'invoke_model'}
            disabled={shapeLocked}
            onChange={(event) => set('awsApiType', event.target.value)}
          >
            <NativeSelectOption value='invoke_model'>
              {t('Bedrock InvokeModel (default)')}
            </NativeSelectOption>
            <NativeSelectOption value='mantle'>
              {t('Bedrock Mantle')}
            </NativeSelectOption>
          </NativeSelect>
        </div>
      )}
      {shapeLocked && (
        <p className='text-muted-foreground text-xs'>
          {t(
            'Cloud, region and AWS API type can only change while the group has no key.'
          )}
        </p>
      )}
      <div className='grid gap-2'>
        <Label htmlFor='quota-group-account'>{t('Account label')}</Label>
        <Input
          id='quota-group-account'
          value={values.accountLabel}
          aria-invalid={has('accountLabel')}
          onChange={(event) => set('accountLabel', event.target.value)}
        />
        <FieldError
          id='quota-group-account-error'
          show={has('accountLabel')}
          text={t('At most 128 bytes.')}
        />
      </div>
      <div className='grid gap-4 sm:grid-cols-2'>
        {COUNT_FIELDS.map((item) => {
          const id = `quota-group-${item.field}`
          return (
            <div className='grid gap-2' key={item.field}>
              <Label htmlFor={id}>{t(item.labelKey)}</Label>
              <Input
                id={id}
                inputMode='numeric'
                value={values[item.field]}
                aria-invalid={has(item.field)}
                onChange={(event) => set(item.field, event.target.value)}
              />
              <FieldError
                id={`${id}-error`}
                show={has(item.field)}
                text={t('Enter a whole number of at least 0.')}
              />
            </div>
          )
        })}
        <div className='grid gap-2'>
          <Label htmlFor='quota-group-dailyUsdLimit'>
            {t('Daily USD limit')}
          </Label>
          <Input
            id='quota-group-dailyUsdLimit'
            inputMode='decimal'
            value={values.dailyUsdLimit}
            aria-invalid={has('dailyUsdLimit')}
            onChange={(event) => set('dailyUsdLimit', event.target.value)}
          />
          <FieldError
            id='quota-group-dailyUsdLimit-error'
            show={has('dailyUsdLimit')}
            text={t('Enter an amount of at least 0 and below 1e12.')}
          />
        </div>
        <div className='flex items-center gap-2 self-end pb-2'>
          <Switch
            id='quota-group-enabled'
            checked={values.enabled}
            onCheckedChange={(checked) => set('enabled', checked)}
          />
          <Label htmlFor='quota-group-enabled'>{t('Enabled')}</Label>
        </div>
      </div>
      <div className='grid gap-2'>
        <div className='flex items-center justify-between gap-2'>
          <span className='text-sm font-medium'>{t('Per-model limits')}</span>
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={() => set('limits', [...values.limits, newLimitRow()])}
          >
            <Plus className='size-4' />
            {t('Add model limit')}
          </Button>
        </div>
        <p className='text-muted-foreground text-xs'>
          {t(
            'A model listed here uses its own TPM and RPM; 0 falls back to the group value.'
          )}
        </p>
        {values.limits.map((row, index) => {
          const n = index + 1
          return (
            <div
              key={row.rowId}
              className='grid grid-cols-[1fr_7rem_7rem_auto] items-start gap-2'
            >
              <div className='grid gap-1'>
                <Input
                  aria-label={t('Model of limit {{n}}', { n })}
                  placeholder={t('Model')}
                  value={row.model}
                  aria-invalid={has(`limitModel:${index}`)}
                  onChange={(event) =>
                    setLimit(row.rowId, 'model', event.target.value)
                  }
                />
                <FieldError
                  id={`quota-group-limit-${row.rowId}-error`}
                  show={has(`limitModel:${index}`)}
                  text={t('Enter each model once, without a comma.')}
                />
              </div>
              <Input
                aria-label={t('TPM of limit {{n}}', { n })}
                placeholder='TPM'
                inputMode='numeric'
                value={row.tpm}
                aria-invalid={has(`limitTpm:${index}`)}
                onChange={(event) =>
                  setLimit(row.rowId, 'tpm', event.target.value)
                }
              />
              <Input
                aria-label={t('RPM of limit {{n}}', { n })}
                placeholder='RPM'
                inputMode='numeric'
                value={row.rpm}
                aria-invalid={has(`limitRpm:${index}`)}
                onChange={(event) =>
                  setLimit(row.rowId, 'rpm', event.target.value)
                }
              />
              <Button
                type='button'
                variant='ghost'
                size='icon'
                className='size-9'
                aria-label={t('Remove limit {{n}}', { n })}
                onClick={() =>
                  set(
                    'limits',
                    values.limits.filter((item) => item.rowId !== row.rowId)
                  )
                }
              >
                <Trash2 className='size-4' />
              </Button>
            </div>
          )
        })}
        {values.limits.some(
          (_, index) => has(`limitTpm:${index}`) || has(`limitRpm:${index}`)
        ) && (
          <p className='text-destructive text-xs' role='alert'>
            {t('Enter a whole number of at least 0.')}
          </p>
        )}
      </div>
      <div className='flex justify-end gap-2'>
        <Button type='button' variant='outline' onClick={props.onCancel}>
          {t('Cancel')}
        </Button>
        <Button type='submit' disabled={!canSave}>
          {submitLabel}
        </Button>
      </div>
    </form>
  )
}
