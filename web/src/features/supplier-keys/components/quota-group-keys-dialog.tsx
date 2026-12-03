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
import { PoolStatusBadge } from '@/features/vendor-keys/components/pool-status-badge'
import { CHANNEL_STATUS } from '@/features/vendor-keys/constants'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { assignQuotaGroupKeys } from '../api'
import { useAllSupplierKeysQuery } from '../hooks/use-quota-groups'
import { keyFitsGroup } from '../lib/key-limits'
import type { QuotaGroup, SupplierKey } from '../types'

type QuotaGroupKeysDialogProps = {
  group: QuotaGroup | null
  onOpenChange: (open: boolean) => void
  onSaved: () => void
}

/** Picks which keys of the group's supplier are in the group. */
export function QuotaGroupKeysDialog(props: QuotaGroupKeysDialogProps) {
  const { t } = useTranslation()
  const group = props.group
  return (
    <Dialog
      open={group !== null}
      onOpenChange={props.onOpenChange}
      title={t('Keys of {{name}}', { name: group?.name ?? '' })}
      description={
        group
          ? [group.cloud_type, group.region, group.aws_api_type]
              .filter(Boolean)
              .join(' · ')
          : undefined
      }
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
  group: QuotaGroup
  onCancel: () => void
  onSaved: () => void
}

function QuotaGroupKeysForm(props: QuotaGroupKeysFormProps) {
  const { t } = useTranslation()
  const group = props.group
  const keysQuery = useAllSupplierKeysQuery(group.supplier_id)
  const keys = keysQuery.data ?? []
  // null until the user changes something: the keys now in the group.
  const [picked, setPicked] = useState<Set<number> | null>(null)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const inGroup = new Set(
    keys.filter((key) => key.quota_group_id === group.id).map((key) => key.id)
  )
  const selected = picked ?? inGroup
  const add = [...selected].filter((id) => !inGroup.has(id))
  const remove = [...inGroup].filter((id) => !selected.has(id))

  const toggle = (key: SupplierKey, checked: boolean) => {
    const next = new Set(selected)
    if (checked) next.add(key.id)
    else next.delete(key.id)
    setPicked(next)
  }

  const save = async () => {
    setSaving(true)
    setError('')
    try {
      await assignQuotaGroupKeys(group.id, { add, remove })
      toast.success(t('Quota group keys saved'))
      props.onSaved()
    } catch (err) {
      setError(getServerErrorMessage(err, t('Failed to save the group keys')))
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className='grid gap-4'>
      {keysQuery.isLoading && (
        <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
      )}
      {!keysQuery.isLoading && keys.length === 0 && (
        <p className='text-muted-foreground text-sm'>
          {t('This supplier has no keys.')}
        </p>
      )}
      {keys.length > 0 && (
        <ul className='grid max-h-96 gap-1 overflow-y-auto'>
          {keys.map((key) => {
            const fits = inGroup.has(key.id) || keyFitsGroup(key, group)
            const otherGroup =
              key.quota_group_id && key.quota_group_id !== group.id
                ? key.quota_group_name || `#${key.quota_group_id}`
                : ''
            return (
              <li
                key={key.id}
                className='flex items-center gap-2 rounded-md border px-2 py-1.5 text-sm'
                data-testid={`group-key-${key.id}`}
              >
                <Checkbox
                  aria-label={t('Select {{name}}', {
                    name: key.name || key.id,
                  })}
                  checked={selected.has(key.id)}
                  disabled={!fits}
                  onCheckedChange={(checked) => toggle(key, checked === true)}
                />
                <div className='min-w-0 flex-1'>
                  <div className='truncate font-medium'>
                    {key.name || '-'}{' '}
                    <span className='text-muted-foreground text-xs'>
                      #{key.id}
                    </span>
                  </div>
                  <div className='text-muted-foreground truncate text-xs'>
                    {[key.cloud_type, key.pool_region || '-', key.aws_api_type]
                      .filter(Boolean)
                      .join(' · ')}
                    {otherGroup
                      ? ` · ${t('now in {{group}}', { group: otherGroup })}`
                      : ''}
                    {fits ? '' : ` · ${t('does not fit this group')}`}
                  </div>
                </div>
                <PoolStatusBadge
                  poolStatus={key.pool_status}
                  poolReason={key.pool_reason}
                  coolingUntil={key.cooling_until}
                  disabled={key.status !== CHANNEL_STATUS.ENABLED}
                />
              </li>
            )
          })}
        </ul>
      )}
      <p className='text-muted-foreground text-xs'>
        {t(
          'A key checked here that is in another group moves to this one. {{add}} to add, {{remove}} to remove.',
          { add: add.length, remove: remove.length }
        )}
      </p>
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
          type='button'
          disabled={saving || add.length + remove.length === 0}
          onClick={() => void save()}
        >
          {saving ? t('Saving...') : t('Save')}
        </Button>
      </div>
    </div>
  )
}
