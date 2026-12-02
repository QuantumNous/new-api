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
import { Plus, X } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { createQuotaGroup, updateQuotaGroup } from '../api'
import {
  AWS_API_TYPES,
  QUOTA_GROUP_CLOUD_TYPES,
  QUOTA_GROUP_STATUS,
} from '../constants'
import {
  buildQuotaGroupInput,
  emptyQuotaGroupForm,
  hasFormErrors,
  newLimitRow,
  type QuotaGroupFormField,
  type QuotaGroupFormValues,
  quotaGroupFormValuesOf,
  shapeEditable,
  validateQuotaGroupForm,
} from '../lib/quota-group-form'
import { supplierLabel } from '../lib/supplier-label'
import type { QuotaGroup, Supplier } from '../types'

/** New: a group of `supplier`. Edit: `group`. Closed when both are null. */
export type QuotaGroupDialogTarget =
  | { mode: 'create'; supplier: Supplier }
  | { mode: 'edit'; group: QuotaGroup; supplier: Supplier | undefined }

type QuotaGroupDialogProps = {
  target: QuotaGroupDialogTarget | null
  onOpenChange: (open: boolean) => void
  onSaved: () => void
}

export function QuotaGroupDialog(props: QuotaGroupDialogProps) {
  const { t } = useTranslation()
  const target = props.target
  const supplierText = (() => {
    if (!target) return ''
    if (target.supplier) {
      return supplierLabel(target.supplier.code, target.supplier.name)
    }
    return target.mode === 'edit' ? `#${target.group.supplier_id}` : ''
  })()
  return (
    <Dialog
      open={target !== null}
      onOpenChange={props.onOpenChange}
      title={t(
        target?.mode === 'edit' ? 'Edit quota group' : 'New quota group'
      )}
      description={
        target
          ? t('Supplier: {{supplier}}', { supplier: supplierText })
          : undefined
      }
    >
      {target && (
        <QuotaGroupForm
          key={target.mode === 'edit' ? target.group.id : 'new'}
          target={target}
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

const NUMBER_FIELDS: { field: QuotaGroupFormField; labelKey: string }[] = [
  { field: 'declaredTpm', labelKey: 'TPM limit' },
  { field: 'declaredTpmStart', labelKey: 'Starting TPM' },
  { field: 'declaredRpm', labelKey: 'RPM limit' },
  { field: 'declaredTpd', labelKey: 'Tokens a day' },
  { field: 'dailyUsdLimit', labelKey: 'Daily USD limit' },
]

type QuotaGroupFormProps = {
  target: QuotaGroupDialogTarget
  onCancel: () => void
  onSaved: () => void
}

function QuotaGroupForm(props: QuotaGroupFormProps) {
  const { t } = useTranslation()
  const editing = props.target.mode === 'edit' ? props.target.group : null
  const [values, setValues] = useState<QuotaGroupFormValues>(() =>
    editing ? quotaGroupFormValuesOf(editing) : emptyQuotaGroupForm()
  )
  // Errors show once the user has tried to save, then follow every change.
  const [submitted, setSubmitted] = useState(false)
  const [saving, setSaving] = useState(false)
  const [serverError, setServerError] = useState('')
  const errors = validateQuotaGroupForm(values)
  const shownErrors = submitted ? errors : { fields: {}, limits: {} }
  const canEditShape = shapeEditable(editing)

  const set = <K extends keyof QuotaGroupFormValues>(
    field: K,
    value: QuotaGroupFormValues[K]
  ) => setValues((current) => ({ ...current, [field]: value }))

  const setLimit = (
    rowId: number,
    field: 'model' | 'declaredTpm' | 'declaredRpm',
    value: string
  ) =>
    setValues((current) => ({
      ...current,
      limits: current.limits.map((row) =>
        row.rowId === rowId ? { ...row, [field]: value } : row
      ),
    }))

  const save = async () => {
    setSubmitted(true)
    if (hasFormErrors(errors)) return
    setSaving(true)
    setServerError('')
    try {
      if (props.target.mode === 'edit') {
        await updateQuotaGroup(
          props.target.group.id,
          buildQuotaGroupInput(values, { sendShape: canEditShape })
        )
        toast.success(t('Quota group saved'))
      } else {
        await createQuotaGroup(
          buildQuotaGroupInput(values, {
            supplierId: props.target.supplier.id,
            sendShape: true,
          })
        )
        toast.success(t('Quota group created'))
      }
      props.onSaved()
    } catch (error) {
      setServerError(
        getServerErrorMessage(error, t('Failed to save the quota group'))
      )
    } finally {
      setSaving(false)
    }
  }

  const fieldError = (field: QuotaGroupFormField) => {
    const message = shownErrors.fields[field]
    return message ? (
      <p id={`quota-group-${field}-error`} className='text-destructive text-xs'>
        {t(message)}
      </p>
    ) : null
  }

  const inputProps = (field: QuotaGroupFormField) => ({
    id: `quota-group-${field}`,
    'aria-invalid': Boolean(shownErrors.fields[field]),
    'aria-describedby': shownErrors.fields[field]
      ? `quota-group-${field}-error`
      : undefined,
  })

  return (
    <form
      className='grid gap-4'
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        void save()
      }}
    >
      <div className='grid gap-4 sm:grid-cols-2'>
        <div className='grid gap-2'>
          <Label htmlFor='quota-group-name'>{t('Name')}</Label>
          <Input
            {...inputProps('name')}
            value={values.name}
            onChange={(event) => set('name', event.target.value)}
          />
          {fieldError('name')}
        </div>
        <div className='grid gap-2'>
          <Label htmlFor='quota-group-status'>{t('Status')}</Label>
          <NativeSelect
            id='quota-group-status'
            className='w-full'
            value={String(values.status)}
            onChange={(event) => set('status', Number(event.target.value))}
          >
            <NativeSelectOption value={String(QUOTA_GROUP_STATUS.ENABLED)}>
              {t('Enabled')}
            </NativeSelectOption>
            <NativeSelectOption value={String(QUOTA_GROUP_STATUS.DISABLED)}>
              {t('Disabled')}
            </NativeSelectOption>
          </NativeSelect>
        </div>
      </div>
      {!canEditShape && (
        <Alert>
          <AlertDescription>
            {t(
              'Cloud, region and AWS API type can only change while the group has no key. Move its keys out first.'
            )}
          </AlertDescription>
        </Alert>
      )}
      <div className='grid gap-4 sm:grid-cols-3'>
        <div className='grid gap-2'>
          <Label htmlFor='quota-group-cloud'>{t('Cloud')}</Label>
          <NativeSelect
            id='quota-group-cloud'
            className='w-full'
            disabled={!canEditShape}
            value={values.cloudType}
            onChange={(event) => set('cloudType', event.target.value)}
          >
            {QUOTA_GROUP_CLOUD_TYPES.map((cloud) => (
              <NativeSelectOption key={cloud} value={cloud}>
                {cloud}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </div>
        <div className='grid gap-2'>
          <Label htmlFor='quota-group-region'>{t('Region')}</Label>
          <Input
            {...inputProps('region')}
            disabled={!canEditShape}
            placeholder='*'
            value={values.region}
            onChange={(event) => set('region', event.target.value)}
          />
          {fieldError('region')}
        </div>
        {values.cloudType === 'aws' && (
          <div className='grid gap-2'>
            <Label htmlFor='quota-group-aws-api-type'>
              {t('AWS API type')}
            </Label>
            <NativeSelect
              id='quota-group-aws-api-type'
              className='w-full'
              disabled={!canEditShape}
              value={values.awsApiType}
              onChange={(event) => set('awsApiType', event.target.value)}
            >
              {AWS_API_TYPES.map((apiType) => (
                <NativeSelectOption key={apiType} value={apiType}>
                  {apiType}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>
        )}
      </div>
      <div className='grid gap-2'>
        <Label htmlFor='quota-group-accountLabel'>{t('Account label')}</Label>
        <Input
          {...inputProps('accountLabel')}
          value={values.accountLabel}
          onChange={(event) => set('accountLabel', event.target.value)}
        />
        {fieldError('accountLabel')}
      </div>
      <div className='grid gap-4 sm:grid-cols-3'>
        {NUMBER_FIELDS.map((item) => (
          <div className='grid gap-2' key={item.field}>
            <Label htmlFor={`quota-group-${item.field}`}>
              {t(item.labelKey)}
            </Label>
            <Input
              {...inputProps(item.field)}
              inputMode='decimal'
              value={values[item.field] as string}
              onChange={(event) => set(item.field, event.target.value)}
            />
            {fieldError(item.field)}
          </div>
        ))}
      </div>
      <p className='text-muted-foreground text-xs'>
        {t('0 means no limit of its own.')}
      </p>
      <fieldset className='grid gap-2'>
        <div className='flex items-center justify-between'>
          <legend className='text-sm font-medium'>
            {t('Per-model limits')}
          </legend>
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
        {values.limits.length === 0 && (
          <p className='text-muted-foreground text-xs'>
            {t('Every model uses the group limits above.')}
          </p>
        )}
        {values.limits.map((row, index) => {
          const error = shownErrors.limits[row.rowId]
          const n = index + 1
          return (
            <div
              key={row.rowId}
              className='grid gap-1'
              data-testid='quota-group-limit-row'
            >
              <div className='flex items-center gap-2'>
                <Input
                  aria-label={t('Model of limit {{n}}', { n })}
                  aria-invalid={Boolean(error)}
                  placeholder={t('Model')}
                  value={row.model}
                  onChange={(event) =>
                    setLimit(row.rowId, 'model', event.target.value)
                  }
                />
                <Input
                  className='w-32'
                  aria-label={t('TPM of limit {{n}}', { n })}
                  inputMode='numeric'
                  placeholder='TPM'
                  value={row.declaredTpm}
                  onChange={(event) =>
                    setLimit(row.rowId, 'declaredTpm', event.target.value)
                  }
                />
                <Input
                  className='w-28'
                  aria-label={t('RPM of limit {{n}}', { n })}
                  inputMode='numeric'
                  placeholder='RPM'
                  value={row.declaredRpm}
                  onChange={(event) =>
                    setLimit(row.rowId, 'declaredRpm', event.target.value)
                  }
                />
                <Button
                  type='button'
                  variant='ghost'
                  size='icon'
                  className='size-8 shrink-0'
                  aria-label={t('Remove limit {{n}}', { n })}
                  onClick={() =>
                    set(
                      'limits',
                      values.limits.filter((item) => item.rowId !== row.rowId)
                    )
                  }
                >
                  <X className='size-4' />
                </Button>
              </div>
              {error && <p className='text-destructive text-xs'>{t(error)}</p>}
            </div>
          )
        })}
      </fieldset>
      {serverError && (
        <Alert variant='destructive'>
          <AlertDescription>{serverError}</AlertDescription>
        </Alert>
      )}
      <div className='flex justify-end gap-2'>
        <Button type='button' variant='outline' onClick={props.onCancel}>
          {t('Cancel')}
        </Button>
        <Button type='submit' disabled={saving}>
          {saving ? t('Saving...') : t('Save')}
        </Button>
      </div>
    </form>
  )
}
