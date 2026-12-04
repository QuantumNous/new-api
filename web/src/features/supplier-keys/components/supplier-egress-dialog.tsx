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
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Textarea } from '@/components/ui/textarea'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { setSupplierEgress } from '../api'
import {
  MAX_SUPPLIER_EGRESS,
  parseSupplierEgress,
} from '../lib/supplier-egress'
import { supplierLabel } from '../lib/supplier-label'
import type { Supplier } from '../types'

type SupplierEgressDialogProps = {
  open: boolean
  suppliers: Supplier[]
  onOpenChange: (open: boolean) => void
  onSaved: () => void
}

/**
 * Root only: the egress proxy list of an external supplier. The gateway pins
 * each key of the supplier to one proxy of the list by consistent hashing.
 * Saving replaces the whole list; the stored URLs are never shown again, only
 * their hosts.
 */
export function SupplierEgressDialog(props: SupplierEgressDialogProps) {
  const { t } = useTranslation()
  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Supplier egress proxies')}
      description={t(
        'Each key of the supplier always leaves through the same proxy of this list. Without a list its keys use the egress of the gateway pool.'
      )}
    >
      {props.open && (
        <SupplierEgressForm
          suppliers={props.suppliers.filter((item) => !item.is_internal)}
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

type SupplierEgressFormProps = {
  suppliers: Supplier[]
  onCancel: () => void
  onSaved: () => void
}

function SupplierEgressForm(props: SupplierEgressFormProps) {
  const { t } = useTranslation()
  const [supplierId, setSupplierId] = useState(0)
  const [text, setText] = useState('')
  const [saving, setSaving] = useState(false)
  const [serverError, setServerError] = useState('')
  const supplier = props.suppliers.find((item) => item.id === supplierId)
  const hosts = supplier?.egress_hosts ?? []
  const input = parseSupplierEgress(text)
  const invalid = input.invalidLines.length > 0
  const canSave = supplier !== undefined && !invalid && !input.tooMany

  const save = async () => {
    if (!supplier || !canSave) return
    setSaving(true)
    setServerError('')
    try {
      await setSupplierEgress(supplier.id, input.urls)
      toast.success(
        input.urls.length > 0
          ? t('Egress proxies saved')
          : t('Egress proxies cleared')
      )
      // The URLs carry credentials: they do not stay in the form.
      setText('')
      props.onSaved()
    } catch (err) {
      setServerError(
        getServerErrorMessage(err, t('Failed to save the egress proxies'))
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
      <div className='grid gap-2'>
        <Label htmlFor='supplier-egress-supplier'>{t('Supplier')}</Label>
        <NativeSelect
          id='supplier-egress-supplier'
          className='w-full'
          value={String(supplierId)}
          onChange={(event) => {
            setSupplierId(Number(event.target.value))
            setText('')
            setServerError('')
          }}
        >
          <NativeSelectOption value='0'>
            {t('Choose a supplier')}
          </NativeSelectOption>
          {props.suppliers.map((item) => (
            <NativeSelectOption key={item.id} value={String(item.id)}>
              {supplierLabel(item.code, item.name)}
            </NativeSelectOption>
          ))}
        </NativeSelect>
      </div>
      {supplier && (
        <div className='grid gap-1 text-sm' data-testid='supplier-egress-now'>
          <span className='font-medium'>
            {t('Current egress proxies: {{count}}', {
              count: supplier.egress_count ?? 0,
            })}
          </span>
          {hosts.length > 0 && (
            <ul className='text-muted-foreground max-h-32 overflow-y-auto text-xs'>
              {hosts.map((host) => (
                <li key={host}>{host}</li>
              ))}
            </ul>
          )}
        </div>
      )}
      <div className='grid gap-2'>
        <Label htmlFor='supplier-egress-list'>{t('New egress proxies')}</Label>
        <Textarea
          id='supplier-egress-list'
          rows={6}
          spellCheck={false}
          autoComplete='off'
          placeholder='http://user:password@host:8080'
          aria-invalid={invalid || input.tooMany}
          aria-describedby='supplier-egress-hint'
          value={text}
          onChange={(event) => setText(event.target.value)}
        />
        <p id='supplier-egress-hint' className='text-muted-foreground text-xs'>
          {t(
            'One proxy URL a line, at most {{max}}. Saving replaces the whole list; saving an empty list clears it. Keys whose proxy changes are verified again and take no traffic until they pass. The URLs are stored encrypted and never shown again.',
            { max: MAX_SUPPLIER_EGRESS }
          )}
        </p>
        {invalid && (
          <p className='text-destructive text-xs' role='alert'>
            {t(
              'Line {{lines}}: enter an http, https, socks5 or socks5h proxy URL with no path.',
              { lines: input.invalidLines.join(', ') }
            )}
          </p>
        )}
        {input.tooMany && (
          <p className='text-destructive text-xs' role='alert'>
            {t('A supplier has at most {{max}} egress proxies.', {
              max: MAX_SUPPLIER_EGRESS,
            })}
          </p>
        )}
      </div>
      {serverError && (
        <Alert variant='destructive'>
          <AlertDescription>{serverError}</AlertDescription>
        </Alert>
      )}
      <div className='flex justify-end gap-2'>
        <Button type='button' variant='outline' onClick={props.onCancel}>
          {t('Cancel')}
        </Button>
        <Button type='submit' disabled={saving || !canSave}>
          {saving ? t('Saving...') : t('Save')}
        </Button>
      </div>
    </form>
  )
}
