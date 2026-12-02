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
import { getServerErrorMessage } from '@/lib/server-error-message'

import { deleteVendorQuotaGroup } from '../api'
import { ERROR_MESSAGES, SUCCESS_MESSAGES } from '../constants'
import type { VendorQuotaGroup } from '../types'

type DeleteQuotaGroupDialogProps = {
  group: VendorQuotaGroup | null
  onOpenChange: (open: boolean) => void
  onDeleted: () => void
}

/** The backend refuses a group with keys; its answer is shown in place. */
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
      await deleteVendorQuotaGroup(group.id)
      toast.success(t(SUCCESS_MESSAGES.QUOTA_GROUP_DELETED))
      props.onDeleted()
      close(false)
    } catch (err) {
      setError(getServerErrorMessage(err, t(ERROR_MESSAGES.DELETE_QUOTA_GROUP)))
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
        'Only a group without keys can be deleted. Move its keys out or remove them first.'
      )}
      confirmText={t('Delete')}
      handleConfirm={() => void confirm()}
    >
      {error && (
        <p className='text-destructive text-sm' role='alert'>
          {error}
        </p>
      )}
    </ConfirmDialog>
  )
}
