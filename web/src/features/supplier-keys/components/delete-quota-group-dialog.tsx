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

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { deleteQuotaGroup } from '../api'
import type { QuotaGroup } from '../types'

type DeleteQuotaGroupDialogProps = {
  group: QuotaGroup | null
  onOpenChange: (open: boolean) => void
  onDeleted: () => void
}

/** The backend refuses while the group has keys; its reason is shown here. */
export function DeleteQuotaGroupDialog(props: DeleteQuotaGroupDialogProps) {
  const { t } = useTranslation()
  const [deleting, setDeleting] = useState(false)
  const [error, setError] = useState('')
  const group = props.group

  const close = (open: boolean) => {
    if (!open) setError('')
    props.onOpenChange(open)
  }

  const confirm = async () => {
    if (!group) return
    setDeleting(true)
    setError('')
    try {
      await deleteQuotaGroup(group.id)
      toast.success(t('Quota group deleted'))
      props.onDeleted()
      close(false)
    } catch (err) {
      setError(
        getServerErrorMessage(err, t('Failed to delete the quota group'))
      )
    } finally {
      setDeleting(false)
    }
  }

  return (
    <ConfirmDialog
      open={group !== null}
      onOpenChange={close}
      destructive
      isLoading={deleting}
      title={t('Delete quota group {{name}}?', { name: group?.name ?? '' })}
      desc={t(
        'Its keys must be moved out or removed first. The group and its per-model limits are deleted for good.'
      )}
      confirmText={t('Delete')}
      handleConfirm={() => void confirm()}
    >
      {error && (
        <Alert variant='destructive'>
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}
    </ConfirmDialog>
  )
}
