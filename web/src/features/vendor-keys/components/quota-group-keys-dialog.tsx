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
import { Checkbox } from '@/components/ui/checkbox'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { assignVendorQuotaGroupKeys } from '../api'
import { poolStatusOf, ERROR_MESSAGES, SUCCESS_MESSAGES } from '../constants'
import { useAllVendorKeysQuery } from '../hooks/use-vendor-keys'
import { keyFitsGroup } from '../lib/quota-groups'
import type { VendorKey, VendorQuotaGroup } from '../types'

type QuotaGroupKeysDialogProps = {
  group: VendorQuotaGroup | null
  onOpenChange: (open: boolean) => void
  onSaved: () => void
}

/** Picks which of the vendor's keys are in a group. */
export function QuotaGroupKeysDialog(props: QuotaGroupKeysDialogProps) {
  const { t } = useTranslation()
  const group = props.group
  return (
    <Dialog
      open={group !== null}
      onOpenChange={props.onOpenChange}
      title={t('Keys of {{name}}', { name: group?.name ?? '' })}
      description={t(
        'Only keys that fit the cloud, AWS API type and region of the group are listed. A key in another group moves here.'
      )}
    >
      {group && (
        <QuotaGroupKeysForm
          key={group.id}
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

type QuotaGroupKeysFormProps = {
  group: VendorQuotaGroup
  onCancel: () => void
  onSaved: () => void
}

function QuotaGroupKeysForm(props: QuotaGroupKeysFormProps) {
  const { t } = useTranslation()
  const { group } = props
  const keysQuery = useAllVendorKeysQuery(true)
  // null until the user changes anything: the members as loaded.
  const [checked, setChecked] = useState<Set<number> | null>(null)
  const [saving, setSaving] = useState(false)
  const [serverError, setServerError] = useState('')
  const all = keysQuery.data ?? []
  const isMember = (key: VendorKey) => key.quota_group_id === group.id
  const members = new Set(all.filter(isMember).map((key) => key.id))
  const listed = all.filter(
    (key) =>
      isMember(key) ||
      (poolStatusOf(key.pool_status) !== 'removed' && keyFitsGroup(key, group))
  )
  const selected = checked ?? members
  const add = [...selected].filter((id) => !members.has(id))
  const remove = [...members].filter((id) => !selected.has(id))
  const canSave = !saving && add.length + remove.length > 0

  const toggle = (id: number, on: boolean) => {
    const next = new Set(selected)
    if (on) next.add(id)
    else next.delete(id)
    setChecked(next)
  }

  const save = async () => {
    if (!canSave) return
    setSaving(true)
    setServerError('')
    try {
      await assignVendorQuotaGroupKeys(group.id, { add, remove })
      toast.success(t(SUCCESS_MESSAGES.QUOTA_GROUP_KEYS_UPDATED))
      props.onSaved()
    } catch (error) {
      setServerError(
        getServerErrorMessage(error, t(ERROR_MESSAGES.ASSIGN_QUOTA_GROUP_KEYS))
      )
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className='grid gap-4'>
      {serverError && (
        <Alert variant='destructive'>
          <AlertDescription role='alert'>{serverError}</AlertDescription>
        </Alert>
      )}
      {keysQuery.isLoading && (
        <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
      )}
      {!keysQuery.isLoading && listed.length === 0 && (
        <p className='text-muted-foreground text-sm'>
          {t('No key fits this group.')}
        </p>
      )}
      {listed.length > 0 && (
        <ul className='grid max-h-80 gap-1 overflow-y-auto'>
          {listed.map((key) => (
            <li
              key={key.id}
              className='flex items-center gap-3 rounded-md px-2 py-1.5 text-sm'
            >
              <Checkbox
                aria-label={t('Select {{name}}', { name: key.name || key.id })}
                checked={selected.has(key.id)}
                onCheckedChange={(on) => toggle(key.id, on === true)}
              />
              <div className='min-w-0 flex-1'>
                <div className='truncate font-medium'>{key.name || '-'}</div>
                <div className='text-muted-foreground truncate text-xs'>
                  #{key.id}
                  {key.pool_region ? ` · ${key.pool_region}` : ''}
                  {key.quota_group_id > 0 && !isMember(key)
                    ? ` · ${t('In {{group}}', {
                        group: key.quota_group_name || `#${key.quota_group_id}`,
                      })}`
                    : ''}
                </div>
              </div>
            </li>
          ))}
        </ul>
      )}
      <p className='text-muted-foreground text-xs'>
        {t('{{add}} to add · {{remove}} to remove', {
          add: add.length,
          remove: remove.length,
        })}
      </p>
      <div className='flex justify-end gap-2'>
        <Button type='button' variant='outline' onClick={props.onCancel}>
          {t('Cancel')}
        </Button>
        <Button type='button' disabled={!canSave} onClick={() => void save()}>
          {saving ? t('Saving...') : t('Save')}
        </Button>
      </div>
    </div>
  )
}
